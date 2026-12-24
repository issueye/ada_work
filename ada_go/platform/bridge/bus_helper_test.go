package bridge_test

// bus-helper:工具参数透传、扩展缺失拒绝、llm/request 末尾注入与 context/injected 上报。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	memory "github.com/issueye/ada_go_v2/plugins/provider/session-memory"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamllm "github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeBusHost struct {
	caps       seamhost.Capabilities
	method     string
	session    string
	params     map[string]any
	drain      map[string]any
	drainCalls int
}

func (f *fakeBusHost) Capabilities() seamhost.Capabilities { return f.caps }
func (f *fakeBusHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}
func (f *fakeBusHost) WriteTextFile(context.Context, string, string, string) error { return nil }
func (f *fakeBusHost) Invoke(_ context.Context, sessionID, method string, params map[string]any, out any) error {
	f.method, f.session, f.params = method, sessionID, params
	var payload any
	switch method {
	case "bus.publish":
		payload = map[string]any{"id": "m1", "topic": params["topic"], "matched": 1, "dropped": 0}
	case "bus.subscribe":
		payload = map[string]any{"id": "sub-1", "topic": params["topic"], "mode": params["mode"]}
	case "bot.send":
		payload = map[string]any{
			"to":        map[string]any{"id": 2, "name": "小张", "state": "运行中"},
			"sessionId": 9, "queued": false, "waiting": params["await"] == true,
		}
	case "bus.unsubscribe":
		payload = map[string]any{"ok": true}
	case "bus.list":
		payload = map[string]any{
			"botId": 1,
			"subscriptions": []map[string]any{
				{"id": "sub-1", "topic": "sys/bot/+/state", "mode": "pull", "queue": 2},
			},
			"topics": map[string]string{"inbox": "bot/1/inbox", "outbox": "bot/1/outbox"},
			"limits": map[string]int{"subscriptionsPerSession": 8, "subscriptionsTotal": 64, "autoPerBotPerMinute": 6},
		}
	case "bus.drain":
		f.drainCalls++
		if f.drain != nil {
			payload = f.drain
		} else {
			payload = map[string]any{"messages": []any{}, "dropped": 0, "more": false}
		}
	default:
		payload = map[string]any{}
	}
	raw, _ := json.Marshal(payload)
	return json.Unmarshal(raw, out)
}

