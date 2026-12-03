package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// waitingApp 造一个「小助手在等小跑完成」的工作台:侧栏应显示等待唤醒。
func waitingApp(t *testing.T) *app.App {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{
		{ID: 2, Name: "小助手", Workspace: t.TempDir(), Icon: "bot", Color: "#7858f9"},
		{ID: 3, Name: "小跑", Workspace: t.TempDir(), Icon: "rocket", Color: "#f88c13"},
	}
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", Preview: "开始聊点什么", Updated: time.Now(), BotID: 2}}
	a.ActiveID = 1
	if _, err := a.AddWaiter(2, 1, 3, 0, 0, "等构建"); err != nil {
		t.Fatalf("登记等待失败: %v", err)
	}
	return a
}

// TestBotRowShowsWaiting 守住等待唤醒的可见状态:机器人行副标题显示「等待唤醒 · 目标」。
func TestBotRowShowsWaiting(t *testing.T) {
	a := waitingApp(t)
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()

	if _, ok := tt.Find("等待唤醒 · 小跑"); !ok {
		t.Fatalf("机器人行应显示等待唤醒")
	}
	shot(t, tt, "bot-waiting.png")
}

// TestBotContextMenuHasStop 守住「停止进程」入口:运行中的机器人可以主动停止,
// 停止后不再被保活自动拉起。
func TestBotContextMenuHasStop(t *testing.T) {
	a := waitingApp(t)
	a.Bots[0].State = app.BotRunning
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()

	menuFrame(t, tt, "小助手")
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("停止进程"); !ok {
		t.Fatalf("运行中的机器人菜单应有停止进程")
	}
	choose(t, tt, "停止进程")
	if a.Bots[0].State != app.BotStopped {
		t.Fatalf("停止后状态应为已停止: %v", a.Bots[0].State)
	}
}
