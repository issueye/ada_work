package app

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Capabilities 是 agent 在 ACP initialize 扩展里报告的能力清单。
//
// 它只描述 agent 进程装了哪些工具与插件;技能属于工作区,由 Skills 单独扫描。
// nil 表示对端没有报告(非 ada 的 ACP agent),界面显示「未知」而不是 0。
type Capabilities struct {
	Tools   []string `json:"tools,omitempty"`
	Plugins []string `json:"plugins,omitempty"`
}

// SkillInfo 是技能目录里的一个技能:目录名是 id,名称与描述取自 SKILL.md 头。
type SkillInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Scope 是作用域:workspace(工作区/项目组共享)| bot(只给这个机器人)。
	Scope string `json:"scope,omitempty"`
}

// skillRoots 是工作区共享技能根,与 ada_go 的 skill-helper 保持一致:
// 工作区的 skills/ 与隐藏目录 .ada/skills/。
var skillRoots = []string{"skills", filepath.Join(".ada", "skills")}

// 技能作用域取值,与 ada_go 的 skill id 前缀同名。
const (
	// SkillScopeWorkspace 表示工作区(含项目组基准)共享。
	SkillScopeWorkspace = "workspace"
	// SkillScopeBotDir 表示只给一个机器人私有。
	SkillScopeBotDir = "bot"
)

// skillsTTL 是技能扫描的缓存时长:面板每帧都读它,不能每帧扫盘,但也不能
// 让用户新加的技能永远看不见。
const skillsTTL = 3 * time.Second

// skillsEntry 是一份按工作区缓存的技能清单。
type skillsEntry struct {
	at   time.Time
	list []SkillInfo
}

// Skills 返回某个工作区的技能清单(不含任何机器人的私有目录)。
func (a *App) Skills(workspace string) []SkillInfo {
	return a.skillsCached(workspace, "")
}

// SkillsForBot 返回某个机器人看得见的技能:工作区共享根 + 它的私有目录。
//
// 私有目录按 EffectiveWorkspace 定位:任务副本里也会复制一份 .ada/bot-skills,
// 所以在副本里工作的成员照样能看到自己的技能。
func (a *App) SkillsForBot(b *Bot) []SkillInfo {
	if b == nil {
		return nil
	}
	ws := a.EffectiveWorkspace(b)
	return a.skillsCached(ws, BotSkillDir(ws, b.ID))
}

// skillsCached 按「工作区 + 私有目录」缓存扫描结果。
func (a *App) skillsCached(workspace, botDir string) []SkillInfo {
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		return nil
	}
	key := workspace + "|" + botDir
	now := a.now()
	a.skillsMu.Lock()
	if e, ok := a.skillsCache[key]; ok && now.Sub(e.at) < skillsTTL {
		list := e.list
		a.skillsMu.Unlock()
		return list
	}
	a.skillsMu.Unlock()

	list := scanSkills(workspace, botDir)
	a.skillsMu.Lock()
	if a.skillsCache == nil {
		a.skillsCache = map[string]skillsEntry{}
	}
	a.skillsCache[key] = skillsEntry{at: now, list: list}
	a.skillsMu.Unlock()
	return list
}

// InvalidateSkills 丢掉某个工作区的技能缓存;用户手动刷新或写入后调用。
//
// 缓存键是「工作区|私有目录」,所以按工作区前缀清,不能只删一个精确键——
// 否则带私有目录的那份不会失效,刷新看起来没反应。
func (a *App) InvalidateSkills(workspace string) {
	prefix := strings.TrimSpace(workspace) + "|"
	a.skillsMu.Lock()
	for k := range a.skillsCache {
		if strings.HasPrefix(k, prefix) {
			delete(a.skillsCache, k)
		}
	}
	a.skillsMu.Unlock()
}

// ScanSkills 扫描工作区的共享技能根。
func ScanSkills(workspace string) []SkillInfo { return scanSkills(workspace, "") }

// ScanSkillsForBot 扫描工作区共享根 + 某个机器人的私有目录。
func ScanSkillsForBot(workspace string, botID int) []SkillInfo {
	if botID <= 0 {
		return scanSkills(workspace, "")
	}
	return scanSkills(workspace, BotSkillDir(workspace, botID))
}

// scanSkills 扫若干个技能根:每个下一层目录里有 SKILL.md(或 skill.md)
// 就是一个技能。同名技能在不同作用域下各算一个(它们的 scope 不同);
// 读不到 SKILL.md 的目录跳过。
func scanSkills(workspace, botDir string) []SkillInfo {
	if strings.TrimSpace(workspace) == "" {
		return nil
	}
	type root struct{ scope, dir string }
	roots := make([]root, 0, len(skillRoots)+1)
	for _, r := range skillRoots {
		roots = append(roots, root{SkillScopeWorkspace, filepath.Join(workspace, r)})
	}
	if strings.TrimSpace(botDir) != "" {
		roots = append(roots, root{SkillScopeBotDir, botDir})
	}
	out := make([]SkillInfo, 0, 8)
	seen := make(map[string]bool, 8)
	for _, r := range roots {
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
		title, desc := parseSkillHead(string(raw))
		if title == "" {
			title = id
		}
		return SkillInfo{ID: id, Name: title, Description: desc}, true
	}
	return SkillInfo{}, false
}

// parseSkillHead 解析 SKILL.md 头部的简单 key: value;规则与 TS 的 skill-helper 一致,
// 只取 name 与 description,正文不读——面板只需要名称与一行描述。
func parseSkillHead(raw string) (name, description string) {
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	text = strings.TrimPrefix(text, "\ufeff")
	if !strings.HasPrefix(text, "---\n") {
		return "", ""
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return "", ""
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
		}
	}
	return name, description
}
