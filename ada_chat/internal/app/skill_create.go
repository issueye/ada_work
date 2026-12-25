package app

// 创建技能:把 SKILL.md 写到指定机器人 / leader 编排的家目录。
//
// 落点由**技能发现规则**决定,见 skill_scope.go。技能全部落在家目录,
// 与项目目录无关——换项目不会丢技能,删项目也不会:
//   - 机器人:  <家目录>/bots/<id>/skills           —— 私有,别的机器人看不到;
//   - 编排:    <家目录>/bots/<leader id>/orchestration/skills —— 名单共享一份;
//   - 名单成员: 各自的家目录各写一份                 —— 只给选中的人。

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// SkillScopeLeaderBots 是「给名单里选中的几个成员」,落到各自家目录;其余作用域
// 与 skill_scope.go 共用同一组常量(扫描结果里的 scope 也要用同一份词)。
const SkillScopeLeaderBots = "leader-bots"

// SkillCreateInput 是创建技能的表单。
type SkillCreateInput struct {
	Name        string `json:"name"`
	ID          string `json:"id,omitempty"`
	Description string `json:"description,omitempty"`
	// Version 是 SKILL.md frontmatter 的版本；空值写默认 1.0.0。
	Version string `json:"version,omitempty"`
	// Body 是自定义正文(已带 frontmatter 之外的 Markdown);为空时写默认模板。
	// 回顾生成的技能会带正文,普通「新建技能」对话框仍走模板。
	Body string `json:"body,omitempty"`
	// Origin 是来源标记(retrospect/role/user/import);空值按 user 处理。
	// 只有 retrospect 且未被用户改过的技能会进入自动自检动作。
	Origin   string `json:"origin,omitempty"`
	Scope    string `json:"scope"`
	BotID    int    `json:"botId,omitempty"`
	LeaderID int    `json:"leaderId,omitempty"`
	BotIDs   []int  `json:"botIds,omitempty"`
}

// SkillCreateTarget 是一个解析出来的落点。
type SkillCreateTarget struct {
	// Home 是这个落点所属的家目录(绝对路径),界面用来告诉用户「写到了哪」。
	Home string `json:"home"`
	// Dir 是技能目录(绝对路径)。
	Dir string `json:"dir"`
	// Scope 是落点作用域:bot(私有)| leader(编排共享)。
	Scope string `json:"scope,omitempty"`
	// Bots 是这份技能会生效的机器人名字,供界面说明「写给谁」。
	Bots []string `json:"bots,omitempty"`
	// Shared 表示这个目录由整个编排名单共享。
	Shared bool `json:"shared,omitempty"`
}

// SkillCreateResult 是创建结果。
type SkillCreateResult struct {
	ID      string              `json:"id"`
	Targets []SkillCreateTarget `json:"targets"`
	// Written 是真正写入的 SKILL.md 路径。
	Written []string `json:"written"`
	// Existing 是已存在、按「不覆盖」跳过 的目录。
	Existing []string `json:"existing,omitempty"`
}

// skillIDPattern 与 ada_go 的 skill-helper 保持同一约束:
// 目录名只能是小写字母/数字/连字符,首字符是字母或数字。
var skillIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// DefaultSkillVersion 是新建技能未填版本时的默认值。
const DefaultSkillVersion = "1.0.0"

