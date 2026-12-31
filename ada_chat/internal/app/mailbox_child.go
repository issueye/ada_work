package app

// 统一信箱批 4：steer/continue/stop 指令入队 + per-child
// 串行消费者 + 消费时寻址。
//
// 发送点（任务弹窗 SteerSubagent/ContinueSubagent/
// StopSubagent、主输入路由转入）只组指令信封入子会话队
// 列 fsync 受理 + 投影气泡（已排入），不再同步 RPC 直连
// 寻址：发送时不需知道 handle 是否存活，句柄撞号/目标刚
// 结束/进程重启不再让发送当场失败（EINVAL 从根上消除，
// 旧同步 steer/continue RPC 直连路径整删，agent 侧注册
// 表投递接口 deliverSteerSubagent/deliverContinueSubagent
// 保留为消费者内部实现）。
//
// per-child 串行消费者：子会话队列按 child（childSessionId
// 优先，无则会话/轮次/卡片坐标）串行 claim 消费，同
// child FIFO、不同 child 并行（per-child 锁，kick 阻塞等
// 串行、wake 非阻塞试锁）。并发续聊靠队列天然串行：前一
// 条续聊已受理启动后，后一条消费时目标运行中转 steer 注
// 入；注入通道明确不可达（续聊运行未登记 steer）时延后
// pending 等本轮结束再消费，不并发直写同一子会话。任务
// 弹窗续聊互斥（ContinuePlanFor 阻塞提示、弹窗 footer
// parent-running、deliverContinue 主轮/同 child 互斥拒绝）
// 整删不留别名。
//
// 消费时寻址处置表（按目标终态解析，不认发送时状态）：
//   - 运行中（LiveSubagent 或父轮生成中同步子代理）：
//     steer/continue → steer 注入下一步读到；stop → 发出
//     停止请求 ack 已请求停止。steer RPC 明确未送达
//     （EINVAL 不在运行中）时按卡片形态再解析：异步派发
//     卡（async 未 final）注册表已无此运行=目标已结束，
//     修复残留卡后自动转 continue 续派；续聊运行卡
//     （final/非异步）注入不可达=本轮真在跑，延后 pending
//     等结束再送（routeNote 明示），不 dead 不丢。
//   - 已结束（done/failed/stopped 或永久 running 残留）：
//     steer/continue → 自动转 continue 续派同一子会话
//     （气泡/routeNote 明示自动转续聊）；stop → ack 目标
//     已结束无需停止（停止意图已达成，不 dead 不重试）。
//   - 目标不存在（会话在、卡片与 child 都找不到）/无
//     childSessionId 不能续聊/引擎不支持：dead + 气泡与
//     队列条明示未送达可重试/改道（显式目标）；通用路由
//     转入（origin=route）明确未送达自动改道主会话排队/
//     新一轮 + 人话提示（批 2 fallback 口径保留）。
//   - 会话已删/机器人已删：dead（对账同口径），无气泡落
//     点，信封 dead 原因明示。
//   - 送达不明（超时/连接类）：dead 未确认送达明示可重
//     试/改道，不自动重发防双份。
//
// stop 顺序语义（选定并测试）：stop 优先于同 child 待消
// 费队列——claim 时跳过 pending steer/continue 先消费
// stop；stop 送达（或目标已结束）后，此前排队的
// steer/continue（seq 更小）标 dead 明示「已被停止指令取
// 代，未送达，可重试/改道」，不偷偷复活已停子代理；
// stop 之后新发的指令按序消费（目标已结束转续聊，是用
// 户显式复活）。已 claim/已送达的指令不受 stop 影响。
//
// routeNote 随消费迁移：已排入（pending，含延后原因）→
// 已送达（ack）→ 已读（续聊回复到达/锚轮收尾，批 2 机
// 制）。重启恢复：pending 指令对账重放气泡后由消费者自
// 动投递（SetEngine/WakeMailboxConsumers/帧上 wake pump，
// 批 2 遗留手动重试接管）；claimed 未 ack 对账回收回
// pending 重投，已投递标记（卡片 transcript 含原文）在
// 时对账 ack 不重投递，幂等不丢不重报。
//
// 守口径：不硬闸不拒绝工具不停轮；同步 subagent 显式选
// 择（async=false 直连等待）不变——那是派发工具语义，不
// 经本队列；审批门禁、declare_short_task 不变。信箱未激
// 活（测试夹具/只读工具）时消费者退化为同寻址逻辑直投
// （无信封），生产入口 restore 后恒激活走队列。

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// isChildCommandKind 判定信封种类是子会话指令。
func isChildCommandKind(kind string) bool {
	return kind == MailboxSteer || kind == MailboxContinue || kind == MailboxStop
}

