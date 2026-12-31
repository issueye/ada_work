package app

// 统一信箱批 2：用户发送入队先行。
//
// 所有用户发送入口（主输入 Send、排队 Enqueue、任务弹窗
// steer/续聊/停止）统一走 submitUserSend：组信封 → 入队
// fsync 受理 → 投影用户气泡（UserSent 记录，routeNote
// 「已排入」）→ 返回受理。通用发送由同步消费者
// consumeUserSend 按消费时当前状态决定注入当前轮/开新一
// 轮/排队（路由判定从发送点移到消费者，发送点不再先判
// 去向再分别落记录）；steer/continue/stop 指令（显式目
// 标与通用路由转入的）进子会话队列，由 per-child 串行
// 消费者消费时寻址投递（批 4，mailbox_child.go），发送
// 点不再同步 RPC 直连寻址，句柄撞号/刚结束/进程重启不
// 再让发送当场失败（EINVAL 从根上消除）。
//
// 状态迁移：已排入（pending）→ 已送达（ack）→ 已读
// （route 事件，气泡去向标记同步：插话/steer 锚轮收尾、
// 续聊回复到达、直发轮收尾时标已读）。排队是已排入的
// 子态（claim release 回 pending 等 drainQueue claim+ack）。
// 发送失败不吞消息：明确未送达自动改道排队/新一轮（同一
// 信封同一气泡，不双份）；送达不明/显式目标失败标 dead，
// 气泡保留未送达标记，队列条可重试（新信封，dead 不复
// 活）或改道主会话/排队。崩溃在入队后/claim 后/ack 前由
// 对账回收重投/重放气泡（mailbox_reconcile.go），消费方
// 按 dedupeKey 与送达标记幂等，不丢不重报。
//
// 守口径：不硬闸不拒绝工具不停轮（信箱写失败退化投影+
// 直投，见 mailboxEnqueueQuiet）；同步 subagent、审批门
// 禁、declare_short_task 不变；流式增量不进队列。

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ErrUserSendDead 表示发送已入信箱受理但投递失败标 dead：
// 消息没丢，气泡在主对话、队列条可重试/改道；调用方
// （任务弹窗）据此清草稿，不与 dead 条目双份重发。
var ErrUserSendDead = errors.New("发送已入信箱但未送达")

// userSendIntent 是发送意图：kind 空=主输入通用发送（去
// 向由消费者按当前状态判定），steer/continue/stop=显式
// 子代理目标指令（任务弹窗，批 4 入子会话队列 per-child
// 串行消费），queue=显式排队（排队按钮/enqueueUser）。
type userSendIntent struct {
	kind       string
	coords     MailboxCoords
	queueRoute string // queue 意图气泡去向（空=排队中）
	taskKey    string // queue 意图绑定子任务（等结果排队）
	images     []ImageAttachment
	reuseRecID int // dead 重试复用气泡记录 id（0=新建）
	// origin/title 是子会话指令来源（批 4）：route=通用
	// 路由转入（明确未送达自动改道主会话），空=显式目标
	// （失败 dead 明示）；title 是目标子任务名。
	origin string
	title  string
}

// userSendSubmission 是一次已受理发送的消费者句柄：信封+
// 气泡投影坐标，消费结局（送达/排队/dead）写回这里。
type userSendSubmission struct {
	s         *Session
	text      string
	recID     int
	envID     string
	delivery  string // steer 送达态 delivered/queued
	queued    bool
	direct    bool
	read      bool // 续聊回复已到达（已读）
	acked     bool
	err       error
	routeNote string // 最近一次 routeNote（测试/诊断）
}

func (sub *userSendSubmission) botID() int {
	if sub == nil || sub.s == nil {
		return 0
	}
	return sub.s.BotID
}

