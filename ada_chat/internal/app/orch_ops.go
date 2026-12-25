package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ada_chat/internal/memory"
)

// OrchSessionInfo 是 bot_task_info 给 leader 看的成员可复用会话摘要。
// 只列最近几条可用的（未归档、不在生成中、未被排队/运行中的任务占用）；
// bot_task_assign 传 reuseSessionId 即可把新任务接在这条会话后面。
type OrchSessionInfo struct {
	ID         int    `json:"id"`
	Title      string `json:"title"`
	Preview    string `json:"preview,omitempty"`
	TaskID     int    `json:"taskId,omitempty"`
	TaskStatus string `json:"taskStatus,omitempty"`
}

// OrchMemberInfo 是 bot_task_info 返回的成员快照。
type OrchMemberInfo struct {
	BotID      int    `json:"botId"`
	Name       string `json:"name"`
	Role       string `json:"role"`
	State      string `json:"state"`
	Model      string `json:"model,omitempty"`
	Thinking   string `json:"thinking,omitempty"`
	Permission string `json:"permission"`
	Workspace  string `json:"workspace,omitempty"`
	// Sessions 只给其他成员列:不能把任务指派给自己。列表按最近更新排序，
	// 最多 orchInfoSessionLimit 条，避免把 bot_task_info 结果撑得太大。
	Sessions []OrchSessionInfo `json:"sessions,omitempty"`
}

// BotTaskInfo 是 bot_task_info 返回的编排只读视图。LeaderID 即编排拥有者,
// 没有单独的组 id/组名;Name 是 leader 机器人的名字,仅供展示。
type BotTaskInfo struct {
	LeaderID     int              `json:"leaderId"`
	Name         string           `json:"name"`
	Workspace    string           `json:"workspace"`
	Isolation    string           `json:"isolation"`
	SharePlugins bool             `json:"sharePlugins"`
	Self         OrchMemberInfo   `json:"self"`
	Members      []OrchMemberInfo `json:"members"`
	MemoryCount  int              `json:"memoryCount"`
	MemoryError  string           `json:"memoryError,omitempty"`
	TaskCounts   map[string]int   `json:"taskCounts,omitempty"`
}

// CreateOrchOps 是 bot_task_create 的输入:让发起会话的机器人给自己建编排。
type CreateOrchOps struct {
	Workspace string `json:"workspace,omitempty"`
	Isolation string `json:"isolation,omitempty"`
	// Members 是初始名单的成员 botId(不含自己;自己自动是 leader)。
	Members []int `json:"members,omitempty"`
	// CreateWorkspace 为 true 且目标目录不存在时先建出来:agent 常常给的是一个
	// 还不存在的新项目目录。
	CreateWorkspace bool `json:"createWorkspace,omitempty"`
}

// CreateOrchForBot 让某个机器人给自己创建编排并自任 leader。
// 已有编排时按输入更新基准/隔离/名单(名单给了才覆盖)。成功后返回
// BotTaskInfo 快照,与 bot_task_info 同一形状,agent 可以直接接着用。
func (a *App) CreateOrchForBot(botID int, in CreateOrchOps) (BotTaskInfo, error) {
	b := a.BotByID(botID)
	if b == nil {
		return BotTaskInfo{}, fmt.Errorf("机器人不存在")
	}
	ws := strings.TrimSpace(in.Workspace)
	if ws == "" {
		// 不给目录时沿用调用方自己的工作区:最常见的诉求就是「在我这儿组个队」。
		ws = b.Workspace
	}
	if ws == "" {
		return BotTaskInfo{}, fmt.Errorf("编排基准工作区不能为空")
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		return BotTaskInfo{}, fmt.Errorf("工作区路径非法: %w", err)
	}
	if _, serr := os.Stat(abs); serr != nil {
		if !in.CreateWorkspace {
			return BotTaskInfo{}, fmt.Errorf("工作区不存在或不是文件夹: %s(需要时传 createWorkspace=true 自动创建)", abs)
		}
		if merr := os.MkdirAll(abs, 0o755); merr != nil {
			return BotTaskInfo{}, fmt.Errorf("创建编排基准工作区失败: %w", merr)
		}
	}
	members := in.Members
	if members == nil {
		if o := a.OrchestrationOf(botID); o != nil {
			members = o.RosterIDs()
		}
	}
	if _, cerr := a.SetOrchestration(botID, OrchInput{
		Workspace: abs, Members: members, Isolation: in.Isolation,
	}); cerr != nil {
		return BotTaskInfo{}, cerr
	}
	return a.BotTaskInfoForBot(botID)
}

