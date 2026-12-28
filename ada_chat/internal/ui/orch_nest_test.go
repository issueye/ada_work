package ui_test

// 侧栏只列机器人(平铺):编排成员不再嵌在组行下面,被多个 leader
// 引用的成员也只出现一行;名单关系在协作页里看。

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// orchNestApp 造一份「一个 leader + 名单成员 + 名单外机器人」的最小现场。
func orchNestApp(t *testing.T) (*app.App, *app.Orchestration, *app.Bot, *app.Bot) {
	t.Helper()
	isolateState(t)
	ws := t.TempDir()
	a := &app.App{ActiveID: 1}
	a.Prefs.Name = "老王"
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", Updated: time.Now()}}
	leader := &app.Bot{ID: 1, Name: "甲 leader", Workspace: ws, State: app.BotStopped}
	member := &app.Bot{ID: 2, Name: "甲成员", Workspace: ws, State: app.BotStopped}
	free := &app.Bot{ID: 3, Name: "乙散兵", Workspace: t.TempDir(), State: app.BotStopped}
	a.Bots = []*app.Bot{leader, member, free}
	orch, err := a.SetOrchestration(1, app.OrchInput{Workspace: ws, Members: []int{1, 2}})
	if err != nil {
		t.Fatalf("建编排失败: %v", err)
	}
	return a, orch, member, free
}

// TestSidebarBotsFlat 守住侧栏平铺:leader、成员、名单外机器人同级排列,
// 没有组行、未分组段与展开组员按钮;会话缩进一致。
func TestSidebarBotsFlat(t *testing.T) {
	a, _, member, free := orchNestApp(t)
	a.Sessions = []*app.Session{
		{ID: 1, Title: "丙会话", BotID: member.ID, Updated: time.Now()},
		{ID: 2, Title: "丁会话", BotID: free.ID, Updated: time.Now()},
	}
	a.ActiveID = 1

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	for _, gone := range []string{"未分组", "展开组员", "收起组员"} {
		if _, ok := tt.Find(gone); ok {
			t.Fatalf("侧栏不应再出现 %q: %v", gone, tt.Texts())
		}
	}
	// 机器人默认都收起会话；逐个展开后再量缩进。
	for i := 0; i < 2; i++ {
		if err := tt.Click("展开会话"); err != nil {
			t.Fatalf("展开第 %d 个机器人的会话失败: %v", i+1, err)
		}
		tt.Frame()
	}
	leaderInfo, ok := tt.Find("甲 leader")
	if !ok {
		t.Fatal("leader 机器人应显示在侧栏")
	}
	memberInfo, ok := tt.Find("甲成员")
	if !ok {
		t.Fatal("成员机器人应显示在侧栏")
	}
	freeInfo, ok := tt.Find("乙散兵")
	if !ok {
		t.Fatal("名单外机器人应照常显示")
	}
	if memberInfo.Y <= leaderInfo.Y || freeInfo.Y <= memberInfo.Y {
		t.Fatalf("机器人应按顺序平铺: leader.y=%.1f member.y=%.1f free.y=%.1f",
			leaderInfo.Y, memberInfo.Y, freeInfo.Y)
	}
	if memberInfo.X != freeInfo.X {
		t.Fatalf("成员与名单外机器人应同级: member.x=%.1f free.x=%.1f", memberInfo.X, freeInfo.X)
	}
	inSession, ok := tt.Find("丙会话")
	if !ok {
		t.Fatal("成员的会话应显示在成员下面")
	}
	outSession, ok := tt.Find("丁会话")
	if !ok {
		t.Fatal("名单外机器人的会话应照常显示")
	}
	if inSession.X != outSession.X {
		t.Fatalf("会话缩进应一致: in.x=%.1f out.x=%.1f", inSession.X, outSession.X)
	}
	shot(t, tt, "sidebar-bots-flat.png")
}

// TestSidebarMultiLeaderMemberSingleRow 守住多 leader 引用:同一成员在
// 两个名单里,侧栏也只有一行机器人。
func TestSidebarMultiLeaderMemberSingleRow(t *testing.T) {
	a, _, member, _ := orchNestApp(t)
	second := &app.Bot{ID: 4, Name: "乙 leader", Workspace: t.TempDir(), State: app.BotStopped}
	a.Bots = append(a.Bots, second)
	if _, err := a.SetOrchestration(4, app.OrchInput{Workspace: t.TempDir(), Members: []int{4, member.ID}}); err != nil {
		t.Fatalf("建第二份编排失败: %v", err)
	}
	if got := a.LeadersOf(member.ID); len(got) != 2 {
		t.Fatalf("前提:成员应在两个名单里: %v", got)
	}

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	rows := 0
	for _, n := range tt.AccessAll() {
		if n.Role == mygoui.RoleButton && n.Name == "甲成员" {
			rows++
		}
	}
	if rows != 1 {
		t.Fatalf("多 leader 引用的成员侧栏应只有一行,实际 %d 行", rows)
	}
	shot(t, tt, "sidebar-multi-leader.png")
}
