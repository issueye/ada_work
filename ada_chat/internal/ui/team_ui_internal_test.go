package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
)

func teamShot(t *testing.T, tt *mui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ADA_CHAT_SHOT_DIR")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// isolateStatePath 把 state 文件指到临时路径:家目录默认跟随 state.json 所在目录,
// 所以这一句同时也隔离了机器人/项目组的家目录。
func isolateStatePath(t *testing.T) {
	t.Helper()
	t.Cleanup(app.SetStatePath(filepath.Join(t.TempDir(), "state.json")))
}
func TestTeamDialogCreatesTeamAndOpensLeaderChat(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	ws := t.TempDir()
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir(), Icon: "bot", Color: "#7858f9"},
		{ID: 2, Name: "小B", Workspace: t.TempDir(), Icon: "bot", Color: "#12a"},
	}}
	u := New(a)
	u.teamUp = true
	u.teamDraftName = "前端组"
	u.teamDraftWS = ws
	teamHome := t.TempDir()
	u.teamDraftHome = teamHome
	u.teamDraftLeader = 1
	u.teamDraftMembers = map[int]bool{1: true, 2: true}
	u.teamSharePlugins = true

	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("新建项目组"); !ok {
		t.Fatal("应显示新建项目组弹窗")
	}
	teamShot(t, tt, "team-create.png")
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("点创建失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	if len(a.Teams) != 1 {
		t.Fatalf("应创建 1 个项目组, got %d", len(a.Teams))
	}
	tm := a.Teams[0]
	if tm.Name != "前端组" || tm.Workspace != ws || tm.LeaderID != 1 || len(tm.Members) != 2 {
		t.Fatalf("项目组字段不对: %+v", tm)
	}
	if tm.Home != teamHome || a.TeamHome(tm.ID) != teamHome {
		t.Fatalf("表单里选的「项目组路径」应写进组: Home=%q TeamHome=%q", tm.Home, a.TeamHome(tm.ID))
	}
	if !tm.SharePlugins || tm.Isolation != app.TeamIsolationCopy {
		t.Fatalf("默认设置不对: %+v", tm)
	}
	s := a.SessionByID(tm.SessionID)
	if s == nil || s.TeamID != tm.ID || s.BotID != 1 {
		t.Fatalf("leader 会话没有创建: %+v", s)
	}
	if a.ActiveID != s.ID {
		t.Fatalf("创建后应切到 leader 会话: active=%d session=%d", a.ActiveID, s.ID)
	}
}

