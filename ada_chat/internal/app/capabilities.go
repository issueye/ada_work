package app

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Capabilities 是 agent 在 RPC initialize 扩展里报告的能力清单。
//
// 它只描述 agent 进程装了哪些工具与插件;技能属于工作区,由 Skills 单独扫描。
// nil 表示对端没有报告(非 ada 的 RPC agent),界面显示「未知」而不是 0。
type Capabilities struct {
	// RuntimeVersion/RuntimeCommit 是 agent 运行时(ada.exe)版本与构建提交;
	// 旧运行时为空。与桌面自身提交不一致时界面明示,避免旧运行时静默跑旧插件逻辑。
	RuntimeVersion string   `json:"runtimeVersion,omitempty"`
	RuntimeCommit  string   `json:"runtimeCommit,omitempty"`
	Tools          []string `json:"tools,omitempty"`
	Plugins        []string `json:"plugins,omitempty"`
	// ToolDetails/PluginDetails 是 agent 在 hello 里附带的展示明细。旧 agent
	// 可能只报名字：界面按 Tools/Plugins 兜底，仍显示名称但不编造说明。
	ToolDetails   []CapTool   `json:"toolDetails,omitempty"`
	PluginDetails []CapPlugin `json:"pluginDetails,omitempty"`
}

// CapTool 是工具明细。Input 是 JSON Schema 原始对象（属性与 required 可展示）。
type CapTool struct {
	Name      string         `json:"name"`
	Summary   string         `json:"summary,omitempty"`
	ReadOnly  bool           `json:"readOnly,omitempty"`
	TimeoutMs int64          `json:"timeoutMs,omitempty"`
	Source    string         `json:"source,omitempty"`
	Tags      []string       `json:"tags,omitempty"`
	Input     map[string]any `json:"input,omitempty"`
}

// CapPlugin 是已装配插件在清单里的展示资料；ID 是唯一稳定键。
type CapPlugin struct {
	ID          string   `json:"id"`
	Name        string   `json:"name,omitempty"`
	Version     string   `json:"version,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Description string   `json:"description,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	Trust       string   `json:"trust,omitempty"`
	Caps        []string `json:"caps,omitempty"`
	Provide     []string `json:"provide,omitempty"`
	Requires    []string `json:"requires,omitempty"`
	Optional    []string `json:"optional,omitempty"`
	// Tools 是插件注册的工具名（来自工具注册表的 source == 插件 id）。
	Tools []string `json:"tools,omitempty"`
	// Skills 是插件清单声明的自带技能。
	Skills []CapPluginSkill `json:"skills,omitempty"`
	// Readme 是插件目录 README.md 的正文。
	Readme string `json:"readme,omitempty"`
	// Degradation 是清单 degradation 自声明透传;旧 agent 不报。
	Degradation *CapPluginDegradation `json:"degradation,omitempty"`
}

// CapPluginDegradation 是 degradation 声明线形状。
type CapPluginDegradation struct {
	Group string `json:"group"`
	Name  string `json:"name,omitempty"`
	Loss  string `json:"loss"`
	Order int    `json:"order,omitempty"`
}

// CapPluginSkill 是插件自带技能的展示说明。
type CapPluginSkill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// SkillInfo 是技能目录里的一个技能:目录名是 id,名称与描述取自 SKILL.md 头。
type SkillInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Version 是 SKILL.md frontmatter 的 version 字段（如 1.0.0）；旧技能为空。
	Version string `json:"version,omitempty"`
	// Scope 是作用域:workspace(项目目录) | leader(编排共享) | bot(只给这个机器人)。
	Scope string `json:"scope,omitempty"`
	// Origin 是来源:retrospect(回顾生成) | role(角色模板) | user | import | unknown。
	Origin string `json:"origin,omitempty"`
	// UsageCount/LastUsedAt 来自技能边车;skill_show 每次读技能时回填。
	UsageCount int       `json:"usageCount,omitempty"`
	LastUsedAt time.Time `json:"lastUsedAt,omitempty"`
	// Locked 表示用户锁定,不再参与自检自动动作。
	Locked bool `json:"locked,omitempty"`
	// HasMeta 表示有来源边车;没有边车的旧技能只能报告,不能在界面里锁定。
	HasMeta bool `json:"hasMeta,omitempty"`
}

// skillsTTL 是技能扫描的缓存时长:面板每帧都读它,不能每帧扫盘,但也不能
// 让用户新加的技能永远看不见。
const skillsTTL = 3 * time.Second

// skillsEntry 是一份按「目录集合」缓存的技能清单。
type skillsEntry struct {
	at   time.Time
	list []SkillInfo
}

// Skills 返回某个项目目录里的共享技能(不含组与机器人私有目录)。
func (a *App) Skills(project string) []SkillInfo {
	return a.skillsCached(a.SkillDirs(project, 0))
}

// SkillsForBot 返回某个机器人看得见的技能:项目技能 + 组技能 + 它自己的。
//
// 私有与组技能直接来自家目录(与项目目录无关),项目技能用 EffectiveWorkspace:
// 任务副本里的成员仍然要看得到自己项目仓库里的技能。
func (a *App) SkillsForBot(b *Bot) []SkillInfo {
	if b == nil {
		return nil
	}
	return a.skillsCached(a.SkillDirs(a.EffectiveWorkspace(b), b.ID))
}

