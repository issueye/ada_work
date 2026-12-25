package bridge_test

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// scaffoldTestDirs 是四层落点的临时目录(生产里由 host/cli 从
// ADA_RPC_PLUGIN_DIRS 注入 config.scaffoldDirs,测试按工作区推出)。
// private 落在 <ws>/plugins,与旧测试的目录预期一致。
func scaffoldTestDirs(workspace string) map[string]any {
	return map[string]any{
		"global":    filepath.Join(workspace, "global-plugins"),
		"shared":    filepath.Join(workspace, "shared-plugins"),
		"workspace": filepath.Join(workspace, ".ada", "plugins"),
		"private":   filepath.Join(workspace, "plugins"),
	}
}

// mountPluginHelper 挂载 seam-tools + fs-local(临时工作区)+ plugin-helper(TS)。
func mountPluginHelper(t *testing.T, workspace string) (*tools.Registry, string) {
	t.Helper()
	return mountPluginHelperDirs(t, workspace, scaffoldTestDirs(workspace)), workspace
}

// mountPluginHelperDirs 同 mountPluginHelper,但落点目录可指定
// (测「某层不可用」时传缺层的表)。
func mountPluginHelperDirs(t *testing.T, workspace string, dirs map[string]any) *tools.Registry {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-tools", nil)
	mountBuiltinReadyOK(t, app, "seam-fs", nil)
	roots := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if dir, ok := d.(string); ok {
			roots = append(roots, dir)
		}
	}
	mountBuiltinReadyOK(t, app, "fs-local", map[string]any{
		"workspace": workspace, "readRoots": roots, "writeRoots": roots,
	})

	manifest, err := plugin.Load("../../plugins/tool/plugin-helper")
	if err != nil {
		t.Fatalf("读取 plugin-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 plugin-helper 失败: %v", err)
	}
	mountReadyOK(t, app, p, map[string]any{"scaffoldDirs": dirs})
	return kernaltest.Service[*tools.Registry](t, app, "tools")
}

func pluginCall(t *testing.T, reg *tools.Registry, name string, args map[string]any) tools.Result {
	t.Helper()
	data, err := json.Marshal(args)
	kernaltest.NoErr(t, err)
	res, err := reg.Invoke(context.Background(), tools.CallInfo{Name: name, Args: data})
	if err != nil {
		t.Fatalf("%s 调用失败: %v", name, err)
	}
	return res
}

func resultText(res tools.Result) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

