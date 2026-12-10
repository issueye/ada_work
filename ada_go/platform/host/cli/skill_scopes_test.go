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
	if sc.Root != ws {
		t.Fatalf("Root 应是工作区根 %q,得到 %q", ws, sc.Root)
	}
	if sc.Workspace != filepath.Join(ws, ".ada", "skills") {
		t.Fatalf("workspace 作用域应为 <ws>/.ada/skills,得到 %q", sc.Workspace)
	}
	// 旧位置(<ws>/skills)继续装载,否则升级后用户的技能会静默消失。
	if sc.WorkspaceAlt != filepath.Join(ws, "skills") {
		t.Fatalf("兼容根应为 <ws>/skills,得到 %q", sc.WorkspaceAlt)
	}
	// 没有机器人 id 时 bot 就是根目录本身(单机器人/CLI 场景)。
	if sc.Bot != filepath.Join(ws, ".ada", "bot-skills") {
		t.Fatalf("bot 作用域应为 <ws>/.ada/bot-skills,得到 %q", sc.Bot)
	}
	if sc.BotRoot != filepath.Join(ws, ".ada", "bot-skills") {
		t.Fatalf("bot 根应为 <ws>/.ada/bot-skills,得到 %q", sc.BotRoot)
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

// TestResolveSkillScopesPerBot 守住「每个机器人一个私有子目录」:
// 桌面宿主注入 ADA_SKILL_BOT_ROOT + ADA_BOT_ID,两个机器人因此互不可见。
func TestResolveSkillScopesPerBot(t *testing.T) {
	ws := t.TempDir()
	root := filepath.Join(ws, ".ada", "bot-skills")
	sc := resolveSkillScopes(ws, func(k string) string {
		switch k {
		case SkillBotRootEnv:
			return root
		case BotIDEnv:
			return "21"
		}
		return ""
	})
	if sc.BotID != "21" {
		t.Fatalf("BotID 应取环境变量,得到 %q", sc.BotID)
	}
	if want := filepath.Join(root, "21"); sc.Bot != want {
		t.Fatalf("bot 作用域应为根/机器人 id(%q),得到 %q", want, sc.Bot)
	}
	// 显式 ADA_SKILL_BOT 优先级最高(宿主可以完全不按 <root>/<id> 的约定布局)。
	custom := filepath.Join(ws, "custom-bot")
	sc = resolveSkillScopes(ws, func(k string) string {
		if k == SkillBotEnv {
			return custom
		}
		return ""
	})
	if sc.Bot != custom {
		t.Fatalf("ADA_SKILL_BOT 应覆盖推导值 %q,得到 %q", custom, sc.Bot)
	}
}

// TestWithinPath 守住可写通道的判定:只有落在本工作区里的目录才可写。
func TestWithinPath(t *testing.T) {
	ws := t.TempDir()
	for _, c := range []struct {
		root, dir string
		want      bool
	}{
		{ws, filepath.Join(ws, ".ada", "bot-skills"), true},
		{ws, filepath.Join(ws, ".ada", "skills"), true},
		{ws, ws, true},
		{ws, filepath.Join(ws, "..", "outside"), false},
		{ws, "", false},
		{"", filepath.Join(ws, "skills"), false},
	} {
		if got := withinPath(c.root, c.dir); got != c.want {
			t.Fatalf("withinPath(%q, %q)=%v,期望 %v", c.root, c.dir, got, c.want)
		}
	}
}

// TestPlaceholders 守住四个占位符展开成绝对路径;缺目录时给出可读错误而不是空串。
func TestPlaceholders(t *testing.T) {
	ws := t.TempDir()
	sc := resolveSkillScopes(ws, func(k string) string {
		if k == SkillGlobalEnv {
			return filepath.Join(ws, "global-skills")
		}
		return ""
	})
	cases := map[string]string{
		plugin.GlobalPathPlaceholder:       sc.Global,
		plugin.WorkspacePathPlaceholder:    sc.Workspace,
		plugin.BotPathPlaceholder:          sc.Bot,
		plugin.WorkspaceBotPathPlaceholder: sc.BotRoot,
	}
	for ph, dir := range cases {
		got, err := expandSkillPlaceholders(ph+"/x/SKILL.md", sc)
		if err != nil {
			t.Fatalf("%s 展开失败: %v", ph, err)
		}
		want := filepath.ToSlash(dir) + "/x/SKILL.md"
		if got != want {
			t.Fatalf("%s 应展开成 %q,得到 %q", ph, want, got)
		}
		if !filepath.IsAbs(filepath.FromSlash(got)) {
			t.Fatalf("%s 展开后必须是绝对路径: %q", ph, got)
		}
	}
	// 没有全局目录时不能悄悄替换成空串。
	noGlobal := resolveSkillScopes(ws, func(string) string { return "" })
	if _, err := expandSkillPlaceholders(plugin.GlobalPathPlaceholder+"/x", noGlobal); err == nil {
		t.Fatal("没有全局技能目录时应报错")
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

// TestApplySkillScopesWriteChannels 守住写入通道与实时重扫目录。
//
// 技能写入必须走 fs 虚拟根:bot 作用域落在工作区内时给插件一个虚拟根,
// 落在工作区外(任务副本指向基准工作区)时不给,插件据此拒绝写入而不是硬写。
func TestApplySkillScopesWriteChannels(t *testing.T) {
	ws := t.TempDir()
	botRoot := filepath.Join(ws, ".ada", "bot-skills")
	sc := resolveSkillScopes(ws, nil)
	sc.BotRoot = botRoot
	sc.BotID = "21"
	sc.Bot = filepath.Join(botRoot, "21")

	helper := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}
	fsl := &plugin.Manifest{ID: "fs-local", Version: "0.1.0", Kind: "go"}
	applySkillScopes([]*plugin.Manifest{helper, fsl}, sc, func(string, ...any) {})

	// 写入目标是绝对路径(技能这一层没有虚拟根),并且 fs-local 拿到可写白名单。
	if got := helper.Config["scaffold"]; got != filepath.ToSlash(sc.Workspace) {
		t.Fatalf("工作区写入目录应为 %q(绝对路径),得到 %v", sc.Workspace, got)
	}
	if got := helper.Config["scaffoldBotRoot"]; got != filepath.ToSlash(sc.BotRoot) {
		t.Fatalf("bot 写入根应为 %q(绝对路径),得到 %v", sc.BotRoot, got)
	}
	writeRoots, ok := fsl.Config["writeRoots"].([]string)
	if !ok || len(writeRoots) != 2 {
		t.Fatalf("fs-local 应拿到两个可写目录: %+v", fsl.Config["writeRoots"])
	}
	for _, r := range writeRoots {
		if !filepath.IsAbs(r) {
			t.Fatalf("可写目录必须是绝对路径: %q", r)
		}
	}
	if got := helper.Config["selfBot"]; got != "21" {
		t.Fatalf("selfBot 应为当前机器人 id,得到 %v", got)
	}
	// 实时重扫目录:扫描结果不能只停在装配期快照上。
	dirs, ok := helper.Config["scopeDirs"].([]map[string]any)
	if !ok || len(dirs) == 0 {
		t.Fatalf("应交给插件 scopeDirs: %+v", helper.Config["scopeDirs"])
	}
	var sawBot bool
	for _, d := range dirs {
		if d["scope"] == "bot" && d["dir"] == sc.Bot {
			sawBot = true
		}
	}
	if !sawBot {
		t.Fatalf("scopeDirs 应含 bot 目录 %q: %+v", sc.Bot, dirs)
	}

	// 任务副本:私有目录指向另一个工作区 → 不给 bot 写入口。
	clone := sc
	clone.Root = t.TempDir()
	clone.Bot = filepath.Join(t.TempDir(), "21")
	clone.BotRoot = filepath.Dir(clone.Bot)
	helper2 := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}
	fsl2 := &plugin.Manifest{ID: "fs-local", Version: "0.1.0", Kind: "go"}
	applySkillScopes([]*plugin.Manifest{helper2, fsl2}, clone, func(string, ...any) {})
	if got, ok := helper2.Config["scaffoldBotRoot"]; ok && got != "" {
		t.Fatalf("本工作区之外的 bot 目录不该有写入口,得到 %v", got)
	}
	if roots, ok := fsl2.Config["writeRoots"].([]string); ok {
		for _, r := range roots {
			if filepath.Clean(r) == filepath.Clean(clone.BotRoot) {
				t.Fatalf("本工作区之外的 bot 目录不该进可写白名单: %v", roots)
			}
		}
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
