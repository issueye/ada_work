package cli

// 技能作用域装载:global / bot / leader / workspace / plugin 五个作用域,
// 全部用宿主绝对路径读好再交给 skill-helper。
//
// 解绑工作区之后 bot / leader 都在**家目录**(宿主直接给绝对路径,不再「根 + id」),
// workspace 只剩「项目自带技能」这一层,跟着仓库走。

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

// TestResolveSkillScopes 守住项目层与全局层的推导:都必须是绝对路径。
func TestResolveSkillScopes(t *testing.T) {
	ws := t.TempDir()
	global := t.TempDir()

	sc := resolveSkillScopes(ws, func(k string) string {
		if k == SkillGlobalEnv {
			return global
		}
		return ""
	})
	if sc.Root != ws {
		t.Fatalf("Root 应是项目目录 %q,得到 %q", ws, sc.Root)
	}
	if sc.Workspace != filepath.Join(ws, ".ada", "skills") {
		t.Fatalf("workspace 作用域应为 <项目>/.ada/skills,得到 %q", sc.Workspace)
	}
	// 旧位置(<项目>/skills)继续装载,否则升级后用户的技能会静默消失。
	if sc.WorkspaceAlt != filepath.Join(ws, "skills") {
		t.Fatalf("兼容根应为 <项目>/skills,得到 %q", sc.WorkspaceAlt)
	}
	if sc.Global != global {
		t.Fatalf("global 应取环境变量,得到 %q", sc.Global)
	}
	// 没给环境变量时没有全局作用域(而不是瞎猜一个目录)。
	if got := resolveSkillScopes(ws, func(string) string { return "" }).Global; got != "" {
		t.Fatalf("没有环境变量时不该有 global 作用域: %q", got)
	}
	// CLI(没有桌面宿主)下 Bot 作用域退回项目目录内的一层;Leader 没有编排,保持空。
	if want := filepath.Join(ws, ".ada", "bot-skills"); sc.Bot != want {
		t.Fatalf("CLI 下 bot 作用域应为 %q,得到 %q", want, sc.Bot)
	}
	if sc.Leader != "" {
		t.Fatalf("CLI 下不该有 leader 作用域: %q", sc.Leader)
	}
}

// TestResolveSkillScopesFromHome 守住家目录注入:bot 与 leader 是两个不同的绝对路径,
// 同一名单的成员共享 leader、各有各的 bot。
func TestResolveSkillScopesFromHome(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	botDir := filepath.Join(home, "bots", "21", "skills")
	leaderDir := filepath.Join(home, "bots", "3", "orchestration", "skills")
	sc := resolveSkillScopes(ws, func(k string) string {
		switch k {
		case SkillBotEnv:
			return botDir
		case SkillLeaderEnv:
			return leaderDir
		}
		return ""
	})
	if sc.Bot != botDir || sc.Leader != leaderDir {
		t.Fatalf("家目录作用域没取到: bot=%q leader=%q", sc.Bot, sc.Leader)
	}
	// 不在名单里(宿主没给 LEADER)时没有 leader 作用域。
	if got := resolveSkillScopes(ws, func(k string) string {
		if k == SkillBotEnv {
			return botDir
		}
		return ""
	}).Leader; got != "" {
		t.Fatalf("不在名单里不该有 leader 作用域: %q", got)
	}
}

