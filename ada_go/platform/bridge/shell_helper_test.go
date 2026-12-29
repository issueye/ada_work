package bridge_test

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// TestJSShellHelperTitleAndDefaultShell 守住 run_shell 的 title 参数与 Windows
// 默认 PowerShell:模型能声明卡片标题,真正的执行仍走原始 command。
func TestJSShellHelperTitleAndDefaultShell(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountReadyOK(t, app, tools.Plugin(), nil)
	mountReadyOK(t, app, seamshell.Plugin(), nil)
	fake := &fakeShell{success: true}
	mountReadyOK(t, app, contract.Func("fake-shell", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		chain, err := contract.Service[*seamshell.Chain](ctx, "shell")
		if err != nil {
			return nil, err
		}
		return chain.Install(fake)
	}).WithInject("shell"), nil)

	manifest, err := plugin.Load("../../plugins/tool/shell-helper")
	if err != nil {
		t.Fatalf("读取 shell-helper 清单失败: %v", err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatalf("构造 shell-helper 失败: %v", err)
	}
	mountReadyOK(t, app, p, nil)

	reg := kernaltest.Service[*tools.Registry](t, app, "tools")
	list, err := reg.List(context.Background())
	kernaltest.NoErr(t, err)
	var def *tools.ToolDef
	for _, it := range list {
		if it.Name == "run_shell" {
			d := it.ToolDef
			def = &d
			break
		}
	}
	if def == nil || def.Input == nil {
		t.Fatal("shell-helper 应注册带 schema 的 run_shell")
	}
	props, ok := def.Input.Raw()["properties"].(map[string]any)
	if !ok {
		t.Fatalf("run_shell 输入 schema 缺少 properties: %#v", def.Input.Raw())
	}
	if title, ok := props["title"].(map[string]any); !ok || title["type"] != "string" {
		t.Fatalf("run_shell 输入应声明 title:string: %#v", props["title"])
	}
	requiredTitle, commandRequired, timeoutRequired := false, false, false
	if req, ok := def.Input.Raw()["required"].([]any); ok {
		for _, v := range req {
			if v == "title" {
				requiredTitle = true
			}
			if v == "command" {
				commandRequired = true
			}
			if v == "timeoutSeconds" {
				timeoutRequired = true
			}
		}
	}
	if !requiredTitle || !commandRequired || !timeoutRequired {
		t.Fatalf("run_shell 的 required 必须同时包含 command、title 与 timeoutSeconds: %#v", def.Input.Raw()["required"])
	}

	res, err := reg.Invoke(context.Background(), tools.CallInfo{
		Name: "run_shell", Args: json.RawMessage(`{"command":"echo hi","title":"跑冒烟","timeoutSeconds":30}`),
	})
	if err != nil || res.Status != tools.StatusOK {
		t.Fatalf("带 title 的 run_shell 应正常执行: %+v %v", res, err)
	}
	wantProgram := "/bin/sh"
	wantArgs := []string{"-c"}
	if runtime.GOOS == "windows" {
		wantProgram = "powershell.exe"
		wantArgs = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command"}
	}
	if fake.cmd.Program != wantProgram || !slices.Equal(fake.cmd.Args[:len(fake.cmd.Args)-1], wantArgs) {
		t.Fatalf("默认 shell 应为 %s %v,实际 %s %v", wantProgram, wantArgs, fake.cmd.Program, fake.cmd.Args)
	}
	if got := fake.cmd.Args[len(fake.cmd.Args)-1]; got != "echo hi" {
		t.Fatalf("title 不应改变真正执行的 command, got %q", got)
	}
	// 非零退出必须是失败状态:正文保留 stdout/stderr/[exit N],界面不再显示绿勾。
	fake.success = false
	bad, err := reg.Invoke(context.Background(), tools.CallInfo{
		Name: "run_shell", Args: json.RawMessage(`{"command":"exit 3","title":"模拟失败","timeoutSeconds":30}`),
	})
	if err != nil || bad.Status != tools.StatusError || len(bad.Content) != 1 || !strings.Contains(bad.Content[0].Text, "[exit 3]") {
		t.Fatalf("非零退出应返回 StatusError 且保留退出码: %+v err=%v", bad, err)
	}
	var details struct {
		ExitCode int `json:"exitCode"`
	}
	if json.Unmarshal(bad.Details, &details) != nil || details.ExitCode != 3 {
		t.Fatalf("失败结果仍应带结构化 exitCode=3: %s", bad.Details)
	}
	fake.success = true

	// title 必传:空字符串、空白或缺失都不能启动命令。
	before := fake.cmd
	for _, raw := range []string{
		`{"command":"echo hi"}`,
		`{"command":"echo hi","title":"   "}`,
	} {
		res, err := reg.Invoke(context.Background(), tools.CallInfo{Name: "run_shell", Args: json.RawMessage(raw)})
		if err != nil || res.Status != tools.StatusError {
			t.Fatalf("缺 title 的 run_shell 应返回 error: %+v err=%v", res, err)
		}
		if fake.cmd.Program != before.Program || fake.cmd.Args[len(fake.cmd.Args)-1] != before.Args[len(before.Args)-1] {
			t.Fatalf("缺 title 的 run_shell 不应执行命令: %+v", fake.cmd)
		}
	}

	// 超时强制:schema 必填,不给在校验层明示缺 timeoutSeconds
	// 不启动命令(handler 内宿主默认 60 是绕过校验时的兜底);
	// 给过大钳制到宿主上限(默认 120)并明示,details 带实际值。
	defRes, err := reg.Invoke(context.Background(), tools.CallInfo{
		Name: "run_shell", Args: json.RawMessage(`{"command":"echo hi","title":"缺超时"}`),
	})
	if err != nil || defRes.Status != tools.StatusError ||
		!strings.Contains(defRes.Content[0].Text, "timeoutSeconds") {
		t.Fatalf("不给 timeoutSeconds 应明示必填: %+v err=%v", defRes, err)
	}
	clampRes, err := reg.Invoke(context.Background(), tools.CallInfo{
		Name: "run_shell", Args: json.RawMessage(`{"command":"echo hi","title":"钳制超时","timeoutSeconds":99999}`),
	})
	if err != nil || clampRes.Status != tools.StatusOK ||
		!strings.Contains(clampRes.Content[0].Text, "已钳制为 120s") {
		t.Fatalf("过大 timeoutSeconds 应钳制并明示: %+v err=%v", clampRes, err)
	}
	var clampDetails struct {
		TimeoutSeconds int  `json:"timeoutSeconds"`
		TimeoutClamped bool `json:"timeoutClamped"`
	}
	if json.Unmarshal(clampRes.Details, &clampDetails) != nil ||
		clampDetails.TimeoutSeconds != 120 || !clampDetails.TimeoutClamped {
		t.Fatalf("details 应带实际超时值与钳制标记: %s", clampRes.Details)
	}

	// 挂死超时:结构化 timeout 结果(已运行/上限/命令/尾段/
	// 换路提示),不只剩 context canceled。
	fake.hang = true
	hangRes, err := reg.Invoke(context.Background(), tools.CallInfo{
		Name: "run_shell", Args: json.RawMessage(`{"command":"sleep 999","title":"挂死","timeoutSeconds":5}`),
	})
	fake.hang = false
	if err != nil || hangRes.Status != tools.StatusTimeout {
		t.Fatalf("挂死应返回 timeout 状态: %+v err=%v", hangRes, err)
	}
	hangText := hangRes.Content[0].Text
	for _, want := range []string{"命令超时被终止", "已运行", "超时上限: 5s", "sleep 999", "before-hang", "不要原样重试", "background_run"} {
		if !strings.Contains(hangText, want) {
			t.Fatalf("结构化超时结果应含 %q: %s", want, hangText)
		}
	}
	if strings.Contains(hangText, "context canceled") {
		t.Fatalf("超时结果不应带 context canceled: %s", hangText)
	}
}
