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
		sb.WriteString("- 可委派的工作用 team_assign 指派给成员；默认立即返回，完成后结果会作为新消息回到你的会话。\n")
		sb.WriteString("- 一次发多个 team_assign 就是并行；需要同步拿到结果时才用 wait:true，它会占住当前工具轮。\n")
		sb.WriteString("- 汇总时只回报结论、改动文件、验证结果与风险；过程细节留在任务会话里。\n")
	} else {
		sb.WriteString("你是成员。\n")
		sb.WriteString("- 收到 leader 的任务后直接执行；你的回答会作为任务结果交回 leader。\n")
	}
	sb.WriteString("- 文件与插件在共享基准工作区；任务默认在副本里执行，改动由宿主按基线应用。\n")
	sb.WriteString("- 团队共享记忆用 team_memory_search / team_memory_add；个人记忆继续用 memory_*。\n")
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