// submitUserSend 是全部用户发送入口的统一受理点：先入队
// fsync、投影气泡并落盘（入队瞬间气泡可见），再同步消费
// 投递。返回的 submission 带消费结局；err 非空只表示标
// dead 未送达（消息在信箱+气泡里可重试），受理本身不因
// 投递失败而吞消息。
func (a *App) submitUserSend(s *Session, text string, intent userSendIntent) *userSendSubmission {
	text = strings.TrimSpace(text)
	if s == nil || (text == "" && len(intent.images) == 0) {
		return &userSendSubmission{s: s, text: text, err: errors.New("消息不能为空")}
	}
	if text == "" {
		text = "[图片]"
	}
	kind, queue, anchor, route := MailboxUserMessage, MailboxQueueMain,
		userSentAnchor(s), "已排入·待送达"
	switch intent.kind {
	case "steer":
		kind, queue, anchor, route = MailboxSteer, MailboxQueueSubagent,
			intent.coords.Turn, "已排入·待送达子代理"
	case "continue":
		kind, queue, anchor, route = MailboxContinue, MailboxQueueSubagent,
			intent.coords.Turn, "已排入·待续聊子代理"
	case "stop":
		kind, queue, anchor, route = MailboxStop, MailboxQueueSubagent,
			intent.coords.Turn, "已排入·待停止子代理"
	case "queue":
		route = intent.queueRoute
		if route == "" {
			route = "排队中"
		}
	}
	coords := intent.coords
	coords.SessionID = s.ID
	coords.AnchorTurnID = anchor
	recID := intent.reuseRecID
	if recID == 0 {
		recID = a.id()
	}
	dedupe := fmt.Sprintf("user-sent:%d:%d", s.ID, recID)
	if intent.reuseRecID != 0 {
		// dead 重试新信封：旧 dead 不复活，新尝试新去重键。
		dedupe = fmt.Sprintf("user-sent-retry:%d:%d:%d", s.ID, recID, a.id())
	}
	toKind := "main"
	if queue == MailboxQueueSubagent {
		toKind = "subagent"
	}
	env, _ := a.mailboxEnqueueQuiet(MailboxEnvelope{
		BotID: s.BotID, Kind: kind, Queue: queue,
		From: MailboxParty{Kind: "user", BotID: s.BotID, SessionID: s.ID},
		To: MailboxParty{Kind: toKind, BotID: s.BotID, SessionID: s.ID,
			Turn: coords.Turn, ToolID: coords.ToolID, ChildSessionID: coords.ChildSessionID},
		Coords:    coords,
		DedupeKey: dedupe,
		Payload: MailboxPayload{Text: text, Title: intent.title, Proj: "usersent",
			Route: route, LegacyKind: intent.kind, Origin: intent.origin,
			Queued: intent.kind == "queue", TaskKey: intent.taskKey},
		RouteNote: route,
	})
	sub := &userSendSubmission{s: s, text: text, recID: recID, routeNote: route}
	if env != nil {
		sub.envID = env.ID
	}
	// 投影气泡：新记录追加；重试复用记录更新信封指向与
	// 去向，气泡不双份。入队瞬间可见，落盘后才消费。
	found := false
	for i := range s.UserSent {
		if s.UserSent[i].ID == recID {
			s.UserSent[i].MailboxID = sub.envID
			s.UserSent[i].BotID = s.BotID
			s.UserSent[i].Route = route
			s.UserSent[i].AnchorTurnID = anchor
			found = true
			break
		}
	}
	if !found {
		s.UserSent = append(s.UserSent, UserSentRecord{
			ID: recID, Text: text, At: a.now(), AnchorTurnID: anchor,
			Route: route, MailboxID: sub.envID, BotID: s.BotID,
		})
	}
	s.Preview = Clip(text, 88)
	s.Updated = a.now()
	// 不在此 persist：信封 fsync 已是受理真相，气泡投影崩
	// 溃后按信封重放；消费/调用方按既有口径落盘，避免发送
	// 路径多两次整份 state fsync 拖慢续聊看门狗等时序。
	if isChildCommandKind(kind) {
		// 批 4：指令只入队受理+气泡投影，投递归 per-child
		// 串行消费者（kick 同步排空该 child 队列，消费者
		// 消费时寻址；排队/延后时受理即返回，气泡与队列
		// 条明示已排入，结局随消费迁移）。
		a.kickChildConsumer(sub, intent)
	} else {
		a.consumeUserSend(sub, intent)
	}
	// 气泡仍在时预览认用户原话（续聊同步回复的消费轮汇报
	// 可能在消费中改过预览，受理口径以发送为准）。
	for _, rec := range s.UserSent {
		if rec.ID == recID {
			s.Preview = Clip(text, 88)
			break
		}
	}
	return sub
}

// setRoute 同步信封 routeNote 与气泡去向标记（状态迁移
// append route 事件，投影同帧更新）。
func (a *App) setUserSendRoute(sub *userSendSubmission, routeNote, recRoute string, anchor int) {
	sub.routeNote = routeNote
	if sub.envID != "" {
		a.mailboxSetRoute(sub.botID(), sub.envID, routeNote, recRoute)
	}
	for i := range sub.s.UserSent {
		if sub.s.UserSent[i].ID == sub.recID {
			if recRoute != "" {
				sub.s.UserSent[i].Route = recRoute
			}
			if anchor != 0 {
				sub.s.UserSent[i].AnchorTurnID = anchor
			}
			break
		}
	}
}

// ackUserSend 送达收尾：routeNote 已送达（或已读）+ ack。
func (a *App) ackUserSend(sub *userSendSubmission, routeNote, recRoute string, anchor int) {
	if sub.read && strings.HasPrefix(routeNote, "已送达") {
		routeNote = "已读" + strings.TrimPrefix(routeNote, "已送达")
		if recRoute != "" && !strings.Contains(recRoute, "已读") {
			recRoute += "·已读"
		}
	}
	a.setUserSendRoute(sub, routeNote, recRoute, anchor)
	if sub.envID != "" {
		a.mailboxTransition(sub.botID(), sub.envID, "ack", routeNote)
	}
	sub.acked = true
}

// markSubmissionRead 续聊回复到达标已读：同步回复在 ack
// 前只记 flag 由 ackUserSend 合并，异步回复在 ack 后直接
// 更新 routeNote 与气泡去向。
func (a *App) markSubmissionRead(sub *userSendSubmission) {
	sub.read = true
	if !sub.acked {
		return
	}
	for i := range sub.s.UserSent {
		if sub.s.UserSent[i].ID == sub.recID &&
			!strings.Contains(sub.s.UserSent[i].Route, "已读") {
			route := sub.s.UserSent[i].Route + "·已读"
			a.setUserSendRoute(sub, "已读·"+route, route, 0)
			a.persist()
			break
		}
	}
}

