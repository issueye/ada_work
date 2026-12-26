package app

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"ada_chat/internal/memory"
)

// orchPreamble 是每轮发送前计算的编排说明:不落进对话记录,只进模型上下文。
//
// 注入条件是「有编排名单」:leader 自己有编排且名单里有成员,或这条会话是
// 某个 leader 的任务会话,或机器人是某个 leader 名单里的成员。没有名单
// (没建编排/名单只有自己/不在任何名单)就不注入,普通机器人不背这段说明。
func (a *App) orchPreamble(s *Session) string {
	if s == nil {
		return ""
	}
	b := a.BotByID(s.BotID)
	if b == nil {
		return ""
	}
	// 任务会话:按任务的 leader 注入成员视角。
	if s.TaskID != 0 {
		if task := a.BotTaskByID(s.TaskID); task != nil {
			if o := a.OrchestrationOf(task.LeaderID); o != nil {
				return a.memberPreamble(b, o)
			}
		}
		return ""
	}
	// leader 自己的会话:有名单才注入 leader 视角。
	if o := a.OrchestrationOf(b.ID); o != nil && len(o.RosterIDs()) > 0 {
		return a.leaderPreamble(b, o)
	}
	// 成员自己的会话:列出它在哪些 leader 名单里(可多个)。
	var parts []string
	for _, leaderID := range a.LeadersOf(b.ID) {
		if leaderID == b.ID {
			continue
		}
		if o := a.OrchestrationOf(leaderID); o != nil {
			parts = append(parts, a.memberPreamble(b, o))
		}
	}
	return strings.Join(parts, "\n\n")
}

func (a *App) rosterText(o *Orchestration, selfID int) string {
	var members []string
	for _, m := range o.Members {
		mb := a.BotByID(m.BotID)
		if mb == nil {
			continue
		}
		name := fmt.Sprintf("%d. %s", mb.ID, mb.Name)
		if role := o.MemberRole(m.BotID); role != "" && role != OrchRoleMember {
			name += "（" + role + "）"
		}
		if m.BotID == selfID {
			name += "（你）"
		}
		members = append(members, name)
	}
	return strings.Join(members, "、")
}

// threeLayers 是三层分工的固定说明,leader 与成员视角共用:
// 避免把能用 subagent 解决的活派成编排任务,或用 bot_send 绕过任务板。
const threeLayers = "三层分工,别混用:\n" +
	"- subagent:你自己会话内的临时子代理,适合独立、可并行的分析/检索,只回摘要,不占名单、不进任务板;\n" +
	"- bot_send:给另一个机器人发消息(问答、通知、串联等待),没有任务板、没有副本隔离、没有验收跟踪;\n" +
	"- bot_task_*:正式编排派单——有名单、有任务基准工作区与隔离(copy 副本/shared 串行)、有进度/纠偏/验收,结果由宿主送回 leader。"

func (a *App) leaderPreamble(b *Bot, o *Orchestration) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "【编排】你是 leader,任务基准工作区 %s,隔离模式 %s。\n", o.Workspace, normalizeIsolation(o.Isolation))
	sb.WriteString("名单：" + a.rosterText(o, b.ID) + "\n")
	sb.WriteString(threeLayers + "\n")
	sb.WriteString("你是 leader。先遵守 leader-orchestration 编排技能：只做需求/问题分析、分配、监控执行、纠偏与验收汇总；不要亲自改代码、改文件、代跑测试或替成员完成任务。\n")
	sb.WriteString("- 派单用 bot_task_assign：to 必须填 bot_task_info 里的成员数字 botId（不能填名字），brief 写明目标、范围、禁止边界/写集、验收证据。\n")
	sb.WriteString("- 持续监控：bot_task_list 看状态/耗时，bot_task_progress(taskId) 看最新正文与最近工具；收到完成通知后用 bot_task_result 对照原验收标准，不能只看“已完成”。\n")
	sb.WriteString("- 发现任务跑偏（改错范围、脱离验收、缺约束、长期无进展）立即 bot_task_steer(taskId, level=hint 或 warning, message=...)：指出偏离事实、必须恢复的边界与下一步。提醒后仍不改，再次警告或 bot_task_cancel 后重派。\n")
	sb.WriteString("- 成员会话必须立刻停止时，用 bot_task_stop_session(botId, targetSessionId?, reason?) 结束它当前正在生成的回合；关联的运行中任务按取消收尾。不能停自己。\n")
	sb.WriteString("- 任务结果带冲突/写集外文件时，先看 diff.patch 判断，再用 bot_task_resolve(taskId, decisions={路径: copy|source|skip}) 逐文件裁决：copy 取副本写回、source 取源丢弃副本改动；不要整批盲目取副本。\n")
	sb.WriteString("- bot_task_assign 默认立即返回；一次发多个是并行(copy 各有副本)，只有确实需要同步结果时才用 wait:true。汇总只报结论、文件、验证与风险。\n")
	sb.WriteString("- 指派前看 bot_task_info 的「可复用会话」：有连续上下文的跟进任务可传 bot_task_assign(reuseSessionId) 接续旧会话，多个任务要沿用同一条已分析会话时用 branchFromSessionId 复制独立分支（原会话不动、可重复分支），两者互斥；独立任务省略它们，新开任务会话。\n")
	sb.WriteString("- 共享记忆是 memory-helper 的 leader 作用域：memory_write(scope=\"leader\") 写长期决定/约定/可复用事实，memory_search/memory_list 可读；个人记忆用默认 bot 作用域。不要把密钥写进共享记忆、任务说明或文件。\n")
	if digest := a.leaderMemoryDigest(o.LeaderID); digest != "" {
		sb.WriteString("\n" + digest)
	}
	return clipPreamble(sb.String())
}

