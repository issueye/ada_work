package app

// 信箱崩溃对账（批 1）：启动 restore 末尾随跨存储对账跑
// 一次（reconcileState 调用），把传输真相（信箱）、执行真
// 相（run 日志）与投影（state.json 三旧件）对齐：
//
//   - claimed 超时未 ack 回 pending：上一 boot 的 claim 立
//     即回收（消费者已随进程消失），同 boot 超过
//     mailboxClaimTimeout 的回收；重投靠 dedupeKey 幂等，
//     不丢不重报；
//   - acked 而投影缺失重放投影：收件箱条目按信封重建为已
//     汇报（不重复合并汇报，徽标留未读让用户真看到）；
//     pending/claimed 而投影缺失（入队 fsync 后、投影落盘
//     前崩溃）同样重放：收件箱条目、待注入 note、排队用户
//     消息+气泡逐件补回；
//   - run 日志有 subagent done 而信箱无对应 done 消息合成
//     补发：卡片不在投影/仍 running（完成回送丢失）时合成
//     收件箱条目+待注入 note，dedupe 防重复合成；历史已
//     收尾卡片不补（升级前旧日志不刷屏），用户已删轮次
//     （墓碑）不复活；
//   - 已删会话消息标 dead 不复活：去向会话不在投影的主/
//     子队列信封标 dead；用户队列孤儿通知保留（原会话已删
//     的完成仍明示，与既有孤儿收件箱口径一致）；机器人不
//     在投影时其信箱全部标 dead（撤销窗口已过重启）。
//
// 全程不阻断启动、不停轮：对账只修投影与信封状态，修复
// 进 ReconcileReport 明示。

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// reconcileMailbox 是信箱对账入口。files 是已扫描的 run
// 日志（合成补发用），savedNextID 是投影 id 高水位（区分
// 崩溃孤儿与用户已删）。返回是否改了投影（调用方据此落盘）。
func (a *App) reconcileMailbox(rep *ReconcileReport, files []runLogFile, savedNextID int) bool {
	if a == nil || !a.mailboxLive {
		return false
	}
	changed := false
	// 枚举要对账的机器人：投影里的 + 家目录里有信箱的
	// （机器人已删但信箱还在，标 dead 不复活）。
	botIDs := map[int]bool{}
	for _, b := range a.Bots {
		if b != nil {
			botIDs[b.ID] = true
		}
	}
	if root := a.HomeRoot(); root != "" {
		if entries, err := os.ReadDir(filepath.Join(root, "bots")); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				if id, err := strconv.Atoi(e.Name()); err == nil && id > 0 {
					if _, err := os.Stat(a.MailboxPath(id)); err == nil {
						botIDs[id] = true
					}
				}
			}
		}
	}
	sortedBots := make([]int, 0, len(botIDs))
	for id := range botIDs {
		sortedBots = append(sortedBots, id)
	}
	sort.Ints(sortedBots)

	for _, botID := range sortedBots {
		if a.reconcileMailboxBot(rep, botID) {
			changed = true
		}
	}
	if a.synthesizeMissingSubagentDone(rep, files, savedNextID) {
		changed = true
	}
	return changed
}

