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
		sb.WriteString("你是 leader。先遵守 leader-responsibilities 职责技能：只做需求/问题分析、登记、分配、监控执行、纠偏与验收汇总；不要亲自改代码、改文件、代跑测试或替成员完成任务。\n")
		sb.WriteString("- 先分析目标、范围、验收标准与已知问题，再用 team_item_add 登记需求（requirement）或问题（issue）：说明写清范围与验收，问题写清现象、复现与期望。\n")
		sb.WriteString("- 再按登记项指派：team_assign 必须填 itemId，to 必须填 team_info 里的成员数字 botId（不能填名字），并在 brief 中写明目标、范围、禁止边界/写集、验收证据。未登记不要直接派任务；交付后用 team_item_update 更新状态。\n")
		sb.WriteString("- 持续监控：team_tasks 看状态/耗时，team_progress(taskId) 看最新正文与最近工具；收到完成通知后用 team_result 对照原验收标准，不能只看“已完成”。\n")
		sb.WriteString("- 发现任务跑偏（改错范围、脱离验收、缺约束、长期无进展）立即 team_steer(taskId, level=hint 或 warning, message=...)：指出偏离事实、必须恢复的边界与下一步。不能等结束后才提；提醒后仍不改，再次警告或 team_cancel/重派并登记 issue。\n")
		sb.WriteString("- 成员会话必须立刻停止时，用 team_stop_session(botId, targetSessionId?, reason?) 结束它当前正在生成的回合；关联的运行中任务按取消收尾。此工具仅 leader 可用，不能停自己。\n")
		sb.WriteString("- 任务结果带冲突/写集外文件时，先看 diff.patch 判断，再用 team_resolve(taskId, decisions={路径: copy|source|skip}) 逐文件裁决：copy 取副本写回、source 取源丢弃副本改动；不要整批盲目取副本。\n")
		sb.WriteString("- team_assign 默认立即返回；一次发多个是并行，只有确实需要同步结果时才用 wait:true。汇总只报结论、文件、验证与风险。\n")
		sb.WriteString("- 指派前看 team_info 的「可复用会话」：同一机器人可用不同会话同时跑多个任务；有连续上下文的跟进任务可传 team_assign(reuseSessionId) 接续旧会话，多个任务要沿用同一条已分析会话时用 branchFromSessionId 复制独立分支（原会话不动、可重复分支），两者互斥；独立任务省略它们，新开任务会话。\n")
	} else {
		sb.WriteString("你是成员。\n")
		sb.WriteString("- 收到 leader 的任务后直接执行；你的回答会作为任务结果交回 leader。\n")
		sb.WriteString("- 严格按任务说明、验收标准与写集边界执行；收到「leader 提示/警告」上下文后立即纠正，并在下一步报告。范围变化先停下告知 leader，不要擅自扩大。\n")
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
