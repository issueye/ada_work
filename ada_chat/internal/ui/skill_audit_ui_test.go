package ui_test

// 技能自检的界面入口:能力栏显示来源/使用次数/锁定,自检对话框能立即跑、
// 恢复归档,并能两段式彻底删除归档。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func auditUIApp(t *testing.T) (*app.App, *hostui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 860)
	tt.Frame()
	expandCaps(t, tt)
	clickCapsTab(t, tt, "技能")
	return a, tt
}

func writeAuditUISkill(t *testing.T, a *app.App, id, name, origin string, body string, meta app.SkillMeta) {
	t.Helper()
	dir := filepath.Join(a.BotSkillDir(1), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := "---\nname: " + name + "\ndescription: 自检测试\n---\n\n" + body
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	meta.Origin = origin
	meta.ContentHash = app.SkillContentHash(raw)
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = time.Now()
	}
	if err := app.WriteSkillMeta(dir, meta); err != nil {
		t.Fatal(err)
	}
}

// TestCapsSkillShowsOriginUsageAndLock 守住能力栏里的来源、使用次数与锁定动作:
// 用户要能一眼看出一个技能是回顾生成的、用过几次,并手动锁定它。
func TestCapsSkillShowsOriginUsageAndLock(t *testing.T) {
	a, tt := auditUIApp(t)
	writeAuditUISkill(t, a, "from-retro", "回顾生成的技能", app.SkillOriginRetrospect,
		"## 步骤\n1. 先看日志。\n2. 再看指标。", app.SkillMeta{UsageCount: 3})
	a.InvalidateSkills()
	tt.Frame()

	if !tt.HasText("回顾") || !tt.HasText("用过 3 次") {
		t.Fatalf("技能条目应显示来源与使用次数: %v", tt.Texts())
	}
	shot(t, tt, "caps-skill-meta.png")
	if err := tt.Click("锁定技能 回顾生成的技能（锁定后自检不会自动合并或归档）"); err != nil {
		t.Fatalf("点锁定失败: %v", err)
	}
	tt.Frame()
	meta, found, err := app.ReadSkillMeta(filepath.Join(a.BotSkillDir(1), "from-retro"))
	if err != nil || !found || !meta.Locked {
		t.Fatalf("锁定后边车应为 locked: found=%v meta=%+v err=%v", found, meta, err)
	}
	if !tt.HasText("解锁技能 回顾生成的技能（已锁定）") {
		t.Fatalf("锁定后应出现解锁动作: %v", tt.Texts())
	}
	if err := tt.Click("解锁技能 回顾生成的技能（已锁定）"); err != nil {
		t.Fatalf("点解锁失败: %v", err)
	}
	tt.Frame()
	meta, _, _ = app.ReadSkillMeta(filepath.Join(a.BotSkillDir(1), "from-retro"))
	if meta.Locked {
		t.Fatal("解锁后边车不应再 locked")
	}
}

// TestSkillAuditDialogRunAndRestore 守住对话框的完整回路:
// 打开 → 立即自检 → 报告与归档出现 → 恢复归档。
func TestSkillAuditDialogRunAndRestore(t *testing.T) {
	a, tt := auditUIApp(t)
	body := "## 步骤\n1. 先区分 4xx 与 5xx。\n2. 在网关和应用各取一条日志。\n3. 补一个回归测试。"
	writeAuditUISkill(t, a, "dup-a", "登录排查", app.SkillOriginRetrospect, body, app.SkillMeta{})
	writeAuditUISkill(t, a, "dup-b", "登录排查", app.SkillOriginRetrospect, body, app.SkillMeta{})
	a.InvalidateSkills()
	tt.Frame()

	if err := tt.Click("技能自检"); err != nil {
		t.Fatalf("打开技能自检失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("立即自检") || !tt.HasText("归档区 0") {
		t.Fatalf("自检对话框内容不全: %v", tt.Texts())
	}
	shot(t, tt, "skill-audit-empty.png")
	if err := tt.Click("立即自检"); err != nil {
		t.Fatalf("点立即自检失败: %v", err)
	}
	// 自检在后台 goroutine 跑,全量套件 CPU 紧张时 300ms
	// 虚拟时间不够它落地,有界等真实完成再断言。
	for i := 0; i < 100 && !tt.HasText("自检完成"); i++ {
		time.Sleep(20 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("自检完成") {
		t.Fatalf("应提示自检完成: %v", tt.Texts())
	}
	if !tt.HasText("本次处理") || !tt.HasText("归档区 1") {
		t.Fatalf("报告应显示处理动作与归档: %v", tt.Texts())
	}
	shot(t, tt, "skill-audit-report.png")
	if err := tt.Click("恢复"); err != nil {
		t.Fatalf("点恢复失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("技能已恢复") {
		t.Fatalf("恢复后应提示: %v", tt.Texts())
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), "dup-b", "SKILL.md")); err != nil {
		t.Fatalf("恢复后 dup-b 应回到现役目录: %v", err)
	}
	if got := a.SkillAuditArchives(1); len(got) != 0 {
		t.Fatalf("恢复后归档区应为空: %+v", got)
	}
}

// TestSkillAuditDialogDeletesArchiveInTwoSteps 守住彻底删除:第一下只展开确认,
// 第二下才删,避免误点把可恢复的归档直接丢掉。
func TestSkillAuditDialogDeletesArchiveInTwoSteps(t *testing.T) {
	a, tt := auditUIApp(t)
	name := "old-" + time.Now().Format("20060102T150405")
	dir := filepath.Join(a.BotSkillDir(1), ".archive", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: 旧技能\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("技能自检"); err != nil {
		t.Fatalf("打开技能自检失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("旧技能") || !tt.HasText("归档区 1") {
		t.Fatalf("应列出归档: %v", tt.Texts())
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("点删除失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("第一下不应真的删除: %v", err)
	}
	if !tt.HasText("确认删除") {
		t.Fatalf("第一下应展开确认按钮: %v", tt.Texts())
	}
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("点确认删除失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("确认后应彻底删除: %v", err)
	}
	if !tt.HasText("归档已删除") {
		t.Fatalf("删除后应提示: %v", tt.Texts())
	}
}