// deadUserSend 未送达收尾：信封 dead、气泡保留未送达标记
// 可在队列条重试/改道，消息不吞。
func (a *App) deadUserSend(sub *userSendSubmission, reason string, err error) {
	recRoute := "未送达·可在队列条重试/改道"
	if err != nil && !steerDefinitivelyUndelivered(err) {
		recRoute = "未确认送达·可在队列条重试/改道（可能已送达）"
	}
	a.setUserSendRoute(sub, "未送达·"+reason, recRoute, 0)
	if sub.envID != "" {
		a.mailboxTransition(sub.botID(), sub.envID, "dead", reason)
	}
	if err != nil {
		sub.err = fmt.Errorf("%w：%s", ErrUserSendDead, err.Error())
	}
	a.persist() // dead 气泡落盘，重启队列条仍可重试
}

// queueUserSend 把已受理发送转排队子态（批 5：信封标
// Queued+依赖绑定、claim release 回 pending、气泡去向
// 排队中）；排空时 drainQueue claim+ack 变真气泡。旧
// Session.Queue 平行数组整删，队列就是 Queued 信封。
func (a *App) queueUserSend(sub *userSendSubmission, taskKey, recRoute, routeNote string) {
	if recRoute == "" {
		recRoute = "排队中"
	}
	if routeNote == "" {
		routeNote = "已排入·" + recRoute
	}
	// 子会话指令改道排队（批 4）：指令信封 ack+retire 不
	// 回子队列重泵，同一气泡转新排队信封（user.message
	// pending 等 drainQueue）。
	if env := a.mailboxEnvelopeByID(sub.botID(), sub.envID); env != nil &&
		isChildCommandKind(env.Kind) {
		a.mailboxAckRetire(sub.botID(), sub.envID, routeNote, routeNote)
		next := a.submitUserSend(sub.s, sub.text, userSendIntent{
			kind: "queue", queueRoute: recRoute, taskKey: taskKey,
			reuseRecID: sub.recID,
		})
		sub.envID, sub.queued, sub.routeNote = next.envID, true, routeNote
		// 新排队信封 routeNote 与改道原因对齐（队列条明示）。
		a.setUserSendRoute(sub, routeNote, recRoute, 0)
		return
	}
	if sub.envID != "" {
		a.mailboxQueueRelease(sub.botID(), sub.envID, taskKey, routeNote)
	}
	a.setUserSendRoute(sub, routeNote, recRoute, 0)
	sub.queued = true
}

// directUserSend 开新一轮直发：真 RoleUser 气泡替代投影
// 记录防双份，信封 ack 已送达；发送失败轮次已在对话里
// 明示失败（dispatchTurn 收尾），信封同样 ack 不假装待发。
func (a *App) directUserSend(sub *userSendSubmission, images []ImageAttachment) {
	s := sub.s
	text := sub.text
	if len(images) > 0 && text == "[图片]" {
		text = ""
	}
	err := a.sendText(s, text, images)
	s.removeUserSent(sub.recID)
	note := "已送达·已开新一轮"
	if err != nil {
		note = "已送达·本轮发送失败（见对话明示）"
	}
	sub.routeNote = note
	if sub.envID != "" {
		a.mailboxSetRoute(sub.botID(), sub.envID, note, note)
		a.mailboxAckRetire(sub.botID(), sub.envID, note, note)
		// 直发轮收尾标已读（内存映射，崩溃只丢已读标记）。
		if turn := lastTurnID(s); turn != 0 {
			if a.mailboxDirectRead == nil {
				a.mailboxDirectRead = map[int]string{}
			}
			a.mailboxDirectRead[turn] = sub.envID
		}
	}
	sub.direct = true
	a.persist() // 投影记录移除落盘，防重启双气泡
}

// consumeUserSend 是通用/排队发送消费者：claim 信封后按
// 当前状态投递，通用发送在此判定去向（routeForText），
// 发送点不再预判。steer/continue/stop 指令不走这里——
// submitUserSend 直接入子会话队列由 per-child 消费者投
// 递（批 4，mailbox_child.go），旧同步 steer/continue
// RPC 直连路径已整删。
func (a *App) consumeUserSend(sub *userSendSubmission, intent userSendIntent) {
	if sub.envID != "" && !a.mailboxClaimByID(sub.botID(), sub.envID) {
		// 已被 claim/ack/dead（并发撤回或重复消费）：不重复
		// 投递，气泡与信封状态为准。
		if env := a.mailboxEnvelopeByID(sub.botID(), sub.envID); env != nil &&
			env.State != MailboxPending {
			return
		}
	}
	if intent.kind == "queue" {
		a.queueUserSend(sub, intent.taskKey, intent.queueRoute, "")
		return
	}
	a.consumeGenericUserSend(sub, intent)
}

// forwardToChildQueue 把通用发送转入子会话指令队列（批
// 4）：原 user.message 信封 ack+retire（已转子会话队列，
// 不双份占队列条），同一气泡复用、去向改已排入，指令
// 信封带 origin=route——消费时寻址明确未送达时消费者自
// 动改道主会话排队/新一轮+人话提示（fallbackUndelivered
// 口径保留），送达不明标 dead 可重试/改道。
func (a *App) forwardToChildQueue(sub *userSendSubmission, kind string, route RouteDecision) {
	if sub.envID != "" {
		a.mailboxAckRetire(sub.botID(), sub.envID, "已转子会话队列", "已转子会话队列")
	}
	next := a.submitUserSend(sub.s, sub.text, userSendIntent{
		kind: kind, origin: "route", title: route.Title,
		coords: MailboxCoords{Turn: route.Turn, ToolID: route.ToolID,
			ChildSessionID: route.ChildSessionID},
		reuseRecID: sub.recID,
	})
	sub.envID, sub.delivery, sub.queued, sub.err, sub.routeNote =
		next.envID, next.delivery, next.queued, next.err, next.routeNote
}

