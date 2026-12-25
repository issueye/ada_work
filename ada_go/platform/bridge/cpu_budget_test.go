package bridge_test

// TS 插件的 CPU 硬限额:工具死循环被看门狗截断(不是等工具墙钟超时),
// 错误明示 CPU 预算,运行时作废后经既有 OnBroken 路径自动重载恢复。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestBridgeCPUBudgetKillsSpinningTool(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-tools", nil)
	src := `
export function apply(ctx: any) {
  ctx.tool({
    name: "spin", summary: "spin", timeoutMs: 30000,
    input: { type: "object", properties: {} },
  }, () => { let x = 0; for (;;) { x++; } return x })
  ctx.tool({ name: "ping", summary: "ping", input: { type: "object", properties: {} } }, () => "pong")
}`
	p, err := bridge.New(bridge.Options{
		Name:      "cpu-probe",
		Artifact:  buildArtifact(t, map[string]string{"plugin.ts": src}),
		CPUBudget: 200 * time.Millisecond,
	})
	kernaltest.NoErr(t, err)
	mountReadyOK(t, app, p, nil)
	reg := kernaltest.Service[*tools.Registry](t, app, "tools")

	start := time.Now()
	res, _ := reg.Invoke(context.Background(), tools.CallInfo{Name: "spin"})
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("死循环工具截断太慢: %s(%+v)", elapsed, res)
	}
	if res.Status == tools.StatusOK || res.Status == tools.StatusTimeout {
		t.Fatalf("CPU 超限不应是 ok/timeout(墙钟未到): %+v", res)
	}
	text := ""
	for _, c := range res.Content {
		text += c.Text
	}
	if !strings.Contains(text, "CPU 预算超限") {
		t.Fatalf("工具结果应明示 CPU 预算超限: %+v", res)
	}

	// 运行时作废后自动重载:ping 应恢复,而不是永久 ErrBroken。
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got, ierr := reg.Invoke(context.Background(), tools.CallInfo{Name: "ping"})
		if ierr == nil && got.Status == tools.StatusOK && len(got.Content) == 1 && got.Content[0].Text == "pong" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("CPU 超限后应自动重载并恢复 ping;logs=%v", p.Logs())
}

// slowShell 模拟长命令:Run 睡一会儿才返回(等子进程,不烧 JS 的 CPU)。
type slowShell struct{ delay time.Duration }

func (s *slowShell) Run(ctx context.Context, _ seamshell.Command) (seamshell.Result, error) {
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return seamshell.Result{}, ctx.Err()
	}
	return seamshell.Result{Stdout: []byte("done"), ExitCode: 0}, nil
}
func (s *slowShell) Stream(ctx context.Context, cmd seamshell.Command, _ func(seamshell.Chunk) error) (seamshell.Result, error) {
	return s.Run(ctx, cmd)
}
func (s *slowShell) Env() seamshell.Env { return fakeEnv{} }
func (s *slowShell) Open(context.Context, seamshell.Command) (seamshell.Session, error) {
	return nil, seamshell.Denied("sandbox", "slowShell 没有会话实现")
}

// TestBridgeCPUBudgetSparesLongShellWait 批 O1 验收:预算 200ms、shell
// 等待 1.2s 必须存活——等待子进程不是忙碌。同步 dispatch 时代这条必死
// (事件循环被按住,探针跑不到,等待全额计入忙碌)。jobs.wait 同理。
func TestBridgeCPUBudgetSparesLongShellWait(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountReadyOK(t, app, seamshell.Plugin(), nil)
	mountBuiltinReadyOK(t, app, "seam-tools", nil)
	mountReadyOK(t, app, contract.Func("slow-shell", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		chain, err := contract.Service[*seamshell.Chain](ctx, "shell")
		if err != nil {
			return nil, err
		}
		return chain.Install(&slowShell{delay: 1200 * time.Millisecond})
	}).WithInject("shell"), nil)
	src := `
import { exec } from "ada:shell"
import { run, wait } from "ada:jobs"
export function apply(ctx: any) {
  ctx.tool({ name: "long_exec", summary: "long", timeoutMs: 30000, input: { type: "object", properties: {} } },
    async () => { const r = await exec("fake", [], "/workspace", { timeoutMs: 10000 }); return r.stdout })
  ctx.tool({ name: "long_wait", summary: "wait", timeoutMs: 30000, input: { type: "object", properties: {} } },
    async () => { const j = run({ command: "fake" }); const done = await wait(j.id, 10000); return done.status })
}`
	p, err := bridge.New(bridge.Options{
		Name:      "cpu-shell-probe",
		Artifact:  buildArtifact(t, map[string]string{"plugin.ts": src}),
		HostAllow: []string{"shell", "jobs"},
		Inject:    contract.Inject{Names: []string{"tools", "shell"}},
		CPUBudget: 200 * time.Millisecond,
	})
	kernaltest.NoErr(t, err)
	mountReadyOK(t, app, p, nil)
	reg := kernaltest.Service[*tools.Registry](t, app, "tools")
	for _, name := range []string{"long_exec", "long_wait"} {
		start := time.Now()
		res, ierr := reg.Invoke(context.Background(), tools.CallInfo{Name: name, SessionID: "cpu-probe-session"})
		if ierr != nil || res.Status != tools.StatusOK {
			t.Fatalf("%s 长等待不应被 CPU 预算误杀: %+v %v", name, res, ierr)
		}
		if elapsed := time.Since(start); elapsed < time.Second {
			t.Fatalf("%s 应真等了约 1.2s,实际 %s(结果 %+v)", name, elapsed, res)
		}
	}
}
