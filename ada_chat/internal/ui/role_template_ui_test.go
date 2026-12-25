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
	uiShot(t, tt, "bot-role-templates.png")
	if _, ok := tt.Find("角色模板"); !ok {
		t.Fatal("新建机器人表单应有「角色模板」区")
	}
	if _, ok := tt.Find("使用角色模板 项目经理"); !ok {
		t.Fatal("应显示项目经理角色卡")
	}
	if err := tt.Click("使用角色模板 项目经理"); err != nil {
		t.Fatalf("点角色模板失败: %v", err)
	}
	tt.Frame()
	uiShot(t, tt, "bot-role-template-selected.png")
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
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(bot.ID), app.SkillLeaderOrchestration, "SKILL.md")); err != nil {
		t.Fatalf("创建后应装上角色技能: %v", err)
	}
}
