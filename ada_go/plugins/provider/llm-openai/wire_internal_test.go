package openai

import (
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// TestToWireMessagesImage 守住多模态请求:纯文字仍是字符串;带图片时变成
// text + image_url 分段,base64 拼成 data URL。
func TestToWireMessagesImage(t *testing.T) {
	plain := toWireMessages([]llm.Message{{
		Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "hi"}},
	}})
	if got, _ := plain[0].Content.(string); got != "hi" {
		t.Fatalf("纯文字消息应保持 String content: %#v", plain[0].Content)
	}

	msgs := toWireMessages([]llm.Message{{
		Role: llm.RoleUser,
		Content: []llm.Block{
			{Kind: llm.BlockText, Text: "看图"},
			{Kind: llm.BlockImage, MimeType: "image/png", Resource: "aGVsbG8="},
		},
	}})
	parts, ok := msgs[0].Content.([]wireContentPart)
	if !ok {
		t.Fatalf("带图消息应变成分段数组: %#v", msgs[0].Content)
	}
	if len(parts) != 2 || parts[0].Type != "text" || parts[0].Text != "看图" {
		t.Fatalf("文字分段不正确: %+v", parts)
	}
	if parts[1].Type != "image_url" || parts[1].ImageURL == nil ||
		parts[1].ImageURL.URL != "data:image/png;base64,aGVsbG8=" {
		t.Fatalf("图片分段不正确: %+v", parts[1])
	}

	// 已经带 data:/http 前缀的 Resource 不再重复拼 data URL。
	url := toWireMessages([]llm.Message{{
		Role:    llm.RoleUser,
		Content: []llm.Block{{Kind: llm.BlockImage, MimeType: "image/jpeg", Resource: "https://example.com/a.jpg"}},
	}})
	parts = url[0].Content.([]wireContentPart)
	if parts[0].ImageURL.URL != "https://example.com/a.jpg" {
		t.Fatalf("URL 资源不应被改写: %+v", parts[0].ImageURL)
	}
}

// TestWireTextContent 兼容响应里的字符串与分段数组两种 content。
func TestWireTextContent(t *testing.T) {
	if got := wireText("hello"); got != "hello" {
		t.Fatalf("字符串 content = %q", got)
	}
	arr := []any{
		map[string]any{"type": "text", "text": "a"},
		map[string]any{"type": "text", "text": "b"},
	}
	if got := wireText(arr); got != "ab" {
		t.Fatalf("分段 content = %q", got)
	}
	if got := wireText(nil); got != "" {
		t.Fatalf("nil content = %q", got)
	}
}

// TestToWireMessagesToolImage 守住「tool 消息不带图」:OpenAI 兼容端点拒收 tool 消息里
// 的 image_url,工具结果里的图片要挪到这组 tool 消息之后的一条 user 消息;
// 并行调用产生的多条结果只补一条;没有图片时 wire 与原来完全一致。
func TestToWireMessagesToolImage(t *testing.T) {
	meta := func(id string) map[string]string {
		return map[string]string{"toolCallId": id, "toolName": "computer_screenshot"}
	}
	shot := llm.Block{Kind: llm.BlockImage, MimeType: "image/png", Resource: "aGVsbG8=", Meta: meta("c1")}
	note := llm.Block{Kind: llm.BlockText, Text: "已截取显示器 0", Meta: meta("c1")}

	wire := toWireMessages([]llm.Message{
		{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "看屏幕"}}},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "computer_screenshot"}, {ID: "c2", Name: "read_file"}}},
		{Role: llm.RoleTool, Content: []llm.Block{note, shot}},
		{Role: llm.RoleTool, Content: []llm.Block{{Kind: llm.BlockText, Text: "文件内容", Meta: map[string]string{"toolCallId": "c2"}}}},
	})
	if len(wire) != 5 {
		t.Fatalf("应为 user/assistant/tool/tool/user 共 5 条,实际 %d:%+v", len(wire), wire)
	}
	if wire[2].Content != "已截取显示器 0" || wire[2].ToolCallID != "c1" {
		t.Fatalf("截图的 tool 消息应只剩文字:%+v", wire[2])
	}
	if wire[3].Content != "文件内容" || wire[3].ToolCallID != "c2" {
		t.Fatalf("纯文字的 tool 消息不应被改动:%+v", wire[3])
	}
	if wire[4].Role != "user" {
		t.Fatalf("图片应落在这组 tool 消息之后的 user 消息里,实际 role=%q", wire[4].Role)
	}
	parts, ok := wire[4].Content.([]wireContentPart)
	if !ok || len(parts) != 2 {
		t.Fatalf("user 消息应为「说明 + 图片」两段:%#v", wire[4].Content)
	}
	if parts[0].Type != "text" || parts[0].Text != "工具 computer_screenshot 返回的图片:" {
		t.Fatalf("图片前应有带工具名的说明:%+v", parts[0])
	}
	if parts[1].ImageURL == nil || parts[1].ImageURL.URL != "data:image/png;base64,aGVsbG8=" {
		t.Fatalf("图片应为 data URL:%+v", parts[1])
	}

	// 只剩图片的 tool 消息不能发空 content;两张图共用一条 user 消息。
	// (带上 assistant 调用:孤儿 tool 结果会被配对修复降级,见 pairing_test.go。)
	shot2 := shot
	shot2.Meta = meta("c2")
	wire = toWireMessages([]llm.Message{
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "computer_screenshot"}, {ID: "c2", Name: "computer_screenshot"}}},
		{Role: llm.RoleTool, Content: []llm.Block{shot}},
		{Role: llm.RoleTool, Content: []llm.Block{shot2}},
	})
	if len(wire) != 4 || wire[1].Content != toolImageNote || wire[2].Content != toolImageNote {
		t.Fatalf("只剩图片的 tool 消息应带占位文字:%+v", wire)
	}
	if parts, ok = wire[3].Content.([]wireContentPart); !ok || len(parts) != 4 {
		t.Fatalf("两张图应共用一条 user 消息:%#v", wire[3].Content)
	}

	// 没有图片时消息条数与内容都不变;图片之后的普通消息照常排在其后。
	plain := []llm.Message{
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file"}}},
		{Role: llm.RoleTool, Content: []llm.Block{{Kind: llm.BlockText, Text: "只有文字", Meta: meta("c1")}}},
		{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "好的"}}},
	}
	wire = toWireMessages(plain)
	if len(wire) != 3 || wire[1].Content != "只有文字" || wire[2].Content != "好的" {
		t.Fatalf("没有图片时 wire 不应改变:%+v", wire)
	}
	wire = toWireMessages([]llm.Message{
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "computer_screenshot"}}},
		{Role: llm.RoleTool, Content: []llm.Block{shot}},
		{Role: llm.RoleAssistant, Content: []llm.Block{{Kind: llm.BlockText, Text: "看到了"}}},
	})
	if len(wire) != 4 || wire[2].Role != "user" || wire[3].Role != "assistant" {
		t.Fatalf("user 消息应紧跟在 tool 消息之后:%+v", wire)
	}

	// Resource 为空的图片块照旧忽略,不会凭空补一条 user 消息。
	empty := shot
	empty.Resource = "  "
	wire = toWireMessages([]llm.Message{
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "computer_screenshot"}}},
		{Role: llm.RoleTool, Content: []llm.Block{empty}},
	})
	if len(wire) != 2 || wire[1].Content != missingWireResultText {
		t.Fatalf("空图片块应被忽略,空结果补占位:%+v", wire)
	}
}
