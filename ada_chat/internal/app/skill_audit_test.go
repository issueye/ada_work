package app

// 技能自检第一刀:来源边车、盘点与 dry-run 报告。只验证「报告正确、不误伤用户技能」。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const auditBody = "## 步骤\n1. 先区分 4xx 与 5xx：4xx 多为参数或权限，5xx 看服务端日志与依赖。" +
	"\n2. 在网关、应用、认证三处各取一条同一请求的日志，确认错误码在哪一层被改写。" +
	"\n3. 对照接口契约检查默认分支与异常分支是否都返回同一套错误码，避免框架默认页盖住业务错误。" +
	"\n4. 补一个同时覆盖 4xxx 与 5xxx 的回归测试，并更新文档里的错误码表与排查入口。"

func auditApp(t *testing.T) (*App, *Bot) {
	t.Helper()
	// 每个用例独立家目录:否则同进程里前一个用例的技能会串进来。
	a := &App{Bots: []*Bot{{ID: 1, Name: "甲", Workspace: t.TempDir()}}}
	a.Prefs.HomeRoot = t.TempDir()
	return a, a.Bots[0]
}

func createAuditSkill(t *testing.T, a *App, id, origin string) string {
	return createAuditSkillNamed(t, a, id, id, origin)
}

func createAuditSkillNamed(t *testing.T, a *App, id, name, origin string) string {
	t.Helper()
	res, err := a.CreateSkill(SkillCreateInput{
		Name: name, ID: id, Description: "遇到同类问题时按步骤排查", Body: auditBody,
		Origin: origin, Scope: SkillScopeBot, BotID: 1,
	})
	if err != nil {
		t.Fatalf("创建技能 %s 失败: %v", id, err)
	}
	if len(res.Written) != 1 {
		t.Fatalf("应写入 1 个技能: %+v", res)
	}
	return res.Written[0]
}

// TestCreateSkillWritesOriginMeta 守住来源边车:回顾/用户来源与内容指纹落盘。
func TestCreateSkillWritesOriginMeta(t *testing.T) {
	a, _ := auditApp(t)
	path := createAuditSkill(t, a, "login-check", SkillOriginRetrospect)
	dir := filepath.Dir(path)
	meta, found, err := ReadSkillMeta(dir)
	if err != nil || !found {
		t.Fatalf("应写入来源边车: found=%v err=%v", found, err)
	}
	if meta.Origin != SkillOriginRetrospect || meta.CreatedAt.IsZero() || meta.ContentHash == "" {
		t.Fatalf("边车字段不完整: %+v", meta)
	}
	data, _ := os.ReadFile(path)
	if !SkillMetaMatches(meta, SkillContentHash(string(data))) {
		t.Fatalf("边车指纹与文件不一致")
	}

	// 用户改过文件:指纹不匹配,自检应标记 edited。
	if err := os.WriteFile(path, append(data, []byte("\n用户补充了一句。\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, _ := readSkillAuditEntries(a.BotSkillDir(1), time.Now(), DefaultSkillAuditConfig())
	if len(entries) != 1 || !entries[0].Edited {
		t.Fatalf("改过的技能应标记 edited: %+v", entries)
	}
}

// TestSkillAuditExactDuplicate 守住完全相同技能的报告:Auto 只对回顾生成且未改动的组为真。
func TestSkillAuditExactDuplicate(t *testing.T) {
	a, _ := auditApp(t)
	// 名称也相同,SKILL.md 才会逐字节一致(仅目录 id 不同)。
	createAuditSkillNamed(t, a, "login-a", "登录排查", SkillOriginRetrospect)
	createAuditSkillNamed(t, a, "login-b", "登录排查", SkillOriginRetrospect)
	now := time.Now()
	report, err := scanSkillAudit(1, a.BotSkillDir(1), now, DefaultSkillAuditConfig())
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 2 || len(report.Findings) != 1 {
		t.Fatalf("应得 1 条完全重复报告: %+v", report)
	}
	f := report.Findings[0]
	if f.Kind != SkillAuditExactDuplicate || !f.Auto || len(f.IDs) != 2 {
		t.Fatalf("重复报告不对: %+v", f)
	}

	// 用户技能内容相同:组里只要有一个非回顾来源,Auto 必须为 false。
	createAuditSkillNamed(t, a, "login-user", "登录排查", SkillOriginUser)
	report, _ = scanSkillAudit(1, a.BotSkillDir(1), now, DefaultSkillAuditConfig())
	if got := findAuditFinding(report, SkillAuditExactDuplicate); got == nil || got.Auto {
		t.Fatalf("含用户技能的重复组不应自动处理: %+v", report.Findings)
	}
}

// TestSkillAuditNearDuplicate 守住近重复:正文相似度阈值内报告,但不完全相同。
func TestSkillAuditNearDuplicate(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "login-a", SkillOriginRetrospect)
	// 只改结尾一句,正文 shingle 相似度仍在阈值内。
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "login-b", ID: "login-b", Description: "遇到同类问题时按步骤排查",
		Body: auditBody + "\n4. 最后再检查一次错误码映射。", Origin: SkillOriginRetrospect,
		Scope: SkillScopeBot, BotID: 1,
	})
	if err != nil || len(res.Written) != 1 {
		t.Fatalf("创建近重复技能失败: %v %+v", err, res)
	}
	report, _ := scanSkillAudit(1, a.BotSkillDir(1), time.Now(), DefaultSkillAuditConfig())
	f := findAuditFinding(report, SkillAuditNearDuplicate)
	if f == nil || len(f.IDs) != 2 || !f.Auto {
		t.Fatalf("应报告可自动合并的近重复: %+v", report.Findings)
	}
	if f := findAuditFinding(report, SkillAuditExactDuplicate); f != nil {
		t.Fatalf("近重复不应被误报成完全相同: %+v", f)
	}
}

