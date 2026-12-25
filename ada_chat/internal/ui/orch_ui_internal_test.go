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
	"ada_chat/internal/memory"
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
	u.teamDraftWS = ws
	u.teamDraftLeader = 1
	u.teamDraftMembers = map[int]bool{1: true, 2: true}
	u.teamSharePlugins = true

	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("新建编排"); !ok {
		t.Fatal("应显示新建项目组弹窗")
	}
	teamShot(t, tt, "team-create.png")
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("点创建失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	tm := a.OrchestrationOf(1)
	if tm == nil || tm.Workspace != ws || tm.LeaderID != 1 || len(tm.Members) != 2 {
		t.Fatalf("编排字段不对: %+v", tm)
	}
	if !tm.SharePlugins || tm.Isolation != app.IsolationCopy {
		t.Fatalf("默认设置不对: %+v", tm)
	}
	s := a.SessionByID(a.ActiveID)
	if s == nil || s.BotID != 1 || s.TaskID != 0 {
		t.Fatalf("创建后应切到 leader 自己的普通会话: %+v", s)
	}
}

// TestTeamDialogWithoutBotsRejected 守住编排必须落在 leader 机器人身上:
// 一个机器人都没有时点创建明确报错,不建出无主编排。
func TestTeamDialogWithoutBotsRejected(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	ws := t.TempDir()
	a := &app.App{Workspace: ws}
	a.Prefs.Onboarded = true
	u := New(a)
	u.openTeamDialog(nil)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("新建编排"); !ok {
		t.Fatal("应显示新建编排弹窗")
	}
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("点创建失败: %v", err)
	}
	tt.Frame()
	if !u.teamUp || u.teamErr == "" {
		t.Fatalf("没有 leader 应报错并留在弹窗: up=%v err=%q", u.teamUp, u.teamErr)
	}
	if len(a.Bots) != 0 {
		t.Fatalf("不应建出机器人/编排: %d 个机器人", len(a.Bots))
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

// TestOrchMemberCancelKeepsOverview 守住「从团队页创建组员、取消后回到团队页」：
// 组员表单画在团队页上面，团队页保持打开，不会被一起关掉。
func TestOrchMemberCancelKeepsOverview(t *testing.T) {
	restore := app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	defer restore()

	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openTeamOverview(tm.LeaderID)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("创建成员"); err != nil {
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
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	s := &app.Session{ID: 10, Title: "任务 · 修复登录页", BotID: 2, TaskID: 9}
	a.Sessions = append(a.Sessions, s)
	a.Tasks = append(a.Tasks, &app.BotTask{
		ID: 9, LeaderID: tm.LeaderID, BotID: 2, SessionID: s.ID, Title: "修复登录页",
		Status: app.BotTaskDone, Result: "已修复",
	})
	u := New(a)
	u.teamBoardUp = true
	u.teamBoardID = tm.LeaderID
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("任务板 · 小A"); !ok {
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
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	a.OpenLeaderChat(tm.LeaderID)
	u := New(a)
	u.openTeamEdit(u.orchViewOf(tm.LeaderID))
	newWS := t.TempDir()
	u.teamDraftWS = newWS
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("编辑编排"); !ok {
		t.Fatal("应显示编辑项目组弹窗")
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if tm.Workspace != newWS {
		t.Fatalf("基准工作区没保存: %+v", tm)
	}

	u.teamDeleteUp = true
	u.teamDeleteID = tm.LeaderID
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("删除编排？"); !ok {
		t.Fatal("应显示删除确认")
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("点删除失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if a.OrchestrationOf(1) != nil {
		t.Fatal("删除后编排应消失")
	}
	if len(a.Bots) != 2 || len(a.Sessions) != 1 {
		t.Fatalf("删除编排不动机器人与 leader 普通会话: bots=%d sessions=%d", len(a.Bots), len(a.Sessions))
	}
}

func TestTeamOverviewShowsMembersMemoryTasks(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Memory().Write(memory.LeaderScope(1), "登录页错误码统一用 4xxx", []string{"决策"}, 5, "host", map[string]string{"botId": "1"}); err != nil {
		t.Fatal(err)
	}
	a.Tasks = append(a.Tasks, &app.BotTask{
		ID: 41, LeaderID: tm.LeaderID, BotID: 2, Title: "汇总页里的任务", Status: app.BotTaskDone,
	})
	u := New(a)
	u.teamOverviewPage = true
	u.teamOverviewID = tm.LeaderID
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("编排概览 · 小A"); !ok {
		t.Fatal("应显示团队概览")
	}
	teamShot(t, tt, "team-overview.png")
	if _, ok := tt.Find("隔离模式：任务副本（copy）"); !ok {
		t.Fatal("概览应显示隔离模式")
	}
	if err := tt.Click("共享记忆"); err != nil {
		t.Fatalf("点共享记忆失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("登录页错误码统一用 4xxx"); !ok {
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

func TestTeamSectionShowsSummaryAndLeaderChatEntry(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	a.OpenLeaderChat(tm.LeaderID)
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
	if _, ok := tt.Find("编排"); !ok {
		t.Fatal("侧栏应显示编排分组")
	}
	if _, ok := tt.Find("小A"); !ok {
		t.Fatal("侧栏应显示 leader 行")
	}
	teamShot(t, tt, "team-sidebar.png")
	if err := tt.Click("小A"); err != nil {
		t.Fatalf("点项目组失败: %v", err)
	}
	tt.Frame()
	if !u.teamOverviewPage || u.teamOverviewID != tm.LeaderID {
		t.Fatalf("点项目组应打开团队汇总: page=%v id=%d want=%d", u.teamOverviewPage, u.teamOverviewID, tm.LeaderID)
	}
	if a.ActiveID != 99 {
		t.Fatalf("点编排不应直接切进 leader 会话: active=%d", a.ActiveID)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("编排概览 · 小A"); !ok {
		t.Fatal("应显示团队汇总界面")
	}
	if _, ok := tt.Find("打开 leader 会话"); !ok {
		t.Fatal("团队汇总应保留进入 leader 会话的入口")
	}
	// 汇总在主区,不是会盖住侧栏的弹窗:返回按钮和侧栏会话都能立刻离开它。
	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("点返回对话失败: %v", err)
	}
	tt.Frame()
	if u.teamOverviewPage || a.ActiveID != 99 {
		t.Fatalf("返回对话后应关闭汇总且保持原会话: page=%v active=%d", u.teamOverviewPage, a.ActiveID)
	}
	if err := tt.Click("小A"); err != nil {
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
	if err := tt.Click("小A"); err != nil {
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
	if cur := a.Current(); cur == nil || cur.BotID != 1 || cur.TaskID != 0 {
		t.Fatalf("汇总里的入口应打开 leader 会话: %+v", cur)
	}
}

// TestTeamOverviewShowsHome 守住团队页把「项目目录」与「组家目录」分开显示:
// 解绑之后组里的技能/记忆/MCP/任务都在家目录,用户得能看出它们在哪。
func TestTeamOverviewShowsHome(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openTeamOverview(tm.LeaderID)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("编排目录：" + a.OrchHome(tm.LeaderID)) {
		t.Fatalf("概览应显示编排目录 %q: %v", a.OrchHome(tm.LeaderID), tt.Texts())
	}
	if !tt.HasText("基准工作区：" + tm.Workspace) {
		t.Fatalf("概览应显示基准工作区 %q: %v", tm.Workspace, tt.Texts())
	}
}

// TestTeamOverviewUsesWhitePanel 守住项目组汇总主区的容器底:它直接占主区、
// 没有对话卡那层 Background(BgContainer),曾经露出页面的 BgLayout。Onevra
// 主题下这个容器面是暖白 Surface(#fefefd),与页面暖白底仍可区分。
func TestTeamOverviewUsesWhitePanel(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	a.Prefs.Theme = "light"
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openTeamOverview(tm.LeaderID)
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
