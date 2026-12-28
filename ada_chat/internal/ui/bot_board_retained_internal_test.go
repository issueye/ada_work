package ui

// 批 E 看板真保留式守卫:视图只建一次、等值帧零重跑、深色不重建。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestBotBoardRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots: []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		Sessions: []*app.Session{
			{ID: 1, BotID: 1, Title: "主线", Updated: now,
				Todo: &app.Todo{Steps: []app.TodoStep{
					{ID: "s1", Content: "盘点", Status: "completed", Evidence: "12 处"},
					{ID: "s2", Content: "改造", Status: "in_progress"},
				}}},
			{ID: 2, BotID: 1, Title: "旁聊", Updated: now.Add(-time.Hour)},
		},
	}
	u := New(a)
	u.openBotBoard(1)
	tt := hostui.NewTester(u.Root(), 1180, 860)
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	br := u.boardRetained
	if br == nil {
		t.Fatal("桥未创建")
	}
	if !tt.HasText("看板 · 程序员") || !tt.HasText("盘点") {
		t.Fatalf("看板未画出: %v", tt.Texts())
	}
	if br.Builds != 1 {
		t.Fatalf("视图函数应只运行一次,实际 %d", br.Builds)
	}
	rows, skips := br.rowBuilds, br.Skips
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if br.Builds != 1 || br.rowBuilds != rows {
		t.Fatalf("等值帧重跑: builds=%d rows %d->%d", br.Builds, rows, br.rowBuilds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d->%d", skips, br.Skips)
	}
	shotInternal(t, tt, "bot-board-retained-wide.png")
	tt.Resize(700, 860)
	tt.Frame()
	shotInternal(t, tt, "bot-board-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if br.Builds != 1 {
		t.Fatalf("切深色重建了视图: builds=%d", br.Builds)
	}
	shotInternal(t, tt, "bot-board-retained-dark.png")
}
