package app

// 统一持久信箱（批 1：信封 + 信箱日志 + 投影读模型）。
//
// 定位：统一持久信箱，不是通用 MQ——不引入外部 broker、不做
// topic 订阅；机器人间 pub/sub 仍归总线（bus.go，本批不改）。
// 物理上一条 append-only 日志每机器人一份，落在机器人家目录
// bots/<id>/mailbox.jsonl（与 runs/ 同级、宿主写、不进 fs 白
// 名单）；逻辑按去向分三队列：主会话（main）/子会话
// （subagent）/用户（user）。
//
// 三真相分工（与 docs/state-ownership.md 同口径扩展）：
//   - 信箱 = 传输真相：一条消息受理了没有、送达了没有，以
//     信箱日志为准；入队 fsync 后才算受理，状态迁移 append
//     事件、不改写旧行；
//   - run 日志 = 执行真相：一轮跑到哪、子代理终态没有，以
//     runs/ 日志为准；
//   - state.json = 投影：InboxEntry / UserSent 是信封的
//     投影视图，崩溃后可按信箱重放（见 mailbox_reconcile.go）；
//     PendingContext 投影批 3 整删，主队列信封本身就是
//     待消费批（见 mailbox_consume.go 三档获取）。
//
// 消费语义：at-least-once + 幂等去重（dedupeKey 入队去重，
// 同键只受理一次）；优先级道：用户/需拍板 > 完成/失败 >
// 计划/进度，道内 FIFO；进度 coalesce 只留最新（同
// coalesceKey 的旧 pending 标 dead）。背压：用户/完成/失败/
// 需拍板永不丢；进度超限丢最旧并计数明示（MailboxStats）；
// 插件沿用收件箱既有配额（RecordPluginInbox 的速率/条目
// 配额在入口先行，信箱不另设一套）。
//
// 守口径：不硬闸、不拒绝工具、不停轮——信箱写失败只记日志
// 并退化为旧投影路径（与 run 日志同口径），不阻断发送/汇报；
// 同步 subagent 显式选择、审批弹窗门禁、declare_short_task
// 均不变；流式增量/工具流水不进队列，只进里程碑与消息。
//
// 激活口径（批 5 收尾）：信箱是唯一队列，未走 restore 的
// App（测试夹具/只读工具）用内存信箱（同一信封/claim/ack
// 语义，只是不落盘、不读盘，避免把传输真相写进不属于它
// 的家目录）；restore() 后 mailboxLive 激活落盘+对账，生产
// 入口只有 New()->restore()。旧 Session.Queue 平行数组与
// BotWait 内存登记表批 5 整删，排队/等待全走信封。

