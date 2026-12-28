package ui

// 单机器人看板:一个机器人的全部直聊会话一张页——会话 chips 切换、
// 选中会话 plan 分段(空状态合并一行、步骤一行证据折叠)、其他会话
// 紧凑行,数据直读 App 状态(见 app.BotBoard)。视图真保留式见
// bot_board_retained.go(批 E)。机器人有人格家目录、
// 有看板可见,而不是聊天框+黑盒循环。批3 协作整页并入
// 看板协作页签(名单/任务板),不留双入口,弹窗深度 0。

import (
	"fmt"
	"strconv"
	"strings"

	"ada_chat/internal/app"
)

// 看板页签:看板(会话/计划)/ 协作(名单/任务板,批3 并入)。
const (
	boardTabBoard = iota
	boardTabCollab
)

// openBotBoard 打开某机器人的看板页并停在看板页签。
func (u *UI) openBotBoard(botID int) {
	if u.App.BotByID(botID) == nil {
		return
	}
	u.closeHostPages()
	u.boardBotID = botID
	u.boardPage = true
	u.boardTab = boardTabBoard
	u.boardSelSession = -1 // -1=默认选第一个(运行中/最近更新);0=全部
	u.boardShowAll = false
	u.boardSteerSession = 0
	u.boardSteerText = ""
}

var boardStatuses = []struct{ status, label string }{
	{"in_progress", "进行"}, {"blocked", "阻塞"}, {"pending", "待办"}, {"completed", "完成"},
}

// boardCounts 统计会话 plan 各状态步数。
func boardCounts(s *app.Session) map[string]int {
	counts := map[string]int{}
	if s.Todo != nil {
		for _, step := range s.Todo.Steps {
			counts[step.Status]++
		}
	}
	return counts
}

// boardStatusSummary 是会话状态摘要短语:进行/阻塞优先,其次完成数。
func boardStatusSummary(bs app.BotBoardSession) string {
	counts := boardCounts(bs.Session)
	var parts []string
	if bs.Running {
		parts = append(parts, "运行中")
	}
	for _, st := range boardStatuses {
		if counts[st.status] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", st.label, counts[st.status]))
		}
	}
	if len(parts) == 0 {
		return "无计划"
	}
	return strings.Join(parts, " · ")
}

func boardTitle(s *app.Session) string {
	if s.Title != "" {
		return s.Title
	}
	return "会话 #" + strconv.Itoa(s.ID)
}

// botBoardMeta 是会话元信息一行:工具健康 + 用量。
func botBoardMeta(bs app.BotBoardSession) string {
	s := bs.Session
	meta := fmt.Sprintf("工具 %d 次 · 失败 %d", bs.ToolTotal, bs.ToolFailed)
	if bs.ToolStreak >= 2 {
		meta += fmt.Sprintf(" · 连错 %d", bs.ToolStreak)
	}
	if bs.LastTool != "" {
		meta += " · 最近 " + bs.LastTool
	}
	if s.Usage != nil && s.Usage.ContextWindow > 0 {
		meta += fmt.Sprintf(" · 上下文 %d%%", s.Usage.ContextUsed*100/s.Usage.ContextWindow)
	}
	if s.Usage != nil && (s.Usage.InputTokens > 0 || s.Usage.OutputTokens > 0) {
		meta += fmt.Sprintf(" · 本轮入 %s/出 %s token",
			app.FormatTokenCount(s.Usage.InputTokens),
			app.FormatTokenCount(s.Usage.OutputTokens))
	}
	// 思考占比:供应商没报 reasoning_tokens 时不显示,不假装 0%。
	if pct, ok := app.ReasoningShare(s.Usage); ok {
		meta += fmt.Sprintf(" · 思考占输出 %d%%", pct)
	}
	return meta
}
