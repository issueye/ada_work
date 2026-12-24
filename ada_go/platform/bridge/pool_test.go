package bridge_test

// runtime.pool(worker 槽位):pool>1 时同一个插件的多个工具调用应真正并行,
// 每个 slot 有独立的 JS 全局(模块级状态不共享);pool=1 保持原有串行语义。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

const poolProbeSrc = `
type Ctx = {
  tool: (spec: any, handler: (args: any) => any) => void
  store: { get: (k: string) => unknown; set: (k: string, v: unknown) => void }
}
let calls = 0
export function apply(ctx: Ctx) {
  ctx.tool({ name: "pool_slow", summary: "sleep a bit", input: { type: "object", properties: { ms: { type: "integer" } } } },
    async (args: any) => {
      calls += 1
      const mine = calls
      const ms = Number(args && args.ms) || 10
      await new Promise((resolve: any) => setTimeout(resolve, ms))
      return JSON.stringify({ mine, calls })
    })
  ctx.tool({ name: "pool_ping", input: { type: "object", properties: {} } }, () => "pong")
}`

func mountPoolProbe(t *testing.T, pool int) *seamtools.Registry {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	p, err := bridge.New(bridge.Options{Name: "pool-probe", Artifact: buildArtifact(t, map[string]string{"plugin.ts": poolProbeSrc}), Pool: pool})
	if err != nil {
		t.Fatalf("构造 bridge 失败: %v", err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("未就绪: %v", err)
	}
	reg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func invokePoolTool(t *testing.T, reg *seamtools.Registry, name string, args any) (string, string) {
	t.Helper()
	body, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: name, Args: body})
	if err != nil {
		t.Fatalf("调用 %s 失败: %v", name, err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("工具 %s 无内容: %+v", name, res)
	}
	return res.Content[0].Text, string(res.Status)
}

// TestPoolParallelToolCalls: pool=2 时两个 300ms 的调用应重叠完成(~300ms 而不是 600ms)。
func TestPoolParallelToolCalls(t *testing.T) {
	reg := mountPoolProbe(t, 2)
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			text, status := invokePoolTool(t, reg, "pool_slow", map[string]any{"ms": 300})
			if status != string(seamtools.StatusOK) {
				t.Errorf("pool_slow 失败: %s %s", status, text)
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	if elapsed > 520*time.Millisecond {
		t.Fatalf("pool=2 的两个 300ms 调用应并行完成,实际耗时 %v(串行会是 ~600ms)", elapsed)
	}
}

// TestPoolSlotsHaveSeparateGlobals: 轮询派发让两个 slot 各自的模块级计数独立增长。
func TestPoolSlotsHaveSeparateGlobals(t *testing.T) {
	reg := mountPoolProbe(t, 2)
	mine := make([]int, 0, 4)
	for i := 0; i < 4; i++ {
		text, status := invokePoolTool(t, reg, "pool_slow", map[string]any{"ms": 1})
		if status != string(seamtools.StatusOK) {
			t.Fatalf("pool_slow 失败: %s %s", status, text)
		}
		var out struct {
			Mine int `json:"mine"`
		}
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("结果不是 JSON: %v(%s)", err, text)
		}
		mine = append(mine, out.Mine)
	}
	// 轮询: slot0,slot1,slot0,slot1 → 每个 slot 自己的计数 1,1,2,2
	for i, want := range []int{1, 1, 2, 2} {
		if mine[i] != want {
			t.Fatalf("各 slot 应有独立的 JS 全局(计数应为 1,1,2,2),实际 %v", mine)
		}
	}
	// 普通工具也经由 pool 分派可用。
	if text, status := invokePoolTool(t, reg, "pool_ping", map[string]any{}); status != string(seamtools.StatusOK) || text != "pong" {
		t.Fatalf("pool_ping 应可用: %s %s", status, text)
	}
}

// TestPoolSlotToolSetMismatchFails: 各 slot 注册的工具集合不一致时装配应失败,不能悄悄少注册。
func TestPoolSlotToolSetMismatchFails(t *testing.T) {
	src := `
export function apply(ctx: any) {
  const seen = ctx.store.get("applied") === true
  ctx.store.set("applied", true)
  ctx.tool({ name: "a", input: { type: "object", properties: {} } }, () => "a")
  if (!seen) {
    ctx.tool({ name: "only_first", input: { type: "object", properties: {} } }, () => "x")
  }
}`
	app := kernaltest.New(kernaltest.Options{})
	defer func() { _ = app.Stop(context.Background()) }()
	mountBuiltin(t, app, "seam-tools", nil)
	p, err := bridge.New(bridge.Options{Name: "pool-mismatch", Artifact: buildArtifact(t, map[string]string{"plugin.ts": src}), Pool: 2})
	if err != nil {
		t.Fatal(err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载调用本身应成功(错误在 Ready 暴露): %v", err)
	}
	if err := f.Ready(context.Background()); err == nil {
		t.Fatal("pool 槽位工具集不一致时装配应失败")
	}
}

// TestPoolParallelWaterfallCalls 守住池化插件的 waterfall 也分派到各槽位:
// 下游屏障要等两路都进入后才放行;若 waterfall 仍固定排在 slot 0,第二路进不去,
// 第一路会在屏障处等到监听器超时。
func TestPoolParallelWaterfallCalls(t *testing.T) {
	const src = `
type Ctx = {
  waterfall: (event: string, handler: (input: any, next: (v: any) => any) => any, priority?: number) => void
}
export function apply(ctx: Ctx) {
  ctx.waterfall("pool/probe", (input: any, next: any) => next(Number(input) + 1), 10)
}`
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	p, err := bridge.New(bridge.Options{Name: "pool-waterfall", Artifact: buildArtifact(t, map[string]string{"plugin.ts": src}), Pool: 2})
	if err != nil {
		t.Fatalf("构造 bridge 失败: %v", err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("未就绪: %v", err)
	}

	arrived := make(chan int, 2)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	app.Root().OnWaterfall("pool/probe", func(ctx context.Context, _ contract.Context, in any, next contract.Next) (any, error) {
		arrived <- int(toInt(in))
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return next(in)
	}, contract.WithTimeout(15*time.Second))

	type outcome struct {
		got any
		err error
	}
	out := make(chan outcome, 2)
	for _, input := range []int{1, 2} {
		go func(input int) {
			got, werr := app.Root().Waterfall(context.Background(), "pool/probe", input)
			out <- outcome{got: got, err: werr}
		}(input)
	}
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	seen := map[int]bool{}
	for len(seen) < 2 {
		select {
		case v := <-arrived:
			seen[v] = true
		case <-deadline.C:
			t.Fatalf("两路 waterfall 未并行进入各槽位:已到达 %v", seen)
		}
	}
	unblock()
	got := map[int64]bool{}
	for i := 0; i < 2; i++ {
		select {
		case r := <-out:
			if r.err != nil {
				t.Fatalf("池化 waterfall 调用失败: %v", r.err)
			}
			got[toInt(r.got)] = true
		case <-time.After(10 * time.Second):
			t.Fatal("池化 waterfall 未返回结果")
		}
	}
	if !got[2] || !got[3] {
		t.Fatalf("两路 waterfall 结果应为 2 与 3,实际 %v", got)
	}
}