// isChildCommandEnv 判定信封是待消费子会话指令（子队列
// usersent 投影；主队列 steer/continue note 不是指令）。
func isChildCommandEnv(env MailboxEnvelope) bool {
	return env.Queue == MailboxQueueSubagent && isChildCommandKind(env.Kind) &&
		env.Payload.Proj == "usersent"
}

// childCommandKey 是 per-child 串行键：childSessionId 优先
// （同一子会话跨轮次续派仍串行），无则会话/轮次/卡片坐
// 标（目标不存在的指令也串行 dead，不串扰其它 child）。
func childCommandKey(botID int, coords MailboxCoords) string {
	if coords.ChildSessionID != "" {
		return fmt.Sprintf("%d/child/%s", botID, coords.ChildSessionID)
	}
	return fmt.Sprintf("%d/card/%d/%d/%s", botID, coords.SessionID, coords.Turn, coords.ToolID)
}

func (a *App) childLock(key string) *sync.Mutex {
	a.mailboxChildMu.Lock()
	defer a.mailboxChildMu.Unlock()
	if a.mailboxChildLocks == nil {
		a.mailboxChildLocks = map[string]*sync.Mutex{}
	}
	l := a.mailboxChildLocks[key]
	if l == nil {
		l = &sync.Mutex{}
		a.mailboxChildLocks[key] = l
	}
	return l
}

// pendingChildCommands 返回某机器人待消费子会话指令
// （pending，日志序即 seq 序）。批 3 只扫 pending 索引。
func (a *App) pendingChildCommands(botID int) []MailboxEnvelope {
	return a.mailboxPendingScan(botID, func(env *MailboxEnvelope) bool {
		return isChildCommandEnv(*env)
	})
}

// mailboxChildDeferBackoff 是延后指令的帧 wake 重试退避
// （批 3）：目标运行中延后的指令不再每帧 claim/release
// 各 fsync 一次重试；事件 wake（目标终态/续聊回复/用户
// 再发）走 force 立即重试，退避只挡帧上盲重试。变量供
// 测试缩短。
var mailboxChildDeferBackoff = 2 * time.Second

// childDeferredUntil 读延后退避截止（内存态）。
func (a *App) childDeferredUntil(botID int, id string) time.Time {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	if box := a.ensureMailboxLoadedLocked(botID); box != nil {
		return box.deferredUntil[id]
	}
	return time.Time{}
}

// setChildDeferred 记/清延后退避（until 零值清除）。
func (a *App) setChildDeferred(botID int, id string, until time.Time) {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return
	}
	if until.IsZero() {
		delete(box.deferredUntil, id)
	} else {
		box.deferredUntil[id] = until
	}
}

