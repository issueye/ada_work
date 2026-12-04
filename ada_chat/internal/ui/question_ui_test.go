package ui_test

// 提问表单与通知 toast 的无头验证:选项 + 提交回答,通知展示后从队列里丢掉。

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

type askEngine struct {
	answers [][]app.ItemAnswer
}

func (e *askEngine) Start(*app.Bot) error { return nil }
func (e *askEngine) Stop(int) error       { return nil }
func (e *askEngine) Send(*app.Bot, int, string, int) error {
	return nil
}
func (e *askEngine) Cancel(int, int) error                   { return nil }
func (e *askEngine) Approve(int, string, bool, string) error { return nil }
func (e *askEngine) Close() error                            { return nil }
func (e *askEngine) Answer(_ int, _ string, answers []app.ItemAnswer) error {
	e.answers = append(e.answers, answers)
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
		ID: "ask-ui", Items: []app.QuestionItem{{
			ID: "q1", Question: "要继续吗?",
			Options:       []app.QuestionOption{{ID: "yes", Label: "继续"}, {ID: "no", Label: "停止"}},
			AllowFreeText: true,
		}},
		Timeout: 2 * time.Minute,
	})
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 900, 700)
	tt.Frame()
	if err := tt.Click("停止"); err != nil {
		t.Fatalf("点选项失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("提交回答"); err != nil {
		t.Fatalf("提交失败: %v", err)
	}
	tt.Frame()
	if len(eng.answers) != 1 || len(eng.answers[0]) != 1 || eng.answers[0][0].OptionID != "no" {
		t.Fatalf("选项没有回传: %+v", eng.answers)
	}
	if len(a.Questions) != 0 {
		t.Fatalf("回答后提问应出队: %+v", a.Questions)
	}
}

func TestQuestionDialogHandlesMultiple(t *testing.T) {
	a, eng := askApp()
	a.BotQuestion(1, 1, app.Question{
		ID: "ask-multi", Items: []app.QuestionItem{
			{ID: "q1", Question: "要继续吗?", Options: []app.QuestionOption{{ID: "yes", Label: "继续"}, {ID: "no", Label: "停止"}}},
			{ID: "q2", Question: "要通知谁?", Options: []app.QuestionOption{{ID: "team", Label: "团队"}, {ID: "none", Label: "不通知"}}},
		},
		Timeout: 2 * time.Minute,
	})
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 900, 700)
	tt.Frame()
	if err := tt.Click("继续"); err != nil {
		t.Fatalf("第一题点选失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("下一题"); err != nil {
		t.Fatalf("下一题失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("团队"); err != nil {
		t.Fatalf("第二题点选失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("提交回答"); err != nil {
		t.Fatalf("提交失败: %v", err)
	}
	tt.Frame()
	if len(eng.answers) != 1 || len(eng.answers[0]) != 2 {
		t.Fatalf("多题回答没有回传: %+v", eng.answers)
	}
	if eng.answers[0][0].OptionID != "yes" || eng.answers[0][1].OptionID != "team" {
		t.Fatalf("多题选项不对: %+v", eng.answers[0])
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
