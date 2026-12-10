package app

// 创建技能的作用域解析:为指定机器人 / 指定项目组 / 组内指定成员写 SKILL.md。
//
// 关键不变量:落点由**技能发现规则**决定(见 skill_scope.go)。机器人私有技能
// 落在 .ada/bot-skills/<机器人 id>,与项目组共享的 skills/ 分开——否则项目组里
// 「给他建技能」和「给组建技能」就分不出来。

import (
	"os"
	"path/filepath"
	"strconv"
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

// TestCreateSkillForBot 守住「指定机器人」:写进它的私有目录,工作区共享根里没有。
func TestCreateSkillForBot(t *testing.T) {
	a, own1, _, _ := skillApp(t)
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "PDF 处理", ID: "pdf", Description: "拆分合并", Scope: SkillScopeBot, BotID: 1,
	})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	want := filepath.Join(own1, ".ada", "bot-skills", "1", "pdf", "SKILL.md")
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
	// 私有技能:这个机器人扫得到……
	list := ScanSkillsForBot(own1, 1)
	found := false
	for _, s := range list {
		if s.ID == "pdf" && s.Scope == SkillScopeBotDir {
			found = true
		}
	}
	if !found {
		t.Fatalf("新技能应立刻可被这个机器人扫描到: %+v", list)
	}
	// ……工作区共享根里没有,别的机器人也看不到。
	if shared := ScanSkills(own1); len(shared) != 0 {
		t.Fatalf("私有技能不该出现在工作区共享根: %+v", shared)
	}
	if other := ScanSkillsForBot(own1, 2); len(other) != 0 {
		t.Fatalf("私有技能不该被别的机器人看到: %+v", other)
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
	want := filepath.Join(teamWS, ".ada", "skills", "pm-flow", "SKILL.md")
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

// TestCreateSkillForTeamMembersWritesEachBot 守住「组内指定成员」:
// 每个成员各写自己私有的 bot-skills 目录,不再合并成一份。
func TestCreateSkillForTeamMembersWritesEachBot(t *testing.T) {
	a, _, teamWS, team := skillApp(t)
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "共同技能", ID: "shared", Scope: SkillScopeTeamBots,
		TeamID: team.ID, BotIDs: []int{2, 3},
	})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if len(res.Written) != 2 {
		t.Fatalf("两个成员应各写一份,实际 %d: %v", len(res.Written), res.Written)
	}
	for _, bid := range []int{2, 3} {
		want := filepath.Join(teamWS, ".ada", "bot-skills", strconv.Itoa(bid), "shared", "SKILL.md")
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("成员 #%d 的私有技能应写到 %s: %v", bid, want, err)
		}
	}
	// 私有落点不是共享的:组基准的 skills/ 下不该有它。
	if _, err := os.Stat(filepath.Join(teamWS, ".ada", "skills", "shared", "SKILL.md")); err == nil {
		t.Fatal("组内成员技能不该写进项目组共享的 skills/")
	}
	for _, tg := range res.Targets {
		if tg.Shared {
			t.Fatalf("私有落点不该标记共享: %+v", tg)
		}
		if len(tg.Bots) != 1 {
			t.Fatalf("私有落点只对一个机器人生效,实际 %v", tg.Bots)
		}
	}
	// 每个成员只看得见自己那一份。
	for _, bid := range []int{2, 3} {
		list := ScanSkillsForBot(teamWS, bid)
		if len(list) != 1 || list[0].Scope != SkillScopeBotDir {
			t.Fatalf("成员 #%d 应只看到自己那份私有技能: %+v", bid, list)
		}
	}
}

// TestCreateSkillDoesNotOverwrite 守住「不覆盖已有技能」。
func TestCreateSkillDoesNotOverwrite(t *testing.T) {
	a, own1, _, _ := skillApp(t)
	in := SkillCreateInput{Name: "PDF", ID: "pdf", Scope: SkillScopeBot, BotID: 1}
	if _, err := a.CreateSkill(in); err != nil {
		t.Fatalf("首次创建失败: %v", err)
	}
	path := filepath.Join(own1, ".ada", "bot-skills", "1", "pdf", "SKILL.md")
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
	if preview[0].Dir != filepath.Join(BotSkillDir(teamWS, 2), "preview") {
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
