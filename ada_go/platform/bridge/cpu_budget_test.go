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
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestBridgeCPUBudgetKillsSpinningTool(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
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
	if err != nil {
		t.Fatal(err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	reg, err := contract.Service[*tools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}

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
