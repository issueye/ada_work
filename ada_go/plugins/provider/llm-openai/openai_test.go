package openai_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	openai "github.com/issueye/ada_go_v2/plugins/provider/llm-openai"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// TestRealOpenAI 是显式的真实端点冒烟测试:没有 ADA_LLM_ENDPOINT/ADA_LLM_API_KEY 时跳过。
// 它不进入默认 CI;用于本地验证 OpenAI 兼容端点(例如 http://127.0.0.1:3050/v1)。
func TestRealOpenAI(t *testing.T) {
	endpoint := os.Getenv("ADA_LLM_ENDPOINT")
	key := os.Getenv("ADA_LLM_API_KEY")
	model := os.Getenv("ADA_LLM_MODEL")
	if endpoint == "" || key == "" {
		t.Skip("未设置 ADA_LLM_ENDPOINT / ADA_LLM_API_KEY,跳过真实端点测试")
	}
	if model == "" {
		model = "gpt-4o-mini"
	}

	p, err := openai.New(openai.Options{Endpoint: endpoint, Model: model, APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	req := llm.Request{
		Model:     model,
		Messages:  []llm.Message{{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "只回复 ok"}}}},
		MaxTokens: 128,
	}
	resp, err := p.Complete(ctx, req)
	if err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if resp.Message.Text() == "" && reasoningOf(resp.Message) == "" {
		t.Fatalf("Complete 返回空内容: %+v", resp.Message)
	}
	if resp.Usage.OutputTokens == 0 && resp.Usage.InputTokens == 0 {
		t.Logf("端点未返回 usage,可接受: %+v", resp)
	}

	var deltas int
	streamResp, err := p.Stream(ctx, req, func(d llm.Delta) error {
		deltas++
		if d.Kind == llm.DeltaText && d.Text != "" {
			t.Logf("delta text: %q", d.Text)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Stream 失败: %v", err)
	}
	if deltas == 0 {
		t.Fatalf("Stream 未产生增量")
	}
	if streamResp.Message.Text() == "" {
		t.Fatalf("Stream 返回空文本: %+v", streamResp.Message)
	}
}

// TestWireReasoningEffort 守住思考等级:配置了 reasoningEffort 就随每次请求发送
// reasoning_effort;没配置时请求体里不出现这个字段(不支持推理的端点才不会 400)。
func TestWireReasoningEffort(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()

	req := llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "hi"}}}}}
	with := openai.Options{Endpoint: srv.URL, Model: "m", ReasoningEffort: " high "}
	p, err := openai.New(with)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if got := bodies[0]["reasoning_effort"]; got != "high" {
		t.Fatalf("reasoning_effort = %v", got)
	}

	// 批 S 单次覆盖:请求带 ReasoningEffort 时以它为准(软预算降档),
	// 不带时仍用配置档位。
	downgraded := req
	downgraded.ReasoningEffort = "medium"
	if _, err := p.Complete(context.Background(), downgraded); err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if got := bodies[1]["reasoning_effort"]; got != "medium" {
		t.Fatalf("单次覆盖应发 medium,得到 %v", got)
	}

	plain, err := openai.New(openai.Options{Endpoint: srv.URL, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.Complete(context.Background(), req); err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if _, ok := bodies[2]["reasoning_effort"]; ok {
		t.Fatalf("没配置思考等级时不应发送 reasoning_effort: %v", bodies[2])
	}
}

func reasoningOf(m llm.Message) string {
	for _, b := range m.Content {
		if b.Kind == llm.BlockReasoning {
			return b.Text
		}
	}
	return ""
}

// 用 httptest 验证 wire 编解码,不依赖真实端点。
func TestWireCompleteAndStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			http.Error(w, "no auth", http.StatusUnauthorized)
			return
		}
		var body struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if !body.Stream {
			_, _ = fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, line := range []string{
			`data: {"choices":[{"delta":{"content":"h"}}]}`,
			`data: {"choices":[{"delta":{"content":"i"},"finish_reason":"stop"}]}`,
			`data: {"choices":[],"usage":{"prompt_tokens":2,"completion_tokens":1}}`,
			`data: [DONE]`,
		} {
			_, _ = fmt.Fprintln(w, line)
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()

	p, err := openai.New(openai.Options{Endpoint: srv.URL, Model: "m", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := p.Complete(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "hi"}}}},
	})
	if err != nil || resp.Message.Text() != "hi" || resp.Usage.InputTokens != 2 {
		t.Fatalf("Complete 失败: %+v %v", resp, err)
	}
	var deltas int
	streamResp, err := p.Stream(context.Background(), llm.Request{}, func(d llm.Delta) error {
		deltas++
		return nil
	})
	if err != nil || streamResp.Message.Text() != "hi" || deltas < 3 {
		t.Fatalf("Stream 失败: %+v %v deltas=%d", streamResp, err, deltas)
	}
}

// 未知窗口不伪造(下沉批0):未配置 models 时窗口为 0(未知)。
func TestUnknownModelWindowNotFabricated(t *testing.T) {
	p, err := openai.New(openai.Options{Model: "mystery"})
	if err != nil {
		t.Fatal(err)
	}
	models, err := p.Models(context.Background())
	if err != nil || len(models) != 1 || models[0].ContextWindow != 0 {
		t.Fatalf("未知窗口应为 0: %+v %v", models, err)
	}
}