// kickChildConsumer 是发送点受理后的消费者 kick：阻塞等
// 该 child 串行锁并排空其队列（同 child 前序指令先消费，
// FIFO 不乱序），结局写回 submission（已送达/已排入延
// 后/dead）。信箱未激活时同寻址逻辑直投（夹具退化）。
func (a *App) kickChildConsumer(sub *userSendSubmission, intent userSendIntent) {
	if sub.envID == "" {
		// 无信封（入队失败退化）：合成信封走同一消费时寻址，不另开路径。
		env := MailboxEnvelope{
			BotID: sub.botID(), Queue: MailboxQueueSubagent,
			Kind: map[string]string{
				"steer": MailboxSteer, "continue": MailboxContinue, "stop": MailboxStop,
			}[intent.kind],
			Coords:  intent.coords,
			Payload: MailboxPayload{Text: sub.text, Title: intent.title, Proj: "usersent", LegacyKind: intent.kind, Origin: intent.origin},
		}
		env.Coords.SessionID = sub.s.ID
		a.deliverChildCommand(sub, env)
		return
	}
	coords := intent.coords
	coords.SessionID = sub.s.ID
	key := childCommandKey(sub.botID(), coords)
	if intent.kind == "stop" && a.Engine != nil {
		// stop 是中断不是排队指令:不进 per-child 串行锁等
		// 前序 steer/continue 投递结束(前序 RPC 阻塞时点停
		// 止像无效,工具照跑到超时)。原子 claim 本条信封后
		// 立即直投取消;claim 失败(已被消费者认领)才回退
		// 串行泵。直投成功后此前排队指令按 stop 顺序语义
		// dead 明示被取代,与泵内口径一致。
		if env := a.mailboxEnvelopeByID(sub.botID(), sub.envID); env != nil &&
			a.mailboxClaimByID(sub.botID(), sub.envID) {
			outcome := a.deliverChildCommand(sub, *env)
			if outcome == childCmdAcked {
				for _, prior := range a.pendingChildCommands(sub.botID()) {
					if prior.Seq < env.Seq && prior.Kind != MailboxStop &&
						childCommandKey(sub.botID(), prior.Coords) == key {
						a.deadChildCommand(a.submissionForEnv(prior), prior,
							"已被停止指令取代，未送达，可在队列条重试/改道",
							errors.New("已被停止指令取代，消息未送达"))
					}
				}
			}
		} else {
			a.pumpChildCommands(sub.botID(), key, true, true)
		}
	} else {
		a.pumpChildCommands(sub.botID(), key, true, true)
	}
	// 结局以信封状态为准写回受理方（送达态/排队/dead）。
	env := a.mailboxEnvelopeByID(sub.botID(), sub.envID)
	if env == nil {
		return
	}
	sub.routeNote = env.RouteNote
	switch env.State {
	case MailboxAcked:
		sub.acked = true
		switch {
		case strings.Contains(env.RouteNote, "自动转续聊"):
			sub.delivery = "continued"
		case strings.Contains(env.RouteNote, "已排入"):
			sub.delivery = "queued"
		case strings.Contains(env.RouteNote, "无需停止"):
			sub.delivery = "already-ended"
		default:
			sub.delivery = "delivered"
		}
	case MailboxDead:
		sub.err = fmt.Errorf("%w：%s", ErrUserSendDead, env.DeadReason)
	default: // pending/claimed：已受理排队，消费者后续投递
		sub.queued = true
		sub.delivery = "queued"
	}
}

// wakeSubagentMailbox 是子会话指令消费者唤醒入口：重启
// 对账后（SetEngine）、帧上/事件 WakeMailboxConsumers、
// 子代理终态/续聊回复后都调，pending 指令自动投递不靠
// 手动重试。引擎未接上时不消费（pending 留待 SetEngine
// 后 pump，不因引擎未就绪误 dead）。非阻塞试锁：同
// child 已有消费者在跑时它会排空队列，不重复 claim。
func (a *App) wakeSubagentMailbox() {
	a.wakeSubagentMailboxForce(true)
}

// wakeSubagentMailboxForce 同 wakeSubagentMailbox；
// force=false 是帧 wake（批 3）：无待消费指令计数为零
// 的机器人零扫描，延后退避内的指令不盲重试。
func (a *App) wakeSubagentMailboxForce(force bool) {
	if a == nil || a.Engine == nil {
		return
	}
	for _, b := range a.Bots {
		if b == nil || a.mailboxWakeCounts(b.ID).child == 0 {
			continue
		}
		keys := map[string]bool{}
		for _, env := range a.pendingChildCommands(b.ID) {
			keys[childCommandKey(b.ID, env.Coords)] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			a.pumpChildCommands(b.ID, k, false, force)
		}
	}
}