// consumeGenericUserSend 通用发送消费：按消费时状态决定
// 插话注入/steer/续聊/等结果排队/直答/新一轮/排队，语
// 义与批 2 前 Send 路由分支逐条一致，只是判定与落记录
// 都收进消费者、同一信封同一气泡贯穿改道。
func (a *App) consumeGenericUserSend(sub *userSendSubmission, intent userSendIntent) {
	s, text := sub.s, sub.text
	if len(intent.images) > 0 {
		a.directUserSend(sub, intent.images)
		return
	}
	busy := s.Running()
	if route, show := a.routeForText(s, text); show {
		switch route.Kind {
		case RouteSteerMain:
			if err := a.InsertContext(s.ID, steerMainText(text), "插话"); err != nil {
				a.BotNotice(s.BotID, "插话未送达当前轮",
					"注入失败("+err.Error()+")，已改为排队，本轮结束后发送。", "warning")
				a.queueUserSend(sub, "", "排队中", "已排入·改道排队（插话未送达）")
				if !s.Running() && a.Engine != nil {
					a.drainQueue(s, a.Engine) // 本轮刚结束的竞态立即发
				}
				return
			}
			anchor := route.Turn
			if anchor == 0 {
				anchor = userSentAnchor(s)
			}
			a.ackUserSend(sub, "已送达·已插话当前轮", "已插话当前轮", anchor)
			return
		case RouteSteer:
			// 转子会话指令队列，per-child 消费者消费时寻址：
			// 运行中 steer 注入、已结束自动转续聊、明确未送
			// 达自动改道主会话（origin=route）。
			a.forwardToChildQueue(sub, "steer", route)
			return
		case RouteContinue:
			if !busy {
				a.forwardToChildQueue(sub, "continue", route)
				return
			}
			// 主轮运行中不能直发子会话（并发写互斥）：插话
			// 注入当前轮请其续派同一子会话；注入失败明示
			// 降级排队+主队列 note 说明，不静默丢。
			steer := "【用户插话 · 续聊子代理】用户想续聊已结束子代理「" + route.Title +
				"」(子会话 " + route.ChildSessionID + "):" + text +
				"\n请续派同一子会话处理(优先 async=true 异步派发后释放本轮)，不要并发直写子会话，也不要等本轮结束才处理。"
			if err := a.InsertContext(s.ID, steer, "插话"); err != nil {
				a.BotNotice(s.BotID, "插话未送达当前轮",
					"注入失败("+err.Error()+")，续聊消息已改为排队。", "warning")
				a.enqueueMainNote(s, MailboxEnvelope{
					Kind:   MailboxContinue,
					Coords: MailboxCoords{Turn: route.Turn, ToolID: route.ToolID, ChildSessionID: route.ChildSessionID},
				}, "【用户想续聊已结束子代理「"+route.Title+"」(子会话 "+route.ChildSessionID+")，主轮运行中已排队】下一轮请续派同一子会话处理排队消息。")
				a.queueUserSend(sub, "", "排队中", "已排入·改道排队（续聊插话未送达）")
			} else {
				recRoute := "已插话当前轮·续聊子代理「" + route.Title + "」"
				a.ackUserSend(sub, "已送达·"+recRoute, recRoute, userSentAnchor(s))
			}
			return
		case RouteQueueWait:
			note := "排队中"
			if route.Title != "" {
				note = "排队中·等「" + route.Title + "」完成后发送"
			}
			a.queueUserSend(sub, route.TaskKey, note, "")
			if !busy && a.Engine != nil {
				a.drainQueue(s, a.Engine) // 绑定已终态的竞态立即发
			}
			return
		case RouteDirect:
			a.enqueueMainNote(s, MailboxEnvelope{Kind: MailboxSystemNotice},
				"【路由:简单问答】用户下一条是简单问答，直接回答，不要派子代理。")
		}
	}
	if busy || compactRunning(s) {
		a.queueUserSend(sub, "", "排队中", "")
		return
	}
	a.directUserSend(sub, nil)
}

// fallbackUndelivered 是通用发送 steer/续聊失败的消费者
// 改道（原 fallbackRouteSend，批 2 改为同一信封同一气泡
// 贯穿）：明确未送达自动回退排队/新一轮+toast 明示，待
// 注入上下文让主轮知道没送达子代理；送达不明标 dead，
// 气泡+队列条可重试/改道，不自动重发防双份、不吞消息。
func (a *App) fallbackUndelivered(sub *userSendSubmission, route RouteDecision, err error, what string) {
	s := sub.s
	reason := steerFailureReason(err)
	if !steerDefinitivelyUndelivered(err) {
		a.deadUserSend(sub, reason, err)
		a.BotNotice(s.BotID, what+"未确认送达",
			reason+"。消息已入信箱并在对话区明示，可在输入框上方队列条重试或改道（可能已送达，重试可能重复）。", "warning")
		return
	}
	a.markSteerUnreachable(s.ID, route.Turn, route.ToolID)
	target := route.Title
	if target == "" {
		target = "子代理"
	}
	a.enqueueMainNote(s, MailboxEnvelope{
		Kind:   MailboxSystemNotice,
		Coords: MailboxCoords{Turn: route.Turn, ToolID: route.ToolID, ChildSessionID: route.ChildSessionID},
	}, "【路由回退】用户原本要把下一条发给子代理「"+target+"」，但未送达("+reason+
		")，已自动改走主会话。请直接处理用户这条消息并同步该子任务当前状态，不要假装已送达子代理，也不要并发直写其子会话。")
	if s.Running() {
		a.queueUserSend(sub, "", "排队中", "已排入·改道排队（"+what+"未送达）")
		a.BotNotice(s.BotID, what+"未送达，已改排队",
			"「"+target+"」"+reason+"。消息已排队，本轮结束后发送。", "warning")
	} else {
		a.directUserSend(sub, nil)
		a.BotNotice(s.BotID, what+"未送达，已改新一轮",
			"「"+target+"」"+reason+"。消息已改走主会话新一轮发送。", "warning")
	}
}

