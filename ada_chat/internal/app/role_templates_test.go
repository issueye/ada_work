package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// roleTemplateTestApp 是角色模板测试用的空工作台，带隔离的 state/config。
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
	if len(all) != 21 {
		t.Fatalf("应有 21 个互不重复的角色技能,实际 %d", len(all))
	}
	for _, tpl := range list {
		if a := (&App{}).BotTemplateByKey(tpl.Key); a == nil {
			t.Fatalf("按键找不到内置模板 %q", tpl.Key)
		}
	}
}

// TestLeaderOrchestrationSkillForAnyLeader 守住编排技能不绑定项目经理模板：
// 任意机器人成为 leader 都要装上它，换 leader 后新 leader 也要有；已有用户修改不覆盖。
func TestLeaderOrchestrationSkillForAnyLeader(t *testing.T) {
	a := roleTemplateTestApp(t)
	a.Bots = []*Bot{
		{ID: 1, Name: "甲", Workspace: t.TempDir()},
		{ID: 2, Name: "乙", Workspace: t.TempDir()},
	}
	_, err := a.SetOrchestration(1, OrchInput{Workspace: t.TempDir(), Members: []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	check := func(botID int) {
		t.Helper()
		path := filepath.Join(a.BotSkillDir(botID), SkillLeaderOrchestration, "SKILL.md")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("leader %d 未装上职责技能: %v", botID, err)
		}
		text := string(raw)
		for _, want := range []string{"编排 Leader", "绝不能做", "bot_task_assign", "botId", "绝不能做"} {
			if !strings.Contains(text, want) {
				t.Fatalf("职责技能缺少边界 %q:\n%s", want, text)
			}
		}
	}
	check(1)
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(2), SkillLeaderOrchestration)); err == nil {
		t.Fatal("普通成员不应得到 leader 职责技能")
	}
	if _, err := a.SetOrchestration(2, OrchInput{Workspace: t.TempDir(), Members: []int{1}}); err != nil {
		t.Fatal(err)
	}
	check(2)
	// 用户改过的同名技能不能被强制安装覆盖。
	custom := filepath.Join(a.BotSkillDir(2), SkillLeaderOrchestration, "SKILL.md")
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
	if len(skills) != 5 {
		t.Fatalf("启动补齐后应有 5 个角色技能，实际 %d: %+v", len(skills), skills)
	}
	raw, err := os.ReadFile(kept)
	if err != nil || !strings.Contains(string(raw), "用户修改") {
		t.Fatalf("已有技能不应被覆盖: %v", err)
	}
}

// TestCreateOrchMemberFromRoleTemplate 守住团队页「新建组员」也带技能；
// 空组的第一个成员照样自动成为 leader。
func TestCreateOrchMemberFromRoleTemplate(t *testing.T) {
	a := roleTemplateTestApp(t)
	leader, err := a.AddBot(Bot{Name: "leader", Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	orch, err := a.SetOrchestration(leader.ID, OrchInput{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := a.applyTemplate(Bot{Workspace: orch.Workspace}, BotRoleProjectManager)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := a.CreateOrchMember(orch.LeaderID, b)
	if err != nil {
		t.Fatalf("按角色模板新建组员失败: %v", err)
	}
	if bot.Template != BotRoleProjectManager || !orch.HasMember(bot.ID) {
		t.Fatalf("新成员应进名单且记住模板: orch=%+v bot=%+v", orch, bot)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(bot.ID), SkillLeaderOrchestration, "SKILL.md")); err != nil {
		t.Fatalf("新建组员应安装配套技能: %v", err)
	}
}

// TestBuiltinTemplatesCarryToolDiscipline 批 L:每个内置模板出口都带工具纪律段。
func TestBuiltinTemplatesCarryToolDiscipline(t *testing.T) {
	for _, tpl := range BuiltinBotTemplates() {
		for _, want := range []string{"工具纪律", "plan_set", "acceptance", "evidence", "path/old/new", "subagent", "SOUL.md", "探索前先 plan_set", "先 plan_update 同步", "startLine", "假设清单", "限 10 步", "先复现", "派发前最多 2 个只读工具摸现状", "探索本身就是子代理的活"} {
			if !strings.Contains(tpl.Instruction, want) {
				t.Fatalf("%s 模板缺纪律要点 %q", tpl.Name, want)
			}
		}
		byKey := (&App{}).BotTemplateByKey(tpl.Key)
		if byKey == nil || !strings.Contains(byKey.Instruction, "工具纪律") {
			t.Fatalf("%s 按 key 出口缺纪律段", tpl.Name)
		}
	}
	for _, tpl := range (&App{}).BotTemplates() {
		if tpl.Builtin && !strings.Contains(tpl.Instruction, "工具纪律") {
			t.Fatalf("%s 列表出口缺纪律段", tpl.Name)
		}
	}
}

// TestProgrammerCarriesMygoPitfallsSkill 批 T:程序员模板带 mygo 已知坑
// 技能,技能正文标注证据来源与待验证,不编造未核实 API。
func TestProgrammerCarriesMygoPitfallsSkill(t *testing.T) {
	tpl := (&App{}).BotTemplateByKey(BotRoleProgrammer)
	if tpl == nil {
		t.Fatal("程序员模板不存在")
	}
	found := false
	for _, id := range tpl.Skills {
		if id == SkillMygoDesktopPitfalls {
			found = true
		}
	}
	if !found {
		t.Fatalf("程序员模板应带 %s 技能: %v", SkillMygoDesktopPitfalls, tpl.Skills)
	}
	raw, err := roleSkillFiles.ReadFile("role_skills/" + SkillMygoDesktopPitfalls + "/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"证据来源", "ada_chat/docs/tray.md", "OnBeforeQuit", "OnQuitCanceled", "NewFlyout", "待验证", "不要猜"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("mygo 已知坑技能缺 %q", want)
		}
	}
	raw, err = roleSkillFiles.ReadFile("role_skills/" + SkillDebuggingRootCause + "/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"假设清单", "限 10", "investigate", "plan_update", "先加日志"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("调试技能缺定位方法论 %q", want)
		}
	}
}
