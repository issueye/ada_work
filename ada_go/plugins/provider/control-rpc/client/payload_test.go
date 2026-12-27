package client_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
)

func TestPayloadParsing(t *testing.T) {
	if got := client.DeltaText(json.RawMessage(`{"text":"hi"}`)); got != "hi" {
		t.Fatalf("DeltaText = %q", got)
	}
	raw := json.RawMessage(`{"message":{"content":[{"kind":"reasoning","text":"想"},{"kind":"text","text":"答"}]}}`)
	if got := client.MessageText(raw); got != "答" {
		t.Fatalf("MessageText = %q", got)
	}
	if got := client.MessageReasoning(raw); got != "想" {
		t.Fatalf("MessageReasoning = %q", got)
	}
	if got := client.MessageText(json.RawMessage(`{"text":"纯文本"}`)); got != "纯文本" {
		t.Fatalf("MessageText text 形状 = %q", got)
	}
	ev, ok := client.ParseToolResult(json.RawMessage(
		`{"call":{"id":"c1","name":"read","args":{"path":"a"}},"result":{"status":"error","content":[{"kind":"text","text":"失败"},{"kind":"image","resource":"AA==","mimeType":"image/png"}]}}`), false)
	if !ok || ev.Status != "error" || ev.Text != "失败" || len(ev.Images) != 1 || ev.Images[0].MimeType != "image/png" {
		t.Fatalf("ParseToolResult = %+v ok=%v", ev, ok)
	}
	ev, ok = client.ParseToolResult(json.RawMessage(`{"call":{"id":"c1"},"text":"进行中"}`), true)
	if !ok || ev.Status != "running" || ev.Text != "进行中" {
		t.Fatalf("ParseToolResult progress = %+v ok=%v", ev, ok)
	}
}

func TestAskParamsNormalizedAndTimeout(t *testing.T) {
	var p client.AskParams
	raw := `{"sessionId":"s1","timeout":60000000000,"questions":[
		{"id":"q1","question":"多选?","multiple":true,"options":[{"id":"a","label":"A"}]},
		{"question":"补充?","multiple":true},
		{"id":"q3","question":"  "}]}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	items := p.NormalizedQuestions()
	if len(items) != 2 || !items[0].Multiple || items[1].ID != "q2" || items[1].Multiple || !items[1].AllowFreeText {
		t.Fatalf("NormalizedQuestions = %+v", items)
	}
	if got := p.TimeoutDuration(); got != time.Minute {
		t.Fatalf("纳秒超时 = %v", got)
	}
	p.TimeoutSeconds = 30
	if got := p.TimeoutDuration(); got != 30*time.Second {
		t.Fatalf("秒优先 = %v", got)
	}
	p.TimeoutSeconds, p.Timeout = 0, int64(time.Hour)
	if got := p.TimeoutDuration(); got != 15*time.Minute {
		t.Fatalf("封顶 = %v", got)
	}
}

// 评审 2:tool/call 与 tool/result 载荷的 readOnly/source 快照
// 透传;旧载荷无字段时 readOnly 为 nil(未知不猜)。
func TestParseToolSnapshotFields(t *testing.T) {
	ev, ok := client.ParseToolCall(json.RawMessage(
		`{"id":"c1","name":"acme_verify","args":{},"tags":["validation"],"readOnly":false,"source":"acme-plugin"}`))
	if !ok || ev.ReadOnly == nil || *ev.ReadOnly || ev.Source != "acme-plugin" ||
		len(ev.Tags) != 1 {
		t.Fatalf("ParseToolCall 快照不符: %+v ok=%v", ev, ok)
	}
	ev, ok = client.ParseToolResult(json.RawMessage(
		`{"call":{"id":"c1","name":"acme_verify","tags":["validation"],"readOnly":true,"source":"acme-plugin"},"result":{"status":"ok","content":[]}}`), false)
	if !ok || ev.ReadOnly == nil || !*ev.ReadOnly || ev.Source != "acme-plugin" {
		t.Fatalf("ParseToolResult 快照不符: %+v ok=%v", ev, ok)
	}
	ev, ok = client.ParseToolCall(json.RawMessage(`{"id":"c2","name":"old_tool"}`))
	if !ok || ev.ReadOnly != nil || ev.Source != "" {
		t.Fatalf("旧载荷 readOnly 应为 nil 未知: %+v ok=%v", ev, ok)
	}
}
