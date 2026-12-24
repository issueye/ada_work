package jsrt_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/jsrt"
)

// cpuRuntime 装配一个带 CPU 预算的运行时;budget 故意给小,测试才不用真烧 30s。
func cpuRuntime(t *testing.T, src string, mode jsrt.LoopMode, budget time.Duration) *jsrt.Runtime {
	t.Helper()
	art, err := compile.Build("cpu", "plugin.ts", map[string]string{"plugin.ts": src}, compile.Options{})
	if err != nil {
		t.Fatalf("构建 Artifact 失败: %v", err)
	}
	rt, err := jsrt.New(context.Background(), jsrt.Options{
		Artifact: art,
		Mode:     mode,
		Limits:   jsrt.Limits{CPUBudget: budget},
	})
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	return rt
}

// TestCPUBudgetKillsBusyLoop 守住件二的核心:纯 CPU 死循环被看门狗截断,
// 错误可 errors.Is 区分于墙钟超时,且截断发生在预算量级而不是等调用方取消。
func TestCPUBudgetKillsBusyLoop(t *testing.T) {
	for _, mode := range []jsrt.LoopMode{jsrt.LoopScoped, jsrt.LoopResident} {
		rt := cpuRuntime(t, `
export function spin(): number { let x = 0; for (;;) { x++; } return x; }
`, mode, 200*time.Millisecond)
		start := time.Now()
		// ctx 不给期限:能返回只能是看门狗动的手,不是墙钟超时。
		_, err := rt.Call(context.Background(), "spin")
		elapsed := time.Since(start)
		if !errors.Is(err, jsrt.ErrCPUBudgetExceeded) {
			t.Fatalf("mode=%v 应返回 ErrCPUBudgetExceeded,实际 %v", mode, err)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("mode=%v CPU 超限不应伪装成墙钟超时: %v", mode, err)
		}
		if elapsed > 5*time.Second {
			t.Fatalf("mode=%v 截断太慢: %s", mode, elapsed)
		}
		// 超限后运行时作废:后续调用明示失败,不静默复用半执行状态。
		if _, err := rt.Call(context.Background(), "spin"); err == nil {
			t.Fatalf("mode=%v 超限后调用应失败", mode)
		}
	}
}

// TestCPUBudgetSparesLongAwait 守住不误杀:等待型长任务墙钟远超预算,
// 但忙碌时间几乎为零,必须正常完成。这是 CPU 预算与 --timeout 的分工。
func TestCPUBudgetSparesLongAwait(t *testing.T) {
	for _, mode := range []jsrt.LoopMode{jsrt.LoopScoped, jsrt.LoopResident} {
		rt := cpuRuntime(t, `
export async function nap(): Promise<string> {
  await new Promise((r) => setTimeout(r, 600));
  await new Promise((r) => setTimeout(r, 600));
  return "醒了";
}
`, mode, 200*time.Millisecond)
		got, err := rt.Call(context.Background(), "nap")
		if err != nil {
			t.Fatalf("mode=%v 长等待不应被 CPU 预算误杀: %v", mode, err)
		}
		if got != "醒了" {
			t.Fatalf("mode=%v 返回值不符: %v", mode, got)
		}
	}
}