// skillVersionPattern 约束 SKILL.md 的单行版本值；允许 semver 与日期式版本。
var skillVersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,31}$`)

// normalizeSkillVersion 清洗版本；空值用默认版本，非法值拒绝而不是写坏 frontmatter。
func normalizeSkillVersion(raw string) (string, error) {
	version := strings.TrimSpace(raw)
	if version == "" {
		return DefaultSkillVersion, nil
	}
	if !skillVersionPattern.MatchString(version) {
		return "", fmt.Errorf("版本只能由字母、数字与 . + _ - 组成（最长 32 字，且以字母或数字开头）: %q", raw)
	}
	return version, nil
}

// CreateSkill 按作用域创建一个技能,返回解析出的落点与实际写入路径。
//
// 不覆盖已有技能:已存在就跳过并在结果里点名,不静默改写用户的内容。
func (a *App) CreateSkill(in SkillCreateInput) (SkillCreateResult, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return SkillCreateResult{}, fmt.Errorf("技能名称不能为空")
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = slugifySkillID(name)
	}
	if !skillIDPattern.MatchString(id) {
		return SkillCreateResult{}, fmt.Errorf("目录名必须是小写字母/数字/连字符: %q", id)
	}
	version, err := normalizeSkillVersion(in.Version)
	if err != nil {
		return SkillCreateResult{}, err
	}
	targets, err := a.resolveSkillTargets(in)
	if err != nil {
		return SkillCreateResult{}, err
	}
	if len(targets) == 0 {
		return SkillCreateResult{}, fmt.Errorf("没有匹配到任何目标工作区")
	}

	res := SkillCreateResult{ID: id, Targets: targets}
	origin := strings.TrimSpace(in.Origin)
	if origin == "" {
		origin = SkillOriginUser
	}
	for _, t := range targets {
		path := filepath.Join(t.Dir, "SKILL.md")
		if _, err := os.Stat(path); err == nil {
			res.Existing = append(res.Existing, path)
			continue
		}
		if err := os.MkdirAll(t.Dir, 0o755); err != nil {
			return res, fmt.Errorf("创建技能目录失败: %w", err)
		}
		content := skillTemplate(name, in.Description, version)
		if body := strings.TrimSpace(in.Body); body != "" {
			content = skillDoc(name, in.Description, version, body)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return res, fmt.Errorf("写入 %s 失败: %w", path, err)
		}
		if err := WriteSkillMeta(t.Dir, SkillMeta{
			Origin: origin, CreatedAt: a.now(), ContentHash: SkillContentHash(content),
		}); err != nil {
			return res, fmt.Errorf("写入技能来源失败: %w", err)
		}
		res.Written = append(res.Written, path)
		// 新技能要立刻可见:面板的扫描结果按目录集合缓存,不主动失效会有几秒延迟。
		a.InvalidateSkills()
	}
	if len(res.Written) == 0 {
		return res, fmt.Errorf("技能 %q 已存在,未覆盖: %s", id, strings.Join(res.Existing, ", "))
	}
	return res, nil
}

// skillDoc 把「名称 + 描述 + 正文」拼成 SKILL.md;正文没写标题时补一个。
func skillDoc(name, description, version, body string) string {
	desc := strings.TrimSpace(description)
	body = strings.TrimSpace(body)
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("name: " + name + "\n")
	b.WriteString("description: " + desc + "\n")
	b.WriteString("version: " + version + "\n")
	b.WriteString("---\n\n")
	if !strings.HasPrefix(body, "#") {
		b.WriteString("# " + name + "\n\n")
	}
	b.WriteString(body)
	b.WriteString("\n")
	return b.String()
}

// PreviewSkillTargets 只解析落点、不落盘,供界面在保存前预览。
//
// 与 CreateSkill 共用同一份 resolveSkillTargets:预览与真正写入必须一致,
// 两套解析会让「看到的目录」和「写进去的目录」不同。
func (a *App) PreviewSkillTargets(in SkillCreateInput) ([]SkillCreateTarget, error) {
	if strings.TrimSpace(in.Name) == "" && strings.TrimSpace(in.ID) == "" {
		return nil, fmt.Errorf("还没填名称")
	}
	if id := strings.TrimSpace(in.ID); id != "" && !skillIDPattern.MatchString(id) {
		return nil, fmt.Errorf("目录名必须是小写字母/数字/连字符: %q", id)
	}
	return a.resolveSkillTargets(in)
}

// resolveSkillTargets 把表单解析成去重后的家目录落点。
func (a *App) resolveSkillTargets(in SkillCreateInput) ([]SkillCreateTarget, error) {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = slugifySkillID(in.Name)
	}
	switch strings.TrimSpace(in.Scope) {
	case SkillScopeBot, "":
		bot := a.BotByID(in.BotID)
		if bot == nil {
			return nil, fmt.Errorf("机器人不存在")
		}
		return []SkillCreateTarget{{
			Home:  a.BotHome(bot.ID),
			Dir:   filepath.Join(a.BotSkillDir(bot.ID), id),
			Scope: SkillScopeBot,
			Bots:  []string{bot.Name},
		}}, nil

	case SkillScopeLeader:
		o := a.OrchestrationOf(in.LeaderID)
		if o == nil {
			return nil, fmt.Errorf("编排不存在")
		}
		return []SkillCreateTarget{{
			Home:   a.OrchHome(in.LeaderID),
			Dir:    filepath.Join(a.OrchSkillDir(in.LeaderID), id),
			Scope:  SkillScopeLeader,
			Bots:   a.orchMemberNames(o),
			Shared: true,
		}}, nil

	case SkillScopeLeaderBots:
		o := a.OrchestrationOf(in.LeaderID)
		if o == nil {
			return nil, fmt.Errorf("编排不存在")
		}
		if len(in.BotIDs) == 0 {
			return nil, fmt.Errorf("请至少选择一个成员")
		}
		// 每个成员各写自己家目录:只给选中的人,不波及名单里其他人。
		out := make([]SkillCreateTarget, 0, len(in.BotIDs))
		seen := map[int]bool{}
		for _, bid := range in.BotIDs {
			if !o.HasMember(bid) {
				return nil, fmt.Errorf("机器人 #%d 不在 leader #%d 的名单里", bid, in.LeaderID)
			}
			if seen[bid] {
				continue
			}
			seen[bid] = true
			bot := a.BotByID(bid)
			if bot == nil {
				continue
			}
			out = append(out, SkillCreateTarget{
				Home:  a.BotHome(bot.ID),
				Dir:   filepath.Join(a.BotSkillDir(bot.ID), id),
				Scope: SkillScopeBot,
				Bots:  []string{bot.Name},
			})
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("选中的成员都没有家目录")
		}
		return out, nil

	default:
		return nil, fmt.Errorf("未知作用域: %q", in.Scope)
	}
}

// orchMemberNames 返回编排名单成员名(排序去重)。
func (a *App) orchMemberNames(o *Orchestration) []string {
	if o == nil {
		return nil
	}
	out := make([]string, 0, len(o.Members))
	for _, m := range o.Members {
		if b := a.BotByID(m.BotID); b != nil {
			out = append(out, b.Name)
		}
	}
	sort.Strings(out)
	return out
}

// slugifySkillID 从名称生成目录名:保留 ASCII 字母数字,其余折成连字符。
//
// 中文名会整段丢掉,于是可能得到空串——那由调用方报「请填目录名」,
// 而不是替用户瞎编一个(如 skill-1),否则同名的两个技能会撞车。
func slugifySkillID(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == ' ' || r == '/':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// skillTemplate 是新建技能的 SKILL.md 骨架,与 skill-helper 的 skill_scaffold 同形:
// 开头 YAML 头里 name/description 供扫描与 autoInject 读取。
func skillTemplate(name, description, version string) string {
	desc := strings.TrimSpace(description)
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("name: " + name + "\n")
	b.WriteString("description: " + desc + "\n")
	b.WriteString("version: " + version + "\n")
	b.WriteString("---\n\n")
	b.WriteString("# " + name + "\n\n")
	if desc != "" {
		b.WriteString(desc + "\n\n")
	}
	b.WriteString("在这里写触发条件、步骤与注意事项;附带文件可放在 references/、scripts/ 下。\n")
	return b.String()
}
