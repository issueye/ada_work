package preset_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/platform/preset"
)

func writePlugin(t *testing.T, root, id, extra string) {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	body := `{"id":"` + id + `","version":"0.1.0","kind":"go"` + extra + `}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(body), 0o644); err != nil {
		t.Fatalf("写清单失败: %v", err)
	}
}

func writePreset(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("写 preset 失败: %v", err)
	}
}

// 1. preset 展开:多目录、disabled、config 深合并。
func TestLoadExpandAppliesDisableAndPatch(t *testing.T) {
	root := t.TempDir()
	plugins := filepath.Join(root, "plugins")
	writePlugin(t, plugins, "alpha", `,"config":{"a":{"x":1,"y":2},"keep":true}`)
	writePlugin(t, plugins, "beta", "")

	presetPath := filepath.Join(root, "base.preset.json")
	writePreset(t, presetPath, `{
	  "name": "base",
	  "plugins": ["./plugins"],
	  "disable": ["beta"],
	  "patch": {"alpha": {"a": {"y": 3}, "extra": "p"}}
	}`)

	p, err := preset.Load(presetPath)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	ms, err := p.Expand()
	if err != nil {
		t.Fatalf("展开失败: %v", err)
	}
	if len(ms) != 2 {
		t.Fatalf("应展开 2 个插件,实际 %d", len(ms))
	}

	byID := map[string]*plugin.Manifest{}
	for _, m := range ms {
		byID[m.ID] = m
	}
	alpha := byID["alpha"]
	if alpha == nil {
		t.Fatalf("展开结果缺少 alpha: %v", byID)
	}
	a, _ := alpha.Config["a"].(map[string]any)
	if a == nil || a["x"] != float64(1) || a["y"] != float64(3) {
		t.Fatalf("config 深合并不正确: %v", alpha.Config)
	}
	if alpha.Config["keep"] != true || alpha.Config["extra"] != "p" {
		t.Fatalf("config 其它键不应丢失: %v", alpha.Config)
	}
	beta := byID["beta"]
	if beta == nil || !beta.Disabled {
		t.Fatalf("beta 应存在且被 disabled: %+v", beta)
	}
}

// 2. 相对路径按 preset 文件所在目录解析(而不是当前工作目录)。
func TestRelativeToPresetDir(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, filepath.Join(root, "plugins"), "alpha", "")
	presetPath := filepath.Join(root, "presets", "p.json")
	writePreset(t, presetPath, `{"name":"rel","plugins":["../plugins"]}`)

	p, err := preset.Load(presetPath)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	ms, err := p.Expand()
	if err != nil || len(ms) != 1 || ms[0].ID != "alpha" {
		t.Fatalf("相对路径解析失败: %v %+v", err, ms)
	}
}

// 3. 未知的 disable/patch 目标必须报错,不能静默忽略。
func TestUnknownTargetsFail(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, filepath.Join(root, "plugins"), "alpha", "")

	base := `{"name":"p","plugins":["./plugins"],`
	cases := map[string]string{
		"disable": base + `"disable":["nope"]}`,
		"patch":   base + `"patch":{"nope":{"x":1}}}`,
	}
	for name, body := range cases {
		presetPath := filepath.Join(root, name+".preset.json")
		writePreset(t, presetPath, body)
		p, err := preset.Load(presetPath)
		if err != nil {
			t.Fatalf("%s: 加载失败: %v", name, err)
		}
		if _, err := p.Expand(); err == nil || !strings.Contains(err.Error(), "不存在") {
			t.Fatalf("%s: 未知目标应报错,实际 %v", name, err)
		}
	}
}

// 4. preset 自身的校验。
func TestPresetValidation(t *testing.T) {
	cases := map[string]string{
		"坏 name":     `{"name":"Base","plugins":["."]}`,
		"空 plugins":  `{"name":"x","plugins":[]}`,
		"disable 重复": `{"name":"x","plugins":["."],"disable":["a","a"]}`,
		"未知字段":       `{"name":"x","plugins":["."],"disabled":["a"]}`,
		"enable 重复":  `{"name":"x","plugins":["."],"enable":["a","a"]}`,
	}
	for name, body := range cases {
		if _, err := preset.Parse([]byte(body), ""); err == nil {
			t.Fatalf("%s: 应报错,实际通过: %s", name, body)
		}
	}
}

// 4.1 enable 是白名单:目录可以扫得很宽(一层分类目录),装配集合由 preset 收口。
func TestExpandEnableAllowlist(t *testing.T) {
	root := t.TempDir()
	pluginsRoot := filepath.Join(root, "plugins")
	writePlugin(t, filepath.Join(pluginsRoot, "core"), "alpha", "")
	writePlugin(t, filepath.Join(pluginsRoot, "tool"), "beta", "")
	writePlugin(t, filepath.Join(pluginsRoot, "provider"), "gamma", "")

	presetPath := filepath.Join(root, "min.preset.json")
	writePreset(t, presetPath, `{"name":"min","plugins":["./plugins"],"enable":["alpha","gamma"]}`)
	p, err := preset.Load(presetPath)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	ms, err := p.Expand()
	if err != nil {
		t.Fatalf("展开失败: %v", err)
	}
	if len(ms) != 2 {
		t.Fatalf("enable 应收口到 2 个插件,实际 %d(%+v)", len(ms), ms)
	}
	for _, m := range ms {
		if m.ID == "beta" {
			t.Fatalf("不在 enable 里的插件不应进入装配: %+v", m)
		}
	}

	// enable 指向不存在的插件:必须报错,不能静默少装。
	bad := filepath.Join(root, "bad.preset.json")
	writePreset(t, bad, `{"name":"bad","plugins":["./plugins"],"enable":["missing"]}`)
	p2, err := preset.Load(bad)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if _, err := p2.Expand(); err == nil || !strings.Contains(err.Error(), "enable 指向不存在") {
		t.Fatalf("缺失的 enable 目标应报错,实际 %v", err)
	}
}

// 5. 同一 id 出现在多个目录 → 展开失败(装配层不允许重复身份)。
func TestDuplicateIDAcrossDirs(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, filepath.Join(root, "one"), "alpha", "")
	writePlugin(t, filepath.Join(root, "two"), "alpha", "")
	presetPath := filepath.Join(root, "dup.preset.json")
	writePreset(t, presetPath, `{"name":"dup","plugins":["./one","./two"]}`)

	p, err := preset.Load(presetPath)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if _, err := p.Expand(); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("重复 id 应报错,实际 %v", err)
	}
}

// 已移除的 computer 三件套:旧 preset 引用时报错须带迁移提示。
func TestRemovedComputerPluginsHint(t *testing.T) {
	root := t.TempDir()
	writePlugin(t, filepath.Join(root, "plugins"), "alpha", "")
	for _, id := range []string{"seam-computer", "computer-win32", "computer-guard"} {
		presetPath := filepath.Join(root, id+".preset.json")
		writePreset(t, presetPath, `{"name":"p","plugins":["./plugins"],"patch":{"`+id+`":{"approval":"session"}}}`)
		p, err := preset.Load(presetPath)
		if err != nil {
			t.Fatalf("%s: 加载失败: %v", id, err)
		}
		if _, err := p.Expand(); err == nil || !strings.Contains(err.Error(), "不存在") || !strings.Contains(err.Error(), "computer") {
			t.Fatalf("%s: 应报错并带迁移提示,实际 %v", id, err)
		}
	}
}

// 下沉批D:旧 preset 的 patch.agent-loop toolsCompact/toolsExpose
// 迁移到 tool-exposure(键名不变换归属),旧 release preset
// (disable 名单制、新插件默认启用无 patch)不静默全暴露;
// tool-exposure 不在装配集时不迁移不报错(降级明示承担)。
func TestExpandMigratesLegacyToolExposurePatch(t *testing.T) {
	root := t.TempDir()
	plugins := filepath.Join(root, "plugins")
	writePlugin(t, plugins, "agent-loop", "")
	writePlugin(t, plugins, "tool-exposure", "")
	presetPath := filepath.Join(root, "legacy.preset.json")
	writePreset(t, presetPath, `{
	  "name": "legacy",
	  "plugins": ["./plugins"],
	  "patch": {"agent-loop": {"model": "replay", "toolsCompact": true, "toolsExpose": ["read_file"]}}
	}`)
	p, err := preset.Load(presetPath)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := p.Expand()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*plugin.Manifest{}
	for _, m := range ms {
		byID[m.ID] = m
	}
	exp := byID["tool-exposure"]
	if exp == nil || exp.Config["toolsCompact"] != true {
		t.Fatalf("旧键应迁移到 tool-exposure: %+v", exp)
	}
	if list, _ := exp.Config["toolsExpose"].([]any); len(list) != 1 || list[0] != "read_file" {
		t.Fatalf("toolsExpose 应迁移: %v", exp.Config)
	}
	if _, ok := byID["agent-loop"].Config["toolsCompact"]; ok {
		t.Fatalf("agent-loop 不应残留旧键: %v", byID["agent-loop"].Config)
	}
	if byID["agent-loop"].Config["model"] != "replay" {
		t.Fatalf("agent-loop 其它配置不应丢失: %v", byID["agent-loop"].Config)
	}
	// 幂等:二次 Expand 不重复迁移不报错。
	if _, err := p.Expand(); err != nil {
		t.Fatalf("二次 Expand 应幂等: %v", err)
	}
}

func TestExpandLegacyToolExposureWithoutPlugin(t *testing.T) {
	root := t.TempDir()
	plugins := filepath.Join(root, "plugins")
	writePlugin(t, plugins, "agent-loop", "")
	presetPath := filepath.Join(root, "legacy.preset.json")
	writePreset(t, presetPath, `{
	  "name": "legacy",
	  "plugins": ["./plugins"],
	  "patch": {"agent-loop": {"toolsCompact": true, "toolsExpose": ["read_file"]}}
	}`)
	p, err := preset.Load(presetPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Expand(); err != nil {
		t.Fatalf("tool-exposure 缺失时不应报错(降级明示承担): %v", err)
	}
}
