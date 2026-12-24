package bridge_test

// session.projection 的 applyMany:一批待折叠事件走一次跨语言调用,
// 结果与逐条 apply 等价;失败时不推进游标。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_jsrt/jsrt"
)

const projectionBatchSrc = `
export function apply(ctx: any) {
  let singles = 0
  let batches = 0
  let lastBatch = 0
  let failNext = false
  const fold = (state: any) => {
    const n = state && typeof state.n === "number" ? state.n : 0
    return { n: n + 1 }
  }
  ctx.provide("session.projection", {
    name: "batch-count",
    version: 1,
    apply(state: any, _ev: any) {
      singles += 1
      return { state: fold(state), changed: true }
    },
    applyMany(state: any, events: any) {
      batches += 1
      lastBatch = Array.isArray(events) ? events.length : 0
      if (failNext) {
        failNext = false
        throw new Error("batch boom")
      }
      let cur = state
      for (let i = 0; i < lastBatch; i += 1) cur = fold(cur)
      return { state: cur, changed: lastBatch > 0 }
    },
    tokenCount(state: any) { return state && typeof state.n === "number" ? state.n : 0 },
  })
  ctx.provide("batch.probe", {
    stats() { return { singles, batches, lastBatch } },
    failNextBatch() { failNext = true },
  })
}`

// mountProjectionProbe 挂一个同时提供 session.projection 与计数服务的 TS 插件。
func mountProjectionProbe(t *testing.T) (*kernaltest.App, session.Session, *jsrt.Service) {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-session", nil)
	mountBuiltin(t, app, "session-memory", nil)

	p, err := bridge.New(bridge.Options{Name: "projection-batch", Artifact: buildArtifact(t, map[string]string{"plugin.ts": projectionBatchSrc})})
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
	s, err := reg.Open(context.Background(), "", session.Meta{Title: "batch"})
	if err != nil {
		t.Fatalf("开会话失败: %v", err)
	}
	raw, err := app.Root().Service("batch.probe")
	if err != nil {
		t.Fatalf("取计数服务失败: %v", err)
	}
	svc, ok := raw.(*jsrt.Service)
	if !ok {
		t.Fatalf("服务类型不对: %T", raw)
	}
	return app, s, svc
}

func projectionProbeStats(t *testing.T, svc *jsrt.Service) map[string]float64 {
	t.Helper()
	out, err := svc.Call(context.Background(), "stats")
	if err != nil {
		t.Fatalf("调用 stats 失败: %v", err)
	}
	body, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var stats map[string]float64
	if err := json.Unmarshal(body, &stats); err != nil {
		t.Fatalf("stats 不是对象: %v(%s)", err, body)
	}
	return stats
}

func TestProjectionApplyManyBatches(t *testing.T) {
	_, s, svc := mountProjectionProbe(t)
	for i := 0; i < 5; i++ {
		if _, err := s.Append(session.Event{Type: session.TypeTurnStart}); err != nil {
			t.Fatal(err)
		}
	}
	v, err := s.Project("batch-count")
	if err != nil {
		t.Fatalf("投影失败: %v", err)
	}
	tv, ok := v.(interface{ TokenCount() int })
	if !ok {
		t.Fatalf("视图缺少 TokenCount: %T", v)
	}
	if got := tv.TokenCount(); got != 5 {
		t.Fatalf("批量折叠应累计 5 条事件,实际 %d", got)
	}
	stats := projectionProbeStats(t, svc)
	if stats["batches"] != 1 || stats["lastBatch"] != 5 || stats["singles"] != 0 {
		t.Fatalf("5 条待折叠事件应走一次 applyMany,实际 %+v", stats)
	}

	// 只有 1 条新增事件时回落到逐条 apply:成批才有收益,单条不值得多一层。
	if _, err := s.Append(session.Event{Type: session.TypeTurnStart}); err != nil {
		t.Fatal(err)
	}
	v, err = s.Project("batch-count")
	if err != nil {
		t.Fatalf("增量投影失败: %v", err)
	}
	if got := v.(interface{ TokenCount() int }).TokenCount(); got != 6 {
		t.Fatalf("增量后应为 6,实际 %d", got)
	}
	stats = projectionProbeStats(t, svc)
	if stats["singles"] != 1 || stats["batches"] != 1 {
		t.Fatalf("单条增量应走逐条 apply,实际 %+v", stats)
	}
}

// TestProjectionApplyManyFailureDoesNotAdvance 守住失败语义:applyMany 失败时
// 游标不前进,下一次 Project 会重试同一批事件并成功。
func TestProjectionApplyManyFailureDoesNotAdvance(t *testing.T) {
	_, s, svc := mountProjectionProbe(t)
	if _, err := svc.Call(context.Background(), "failNextBatch"); err != nil {
		t.Fatalf("设置失败开关失败: %v", err)
	}
	if _, err := s.Append(
		session.Event{Type: session.TypeTurnStart},
		session.Event{Type: session.TypeTurnStart},
	); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Project("batch-count"); err == nil {
		t.Fatal("applyMany 失败应返回错误")
	}
	v, err := s.Project("batch-count")
	if err != nil {
		t.Fatalf("失败后应重试并成功: %v", err)
	}
	if got := v.(interface{ TokenCount() int }).TokenCount(); got != 2 {
		t.Fatalf("重试后应折叠 2 条事件,实际 %d", got)
	}
}