// BotTaskInfoForBot 返回编排的只读快照:调用方自己是 leader 就看自己的;
// 只是成员且只在一个名单里就看那个 leader 的;在多个名单里又没有自己的
// 编排时明确报错,不替它猜。非成员返回错误。
func (a *App) BotTaskInfoForBot(botID int) (BotTaskInfo, error) {
	leaderID := botID
	if a.OrchestrationOf(botID) == nil {
		leaders := a.LeadersOf(botID)
		switch len(leaders) {
		case 0:
			return BotTaskInfo{}, fmt.Errorf("当前机器人没有编排,也不在任何 leader 的名单里;先用 bot_task_create 建编排")
		case 1:
			leaderID = leaders[0]
		default:
			return BotTaskInfo{}, fmt.Errorf("当前机器人在 %d 个 leader 的名单里且没有自己的编排,无法确定要看哪一份", len(leaders))
		}
	}
	return a.BotTaskInfoOf(leaderID, botID)
}

// BotTaskInfoOf 返回某个 leader 的编排快照;selfID 是查看者(填 Self 字段)。
func (a *App) BotTaskInfoOf(leaderID, selfID int) (BotTaskInfo, error) {
	o := a.OrchestrationOf(leaderID)
	leader := a.BotByID(leaderID)
	if o == nil || leader == nil {
		return BotTaskInfo{}, fmt.Errorf("编排不存在")
	}
	out := BotTaskInfo{
		LeaderID: leaderID, Name: leader.Name, Workspace: o.Workspace,
		Isolation: normalizeIsolation(o.Isolation), SharePlugins: o.SharePlugins,
		TaskCounts: map[string]int{},
	}
	for _, m := range o.Members {
		b := a.BotByID(m.BotID)
		if b == nil {
			continue
		}
		view := OrchMemberInfo{
			BotID: b.ID, Name: b.Name, Role: o.MemberRole(b.ID), State: botStateLabel(b.State),
			Model: b.Model, Thinking: b.Thinking, Permission: EffectivePermission(b.Permission),
			Workspace: b.Workspace,
		}
		if b.ID != selfID {
			view.Sessions = a.reusableBotTaskSessions(b.ID)
		}
		if b.ID == selfID {
			out.Self = view
		}
		out.Members = append(out.Members, view)
	}
	if out.Self.BotID == 0 {
		// 查看者不在名单里(UI 从 leader 视角看):Self 填 leader 本人。
		for _, view := range out.Members {
			if view.BotID == leaderID {
				out.Self = view
				break
			}
		}
	}
	if _, total, err := a.Memory().List(string(memory.LeaderScope(leaderID)), 1, 0); err == nil {
		out.MemoryCount = total
	} else {
		out.MemoryError = err.Error()
	}
	out.TaskCounts = a.BotTaskCounts(leaderID)
	return out, nil
}

const orchInfoSessionLimit = 6

// reusableBotTaskSessions 返回某个成员当前可以被任务接续的会话。
// 普通会话和已结束的历史任务会话都可以；归档、正在生成、以及已被未结束任务
// 占用（含排队时已选中的 reuseSessionId）的不列出。按最近更新时间倒序、截断。
func (a *App) reusableBotTaskSessions(botID int) []OrchSessionInfo {
	sessions := make([]*Session, 0)
	for _, s := range a.Sessions {
		if s == nil || s.BotID != botID || s.Archived || s.Running() {
			continue
		}
		if a.botTaskUsingSession(s.ID, 0) != nil {
			continue
		}
		sessions = append(sessions, s)
	}
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].Updated.After(sessions[j].Updated) })
	if len(sessions) > orchInfoSessionLimit {
		sessions = sessions[:orchInfoSessionLimit]
	}
	out := make([]OrchSessionInfo, 0, len(sessions))
	for _, s := range sessions {
		item := OrchSessionInfo{ID: s.ID, Title: s.Title, Preview: s.Preview}
		if s.TaskID != 0 {
			if task := a.BotTaskByID(s.TaskID); task != nil {
				item.TaskID, item.TaskStatus = task.ID, task.Status
			}
		}
		out = append(out, item)
	}
	return out
}

// botStateLabel 是 bot/info 与编排面板共用的状态中文名。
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
