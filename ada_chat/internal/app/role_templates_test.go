package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// roleTemplateTestApp 是角色/项目组模板测试用的空工作台，带隔离的 state/config。
func roleTemplateTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	restore := SetConfigPath(filepath.Join(dir, "config.json"))
	t.Cleanup(restore)
	return &App{Engine: &recordingBotEngine{}}
}

// TestBuiltinRoleTemplates 守住五个角色、各自提示词与配套技能都在。
func TestBuiltinRoleTemplates(t *testing.T) {
	list := BuiltinBotTemplates()
	if len(list) != 5 {
		t.Fatalf("应有 5 个内置角色模板,实际 %d", len(list))
	}
	for _, name := range []string{"项目经理", "研究员", "程序员", "测试", "产品经理"} {
		var found *BotTemplate
		for i := range list {
			if list[i].Name == name {
				found = &list[i]
				break
			}
		}
		if found == nil {
			t.Fatalf("缺少角色模板 %q", name)
		}
		if !found.Builtin || found.Key == "" || found.Description == "" || found.Instruction == "" {
			t.Fatalf("角色模板资料不完整: %+v", *found)
		}
		if found.Permission != PermissionWorkspace {
			t.Fatalf("%s 应默认工作区修改权限,实际 %q", name, found.Permission)
		}
		if len(found.Skills) < 4 {
			t.Fatalf("%s 应有至少 4 个配套技能,实际 %d", name, len(found.Skills))
		}
		seenSkills := map[string]bool{}
		for _, id := range found.Skills {
			if seenSkills[id] {
				t.Fatalf("%s 的技能 %s 重复", name, id)
			}
			seenSkills[id] = true
			raw, err := roleSkillFiles.ReadFile("role_skills/" + id + "/SKILL.md")
			if err != nil {
				t.Fatalf("%s 的技能 %s 未嵌入: %v", name, id, err)
			}
			if !strings.Contains(string(raw), "\nname:") || !strings.Contains(string(raw), "\ndescription:") ||
				!strings.Contains(string(raw), "\nversion:") ||
				len(strings.TrimSpace(string(raw))) < 120 {
				t.Fatalf("%s 的技能 %s 缺少 name/description/version frontmatter", name, id)
			}
		}
	}
	all := map[string]bool{}
	for _, tpl := range list {
		for _, id := range tpl.Skills {
			if all[id] {
				t.Fatalf("技能 %s 被多个角色重复引用", id)
			}
			all[id] = true
		}
	}
	if len(all) != 22 {
		t.Fatalf("应有 22 个互不重复的角色技能,实际 %d", len(all))
	}
	for _, tpl := range list {
		if a := (&App{}).BotTemplateByKey(tpl.Key); a == nil {
			t.Fatalf("按键找不到内置模板 %q", tpl.Key)
		}
	}
	if err := (&App{}).DeleteBotTemplate(BotRoleProgrammer); err == nil {
		t.Fatal("内置角色模板不应能删除")
	}
}

