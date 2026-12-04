package ui_test

// 通知 toast 的无头验证:展示后从队列里丢掉。提问表单由 chat-ask 插件渲染,
// 见 internal/plugins/ask_test.go。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func noticeApp() *app.App {
	now := time.Now()
	a := &app.App{ActiveID: 1, Bots: []*app.Bot{{ID: 1, Name: "小助手", State: app.BotRunning}}}
	a.Sessions = []*app.Session{{ID: 1, BotID: 1, Title: "通知", Updated: now}}
	return a
}

func TestNotifyToastShows(t *testing.T) {
	a := noticeApp()
	a.BotNotice(1, "构建", "构建完成", "success")
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 900, 700)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("构建完成"); !ok {
		t.Fatalf("通知没有显示")
	}
	if len(a.Notices) != 0 {
		t.Fatalf("通知展示后应从队列丢掉: %+v", a.Notices)
	}
}
