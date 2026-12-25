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

func uiShot(t *testing.T, tt *mui.Tester, name string) {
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
// 所以这一句同时也隔离了机器人/编排的家目录。
func isolateStatePath(t *testing.T) {
	t.Helper()
	t.Cleanup(app.SetStatePath(filepath.Join(t.TempDir(), "state.json")))
}

// TestCollabPageCreatesOrch 守住协作页开启协作:页内表单选成员、填基准,
// 点「开启协作」编排落在 leader 身上,不再有建组弹窗。
func TestCollabPageCreatesOrch(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir(), Icon: "bot", Color: "#7858f9"},
		{ID: 2, Name: "小B", Workspace: t.TempDir(), Icon: "bot", Color: "#12a"},
	}}
	u := New(a)
	u.openCollabPage(1, collabTabRoster)
	u.ensureCollabDraft(1)
	u.collabDraftWS = ws
	u.collabDraftMembers = map[int]bool{1: true, 2: true}

	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("协作 · 小A"); !ok {
		t.Fatal("应显示协作页")
	}
	if _, ok := tt.AccessByRole(mui.RoleDialog, ""); ok {
		t.Fatal("开启协作不应再弹建组弹窗")
	}
	uiShot(t, tt, "collab-create.png")
	if err := tt.Click("开启协作"); err != nil {
		t.Fatalf("点开启协作失败: %v", err)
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
	if !a.OrchWatchEnabled(1) {
		t.Fatal("开启协作默认应开 leader 监听")
	}
	if _, ok := tt.Find("名单"); !ok {
		t.Fatal("开启后应留在协作页名单")
	}
}