// pumpChildCommands 排空一个 child 的指令队列：串行锁内
// 逐条 claim 消费（stop 优先跳队，见文件头顺序语义），
// 队首延后（等本轮结束）时停泵等下次 wake，stop 仍可
// 跳过延后队首先消费。blocking=false 时试锁失败直接返
// 回（已有消费者在排空）。force=false（帧 wake）时延后
// 退避内的指令跳过不重试（stop 不受退避挡，见下）。
func (a *App) pumpChildCommands(botID int, key string, blocking, force bool) {
	if a.Engine == nil {
		return // 引擎未接上：pending 留待 SetEngine 后投递
	}
	lock := a.childLock(key)
	if blocking {
		lock.Lock()
	} else if !lock.TryLock() {
		return
	}
	defer lock.Unlock()
	for {
		var queue []MailboxEnvelope
		for _, env := range a.pendingChildCommands(botID) {
			if childCommandKey(botID, env.Coords) == key {
				queue = append(queue, env)
			}
		}
		if len(queue) == 0 {
			return
		}
		// 帧 wake 退避（批 3）：延后指令退避内跳过，stop
		// 是中断不挡——stop 仍可跳过延后队首先消费。
		if !force {
			now := a.now()
			ready := queue[:0]
			for _, env := range queue {
				if env.Kind == MailboxStop ||
					!now.Before(a.childDeferredUntil(botID, env.ID)) {
					ready = append(ready, env)
				}
			}
			queue = ready
			if len(queue) == 0 {
				return
			}
		}
		// stop 优先：跳过 pending steer/continue 先消费。
		pick := queue[0]
		for _, env := range queue {
			if env.Kind == MailboxStop {
				pick = env
				break
			}
		}
		if !a.mailboxClaimByID(botID, pick.ID) {
			continue // 已被撤回/dead，重新选
		}
		sub := a.submissionForEnv(pick)
		outcome := a.deliverChildCommand(sub, pick)
		if pick.Kind == MailboxStop && outcome == childCmdAcked {
			// stop 此前排队的 steer/continue 标 dead 明示被
			// 停止取代，不偷偷复活；stop 之后新发的按序消费。
			for _, env := range queue {
				if env.Seq < pick.Seq && env.Kind != MailboxStop {
					a.deadChildCommand(a.submissionForEnv(env), env,
						"已被停止指令取代，未送达，可在队列条重试/改道",
						errors.New("已被停止指令取代，消息未送达"))
				}
			}
		}
		if outcome == childCmdDeferred {
			// 队首延后等目标本轮结束：停泵（stop 已在上方
			// 优先消费，不会被延后队首挡住）；记帧 wake
			// 退避，事件 wake 仍立即重试（批 3）。
			a.setChildDeferred(botID, pick.ID, a.now().Add(mailboxChildDeferBackoff))
			return
		}
		a.setChildDeferred(botID, pick.ID, time.Time{})
	}
}

// submissionForEnv 按信封重建 submission（消费者收尾气泡/
// routeNote 用）：气泡记录按 MailboxID 找，找不到时
// recID=0 只收尾信封（投影缺失对账重放）。
func (a *App) submissionForEnv(env MailboxEnvelope) *userSendSubmission {
	sub := &userSendSubmission{text: env.Payload.Text, envID: env.ID, routeNote: env.RouteNote}
	if s := a.SessionByID(env.Coords.SessionID); s != nil {
		sub.s = s
		for _, rec := range s.UserSent {
			if rec.MailboxID == env.ID {
				sub.recID = rec.ID
				break
			}
		}
	}
	return sub
}

type childCmdOutcome int

const (
	childCmdAcked childCmdOutcome = iota
	childCmdDead
	childCmdDeferred // 延后 pending 等目标本轮结束，wake 再消费
)

// childTarget 是消费时寻址结果：目标卡片与终态解析。
type childTarget struct {
	sess    *Session
	msg     *Message
	card    *ToolCall
	turn    int // 卡片实际所在轮（child 跨轮续派时与指令坐标可不同）
	child   string
	running bool // 真运行：LiveSubagent 或父轮生成中同步子代理
	stale   bool // 永久 running 残留（重启/同步报错旧账），按已结束解析
}

