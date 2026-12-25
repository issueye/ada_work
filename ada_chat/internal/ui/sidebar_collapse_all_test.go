package ui_test

import (
	"math"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestSidebarAllCollapsedOnOpenAndButton 守住左侧树的打开默认态与「全部收起」：
// 每次 New 时项目组只留组行、机器人只留机器人行（组员/会话都隐藏）。
// 全部收起按钮位于最下面的「未分组」分组标题右侧（同时有项目组与组外机器人时），
// 它把已经展开的组员与会话一并收回；顶层组名/机器人行仍在。
func TestSidebarAllCollapsedOnOpenAndButton(t *testing.T) {
	a, _, member, free := teamNestApp(t)
	a.Sessions = []*app.Session{
		{ID: 1, Title: "甲会话", BotID: member.ID, Updated: time.Now()},
		{ID: 2, Title: "乙会话", BotID: free.ID, Updated: time.Now()},
	}
	a.ActiveID = 1

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	memberBase := countText(tt, "甲组员")
	sessionBase := countText(tt, "甲会话")
	if _, ok := tt.Find("展开组员"); !ok {
		t.Fatalf("打开时应默认收起组员并显示「展开组员」\n文本: %v", tt.Texts())
	}
	if _, ok := tt.Find("收起组员"); ok {
		t.Fatal("打开时不应处于展开组员的默认态")
	}
	if got := countText(tt, "甲组员"); got != memberBase {
		t.Fatalf("默认全收起时不应多出组员的侧栏行: %d -> %d", memberBase, got)
	}
	if got := countText(tt, "甲会话"); got >= 2 {
		t.Fatal("默认全收起时侧栏不应显示会话行")
	}
	if _, ok := tt.Find("前端组"); !ok {
		t.Fatal("全收起仍应显示顶层项目组行")
	}
	if _, ok := tt.Find("乙散兵"); !ok {
		t.Fatal("全收起仍应显示未分组机器人行")
	}
	if _, ok := tt.Find("展开会话"); !ok {
		t.Fatal("未分组机器人的会话也应默认收起")
	}
	ungrouped, ok := tt.Find("未分组")
	if !ok {
		t.Fatal("同时存在项目组与组外机器人时应显示未分组标题")
	}
	collapse, ok := tt.AccessByRole(mui.RoleButton, "全部收起")
	if !ok {
		t.Fatalf("应提供全部收起按钮: %v", tt.AccessAll())
	}
	collapseCount := 0
	for _, n := range tt.AccessAll() {
		if n.Role == mui.RoleButton && n.Name == "全部收起" {
			collapseCount++
		}
	}
	if collapseCount != 1 {
		t.Fatalf("全局全部收起只应有一个入口，实际 %d", collapseCount)
	}
	if collapse.Bounds.X <= ungrouped.X+ungrouped.W {
		t.Fatalf("全部收起应位于未分组标题右侧: collapse=%+v ungrouped=%+v", collapse.Bounds, ungrouped)
	}
	if math.Abs(float64((collapse.Bounds.Y+collapse.Bounds.H/2)-(ungrouped.Y+ungrouped.H/2))) > 1 {
		t.Fatalf("全部收起应与未分组标题同一行并垂直居中: collapse=%+v ungrouped=%+v", collapse.Bounds, ungrouped)
	}
	shot(t, tt, "sidebar-all-collapsed-on-open.png")

	// 展开组员，再展开 leader/组员/散兵三行的会话。
	if err := tt.Click("展开组员"); err != nil {
		t.Fatalf("展开组员失败: %v", err)
	}
	tt.Frame()
	if got := countText(tt, "甲组员"); got <= memberBase {
		t.Fatalf("展开组员后侧栏应出现组员行: %d -> %d", memberBase, got)
	}
	for i := 0; i < 2; i++ {
		if err := tt.Click("展开会话"); err != nil {
			t.Fatalf("展开第 %d 个机器人的会话失败: %v", i+1, err)
		}
		tt.Frame()
	}
	if got := countText(tt, "甲会话"); got <= sessionBase {
		t.Fatalf("展开后应显示会话行: %d -> %d", sessionBase, got)
	}
	if _, ok := tt.Find("收起组员"); !ok {
		t.Fatal("展开后组行应显示「收起组员」")
	}
	shot(t, tt, "sidebar-expanded-before-collapse-all.png")

	// 「未分组」标题右侧的「全部收起」把这一层和下一层都收回。
	if err := tt.Click("全部收起"); err != nil {
		t.Fatalf("点全部收起失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("展开组员"); !ok {
		t.Fatal("全部收起后项目组应回到收起态")
	}
	if got := countText(tt, "甲组员"); got != memberBase {
		t.Fatalf("全部收起后组员行应隐藏: %d -> %d", memberBase, got)
	}
	if got := countText(tt, "甲会话"); got != sessionBase {
		t.Fatalf("全部收起后会话行应隐藏: %d -> %d", sessionBase, got)
	}
	if _, ok := tt.Find("收起组员"); ok {
		t.Fatal("全部收起后不应还显示收起组员")
	}
	if _, ok := tt.Find("收起会话"); ok {
		t.Fatal("全部收起后不应还显示收起会话")
	}
	shot(t, tt, "sidebar-collapsed-after-all.png")

	// 再次打开界面仍然是从全部收起开始，不把上次展开的树带回来。
	u2 := ui.New(a)
	tt2 := mui.NewTester(u2.Root, 980, 760)
	tt2.Frame()
	if _, ok := tt2.Find("展开组员"); !ok {
		t.Fatal("重新打开界面时项目组应默认收起")
	}
	if got := countText(tt2, "甲组员"); got != memberBase {
		t.Fatalf("重新打开界面时组员行不应显示: %d -> %d", memberBase, got)
	}
	if _, ok := tt2.Find("展开会话"); !ok {
		t.Fatal("重新打开界面时机器人会话应默认收起")
	}
}
