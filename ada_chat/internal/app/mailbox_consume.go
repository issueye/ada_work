package app

// 统一信箱批 3：子代理事件入队 + 主代理三档获取 + idle
// 唤醒消费轮。PendingContext 与 FlushInbox 假汇报整删：
// 待注入上下文不再有平行投影字段，主会话队列信封本身就是
// 待消费批；收件箱合并汇报不再由宿主拼假 assistant 消息，
// 改为消费轮真读真核对真汇报（或轮次边界 preamble 消费）。
//
// 三档获取：
//   - ①轮次边界：beginTurn 拼 preamble 时 claim 主队列待
//     消费批（claimMainBatchText），发送成功且 preamble 被
//     取走才 ack（confirmInjection），失败/未取走 release
//     回 pending 下一轮重注入（rollbackInjection）；
//   - ②步边界注入：运行中到达的用户插话（批 2 消费者）与
//     子代理计划（injectPlanNoteStep）经 InsertContext 注
//     入下一步，注入成功 ack 随注入确认，失败 release 留
//     待轮次边界消费；
//   - ③idle 唤醒：主会话空闲且队列有完成/失败/需拍板类
//     消息时，宿主开一轮消费轮（WakeMailboxConsumers →
//     startConsumeTurn），主代理真读 preamble 待消费批与
//     待汇报条目、逐项核对后汇报。旧口径「完成不自动开
//     新轮」被 idle 消费轮取代，这是本批设计意图；无新
//     结果不唤醒，计划/产出/插件等非唤醒类只搭车消费轮
//     或轮次边界，不单独开轮。
//
// 防自激：合并窗口与静默时段沿用收件箱 Prefs 口径
// （InboxMergeMinutes 两次消费轮最小间隔、InboxQuiet
// 静默不唤醒、InboxNotifyOff 关闭不自动汇报只记录）；
// 频率上限沿用总线 auto 开轮限额（bus.DefaultLimits 的
// AutoPerBotPerMin/AutoPerHostPerMin），超限只攒不丢、
// 窗口过后帧上再试。消费轮职责纪律随 prompt 注入：核对/
// 汇报/下一步，不重做、不重复派发、需拍板不代替用户决定。
// 弱模型消费轮不重复派发靠纪律+合并窗口，不硬闸不停轮。
//
// 崩溃语义：事件入队 fsync 受理；claim 后/ack 前崩溃由
// 对账回收 claimed 回 pending 重投（dedupeKey 幂等不重
// 报）；消费轮 ack 时机是 preamble 拼入且发送成功并被取
// 走、轮次正常收尾，失败 release。存量 state 的旧
// pendingContext/pendingContextTaken 兼容读入后迁入信箱
// （migrateLegacyPendingContext，与已有信封按文本多重集
// 去重），新 state 不再写旧字段。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"ada_chat/internal/bus"
)

