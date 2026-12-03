package bothelper_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel"
	acpseam "github.com/issueye/ada_go_v2/plugins/seam/acp"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
	bothelper "github.com/issueye/ada_go_v2/plugins/tool/bot-helper"
)

type fakeClient struct {
	mu      sync.Mutex
	caps    acpseam.Capabilities
	calls   []string
	params  map[string]any
	listErr error
	botList []map[string]any
}

func (f *fakeClient) Capabilities() acpseam.Capabilities { return f.caps }

func (f *fakeClient) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}

func (f *fakeClient) WriteTextFile(context.Context, string, string, string) error { return nil }

func (f *fakeClient) Invoke(_ context.Context, sessionID, method string, params map[string]any, out any) error {
	f.mu.Lock()
	f.calls = append(f.calls, method)
	f.params = params
	f.mu.Unlock()
	if method == "bot/list" {
		if f.listErr != nil {
			return f.listErr
		}
		raw, _ := json.Marshal(map[string]any{"bots": f.botList})
		return json.Unmarshal(raw, out)
	}
	if method == "bot/add" {
		raw, _ := json.Marshal(map[string]any{"bot": map[string]any{
			"id": 3, "name": "小林", "workspace": "E:/c", "permission": "workspace-write",
			"state": "启动中",
		}})
		return json.Unmarshal(raw, out)
	}
	if method == "bot/update" {
		raw, _ := json.Marshal(map[string]any{"bot": map[string]any{
			"id": 2, "name": "新名字", "workspace": "E:/b", "permission": "workspace-write",
			"state": "运行中",
		}})
		return json.Unmarshal(raw, out)
	}
	if method == "bot/read" {
		raw, _ := json.Marshal(map[string]any{
			"to":        map[string]any{"id": 2, "name": "小张", "state": "运行中"},
			"sessionId": 9,
			"messages": []map[string]any{
				{"role": "user", "text": "【来自 小李】你好"},
				{"role": "assistant", "text": "收到", "streaming": true},
			},
		})
		return json.Unmarshal(raw, out)
	}
	if method == "bot/wake" {
		raw, _ := json.Marshal(map[string]any{
			"to":        map[string]any{"id": 2, "name": "小张", "state": "运行中"},
			"sessionId": 9,
			"queued":    false,
		})
		return json.Unmarshal(raw, out)
	}
	raw, _ := json.Marshal(map[string]any{
		"to":        map[string]any{"id": 2, "name": "小张", "state": "运行中"},
		"sessionId": 9,
		"queued":    false,
		"waiting":   f.sentParams()["await"] == true,
	})
	return json.Unmarshal(raw, out)
}

func (f *fakeClient) CreateTerminal(context.Context, string, acpseam.TerminalRequest) (string, error) {
	return "", nil
}

func (f *fakeClient) TerminalOutput(context.Context, string, string) (acpseam.TerminalOutput, error) {
	return acpseam.TerminalOutput{}, nil
}

func (f *fakeClient) WaitForExit(context.Context, string, string) (acpseam.ExitStatus, error) {
	return acpseam.ExitStatus{}, nil
}

func (f *fakeClient) KillTerminal(context.Context, string, string) error    { return nil }
func (f *fakeClient) ReleaseTerminal(context.Context, string, string) error { return nil }

func (f *fakeClient) called(method string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == method {
			return true
		}
	}
	return false
}

func (f *fakeClient) sentParams() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.params
}

// mount 挂载 seam-tools、seam-acp、bot-helper;client 可为 nil(没有连接)。
func mount(t *testing.T, client acpseam.Client) *seamtools.Registry {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	attach := func(p kernel.Plugin) {
		t.Helper()
		f, err := app.Plugin(p, kernel.NewConfig(nil))
		if err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
		if err := f.Ready(context.Background()); err != nil {
			t.Fatalf("%s 未就绪: %v", p.Name(), err)
		}
	}
	attach(seamtools.Plugin())
	attach(acpseam.Plugin())
	if client != nil {
		raw, err := app.Root().Service("acp")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.(*acpseam.Registry).Set(client); err != nil {
			t.Fatal(err)
		}
	}
	attach(bothelper.Plugin())
	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	return raw.(*seamtools.Registry)
}

