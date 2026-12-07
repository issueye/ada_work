package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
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

func TestTeamBoardShowsTasksAndOpensSession(t *testing.T) {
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
	if _, ok := tt.Find("#9 修复登录页 · 完成 · 小B"); !ok {
		t.Fatal("任务板应显示任务行")
	}
	teamShot(t, tt, "team-board.png")
	if err := tt.Click("#9 修复登录页 · 完成 · 小B"); err != nil {
		t.Fatalf("点任务失败: %v", err)
	}
	tt.Frame()
	if a.ActiveID != s.ID || u.teamBoardUp {
		t.Fatalf("点任务应打开会话并关闭任务板: active=%d up=%v", a.ActiveID, u.teamBoardUp)
	}
}

func TestTeamEditAndDelete(t *testing.T) {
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
	u := New(a)
	u.teamOverviewUp = true
	u.teamOverviewID = tm.ID
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("团队 · 前端组"); !ok {
		t.Fatal("应显示团队概览")
	}
	teamShot(t, tt, "team-overview.png")
	if _, ok := tt.Find("隔离模式：copy"); !ok {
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
}

func TestTeamSectionShowsTeamAndOpensChat(t *testing.T) {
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
	a.ActiveID = 0

	u := New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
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
	if a.ActiveID != tm.SessionID {
		t.Fatalf("点项目组应打开 leader 会话: active=%d want=%d", a.ActiveID, tm.SessionID)
	}
}
