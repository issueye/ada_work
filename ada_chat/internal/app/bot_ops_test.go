package app

import (
	"strings"
	"testing"
	"time"
)

type recordingBotEngine struct {
	sent []string
}

func (f *recordingBotEngine) Start(b *Bot) error { return nil }
func (f *recordingBotEngine) Stop(id int) error  { return nil }
func (f *recordingBotEngine) Send(b *Bot, turn int, text string, sessionID int) error {
	f.sent = append(f.sent, text)
	return nil
}
func (f *recordingBotEngine) Cancel(botID, turn int) error { return nil }
func (f *recordingBotEngine) Approve(botID int, id string, allow bool, reason string) error {
	return nil
}
func (f *recordingBotEngine) Close() error { return nil }

func TestBotListMarksSelf(t *testing.T) {
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "小张", Workspace: "E:/a", State: BotRunning},
		{ID: 2, Name: "小李", Workspace: "E:/b"},
	}}
	list := a.BotList(1)
	if len(list) != 2 || !list[0].Self || list[1].Self {
		t.Fatalf("self 标记不符: %+v", list)
	}
	if list[0].State != "运行中" || list[1].State != "已停止" {
		t.Fatalf("状态映射不符: %+v", list)
	}
}

func TestResolveBot(t *testing.T) {
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "小张"},
		{ID: 2, Name: "小李"},
	}}
	if b, err := a.ResolveBot("2"); err != nil || b.ID != 2 {
		t.Fatalf("按 id 解析失败: %v", err)
	}
	if b, err := a.ResolveBot("小李"); err != nil || b.ID != 2 {
		t.Fatalf("按名字解析失败: %v", err)
	}
	if _, err := a.ResolveBot("小王"); err == nil {
		t.Fatal("不存在的名字应报错")
	}
	a.Bots = append(a.Bots, &Bot{ID: 3, Name: "小李"})
	if _, err := a.ResolveBot("小李"); err == nil {
		t.Fatal("重名应要求改用 id")
	}
}

func TestSendBotMessage(t *testing.T) {
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "小张", Workspace: "E:/a"}, {ID: 2, Name: "小李", Workspace: "E:/b"}},
		Sessions: []*Session{{ID: 1, Title: "旧会话", BotID: 2, Updated: time.Now()}},
		Engine:   &recordingBotEngine{},
	}
	a.nextID = 1
	res, err := a.SendBotMessage(1, 2, "你好", false)
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if res.Queued || res.SessionID != 1 {
		t.Fatalf("发送结果不符: %+v", res)
	}
	s := a.SessionByID(1)
	if len(s.Messages) != 2 || !strings.HasPrefix(s.Messages[0].Text, "【来自 小张】") {
		t.Fatalf("消息应带来源前缀: %+v", s.Messages)
	}
	if got := a.Engine.(*recordingBotEngine).sent; len(got) != 1 || !strings.HasPrefix(got[0], "【来自 小张】") {
		t.Fatalf("应把带前缀的消息交给目标机器人: %+v", got)
	}
	if s.Unread != 1 {
		t.Fatalf("目标会话不在前台时应标记未读: %d", s.Unread)
	}
}

func TestSendBotMessageQueuesWhenBusy(t *testing.T) {
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "小张"}, {ID: 2, Name: "小李"}},
		Sessions: []*Session{{
			ID: 1, Title: "运行中", BotID: 2,
			Messages: []*Message{{ID: 1, Role: RoleAssistant, Streaming: true}},
		}},
		Engine: &recordingBotEngine{},
	}
	a.nextID = 1
	res, err := a.SendBotMessage(1, 2, "排队", false)
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if !res.Queued {
		t.Fatalf("运行中应排队: %+v", res)
	}
	if got := a.SessionByID(1).Queue; len(got) != 1 || !strings.HasPrefix(got[0], "【来自 小张】") {
		t.Fatalf("队列内容不符: %+v", got)
	}
	if len(a.Engine.(*recordingBotEngine).sent) != 0 {
		t.Fatal("排队时不应立即发送")
	}
}

func TestSendBotMessageNewSession(t *testing.T) {
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "小张"}, {ID: 2, Name: "小李"}},
		Sessions: []*Session{{ID: 1, Title: "旧会话", BotID: 2}},
		Engine:   &recordingBotEngine{},
	}
	a.nextID = 1
	res, err := a.SendBotMessage(1, 2, "开个新会话", true)
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if res.SessionID == 1 {
		t.Fatalf("newSession 应新建会话: %+v", res)
	}
	if len(a.SessionByID(1).Messages) != 0 {
		t.Fatal("旧会话不应被改动")
	}
	if got := a.SessionByID(res.SessionID); got == nil || len(got.Messages) != 2 {
		t.Fatalf("新会话消息不符: %+v", got)
	}
}

func TestBotRecentMessages(t *testing.T) {
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "小张"}, {ID: 2, Name: "小李"}},
		Sessions: []*Session{{
			ID: 1, Title: "对话", BotID: 2,
			Messages: []*Message{
				{ID: 1, Role: RoleUser, Text: "一"},
				{ID: 2, Role: RoleAssistant, Text: "二"},
				{ID: 3, Role: RoleUser, Text: "三"},
				{ID: 4, Role: RoleAssistant, Text: "四", Streaming: true},
			},
		}},
	}
	res, err := a.BotRecentMessages(2, 0, 2)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if res.SessionID != 1 || len(res.Messages) != 2 {
		t.Fatalf("读取结果不符: %+v", res)
	}
	if res.Messages[0].Role != "user" || res.Messages[0].Text != "三" {
		t.Fatalf("应返回末尾两条: %+v", res.Messages)
	}
	if !res.Messages[1].Streaming {
		t.Fatalf("生成中标记应保留: %+v", res.Messages[1])
	}
	// 指定会话必须属于目标机器人,避免用一个会话 id 读到别人的对话。
	if _, err := a.BotRecentMessages(1, 1, 1); err == nil {
		t.Fatal("读取不属于目标的会话应报错")
	}
}

func TestSendBotMessageRejectsBadInput(t *testing.T) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "小张"}, {ID: 2, Name: "小李"}}}
	if _, err := a.SendBotMessage(1, 1, "hi", false); err == nil {
		t.Fatal("发给自己应拒绝")
	}
	if _, err := a.SendBotMessage(1, 2, "  ", false); err == nil {
		t.Fatal("空消息应拒绝")
	}
	if _, err := a.SendBotMessage(1, 2, strings.Repeat("字", MaxBotMessageRunes+1), false); err == nil {
		t.Fatal("超长消息应拒绝")
	}
}
