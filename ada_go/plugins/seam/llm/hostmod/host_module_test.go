package hostmod_test

import (
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/llm/hostmod"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// captureLLM 记录宿主传给 provider 的请求,用来守住 ada:llm.complete 的预算上限。
type captureLLM struct {
	req llm.Request
}

func (p *captureLLM) Name() string { return "capture" }
func (p *captureLLM) Version() int { return 1 }
func (p *captureLLM) Models(context.Context) ([]llm.ModelInfo, error) {
	return []llm.ModelInfo{{ID: "capture"}}, nil
}
func (p *captureLLM) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	p.req = req
	return llm.Response{Message: llm.Message{
		Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "{}"}},
	}}, nil
}
func (p *captureLLM) Stream(ctx context.Context, req llm.Request, _ func(llm.Delta) error) (llm.Response, error) {
	return p.Complete(ctx, req)
}

// TestCompleteBudgetAllowsRetrospect 守住回顾的 4096 预算不会被旧 1024
// 硬上限拒绝,同时超过上限仍被拒绝。
func TestCompleteBudgetAllowsRetrospect(t *testing.T) {
	reg := llm.NewRegistry()
	model := &captureLLM{}
	if _, err := reg.Register(model); err != nil {
		t.Fatalf("注册 provider 失败: %v", err)
	}
	inst, err := hostmod.HostModule().NewInstance(pluginhost.Consumer{PluginID: "retrospect"})
	if err != nil {
		t.Fatal(err)
	}
	info := pluginhost.CallInfo{
		PluginID: "retrospect",
		Services: func(name string) (any, bool) {
			if name == "llm" {
				return reg, true
			}
			return nil, false
		},
	}
	messages := `[{"role":"user","content":[{"kind":"text","text":"hi"}]}]`
	payload := `{"messages":` + messages + `,"options":{"maxTokens":4096}}`
	if _, err := inst.Call(context.Background(), info, "complete", []byte(payload)); err != nil {
		t.Fatalf("4096 预算应被允许: %v", err)
	}
	if model.req.MaxTokens != 4096 {
		t.Fatalf("provider 收到 maxTokens=%d, want 4096", model.req.MaxTokens)
	}
	payload = `{"messages":` + messages + `,"options":{"maxTokens":4097}}`
	if _, err := inst.Call(context.Background(), info, "complete", []byte(payload)); err == nil || !strings.Contains(err.Error(), "4096") {
		t.Fatalf("超过预算上限 4096 应被拒绝: %v", err)
	}
	// 服务缺席时明确报错,不静默。
	info.Services = func(string) (any, bool) { return nil, false }
	if _, err := inst.Call(context.Background(), info, "complete", []byte(payload)); err == nil ||
		!strings.Contains(err.Error(), "llm 服务不可用") {
		t.Fatalf("服务缺席应报 llm 服务不可用: %v", err)
	}
}
