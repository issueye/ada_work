package app

import "fmt"

// TeamMemberOps 是 team/info 返回的成员快照。
type TeamMemberOps struct {
	BotID      int    `json:"botId"`
	Name       string `json:"name"`
	Role       string `json:"role"`
	State      string `json:"state"`
	Model      string `json:"model,omitempty"`
	Thinking   string `json:"thinking,omitempty"`
	Permission string `json:"permission"`
	Workspace  string `json:"workspace,omitempty"`
}

// TeamOpsInfo 是 team/info 返回的项目组只读视图。
type TeamOpsInfo struct {
	ID           int             `json:"id"`
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	Workspace    string          `json:"workspace"`
	LeaderID     int             `json:"leaderId"`
	Isolation    string          `json:"isolation"`
	SharePlugins bool            `json:"sharePlugins"`
	Self         TeamMemberOps   `json:"self"`
	Members      []TeamMemberOps `json:"members"`
	MemoryCount  int             `json:"memoryCount"`
	MemoryError  string          `json:"memoryError,omitempty"`
	TaskCounts   map[string]int  `json:"taskCounts,omitempty"`
}

// TeamInfoForBot 返回机器人所在项目组的只读快照；非成员返回错误。
func (a *App) TeamInfoForBot(botID int) (TeamOpsInfo, error) {
	t := a.TeamOfBot(botID)
	if t == nil {
		return TeamOpsInfo{}, fmt.Errorf("当前机器人不在项目组里")
	}
	out := TeamOpsInfo{
		ID: t.ID, Name: t.Name, Description: t.Description, Workspace: t.Workspace,
		LeaderID: t.LeaderID, Isolation: normalizeTeamIsolation(t.Isolation), SharePlugins: t.SharePlugins,
		TaskCounts: map[string]int{},
	}
	for _, m := range t.Members {
		b := a.BotByID(m.BotID)
		if b == nil {
			continue
		}
		view := TeamMemberOps{
			BotID: b.ID, Name: b.Name, Role: m.Role, State: botStateLabel(b.State),
			Model: b.Model, Thinking: b.Thinking, Permission: EffectivePermission(b.Permission),
			Workspace: a.EffectiveWorkspace(b),
		}
		if b.ID == botID {
			out.Self = view
		}
		out.Members = append(out.Members, view)
	}
	if out.Self.BotID == 0 {
		return TeamOpsInfo{}, fmt.Errorf("当前机器人不在项目组里")
	}
	if info, err := a.TeamMemoryList(t.ID, "", 1); err == nil {
		out.MemoryCount = info.Count
	} else {
		out.MemoryError = err.Error()
	}
	for _, task := range a.Tasks {
		if task != nil && task.TeamID == t.ID {
			out.TaskCounts[task.Status]++
		}
	}
	return out, nil
}

// botStateLabel 是 bot/info 与团队面板共用的状态中文名。
func botStateLabel(s BotState) string {
	switch s {
	case BotStarting:
		return "启动中"
	case BotRunning:
		return "运行中"
	case BotError:
		return "失败"
	default:
		return "已停止"
	}
}
