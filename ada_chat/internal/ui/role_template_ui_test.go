package ui

import (
	"os"
	"path/filepath"
	"testing"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// TestBotDialogRoleTemplateQuickCreate 守住新建机器人的一键角色卡：
// 点角色卡会填资料、给唯一默认名；创建后配套技能真的装进该机器人的家目录。
func TestBotDialogRoleTemplateQuickCreate(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	a := &app.App{Workspace: ws}
	a.Prefs.Onboarded = true
	a.Engine = &restartCountingEngine{}
	u := New(a)
	u.openBotDialog()
	tt := mui.NewTester(u.Root, 1000, 820)
	tt.Frame()
	dialogFrame(tt)
	teamShot(t, tt, "bot-role-templates.png")
	if _, ok := tt.Find("角色模板（点一下快速填入）"); !ok {
		t.Fatal("新建机器人表单应有「角色模板」区")
	}
	if _, ok := tt.Find("使用角色模板 项目经理"); !ok {
		t.Fatal("应显示项目经理角色卡")
	}
	if err := tt.Click("使用角色模板 项目经理"); err != nil {
		t.Fatalf("点角色模板失败: %v", err)
	}
	tt.Frame()
	teamShot(t, tt, "bot-role-template-selected.png")
	if u.botDraft.Template != app.BotRoleProjectManager {
		t.Fatalf("草稿应记住模板 key,得到 %q", u.botDraft.Template)
	}
	if u.botDraft.Name != "项目经理" || u.botDraft.Instruction == "" {
		t.Fatalf("角色卡的默认名/提示词没有填入: %+v", u.botDraft)
	}
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("点创建失败: %v", err)
	}
	dialogFrame(tt)
	if len(a.Bots) != 1 {
		t.Fatalf("应创建 1 个机器人,实际 %d", len(a.Bots))
	}
	bot := a.Bots[0]
	if bot.Template != app.BotRoleProjectManager || bot.Name != "项目经理" {
		t.Fatalf("机器人应记录角色模板: %+v", bot)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(bot.ID), app.SkillProjectDelivery, "SKILL.md")); err != nil {
		t.Fatalf("创建后应装上角色技能: %v", err)
	}
}

// TestTeamDialogTemplateQuickCreate 守住新建项目组的一键模板：选模板后创建整组角色并带技能。
func TestTeamDialogTemplateQuickCreate(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	a := &app.App{Workspace: ws}
	a.Prefs.Onboarded = true
	a.Engine = &restartCountingEngine{}
	u := New(a)
	u.openTeamDialog(nil)
	tt := mui.NewTester(u.Root, 1000, 820)
	tt.Frame()
	dialogFrame(tt)
	teamShot(t, tt, "team-template-picker.png")
	if _, ok := tt.Find("从模板开始"); !ok {
		t.Fatal("新建项目组对话框应有模板入口")
	}
	if _, ok := tt.Find("使用项目组模板 软件交付组"); !ok {
		t.Fatal("应显示软件交付组模板")
	}
	if err := tt.Click("使用项目组模板 软件交付组"); err != nil {
		t.Fatalf("点项目组模板失败: %v", err)
	}
	tt.Frame()
	teamShot(t, tt, "team-template-selected.png")
	if u.teamTemplateKey != app.TeamTemplateSoftwareDelivery {
		t.Fatalf("应选中项目组模板,得到 %q", u.teamTemplateKey)
	}
	if u.teamDraftName != "软件交付组" {
		t.Fatalf("模板应填默认名称,得到 %q", u.teamDraftName)
	}
	if _, ok := tt.Find("模板组员：产品经理、项目经理（leader）、研究员、程序员、测试"); !ok {
		t.Fatalf("应预览模板组员: %v", tt.Texts())
	}
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("点创建失败: %v", err)
	}
	dialogFrame(tt)
	if len(a.Teams) != 1 {
		t.Fatalf("应创建 1 个项目组,实际 %d", len(a.Teams))
	}
	team := a.Teams[0]
	if len(team.Members) != 5 || len(a.Bots) != 5 {
		t.Fatalf("模板应创建 5 个角色: 成员 %d 机器人 %d", len(team.Members), len(a.Bots))
	}
	if leader := a.BotByID(team.LeaderID); leader == nil || leader.Template != app.BotRoleProjectManager {
		t.Fatalf("应由项目经理担任 leader: %+v", leader)
	}
	for _, b := range a.Bots {
		if b.Template == "" || len(a.SkillsForBot(b)) == 0 {
			t.Fatalf("模板组员应有来源和技能: %+v", b)
		}
	}
}