import (
	"bufio"
	"container/list"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 信封种类。只进消息与里程碑，不进流式/工具流水。
const (
	MailboxUserMessage     = "user.message"
	MailboxSubagentPlan    = "subagent.plan"
	MailboxSubagentDone    = "subagent.done"
	MailboxSubagentFailed  = "subagent.failed"
	MailboxSteer           = "steer"
	MailboxContinue        = "continue"
	MailboxStop            = "stop"
	MailboxDecisionRequest = "decision.request"
	MailboxDecisionAnswer  = "decision.answer"
	MailboxBusInbox        = "bus.inbox"
	MailboxSystemNotice    = "system.notice"
	// MailboxBotWait 是 bot_send await 的等待订阅信封（批
	// 5）：落在发起方机器人信箱，目标轮次完成/超时时消费
	// ack 并唤醒发起方；重启不失（旧 BotWait 内存登记表
	// 整删，BotWait 类型只剩投影视图）。
	MailboxBotWait = "bot.wait"
)

// 信封状态。迁移只 append 事件：pending->claimed->acked，
// claimed 超时/换进程未 ack 回 pending，dead 不复活。
const (
	MailboxPending = "pending"
	MailboxClaimed = "claimed"
	MailboxAcked   = "acked"
	MailboxDead    = "dead"
)

// 逻辑队列（按去向分，物理同日志）。
const (
	MailboxQueueMain     = "main"     // 去主会话（待消费 note 等）
	MailboxQueueSubagent = "subagent" // 去子会话（steer/续聊）
	MailboxQueueUser     = "user"     // 去用户（收件箱里程碑）
)

// mailboxProgressCap 是单机器人 pending 进度（计划/coalesce
// 类）上限：超限丢最旧进度并计数。用户/完成/失败/需拍板
// 不在此列，永不因背压丢弃。变量供测试缩短。
var mailboxProgressCap = 200

// mailboxClaimTimeout 是 claimed 未 ack 的超时回收线（同进程
// 内）；换进程（claim 属上一 boot）启动对账立即回收，不等
// 超时——上一进程的消费者已经不在了。
const mailboxClaimTimeout = 15 * time.Minute

// MailboxParty 是信封的发/收方。Kind: user|main|subagent|
// system|plugin|bus。
type MailboxParty struct {
	Kind           string `json:"kind"`
	BotID          int    `json:"botId,omitempty"`
	SessionID      int    `json:"sessionId,omitempty"`
	Turn           int    `json:"turn,omitempty"`
	ToolID         string `json:"toolId,omitempty"`
	ChildSessionID string `json:"childSessionId,omitempty"`
	Label          string `json:"label,omitempty"`
}

// MailboxCoords 是定位坐标：界面跳转/对账/契约核对据此找
// 回原会话、原轮次、子会话与契约条目，不靠正文猜。
type MailboxCoords struct {
	SessionID      int      `json:"sessionId,omitempty"`
	Turn           int      `json:"turn,omitempty"`
	AnchorTurnID   int      `json:"anchorTurnId,omitempty"`
	ToolID         string   `json:"toolId,omitempty"`
	ChildSessionID string   `json:"childSessionId,omitempty"`
	BriefRefs      []string `json:"briefRefs,omitempty"`
}

// MailboxPayload 是信封载荷。结论全文不进信封：Conclusion
// 只留首句/摘要，ReportRef 指向正本（子会话 id/任务/卡片
// 坐标，见 Coords）；Text 是消息本体（用户原话/待消费
// note/里程碑标题），投影重放靠它。Proj 标投影种类
// （inbox|pending|usersent，空=无投影的纯传输记录），对账
// 据此重放对应旧件。LegacyKind/Route 是投影视图的旧字段
// （InboxEntry.Kind / UserSentRecord.Route）原样保留。
type MailboxPayload struct {
	Text       string   `json:"text,omitempty"`
	Title      string   `json:"title,omitempty"`
	Conclusion string   `json:"conclusion,omitempty"`
	Evidence   string   `json:"evidence,omitempty"`
	Artifacts  []string `json:"artifacts,omitempty"`
	ReportRef  string   `json:"reportRef,omitempty"`
	Proj       string   `json:"proj,omitempty"`
	LegacyKind string   `json:"legacyKind,omitempty"`
	Route      string   `json:"route,omitempty"`
	// Origin 标指令来源（批 4）：空=显式目标（任务弹窗
	// steer/续聊/停止，失败 dead 明示可重试改道），
	// route=主输入路由判定转入的子会话指令（明确未送达
	// 时消费者自动改道主会话排队/新一轮+人话提示，
	// 沿用批 2 fallback 口径）。Title 在 route 来源时是
	// 目标子任务名（改道提示文案用）。
	Origin string `json:"origin,omitempty"`
	// Queued 标待发送队列子态（批 5）：pending+Queued 的
	// 信封就是会话待发送队列（旧 Session.Queue 平行数组
	// 整删），drainQueue claim 后开新一轮 ack；TaskKey 是
	// 等子任务终态的依赖绑定（旧 QueueTaskIDs）；Source
	// 是注入来源标签（deliverContext/bus/bot_send 等）；
	// WaitEnvID 把排队消息绑到 bot.wait 等待信封（旧
	// QueueTags），出队开轮时绑定目标轮次；ExpiresAt 是
	// bot.wait 等待期限。LegacyKind 对系统信封标投递类
	// （context/bot/bus/schedule/external/digest）。
	Queued    bool      `json:"queued,omitempty"`
	TaskKey   string    `json:"taskKey,omitempty"`
	Source    string    `json:"source,omitempty"`
	WaitEnvID string    `json:"waitEnvId,omitempty"`
	ExpiresAt time.Time `json:"expiresAt,omitempty"`
}

// MailboxEnvelope 是一条信箱消息的信封。Seq 是单机器人日志
// 内单调序号（道内 FIFO 与 id 都认它）；Attempts 是 claim
// 次数；RouteNote 是去向明示（排队/已送达/改道/对账补发
// 等，append route 事件更新）；Retired 表示投影已被有意
// 移除（trim/已解决），acked 重放不再复活它。
type MailboxEnvelope struct {
	ID          string         `json:"id"`
	Seq         int64          `json:"seq"`
	BotID       int            `json:"botId"`
	Kind        string         `json:"kind"`
	Queue       string         `json:"queue"`
	From        MailboxParty   `json:"from"`
	To          MailboxParty   `json:"to"`
	Coords      MailboxCoords  `json:"coords,omitempty"`
	DedupeKey   string         `json:"dedupeKey,omitempty"`
	CoalesceKey string         `json:"coalesceKey,omitempty"`
	Payload     MailboxPayload `json:"payload,omitempty"`
	State       string         `json:"state"`
	Attempts    int            `json:"attempts,omitempty"`
	CreatedAt   time.Time      `json:"createdAt"`
	UpdatedAt   time.Time      `json:"updatedAt"`
	ClaimedAt   time.Time      `json:"claimedAt,omitempty"`
	AckedAt     time.Time      `json:"ackedAt,omitempty"`
	ClaimOwner  string         `json:"claimOwner,omitempty"`
	RouteNote   string         `json:"routeNote,omitempty"`
	DeadReason  string         `json:"deadReason,omitempty"`
	Retired     bool           `json:"retired,omitempty"`
}

// mailboxEvent 是日志里的一行：enqueue 带完整信封，其余是
// 状态迁移（claim/ack/release/dead/route/retire），只 append
// 不改写旧行。半行尾巴（写入中被杀）重放时忽略，与 run
// 日志同一口径。
type mailboxEvent struct {
	Seq   int64            `json:"seq"`
	TS    time.Time        `json:"ts"`
	Type  string           `json:"type"`
	ID    string           `json:"id,omitempty"`
	Env   *MailboxEnvelope `json:"env,omitempty"`
	Note  string           `json:"note,omitempty"`
	Owner string           `json:"owner,omitempty"`
	// Route 是 route 事件携带的投影去向文案（批 2）：Note
	// 是信封 RouteNote（已排入/已送达/已读状态迁移），
	// Route 是气泡去向标记正文，两者分开记、重放不混。
	Route string `json:"route,omitempty"`
	// TaskKey 是 queue 事件携带的依赖绑定；Turn 是 bind
	// 事件携带的目标轮次（bot.wait 绑定，批 5）。
	TaskKey string `json:"taskKey,omitempty"`
	Turn    int    `json:"turn,omitempty"`
}

// mailboxBox 是单机器人信箱的内存重放状态。
//
// 卡顿修复批 3：pending/claimed 增量索引 + 分类计数随
// applyMailboxEvent 单点维护（全部状态迁移都经它折进），
// 帧路径（Wake/侧栏/队列视图判定/HasQueued/Stats）只认
// 计数与 pending 索引，无 pending 零成本，不再每帧复制
// 全部信封（含 acked/dead 历史）到新切片。acked/dead
// 历史由压实/内存淘汰按保留窗裁剪（mailbox_compact.go），
// 不再永久驻留。
type mailboxBox struct {
	loaded   bool
	seq      int64
	order    []string
	byID     map[string]*MailboxEnvelope
	byDedupe map[string]string
	corrupt  int

	// pending/claimed 索引：seq 序链表 + id→节点，增删
	// O(1)（release 回 pending 按 seq 插入，pending 量级
	// 小）。帧路径只扫 pending，不扫历史。
	pending   *list.List // 元素为信封 id（string）
	pendingEl map[string]*list.Element
	claimed   *list.List
	claimedEl map[string]*list.Element

	// 增量计数（与 classifyMailboxEnv 口径一致，单点维护）。
	nPending, nClaimed, nAcked, nDead, nDropped int
	nProgressPending                            int // 背压判定
	nChildPending                               int // 子会话指令待消费（wake 脏标记）
	nSessionSysPending                          int // 系统信封待消费（wake 脏标记）
	nWakeNotePending                            int // 唤醒类主队列 note（idle 候选）
	nWaitPending                                int // bot.wait 待订阅（侧栏等待名）
	queuedBySession                             map[int]int
	coalescePending                             map[string]map[string]struct{}

	// deferredUntil 是子会话指令延后重试的帧 wake 退避
	// （只在内存）：延后指令不再每帧 claim/release 各
	// fsync 一次重试，事件 wake（目标终态等）仍立即重试。
	deferredUntil map[string]time.Time

	// 压实/淘汰记账：日志行数/字节（阈值判定）、自上次
	// 压实以来追加事件数、自上次内存淘汰以来终态数。
	logLines           int64
	logBytes           int64
	eventsSinceCompact int64
	terminalSincePrune int

	// 追加文件句柄缓存（路径变化自动重开，压实前关闭）：
	// 入队不再每事件 open/close。
	file     *os.File
	filePath string

	// syncDirty/syncTimer 是 route 类展示事件的延后 fsync
	// (批4):route 只改去向文案,不是受理/claim/ack 真相;
	// write 后进程强杀不丢(OS 页缓存),仅断电窗口内可能
	// 回退到上一去向,对账/气泡投影可修复。500ms 内合并
	// 一次 fsync,或被下一次同步事件(ack 等)的 fsync 顺带
	// 覆盖。受理(enqueue)/claim/ack/dead/release 仍同步
	// fsync 后才返回,语义不降级。
	syncDirty bool
	syncTimer *time.Timer
}

// newMailboxBox 建空信箱状态（索引/计数一并初始化）。
func newMailboxBox() *mailboxBox {
	return &mailboxBox{
		byID:            map[string]*MailboxEnvelope{},
		byDedupe:        map[string]string{},
		pending:         list.New(),
		pendingEl:       map[string]*list.Element{},
		claimed:         list.New(),
		claimedEl:       map[string]*list.Element{},
		queuedBySession: map[int]int{},
		coalescePending: map[string]map[string]struct{}{},
		deferredUntil:   map[string]time.Time{},
	}
}

// mailboxEnvClass 是信封的索引分类快照：状态迁移前后各
// 折算一次，差分更新计数/索引，单点维护不漏改。
type mailboxEnvClass struct {
	state      string
	progress   bool
	child      bool
	sessionSys bool
	wakeNote   bool
	wait       bool
	dropped    bool
	queuedSess int    // pending/claimed Queued 的去向会话（0=不计）
	coalesce   string // pending coalesce 索引键（空=不计）
}

// classifyMailboxEnv 折算信封当前分类。sessionSys 口径与
// wakeSessionMailbox 消费判定一致；wakeNote 与 idle 唤醒
// 候选判定一致；改判定先改这里，计数与消费不漂移。
func classifyMailboxEnv(env *MailboxEnvelope) mailboxEnvClass {
	c := mailboxEnvClass{state: env.State}
	if env.State == MailboxDead &&
		(strings.HasPrefix(env.DeadReason, "backpressure") ||
			strings.HasPrefix(env.DeadReason, "coalesced")) {
		c.dropped = true
	}
	if (env.State == MailboxPending || env.State == MailboxClaimed) &&
		env.Payload.Queued && env.To.SessionID != 0 {
		c.queuedSess = env.To.SessionID
	}
	if env.State != MailboxPending {
		return c
	}
	c.progress = mailboxIsProgress(env)
	c.child = isChildCommandEnv(*env)
	c.sessionSys = !env.Payload.Queued && env.To.SessionID != 0 &&
		env.Queue == MailboxQueueMain &&
		(env.Kind == MailboxBusInbox ||
			(env.Kind == MailboxSystemNotice && env.Payload.LegacyKind != "" &&
				env.Payload.Proj == ""))
	c.wakeNote = isMainNoteEnv(*env) && wakeWorthyMainNoteKind(env.Kind)
	c.wait = env.Kind == MailboxBotWait
	if env.CoalesceKey != "" {
		c.coalesce = env.Queue + "\x00" + env.CoalesceKey
	}
	return c
}

// boxIndexAdd 把新信封（enqueue/压实重放）计入索引。
func (box *mailboxBox) boxIndexAdd(env *MailboxEnvelope) {
	box.boxReclassify(env, mailboxEnvClass{}, classifyMailboxEnv(env))
}

// boxReclassify 按分类差分更新计数与 pending/claimed
// 索引。before 为零值表示新信封入索引。
func (box *mailboxBox) boxReclassify(env *MailboxEnvelope, before, after mailboxEnvClass) {
	adj := func(dst *int, b, a bool) {
		if a && !b {
			*dst++
		} else if b && !a {
			*dst--
		}
	}
	adj(&box.nPending, before.state == MailboxPending, after.state == MailboxPending)
	adj(&box.nClaimed, before.state == MailboxClaimed, after.state == MailboxClaimed)
	adj(&box.nAcked, before.state == MailboxAcked, after.state == MailboxAcked)
	adj(&box.nDead, before.state == MailboxDead, after.state == MailboxDead)
	adj(&box.nDropped, before.dropped, after.dropped)
	adj(&box.nProgressPending, before.progress, after.progress)
	adj(&box.nChildPending, before.child, after.child)
	adj(&box.nSessionSysPending, before.sessionSys, after.sessionSys)
	adj(&box.nWakeNotePending, before.wakeNote, after.wakeNote)
	adj(&box.nWaitPending, before.wait, after.wait)
	if before.queuedSess != after.queuedSess {
		if before.queuedSess != 0 {
			if box.queuedBySession[before.queuedSess]--; box.queuedBySession[before.queuedSess] <= 0 {
				delete(box.queuedBySession, before.queuedSess)
			}
		}
		if after.queuedSess != 0 {
			box.queuedBySession[after.queuedSess]++
		}
	}
	if before.coalesce != after.coalesce {
		if before.coalesce != "" {
			if set := box.coalescePending[before.coalesce]; set != nil {
				delete(set, env.ID)
				if len(set) == 0 {
					delete(box.coalescePending, before.coalesce)
				}
			}
		}
		if after.coalesce != "" {
			set := box.coalescePending[after.coalesce]
			if set == nil {
				set = map[string]struct{}{}
				box.coalescePending[after.coalesce] = set
			}
			set[env.ID] = struct{}{}
		}
	}
	if before.state == after.state {
		return
	}
	if before.state == MailboxPending {
		if el := box.pendingEl[env.ID]; el != nil {
			box.pending.Remove(el)
			delete(box.pendingEl, env.ID)
		}
	}
	if before.state == MailboxClaimed {
		if el := box.claimedEl[env.ID]; el != nil {
			box.claimed.Remove(el)
			delete(box.claimedEl, env.ID)
		}
	}
	switch after.state {
	case MailboxPending:
		box.pendingEl[env.ID] = box.insertPendingLocked(env)
	case MailboxClaimed:
		box.claimedEl[env.ID] = box.claimed.PushBack(env.ID)
	}
}

// insertPendingLocked 按 seq 序插入 pending 链表：新入队
// seq 单调走尾插 O(1)，release 回 pending 的旧信封从尾
// 向前找位置（pending 量级小）。
func (box *mailboxBox) insertPendingLocked(env *MailboxEnvelope) *list.Element {
	for el := box.pending.Back(); el != nil; el = el.Prev() {
		if other := box.byID[el.Value.(string)]; other != nil && other.Seq < env.Seq {
			return box.pending.InsertAfter(env.ID, el)
		}
	}
	return box.pending.PushFront(env.ID)
}

// boxRebuildIndex 按 order/byID 全量重建索引与计数（压
// 实/内存淘汰裁剪后调用；日常迁移走增量差分）。
func (box *mailboxBox) boxRebuildIndex() {
	box.pending = list.New()
	box.pendingEl = map[string]*list.Element{}
	box.claimed = list.New()
	box.claimedEl = map[string]*list.Element{}
	box.nPending, box.nClaimed, box.nAcked, box.nDead, box.nDropped = 0, 0, 0, 0, 0
	box.nProgressPending, box.nChildPending = 0, 0
	box.nSessionSysPending, box.nWakeNotePending, box.nWaitPending = 0, 0, 0
	box.queuedBySession = map[int]int{}
	box.coalescePending = map[string]map[string]struct{}{}
	for _, id := range box.order {
		if env := box.byID[id]; env != nil {
			box.boxIndexAdd(env)
		}
	}
	for id := range box.deferredUntil {
		if box.byID[id] == nil {
			delete(box.deferredUntil, id)
		}
	}
}

// MailboxStats 是单机器人信箱计数（背压丢弃明示、诊断用）。
type MailboxStats struct {
	Pending         int
	Claimed         int
	Acked           int
	Dead            int
	DroppedProgress int // 背压/coalesce 丢弃的进度条数
	Corrupt         int
}

// mailboxBootID 返回本进程 boot 标识（claim 所有权判定用）。
func (a *App) mailboxBootID() string {
	if a.mailboxBoot == "" {
		a.mailboxBoot = fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	}
	return a.mailboxBoot
}

// MailboxPath 返回某机器人信箱日志路径（诊断/界面展示用）；
// 家目录不可用时返回空。
func (a *App) MailboxPath(botID int) string {
	home := a.BotHome(botID)
	if home == "" {
		return ""
	}
	return filepath.Join(home, "mailbox.jsonl")
}

// mailboxLane 是优先级道：0 用户/需拍板，1 完成/失败，
// 2 计划/进度/通知。道内 FIFO（Seq）。
func mailboxLane(kind string) int {
	switch kind {
	case MailboxUserMessage, MailboxSteer, MailboxContinue,
		MailboxStop, MailboxDecisionRequest, MailboxDecisionAnswer,
		MailboxBusInbox:
		return 0
	case MailboxSubagentDone, MailboxSubagentFailed:
		return 1
	default:
		return 2
	}
}

// mailboxIsProgress 判断是否进度类（背压可丢/coalesce）：
// 计划与带 coalesceKey 的进度。用户/完成/失败/需拍板永不
// 是进度，永不丢。
func mailboxIsProgress(env *MailboxEnvelope) bool {
	if env == nil || mailboxLane(env.Kind) < 2 {
		return false
	}
	return env.Kind == MailboxSubagentPlan || env.CoalesceKey != ""
}

// ensureMailboxLoadedLocked 首次触及某机器人信箱时从盘重放。
// 调用方持 mailboxMu。信箱未激活/家目录不可用时返回 nil，
// 调用方退化旧投影路径。
func (a *App) ensureMailboxLoadedLocked(botID int) *mailboxBox {
	if a == nil || botID <= 0 {
		return nil
	}
	if a.mailbox == nil {
		a.mailbox = map[int]*mailboxBox{}
	}
	box := a.mailbox[botID]
	if box == nil {
		box = newMailboxBox()
		a.mailbox[botID] = box
	}
	if box.loaded {
		return box
	}
	box.loaded = true
	if !a.mailboxLive {
		return box // 内存信箱：不读盘（批 5 激活口径）
	}
	path := a.MailboxPath(botID)
	if path == "" {
		return box
	}
	// 压实崩溃窗口恢复（批 3）：主日志缺失而 .bak/.tmp 在
	// 时以它们为重放源并强制重写主日志——压实 rename 序
	// 为 tmp 写满 fsync → 主日志改名 .bak → tmp 改名主
	// 日志，任一点被杀 pending 不丢、dead 不复活（见
	// mailbox_compact.go）。主日志在时 .tmp 是未完成压实
	// 的残留，清掉不读。
	src, forceCompact := path, false
	if _, err := os.Stat(path); err != nil {
		switch {
		case fileExists(path + ".bak"):
			src, forceCompact = path+".bak", true
		case fileExists(path + ".tmp"):
			src, forceCompact = path+".tmp", true
		default:
			return box
		}
	} else {
		_ = os.Remove(path + ".tmp")
	}
	f, err := os.Open(src)
	if err != nil {
		return box
	}
	if st, err := f.Stat(); err == nil {
		box.logBytes = st.Size()
	}
	// 流式重放（批 3）：一行延迟判定半行尾巴，不再把整
	// 份日志读进 lines 切片；压实后日志只剩保留窗量级，
	// 启动重放成本随之下降。
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var held []byte
	flush := func(line []byte, last bool) {
		if len(line) == 0 {
			return
		}
		box.logLines++
		var ev mailboxEvent
		if err := json.Unmarshal(line, &ev); err != nil || ev.Type == "" {
			if last {
				return // 半行尾巴：写入中被杀，忽略
			}
			box.corrupt++
			return
		}
		if ev.Seq > box.seq {
			box.seq = ev.Seq
		}
		applyMailboxEvent(box, ev)
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		flush(held, false)
		held = append(held[:0], line...)
	}
	flush(held, true)
	_ = f.Close()
	// 启动阈值压实（批 3，提案口径）：超阈值或崩溃恢复
	// 强制重写；失败只记日志退化为不压实，不阻断启动。
	if forceCompact || box.logBytes > mailboxCompactBytes ||
		box.logLines > mailboxCompactLines {
		if _, err := a.compactMailboxLocked(botID, box, forceCompact); err != nil {
			log.Printf("信箱压实失败，退化为不压实（不影响启动）: %v", err)
		}
	}
	return box
}

// applyMailboxEvent 把一条日志事件折进重放状态。未知事件
// 忽略（旧版本读新日志不崩）。
func applyMailboxEvent(box *mailboxBox, ev mailboxEvent) {
	switch ev.Type {
	case "enqueue":
		if ev.Env == nil || ev.Env.ID == "" {
			return
		}
		env := *ev.Env
		if _, dup := box.byID[env.ID]; dup {
			return
		}
		box.byID[env.ID] = &env
		box.order = append(box.order, env.ID)
		if env.DedupeKey != "" {
			if _, ok := box.byDedupe[env.DedupeKey]; !ok {
				box.byDedupe[env.DedupeKey] = env.ID
			}
		}
		// 压实重写的 enqueue 带终态/claimed 原样入索引，
		// 与普通 pending 入队同一口径（批 3）。
		box.boxIndexAdd(&env)
	case "claim", "ack", "release", "dead", "route", "retire", "queue", "bind":
		env := box.byID[ev.ID]
		if env == nil {
			return
		}
		before := classifyMailboxEnv(env)
		env.UpdatedAt = ev.TS
		switch ev.Type {
		case "claim":
			env.State = MailboxClaimed
			env.Attempts++
			env.ClaimedAt = ev.TS
			env.ClaimOwner = ev.Owner
		case "ack":
			env.State = MailboxAcked
			env.AckedAt = ev.TS
			env.ClaimOwner = ""
			if ev.Note != "" {
				env.RouteNote = ev.Note
			}
		case "release":
			if env.State == MailboxClaimed {
				env.State = MailboxPending
			}
			env.ClaimOwner = ""
			if ev.Note != "" {
				env.RouteNote = ev.Note
			}
		case "dead":
			env.State = MailboxDead
			env.DeadReason = ev.Note
			env.ClaimOwner = ""
		case "route":
			env.RouteNote = ev.Note
			if ev.Route != "" {
				env.Payload.Route = ev.Route
			} else if env.Payload.Route != "" || ev.Note != "" {
				// 批 1 旧日志 route 事件只带 Note：旧口径
				// Note 即气泡去向，继续同步投影文案。
				env.Payload.Route = ev.Note
			}
		case "retire":
			env.Retired = true
		case "queue":
			env.Payload.Queued = true
			if ev.TaskKey != "" {
				env.Payload.TaskKey = ev.TaskKey
			}
			if ev.Note != "" {
				env.RouteNote = ev.Note
			}
		case "bind":
			if ev.Turn != 0 {
				env.To.Turn = ev.Turn
			}
		}
		box.boxReclassify(env, before, classifyMailboxEnv(env))
		if (env.State == MailboxAcked || env.State == MailboxDead) &&
			before.state != env.State {
			box.terminalSincePrune++
		}
	}
}

// mailboxFileLocked 返回信箱日志追加句柄（批 3 句柄缓
// 存：入队不再每事件 open/close，fsync 语义不变）。家目
// 录路径变化（迁移/改设置）时关旧句柄重开，不写错文件。
// 调用方持 mailboxMu。
func (a *App) mailboxFileLocked(botID int, box *mailboxBox) (*os.File, error) {
	path := a.MailboxPath(botID)
	if path == "" {
		return nil, fmt.Errorf("信箱家目录不可用")
	}
	if box.file != nil && box.filePath == path {
		return box.file, nil
	}
	box.closeFileLocked()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	_, statErr := os.Stat(path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if os.IsNotExist(statErr) {
		syncDirBestEffort(filepath.Dir(path))
	}
	box.file, box.filePath = f, path
	return f, nil
}

// closeFileLocked 关闭追加句柄（压实 rename 前/路径变化/
// 写失败后调用，下次追加自动重开）。
func (box *mailboxBox) closeFileLocked() {
	if box.file != nil {
		if box.syncDirty {
			// 关句柄前把延后 fsync 补上,不让 route 事件
			// 悬在已关闭的文件上。
			_ = syncFile(box.file)
			box.syncDirty = false
		}
		_ = box.file.Close()
		box.file, box.filePath = nil, ""
	}
	if box.syncTimer != nil {
		box.syncTimer.Stop()
		box.syncTimer = nil
	}
}

// mailboxRouteSyncDelay 是 route 展示事件延后 fsync 窗口。
var mailboxRouteSyncDelay = 500 * time.Millisecond

// scheduleMailboxSyncLocked 安排延后 fsync(调用方持
// mailboxMu;已有定时器不重排,窗口内多次 route 合并)。
func (a *App) scheduleMailboxSyncLocked(botID int, box *mailboxBox) {
	box.syncDirty = true
	if box.syncTimer != nil {
		return
	}
	box.syncTimer = time.AfterFunc(mailboxRouteSyncDelay, func() {
		a.mailboxMu.Lock()
		defer a.mailboxMu.Unlock()
		box.syncTimer = nil
		if box.syncDirty && box.file != nil {
			if err := syncFile(box.file); err != nil {
				log.Printf("信箱延后 fsync 失败（不影响执行）: %v", err)
			}
			box.syncDirty = false
		}
	})
}

// appendMailboxEventLocked 追加一条事件并 fsync，成功后才
// 折进内存状态。入队 fsync 才算受理：写失败返回错误，内存
// 不留假受理。调用方持 mailboxMu。
func (a *App) appendMailboxEventLocked(botID int, box *mailboxBox, ev mailboxEvent) error {
	return a.appendMailboxEventsLocked(botID, box, []mailboxEvent{ev}, true)
}

// appendMailboxEventsLocked 追加一组事件:一次 write +
// 至多一次 fsync,成功后才逐条折进内存状态(批4 批量
// 化)。sync=true 时返回前整组已 fsync(受理/claim/ack
// 语义不变,只是同批共用一次);sync=false 只用于 route
// 展示事件,write 后安排延后 fsync 合并(见 syncDirty
// 口径)。事件序/seq 与逐条追加完全一致。调用方持
// mailboxMu。
func (a *App) appendMailboxEventsLocked(botID int, box *mailboxBox, evs []mailboxEvent, sync bool) error {
	if len(evs) == 0 {
		return nil
	}
	now := a.now()
	for i := range evs {
		if evs[i].TS.IsZero() {
			evs[i].TS = now
		}
		evs[i].Seq = box.seq + 1 + int64(i)
	}
	if !a.mailboxLive {
		// 内存信箱（未 restore）：只折内存状态不落盘。
		for _, ev := range evs {
			box.seq = ev.Seq
			applyMailboxEvent(box, ev)
		}
		a.maybePruneMailboxLocked(botID, box)
		return nil
	}
	var buf []byte
	for _, ev := range evs {
		data, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		buf = append(buf, data...)
		buf = append(buf, '\n')
	}
	f, err := a.mailboxFileLocked(botID, box)
	if err != nil {
		return err
	}
	if _, err := f.Write(buf); err != nil {
		box.closeFileLocked()
		return err
	}
	if sync {
		if err := syncFile(f); err != nil {
			box.closeFileLocked()
			return err
		}
		box.syncDirty = false
		if box.syncTimer != nil {
			box.syncTimer.Stop()
			box.syncTimer = nil
		}
	} else {
		a.scheduleMailboxSyncLocked(botID, box)
	}
	box.logLines += int64(len(evs))
	box.logBytes += int64(len(buf))
	box.eventsSinceCompact += int64(len(evs))
	for _, ev := range evs {
		box.seq = ev.Seq
		applyMailboxEvent(box, ev)
	}
	a.maybePruneMailboxLocked(botID, box)
	return nil
}

// MailboxEnqueue 入队一条信封：dedupeKey 命中返回已有信封
// 与 deduped=true（幂等去重，不重复受理）；coalesceKey 命
// 中同队列旧 pending 进度时旧条标 dead 只留最新；进度超
// 限丢最旧进度计数。fsync 成功才返回受理。信箱未激活/家
// 目录不可用时返回错误，调用方退化旧投影路径（不阻断）。
func (a *App) MailboxEnqueue(env MailboxEnvelope) (*MailboxEnvelope, bool, error) {
	if env.BotID <= 0 || env.Kind == "" {
		return nil, false, fmt.Errorf("信箱入队需要 botId 与 kind")
	}
	if env.Queue == "" {
		env.Queue = MailboxQueueMain
	}
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(env.BotID)
	if box == nil {
		return nil, false, fmt.Errorf("信箱未激活")
	}
	if env.DedupeKey != "" {
		if id, ok := box.byDedupe[env.DedupeKey]; ok {
			cp := *box.byID[id]
			return &cp, true, nil
		}
	}
	now := a.now()
	env.Seq = box.seq + 1
	env.ID = fmt.Sprintf("mb%d-%d", env.BotID, env.Seq)
	env.State = MailboxPending
	env.CreatedAt, env.UpdatedAt = now, now
	stored := env
	evs := []mailboxEvent{{Type: "enqueue", ID: env.ID, Env: &stored, TS: now}}
	// coalesce：同队列同 coalesceKey 的旧 pending 进度只
	// 留最新（批 3 走 coalescePending 索引，不再全扫历史；
	// 批 4 与入队同批一次 fsync,受理语义不变）。
	if env.CoalesceKey != "" {
		var olds []string
		for id := range box.coalescePending[env.Queue+"\x00"+env.CoalesceKey] {
			if id != env.ID {
				olds = append(olds, id)
			}
		}
		sort.Strings(olds)
		for _, id := range olds {
			evs = append(evs, mailboxEvent{
				Type: "dead", ID: id, Note: "coalesced:进度只留最新"})
		}
	}
	if err := a.appendMailboxEventsLocked(env.BotID, box, evs, true); err != nil {
		return nil, false, err
	}
	a.mailboxBackpressureLocked(env.BotID, box)
	cp := *box.byID[env.ID]
	return &cp, false, nil
}

// mailboxBackpressureLocked 把 pending 进度压回上限：丢最旧
// 进度（dead/backpressure）计数明示。用户/完成/失败/需拍
// 板不在进度集，永不丢。调用方持 mailboxMu。
func (a *App) mailboxBackpressureLocked(botID int, box *mailboxBox) {
	// 批 3：pending 进度数走增量计数，未超限零扫描；
	// 超限才在 pending 索引里找最旧进度（seq 序）。
	// 批 4：要丢的整批一次 write+fsync,不逐条 fsync。
	excess := box.nProgressPending - mailboxProgressCap
	if excess <= 0 {
		return
	}
	var evs []mailboxEvent
	for el := box.pending.Front(); el != nil && len(evs) < excess; el = el.Next() {
		if env := box.byID[el.Value.(string)]; env != nil && mailboxIsProgress(env) {
			evs = append(evs, mailboxEvent{
				Type: "dead", ID: env.ID, Note: "backpressure:进度超限丢最旧"})
		}
	}
	if len(evs) > 0 {
		_ = a.appendMailboxEventsLocked(botID, box, evs, true)
	}
}

// mailboxTransition 追加一条状态迁移事件（ack/dead/route/
// retire/release）。信封不存在/已 dead/已 acked（route/retire
// 除外）时空操作返回 false——迁移幂等，迟到回调不复活。
func (a *App) mailboxTransition(botID int, id, typ, note string) bool {
	return a.mailboxTransitionBatch(botID, []mailboxEvent{
		{Type: typ, ID: id, Note: note}}) == 1
}

// mailboxAckRetire ack+retire 同批一次 fsync(批4:送达
// 变真气泡/汇报收尾等成对迁移不再两次 fsync)。
func (a *App) mailboxAckRetire(botID int, id, ackNote, retireNote string) {
	a.mailboxTransitionBatch(botID, []mailboxEvent{
		{Type: "ack", ID: id, Note: ackNote},
		{Type: "retire", ID: id, Note: retireNote},
	})
}

// mailboxTransitionBatch 批量状态迁移:守卫按事件序模拟
// 折算(同信封 ack 后 retire 等成对迁移口径与逐条一致),
// 通过的事件一次 write+fsync 落盘(批4)。返回实际迁移
// 条数。route 事件在此走同步 fsync(与 ack 同批时由同批
// fsync 覆盖);纯 route 更新走 mailboxSetRoute 延后口径。
func (a *App) mailboxTransitionBatch(botID int, specs []mailboxEvent) int {
	if botID <= 0 || len(specs) == 0 {
		return 0
	}
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return 0
	}
	type sim struct {
		state   string
		retired bool
	}
	sims := map[string]*sim{}
	var evs []mailboxEvent
	for _, spec := range specs {
		env := box.byID[spec.ID]
		if env == nil {
			continue
		}
		st := sims[spec.ID]
		if st == nil {
			st = &sim{state: env.State, retired: env.Retired}
			sims[spec.ID] = st
		}
		switch spec.Type {
		case "ack", "dead":
			if st.state == MailboxAcked || st.state == MailboxDead {
				continue
			}
		case "release":
			if st.state != MailboxClaimed {
				continue
			}
		case "retire":
			if st.retired {
				continue
			}
		}
		evs = append(evs, spec)
		switch spec.Type {
		case "ack":
			st.state = MailboxAcked
		case "dead":
			st.state = MailboxDead
		case "release":
			st.state = MailboxPending
		case "retire":
			st.retired = true
		case "claim":
			st.state = MailboxClaimed
		}
	}
	if len(evs) == 0 {
		return 0
	}
	if err := a.appendMailboxEventsLocked(botID, box, evs, true); err != nil {
		log.Printf("信箱状态迁移写入失败（不影响执行）: %v", err)
		return 0
	}
	return len(evs)
}

// MailboxAck 确认一条信封已送达/已消费（批 2 消费者接口）。
func (a *App) MailboxAck(botID int, id, note string) bool {
	return a.mailboxTransition(botID, id, "ack", note)
}

// MailboxRelease 把 claimed 信封放回 pending（消费失败重试）。
func (a *App) MailboxRelease(botID int, id, note string) bool {
	return a.mailboxTransition(botID, id, "release", note)
}

// MailboxDead 把信封标 dead（去向已删/过期），不复活。
func (a *App) MailboxDead(botID int, id, reason string) bool {
	return a.mailboxTransition(botID, id, "dead", reason)
}

// mailboxByDedupe 按去重键查信封副本（投影迁移定位用）。
func (a *App) mailboxByDedupe(botID int, dedupeKey string) *MailboxEnvelope {
	if botID <= 0 || dedupeKey == "" {
		return nil
	}
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return nil
	}
	if id, ok := box.byDedupe[dedupeKey]; ok {
		cp := *box.byID[id]
		return &cp
	}
	return nil
}

