package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"math"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestSidebarAllCollapsedOnOpenAndButton 守住侧栏的打开默认态与「全部收起」：
// 每次 New 时机器人只留机器人行（会话隐藏）。全部收起按钮位于「机器人」
// 标题右侧，它把已经展开的会话一并收回；机器人行仍在。
func TestSidebarAllCollapsedOnOpenAndButton(t *testing.T) {
	isolateState(t)
	ws := t.TempDir()
	a := &app.App{ActiveID: 1}
	a.Prefs.Name = "老王"
	member := &app.Bot{ID: 2, Name: "甲成员", Workspace: ws, State: app.BotStopped}
	free := &app.Bot{ID: 3, Name: "乙散兵", Workspace: t.TempDir(), State: app.BotStopped}
	a.Bots = []*app.Bot{
		{ID: 1, Name: "甲", Workspace: ws, State: app.BotStopped},
		member, free,
	}
	a.Sessions = []*app.Session{
		{ID: 1, Title: "甲会话", BotID: member.ID, Updated: time.Now()},
		{ID: 2, Title: "乙会话", BotID: free.ID, Updated: time.Now()},
	}
	a.ActiveID = 1

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	sessionBase := countText(tt, "甲会话")
	if got := countText(tt, "甲会话"); got >= 2 {
		t.Fatal("默认全收起时侧栏不应显示会话行")
	}
	if _, ok := tt.Find("甲"); !ok {
		t.Fatal("全收起仍应显示机器人行")
	}
	if _, ok := tt.Find("甲成员"); !ok {
		t.Fatal("全收起仍应显示机器人行")
	}
	if _, ok := tt.Find("乙散兵"); !ok {
		t.Fatal("全收起仍应显示机器人行")
	}
	if _, ok := tt.Find("展开会话"); !ok {
		t.Fatal("机器人的会话应默认收起")
	}
	// 「机器人」有分段标签与分组标题两处:取与全部收起同行那处。
	collapseBtn, _ := tt.AccessByRole(mygoui.RoleButton, "全部收起")
	var heading mygoui.Rect
	ok := false
	for _, n := range tt.AccessAll() {
		if n.Name == "机器人" && n.Bounds.Y > collapseBtn.Bounds.Y-40 {
			heading, ok = n.Bounds, true
		}
	}
	if !ok {
		t.Fatal("应显示机器人标题")
	}
	collapse, ok := tt.AccessByRole(mygoui.RoleButton, "全部收起")
	if !ok {
		t.Fatalf("应提供全部收起按钮: %v", tt.AccessAll())
	}
	collapseCount := 0
	for _, n := range tt.AccessAll() {
		if n.Role == mygoui.RoleButton && n.Name == "全部收起" {
			collapseCount++
		}
	}
	if collapseCount != 1 {
		t.Fatalf("全局全部收起只应有一个入口，实际 %d", collapseCount)
	}
	if collapse.Bounds.X <= heading.X+heading.W {
		t.Fatalf("全部收起应位于机器人标题右侧: collapse=%+v heading=%+v", collapse.Bounds, heading)
	}
	if math.Abs(float64((collapse.Bounds.Y+collapse.Bounds.H/2)-(heading.Y+heading.H/2))) > 1 {
		t.Fatalf("全部收起应与机器人标题同一行并垂直居中: collapse=%+v heading=%+v", collapse.Bounds, heading)
	}
	shot(t, tt, "sidebar-all-collapsed-on-open.png")

	// 展开两个机器人的会话。
	for i := 0; i < 2; i++ {
		if err := tt.Click("展开会话"); err != nil {
			t.Fatalf("展开第 %d 个机器人的会话失败: %v", i+1, err)
		}
		tt.Frame()
	}
	if got := countText(tt, "甲会话"); got <= sessionBase {
		t.Fatalf("展开后应显示会话行: %d -> %d", sessionBase, got)
	}
	shot(t, tt, "sidebar-expanded-before-collapse-all.png")

	// 「机器人」标题右侧的「全部收起」把会话都收回。
	if err := tt.Click("全部收起"); err != nil {
		t.Fatalf("点全部收起失败: %v", err)
	}
	tt.Frame()
	if got := countText(tt, "甲会话"); got != sessionBase {
		t.Fatalf("全部收起后会话行应隐藏: %d -> %d", sessionBase, got)
	}
	if _, ok := tt.Find("收起会话"); ok {
		t.Fatal("全部收起后不应还显示收起会话")
	}
	if _, ok := tt.Find("甲成员"); !ok {
		t.Fatal("全部收起后机器人行仍应在")
	}
	shot(t, tt, "sidebar-collapsed-after-all.png")

	// 再次打开界面仍然是从全部收起开始，不把上次展开的会话带回来。
	u2 := ui.New(a)
	tt2 := hostui.NewTester(u2.Root(), 980, 760)
	tt2.Frame()
	if got := countText(tt2, "甲会话"); got != sessionBase {
		t.Fatalf("重新打开界面时会话行不应显示: %d -> %d", sessionBase, got)
	}
	if _, ok := tt2.Find("展开会话"); !ok {
		t.Fatal("重新打开界面时机器人会话应默认收起")
	}
}
