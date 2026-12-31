package app

// 统一信箱批 5（收尾）：待发送队列整删平行数组。
//
// 旧 Session.Queue/QueueTags/QueueTaskIDs/QueueSentIDs 四
// 数组逐项对齐的排队消息，全部改走信箱信封：pending +
// Payload.Queued 的信封就是会话待发送队列（用户排队、
// 系统排队、bus inbox、定时、外部入口同队列 FIFO），
// 依赖绑定在 Payload.TaskKey、等待绑定在
// Payload.WaitEnvID、用户气泡按 MailboxID 对齐。消费走
// claim/ack/dead：drainQueue claim 后开新一轮 ack，撤回
// dead（withdrawn），改道插话 claim 注入成功 ack、失败
// release 回 pending，停止清队列 dead（stopped）。存量
// state 旧队列字段兼容读入迁入信箱（与已有信封按
// sentID/文本多重集去重，新 state 不写旧字段），与批 3
// PendingContext 迁移同口径。
//
// deliverContext/系统排队盘点（批 1 遗留路径，批 5 全入
// 信箱）：机器人完成/任务结果/主动唤醒（deliverContext）、
// bot_send、bus auto/digest/inbox、定时任务、外部入口
// （SendChatMessage）统一组信封入队、消费者 claim 后按
// 消费时状态注入当前轮/排队/开新一轮，ack 收尾；崩溃在
// 入队后/claim 后/ack 前由对账回收重投、真气泡标记 ack
// 不重发。不能入信箱的只剩同步语义本身：InsertContext
// 步边界注入（消费者内部实现，信封在外层 claim/ack）、
// 同步 subagent 派发、审批门禁、declare_short_task——
// 均非队列路径，口径不变。

import (
	"fmt"
	"strings"
)

// isQueuedEnv 判定信封是待发送队列条目（pending/claimed
// + Queued 子态，去向会话明确）。
func isQueuedEnv(env MailboxEnvelope) bool {
	return env.Payload.Queued && env.To.SessionID != 0 &&
		(env.State == MailboxPending || env.State == MailboxClaimed)
}

// queuedEnvelopes 返回某会话待发送队列信封（日志序即
// FIFO 序；claimed 是消费者正在投递的一条，仍算队列
// 内）。批 3 只扫 pending+claimed 索引，不复制历史。
func (a *App) queuedEnvelopes(s *Session) []MailboxEnvelope {
	if a == nil || s == nil {
		return nil
	}
	return a.mailboxActiveScan(s.BotID, func(env *MailboxEnvelope) bool {
		return isQueuedEnv(*env) && env.To.SessionID == s.ID
	})
}

// queuedCount 返回某会话待发送队列条数（批 3 增量计数
// O(1)，队列视图缓存判定/侧栏计数不再先复制信封）。
func (a *App) queuedCount(s *Session) int {
	if a == nil || s == nil {
		return 0
	}
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(s.BotID)
	if box == nil {
		return 0
	}
	return box.queuedBySession[s.ID]
}

// queuedTexts 是待发送队列文本投影（界面/测试读模型）。
func (a *App) queuedTexts(s *Session) []string {
	envs := a.queuedEnvelopes(s)
	out := make([]string, 0, len(envs))
	for _, env := range envs {
		out = append(out, env.Payload.Text)
	}
	return out
}

// hasQueued 报告会话有没有待发送排队消息（批 3 计数
// O(1)，每帧调用不复制信封）。
func (a *App) hasQueued(s *Session) bool {
	return a.queuedCount(s) > 0
}

// HasQueued 是 hasQueued 的界面版（输入框浮层留位判定）。
func (a *App) HasQueued(sessionID int) bool {
	return a.hasQueued(a.SessionByID(sessionID))
}

// mailboxMarkQueued 把信封标成待发送队列子态（queue 事件
// append，依赖绑定一并落信封）。
func (a *App) mailboxMarkQueued(botID int, id, taskKey, note string) bool {
	if botID <= 0 || id == "" {
		return false
	}
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil || box.byID[id] == nil {
		return false
	}
	if err := a.appendMailboxEventLocked(botID, box, mailboxEvent{
		Type: "queue", ID: id, TaskKey: taskKey, Note: note}); err != nil {
		return false
	}
	return true
}

// mailboxQueueRelease 标排队子态并 release 回 pending:
// 同批一次 fsync(批4,原 queue+release 两次)。
func (a *App) mailboxQueueRelease(botID int, id, taskKey, note string) {
	a.mailboxTransitionBatch(botID, []mailboxEvent{
		{Type: "queue", ID: id, TaskKey: taskKey, Note: note},
		{Type: "release", ID: id, Note: note},
	})
}

