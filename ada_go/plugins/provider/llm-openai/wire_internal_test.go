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
