package bridge

import (
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// captureLLM 记录宿主传给 provider 的请求，用来守住 ada:llm.complete 的预算上限。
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

// TestHostLLMCompleteBudgetAllowsRetrospect 守住回顾的 4096 预算不会被桥接层的
// 旧 1024 硬上限拒绝，同时超过上限仍被拒绝。
func TestHostLLMCompleteBudgetAllowsRetrospect(t *testing.T) {
	reg := llm.NewRegistry()
	model := &captureLLM{}
	if _, err := reg.Register(model); err != nil {
		t.Fatalf("注册 provider 失败: %v", err)
	}
	messages := `[{"role":"user","content":[{"kind":"text","text":"hi"}]}]`
	if _, err := hostLLMComplete(reg, "retrospect", context.Background(), messages, `{"maxTokens":4096}`); err != nil {
		t.Fatalf("4096 预算应被允许: %v", err)
	}
	if model.req.MaxTokens != 4096 {
		t.Fatalf("provider 收到 maxTokens=%d, want 4096", model.req.MaxTokens)
	}
	if _, err := hostLLMComplete(reg, "retrospect", context.Background(), messages, `{"maxTokens":4097}`); err == nil || !strings.Contains(err.Error(), "4096") {
		t.Fatalf("超过预算上限 4096 应被拒绝: %v", err)
	}
}