// TestCreateTeamWithoutBotsThenCreateMember 守住「先建组、再建组员」：
// 一个机器人都没有时也能创建项目组，随后从团队页新建的组员自动成为 leader。
func TestCreateTeamWithoutBotsThenCreateMember(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	ws := t.TempDir()
	a := &app.App{Workspace: ws}
	// 这些用例模拟「已经配好、只是还没有机器人」的桌面,不该被首次引导挡住。
	a.Prefs.Onboarded = true
	u := New(a)
	u.teamUp = true
	u.teamDraftName = "空组"
	u.teamDraftWS = ws
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("新建项目组"); !ok {
		t.Fatal("应显示新建项目组弹窗")
	}
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("点创建失败: %v", err)
	}
	tt.Frame()
	// 先播退场动画，再打开团队页：同一帧切换会让新弹窗看起来像闪出来。
	// Onevra Dialog 退场时由 MyGo 缓存上一帧的绘制内容做淡出，语义树立即收起；
	// 这里用是否仍请求帧判断动画在播，下一页仍须等动画结束后再打开。
	if !tt.FramePending() {
		t.Fatal("创建项目组后应播放退场动画")
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if u.teamOverviewPage {
		t.Fatal("退场动画结束前不应打开团队页")
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	if len(a.Teams) != 1 {
		t.Fatalf("应创建 1 个项目组, got %d", len(a.Teams))
	}
	team := a.Teams[0]
	if len(team.Members) != 0 || team.LeaderID != 0 {
		t.Fatalf("先建组应得到空组: %+v", team)
	}
	if !u.teamOverviewPage {
		t.Fatal("空组创建后应打开团队页")
	}
	if _, ok := tt.Find("还没有组员"); !ok {
		t.Fatal("团队页空态应提示还没有组员")
	}
	teamShot(t, tt, "team-empty-overview.png")
	if err := tt.Click("创建组员"); err != nil {
		t.Fatalf("点创建组员失败: %v", err)
	}
	tt.Frame()
	if !u.botUp || u.botTeamID != team.ID {
		t.Fatalf("应打开组员表单: up=%v team=%d", u.botUp, u.botTeamID)
	}
	if u.botDraft.Workspace != team.Workspace {
		t.Fatalf("组员默认工作目录应是项目组工作区: %q", u.botDraft.Workspace)
	}
	if _, ok := tt.Find("新建组员"); !ok {
		t.Fatal("组员表单标题应是新建组员")
	}
	// 弹窗是在上一帧中途打开的：等它的进入动画走完，截图才是带表单的画面。
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	teamShot(t, tt, "team-member-dialog.png")
	u.botDraft.Name = "小A"
	tt.Frame()
	// 等创建项目组的 toast 消失：它盖在弹窗右下角，会挡住确认按钮。
	tt.Advance(5 * time.Second)
	tt.Frame()
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("点创建组员失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	if len(team.Members) != 1 {
		t.Fatalf("应新增 1 个组员: %+v", team.Members)
	}
	bot := a.BotByID(team.Members[0].BotID)
	if bot == nil || bot.Name != "小A" {
		t.Fatalf("组员没建好: %+v", bot)
	}
	if team.LeaderID != bot.ID || team.MemberRole(bot.ID) != app.TeamRoleLeader {
		t.Fatalf("第一个组员应成为 leader: %+v", team)
	}
	if bot.TeamID != team.ID {
		t.Fatalf("组员的 TeamID 没写: %+v", bot)
	}
	if !u.teamOverviewPage {
		t.Fatal("保存组员后应回到团队页")
	}
	if _, ok := tt.Find("还没有组员"); ok {
		t.Fatal("有组员后不该再显示空态")
	}
}

// TestTeamDialogClosesWithTransition 守住关闭时的退场动画：teamDialog 以前在
// !teamUp 时提前 return，弹窗会「啪」地消失，紧跟着打开的团队页看起来像是闪出来的。
func TestTeamDialogClosesWithTransition(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	a := &app.App{Workspace: t.TempDir()}
	a.Prefs.Onboarded = true
	u := New(a)
	u.openTeamDialog(nil)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点取消失败: %v", err)
	}
	if !tt.FramePending() {
		t.Fatal("关闭项目组弹窗应播放退场动画，而不是直接消失")
	}
	tt.Advance(16 * time.Millisecond)
	// Onevra Dialog 的退场淡出由 MyGo 保留的绘制快照完成，语义树此时已收起；
	// 动画期间仍应持续请求帧，并且不能立刻消失到没有任何退场。
	if !tt.FramePending() {
		t.Fatal("退场动画期间应该持续请求帧")
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("创建"); ok {
		t.Fatal("动画结束后弹窗应消失")
	}
}

// TestTeamMemberCancelKeepsOverview 守住「从团队页创建组员、取消后回到团队页」：
// 组员表单画在团队页上面，团队页保持打开，不会被一起关掉。
func TestTeamMemberCancelKeepsOverview(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openTeamOverview(tm.ID)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("创建组员"); err != nil {
		t.Fatalf("点创建组员失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.botUp || !u.teamOverviewPage {
		t.Fatalf("组员表单应叠在团队页上面: botUp=%v overview=%v", u.botUp, u.teamOverviewPage)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("取消组员表单失败: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if u.botUp {
		t.Fatal("取消后组员表单应关闭")
	}
	if !u.teamOverviewPage {
		t.Fatal("取消后应回到团队页")
	}
}

func TestTeamBoardShowsTasksAndOpensSession(t *testing.T) {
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
	s := &app.Session{ID: 10, Title: "任务 · 修复登录页", BotID: 2, TeamID: tm.ID, TaskID: 9}
	a.Sessions = append(a.Sessions, s)
	a.Tasks = append(a.Tasks, &app.TeamTask{
		ID: 9, TeamID: tm.ID, BotID: 2, SessionID: s.ID, Title: "修复登录页",
		Status: app.TeamTaskDone, Result: "已修复",
	})
	u := New(a)
	u.teamBoardUp = true
	u.teamBoardID = tm.ID
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("任务板 · 前端组"); !ok {
		t.Fatal("应显示任务板弹窗")
	}
	if _, ok := tt.Find("修复登录页"); !ok {
		t.Fatal("任务板应显示任务标题")
	}
	if !tt.HasText("已修复") {
		t.Fatal("已完成任务应显示结果摘要")
	}
	teamShot(t, tt, "team-board.png")
	if err := tt.Click("查看 #9"); err != nil {
		t.Fatalf("点任务失败: %v", err)
	}
	tt.Frame()
	if a.ActiveID != s.ID || u.teamBoardUp {
		t.Fatalf("点任务应打开会话并关闭任务板: active=%d up=%v", a.ActiveID, u.teamBoardUp)
	}
}

func TestTeamEditAndDelete(t *testing.T) {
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
	a.OpenTeamChat(tm.ID)
	u := New(a)
	u.openTeamEdit(tm)
	u.teamDraftName = "新前端组"
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("编辑项目组"); !ok {
		t.Fatal("应显示编辑项目组弹窗")
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if tm.Name != "新前端组" {
		t.Fatalf("名字没保存: %+v", tm)
	}

	u.teamDeleteUp = true
	u.teamDeleteID = tm.ID
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("删除项目组？"); !ok {
		t.Fatal("应显示删除确认")
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("点删除失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if len(a.Teams) != 0 {
		t.Fatalf("删除后项目组应消失: %+v", a.Teams)
	}
	if len(a.Sessions) != 0 {
		t.Fatalf("删除后团队会话应清理: %+v", a.Sessions)
	}
}

func TestTeamOverviewShowsMembersMemoryTasks(t *testing.T) {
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
	if _, err := a.TeamMemoryAdd(tm.ID, 1, "登录页错误码统一用 4xxx", []string{"决策"}, true, ""); err != nil {
		t.Fatal(err)
	}
	a.Tasks = append(a.Tasks, &app.TeamTask{
		ID: 41, TeamID: tm.ID, BotID: 2, Title: "汇总页里的任务", Status: app.TeamTaskDone,
	})
	u := New(a)
	u.teamOverviewPage = true
	u.teamOverviewID = tm.ID
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("团队汇总 · 前端组"); !ok {
		t.Fatal("应显示团队概览")
	}
	teamShot(t, tt, "team-overview.png")
	if _, ok := tt.Find("隔离模式：项目副本（copy）"); !ok {
		t.Fatal("概览应显示隔离模式")
	}
	if err := tt.Click("共享记忆"); err != nil {
		t.Fatalf("点共享记忆失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("[固定] 登录页错误码统一用 4xxx"); !ok {
		t.Fatal("记忆页应显示记录")
	}
	teamShot(t, tt, "team-overview-memory.png")
	if err := tt.Click("任务"); err != nil {
		t.Fatalf("点任务失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("汇总页里的任务"); !ok {
		t.Fatal("主区团队汇总的任务页应由外层滚动承载任务卡")
	}
}

// TestTeamOverviewRegistersRequirementsAndIssues 守住项目组的「需求」「问题」两页：
// 能看见登记说明/状态/优先级，并可从界面推进状态。
func TestTeamOverviewRegistersRequirementsAndIssues(t *testing.T) {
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
	req, err := a.TeamItemAdd(tm.ID, 1, app.TeamItemRequirement, "支持需求登记",
		"先登记再派单，验收标准写清范围。", app.TeamItemPriorityHigh)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := a.TeamItemAdd(tm.ID, 2, app.TeamItemIssue, "任务浮窗贴边",
		"复现：右上角浮窗距边缘太近；期望 16px 留白。", app.TeamItemPriorityUrgent)
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.teamOverviewPage = true
	u.teamOverviewID = tm.ID
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	if err := tt.Click("需求"); err != nil {
		t.Fatalf("切换到需求页失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("支持需求登记"); !ok {
		t.Fatal("需求页应显示需求标题")
	}
	if _, ok := tt.Find("先登记再派单，验收标准写清范围。"); !ok {
		t.Fatal("需求页应显示登记说明")
	}
	if _, ok := tt.Find("优先级 高"); !ok {
		t.Fatal("需求页应显示优先级")
	}
	if _, ok := tt.Find(issue.Title); ok {
		t.Fatal("需求页不应混入问题")
	}
	teamShot(t, tt, "team-overview-requirements.png")
	if err := tt.Click("开始处理"); err != nil {
		t.Fatalf("开始处理失败: %v", err)
	}
	tt.Frame()
	if got := a.TeamItemByID(tm.ID, req.ID); got == nil || got.Status != app.TeamItemInProgress {
		t.Fatalf("界面开始处理后应为处理中: %+v", got)
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("完成需求失败: %v", err)
	}
	tt.Frame()
	if got := a.TeamItemByID(tm.ID, req.ID); got == nil || got.Status != app.TeamItemDone {
		t.Fatalf("界面完成后应为已完成: %+v", got)
	}

	if err := tt.Click("问题"); err != nil {
		t.Fatalf("切换到问题页失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find(issue.Title); !ok {
		t.Fatal("问题页应显示问题标题")
	}
	if _, ok := tt.Find("优先级 紧急"); !ok {
		t.Fatal("问题页应显示紧急优先级")
	}
	teamShot(t, tt, "team-overview-issues.png")
}

func TestTeamSectionShowsSummaryAndLeaderChatEntry(t *testing.T) {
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
	a.OpenTeamChat(tm.ID)
	// 不用 ActiveID=0:App.Current 在空选时会自动选第一条会话，
	// 那恰好是 leader 会话,测不出「点项目组不切会话」。
	a.Sessions = append(a.Sessions, &app.Session{ID: 99, Title: "普通会话"})
	a.ActiveID = 99

	u := New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	if a.ActiveID != 99 {
		t.Fatalf("夹具前提: 点击前应停在普通会话, got %d", a.ActiveID)
	}
	if _, ok := tt.Find("项目组"); !ok {
		t.Fatal("侧栏应显示项目组分组")
	}
	if _, ok := tt.Find("前端组"); !ok {
		t.Fatal("侧栏应显示项目组名字")
	}
	teamShot(t, tt, "team-sidebar.png")
	if err := tt.Click("前端组"); err != nil {
		t.Fatalf("点项目组失败: %v", err)
	}
	tt.Frame()
	if !u.teamOverviewPage || u.teamOverviewID != tm.ID {
		t.Fatalf("点项目组应打开团队汇总: page=%v id=%d want=%d", u.teamOverviewPage, u.teamOverviewID, tm.ID)
	}
	if a.ActiveID == tm.SessionID {
		t.Fatalf("点项目组不应直接切进 leader 会话: active=%d", a.ActiveID)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("团队汇总 · 前端组"); !ok {
		t.Fatal("应显示团队汇总界面")
	}
	if _, ok := tt.Find("打开 leader 会话"); !ok {
		t.Fatal("团队汇总应保留进入 leader 会话的入口")
	}
	// 汇总在主区,不是会盖住侧栏的弹窗:返回按钮和侧栏会话都能立刻离开它。
	if err := tt.Click("← 返回对话"); err != nil {
		t.Fatalf("点返回对话失败: %v", err)
	}
	tt.Frame()
	if u.teamOverviewPage || a.ActiveID != 99 {
		t.Fatalf("返回对话后应关闭汇总且保持原会话: page=%v active=%d", u.teamOverviewPage, a.ActiveID)
	}
	if err := tt.Click("前端组"); err != nil {
		t.Fatalf("重新点项目组失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("普通会话"); err != nil {
		t.Fatalf("汇总打开时点侧栏会话失败: %v", err)
	}
	tt.Frame()
	if u.teamOverviewPage {
		t.Fatal("从侧栏点会话应离开团队汇总回到对话")
	}
	if a.ActiveID != 99 {
		t.Fatalf("侧栏会话应切回原会话: active=%d", a.ActiveID)
	}
	if err := tt.Click("前端组"); err != nil {
		t.Fatalf("再次打开团队汇总失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("打开 leader 会话"); err != nil {
		t.Fatalf("从汇总打开 leader 会话失败: %v", err)
	}
	tt.Frame()
	if u.teamOverviewPage {
		t.Fatal("打开 leader 会话后应关闭团队汇总")
	}
	if a.ActiveID != tm.SessionID {
		t.Fatalf("汇总里的入口应打开 leader 会话: active=%d want=%d", a.ActiveID, tm.SessionID)
	}
}

// TestTeamOverviewShowsHome 守住团队页把「项目目录」与「组家目录」分开显示:
// 解绑之后组里的技能/记忆/MCP/任务都在家目录,用户得能看出它们在哪。
func TestTeamOverviewShowsHome(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openTeamOverview(tm.ID)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("组家目录：" + a.TeamHome(tm.ID)) {
		t.Fatalf("团队页应显示组家目录 %q: %v", a.TeamHome(tm.ID), tt.Texts())
	}
	if !tt.HasText("项目目录：" + tm.Workspace) {
		t.Fatalf("团队页应显示项目目录 %q: %v", tm.Workspace, tt.Texts())
	}
}

// TestTeamOverviewUsesWhitePanel 守住项目组汇总主区的容器底:它直接占主区、
// 没有对话卡那层 Background(BgContainer),曾经露出页面的 BgLayout。Onevra
// 主题下这个容器面是暖白 Surface(#fefefd),与页面暖白底仍可区分。
func TestTeamOverviewUsesWhitePanel(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	a.Prefs.Theme = "light"
	tm, err := a.CreateTeam(app.TeamInput{
		Name: "前端组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openTeamOverview(tm.ID)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	img := tt.Image()
	// 取右下角空白处;这一块没有任何文字/卡片,能直接看出页面底是白还是 BgLayout 浅灰。
	c := img.RGBAAt(img.Bounds().Dx()-40, img.Bounds().Dy()-40)
	surface := design.Config().Tokens(false).BgContainer
	if c.R != surface.R || c.G != surface.G || c.B != surface.B {
		t.Fatalf("团队汇总主区应为 Onevra 暖白容器底 (#%02x%02x%02x), got rgb(%d,%d,%d)", surface.R, surface.G, surface.B, c.R, c.G, c.B)
	}
}
