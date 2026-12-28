package ui

// 批 E 第二轮协作页真保留式守卫:内容视图只建一次、等值帧零
// 重跑、切深色不重建;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestCollabRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	ws := t.TempDir()
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "leader", Workspace: ws, Icon: "bot", Color: "#5e6ad2"},
			{ID: 2, Name: "成员甲", Workspace: ws, Icon: "bot", Color: "#5e6ad2"},
		},
		ActiveID: 10,
		Sessions: []*app.Session{{ID: 10, BotID: 1, Title: "主会话",
			Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot, Updated: now}},
	}
	share := true
	if _, err := a.SetOrchestration(1, app.OrchInput{
		Workspace: ws, Members: []int{1, 2}, SharePlugins: &share,
		Isolation: app.IsolationCopy,
	}); err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openBoardCollab(1, collabTabRoster)
	tt := hostui.NewTester(u.Root(), 1180, 860)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	br := u.collabRetained
	if br == nil {
		t.Fatal("桥未创建")
	}
	if !tt.HasText("名单") || !tt.HasText("成员甲") {
		t.Fatalf("名单未画出: %v", tt.Texts())
	}
	if br.Builds != 1 {
		t.Fatalf("视图函数应只运行一次,实际 %d", br.Builds)
	}
	skips := br.Skips
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if br.Builds != 1 {
		t.Fatalf("等值帧重跑: builds=%d", br.Builds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d->%d", skips, br.Skips)
	}
	shotInternal(t, tt, "collab-retained-wide.png")
	tt.Resize(700, 860)
	tt.Frame()
	shotInternal(t, tt, "collab-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if br.Builds != 1 {
		t.Fatalf("切深色重建了视图: builds=%d", br.Builds)
	}
	shotInternal(t, tt, "collab-retained-dark.png")
}
