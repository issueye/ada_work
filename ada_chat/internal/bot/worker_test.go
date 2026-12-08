package bot_test

// worker.go 的用例:桌面管理器管 mmnode worker —— 崩溃按退避重启、主动停止不重启
// (P3 验收的那一句「同一条用例断言两次」)。
//
// 用 inproc(进程内直连)跑 mmnode:测试不依赖 `mmnode` 二进制,但走的是同一套
// Worker/Serve 语义(握手、Call、Done、Close 的退出码)。
import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/bot"

	"github.com/issueye/ada_jsrt/mmnode"
)

// writeWorkerScript 写一个 worker 脚本并返回根目录。
func writeWorkerScript(t *testing.T, body string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "worker.ts"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// fastPolicy 是 20ms 起、最多 5 次的重启策略:测试要在毫秒级看到重启。
func fastPolicy() bot.WorkerPolicy {
	return bot.WorkerPolicy{Base: 20 * time.Millisecond, Max: 200 * time.Millisecond, Limit: 5, Window: time.Minute}
}

// waitState 等到 state 满足条件;超时即失败(测试里允许按时间轮询)。
func waitState(t *testing.T, m *bot.WorkerManager, what string, cond func(bot.WorkerState) bool) bot.WorkerState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st := m.State()
		if cond(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 %s 超时: %+v", what, st)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const workerScript = `
import process from "node:process";
import { handle, ready } from "mmnode:ipc";

export function setup() {
  handle("add", (params: { a: number; b: number }) => ({ sum: params.a + params.b }));
  handle("crash", () => {
    process.exit(3);
    return null;
  });
  ready();
}
`

// 1. 正常调用 + 主动停止:不重启。
func TestWorkerManagerCallAndStop(t *testing.T) {
	root := writeWorkerScript(t, workerScript)
	m := bot.NewWorkerManager(bot.WorkerSpec{
		Script: "worker.ts", Inproc: true, Policy: fastPolicy(),
		Options: mmnode.ServeOptions{Root: root, Timeout: 5 * time.Second},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := m.Start(ctx); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	if st := waitState(t, m, "worker 就绪", func(s bot.WorkerState) bool { return s.Running }); !st.Running {
		t.Fatalf("应处于运行: %+v", st)
	}

	var out struct {
		Sum int `json:"sum"`
	}
	if err := m.Call(ctx, "add", map[string]any{"a": 2, "b": 5}, &out); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if out.Sum != 7 {
		t.Fatalf("结果不对: %+v", out)
	}

	if err := m.Stop(ctx); err != nil {
		t.Fatalf("停止失败: %v", err)
	}
	st := waitState(t, m, "停止", func(s bot.WorkerState) bool { return !s.Running })
	if st.Attempts != 0 || st.Exhausted {
		t.Fatalf("主动停止不该记失败次数,也不该熔断: %+v", st)
	}
	// 再等一会儿确认真的没有重启。
	time.Sleep(100 * time.Millisecond)
	if st := m.State(); st.Attempts != 0 || st.Running {
		t.Fatalf("主动停止后不该重启: %+v", st)
	}
	if err := m.Call(ctx, "add", map[string]any{"a": 1, "b": 1}, nil); err == nil {
		t.Fatal("停止后调用应失败")
	}
}

// 2. 崩溃退出:按退避重启,重启后调用仍可用(同一条用例断言「崩溃 vs 停止」)。
func TestWorkerManagerRestartsAfterCrash(t *testing.T) {
	root := writeWorkerScript(t, workerScript)
	m := bot.NewWorkerManager(bot.WorkerSpec{
		Script: "worker.ts", Inproc: true, Policy: fastPolicy(),
		Options: mmnode.ServeOptions{Root: root, Timeout: 5 * time.Second},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := m.Start(ctx); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	waitState(t, m, "worker 就绪", func(s bot.WorkerState) bool { return s.Running })

	// crash 处理里 process.exit(3):响应可能先写回、进程随后结束(两种顺序都合法,
	// 因为 process.exit 是异步收尾),所以这里只看「失败被记录并排期」。
	_ = m.Call(ctx, "crash", nil, nil)
	st := waitState(t, m, "记录一次失败并排期", func(s bot.WorkerState) bool {
		return s.Attempts >= 1 && !s.NextAt.IsZero()
	})
	if st.Exhausted {
		t.Fatalf("第一次崩溃不该熔断: %+v", st)
	}

	// 重启之后(Attempts 已记 1)仍然能调用 —— 说明 manager 真的把 worker 换了新的。
	waitState(t, m, "重启后的 worker 就绪", func(s bot.WorkerState) bool { return s.Running })
	var out struct {
		Sum int `json:"sum"`
	}
	if err := m.Call(ctx, "add", map[string]any{"a": 3, "b": 4}, &out); err != nil {
		t.Fatalf("重启后调用失败: %v", err)
	}
	if out.Sum != 7 {
		t.Fatalf("重启后结果不对: %+v", out)
	}
	if err := m.Stop(ctx); err != nil {
		t.Fatalf("停止失败: %v", err)
	}
}

// 3. 连续崩溃到熔断上限:不再重启。
func TestWorkerManagerExhausts(t *testing.T) {
	root := writeWorkerScript(t, workerScript)
	policy := fastPolicy()
	policy.Limit = 2
	m := bot.NewWorkerManager(bot.WorkerSpec{
		Script: "worker.ts", Inproc: true, Policy: policy,
		Options: mmnode.ServeOptions{Root: root, Timeout: 5 * time.Second},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := m.Start(ctx); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	waitState(t, m, "worker 就绪", func(s bot.WorkerState) bool { return s.Running })
	for i := 0; i < policy.Limit; i++ {
		// 每次都要等到有 worker 在跑再崩;熔断后 Call 会失败,循环随之退出。
		waitState(t, m, "worker 就绪", func(s bot.WorkerState) bool { return s.Running })
		_ = m.Call(ctx, "crash", nil, nil)
		waitState(t, m, "记录崩溃", func(s bot.WorkerState) bool { return s.Attempts >= i+1 })
	}
	st := waitState(t, m, "熔断", func(s bot.WorkerState) bool { return s.Exhausted })
	if st.Running {
		t.Fatalf("熔断后不该还有 worker: %+v", st)
	}
	if err := m.Call(ctx, "add", map[string]any{"a": 1, "b": 2}, nil); err == nil {
		t.Fatal("熔断后调用应失败")
	}
}
