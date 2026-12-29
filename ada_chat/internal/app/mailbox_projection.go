package app

// 信箱投影映射（批 1，批 3 收口）：InboxEntry / UserSent
// 是信封的投影视图，新写入先入信箱（fsync 受理）再写
// 投影；PendingContext 投影批 3 整删，主队列信封本身
// 就是待消费批（见 mailbox_consume.go）。
//
// 映射口径：
//   - InboxEntry -> 用户队列信封：kind 按里程碑映射
//     （done/failed/plan/decision 直达对应信封 kind，
//     output/blocked/budget/plugin:* 归 system.notice 并在
//     Payload.LegacyKind 保留旧 kind）；dedupeKey =
//     "inbox:"+Key；消费轮/轮次边界汇报或被本轮汇报覆盖
//     = ack，已解决
//     （回答/审批）= ack+retire，过期需拍板 = dead，trim
//     丢弃 = retire（已汇报）/dead（待汇报背压）。已读
//     （Read）只是投影展示态，不 ack——汇报送达才 ack。
//   - 主会话队列 note（Proj=main，存量 Proj=pending 同
//     口径）：Payload.Text 是待消费 note 本体，结论全文
//     正本在子会话卡片/result（ReportRef/Coords 指回），
//     Conclusion 只留首句。轮次边界 claim 拼 preamble，
//     发送成功 confirm = ack，失败 rollback = release。
//   - UserSent -> 用户发送信封：排队中 = pending（排空变
//     真气泡/改道注入 = ack，撤回/停止清队列 = dead），
//     插话/steer/续聊已送达 = 入队即 ack。投影记录带
//     MailboxID 指回信封。

import (
	"fmt"
	"strings"
)

// inboxMailboxKind 把里程碑 kind 映射到信封 kind。
func inboxMailboxKind(kind string) string {
	switch kind {
	case InboxDone:
		return MailboxSubagentDone
	case InboxFailed:
		return MailboxSubagentFailed
	case InboxPlan:
		return MailboxSubagentPlan
	case InboxDecision:
		return MailboxDecisionRequest
	default:
		return MailboxSystemNotice
	}
}

// mailboxForInboxEntry 为一条收件箱条目入队用户队列信封，
// 返回信封 id（信箱未激活/写失败返回空，投影照常）。
func (a *App) mailboxForInboxEntry(e *InboxEntry) string {
	if e == nil || e.BotID <= 0 {
		return ""
	}
	from := MailboxParty{Kind: "system", BotID: e.BotID, SessionID: e.SessionID,
		Turn: e.Turn, ToolID: e.ToolID, ChildSessionID: e.ChildSessionID}
	if strings.HasPrefix(e.Kind, "plugin:") {
		from.Kind = "plugin"
		from.Label = inboxPluginIDOf(e)
	} else if e.ChildSessionID != "" || e.ToolID != "" {
		from.Kind = "subagent"
	}
	coalesce := ""
	if e.Kind == InboxPlan && strings.HasPrefix(e.Key, "subagent-plan:") {
		// 子代理计划进度 coalesce：同卡新计划只留最新。
		coalesce = fmt.Sprintf("plan:%d:%s:user", e.SessionID, e.ToolID)
	}
	env, _ := a.mailboxEnqueueQuiet(MailboxEnvelope{
		BotID: e.BotID, Kind: inboxMailboxKind(e.Kind), Queue: MailboxQueueUser,
		From: from,
		To:   MailboxParty{Kind: "user", BotID: e.BotID},
		Coords: MailboxCoords{SessionID: e.SessionID, Turn: e.Turn,
			TaskID: e.TaskID, ToolID: e.ToolID, ChildSessionID: e.ChildSessionID},
		DedupeKey:   "inbox:" + e.Key,
		CoalesceKey: coalesce,
		Payload: MailboxPayload{
			Title: e.Title, Text: e.Title, Conclusion: e.Detail,
			ReportRef: e.ChildSessionID, Proj: "inbox", LegacyKind: e.Kind,
		},
		RouteNote: "待汇报",
	})
	if env == nil {
		return ""
	}
	return env.ID
}