// reconcileMailboxBot 对账单机器人信箱：回收 claimed、标
// dead 已删去向、重放缺失投影。
func (a *App) reconcileMailboxBot(rep *ReconcileReport, botID int) bool {
	a.mailboxMu.Lock()
	box := a.ensureMailboxLoadedLocked(botID)
	var envs []MailboxEnvelope
	corrupt := 0
	if box != nil {
		corrupt = box.corrupt
		for _, id := range box.order {
			if env := box.byID[id]; env != nil {
				envs = append(envs, *env)
			}
		}
	}
	a.mailboxMu.Unlock()
	if corrupt > 0 {
		rep.unresolved("机器人 %d 信箱日志有 %d 行损坏（%s）：损坏段消息无法重放，记录保留",
			botID, corrupt, a.MailboxPath(botID))
	}
	botExists := a.BotByID(botID) != nil
	changed := false
	now := a.now()
	for _, env := range envs {
		// 机器人已删：全部未终态标 dead，不复活。
		if !botExists {
			if env.State == MailboxPending || env.State == MailboxClaimed {
				a.mailboxTransition(botID, env.ID, "dead", "bot-deleted:机器人已删")
				changed = true
			}
			continue
		}
		// claimed 回收：上一 boot 立即回收，同 boot 超时回收。
		if env.State == MailboxClaimed &&
			(env.ClaimOwner != a.mailboxBootID() ||
				now.Sub(env.ClaimedAt) > mailboxClaimTimeout) {
			a.mailboxTransition(botID, env.ID, "release",
				"claimed 未 ack 对账回收重投")
			env.State = MailboxPending
			changed = true
			rep.repair("信箱消息 %s（%s）claimed 未 ack 已回收回 pending 重投", env.ID, env.Kind)
		}
		// 已删会话：主/子队列去向不在投影标 dead；用户队列
		// 孤儿通知保留明示。
		if (env.State == MailboxPending || env.State == MailboxClaimed) &&
			env.Queue != MailboxQueueUser && env.To.SessionID != 0 &&
			a.SessionByID(env.To.SessionID) == nil {
			a.mailboxTransition(botID, env.ID, "dead", "session-deleted:去向会话已删")
			changed = true
			continue
		}
		if env.Retired {
			continue
		}
		if env.State == MailboxDead && env.Payload.Proj != "usersent" {
			continue
		}
		// 投影重放：按 Proj 种类补缺失旧件。
		switch env.Payload.Proj {
		case "inbox":
			if a.replayInboxProjection(rep, env) {
				changed = true
			}
		case "pending":
			if (env.State == MailboxPending || env.State == MailboxClaimed) &&
				a.replayPendingProjection(rep, env) {
				changed = true
			}
		case "usersent":
			// 批 2：pending 排队/待送达、acked 已送达气泡、
			// dead 未送达气泡（可重试）投影缺失都重放，
			// 入队后/claim 后/ack 前崩溃不丢不重报。
			if a.replayUserSentProjection(rep, env) {
				changed = true
			}
		}
	}
	return changed
}

// replayInboxProjection 信封在而收件箱条目缺失时重建条目：
// pending 重建待汇报（空闲合并汇报），acked 重建已汇报
// （不重复汇报，徽标留未读）。条目已在时空操作。
func (a *App) replayInboxProjection(rep *ReconcileReport, env MailboxEnvelope) bool {
	key := strings.TrimPrefix(env.DedupeKey, "inbox:")
	if key == "" || key == env.DedupeKey {
		return false
	}
	for _, e := range a.Inbox {
		if e != nil && e.Key == key {
			if e.MailboxID == "" {
				e.MailboxID = env.ID
			}
			return false
		}
	}
	kind := env.Payload.LegacyKind
	if kind == "" {
		kind = InboxDone
	}
	entry := &InboxEntry{
		ID: a.id(), Key: key, Kind: kind, BotID: env.BotID,
		SessionID: env.Coords.SessionID, Turn: env.Coords.Turn,
		TaskID: env.Coords.TaskID, ToolID: env.Coords.ToolID,
		ChildSessionID: env.Coords.ChildSessionID,
		Title:          env.Payload.Title, Detail: env.Payload.Conclusion,
		At: env.CreatedAt, MailboxID: env.ID,
	}
	if entry.Title == "" {
		entry.Title = env.Payload.Text
	}
	if env.State == MailboxAcked {
		entry.Reported = true
		entry.ReportedAt = env.AckedAt
	}
	a.Inbox = append(a.Inbox, entry)
	a.trimInbox()
	rep.repair("收件箱条目「%s」投影缺失，已按信箱信封 %s 重放", entry.Title, env.ID)
	return true
}

// replayPendingProjection 待注入信封在而 note 不在会话待
// 注入/已取走里时补回（入队后投影落盘前崩溃不丢结论）。
func (a *App) replayPendingProjection(rep *ReconcileReport, env MailboxEnvelope) bool {
	s := a.SessionByID(env.To.SessionID)
	if s == nil || env.Payload.Text == "" {
		return false
	}
	for _, x := range append(append([]string{}, s.PendingContext...),
		s.PendingContextTaken...) {
		if x == env.Payload.Text {
			return false
		}
	}
	s.PendingContext = append(s.PendingContext, env.Payload.Text)
	rep.repair("会话 %d 待注入上下文投影缺失，已按信箱信封 %s 重放", s.ID, env.ID)
	return true
}