// sessionMessage 是系统/机器人间消息入信箱的组封参数。
type sessionMessage struct {
	kind      string // 信封种类（bus.inbox/system.notice/user.message）
	legacy    string // 投递类 context|bot|bus|schedule|external|digest
	text      string
	source    string // 注入来源标签
	from      MailboxParty
	waitEnvID string // bot_send await 等待信封 id
	dedupeKey string
	// queueOnly 为 true 时不注入当前轮（定时/外部入口是
	// 新一轮输入）：忙/已有排队则排队，闲则开新一轮。
	queueOnly bool
}

// deliverSessionMessage 是系统消息统一受理+消费：组信封
// 入队（fsync 受理）→ 消费者 claim 后按消费时状态注入/
// 排队/开新一轮 → ack/release。返回是否排队（queued）与
// 信封 id。旧 deliverContext/deliverToBotSession 直投与
// s.enqueue 系统排队整删，全走这里。
func (a *App) deliverSessionMessage(s *Session, msg sessionMessage) (bool, string) {
	queued, id, _ := a.deliverSessionMessageResult(s, msg)
	return queued, id
}

// deliverSessionMessageResult 同 deliverSessionMessage,额外返回开新一轮时的
// 发送错误(排队中的消息尚未发送,sendErr 为 nil);供定时任务如实记 lastStatus。
func (a *App) deliverSessionMessageResult(s *Session, msg sessionMessage) (bool, string, error) {
	if s == nil || strings.TrimSpace(msg.text) == "" {
		return false, "", fmt.Errorf("会话或消息内容为空")
	}
	kind := msg.kind
	if kind == "" {
		kind = MailboxSystemNotice
	}
	from := msg.from
	if from.Kind == "" {
		from = MailboxParty{Kind: "system", BotID: s.BotID, SessionID: s.ID}
	}
	env, _ := a.mailboxEnqueueQuiet(MailboxEnvelope{
		BotID: s.BotID, Kind: kind, Queue: MailboxQueueMain,
		From:      from,
		To:        MailboxParty{Kind: "main", BotID: s.BotID, SessionID: s.ID},
		Coords:    MailboxCoords{SessionID: s.ID},
		DedupeKey: msg.dedupeKey,
		Payload: MailboxPayload{
			Text: msg.text, Source: msg.source, LegacyKind: msg.legacy,
			WaitEnvID: msg.waitEnvID,
		},
		RouteNote: "已排入·待送达",
	})
	if env == nil {
		return false, "", fmt.Errorf("消息入信箱失败")
	}
	queued, sendErr := a.consumeSessionEnvelope(s, *env, msg.queueOnly)
	return queued, env.ID, sendErr
}

// consumeSessionEnvelope 是系统信封消费者：claim 后按消
// 费时状态投递。注入优先（回合还活着模型下一步读到，
// deliverContext 原语义）；注入不可用时忙/已有排队在前/
// shared 互斥（context 类）则标 Queued release 回
// pending 等 drainQueue；闲则开新一轮。送达 ack，排队
// 返回 true。queueOnly 不注入（新一轮输入语义）。
func (a *App) consumeSessionEnvelope(s *Session, env MailboxEnvelope, queueOnly bool) (bool, error) {
	if s == nil {
		return false, fmt.Errorf("会话不存在")
	}
	if !a.mailboxClaimByID(s.BotID, env.ID) {
		// 已被 claim/ack/dead：不重复投递，状态以信封为准。
		if cur := a.mailboxEnvelopeByID(s.BotID, env.ID); cur != nil {
			return isQueuedEnv(*cur), nil
		}
		return false, nil
	}
	if !queueOnly {
		if err := a.InsertContext(s.ID, env.Payload.Text, env.Payload.Source); err == nil {
			a.mailboxTransition(s.BotID, env.ID, "ack", "已送达·已注入当前轮")
			a.bindWaitForEnvelope(env, lastTurnID(s))
			return false, nil
		}
	}
	// 已有排队在前（不含自己）时不插队开新一轮，FIFO。
	ahead := false
	for _, q := range a.queuedEnvelopes(s) {
		if q.ID != env.ID && q.Seq < env.Seq {
			ahead = true
			break
		}
	}
	if s.Running() || ahead {
		a.mailboxQueueRelease(s.BotID, env.ID, "", "排队中·本轮结束后发送")
		s.Updated = a.now()
		a.persist()
		return true, nil
	}
	err := a.sendText(s, env.Payload.Text, nil)
	if err != nil {
		// 开新一轮发送失败:不 release 回 pending(否则下次 drain 会把同一条
		// 失败消息反复重投),标 dead 结束本次投递,lastStatus 已由调用方记 error;
		// 同时照旧 bindWait 让 await 等待方立即收到失败唤醒而不是等 TTL。
		a.mailboxTransition(s.BotID, env.ID, "dead", "发送失败: "+err.Error())
		a.bindWaitForEnvelope(env, lastTurnID(s))
		return false, err
	}
	a.mailboxAckRetire(s.BotID, env.ID, "已送达·已开新一轮", "已开新一轮变真气泡")
	a.bindWaitForEnvelope(env, lastTurnID(s))
	return false, nil
}