// mailboxTransitionByDedupe 按去重键做状态迁移（旧件投影
// 只知业务键时用，如收件箱 Key）。
func (a *App) mailboxTransitionByDedupe(botID int, dedupeKey, typ, note string) bool {
	env := a.mailboxByDedupe(botID, dedupeKey)
	if env == nil {
		return false
	}
	return a.mailboxTransition(botID, env.ID, typ, note)
}

// MailboxPending 返回某队列 pending 信封副本，按优先级道
// +道内 FIFO 排序（批 2 消费者/诊断接口）。queue 为空返回
// 全部队列。
func (a *App) MailboxPending(botID int, queue string) []MailboxEnvelope {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return nil
	}
	// 批 3：只扫 pending 索引，不扫 acked/dead 历史。
	var out []MailboxEnvelope
	for el := box.pending.Front(); el != nil; el = el.Next() {
		env := box.byID[el.Value.(string)]
		if env != nil && (queue == "" || env.Queue == queue) {
			out = append(out, *env)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if li, lj := mailboxLane(out[i].Kind), mailboxLane(out[j].Kind); li != lj {
			return li < lj
		}
		return out[i].Seq < out[j].Seq
	})
	return out
}

// MailboxClaimNext 按优先级道+道内 FIFO claim 下一条
// pending 信封（批 2 消费者接口）：claim 事件 fsync 后才
// 返回，attempts+1。去向会话已删的主/子队列信封顺手标
// dead 不投递（用户队列的孤儿通知保留）。无可 claim 返回
// false。消费者处理完须 MailboxAck，失败 MailboxRelease；
// 崩溃未 ack 的 claimed 启动对账回收回 pending 重投
// （at-least-once，消费方按 dedupeKey 幂等）。
func (a *App) MailboxClaimNext(botID int, queue string) (*MailboxEnvelope, bool) {
	for {
		pending := a.MailboxPending(botID, queue)
		if len(pending) == 0 {
			return nil, false
		}
		next := pending[0]
		if next.Queue != MailboxQueueUser && next.To.SessionID != 0 &&
			a.SessionByID(next.To.SessionID) == nil {
			a.MailboxDead(botID, next.ID, "session-deleted:去向会话已删")
			continue
		}
		a.mailboxMu.Lock()
		box := a.ensureMailboxLoadedLocked(botID)
		if box == nil {
			a.mailboxMu.Unlock()
			return nil, false
		}
		env := box.byID[next.ID]
		if env == nil || env.State != MailboxPending {
			a.mailboxMu.Unlock()
			continue // 并发已被 claim/dead，重新选
		}
		err := a.appendMailboxEventLocked(botID, box, mailboxEvent{
			Type: "claim", ID: next.ID, Owner: a.mailboxBootID()})
		if err != nil {
			a.mailboxMu.Unlock()
			log.Printf("信箱 claim 写入失败（不影响执行）: %v", err)
			return nil, false
		}
		cp := *box.byID[next.ID]
		a.mailboxMu.Unlock()
		return &cp, true
	}
}

