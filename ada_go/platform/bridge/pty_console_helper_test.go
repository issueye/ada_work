package bridge_test

// pty-console 现在是全栈插件：plugin.ts 暴露 pty_* 工具，经 ada:host.invoke
// 调桌面 terminal 扩展。这里是纯工具契约测试，不启动真实 PTY（真终端在
// ada_chat/internal/plugins/terminal_test.go 覆盖）。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	rpc "github.com/issueye/ada_go_v2/plugins/seam/host"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type fakeTerminalHost struct {
	caps       rpc.Capabilities
	invoked    bool
	method     string
	session    string
	params     map[string]any
	emptyOther bool
}

func (f *fakeTerminalHost) Capabilities() rpc.Capabilities { return f.caps }
func (f *fakeTerminalHost) ReadTextFile(context.Context, string, string, int, int) (string, error) {
	return "", nil
}
func (f *fakeTerminalHost) WriteTextFile(context.Context, string, string, string) error {
	return nil
}

func (f *fakeTerminalHost) Invoke(_ context.Context, sessionID, method string, params map[string]any, out any) error {
	f.invoked = true
	f.method, f.session, f.params = method, sessionID, params
	if f.emptyOther && method != "host.pty.resize" {
		return nil
	}
	var payload any = map[string]any{}
	switch method {
	case "host.pty.open":
		payload = map[string]any{"id": 3, "running": true, "cwd": "E:/work", "shell": "powershell.exe"}
	case "host.pty.list":
		payload = map[string]any{"sessions": []map[string]any{
			{"id": 3, "running": true, "cwd": "E:/work"},
			{"id": 4, "running": false, "exitCode": 2, "cwd": "E:/other"},
		}}
	case "host.pty.read":
		payload = map[string]any{
			"id": 3, "running": true, "cwd": "E:/work",
			"output": "hello \u001b[31m红\u001b[0m\r\n",
		}
	case "host.pty.write":
		payload = map[string]any{}
	case "host.pty.resize":
		payload = map[string]any{"ok": true}
	case "host.pty.close":
		payload = map[string]any{"ok": true}
	}
	raw, _ := json.Marshal(payload)
	return json.Unmarshal(raw, out)
}

func mountPTYConsoleHelper(t *testing.T, fake *fakeTerminalHost) *seamtools.Registry {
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
	manifest, err := plugin.Load("../../plugins/ui/pty-console")
	if err != nil {
		t.Fatalf("读取 pty-console 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 pty-console 失败: %v", err)
	}
	mount(p)
	tools, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func callPTYTool(t *testing.T, reg *seamtools.Registry, name string, args map[string]any) seamtools.Result {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: name, SessionID: "s1", Args: raw})
	if err != nil {
		t.Fatalf("%s 调用失败: %v", name, err)
	}
	return res
}

