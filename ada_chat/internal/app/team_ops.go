package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// TeamSessionOps 是 team_info 给 leader 看的成员可复用会话摘要。
// 只列最近几条可用的（未归档、不在生成中、未被排队/运行中的任务占用）；
// team_assign 传 reuseSessionId 即可把新任务接在这条会话后面。
type TeamSessionOps struct {
	ID         int    `json:"id"`
	Title      string `json:"title"`
	Preview    string `json:"preview,omitempty"`
	TaskID     int    `json:"taskId,omitempty"`
	TaskStatus string `json:"taskStatus,omitempty"`
}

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
	// Sessions 只给其他成员列:不能把任务指派给自己。列表按最近更新排序，
	// 最多 teamInfoSessionLimit 条，避免把 team_info 结果撑得太大。
	Sessions []TeamSessionOps `json:"sessions,omitempty"`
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
	ItemCounts   map[string]int  `json:"itemCounts,omitempty"`
}

// CreateTeamOps 是 team/create 的输入:让发起会话的机器人自己建一个项目组。
type CreateTeamOps struct {
	Name        string `json:"name"`
	Workspace   string `json:"workspace,omitempty"`
	Description string `json:"description,omitempty"`
	Isolation   string `json:"isolation,omitempty"`
	// CreateWorkspace 为 true 且目标目录不存在时先建出来:agent 常常给的是一个
	// 还不存在的新项目目录。
	CreateWorkspace bool `json:"createWorkspace,omitempty"`
}

// CreateTeamForBot 让某个机器人创建项目组并成为 leader。
//
// 约束与理由:
//   - 一个机器人只能在一个项目组里:同时属于两个组会让「基准工作区」和团队会话
//     都出现二义;
//   - 工作区必须是**绝对路径**且是已存在的目录(或显式 createWorkspace):相对路径
//     会随进程 cwd 漂移,项目组却要长期记住它;
//   - 成功后返回 TeamOpsInfo 快照,与 team_info 同一形状,agent 可以直接接着用。
func (a *App) CreateTeamForBot(botID int, in CreateTeamOps) (TeamOpsInfo, error) {
	b := a.BotByID(botID)
	if b == nil {
		return TeamOpsInfo{}, fmt.Errorf("机器人不存在")
	}
	if t := a.TeamOfBot(botID); t != nil {
		return TeamOpsInfo{}, fmt.Errorf("机器人已在项目组「%s」里,先退出再加入", t.Name)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return TeamOpsInfo{}, fmt.Errorf("项目组名字不能为空")
	}
	ws := strings.TrimSpace(in.Workspace)
	if ws == "" {
		// 不给目录时沿用调用方自己的工作区:建组最常见的诉求就是「在我这儿组个队」。
		ws = a.EffectiveWorkspace(b)
	}
	if ws == "" {
		return TeamOpsInfo{}, fmt.Errorf("项目组工作区不能为空")
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		return TeamOpsInfo{}, fmt.Errorf("工作区路径非法: %w", err)
	}
	if _, serr := os.Stat(abs); serr != nil {
		if !in.CreateWorkspace {
			return TeamOpsInfo{}, fmt.Errorf("工作区不存在或不是文件夹: %s(需要时传 createWorkspace=true 自动创建)", abs)
		}
		if merr := os.MkdirAll(abs, 0o755); merr != nil {
			return TeamOpsInfo{}, fmt.Errorf("创建项目组工作区失败: %w", merr)
		}
	}
	if _, cerr := a.CreateTeam(TeamInput{
		Name: name, Description: in.Description, Workspace: abs,
		LeaderID: botID, Isolation: in.Isolation,
	}); cerr != nil {
		return TeamOpsInfo{}, cerr
	}
	return a.TeamInfoForBot(botID)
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
		if b.ID != botID {
			view.Sessions = a.reusableTeamSessions(b.ID, t.ID)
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
	out.ItemCounts = a.TeamItemCounts(t.ID)
	return out, nil
}

const teamInfoSessionLimit = 6

// reusableTeamSessions 返回某个成员当前可以被团队任务接续的会话。
// 普通会话和已结束的历史任务会话都可以；归档、正在生成、以及已被未结束任务
// 占用（含排队时已选中的 reuseSessionId）的不列出。按最近更新时间倒序、截断。
func (a *App) reusableTeamSessions(botID, teamID int) []TeamSessionOps {
	sessions := make([]*Session, 0)
	for _, s := range a.Sessions {
		if s == nil || s.BotID != botID || s.Archived || s.Running() {
			continue
		}
		if s.TeamID != 0 && s.TeamID != teamID {
			continue
		}
		if a.teamTaskUsingSession(s.ID, 0) != nil {
			continue
		}
		sessions = append(sessions, s)
	}
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].Updated.After(sessions[j].Updated) })
	if len(sessions) > teamInfoSessionLimit {
		sessions = sessions[:teamInfoSessionLimit]
	}
	out := make([]TeamSessionOps, 0, len(sessions))
	for _, s := range sessions {
		item := TeamSessionOps{ID: s.ID, Title: s.Title, Preview: s.Preview}
		if s.TaskID != 0 {
			if task := a.TeamTaskByID(s.TaskID); task != nil {
				item.TaskID, item.TaskStatus = task.ID, task.Status
			}
		}
		out = append(out, item)
	}
	return out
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
