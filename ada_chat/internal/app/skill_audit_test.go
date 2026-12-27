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

// createStockSkill 造「存量技能」:生成侧门禁(批 C)上线前回顾已落盘的
// 近重复技能,自检合并/归档正是处理这批存量。造数时先以 user 来源建
// (绕过生成门禁),再把边车来源改回目标值——最终落盘形态与存量一致。
func createStockSkill(a *App, in SkillCreateInput) (SkillCreateResult, error) {
	origin := in.Origin
	in.Origin = SkillOriginUser
	res, err := a.CreateSkill(in)
	if err != nil || origin == "" || origin == SkillOriginUser {
		return res, err
	}
	for _, path := range res.Written {
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return res, rerr
		}
		dir := filepath.Dir(path)
		meta, _, _ := ReadSkillMeta(dir)
		meta.Origin = origin
		meta.ContentHash = SkillContentHash(string(raw))
		if werr := WriteSkillMeta(dir, meta); werr != nil {
			return res, werr
		}
	}
	a.InvalidateSkills()
	return res, nil
}

func createAuditSkill(t *testing.T, a *App, id, origin string) string {
	return createAuditSkillNamed(t, a, id, id, origin)
}

func createAuditSkillNamed(t *testing.T, a *App, id, name, origin string) string {
	t.Helper()
	res, err := createStockSkill(a, SkillCreateInput{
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
	res, err := createStockSkill(a, SkillCreateInput{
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
	res, err := createStockSkill(a, SkillCreateInput{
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

// TestSkillAuditKeepsMergedKeeperFromStale 守住合并与过期在同一轮的顺序:
// 近重复合并后,保留者不能被随后的 stale 发现归档,否则一个现役技能都不剩。
func TestSkillAuditKeepsMergedKeeperFromStale(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "keep-a", SkillOriginRetrospect)
	if _, err := createStockSkill(a, SkillCreateInput{
		Name: "keep-b", ID: "keep-b", Description: "遇到同类问题时按步骤排查",
		Body: auditBody + "\n5. 最后再检查一次错误码映射。", Origin: SkillOriginRetrospect,
		Scope: SkillScopeBot, BotID: 1,
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"keep-a", "keep-b"} {
		dir := filepath.Join(a.BotSkillDir(1), id)
		meta, _, _ := ReadSkillMeta(dir)
		meta.CreatedAt = time.Now().Add(-200 * 24 * time.Hour)
		if err := WriteSkillMeta(dir, meta); err != nil {
			t.Fatal(err)
		}
	}
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	for _, act := range reports[0].Actions {
		if act.Kind == "archive" && act.ID == "keep-a" {
			t.Fatalf("刚合并的保留者不应被归档: %+v", reports[0].Actions)
		}
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), "keep-a", "SKILL.md")); err != nil {
		t.Fatalf("保留者应仍在现役目录: %v", err)
	}
}

// TestMergeSkillContentPreservesLines 守住合并正文的行级语义:
// 数字前缀不同的两条步骤不能因为去掉前缀而碰撞;代码块必须原样保留。
func TestMergeSkillContentPreservesLines(t *testing.T) {
	keeper := "---\nname: a\n---\n\n1. 先看日志。\n"
	other := "---\nname: b\n---\n\n10 秒超时后重试。\n20 秒超时后重试。\n```bash\ngo test ./...\n```\n"
	merged, changed := mergeSkillContent(keeper, other, "b")
	if !changed {
		t.Fatal("应追加独有行")
	}
	for _, want := range []string{"10 秒超时后重试", "20 秒超时后重试", "```bash", "go test ./..."} {
		if !strings.Contains(merged, want) {
			t.Fatalf("合并结果缺少 %q:\n%s", want, merged)
		}
	}
	if strings.Contains(merged, "- ```bash") || strings.Contains(merged, "- 10 秒") {
		t.Fatalf("不应给正文行加列表前缀:\n%s", merged)
	}
}

// TestSkillAuditMergesChainWithoutLosingSteps 守住三个近重复连环合并:
// 同一轮里保留者会被第二次合并继续追加;必须刷新正文快照,否则后一次会覆盖前一次。
func TestSkillAuditMergesChainWithoutLosingSteps(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "chain-a", SkillOriginRetrospect)
	for _, s := range []struct{ id, step string }{
		{"chain-b", "5. 检查网关超时配置。"},
		{"chain-c", "6. 检查认证缓存过期时间。"},
	} {
		if _, err := createStockSkill(a, SkillCreateInput{
			Name: s.id, ID: s.id, Description: "遇到同类问题时按步骤排查",
			Body: auditBody + "\n" + s.step, Origin: SkillOriginRetrospect,
			Scope: SkillScopeBot, BotID: 1,
		}); err != nil {
			t.Fatalf("创建 %s 失败: %v", s.id, err)
		}
	}
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	cfg.Polish = false
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports) != 1 || len(reports[0].Actions) != 2 {
		t.Fatalf("三个近重复应执行两次合并: %+v", reports)
	}
	kept, _ := os.ReadFile(filepath.Join(a.BotSkillDir(1), "chain-a", "SKILL.md"))
	for _, want := range []string{"检查网关超时配置", "检查认证缓存过期时间"} {
		if !strings.Contains(string(kept), want) {
			t.Fatalf("连环合并丢了 %q:\n%s", want, kept)
		}
	}
	for _, id := range []string{"chain-b", "chain-c"} {
		if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), id)); !os.IsNotExist(err) {
			t.Fatalf("%s 应已归档", id)
		}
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
		case "ADA_SKILL_AUDIT_POLISH":
			return "off"
		}
		return ""
	})
	if cfg.Apply || cfg.Polish || cfg.ArchiveRetention != time.Hour || cfg.Interval != 2*time.Hour {
		t.Fatalf("环境变量没有生效: %+v", cfg)
	}
}

