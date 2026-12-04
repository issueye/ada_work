package app

// 自动重试的状态机:重试中不算失败(不唤醒等待方),结束/失败/停止都要清掉。

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func retryTestApp(t *testing.T) (*App, *Session, *Message) {
	t.Helper()
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	m := &Message{ID: 5, Role: RoleAssistant, At: time.Now(), Streaming: true}
	s := &Session{ID: 1, BotID: 1, Messages: []*Message{m}}
	a := &App{ActiveID: 1, Bots: []*Bot{{ID: 1, Name: "小助手"}}, Sessions: []*Session{s}}
	return a, s, m
}

// TestBotTurnRetryingKeepsTurnAlive 守住重试状态:消息仍在生成、Retry 记录进度,
// 等待这一轮结果的其它机器人不会被提前唤醒。
func TestBotTurnRetryingKeepsTurnAlive(t *testing.T) {
	a, _, m := retryTestApp(t)
	a.Waiters = []BotWait{{ID: 1, FromBotID: 9, FromSessionID: 10, ToBotID: 1, ToSessionID: 1, ToTurn: 5, ExpiresAt: time.Now().Add(time.Hour)}}

	a.BotTurnRetrying(1, 5, 1, 3, "ETIMEOUT: waterfall 监听器超时")
	if !m.Streaming {
		t.Fatal("重试期间这一轮应仍在生成")
	}
	if m.Retry == nil || m.Retry.Attempt != 1 || m.Retry.Max != 3 {
		t.Fatalf("重试状态不正确: %+v", m.Retry)
	}
	if len(a.Waiters) != 1 {
		t.Fatalf("重试不应唤醒等待方: %+v", a.Waiters)
	}

	a.BotTurnDone(1, 5, "完成")
	if m.Streaming || m.Retry != nil {
		t.Fatalf("结束后应清掉重试状态: streaming=%v retry=%+v", m.Streaming, m.Retry)
	}
	if len(a.Waiters) != 0 {
		t.Fatalf("结束后应唤醒等待方: %+v", a.Waiters)
	}
}

// TestBotTurnRetryingClearedOnFailure 最终失败要清掉重试状态,并保留失败原因。
func TestBotTurnRetryingClearedOnFailure(t *testing.T) {
	a, _, m := retryTestApp(t)
	a.BotTurnRetrying(1, 5, 2, 3, "EUNAVAILABLE")
	a.BotTurnFailed(1, 5, "自动重试 2 次后仍失败: EUNAVAILABLE")
	if m.Streaming || m.Retry != nil {
		t.Fatalf("失败后应清掉重试状态: streaming=%v retry=%+v", m.Streaming, m.Retry)
	}
	if !strings.Contains(m.Text, "自动重试 2 次后仍失败") {
		t.Fatalf("失败原因应写进消息: %q", m.Text)
	}
}

// TestStopTurnClearsRetry 用户停止时也要清掉重试状态。
func TestStopTurnClearsRetry(t *testing.T) {
	a, _, m := retryTestApp(t)
	a.BotTurnRetrying(1, 5, 1, 3, "ETIMEOUT")
	if !a.StopTurn() {
		t.Fatal("应能停止当前生成")
	}
	if m.Retry != nil {
		t.Fatalf("停止后应清掉重试状态: %+v", m.Retry)
	}
}