// bindWaitForEnvelope 把 bot_send await 等待信封绑定到目
// 标真正开始的那一轮（注入时绑当前轮、开新一轮绑新轮、
// 排队出队时绑出队轮），并补查该轮是否已结束。
func (a *App) bindWaitForEnvelope(env MailboxEnvelope, turn int) {
	if env.Payload.WaitEnvID == "" || turn == 0 {
		return
	}
	a.bindWaitTurn(env.Payload.WaitEnvID, turn)
	if s := a.SessionByID(env.To.SessionID); s != nil {
		a.wakeIfTurnFinished(s.BotID, s, turn)
	}
}

// drainQueue 在当前一轮结束后按 FIFO 发出队列里第一条可
// 发送的（无依赖绑定或绑定子任务已终态，依赖未完成不阻
// 塞其后独立消息）；只在没有在途回答时前进。claim 后开
// 新一轮 ack，排队用户气泡删记录防双份，等待绑定随出
// 队落 bot.wait 信封。崩溃在 claim 后/ack 前：对账回收
// claimed、真气泡标记 ack 不重发。
func (a *App) drainQueue(s *Session, engine BotEngine) {
	if s == nil || engine == nil || s.Running() {
		return
	}
	var pick *MailboxEnvelope
	for _, env := range a.queuedEnvelopes(s) {
		if env.State != MailboxPending {
			continue
		}
		if env.Payload.TaskKey == "" || s.subagentTaskDone(env.Payload.TaskKey) {
			cp := env
			pick = &cp
			break
		}
	}
	if pick == nil {
		return
	}
	if !a.mailboxClaimByID(s.BotID, pick.ID) {
		return
	}
	a.sendText(s, pick.Payload.Text, nil)
	// 用户排队气泡删记录防双份（真 RoleUser 气泡已落）。
	for _, rec := range s.UserSent {
		if rec.MailboxID == pick.ID {
			s.removeUserSent(rec.ID)
			break
		}
	}
	a.mailboxAckRetire(s.BotID, pick.ID, "已送达·已排空发送", "已排空变真气泡")
	a.bindWaitForEnvelope(*pick, lastTurnID(s))
}

// InjectQueued 把一条排队消息（按信封 id）改道插入当前
// 正在生成的回合，而不是等本轮结束。claim 后注入，失败
// release 回 pending 仍可撤回/再改道，成功 ack 已送达、
// 气泡去向更新为已注入当前轮。
func (a *App) InjectQueued(envID string) error {
	s := a.Current()
	if s == nil || envID == "" {
		return fmt.Errorf("排队消息不存在")
	}
	env := a.mailboxEnvelopeByID(s.BotID, envID)
	if env == nil || !isQueuedEnv(*env) || env.To.SessionID != s.ID ||
		env.State != MailboxPending {
		return fmt.Errorf("排队消息不存在")
	}
	if !a.mailboxClaimByID(s.BotID, envID) {
		return fmt.Errorf("排队消息已被消费")
	}
	if err := a.InsertContext(s.ID, env.Payload.Text, "排队消息"); err != nil {
		a.mailboxTransition(s.BotID, envID, "release", "已排入·改道插话失败，仍排队中")
		return err
	}
	for _, rec := range s.UserSent {
		if rec.MailboxID == envID {
			a.updateUserSentRouteAck(s, rec.ID, userSentAnchor(s), "已注入当前轮")
			break
		}
	}
	a.mailboxTransition(s.BotID, envID, "ack", "已送达·已注入当前轮")
	a.bindWaitForEnvelope(*env, lastTurnID(s))
	a.persist()
	return nil
}

// clearQueued 停止生成清队列：全部待发送信封 dead
// （stopped，不复活重发），排队气泡一并删，不留假气泡
// 冒充还会发送。非排队记录（插话/steer/续聊）保留。
func (a *App) clearQueued(s *Session) {
	if s == nil {
		return
	}
	// 整批 dead 一次 fsync(批4:停止清队列不再逐条)。
	queued := a.queuedEnvelopes(s)
	ids := make([]string, 0, len(queued))
	for _, env := range queued {
		ids = append(ids, env.ID)
	}
	a.mailboxTransitionMany(s.BotID, ids, "dead", "stopped:停止生成清队列")
	for _, env := range queued {
		for _, rec := range s.UserSent {
			if rec.MailboxID == env.ID {
				s.removeUserSent(rec.ID)
				break
			}
		}
	}
}

