package app

// skill_audit.go 是「机器人技能定期自检」的编排与执行器。
//
// 确定性规则(完全相同/近重复/过期/损坏)先给出发现,安全动作由宿主编排执行;
// 近重复合并后可选用供应商模型润色正文(见 skill_polish.go),失败保留合并原文。
// 报告写到 <bot home>/data/skill-audit.json 与 .jsonl,不写进模型会话——
// 自检本身不该污染对话。
//
// 安全边界:只有 origin=retrospect、未被用户改过(内容指纹一致)、未 locked 的
// 技能才会被标成 Auto;其它一律只报告。

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// 自检默认值。周期 7 天;过期按 180 天没有任何使用。
const (
	DefaultSkillAuditInterval     = 7 * 24 * time.Hour
	DefaultSkillAuditStaleAfter   = 180 * 24 * time.Hour
	DefaultSkillAuditNearDupRatio = 0.80
	DefaultSkillAuditMaxSkills    = 200
	DefaultSkillAuditRetention    = 30 * 24 * time.Hour
	skillAuditBodyLimit           = 64 << 10
)

var (
	skillAuditIDPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	skillAuditStampPattern = regexp.MustCompile(`20\d{6}T\d{6}`)
)

// 自检报告里的动作种类。
const (
	SkillAuditExactDuplicate = "exact-duplicate"
	SkillAuditNearDuplicate  = "near-duplicate"
	SkillAuditStale          = "stale"
	SkillAuditInvalid        = "invalid"
	SkillAuditEdited         = "edited"
)

// SkillAuditConfig 是自检策略;零值经 normalize 补默认。
type SkillAuditConfig struct {
	Enabled bool
	// Interval 是扫描周期。
	Interval time.Duration
	// StaleAfter 是「多久没用算过期」。
	StaleAfter time.Duration
	// NearDuplicate 是正文 3-rune shingle 的 Jaccard 阈值。
	NearDuplicate float64
	// MaxSkills 是单次盘点上限,防止极端目录拖慢。
	MaxSkills int
	// Apply 为 true 时执行可安全自动处理的动作(完全相同去重、过期归档);
	// false 只写报告。
	Apply bool
	// ArchiveRetention 是归档保留期,超期后彻底删除。
	ArchiveRetention time.Duration
	// Polish 为 true 时,近重复合并后用供应商模型润色正文;失败保留确定性合并原文。
	Polish bool
	// PolishTimeout 是单次润色请求的超时。
	PolishTimeout time.Duration
}

// DefaultSkillAuditConfig 返回默认自检策略。
func DefaultSkillAuditConfig() SkillAuditConfig {
	return SkillAuditConfig{
		Enabled: true, Interval: DefaultSkillAuditInterval,
		StaleAfter: DefaultSkillAuditStaleAfter, NearDuplicate: DefaultSkillAuditNearDupRatio,
		MaxSkills: DefaultSkillAuditMaxSkills, Apply: true,
		ArchiveRetention: DefaultSkillAuditRetention,
		Polish:           true, PolishTimeout: DefaultSkillPolishTimeout,
	}
}

// SkillAuditConfigFromEnv 读取宿主环境变量:
//
//	ADA_SKILL_AUDIT=off|0|false     关闭
//	ADA_SKILL_AUDIT_INTERVAL=168h   扫描周期
//	ADA_SKILL_AUDIT_STALE=4320h     过期阈值
//	ADA_SKILL_AUDIT_APPLY=off       只写报告(dry-run)
//	ADA_SKILL_AUDIT_RETENTION=720h  归档保留期
//	ADA_SKILL_AUDIT_POLISH=off      关闭合并后的模型润色
func SkillAuditConfigFromEnv(getenv func(string) string) SkillAuditConfig {
	cfg := DefaultSkillAuditConfig()
	if getenv == nil {
		return cfg.normalize()
	}
	if v := strings.TrimSpace(getenv("ADA_SKILL_AUDIT")); v != "" {
		switch strings.ToLower(v) {
		case "0", "off", "false", "no":
			cfg.Enabled = false
		}
	}
	if d, err := time.ParseDuration(strings.TrimSpace(getenv("ADA_SKILL_AUDIT_INTERVAL"))); err == nil && d > 0 {
		cfg.Interval = d
	}
	if d, err := time.ParseDuration(strings.TrimSpace(getenv("ADA_SKILL_AUDIT_STALE"))); err == nil && d > 0 {
		cfg.StaleAfter = d
	}
	if v := strings.ToLower(strings.TrimSpace(getenv("ADA_SKILL_AUDIT_APPLY"))); v != "" {
		switch v {
		case "0", "off", "false", "no", "dry":
			cfg.Apply = false
		}
	}
	if d, err := time.ParseDuration(strings.TrimSpace(getenv("ADA_SKILL_AUDIT_RETENTION"))); err == nil && d > 0 {
		cfg.ArchiveRetention = d
	}
	if v := strings.ToLower(strings.TrimSpace(getenv("ADA_SKILL_AUDIT_POLISH"))); v != "" {
		switch v {
		case "0", "off", "false", "no":
			cfg.Polish = false
		}
	}
	return cfg.normalize()
}

