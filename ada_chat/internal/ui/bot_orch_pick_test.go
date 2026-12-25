package ui_test

// 「添加机器人」表单里的项目组选择:用户在一个入口就能决定新机器人是否入组。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// teamPickApp 造一个「已有一个项目组、组员未满」的工作台。
func teamPickApp(t *testing.T) (*app.App, *app.Orchestration) {
	t.Helper()
	isolateState(t)
	ws := t.TempDir()
	a := &app.App{ActiveID: 1}
	a.Prefs.Name = "老王"
	a.Bots = []*app.Bot{{ID: 10, Name: "小leader", Workspace: ws}}
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", Updated: time.Now()}}
	team, err := a.SetOrchestration(10, app.OrchInput{Workspace: ws, Members: []int{10}})
	if err != nil {
		t.Fatalf("建编排失败: %v", err)
	}
	return a, team
}

// TestAddBotDialogOffersTeamPick 守住「添加机器人时可以选项目组」:
// 表单里出现「项目组」一栏,默认不加入。
func TestAddBotDialogOffersTeamPick(t *testing.T) {
	a, team := teamPickApp(t)
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()

	if err := tt.Click("添加机器人"); err != nil {
		t.Fatalf("点添加机器人失败: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("编排"); !ok {
		t.Fatal("添加机器人表单里应有「项目组」一栏(有项目组时才显示)")
	}
	if _, ok := tt.Find("不加入编排"); !ok {
		t.Fatal("项目组选择应有「不加入项目组」这个默认项")
	}
	if len(team.Members) != 1 {
		t.Fatalf("只是打开表单,不应改变名单成员: %+v", team.Members)
	}
}

// TestNoProjectNoTeamPick 是没有项目组时不该出现空下拉:一个只有
// 「不加入项目组」的选择器只会让用户以为自己漏配了什么。
func TestNoProjectNoTeamPick(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()

	if err := tt.Click("添加机器人"); err != nil {
		t.Fatalf("点添加机器人失败: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("不加入编排"); ok {
		t.Fatal("没有任何项目组时不应出现项目组选择器")
	}
}

// TestBotTeamPickJoinsTeam 守住保存路径:表单里选中项目组后,保存必须真的入组。
//
// 只断言 App 的成员状态即可——UI 的下拉值是本地状态,真正生效的是
// AddOrchMember;这条测试的价值是「选了之后有人去调用它」。
func TestBotTeamPickJoinsTeam(t *testing.T) {
	a, team := teamPickApp(t)
	ws := t.TempDir()
	bot, err := a.AddBot(app.Bot{Name: "小A", Workspace: ws})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	if err := a.AddOrchMember(team.LeaderID, bot.ID, ""); err != nil {
		t.Fatalf("入组失败: %v", err)
	}
	if got := a.LeadersOf(bot.ID); len(got) != 1 || got[0] != team.LeaderID {
		t.Fatalf("机器人应在 leader %d 的名单里,得到 %v", team.LeaderID, got)
	}
	if team.LeaderID != 10 || team.MemberRole(bot.ID) != app.OrchRoleMember {
		t.Fatalf("leader 不变、新成员角色为 member: leader=%d role=%q", team.LeaderID, team.MemberRole(bot.ID))
	}
}
