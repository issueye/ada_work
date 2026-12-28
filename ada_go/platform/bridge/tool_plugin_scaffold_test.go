package bridge_test

// plugin_scaffold 四形态门禁:生成物清单合法、落点按等级解析、
// 已存在不覆盖、fullstack 真的装配并经 bus.publish 发出结果,
// 且与 examples/fullstack-check 同源(diff 门禁)。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// TestPluginScaffoldShapes 四种形态各生成一份:文件齐、清单能被
// plugin.Load 读(两侧校验在 Load 内),结果回报校验与下一步。
func TestPluginScaffoldShapes(t *testing.T) {
	ws := t.TempDir()
	reg, _ := mountPluginHelper(t, ws)
	cases := []struct {
		shape string
		id    string
		files []string
		kind  string
	}{
		{"tool", "shape-tool", []string{"plugin.json", "plugin.ts", "README.md"}, "ts"},
		{"fullstack", "shape-full", []string{"plugin.json", "plugin.ts", "ui/ShapeFullPanel.tsx", "ui/ada-plugin.d.ts", "README.md"}, "ts"},
		{"ui", "shape-ui", []string{"plugin.json", "ui/ShapeUiPanel.tsx", "ui/ada-plugin.d.ts", "README.md"}, "ui"},
		{"assets", "shape-assets", []string{"plugin.json", "plugin.ts", "README.md"}, "ts"},
	}
	for _, tc := range cases {
		res := pluginCall(t, reg, "plugin_scaffold", map[string]any{
			"id": tc.id, "shape": tc.shape, "name": "形态示例", "summary": "四形态门禁",
		})
		if res.Status != tools.StatusOK {
			t.Fatalf("%s 生成失败: %s", tc.shape, resultText(res))
		}
		text := resultText(res)
		if !strings.Contains(text, "自动校验:清单体检通过") || !strings.Contains(text, "ada check") {
			t.Fatalf("%s 结果应回报自动校验与 ada check 命令: %s", tc.shape, text)
		}
		dir := filepath.Join(ws, "plugins", tc.id) // 缺省落点 private
		for _, f := range tc.files {
			if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
				t.Fatalf("%s 缺文件 %s: %v", tc.shape, f, err)
			}
		}
		m, err := plugin.Load(dir)
		if err != nil {
			t.Fatalf("%s 清单不合法: %v", tc.shape, err)
		}
		if m.Kind != tc.kind {
			t.Fatalf("%s kind=%s,期望 %s", tc.shape, m.Kind, tc.kind)
		}
		switch tc.shape {
		case "fullstack":
			if len(m.Host) != 1 || m.Host[0] != "host" || len(m.HostMethods) != 1 || m.HostMethods[0] != "bus.publish" {
				t.Fatalf("fullstack host/hostMethods 声明不对: host=%v methods=%v", m.Host, m.HostMethods)
			}
			if m.UI == nil || len(m.UI.Slots) != 1 || m.UI.Slots[0].Slot != "panel.right" {
				t.Fatalf("fullstack ui 段应挂 panel.right: %+v", m.UI)
			}
			caps := strings.Join(m.UI.Capabilities, ",")
			if caps != "host.bus.subscribe,host.bus.poll" {
				t.Fatalf("fullstack ui.capabilities 不对: %s", caps)
			}
			if len(m.Caps) != 0 {
				t.Fatalf("fullstack 不应声明 caps(third-party 不能声明 verified 的 ui): %v", m.Caps)
			}
			if !strings.Contains(text, "plugin_activate") || !strings.Contains(text, "panel.right") {
				t.Fatalf("fullstack 下一步应说清动态装配与面板位置: %s", text)
			}
		case "ui":
			if len(m.Caps) != 1 || m.Caps[0] != "ui" {
				t.Fatalf("纯 ui 应声明 caps:[ui]: %v", m.Caps)
			}
		case "assets":
			if len(m.Assets) != 1 || m.Assets[0].Path != "assets/asset.bin" {
				t.Fatalf("assets 声明不对: %+v", m.Assets)
			}
			if !strings.Contains(text, "占位") {
				t.Fatalf("assets 占位声明必须明示: %s", text)
			}
		}
		// tool/assets 生成物真的能装配并调用自己的工具。
		if tc.shape == "tool" || tc.shape == "assets" {
			app2 := kernaltest.NewApp(t, kernaltest.Options{})
			mountBuiltinReadyOK(t, app2, "seam-tools", nil)
			mountBuiltinReadyOK(t, app2, "seam-fs", nil)
			mountBuiltinReadyOK(t, app2, "fs-local", map[string]any{"workspace": ws})
			lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
			p, err := lookup(m)
			if err != nil {
				t.Fatalf("%s 生成物不能被构造: %v", tc.shape, err)
			}
			mountReadyOK(t, app2, p, nil)
			genReg := kernaltest.Service[*tools.Registry](t, app2, "tools")
			toolName := strings.ReplaceAll(tc.id, "-", "_") + "_run"
			res2 := pluginCall(t, genReg, toolName, map[string]any{"text": "hi"})
			if tc.shape == "tool" && (res2.Status != tools.StatusOK || !strings.Contains(resultText(res2), "hi")) {
				t.Fatalf("tool 生成物工具没工作: %s", resultText(res2))
			}
			if tc.shape == "assets" && !strings.Contains(resultText(res2), "未配置") {
				t.Fatalf("assets 生成物应明示资产路径未配置: %s", resultText(res2))
			}
		}
		// 已存在不覆盖:再生成同 id 必须被拒且文件不变。
		before, _ := os.ReadFile(filepath.Join(dir, "plugin.json"))
		res = pluginCall(t, reg, "plugin_scaffold", map[string]any{"id": tc.id, "shape": tc.shape})
		if res.Status != tools.StatusError || !strings.Contains(resultText(res), "不覆盖") {
			t.Fatalf("%s 重复生成应被拒: %s", tc.shape, resultText(res))
		}
		after, _ := os.ReadFile(filepath.Join(dir, "plugin.json"))
		if string(before) != string(after) {
			t.Fatalf("%s 重复生成改动了已有文件", tc.shape)
		}
	}
}

