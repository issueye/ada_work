package plugins

import (
	"path/filepath"
	"testing"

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
