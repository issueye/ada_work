package app

import (
	"strings"
	"testing"
	"time"
)

type botContextEngine struct {
	recordingBotEngine
	text string
}

func (e *botContextEngine) InjectContext(_ int, text string) error {
	e.text = text
	return nil
}

func TestBotSendInjectsIntoRunningTarget(t *testing.T) {
	target := &Session{
		ID: 1, BotID: 2, Updated: time.Now(),
		Messages: []*Message{{ID: 1, Role: RoleAssistant, Text: "生成中", Streaming: true}},
	}
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "小A"}, {ID: 2, Name: "小B"}},
		Sessions: []*Session{target},
		Engine:   &botContextEngine{},
	}
	// 目标会话不能是当前会话，否则未读计数不影响断言；保持 ActiveID=0。
	if _, err := a.SendBotMessage(1, 0, 2, "补充内容", false, false, ""); err != nil {
		t.Fatal(err)
	}
	if len(a.queuedTexts(target)) != 0 {
		t.Fatalf("跨机器人回复不应排队: %+v", a.queuedTexts(target))
	}
	if len(target.Messages[0].Parts) != 1 || target.Messages[0].Parts[0].Kind != PartContext {
		t.Fatalf("应插入上下文过程行: %+v", target.Messages[0].Parts)
	}
	eng := a.Engine.(*botContextEngine)
	if !strings.Contains(eng.text, "补充内容") || !strings.Contains(eng.text, "小A") {
		t.Fatalf("注入内容不对: %q", eng.text)
	}

	// 目标 agent 不支持注入时退回队列。
	target.Messages[0].Streaming = true
	target.Messages[0].Parts = nil
	a.Engine = &recordingBotEngine{}
	if _, err := a.SendBotMessage(1, 0, 2, "回退", false, false, ""); err != nil {
		t.Fatal(err)
	}
	if len(a.queuedTexts(target)) != 1 {
		t.Fatalf("不支持注入时应退回队列: %+v", a.queuedTexts(target))
	}
}

// TestBotSendInjectsWhenLastMessageIsNotStreaming 守住「回复自动注入」:
// 目标最后一条不是 streaming 的 assistant 时也要注入,而不是开新一轮或排进待发送。
//
// 这正是用户看到的故障:卡片上挂着一条「【来自 项目经理助手】…」要手动点「插入」。
// s.Running() 只认消息形态,而目标常常处在「刚唤醒、等模型第一步」或
// 「工具执行中、最后一条还是 user」——回合活着、可以注入,却会被判成 false。
func TestBotSendInjectsWhenLastMessageIsNotStreaming(t *testing.T) {
	// 最后一条是 user:典型「刚发出去、模型还没回第一步」的形态。
	target := &Session{
		ID: 1, BotID: 2, Updated: time.Now(),
		Messages: []*Message{{ID: 1, Role: RoleUser, Text: "开始吧"}},
	}
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "小A"}, {ID: 2, Name: "小B"}},
		Sessions: []*Session{target},
		Engine:   &botContextEngine{},
	}
	if target.Running() {
		t.Fatal("前提:最后一条不是 streaming,不应被判为 Running")
	}

	res, err := a.SendBotMessage(1, 0, 2, "上岗自检", false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Queued {
		t.Fatalf("不该排进待发送(用户要手动点「插入」): %+v", a.queuedTexts(target))
	}
	if len(a.queuedTexts(target)) != 0 {
		t.Fatalf("不该排队: %+v", a.queuedTexts(target))
	}
	// 不该凭空多开一条用户消息:那是「发新一轮」而不是「插入当前回合」。
	if len(target.Messages) != 1 {
		t.Fatalf("不该新增消息(应在当前回合注入),得到 %d 条", len(target.Messages))
	}
	last := target.Messages[len(target.Messages)-1]
	if len(last.Parts) != 1 || last.Parts[0].Kind != PartContext {
		t.Fatalf("应留下上下文注入过程行: %+v", last.Parts)
	}
	eng := a.Engine.(*botContextEngine)
	if !strings.Contains(eng.text, "上岗自检") {
		t.Fatalf("注入内容不对: %q", eng.text)
	}
}

// TestBotSendFallsBackToNewTurn 守住兜底:回合确实已结束(引擎没有可注入目标)时才开新一轮。
//
// 桩必须用**不支持注入**的 recordingBotEngine:botContextEngine 无条件返回 nil,
// 连空会话都会被"注入"成功,那样测不到兜底分支。
func TestBotSendFallsBackToNewTurn(t *testing.T) {
	target := &Session{ID: 1, BotID: 2, Updated: time.Now()}
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "小A"}, {ID: 2, Name: "小B"}},
		Sessions: []*Session{target},
		Engine:   &recordingBotEngine{},
	}
	res, err := a.SendBotMessage(1, 0, 2, "新任务", false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Queued {
		t.Fatal("空会话不该排队")
	}
	// 空会话没有可注入的回合,只能开新一轮:第一条是用户消息(正文带来源前缀)。
	// 不假设总条数——开一轮时引擎可能还会补建 assistant。
	if len(target.Messages) == 0 || target.Messages[0].Role != RoleUser {
		t.Fatalf("应开新一轮并以用户消息开头: %+v", target.Messages)
	}
	if !strings.Contains(target.Messages[0].Text, "新任务") {
		t.Fatalf("新一轮的正文不对: %q", target.Messages[0].Text)
	}
}