// subagentCardOf 按坐标找子代理卡片（续聊气泡文案用）。
func (a *App) subagentCardOf(sessionID, turn int, toolID string) *ToolCall {
	_, _, card := a.findSubagentCard(sessionID, turn, toolID)
	return card
}

// markUserSentReadForTurn 锚轮收尾时把已送达气泡标已读
// （插话/steer 被当前轮读过、直发轮已回复）：routeNote
// 已送达→已读，气泡去向同步加「·已读」。
func (a *App) markUserSentReadForTurn(s *Session, turn int) {
	if s == nil || turn == 0 {
		return
	}
	changed := false
	// route 更新按机器人攒批一次 write+延后 fsync(批4:
	// 收尾标已读不再逐条写盘)。
	routes := map[int][]mailboxEvent{}
	addRoute := func(botID int, id, note, route string) {
		routes[botID] = append(routes[botID], mailboxEvent{
			ID: id, Note: note, Route: route})
	}
	if envID := a.mailboxDirectRead[turn]; envID != "" {
		delete(a.mailboxDirectRead, turn)
		addRoute(s.BotID, envID, "已读·已开新一轮", "已读·已开新一轮")
		changed = true
	}
	for i := range s.UserSent {
		rec := &s.UserSent[i]
		if rec.AnchorTurnID != turn || strings.Contains(rec.Route, "已读") ||
			strings.Contains(rec.Route, "排队") || strings.Contains(rec.Route, "未送达") ||
			strings.Contains(rec.Route, "未确认") || strings.Contains(rec.Route, "已排入") {
			continue
		}
		rec.Route += "·已读"
		if rec.MailboxID != "" {
			botID := rec.BotID
			if botID == 0 {
				botID = s.BotID
			}
			addRoute(botID, rec.MailboxID, "已读·"+rec.Route, rec.Route)
		}
		changed = true
	}
	for botID, specs := range routes {
		a.mailboxRouteBatch(botID, specs)
	}
	if changed {
		a.persist()
	}
}

// MailboxQueueEntry 是队列条明细一行：分类+状态文字+去向
// 明示，可撤回（未消费用户消息）/可重试改道（dead）/
// 可改道插话（排队中）按标记给操作。
type MailboxQueueEntry struct {
	ID          string
	Kind        string
	Category    string // 用户/完成/失败/计划/需拍板/通知
	Text        string
	State       string // pending/claimed/dead/acked
	Status      string // 状态带文字（已排入/排队中/未送达/已送达/已读…）
	RouteNote   string
	DeadReason  string
	CanWithdraw bool
	CanRetry    bool
	CanInject   bool
	At          time.Time
	// 任务坐标（子代理计划/完成/失败）：队列条点开跳任务
	// 弹窗对应任务，不在队列条里摊全文。
	TaskSessionID  int
	TaskTurnID     int
	TaskToolID     string
	ChildSessionID string
}

// MailboxQueueView 是输入框上方队列条读模型：待消费总数
// 与分类计数（用户/完成/失败/计划/需拍板/通知）、未送达
// dead 数、明细条目（dead 优先、待消费按优先级道、最近
// 已送达/已读用户消息尾随）。
type MailboxQueueView struct {
	Pending   int
	User      int
	Done      int
	Failed    int
	Plan      int
	Decision  int
	Notice    int
	Dead      int
	Queued    int // 会话队列待发送条数（待发送 N 条口径）
	Delivered int // 本轮已送达/已插话条数（明细尾随）
	Entries   []MailboxQueueEntry
}

// mailboxCategory 信封分类计数口径。
func mailboxCategory(kind string) string {
	switch kind {
	case MailboxUserMessage, MailboxSteer, MailboxContinue, MailboxStop:
		return "用户"
	case MailboxSubagentDone:
		return "完成"
	case MailboxSubagentFailed:
		return "失败"
	case MailboxSubagentPlan:
		return "计划"
	case MailboxDecisionRequest, MailboxDecisionAnswer:
		return "需拍板"
	default:
		return "通知"
	}
}

type mailboxViewCacheEntry struct {
	seq     int64
	turn    int
	running bool
	view    MailboxQueueView
}

// mailboxSeq 返回某机器人信箱当前日志序号（缓存失效键）。
func (a *App) mailboxSeq(botID int) int64 {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return -1
	}
	return box.seq
}