// replayUserSentProjection 用户发送信封在而气泡/队列投影
// 缺失时重放（批 2 发送侧崩溃注入）：
//   - pending user.message：补回队列+气泡；已变真气泡
//     （RoleUser 同文且时刻不早于信封）ack 收尾不重发，
//     队列残留条目一并清；
//   - pending steer/continue：只补气泡（已排入·待送达，
//     队列条可撤回，批 4 per-child 消费者接管投递）；送
//     达标记已在（卡片 transcript/待注入 steer 记录含原
//     文）说明 claim 后已投递、ack 前崩溃，ack 收尾不重
//     投递；
//   - acked：补已送达气泡（直发已变真气泡的不补防双份）；
//   - dead：补未送达气泡供队列条重试/改道；撤回/停止清
//     队列/会话机器人已删的 dead 不复活气泡。
func (a *App) replayUserSentProjection(rep *ReconcileReport, env MailboxEnvelope) bool {
	s := a.SessionByID(env.To.SessionID)
	if s == nil || env.Payload.Text == "" {
		return false
	}
	recExists := false
	for _, rec := range s.UserSent {
		if rec.MailboxID == env.ID {
			recExists = true
			break
		}
	}
	route := env.Payload.Route
	if route == "" {
		route = env.RouteNote
	}
	addRec := func(route string) UserSentRecord {
		rec := UserSentRecord{
			ID: a.id(), Text: env.Payload.Text, At: env.CreatedAt,
			AnchorTurnID: env.Coords.AnchorTurnID, Route: route,
			MailboxID: env.ID, BotID: env.BotID,
		}
		s.UserSent = append(s.UserSent, rec)
		return rec
	}
	trueBubble := false
	for _, m := range s.Messages {
		if m != nil && m.Role == RoleUser && m.Text == env.Payload.Text &&
			!m.At.Before(env.CreatedAt.Add(-2*time.Second)) {
			trueBubble = true
			break
		}
	}
	switch env.State {
	case MailboxPending:
		if env.Kind == MailboxSteer || env.Kind == MailboxContinue {
			if a.userSendDeliveredMarker(s, env) {
				a.mailboxTransition(env.BotID, env.ID, "ack", "已送达·对账确认已投递")
				if !recExists {
					if route == "" || strings.Contains(route, "已排入") {
						route = "已送达·对账确认"
					}
					addRec(route)
				}
				rep.repair("会话 %d 用户发送信封 %s claim 后已投递，对账 ack 不重投递", s.ID, env.ID)
				return true
			}
			if recExists {
				return false
			}
			if route == "" {
				route = "已排入·待送达"
			}
			addRec(route)
			rep.repair("会话 %d 待送达用户发送投影缺失，已按信箱信封 %s 重放气泡", s.ID, env.ID)
			return true
		}
		if trueBubble {
			// 排空已变真气泡、ack 前崩溃：ack 收尾，清队列
			// 与排队气泡残留，不重发。
			a.mailboxTransition(env.BotID, env.ID, "ack", "已送达·对账确认已排空发送")
			for i, id := range s.QueueSentIDs {
				for _, rec := range s.UserSent {
					if rec.MailboxID == env.ID && rec.ID == id {
						s.dequeueAt(i)
						s.removeUserSent(rec.ID)
						rep.repair("会话 %d 排队用户消息已排空，对账清队列残留不重发", s.ID)
						return true
					}
				}
			}
			if recExists {
				for _, rec := range s.UserSent {
					if rec.MailboxID == env.ID {
						s.removeUserSent(rec.ID)
						break
					}
				}
				return true
			}
			return true
		}
		if recExists {
			return false // 投影在，队列对齐由既有归一化负责
		}
		if route == "" {
			route = "排队中"
		}
		rec := addRec(route)
		s.enqueueBoundSent(env.Payload.Text, 0, "", rec.ID)
		rep.repair("会话 %d 排队用户消息投影缺失，已按信箱信封 %s 重放回队列", s.ID, env.ID)
		return true
	case MailboxAcked:
		if trueBubble {
			return false
		}
		if recExists {
			// 投影在但去向停在已排入（ack 后落盘前崩溃）：
			// 按信封刷新气泡去向。
			for i := range s.UserSent {
				if s.UserSent[i].MailboxID == env.ID &&
					strings.Contains(s.UserSent[i].Route, "已排入") && route != "" {
					s.UserSent[i].Route = route
					return true
				}
			}
			return false
		}
		if route == "" {
			route = "已送达"
		}
		addRec(route)
		rep.repair("会话 %d 已送达用户发送气泡缺失，已按信箱信封 %s 重放", s.ID, env.ID)
		return true
	case MailboxDead:
		if recExists {
			for i := range s.UserSent {
				if s.UserSent[i].MailboxID == env.ID &&
					strings.Contains(s.UserSent[i].Route, "已排入") {
					s.UserSent[i].Route = "未送达·可在队列条重试/改道"
					return true
				}
			}
			return false
		}
		for _, prefix := range []string{"withdrawn", "stopped", "session-deleted",
			"bot-deleted", "coalesced", "backpressure"} {
			if strings.HasPrefix(env.DeadReason, prefix) {
				return false // 有意移除，不复活气泡
			}
		}
		addRec("未送达·可在队列条重试/改道")
		rep.repair("会话 %d 未送达用户发送气泡缺失，已按信箱信封 %s 重放供重试/改道", s.ID, env.ID)
		return true
	}
	return false
}