// MailboxStats 返回单机器人信箱计数（背压丢弃明示）。
// 批 3 走增量计数 O(1)；acked/dead 为保留窗内计数，
// 压实/淘汰裁掉的过期终态不再计（与日志一致）。
func (a *App) MailboxStats(botID int) MailboxStats {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return MailboxStats{}
	}
	return MailboxStats{
		Pending: box.nPending, Claimed: box.nClaimed,
		Acked: box.nAcked, Dead: box.nDead,
		DroppedProgress: box.nDropped, Corrupt: box.corrupt,
	}
}

// mailboxWakeCounts 是单机器人 wake 脏标记计数快照
// （批 3）：帧 wake 先看计数，无待消费零扫描直接返回。
type mailboxWakeCounts struct {
	child      int
	sessionSys int
	wakeNote   int
	wait       int
	queued     int // 全部会话 pending/claimed Queued 总数
}

func (a *App) mailboxWakeCounts(botID int) mailboxWakeCounts {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return mailboxWakeCounts{}
	}
	c := mailboxWakeCounts{
		child: box.nChildPending, sessionSys: box.nSessionSysPending,
		wakeNote: box.nWakeNotePending, wait: box.nWaitPending,
	}
	for _, n := range box.queuedBySession {
		c.queued += n
	}
	return c
}

