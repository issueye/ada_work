package app

import (
	"path/filepath"
	"testing"
	"time"
)

func TestBotUsageUpdatesSessionAndPersists(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "bot", Workspace: t.TempDir()}},
		Sessions: []*Session{{
			ID: 2, BotID: 1, Title: "usage",
			Messages: []*Message{{ID: 3, Role: RoleAssistant, At: time.Now()}},
		}},
	}
	a.BotUsage(1, 3, Usage{
		InputTokens: 100, OutputTokens: 20, CacheRead: 60,
		ContextUsed: 120, ContextWindow: 8192, Model: "deepseek-chat",
	})
	s := a.SessionByID(2)
	if s == nil || s.Usage == nil {
		t.Fatal("用量没有写到会话")
	}
	if s.Usage.InputTokens != 100 || s.Usage.CacheRead != 60 || s.Usage.ContextWindow != 8192 {
		t.Fatalf("用量字段不符: %+v", s.Usage)
	}
	if s.Usage.At.IsZero() {
		t.Fatal("应记录时间")
	}

	// 供应商没报用量(全 0)时不覆盖上一轮,避免显示假 0%。
	a.BotUsage(1, 3, Usage{})
	if s.Usage.InputTokens != 100 {
		t.Fatalf("全 0 用量不应覆盖: %+v", s.Usage)
	}

	// 重启后仍能看到上一轮用量。
	a2 := &App{}
	a2.restore()
	if a2.SessionByID(2) == nil || a2.SessionByID(2).Usage == nil {
		t.Fatalf("重启后用量丢失: %+v", a2.Sessions)
	}
	if a2.SessionByID(2).Usage.CacheRead != 60 {
		t.Fatalf("重启后用量恢复不符: %+v", a2.SessionByID(2).Usage)
	}
}

func TestContextWindowFor(t *testing.T) {
	p := Prefs{Providers: []Provider{{
		ID: "p", Models: []ModelSpec{
			{ID: "a", ContextWindow: 32000},
			{ID: "b", ContextWindow: 0},
		},
	}}}
	a := &App{Prefs: p}
	if got := a.ContextWindowFor("a"); got != 32000 {
		t.Fatalf("ContextWindowFor(a) = %d", got)
	}
	if got := a.ContextWindowFor("b"); got != 0 {
		t.Fatalf("没有配置上限时应返回 0: %d", got)
	}
	if got := a.ContextWindowFor("missing"); got != 0 {
		t.Fatalf("未知模型应返回 0: %d", got)
	}
}