// userSendDeliveredMarker 查 steer/continue 是否已投递的
// 本地标记：卡片 transcript 含原文（steer/续聊投递后落
// 卡），或待注入上下文含 steer/续聊记录。claim 后崩溃对
// 账据此 ack 不重投递（at-least-once 幂等）。
func (a *App) userSendDeliveredMarker(s *Session, env MailboxEnvelope) bool {
	text := strings.TrimSpace(env.Payload.Text)
	if text == "" {
		return false
	}
	for _, m := range s.Messages {
		if m == nil {
			continue
		}
		for _, c := range m.Tools {
			if c != nil && c.ID == env.Coords.ToolID &&
				strings.Contains(c.Details, text) {
				return true
			}
		}
	}
	for _, note := range append(append([]string{}, s.PendingContext...),
		s.PendingContextTaken...) {
		if (strings.Contains(note, "已 steer 子代理") ||
			strings.Contains(note, "已续聊子代理")) &&
			strings.Contains(note, Clip(text, 500)) {
			return true
		}
	}
	return false
}

// synthesizeMissingSubagentDone 合成补发：run 日志有子代理
// 终态、信箱无对应收件箱信封、且投影卡片不在/仍 running
// （完成回送在崩溃中丢失）时，合成收件箱条目+待注入
// note。卡片已终态的历史轮次不补（条目可能已汇报/trim，
// 升级前旧日志不刷屏）；墓碑轮次不复活；会话已删只在
// 崩溃孤儿（runID 高于投影高水位）时合成孤儿条目。
func (a *App) synthesizeMissingSubagentDone(rep *ReconcileReport, files []runLogFile, savedNextID int) bool {
	changed := false
	for _, f := range files {
		runs := make([]*RunState, 0, len(f.States))
		for _, st := range f.States {
			if st != nil && len(st.SubagentTools) > 0 && !st.Tombstoned {
				runs = append(runs, st)
			}
		}
		sort.Slice(runs, func(i, j int) bool { return runs[i].RunID < runs[j].RunID })
		for _, st := range runs {
			toolIDs := make([]string, 0, len(st.SubagentTools))
			for id := range st.SubagentTools {
				toolIDs = append(toolIDs, id)
			}
			sort.Strings(toolIDs)
			for _, toolID := range toolIDs {
				if a.synthesizeOneSubagentDone(rep, f, st, toolID, savedNextID) {
					changed = true
				}
			}
		}
	}
	return changed
}