// MailboxQueueViewOf 折算某会话队列条：信箱 pending/claimed
// 按分类计数（只认去向/坐标属本会话的信封，bot.wait 等
// 待订阅不占队列条），dead 用户发送与最近已送达用户消
// 息进明细。待发送数认 Queued 信封（批 5 平行数组整删）。
func (a *App) MailboxQueueViewOf(sessionID int) MailboxQueueView {
	s := a.SessionByID(sessionID)
	if s == nil {
		return MailboxQueueView{}
	}
	// 卡顿修复批 3：缓存判定只看信箱 seq+轮次+运行态
	// O(1)（原判定先 queuedEnvelopes 复制全部信封，缓存
	// 命中也付全量复制）。队列变化必 append 事件 bump
	// seq；running 影响已送达展示与 CanInject，一并入键
	// （原键缺 running，轮次结束同 turn 会命中陈旧视图）。
	seq := a.mailboxSeq(s.BotID)
	turn := currentTurnID(s)
	running := s.Running()
	if cached, ok := a.mailboxViewCache[sessionID]; ok &&
		cached.seq == seq && cached.turn == turn && cached.running == running {
		return cached.view
	}
	view := a.mailboxQueueViewUncached(s)
	if a.mailboxViewCache == nil {
		a.mailboxViewCache = map[int]mailboxViewCacheEntry{}
	}
	a.mailboxViewCache[sessionID] = mailboxViewCacheEntry{
		seq: seq, turn: turn, running: running, view: view}
	return view
}

func firstNonZeroInt(vals ...int) int {
	for _, v := range vals {
		if v != 0 {
			return v
		}
	}
	return 0
}

// mailboxQueueSuppressed 折算队列条不重复报的 pending/
// claimed 信封 id：同一子代理事件（kind+会话+轮次+工具/
// 子会话相同）的收件箱投影与主队列 note 只留主队列一条；
// 同 coalesce 组（:main/:user 后缀归一）只留最新一条。
func mailboxQueueSuppressed(envs []MailboxEnvelope, sessionID int) map[string]bool {
	type cand struct {
		env  MailboxEnvelope
		rank int // 主队列 0 优先于收件箱投影 1
	}
	best := map[string]cand{}
	for _, env := range envs {
		if env.State != MailboxPending && env.State != MailboxClaimed {
			continue
		}
		if env.Coords.SessionID != sessionID && env.To.SessionID != sessionID &&
			env.From.SessionID != sessionID {
			continue
		}
		var key string
		switch env.Kind {
		case MailboxSubagentPlan, MailboxSubagentDone, MailboxSubagentFailed:
			tool := firstNonEmptyStr(env.Coords.ToolID, env.From.ToolID)
			child := firstNonEmptyStr(env.Coords.ChildSessionID, env.From.ChildSessionID)
			if tool == "" && child == "" {
				continue
			}
			key = fmt.Sprintf("%s|%d|%d|%s|%s", env.Kind,
				firstNonZeroInt(env.Coords.SessionID, env.From.SessionID, sessionID),
				firstNonZeroInt(env.Coords.Turn, env.From.Turn), tool, child)
		default:
			continue
		}
		rank := 1
		if env.Payload.Proj == "main" || env.Payload.Proj == "pending" ||
			env.Queue == MailboxQueueMain {
			rank = 0
		}
		cur, ok := best[key]
		if !ok || rank < cur.rank || (rank == cur.rank && env.Seq > cur.env.Seq) {
			best[key] = cand{env: env, rank: rank}
		}
	}
	keep := map[string]bool{}
	for _, c := range best {
		keep[c.env.ID] = true
	}
	suppressed := map[string]bool{}
	for _, env := range envs {
		if env.State != MailboxPending && env.State != MailboxClaimed {
			continue
		}
		switch env.Kind {
		case MailboxSubagentPlan, MailboxSubagentDone, MailboxSubagentFailed:
		default:
			continue
		}
		tool := firstNonEmptyStr(env.Coords.ToolID, env.From.ToolID)
		child := firstNonEmptyStr(env.Coords.ChildSessionID, env.From.ChildSessionID)
		if tool == "" && child == "" {
			continue
		}
		if !keep[env.ID] {
			suppressed[env.ID] = true
		}
	}
	return suppressed
}

// mailboxPlanQueueTitle 计划条目队列条标题：只报子代理与
// 计划/方向，计划全文去任务弹窗看。
func mailboxPlanQueueTitle(env MailboxEnvelope, text string) string {
	if label := strings.TrimSpace(env.From.Label); label != "" {
		return "子代理「" + label + "」计划/方向"
	}
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	line = strings.Trim(line, "【】")
	if line == "" {
		return "子代理计划/方向"
	}
	return Clip(line, 64)
}