// SkillAuditConfigFromPrefs 合并设置页偏好与环境变量。
//
// 环境变量是部署层的显式覆盖:只要它设置了某一项,就以它为准;
// 没设置的项才看用户在设置里保存的偏好。这样运维仍能一键关闭自检,
// 而普通用户改周期不用改环境变量。
func SkillAuditConfigFromPrefs(p Prefs, getenv func(string) string) SkillAuditConfig {
	cfg := SkillAuditConfigFromEnv(getenv)
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if strings.TrimSpace(getenv("ADA_SKILL_AUDIT")) == "" && p.SkillAuditOff {
		cfg.Enabled = false
	}
	if strings.TrimSpace(getenv("ADA_SKILL_AUDIT_INTERVAL")) == "" && p.SkillAuditIntervalHours > 0 {
		cfg.Interval = time.Duration(p.SkillAuditIntervalHours) * time.Hour
	}
	if strings.TrimSpace(getenv("ADA_SKILL_AUDIT_APPLY")) == "" && p.SkillAuditDryRun {
		cfg.Apply = false
	}
	if strings.TrimSpace(getenv("ADA_SKILL_AUDIT_POLISH")) == "" && p.SkillAuditPolishOff {
		cfg.Polish = false
	}
	return cfg.normalize()
}

// SkillAuditConfig 返回当前设置对应的自检策略。
func (a *App) SkillAuditConfig() SkillAuditConfig {
	if a == nil {
		return DefaultSkillAuditConfig()
	}
	return SkillAuditConfigFromPrefs(a.Prefs, os.Getenv)
}

func (c SkillAuditConfig) normalize() SkillAuditConfig {
	if c.Interval <= 0 {
		c.Interval = DefaultSkillAuditInterval
	}
	if c.StaleAfter <= 0 {
		c.StaleAfter = DefaultSkillAuditStaleAfter
	}
	if c.NearDuplicate <= 0 || c.NearDuplicate >= 1 {
		c.NearDuplicate = DefaultSkillAuditNearDupRatio
	}
	if c.MaxSkills <= 0 {
		c.MaxSkills = DefaultSkillAuditMaxSkills
	}
	if c.ArchiveRetention <= 0 {
		c.ArchiveRetention = DefaultSkillAuditRetention
	}
	if c.PolishTimeout <= 0 {
		c.PolishTimeout = DefaultSkillPolishTimeout
	}
	return c
}

// SkillAuditEntry 是一个技能的盘点结果。Body 只用于相似度计算,不落报告。
type SkillAuditEntry struct {
	ID          string    `json:"id"`
	Name        string    `json:"name,omitempty"`
	Description string    `json:"description,omitempty"`
	Origin      string    `json:"origin"`
	Locked      bool      `json:"locked,omitempty"`
	UsageCount  int       `json:"usageCount,omitempty"`
	CreatedAt   time.Time `json:"createdAt,omitempty"`
	LastUsedAt  time.Time `json:"lastUsedAt,omitempty"`
	Hash        string    `json:"hash,omitempty"`
	MetaHash    string    `json:"metaHash,omitempty"`
	// Edited 表示有边车但内容指纹变了(用户改过);这类技能不能自动处理。
	Edited bool   `json:"edited,omitempty"`
	Body   string `json:"-"`
}

// SkillAuditFinding 是一条自检发现。Auto=true 表示下一刀可以在满足边界时自动处理。
type SkillAuditFinding struct {
	Kind   string   `json:"kind"`
	IDs    []string `json:"ids"`
	Reason string   `json:"reason,omitempty"`
	Auto   bool     `json:"auto,omitempty"`
}

