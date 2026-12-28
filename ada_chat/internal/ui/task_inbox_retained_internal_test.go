package ui

// 批 E 任务收件箱真保留式守卫:内容视图只建一次、等值帧零重跑。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestInboxRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "leader", Workspace: t.TempDir(), Icon: "bot", Color: "#5e6ad2"}},
		ActiveID: 10,
		Sessions: []*app.Session{{ID: 10, BotID: 1, Title: "主会话",
			Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot, Updated: now}},
		Inbox: []*app.InboxEntry{
			{ID: 1, Kind: app.InboxDone, BotID: 1, SessionID: 10,
				Title: "子任务完成", Detail: "明细", At: now},
			{ID: 2, Kind: app.InboxDecision, BotID: 1,
				Title: "需拍板", At: now, Reported: true},
		},
	}
	a.Prefs.InboxNotifyOff = true
	u := New(a)
	u.inboxUp = true
	tt := hostui.NewTester(u.Root(), 1180, 860)
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	br := u.inboxRetained
	if br == nil {
		t.Fatal("桥未创建")
	}
	if !tt.HasText("子任务完成") || !tt.HasText("需拍板") {
		t.Fatalf("条目未画出: %v", tt.Texts())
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
	shotInternal(t, tt, "inbox-retained-wide.png")
	tt.Resize(700, 860)
	tt.Frame()
	shotInternal(t, tt, "inbox-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if br.Builds != 1 {
		t.Fatalf("切深色重建了视图: builds=%d", br.Builds)
	}
	shotInternal(t, tt, "inbox-retained-dark.png")
}
