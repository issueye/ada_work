package app

// context_hint_test.go 守批 S:上下文提示阈值判定(默认 150K/可配/
// 可关/窗口优先设置)、思考占比口径(没报不显示)、思考耗时累加。

import (
	"testing"
	"time"
)

func TestContextHintThreshold(t *testing.T) {
	a := &App{}
	s := &Session{ID: 1, Usage: &Usage{ContextUsed: 149999, ContextWindow: 1000000, Model: "m"}}
	if hint := a.ContextHintFor(s); hint != nil {
		t.Fatalf("149999 未达默认阈值不应提示: %+v", hint)
	}
	s.Usage.ContextUsed = 193000
	hint := a.ContextHintFor(s)
	if hint == nil || hint.Used != 193000 || hint.Percent != 19 || hint.Threshold != DefaultContextHintTokens {
		t.Fatalf("193K 应提示且占比 19%%: %+v", hint)
	}
	// 窗口优先供应商设置,不用 agent 报的保守值。
	a.Prefs.Providers = []Provider{{Models: []ModelSpec{{ID: "m", ContextWindow: 200000}}}}
	if hint := a.ContextHintFor(s); hint == nil || hint.Window != 200000 || hint.Percent != 96 {
		t.Fatalf("窗口应优先设置 200K: %+v", hint)
	}
	// 可配阈值与关闭。
	a.Prefs.ContextHintTokens = 300000
	if hint := a.ContextHintFor(s); hint != nil {
		t.Fatalf("阈值调到 300K 后 193K 不应提示: %+v", hint)
	}
	a.Prefs.ContextHintTokens = -1
	s.Usage.ContextUsed = 900000
	if hint := a.ContextHintFor(s); hint != nil {
		t.Fatalf("负数关闭后不应提示: %+v", hint)
	}
	// 没有用量不猜。
	a.Prefs.ContextHintTokens = 0
	if hint := a.ContextHintFor(&Session{ID: 2}); hint != nil {
		t.Fatalf("无用量不应提示: %+v", hint)
	}
}

func TestReasoningShare(t *testing.T) {
	if pct, ok := ReasoningShare(&Usage{OutputTokens: 293000, ReasoningTokens: 284000}); !ok || pct != 96 {
		t.Fatalf("284K/293K 应为 96%%: pct=%d ok=%v", pct, ok)
	}
	if _, ok := ReasoningShare(&Usage{OutputTokens: 293000}); ok {
		t.Fatal("供应商没报思考 token 时不应显示占比")
	}
	if _, ok := ReasoningShare(nil); ok {
		t.Fatal("nil 用量不应显示占比")
	}
	if pct, ok := ReasoningShare(&Usage{OutputTokens: 100, ReasoningTokens: 150}); !ok || pct != 100 {
		t.Fatalf("占比应夹到 100: pct=%d ok=%v", pct, ok)
	}
}

// TestBotReasoningElapsed 守思考耗时累加:同段 chunk 间隔计入,
// 新段首 chunk 与异常大间隔不计(工具时间不算思考)。
func TestBotReasoningElapsed(t *testing.T) {
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "bot"}},
		Sessions: []*Session{{
			ID: 2, BotID: 1,
			Messages: []*Message{{
				ID: 3, Role: RoleAssistant, Streaming: true,
				Parts: []Part{{Kind: PartReasoning, Text: "想", Open: true}},
			}},
		}},
	}
	m := a.Sessions[0].Messages[0]
	m.lastReasoningAt = time.Now().Add(-time.Minute)
	a.BotReasoning(1, 3, "继续想")
	if m.ReasoningElapsed < 59*time.Second || m.ReasoningElapsed > 61*time.Second {
		t.Fatalf("同段间隔应累加约 1 分钟: %v", m.ReasoningElapsed)
	}
	// 异常大间隔(断流/等待)不计。
	m.lastReasoningAt = time.Now().Add(-time.Hour)
	a.BotReasoning(1, 3, "又想")
	if m.ReasoningElapsed > 61*time.Second {
		t.Fatalf("异常大间隔不应计入: %v", m.ReasoningElapsed)
	}
}