func (a *App) mailboxQueueViewUncached(s *Session) MailboxQueueView {
	sessionID := s.ID
	view := MailboxQueueView{Queued: a.queuedCount(s)}
	recByEnv := map[string]UserSentRecord{}
	for _, rec := range s.UserSent {
		if rec.MailboxID != "" {
			recByEnv[rec.MailboxID] = rec
		}
	}
	// 批 3：指针扫历史只复制队列条可能展示的信封（原全
	// 量复制后再过滤、为最终丢弃的历史逐封建条目 Clip）。
	// 谓词与下方 switch 展示口径一致：pending/claimed 全
	// 部、dead 可重试用户发送、当前轮已送达用户发送；
	// 其余历史只付字段比较，压实后扫描量级有界。
	running, turn := s.Running(), currentTurnID(s)
	envs := a.mailboxScanCopies(s.BotID, func(env *MailboxEnvelope) bool {
		if env.Kind == MailboxBotWait {
			return false
		}
		if env.Coords.SessionID != sessionID &&
			env.To.SessionID != sessionID && env.From.SessionID != sessionID {
			return false
		}
		switch env.State {
		case MailboxPending, MailboxClaimed:
			return true
		case MailboxDead:
			return env.Payload.Proj == "usersent" && !env.Retired &&
				!strings.HasPrefix(env.DeadReason, "withdrawn") &&
				!strings.HasPrefix(env.DeadReason, "stopped") &&
				!strings.HasPrefix(env.DeadReason, "session-deleted") &&
				!strings.HasPrefix(env.DeadReason, "bot-deleted")
		case MailboxAcked:
			return env.Payload.Proj == "usersent" &&
				env.Kind != MailboxUserMessage && running &&
				env.Coords.AnchorTurnID == turn
		}
		return false
	})
	// 同一子代理事件双写去重：计划/完成/失败同时有收件箱
	// 用户队列信封（Proj=inbox，待汇报）与主队列 note
	// （Proj=main，待消费），是同一事实的两个消费者投影，
	// 队列条只报一条（主队列优先）；同 coalesce 组存量
	// 重复也只留最新。信封本身不删，各消费者 ack 不变。
	suppressed := mailboxQueueSuppressed(envs, sessionID)
	var dead, pending, acked []MailboxQueueEntry
	for _, env := range envs {
		if suppressed[env.ID] {
			continue
		}
		if env.Kind == MailboxBotWait {
			continue // 等待订阅在机器人行明示，不占队列条
		}
		if env.Coords.SessionID != sessionID && env.To.SessionID != sessionID &&
			env.From.SessionID != sessionID {
			continue
		}
		cat := mailboxCategory(env.Kind)
		text := env.Payload.Text
		if text == "" {
			text = env.Payload.Title
		}
		if env.Kind == MailboxSubagentPlan {
			// 计划条目只报标题行，全文在任务弹窗看。
			text = mailboxPlanQueueTitle(env, text)
		}
		entry := MailboxQueueEntry{
			ID: env.ID, Kind: env.Kind, Category: cat, Text: Clip(text, 96),
			State: env.State, RouteNote: env.RouteNote, DeadReason: env.DeadReason,
			At:             env.CreatedAt,
			TaskSessionID:  firstNonZeroInt(env.Coords.SessionID, env.From.SessionID, sessionID),
			TaskTurnID:     firstNonZeroInt(env.Coords.Turn, env.From.Turn),
			TaskToolID:     firstNonEmptyStr(env.Coords.ToolID, env.From.ToolID),
			ChildSessionID: firstNonEmptyStr(env.Coords.ChildSessionID, env.From.ChildSessionID),
		}
		if rec, ok := recByEnv[env.ID]; ok {
			if entry.Text == "" {
				entry.Text = Clip(rec.Text, 96)
			}
		}
		switch env.State {
		case MailboxPending, MailboxClaimed:
			view.Pending++
			switch cat {
			case "用户":
				view.User++
			case "完成":
				view.Done++
			case "失败":
				view.Failed++
			case "计划":
				view.Plan++
			case "需拍板":
				view.Decision++
			default:
				view.Notice++
			}
			entry.Status = mailboxPendingStatus(env, s)
			entry.CanWithdraw = env.Payload.Proj == "usersent"
			entry.CanInject = env.Payload.Queued && env.State == MailboxPending && s.Running()
			pending = append(pending, entry)
		case MailboxDead:
			// 有意移除（撤回/停止清队列/去向已删）不进队列
			// 条，只有投递失败 dead 可重试/改道。
			if env.Payload.Proj == "usersent" && !env.Retired &&
				!strings.HasPrefix(env.DeadReason, "withdrawn") &&
				!strings.HasPrefix(env.DeadReason, "stopped") &&
				!strings.HasPrefix(env.DeadReason, "session-deleted") &&
				!strings.HasPrefix(env.DeadReason, "bot-deleted") {
				view.Dead++
				entry.Status = "未送达 · 可重试/改道"
				entry.CanRetry = true
				dead = append(dead, entry)
			}
		case MailboxAcked:
			// 最近已送达只在本轮生成中展示（原 steerLog 口径）：
			// 锚当前轮的插话/steer/续聊，轮次结束不再占队列条。
			if env.Payload.Proj == "usersent" && env.Kind != MailboxUserMessage &&
				s.Running() && env.Coords.AnchorTurnID == currentTurnID(s) {
				entry.Status = env.RouteNote
				if entry.Status == "" {
					entry.Status = "已送达"
				}
				acked = append(acked, entry)
			}
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if li, lj := mailboxLane(pending[i].Kind), mailboxLane(pending[j].Kind); li != lj {
			return li < lj
		}
		return pending[i].At.Before(pending[j].At)
	})
	// 信封缺失的已插话（旧数据/夹具直构 PartContext 与发
	// 送记录）合成已送达条目，队列条口径不丢已插话明示。
	if s.Running() {
		seen := map[string]bool{}
		for _, e := range acked {
			seen[e.Text] = true
		}
		for _, rec := range s.UserSent {
			if rec.AnchorTurnID != currentTurnID(s) || seen[Clip(rec.Text, 96)] ||
				!(strings.Contains(rec.Route, "已插话") || strings.Contains(rec.Route, "已送达")) {
				continue
			}
			status := rec.Route
			if status == "已插话当前轮" {
				status = "已注入当前轮 · 下一步读到"
			}
			acked = append(acked, MailboxQueueEntry{
				Kind: MailboxUserMessage, Category: "用户", Text: Clip(rec.Text, 96),
				State: MailboxAcked, Status: status, At: rec.At,
			})
			seen[Clip(rec.Text, 96)] = true
		}
		if last := s.Messages[len(s.Messages)-1]; last != nil {
			for _, part := range last.Parts {
				if part.Kind != PartContext || part.Text != "插话" {
					continue
				}
				text := strings.TrimSpace(part.Detail)
				text = strings.TrimPrefix(text, "【用户插话】")
				if i := strings.Index(text, "\n("); i >= 0 {
					text = text[:i]
				}
				text = Clip(strings.TrimSpace(text), 96)
				if text == "" || seen[text] {
					continue
				}
				acked = append(acked, MailboxQueueEntry{
					Kind: MailboxUserMessage, Category: "用户", Text: text,
					State: MailboxAcked, Status: "已注入当前轮 · 下一步读到",
				})
				seen[text] = true
			}
		}
	}
	if len(acked) > 3 {
		acked = acked[len(acked)-3:]
	}
	view.Delivered = len(acked)
	view.Entries = append(view.Entries, dead...)
	view.Entries = append(view.Entries, pending...)
	view.Entries = append(view.Entries, acked...)
	if len(view.Entries) > 30 {
		view.Entries = view.Entries[:30]
	}
	return view
}