// enqueueMainNote 是主会话队列的统一写入（原
// appendPendingContext，批 3 整删旧投影后只入信箱）：
// text 是待消费 note 本体，结论首句/核对摘要/reportRef
// 在 env.Payload 里指回全文正本，不截断丢信息。dedupeKey
// 语义明确时传（完成/计划等同一事件只消费一次）；无语义
// 键时内部生成唯一键不去重。返回信封副本与是否去重命中；
// 信箱未激活/写失败返回 nil（不硬闸，调用方按未受理处理，
// 生产入口 restore 后恒激活）。
func (a *App) enqueueMainNote(s *Session, env MailboxEnvelope, text string) (*MailboxEnvelope, bool) {
	if s == nil || strings.TrimSpace(text) == "" {
		return nil, false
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
	env.Payload.Proj = "main"
	if env.RouteNote == "" {
		env.RouteNote = "待消费·下一轮核对"
	}
	if env.DedupeKey == "" {
		env.DedupeKey = fmt.Sprintf("main-note:%d:%d", s.ID, a.id())
	}
	return a.mailboxEnqueueQuiet(env)
}

// isMainNoteEnv 判定信封是主会话待消费 note（批 3 Proj=main，
// 批 1/2 存量 Proj=pending 同口径消费，不留平行逻辑）。
func isMainNoteEnv(env MailboxEnvelope) bool {
	return env.Queue == MailboxQueueMain &&
		(env.Payload.Proj == "main" || env.Payload.Proj == "pending")
}

// pendingMainNotes 返回去向某会话的 pending 主队列 note，
// 按优先级道+道内 FIFO（MailboxPending 排序）。
func (a *App) pendingMainNotes(s *Session) []MailboxEnvelope {
	if s == nil {
		return nil
	}
	var out []MailboxEnvelope
	for _, env := range a.MailboxPending(s.BotID, MailboxQueueMain) {
		if isMainNoteEnv(env) && env.To.SessionID == s.ID {
			out = append(out, env)
		}
	}
	return out
}

// claimMainBatchText 是①轮次边界获取：claim 主队列待消费
// 批拼 preamble 段。claim 成功才拼入（并发已被 claim 的
// 不重复拼）；id 记 mailboxTaken 等发送结局 ack/release。
// 无待消费返回空串不占上下文。
func (a *App) claimMainBatchText(s *Session) string {
	if s == nil || !a.mailboxLive {
		return ""
	}
	var texts []string
	var ids []string
	for _, env := range a.pendingMainNotes(s) {
		if !a.mailboxClaimByID(s.BotID, env.ID) {
			continue
		}
		texts = append(texts, env.Payload.Text)
		ids = append(ids, env.ID)
	}
	if len(ids) == 0 {
		return ""
	}
	if a.mailboxTaken == nil {
		a.mailboxTaken = map[int][]string{}
	}
	a.mailboxTaken[s.ID] = append(a.mailboxTaken[s.ID], ids...)
	return strings.Join(texts, "\n\n")
}

// inboxKeyForMainNoteDedupe 把主队列 note 的 dedupeKey 折
// 回关联收件箱条目 Key（ack 时同步标记已汇报）；无关联
// 返回空。映射：main-note:<key>[:<hash>]、
// subagent-note:<s>:<t>:<tool> → subagent:<s>:<t>:<tool>、
// subagent-plan-note:<s>:<t>:<tool>[:<hash>] →
// subagent-plan:<s>:<t>:<tool>。
func inboxKeyForMainNoteDedupe(dedupe string) string {
	switch {
	case strings.HasPrefix(dedupe, "main-note:"):
		rest := strings.TrimPrefix(dedupe, "main-note:")
		// 计划更新 note 带 :<hash> 后缀，条目 Key 不带。
		if strings.HasPrefix(rest, "subagent-plan:") {
			parts := strings.Split(rest, ":")
			if len(parts) > 4 {
				rest = strings.Join(parts[:4], ":")
			}
		}
		return rest
	case strings.HasPrefix(dedupe, "subagent-note:"):
		return "subagent:" + strings.TrimPrefix(dedupe, "subagent-note:")
	case strings.HasPrefix(dedupe, "subagent-plan-note:"):
		rest := strings.TrimPrefix(dedupe, "subagent-plan-note:")
		parts := strings.Split(rest, ":")
		if len(parts) > 3 {
			rest = strings.Join(parts[:3], ":")
		}
		return "subagent-plan:" + rest
	}
	return ""
}

// markInboxReported 把条目标记已汇报并 ack 其用户队列信封
// （已读仍是投影展示态，徽标留到用户真看到）。已汇报
// 幂等。返回是否改了投影。
func (a *App) markInboxReported(e *InboxEntry, note string) bool {
	if e == nil || e.Reported {
		return false
	}
	e.Reported = true
	e.ReportedAt = a.now()
	a.mailboxAckInbox(e, note)
	return true
}

// settleMailboxTaken 落定本轮 claim 的信封：ack=true 时
// 批量 ack 并把关联收件箱条目/消费轮条目标记已汇报；
// ack=false 时 release 回 pending 重投、条目保持待汇报。
// 调用方是 confirmInjection（preamble 已取走且轮次正常
// 收尾）与 rollbackInjection（发送失败/未取走）。
func (a *App) settleMailboxTaken(s *Session, ack bool, note string) {
	if s == nil {
		return
	}
	// 先摘登记再判信箱激活:未激活时 claim 本就没发生,
	// 登记不能留着串到下一轮。
	ids := a.mailboxTaken[s.ID]
	delete(a.mailboxTaken, s.ID)
	keys := a.mailboxConsumeKeys[s.ID]
	delete(a.mailboxConsumeKeys, s.ID)
	if !a.mailboxLive {
		return
	}
	if len(ids) == 0 && len(keys) == 0 {
		return
	}
	if !ack {
		a.mailboxTransitionMany(s.BotID, ids, "release", note)
		return
	}
	// ack 前先取 dedupe 映射，ack 后信封仍可查但顺序更稳。
	var linkedKeys []string
	for _, id := range ids {
		if env := a.mailboxEnvelopeByID(s.BotID, id); env != nil {
			if key := inboxKeyForMainNoteDedupe(env.DedupeKey); key != "" {
				linkedKeys = append(linkedKeys, key)
			}
		}
	}
	a.mailboxTransitionMany(s.BotID, ids, "ack", note)
	changed := false
	want := map[string]bool{}
	for _, key := range append(linkedKeys, keys...) {
		want[key] = true
	}
	for _, e := range a.Inbox {
		if e != nil && want[e.Key] && a.markInboxReported(e, note) {
			changed = true
		}
	}
	if changed {
		a.persist()
	}
}

// enqueueMainNoteForInbox 为收件箱条目同步入队主队列 note
// （批 3：里程碑不只进用户队列投影，主代理也要真读到）：
// 去向归属机器人主会话，ack 时关联条目标记已汇报。
// 调用方已单独入队关联 note 的条目（子代理完成/计划/
// 续聊结论，note 带结构化核对材料）以 NoMainNote 跳过，
// 不双份。主会话不存在时只留条目（孤儿明示，不编造会话）。
func (a *App) enqueueMainNoteForInbox(e *InboxEntry) {
	if e == nil || e.NoMainNote {
		return
	}
	main := a.MainSession(e.BotID)
	if main == nil {
		return
	}
	text := "【收件箱·" + InboxKindLabel(e.Kind) + "】" + e.Title
	if detail := strings.TrimSpace(e.Detail); detail != "" {
		text += "\n" + detail
	}
	switch e.Kind {
	case InboxDone, InboxFailed:
		text += "\n(向用户汇报前对照契约条目与预期产出逐项核对结论,不要只报已完成;失败明示原因与未完成项。)"
	case InboxDecision:
		text += "\n(需用户拍板:向用户明示等待拍板,不要代替用户决定。)"
	case InboxBlocked:
		text += "\n(阻塞:核对现状后向用户明示阻塞与下一步,不要假装已推进。)"
	}
	if e.ChildSessionID != "" {
		text += "\n子会话: " + e.ChildSessionID
	}
	a.enqueueMainNote(main, MailboxEnvelope{
		Kind: inboxMailboxKind(e.Kind),
		From: MailboxParty{Kind: "system", BotID: e.BotID,
			SessionID: e.SessionID, Turn: e.Turn, ToolID: e.ToolID,
			ChildSessionID: e.ChildSessionID},
		Coords:    MailboxCoords{SessionID: e.SessionID, Turn: e.Turn, ToolID: e.ToolID, ChildSessionID: e.ChildSessionID},
		DedupeKey: "main-note:" + e.Key,
		Payload: MailboxPayload{Title: e.Title, Conclusion: e.Detail,
			ReportRef: e.ChildSessionID, LegacyKind: e.Kind},
	}, text)
}

// dropMainNoteForInbox 在条目被有意移除（已解决/过期/trim）
// 时同步收尾关联主队列 note，不让过期 note 下一轮误注入。
// typ: dead（过期/背压）/ retire（已汇报 trim）/ ack
// （本轮汇报已覆盖）。
func (a *App) dropMainNoteForInbox(e *InboxEntry, typ, note string) {
	if e == nil || !a.mailboxLive {
		return
	}
	for _, env := range a.mailboxScanCopies(e.BotID, func(env *MailboxEnvelope) bool {
		return isMainNoteEnv(*env) && inboxKeyForMainNoteDedupe(env.DedupeKey) == e.Key
	}) {
		if typ == "retire" || env.State == MailboxPending || env.State == MailboxClaimed {
			a.mailboxTransition(e.BotID, env.ID, typ, note)
		}
	}
}

// injectPlanNoteStep 是②步边界注入（子代理计划）：主会话
// 运行中到达的计划 claim 后经 InsertContext 注入下一步，
// 注入成功 ack 随注入确认并标记关联条目已汇报；注入失败
// release 回 pending，留轮次边界/idle 消费，不静默丢。
// 返回是否已注入消费。用户插话同口径在批 2 消费者。
func (a *App) injectPlanNoteStep(s *Session, env *MailboxEnvelope, text string) bool {
	if s == nil || env == nil || !s.Running() {
		return false
	}
	if env.State != MailboxPending {
		return false // 已 ack/dead/claimed 不重复注入
	}
	if !a.mailboxClaimByID(s.BotID, env.ID) {
		return false
	}
	if err := a.InsertContext(s.ID, text, "子代理计划"); err != nil {
		a.MailboxRelease(s.BotID, env.ID, "步边界注入失败,留待轮次边界消费")
		return false
	}
	a.MailboxAck(s.BotID, env.ID, "已注入当前轮下一步")
	if key := inboxKeyForMainNoteDedupe(env.DedupeKey); key != "" {
		for _, e := range a.Inbox {
			if e != nil && e.Key == key && a.markInboxReported(e, "计划已注入当前轮") {
				a.persist()
			}
		}
	}
	return true
}

// wakeWorthyInboxKind 判定条目种类是否触发 idle 唤醒：
// 完成/失败/需拍板/阻塞。计划确认/关键产出/成本/插件
// 里程碑不单独开轮，只搭车消费轮或轮次边界消费。
func wakeWorthyInboxKind(kind string) bool {
	switch kind {
	case InboxDone, InboxFailed, InboxDecision, InboxBlocked:
		return true
	}
	return false
}

// wakeWorthyMainNoteKind 判定主队列 note 是否触发 idle
// 唤醒（条目投影缺失/存量 note 的兜底判定）。
func wakeWorthyMainNoteKind(kind string) bool {
	switch kind {
	case MailboxSubagentDone, MailboxSubagentFailed, MailboxDecisionRequest:
		return true
	}
	return false
}

// lastInboxReportedAt 返回某机器人上一次已汇报时刻（合并
// 窗口锚点，原 lastInboxDigestAt）。
func (a *App) lastInboxReportedAt(botID int) time.Time {
	var last time.Time
	for _, e := range a.Inbox {
		if e != nil && e.BotID == botID && e.ReportedAt.After(last) {
			last = e.ReportedAt
		}
	}
	return last
}

// consumeAttemptAllowed 按总线 auto 开轮限额判定并记录一次
// 消费轮尝试（每机器人/宿主每分钟上限，沿用
// bus.DefaultLimits 口径）。超限返回 false 只攒不丢。
func (a *App) consumeAttemptAllowed(botID int, now time.Time) bool {
	limits := bus.DefaultLimits()
	prune := func(in []time.Time) []time.Time {
		cut := now.Add(-time.Minute)
		kept := in[:0]
		for _, at := range in {
			if at.After(cut) {
				kept = append(kept, at)
			}
		}
		return kept
	}
	if a.mailboxConsumeAttempts == nil {
		a.mailboxConsumeAttempts = map[int][]time.Time{}
	}
	botTimes := prune(a.mailboxConsumeAttempts[botID])
	a.mailboxConsumeAttempts[botID] = botTimes
	a.mailboxConsumeHost = prune(a.mailboxConsumeHost)
	if len(botTimes) >= limits.AutoPerBotPerMin ||
		len(a.mailboxConsumeHost) >= limits.AutoPerHostPerMin {
		return false
	}
	a.mailboxConsumeAttempts[botID] = append(botTimes, now)
	a.mailboxConsumeHost = append(a.mailboxConsumeHost, now)
	if a.mailboxConsumeLast == nil {
		a.mailboxConsumeLast = map[int]time.Time{}
	}
	a.mailboxConsumeLast[botID] = now
	return true
}

// WakeMailboxConsumers 是③idle 唤醒入口（原 FlushInbox
// 调用点全切这里，事件入口调）：主会话空闲、不在静默时
// 段、通知未关闭、合并窗口已过且未超频率上限时，每个有
// 完成/需拍板类待消费的机器人开一轮消费轮。忙碌/静默/
// 关闭/窗口内/超限只攒不弹；无新结果不唤醒。返回本次开
// 出的消费轮数。引擎未接上时不唤醒（条目与 note 留待轮
// 次边界消费，不拼假汇报）。
func (a *App) WakeMailboxConsumers() int {
	return a.wakeMailboxConsumers(true)
}

// WakeMailboxConsumersFrame 是帧上 wake（批 3 事件驱动/
// 脏标记）：语义同 WakeMailboxConsumers，但无待消费时
// 只看增量计数零扫描返回，延后子会话指令退避内不盲重
// 试（事件 wake 立即重试）。界面每帧只调这个。
func (a *App) WakeMailboxConsumersFrame() int {
	return a.wakeMailboxConsumers(false)
}

func (a *App) wakeMailboxConsumers(force bool) int {
	// 子会话指令消费者先行（批 4）：pending steer/continue/
	// stop 是用户显式指令，不受收件箱通知关闭/静默/合并窗
	// 口影响，帧上与事件 wake 都 pump 自动投递（重启恢复
	// 与延后指令靠这里接管，不靠手动重试）。
	a.wakeSubagentMailboxForce(force)
	a.wakeSessionMailbox(false)
	// 信箱未激活(restore 前)不开消费轮:claim/ack 无从
	// 落定,开了只会每帧重复开轮且条目永不标记已汇报。
	if a == nil || !a.mailboxLive || a.Prefs.InboxNotifyOff || a.Engine == nil || a.mailboxWaking {
		return 0
	}
	now := a.now()
	if inboxQuietAt(a.Prefs.InboxQuiet, now) {
		return 0
	}
	// 候选机器人：有唤醒类待汇报条目，或主队列有唤醒类
	// pending note（条目投影缺失兜底）。
	botSet := map[int]bool{}
	for _, e := range a.Inbox {
		if e != nil && !e.Reported && wakeWorthyInboxKind(e.Kind) {
			botSet[e.BotID] = true
		}
	}
	for _, b := range a.Bots {
		// 批 3 脏标记：无唤醒类 pending note 的机器人零
		// 扫描（原每帧 pendingMainNotes 全量复制排序）。
		if b == nil || botSet[b.ID] || a.mailboxWakeCounts(b.ID).wakeNote == 0 {
			continue
		}
		main := a.MainSession(b.ID)
		if main == nil {
			continue
		}
		for _, env := range a.pendingMainNotes(main) {
			if wakeWorthyMainNoteKind(env.Kind) {
				botSet[b.ID] = true
				break
			}
		}
	}
	if len(botSet) == 0 {
		return 0
	}
	bots := make([]int, 0, len(botSet))
	for botID := range botSet {
		bots = append(bots, botID)
	}
	sort.Ints(bots)
	started := 0
	for _, botID := range bots {
		main := a.MainSession(botID)
		if main == nil || main.Archived || main.Running() ||
			a.hasQueued(main) || compactRunning(main) {
			continue // 忙碌合并：攒着，空闲后消费轮或轮次边界消费
		}
		if window := a.Prefs.InboxMergeMinutes; window > 0 {
			last := a.lastInboxReportedAt(botID)
			if at := a.mailboxConsumeLast[botID]; at.After(last) {
				last = at
			}
			if !last.IsZero() && now.Sub(last) < time.Duration(window)*time.Minute {
				continue // 合并窗口内：攒到窗口结束再开消费轮
			}
		}
		// 待汇报条目全量搭车（计划/产出/插件一并真汇报），
		// 按到达序。
		var entries []*InboxEntry
		for _, e := range a.Inbox {
			if e != nil && e.BotID == botID && !e.Reported {
				entries = append(entries, e)
			}
		}
		sort.Slice(entries, func(i, j int) bool {
			if !entries[i].At.Equal(entries[j].At) {
				return entries[i].At.Before(entries[j].At)
			}
			return entries[i].ID < entries[j].ID
		})
		if !a.consumeAttemptAllowed(botID, now) {
			continue // 超频率上限：只攒不丢，窗口过后帧上再试
		}
		if a.startConsumeTurn(main, entries) {
			started++
		}
	}
	return started
}

// consumeTurnPrompt 拼消费轮 prompt：职责纪律 + 待汇报
// 条目清单（单行化防伪造宿主行）。完成/失败全文与契约
// 核对材料在 preamble 待消费批，prompt 只给清单与纪律。
func consumeTurnPrompt(entries []*InboxEntry) string {
	var b strings.Builder
	b.WriteString("【信箱消费轮 · 核对汇报】后台结果已到达，宿主开这一轮让你真读、真核对、真汇报；这不是用户新指令。\n")
	b.WriteString("职责：逐项核对下面条目与 preamble 待消费批里的结论/契约条目/预期产出，向用户汇报结论、未完成项、风险与下一步；" +
		"不要只报「已完成」，结论没覆盖的契约条目明示未覆盖。需拍板条目只向用户明示等待拍板，不要代替用户决定。" +
		"不重做已完成的工作、不重复派发同一任务、不自己执行长任务补位；确有依赖本结果的下一步才派发或续派同一子会话。" +
		"全部核对汇报完就结束本轮，不要为汇报再开新任务。")
	if len(entries) > 0 {
		fmt.Fprintf(&b, "\n待汇报条目 %d 条：", len(entries))
		for _, e := range entries {
			b.WriteString("\n- [")
			b.WriteString(InboxKindLabel(e.Kind))
			b.WriteString("] ")
			b.WriteString(singleLineInboxText(e.Title))
			if detail := singleLineInboxText(e.Detail); detail != "" {
				b.WriteString(" — ")
				b.WriteString(detail)
			}
			if e.ChildSessionID != "" {
				b.WriteString("（子会话 " + e.ChildSessionID + "，全文按此坐标核对）")
			}
		}
	}
	return b.String()
}

// startConsumeTurn 开一轮消费轮：claim 待汇报条目的用户
// 队列信封、beginTurn 拼 preamble 时 claim 主队列待消费
// 批、dispatch 交引擎。ack 时机同①：preamble 被取走且
// 轮次正常收尾才 ack 并标记已汇报，发送失败/轮次失败
// release 回 pending（TurnFinalizer 回滚），不重报不丢。
// 不落假 user 气泡、不拼假 assistant 汇报。
func (a *App) startConsumeTurn(main *Session, entries []*InboxEntry) bool {
	if main == nil {
		return false
	}
	a.mailboxWaking = true
	defer func() { a.mailboxWaking = false }()
	// 先 claim 条目信封：崩溃在 claim 后/ack 前对账回收
	// 回 pending，条目保持待汇报重开消费轮，不重复汇报。
	for _, e := range entries {
		if e.MailboxID != "" && a.mailboxClaimByID(e.BotID, e.MailboxID) {
			if a.mailboxTaken == nil {
				a.mailboxTaken = map[int][]string{}
			}
			a.mailboxTaken[main.ID] = append(a.mailboxTaken[main.ID], e.MailboxID)
		}
		if a.mailboxConsumeKeys == nil {
			a.mailboxConsumeKeys = map[int][]string{}
		}
		a.mailboxConsumeKeys[main.ID] = append(a.mailboxConsumeKeys[main.ID], e.Key)
	}
	ctx := a.beginTurn(main, consumeTurnPrompt(entries), turnStartOptions{
		Source:   TurnSourceConsume,
		RunLabel: "信箱消费轮 · 核对汇报",
		NoBrief:  true,
		Ack:      "后台结果已到，正在核对汇报。",
	})
	if err := a.dispatchTurn(ctx, nil); err != nil {
		return false // 收尾已回滚 release，频率上限防反复开轮
	}
	if main.ID != a.ActiveID {
		main.Unread++
		level := "info"
		for _, e := range entries {
			if e.Kind == InboxFailed || e.Kind == InboxBlocked || e.Kind == InboxDecision {
				level = "warning"
				break
			}
		}
		a.noticeSeq++
		a.Notices = append(a.Notices, Notice{
			ID: fmt.Sprintf("notice-%d", a.noticeSeq), BotID: main.BotID,
			Title: "后台任务汇报",
			Text:  fmt.Sprintf("%d 条新结果，主代理正在核对汇报", len(entries)),
			Level: level, At: a.now(),
		})
		if len(a.Notices) > 8 {
			a.Notices = a.Notices[len(a.Notices)-8:]
		}
	}
	a.persist()
	return true
}

// migrateLegacyPendingContext 把存量 state 的旧
// pendingContext/pendingContextTaken（兼容读入的瞬时
// 字段）迁入信箱主队列：与已有 pending/claimed note 按
// 文本多重集去重（批 1/2 双写期同一 note 已有信封的不
// 重复入队），dedupeKey 带序号+哈希防崩溃重迁重复。信箱
// 未激活时保留旧字段等激活后迁移，不静默丢。
func (a *App) migrateLegacyPendingContext(s *Session) {
	if s == nil || !a.mailboxLive {
		return
	}
	texts := append(append([]string{}, s.legacyPendingContext...),
		s.legacyPendingContextTaken...)
	if len(texts) == 0 {
		return
	}
	existing := map[string]int{}
	for _, env := range a.mailboxActiveScan(s.BotID, func(env *MailboxEnvelope) bool {
		return isMainNoteEnv(*env) && env.To.SessionID == s.ID
	}) {
		existing[env.Payload.Text]++
	}
	for i, text := range texts {
		if strings.TrimSpace(text) == "" {
			continue
		}
		if existing[text] > 0 {
			existing[text]--
			continue
		}
		sum := sha256.Sum256([]byte(text))
		a.enqueueMainNote(s, MailboxEnvelope{
			Kind:      MailboxSystemNotice,
			DedupeKey: fmt.Sprintf("legacy-pending:%d:%d:%s", s.ID, i, hex.EncodeToString(sum[:6])),
			RouteNote: "存量迁移·待消费",
		}, text)
	}
	s.legacyPendingContext = nil
	s.legacyPendingContextTaken = nil
}