// skillsCached 按目录集合缓存扫描结果;键就是目录集合本身,换项目/换组自然变键。
func (a *App) skillsCached(dirs []skillDir) []SkillInfo {
	if len(dirs) == 0 {
		return nil
	}
	key := skillCacheKey(dirs)
	now := a.now()
	a.skillsMu.Lock()
	if e, ok := a.skillsCache[key]; ok && now.Sub(e.at) < skillsTTL {
		list := e.list
		a.skillsMu.Unlock()
		return list
	}
	a.skillsMu.Unlock()

	list := scanSkills(dirs)
	a.skillsMu.Lock()
	if a.skillsCache == nil {
		a.skillsCache = map[string]skillsEntry{}
	}
	a.skillsCache[key] = skillsEntry{at: now, list: list}
	a.skillsMu.Unlock()
	return list
}

// skillCacheKey 把目录集合折成一个键:作用域 + 绝对路径,顺序敏感。
func skillCacheKey(dirs []skillDir) string {
	var b strings.Builder
	for _, d := range dirs {
		b.WriteString(d.scope)
		b.WriteByte(':')
		b.WriteString(d.dir)
		b.WriteByte('|')
	}
	return b.String()
}

// InvalidateSkills 清空技能缓存;用户手动刷新、写入或换了项目/家目录后调用。
//
// 缓存规模很小(每个「项目 + 机器人」一份),整体清比按前缀算键更不容易漏。
func (a *App) InvalidateSkills() {
	a.skillsMu.Lock()
	a.skillsCache = map[string]skillsEntry{}
	a.skillsMu.Unlock()
}

// ScanSkills 扫描某个项目目录里的共享技能根。
func ScanSkills(project string) []SkillInfo {
	return scanSkills(dirListForProject(project))
}

// dirListForProject 是纯函数版本的项目技能目录表(给没有 App 的调用方用)。
func dirListForProject(project string) []skillDir {
	if strings.TrimSpace(project) == "" {
		return nil
	}
	out := make([]skillDir, 0, len(skillRoots))
	for _, r := range skillRoots {
		out = append(out, skillDir{SkillScopeWorkspace, filepath.Join(project, r)})
	}
	return out
}

// scanSkills 扫若干个技能根:每个下一层目录里有 SKILL.md(或 skill.md)
// 就是一个技能。同名技能在不同作用域下各算一个(它们的 scope 不同);
// 读不到 SKILL.md 的目录跳过。
func scanSkills(dirs []skillDir) []SkillInfo {
	out := make([]SkillInfo, 0, 8)
	seen := make(map[string]bool, 8)
	for _, r := range dirs {
		if strings.TrimSpace(r.dir) == "" {
			continue
		}
		entries, err := os.ReadDir(r.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			key := r.scope + "/" + e.Name()
			if seen[key] {
				continue
			}
			info, ok := readSkill(filepath.Join(r.dir, e.Name()), e.Name())
			if !ok {
				continue
			}
			info.Scope = r.scope
			seen[key] = true
			out = append(out, info)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// skillHeadLimit 是读取 SKILL.md 的上限:面板只要头部的 name/description,
// 不把整篇技能正文读进内存。
const skillHeadLimit = 8 << 10

// readSkill 读取一个技能目录里的 SKILL.md 头部;没有该文件时返回 false。
func readSkill(dir, id string) (SkillInfo, bool) {
	for _, name := range []string{"SKILL.md", "skill.md"} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(f, skillHeadLimit))
		_ = f.Close()
		if rerr != nil {
			continue
		}
		title, desc, version := parseSkillHead(string(raw))
		if title == "" {
			title = id
		}
		info := SkillInfo{ID: id, Name: title, Description: desc, Version: version, Origin: SkillOriginUnknown}
		// 边车解释「这个技能是谁生成的、用过几次、用户有没有锁定」。
		// 读失败不阻塞技能清单:按未知来源展示。
		if meta, found, _ := ReadSkillMeta(dir); found {
			info.HasMeta = true
			info.Origin = normalizeSkillOrigin(meta.Origin)
			info.UsageCount = meta.UsageCount
			info.LastUsedAt = meta.LastUsedAt
			info.Locked = meta.Locked
		}
		return info, true
	}
	return SkillInfo{}, false
}

// parseSkillHead 解析 SKILL.md 头部的简单 key: value;规则与 TS 的 skill-helper 一致,
// 只取 name 与 description,正文不读——面板只需要名称与一行描述。
func parseSkillHead(raw string) (name, description, version string) {
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	text = strings.TrimPrefix(text, "\ufeff")
	if !strings.HasPrefix(text, "---\n") {
		return "", "", ""
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return "", "", ""
	}
	head := text[4 : 4+end]
	for _, line := range strings.Split(head, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		value = strings.TrimSuffix(strings.TrimPrefix(value, `"`), `"`)
		value = strings.TrimSuffix(strings.TrimPrefix(value, "'"), "'")
		switch key {
		case "name":
			name = value
		case "description":
			description = value
		case "version":
			version = value
		}
	}
	return name, description, version
}