// mailboxForInboxEntryUpdate 为计划条目更新入队新用户队列
// 信封（批 3 plan coalesce 只留最新）：dedupe 带计划哈希，
// coalesce 把同卡旧 pending 计划信封标 dead，条目
// MailboxID 指到最新一封。
func (a *App) mailboxForInboxEntryUpdate(e *InboxEntry, hash string) string {
	if e == nil || e.BotID <= 0 {
		return ""
	}
	env, _ := a.mailboxEnqueueQuiet(MailboxEnvelope{
		BotID: e.BotID, Kind: inboxMailboxKind(e.Kind), Queue: MailboxQueueUser,
		From: MailboxParty{Kind: "subagent", BotID: e.BotID,
			SessionID: e.SessionID, Turn: e.Turn, ToolID: e.ToolID,
			ChildSessionID: e.ChildSessionID},
		To: MailboxParty{Kind: "user", BotID: e.BotID},
		Coords: MailboxCoords{SessionID: e.SessionID, Turn: e.Turn,
			TaskID: e.TaskID, ToolID: e.ToolID, ChildSessionID: e.ChildSessionID},
		DedupeKey:   "inbox:" + e.Key + ":" + hash,
		CoalesceKey: fmt.Sprintf("plan:%d:%s:user", e.SessionID, e.ToolID),
		Payload: MailboxPayload{
			Title: e.Title, Text: e.Title, Conclusion: e.Detail,
			ReportRef: e.ChildSessionID, Proj: "inbox", LegacyKind: e.Kind,
		},
		RouteNote: "待汇报",
	})
	if env == nil {
		return ""
	}
	return env.ID
}

// mailboxAckInbox 条目已汇报/被覆盖时 ack 信封。
func (a *App) mailboxAckInbox(e *InboxEntry, note string) {
	if e == nil {
		return
	}
	if e.MailboxID != "" {
		a.mailboxTransition(e.BotID, e.MailboxID, "ack", note)
		return
	}
	a.mailboxTransitionByDedupe(e.BotID, "inbox:"+e.Key, "ack", note)
}

// mailboxDropInbox 条目被有意移除时收尾信封：已汇报的
// retire（重放不复活），待汇报的按 reason dead/retire。
func (a *App) mailboxDropInbox(e *InboxEntry, typ, note string) {
	if e == nil {
		return
	}
	id := e.MailboxID
	if id == "" {
		if env := a.mailboxByDedupe(e.BotID, "inbox:"+e.Key); env != nil {
			id = env.ID
		}
	}
	if id == "" {
		return
	}
	if typ == "ack-retire" {
		a.mailboxTransition(e.BotID, id, "ack", note)
		a.mailboxTransition(e.BotID, id, "retire", note)
		return
	}
	a.mailboxTransition(e.BotID, id, typ, note)
}

// mailboxDecisionAnswer 记录用户拍板答复信封（decision.answer，
// 入队即 ack：答复已交给引擎/运行时，审批弹窗门禁本身不变，
// 信箱只留传输事实）。dedupe 认决策 id，重复回答不重复记。
func (a *App) mailboxDecisionAnswer(botID, turn int, decisionKey, verdict string) {
	if botID <= 0 {
		return
	}
	_, s := a.botTurn(botID, turn)
	sessionID := 0
	if s != nil {
		sessionID = s.ID
	}
	env, _ := a.mailboxEnqueueQuiet(MailboxEnvelope{
		BotID: botID, Kind: MailboxDecisionAnswer, Queue: MailboxQueueMain,
		From:      MailboxParty{Kind: "user", BotID: botID, SessionID: sessionID, Turn: turn},
		To:        MailboxParty{Kind: "main", BotID: botID, SessionID: sessionID, Turn: turn},
		Coords:    MailboxCoords{SessionID: sessionID, Turn: turn},
		DedupeKey: "decision-answer:" + decisionKey,
		Payload:   MailboxPayload{Text: verdict, ReportRef: decisionKey},
		RouteNote: verdict,
	})
	if env != nil {
		a.mailboxTransition(botID, env.ID, "ack", verdict)
	}
}

// mailboxStop 记录停止子代理信封（stop，入队即 ack：停止
// 请求已发出，最终状态由完成回送收尾）。
func (a *App) mailboxStop(s *Session, turn int, toolID, child, label string) {
	if s == nil {
		return
	}
	env, _ := a.mailboxEnqueueQuiet(MailboxEnvelope{
		BotID: s.BotID, Kind: MailboxStop, Queue: MailboxQueueSubagent,
		From:      MailboxParty{Kind: "user", BotID: s.BotID, SessionID: s.ID, Turn: turn, ToolID: toolID},
		To:        MailboxParty{Kind: "subagent", BotID: s.BotID, SessionID: s.ID, Turn: turn, ToolID: toolID, ChildSessionID: child, Label: label},
		Coords:    MailboxCoords{SessionID: s.ID, Turn: turn, ToolID: toolID, ChildSessionID: child},
		Payload:   MailboxPayload{Text: "停止子代理「" + label + "」", ReportRef: child},
		RouteNote: "已请求停止,等待收尾",
	})
	if env != nil {
		a.mailboxTransition(s.BotID, env.ID, "ack", "已请求停止,等待收尾")
	}
}
