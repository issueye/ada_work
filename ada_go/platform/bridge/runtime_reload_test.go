package bridge_test

// 批 O1 后 ada:llm.complete 走 dispatchAsync:慢宿主调用只占工具自己的
// 墙钟超时,不再按住 worker 把运行时拖进 ErrBroken。损坏后自动重载的
// 覆盖在 cpu_budget_test(死循环触发)。

import (
	"context"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/bridge"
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

func TestBridgeAsyncHostCallTimeoutDoesNotBreakRuntime(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-tools", nil)
	mountBuiltinReadyOK(t, app, "seam-llm", nil)
	llmReg := kernaltest.Service[*llm.Registry](t, app, "llm")
	if _, err := llmReg.Register(&slowLLM{delay: 3 * time.Second}); err != nil {
		t.Fatal(err)
	}
	src := `
import { complete } from "ada:llm"
export function apply(ctx: any) {
  ctx.tool({
    name: "slow", summary: "slow host call", timeoutMs: 50,
    input: { type: "object", properties: {} },
  }, async () => {
    await complete([{ role: "user", content: [{ kind: "text", text: "hi" }] }], { model: "slow", maxTokens: 8 })
    return "done"
  })
  ctx.tool({ name: "ping", summary: "ping", input: { type: "object", properties: {} } }, () => "pong")
}`
	p, err := bridge.New(bridge.Options{Name: "reload-probe", Artifact: buildArtifact(t, map[string]string{"plugin.ts": src}), HostAllow: []string{"llm"}})
	kernaltest.NoErr(t, err)
	mountReadyOK(t, app, p, nil)
	reg := kernaltest.Service[*tools.Registry](t, app, "tools")

	// 50ms 的工具超时先返回 timeout;宿主调用在后台继续,worker 不被按住。
	res, _ := reg.Invoke(context.Background(), tools.CallInfo{Name: "slow"})
	if res.Status != tools.StatusTimeout {
		t.Fatalf("慢宿主调用应被 50ms 工具超时打断,实际 %+v", res)
	}

	// 单 worker 串行:等慢调用在后台跑完后 ping 可用,且运行时没有损坏/重载。
	time.Sleep(3200 * time.Millisecond)
	got, ierr := reg.Invoke(context.Background(), tools.CallInfo{Name: "ping"})
	if ierr != nil || got.Status != tools.StatusOK || len(got.Content) != 1 || got.Content[0].Text != "pong" {
		t.Fatalf("慢宿主调用后 ping 应可用: %+v %v logs=%v", got, ierr, p.Logs())
	}
	if stats := p.TSStats(); stats.RuntimeBroken != 0 || stats.AutoReloads != 0 {
		t.Fatalf("异步宿主调用不应损坏运行时: %+v", stats)
	}
}
