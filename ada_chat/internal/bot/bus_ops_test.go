package bot

import (
	"encoding/json"
	"strings"
	"testing"

	"ada_chat/internal/app"
	"ada_chat/internal/bus"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// TestRPCBusPublishInbox 守住 bus.publish 的身份绑定与 inbox 落会话。
func TestRPCBusPublishInbox(t *testing.T) {
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "小张", Workspace: "E:/a", State: app.BotRunning},
			{ID: 2, Name: "小李", Workspace: "E:/b", State: app.BotRunning},
		},
		Sessions: []*app.Session{{ID: 1, Title: "旧会话", BotID: 2}},
		Engine:   &recordingEngine{},
	}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1, SessionID: 5}}}

	params, _ := json.Marshal(map[string]any{
		"sessionId": "s1", "topic": "bot/2/inbox", "text": "你好",
		"attrs": map[string]string{"k": "v"},
	})
	raw, err := s.rpcBusPublish(r, params)
	if err != nil {
		t.Fatalf("bus.publish 失败: %v", err)
	}
	view, ok := raw.(app.BusPublishView)
	if !ok || view.Matched != 1 || view.Topic != "bot/2/inbox" {
		t.Fatalf("结果不符: %#v", raw)
	}
	sess := a.SessionByID(1)
	if sess == nil || len(sess.Messages) != 2 || !strings.HasPrefix(sess.Messages[0].Text, "【来自 小张】") {
		t.Fatalf("消息没落到目标会话: %+v", sess)
	}
	if got := a.Engine.(*recordingEngine).sent; len(got) != 1 {
		t.Fatalf("目标引擎应收到一轮: %+v", got)
	}
}

// TestRPCBusSubscribeListDrain 守住订阅/列表/取走闭环与身份隔离。
func TestRPCBusSubscribeListDrain(t *testing.T) {
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "小张", Workspace: "E:/a", State: app.BotRunning},
			{ID: 2, Name: "小李", Workspace: "E:/b", State: app.BotRunning},
		},
		Sessions: []*app.Session{{ID: 1, BotID: 1}, {ID: 2, BotID: 2}},
		Engine:   &recordingEngine{},
	}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{
		"a": {BotID: 1, SessionID: 1},
		"b": {BotID: 2, SessionID: 2},
	}}

	raw, err := s.rpcBusSubscribe(r, busJSON(t, map[string]any{
		"sessionId": "a", "topic": "topic/x", "mode": "pull",
	}))
	if err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	sub := raw.(app.BusSubscribeView)
	if sub.ID == "" || sub.Mode != "pull" {
		t.Fatalf("订阅结果不符: %+v", sub)
	}

	if _, err := s.rpcBusPublish(r, busJSON(t, map[string]any{
		"sessionId": "b", "topic": "topic/x", "text": "事件",
	})); err != nil {
		t.Fatalf("发布失败: %v", err)
	}

	raw, err = s.rpcBusList(r, busJSON(t, map[string]any{"sessionId": "a"}))
	if err != nil {
		t.Fatalf("列表失败: %v", err)
	}
	list := raw.(app.BusListView)
	if len(list.Subscriptions) != 1 || list.Subscriptions[0].Queue != 1 {
		t.Fatalf("列表应有 1 条队列消息: %+v", list.Subscriptions)
	}
	if list.Topics["inbox"] != "bot/1/inbox" {
		t.Fatalf("主题视图不符: %+v", list.Topics)
	}

	raw, err = s.rpcBusDrain(r, busJSON(t, map[string]any{"sessionId": "a", "limit": 10}))
	if err != nil {
		t.Fatalf("取走失败: %v", err)
	}
	drained := raw.(bus.DrainResult)
	if len(drained.Messages) != 1 || !strings.Contains(drained.Messages[0].Text, "事件") {
		t.Fatalf("取走结果不符: %+v", drained)
	}

	// 不能取消别人的订阅。
	r2 := &instance{rpcBindings: map[string]rpcBinding{"b": {BotID: 2, SessionID: 2}}}
	if _, err := s.rpcBusUnsubscribe(r2, busJSON(t, map[string]any{"sessionId": "b", "id": sub.ID})); !seamerr.Is(err, seamerr.ErrDenied) {
		t.Fatalf("别人的订阅应 EDENIED: %v", err)
	}
}

// TestRPCBusACL 守住 sys 发布与 inbox 订阅拒绝，并保留 seamerr 码。
func TestRPCBusACL(t *testing.T) {
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "A", Workspace: "E:/a", State: app.BotRunning}},
		Engine:   &recordingEngine{},
		Sessions: []*app.Session{{ID: 1, BotID: 1}},
	}
	a.SetDispatch(func(fn func()) { fn() })
	s := &Supervisor{app: a}
	r := &instance{rpcBindings: map[string]rpcBinding{"s1": {BotID: 1, SessionID: 1}}}

	_, err := s.rpcBusPublish(r, busJSON(t, map[string]any{
		"sessionId": "s1", "topic": "sys/bot/1/state", "text": "x",
	}))
	if !seamerr.Is(err, seamerr.ErrDenied) {
		t.Fatalf("sys 发布应 EDENIED: %v", err)
	}
	_, err = s.rpcBusSubscribe(r, busJSON(t, map[string]any{
		"sessionId": "s1", "topic": "bot/2/inbox",
	}))
	if !seamerr.Is(err, seamerr.ErrDenied) {
		t.Fatalf("inbox 订阅应 EDENIED: %v", err)
	}
	if _, err := s.rpcBusSubscribe(r, busJSON(t, map[string]any{
		"sessionId": "s1", "topic": "topic/#", "mode": "nope",
	})); !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("未知模式应 EINVALID: %v", err)
	}
	if _, err := s.rpcBusSubscribe(r, busJSON(t, map[string]any{
		"sessionId": "s1", "topic": "topic/#", "mode": "digest",
	})); err != nil {
		t.Fatalf("digest 应可订阅: %v", err)
	}
}

func busJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json 编码失败: %v", err)
	}
	return raw
}