// mailboxPendingScan 只扫 pending 索引，返回命中信封副本
// （seq 序）。帧路径/消费者找 pending 一律走这里，不复制
// 历史。pred 为 nil 返回全部 pending。
func (a *App) mailboxPendingScan(botID int, pred func(*MailboxEnvelope) bool) []MailboxEnvelope {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil || box.nPending == 0 {
		return nil
	}
	var out []MailboxEnvelope
	for el := box.pending.Front(); el != nil; el = el.Next() {
		if env := box.byID[el.Value.(string)]; env != nil &&
			(pred == nil || pred(env)) {
			out = append(out, *env)
		}
	}
	return out
}

// mailboxActiveScan 扫 pending+claimed 索引，返回命中信封
// 副本（seq 序合并）。待发送队列读模型走这里。
func (a *App) mailboxActiveScan(botID int, pred func(*MailboxEnvelope) bool) []MailboxEnvelope {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil || box.nPending+box.nClaimed == 0 {
		return nil
	}
	var out []MailboxEnvelope
	for _, lst := range []*list.List{box.pending, box.claimed} {
		for el := lst.Front(); el != nil; el = el.Next() {
			if env := box.byID[el.Value.(string)]; env != nil &&
				(pred == nil || pred(env)) {
				out = append(out, *env)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// mailboxScanCopies 指针扫全部信封、只复制命中者（启动
// 对账/迁移/条目收尾等非帧路径用；帧路径走 pending 索引
// 与计数，不走这里）。
func (a *App) mailboxScanCopies(botID int, pred func(*MailboxEnvelope) bool) []MailboxEnvelope {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return nil
	}
	var out []MailboxEnvelope
	for _, id := range box.order {
		if env := box.byID[id]; env != nil && (pred == nil || pred(env)) {
			out = append(out, *env)
		}
	}
	return out
}

// mailboxEnqueueQuiet 入队尽力而为版：信箱未激活/写失败只
// 记日志返回 nil，旧投影路径照常（不硬闸不停轮）。返回
// 信封副本与是否去重命中。
func (a *App) mailboxEnqueueQuiet(env MailboxEnvelope) (*MailboxEnvelope, bool) {
	got, deduped, err := a.MailboxEnqueue(env)
	if err != nil {
		if a != nil && a.mailboxLive {
			log.Printf("信箱入队失败，退化旧投影（不影响执行）: %v", err)
		}
		return nil, false
	}
	return got, deduped
}

// mailboxTransitionMany 批量状态迁移：多条事件一次 write+
// fsync（消费轮 ack 一批条目时不逐条 fsync 卡 UI 线程）。
// 幂等口径同 mailboxTransition，返回实际迁移条数。
func (a *App) mailboxTransitionMany(botID int, ids []string, typ, note string) int {
	specs := make([]mailboxEvent, 0, len(ids))
	for _, id := range ids {
		specs = append(specs, mailboxEvent{Type: typ, ID: id, Note: note})
	}
	return a.mailboxTransitionBatch(botID, specs)
}

// mailboxClaimByID claim 指定信封（批 2 发送消费者：信封
// 已由发送点入队，消费者认领这一条而非队列下一条——批 3
// 串行消费者改走 MailboxClaimNext 时口径一致）。pending
// 才 claim 成功，attempts+1；已被 claim/dead/ack 返回
// false，消费者不得重复投递。
func (a *App) mailboxClaimByID(botID int, id string) bool {
	if botID <= 0 || id == "" {
		return false
	}
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return false
	}
	env := box.byID[id]
	if env == nil || env.State != MailboxPending {
		return false
	}
	if err := a.appendMailboxEventLocked(botID, box, mailboxEvent{
		Type: "claim", ID: id, Owner: a.mailboxBootID(),
		Note: "已排入·消费者已认领"}); err != nil {
		log.Printf("信箱 claim 写入失败（不影响执行）: %v", err)
		return false
	}
	return true
}

// mailboxSetRoute 更新信封 RouteNote 与投影气泡去向（批 2
// 状态迁移：已排入→已送达→已读随 route 事件 append，
// 气泡标记同步）。recRoute 为空时只更新 RouteNote。
func (a *App) mailboxSetRoute(botID int, id, routeNote, recRoute string) bool {
	if botID <= 0 || id == "" {
		return false
	}
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil || box.byID[id] == nil {
		return false
	}
	// route 是展示去向,延后 fsync 合并(批4,见 syncDirty
	// 口径);紧随其后的 ack/dead 同步 fsync 会顺带覆盖。
	if err := a.appendMailboxEventsLocked(botID, box, []mailboxEvent{
		{Type: "route", ID: id, Note: routeNote, Route: recRoute}}, false); err != nil {
		log.Printf("信箱去向更新写入失败（不影响执行）: %v", err)
		return false
	}
	return true
}

// mailboxRouteBatch 批量 route 更新:一次 write + 延后
// fsync(批4;轮次收尾多条气泡标已读不再逐条写盘)。
// specs 只取 ID/Note/Route。返回实际写入条数。
func (a *App) mailboxRouteBatch(botID int, specs []mailboxEvent) int {
	if botID <= 0 || len(specs) == 0 {
		return 0
	}
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return 0
	}
	var evs []mailboxEvent
	for _, spec := range specs {
		if box.byID[spec.ID] == nil {
			continue
		}
		spec.Type = "route"
		evs = append(evs, spec)
	}
	if len(evs) == 0 {
		return 0
	}
	if err := a.appendMailboxEventsLocked(botID, box, evs, false); err != nil {
		log.Printf("信箱去向批量更新失败（不影响执行）: %v", err)
		return 0
	}
	return len(evs)
}

// mailboxEnvelopeByID 按 id 查信封副本（队列条重试/撤回定位）。
func (a *App) mailboxEnvelopeByID(botID int, id string) *MailboxEnvelope {
	if botID <= 0 || id == "" {
		return nil
	}
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return nil
	}
	if env := box.byID[id]; env != nil {
		cp := *env
		return &cp
	}
	return nil
}

// mailboxEnvelopes 返回某机器人全部信封副本（日志序；只
// 读快照不改状态）。批 3 后只供启动对账/测试用，帧路径
// 一律走 pending 索引与增量计数，不复制历史。
func (a *App) mailboxEnvelopes(botID int) []MailboxEnvelope {
	return a.mailboxScanCopies(botID, nil)
}
