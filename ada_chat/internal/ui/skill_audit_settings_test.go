package ui

// 设置页「技能自检」:开关、周期、只报告保存进偏好,并立即重启扫描循环;
// 「立即自检」按眼前表单值跑一次。

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// createStockSkillUI 造存量回顾技能(生成侧门禁批 C 上线前已落盘的
// 近重复):先以 user 来源建绕过门禁,再把边车来源改回 retrospect。
func createStockSkillUI(a *app.App, in app.SkillCreateInput) (app.SkillCreateResult, error) {
	origin := in.Origin
	in.Origin = app.SkillOriginUser
	res, err := a.CreateSkill(in)
	if err != nil || origin == "" || origin == app.SkillOriginUser {
		return res, err
	}
	for _, path := range res.Written {
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return res, rerr
		}
		dir := filepath.Dir(path)
		meta, _, _ := app.ReadSkillMeta(dir)
		meta.Origin = origin
		meta.ContentHash = app.SkillContentHash(string(raw))
		if werr := app.WriteSkillMeta(dir, meta); werr != nil {
			return res, werr
		}
	}
	a.InvalidateSkills()
	return res, nil
}

func shotSettings(t *testing.T, tt *hostui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ADA_CHAT_SHOT_DIR")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsSkillAuditFieldsSave(t *testing.T) {
	u, a, _ := settingsApp(t)
	u.settingsTab = settingsTabSkillAudit
	u.onboardActive = false
	tt := hostui.NewTester(u.Root(), 980, 880)
	tt.Frame()
	for _, want := range []string{"技能自检", "定期自检", "检查周期(小时)", "只报告", "合并后润色", "立即自检"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("技能自检页缺少 %q: %v", want, tt.Texts())
		}
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	// 自检状态整行堆叠:标题不能被内容压成一字宽竖排。
	if r, ok := tt.Find("自检状态"); !ok || r.W < 40 {
		t.Fatalf("自检状态标题几何异常: ok=%v rect=%+v", ok, r)
	}
	shotSettings(t, tt, "settings-skill-audit.png")
	u.skillAuditOnDraft = false
	u.skillAuditHoursDraft = "24"
	u.skillAuditPolishOnDraft = false
	u.settings.Values.SkillAuditDryRun = true
	tt.Frame() // 重画后标题栏才会从「返回对话」切换为「保存并返回」。
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if u.settingsPageOpen {
		t.Fatal("保存成功后设置页应关闭")
	}
	if !a.Prefs.SkillAuditOff || a.Prefs.SkillAuditIntervalHours != 24 ||
		!a.Prefs.SkillAuditDryRun || !a.Prefs.SkillAuditPolishOff {
		t.Fatalf("技能自检偏好没有保存: %+v", a.Prefs)
	}
	cfg := a.SkillAuditConfig()
	if cfg.Enabled || cfg.Interval != 24*time.Hour || cfg.Apply || cfg.Polish {
		t.Fatalf("保存后配置应按新偏好: %+v", cfg)
	}
}

func TestSettingsSkillAuditRejectsBadHours(t *testing.T) {
	u, _, _ := settingsApp(t)
	u.settingsTab = settingsTabSkillAudit
	u.skillAuditHoursDraft = "0"
	tt := hostui.NewTester(u.Root(), 980, 880)
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if !u.settingsPageOpen {
		t.Fatal("非法周期应保持弹窗打开")
	}
	if !tt.HasText("填 1–8760 的整数") {
		t.Fatalf("应在周期字段上报错: %v", tt.Texts())
	}
}

func TestSettingsSkillAuditRunNow(t *testing.T) {
	u, a, dir := settingsApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "甲", Workspace: filepath.Join(dir, "ws"), State: app.BotRunning}}
	a.Sessions = []*app.Session{{ID: 1, Title: "会话", BotID: 1}}
	a.ActiveID = 1
	a.Prefs.HomeRoot = filepath.Join(dir, "home")
	body := "## 步骤\n1. 先看日志。\n2. 再看指标。"
	for _, id := range []string{"dup-a", "dup-b"} {
		path, err := createStockSkillUI(a, app.SkillCreateInput{
			Name: "登录排查", ID: id, Description: "自检测试", Body: body,
			Origin: app.SkillOriginRetrospect, Scope: app.SkillScopeBot, BotID: 1,
		})
		if err != nil || len(path.Written) != 1 {
			t.Fatalf("创建技能 %s 失败: %v %+v", id, err, path)
		}
	}
	u.settingsTab = settingsTabSkillAudit
	tt := hostui.NewTester(u.Root(), 980, 880)
	tt.Frame()
	if err := tt.Click("立即自检"); err != nil {
		t.Fatalf("点立即自检失败: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !tt.HasText("自检完成") && time.Now().Before(deadline) {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("自检完成") {
		t.Fatalf("应立即提示自检完成: %v", tt.Texts())
	}
	if report, ok := a.SkillAuditLastReport(1); !ok || report.BotID != 1 || len(report.Actions) != 1 {
		t.Fatalf("应立即写报告并处理重复: ok=%v report=%+v", ok, report)
	}
}
