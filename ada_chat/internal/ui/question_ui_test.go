package ui_test

// 提问弹窗与通知 toast 的无头验证:点选项能回答,通知展示后从队列里丢掉。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

type askEngine struct {
	answers []app.QuestionAnswer
}

func (e *askEngine) Start(*app.Bot) error { return nil }
func (e *askEngine) Stop(int) error       { return nil }
func (e *askEngine) Send(*app.Bot, int, string, int) error {
	return nil
}
func (e *askEngine) Cancel(int, int) error                   { return nil }
func (e *askEngine) Approve(int, string, bool, string) error { return nil }
func (e *askEngine) Close() error                            { return nil }
func (e *askEngine) Answer(_ int, _ string, optionID, text string) error {
	e.answers = append(e.answers, app.QuestionAnswer{OptionID: optionID, Text: text})
	return nil
}

func askApp() (*app.App, *askEngine) {
	now := time.Now()
	a := &app.App{ActiveID: 1, Bots: []*app.Bot{{ID: 1, Name: "小助手", State: app.BotRunning}}}
	a.Sessions = []*app.Session{{ID: 1, BotID: 1, Title: "提问", Updated: now}}
	eng := &askEngine{}
	a.Engine = eng
	return a, eng
}

func TestQuestionDialogAnswersOption(t *testing.T) {
	a, eng := askApp()
	a.BotQuestion(1, 1, app.Question{
		ID: "ask-ui", Question: "要继续吗?",
		Options:       []app.QuestionOption{{ID: "yes", Label: "继续"}, {ID: "no", Label: "停止"}},
		AllowFreeText: true, Timeout: 2 * time.Minute,
	})
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 900, 700)
	tt.Frame()
	if err := tt.Click("停止"); err != nil {
		t.Fatalf("点选项失败: %v", err)
	}
	tt.Frame()
	if len(eng.answers) != 1 || eng.answers[0].OptionID != "no" {
		t.Fatalf("选项没有回传: %+v", eng.answers)
	}
	if len(a.Questions) != 0 {
		t.Fatalf("回答后提问应出队: %+v", a.Questions)
	}
}

func TestNotifyToastShows(t *testing.T) {
	a, _ := askApp()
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
