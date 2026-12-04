package bot

// ACP `_ada/usage` 扩展:生成过程中的用量快照要实时写进会话。

import (
	"encoding/json"
	"testing"

	"ada_chat/internal/acp"
	"ada_chat/internal/app"
)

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
