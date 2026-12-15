package app

import (
	"fmt"
	"strings"
)

// teamPreamble 是每轮发送给项目组成员的前置说明：不落进对话记录，只进模型上下文。
//
// 它按机器人归属判断（TeamOfBot），不按 Session.TeamID：leader 在加入团队之前
// 创建的旧会话也要能知道自己现在是 leader。
func (a *App) teamPreamble(s *Session) string {
	if s == nil {
		return ""
	}
	b := a.BotByID(s.BotID)
	t := a.TeamOfBot(s.BotID)
	if b == nil || t == nil {
		return ""
	}
	role := "成员"
	if t.MemberRole(b.ID) == TeamRoleLeader || t.LeaderID == b.ID {
		role = "leader"
	}
	var members []string
	for _, id := range t.MemberIDs() {
		mb := a.BotByID(id)
		if mb == nil {
			continue
		}
		name := mb.Name
		if id == t.LeaderID {
			name += "（leader）"
		}
		if id == b.ID {
			name += "（你）"
		}
		members = append(members, name)
	}
	if len(members) == 0 {
		members = []string{b.Name + "（你）"}
	}
	ws := t.Workspace
	var sb strings.Builder
	fmt.Fprintf(&sb, "【项目组】%s（基准工作区 %s）\n", t.Name, ws)
	if d := strings.TrimSpace(t.Description); d != "" {
		sb.WriteString("说明：" + d + "\n")
	}
	sb.WriteString("成员：" + strings.Join(members, "、") + "\n")
	if role == "leader" {
		sb.WriteString("你是 leader。\n")
		sb.WriteString("- 先分析目标、范围、验收标准与已知问题；分析完成后、指派任务之前，先用 team_item_add 登记需求（requirement）或发现的问题（issue）。登记说明要写清范围与验收，问题写清现象、复现与期望。\n")
		sb.WriteString("- 再按登记项分派：team_assign 的 itemId 必须填登记项 id；未登记不要直接派任务。开始处理会把待处理项自动改为处理中，交付后用 team_item_update 更新为已完成或已关闭。\n")
		sb.WriteString("- team_assign 默认立即返回，完成后结果会作为新消息回到你的会话。\n")
		sb.WriteString("- 一次发多个 team_assign 就是并行；需要同步拿到结果时才用 wait:true，它会占住当前工具轮。\n")
		sb.WriteString("- 汇总时只回报结论、改动文件、验证结果与风险；过程细节留在任务会话里。\n")
	} else {
		sb.WriteString("你是成员。\n")
		sb.WriteString("- 收到 leader 的任务后直接执行；你的回答会作为任务结果交回 leader。\n")
		sb.WriteString("- 发现新问题用 team_item_add（kind=issue）先登记，再在结果里告知 leader；不要用团队记忆代替问题登记。\n")
	}
	sb.WriteString("- 文件与插件在共享基准工作区；任务默认在副本里执行，改动由宿主按基线应用。\n")
	sb.WriteString("- 团队共享记忆只记长期决定、约定和可复用事实：用 team_memory_search / team_memory_add；个人记忆继续用 memory_*。需求/问题不要写进记忆当登记。\n")
	if digest := a.TeamMemoryDigest(t.ID); digest != "" {
		sb.WriteString("\n" + digest)
	}
	sb.WriteString("- 不要把密钥写进共享记忆、任务说明或文件。\n")
	out := strings.TrimSpace(sb.String())
	// 前置说明不抢模型上下文：超长时截断，详细信息应写进项目组记忆/任务说明。
	if r := []rune(out); len(r) > 4096 {
		out = string(r[:4096]) + "\n(项目组说明已截断)"
	}
	return out
}

// TeamPreambleFor 供测试/调试读取当前会注入的说明。
func (a *App) TeamPreambleFor(sessionID int) string {
	return a.teamPreamble(a.SessionByID(sessionID))
}

// TakePreamble 取走本轮预计算的项目组说明；只应在发送时调用一次。
func (a *App) TakePreamble(sessionID int) string {
	s := a.SessionByID(sessionID)
	if s == nil || s.PendingPreamble == "" {
		return ""
	}
	out := s.PendingPreamble
	s.PendingPreamble = ""
	return out
}
