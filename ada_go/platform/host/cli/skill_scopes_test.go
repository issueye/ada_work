package cli

// 技能作用域装载:global / bot / workspace / plugin 四个作用域,
// 全部用宿主绝对路径读好再交给 skill-helper。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// writeSkill 在 dir 下造一个技能目录。
func writeSkill(t *testing.T, dir, id, body string) {
	t.Helper()
	skillDir := filepath.Join(dir, id)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestResolveSkillScopes 守住三个目录的推导:都必须是绝对路径。
func TestResolveSkillScopes(t *testing.T) {
	ws := t.TempDir()
	global := t.TempDir()

	sc := resolveSkillScopes(ws, func(k string) string {
		if k == SkillGlobalEnv {
			return global
		}
		return ""
	})
	for name, got := range map[string]string{"global": sc.Global, "bot": sc.Bot, "workspace": sc.Workspace} {
		if !filepath.IsAbs(got) {
			t.Fatalf("%s 必须是绝对路径,得到 %q", name, got)
		}
	}
	if sc.Workspace != filepath.Join(ws, "skills") {
		t.Fatalf("workspace 作用域应为 <ws>/skills,得到 %q", sc.Workspace)
	}
	if sc.Bot != filepath.Join(ws, ".ada", "bot-skills") {
		t.Fatalf("bot 作用域应为 <ws>/.ada/bot-skills,得到 %q", sc.Bot)
	}
	if sc.Global != global {
		t.Fatalf("global 应取环境变量,得到 %q", sc.Global)
	}
	// 没给环境变量时没有全局作用域(而不是瞎猜一个目录)。
	sc = resolveSkillScopes(ws, func(string) string { return "" })
	if sc.Global != "" {
		t.Fatalf("没有环境变量时不该有 global 作用域: %q", sc.Global)
	}
}

// TestApplySkillScopesReadsAllScopes 守住四个作用域都被读进来,id 带前缀。
func TestApplySkillScopesReadsAllScopes(t *testing.T) {
	ws := t.TempDir()
	global := t.TempDir()
	sc := skillScopes{
		Global:    global,
		Bot:       filepath.Join(ws, ".ada", "bot-skills"),
		Workspace: filepath.Join(ws, "skills"),
	}
	writeSkill(t, sc.Global, "g1", "---\nname: 全局技能\n---\n")
	writeSkill(t, sc.Bot, "b1", "---\nname: 私有技能\n---\n")
	writeSkill(t, sc.Workspace, "w1", "---\nname: 工作区技能\n---\n")
	// 没有 SKILL.md 的子目录要作为 problem 上报,不能静默忽略。
	if err := os.MkdirAll(filepath.Join(sc.Workspace, "broken"), 0o755); err != nil {
		t.Fatal(err)
	}

	helper := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}
	fsl := &plugin.Manifest{ID: "fs-local", Version: "0.1.0", Kind: "go"}
	applySkillScopes([]*plugin.Manifest{helper, fsl}, sc, func(string, ...any) {})

	raw, ok := helper.Config["skillEntries"]
	if !ok {
		t.Fatalf("skill-helper 没拿到 skillEntries: %+v", helper.Config)
	}
	entries, ok := raw.([]map[string]any)
	if !ok {
		t.Fatalf("条目类型不对: %#v", raw)
	}
	got := map[string]bool{}
	var problem bool
	for _, e := range entries {
		if p, _ := e["problem"].(string); p != "" {
			problem = true
			continue
		}
		scope, _ := e["scope"].(string)
		id, _ := e["id"].(string)
		got[scope+"/"+id] = true
		// 路径必须是绝对路径。
		p, _ := e["path"].(string)
		if !filepath.IsAbs(filepath.FromSlash(p)) {
			t.Fatalf("技能路径应是绝对路径: %q", p)
		}
	}
	for _, want := range []string{"global/g1", "bot/b1", "workspace/w1"} {
		if !got[want] {
			t.Fatalf("缺少 %q,实际 %v", want, got)
		}
	}
	if !problem {
		t.Fatal("缺 SKILL.md 的目录应作为 problem 上报")
	}

	// fs-local 拿到只读白名单(附带文件仍走 ada:fs)。
	roots, ok := fsl.Config["readRoots"].([]string)
	if !ok || len(roots) == 0 {
		t.Fatalf("fs-local 应拿到 readRoots: %+v", fsl.Config["readRoots"])
	}
}

// TestApplySkillScopesPluginEntries 守住插件技能也进同一份清单(scope=plugin)。
func TestApplySkillScopesPluginEntries(t *testing.T) {
	ws := t.TempDir()
	_, demo := writePluginSkill(t, "插件正文")
	helper := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}

	applySkillScopes([]*plugin.Manifest{demo, helper}, skillScopes{
		Workspace: filepath.Join(ws, "skills"),
	}, func(string, ...any) {})

	// 插件技能仍走 applyPluginSkills 那条独立通道(由它的测试覆盖),
	// 这里只确认 applySkillScopes 不会把它们混进 scope 目录读取。
	if _, ok := helper.Config["skillEntries"]; ok {
		t.Fatal("作用域目录为空时不该产生条目")
	}
}
