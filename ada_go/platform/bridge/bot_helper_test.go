package bridge_test

// bot-helper 已迁到 TS:工具逻辑在 plugin.ts,宿主扩展调用走 ada:host.invoke。
// 这里从清单装载 TS 源码,验证六个工具、参数透传与拒绝语义。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	rpc "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeBotHost struct {
	caps    rpc.Capabilities
	invoked bool
	method  string
	session string
	params  map[string]any
	listErr error

	// templates 是 bot.templates 的返回;nil 表示「没有模板」。
	templates []map[string]any
}

func (f *fakeBotHost) Capabilities() rpc.Capabilities { return f.caps }

func (f *fakeBotHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}

func (f *fakeBotHost) WriteTextFile(context.Context, string, string, string) error { return nil }

func (f *fakeBotHost) Invoke(_ context.Context, sessionID, method string, params map[string]any,
	out any) error {
	f.invoked = true
	f.method, f.session, f.params = method, sessionID, params
	if method == "bot.list" && f.listErr != nil {
		return f.listErr
	}
	var payload any
	switch method {
	case "bot.list":
		payload = map[string]any{"bots": []map[string]any{
			{"id": 1, "name": "小张", "workspace": "E:/a", "state": "运行中", "self": true},
			{"id": 2, "name": "小李", "workspace": "E:/b", "state": "已停止", "waitingFor": []string{"小张"}},
		}}
	case "bot.send":
		payload = map[string]any{
			"to":        map[string]any{"id": 2, "name": "小张", "state": "运行中"},
			"sessionId": 9, "queued": false, "waiting": params["await"] == true,
		}
	case "bot.read":
		payload = map[string]any{
			"to": map[string]any{"id": 2, "name": "小张", "state": "运行中"}, "sessionId": 9,
			"messages": []map[string]any{
				{"role": "user", "text": "【来自 小李】你好"},
				{"role": "assistant", "text": "收到", "streaming": true},
			},
		}
	case "bot.search":
		payload = map[string]any{
			"query": params["query"], "total": 2, "scanned": 40, "truncated": false,
			"hits": []map[string]any{
				{
					"botId": 2, "botName": "小李", "sessionId": 9, "sessionTitle": "骨架讨论",
					"messageId": 31, "role": "assistant", "snippet": "…骨架用 internal/ 分层的理由…",
				},
				{
					"botId": 1, "botName": "小张", "sessionId": 4, "messageId": 12,
					"role": "user", "snippet": "…把骨架方案写到 docs/tech…", "taskId": 7,
				},
			},
		}
	case "bot.add":
		payload = map[string]any{"bot": map[string]any{
			"id": 3, "name": "小林", "workspace": "E:/c", "permission": "workspace-write", "state": "启动中",
		}}
	case "bot.update":
		payload = map[string]any{"bot": map[string]any{
			"id": 2, "name": "新名字", "workspace": "E:/b", "permission": "workspace-write", "state": "运行中",
		}}
	case "bot.templates":
		payload = map[string]any{"templates": f.templates}
	case "bot.wake":
		payload = map[string]any{
			"to":        map[string]any{"id": 2, "name": "小张", "state": "运行中"},
			"sessionId": 9, "queued": false,
		}
	default:
		payload = map[string]any{}
	}
	raw, _ := json.Marshal(payload)
	return json.Unmarshal(raw, out)
}

func mountBotHelper(t *testing.T, fake *fakeBotHost) *seamtools.Registry {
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
	mount(rpc.Plugin())
	reg, err := contract.Service[*rpc.Registry](app.Root(), rpc.ServiceName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.Load("../../plugins/tool/bot-helper")
	if err != nil {
		t.Fatalf("读取 bot-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 bot-helper 失败: %v", err)
	}
	mount(p)
	tools, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func callBot(t *testing.T, reg *seamtools.Registry, name, session string, args map[string]any) seamtools.Result {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: name, SessionID: session, Args: raw})
	if err != nil {
		t.Fatalf("%s 调用失败: %v", name, err)
	}
	return res
}