func invoke(t *testing.T, reg *seamtools.Registry, name, session string, args map[string]any) seamtools.Result {
	t.Helper()
	data, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: name, SessionID: session, Args: data})
	if err != nil {
		t.Fatalf("%s 调用失败: %v", name, err)
	}
	return res
}

func text(res seamtools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

func TestBotHelperListAndSend(t *testing.T) {
	fake := &fakeClient{
		caps: acpseam.Capabilities{Extensions: []string{"bot"}},
		botList: []map[string]any{
			{"id": 1, "name": "小张", "workspace": "E:/a", "state": "运行中", "self": true},
			{"id": 2, "name": "小李", "workspace": "E:/b", "state": "已停止", "waitingFor": []string{"小张"}},
		},
	}
	reg := mount(t, fake)
	res := invoke(t, reg, "bot_list", "s1", map[string]any{})
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "小张") || !strings.Contains(text(res), "当前") {
		t.Fatalf("列表结果不符: %+v", res)
	}
	if !strings.Contains(text(res), "等待唤醒") {
		t.Fatalf("列表应显示等待唤醒: %s", text(res))
	}
	send := invoke(t, reg, "bot_send", "s1", map[string]any{"to": "小李", "text": "你好", "newSession": true})
	if send.Status != seamtools.StatusOK || !strings.Contains(text(send), "小张") {
		t.Fatalf("发送结果不符: %+v", send)
	}
	if fake.sentParams()["to"] != "小李" || fake.sentParams()["text"] != "你好" ||
		fake.sentParams()["newSession"] != true {
		t.Fatalf("发送参数不符: %+v", fake.sentParams())
	}
	read := invoke(t, reg, "bot_read", "s1", map[string]any{"to": "小李", "limit": 2})
	if read.Status != seamtools.StatusOK || !strings.Contains(text(read), "收到") ||
		!strings.Contains(text(read), "生成中") {
		t.Fatalf("读取结果不符: %+v", read)
	}
}

func TestBotHelperAdd(t *testing.T) {
	fake := &fakeClient{caps: acpseam.Capabilities{Extensions: []string{"bot"}}}
	reg := mount(t, fake)
	res := invoke(t, reg, "bot_add", "s1", map[string]any{
		"name": "小林", "workspace": "E:/c", "permission": "workspace-write",
		"thinking": "high", "instruction": "先读代码", "description": "代码助手",
	})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("添加结果不符: %+v", res)
	}
	out := text(res)
	if !strings.Contains(out, "小林") || !strings.Contains(out, "工作区修改") ||
		!strings.Contains(out, "启动中") {
		t.Fatalf("结果文本应带上名字/权限/状态: %s", out)
	}
	params := fake.sentParams()
	if params["workspace"] != "E:/c" || params["permission"] != "workspace-write" ||
		params["thinking"] != "high" || params["instruction"] != "先读代码" {
		t.Fatalf("添加参数没有原样传给宿主: %+v", params)
	}
	if !fake.called("bot/add") {
		t.Fatal("应调用 bot/add")
	}

	if res := invoke(t, reg, "bot_add", "s1", map[string]any{"name": " "}); res.Status != seamtools.StatusError {
		t.Fatalf("空名字应失败: %+v", res)
	}
	// 宿主没声明 bot 扩展时,新建机器人同样拒绝,不外溢成别的操作。
	none := &fakeClient{}
	reg = mount(t, none)
	if res := invoke(t, reg, "bot_add", "s1", map[string]any{"name": "小林"}); res.Status != seamtools.StatusDenied {
		t.Fatalf("未声明扩展应拒绝: %+v", res)
	}
	if none.called("bot/add") {
		t.Fatal("未声明扩展时不应发请求")
	}
}