// TestPluginHelperScaffoldAndLoad 是「生成 → 体检 → 列表 → 真的装上」的闭环:
// 生成的 TS 插件必须能被 loader 装载并调用它自己的工具。
func TestPluginHelperScaffoldAndLoad(t *testing.T) {
	ws := t.TempDir()
	reg, _ := mountPluginHelper(t, ws)

	res := pluginCall(t, reg, "plugin_list", map[string]any{})
	if res.Status != tools.StatusOK {
		t.Fatalf("空目录应正常返回: %+v", res)
	}
	if !strings.Contains(resultText(res), "没有找到") {
		t.Fatalf("空目录应提示没有插件: %q", resultText(res))
	}

	res = pluginCall(t, reg, "plugin_scaffold", map[string]any{
		"id":      "demo-helper",
		"name":    "Demo Helper",
		"summary": "演示插件:回显一段文本",
		"tool":    "demo_echo",
	})
	if res.Status != tools.StatusOK {
		t.Fatalf("生成失败: %+v", res)
	}
	dir := filepath.Join(ws, "plugins", "demo-helper")
	for _, name := range []string{"plugin.json", "plugin.ts", "README.md"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("缺少生成文件 %s: %v", name, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	kernaltest.NoErr(t, err)
	var man struct {
		ID     string              `json:"id"`
		Kind   string              `json:"kind"`
		Entry  string              `json:"entry"`
		Inject map[string][]string `json:"inject"`
	}
	if err := json.Unmarshal(raw, &man); err != nil {
		t.Fatalf("生成的清单不是合法 JSON: %v", err)
	}
	if man.ID != "demo-helper" || man.Kind != "ts" || man.Entry != "plugin.ts" {
		t.Fatalf("清单字段不对: %+v", man)
	}
	if len(man.Inject["required"]) == 0 || man.Inject["required"][0] != "tools" {
		t.Fatalf("有示例工具时 inject 应包含 tools: %+v", man.Inject)
	}

	// 列表能找到它。
	res = pluginCall(t, reg, "plugin_list", map[string]any{"root": "/workspace/plugins"})
	if res.Status != tools.StatusOK || !strings.Contains(resultText(res), "demo-helper") {
		t.Fatalf("列表没有新插件: %+v %q", res, resultText(res))
	}

	// 体检通过。
	res = pluginCall(t, reg, "plugin_show", map[string]any{"dir": "/workspace/plugins/demo-helper"})
	if res.Status != tools.StatusOK {
		t.Fatalf("体检应通过: %+v", res)
	}
	if !strings.Contains(resultText(res), "ok: id 与目录同名") {
		t.Fatalf("体检报告缺少 ok 项: %q", resultText(res))
	}

	// 重复生成必须被拒(不覆盖)。
	res = pluginCall(t, reg, "plugin_scaffold", map[string]any{"id": "demo-helper"})
	if res.Status != tools.StatusError || !strings.Contains(resultText(res), "已存在") {
		t.Fatalf("重复生成应被拒: %+v", res)
	}

	// 形态只有四种:schema 应拒绝 shape=go(Go 插件需 builtins 注册与重编)。
	res = pluginCall(t, reg, "plugin_scaffold", map[string]any{"id": "demo-go", "shape": "go"})
	if res.Status != tools.StatusError || !strings.Contains(resultText(res), "ESCHEMA") {
		t.Fatalf("shape=go 应被 schema 拒绝: %+v %q", res, resultText(res))
	}
	if _, err := os.Stat(filepath.Join(ws, "plugins", "demo-go")); err == nil {
		t.Fatalf("shape=go 不应留下任何文件")
	}

	// 生成的插件真的能被装载,并调用它自己的工具。
	app2 := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app2, "seam-tools", nil)
	manifest, err := plugin.Load(dir)
	if err != nil {
		t.Fatalf("生成的插件清单不能被读取: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("生成的插件不能被构造: %v", err)
	}
	mountReadyOK(t, app2, p, nil)
	rawReg, err := app2.Root().Service("tools")
	kernaltest.NoErr(t, err)
	genReg := rawReg.(*tools.Registry)
	res2 := pluginCall(t, genReg, "demo_echo", map[string]any{"text": "hello"})
	if res2.Status != tools.StatusOK || !strings.Contains(resultText(res2), "demo-helper: hello") {
		t.Fatalf("生成的插件工具没有工作: %+v %q", res2, resultText(res2))
	}
}

// TestPluginHelperPreset 覆盖 preset 的加目录/启停:改完必须是合法 JSON 且状态正确。
func TestPluginHelperPreset(t *testing.T) {
	ws := t.TempDir()
	reg, _ := mountPluginHelper(t, ws)

	preset := filepath.Join(ws, "demo.preset.json")
	body := `{"name":"demo","plugins":["plugins"],"disable":["x-helper"]}`
	if err := os.WriteFile(preset, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	res := pluginCall(t, reg, "plugin_preset", map[string]any{
		"preset": "/workspace/demo.preset.json",
		"action": "add",
		"dir":    "plugins/demo-helper",
	})
	if res.Status != tools.StatusOK {
		t.Fatalf("加目录失败: %+v", res)
	}

	res = pluginCall(t, reg, "plugin_preset", map[string]any{
		"preset": "/workspace/demo.preset.json",
		"action": "disable",
		"id":     "demo-helper",
	})
	if res.Status != tools.StatusOK {
		t.Fatalf("禁用失败: %+v", res)
	}
	res = pluginCall(t, reg, "plugin_preset", map[string]any{
		"preset": "/workspace/demo.preset.json",
		"action": "enable",
		"id":     "x-helper",
	})
	if res.Status != tools.StatusOK {
		t.Fatalf("启用失败: %+v", res)
	}

	raw, err := os.ReadFile(preset)
	kernaltest.NoErr(t, err)
	var got struct {
		Plugins []string `json:"plugins"`
		Disable []string `json:"disable"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("改完的 preset 不是合法 JSON: %v\n%s", err, raw)
	}
	if !hasString(got.Plugins, "plugins/demo-helper") {
		t.Fatalf("plugins 里没有新目录: %+v", got.Plugins)
	}
	if !hasString(got.Disable, "demo-helper") {
		t.Fatalf("disable 里没有 demo-helper: %+v", got.Disable)
	}
	if hasString(got.Disable, "x-helper") {
		t.Fatalf("enable 应从 disable 里移除 x-helper: %+v", got.Disable)
	}
}

// TestPluginHelperPresetWhitelist 守住白名单写法:preset 用 enable（只装这些）时,
// 启用/停用必须改 enable，而不是往一个不存在的 disable 里塞记录。
//
// 真实 preset（examples/rpc、发布包里的 rpc-release）都是 enable 白名单；
// 以前对它们做 enable 只会返回「已经是目标状态」，什么都没改。
func TestPluginHelperPresetWhitelist(t *testing.T) {
	ws := t.TempDir()
	reg, _ := mountPluginHelper(t, ws)

	preset := filepath.Join(ws, "white.preset.json")
	body := `{"name":"white","plugins":["plugins"],"enable":["seam-tools","tool-helper"]}`
	if err := os.WriteFile(preset, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	res := pluginCall(t, reg, "plugin_preset", map[string]any{
		"preset": "/workspace/white.preset.json",
		"action": "enable",
		"id":     "bot-helper",
	})
	if res.Status != tools.StatusOK {
		t.Fatalf("白名单启用失败: %+v", res)
	}
	res = pluginCall(t, reg, "plugin_preset", map[string]any{
		"preset": "/workspace/white.preset.json",
		"action": "disable",
		"id":     "tool-helper",
	})
	if res.Status != tools.StatusOK {
		t.Fatalf("白名单停用失败: %+v", res)
	}

	raw, err := os.ReadFile(preset)
	kernaltest.NoErr(t, err)
	var got struct {
		Enable  []string `json:"enable"`
		Disable []string `json:"disable"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("改完的 preset 不是合法 JSON: %v\n%s", err, raw)
	}
	if !hasString(got.Enable, "bot-helper") {
		t.Fatalf("enable 里应加上 bot-helper: %+v", got.Enable)
	}
	if hasString(got.Enable, "tool-helper") {
		t.Fatalf("disable 应从 enable 里移除 tool-helper: %+v", got.Enable)
	}
	if len(got.Disable) != 0 {
		t.Fatalf("不该给白名单 preset 凭空加 disable 表: %+v", got.Disable)
	}
}

// TestPluginHelperPresetOutsideWorkspace 守住「工作区外给一句人话」。
//
// 以前 Windows 绝对路径不被当成绝对路径，会被拼成 /workspace/C:/...
// 最后报「CreateFile ... C:Users\... 文件名语法不正确」——报错里看不出
// 真正的原因（这个文件根本不该被 fs 改）。
func TestPluginHelperPresetOutsideWorkspace(t *testing.T) {
	ws := t.TempDir()
	reg, _ := mountPluginHelper(t, ws)

	outside := filepath.Join(t.TempDir(), "b.preset.json")
	if err := os.WriteFile(outside, []byte(`{"plugins":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 用反斜杠写法，模拟模型从宿主动作里抄过来的 Windows 路径。
	win := strings.ReplaceAll(outside, "/", `\`)
	res := pluginCall(t, reg, "plugin_preset", map[string]any{
		"preset": win,
		"action": "add",
		"dir":    "plugins/demo-helper",
	})
	if res.Status != tools.StatusError {
		t.Fatalf("工作区外应报错: %+v %q", res, resultText(res))
	}
	text := resultText(res)
	if !strings.Contains(text, "工作区") {
		t.Fatalf("错误信息应说明只能在工区内改: %q", text)
	}
	if strings.Contains(text, "C:Users") {
		t.Fatalf("不该出现被拼坏的路径: %q", text)
	}
}

func hasString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// TestPluginHelperGuide 守住「模型能读到插件规范」:plugin_guide 必须返回
// 清单字段、ctx API、接入 preset 与重启这几件关键信息,而不是让模型靠记忆。
func TestPluginHelperGuide(t *testing.T) {
	ws := t.TempDir()
	reg, _ := mountPluginHelper(t, ws)
	res := pluginCall(t, reg, "plugin_guide", map[string]any{})
	if res.Status != tools.StatusOK {
		t.Fatalf("plugin_guide 失败: %+v", res)
	}
	text := resultText(res)
	for _, want := range []string{
		"ada 插件编写规范", "plugin.json", "kind", "inject",
		"plugin_activate", "ada:fs", "plugin_scaffold",
		// 注入类插件必须知道怎么让用户看见(见 docs/plugin-authoring.md §4.1)。
		"上下文注入", "context/injected", "host.context.insert",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("规范缺少 %q:\n%s", want, text)
		}
	}
}