func botText(res seamtools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

func TestTSBotHelperListSendRead(t *testing.T) {
	fake := &fakeBotHost{caps: rpc.Capabilities{Extensions: []string{"bot"}}}
	reg := mountBotHelper(t, fake)

	res := callBot(t, reg, "bot_list", "s1", map[string]any{})
	if res.Status != seamtools.StatusOK || !strings.Contains(botText(res), "小张") ||
		!strings.Contains(botText(res), "当前") || !strings.Contains(botText(res), "等待唤醒") {
		t.Fatalf("列表结果不符: %+v", res)
	}
	if fake.method != "bot.list" || fake.session != "s1" {
		t.Fatalf("扩展调用参数不符: method=%s session=%s", fake.method, fake.session)
	}

	send := callBot(t, reg, "bot_send", "s1", map[string]any{
		"to": "小李", "text": "你好", "newSession": true, "await": true, "note": "等结果",
	})
	if send.Status != seamtools.StatusOK || !strings.Contains(botText(send), "等待唤醒") {
		t.Fatalf("发送结果不符: %+v", send)
	}
	if fake.params["to"] != "小李" || fake.params["text"] != "你好" ||
		fake.params["newSession"] != true || fake.params["await"] != true || fake.params["note"] != "等结果" {
		t.Fatalf("发送参数不符: %+v", fake.params)
	}

	read := callBot(t, reg, "bot_read", "s1", map[string]any{"to": "小李", "limit": 2})
	if read.Status != seamtools.StatusOK || !strings.Contains(botText(read), "收到") ||
		!strings.Contains(botText(read), "生成中") {
		t.Fatalf("读取结果不符: %+v", read)
	}
}

// context_find 是跨会话检索:验证参数透传与结果文案(机器人、会话、角色、命中片段)。
func TestTSBotHelperContextFind(t *testing.T) {
	fake := &fakeBotHost{caps: rpc.Capabilities{Extensions: []string{"bot"}}}
	reg := mountBotHelper(t, fake)

	res := callBot(t, reg, "context_find", "s1", map[string]any{
		"query": "骨架", "to": "小李", "role": "assistant", "limit": 5,
	})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("context_find 应成功: %+v", res)
	}
	text := botText(res)
	for _, want := range []string{"骨架", "命中 2 条", "小李", "助手", "会话 #9", "任务 #7"} {
		if !strings.Contains(text, want) {
			t.Fatalf("结果缺少 %q:\n%s", want, text)
		}
	}
	if fake.method != "bot.search" || fake.session != "s1" {
		t.Fatalf("应调用 bot/search 且绑定会话: method=%s session=%s", fake.method, fake.session)
	}
	if fake.params["query"] != "骨架" || fake.params["to"] != "小李" ||
		fake.params["role"] != "assistant" || fake.params["limit"] != float64(5) {
		t.Fatalf("检索参数不符: %+v", fake.params)
	}

	// 只给 role 是合法的:列出该角色下的内容,不需要关键词。
	fake.method = ""
	byRole := callBot(t, reg, "context_find", "s1", map[string]any{"role": "user", "limit": 3})
	if byRole.Status != seamtools.StatusOK || !strings.Contains(botText(byRole), "按角色列出") {
		t.Fatalf("只给 role 应成功: %+v", byRole)
	}
	if fake.method != "bot.search" || fake.params["role"] != "user" || fake.params["query"] != "" {
		t.Fatalf("role-only 参数不符: method=%s params=%+v", fake.method, fake.params)
	}
	// 新角色类型也要透传:tool 只检索工具调用/结果。
	fake.method = ""
	tools := callBot(t, reg, "context_find", "s1", map[string]any{"query": "docs/tech", "role": "tool"})
	if tools.Status != seamtools.StatusOK || fake.params["role"] != "tool" {
		t.Fatalf("role=tool 应透传: %+v params=%+v", tools, fake.params)
	}

	// query 与 role 都没有:本地拒绝,不发请求。
	fake.method = ""
	empty := callBot(t, reg, "context_find", "s1", map[string]any{"query": "   "})
	if empty.Status != seamtools.StatusError || fake.method != "" {
		t.Fatalf("空 query+role 应本地拒绝: %+v method=%s", empty, fake.method)
	}
}

