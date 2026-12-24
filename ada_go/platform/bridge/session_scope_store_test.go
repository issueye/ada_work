package bridge_test

// ctx.sessionStore:会话级 KV。
//   - 不同会话互相隔离(A 写的键在 B 里读不到);
//   - 全局 ctx.store 仍跨会话共享(两者不是同一份);
//   - 没有会话上下文时明确报错,不静默落到全局 store。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strconv"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type sessionStoreResult struct {
	SID     string  `json:"sid"`
	Scoped  any     `json:"scoped"`
	Keys    any     `json:"keys"`
	GlobalN float64 `json:"globalN"`
	ReadErr string  `json:"readErr"`
}

// mountSessionStore 挂一个只暴露 probe 工具的 TS 插件。
func mountSessionStore(t *testing.T) (*kernaltest.App, *seamtools.Registry, *session.Registry, *bridge.Plugin) {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(p contract.Plugin) {
		t.Helper()
		if _, err := mountPlugin(t, app, p, contract.NewConfig(nil)); err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
	}
	mount(session.Plugin())
	mount(memory.Plugin())
	mount(seamtools.Plugin())

	src := `
import { current } from "ada:session"
type Ctx = {
  tool: (spec: any, handler: (args: any) => any) => void
  store: { get: (k: string) => any; set: (k: string, v: unknown) => void }
  sessionStore: { get: (k: string) => any; set: (k: string, v: unknown) => void; list: (p?: string) => any }
}
export function apply(ctx: Ctx) {
  ctx.tool({ name: "probe", summary: "session store probe", input: { type: "object", properties: {} } }, (args: any) => {
    const cur = current()
    const sid = cur ? String(cur.id) : ""
    let readErr = ""
    let scoped: any = null
    let keys: any = null
    try {
      scoped = ctx.sessionStore.get(String(args.key))
      if (args.write !== undefined) ctx.sessionStore.set(String(args.key), args.write)
      keys = ctx.sessionStore.list()
    } catch (err) {
      readErr = String(err instanceof Error ? err.message : err)
    }
    const n = Number(ctx.store.get("globalN") || 0) + 1
    ctx.store.set("globalN", n)
    return JSON.stringify({ sid, scoped, readErr, globalN: n, keys })
  })
}`
	p, err := bridge.New(bridge.Options{Name: "session-store-probe", Artifact: buildArtifact(t, map[string]string{"plugin.ts": src}), HostAllow: []string{"session"}})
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
	reg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := contract.Service[*session.Registry](app.Root(), "session")
	if err != nil {
		t.Fatal(err)
	}
	return app, reg, sessions, p
}

func callProbe(t *testing.T, reg *seamtools.Registry, sess session.Session, args map[string]any) sessionStoreResult {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if sess != nil {
		ctx = session.WithSession(ctx, sess)
	}
	res, err := reg.Invoke(ctx, seamtools.CallInfo{Name: "probe", SessionID: sessID(sess), Args: raw})
	if err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if res.Status != seamtools.StatusOK || len(res.Content) == 0 {
		t.Fatalf("工具结果不符: %+v", res)
	}
	var out sessionStoreResult
	if err := json.Unmarshal([]byte(res.Content[0].Text), &out); err != nil {
		t.Fatalf("结果不是 JSON: %v(%s)", err, res.Content[0].Text)
	}
	return out
}

func sessID(s session.Session) string {
	if s == nil {
		return ""
	}
	return s.ID()
}

func TestSessionStoreIsolatedPerSession(t *testing.T) {
	_, reg, sessions, _ := mountSessionStore(t)
	a, err := sessions.Open(context.Background(), "", session.Meta{Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := sessions.Open(context.Background(), "", session.Meta{Title: "b"})
	if err != nil {
		t.Fatal(err)
	}

	// A 会话写入;A 自己读得到。
	got := callProbe(t, reg, a, map[string]any{"key": "step", "write": "a-step-1"})
	if got.SID != a.ID() || got.ReadErr != "" {
		t.Fatalf("A 会话读失败: %+v", got)
	}
	if got.GlobalN != 1 {
		t.Fatalf("全局 store 计数应为 1: %+v", got)
	}
	// 再读一次,值应还在(A 的作用域未串到别处)。
	got = callProbe(t, reg, a, map[string]any{"key": "step"})
	if got.Scoped != "a-step-1" {
		t.Fatalf("A 会话自己的值丢了: %+v", got)
	}

	// B 会话读同一键:必须读不到(隔离);全局 store 仍是共享的(计数=3)。
	got = callProbe(t, reg, b, map[string]any{"key": "step"})
	if got.Scoped != nil {
		t.Fatalf("B 会话不应看到 A 的会话级值: %+v", got)
	}
	if got.GlobalN != 3 {
		t.Fatalf("全局 ctx.store 应跨会话共享,实际 %+v", got)
	}

	// B 写自己的值,不影响 A。
	callProbe(t, reg, b, map[string]any{"key": "step", "write": "b-step-1"})
	got = callProbe(t, reg, a, map[string]any{"key": "step"})
	if got.Scoped != "a-step-1" {
		t.Fatalf("B 的写入串到了 A: %+v", got)
	}
}

func TestSessionStoreRequiresSession(t *testing.T) {
	_, reg, _, _ := mountSessionStore(t)
	// 没有会话上下文:读会报错,而不是回落到全局 store。
	got := callProbe(t, reg, nil, map[string]any{"key": "step"})
	if !strings.Contains(got.ReadErr, "sessionStore") {
		t.Fatalf("无会话上下文应报错: %+v", got)
	}
	if got.Scoped != nil {
		t.Fatalf("无会话上下文不应读到值: %+v", got)
	}
}

// TestSessionStoreScopesBounded 守住 LRU:作用域数超过上限时最久未用的被淘汰,
// 而不是无限增长。
func TestSessionStoreScopesBounded(t *testing.T) {
	_, reg, sessions, _ := mountSessionStore(t)
	// maxSessionScopes=64:开 70 个会话各写 1 个键后,最早的作用域应被 LRU 淘汰,
	// 最近的作用域仍可读到自己的值。这是可观测的淘汰行为,不依赖内部计数器。
	const scopes = 70
	var first, last session.Session
	for i := 0; i < scopes; i++ {
		s, err := sessions.Open(context.Background(), "", session.Meta{Title: "scope"})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = s
		}
		last = s
		callProbe(t, reg, s, map[string]any{"key": "k", "write": "v" + strconv.Itoa(i)})
	}
	if got := callProbe(t, reg, last, map[string]any{"key": "k"}); got.Scoped != "v"+strconv.Itoa(scopes-1) {
		t.Fatalf("最近的作用域应保留自己的值: %+v", got)
	}
	if got := callProbe(t, reg, first, map[string]any{"key": "k"}); got.Scoped != nil {
		t.Fatalf("最早的作用域应被 LRU 淘汰: %+v", got)
	}
}
