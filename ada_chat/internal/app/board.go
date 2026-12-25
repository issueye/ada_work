package app

import "sort"

// BotBoardSession 是单机器人看板里一个会话的聚合视图(批 M):plan、监听事件、
// 工具健康与用量都直接读宿主状态,不新增数据通道。guard 快路状态在 agent
// 进程内不暴露,工具健康由会话工具卡现算(与慢路监听同源信号)。
type BotBoardSession struct {
	Session     *Session
	Running     bool
	ToolTotal   int
	ToolFailed  int
	ToolStreak  int // 最近连续失败数(从最新工具往回数)
	LastTool    string
	WatchEvents []BotWatchEvent // 新→旧
}

// BotBoard 返回某机器人全部直聊会话的看板聚合,运行中在前、其余按更新时间新→旧。
// 编排任务会话不进单机器人看板(它们在协作任务板)。
func (a *App) BotBoard(botID int) []BotBoardSession {
	var out []BotBoardSession
	for _, s := range a.Sessions {
		if s.BotID != botID || s.TaskID != 0 || s.Archived {
			continue
		}
		bs := BotBoardSession{Session: s, Running: s.Running()}
		// 工具健康:遍历全部工具卡;连击从最新往回数,遇成功/运行中即停。
		var tools []*ToolCall
		for _, m := range s.Messages {
			tools = append(tools, m.Tools...)
		}
		bs.ToolTotal = len(tools)
		for _, tc := range tools {
			if tc.State == ToolFailed {
				bs.ToolFailed++
			}
		}
		for i := len(tools) - 1; i >= 0; i-- {
			if tools[i].State != ToolFailed {
				break
			}
			bs.ToolStreak++
		}
		if len(tools) > 0 {
			bs.LastTool = tools[len(tools)-1].Name
		}
		for i := len(s.WatchEvents) - 1; i >= 0; i-- {
			bs.WatchEvents = append(bs.WatchEvents, s.WatchEvents[i])
		}
		out = append(out, bs)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Running != out[j].Running {
			return out[i].Running
		}
		return out[i].Session.Updated.After(out[j].Session.Updated)
	})
	return out
}