// TestLeaderResponsibilitiesSkillForAnyLeader 守住职责技能不绑定项目经理模板：
// 任意机器人成为 leader 都要装上它，换 leader 后新 leader 也要有；已有用户修改不覆盖。
func TestLeaderResponsibilitiesSkillForAnyLeader(t *testing.T) {
	a := roleTemplateTestApp(t)
	a.Bots = []*Bot{
		{ID: 1, Name: "甲", Workspace: t.TempDir()},
		{ID: 2, Name: "乙", Workspace: t.TempDir()},
	}
	tm, err := a.CreateTeam(TeamInput{Name: "小组", Workspace: t.TempDir(), LeaderID: 1, Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	check := func(botID int) {
		t.Helper()
		path := filepath.Join(a.BotSkillDir(botID), SkillLeaderResponsibilities, "SKILL.md")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("leader %d 未装上职责技能: %v", botID, err)
		}
		text := string(raw)
		for _, want := range []string{"Leader 职责与边界", "绝不能做", "team_assign", "botId"} {
			if !strings.Contains(text, want) {
				t.Fatalf("职责技能缺少边界 %q:\n%s", want, text)
			}
		}
	}
	check(1)
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(2), SkillLeaderResponsibilities)); err == nil {
		t.Fatal("普通成员不应得到 leader 职责技能")
	}
	if err := a.SetTeamLeader(tm.ID, 2); err != nil {
		t.Fatal(err)
	}
	check(2)
	// 用户改过的同名技能不能被强制安装覆盖。
	custom := filepath.Join(a.BotSkillDir(2), SkillLeaderResponsibilities, "SKILL.md")
	if err := os.WriteFile(custom, []byte("---\nname: 自定义\ndescription: 用户改过\nversion: 9.9.9\n---\n用户内容\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.ensureLeaderRoleSkill(2)
	raw, _ := os.ReadFile(custom)
	if !strings.Contains(string(raw), "用户内容") {
		t.Fatal("用户改过的职责技能不应被强制覆盖")
	}
}

// TestAddBotFromRoleTemplateInstallsSkill 守住一键角色创建：资料生效、来源记录、技能落到私有家目录。
func TestAddBotFromRoleTemplateInstallsSkill(t *testing.T) {
	a := roleTemplateTestApp(t)
	ws := t.TempDir()
	b, _, err := a.applyTemplate(Bot{Workspace: ws}, BotRoleProgrammer)
	if err != nil {
		t.Fatal(err)
	}
	b.Name = a.NextBotName(b.Name)
	bot, err := a.AddBot(b)
	if err != nil {
		t.Fatalf("按内置角色创建机器人失败: %v", err)
	}
	if bot.Template != BotRoleProgrammer || bot.Instruction == "" || bot.Permission != PermissionWorkspace {
		t.Fatalf("角色模板资料没有生效: %+v", bot)
	}
	if b.Name != "程序员" || a.NextBotName("程序员") != "程序员 2" {
		t.Fatalf("默认名字/去重不对: %q / %q", b.Name, a.NextBotName("程序员"))
	}
	skillPath := filepath.Join(a.BotSkillDir(bot.ID), SkillSoftwareImplementation, "SKILL.md")
	raw, err := os.ReadFile(skillPath)
	if err != nil || !strings.Contains(string(raw), "软件实现与验证") {
		t.Fatalf("配套技能没有装进机器人家目录: %v", err)
	}
	found := false
	for _, s := range a.SkillsForBot(bot) {
		if s.ID == SkillSoftwareImplementation && s.Scope == SkillScopeBot {
			found = true
		}
	}
	if !found {
		t.Fatalf("技能扫描应看到机器人私有技能: %+v", a.SkillsForBot(bot))
	}
}

// TestBuiltinRoleTemplateThroughBotOps 守住模型侧 bot_add(template=...) 也会安装技能。
func TestBuiltinRoleTemplateThroughBotOps(t *testing.T) {
	a := templateApp(t)
	res, err := a.AddBotByOps(1, BotCreateInput{Template: BotRoleTester})
	if err != nil {
		t.Fatalf("bot_add 用内置模板失败: %v", err)
	}
	if res.Template != BotRoleTester {
		t.Fatalf("结果应回报模板 key,得到 %q", res.Template)
	}
	bot := a.BotByID(res.ID)
	if bot == nil || bot.Template != BotRoleTester || bot.Name != "测试" {
		t.Fatalf("新测试机器人资料不对: %+v", bot)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(bot.ID), SkillQualityAssurance, "SKILL.md")); err != nil {
		t.Fatalf("bot_add 应安装配套技能: %v", err)
	}
}