// TestSkillAuditConfigFromPrefs 守住设置页:环境变量没设的项才用偏好,
// 显式环境变量仍然优先。
func TestSkillAuditConfigFromPrefs(t *testing.T) {
	empty := func(string) string { return "" }
	cfg := SkillAuditConfigFromPrefs(Prefs{
		SkillAuditOff: true, SkillAuditIntervalHours: 24, SkillAuditDryRun: true, SkillAuditPolishOff: true,
	}, empty)
	if cfg.Enabled || cfg.Apply || cfg.Polish || cfg.Interval != 24*time.Hour {
		t.Fatalf("偏好没有生效: %+v", cfg)
	}

	// 显式环境变量覆盖偏好:运维把自检关掉时,设置页不能把它打开。
	env := func(k string) string {
		switch k {
		case "ADA_SKILL_AUDIT":
			return "off"
		case "ADA_SKILL_AUDIT_INTERVAL":
			return "2h"
		case "ADA_SKILL_AUDIT_APPLY":
			return "off"
		}
		return ""
	}
	cfg = SkillAuditConfigFromPrefs(Prefs{SkillAuditIntervalHours: 24, SkillAuditPolishOff: true}, env)
	if cfg.Enabled || cfg.Interval != 2*time.Hour || cfg.Apply || cfg.Polish {
		t.Fatalf("环境变量应优先: %+v", cfg)
	}
}

// TestSkillInfoCarriesMeta 守住能力面板需要的来源/使用次数/锁定:
// 这些字段来自边车,不能被展示层再读一次文件。
func TestSkillInfoCarriesMeta(t *testing.T) {
	a, bot := auditApp(t)
	createAuditSkill(t, a, "used-skill", SkillOriginRetrospect)
	dir := filepath.Join(a.BotSkillDir(bot.ID), "used-skill")
	meta, _, _ := ReadSkillMeta(dir)
	meta.UsageCount = 4
	meta.Locked = true
	meta.LastUsedAt = time.Now().Add(-time.Hour)
	if err := WriteSkillMeta(dir, meta); err != nil {
		t.Fatal(err)
	}
	a.InvalidateSkills()
	var got *SkillInfo
	for _, s := range a.SkillsForBot(bot) {
		if s.ID == "used-skill" {
			s := s
			got = &s
		}
	}
	if got == nil {
		t.Fatal("技能清单里应有 used-skill")
	}
	if !got.HasMeta || got.Origin != SkillOriginRetrospect || got.UsageCount != 4 || !got.Locked {
		t.Fatalf("技能清单没有带上边车信息: %+v", got)
	}
}

// TestSetSkillLocked 守住界面上的锁定动作:锁定后自检 entries 不再 eligible,
// 没有边车的手写技能不提供锁定。
func TestSetSkillLocked(t *testing.T) {
	a, bot := auditApp(t)
	createAuditSkill(t, a, "lock-me", SkillOriginRetrospect)
	if err := a.SetSkillLocked(bot, SkillScopeBot, "lock-me", true); err != nil {
		t.Fatalf("锁定失败: %v", err)
	}
	entries, _ := readSkillAuditEntries(a.BotSkillDir(bot.ID), time.Now(), DefaultSkillAuditConfig())
	if len(entries) != 1 || !entries[0].Locked || skillAuditEligible(entries[0]) {
		t.Fatalf("锁定后不应再符合自动处理条件: %+v", entries)
	}
	if err := a.SetSkillLocked(bot, SkillScopeBot, "lock-me", false); err != nil {
		t.Fatalf("解锁失败: %v", err)
	}
	entries, _ = readSkillAuditEntries(a.BotSkillDir(bot.ID), time.Now(), DefaultSkillAuditConfig())
	if entries[0].Locked {
		t.Fatal("解锁后 Locked 应为 false")
	}

	// 手写技能没有边车:不应为了锁定往用户目录里写一个新文件。
	manual := filepath.Join(a.BotSkillDir(bot.ID), "manual")
	if err := os.MkdirAll(manual, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manual, "SKILL.md"), []byte("---\nname: 手写\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.SetSkillLocked(bot, SkillScopeBot, "manual", true); err == nil {
		t.Fatal("没有边车的技能应拒绝锁定")
	}
}