// TestSkillAuditStale 守住过期:回顾生成、未使用、未锁定、超过阈值的技能才自动过期。
func TestSkillAuditStale(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "old-skill", SkillOriginRetrospect)
	dir := filepath.Join(a.BotSkillDir(1), "old-skill")
	meta, _, _ := ReadSkillMeta(dir)
	meta.CreatedAt = time.Now().Add(-200 * 24 * time.Hour)
	meta.UsageCount = 0
	if err := WriteSkillMeta(dir, meta); err != nil {
		t.Fatal(err)
	}
	report, _ := scanSkillAudit(1, a.BotSkillDir(1), time.Now(), DefaultSkillAuditConfig())
	f := findAuditFinding(report, SkillAuditStale)
	if f == nil || !f.Auto || len(f.IDs) != 1 {
		t.Fatalf("应报告自动过期的技能: %+v", report.Findings)
	}
	// 用过一次就不再算过期。
	meta.UsageCount = 1
	if err := WriteSkillMeta(dir, meta); err != nil {
		t.Fatal(err)
	}
	report, _ = scanSkillAudit(1, a.BotSkillDir(1), time.Now(), DefaultSkillAuditConfig())
	if findAuditFinding(report, SkillAuditStale) != nil {
		t.Fatal("用过的技能不应算过期")
	}
}

// TestRunSkillAuditWritesReport 守住宿主循环入口:报告落到 data/ 下,不改技能文件。
func TestRunSkillAuditWritesReport(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "login-a", SkillOriginRetrospect)
	createAuditSkill(t, a, "login-b", SkillOriginRetrospect)
	path := filepath.Join(a.BotSkillDir(1), "login-a", "SKILL.md")
	before, _ := os.ReadFile(path)
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = false
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports) != 1 || reports[0].Total != 2 {
		t.Fatalf("应盘点 1 个机器人 2 个技能: %+v", reports)
	}
	reportPath := filepath.Join(a.BotHome(1), "data", "skill-audit.json")
	data, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("自检报告没落盘: %v", err)
	}
	var report SkillAuditReport
	if err := json.Unmarshal(data, &report); err != nil || report.Total != 2 {
		t.Fatalf("报告内容不对: %v %s", err, data)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Fatal("dry-run 不应改动技能文件")
	}
}

func findAuditFinding(report SkillAuditReport, kind string) *SkillAuditFinding {
	for i := range report.Findings {
		if report.Findings[i].Kind == kind {
			return &report.Findings[i]
		}
	}
	return nil
}

// 长正文确保 shingle 有意义;这里只做长度检查,避免将来缩短测试夹具时静默失效。
func TestAuditBodyLongEnough(t *testing.T) {
	if len([]rune(auditBody)) < 120 || !strings.Contains(auditBody, "步骤") {
		t.Fatal("测试正文应足够长且包含步骤")
	}
}

// TestSkillAuditAppliesExactDuplicate 守住执行器:完全相同的组保留一个,其余归档;
// 报告记录 action 与归档名。
func TestSkillAuditAppliesExactDuplicate(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkillNamed(t, a, "dup-a", "登录排查", SkillOriginRetrospect)
	createAuditSkillNamed(t, a, "dup-b", "登录排查", SkillOriginRetrospect)
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports) != 1 || len(reports[0].Actions) != 1 {
		t.Fatalf("应执行 1 个归档动作: %+v", reports)
	}
	act := reports[0].Actions[0]
	if act.Kind != "archive" || act.ID != "dup-b" || act.Kept != "dup-a" || act.Archive == "" {
		t.Fatalf("归档动作不对: %+v", act)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), "dup-a", "SKILL.md")); err != nil {
		t.Fatalf("保留者应还在: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), "dup-b", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatal("重复技能应已移出目录")
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), ".archive", act.Archive, "SKILL.md")); err != nil {
		t.Fatalf("归档目录应包含 SKILL.md: %v", err)
	}

	// 恢复:归档移回现役目录,目标已存在时拒绝。
	if err := a.RestoreSkillArchive(1, "dup-b", act.Archive); err != nil {
		t.Fatalf("恢复失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), "dup-b", "SKILL.md")); err != nil {
		t.Fatalf("恢复后技能应存在: %v", err)
	}
	if err := a.RestoreSkillArchive(1, "dup-b", act.Archive); err == nil {
		t.Fatal("目标已存在时应拒绝恢复")
	}
}