// TestEnsureTemplateSkillsBackfillsExistingBot 守住旧版本创建的角色机器人：
// 升级后启动补齐新技能，但已经存在的技能不覆盖。
func TestEnsureTemplateSkillsBackfillsExistingBot(t *testing.T) {
	a := roleTemplateTestApp(t)
	b, _, err := a.applyTemplate(Bot{Workspace: t.TempDir()}, BotRoleProgrammer)
	if err != nil {
		t.Fatal(err)
	}
	b.Name = "老程序员"
	bot, err := a.AddBot(b)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟旧版本：只保留一个技能，并模拟用户改过它的内容。
	kept := filepath.Join(a.BotSkillDir(bot.ID), SkillSoftwareImplementation, "SKILL.md")
	if err := os.WriteFile(kept, []byte("---\nname: 我的版本\ndescription: 自定义\n---\n用户修改\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{SkillCodebaseNavigation, SkillDebuggingRootCause, SkillCodeReview} {
		if err := os.RemoveAll(filepath.Join(a.BotSkillDir(bot.ID), id)); err != nil {
			t.Fatal(err)
		}
	}
	a.ensureTemplateSkills()
	skills := a.SkillsForBot(bot)
	if len(skills) != 4 {
		t.Fatalf("启动补齐后应有 4 个角色技能，实际 %d: %+v", len(skills), skills)
	}
	raw, err := os.ReadFile(kept)
	if err != nil || !strings.Contains(string(raw), "用户修改") {
		t.Fatalf("已有技能不应被覆盖: %v", err)
	}
}

// TestBuiltinTeamTemplatesValid 守住项目组模板引用的角色都存在且只有一个 leader。
func TestBuiltinTeamTemplatesValid(t *testing.T) {
	for _, tt := range BuiltinTeamTemplates() {
		if tt.Key == "" || tt.Name == "" || tt.Description == "" || len(tt.Roles) == 0 || len(tt.Roles) > MaxTeamMembers {
			t.Fatalf("项目组模板资料不完整: %+v", tt)
		}
		leaders := 0
		for _, role := range tt.Roles {
			if role.Leader {
				leaders++
			}
			tpl := (&App{}).BotTemplateByKey(role.Template)
			if tpl == nil || !tpl.Builtin {
				t.Fatalf("项目组模板 %q 引用了未知角色 %q", tt.Key, role.Template)
			}
		}
		if leaders != 1 {
			t.Fatalf("项目组模板 %q 应有唯一 leader,实际 %d", tt.Key, leaders)
		}
	}
}

// TestCreateTeamFromTemplate 守住一键建组：全部角色创建、项目经理为 leader、每人带技能。
func TestCreateTeamFromTemplate(t *testing.T) {
	a := roleTemplateTestApp(t)
	ws := t.TempDir()
	team, err := a.CreateTeamFromTemplate(TeamTemplateSoftwareDelivery, TeamInput{Name: "交付组", Workspace: ws})
	if err != nil {
		t.Fatalf("按模板建组失败: %v", err)
	}
	if len(team.Members) != 5 || len(a.Bots) != 5 {
		t.Fatalf("软件交付组应有 5 个成员/5 个机器人,成员 %d 机器人 %d", len(team.Members), len(a.Bots))
	}
	leader := a.BotByID(team.LeaderID)
	if leader == nil || leader.Template != BotRoleProjectManager {
		t.Fatalf("leader 应是项目经理模板: %+v", leader)
	}
	roles := map[string]bool{}
	for _, m := range team.Members {
		b := a.BotByID(m.BotID)
		if b == nil || b.TeamID != team.ID || b.Template == "" {
			t.Fatalf("成员记录不完整: %+v", b)
		}
		roles[b.Template] = true
		if len(a.SkillsForBot(b)) == 0 {
			t.Fatalf("成员 %s 没装上角色技能", b.Name)
		}
	}
	if len(roles) != 5 {
		t.Fatalf("五种角色都应出现: %v", roles)
	}
	s := a.OpenTeamChat(team.ID)
	if s == nil {
		t.Fatal("模板建组后应能打开 leader 会话")
	}
	pm := a.TeamPreambleFor(s.ID)
	if !strings.Contains(pm, "说明：产品经理先澄清需求") {
		t.Fatalf("项目组描述应进入团队前置说明:\n%s", pm)
	}
}

// TestCreateTeamFromTemplateReusesBotsAndNames 守住同模板空闲机器人复用；再次建组时新机器人名字自动去重。
func TestCreateTeamFromTemplateReusesBotsAndNames(t *testing.T) {
	a := roleTemplateTestApp(t)
	ws := t.TempDir()
	b, _, err := a.applyTemplate(Bot{Workspace: ws}, BotRoleProductManager)
	if err != nil {
		t.Fatal(err)
	}
	b.Name = "小产"
	existing, err := a.AddBot(b)
	if err != nil {
		t.Fatal(err)
	}
	team, err := a.CreateTeamFromTemplate(TeamTemplateSoftwareDelivery, TeamInput{Name: "交付组", Workspace: ws})
	if err != nil {
		t.Fatalf("模板建组失败: %v", err)
	}
	if !team.HasMember(existing.ID) || len(a.Bots) != 5 {
		t.Fatalf("应复用已有产品经理并补齐其余角色: bots=%d", len(a.Bots))
	}
	// 换一个基准工作区，第二个组不能再复用已在组里的机器人，名字也不能撞车。
	team2, err := a.CreateTeamFromTemplate(TeamTemplateLeanDelivery, TeamInput{Name: "精简组", Workspace: t.TempDir()})
	if err != nil {
		t.Fatalf("第二个模板组失败: %v", err)
	}
	if len(team2.Members) != 3 || len(a.Bots) != 8 {
		t.Fatalf("精简组应有 3 个新成员: 成员 %d 机器人 %d", len(team2.Members), len(a.Bots))
	}
	seen := map[string]bool{}
	for _, bot := range a.Bots {
		key := strings.ToLower(bot.Name)
		if seen[key] {
			t.Fatalf("机器人名重复: %q", bot.Name)
		}
		seen[key] = true
	}
}

// TestCreateTeamMemberFromRoleTemplate 守住团队页「新建组员」也带技能；
// 空组的第一个成员照样自动成为 leader。
func TestCreateTeamMemberFromRoleTemplate(t *testing.T) {
	a := roleTemplateTestApp(t)
	team, err := a.CreateTeam(TeamInput{Name: "空组", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := a.applyTemplate(Bot{Workspace: team.Workspace}, BotRoleProjectManager)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := a.CreateTeamMember(team.ID, b)
	if err != nil {
		t.Fatalf("按角色模板新建组员失败: %v", err)
	}
	if team.LeaderID != bot.ID || bot.Template != BotRoleProjectManager || bot.TeamID != team.ID {
		t.Fatalf("新组员应自动成为 leader 且记住模板: team=%+v bot=%+v", team, bot)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(bot.ID), SkillProjectDelivery, "SKILL.md")); err != nil {
		t.Fatalf("新建组员应安装配套技能: %v", err)
	}
}

// TestCreateTeamFromTemplateRollsBack 守住建组失败不留下一批半成品机器人。
func TestCreateTeamFromTemplateRollsBack(t *testing.T) {
	a := roleTemplateTestApp(t)
	ws := t.TempDir()
	if _, err := a.CreateTeam(TeamInput{Name: "同名组", Workspace: ws}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateTeamFromTemplate(TeamTemplateLeanDelivery, TeamInput{Name: "同名组", Workspace: t.TempDir()}); err == nil {
		t.Fatal("重名项目组应失败")
	}
	if len(a.Bots) != 0 {
		t.Fatalf("失败的模板建组不应留下机器人: %+v", a.Bots)
	}
	if entries, err := os.ReadDir(filepath.Join(a.HomeRoot(), "bots")); err == nil && len(entries) != 0 {
		t.Fatalf("失败后不应留下机器人家目录: %v", entries)
	}
}
