package app

// 项目组模板：把「这个组要哪些角色、谁负责协调」写成数据，供新建项目组时一键
// 准备成员。成员机器人优先复用当前空闲的同角色模板机器人；没有才新建并安装
// 对应技能。这样既不会重复创建同款机器人，也不会绕过「一个机器人只能进一个组」。

import (
	"fmt"
	"os"
	"strings"
)

const (
	TeamTemplateSoftwareDelivery = "software-delivery"
	TeamTemplateLeanDelivery     = "lean-delivery"
)

// TeamTemplateRole 是项目组模板里的一个角色槽位。
type TeamTemplateRole struct {
	Template string `json:"template"`
	Leader   bool   `json:"leader,omitempty"`
}

// TeamTemplate 是一个项目组模板；Roles 的顺序就是界面展示顺序。
type TeamTemplate struct {
	Key         string             `json:"key"`
	Name        string             `json:"name"`
	Summary     string             `json:"summary"`
	Description string             `json:"description"`
	Roles       []TeamTemplateRole `json:"roles"`
}

var builtinTeamTemplates = []TeamTemplate{{
	Key:         TeamTemplateSoftwareDelivery,
	Name:        "软件交付组",
	Summary:     "需求、调研、实现、测试的完整交付链路",
	Description: "产品经理先澄清需求，项目经理拆解并派单，研究员提供证据，程序员实现，测试独立验收。",
	Roles: []TeamTemplateRole{
		{Template: BotRoleProductManager},
		{Template: BotRoleProjectManager, Leader: true},
		{Template: BotRoleResearcher},
		{Template: BotRoleProgrammer},
		{Template: BotRoleTester},
	},
}, {
	Key:         TeamTemplateLeanDelivery,
	Name:        "精简研发组",
	Summary:     "范围明确的小改动：统筹、实现、验收",
	Description: "项目经理拆解和跟踪，程序员实现，测试独立验收。适合范围明确、无需专门调研和产品细化的交付。",
	Roles: []TeamTemplateRole{
		{Template: BotRoleProjectManager, Leader: true},
		{Template: BotRoleProgrammer},
		{Template: BotRoleTester},
	},
}}

// BuiltinTeamTemplates 返回内置项目组模板的副本。
func BuiltinTeamTemplates() []TeamTemplate {
	out := make([]TeamTemplate, 0, len(builtinTeamTemplates))
	for _, t := range builtinTeamTemplates {
		t.Roles = append([]TeamTemplateRole(nil), t.Roles...)
		out = append(out, t)
	}
	return out
}

// TeamTemplateByKey 按 key 找内置项目组模板。
func TeamTemplateByKey(key string) *TeamTemplate {
	key = strings.TrimSpace(key)
	for _, t := range builtinTeamTemplates {
		if strings.EqualFold(t.Key, key) {
			out := t
			out.Roles = append([]TeamTemplateRole(nil), t.Roles...)
			return &out
		}
	}
	return nil
}

// CreateTeamFromTemplate 按项目组模板创建成员和项目组。
//
// in.LeaderID 和 in.Members 由模板决定，调用方填的名称、描述、工作区、组家目录、
// 隔离模式和共享插件的值保持不变。同模板、尚未加入其它项目组的机器人会被复用；
// 缺少的角色会新建，并由 newBot 安装模板技能。任何一步失败都不留下本次新建的机器人。
func (a *App) CreateTeamFromTemplate(key string, in TeamInput) (*Team, error) {
	tpl := TeamTemplateByKey(key)
	if tpl == nil {
		return nil, fmt.Errorf("项目组模板 %q 不存在", key)
	}
	if strings.TrimSpace(in.Description) == "" {
		in.Description = tpl.Description
	}
	ws, err := a.teamWorkspace(in.Workspace, 0)
	if err != nil {
		return nil, err
	}
	leaders := 0
	for _, role := range tpl.Roles {
		if role.Leader {
			leaders++
		}
	}
	if leaders != 1 {
		return nil, fmt.Errorf("项目组模板 %q 必须且有唯一的 leader 角色", tpl.Name)
	}

	var created []int
	rollback := func() {
		// DeleteBot 会顺带清掉总线订阅等内存状态；家目录是本方法刚新建的，也一并移除，
		// 不留下一批没有主人的机器人目录。
		for _, id := range created {
			home := a.BotHome(id)
			_, _ = a.DeleteBot(id)
			if strings.TrimSpace(home) != "" {
				_ = os.RemoveAll(home)
			}
		}
		a.InvalidateSkills()
	}

	members := make([]int, 0, len(tpl.Roles))
	leaderID := 0
	for _, role := range tpl.Roles {
		bt := a.BotTemplateByKey(role.Template)
		if bt == nil || !bt.Builtin {
			rollback()
			return nil, fmt.Errorf("项目组模板 %q 引用了不存在的角色模板 %q", tpl.Name, role.Template)
		}
		b := a.reusableTemplateBot(role.Template)
		if b == nil {
			nb, _, err := a.applyTemplate(Bot{Workspace: ws}, role.Template)
			if err != nil {
				rollback()
				return nil, err
			}
			nb.Name = a.NextBotName(nb.Name)
			b, err = a.newBot(nb)
			if err != nil {
				rollback()
				return nil, err
			}
			created = append(created, b.ID)
		} else if err := a.installTemplateSkills(b.ID, bt); err != nil {
			rollback()
			return nil, err
		}
		members = append(members, b.ID)
		if role.Leader {
			leaderID = b.ID
		}
	}

	in.LeaderID = leaderID
	in.Members = members
	team, err := a.CreateTeam(in)
	if err != nil {
		rollback()
		return nil, err
	}
	// 新机器人按团队成员身份启动（CreateTeam 已把 TeamID 与角色写好）；复用且已在跑的
	// 成员由 CreateTeam 的空闲重启路径处理，这里不为它们重复发启动。
	for _, id := range created {
		a.StartBot(id)
	}
	return team, nil
}

// reusableTemplateBot 找一个当前未入组、来源模板相同的机器人。
func (a *App) reusableTemplateBot(templateKey string) *Bot {
	for _, b := range a.Bots {
		if b == nil || !strings.EqualFold(strings.TrimSpace(b.Template), templateKey) {
			continue
		}
		if a.TeamOfBot(b.ID) == nil {
			return b
		}
	}
	return nil
}
