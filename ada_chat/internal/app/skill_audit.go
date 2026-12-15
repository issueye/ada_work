package app

// skill_audit.go 是「机器人技能定期自检」的第一刀:只盘点、只报告,不改文件。
//
// 纯确定性规则(完全相同/近重复/过期/损坏)先落地,所有破坏性动作留给下一刀
// (模型判定 + 执行器)。报告写到 <bot home>/data/skill-audit.json 与 .jsonl,
// 不写进模型会话——自检本身不该污染对话。
//
// 安全边界:只有 origin=retrospect、未被用户改过(内容指纹一致)、未 locked 的
// 技能才会被标成 Auto;其它一律只报告。

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	skillAuditBodyLimit           = 64 << 10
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
}

// DefaultSkillAuditConfig 返回默认自检策略。
func DefaultSkillAuditConfig() SkillAuditConfig {
	return SkillAuditConfig{
		Enabled: true, Interval: DefaultSkillAuditInterval,
		StaleAfter: DefaultSkillAuditStaleAfter, NearDuplicate: DefaultSkillAuditNearDupRatio,
		MaxSkills: DefaultSkillAuditMaxSkills,
	}
}

// SkillAuditConfigFromEnv 读取宿主环境变量:
//
//	ADA_SKILL_AUDIT=off|0|false     关闭
//	ADA_SKILL_AUDIT_INTERVAL=168h   扫描周期
//	ADA_SKILL_AUDIT_STALE=4320h     过期阈值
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
	return cfg.normalize()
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

// SkillAuditReport 是一个机器人一次盘点的结果。
type SkillAuditReport struct {
	BotID       int                 `json:"botId"`
	GeneratedAt time.Time           `json:"generatedAt"`
	Total       int                 `json:"total"`
	Origins     map[string]int      `json:"origins,omitempty"`
	Findings    []SkillAuditFinding `json:"findings,omitempty"`
	Skipped     []string            `json:"skipped,omitempty"`
}

// StartSkillAuditLoop 启动常驻自检循环;只写报告,不改技能。
func (a *App) StartSkillAuditLoop(cfg SkillAuditConfig) func() {
	cfg = cfg.normalize()
	if !cfg.Enabled {
		return func() {}
	}
	stop := make(chan struct{})
	var once sync.Once
	go func() {
		ticker := time.NewTicker(cfg.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				a.RunSkillAuditOnce(now, cfg)
			}
		}
	}()
	return func() { once.Do(func() { close(stop) }) }
}

// RunSkillAuditOnce 立即盘点所有机器人并写报告;返回报告副本(测试与诊断用)。
func (a *App) RunSkillAuditOnce(now time.Time, cfg SkillAuditConfig) []SkillAuditReport {
	cfg = cfg.normalize()
	if !cfg.Enabled || a == nil {
		return nil
	}
	type target struct {
		id   int
		home string
		dir  string
	}
	var targets []target
	// 机器人列表由 UI 线程独占,先取快照;文件扫描与写报告都在快照上做。
	a.apply(func() {
		for _, b := range a.Bots {
			if b == nil {
				continue
			}
			dir := a.BotSkillDir(b.ID)
			if strings.TrimSpace(dir) == "" {
				continue
			}
			targets = append(targets, target{id: b.ID, home: a.BotHome(b.ID), dir: dir})
		}
	})
	var reports []SkillAuditReport
	for _, t := range targets {
		report, err := scanSkillAudit(t.id, t.dir, now, cfg)
		if err != nil {
			continue
		}
		if err := writeSkillAuditReport(t.home, report); err != nil {
			// 报告写失败不阻塞其它机器人;下一次再写。
			continue
		}
		reports = append(reports, report)
	}
	return reports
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
		title, desc := parseSkillHead(raw)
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
