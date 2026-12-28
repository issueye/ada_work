package ui

import (
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

// 指令面板计数器守卫(批 E):开合与等值帧不重建 retained 子树。
func TestCommandsRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2", State: app.BotRunning}},
		ActiveID: -1,
		Sessions: []*app.Session{{
			ID: -1, BotID: 1, Title: "会话", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
		}},
	}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click("指令"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	br := u.commandsRetained
	if br == nil {
		t.Fatal("指令面板桥应已创建")
	}
	built := br.Builds
	shotInternal(t, tt, "commands-retained-wide.png")
	for range 3 {
		tt.Frame()
	}
	if br.Builds != built {
		t.Fatalf("等值帧不应重建: builds=%d→%d pushes=%d skips=%d",
			built, br.Builds, br.Pushes, br.Skips)
	}
	tt.Resize(560, 860)
	tt.Frame()
	shotInternal(t, tt, "commands-retained-narrow.png")
}
