package ui_test

// 项目组下的机器人显示到项目组下面:侧栏是一棵树——组 → 组员 → 会话,
// 没进组的机器人才各占一级。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// teamNestApp 造一份「一个项目组 + 组里一个机器人 + 组外一个机器人」的最小现场。
func teamNestApp(t *testing.T) (*app.App, *app.Orchestration, *app.Bot, *app.Bot) {
	t.Helper()
	isolateState(t)
	ws := t.TempDir()
	a := &app.App{ActiveID: 1}
	a.Prefs.Name = "老王"
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", Updated: time.Now()}}
	leader := &app.Bot{ID: 1, Name: "前端组", Workspace: ws, State: app.BotStopped}
	member := &app.Bot{ID: 2, Name: "甲组员", Workspace: ws, State: app.BotStopped}
	free := &app.Bot{ID: 3, Name: "乙散兵", Workspace: t.TempDir(), State: app.BotStopped}
	a.Bots = []*app.Bot{leader, member, free}
	team, err := a.SetOrchestration(1, app.OrchInput{Workspace: ws, Members: []int{1, 2}})
	if err != nil {
		t.Fatalf("建编排失败: %v", err)
	}
	return a, team, member, free
}

// TestOrchMembersNestUnderTeam 守住「组员机器人显示在项目组下面」:
// 组员行排在项目组行下方、组外机器人之前;组员的会话比组外机器人的会话
// 再深一层缩进,证明多了「组」这一级。
func TestOrchMembersNestUnderTeam(t *testing.T) {
	a, _, member, free := teamNestApp(t)
	// 两边都带一条会话:会话行的位置能反映出它挂在几级目录下。
	a.Sessions = []*app.Session{
		{ID: 1, Title: "丙会话", BotID: member.ID, Updated: time.Now()},
		{ID: 2, Title: "丁会话", BotID: free.ID, Updated: time.Now()},
	}
	a.ActiveID = 1

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	if err := tt.Click("展开组员"); err != nil {
		t.Fatalf("默认全收起后展开组员失败: %v", err)
	}
	tt.Frame()
	// leader/组员/组外机器人默认都收起会话；逐个展开后再量嵌套缩进。
	for i := 0; i < 2; i++ {
		if err := tt.Click("展开会话"); err != nil {
			t.Fatalf("展开第 %d 个机器人的会话失败: %v", i+1, err)
		}
		tt.Frame()
	}

	team, ok := tt.Find("前端组")
	if !ok {
		t.Fatal("项目组行应显示")
	}
	memberInfo, ok := tt.Find("甲组员")
	if !ok {
		t.Fatal("组员机器人应显示在侧栏")
	}
	botInfo, ok := tt.Find("乙散兵")
	if !ok {
		t.Fatal("没进组的机器人应照常显示")
	}
	inTeamSession, ok := tt.Find("丙会话")
	if !ok {
		t.Fatal("组员的会话应显示在组员下面")
	}
	outSession, ok := tt.Find("丁会话")
	if !ok {
		t.Fatal("组外机器人的会话应照常显示")
	}

	if memberInfo.Y <= team.Y {
		t.Fatalf("组员应排在项目组行下方: team.y=%.1f member.y=%.1f", team.Y, memberInfo.Y)
	}
	if botInfo.Y <= memberInfo.Y {
		t.Fatalf("没进组的机器人应排在项目组之后: member.y=%.1f free.y=%.1f", memberInfo.Y, botInfo.Y)
	}
	// 组员的会话 = 组(1 级) + 组员(1 级) + 会话缩进;组外机器人的会话少一级。
	if inTeamSession.X <= outSession.X {
		t.Fatalf("组员的会话应比组外机器人的会话更深一层: inTeam.x=%.1f out.x=%.1f",
			inTeamSession.X, outSession.X)
	}
	if inTeamSession.Y <= memberInfo.Y {
		t.Fatalf("会话应排在组员行下方: member.y=%.1f session.y=%.1f", memberInfo.Y, inTeamSession.Y)
	}
	if _, ok := tt.Find("未分组"); !ok {
		t.Fatal("有项目组时,组外机器人应有一段小标题")
	}
	shot(t, tt, "sidebar-team-nest.png")
}

// TestTeamCollapseHidesMembers 守住折叠按钮:收起后组员从侧栏消失,展开又回来。
//
// 用文本出现次数而不是 Find 判定:会话区标题也可能显示机器人名,
// 一个「还在」的假阳性会把折叠的回归测试变成永远通过。
func TestTeamCollapseHidesMembers(t *testing.T) {
	a, _, _, _ := teamNestApp(t)

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	if _, ok := tt.Find("展开组员"); !ok {
		t.Fatalf("默认应整组收起，项目组行应显示「展开组员」: %v", tt.Texts())
	}
	if err := tt.Click("展开组员"); err != nil {
		t.Fatalf("点展开组员失败: %v", err)
	}
	tt.Frame()
	before := countText(tt, "甲组员")
	if before == 0 {
		t.Fatalf("展开后应显示组员: %v", tt.Texts())
	}

	if err := tt.Click("收起组员"); err != nil {
		t.Fatalf("点收起组员失败: %v", err)
	}
	tt.Frame()
	if got := countText(tt, "甲组员"); got >= before {
		t.Fatalf("收起后组员不应再显示: %d -> %d", before, got)
	}
	if _, ok := tt.Find("展开组员"); !ok {
		t.Fatal("收起后按钮应变成「展开组员」")
	}

	if err := tt.Click("展开组员"); err != nil {
		t.Fatalf("点展开组员失败: %v", err)
	}
	tt.Frame()
	if got := countText(tt, "甲组员"); got != before {
		t.Fatalf("展开后组员应重新出现: %d -> %d", before, got)
	}
	shot(t, tt, "sidebar-team-collapsed.png")
}
