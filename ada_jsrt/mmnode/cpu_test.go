package mmnode_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/ipc"
	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/mmnode"
)

// TestCPUBudgetExitCode 守住 CPU 超限的退出码是 125 而不是 124/1:
// --timeout(墙钟)与 --cpu-budget(忙碌)是两种死法,shell/CI 靠码区分。
func TestCPUBudgetExitCode(t *testing.T) {
	root := writeTree(t, map[string]string{
		"script.ts": `
export function main(): void { let x = 0; for (;;) { x++; } }
`,
	})
	start := time.Now()
	res, err := mmnode.Run(context.Background(), mmnode.Options{
		Root: root, Entry: "script.ts",
		Limits: jsrt.Limits{CPUBudget: 200 * time.Millisecond},
	})
	if !errors.Is(err, jsrt.ErrCPUBudgetExceeded) {
		t.Fatalf("应返回 ErrCPUBudgetExceeded,实际 %v", err)
	}
	if res.ExitCode != mmnode.ExitCPUBudget {
		t.Fatalf("退出码应为 %d,实际 %d(%v)", mmnode.ExitCPUBudget, res.ExitCode, err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("截断太慢: %s", elapsed)
	}
}

// TestCPUBudgetSparesLongSleep 守住不误杀:mmnode 程序等待远超 CPU 预算
// 的墙钟时间(长任务的常态)必须正常结束;只有忙碌才计入预算。
func TestCPUBudgetSparesLongSleep(t *testing.T) {
	res := runScript(t, `
export async function main(): Promise<number> {
  await new Promise((r) => setTimeout(r, 700));
  return 7;
}
`, mmnode.Options{Limits: jsrt.Limits{CPUBudget: 200 * time.Millisecond}})
	if res.ExitCode != 7 {
		t.Fatalf("长等待不应被误杀,退出码应为 7,实际 %d(%v)", res.ExitCode, res.Err)
	}
}

// TestCPUBudgetOptOut 守住逃生口:CPUBudget 负值( CLI --cpu-budget 0 的
// 翻译)表示不限,长计算脚本能跑完;零值则取默认 30s 而不是不限。
func TestCPUBudgetOptOut(t *testing.T) {
	res := runScript(t, `
export function main(): number {
  let x = 0;
  const until = Date.now() + 400;
  while (Date.now() < until) { x++; }
  return x > 0 ? 3 : 1;
}
`, mmnode.Options{Limits: jsrt.Limits{CPUBudget: -1}})
	if res.ExitCode != 3 {
		t.Fatalf("显式不限不应截断,退出码应为 3,实际 %d(%v)", res.ExitCode, res.Err)
	}
	if mmnode.DefaultCPUBudget != 30*time.Second {
		t.Fatalf("默认 CPU 预算应为 30s,实际 %s", mmnode.DefaultCPUBudget)
	}
}

// TestServeCPUBudget 守住 serve 侧:handler 死循环被子侧看门狗截断并回
// -32005(与 -32002 墙钟超时区分),随后子侧以 125 退出,不假活。
func TestServeCPUBudget(t *testing.T) {
	root := writeWorker(t, `
import { handle, ready } from "mmnode:ipc";

export function setup() {
  handle("spin", () => { let x = 0; for (;;) { x++; } });
  handle("ping", () => ({ ok: true }));
  ready();
}
`)
	w, err := mmnode.Serve(context.Background(), "worker.ts", mmnode.ServeOptions{
		Root:    root,
		Timeout: 10 * time.Second, // 墙钟给足:能返回只能是 CPU 看门狗
		Limits:  jsrt.Limits{CPUBudget: 200 * time.Millisecond},
	})
	if err != nil {
		t.Fatalf("Serve 失败: %v", err)
	}
	t.Cleanup(func() { _ = w.Close(context.Background()) })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	err = w.Call(ctx, "spin", nil, nil)
	var rerr *ipc.Error
	if !errors.As(err, &rerr) || rerr.Code != ipc.CodeCPUBudget {
		t.Fatalf("CPU 超限应回 %d: %v", ipc.CodeCPUBudget, err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("截断太慢: %s", elapsed)
	}
	// worker 已作废并退出:Close 应拿到退出码 125,而不是假活或含糊的 EOF。
	var exitErr *mmnode.ExitError
	if err := w.Close(context.Background()); !errors.As(err, &exitErr) || exitErr.Code != mmnode.ExitCPUBudget {
		t.Fatalf("子侧应以 %d 退出: %v", mmnode.ExitCPUBudget, err)
	}
}

// TestCPUBudgetKeepAliveBackground 守住常驻后台:main 已结算、靠
// setInterval 死循环烧 CPU 时,进程以 125 退出而不是假活等信号。
func TestCPUBudgetKeepAliveBackground(t *testing.T) {
	res := runScript(t, `
export function main(): void {
  setInterval(() => { let x = 0; for (;;) { x++; } }, 10);
}
`, mmnode.Options{
		KeepAlive: true,
		Limits:    jsrt.Limits{CPUBudget: 200 * time.Millisecond},
	})
	if res.ExitCode != mmnode.ExitCPUBudget {
		t.Fatalf("后台死循环退出码应为 %d,实际 %d(%v)", mmnode.ExitCPUBudget, res.ExitCode, res.Err)
	}
}
