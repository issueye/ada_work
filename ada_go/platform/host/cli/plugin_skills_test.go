package cli

// 插件自带技能的装载:清单声明三种字段(名称/描述/路径),宿主展开
// ${PLUGIN_PATH}、读文件、交给 skill-helper。
//
// 为什么宿主读文件而不是让 JS 读:插件目录通常不在 fs 的虚拟根
// (/workspace、/tmp、/host)下,skill-helper 用 ada:fs 根本读不到。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// writePluginSkill 在临时插件目录里造一个技能文件,返回插件目录与清单。
func writePluginSkill(t *testing.T, body string) (string, *plugin.Manifest) {
	t.Helper()
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "skills", "guide")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &plugin.Manifest{ID: "demo-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}
	m.Dir = dir
	m.Skills = []plugin.Skill{{
		Name:        "演示技能",
		Description: "一句话说明",
		Path:        plugin.PluginPathPlaceholder + "/skills/guide/SKILL.md",
	}}
	return dir, m
}

// TestApplyPluginSkillsInjects 守住主路径:内容真的进了 skill-helper 的配置。
func TestApplyPluginSkillsInjects(t *testing.T) {
	_, demo := writePluginSkill(t, "# 演示\n正文内容")
	helper := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}

	applyPluginSkills([]*plugin.Manifest{demo, helper}, skillScopes{}, func(string, ...any) {})

	raw, ok := helper.Config["pluginSkills"]
	if !ok {
		t.Fatalf("skill-helper 没拿到 pluginSkills: %+v", helper.Config)
	}
	list, ok := raw.([]map[string]any)
	if !ok || len(list) != 1 {
		t.Fatalf("应注入 1 条技能: %#v", raw)
	}
	got := list[0]
	if got["name"] != "演示技能" || got["description"] != "一句话说明" {
		t.Fatalf("名称/描述没透传: %+v", got)
	}
	if got["body"] != "# 演示\n正文内容" {
		t.Fatalf("正文应由宿主读好送进去: %q", got["body"])
	}
	// 路径必须是展开后的绝对路径。
	p, _ := got["path"].(string)
	if !filepath.IsAbs(filepath.FromSlash(p)) {
		t.Fatalf("path 应是绝对路径: %q", p)
	}
	if _, err := os.Stat(filepath.FromSlash(p)); err != nil {
		t.Fatalf("展开后的路径应真实存在: %v", err)
	}
}

// TestApplyPluginSkillsExpandsScopePlaceholder 守住「清单里写 ${WORKSPACE_PATH}」:
// 作用域占位符由宿主展开成绝对路径,再读文件。
func TestApplyPluginSkillsExpandsScopePlaceholder(t *testing.T) {
	ws := t.TempDir()
	skillDir := filepath.Join(ws, ".ada", "skills", "demo")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# 演示\n作用域占位符"), 0o644); err != nil {
		t.Fatal(err)
	}
	demo := &plugin.Manifest{ID: "demo-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}
	demo.Dir = t.TempDir()
	demo.Skills = []plugin.Skill{{
		Name: "演示技能",
		Path: plugin.WorkspacePathPlaceholder + "/demo/SKILL.md",
	}}
	helper := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}

	sc := resolveSkillScopes(ws, nil)
	applyPluginSkills([]*plugin.Manifest{demo, helper}, sc, func(string, ...any) {})

	list, _ := helper.Config["pluginSkills"].([]map[string]any)
	if len(list) != 1 {
		t.Fatalf("应注入 1 条技能: %#v", helper.Config["pluginSkills"])
	}
	if got := list[0]["body"]; got != "# 演示\n作用域占位符" {
		t.Fatalf("正文应由宿主读好送进去: %q", got)
	}
	if p, _ := list[0]["path"].(string); !filepath.IsAbs(filepath.FromSlash(p)) {
		t.Fatalf("路径应是绝对路径: %q", p)
	}
}

// TestApplyPluginSkillsSkipsDisabled 守住停用的插件不贡献技能。
func TestApplyPluginSkillsSkipsDisabled(t *testing.T) {
	_, demo := writePluginSkill(t, "x")
	demo.Disabled = true
	helper := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}
	applyPluginSkills([]*plugin.Manifest{demo, helper}, skillScopes{}, func(string, ...any) {})
	if _, ok := helper.Config["pluginSkills"]; ok {
		t.Fatal("停用插件的技能不该装载")
	}
}

// TestApplyPluginSkillsListsSideFiles 守住渐进引入:SKILL.md 之外的文件
// (references/*)必须由宿主列进 files,模型才知道该按需读哪一份。
//
// 为什么不让 JS 自己 list:技能目录在 fs 虚拟根之外,list 会撞沙箱;
// 正文早就是宿主读的,files 走同一条路。
func TestApplyPluginSkillsListsSideFiles(t *testing.T) {
	dir, demo := writePluginSkill(t, "# 演示\n正文")
	refs := filepath.Join(dir, "skills", "guide", "references")
	if err := os.MkdirAll(refs, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"api.md", "examples.md"} {
		if err := os.WriteFile(filepath.Join(refs, name), []byte("# "+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	helper := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}
	applyPluginSkills([]*plugin.Manifest{demo, helper}, skillScopes{}, func(string, ...any) {})

	raw, ok := helper.Config["pluginSkills"]
	if !ok {
		t.Fatalf("skill-helper 没拿到 pluginSkills: %+v", helper.Config)
	}
	list, _ := raw.([]map[string]any)
	if len(list) != 1 {
		t.Fatalf("应注入 1 条技能: %#v", raw)
	}
	files, ok := list[0]["files"].([]string)
	if !ok {
		t.Fatalf("files 应是 []string: %#v", list[0]["files"])
	}
	want := map[string]bool{"references/api.md": true, "references/examples.md": true}
	for _, f := range files {
		delete(want, f)
		if f == "SKILL.md" {
			t.Fatal("SKILL.md 不该出现在附带文件里(它已经是正文)")
		}
	}
	if len(want) != 0 {
		t.Fatalf("缺附带文件: %v(实际 %v)", want, files)
	}
}

// TestApplyPluginSkillsMissingFileWarns 守住缺失文件:跳过 + 告警,不让 agent 起不来。
func TestApplyPluginSkillsMissingFileWarns(t *testing.T) {
	_, demo := writePluginSkill(t, "x")
	demo.Skills[0].Path = plugin.PluginPathPlaceholder + "/skills/nope/SKILL.md"
	helper := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}

	var warned []string
	applyPluginSkills([]*plugin.Manifest{demo, helper}, skillScopes{}, func(f string, a ...any) {
		warned = append(warned, f)
	})
	if len(warned) == 0 {
		t.Fatal("缺文件应告警,不能静默丢技能")
	}
	if _, ok := helper.Config["pluginSkills"]; ok {
		t.Fatal("读不到文件时不该注入")
	}
}

// TestApplyPluginSkillsWithoutHelperWarns 守住「没有 skill-helper」:说清楚而不是静默丢弃。
func TestApplyPluginSkillsWithoutHelperWarns(t *testing.T) {
	_, demo := writePluginSkill(t, "x")
	var warned []string
	applyPluginSkills([]*plugin.Manifest{demo}, skillScopes{}, func(f string, a ...any) {
		warned = append(warned, f)
	})
	if len(warned) == 0 {
		t.Fatal("没有 skill-helper 时应告警")
	}
}
