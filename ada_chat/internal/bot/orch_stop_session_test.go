package bot

import (
	"encoding/json"
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestRPCBotTaskStopSession 守住 leader 经 bot.task.stopSession 停止成员会话的 RPC 链路：
// 身份由会话绑定决定，leader 能停成员，非 leader 被拒绝，参数缺失明确报错。
func TestRPCBotTaskStopSession(t *testing.T) {
	a, s, r := botTaskRPCFixture(t)
	memberSess, err := a.NewBotSession(2)
	if err != nil {
		t.Fatal(err)
	}
	memberSess.Messages = []*app.Message{{ID: 8801, Role: app.RoleAssistant, Text: "还在跑", Streaming: true}}
	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "botId": 2, "targetSessionId": memberSess.ID, "reason": "leader 叫停",
	})
	raw, err := s.rpcBotTaskStopSession(r, params)
	if err != nil {
		t.Fatalf("bot.task/stopSession 失败: %v", err)
	}
	out, ok := raw.(app.BotTaskStopSessionResult)
	if !ok || out.BotID != 2 || out.SessionID != memberSess.ID || out.TaskID != 0 {
		t.Fatalf("stopSession 返回不对: %#v", raw)
	}
	if memberSess.Running() || !strings.Contains(memberSess.Messages[0].Text, "已停止生成") {
		t.Fatalf("会话当前回合应被停止: %+v", memberSess.Messages[0])
	}

	// 非 leader 不能借用这个 RPC 停别人的会话。
	r2 := &instance{rpcBindings: map[string]rpcBinding{"s2": {BotID: 2}}}
	denied, _ := json.Marshal(map[string]any{"sessionId": "s2", "botId": 1})
	if _, err := s.rpcBotTaskStopSession(r2, denied); err == nil ||
		!strings.Contains(err.Error(), "没有编排") {
		t.Fatalf("非 leader 调用应被拒绝: %v", err)
	}

	// 参数缺失。
	bad, _ := json.Marshal(map[string]any{"sessionId": "s1"})
	if _, err := s.rpcBotTaskStopSession(r, bad); err == nil {
		t.Fatal("缺少 botId 应报错")
	}
}