// TestCollabWatchToggle 守住协作页 watch 开关:拨动立即生效,只改本编排
// 覆盖,名单与阈值覆盖不动;全局关闭时明示。
func TestCollabWatchToggle(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{
		Workspace: t.TempDir(), Members: []int{1, 2},
		Watch: &app.OrchWatch{IdleMinutes: 7}, WatchSet: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openCollabPage(1, collabTabRoster)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("leader 监听"); !ok {
		t.Fatal("名单页应有 leader 监听开关")
	}
	if !a.OrchWatchEnabled(1) {
		t.Fatal("前提:监听应为开")
	}
	sw, ok := tt.AccessByRole(mui.RoleSwitch, "leader 监听")
	if !ok {
		t.Fatalf("找不到 leader 监听开关: %v", tt.AccessAll())
	}
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	tt.Frame()
	if a.OrchWatchEnabled(1) {
		t.Fatal("拨关后本编排监听应关闭")
	}
	if tm.Watch == nil || !tm.Watch.Off || tm.Watch.IdleMinutes != 7 {
		t.Fatalf("阈值覆盖应保留: %+v", tm.Watch)
	}
	if len(tm.Members) != 2 {
		t.Fatalf("名单不应被开关改动: %+v", tm.Members)
	}
	sw, ok = tt.AccessByRole(mui.RoleSwitch, "leader 监听")
	if !ok {
		t.Fatal("拨关后找不到 leader 监听开关")
	}
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	tt.Frame()
	if !a.OrchWatchEnabled(1) {
		t.Fatal("拨开后监听应恢复")
	}
}

// TestOrchMemberCancelKeepsCollabPage 守住「从协作页创建成员、取消后回到
// 协作页」：成员表单画在协作页上面，协作页保持打开，不会被一起关掉。
func TestOrchMemberCancelKeepsCollabPage(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openCollabPage(tm.LeaderID, collabTabRoster)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("创建成员"); err != nil {
		t.Fatalf("点创建成员失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.botUp || !u.collabPage {
		t.Fatalf("成员表单应叠在协作页上面: botUp=%v collab=%v", u.botUp, u.collabPage)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("取消成员表单失败: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if u.botUp {
		t.Fatal("取消后成员表单应关闭")
	}
	if !u.collabPage {
		t.Fatal("取消后应回到协作页")
	}
}

func TestCollabBoardShowsTasksAndOpensSession(t *testing.T) {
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
	u.openCollabPage(tm.LeaderID, collabTabBoard)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("协作 · 小A"); !ok {
		t.Fatal("应显示协作页")
	}
	if _, ok := tt.Find("修复登录页"); !ok {
		t.Fatal("任务板应显示任务标题")
	}
	if !tt.HasText("已修复") {
		t.Fatal("已完成任务应显示结果摘要")
	}
	uiShot(t, tt, "collab-board.png")
	if err := tt.Click("查看 #9"); err != nil {
		t.Fatalf("点任务失败: %v", err)
	}
	tt.Frame()
	if a.ActiveID != s.ID || u.collabPage {
		t.Fatalf("点任务应打开会话并离开协作页: active=%d page=%v", a.ActiveID, u.collabPage)
	}
}

func TestCollabEditAndDelete(t *testing.T) {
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
	u.openCollabPage(tm.LeaderID, collabTabRoster)
	u.ensureCollabDraft(tm.LeaderID)
	newWS := t.TempDir()
	u.collabDraftWS = newWS
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("协作 · 小A"); !ok {
		t.Fatal("应显示协作页")
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点保存失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if tm.Workspace != newWS {
		t.Fatalf("基准工作区没保存: %+v", tm)
	}

	u.collabDeleteUp = true
	u.collabDeleteID = tm.LeaderID
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("删除协作？"); !ok {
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
		t.Fatalf("删除协作不动机器人与 leader 普通会话: bots=%d sessions=%d", len(a.Bots), len(a.Sessions))
	}
	if _, ok := tt.Find("开启协作"); !ok {
		t.Fatal("删除后协作页应回到开启协作表单")
	}
}

func TestCollabPageShowsRosterAndBoard(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	a.Tasks = append(a.Tasks, &app.BotTask{
		ID: 41, LeaderID: tm.LeaderID, BotID: 2, Title: "协作页里的任务", Status: app.BotTaskDone,
	})
	u := New(a)
	u.openCollabPage(tm.LeaderID, collabTabRoster)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("协作 · 小A"); !ok {
		t.Fatal("应显示协作页")
	}
	uiShot(t, tt, "collab-roster.png")
	if !tt.HasText("基准工作区：" + tm.Workspace) {
		t.Fatal("名单卡应显示基准工作区")
	}
	if _, ok := tt.Find("· 小B（member）"); !ok {
		// 成员行带工作区后缀时整段文本不同;退回子串判定。
		if !tt.HasText("小B（member）") {
			t.Fatalf("名单应显示成员与角色: %v", tt.Texts())
		}
	}
	if err := tt.Click("任务板"); err != nil {
		t.Fatalf("点任务板失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("协作页里的任务"); !ok {
		t.Fatal("任务板页签应显示任务卡")
	}
}

// TestSidebarBotContextMenuOpensCollab 守住协作入口:侧栏只列机器人,
// 右键机器人选「协作」打开它的协作页;点机器人行本身仍是打开对话。
func TestSidebarBotContextMenuOpensCollab(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{
		{ID: 1, Name: "小A", Workspace: t.TempDir()},
		{ID: 2, Name: "小B", Workspace: t.TempDir()},
	}}
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	a.Sessions = append(a.Sessions, &app.Session{ID: 99, Title: "普通会话"})
	a.ActiveID = 99

	u := New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	if _, ok := tt.Find("机器人"); !ok {
		t.Fatal("侧栏应显示机器人分组")
	}
	if _, ok := tt.Find("未分组"); ok {
		t.Fatal("侧栏不应再有未分组段")
	}
	uiShot(t, tt, "sidebar-bots.png")
	if err := tt.RightClick("小A"); err != nil {
		t.Fatalf("右键机器人失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("协作"); err != nil {
		t.Fatalf("点协作失败: %v", err)
	}
	tt.Frame()
	if !u.collabPage || u.collabLeaderID != tm.LeaderID {
		t.Fatalf("右键协作应打开协作页: page=%v leader=%d", u.collabPage, u.collabLeaderID)
	}
	if a.ActiveID != 99 {
		t.Fatalf("打开协作页不应切会话: active=%d", a.ActiveID)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("打开 leader 会话"); !ok {
		t.Fatal("协作页应保留进入 leader 会话的入口")
	}
	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("点返回对话失败: %v", err)
	}
	tt.Frame()
	if u.collabPage || a.ActiveID != 99 {
		t.Fatalf("返回对话后应关闭协作页且保持原会话: page=%v active=%d", u.collabPage, a.ActiveID)
	}
}

// TestCollabPageUsesWhitePanel 守住协作页主区的容器底:它直接占主区、
// 没有对话卡那层 Background(BgContainer),曾经露出页面的 BgLayout。Onevra
// 主题下这个容器面是暖白 Surface(#fefefd),与页面暖白底仍可区分。
func TestCollabPageUsesWhitePanel(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}}
	a.Prefs.Theme = "light"
	tm, err := a.SetOrchestration(1, app.OrchInput{Workspace: t.TempDir(), Members: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	u := New(a)
	u.openCollabPage(tm.LeaderID, collabTabRoster)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	img := tt.Image()
	// 取右下角空白处;这一块没有任何文字/卡片,能直接看出页面底是白还是 BgLayout 浅灰。
	c := img.RGBAAt(img.Bounds().Dx()-40, img.Bounds().Dy()-40)
	surface := design.Config().Tokens(false).BgContainer
	if c.R != surface.R || c.G != surface.G || c.B != surface.B {
		t.Fatalf("协作页主区应为 Onevra 暖白容器底 (#%02x%02x%02x), got rgb(%d,%d,%d)", surface.R, surface.G, surface.B, c.R, c.G, c.B)
	}
}
