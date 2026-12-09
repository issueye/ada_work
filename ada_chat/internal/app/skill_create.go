package app

// 创建技能:把 SKILL.md 写到指定机器人 / 项目组 / 项目组里的机器人的工作区。
//
// 为什么作用域落在「工作区」:技能是**目录数据**,发现规则是扫
// <workspace>/skills/<id>/SKILL.md(见 ScanSkills),没有别的注册表。
// 所以「为谁创建」最终一定化成「写到哪些工作区」——这里把这一步做成显式的,
// 并把解析结果回给界面预览,避免用户以为选中了某个机器人就等于写到了别处。
//
// 三种作用域的实际落点:
//   - 机器人:  EffectiveWorkspace(bot) —— 它真正读的那个目录;
//   - 项目组:  team.Workspace          —— 组基准,成员共享一份;
//   - 组内成员: 各自 EffectiveWorkspace —— 但组成员共享组基准,
//                所以选中的成员通常会**合并成同一个目录**;这里去重并如实说明。
//
// 最后一行的重合是设计的必然,不是 bug:技能发现只看工作区,而组员的工作区
// 就是组基准。要「只给某个组员而不给别人」的技能,当前模型表达不了。

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// 技能作用域。
const (
	// SkillScopeBot 只写给一个机器人(按它的实际工作区)。
	SkillScopeBot = "bot"
	// SkillScopeTeam 写给整个项目组(组基准工作区,成员共享)。
	SkillScopeTeam = "team"
	// SkillScopeTeamBots 写给项目组里选中的成员(按各自实际工作区,去重)。
	SkillScopeTeamBots = "team-bots"
)

// SkillCreateInput 是创建技能的表单。
type SkillCreateInput struct {
	Name        string `json:"name"`
	ID          string `json:"id,omitempty"`
	Description string `json:"description,omitempty"`
	Scope       string `json:"scope"`
	BotID       int    `json:"botId,omitempty"`
	TeamID      int    `json:"teamId,omitempty"`
	BotIDs      []int  `json:"botIds,omitempty"`
}

// SkillCreateTarget 是一个解析出来的落点。
type SkillCreateTarget struct {
	// Workspace 是目标工作区(绝对路径)。
	Workspace string `json:"workspace"`
	// Dir 是技能目录 <workspace>/skills/<id>。
	Dir string `json:"dir"`
	// Bots 是这份技能会生效的机器人名字,供界面说明「写给谁」。
	Bots []string `json:"bots,omitempty"`
	// Shared 表示这个目录由多名成员共享(项目组基准工作区)。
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
	targets, err := a.resolveSkillTargets(in)
	if err != nil {
		return SkillCreateResult{}, err
	}
	if len(targets) == 0 {
		return SkillCreateResult{}, fmt.Errorf("没有匹配到任何目标工作区")
	}

	res := SkillCreateResult{ID: id, Targets: targets}
	for _, t := range targets {
		path := filepath.Join(t.Dir, "SKILL.md")
		if _, err := os.Stat(path); err == nil {
			res.Existing = append(res.Existing, path)
			continue
		}
		if err := os.MkdirAll(t.Dir, 0o755); err != nil {
			return res, fmt.Errorf("创建技能目录失败: %w", err)
		}
		if err := os.WriteFile(path, []byte(skillTemplate(name, in.Description)), 0o644); err != nil {
			return res, fmt.Errorf("写入 %s 失败: %w", path, err)
		}
		res.Written = append(res.Written, path)
		// 新技能要立刻可见:面板的扫描结果按工作区缓存,不主动失效会有几秒延迟。
		a.InvalidateSkills(t.Workspace)
	}
	if len(res.Written) == 0 {
		return res, fmt.Errorf("技能 %q 已存在,未覆盖: %s", id, strings.Join(res.Existing, ", "))
	}
	return res, nil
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

// resolveSkillTargets 把表单解析成去重后的工作区落点。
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
		ws := a.EffectiveWorkspace(bot)
		if strings.TrimSpace(ws) == "" {
			return nil, fmt.Errorf("机器人 %q 没有工作区", bot.Name)
		}
		t := SkillCreateTarget{Workspace: ws, Dir: filepath.Join(ws, "skills", id), Bots: []string{bot.Name}}
		if team := a.TeamOfBot(bot.ID); team != nil {
			t.Shared = true
			t.Bots = a.teamMemberNames(team)
		}
		return []SkillCreateTarget{t}, nil

	case SkillScopeTeam:
		team := a.TeamByID(in.TeamID)
		if team == nil {
			return nil, fmt.Errorf("项目组不存在")
		}
		if strings.TrimSpace(team.Workspace) == "" {
			return nil, fmt.Errorf("项目组 %q 没有基准工作区", team.Name)
		}
		return []SkillCreateTarget{{
			Workspace: team.Workspace,
			Dir:       filepath.Join(team.Workspace, "skills", id),
			Bots:      a.teamMemberNames(team),
			Shared:    true,
		}}, nil

	case SkillScopeTeamBots:
		team := a.TeamByID(in.TeamID)
		if team == nil {
			return nil, fmt.Errorf("项目组不存在")
		}
		if len(in.BotIDs) == 0 {
			return nil, fmt.Errorf("请至少选择一个成员")
		}
		// 按工作区去重:组成员共享组基准,选多人通常落成同一个目录。
		byWS := map[string]*SkillCreateTarget{}
		var order []string
		for _, bid := range in.BotIDs {
			if !team.HasMember(bid) {
				return nil, fmt.Errorf("机器人 #%d 不在项目组 %q 里", bid, team.Name)
			}
			bot := a.BotByID(bid)
			if bot == nil {
				continue
			}
			ws := a.EffectiveWorkspace(bot)
			if strings.TrimSpace(ws) == "" {
				continue
			}
			if t, ok := byWS[ws]; ok {
				t.Bots = append(t.Bots, bot.Name)
				continue
			}
			byWS[ws] = &SkillCreateTarget{
				Workspace: ws, Dir: filepath.Join(ws, "skills", id),
				Bots: []string{bot.Name}, Shared: true,
			}
			order = append(order, ws)
		}
		if len(order) == 0 {
			return nil, fmt.Errorf("选中的成员都没有可用工作区")
		}
		out := make([]SkillCreateTarget, 0, len(order))
		for _, ws := range order {
			out = append(out, *byWS[ws])
		}
		return out, nil

	default:
		return nil, fmt.Errorf("未知作用域: %q", in.Scope)
	}
}

// teamMemberNames 返回项目组成员名(按加入顺序,去重)。
func (a *App) teamMemberNames(t *Team) []string {
	if t == nil {
		return nil
	}
	out := make([]string, 0, len(t.Members))
	for _, m := range t.Members {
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
func skillTemplate(name, description string) string {
	desc := strings.TrimSpace(description)
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("name: " + name + "\n")
	b.WriteString("description: " + desc + "\n")
	b.WriteString("---\n\n")
	b.WriteString("# " + name + "\n\n")
	if desc != "" {
		b.WriteString(desc + "\n\n")
	}
	b.WriteString("在这里写触发条件、步骤与注意事项;附带文件可放在 references/、scripts/ 下。\n")
	return b.String()
}
