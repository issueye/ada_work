package ui

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// dialogFrame 等弹窗的入场动画播完再画一帧,和其它弹窗用例的节奏一致。
// 排队打开的弹窗(等上一个退场)在第一帧末尾才被放行,要再过一会儿、多画一帧才看得见。
func dialogFrame(tt *mui.Tester) {
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
}

// restartCountingEngine 只数进程起了几次、停了几次。
type restartCountingEngine struct{ starts, stops int }

func (e *restartCountingEngine) Start(*app.Bot) error                    { e.starts++; return nil }
func (e *restartCountingEngine) Stop(int) error                          { e.stops++; return nil }
func (e *restartCountingEngine) Send(*app.Bot, int, string, int) error   { return nil }
func (e *restartCountingEngine) Cancel(int, int) error                   { return nil }
func (e *restartCountingEngine) Approve(int, string, bool, string) error { return nil }
func (e *restartCountingEngine) Close() error                            { return nil }

// 一次保存里连着改项目组路径、共享插件、基准工作区:每一样都要成员换进程,
// 但每个成员只换一次,不是改几样就起停几轮。
func TestTeamEditRestartsEachMemberOnce(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	eng := &restartCountingEngine{}
	a.Engine = eng
	a.Bots[0].State, a.Bots[1].State = app.BotRunning, app.BotRunning

	u.openTeamEdit(tm)
	u.teamDraftHome = t.TempDir()
	u.teamSharePlugins = false
	u.teamDraftWS = t.TempDir()
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	dialogFrame(tt)
	if tm.Home == "" || tm.SharePlugins || tm.Workspace != u.teamDraftWS {
		t.Fatalf("三样都应保存: home=%q share=%v ws=%q", tm.Home, tm.SharePlugins, tm.Workspace)
	}
	if eng.stops != 2 || eng.starts != 2 {
		t.Fatalf("两个成员各换一次进程就好: stops=%d starts=%d", eng.stops, eng.starts)
	}
	if u.teamUp || u.teamErr != "" {
		t.Fatalf("保存后应关掉对话框: up=%v err=%q", u.teamUp, u.teamErr)
	}
}

// 隔离模式在对话框里选:下拉里只有实现了的两种,选了什么建出来就是什么。
func TestTeamDialogIsolationSelect(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir(), Icon: "bot", Color: "#7858f9"},
		{ID: 2, Name: "小B", Workspace: t.TempDir(), Icon: "bot", Color: "#12a"},
	}}
	u := New(a)
	u.teamUp = true
	u.teamDraftName = "前端组"
	u.teamDraftWS = t.TempDir()
	u.teamDraftHome = t.TempDir()
	u.teamDraftLeader = 1
	u.teamDraftMembers = map[int]bool{1: true, 2: true}
	u.teamSharePlugins = true
	// 没碰过下拉的草稿是空的:对话框里退回默认的项目副本。
	u.teamDraftIsolation = ""

	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if _, ok := tt.Find("项目副本（copy）"); !ok {
		t.Fatal("默认应显示项目副本")
	}
	if err := tt.Click("项目副本（copy）"); err != nil {
		t.Fatalf("打开隔离模式下拉失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	teamShot(t, tt, "team-isolation-picker.png")
	if err := tt.Click("共享工作区（shared）"); err != nil {
		t.Fatalf("选共享工作区失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("点创建失败: %v", err)
	}
	dialogFrame(tt)
	if len(a.Teams) != 1 || a.Teams[0].Isolation != app.TeamIsolationShared {
		t.Fatalf("下拉选的隔离模式应随建组生效: %+v", a.Teams)
	}
}

// 什么都不改直接保存:shared 不该被悄悄改回默认的 copy。
func TestTeamEditKeepsSharedIsolation(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2},
		Isolation: app.TeamIsolationShared,
	})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openTeamEdit(tm)
	if u.teamDraftIsolation != app.TeamIsolationShared {
		t.Fatalf("编辑时应带出原来的隔离模式: %q", u.teamDraftIsolation)
	}
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	dialogFrame(tt)
	if tm.Isolation != app.TeamIsolationShared {
		t.Fatalf("保存后隔离模式应保持 shared: %q", tm.Isolation)
	}

	// 概览用给人看的名字,而不是裸的 copy/shared。
	u.teamOverviewPage = true
	u.teamOverviewID = tm.ID
	tt.Frame()
	dialogFrame(tt)
	if _, ok := tt.Find("隔离模式：共享工作区（shared）"); !ok {
		t.Fatal("概览应显示隔离模式的名字")
	}
}

