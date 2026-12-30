package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 恢复时查机器人自己的工作区(常驻进程用自己的目录)。
func TestRestoreChecksOwnWorkspace(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	dir := t.TempDir()
	baseWS := filepath.Join(dir, "基准")
	if err := os.MkdirAll(baseWS, 0o755); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(dir, "不存在的目录")

	a := &App{Bots: []*Bot{
		{ID: 1, Name: "甲", Workspace: dir},
		{ID: 2, Name: "乙", Workspace: dir},
	}}
	a.normalizeRestored()
	for _, b := range a.Bots {
		if b.State != BotStopped || b.Err != "" {
			t.Fatalf("自己目录在应可用: %+v", b)
		}
	}

	// 自己目录没了:标出来,错误指的是自己的目录。
	b := &App{Bots: []*Bot{
		{ID: 1, Name: "甲", Workspace: gone},
		{ID: 2, Name: "乙", Workspace: dir},
	}}
	b.normalizeRestored()
	if b.Bots[0].State != BotError || !strings.Contains(b.Bots[0].Err, gone) {
		t.Fatalf("自己目录没了应标出: %+v", b.Bots[0])
	}
	if b.Bots[1].State != BotStopped {
		t.Fatalf("乙不受甲目录影响: %+v", b.Bots[1])
	}

}