// mailboxPendingStatus 待消费条目状态文案（带文字不靠颜色）。
func mailboxPendingStatus(env MailboxEnvelope, s *Session) string {
	if env.Payload.Queued {
		if env.Payload.TaskKey != "" {
			return "已排入 · 等子任务完成后发送"
		}
		return "排队中 · 本轮结束后发送"
	}
	switch env.Payload.Proj {
	case "usersent":
		if env.RouteNote != "" {
			return env.RouteNote
		}
		return "已排入 · 待送达"
	case "inbox":
		return "待汇报"
	case "pending", "main":
		return "待消费·下一轮核对"
	}
	if env.RouteNote != "" {
		return env.RouteNote
	}
	return "待消费"
}

// MailboxWithdraw 撤回一条未消费用户消息：信封 dead
// （withdrawn，不复活）、气泡一并移除。已消费
// （claimed/acked/dead）不可撤回返回 false。
func (a *App) MailboxWithdraw(sessionID int, envID string) bool {
	_, ok := a.MailboxWithdrawText(sessionID, envID)
	return ok
}

// MailboxWithdrawText 同 MailboxWithdraw,并返回被撤回消息
// 的原文(全文,非队列条截断版),供界面回填草稿,不让用户
// 重打。原文以发送记录为准,缺失时退信封载荷。
func (a *App) MailboxWithdrawText(sessionID int, envID string) (string, bool) {
	s := a.SessionByID(sessionID)
	if s == nil || envID == "" {
		return "", false
	}
	env := a.mailboxEnvelopeByID(s.BotID, envID)
	if env == nil || env.State != MailboxPending || env.Payload.Proj != "usersent" {
		return "", false
	}
	text := env.Payload.Text
	a.mailboxTransition(s.BotID, envID, "dead", "withdrawn:用户撤回未消费消息")
	for _, rec := range s.UserSent {
		if rec.MailboxID == envID {
			if rec.Text != "" {
				text = rec.Text
			}
			s.removeUserSent(rec.ID)
			break
		}
	}
	a.persist()
	return text, true
}

// MailboxRetryDead 重试一条 dead 用户发送：新信封（dead
// 不复活）复用气泡，按原意图重新消费（steer/continue 认
// 原坐标，通用发送按当前状态重判去向）。
func (a *App) MailboxRetryDead(sessionID int, envID string) error {
	return a.mailboxResendDead(sessionID, envID, "")
}

// MailboxRerouteDead 把 dead 用户发送改道：target=main 改
// 走主会话通用发送（消费者重判插话/新一轮/排队），
// target=queue 改排队等本轮结束。
func (a *App) MailboxRerouteDead(sessionID int, envID, target string) error {
	if target != "main" && target != "queue" {
		return fmt.Errorf("改道目标只认 main/queue")
	}
	return a.mailboxResendDead(sessionID, envID, target)
}

func (a *App) mailboxResendDead(sessionID int, envID, target string) error {
	s := a.SessionByID(sessionID)
	if s == nil {
		return errors.New("对话不存在")
	}
	env := a.mailboxEnvelopeByID(s.BotID, envID)
	if env == nil || env.State != MailboxDead || env.Payload.Proj != "usersent" {
		return errors.New("该条目不是未送达的用户消息，不能重试/改道")
	}
	recID := 0
	for _, rec := range s.UserSent {
		if rec.MailboxID == envID {
			recID = rec.ID
			break
		}
	}
	intent := userSendIntent{coords: env.Coords, reuseRecID: recID,
		origin: env.Payload.Origin, title: env.Payload.Title}
	switch target {
	case "main":
		intent.kind = ""
	case "queue":
		intent.kind = "queue"
	default:
		intent.kind = env.Payload.LegacyKind
		if intent.kind == "" {
			switch env.Kind {
			case MailboxSteer:
				intent.kind = "steer"
			case MailboxContinue:
				intent.kind = "continue"
			case MailboxStop:
				intent.kind = "stop"
			}
		}
		if intent.kind == "queue" {
			intent.kind = ""
		}
	}
	sub := a.submitUserSend(s, env.Payload.Text, intent)
	// 旧 dead 已被新尝试取代：retire 不再占队列条（新尝试
	// 失败时新 dead 明示，成功时无 dead 残留）。
	a.mailboxTransition(s.BotID, envID, "retire", "已被重试/改道取代")
	return sub.err
}
