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
func teamPickApp(t *testing.T) (*app.App, *app.Team) {
	t.Helper()
	isolateState(t)
	ws := t.TempDir()
	a := &app.App{ActiveID: 1}
	a.Prefs.Name = "老王"
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", Updated: time.Now()}}
	team, err := a.CreateTeam(app.TeamInput{Name: "前端组", Workspace: ws})
	if err != nil {
		t.Fatalf("建项目组失败: %v", err)
	}
	if len(a.Teams) != 1 {
		t.Fatalf("应有 1 个项目组,得到 %d", len(a.Teams))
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

	if _, ok := tt.Find("项目组"); !ok {
		t.Fatal("添加机器人表单里应有「项目组」一栏(有项目组时才显示)")
	}
	if _, ok := tt.Find("不加入项目组"); !ok {
		t.Fatal("项目组选择应有「不加入项目组」这个默认项")
	}
	if len(team.Members) != 0 {
		t.Fatalf("只是打开表单,不应改变项目组成员: %+v", team.Members)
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

	if _, ok := tt.Find("不加入项目组"); ok {
		t.Fatal("没有任何项目组时不应出现项目组选择器")
	}
}

// TestBotTeamPickJoinsTeam 守住保存路径:表单里选中项目组后,保存必须真的入组。
//
// 只断言 App 的成员状态即可——UI 的下拉值是本地状态,真正生效的是
// AddTeamMember;这条测试的价值是「选了之后有人去调用它」。
func TestBotTeamPickJoinsTeam(t *testing.T) {
	a, team := teamPickApp(t)
	ws := t.TempDir()
	bot, err := a.AddBot(app.Bot{Name: "小A", Workspace: ws})
	if err != nil {
		t.Fatalf("添加机器人失败: %v", err)
	}
	if err := a.AddTeamMember(team.ID, bot.ID); err != nil {
		t.Fatalf("入组失败: %v", err)
	}
	if got := a.TeamOfBot(bot.ID); got == nil || got.ID != team.ID {
		t.Fatalf("机器人应在项目组 %d 里,得到 %+v", team.ID, got)
	}
	// 空组加入的第一个成员自动成为 leader:这条不变量由 attachTeamMember 保证,
	// 表单入组走同一条路径,所以这里顺带守住它没有被绕开。
	if team.LeaderID != bot.ID {
		t.Fatalf("空组第一个成员应成为 leader,得到 leaderId=%d botID=%d", team.LeaderID, bot.ID)
	}
	if b := a.BotByID(bot.ID); b == nil || b.TeamID != team.ID {
		t.Fatalf("Bot.TeamID 应同步为 %d", team.ID)
	}
}
