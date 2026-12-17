package ui_test

// 团队指派的任务会话属于执行成员;侧栏必须能在成员名下看到并点开它。
// 输入框仍然只读:把它列出来是为了回看过程，不是为了让用户接管任务。

import (
	"testing"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func TestBotSidebarShowsTeamTaskSession(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小B", Workspace: t.TempDir()}}
	a.Sessions = []*app.Session{
		{ID: 1, Title: "任务 · 修复登录页", BotID: 1, TeamID: 7, TaskID: 9},
		{ID: 2, Title: "普通对话", BotID: 1},
	}
	a.ActiveID = 2

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	if err := tt.Click("展开会话"); err != nil {
		t.Fatalf("默认全收起后展开机器人会话失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Access("任务 · 修复登录页"); !ok {
		t.Fatalf("成员名下应显示团队指派的任务会话: %v", tt.Texts())
	}
	if err := tt.Click("任务 · 修复登录页"); err != nil {
		t.Fatalf("点任务会话失败: %v", err)
	}
	tt.Frame()
	if a.Current() == nil || a.Current().ID != 1 {
		t.Fatalf("点任务会话应选中它，实际 active=%d", a.ActiveID)
	}
	if !tt.HasText("托管任务会话") {
		t.Fatal("打开任务会话后应仍显示只读提示")
	}
}
