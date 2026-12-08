package bot

// acp_usage_test 覆盖 ACP 扩展 `_ada/usage` 与 `_ada/context`:
// 生成过程中的用量快照与「agent 侧已注入的上下文」都要落到当前回合。

import (
	"encoding/json"
	"testing"

	"ada_chat/internal/acp"
	"ada_chat/internal/app"
)

// TestACPInjectedContext 守住 agent 侧注入上报:`_ada/context` 落成一条
// 「上下文注入」记录(来源 + 正文),不再走 session/inject。
func TestACPInjectedContext(t *testing.T) {
	a := &app.App{}
	msg := &app.Message{ID: 5, Role: app.RoleAssistant, Streaming: true}
	a.Bots = []*app.Bot{{ID: 1, Name: "b"}}
	sess := &app.Session{ID: 2, BotID: 1, Messages: []*app.Message{msg}}
	a.Sessions = []*app.Session{sess}

	a.NoteAgentContext(1, 5, app.InjectedContext{Source: "当前时间", Text: "## 当前时间\n2026-12-08"})
	a.NoteAgentContext(1, 5, app.InjectedContext{Source: "工作区上下文", Text: "AGENTS.md 内容"})

	if len(msg.Parts) != 2 {
		t.Fatalf("应记录两条上下文: %+v", msg.Parts)
	}
	if msg.Parts[0].Kind != app.PartContext || msg.Parts[0].Text != "当前时间" ||
		msg.Parts[0].Detail != "## 当前时间\n2026-12-08" || msg.Parts[0].Open {
		t.Fatalf("第一条上下文记录不对（应默认收起）: %+v", msg.Parts[0])
	}

	// 同一来源重复上报(多步循环)只更新时间,不多出一行。
	a.NoteAgentContext(1, 5, app.InjectedContext{Source: "当前时间", Text: "## 当前时间\n2026-12-08 14:00"})
	if len(msg.Parts) != 2 {
		t.Fatalf("同来源不应新增行: %+v", msg.Parts)
	}
	if msg.Parts[0].Detail != "## 当前时间\n2026-12-08 14:00" {
		t.Fatalf("同来源应就地更新正文: %+v", msg.Parts[0])
	}

	// 空来源忽略;结束后的回合不再追加。
	a.NoteAgentContext(1, 5, app.InjectedContext{Source: "  ", Text: "x"})
	if len(msg.Parts) != 2 {
		t.Fatalf("空来源不应记录: %+v", msg.Parts)
	}
	msg.Streaming = false
	a.NoteAgentContext(1, 5, app.InjectedContext{Source: "迟到", Text: "x"})
	if len(msg.Parts) != 2 {
		t.Fatalf("回合结束后不应再追加: %+v", msg.Parts)
	}
}

// TestACPContextNotificationMapping 守住通知分发:
// `_ada/context` 的 source/text 字段要能解析并落进会话。
func TestACPContextNotificationMapping(t *testing.T) {
	params, err := json.Marshal(map[string]any{
		"sessionId": "acp-1",
		"update": map[string]any{
			"sessionUpdate": "_ada/context",
			"source":        "当前时间",
			"text":          "## 当前时间\n2026-12-08 14:00 星期二 UTC+08:00",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		t.Fatal(err)
	}
	var u struct {
		SessionUpdate string `json:"sessionUpdate"`
		Source        string `json:"source"`
		Text          string `json:"text"`
	}
	if err := json.Unmarshal(p.Update, &u); err != nil {
		t.Fatal(err)
	}
	if u.SessionUpdate != "_ada/context" {
		t.Fatalf("sessionUpdate 不符: %+v", u)
	}
	in, ok := acpInjectedContext(u.Source, u.Text)
	if !ok || in.Source != "当前时间" || in.Text == "" {
		t.Fatalf("解析结果不对: %+v", in)
	}
	if _, ok := acpInjectedContext("", "x"); ok {
		t.Fatal("空来源应被拒绝")
	}
}

func TestACPNotificationUsageLive(t *testing.T) {
	a := &app.App{Bots: []*app.Bot{{ID: 2, Name: "小助手"}}}
	a.Sessions = []*app.Session{{
		ID: 1, BotID: 2,
		Messages: []*app.Message{{ID: 5, Role: app.RoleAssistant, Streaming: true}},
	}}
	s := &Supervisor{app: a}
	r := &instance{acpBindings: map[string]acpBinding{
		"sess-1": {BotID: 2, Turn: 5, SessionID: 1},
	}}
	params := `{"sessionId":"sess-1","update":{"sessionUpdate":"_ada/usage",` +
		`"usage":{"inputTokens":100,"outputTokens":20,"cacheRead":60,` +
		`"contextUsed":120,"contextWindow":8192,"model":"m1"}}}`
	s.acpNotification(r, acp.Notification{Method: "session/update", Params: json.RawMessage(params)})

	got := a.SessionByID(1).Usage
	if got == nil {
		t.Fatal("用量快照没有写进会话")
	}
	if got.InputTokens != 100 || got.OutputTokens != 20 || got.CacheRead != 60 ||
		got.ContextUsed != 120 || got.ContextWindow != 8192 || got.Model != "m1" {
		t.Fatalf("用量字段不符: %+v", got)
	}
	if got.At.IsZero() {
		t.Fatal("快照应带上时间,界面据此判断新旧")
	}
}

// TestACPUsageParsing 守住扩展字段的容错:没有 token 的更新直接忽略。
func TestACPUsageParsing(t *testing.T) {
	if _, ok := acpUsage(nil); ok {
		t.Fatal("nil 应忽略")
	}
	if _, ok := acpUsage(json.RawMessage(`{}`)); ok {
		t.Fatal("全 0 用量应忽略")
	}
	if _, ok := acpUsage(json.RawMessage(`{bad`)); ok {
		t.Fatal("坏 JSON 应忽略")
	}
	u, ok := acpUsage(json.RawMessage(`{"inputTokens":5,"outputTokens":1}`))
	if !ok || u.InputTokens != 5 || u.OutputTokens != 1 {
		t.Fatalf("最小用量应可用: %+v ok=%v", u, ok)
	}
}