// resolveChildTarget 消费时寻址：先按指令坐标找卡片，找
// 不到按 childSessionId 在会话内找同子会话最新卡片（续
// 派换轮不丢指令）；都找不到返回 card=nil。
func (a *App) resolveChildTarget(env MailboxEnvelope) childTarget {
	sess := a.SessionByID(env.Coords.SessionID)
	if sess == nil {
		return childTarget{}
	}
	_, msg, card := a.findSubagentCard(sess.ID, env.Coords.Turn, env.Coords.ToolID)
	turn := env.Coords.Turn
	if card == nil && env.Coords.ChildSessionID != "" {
		for _, m := range sess.Messages {
			if m == nil {
				continue
			}
			for _, c := range m.Tools {
				if c != nil && strings.EqualFold(c.Name, "subagent") &&
					subagentChildID(c) == env.Coords.ChildSessionID {
					msg, card, turn = m, c, m.ID
				}
			}
		}
	}
	t := childTarget{sess: sess, msg: msg, card: card, turn: turn, child: env.Coords.ChildSessionID}
	if card != nil {
		if id := subagentChildID(card); id != "" {
			t.child = id
		}
		t.running = card.State == ToolRunning &&
			(card.LiveSubagent || (msg != nil && msg.Streaming))
		t.stale = card.State == ToolRunning && !t.running
	}
	return t
}

// deferChildCommand 延后一条指令：release 回 pending +
// routeNote/气泡明示已排入等本轮结束，目标终态 wake 后
// 消费者再投递。不 dead 不丢不并发直写。
func (a *App) deferChildCommand(sub *userSendSubmission, env MailboxEnvelope, note string) childCmdOutcome {
	if sub.envID != "" {
		a.mailboxTransition(sub.botID(), sub.envID, "release", note)
	}
	a.setUserSendRoute(sub, note, note, env.Coords.Turn)
	sub.queued = true
	sub.delivery = "queued"
	a.persist()
	return childCmdDeferred
}

// deadChildCommand 指令未送达收尾：显式目标 dead+气泡/
// 队列条明示可重试改道+通知人话提示；通用路由转入明确
// 未送达自动改道主会话（fallbackUndelivered），送达不
// 明同样 dead 明示。返回结局供 pump 决定停/续。
func (a *App) deadChildCommand(sub *userSendSubmission, env MailboxEnvelope, reason string, err error) childCmdOutcome {
	if env.Payload.Origin == "route" && sub.s != nil {
		what := "子代理发送"
		if env.Kind == MailboxContinue {
			what = "续聊发送"
		}
		a.fallbackUndelivered(sub, RouteDecision{
			Turn: env.Coords.Turn, ToolID: env.Coords.ToolID,
			ChildSessionID: env.Coords.ChildSessionID, Title: env.Payload.Title,
		}, err, what)
		if sub.err != nil {
			return childCmdDead
		}
		return childCmdAcked // 已改道排队/新一轮，指令信封已收尾
	}
	a.deadUserSend(sub, reason, err)
	if sub.s != nil {
		a.BotNotice(sub.s.BotID, "子代理消息未送达",
			reason+"。消息已入信箱并在对话区明示，可在输入框上方队列条重试或改道。", "warning")
	}
	return childCmdDead
}

// deliverChildCommand 是消费者投递本体（claim 后调用，
// 信箱未激活退化直投同走这里）：按消费时目标终态解析
// 投递，ack/dead/defer 收尾信封与气泡。见文件头处置表。
func (a *App) deliverChildCommand(sub *userSendSubmission, env MailboxEnvelope) childCmdOutcome {
	t := a.resolveChildTarget(env)
	if t.sess == nil {
		// 会话已删：dead 明示，无气泡落点。
		if sub.envID != "" {
			a.mailboxTransition(env.BotID, sub.envID, "dead", "session-deleted:去向会话已删，指令未送达")
		}
		sub.err = fmt.Errorf("%w：去向会话已删，指令未送达", ErrUserSendDead)
		return childCmdDead
	}
	sub.s = t.sess
	if t.card == nil {
		return a.deadChildCommand(sub, env,
			"目标子代理不存在（卡片已删或坐标失效），消息未送达",
			errors.New("找不到该子代理卡片，消息未送达"))
	}
	label := subagentLabel(t.card)
	switch env.Kind {
	case MailboxStop:
		return a.deliverChildStop(sub, env, t, label)
	default: // steer / continue 同一寻址：运行中注入，已结束续派
		if t.running {
			return a.deliverChildSteer(sub, env, t, label)
		}
		return a.deliverChildContinue(sub, env, t, label, env.Kind == MailboxSteer)
	}
}