// wakeSessionMailbox 是待发送/系统信封消费者唤醒入口
// （SetEngine/帧上 WakeMailboxConsumers）：重启对账回收
// 的 pending 系统信封（入队后/claim 后崩溃）重新消费，
// 空闲会话排队信封 drain 一条。用户显式排队在同进程内
// 不靠帧上强排空——只在引擎接上（重启恢复）或轮次结束
// drain；帧上只补消费未标 Queued 的系统信封。
func (a *App) wakeSessionMailbox(drainQueued bool) {
	if a == nil || a.Engine == nil {
		return
	}
	// 批 3 脏标记：无待消费系统信封（且不需排空队列）的
	// 机器人零扫描；有则只扫 pending 索引（帧上调用，
	// 避免会话数×信封历史）。
	for _, b := range a.Bots {
		if b == nil {
			continue
		}
		counts := a.mailboxWakeCounts(b.ID)
		if counts.sessionSys == 0 && !(drainQueued && counts.queued > 0) {
			continue
		}
		if counts.sessionSys > 0 {
			for _, env := range a.mailboxPendingScan(b.ID, func(env *MailboxEnvelope) bool {
				return classifyMailboxEnv(env).sessionSys
			}) {
				s := a.SessionByID(env.To.SessionID)
				if s == nil || s.Archived {
					continue
				}
				_, _ = a.consumeSessionEnvelope(s, env, env.Payload.LegacyKind == "schedule" ||
					env.Payload.LegacyKind == "external")
			}
		}
		if drainQueued {
			for _, s := range a.Sessions {
				if s != nil && !s.Archived && s.BotID == b.ID &&
					!s.Running() && a.hasQueued(s) {
					a.drainQueue(s, a.Engine)
				}
			}
		}
	}
}

// migrateLegacyQueue 把存量 state 旧 queue 平行数组迁入
// 信箱（批 5 整删旧字段）：逐条组 Queued 信封（依赖绑定
// 与用户气泡 sentID 对齐保留），与已有信封去重——用户
// 条目认气泡 MailboxID 已指向信封、系统条目认同会话同
// 文本 pending Queued 多重集，不重复入队；新 state 不再
// 写旧字段。信箱未激活（内存信箱）同样迁入，行为一致。
func (a *App) migrateLegacyQueue(s *Session) {
	if s == nil || len(s.legacyQueue) == 0 {
		if s != nil {
			s.legacyQueue, s.legacyQueueTaskIDs, s.legacyQueueSentIDs = nil, nil, nil
		}
		return
	}
	// 已有 Queued 信封文本多重集（去重用）。
	existing := map[string]int{}
	for _, env := range a.queuedEnvelopes(s) {
		existing[env.Payload.Text]++
	}
	for i, text := range s.legacyQueue {
		if strings.TrimSpace(text) == "" {
			continue
		}
		taskKey, sentID := "", 0
		if i < len(s.legacyQueueTaskIDs) {
			taskKey = s.legacyQueueTaskIDs[i]
		}
		if i < len(s.legacyQueueSentIDs) {
			sentID = s.legacyQueueSentIDs[i]
		}
		// 用户条目：气泡已指向信封说明批 2 后已入信箱，
		// 旧数组只是投影残留，不重复入队；气泡在但无信封
		// （旧数据）补信封并回填 MailboxID。
		recIdx := -1
		for j := range s.UserSent {
			if sentID != 0 && s.UserSent[j].ID == sentID {
				recIdx = j
				break
			}
		}
		if recIdx >= 0 && s.UserSent[recIdx].MailboxID != "" {
			continue
		}
		if existing[text] > 0 {
			existing[text]--
			continue
		}
		kind, proj, route := MailboxSystemNotice, "", "排队中·本轮结束后发送"
		from := MailboxParty{Kind: "system", BotID: s.BotID, SessionID: s.ID}
		if recIdx >= 0 {
			kind, proj = MailboxUserMessage, "usersent"
			from = MailboxParty{Kind: "user", BotID: s.BotID, SessionID: s.ID}
			if s.UserSent[recIdx].Route != "" {
				route = s.UserSent[recIdx].Route
			}
		}
		env, _ := a.mailboxEnqueueQuiet(MailboxEnvelope{
			BotID: s.BotID, Kind: kind, Queue: MailboxQueueMain,
			From:   from,
			To:     MailboxParty{Kind: "main", BotID: s.BotID, SessionID: s.ID},
			Coords: MailboxCoords{SessionID: s.ID},
			Payload: MailboxPayload{Text: text, Proj: proj, Route: route,
				Queued: true, TaskKey: taskKey, LegacyKind: "legacy-queue"},
			RouteNote: route,
		})
		if env != nil && recIdx >= 0 {
			s.UserSent[recIdx].MailboxID = env.ID
			s.UserSent[recIdx].BotID = s.BotID
		}
	}
	s.legacyQueue, s.legacyQueueTaskIDs, s.legacyQueueSentIDs = nil, nil, nil
}
