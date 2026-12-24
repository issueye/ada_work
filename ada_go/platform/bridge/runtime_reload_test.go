package bridge_test

// JS 运行时被标成 ErrBroken 后,bridge 应异步重载整个插件(runtime/工具/监听器),
// 而不是让所有后续调用一直返回 "jsrt: 运行时已损坏" 直到进程重启。
// 用一次忽略 ctx 的慢宿主调用把运行时拖过 interruptGrace(2s)来制造真实损坏。

import (
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type slowLLM struct{ delay time.Duration }

func (s *slowLLM) Name() string { return "slow" }
func (s *slowLLM) Version() int { return 1 }
func (s *slowLLM) Models(context.Context) ([]llm.ModelInfo, error) {
	return []llm.ModelInfo{{ID: "slow"}}, nil
}
func (s *slowLLM) Complete(context.Context, llm.Request) (llm.Response, error) {
	// 关键:忽略 ctx——模拟「JS 中断停不了正在跑的 Go 宿主调用」。
	time.Sleep(s.delay)
	return llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "ok"}}}}, nil
}
func (s *slowLLM) Stream(context.Context, llm.Request, func(llm.Delta) error) (llm.Response, error) {
	return llm.Response{}, fmt.Errorf("slowLLM 不支持 Stream")
}

func TestBridgeReloadsBrokenRuntime(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "seam-llm", nil)
	llmReg, err := contract.Service[*llm.Registry](app.Root(), "llm")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := llmReg.Register(&slowLLM{delay: 3 * time.Second}); err != nil {
		t.Fatal(err)
	}
	src := `
import { complete } from "ada:llm"
export function apply(ctx: any) {
  ctx.tool({
    name: "slow", summary: "slow host call", timeoutMs: 50,
    input: { type: "object", properties: {} },
  }, () => {
    complete([{ role: "user", content: [{ kind: "text", text: "hi" }] }], { model: "slow", maxTokens: 8 })
    return "done"
  })
  ctx.tool({ name: "ping", summary: "ping", input: { type: "object", properties: {} } }, () => "pong")
}`
	p, err := bridge.New(bridge.Options{Name: "reload-probe", Artifact: buildArtifact(t, map[string]string{"plugin.ts": src}), HostAllow: []string{"llm"}})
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

	// 50ms 的工具超时先返回 timeout;运行时在 50ms + 2s 中断宽限期后损坏并触发重载。
	res, _ := reg.Invoke(context.Background(), tools.CallInfo{Name: "slow"})
	if res.Status != tools.StatusTimeout {
		t.Fatalf("慢宿主调用应被 50ms 工具超时打断,实际 %+v", res)
	}

	deadline := time.Now().Add(10 * time.Second)
	reloaded := false
	for time.Now().Before(deadline) {
		got, ierr := reg.Invoke(context.Background(), tools.CallInfo{Name: "ping"})
		if ierr == nil && got.Status == tools.StatusOK && len(got.Content) == 1 && got.Content[0].Text == "pong" {
			reloaded = true
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !reloaded {
		t.Fatalf("运行时损坏后应自动重载并恢复 ping 工具;logs=%v", p.Logs())
	}
	if stats := p.TSStats(); stats.RuntimeBroken < 1 || stats.AutoReloads < 1 {
		t.Fatalf("损坏/自动重载计数不符: %+v", stats)
	}
}