func TestBotHelperUpdate(t *testing.T) {
	fake := &fakeClient{caps: acpseam.Capabilities{Extensions: []string{"bot"}}}
	reg := mount(t, fake)
	res := invoke(t, reg, "bot_update", "s1", map[string]any{
		"to": "小林", "name": "新名字", "permission": "workspace-write", "thinking": "low",
	})
	if res.Status != seamtools.StatusOK {
		t.Fatalf("修改结果不符: %+v", res)
	}
	out := text(res)
	if !strings.Contains(out, "新名字") || !strings.Contains(out, "名称") {
		t.Fatalf("结果文本应带上名字与改动的字段: %s", out)
	}
	params := fake.sentParams()
	if params["to"] != "小林" || params["name"] != "新名字" || params["permission"] != "workspace-write" ||
		params["thinking"] != "low" {
		t.Fatalf("修改参数没有原样传给宿主: %+v", params)
	}
	// 没传的字段不应带过去:宿主用 nil 表示「保持原值」,多传一个空串会把它清空。
	for _, key := range []string{"description", "instruction", "workspace", "model"} {
		if _, has := params[key]; has {
			t.Fatalf("未传的字段 %q 不应出现在请求里: %+v", key, params)
		}
	}

	if res := invoke(t, reg, "bot_update", "s1", map[string]any{"to": " "}); res.Status != seamtools.StatusError {
		t.Fatalf("空目标应失败: %+v", res)
	}
	if res := invoke(t, reg, "bot_update", "s1", map[string]any{"to": "小林"}); res.Status != seamtools.StatusError {
		t.Fatalf("没有字段要改应失败: %+v", res)
	}
	if !fake.called("bot/update") {
		t.Fatal("应调用 bot/update")
	}
}

func TestBotHelperAwaitAndWake(t *testing.T) {
	fake := &fakeClient{caps: acpseam.Capabilities{Extensions: []string{"bot"}}}
	reg := mount(t, fake)
	res := invoke(t, reg, "bot_send", "s1", map[string]any{
		"to": "小李", "text": "跑一下测试", "await": true, "note": "等结果",
	})
	if res.Status != seamtools.StatusOK || !strings.Contains(text(res), "等待唤醒") {
		t.Fatalf("await 发送结果不符: %+v", res)
	}
	params := fake.sentParams()
	if params["await"] != true || params["note"] != "等结果" {
		t.Fatalf("await 参数没有传给宿主: %+v", params)
	}

	wake := invoke(t, reg, "bot_wake", "s1", map[string]any{"to": "小李", "text": "继续"})
	if wake.Status != seamtools.StatusOK || !strings.Contains(text(wake), "已唤醒") {
		t.Fatalf("主动唤醒结果不符: %+v", wake)
	}
	if fake.sentParams()["text"] != "继续" || fake.sentParams()["to"] != "小李" {
		t.Fatalf("唤醒参数没有传给宿主: %+v", fake.sentParams())
	}
	if !fake.called("bot/wake") {
		t.Fatal("应调用 bot/wake")
	}

	if res := invoke(t, reg, "bot_wake", "s1", map[string]any{"to": " "}); res.Status != seamtools.StatusError {
		t.Fatalf("空目标应失败: %+v", res)
	}
}

func TestBotHelperDeniedWithoutExtensionOrSession(t *testing.T) {
	fake := &fakeClient{}
	reg := mount(t, fake)
	if res := invoke(t, reg, "bot_list", "s1", map[string]any{}); res.Status != seamtools.StatusDenied {
		t.Fatalf("未声明扩展应拒绝: %+v", res)
	}
	if fake.called("bot/list") {
		t.Fatal("未声明扩展时不应发请求")
	}

	fake.caps = acpseam.Capabilities{Extensions: []string{"bot"}}
	if res := invoke(t, reg, "bot_list", "", map[string]any{}); res.Status != seamtools.StatusDenied {
		t.Fatalf("缺少 sessionId 应拒绝: %+v", res)
	}
	reg = mount(t, nil)
	if res := invoke(t, reg, "bot_send", "s1", map[string]any{"to": "2", "text": "hi"}); res.Status != seamtools.StatusDenied {
		t.Fatalf("没有连接应拒绝: %+v", res)
	}
}

func TestBotHelperErrorsAndEmptyText(t *testing.T) {
	fake := &fakeClient{
		caps:    acpseam.Capabilities{Extensions: []string{"bot"}},
		listErr: acpseam.Unimplemented("宿主不支持"),
	}
	reg := mount(t, fake)
	if res := invoke(t, reg, "bot_list", "s1", map[string]any{}); res.Status != seamtools.StatusDenied {
		t.Fatalf("未实现应映射成 denied: %+v", res)
	}
	if res := invoke(t, reg, "bot_send", "s1", map[string]any{"to": "2", "text": " "}); res.Status != seamtools.StatusError {
		t.Fatalf("空消息应失败: %+v", res)
	}
	if !seamerr.Is(fake.listErr, seamerr.ErrUnimplemented) {
		t.Fatal("夹具错误码应保持")
	}
}