// SkillAuditAction 是宿主真正执行的动作。合并目前只做「完全相同去重」:
// 保留一个、其余归档;语义合并(近重复/碎片)留给模型判定那一刀。
type SkillAuditAction struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Kept    string `json:"kept,omitempty"`
	Archive string `json:"archive,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// Polished 表示合并正文经模型润色;false 时是确定性合并原文。
	Polished bool `json:"polished,omitempty"`
}

// SkillAuditReport 是一个机器人一次盘点的结果。
type SkillAuditReport struct {
	BotID       int                 `json:"botId"`
	GeneratedAt time.Time           `json:"generatedAt"`
	Total       int                 `json:"total"`
	Origins     map[string]int      `json:"origins,omitempty"`
	Findings    []SkillAuditFinding `json:"findings,omitempty"`
	Actions     []SkillAuditAction  `json:"actions,omitempty"`
	Skipped     []string            `json:"skipped,omitempty"`
	// entries 只在本次运行内供执行器选 keeper,不落报告。
	entries []SkillAuditEntry
}

// skillAuditLoop 是一次常驻扫描循环的句柄;单独成类型是为了让重启时能认出
// 「当前还是不是我」,避免旧循环的 stop 把新循环一起关掉。
type skillAuditLoop struct {
	stop chan struct{}
	once sync.Once
}

func (l *skillAuditLoop) close() {
	l.once.Do(func() { close(l.stop) })
}

// StopSkillAuditLoop 停掉当前常驻自检循环;没有循环时是空操作。
func (a *App) StopSkillAuditLoop() {
	a.skillAuditMu.Lock()
	loop := a.skillAuditLoop
	a.skillAuditLoop = nil
	a.skillAuditMu.Unlock()
	if loop != nil {
		loop.close()
	}
}

// ReloadSkillAuditLoop 按新配置重启常驻循环;关闭时只停旧循环。
func (a *App) ReloadSkillAuditLoop(cfg SkillAuditConfig) {
	a.StartSkillAuditLoop(cfg)
}

// StartSkillAuditLoop 启动常驻自检循环;Apply=false 时只写报告,true 时执行安全动作。
// 重复调用会先停掉上一次,返回的 stop 同时负责清空 App 上的句柄。
func (a *App) StartSkillAuditLoop(cfg SkillAuditConfig) func() {
	cfg = cfg.normalize()
	a.StopSkillAuditLoop()
	if !cfg.Enabled {
		return func() {}
	}
	loop := &skillAuditLoop{stop: make(chan struct{})}
	a.skillAuditMu.Lock()
	a.skillAuditLoop = loop
	a.skillAuditMu.Unlock()
	go func() {
		ticker := time.NewTicker(cfg.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-loop.stop:
				return
			case now := <-ticker.C:
				a.RunSkillAuditOnce(now, cfg)
			}
		}
	}()
	return func() {
		loop.close()
		a.skillAuditMu.Lock()
		if a.skillAuditLoop == loop {
			a.skillAuditLoop = nil
		}
		a.skillAuditMu.Unlock()
	}
}

// skillAuditTarget 是一次自检需要的机器人参数;目录与家目录在 UI 线程算好,
// 后台协程只碰快照,不再读 App.Prefs。
type skillAuditTarget struct {
	id   int
	home string
	root string
}

// skillAuditTargets 在 UI 线程上取目标;botIDs 为空表示全部机器人。
func (a *App) skillAuditTargets(botIDs []int) []skillAuditTarget {
	want := map[int]bool{}
	for _, id := range botIDs {
		want[id] = true
	}
	var out []skillAuditTarget
	for _, b := range a.Bots {
		if b == nil || (len(want) > 0 && !want[b.ID]) {
			continue
		}
		root := a.BotSkillDir(b.ID)
		if strings.TrimSpace(root) == "" {
			continue
		}
		out = append(out, skillAuditTarget{id: b.ID, home: a.BotHome(b.ID), root: root})
	}
	return out
}

// RunSkillAuditOnce 立即盘点所有机器人、按配置执行安全动作并写报告;返回报告副本。
func (a *App) RunSkillAuditOnce(now time.Time, cfg SkillAuditConfig) []SkillAuditReport {
	cfg = cfg.normalize()
	if !cfg.Enabled || a == nil {
		return nil
	}
	var targets []skillAuditTarget
	var polisher SkillPolisher
	// 机器人列表与供应商配置由 UI 线程独占,先取快照;文件扫描与写报告都在快照上做。
	// 这里用 OnUI 而不是异步 apply:拿到真正执行完的列表再开始扫,
	// 否则窗口运行时闭包还在排队,本轮会「扫 0 个机器人」。
	if !a.OnUI(func() {
		targets = a.skillAuditTargets(nil)
		polisher = a.skillPolisherFor()
	}) {
		return nil
	}
	return a.runSkillAuditTargets(targets, now, cfg, polisher)
}

// RunSkillAuditForBot 只盘点一个机器人;界面上的「立即自检」走这里,
// 避免用户点自己机器人的按钮却改动了别的机器人。
func (a *App) RunSkillAuditForBot(botID int, now time.Time, cfg SkillAuditConfig) (SkillAuditReport, bool) {
	cfg = cfg.normalize()
	if !cfg.Enabled || a == nil || botID <= 0 {
		return SkillAuditReport{}, false
	}
	targets := a.skillAuditTargets([]int{botID})
	if len(targets) == 0 {
		return SkillAuditReport{}, false
	}
	reports := a.runSkillAuditTargets(targets, now, cfg, a.skillPolisherFor())
	if len(reports) == 0 {
		return SkillAuditReport{}, false
	}
	return reports[0], true
}

// RunSkillAuditForBotAsync 在后台跑单个机器人,结果经 a.apply 回到 UI 线程。
// 界面用它避免把「巡检 + 至多 60s 的润色请求」直接放在点击回调里。
func (a *App) RunSkillAuditForBotAsync(botID int, now time.Time, cfg SkillAuditConfig, done func(SkillAuditReport, bool)) bool {
	cfg = cfg.normalize()
	if !cfg.Enabled || a == nil || botID <= 0 {
		return false
	}
	targets := a.skillAuditTargets([]int{botID})
	if len(targets) == 0 {
		return false
	}
	polisher := a.skillPolisherFor()
	go func() {
		reports := a.runSkillAuditTargets(targets, now, cfg, polisher)
		var report SkillAuditReport
		ok := len(reports) > 0
		if ok {
			report = reports[0]
		}
		a.apply(func() { done(report, ok) })
	}()
	return true
}

// RunSkillAuditAllAsync 在后台盘点全部机器人,返回并发的目标数量。
func (a *App) RunSkillAuditAllAsync(now time.Time, cfg SkillAuditConfig, done func(int)) int {
	cfg = cfg.normalize()
	if !cfg.Enabled || a == nil {
		return 0
	}
	targets := a.skillAuditTargets(nil)
	if len(targets) == 0 {
		return 0
	}
	polisher := a.skillPolisherFor()
	go func() {
		reports := a.runSkillAuditTargets(targets, now, cfg, polisher)
		a.apply(func() { done(len(reports)) })
	}()
	return len(targets)
}

// runSkillAuditTargets 串行执行多个目标:自检是读-改-写同一批目录,不能并发。
func (a *App) runSkillAuditTargets(targets []skillAuditTarget, now time.Time, cfg SkillAuditConfig, polisher SkillPolisher) []SkillAuditReport {
	var reports []SkillAuditReport
	for _, t := range targets {
		report, ok := a.runSkillAuditTarget(t, now, cfg, polisher)
		if ok {
			reports = append(reports, report)
		}
	}
	return reports
}

// runSkillAuditTarget 是单个机器人的一次完整自检:盘点、可选执行、写报告。
func (a *App) runSkillAuditTarget(t skillAuditTarget, now time.Time, cfg SkillAuditConfig, polisher SkillPolisher) (SkillAuditReport, bool) {
	// 同一进程内同一时刻只允许一次自检:后台循环与手动触发、以及两个手动触发
	// 之间都不能并发改同一批技能目录。锁只覆盖文件操作,不覆盖 UI。
	a.skillAuditRunMu.Lock()
	defer a.skillAuditRunMu.Unlock()
	report, err := scanSkillAudit(t.id, t.root, now, cfg)
	if err != nil {
		return SkillAuditReport{}, false
	}
	if cfg.Apply {
		actions, skipped := a.applySkillAuditActions(t.id, t.root, report, now, cfg, polisher)
		report.Actions = actions
		report.Skipped = append(report.Skipped, skipped...)
		if len(report.Actions) > 0 {
			a.InvalidateSkills()
		}
		purgeSkillArchives(t.root, now, cfg.ArchiveRetention)
	}
	if err := writeSkillAuditReport(t.home, report); err != nil {
		// 报告写失败不阻塞其它机器人;下一次再写。
		return SkillAuditReport{}, false
	}
	return report, true
}

// scanSkillAudit 盘点一个技能目录并生成报告(纯函数,不写文件)。
func scanSkillAudit(botID int, dir string, now time.Time, cfg SkillAuditConfig) (SkillAuditReport, error) {
	report := SkillAuditReport{BotID: botID, GeneratedAt: now, Origins: map[string]int{}}
	entries, skipped := readSkillAuditEntries(dir, now, cfg)
	report.Total = len(entries)
	report.Skipped = skipped
	for _, e := range entries {
		report.Origins[e.Origin]++
	}
	report.Findings = skillAuditFindings(entries, now, cfg)
	report.entries = entries
	return report, nil
}

// readSkillAuditEntries 扫描目录下的一层技能目录;跳过 .archive 与隐藏目录。
func readSkillAuditEntries(dir string, now time.Time, cfg SkillAuditConfig) ([]SkillAuditEntry, []string) {
	out := make([]SkillAuditEntry, 0, 8)
	var skipped []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return out, []string{"读取技能目录失败: " + err.Error()}
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if len(out) >= cfg.MaxSkills {
			skipped = append(skipped, "技能数超过上限 "+fmt.Sprint(cfg.MaxSkills))
			break
		}
		skillDir := filepath.Join(dir, e.Name())
		raw, ok := readSkillBody(skillDir)
		if !ok {
			skipped = append(skipped, e.Name()+": 缺少 SKILL.md")
			continue
		}
		title, desc, _ := parseSkillHead(raw)
		if title == "" {
			title = e.Name()
		}
		entry := SkillAuditEntry{
			ID: e.Name(), Name: title, Description: desc,
			Origin: SkillOriginUnknown, Hash: SkillContentHash(raw), Body: raw,
		}
		meta, found, _ := ReadSkillMeta(skillDir)
		if found {
			entry.Origin = meta.Origin
			entry.Locked = meta.Locked
			entry.UsageCount = meta.UsageCount
			entry.CreatedAt = meta.CreatedAt
			entry.LastUsedAt = meta.LastUsedAt
			entry.MetaHash = meta.ContentHash
			entry.Edited = !SkillMetaMatches(meta, entry.Hash)
		} else {
			// 旧技能没有边车:用文件修改时间做过期判断的兜底,但永不自动处理。
			if info, statErr := os.Stat(filepath.Join(skillDir, "SKILL.md")); statErr == nil {
				entry.CreatedAt = info.ModTime()
			}
		}
		out = append(out, entry)
	}
	return out, skipped
}

// readSkillBody 读取完整 SKILL.md(有上限);缺文件返回 false。
func readSkillBody(dir string) (string, bool) {
	for _, name := range []string{"SKILL.md", "skill.md"} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		data, rerr := io.ReadAll(io.LimitReader(f, skillAuditBodyLimit))
		_ = f.Close()
		if rerr != nil || strings.TrimSpace(string(data)) == "" {
			continue
		}
		return string(data), true
	}
	return "", false
}

// skillAuditFindings 按确定性规则生成发现;Auto 只在「回顾生成且未改动/未锁定」时为真。
func skillAuditFindings(entries []SkillAuditEntry, now time.Time, cfg SkillAuditConfig) []SkillAuditFinding {
	var out []SkillAuditFinding

	// 完全相同:按内容指纹分组。
	byHash := map[string][]SkillAuditEntry{}
	for _, e := range entries {
		if e.Hash != "" {
			byHash[e.Hash] = append(byHash[e.Hash], e)
		}
	}
	for _, group := range byHash {
		if len(group) < 2 {
			continue
		}
		ids := skillAuditIDs(group)
		out = append(out, SkillAuditFinding{
			Kind: SkillAuditExactDuplicate, IDs: ids, Auto: skillAuditAuto(group),
			Reason: "SKILL.md 内容完全相同",
		})
	}

	// 近重复:只比较正文,两两 Jaccard;完全相同的不重复报告。
	seen := map[string]bool{}
	for i := 0; i < len(entries); i++ {
		for j := i + 1; j < len(entries); j++ {
			a, b := entries[i], entries[j]
			if a.Hash == b.Hash && a.Hash != "" {
				continue
			}
			ratio := shingleJaccard(a.Body, b.Body)
			if ratio < cfg.NearDuplicate {
				continue
			}
			key := a.ID + "|" + b.ID
			if seen[key] {
				continue
			}
			seen[key] = true
			group := []SkillAuditEntry{a, b}
			out = append(out, SkillAuditFinding{
				Kind: SkillAuditNearDuplicate, IDs: skillAuditIDs(group), Auto: skillAuditAuto(group),
				Reason: fmt.Sprintf("正文相似度 %.2f", ratio),
			})
		}
	}

	// 过期:回顾生成、没被改过、没锁定、180 天没使用。
	for _, e := range entries {
		if !skillAuditEligible(e) || e.UsageCount > 0 {
			continue
		}
		last := e.LastUsedAt
		if last.IsZero() {
			last = e.CreatedAt
		}
		if last.IsZero() || now.Sub(last) < cfg.StaleAfter {
			continue
		}
		out = append(out, SkillAuditFinding{
			Kind: SkillAuditStale, IDs: []string{e.ID}, Auto: true,
			Reason: fmt.Sprintf("已 %d 天没有使用", int(now.Sub(last).Hours()/24)),
		})
	}

	// 用户改过:只报告,不自动处理。
	for _, e := range entries {
		if e.Edited {
			out = append(out, SkillAuditFinding{
				Kind: SkillAuditEdited, IDs: []string{e.ID}, Auto: false,
				Reason: "内容指纹与边车不一致(用户改过)",
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return strings.Join(out[i].IDs, ",") < strings.Join(out[j].IDs, ",")
	})
	return out
}

func skillAuditEligible(e SkillAuditEntry) bool {
	return e.Origin == SkillOriginRetrospect && !e.Locked && !e.Edited
}

func skillAuditAuto(group []SkillAuditEntry) bool {
	for _, e := range group {
		if !skillAuditEligible(e) {
			return false
		}
	}
	return true
}

func skillAuditIDs(group []SkillAuditEntry) []string {
	ids := make([]string, 0, len(group))
	for _, e := range group {
		ids = append(ids, e.ID)
	}
	sort.Strings(ids)
	return ids
}

// shingleJaccard 用 3-rune shingle 计算正文相似度;去 frontmatter,避免相同头部抬高分数。
func shingleJaccard(a, b string) float64 {
	setA, setB := runeShingles(stripSkillFrontmatter(a)), runeShingles(stripSkillFrontmatter(b))
	if len(setA) == 0 || len(setB) == 0 {
		return 0
	}
	inter := 0
	for k := range setA {
		if setB[k] {
			inter++
		}
	}
	union := len(setA) + len(setB) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func runeShingles(text string) map[string]bool {
	runes := []rune(text)
	out := map[string]bool{}
	for i := 0; i+3 <= len(runes); i++ {
		out[string(runes[i:i+3])] = true
	}
	return out
}

func stripSkillFrontmatter(raw string) string {
	if !strings.HasPrefix(raw, "---") {
		return raw
	}
	rest := raw[3:]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return raw
	}
	return rest[idx+4:]
}

// writeSkillAuditReport 写最近一次报告与追加审计日志;只写派生数据,失败不影响技能。
func writeSkillAuditReport(home string, report SkillAuditReport) error {
	if strings.TrimSpace(home) == "" {
		return fmt.Errorf("机器人没有家目录")
	}
	dir := filepath.Join(home, "data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	body, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "skill-audit.json"), body, 0o644); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "skill-audit.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	line, _ := json.Marshal(report)
	_, _ = f.Write(append(line, '\n'))
	return nil
}

// applySkillAuditActions 执行安全动作:完全相同只保留一个、近重复保守合并、过期归档。
// 语义判断(哪两个技能该合并)仍由确定性相似度给出;模型只润色合并结果。
func (a *App) applySkillAuditActions(botID int, root string, report SkillAuditReport, now time.Time, cfg SkillAuditConfig, polisher SkillPolisher) ([]SkillAuditAction, []string) {
	var actions []SkillAuditAction
	var skipped []string
	entries := make(map[string]SkillAuditEntry, len(report.entries))
	for _, e := range report.entries {
		entries[e.ID] = e
	}
	// consumed 记录已经被归档/合并的 id。近重复是成对发现,一个 id 可能同时出现在
	// 多条发现里;不跳过它就会重复合并、甚至把已归档的技能重新写回来。
	consumed := map[string]bool{}
	// keepers 记录本轮的保留者:合并/去重之后,过期规则不能再把它们归档,
	// 否则「合并进 keeper」下一步就被 stale 送进归档区,一个现役技能都不剩。
	keepers := map[string]bool{}
	for _, f := range report.Findings {
		if !f.Auto || len(f.IDs) == 0 {
			continue
		}
		ids := make([]string, 0, len(f.IDs))
		for _, id := range f.IDs {
			if !consumed[id] {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		switch f.Kind {
		case SkillAuditExactDuplicate:
			if len(ids) < 2 {
				continue
			}
			keeper := pickSkillKeeper(ids, entries)
			keepers[keeper] = true
			for _, id := range ids {
				if id == keeper {
					continue
				}
				archive, err := archiveSkillAt(root, id, now)
				if err != nil {
					skipped = append(skipped, "归档 "+id+" 失败: "+err.Error())
					continue
				}
				consumed[id] = true
				actions = append(actions, SkillAuditAction{
					Kind: "archive", ID: id, Kept: keeper, Archive: archive,
					Reason: "与 " + keeper + " 内容完全相同",
				})
			}
		case SkillAuditNearDuplicate:
			if len(ids) < 2 {
				continue
			}
			// 保守合并:把对方独有的步骤并进保留者,再归档对方;不丢任何源内容。
			keeper := pickSkillKeeper(ids, entries)
			keepers[keeper] = true
			for _, id := range ids {
				if id == keeper {
					continue
				}
				archive, merged, polished, note, err := a.mergeSkillInto(root, keeper, id, entries, now, cfg, polisher)
				if err != nil {
					skipped = append(skipped, "合并 "+id+" → "+keeper+" 失败: "+err.Error())
					continue
				}
				if !merged {
					// 没有独有内容:与完全相同等价,只归档。
					archive, err = archiveSkillAt(root, id, now)
					if err != nil {
						skipped = append(skipped, "归档 "+id+" 失败: "+err.Error())
						continue
					}
				}
				consumed[id] = true
				// 同一轮里保留者可能被后续近重复继续合并;用落盘后的正文刷新快照,
				// 否则后一次合并会以旧正文为底,覆盖掉前一次合并进来的步骤。
				if body, ok := readSkillBody(filepath.Join(root, keeper)); ok {
					entry := entries[keeper]
					entry.Body = body
					entry.Hash = SkillContentHash(body)
					entries[keeper] = entry
				}
				reason := "近重复,合并独有步骤后归档源技能"
				if note != "" {
					reason += ";" + note
				}
				actions = append(actions, SkillAuditAction{
					Kind: "merge", ID: id, Kept: keeper, Archive: archive,
					Reason: reason, Polished: polished,
				})
			}
		case SkillAuditStale:
			id := ids[0]
			if keepers[id] {
				// 本轮刚合并/保留的技能:过期判定基于扫描时的旧状态,不能再归档。
				continue
			}
			archive, err := archiveSkillAt(root, id, now)
			if err != nil {
				skipped = append(skipped, "归档 "+id+" 失败: "+err.Error())
				continue
			}
			consumed[id] = true
			actions = append(actions, SkillAuditAction{
				Kind: "archive", ID: id, Archive: archive, Reason: f.Reason,
			})
		}
	}
	return actions, skipped
}

// mergeSkillInto 把 other 的独有步骤并进 keeper;返回归档名、是否真的追加了内容、
// 是否经模型润色,以及润色说明(失败时带原因,合并仍继续)。
//
// 只处理「回顾生成、未改、未锁」的两个技能;正文以行为单位去重,合并后保留双方
// 的全部独有步骤。写 keeper 前先算好新内容,失败时不归档源技能。
func (a *App) mergeSkillInto(root, keeperID, otherID string, entries map[string]SkillAuditEntry, now time.Time, cfg SkillAuditConfig, polisher SkillPolisher) (string, bool, bool, string, error) {
	keeperEntry, ok := entries[keeperID]
	if !ok {
		return "", false, false, "", fmt.Errorf("保留者 %s 不存在", keeperID)
	}
	otherEntry, ok := entries[otherID]
	if !ok {
		return "", false, false, "", fmt.Errorf("源技能 %s 不存在", otherID)
	}
	merged, changed := mergeSkillContent(keeperEntry.Body, otherEntry.Body, otherID)
	if !changed {
		return "", false, false, "", nil
	}
	polished := false
	note := ""
	if cfg.Polish {
		if out, err := polishSkillMergeWith(polisher, keeperEntry.Body, otherEntry.Body, merged, cfg.PolishTimeout); err != nil {
			// 润色是增强,不是前置条件:失败保留确定性合并原文,并把原因带进报告。
			note = "润色失败,保留合并原文: " + err.Error()
		} else if out != "" {
			merged, polished, note = out, true, "正文已润色"
		}
	}
	if strings.TrimSpace(root) == "" {
		return "", false, false, note, fmt.Errorf("机器人没有技能家目录")
	}
	keeperDir := filepath.Join(root, keeperID)
	oldBody, _ := readSkillBody(keeperDir)
	if err := writeFileAtomic(filepath.Join(keeperDir, "SKILL.md"), []byte(merged)); err != nil {
		return "", false, false, note, fmt.Errorf("写合并结果失败: %w", err)
	}
	meta, found, err := ReadSkillMeta(keeperDir)
	if err != nil || !found {
		// 只写了一半时回滚正文,避免 keeper 变成「正文新、指纹旧」后永久被判成
		// 用户改过而不再参与自检。
		if oldBody != "" {
			_ = writeFileAtomic(filepath.Join(keeperDir, "SKILL.md"), []byte(oldBody))
		}
		return "", false, false, note, fmt.Errorf("保留者缺少来源边车")
	}
	meta.ContentHash = SkillContentHash(merged)
	meta.MergedFrom = append(meta.MergedFrom, otherID)
	if err := WriteSkillMeta(keeperDir, meta); err != nil {
		if oldBody != "" {
			_ = writeFileAtomic(filepath.Join(keeperDir, "SKILL.md"), []byte(oldBody))
		}
		return "", false, false, note, err
	}
	archive, err := archiveSkillAt(root, otherID, now)
	if err != nil {
		return "", false, false, note, err
	}
	return archive, true, polished, note, nil
}

// mergeSkillContent 以行为单位把 other 的独有步骤追加到 keeper;不改 frontmatter。
// 只追加「非空、非标题、keeper 里没有」的行,避免把相同模板重复一遍。
func mergeSkillContent(keeperRaw, otherRaw, otherID string) (string, bool) {
	keeperBody := stripSkillFrontmatter(keeperRaw)
	otherBody := stripSkillFrontmatter(otherRaw)
	known := map[string]bool{}
	for _, line := range strings.Split(keeperBody, "\n") {
		if key := mergeSkillLineKey(line); key != "" {
			known[key] = true
		}
	}
	var unique []string
	for _, line := range strings.Split(otherBody, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key := mergeSkillLineKey(line)
		if key == "" || known[key] {
			continue
		}
		known[key] = true
		// 原样保留:代码围栏、缩进与数字前缀都属于正文语义,加 "- " 或去前缀
		// 会把可复制的步骤改成错误内容。
		unique = append(unique, line)
	}
	if len(unique) == 0 {
		return keeperRaw, false
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(keeperRaw, "\n"))
	b.WriteString("\n\n## 自检合并补充\n\n")
	b.WriteString("（由技能 " + otherID + " 合并，保留独有步骤）\n\n")
	for _, line := range unique {
		b.WriteString(line + "\n")
	}
	return b.String(), true
}

// mergeSkillLineKey 是合并去重的键:按整行原文比较(仅归一空白)。
//
// 旧实现会去掉行首数字/列表符号再比较,「10 秒超时…」和「20 秒超时…」
// 会碰撞成同一个 key,导致一条独有步骤被静默丢弃。
func mergeSkillLineKey(line string) string {
	return strings.Join(strings.Fields(line), " ")
}

func normalizeSkillLine(line string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*0123456789.、 "))
}

// pickSkillKeeper 在完全相同的组里选保留者:创建最早、使用最多、id 字典序最小。
func pickSkillKeeper(ids []string, entries map[string]SkillAuditEntry) string {
	best := ids[0]
	bestEntry := entries[best]
	for _, id := range ids[1:] {
		cur := entries[id]
		if keeperBetter(bestEntry, cur) {
			continue
		}
		best, bestEntry = id, cur
	}
	return best
}

func keeperBetter(a, b SkillAuditEntry) bool {
	at, bt := a.CreatedAt, b.CreatedAt
	if at.IsZero() {
		at = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
	}
	if bt.IsZero() {
		bt = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
	}
	if !at.Equal(bt) {
		return at.Before(bt)
	}
	if a.UsageCount != b.UsageCount {
		return a.UsageCount > b.UsageCount
	}
	return a.ID < b.ID
}

// archiveSkillAt 把技能目录移到 <skills>/.archive/<id>-<时间>/;不覆盖已有归档。
func archiveSkillAt(root, id string, now time.Time) (string, error) {
	if !skillAuditIDPattern.MatchString(id) {
		return "", fmt.Errorf("技能 id 非法: %q", id)
	}
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("机器人没有技能家目录")
	}
	src := filepath.Join(root, id)
	if info, err := os.Stat(src); err != nil || !info.IsDir() {
		return "", fmt.Errorf("技能 %s 不存在", id)
	}
	archiveRoot := filepath.Join(root, ".archive")
	if err := os.MkdirAll(archiveRoot, 0o755); err != nil {
		return "", fmt.Errorf("创建归档目录失败: %w", err)
	}
	base := id + "-" + now.Format("20060102T150405")
	name := base
	for i := 2; ; i++ {
		target := filepath.Join(archiveRoot, name)
		if _, statErr := os.Stat(target); os.IsNotExist(statErr) {
			break
		} else if statErr != nil {
			return "", fmt.Errorf("检查归档目标失败: %w", statErr)
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	if err := os.Rename(src, filepath.Join(archiveRoot, name)); err != nil {
		return "", fmt.Errorf("归档技能 %s 失败: %w", id, err)
	}
	return name, nil
}

// RestoreSkillArchive 把归档技能移回现役目录;目标已存在时拒绝。
func (a *App) RestoreSkillArchive(botID int, id, archive string) error {
	if !skillAuditIDPattern.MatchString(id) {
		return fmt.Errorf("技能 id 非法: %q", id)
	}
	archive = strings.TrimSpace(archive)
	if archive == "" || strings.ContainsAny(archive, `/\`) {
		return fmt.Errorf("归档名非法: %q", archive)
	}
	root := a.BotSkillDir(botID)
	if strings.TrimSpace(root) == "" {
		return fmt.Errorf("机器人 #%d 没有技能家目录", botID)
	}
	target := filepath.Join(root, id)
	if _, err := os.Stat(target); err == nil {
		return fmt.Errorf("技能 %s 已存在,不能恢复", id)
	}
	src := filepath.Join(root, ".archive", archive)
	if info, err := os.Stat(src); err != nil || !info.IsDir() {
		return fmt.Errorf("归档 %s 不存在", archive)
	}
	if err := os.Rename(src, target); err != nil {
		return fmt.Errorf("恢复技能失败: %w", err)
	}
	a.InvalidateSkills()
	return nil
}

// purgeSkillArchives 删除超过保留期的归档;只处理 .archive 下带时间戳的目录。
func purgeSkillArchives(dir string, now time.Time, retention time.Duration) {
	archiveRoot := filepath.Join(dir, ".archive")
	entries, err := os.ReadDir(archiveRoot)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		matches := skillAuditStampPattern.FindAllString(name, -1)
		if len(matches) == 0 {
			continue
		}
		stamp := matches[len(matches)-1]
		at, perr := time.ParseInLocation("20060102T150405", stamp, now.Location())
		if perr != nil || now.Sub(at) < retention {
			continue
		}
		_ = os.RemoveAll(filepath.Join(archiveRoot, name))
	}
}

// SkillAuditLastReport 读取某个机器人最近一次自检报告;没有跑过时 found=false。
func (a *App) SkillAuditLastReport(botID int) (SkillAuditReport, bool) {
	if a == nil || botID <= 0 {
		return SkillAuditReport{}, false
	}
	data, err := os.ReadFile(filepath.Join(a.BotDataDir(botID), "skill-audit.json"))
	if err != nil {
		return SkillAuditReport{}, false
	}
	var report SkillAuditReport
	if err := json.Unmarshal(data, &report); err != nil {
		return SkillAuditReport{}, false
	}
	return report, true
}

// SkillArchiveInfo 是归档区里的一项,供界面列出与恢复。
type SkillArchiveInfo struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Archive     string    `json:"archive"`
	Origin      string    `json:"origin"`
	Locked      bool      `json:"locked,omitempty"`
	ArchivedAt  time.Time `json:"archivedAt"`
}

// SkillAuditArchives 列出某个机器人技能目录下的归档(按时间从新到旧)。
func (a *App) SkillAuditArchives(botID int) []SkillArchiveInfo {
	if a == nil || botID <= 0 {
		return nil
	}
	root := a.BotSkillDir(botID)
	if strings.TrimSpace(root) == "" {
		return nil
	}
	archiveRoot := filepath.Join(root, ".archive")
	entries, err := os.ReadDir(archiveRoot)
	if err != nil {
		return nil
	}
	out := make([]SkillArchiveInfo, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		archive := e.Name()
		id, at, ok := parseSkillArchiveName(archive, time.Now().Location())
		if !ok {
			continue
		}
		info := SkillArchiveInfo{ID: id, Archive: archive, ArchivedAt: at, Origin: SkillOriginUnknown}
		if skill, found := readSkill(filepath.Join(archiveRoot, archive), id); found {
			info.Name, info.Description = skill.Name, skill.Description
			if skill.HasMeta {
				info.Origin, info.Locked = skill.Origin, skill.Locked
			}
		}
		if info.Name == "" {
			info.Name = id
		}
		out = append(out, info)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].ArchivedAt.Equal(out[j].ArchivedAt) {
			return out[i].ArchivedAt.After(out[j].ArchivedAt)
		}
		return out[i].Archive < out[j].Archive
	})
	return out
}

// DeleteSkillArchive 彻底删除一个归档目录(不可恢复);只允许 .archive 下的一级目录。
func (a *App) DeleteSkillArchive(botID int, archive string) error {
	root := a.BotSkillDir(botID)
	if strings.TrimSpace(root) == "" {
		return fmt.Errorf("机器人 #%d 没有技能家目录", botID)
	}
	if !validSkillArchiveName(archive) {
		return fmt.Errorf("归档名非法: %q", archive)
	}
	path := filepath.Join(root, ".archive", archive)
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("归档 %s 不存在", archive)
	}
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("删除归档失败: %w", err)
	}
	return nil
}

func validSkillArchiveName(name string) bool {
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, `/\`) || name == "." {
		return false
	}
	idx := skillAuditStampPattern.FindStringIndex(name)
	return idx != nil && idx[0] > 1
}

// parseSkillArchiveName 从 <id>-<时间戳>[-N] 里拆出技能 id 与归档时间。
func parseSkillArchiveName(name string, loc *time.Location) (string, time.Time, bool) {
	if !validSkillArchiveName(name) {
		return "", time.Time{}, false
	}
	idx := skillAuditStampPattern.FindStringIndex(name)
	if idx == nil {
		return "", time.Time{}, false
	}
	id := strings.TrimSuffix(name[:idx[0]], "-")
	if id == "" || !skillAuditIDPattern.MatchString(id) {
		return "", time.Time{}, false
	}
	at, err := time.ParseInLocation("20060102T150405", name[idx[0]:idx[1]], loc)
	if err != nil {
		return "", time.Time{}, false
	}
	return id, at, true
}

// SetSkillLocked 锁定/解锁一个有来源边车的技能。
//
// 锁定后自检不会再自动合并或归档它;没有边车的旧技能不提供这个动作,
// 否则一次点击就要给用户手写的目录里塞一个新文件。
func (a *App) SetSkillLocked(b *Bot, scope, id string, locked bool) error {
	if b == nil {
		return fmt.Errorf("没有机器人")
	}
	if id == "" || id != filepath.Base(id) || strings.ContainsAny(id, `/\`) || id == "." {
		return fmt.Errorf("技能 id 非法: %q", id)
	}
	dir := ""
	for _, root := range a.SkillDirs(a.EffectiveWorkspace(b), b.ID) {
		if root.scope != scope {
			continue
		}
		target := filepath.Join(root.dir, id)
		if info, err := os.Stat(target); err == nil && info.IsDir() {
			dir = target
			break
		}
	}
	if dir == "" {
		return fmt.Errorf("技能 %s 不存在", id)
	}
	meta, found, err := ReadSkillMeta(dir)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("技能 %s 没有来源边车,不支持锁定", id)
	}
	meta.Locked = locked
	if err := WriteSkillMeta(dir, meta); err != nil {
		return err
	}
	a.InvalidateSkills()
	return nil
}
