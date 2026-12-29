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
	TaskID         int      `json:"taskId,omitempty"`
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
type mailboxBox struct {
	loaded   bool
	seq      int64
	order    []string
	byID     map[string]*MailboxEnvelope
	byDedupe map[string]string
	corrupt  int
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
		box = &mailboxBox{byID: map[string]*MailboxEnvelope{}, byDedupe: map[string]string{}}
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
	f, err := os.Open(path)
	if err != nil {
		return box
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			lines = append(lines, line)
		}
	}
	for i, line := range lines {
		var ev mailboxEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil || ev.Type == "" {
			if i == len(lines)-1 {
				continue // 半行尾巴：写入中被杀，忽略
			}
			box.corrupt++
			continue
		}
		if ev.Seq > box.seq {
			box.seq = ev.Seq
		}
		applyMailboxEvent(box, ev)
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
	case "claim", "ack", "release", "dead", "route", "retire", "queue", "bind":
		env := box.byID[ev.ID]
		if env == nil {
			return
		}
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
	}
}

// appendMailboxEventLocked 追加一条事件并 fsync，成功后才
// 折进内存状态。入队 fsync 才算受理：写失败返回错误，内存
// 不留假受理。调用方持 mailboxMu。
func (a *App) appendMailboxEventLocked(botID int, box *mailboxBox, ev mailboxEvent) error {
	if !a.mailboxLive {
		// 内存信箱（未 restore）：只折内存状态不落盘。
		if ev.TS.IsZero() {
			ev.TS = a.now()
		}
		ev.Seq = box.seq + 1
		box.seq = ev.Seq
		applyMailboxEvent(box, ev)
		return nil
	}
	path := a.MailboxPath(botID)
	if path == "" {
		return fmt.Errorf("信箱家目录不可用")
	}
	if ev.TS.IsZero() {
		ev.TS = a.now()
	}
	ev.Seq = box.seq + 1
	data, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	_, statErr := os.Stat(path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	_ = f.Close()
	if os.IsNotExist(statErr) {
		syncDirBestEffort(filepath.Dir(path))
	}
	box.seq = ev.Seq
	applyMailboxEvent(box, ev)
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
	if err := a.appendMailboxEventLocked(env.BotID, box,
		mailboxEvent{Type: "enqueue", ID: env.ID, Env: &stored, TS: now}); err != nil {
		return nil, false, err
	}
	// coalesce：同队列同 coalesceKey 的旧 pending 进度只留最新。
	if env.CoalesceKey != "" {
		for _, id := range box.order {
			old := box.byID[id]
			if old != nil && old.ID != env.ID && old.State == MailboxPending &&
				old.Queue == env.Queue && old.CoalesceKey == env.CoalesceKey {
				_ = a.appendMailboxEventLocked(env.BotID, box, mailboxEvent{
					Type: "dead", ID: old.ID, Note: "coalesced:进度只留最新"})
			}
		}
	}
	a.mailboxBackpressureLocked(env.BotID, box)
	cp := *box.byID[env.ID]
	return &cp, false, nil
}

// mailboxBackpressureLocked 把 pending 进度压回上限：丢最旧
// 进度（dead/backpressure）计数明示。用户/完成/失败/需拍
// 板不在进度集，永不丢。调用方持 mailboxMu。
func (a *App) mailboxBackpressureLocked(botID int, box *mailboxBox) {
	for {
		pending := 0
		var oldest *MailboxEnvelope
		for _, id := range box.order {
			env := box.byID[id]
			if env != nil && env.State == MailboxPending && mailboxIsProgress(env) {
				pending++
				if oldest == nil {
					oldest = env
				}
			}
		}
		if pending <= mailboxProgressCap || oldest == nil {
			return
		}
		if err := a.appendMailboxEventLocked(botID, box, mailboxEvent{
			Type: "dead", ID: oldest.ID, Note: "backpressure:进度超限丢最旧"}); err != nil {
			return
		}
	}
}

// mailboxTransition 追加一条状态迁移事件（ack/dead/route/
// retire/release）。信封不存在/已 dead/已 acked（route/retire
// 除外）时空操作返回 false——迁移幂等，迟到回调不复活。
func (a *App) mailboxTransition(botID int, id, typ, note string) bool {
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
	if env == nil {
		return false
	}
	switch typ {
	case "ack", "dead":
		if env.State == MailboxAcked || env.State == MailboxDead {
			return false
		}
	case "release":
		if env.State != MailboxClaimed {
			return false
		}
	case "retire":
		if env.Retired {
			return false
		}
	}
	if err := a.appendMailboxEventLocked(botID, box,
		mailboxEvent{Type: typ, ID: id, Note: note}); err != nil {
		log.Printf("信箱状态迁移写入失败（不影响执行）: %v", err)
		return false
	}
	return true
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
	var out []MailboxEnvelope
	for _, id := range box.order {
		env := box.byID[id]
		if env != nil && env.State == MailboxPending &&
			(queue == "" || env.Queue == queue) {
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
func (a *App) MailboxStats(botID int) MailboxStats {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return MailboxStats{}
	}
	st := MailboxStats{Corrupt: box.corrupt}
	for _, id := range box.order {
		env := box.byID[id]
		if env == nil {
			continue
		}
		switch env.State {
		case MailboxPending:
			st.Pending++
		case MailboxClaimed:
			st.Claimed++
		case MailboxAcked:
			st.Acked++
		case MailboxDead:
			st.Dead++
			if strings.HasPrefix(env.DeadReason, "backpressure") ||
				strings.HasPrefix(env.DeadReason, "coalesced") {
				st.DroppedProgress++
			}
		}
	}
	return st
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
	if botID <= 0 || len(ids) == 0 {
		return 0
	}
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return 0
	}
	var evs []mailboxEvent
	now := a.now()
	for _, id := range ids {
		env := box.byID[id]
		if env == nil {
			continue
		}
		switch typ {
		case "ack", "dead":
			if env.State == MailboxAcked || env.State == MailboxDead {
				continue
			}
		case "release":
			if env.State != MailboxClaimed {
				continue
			}
		case "retire":
			if env.Retired {
				continue
			}
		}
		evs = append(evs, mailboxEvent{
			Seq: box.seq + int64(len(evs)) + 1, TS: now, Type: typ, ID: id, Note: note})
	}
	if len(evs) == 0 {
		return 0
	}
	if !a.mailboxLive {
		for _, ev := range evs {
			box.seq = ev.Seq
			applyMailboxEvent(box, ev)
		}
		return len(evs)
	}
	path := a.MailboxPath(botID)
	if path == "" {
		return 0
	}
	var buf []byte
	for _, ev := range evs {
		data, err := json.Marshal(ev)
		if err != nil {
			return 0
		}
		buf = append(buf, data...)
		buf = append(buf, '\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Printf("信箱批量迁移建目录失败（不影响执行）: %v", err)
		return 0
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("信箱批量迁移打开失败（不影响执行）: %v", err)
		return 0
	}
	if _, err := f.Write(buf); err != nil {
		_ = f.Close()
		log.Printf("信箱批量迁移写入失败（不影响执行）: %v", err)
		return 0
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		log.Printf("信箱批量迁移 fsync 失败（不影响执行）: %v", err)
		return 0
	}
	_ = f.Close()
	for _, ev := range evs {
		box.seq = ev.Seq
		applyMailboxEvent(box, ev)
	}
	return len(evs)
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
	if err := a.appendMailboxEventLocked(botID, box, mailboxEvent{
		Type: "route", ID: id, Note: routeNote, Route: recRoute}); err != nil {
		log.Printf("信箱去向更新写入失败（不影响执行）: %v", err)
		return false
	}
	return true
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

// mailboxEnvelopes 返回某机器人全部信封副本（日志序，队列
// 条分类计数/明细用；只读快照不改状态）。
func (a *App) mailboxEnvelopes(botID int) []MailboxEnvelope {
	a.mailboxMu.Lock()
	defer a.mailboxMu.Unlock()
	box := a.ensureMailboxLoadedLocked(botID)
	if box == nil {
		return nil
	}
	out := make([]MailboxEnvelope, 0, len(box.order))
	for _, id := range box.order {
		if env := box.byID[id]; env != nil {
			out = append(out, *env)
		}
	}
	return out
}
