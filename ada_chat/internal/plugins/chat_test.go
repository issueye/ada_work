package plugins

import (
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/app"
)

// chatHostEngine 记录外部入口发给机器人的文本。
type chatHostEngine struct {
	sends []string
}

func (e *chatHostEngine) Start(*app.Bot) error { return nil }
func (e *chatHostEngine) Stop(int) error       { return nil }
func (e *chatHostEngine) Send(_ *app.Bot, _ int, text string, _ int) error {
	e.sends = append(e.sends, text)
	return nil
}
func (e *chatHostEngine) Cancel(int, int) error                   { return nil }
func (e *chatHostEngine) Approve(int, string, bool, string) error { return nil }
func (e *chatHostEngine) Close() error                            { return nil }

// TestHostChatServices 守住 host.chat.send / host.chat.read：
// 服务已暴露、能力可声明，发送走 App 发送链路，读取返回指定机器人的最近对话。
func TestHostChatServices(t *testing.T) {
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	eng := &chatHostEngine{}
	a := &app.App{Engine: eng}
	a.Bots = []*app.Bot{{ID: 1, Name: "小橘", State: app.BotRunning}}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)

	caps := map[string]bool{}
	for _, c := range h.adat.HostCapabilities() {
		caps[c] = true
	}
	for _, want := range []string{"host.chat.send", "host.chat.read"} {
		if !caps[want] {
			t.Fatalf("宿主应暴露 %s: %v", want, caps)
		}
	}

	res, err := h.chatSend(ChatSendInput{BotID: 1, Text: "你好"})
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if res.SessionID == 0 || res.Queued || len(eng.sends) != 1 || eng.sends[0] != "你好" {
		t.Fatalf("发送结果不符: res=%+v sends=%v", res, eng.sends)
	}
	// 模拟机器人回完这一轮。
	s := a.SessionByID(res.SessionID)
	if s == nil || len(s.Messages) < 2 {
		t.Fatalf("应写入用户消息与助手占位: %+v", s)
	}
	turn := s.Messages[1].ID
	a.BotDelta(1, turn, "喵～")
	a.BotTurnDone(1, turn, "喵～")

	read, err := h.chatRead(ChatReadInput{BotID: 1, Limit: 4})
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if read.SessionID != res.SessionID || len(read.Messages) != 2 || read.Messages[1].Text != "喵～" {
		t.Fatalf("读取结果不符: %+v", read)
	}
	if _, err := h.chatSend(ChatSendInput{BotID: 99, Text: "你好"}); err == nil {
		t.Fatal("不存在的机器人应报错")
	}
}

// TestHostChatReadAllSessions 守住 host.chat.read 的 allSessions 模式：
// 只读一个会话的旧语义不变；宠物传 allSessions=true 时合并该机器人全部会话。
func TestHostChatReadAllSessions(t *testing.T) {
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	now := time.Now()
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小橘", State: app.BotRunning}}}
	a.Sessions = []*app.Session{
		{ID: 1, BotID: 1, Title: "会话一", Updated: now.Add(-time.Minute), Messages: []*app.Message{
			{ID: 10, Role: app.RoleAssistant, Text: "第一条结果", At: now.Add(-time.Minute)},
		}},
		{ID: 2, BotID: 1, Title: "会话二", Updated: now, Messages: []*app.Message{
			{ID: 20, Role: app.RoleAssistant, Text: "第二条结果", At: now},
		}},
	}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)

	read, err := h.chatRead(ChatReadInput{BotID: 1, AllSessions: true, Limit: 10})
	if err != nil {
		t.Fatalf("跨会话读取失败: %v", err)
	}
	if read.SessionCount != 2 || len(read.Messages) != 2 ||
		read.Messages[0].Text != "第一条结果" || read.Messages[1].SessionTitle != "会话二" {
		t.Fatalf("allSessions 应合并该机器人全部会话并带来源: %+v", read)
	}
	// 不传 allSessions 时保持旧语义：默认只给最近一条普通会话。
	single, err := h.chatRead(ChatReadInput{BotID: 1, Limit: 10})
	if err != nil || single.SessionID != 2 || len(single.Messages) != 1 {
		t.Fatalf("默认模式仍应只读最近会话: %+v err=%v", single, err)
	}
}