// TestPluginScaffoldLevels 落点按等级解析;宿主没注入的层明示报错
// 并列出可选落点,不猜路径。
func TestPluginScaffoldLevels(t *testing.T) {
	ws := t.TempDir()
	reg, _ := mountPluginHelper(t, ws)
	for level, sub := range map[string]string{
		"global": "global-plugins", "shared": "shared-plugins",
		"workspace": filepath.Join(".ada", "plugins"), "private": "plugins",
	} {
		id := "level-" + level
		res := pluginCall(t, reg, "plugin_scaffold", map[string]any{"id": id, "level": level})
		if res.Status != tools.StatusOK {
			t.Fatalf("level=%s 生成失败: %s", level, resultText(res))
		}
		if _, err := os.Stat(filepath.Join(ws, sub, id, "plugin.json")); err != nil {
			t.Fatalf("level=%s 应落在 %s: %v", level, sub, err)
		}
	}

	// 缺 shared 注入时:报错点名不可用并列出可选落点,且不落任何文件。
	dirs := scaffoldTestDirs(ws)
	delete(dirs, "shared")
	reg2 := mountPluginHelperDirs(t, ws, dirs)
	res := pluginCall(t, reg2, "plugin_scaffold", map[string]any{"id": "level-none", "level": "shared"})
	text := resultText(res)
	if res.Status != tools.StatusError || !strings.Contains(text, "不可用") ||
		!strings.Contains(text, "可选落点") || !strings.Contains(text, "private") {
		t.Fatalf("缺层应明示报错给可选落点: %s", text)
	}
	if _, err := os.Stat(filepath.Join(ws, "shared-plugins", "level-none")); err == nil {
		t.Fatalf("缺层不应留下文件")
	}
}