// TestSkillAuditAppliesStaleAndPurge 守住过期归档与归档保留期清理。
func TestSkillAuditAppliesStaleAndPurge(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "old-skill", SkillOriginRetrospect)
	dir := filepath.Join(a.BotSkillDir(1), "old-skill")
	meta, _, _ := ReadSkillMeta(dir)
	meta.CreatedAt = time.Now().Add(-200 * 24 * time.Hour)
	if err := WriteSkillMeta(dir, meta); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if got := findAuditAction(reports[0], "archive"); got == nil || got.ID != "old-skill" {
		t.Fatalf("过期技能应被归档: %+v", reports[0])
	}
	// 造一个早已超期的归档,下一次盘点应被彻底删除。
	staleArchive := "old-20200101T000000"
	if err := os.MkdirAll(filepath.Join(a.BotSkillDir(1), ".archive", staleArchive), 0o755); err != nil {
		t.Fatal(err)
	}
	a.RunSkillAuditOnce(time.Now(), cfg)
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), ".archive", staleArchive)); !os.IsNotExist(err) {
		t.Fatal("超期归档应被清理")
	}
}

// TestSkillAuditProtectedNotApplied 守住用户技能:相同内容也不自动归档。
func TestSkillAuditProtectedNotApplied(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkillNamed(t, a, "user-a", "用户技能", SkillOriginUser)
	createAuditSkillNamed(t, a, "user-b", "用户技能", SkillOriginUser)
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports[0].Actions) != 0 {
		t.Fatalf("用户技能不应被自动处理: %+v", reports[0].Actions)
	}
	for _, id := range []string{"user-a", "user-b"} {
		if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), id, "SKILL.md")); err != nil {
			t.Fatalf("用户技能 %s 不应被移走: %v", id, err)
		}
	}
}

// TestSkillAuditMergesNearDuplicate 守住近重复合并:保留者吸收源技能独有步骤,
// 源技能归档,合并结果不丢内容。
func TestSkillAuditMergesNearDuplicate(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "login-a", SkillOriginRetrospect)
	res, err := a.CreateSkill(SkillCreateInput{
		Name: "login-b", ID: "login-b", Description: "遇到同类问题时按步骤排查",
		Body: auditBody + "\n5. 最后再检查一次错误码映射。", Origin: SkillOriginRetrospect,
		Scope: SkillScopeBot, BotID: 1,
	})
	if err != nil || len(res.Written) != 1 {
		t.Fatalf("创建近重复技能失败: %v %+v", err, res)
	}
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports) != 1 || len(reports[0].Actions) != 1 {
		t.Fatalf("应执行 1 个合并动作: %+v", reports)
	}
	act := reports[0].Actions[0]
	if act.Kind != "merge" || act.Kept != "login-a" || act.ID != "login-b" || act.Archive == "" {
		t.Fatalf("合并动作不对: %+v", act)
	}
	kept, _ := os.ReadFile(filepath.Join(a.BotSkillDir(1), "login-a", "SKILL.md"))
	if !strings.Contains(string(kept), "最后再检查一次错误码映射") {
		t.Fatalf("合并结果没包含源技能独有步骤:\n%s", kept)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), "login-b")); !os.IsNotExist(err) {
		t.Fatal("源技能应已移出目录")
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), ".archive", act.Archive, "SKILL.md")); err != nil {
		t.Fatalf("源技能应归档: %v", err)
	}
	// 合并后来源边车记录 mergedFrom,避免以后把它当新技能又合并一次。
	meta, _, _ := ReadSkillMeta(filepath.Join(a.BotSkillDir(1), "login-a"))
	if len(meta.MergedFrom) != 1 || meta.MergedFrom[0] != "login-b" {
		t.Fatalf("mergedFrom 未记录: %+v", meta)
	}
}

func findAuditAction(report SkillAuditReport, kind string) *SkillAuditAction {
	for i := range report.Actions {
		if report.Actions[i].Kind == kind {
			return &report.Actions[i]
		}
	}
	return nil
}

// TestSkillAuditConfigFromEnv 守住运行开关与保留期入口。
func TestSkillAuditConfigFromEnv(t *testing.T) {
	cfg := SkillAuditConfigFromEnv(func(k string) string {
		switch k {
		case "ADA_SKILL_AUDIT_APPLY":
			return "off"
		case "ADA_SKILL_AUDIT_RETENTION":
			return "1h"
		case "ADA_SKILL_AUDIT_INTERVAL":
			return "2h"
		}
		return ""
	})
	if cfg.Apply || cfg.ArchiveRetention != time.Hour || cfg.Interval != 2*time.Hour {
		t.Fatalf("环境变量没有生效: %+v", cfg)
	}
}
