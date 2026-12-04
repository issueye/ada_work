package app

// 提问/通知的队列与回传:入队去重、回答路由、回合清理、通知展示后丢弃。

import (
	"testing"
	"time"
)

type askEngine struct {
	queueEngine
	answers []QuestionAnswer
	ids     []string
}

func (e *askEngine) Answer(botID int, id, optionID, text string) error {
	e.answers = append(e.answers, QuestionAnswer{OptionID: optionID, Text: text})
	e.ids = append(e.ids, id)
	return nil
}

func questionApp() (*App, *askEngine) {
	eng := &askEngine{}
	a := &App{Engine: eng}
	a.Bots = []*Bot{{ID: 1, Name: "小助手", State: BotRunning}}
	return a, eng
}

func TestQuestionQueueAndAnswer(t *testing.T) {
	a, eng := questionApp()
	q := Question{ID: "ask-1", Question: "要继续吗?", Options: []QuestionOption{{ID: "yes", Label: "是"}, {ID: "no", Label: "否"}}}
	a.BotQuestion(1, 3, q)
	a.BotQuestion(1, 3, q) // 重复 id 只入队一次
	if len(a.Questions) != 1 || a.Questions[0].BotID != 1 || a.Questions[0].Turn != 3 {
		t.Fatalf("提问队列不对: %+v", a.Questions)
	}
	if err := a.AnswerQuestion("ask-1", "yes", ""); err != nil {
		t.Fatal(err)
	}
	if len(a.Questions) != 0 {
		t.Fatalf("回答后队列应清空: %+v", a.Questions)
	}
	if len(eng.answers) != 1 || eng.answers[0].OptionID != "yes" || eng.ids[0] != "ask-1" {
		t.Fatalf("回答没有回传: %+v %+v", eng.ids, eng.answers)
	}
	// 重复回答/未知 id:宽容处理。
	if err := a.AnswerQuestion("ask-1", "no", ""); err != nil {
		t.Fatal(err)
	}
	if len(eng.answers) != 1 {
		t.Fatalf("重复回答不应再次回传: %+v", eng.answers)
	}
}

func TestQuestionCancelAndCleanup(t *testing.T) {
	a, eng := questionApp()
	a.BotQuestion(1, 4, Question{ID: "ask-2", Question: "q", AllowFreeText: true})
	if err := a.AnswerQuestion("ask-2", "", ""); err != nil {
		t.Fatal(err)
	}
	if len(eng.answers) != 1 || eng.answers[0] != (QuestionAnswer{}) {
		t.Fatalf("取消应回传空回答: %+v", eng.answers)
	}
	a.BotQuestion(1, 5, Question{ID: "ask-3", Question: "q2", AllowFreeText: true})
	a.removeQuestions(1, 5)
	if len(a.Questions) != 0 {
		t.Fatalf("回合结束后提问应清掉: %+v", a.Questions)
	}
}

func TestNoticesAppearAndDrop(t *testing.T) {
	a, _ := questionApp()
	a.BotNotice(1, "构建", "构建完成", "success")
	a.BotNotice(1, "", "第二条", "")
	if len(a.Notices) != 2 {
		t.Fatalf("通知队列不对: %+v", a.Notices)
	}
	first := a.Notices[0]
	if first.Title != "构建" || first.Text != "构建完成" || first.Level != "success" {
		t.Fatalf("通知内容不对: %+v", first)
	}
	a.DropNotice(first.ID)
	if len(a.Notices) != 1 || a.Notices[0].Text != "第二条" {
		t.Fatalf("丢弃后队列不对: %+v", a.Notices)
	}
	a.BotNotice(1, "", "  ", "info")
	if len(a.Notices) != 1 {
		t.Fatalf("空通知不应入队: %+v", a.Notices)
	}
	_ = time.Second
}
