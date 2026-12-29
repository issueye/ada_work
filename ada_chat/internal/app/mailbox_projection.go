package app

// 信箱投影映射（批 1）：InboxEntry / PendingContext /
// UserSent 三旧件是信封的投影视图，新写入先入信箱（fsync
// 受理）再写投影，旧字段与用户可见行为不变。
//
// 映射口径：
//   - InboxEntry -> 用户队列信封：kind 按里程碑映射
//     （done/failed/plan/decision 直达对应信封 kind，
//     output/blocked/budget/plugin:* 归 system.notice 并在
//     Payload.LegacyKind 保留旧 kind）；dedupeKey =
//     "inbox:"+Key；合并汇报/被本轮汇报覆盖 = ack，已解决
//     （回答/审批）= ack+retire，过期需拍板 = dead，trim
//     丢弃 = retire（已汇报）/dead（待汇报背压）。已读
//     （Read）只是投影展示态，不 ack——汇报送达才 ack。
//   - PendingContext -> 主会话队列信封：Payload.Text 是待
//     注入 note 本体，结论全文正本在子会话卡片/result
//     （ReportRef/Coords 指回），Conclusion 只留首句。
//     TakePreamble 取走 = claim，发送成功 confirm = ack，
//     失败 rollback/重启放回 = release 回 pending 重注入。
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

// appendPendingContext 是 PendingContext 的统一写入：先入
// 信箱（主会话队列，fsync 受理）再投影到 s.PendingContext。
// dedupeKey 语义明确时传（完成/计划等同一事件只注入一
// 次：信封已 acked/claimed 或 note 已在待注入里时不重复
// 投影）；无语义键时内部生成唯一键不去重。信箱未激活时
// 退化旧 append，行为不变。
func (a *App) appendPendingContext(s *Session, env MailboxEnvelope, text string) {
	if s == nil || strings.TrimSpace(text) == "" {
		return
	}
	if env.BotID <= 0 {
		env.BotID = s.BotID
	}
	if env.Kind == "" {
		env.Kind = MailboxSystemNotice
	}
	env.Queue = MailboxQueueMain
	if env.To.Kind == "" {
		env.To = MailboxParty{Kind: "main", BotID: s.BotID, SessionID: s.ID}
	}
	if env.From.Kind == "" {
		env.From = MailboxParty{Kind: "system", BotID: s.BotID, SessionID: s.ID}
	}
	if env.Coords.SessionID == 0 {
		env.Coords.SessionID = s.ID
	}
	env.Payload.Text = text
	env.Payload.Proj = "pending"
	if env.DedupeKey == "" {
		env.DedupeKey = fmt.Sprintf("pending:%d:%d", s.ID, a.id())
	}
	got, deduped := a.mailboxEnqueueQuiet(env)
	if deduped && got != nil {
		// 同一事件重复回送：已注入（acked）/已 claim/已在
		// 待注入投影里都不重复 append（不重报）；信封在而
		// 投影缺失（崩溃窗口）则补投影。
		if got.State == MailboxAcked || got.State == MailboxDead {
			return
		}
		for _, x := range append(append([]string{}, s.PendingContext...),
			s.PendingContextTaken...) {
			if x == text {
				return
			}
		}
	}
	s.PendingContext = append(s.PendingContext, text)
}

// mailboxClaimPendingForTake 在 TakePreamble 取走待注入时
// claim 对应信封（按 Payload.Text 多重集匹配 pending 主
// 队列信封），记下 id 等发送结局 ack/release。旧数据
// note 无信封时空操作。
func (a *App) mailboxClaimPendingForTake(s *Session, taken []string) {
	if s == nil || len(taken) == 0 || !a.mailboxLive {
		return
	}
	want := map[string]int{}
	for _, text := range taken {
		want[text]++
	}
	var ids []string
	for _, env := range a.MailboxPending(s.BotID, MailboxQueueMain) {
		if env.Payload.Proj != "pending" || env.To.SessionID != s.ID {
			continue
		}
		if want[env.Payload.Text] <= 0 {
			continue
		}
		want[env.Payload.Text]--
		a.mailboxMu.Lock()
		box := a.ensureMailboxLoadedLocked(s.BotID)
		if box != nil {
			if cur := box.byID[env.ID]; cur != nil && cur.State == MailboxPending {
				if err := a.appendMailboxEventLocked(s.BotID, box, mailboxEvent{
					Type: "claim", ID: env.ID, Owner: a.mailboxBootID(),
					Note: "preamble 已取走，等发送结局"}); err == nil {
					ids = append(ids, env.ID)
				}
			}
		}
		a.mailboxMu.Unlock()
	}
	if len(ids) > 0 {
		if a.mailboxTaken == nil {
			a.mailboxTaken = map[int][]string{}
		}
		a.mailboxTaken[s.ID] = append(a.mailboxTaken[s.ID], ids...)
	}
}

// mailboxSettleTaken 发送结局落定 claim 信封：成功 ack
// （已注入），失败 release 回 pending（下一轮重注入）。
// 没有 claim 记录时按 Taken 文本匹配 claimed/pending 信封
// 兜底（旧路径/测试直接构造 Taken）。
func (a *App) mailboxSettleTaken(s *Session, ack bool, note string) {
	if s == nil || !a.mailboxLive {
		return
	}
	ids := a.mailboxTaken[s.ID]
	delete(a.mailboxTaken, s.ID)
	if len(ids) == 0 && len(s.PendingContextTaken) > 0 {
		want := map[string]int{}
		for _, text := range s.PendingContextTaken {
			want[text]++
		}
		a.mailboxMu.Lock()
		box := a.ensureMailboxLoadedLocked(s.BotID)
		if box != nil {
			for _, id := range box.order {
				env := box.byID[id]
				if env == nil || env.Payload.Proj != "pending" ||
					env.To.SessionID != s.ID || want[env.Payload.Text] <= 0 {
					continue
				}
				if env.State == MailboxClaimed || (ack && env.State == MailboxPending) {
					want[env.Payload.Text]--
					ids = append(ids, env.ID)
				}
			}
		}
		a.mailboxMu.Unlock()
	}
	typ := "release"
	if ack {
		typ = "ack"
	}
	for _, id := range ids {
		a.mailboxTransition(s.BotID, id, typ, note)
	}
}

// mailboxReleaseTakenOnRestore 重启放回 Taken 时 release
// claimed 信封（上一进程 claim 已随进程消失，对账也会回
// 收，这里先行保持投影与信封一致）。
func (a *App) mailboxReleaseTakenOnRestore(s *Session) {
	if s == nil || !a.mailboxLive {
		return
	}
	a.mailboxMu.Lock()
	box := a.ensureMailboxLoadedLocked(s.BotID)
	var ids []string
	if box != nil {
		for _, id := range box.order {
			env := box.byID[id]
			if env != nil && env.Payload.Proj == "pending" &&
				env.To.SessionID == s.ID && env.State == MailboxClaimed {
				ids = append(ids, env.ID)
			}
		}
	}
	a.mailboxMu.Unlock()
	for _, id := range ids {
		a.mailboxTransition(s.BotID, id, "release", "重启放回待注入")
	}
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