// deliverChildSteer 运行中注入；RPC 明确未送达时再解析：
// 异步派发卡注册表已无运行=已结束转续聊，续聊运行卡注
// 入不可达=真在跑延后等结束。送达不明 dead 明示。
func (a *App) deliverChildSteer(sub *userSendSubmission, env MailboxEnvelope, t childTarget, label string) childCmdOutcome {
	delivery, route, err := a.deliverSteerSubagent(t.sess.ID, t.turn, t.card.ID, sub.text)
	if err == nil {
		sub.delivery = delivery
		a.ackUserSend(sub, "已送达·"+route, route, env.Coords.Turn)
		a.persist()
		return childCmdAcked
	}
	if !steerDefinitivelyUndelivered(err) {
		return a.deadChildCommand(sub, env, steerFailureReason(err), err)
	}
	// 明确未送达：消费时再解析目标终态，不把 EINVAL 抛回发送点。
	if d, ok := subagentDetailsOf(t.card); ok && d.Subagent.Async && !d.Subagent.Final {
		// 异步派发卡但注册表无此运行：目标已结束（完成回送
		// 未落卡或进程重启），修复残留卡后自动转续聊。
		t.card.LiveSubagent = false
		if t.card.State == ToolRunning {
			t.card.State = ToolFailed
			if t.card.Result == "" {
				t.card.Result = "子代理已结束（steer 寻址确认不在运行中），已按中断处理"
			}
		}
		t.running, t.stale = false, true
		return a.deliverChildContinue(sub, env, t, label, true)
	}
	// 续聊运行/同步运行注入通道不可达：本轮真在跑，延后
	// pending 等结束再消费（串行队列天然串行，不并发直写）。
	a.setSteerNote(t.sess.ID, t.card.ID, "已排入,等子代理本轮结束后再送达")
	return a.deferChildCommand(sub, env, "已排入·等子代理本轮结束后再送达")
}

// deliverChildContinue 已结束续派（steer 意图自动转续聊
// 明示）；无 childSessionId/引擎不支持明确未送达 dead 或
// 改道，送达不明 dead 明示。续聊回复到达标已读并 wake
// 同 child 下一条。
func (a *App) deliverChildContinue(sub *userSendSubmission, env MailboxEnvelope, t childTarget, label string, autoTurned bool) childCmdOutcome {
	if t.child == "" {
		return a.deadChildCommand(sub, env,
			"目标子代理没有子会话 id，不能续聊，消息未送达",
			errors.New("该工具卡片没有子会话 id,不能续聊，消息未送达"))
	}
	err := a.deliverContinueSubagent(t.sess.ID, t.turn, t.card.ID, sub.text, func() {
		a.markSubmissionRead(sub)
		a.wakeSubagentMailbox()
	})
	if err != nil {
		if steerDefinitivelyUndelivered(err) &&
			strings.Contains(err.Error(), "正在运行") {
			// 寻址与投递之间目标被续派拉起：延后等本轮结束，
			// 不并发直写同一子会话。
			return a.deferChildCommand(sub, env, "已排入·等子代理本轮结束后再送达")
		}
		a.setSteerNote(t.sess.ID, t.card.ID, "续聊发送失败:"+steerFailureReason(err))
		return a.deadChildCommand(sub, env, steerFailureReason(err), err)
	}
	route := "续聊子代理「" + label + "」·已发送"
	if autoTurned {
		route = "续聊子代理「" + label + "」·已发送（目标已结束，自动转续聊）"
		sub.delivery = "continued"
	} else {
		sub.delivery = "delivered"
	}
	a.ackUserSend(sub, "已送达·"+route, route, env.Coords.Turn)
	a.persist()
	return childCmdAcked
}

// deliverChildStop 停止投递：运行中发出停止请求 ack，已
// 结束 ack 无需停止（意图达成），明确未送达再解析终态，
// 送达不明 dead 明示可重试。
// subagentStopWatchdog 是停止请求发出后等终态回送的上限:
// 超时仍运行中说明取消没落到工具/回送丢失,卡片按中断
// 终态明示,不永久停在运行中让人以为停止无效。变量供测试缩短。
var subagentStopWatchdog = 45 * time.Second

