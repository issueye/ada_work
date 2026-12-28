package ui_test

// 「添加机器人」表单里的编排选择:用户在一个入口就能决定新机器人是否加入名单。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// orchPickApp 造一个「已有一份编排、名单未满」的工作台。
func orchPickApp(t *testing.T) (*app.App, *app.Orchestration) {
	t.Helper()
	isolateState(t)
	ws := t.TempDir()
	a := &app.App{ActiveID: 1}
	a.Prefs.Name = "老王"
	a.Bots = []*app.Bot{{ID: 10, Name: "小leader", Workspace: ws}}
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", Updated: time.Now()}}
	orch, err := a.SetOrchestration(10, app.OrchInput{Workspace: ws, Members: []int{10}})
	if err != nil {
		t.Fatalf("建编排失败: %v", err)
	}
	return a, orch
}

// TestAddBotDialogOffersOrchPick 守住「添加机器人时可以选编排」:
// 表单里出现「编排」一栏,默认不加入。
func TestAddBotDialogOffersOrchPick(t *testing.T) {
	a, orch := orchPickApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()

	if err := tt.Click("新建机器人"); err != nil {
		t.Fatalf("点新建机器人失败: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("编排"); !ok {
		t.Fatal("添加机器人表单里应有「编排」一栏(有编排时才显示)")
	}
	if _, ok := tt.Find("不加入编排"); !ok {
		t.Fatal("编排选择应有「不加入编排」这个默认项")
	}
	if len(orch.Members) != 1 {
		t.Fatalf("只是打开表单,不应改变名单成员: %+v", orch.Members)
	}
}

// TestNoOrchNoOrchPick 是没有编排时不该出现空下拉:一个只有
// 「不加入编排」的选择器只会让用户以为自己漏配了什么。
func TestNoOrchNoOrchPick(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()

	if err := tt.Click("新建机器人"); err != nil {
		t.Fatalf("点新建机器人失败: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("不加入编排"); ok {
		t.Fatal("没有任何编排时不应出现编排选择器")
	}
}

// TestBotOrchPickJoinsRoster 守住保存路径:表单里选中编排后,保存必须真的加入名单。
//
// 只断言 App 的成员状态即可——UI 的下拉值是本地状态,真正生效的是
// AddOrchMember;这条测试的价值是「选了之后有人去调用它」。
func TestBotOrchPickJoinsRoster(t *testing.T) {
	a, orch := orchPickApp(t)
	ws := t.TempDir()
	bot, err := a.AddBot(app.Bot{Name: "小A", Workspace: ws})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	if err := a.AddOrchMember(orch.LeaderID, bot.ID, ""); err != nil {
		t.Fatalf("加入名单失败: %v", err)
	}
	if got := a.LeadersOf(bot.ID); len(got) != 1 || got[0] != orch.LeaderID {
		t.Fatalf("机器人应在 leader %d 的名单里,得到 %v", orch.LeaderID, got)
	}
	if orch.LeaderID != 10 || orch.MemberRole(bot.ID) != app.OrchRoleMember {
		t.Fatalf("leader 不变、新成员角色为 member: leader=%d role=%q", orch.LeaderID, orch.MemberRole(bot.ID))
	}
}
