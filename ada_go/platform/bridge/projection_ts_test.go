package bridge_test

// session.projection 的失败路径:JS apply / tokenCount 失败不能被吞成
// changed=false,也不能让游标跳过失败事件或让 TokenCount 静默返回 0。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// mountProjectionArtifact 挂一个只提供 session.projection 的 TS 插件,返回会话。
func mountProjectionArtifact(t *testing.T, name, src string) session.Session {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-session", nil)
	mountBuiltin(t, app, "session-memory", nil)
	p, err := bridge.New(bridge.Options{Name: name, Artifact: buildArtifact(t, map[string]string{"plugin.ts": src})})
	if err != nil {
		t.Fatalf("构造 bridge 失败: %v", err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 bridge 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("bridge 未就绪: %v", err)
	}
	reg, err := contract.Service[*session.Registry](app.Root(), "session")
	if err != nil {
		t.Fatal(err)
	}
	s, err := reg.Open(context.Background(), "", session.Meta{Title: name})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestTSProjectionApplyErrorRetriesEvent 守住 apply 失败不推进游标:失败一次后
// 下一次 Project 必须重试同一事件并成功,且错误要返回给调用方。
func TestTSProjectionApplyErrorRetriesEvent(t *testing.T) {
	src := `
export function apply(ctx: any) {
  let failOnce = true
  ctx.provide("session.projection", {
    name: "failing-apply",
    version: 1,
    apply(state: any, ev: any) {
      if (ev.type === "boom" && failOnce) {
        failOnce = false
        throw new Error("apply boom")
      }
      const n = state && typeof state.n === "number" ? state.n : 0
      return { state: { n: n + 1 }, changed: true }
    },
  })
}`
	s := mountProjectionArtifact(t, "projection-failing-apply", src)
	if _, err := s.Append(session.Event{Type: "boom"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Project("failing-apply"); err == nil || !strings.Contains(err.Error(), "apply boom") {
		t.Fatalf("apply 失败应返回错误,实际 %v", err)
	}
	v, err := s.Project("failing-apply")
	if err != nil {
		t.Fatalf("重试应成功: %v", err)
	}
	state, ok := v.(interface{ State() any }).State().(map[string]any)
	if !ok || state["n"] != float64(1) {
		t.Fatalf("重试后应包含失败的事件(状态应为 n=1): %T %+v", v, v)
	}
	if _, err := s.Append(session.Event{Type: "ok"}); err != nil {
		t.Fatal(err)
	}
	v, err = s.Project("failing-apply")
	if err != nil {
		t.Fatal(err)
	}
	if n := v.(interface{ State() any }).State().(map[string]any)["n"]; n != float64(2) {
		t.Fatalf("增量投影不符: %v", n)
	}
}

// TestTSProjectionViewErrorPropagates 守住 tokenCount/compactedToSeq 失败不静默变 0:
// Project 必须把 View 阶段的错误带出来。
func TestTSProjectionViewErrorPropagates(t *testing.T) {
	src := `
export function apply(ctx: any) {
  ctx.provide("session.projection", {
    name: "failing-view",
    version: 1,
    apply(state: any, ev: any) {
      const n = state && typeof state.n === "number" ? state.n : 0
      return { state: { n: n + 1 }, changed: true }
    },
    tokenCount(state: any) {
      const n = state && typeof state.n === "number" ? state.n : 0
      if (n === 1) throw new Error("token boom")
      return n * 10
    },
  })
}`
	s := mountProjectionArtifact(t, "projection-failing-view", src)
	if _, err := s.Append(session.Event{Type: "one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Project("failing-view"); err == nil || !strings.Contains(err.Error(), "token boom") {
		t.Fatalf("tokenCount 失败应返回错误,实际 %v", err)
	}
	if _, err := s.Append(session.Event{Type: "two"}); err != nil {
		t.Fatal(err)
	}
	v, err := s.Project("failing-view")
	if err != nil {
		t.Fatalf("状态恢复后应可读取视图: %v", err)
	}
	tv, ok := v.(interface{ TokenCount() int })
	if !ok {
		t.Fatalf("视图缺少 TokenCount: %T", v)
	}
	if got := tv.TokenCount(); got != 20 {
		t.Fatalf("TokenCount 应由状态缓存得到 20,实际 %d", got)
	}
}
