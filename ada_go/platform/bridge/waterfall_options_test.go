package bridge_test

// ctx.waterfall 的监听器分类与超时选项:
//   - 缺省 mandatory:worker 正忙时不得跳过策略/门禁监听器;
//   - 显式 best-effort:worker 正忙时可以跳过;
//   - timeoutMs:覆盖 kernel 默认 2s 监听器上限。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func mountWaterfallProbe(t *testing.T) (*kernaltest.App, *tools.Registry, *bridge.Plugin) {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	src := `
export function apply(ctx: any) {
  ctx.tool({ name: "hold", summary: "hold the worker", input: { type: "object", properties: {} } }, async () => {
    ctx.emit("probe/started", {})
    await new Promise((resolve: any) => setTimeout(resolve, 600))
    return "held"
  })
  ctx.waterfall("probe/default", (input: any, next: any) => next(String(input) + ":default"))
  ctx.waterfall("probe/best", (input: any, next: any) => next(String(input) + ":best"), { priority: 10, mode: "best-effort" })
  ctx.waterfall("probe/timeout", (input: any, next: any) => {
    const end = Date.now() + 300
    while (Date.now() < end) {}
    return next(input)
  }, { timeoutMs: 60 })
}`
	p, err := bridge.New(bridge.Options{Name: "waterfall-probe", Artifact: buildArtifact(t, map[string]string{"plugin.ts": src})})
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
	reg, err := contract.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	return app, reg, p
}

func TestWaterfallMandatoryNotSkippedWhileBusy(t *testing.T) {
	app, reg, probe := mountWaterfallProbe(t)
	started := make(chan struct{}, 1)
	app.Root().On("probe/started", func(context.Context, contract.Context, []any) (any, error) {
		started <- struct{}{}
		return nil, nil
	})
	done := make(chan error, 1)
	go func() {
		res, err := reg.Invoke(context.Background(), tools.CallInfo{Name: "hold"})
		if err == nil && res.Status != tools.StatusOK {
			err = &toolStatusError{res: res}
		}
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("工具 handler 没有开始(worker 未占住)")
	}

	// best-effort 在 worker 忙时直接放行,并且不应等待工具结束。
	start := time.Now()
	best, err := app.Root().Waterfall(context.Background(), "probe/best", "x")
	if err != nil || best != "x" || time.Since(start) > 300*time.Millisecond {
		t.Fatalf("best-effort 应被跳过并立即原样返回: out=%v err=%v after=%v", best, err, time.Since(start))
	}

	// 缺省 mandatory:即使 worker 正忙也要排队等它空闲后执行,不能静默 next。
	mandatory := make(chan struct {
		out any
		err error
	}, 1)
	go func() {
		out, err := app.Root().Waterfall(context.Background(), "probe/default", "x")
		mandatory <- struct {
			out any
			err error
		}{out, err}
	}()
	select {
	case got := <-mandatory:
		if got.err != nil || got.out != "x:default" {
			t.Fatalf("mandatory 监听器应执行并改写结果,实际 out=%v err=%v", got.out, got.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("mandatory waterfall 超时未返回")
	}
	if err := <-done; err != nil {
		t.Fatalf("工具执行失败: %v", err)
	}
	stats := probe.TSStats()
	if stats.ToolCalls != 1 || stats.WaterfallCalls < 2 || stats.WaterfallSkipped != 1 {
		t.Fatalf("bridge 运行计数不符: %+v", stats)
	}
}

type toolStatusError struct{ res tools.Result }

func (e *toolStatusError) Error() string { return "tool status " + string(e.res.Status) }

func TestWaterfallTimeoutOptionOverridesDefault(t *testing.T) {
	app, _, probe := mountWaterfallProbe(t)
	start := time.Now()
	_, err := app.Root().Waterfall(context.Background(), "probe/timeout", "x")
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("timeoutMs=60 应触发超时,实际 err=%v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("timeoutMs 选项未生效,等待了 %v(默认上限 2s)", d)
	}
	// 超时由 kernel 外层闸门返回;bridge 的 listener 回调在中断宽限内收尾后才记账。
	deadline := time.Now().Add(time.Second)
	for {
		stats := probe.TSStats()
		if stats.WaterfallTimeouts >= 1 && stats.WaterfallErrors >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("超时计数应递增: %+v", stats)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
