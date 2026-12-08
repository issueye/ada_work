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
	part := s.Messages[1].Parts[0]
	// 标签只说明来源；正文要留下来，界面才能展开回看。
	if part.Text != "排队消息" || part.Detail != "补充：先看 docs/team.md" {
		t.Fatalf("上下文 part 应带来源标签与正文: %+v", part)
	}
	if part.Open {
		t.Fatal("新插入的上下文应默认收起（与工具/思考行一致）")
	}
	eng := a.Engine.(*injectEngine)
	if eng.sessionID != 1 || !strings.Contains(eng.text, "docs/team.md") {
		t.Fatalf("没有调用 agent 注入: %+v", eng)
	}

	// 外部调用方一律走 InsertContext：按会话寻址，来源标签与正文分开落。
	eng2 := &injectEngine{}
	a.Engine = eng2
	s.Messages[1].Streaming = true
	if err := a.InsertContext(s.ID, "外部补充：先跑测试", "自动化脚本"); err != nil {
		t.Fatal(err)
	}
	if eng2.sessionID != s.ID || eng2.text != "外部补充：先跑测试" {
		t.Fatalf("没有把正文插进指定会话: %+v", eng2)
	}
	parts := s.Messages[1].Parts
	external := parts[len(parts)-1]
	if external.Kind != PartContext || external.Text != "自动化脚本" || external.Detail != "外部补充：先跑测试" {
		t.Fatalf("InsertContext 应落下来源标签与正文: %+v", external)
	}
	// 未知会话与没在生成的会话都拒绝，调用方据此退回排队或提示。
	if err := a.InsertContext(99, "x", "y"); err == nil {
		t.Fatal("未知会话应拒绝")
	}
	s.Messages[1].Streaming = false
	if err := a.InsertContext(s.ID, "x", "y"); err == nil {
		t.Fatal("没有运行中的回合应拒绝")
	}
	s.Messages[1].Streaming = true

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
