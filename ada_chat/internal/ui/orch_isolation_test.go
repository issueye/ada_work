package ui

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// dialogFrame 等弹窗的入场动画播完再画一帧,和其它弹窗用例的节奏一致。
// 排队打开的弹窗(等上一个退场)在第一帧末尾才被放行,要再过一会儿、多画一帧才看得见。
func dialogFrame(tt *hostui.Tester) {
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

// 一次保存里连着改共享插件与基准工作区:只有 leader 常驻进程受共享插件
// 影响,只换一次;成员常驻进程不跟着换。
func TestCollabEditRestartsEachMemberOnce(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	eng := &restartCountingEngine{}
	a.Engine = eng
	a.Bots[0].State, a.Bots[1].State = app.BotRunning, app.BotRunning

	u.openBoardCollab(tm.LeaderID, collabTabRoster)
	u.ensureCollabDraft(tm.LeaderID)
	u.collabSharePlugins = false
	u.collabDraftWS = t.TempDir()
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	dialogFrame(tt)
	if tm.SharePlugins || tm.Workspace != u.collabDraftWS {
		t.Fatalf("共享插件与基准工作区都应保存: share=%v ws=%q", tm.SharePlugins, tm.Workspace)
	}
	// 只有 leader 常驻进程装载编排共享插件:关掉共享只换 leader 一次,
	// 成员常驻进程用自己的工作区,不跟着换。
	if eng.stops != 1 || eng.starts != 1 {
		t.Fatalf("只应换 leader 一次进程: stops=%d starts=%d", eng.stops, eng.starts)
	}
	if u.collabErr != "" {
		t.Fatalf("保存后不应有错误: err=%q", u.collabErr)
	}
}

// 隔离模式在协作页里选:下拉里只有实现了的两种,选了什么建出来就是什么。
func TestCollabIsolationSelect(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir(), Icon: "bot", Color: "#7858f9"},
		{ID: 2, Name: "小B", Workspace: t.TempDir(), Icon: "bot", Color: "#12a"},
	}}
	u := New(a)
	u.openBoardCollab(1, collabTabRoster)
	u.ensureCollabDraft(1)
	u.collabDraftWS = t.TempDir()
	u.collabDraftMembers = map[int]bool{1: true, 2: true}
	u.collabSharePlugins = true
	// 没碰过下拉的草稿是空的:页里退回默认的项目副本。
	u.collabDraftIsolation = ""

	tt := hostui.NewTester(u.Root(), 980, 760)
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
	uiShot(t, tt, "collab-isolation-picker.png")
	if err := tt.Click("共享工作区（shared）"); err != nil {
		t.Fatalf("选共享工作区失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("开启协作"); err != nil {
		t.Fatalf("点开启协作失败: %v", err)
	}
	dialogFrame(tt)
	if orch := a.OrchestrationOf(1); orch == nil || orch.Isolation != app.IsolationShared || len(orch.Members) != 2 {
		t.Fatalf("下拉选的隔离模式应随建编排生效: %+v", orch)
	}
}

// 什么都不改直接保存:shared 不该被悄悄改回默认的 copy。
func TestCollabEditKeepsSharedIsolation(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}, Isolation: app.IsolationShared})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openBoardCollab(tm.LeaderID, collabTabRoster)
	u.ensureCollabDraft(tm.LeaderID)
	if u.collabDraftIsolation != app.IsolationShared {
		t.Fatalf("编辑时应带出原来的隔离模式: %q", u.collabDraftIsolation)
	}
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	dialogFrame(tt)
	if tm.Isolation != app.IsolationShared {
		t.Fatalf("保存后隔离模式应保持 shared: %q", tm.Isolation)
	}

	// 名单卡用给人看的名字,而不是裸的 copy/shared。
	tt.Frame()
	dialogFrame(tt)
	if !tt.HasText("隔离：共享工作区（shared）") {
		t.Fatal("名单卡应显示隔离模式的名字")
	}
}