func (a *App) synthesizeOneSubagentDone(rep *ReconcileReport, f runLogFile,
	st *RunState, toolID string, savedNextID int) bool {
	status := st.SubagentTools[toolID]
	failed := status == "failed"
	inboxKey := fmt.Sprintf("subagent:%d:%d:%s", f.SessionID, st.RunID, toolID)
	// 信箱/投影已有对应条目即不合成（去重真相在信箱）。
	for _, b := range a.Bots {
		if b != nil && a.mailboxByDedupe(b.ID, "inbox:"+inboxKey) != nil {
			return false
		}
	}
	for _, e := range a.Inbox {
		if e != nil && e.Key == inboxKey {
			return false
		}
	}
	s := a.SessionByID(f.SessionID)
	var card *ToolCall
	if s != nil {
		for _, m := range s.Messages {
			if m == nil || m.ID != st.RunID {
				continue
			}
			for _, c := range m.Tools {
				if c != nil && c.ID == toolID {
					card = c
				}
			}
		}
	}
	if card != nil && card.State != ToolRunning {
		return false // 卡片已终态：历史轮次，不补发刷屏
	}
	if s == nil && st.RunID <= savedNextID {
		return false // 会话已删的旧轮次，不复活
	}
	label := st.SubagentLabels[toolID]
	if label == "" && card != nil {
		label = subagentLabel(card)
	}
	if label == "" {
		label = "子任务"
	}
	kind, verb := InboxDone, "完成"
	if failed {
		kind, verb = InboxFailed, "失败"
	}
	detail := ""
	child := ""
	if card != nil {
		detail = conclusionHead(subagentConclusionText(card), 280)
		child = subagentChildID(card)
	}
	owner := f.BotID
	sessionID := 0
	taskID := 0
	if s != nil {
		owner = a.inboxOwnerBot(s)
		sessionID, taskID = s.ID, s.TaskID
	}
	title := "子任务「" + label + "」" + verb + "（对账补发）"
	if s == nil {
		title = "子任务「" + label + "」" + verb + "(原会话已删·对账补发)"
	}
	if detail == "" {
		detail = "完成回送在崩溃中丢失，已按 run 日志对账补发；结论见子会话/任务弹窗"
	}
	a.recordInbox(InboxEntry{
		Key: inboxKey, Kind: kind, BotID: owner,
		SessionID: sessionID, Turn: st.RunID, TaskID: taskID,
		ToolID: toolID, ChildSessionID: child,
		Title: title, Detail: detail,
	})
	rep.repair("run 日志子代理终态（会话 %d 轮次 %d 工具 %s）信箱无对应消息，已合成补发收件箱条目",
		f.SessionID, st.RunID, toolID)
	// 待注入 note 同步合成（主轮下一轮知道结论已到）：卡片
	// 结论在则带首句，不在则明示去向，不编造结论。
	if s != nil {
		noteKind := MailboxSubagentDone
		if failed {
			noteKind = MailboxSubagentFailed
		}
		note := "【后台子代理「" + label + "」" + verb + "·完成汇报（对账补发）】"
		if detail != "" {
			note += "\n结论首句：" + detail
		}
		if child != "" {
			note += "\n子会话: " + child + "(需追问/补充时传 childSessionId 续派同一子会话)"
		}
		note += "\n(完成回送在崩溃中丢失,已按 run 日志对账补发;汇报前对照契约条目核对,不要只报已完成。)"
		a.appendPendingContext(s, MailboxEnvelope{
			Kind: noteKind,
			From: MailboxParty{Kind: "subagent", BotID: s.BotID, SessionID: s.ID,
				Turn: st.RunID, ToolID: toolID, ChildSessionID: child, Label: label},
			Coords: MailboxCoords{Turn: st.RunID, TaskID: s.TaskID,
				ToolID: toolID, ChildSessionID: child},
			DedupeKey: fmt.Sprintf("subagent-note:%d:%d:%s", s.ID, st.RunID, toolID),
			Payload:   MailboxPayload{Conclusion: detail, ReportRef: child},
			RouteNote: "对账补发",
		}, note)
	}
	return true
}
