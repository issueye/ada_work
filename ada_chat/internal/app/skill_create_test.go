package app

// 创建技能的作用域解析:为指定机器人 / 选中的几个机器人写 SKILL.md。
//
// 解绑工作区之后,技能全部落在家目录(见 skill_scope.go):机器人私有进它自己的
// <家目录>/skills,不再跟项目目录走。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// skillApp 造一个三个机器人的工作台。
func skillApp(t *testing.T) *App {
	t.Helper()
	withStatePath(t, filepath.Join(t.TempDir(), "cfg", "state.json"))
	a := &App{nextID: 10, Bots: []*Bot{
		{ID: 1, Name: "独立机器人", Workspace: t.TempDir()},
		{ID: 2, Name: "项目经理", Workspace: t.TempDir()},
		{ID: 3, Name: "通用助手", Workspace: t.TempDir()},
	}}
	return a
}

// TestCreateSkillForBot 守住「指定机器人」:写进它的家目录,组与项目里都没有。
func TestCreateSkillForBot(t *testing.T) {
	a := skillApp(t)
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "PDF 处理", ID: "pdf", Description: "拆分合并", Scope: SkillScopeBot, BotID: 1,
	})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	want := filepath.Join(a.BotSkillDir(1), "pdf", "SKILL.md")
	if len(res.Written) != 1 || res.Written[0] != want {
		t.Fatalf("应写到 %s,实际 %v", want, res.Written)
	}
	data, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("文件不存在: %v", err)
	}
	if !containsAll(string(data), "name: PDF 处理", "description: 拆分合并", "version: 1.0.0") {
		t.Fatalf("SKILL.md 内容不符: %s", data)
	}
	// 私有技能:这个机器人扫得到……
	list := a.SkillsForBot(a.BotByID(1))
	found := false
	for _, s := range list {
		if s.ID == "pdf" && s.Scope == SkillScopeBot {
			found = true
		}
	}
	if !found {
		t.Fatalf("新技能应立刻可被这个机器人扫描到: %+v", list)
	}
	// ……别的机器人看不到这份私有技能。
	for _, s := range a.SkillsForBot(a.BotByID(2)) {
		if s.ID == "pdf" {
			t.Fatalf("私有技能不该被别的机器人看到: %+v", s)
		}
	}
}

// TestCreateSkillVersionMetadata 守住版本的落盘与校验：显式版本写进 frontmatter，
// 空值用默认 1.0.0，含空白/换行的非法版本在写盘前拒绝。
func TestCreateSkillVersionMetadata(t *testing.T) {
	a := skillApp(t)
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "带版本的技能", ID: "versioned", Version: "2.1.0",
		Scope: SkillScopeBot, BotID: 1,
	})
	if err != nil {
		t.Fatalf("带版本创建失败: %v", err)
	}
	data, err := os.ReadFile(res.Written[0])
	if err != nil || !strings.Contains(string(data), "version: 2.1.0\n") {
		t.Fatalf("version 元数据没有写入 SKILL.md: %v %s", err, data)
	}
	if _, err := a.CreateSkill(SkillCreateInput{
		Name: "坏版本", ID: "bad-version", Version: "2.0 beta", Scope: SkillScopeBot, BotID: 1,
	}); err == nil {
		t.Fatal("含空白的版本应在写盘前被拒绝")
	}
}

// TestCreateSkillForBotsWritesEachBot 守住「选中的几个机器人」:
// 每个机器人各写自己家目录。
func TestCreateSkillForBotsWritesEachBot(t *testing.T) {
	a := skillApp(t)
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "共同技能", ID: "shared", Scope: SkillScopeBots,
		BotIDs: []int{2, 3},
	})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if len(res.Written) != 2 {
		t.Fatalf("两个机器人应各写一份,实际 %d: %v", len(res.Written), res.Written)
	}
	for _, bid := range []int{2, 3} {
		want := filepath.Join(a.BotSkillDir(bid), "shared", "SKILL.md")
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("机器人 #%d 的私有技能应写到 %s: %v", bid, want, err)
		}
	}
	for _, tg := range res.Targets {
		if len(tg.Bots) != 1 {
			t.Fatalf("私有落点只对一个机器人生效,实际 %v", tg.Bots)
		}
	}
	// 每个机器人只看得到自己那一份。
	for _, bid := range []int{2, 3} {
		list := a.SkillsForBot(a.BotByID(bid))
		found := false
		for _, s := range list {
			if s.ID == "shared" && s.Scope == SkillScopeBot {
				found = true
			}
		}
		if !found {
			t.Fatalf("机器人 #%d 应看到自己那份私有技能: %+v", bid, list)
		}
	}
}

// TestCreateSkillDoesNotOverwrite 守住「不覆盖已有技能」。
func TestCreateSkillDoesNotOverwrite(t *testing.T) {
	a := skillApp(t)
	in := SkillCreateInput{Name: "PDF", ID: "pdf", Scope: SkillScopeBot, BotID: 1}
	if _, err := a.CreateSkill(in); err != nil {
		t.Fatalf("首次创建失败: %v", err)
	}
	path := filepath.Join(a.BotSkillDir(1), "pdf", "SKILL.md")
	if err := os.WriteFile(path, []byte("用户自己写的内容"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := a.CreateSkill(in); err == nil {
		t.Fatal("已存在时应报错,不能静默覆盖")
	}
	data, _ := os.ReadFile(path)
	if string(data) != "用户自己写的内容" {
		t.Fatalf("不该覆盖用户内容,实际 %q", data)
	}
}

// TestCreateSkillScopeValidation 守住各作用域的必填与合法性。
func TestCreateSkillScopeValidation(t *testing.T) {
	a := skillApp(t)
	cases := []struct {
		name string
		in   SkillCreateInput
	}{
		{"空名称", SkillCreateInput{Scope: SkillScopeBot, BotID: 1}},
		{"非法目录名", SkillCreateInput{Name: "x", ID: "Bad_ID", Scope: SkillScopeBot, BotID: 1}},
		{"机器人不存在", SkillCreateInput{Name: "x", Scope: SkillScopeBot, BotID: 99}},
		{"未知机器人", SkillCreateInput{Name: "x", Scope: SkillScopeBots, BotIDs: []int{99}}},
		{"没选机器人", SkillCreateInput{Name: "x", Scope: SkillScopeBots}},
		{"未知作用域", SkillCreateInput{Name: "x", Scope: "nope"}},
	}
	for _, c := range cases {
		if _, err := a.CreateSkill(c.in); err == nil {
			t.Fatalf("%s 应报错", c.name)
		}
	}
}

// TestCreateSkillSlugFromChineseName 守住目录名生成:
// 中文名生成不了合法 slug 时必须报错让用户填,而不是瞎编一个。
func TestCreateSkillSlugFromChineseName(t *testing.T) {
	a := skillApp(t)
	if _, err := a.CreateSkill(SkillCreateInput{
		Name: "PDF 处理", Scope: SkillScopeBot, BotID: 1,
	}); err != nil {
		t.Fatalf("含 ASCII 的名称应能生成 slug: %v", err)
	}
	if _, err := a.CreateSkill(SkillCreateInput{
		Name: "纯中文名称", Scope: SkillScopeBot, BotID: 1,
	}); err == nil {
		t.Fatal("纯中文名生成不了合法目录名,应报错要求手填")
	}
}

func containsAll(s string, wants ...string) bool {
	for _, w := range wants {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}