func mountBusHelper(t *testing.T, fake *fakeBusHost) (*kernaltest.App, *seamtools.Registry, *session.Registry) {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(p contract.Plugin) {
		t.Helper()
		f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
		if err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
		if err := f.Ready(context.Background()); err != nil {
			t.Fatalf("%s 未就绪: %v", p.Name(), err)
		}
	}
	mount(seamtools.Plugin())
	mount(seamhost.Plugin())
	mount(session.Plugin())
	mount(memory.Plugin())
	reg, err := contract.Service[*seamhost.Registry](app.Root(), seamhost.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.Load("../../plugins/tool/bus-helper")
	if err != nil {
		t.Fatalf("读取 bus-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 bus-helper 失败: %v", err)
	}
	mount(p)
	tools, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := contract.Service[*session.Registry](app.Root(), "session")
	if err != nil {
		t.Fatal(err)
	}
	return app, tools, sessions
}

func busResultText(res seamtools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

func TestTSBusHelperTools(t *testing.T) {
	fake := &fakeBusHost{caps: seamhost.Capabilities{Extensions: []string{"bus"}}}
	_, reg, _ := mountBusHelper(t, fake)

	pub := callBot(t, reg, "bus_publish", "s1", map[string]any{
		"topic": "bot/2/inbox", "text": "你好", "attrs": map[string]string{"k": "v"},
		"replyTo": "bot/1/outbox", "correlationId": "c-1",
	})
	if pub.Status != seamtools.StatusOK || !strings.Contains(busResultText(pub), "匹配 1") {
		t.Fatalf("发布结果不符: %+v", pub)
	}
	if fake.method != "bus.publish" || fake.session != "s1" || fake.params["topic"] != "bot/2/inbox" {
		t.Fatalf("发布参数不符: method=%s session=%s params=%+v", fake.method, fake.session, fake.params)
	}
	if fake.params["replyTo"] != "bot/1/outbox" || fake.params["correlationId"] != "c-1" {
		t.Fatalf("reply 元数据没有透传: %+v", fake.params)
	}

	sub := callBot(t, reg, "bus_subscribe", "s1", map[string]any{
		"topic": "sys/bot/+/state", "mode": "pull",
		"where": map[string]string{"status": "done"}, "allowSelf": true,
	})
	if sub.Status != seamtools.StatusOK || !strings.Contains(busResultText(sub), "sub-1") {
		t.Fatalf("订阅结果不符: %+v", sub)
	}
	if fake.params["where"] == nil || fake.params["allowSelf"] != true {
		t.Fatalf("where/allowSelf 没有透传: %+v", fake.params)
	}

	list := callBot(t, reg, "bus_list", "s1", map[string]any{})
	if list.Status != seamtools.StatusOK || !strings.Contains(busResultText(list), "sys/bot/+/state") ||
		!strings.Contains(busResultText(list), "bot/1/inbox") {
		t.Fatalf("列表结果不符: %+v", list)
	}

	unsub := callBot(t, reg, "bus_unsubscribe", "s1", map[string]any{"id": "sub-1"})
	if unsub.Status != seamtools.StatusOK || !strings.Contains(busResultText(unsub), "已取消") {
		t.Fatalf("取消结果不符: %+v", unsub)
	}
	if fake.params["id"] != "sub-1" {
		t.Fatalf("取消参数不符: %+v", fake.params)
	}
}

// TestTSBusHelperSendAlias 守住 bus_send 复用总线化的 bot.send。
func TestTSBusHelperSendAlias(t *testing.T) {
	fake := &fakeBusHost{caps: seamhost.Capabilities{Extensions: []string{"bot", "bus"}}}
	_, reg, _ := mountBusHelper(t, fake)
	res := callBot(t, reg, "bus_send", "s1", map[string]any{
		"to": "小张", "text": "你好", "await": true, "note": "等结果",
	})
	if res.Status != seamtools.StatusOK || !strings.Contains(busResultText(res), "等待唤醒") {
		t.Fatalf("bus_send 结果不符: %+v", res)
	}
	if fake.method != "bot.send" || fake.session != "s1" ||
		fake.params["to"] != "小张" || fake.params["await"] != true {
		t.Fatalf("应调用总线化的 bot.send: method=%s params=%+v", fake.method, fake.params)
	}
}

// TestTSBusHelperDeniedWithoutExtension 守住没有 bus 扩展时工具拒绝，不静默退役。
func TestTSBusHelperDeniedWithoutExtension(t *testing.T) {
	fake := &fakeBusHost{caps: seamhost.Capabilities{}}
	_, reg, _ := mountBusHelper(t, fake)
	res := callBot(t, reg, "bus_publish", "s1", map[string]any{"topic": "topic/a", "text": "x"})
	if res.Status != seamtools.StatusDenied || fake.method != "" {
		t.Fatalf("没有扩展应拒绝且不发请求: %+v method=%s", res, fake.method)
	}
}

// TestTSBusHelperDrainsIntoRequest 守住 pull 注入与 context/injected 上报。
func TestTSBusHelperDrainsIntoRequest(t *testing.T) {
	fake := &fakeBusHost{
		caps: seamhost.Capabilities{Extensions: []string{"bus"}},
		drain: map[string]any{
			"messages": []map[string]any{
				{"id": "m1", "topic": "sys/bot/2/turn-end", "from": map[string]any{"kind": "host", "name": "宿主"},
					"text": "机器人 B 完成了一轮"},
			},
			"dropped": 0, "more": false,
		},
	}
	app, _, sessions := mountBusHelper(t, fake)
	sess, err := sessions.Open(context.Background(), "", session.Meta{Title: "bus"})
	if err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}

	type report struct{ kind, source, text string }
	got := make(chan report, 2)
	dispose := app.Root().On("control/update", func(_ context.Context, _ contract.Context, args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		m, ok := args[0].(map[string]any)
		if !ok {
			return nil, nil
		}
		r := report{}
		r.kind, _ = m["kind"].(string)
		if data, ok := m["data"].(map[string]any); ok {
			r.source, _ = data["source"].(string)
			r.text, _ = data["text"].(string)
		}
		got <- r
		return nil, nil
	})
	t.Cleanup(func() { _ = dispose(context.Background()) })

	req := &seamllm.Request{
		SessionID: sess.ID(), TurnID: "turn-1",
		Messages: []seamllm.Message{
			{Role: seamllm.RoleUser, Content: []seamllm.Block{{Kind: seamllm.BlockText, Text: "hi"}}},
		},
	}
	ctx := session.WithSession(context.Background(), sess)
	out, err := app.Root().Waterfall(ctx, seamllm.EventRequest, req)
	if err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}
	gotReq, ok := out.(*seamllm.Request)
	if !ok {
		t.Fatalf("应还原成 *seamllm.Request: %T", out)
	}
	if fake.drainCalls == 0 {
		t.Fatalf("waterfall 没有调用 bus.drain（handler 未执行或被跳过）")
	}
	if fake.session != sess.ID() {
		t.Fatalf("drain 应绑定会话: got=%s want=%s", fake.session, sess.ID())
	}
	if len(gotReq.Messages) != 2 {
		t.Fatalf("应注入一条消息总线段: %+v", gotReq.Messages)
	}
	if !strings.Contains(gotReq.Messages[len(gotReq.Messages)-1].Text(), "【消息总线】") ||
		!strings.Contains(gotReq.Messages[len(gotReq.Messages)-1].Text(), "turn-end") {
		t.Fatalf("注入内容不对: %+v", gotReq.Messages)
	}
	if fake.session != sess.ID() {
		t.Fatalf("drain 应绑定会话: got=%s want=%s", fake.session, sess.ID())
	}
	if fake.drainCalls == 0 {
		t.Fatalf("waterfall 没有调用 bus.drain（handler 未执行或被跳过）")
	}
	select {
	case r := <-got:
		if r.kind != "context/injected" || r.source != "消息总线" || !strings.Contains(r.text, "turn-end") {
			t.Fatalf("上报字段不对: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("bus-helper 没有上报 context/injected")
	}
}
