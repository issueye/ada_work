package app

import (
	"os"
	"path/filepath"
	"testing"
)

// TestBotUsageLiveDoesNotPersist 守住生成过程的用量快照只更新内存:
// 每一步模型调用都写 state.json 太重,最终结果才落盘。
func TestBotUsageLiveDoesNotPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	withStatePath(t, path)
	a := &App{Sessions: []*Session{{
		ID: 1, BotID: 1,
		Messages: []*Message{{ID: 2, Role: RoleAssistant, Streaming: true}},
	}}}

	a.BotUsageLive(1, 2, Usage{InputTokens: 10, OutputTokens: 2, LastInputTokens: 10, LastCacheRead: 3})
	if a.Sessions[0].Usage == nil || a.Sessions[0].Usage.InputTokens != 10 {
		t.Fatalf("实时快照应更新内存: %+v", a.Sessions[0].Usage)
	}
	if a.Sessions[0].Usage.LastInputTokens != 10 || a.Sessions[0].Usage.LastCacheRead != 3 {
		t.Fatalf("实时快照应带上最近一次调用用量: %+v", a.Sessions[0].Usage)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("实时快照不应落盘: %v", err)
	}

	a.BotUsage(1, 2, Usage{InputTokens: 20, OutputTokens: 3, LastInputTokens: 16, LastCacheRead: 12})
	if a.Sessions[0].Usage.InputTokens != 20 {
		t.Fatalf("最终用量应覆盖: %+v", a.Sessions[0].Usage)
	}
	if a.Sessions[0].Usage.LastInputTokens != 16 || a.Sessions[0].Usage.LastCacheRead != 12 {
		t.Fatalf("最终用量应带上最近一次调用用量: %+v", a.Sessions[0].Usage)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("最终用量应落盘: %v", err)
	}
}