func (a *App) memberPreamble(b *Bot, o *Orchestration) string {
	leader := a.BotByID(o.LeaderID)
	leaderName := "leader"
	if leader != nil {
		leaderName = leader.Name
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "【编排】你是 leader「%s」(#%d) 名单里的成员（角色 %s），任务基准工作区 %s。\n",
		leaderName, o.LeaderID, o.MemberRole(b.ID), o.Workspace)
	sb.WriteString("名单：" + a.rosterText(o, b.ID) + "\n")
	sb.WriteString(threeLayers + "\n")
	sb.WriteString("- 收到 leader 的 bot_task 任务后直接执行；你的回答会作为任务结果交回 leader。严格按任务说明、验收标准与写集边界执行；收到「leader 提示/警告」后立即纠正。范围变化先停下告知 leader，不要擅自扩大。\n")
	sb.WriteString("- 任务在任务基准工作区执行(copy 时是你的任务副本,改动由宿主按基线应用);你自己的常驻会话仍用你自己的工作区。\n")
	sb.WriteString("- 共享记忆是 memory-helper 的 leader 作用域：memory_write(scope=\"leader:" +
		fmt.Sprint(o.LeaderID) + "\") 写长期决定/约定，memory_search/memory_list 可读；个人记忆用默认 bot 作用域。不要写密钥。\n")
	if digest := a.leaderMemoryDigest(o.LeaderID); digest != "" {
		sb.WriteString("\n" + digest)
	}
	return clipPreamble(sb.String())
}

func clipPreamble(out string) string {
	out = strings.TrimSpace(out)
	// 前置说明不抢模型上下文：超长时截断，详细信息应写进共享记忆/任务说明。
	if r := []rune(out); len(r) > 4096 {
		out = string(r[:4096]) + "\n(编排说明已截断)"
	}
	return out
}

// leaderMemoryDigest 返回 leader 作用域共享记忆的截断摘要:重要度优先+最近,
// 最多 6 条。直接读统一记忆,不再有单独的编排记忆包装层。
func (a *App) leaderMemoryDigest(leaderID int) string {
	records, _, err := a.Memory().List(string(memory.LeaderScope(leaderID)), 50, 0)
	if err != nil || len(records) == 0 {
		return ""
	}
	sort.SliceStable(records, func(i, j int) bool {
		return records[i].Importance >= 5 && records[j].Importance < 5
	})
	var sb strings.Builder
	sb.WriteString("## 共享记忆（leader 作用域摘要）\n")
	lines := 0
	for _, r := range records {
		if lines >= 6 {
			break
		}
		text := strings.ReplaceAll(strings.TrimSpace(r.Text), "\n", " ")
		if utf8.RuneCountInString(text) > 240 {
			text = string([]rune(text)[:240]) + "…"
		}
		sb.WriteString("- ")
		if r.Importance >= 5 {
			sb.WriteString("[固定] ")
		}
		sb.WriteString(text + "\n")
		lines++
	}
	return sb.String()
}

// forgetLeaderMemoryScope 清掉某个 leader 的共享记忆作用域(删编排时用);
// 否则历史会留在「记忆」整页里且没有入口清理。返回清除条数。
func (a *App) forgetLeaderMemoryScope(leaderID int) int {
	records, _, err := a.Memory().List(string(memory.LeaderScope(leaderID)), 0, 0)
	if err != nil {
		return 0
	}
	n := 0
	for _, rec := range records {
		if ok, err := a.Memory().Forget(rec.ID); err == nil && ok {
			n++
		}
	}
	return n
}

// OrchPreambleFor 供测试/调试读取当前会注入的说明。
func (a *App) OrchPreambleFor(sessionID int) string {
	return a.orchPreamble(a.SessionByID(sessionID))
}

// TakePreamble 取走本轮预计算的编排说明；只应在发送时调用一次。
func (a *App) TakePreamble(sessionID int) string {
	s := a.SessionByID(sessionID)
	if s == nil || s.PendingPreamble == "" {
		return ""
	}
	out := s.PendingPreamble
	s.PendingPreamble = ""
	// 待注入上下文已随 preamble 进模型,清空队列避免下一轮重复注入。
	s.PendingContext = nil
	return out
}