func (a *App) deliverChildStop(sub *userSendSubmission, env MailboxEnvelope, t childTarget, label string) childCmdOutcome {
	// 只认卡片终态免发 RPC:LiveSubagent/父轮 Streaming 是
	// 桌面侧投影,丢标记时 t.running 为假但 agent 侧可能真
	// 在跑——以投影门控 stop 会误判已结束、根本不发取消,
	// 工具照跑到超时(点停止无效)。卡片仍 running 就发
	// RPC,以 agent 侧注册表/子会话轮次为真相。
	if t.card.State != ToolRunning {
		note := "已送达·子代理「" + label + "」已结束，无需停止"
		a.setSteerNote(t.sess.ID, t.card.ID, "该子代理已结束,无需停止")
		a.ackUserSend(sub, note, note, env.Coords.Turn)
		sub.delivery = "already-ended"
		a.persist()
		return childCmdAcked
	}
	eng, ok := a.Engine.(BotSteerEngine)
	if !ok || eng == nil {
		return a.deadChildCommand(sub, env, "当前引擎不支持单独停止子代理，停止未送达",
			errors.New("当前引擎不支持单独停止子代理，消息未送达"))
	}
	bot := a.BotByID(t.sess.BotID)
	if bot == nil {
		return a.deadChildCommand(sub, env, "找不到该子代理所属机器人，停止未送达",
			errors.New("找不到该子代理所属机器人，消息未送达"))
	}
	stopped, err := eng.StopSubagent(bot, subagentHandleOf(t.card), t.child)
	if err != nil {
		if steerDefinitivelyUndelivered(err) {
			// 注册表无此运行：目标已结束，停止意图达成；
			// 卡片若仍 running 是残留投影,终态明示不留假运行。
			t.card.LiveSubagent = false
			if t.card.State == ToolRunning {
				t.card.State = ToolFailed
				if t.card.Result == "" {
					t.card.Result = "子代理已结束（停止时确认不在运行中），已按中断处理"
				}
			}
			note := "已送达·子代理「" + label + "」已结束，无需停止"
			a.setSteerNote(t.sess.ID, t.card.ID, "未找到运行中的该子代理(可能刚结束),无需停止")
			a.ackUserSend(sub, note, note, env.Coords.Turn)
			sub.delivery = "already-ended"
			a.persist()
			return childCmdAcked
		}
		a.setSteerNote(t.sess.ID, t.card.ID, "停止失败:"+steerFailureReason(err))
		return a.deadChildCommand(sub, env, steerFailureReason(err), err)
	}
	if !stopped {
		// agent 侧确认无此运行:卡片残留 running 终态明示,
		// 不再只回一句无需停止却让界面继续显示运行中。
		if t.card.State == ToolRunning {
			t.card.State = ToolFailed
			t.card.LiveSubagent = false
			if t.card.Result == "" {
				t.card.Result = "子代理已结束（停止时确认不在运行中），已按中断处理"
			}
		}
		note := "已送达·子代理「" + label + "」已结束，无需停止"
		a.markSteerUnreachable(t.sess.ID, t.turn, t.card.ID)
		a.setSteerNote(t.sess.ID, t.card.ID, "未找到运行中的该子代理(可能刚结束),无需停止")
		a.ackUserSend(sub, note, note, env.Coords.Turn)
		sub.delivery = "already-ended"
		a.persist()
		return childCmdAcked
	}
	note := "已送达·已请求停止子代理「" + label + "」，等待收尾"
	a.setSteerNote(t.sess.ID, t.card.ID, "已请求停止,等待收尾")
	a.ackUserSend(sub, note, note, env.Coords.Turn)
	sub.delivery = "delivered"
	a.persist()
	// 看门狗:终态回送没在上限内落卡,按中断终态明示,
	// 不永久运行中。回送先到时卡片已终态,看门狗空操作。
	card, sessID := t.card, t.sess.ID
	time.AfterFunc(subagentStopWatchdog, func() {
		a.apply(func() {
			if card.State != ToolRunning {
				return
			}
			card.State = ToolFailed
			card.LiveSubagent = false
			if card.Result == "" {
				card.Result = "已请求停止但未收到收尾回送，已按中断处理，可继续发消息续聊"
			}
			a.setSteerNote(sessID, card.ID, "已停止(未收到收尾回送,已按中断处理)")
			a.persist()
			a.WakeMailboxConsumers()
		})
	})
	return childCmdAcked
}