// mountFullstackExample 把示例/生成物按 agent 侧装配:seam-tools +
// seam-host(fake bus),返回工具注册表与 fake。
func mountFullstack(t *testing.T, dir string) (*tools.Registry, *fakeBusHost) {
	t.Helper()
	app := kernaltest.NewApp(t, kernaltest.Options{})
	mountBuiltinReadyOK(t, app, "seam-tools", nil)
	mountBuiltinReadyOK(t, app, "seam-host", nil)
	fake := &fakeBusHost{caps: seamhost.Capabilities{Extensions: []string{"bus"}}}
	reg := kernaltest.Service[*seamhost.Registry](t, app, seamhost.ServiceName)
	if _, err := reg.Set(fake); err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.Load(dir)
	if err != nil {
		t.Fatalf("清单不能被读取: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("插件不能被构造: %v", err)
	}
	mountReadyOK(t, app, p, nil)
	return kernaltest.Service[*tools.Registry](t, app, "tools"), fake
}

// TestFullstackExampleAssembles 示例可装配:工具产出列表并经
// bus.publish 发到约定主题,正文是面板约定的 JSON。
func TestFullstackExampleAssembles(t *testing.T) {
	reg, fake := mountFullstack(t, "../../examples/fullstack-check")
	res := callBot(t, reg, "fullstack_check", "s1", map[string]any{"target": "demo"})
	if res.Status != tools.StatusOK {
		t.Fatalf("示例工具失败: %s", resultText(res))
	}
	if fake.method != "bus.publish" || fake.params["topic"] != "topic/fullstack-check/result" {
		t.Fatalf("应 publish 到约定主题: method=%s params=%+v", fake.method, fake.params)
	}
	body, _ := fake.params["text"].(string)
	if !strings.Contains(body, `"items"`) || !strings.Contains(body, `"status"`) {
		t.Fatalf("发布正文应是面板约定的 JSON: %s", body)
	}
}

// TestScaffoldFullstackMatchesExample diff 门禁:scaffold 生成的
// fullstack 与 examples/fullstack-check 逐文件一致(README 只比
// 生成段,示例头是手写说明;目录路径归一)。
func TestScaffoldFullstackMatchesExample(t *testing.T) {
	ws := t.TempDir()
	reg, _ := mountPluginHelper(t, ws)
	res := pluginCall(t, reg, "plugin_scaffold", map[string]any{
		"id": "fullstack-check", "shape": "fullstack",
		"name": "检查面板示例", "summary": "检查类工具产出结果列表,经 bus 发到右侧面板",
	})
	if res.Status != tools.StatusOK {
		t.Fatalf("生成失败: %s", resultText(res))
	}
	gen := filepath.Join(ws, "plugins", "fullstack-check")
	for _, rel := range []string{"plugin.json", "plugin.ts", filepath.Join("ui", "FullstackCheckPanel.tsx"), filepath.Join("ui", "ada-plugin.d.ts")} {
		got, err := os.ReadFile(filepath.Join(gen, rel))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("../../examples/fullstack-check", rel))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("%s 与示例不一致:改模板须同步 examples/fullstack-check", rel)
		}
	}
	got, err := os.ReadFile(filepath.Join(gen, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	normalized := strings.ReplaceAll(string(got), filepath.ToSlash(gen), "examples/fullstack-check")
	normalized = strings.ReplaceAll(normalized, gen, "examples/fullstack-check")
	want, err := os.ReadFile("../../examples/fullstack-check/README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(want), normalized) {
		t.Fatalf("README 生成段与示例不一致:改模板须同步 examples/fullstack-check")
	}
	// 生成物本身也能装配冒烟(与示例同一条链)。
	toolsReg, fake := mountFullstack(t, gen)
	res = callBot(t, toolsReg, "fullstack_check", "s1", map[string]any{})
	if res.Status != tools.StatusOK || fake.method != "bus.publish" {
		t.Fatalf("生成物装配冒烟失败: %s method=%s", resultText(res), fake.method)
	}
}
