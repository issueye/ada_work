package bridge_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// placementTestDirs 是贴近生产的四层落点:private 在机器人家目录、
// 项目层在 <ws>/.ada/plugins——工作区根 plugins/ 不是任何一层。
// (scaffoldTestDirs 把 private 放在 <ws>/plugins,与生产不同,
// 落点诊断必须用生产形态测。)
func placementTestDirs(workspace string) map[string]any {
	return map[string]any{
		"global":    filepath.Join(workspace, "cfg", ".ada", "plugins"),
		"workspace": filepath.Join(workspace, ".ada", "plugins"),
		"private":   filepath.Join(workspace, "bot-home", "plugins"),
	}
}

func writePlacementPlugin(t *testing.T, dir, id string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"` + id + `","name":"` + id + `","version":"0.1.0","kind":"ts","entry":"plugin.ts","inject":{"required":["tools"]}}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"),
		[]byte("export function apply(ctx) { ctx.log(\"ok\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestPluginListMisplacedDiagnosis 复刻真机事故:插件建到工作区根
// plugins/ued-rule-check,plugin_list 必须点名误放、原因与应搬目标;
// 项目层里的正常插件不被误报。
func TestPluginListMisplacedDiagnosis(t *testing.T) {
	ws := t.TempDir()
	writePlacementPlugin(t, filepath.Join(ws, "plugins", "ued-rule-check"), "ued-rule-check")
	writePlacementPlugin(t, filepath.Join(ws, ".ada", "plugins", "good-one"), "good-one")
	reg := mountPluginHelperDirs(t, ws, placementTestDirs(ws))

	res := pluginCall(t, reg, "plugin_list", map[string]any{})
	if res.Status != tools.StatusOK {
		t.Fatalf("plugin_list 失败: %+v %q", res, resultText(res))
	}
	text := resultText(res)
	for _, want := range []string{
		"落点诊断", "ued-rule-check", "[未被发现:不在扫描层]",
		"/workspace/plugins/ued-rule-check",
		"/workspace/.ada/plugins/ued-rule-check", "重启",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("诊断缺少 %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "落点诊断(1 个") != 1 {
		t.Fatalf("应只报 1 个误放(good-one 在项目层):\n%s", text)
	}

	// plugin_show 同样明示落点:清单体检与能否被发现是两件事。
	res = pluginCall(t, reg, "plugin_show", map[string]any{"dir": "plugins/ued-rule-check"})
	if !strings.Contains(resultText(res), "落点:") ||
		!strings.Contains(resultText(res), "/workspace/.ada/plugins/ued-rule-check") {
		t.Fatalf("plugin_show 应明示落点: %q", resultText(res))
	}
}

// TestPluginPresetPlacementGuard 守住 F3:误放目录 add 被拒且 preset
// 不改动;扫描层内放行并明示层级;仓库集合目录放行但明示自动发现
// 看不到;enable 误放 id 给警告。
func TestPluginPresetPlacementGuard(t *testing.T) {
	ws := t.TempDir()
	writePlacementPlugin(t, filepath.Join(ws, "plugins", "ued-rule-check"), "ued-rule-check")
	writePlacementPlugin(t, filepath.Join(ws, ".ada", "plugins", "good-one"), "good-one")
	reg := mountPluginHelperDirs(t, ws, placementTestDirs(ws))

	preset := filepath.Join(ws, "demo.preset.json")
	body := `{"name":"demo","plugins":[],"disable":[]}`
	if err := os.WriteFile(preset, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	// 误放目录 add:拒绝,给出正确落点,preset 未改动。
	res := pluginCall(t, reg, "plugin_preset", map[string]any{
		"preset": "/workspace/demo.preset.json",
		"action": "add",
		"dir":    "plugins/ued-rule-check",
	})
	if res.Status != tools.StatusError {
		t.Fatalf("误放目录 add 应被拒: %+v %q", res, resultText(res))
	}
	for _, want := range []string{"拒绝写入 preset", "/workspace/.ada/plugins/ued-rule-check", "preset 未改动"} {
		if !strings.Contains(resultText(res), want) {
			t.Fatalf("拒绝文案缺少 %q: %q", want, resultText(res))
		}
	}
	raw, err := os.ReadFile(preset)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != body {
		t.Fatalf("被拒后 preset 不应被改动: %s", raw)
	}

	// 扫描层内 add:放行并明示项目层。
	res = pluginCall(t, reg, "plugin_preset", map[string]any{
		"preset": "/workspace/demo.preset.json",
		"action": "add",
		"dir":    ".ada/plugins/good-one",
	})
	if res.Status != tools.StatusOK || !strings.Contains(resultText(res), "项目") {
		t.Fatalf("层内 add 应放行并明示层级: %+v %q", res, resultText(res))
	}

	// 仓库集合目录 add:放行,但明示自动发现看不到。
	res = pluginCall(t, reg, "plugin_preset", map[string]any{
		"preset": "/workspace/demo.preset.json",
		"action": "add",
		"dir":    "vendor/collection/some-one",
	})
	if res.Status != tools.StatusOK || !strings.Contains(resultText(res), "不在五级扫描层内") {
		t.Fatalf("集合目录 add 应放行并明示: %+v %q", res, resultText(res))
	}

	// enable 误放 id:写入照常,但警告 enable 不会让它被发现。
	res = pluginCall(t, reg, "plugin_preset", map[string]any{
		"preset": "/workspace/demo.preset.json",
		"action": "enable",
		"id":     "ued-rule-check",
	})
	if res.Status != tools.StatusOK || !strings.Contains(resultText(res), "enable 不会让它被发现") {
		t.Fatalf("enable 误放 id 应警告: %+v %q", res, resultText(res))
	}
}