// TestPlaceholders 守住四个占位符展开成绝对路径;缺目录时给出可读错误而不是空串。
func TestPlaceholders(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	sc := resolveSkillScopes(ws, func(k string) string {
		switch k {
		case SkillGlobalEnv:
			return filepath.Join(home, "global-skills")
		case SkillBotEnv:
			return filepath.Join(home, "bots", "21", "skills")
		case SkillLeaderEnv:
			return filepath.Join(home, "bots", "3", "orchestration", "skills")
		}
		return ""
	})
	cases := map[string]string{
		plugin.GlobalPathPlaceholder:    sc.Global,
		plugin.WorkspacePathPlaceholder: sc.Workspace,
		plugin.BotPathPlaceholder:       sc.Bot,
		plugin.LeaderPathPlaceholder:    sc.Leader,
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
	// 不在编排里时 ${LEADER_PATH} 同样要点名报错。
	if _, err := expandSkillPlaceholders(plugin.LeaderPathPlaceholder+"/x", noGlobal); err == nil {
		t.Fatal("不在编排里时应报错")
	}
}

// TestApplySkillScopesReadsAllScopes 守住四个作用域都被读进来,id 带前缀。
func TestApplySkillScopesReadsAllScopes(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	sc := skillScopes{
		Global:    filepath.Join(home, "global"),
		Bot:       filepath.Join(home, "bots", "21", "skills"),
		Leader:    filepath.Join(home, "bots", "3", "orchestration", "skills"),
		Workspace: filepath.Join(ws, "skills"),
	}
	writeSkill(t, sc.Global, "g1", "---\nname: 全局技能\n---\n")
	writeSkill(t, sc.Bot, "b1", "---\nname: 私有技能\n---\n")
	writeSkill(t, sc.Leader, "t1", "---\nname: 组技能\n---\n")
	writeSkill(t, sc.Workspace, "w1", "---\nname: 项目技能\n---\n")
	// 没有 SKILL.md 的子目录要作为 problem 上报,不能静默忽略。
	if err := os.MkdirAll(filepath.Join(sc.Workspace, "broken"), 0o755); err != nil {
		t.Fatal(err)
	}

	helper := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}
	fsl := &plugin.Manifest{ID: "fs-local", Version: "0.1.0", Kind: "go"}
	applySkillScopes([]*plugin.Manifest{helper, fsl}, sc, nil, nil, func(string, ...any) {})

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
	for _, want := range []string{"global/g1", "bot/b1", "leader/t1", "workspace/w1"} {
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

// TestApplySkillScopesWriteChannels 守住写入通道与实时重扫目录:
// 三个作用域各有一个可写目录,宿主另外注入的家目录清单目录也进白名单。
func TestApplySkillScopesWriteChannels(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	sc := resolveSkillScopes(ws, nil)
	sc.Bot = filepath.Join(home, "bots", "21", "skills")
	sc.Leader = filepath.Join(home, "bots", "3", "orchestration", "skills")

	helper := &plugin.Manifest{ID: "skill-helper", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts"}
	fsl := &plugin.Manifest{ID: "fs-local", Version: "0.1.0", Kind: "go"}
	homeDir := filepath.Join(home, "bots", "21", "data")
	applySkillScopes([]*plugin.Manifest{helper, fsl}, sc, []string{homeDir}, []string{homeDir}, func(string, ...any) {})

	// 写入目标都是绝对路径(技能这一层没有虚拟根)。
	if got := helper.Config["scaffoldWorkspace"]; got != filepath.ToSlash(sc.Workspace) {
		t.Fatalf("项目写入目录应为 %q,得到 %v", sc.Workspace, got)
	}
	if got := helper.Config["scaffoldBot"]; got != filepath.ToSlash(sc.Bot) {
		t.Fatalf("bot 写入目录应为 %q,得到 %v", sc.Bot, got)
	}
	if got := helper.Config["scaffoldLeader"]; got != filepath.ToSlash(sc.Leader) {
		t.Fatalf("leader 写入目录应为 %q,得到 %v", sc.Leader, got)
	}
	writeRoots, ok := fsl.Config["writeRoots"].([]string)
	if !ok || len(writeRoots) != 4 {
		t.Fatalf("fs-local 应拿到 4 个可写目录(三处技能 + 家目录 data): %+v", fsl.Config["writeRoots"])
	}
	for _, r := range writeRoots {
		if !filepath.IsAbs(r) {
			t.Fatalf("可写目录必须是绝对路径: %q", r)
		}
	}
	var sawHome bool
	for _, r := range writeRoots {
		if r == homeDir {
			sawHome = true
		}
	}
	if !sawHome {
		t.Fatalf("家目录的 data 目录应在可写白名单里: %+v", writeRoots)
	}
	// 实时重扫目录:扫描结果不能只停在装配期快照上。
	dirs, ok := helper.Config["scopeDirs"].([]map[string]any)
	if !ok || len(dirs) == 0 {
		t.Fatalf("应交给插件 scopeDirs: %+v", helper.Config["scopeDirs"])
	}
	var sawBot, sawLeader bool
	for _, d := range dirs {
		if d["scope"] == "bot" && d["dir"] == sc.Bot {
			sawBot = true
		}
		if d["scope"] == "leader" && d["dir"] == sc.Leader {
			sawLeader = true
		}
	}
	if !sawBot || !sawLeader {
		t.Fatalf("scopeDirs 应含 bot 与 leader: %+v", dirs)
	}
}