// TestSkillAuditArchivesListsAndDeletes 守住归档区:能列出归档、解析 id 与时间,
// 恢复/彻底删除只允许 .archive 下合法的一级目录。
func TestSkillAuditArchivesListsAndDeletes(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkillNamed(t, a, "dup-a", "登录排查", SkillOriginRetrospect)
	createAuditSkillNamed(t, a, "dup-b", "登录排查", SkillOriginRetrospect)
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports) != 1 || len(reports[0].Actions) != 1 {
		t.Fatalf("应执行 1 个归档: %+v", reports)
	}
	act := reports[0].Actions[0]
	archives := a.SkillAuditArchives(1)
	if len(archives) != 1 {
		t.Fatalf("应列出 1 个归档: %+v", archives)
	}
	got := archives[0]
	if got.ID != act.ID || got.Archive != act.Archive || got.ArchivedAt.IsZero() {
		t.Fatalf("归档信息不完整: %+v", got)
	}
	if got.Name != "登录排查" || got.Origin != SkillOriginRetrospect {
		t.Fatalf("应能从归档里读出名称与来源: %+v", got)
	}
	// 最近报告可读:界面打开时不用再扫盘。
	last, ok := a.SkillAuditLastReport(1)
	if !ok || last.BotID != 1 || len(last.Actions) != 1 {
		t.Fatalf("最近报告不可读: ok=%v report=%+v", ok, last)
	}
	if err := a.DeleteSkillArchive(1, got.Archive); err != nil {
		t.Fatalf("彻底删除失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.BotSkillDir(1), ".archive", got.Archive)); !os.IsNotExist(err) {
		t.Fatal("归档应已删除")
	}
	if err := a.DeleteSkillArchive(1, "../skills"); err == nil {
		t.Fatal("应拒绝越界归档名")
	}
}

// TestRunSkillAuditForBotOnlyTouchesOne 守住「立即自检」只动当前机器人。
func TestRunSkillAuditForBotOnlyTouchesOne(t *testing.T) {
	a := &App{Bots: []*Bot{
		{ID: 1, Name: "甲", Workspace: t.TempDir()},
		{ID: 2, Name: "乙", Workspace: t.TempDir()},
	}}
	a.Prefs.HomeRoot = t.TempDir()
	createAuditSkillNamed(t, a, "one-a", "登录排查", SkillOriginRetrospect)
	createAuditSkillNamed(t, a, "one-b", "登录排查", SkillOriginRetrospect)
	// 机器人 2 也有一个重复技能,但它不该被机器人 1 的按钮处理。
	for _, id := range []string{"two-a", "two-b"} {
		res, err := createStockSkill(a, SkillCreateInput{
			Name: "登录排查", ID: id, Description: "遇到同类问题时按步骤排查", Body: auditBody,
			Origin: SkillOriginRetrospect, Scope: SkillScopeBot, BotID: 2,
		})
		if err != nil || len(res.Written) != 1 {
			t.Fatalf("创建机器人 2 的技能 %s 失败: %v %+v", id, err, res)
		}
	}
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = true
	report, ok := a.RunSkillAuditForBot(1, time.Now(), cfg)
	if !ok || report.BotID != 1 || len(report.Actions) != 1 {
		t.Fatalf("机器人 1 应只处理自己的重复: ok=%v report=%+v", ok, report)
	}
	for _, id := range []string{"two-a", "two-b"} {
		if _, err := os.Stat(filepath.Join(a.BotSkillDir(2), id, "SKILL.md")); err != nil {
			t.Fatalf("机器人 2 的技能 %s 不应被动: %v", id, err)
		}
	}
}

// TestRunSkillAuditWaitsForUISnapshot 守住窗口运行时的关键点:机器人列表在
// UI 线程独占,后台循环必须等快照真正执行完,否则这一轮会扫 0 个机器人。
func TestRunSkillAuditWaitsForUISnapshot(t *testing.T) {
	a, _ := auditApp(t)
	createAuditSkill(t, a, "async-a", SkillOriginRetrospect)
	// 模拟窗口:dispatch 是异步投递,不是当场执行。
	a.SetDispatch(func(fn func()) { go fn() })
	cfg := DefaultSkillAuditConfig()
	cfg.Apply = false
	reports := a.RunSkillAuditOnce(time.Now(), cfg)
	if len(reports) != 1 || reports[0].BotID != 1 || reports[0].Total != 1 {
		t.Fatalf("异步 dispatch 下应等到快照再扫描: %+v", reports)
	}
}
