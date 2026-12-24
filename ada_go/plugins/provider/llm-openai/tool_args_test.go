package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

func TestNormalizeToolArgsRepairAndSafety(t *testing.T) {
	// 1) 正常 JSON 与空参数原样通过
	for _, raw := range []string{`{"path":"a.go","new_string":"x"}`, ` {} `} {
		got := normalizeToolArgs("edit_file", raw, llm.FinishToolCalls)
		if !json.Valid(got) || string(got) != strings.TrimSpace(raw) {
			t.Fatalf("正常参数不应改写: %s -> %s", raw, got)
		}
	}
	if got := normalizeToolArgs("edit_file", "  ", llm.FinishToolCalls); string(got) != "{}" {
		t.Fatalf("空参数默认应为 {}，实际 %s", got)
	}

	// 2) 字符串内裸换行/制表符（写代码最常见）：转义后内容与原意完全一致，可执行
	rawNewline := "{\"path\":\"a.go\",\"old_string\":\"x\",\"new_string\":\"line1\nline2\tend\"}"
	got := normalizeToolArgs("edit_file", rawNewline, llm.FinishToolCalls)
	if !json.Valid(got) {
		t.Fatalf("裸换行修复后仍非法: %s", got)
	}
	var parsed map[string]string
	if err := json.Unmarshal(got, &parsed); err != nil || parsed["new_string"] != "line1\nline2\tend" {
		t.Fatalf("无损还原失败: %#v err=%v", parsed, err)
	}
	if _, bad := llm.InvalidToolArgsReason(got); bad {
		t.Fatalf("可无损修复的参数不应包装为错误")
	}

	// 3) 代码围栏包裹
	fenced := "```json\n{\"path\":\"a.go\"}\n```"
	if got := normalizeToolArgs("edit_file", fenced, llm.FinishToolCalls); !json.Valid(got) || string(got) != `{"path":"a.go"}` {
		t.Fatalf("代码围栏剥离失败: %s", got)
	}

	// 4) 非 length 截断但字符串全部闭合、只缺闭合括号：无损补齐可执行
	closed := "{\"path\":\"a.go\",\"new_string\":\"ok\"},"
	_ = closed
	got = normalizeToolArgs("edit_file", "{\"path\":\"a.go\",\"args\":[1,2", llm.FinishToolCalls)
	if !json.Valid(got) || !strings.Contains(string(got), `"args":[1,2]`) {
		t.Fatalf("缺闭合括号应无损补齐: %s", got)
	}

	// 5) length 截断：字符串写到一半，绝不能补全成半截内容去执行
	truncated := `{"path":"a.go","old_string":"x","new_string":"package main`
	got = normalizeToolArgs("edit_file", truncated, llm.FinishLength)
	if !json.Valid(got) {
		t.Fatalf("截断包装必须是合法 JSON: %s", got)
	}
	reason, ok := llm.InvalidToolArgsReason(got)
	if !ok || !strings.Contains(reason, "截断") {
		t.Fatalf("截断参数应给出截断原因提示: %s (ok=%v)", got, ok)
	}

	// 6) 非 length 但字符串本身未闭合：无法确认内容完整，同样不执行原内容
	got = normalizeToolArgs("edit_file", `{"path":"a.go","new_string":"unterminated`, llm.FinishToolCalls)
	if reason, ok := llm.InvalidToolArgsReason(got); !ok || !strings.Contains(reason, "edit_file") {
		t.Fatalf("字符串未闭合应安全包装: %s", got)
	}

	// 7) length 但参数恰好完整合法：合法 JSON 仍然可以正常执行
	complete := `{"path":"a.go","new_string":"done"}`
	if got := normalizeToolArgs("edit_file", complete, llm.FinishLength); string(got) != complete {
		t.Fatalf("length 下完整合法的 JSON 不应拦截: %s", got)
	}
}

// TestOpenAIStreamLengthTruncatedToolArgs 复现用户现场：SSE 分片返回的 edit_file
// 参数被 max_tokens 截断（finish_reason: length）。此前 provider 直接报 ESCHEMA 把
// 整轮 prompt 中断；现在应正常返回响应，参数为合法 JSON 的待反馈包装。
func TestOpenAIStreamLengthTruncatedToolArgs(t *testing.T) {
	chunks := []string{
		`{"choices": [{"delta": {"role": "assistant"}, "index": 0}]}`,
		`{"choices": [{"index": 0, "delta": {"tool_calls": [{"index": 0, "id": "call_1", "type": "function", "function": {"name": "edit_file", "arguments": "{\"path\":\"main.go\","}}]}}]}`,
		`{"choices": [{"index": 0, "delta": {"tool_calls": [{"index": 0, "function": {"arguments": "\"new_string\":\"fmt.Println(\"hel"}}]}}]}`,
		`{"choices": [{"index": 0, "delta": {}, "finish_reason": "length"}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", c)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p, err := New(Options{Endpoint: srv.URL, Model: "deepseek-flash", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := p.Stream(context.Background(), llm.Request{Messages: []llm.Message{{
		Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "edit"}},
	}}}, func(d llm.Delta) error { return nil })
	if err != nil {
		t.Fatalf("参数截断不应让 Stream 报错中断整轮: %v", err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "edit_file" {
		t.Fatalf("工具调用结构应保留给模型纠错: %+v", resp.ToolCalls)
	}
	if !json.Valid(resp.ToolCalls[0].Args) {
		t.Fatalf("Args 必须为合法 JSON 以便会话落盘: %s", resp.ToolCalls[0].Args)
	}
	if reason, ok := llm.InvalidToolArgsReason(resp.ToolCalls[0].Args); !ok || !strings.Contains(reason, "截断") {
		t.Fatalf("截断原因应交给工具结果回给模型: %s", resp.ToolCalls[0].Args)
	}
}

// TestOpenAICompleteBrokenToolJSON 非流式返回坏 JSON 时同样不返回 ErrSchema。
func TestOpenAICompleteBrokenToolJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices": [{"message": {"role": "assistant", "tool_calls": [{"id": "c1", "type": "function", "function": {"name": "edit_file", "arguments": "{bad json"}}]}, "finish_reason": "tool_calls"}]}`))
	}))
	defer srv.Close()
	p, _ := New(Options{Endpoint: srv.URL, Model: "m"})
	resp, err := p.Complete(context.Background(), llm.Request{Messages: []llm.Message{{
		Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "hi"}},
	}}})
	if err != nil || len(resp.ToolCalls) != 1 {
		t.Fatalf("坏 JSON 不应中断非流式请求: %+v %v", resp, err)
	}
	if _, ok := llm.InvalidToolArgsReason(resp.ToolCalls[0].Args); !ok || !json.Valid(resp.ToolCalls[0].Args) {
		t.Fatalf("坏 JSON 应包装为合法 JSON: %s", resp.ToolCalls[0].Args)
	}
}
