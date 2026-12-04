package ui_test

// 自动重试的界面:显示「正在重试」而不是失败,也不与「生成中」同时出现。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func TestRetryStatusShown(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].Messages = []*app.Message{{
		ID: 2, Role: app.RoleAssistant, At: time.Now(), Streaming: true,
		Parts: []app.Part{{Kind: app.PartText, Text: "先看看测试"}},
		Retry: &app.RetryState{Attempt: 1, Max: 3, Reason: "ETIMEOUT: waterfall 监听器超时"},
	}}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()

	if _, ok := tt.Find("正在重试"); !ok {
		t.Fatalf("标题行应显示正在重试: %v", tt.Texts())
	}
	label := "连接中断，正在重试（1/3） · ETIMEOUT: waterfall 监听器超时"
	if _, ok := tt.Find(label); !ok {
		t.Fatalf("应显示重试进度与原因: %v", tt.Texts())
	}
	if _, ok := tt.Find("生成中"); ok {
		t.Fatalf("重试期间不应同时显示生成中: %v", tt.Texts())
	}
}

// TestRetryStatusHiddenAfterDone 一轮结束后重试行消失。
func TestRetryStatusHiddenAfterDone(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小助手"}}
	a.Sessions[0].BotID = 1
	m := &app.Message{ID: 2, Role: app.RoleAssistant, At: time.Now(), Streaming: true, Text: "完成"}
	m.Retry = &app.RetryState{Attempt: 1, Max: 3}
	a.Sessions[0].Messages = []*app.Message{m}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	if _, ok := tt.Find("正在重试"); !ok {
		t.Fatalf("重试中应显示状态: %v", tt.Texts())
	}

	a.BotTurnDone(1, 2, "完成")
	tt.Frame()
	if _, ok := tt.Find("正在重试"); ok {
		t.Fatalf("结束后不应再显示重试: %v", tt.Texts())
	}
}
