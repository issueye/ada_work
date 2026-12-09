package app

// 创建技能的作用域解析:为指定机器人 / 指定项目组 / 组内指定成员写 SKILL.md。
//
// 关键不变量:落点由**技能发现规则**决定——只有 <workspace>/skills/<id>/SKILL.md
// 会被扫到。所以「为谁创建」必须化成「写到哪个工作区」,而项目组成员共享组基准
// 工作区,多种选择会合并成同一个目录。这里把合并行为钉住,避免以后有人以为
// 「选 3 个成员 = 写 3 份」。

import (
	"os"
	"path/filepath"
	"testing"
)

// skillApp 造一个「两个独立机器人 + 一个二人项目组」的工作台。
func skillApp(t *testing.T) (*App, string, string, *Team) {
	t.Helper()
	own1 := t.TempDir()
	own2 := t.TempDir()
	teamWS := t.TempDir()
	a := &App{nextID: 10, Bots: []*Bot{
		{ID: 1, Name: "独立机器人", Workspace: own1},
		{ID: 2, Name: "项目经理", Workspace: own2},
		{ID: 3, Name: "通用助手", Workspace: t.TempDir()},
	}}
	team, err := a.CreateTeam(TeamInput{
		Name: "处方流转项目组", Workspace: teamWS, LeaderID: 2, Members: []int{2, 3},
	})
	if err != nil {
		t.Fatalf("建组失败: %v", err)
	}
	return a, own1, teamWS, team
}

// TestCreateSkillForBot 守住「指定机器人」:写进它自己的工作区。
func TestCreateSkillForBot(t *testing.T) {
	a, own1, _, _ := skillApp(t)
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "PDF 处理", ID: "pdf", Description: "拆分合并", Scope: SkillScopeBot, BotID: 1,
	})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	want := filepath.Join(own1, "skills", "pdf", "SKILL.md")
	if len(res.Written) != 1 || res.Written[0] != want {
		t.Fatalf("应写到 %s,实际 %v", want, res.Written)
	}
	data, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("文件不存在: %v", err)
	}
	if !containsAll(string(data), "name: PDF 处理", "description: 拆分合并") {
		t.Fatalf("SKILL.md 内容不符: %s", data)
	}
	// 目录名合法时立刻能被扫描到。
	list := ScanSkills(own1)
	found := false
	for _, s := range list {
		if s.ID == "pdf" {
			found = true
		}
	}
	if !found {
		t.Fatalf("新技能应立刻可被扫描到: %+v", list)
	}
}

// TestCreateSkillForTeamWritesTeamWorkspace 守住「指定项目组」:写组基准工作区。
func TestCreateSkillForTeamWritesTeamWorkspace(t *testing.T) {
	a, _, teamWS, team := skillApp(t)
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "项目管理流程", ID: "pm-flow", Scope: SkillScopeTeam, TeamID: team.ID,
	})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	want := filepath.Join(teamWS, "skills", "pm-flow", "SKILL.md")
	if len(res.Written) != 1 || res.Written[0] != want {
		t.Fatalf("应写到组基准 %s,实际 %v", want, res.Written)
	}
	if !res.Targets[0].Shared {
		t.Fatal("项目组落点应标记为共享")
	}
	// 成员能扫到:组员读的就是组基准工作区。
	for _, m := range team.Members {
		bot := a.BotByID(m.BotID)
		if got := a.EffectiveWorkspace(bot); got != teamWS {
			t.Fatalf("成员 %s 的工作区应是组基准 %s,得到 %s", bot.Name, teamWS, got)
		}
	}
}

// TestCreateSkillForTeamMembersMerges 守住合并:
// 选中多个成员时,因为共享组基准工作区,只写一份而不是多份。
func TestCreateSkillForTeamMembersMerges(t *testing.T) {
	a, _, teamWS, team := skillApp(t)
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "共同技能", ID: "shared", Scope: SkillScopeTeamBots,
		TeamID: team.ID, BotIDs: []int{2, 3},
	})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if len(res.Written) != 1 {
		t.Fatalf("共享组基准时应合并成 1 份,实际 %d: %v", len(res.Written), res.Written)
	}
	if want := filepath.Join(teamWS, "skills", "shared", "SKILL.md"); res.Written[0] != want {
		t.Fatalf("应写 %s,实际 %s", want, res.Written[0])
	}
	if len(res.Targets[0].Bots) != 2 {
		t.Fatalf("落点应记录两名生效成员,实际 %v", res.Targets[0].Bots)
	}
}

// TestCreateSkillDoesNotOverwrite 守住「不覆盖已有技能」。
func TestCreateSkillDoesNotOverwrite(t *testing.T) {
	a, own1, _, _ := skillApp(t)
	in := SkillCreateInput{Name: "PDF", ID: "pdf", Scope: SkillScopeBot, BotID: 1}
	if _, err := a.CreateSkill(in); err != nil {
		t.Fatalf("首次创建失败: %v", err)
	}
	path := filepath.Join(own1, "skills", "pdf", "SKILL.md")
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
	a, _, _, team := skillApp(t)
	cases := []struct {
		name string
		in   SkillCreateInput
	}{
		{"空名称", SkillCreateInput{Scope: SkillScopeBot, BotID: 1}},
		{"非法目录名", SkillCreateInput{Name: "x", ID: "Bad_ID", Scope: SkillScopeBot, BotID: 1}},
		{"机器人不存在", SkillCreateInput{Name: "x", Scope: SkillScopeBot, BotID: 99}},
		{"项目组不存在", SkillCreateInput{Name: "x", Scope: SkillScopeTeam, TeamID: 99}},
		{"未知成员", SkillCreateInput{Name: "x", Scope: SkillScopeTeamBots, TeamID: team.ID, BotIDs: []int{1}}},
		{"没选成员", SkillCreateInput{Name: "x", Scope: SkillScopeTeamBots, TeamID: team.ID}},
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
	a, _, _, _ := skillApp(t)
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

// TestPreviewMatchesCreate 守住预览与真正写入用同一份解析。
func TestPreviewMatchesCreate(t *testing.T) {
	a, _, teamWS, team := skillApp(t)
	in := SkillCreateInput{
		Name: "预览技能", ID: "preview", Scope: SkillScopeTeamBots,
		TeamID: team.ID, BotIDs: []int{2, 3},
	}
	preview, err := a.PreviewSkillTargets(in)
	if err != nil {
		t.Fatalf("预览失败: %v", err)
	}
	res, err := a.CreateSkill(in)
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if len(preview) != len(res.Targets) {
		t.Fatalf("预览 %d 个落点,实际写入 %d 个", len(preview), len(res.Targets))
	}
	for i := range preview {
		if preview[i].Dir != res.Targets[i].Dir {
			t.Fatalf("预览目录 %s 与实际 %s 不一致", preview[i].Dir, res.Targets[i].Dir)
		}
	}
	if preview[0].Dir != filepath.Join(teamWS, "skills", "preview") {
		t.Fatalf("预览目录不对: %s", preview[0].Dir)
	}
}

func containsAll(s string, wants ...string) bool {
	for _, w := range wants {
		found := false
		for i := 0; i+len(w) <= len(s); i++ {
			if s[i:i+len(w)] == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