// TestCPUBudgetCountsChunkedCompute 守住累计语义:分片计算每片都让出循环,
// 单片不超预算,但单次调用总忙碌超预算仍要截断(不是只看连续忙碌)。
func TestCPUBudgetCountsChunkedCompute(t *testing.T) {
	rt := cpuRuntime(t, `
export async function grind(): Promise<number> {
  let x = 0;
  for (let round = 0; round < 1000; round++) {
    const until = Date.now() + 30;
    while (Date.now() < until) { x++; }
    await new Promise((r) => setTimeout(r, 1));
  }
  return x;
}
`, jsrt.LoopResident, 200*time.Millisecond)
	start := time.Now()
	_, err := rt.Call(context.Background(), "grind")
	if !errors.Is(err, jsrt.ErrCPUBudgetExceeded) {
		t.Fatalf("分片累计超预算应被截断,实际 %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("截断太慢: %s", elapsed)
	}
}

// TestCPUBudgetKillsTopLevel 守住启动期:模块顶层死循环在 New 阶段就被截断,
// 不等启动墙钟超时(这里 StartupTimeout 故意给得比预算大得多)。
func TestCPUBudgetKillsTopLevel(t *testing.T) {
	for _, mode := range []jsrt.LoopMode{jsrt.LoopScoped, jsrt.LoopResident} {
		art, err := compile.Build("cpu-top", "plugin.ts", map[string]string{
			"plugin.ts": `let x = 0; for (;;) { x++; }
export function noop(): number { return x; }
`,
		}, compile.Options{})
		if err != nil {
			t.Fatalf("构建 Artifact 失败: %v", err)
		}
		start := time.Now()
		_, err = jsrt.New(context.Background(), jsrt.Options{
			Artifact: art,
			Mode:     mode,
			Limits:   jsrt.Limits{CPUBudget: 200 * time.Millisecond, StartupTimeout: 30 * time.Second},
		})
		if !errors.Is(err, jsrt.ErrCPUBudgetExceeded) {
			t.Fatalf("mode=%v 顶层死循环应返回 ErrCPUBudgetExceeded,实际 %v", mode, err)
		}
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Fatalf("mode=%v 启动截断太慢: %s", mode, elapsed)
		}
	}
}

// TestCPUBudgetKillsBackgroundTimer 守住 Resident 后台:没有在途调用时,
// setInterval 回调里的死循环按连续忙碌截断,并经 OnEvent/Wait 明示,不假活。
func TestCPUBudgetKillsBackgroundTimer(t *testing.T) {
	art, err := compile.Build("cpu-bg", "plugin.ts", map[string]string{
		"plugin.ts": `
export function arm(): void {
  setInterval(() => { let x = 0; for (;;) { x++; } }, 10);
}
`,
	}, compile.Options{})
	if err != nil {
		t.Fatalf("构建 Artifact 失败: %v", err)
	}
	events := make(chan jsrt.Event, 4)
	rt, err := jsrt.New(context.Background(), jsrt.Options{
		Artifact: art,
		Mode:     jsrt.LoopResident,
		Limits:   jsrt.Limits{CPUBudget: 200 * time.Millisecond},
		OnEvent:  func(ev jsrt.Event) { events <- ev },
	})
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	if _, err := rt.Call(context.Background(), "arm"); err != nil {
		t.Fatalf("arm 失败: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rt.Wait(ctx); !errors.Is(err, jsrt.ErrCPUBudgetExceeded) {
		t.Fatalf("Wait 应返回 ErrCPUBudgetExceeded,实际 %v", err)
	}
	select {
	case ev := <-events:
		if ev.Kind != "cpu_budget_exceeded" || !errors.Is(ev.Err, jsrt.ErrCPUBudgetExceeded) {
			t.Fatalf("事件不符: %+v", ev)
		}
	default:
		t.Fatal("CPU 超限必须发事件,不能静默")
	}
}

// TestCPUBudgetZeroMeansUnlimited 守住零值语义:jsrt 层零值不限,
// 默认值由宿主给——短忙碌在零预算下正常完成(不真跑死循环,那会挂测试)。
func TestCPUBudgetZeroMeansUnlimited(t *testing.T) {
	rt := cpuRuntime(t, `
export function work(): number {
  let x = 0;
  const until = Date.now() + 300;
  while (Date.now() < until) { x++; }
  return x;
}
`, jsrt.LoopScoped, 0)
	got, err := rt.Call(context.Background(), "work")
	if err != nil {
		t.Fatalf("零预算不应截断: %v", err)
	}
	if asInt(t, got) <= 0 {
		t.Fatalf("返回值不符: %v", got)
	}
}