func ptyText(res seamtools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

// TestTSPTYConsoleTools 守住 pty_* 工具存在、参数默认回车/控制键不回车、
// 读取会清掉 ANSI 控制序列、resize/close 都按 id 走 terminal 扩展且自动绑定会话。
func TestTSPTYConsoleTools(t *testing.T) {
	fake := &fakeTerminalHost{caps: rpc.Capabilities{Extensions: []string{"host.pty"}}}
	reg := mountPTYConsoleHelper(t, fake)
	have := map[string]bool{}
	if list, err := reg.List(context.Background()); err == nil {
		for _, item := range list {
			have[item.Name] = true
		}
	}
	for _, name := range []string{"pty_open", "pty_list", "pty_write", "pty_read", "pty_resize", "pty_close"} {
		if !have[name] {
			t.Fatalf("pty-console 没有注册工具 %s", name)
		}
	}

	open := callPTYTool(t, reg, "pty_open", map[string]any{"cwd": "E:/work"})
	if open.Status != seamtools.StatusOK || !strings.Contains(ptyText(open), "运行中") ||
		!strings.Contains(ptyText(open), "E:/work") {
		t.Fatalf("pty_open 结果不符: %+v", open)
	}
	if fake.method != "host.pty.open" || fake.session != "s1" {
		t.Fatalf("pty_open 应调用 host.pty.open 并绑定会话: %s %s", fake.method, fake.session)
	}

	list := callPTYTool(t, reg, "pty_list", map[string]any{})
	if list.Status != seamtools.StatusOK || !strings.Contains(ptyText(list), "#3") ||
		!strings.Contains(ptyText(list), "#4") || !strings.Contains(ptyText(list), "已退出") {
		t.Fatalf("pty_list 应列出所有会话: %+v", list)
	}
	if fake.method != "host.pty.list" || fake.session != "s1" {
		t.Fatalf("pty_list 应调用 host.pty.list: method=%s session=%s", fake.method, fake.session)
	}

	write := callPTYTool(t, reg, "pty_write", map[string]any{"id": 3, "text": "echo hi"})
	if write.Status != seamtools.StatusOK || fake.method != "host.pty.write" ||
		fake.params["id"] != float64(3) || fake.params["text"] != "echo hi\r" {
		t.Fatalf("pty_write 默认应追加回车并带会话 id: %+v params=%+v", write, fake.params)
	}
	ctrl := callPTYTool(t, reg, "pty_write", map[string]any{"id": 4, "text": "\u0003", "enter": false})
	if ctrl.Status != seamtools.StatusOK || fake.params["text"] != "\u0003" || fake.params["id"] != float64(4) {
		t.Fatalf("pty_write enter=false 应原样发送控制键: %+v params=%+v", ctrl, fake.params)
	}

	read := callPTYTool(t, reg, "pty_read", map[string]any{"id": 3, "waitMs": 1234})
	if read.Status != seamtools.StatusOK || !strings.Contains(ptyText(read), "hello 红") ||
		strings.Contains(ptyText(read), "\u001b[31m") {
		t.Fatalf("pty_read 应返回清理后的输出: %+v", read)
	}
	if fake.method != "host.pty.read" || fake.params["waitMs"] != float64(1234) || fake.params["id"] != float64(3) {
		t.Fatalf("pty_read 应透传 waitMs: method=%s params=%+v", fake.method, fake.params)
	}

	resize := callPTYTool(t, reg, "pty_resize", map[string]any{"id": 3, "cols": 120, "rows": 40})
	if resize.Status != seamtools.StatusOK || fake.method != "host.pty.resize" ||
		fake.params["cols"] != float64(120) || fake.params["rows"] != float64(40) ||
		fake.params["id"] != float64(3) {
		t.Fatalf("pty_resize 参数透传不符: %+v params=%+v", resize, fake.params)
	}
	closed := callPTYTool(t, reg, "pty_close", map[string]any{"id": 4})
	if closed.Status != seamtools.StatusOK || fake.method != "host.pty.close" || fake.params["id"] != float64(4) {
		t.Fatalf("pty_close 应调用 host.pty.close: %+v method=%s", closed, fake.method)
	}
	// 缺 id 是参数错误，不能落到「操作默认会话」。
	if bad := callPTYTool(t, reg, "pty_write", map[string]any{"text": "hi"}); bad.Status != seamtools.StatusError {
		t.Fatalf("多会话的 pty_write 缺 id 应报错: %+v", bad)
	}
}

func TestTSPTYConsoleToolsRequireExtension(t *testing.T) {
	fake := &fakeTerminalHost{}
	reg := mountPTYConsoleHelper(t, fake)
	res := callPTYTool(t, reg, "pty_open", map[string]any{"cwd": "E:/work"})
	if res.Status != seamtools.StatusDenied || fake.invoked {
		t.Fatalf("宿主没声明 host.pty 扩展时应拒绝且不发请求: %+v invoked=%v", res, fake.invoked)
	}
	if !strings.Contains(ptyText(res), "host.pty") {
		t.Fatalf("拒绝文案应说明缺 host.pty 扩展: %s", ptyText(res))
	}
}

// TestPTYConsoleDiskManifestPassesCapsGrant 守住从发布包磁盘装载的真实清单：
// 不再是只画界面的 kind=ui 后，TS 插件会被降成 third-party；不能再声明要求
// verified 的旧 ui 能力位，否则整个 agent 会在装配时退出、RPC 连接被关。
func TestPTYConsoleDiskManifestPassesCapsGrant(t *testing.T) {
	ms, err := plugin.LoadDir("../../plugins/ui/pty-console")
	if err != nil {
		t.Fatalf("读取磁盘 pty-console 清单失败: %v", err)
	}
	if len(ms) != 1 || ms[0].Trust != string(caps.TrustThirdParty) {
		t.Fatalf("磁盘 TS 清单应降为 third-party: %+v", ms)
	}
	if len(ms[0].Caps) != 0 {
		t.Fatalf("third-party pty-console 不应再声明旧 ui 能力: %v", ms[0].Caps)
	}
	if err := assemble.GrantManifests(caps.NewBroker(nil), ms); err != nil {
		t.Fatalf("真实磁盘 pty-console 清单应能授予能力: %v", err)
	}
}
