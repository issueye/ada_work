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
	if len(target.Queue) != 0 {
		t.Fatalf("跨机器人回复不应排队: %+v", target.Queue)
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
	if len(target.Queue) != 1 {
		t.Fatalf("不支持注入时应退回队列: %+v", target.Queue)
	}
}
