package bot

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/acp"
	"ada_chat/internal/app"
)

type recordingEngine struct{ sent []string }

func (r *recordingEngine) Start(*app.Bot) error { return nil }
func (r *recordingEngine) Stop(int) error       { return nil }
func (r *recordingEngine) Send(_ *app.Bot, _ int, text string, _ int) error {
	r.sent = append(r.sent, text)
	return nil
}
func (r *recordingEngine) Cancel(int, int) error { return nil }
func (r *recordingEngine) Approve(int, string, bool, string) error {
	return nil
}
func (r *recordingEngine) Close() error { return nil }

func TestACPBotListAndSend(t *testing.T) {
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "小张", Workspace: "E:/a"},
			{ID: 2, Name: "小李", Workspace: "E:/b"},
		},
		Sessions: []*app.Session{{ID: 1, Title: "旧会话", BotID: 2}},
		Engine:   &recordingEngine{},
	}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{acpBindings: map[string]acpBinding{"s1": {BotID: 1, Turn: 1}}}

	params, _ := json.Marshal(map[string]string{"sessionId": "s1"})
	raw, err := s.acpBotList(r, params)
	if err != nil {
		t.Fatalf("bot/list 失败: %v", err)
	}
	bots, ok := raw.(map[string]any)["bots"].([]app.BotOpsInfo)
	if !ok || len(bots) != 2 || !bots[0].Self {
		t.Fatalf("bot/list 结果不符: %#v", raw)
	}

	params, _ = json.Marshal(map[string]string{"sessionId": "s1", "to": "小李", "text": "你好"})
	raw, err = s.acpBotSend(r, params)
	if err != nil {
		t.Fatalf("bot/send 失败: %v", err)
	}
	res, ok := raw.(BotSendResultView)
	if !ok || res.SessionID != 1 || res.To.Name != "小李" {
		t.Fatalf("bot/send 结果不符: %#v", raw)
	}
	msgs := a.SessionByID(1).Messages
	if len(msgs) != 2 || !strings.HasPrefix(msgs[0].Text, "【来自 小张】") {
		t.Fatalf("目标会话消息不符: %+v", msgs)
	}
}

// TestACPBotMethodsOverRPC 走一遍真实 ACP 反向请求:agent → host 的 bot/list、
// bot/send 注册与结果编码,而不是直接调用处理器。
func TestACPBotMethodsOverRPC(t *testing.T) {
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "小张", Workspace: "E:/a"},
			{ID: 2, Name: "小李", Workspace: "E:/b"},
		},
		Sessions: []*app.Session{{ID: 1, Title: "旧会话", BotID: 2}},
		Engine:   &recordingEngine{},
	}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	hostEnd, agentEnd := net.Pipe()
	host := acp.New(hostEnd, hostEnd)
	t.Cleanup(func() { _ = host.Close(); _ = agentEnd.Close() })
	agent := acp.New(agentEnd, agentEnd)
	t.Cleanup(func() { _ = agent.Close() })
	r := &instance{acp: host, acpBindings: map[string]acpBinding{"s1": {BotID: 1}}}
	s.bindACP(r)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var list struct {
		Bots []app.BotOpsInfo `json:"bots"`
	}
	if err := agent.Call(ctx, "bot/list", map[string]string{"sessionId": "s1"}, &list); err != nil {
		t.Fatalf("bot/list 失败: %v", err)
	}
	if len(list.Bots) != 2 || !list.Bots[0].Self {
		t.Fatalf("bot/list 结果不符: %+v", list.Bots)
	}

	var sent BotSendResultView
	if err := agent.Call(ctx, "bot/send", map[string]string{
		"sessionId": "s1", "to": "小李", "text": "你好",
	}, &sent); err != nil {
		t.Fatalf("bot/send 失败: %v", err)
	}
	if sent.To.Name != "小李" || sent.SessionID != 1 {
		t.Fatalf("bot/send 结果不符: %+v", sent)
	}

	var read BotReadResultView
	if err := agent.Call(ctx, "bot/read", map[string]any{
		"sessionId": "s1", "to": "小李", "limit": 2,
	}, &read); err != nil {
		t.Fatalf("bot/read 失败: %v", err)
	}
	if read.SessionID != 1 || len(read.Messages) != 2 {
		t.Fatalf("bot/read 结果不符: %+v", read)
	}
	if !strings.HasPrefix(read.Messages[0].Text, "【来自 小张】") {
		t.Fatalf("应读到跨机器人消息: %+v", read.Messages)
	}
}

func TestACPBotOpsRequireBinding(t *testing.T) {
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "小张"}}}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{acpBindings: map[string]acpBinding{}}
	params, _ := json.Marshal(map[string]string{"sessionId": "s1"})
	if _, err := s.acpBotList(r, params); err == nil {
		t.Fatal("没有会话绑定应拒绝")
	}
}