// 存量数据里的 worktree 组(以前选了会被原样保存):编辑时退回 copy 并说明原因,
// 保存后就能正常派单。
func TestTeamEditLegacyWorktreeFallsBackToCopy(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "老组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	tm.Isolation = app.TeamIsolationWorktree

	u := New(a)
	u.openTeamEdit(tm)
	if u.teamDraftIsolation != app.TeamIsolationCopy {
		t.Fatalf("草稿应退回 copy: %q", u.teamDraftIsolation)
	}
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if _, ok := tt.Find("这个项目组存的是尚未实现的 worktree 隔离，任务不会派发；选一种模式并保存即可恢复。"); !ok {
		t.Fatal("应说明这个组存的是没实现的 worktree")
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	dialogFrame(tt)
	if tm.Isolation != app.TeamIsolationCopy {
		t.Fatalf("保存后应改成 copy: %q", tm.Isolation)
	}
}

// 移出的成员手上还有在途任务:先问一句,确认后才动手。
func TestTeamEditRemoveBusyMemberAsksFirst(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
		{ID: 3, Name: "小C", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2, 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := &app.TeamTask{ID: 9, TeamID: tm.ID, BotID: 2, Title: "修复登录页", Status: app.TeamTaskRunning}
	a.Tasks = append(a.Tasks, task)

	u := New(a)
	u.openTeamEdit(tm)
	// 取消勾选小B(手上有在途任务)和小C(空闲)。
	u.teamDraftMembers[2] = false
	u.teamDraftMembers[3] = false
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	// 先问一句:这时候什么都没改。
	if !tm.HasMember(2) || !tm.HasMember(3) || task.Status != app.TeamTaskRunning {
		t.Fatal("确认之前不该移出成员或动任务")
	}
	dialogFrame(tt)
	if _, ok := tt.Find("移出有在途任务的成员？"); !ok {
		t.Fatal("应先确认再移出有在途任务的成员")
	}
	if _, ok := tt.Find("小B 手上还有排队或进行中的任务。"); !ok {
		t.Fatal("确认框应点出是谁、有多少在途任务")
	}
	teamShot(t, tt, "team-remove-confirm.png")

	// 取消:回到编辑对话框,草稿还在,谁也没被移出。
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点取消失败: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if !u.teamUp || u.teamRemoveUp {
		t.Fatalf("取消后应回到编辑对话框: teamUp=%v removeUp=%v", u.teamUp, u.teamRemoveUp)
	}
	if !tm.HasMember(2) || !tm.HasMember(3) || task.Status != app.TeamTaskRunning {
		t.Fatal("取消后成员和任务都应保持原样")
	}

	// 再保存并确认:移出生效,在途任务被取消。
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("再次点保存失败: %v", err)
	}
	dialogFrame(tt)
	if err := tt.Click("移出"); err != nil {
		t.Fatalf("点移出失败: %v", err)
	}
	dialogFrame(tt)
	if tm.HasMember(2) || tm.HasMember(3) {
		t.Fatalf("确认后成员应被移出: %+v", tm.Members)
	}
	if task.Status != app.TeamTaskCanceled {
		t.Fatalf("在途任务应被取消: %q", task.Status)
	}
	if u.teamUp || u.teamRemoveUp || u.teamRemoveApply != nil {
		t.Fatalf("保存后两个弹窗都应关掉: teamUp=%v removeUp=%v", u.teamUp, u.teamRemoveUp)
	}
}

// 移出的成员都是空闲的:不打扰,直接保存。
func TestTeamEditRemoveIdleMemberNoConfirm(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
		{ID: 3, Name: "小C", Workspace: t.TempDir()},
	}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2, 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := &app.TeamTask{ID: 9, TeamID: tm.ID, BotID: 2, Title: "修复登录页", Status: app.TeamTaskRunning}
	a.Tasks = append(a.Tasks, task)

	u := New(a)
	u.openTeamEdit(tm)
	// 只取消勾选空闲的小C;小B 手上有活,但没被移出。
	u.teamDraftMembers[3] = false
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	dialogFrame(tt)
	if tm.HasMember(3) {
		t.Fatal("空闲成员应直接移出")
	}
	if !tm.HasMember(2) || task.Status != app.TeamTaskRunning {
		t.Fatal("没被移出的成员和它的任务不应受影响")
	}
	if u.teamRemoveUp || u.teamRemoveApply != nil {
		t.Fatal("移出空闲成员不该弹确认")
	}
}

// TestTeamDialogCopyExcludeDraft 守住副本排除草稿：编辑时带出规则与
// gitignore 有效值，多行拆行丢空行。
func TestTeamDialogCopyExcludeDraft(t *testing.T) {
	isolateStatePath(t)
	off := false
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1},
		CopyExclude: []string{"coverage", "!dist"}, CopyUseGitignore: &off,
	})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openTeamEdit(tm)
	if u.teamDraftCopyExclude != "coverage\n!dist" {
		t.Fatalf("编辑草稿应带出排除规则: %q", u.teamDraftCopyExclude)
	}
	if u.teamDraftUseGitignore {
		t.Fatal("gitignore 开关草稿应为关")
	}
	got := parseTeamCopyExcludeDraft(" coverage \n\npackages/*/dist\n")
	if len(got) != 2 || got[0] != "coverage" || got[1] != "packages/*/dist" {
		t.Fatalf("拆行不对: %v", got)
	}
	u.openTeamDialog(nil)
	if u.teamDraftCopyExclude != "" || !u.teamDraftUseGitignore {
		t.Fatalf("新建草稿应为空规则+默认开 gitignore: %q %v",
			u.teamDraftCopyExclude, u.teamDraftUseGitignore)
	}
}