func TestTSBotHelperAddUpdateWake(t *testing.T) {
	fake := &fakeBotHost{caps: rpc.Capabilities{Extensions: []string{"bot"}}}
	reg := mountBotHelper(t, fake)

	add := callBot(t, reg, "bot_add", "s1", map[string]any{
		"name": "小林", "workspace": "E:/c", "permission": "workspace-write",
		"thinking": "high", "instruction": "先读代码", "description": "代码助手",
	})
	if add.Status != seamtools.StatusOK || !strings.Contains(botText(add), "小林") ||
		!strings.Contains(botText(add), "工作区修改") || !strings.Contains(botText(add), "启动中") {
		t.Fatalf("添加结果不符: %+v", add)
	}
	if fake.params["workspace"] != "E:/c" || fake.params["permission"] != "workspace-write" ||
		fake.params["thinking"] != "high" {
		t.Fatalf("添加参数没有透传: %+v", fake.params)
	}

	update := callBot(t, reg, "bot_update", "s1", map[string]any{
		"to": "小林", "name": "新名字", "permission": "workspace-write", "thinking": "low",
	})
	if update.Status != seamtools.StatusOK || !strings.Contains(botText(update), "新名字") ||
		!strings.Contains(botText(update), "名称") {
		t.Fatalf("修改结果不符: %+v", update)
	}
	if fake.params["to"] != "小林" || fake.params["name"] != "新名字" ||
		fake.params["thinking"] != "low" {
		t.Fatalf("修改参数没有透传: %+v", fake.params)
	}
	for _, key := range []string{"description", "instruction", "workspace", "model"} {
		if _, has := fake.params[key]; has {
			t.Fatalf("未传字段 %q 不应出现在请求里: %+v", key, fake.params)
		}
	}

	wake := callBot(t, reg, "bot_wake", "s1", map[string]any{"to": "小李", "text": "继续"})
	if wake.Status != seamtools.StatusOK || !strings.Contains(botText(wake), "已唤醒") {
		t.Fatalf("唤醒结果不符: %+v", wake)
	}
	if fake.params["to"] != "小李" || fake.params["text"] != "继续" {
		t.Fatalf("唤醒参数没有透传: %+v", fake.params)
	}
}

func TestTSBotHelperDeniedAndErrors(t *testing.T) {
	// 没声明扩展:直接拒绝,不能发请求。
	fake := &fakeBotHost{}
	reg := mountBotHelper(t, fake)
	res := callBot(t, reg, "bot_list", "s1", map[string]any{})
	if res.Status != seamtools.StatusDenied || fake.invoked {
		t.Fatalf("未声明扩展应拒绝且不发请求: %+v invoked=%v", res, fake.invoked)
	}

	// 声明了扩展但缺 session:host 拒绝,映射成 denied。
	fake = &fakeBotHost{caps: rpc.Capabilities{Extensions: []string{"bot"}}}
	reg = mountBotHelper(t, fake)
	res = callBot(t, reg, "bot_send", "", map[string]any{"to": "2", "text": "hi"})
	if res.Status != seamtools.StatusDenied || !strings.Contains(botText(res), "缺少会话") {
		t.Fatalf("缺会话应 denied: %+v", res)
	}

	// 参数错误是 error,不是 denied。
	if res := callBot(t, reg, "bot_send", "s1", map[string]any{"to": "2", "text": " "}); res.Status != seamtools.StatusError {
		t.Fatalf("空消息应 error: %+v", res)
	}
	if res := callBot(t, reg, "bot_update", "s1", map[string]any{"to": "2"}); res.Status != seamtools.StatusError {
		t.Fatalf("没有字段要改应 error: %+v", res)
	}

	// 宿主未实现:映射成 denied。
	fake = &fakeBotHost{caps: rpc.Capabilities{Extensions: []string{"bot"}}, listErr: rpc.Unimplemented("宿主不支持")}
	reg = mountBotHelper(t, fake)
	res = callBot(t, reg, "bot_list", "s1", map[string]any{})
	if res.Status != seamtools.StatusDenied {
		t.Fatalf("未实现应 denied: %+v", res)
	}
}
