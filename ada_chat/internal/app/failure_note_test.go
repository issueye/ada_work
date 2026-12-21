package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestFailureLabelDistinguishesBudgetFromDisconnect 守住失败原因的用户文案：
// 预算保护是主动中止，不能被外层 RPC 包装误标成「连接中断」；普通执行失败也不冒充断线。
func TestFailureLabelDistinguishesBudgetFromDisconnect(t *testing.T) {
	cases := []struct{ reason, want string }{
		{"预算保护触发：agent-loop: 本轮累计 Token 已达上限 maxTurnTokens=4000000", "本轮已中止"},
		{"RPC 请求失败: EUNAVAILABLE: control: prompt 失败: ELIMIT: agent-loop: 步数到限", "本轮已中止"},
		{"自动重试 2 次后仍失败: EUNAVAILABLE: connection reset", "连接中断"},
		{"构建失败", "执行未完成"},
	}
	for _, c := range cases {
		if got := failureLabel(c.reason); got != c.want {
			t.Fatalf("failureLabel(%q)=%q, want %q", c.reason, got, c.want)
		}
	}
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	m := &Message{ID: 7, Role: RoleAssistant, At: time.Now(), Streaming: true, Text: "已完成的进度"}
	s := &Session{ID: 1, BotID: 1, Messages: []*Message{m}}
	a := &App{ActiveID: 1, Bots: []*Bot{{ID: 1, Name: "助手"}}, Sessions: []*Session{s}}
	a.BotTurnFailed(1, 7, "预算保护触发：agent-loop: 本轮累计 Token 已达上限 maxTurnTokens=4000000")
	if !m.Failed || !strings.Contains(m.Text, "（本轮已中止：预算保护触发") || strings.Contains(m.Text, "连接中断") {
		t.Fatalf("预算保护中止文案不对: %q", m.Text)
	}
}