// 存量数据里的 worktree 编排(以前选了会被原样保存):编辑时退回 copy 并说明原因,
// 保存后就能正常派单。
func TestCollabEditLegacyWorktreeFallsBackToCopy(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	tm.Isolation = app.IsolationWorktree

	u := New(a)
	u.openBoardCollab(tm.LeaderID, collabTabRoster)
	u.ensureCollabDraft(tm.LeaderID)
	if u.collabDraftIsolation != app.IsolationCopy {
		t.Fatalf("草稿应退回 copy: %q", u.collabDraftIsolation)
	}
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if _, ok := tt.Find("这份编排存的是尚未实现的 worktree 隔离，任务不会派发；选一种模式并保存即可恢复。"); !ok {
		t.Fatal("应说明这份编排存的是没实现的 worktree")
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	dialogFrame(tt)
	if tm.Isolation != app.IsolationCopy {
		t.Fatalf("保存后应改成 copy: %q", tm.Isolation)
	}
}

// 移出的成员手上还有在途任务:先问一句,确认后才动手。
func TestCollabEditRemoveBusyMemberAsksFirst(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
		{ID: 3, Name: "小C", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2, 3}})
	if err != nil {
		t.Fatal(err)
	}
	task := &app.BotTask{ID: 9, LeaderID: tm.LeaderID, BotID: 2, Title: "修复登录页", Status: app.BotTaskRunning}
	a.Tasks = append(a.Tasks, task)

	u := New(a)
	u.openBoardCollab(tm.LeaderID, collabTabRoster)
	u.ensureCollabDraft(tm.LeaderID)
	// 取消勾选小B(手上有在途任务)和小C(空闲)。
	u.collabDraftMembers[2] = false
	u.collabDraftMembers[3] = false
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	// 先问一句:这时候什么都没改。
	if !tm.HasMember(2) || !tm.HasMember(3) || task.Status != app.BotTaskRunning {
		t.Fatal("确认之前不该移出成员或动任务")
	}
	dialogFrame(tt)
	if _, ok := tt.Find("移出有在途任务的成员？"); !ok {
		t.Fatal("应先确认再移出有在途任务的成员")
	}
	if _, ok := tt.Find("小B 手上还有排队或进行中的任务。"); !ok {
		t.Fatal("确认框应点出是谁、有多少在途任务")
	}
	uiShot(t, tt, "collab-remove-confirm.png")

	// 取消:回到协作页,草稿还在,谁也没被移出。
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点取消失败: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if !u.boardCollabOpen() || u.collabRemoveUp {
		t.Fatalf("取消后应回到协作页: page=%v removeUp=%v", u.boardCollabOpen(), u.collabRemoveUp)
	}
	if !tm.HasMember(2) || !tm.HasMember(3) || task.Status != app.BotTaskRunning {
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
	if task.Status != app.BotTaskCanceled {
		t.Fatalf("在途任务应被取消: %q", task.Status)
	}
	if u.collabRemoveUp || u.collabRemoveApply != nil {
		t.Fatalf("保存后确认框应关掉: removeUp=%v", u.collabRemoveUp)
	}
}

// 移出的成员都是空闲的:不打扰,直接保存。
func TestCollabEditRemoveIdleMemberNoConfirm(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
		{ID: 3, Name: "小C", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2, 3}})
	if err != nil {
		t.Fatal(err)
	}
	task := &app.BotTask{ID: 9, LeaderID: tm.LeaderID, BotID: 2, Title: "修复登录页", Status: app.BotTaskRunning}
	a.Tasks = append(a.Tasks, task)

	u := New(a)
	u.openBoardCollab(tm.LeaderID, collabTabRoster)
	u.ensureCollabDraft(tm.LeaderID)
	// 只取消勾选空闲的小C;小B 手上有活,但没被移出。
	u.collabDraftMembers[3] = false
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	dialogFrame(tt)
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	dialogFrame(tt)
	if tm.HasMember(3) {
		t.Fatal("空闲成员应直接移出")
	}
	if !tm.HasMember(2) || task.Status != app.BotTaskRunning {
		t.Fatal("没被移出的成员和它的任务不应受影响")
	}
	if u.collabRemoveUp || u.collabRemoveApply != nil {
		t.Fatal("移出空闲成员不该弹确认")
	}
}

// TestCollabCopyExcludeDraft 守住副本排除草稿：编辑时带出规则与
// gitignore 有效值，多行拆行丢空行。
func TestCollabCopyExcludeDraft(t *testing.T) {
	isolateStatePath(t)
	off := false
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1}, CopyExclude: []string{"coverage", "!dist"}, CopyUseGitignore: &off})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openBoardCollab(tm.LeaderID, collabTabRoster)
	u.ensureCollabDraft(tm.LeaderID)
	if u.collabDraftCopyExclude != "coverage\n!dist" {
		t.Fatalf("编辑草稿应带出排除规则: %q", u.collabDraftCopyExclude)
	}
	if u.collabDraftUseGitignore {
		t.Fatal("gitignore 开关草稿应为关")
	}
	got := parseBotTaskCopyExcludeDraft(" coverage \n\npackages/*/dist\n")
	if len(got) != 2 || got[0] != "coverage" || got[1] != "packages/*/dist" {
		t.Fatalf("拆行不对: %v", got)
	}
	// 删掉编排后重新打开协作页,开启协作的草稿才是默认。
	if err := a.DeleteOrchestration(1); err != nil {
		t.Fatal(err)
	}
	u.openBoardCollab(1, collabTabRoster)
	u.ensureCollabDraft(1)
	if u.collabDraftCopyExclude != "" || !u.collabDraftUseGitignore {
		t.Fatalf("开启协作草稿应为空规则+默认开 gitignore: %q %v",
			u.collabDraftCopyExclude, u.collabDraftUseGitignore)
	}
}
