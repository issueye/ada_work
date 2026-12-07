package app

import (
	"strings"
	"testing"
	"time"
)

type injectEngine struct {
	recordingBotEngine
	sessionID int
	text      string
	err       error
}

func (e *injectEngine) InjectContext(sessionID int, text string) error {
	e.sessionID, e.text = sessionID, text
	return e.err
}

func TestInjectQueuedContext(t *testing.T) {
	s := &Session{
		ID: 1, BotID: 2,
		Messages: []*Message{
			{ID: 1, Role: RoleUser, Text: "开始", At: time.Now()},
			{ID: 2, Role: RoleAssistant, Text: "生成中", At: time.Now(), Streaming: true},
		},
		Queue: []string{"补充：先看 docs/team.md"},
	}
	a := &App{ActiveID: 1, Sessions: []*Session{s}, Engine: &injectEngine{}}
	a.Bots = []*Bot{{ID: 2, Name: "小B"}}

	if err := a.InjectQueued(0); err != nil {
		t.Fatal(err)
	}
	if len(s.Queue) != 0 {
		t.Fatalf("插入后队列应为空: %+v", s.Queue)
	}
	if len(s.Messages) != 2 || len(s.Messages[1].Parts) != 1 ||
		s.Messages[1].Parts[0].Kind != PartContext {
		t.Fatalf("上下文应插到当前 assistant 过程里: %+v", s.Messages)
	}
	eng := a.Engine.(*injectEngine)
	if eng.sessionID != 1 || !strings.Contains(eng.text, "docs/team.md") {
		t.Fatalf("没有调用 agent 注入: %+v", eng)
	}

	// 不在运行中：保留排队，返回明确错误。
	s.Messages[1].Streaming = false
	s.Queue = []string{"稍后"}
	if err := a.InjectQueued(0); err == nil {
		t.Fatal("非运行中应拒绝插入")
	}
	if len(s.Queue) != 1 {
		t.Fatalf("失败时不应丢掉排队消息: %+v", s.Queue)
	}

	// agent 不支持：同样保留排队。
	s.Messages[1].Streaming = true
	a.Engine = &recordingBotEngine{}
	if err := a.InjectQueued(0); err == nil {
		t.Fatal("不支持注入的引擎应报错")
	}
	if len(s.Queue) != 1 {
		t.Fatal("失败时队列不应变化")
	}
}
