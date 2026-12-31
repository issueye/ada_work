// wake.go 是「等待唤醒 / 主动唤醒」的宿主侧订阅与投递。
//
// 场景:机器人 A 用 bot_send 把任务交给 B 并登记等待,自己的这一轮就结束了;
// B 完成一轮(或主动调 bot_wake)时,宿主把结果作为一条唤醒消息送回 A 的会话,
// A 因此继续一轮。
//
// 批 5 收尾:等待改信箱订阅式等待——登记就是一封落在发起
// 方机器人信箱的 bot.wait 信封(目标机器人/会话/轮次在
// To,期限在 Payload.ExpiresAt),旧 BotWait 内存登记表整
// 删,BotWait 类型只剩信封投影视图。目标轮次完成时
// notifyWaiters 扫描各机器人信箱的 pending bot.wait 信
// 封,claim+ack 后把结果作为系统信封送回发起方(注入/
// 排队/开新一轮走 mailbox_queue.go 消费者);重启不失——
// 等待信封在盘上,目标重启后完成的那一轮照样唤醒,超时
// sweep 同样认信封期限。
package app

import (
	"fmt"
	"strings"
	"time"
)

const (
	// WaitTTL 是一次等待的最长期限;超时会给发起方投递一条「等待超时」唤醒,
	// 让它自己决定重试还是放弃,而不是永远显示「等待唤醒」。
	WaitTTL = 30 * time.Minute
	// MaxWaitsPerBot 限制单个机器人同时挂起的等待数,防止一次循环里登记出无限等待。
	MaxWaitsPerBot = 5
	// MaxWaitsTotal 是整个工作台的上限。
	MaxWaitsTotal = 50
	// MaxWakeRunes 是一条唤醒消息的正文上限(含 B 的回复摘要)。
	MaxWakeRunes = 4000
)

// BotWait 是一次「等待唤醒」的投影视图:A 在等 B 的某个
// 会话完成。真相是发起方信箱的 bot.wait 信封(EnvID),
// 本结构只做界面/调用方读模型。
//
// ToSessionID 为 0 表示「B 的任意一轮完成都算」;!=0 时只认 bot_send 实际发到的会话。
type BotWait struct {
	ID            int    `json:"id"`
	EnvID         string `json:"envId,omitempty"`
	FromBotID     int    `json:"fromBotId"`
	FromSessionID int    `json:"fromSessionId"`
	ToBotID       int    `json:"toBotId"`
	ToSessionID   int    `json:"toSessionId,omitempty"`
	// ToTurn 是目标机器人的哪一轮完成后唤醒;0 表示还没绑定
	// (排队消息在真正发出时由 drainQueue 绑定,bind 事件落信封)。
	ToTurn    int       `json:"toTurn,omitempty"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// botWaitOf 把 bot.wait 信封投影成 BotWait 视图。
func botWaitOf(env MailboxEnvelope) BotWait {
	return BotWait{
		ID: int(env.Seq), EnvID: env.ID,
		FromBotID: env.From.BotID, FromSessionID: env.From.SessionID,
		ToBotID: env.To.BotID, ToSessionID: env.To.SessionID,
		ToTurn: env.To.Turn, Note: env.Payload.Text,
		CreatedAt: env.CreatedAt, ExpiresAt: env.Payload.ExpiresAt,
	}
}

// allWaits 返回全部 pending bot.wait 信封投影(扫各机器
// 人信箱 pending 索引;等待信封落在发起方信箱)。批 3:
// 无等待计数为零的机器人零扫描。
func (a *App) allWaits() []BotWait {
	var out []BotWait
	for _, b := range a.Bots {
		if b == nil || a.mailboxWakeCounts(b.ID).wait == 0 {
			continue
		}
		for _, env := range a.mailboxPendingScan(b.ID, func(env *MailboxEnvelope) bool {
			return env.Kind == MailboxBotWait
		}) {
			out = append(out, botWaitOf(env))
		}
	}
	return out
}

// WakeResult 是一次主动唤醒的结果。
type WakeResult struct {
	To        BotOpsInfo `json:"to"`
	SessionID int        `json:"sessionId"`
	Queued    bool       `json:"queued"`
}

// AddWaiter 登记一次等待:组 bot.wait 信封入发起方信箱
// (fsync 受理,重启不失)。它只在 UI 线程调用(由 RPC 反
// 向请求经 OnUI 投递)。toTurn 为 0 时表示目标会话里还没
// 开始这一轮(排队消息),由 drainQueue 之后再绑定。
func (a *App) AddWaiter(fromBotID, fromSessionID, toBotID, toSessionID, toTurn int, note string) (BotWait, error) {
	from, to := a.BotByID(fromBotID), a.BotByID(toBotID)
	if from == nil || to == nil {
		return BotWait{}, fmt.Errorf("发起方或目标机器人不存在")
	}
	if from.ID == to.ID {
		return BotWait{}, fmt.Errorf("不能等待自己")
	}
	fs := a.SessionByID(fromSessionID)
	if fs == nil || fs.BotID != from.ID {
		return BotWait{}, fmt.Errorf("发起方会话不存在或不属于该机器人")
	}
	if toSessionID != 0 {
		ts := a.SessionByID(toSessionID)
		if ts == nil || ts.BotID != to.ID {
			return BotWait{}, fmt.Errorf("目标会话不存在或不属于该机器人")
		}
	}
	waits := a.allWaits()
	// 直接互等会死锁:两边都在等对方完成,谁也不会先动。
	for _, w := range waits {
		if w.FromBotID == to.ID && w.ToBotID == from.ID {
			return BotWait{}, fmt.Errorf("%s 正在等待你,互相等待会死锁", to.Name)
		}
	}
	// 同一条发起会话对同一个目标会话只登记一次,避免 B 每完成一轮就唤醒 A 一遍。
	for _, w := range waits {
		if w.FromSessionID == fromSessionID && w.ToBotID == to.ID && w.ToSessionID == toSessionID {
			return BotWait{}, fmt.Errorf("已经在等待 %s 完成", to.Name)
		}
	}
	fromWaits := 0
	for _, w := range waits {
		if w.FromBotID == from.ID {
			fromWaits++
		}
	}
	if fromWaits >= MaxWaitsPerBot {
		return BotWait{}, fmt.Errorf("等待数已达上限 %d,先处理已有的等待", MaxWaitsPerBot)
	}
	if len(waits) >= MaxWaitsTotal {
		return BotWait{}, fmt.Errorf("工作台的等待数已达上限 %d", MaxWaitsTotal)
	}
	now := a.now()
	env, deduped, err := a.MailboxEnqueue(MailboxEnvelope{
		BotID: from.ID, Kind: MailboxBotWait, Queue: MailboxQueueMain,
		From:   MailboxParty{Kind: "main", BotID: from.ID, SessionID: fromSessionID},
		To:     MailboxParty{Kind: "main", BotID: to.ID, SessionID: toSessionID, Turn: toTurn},
		Coords: MailboxCoords{SessionID: fromSessionID},
		Payload: MailboxPayload{
			Text: strings.TrimSpace(note), Title: to.Name,
			ExpiresAt: now.Add(WaitTTL),
		},
		RouteNote: "等待唤醒·等「" + to.Name + "」完成",
	})
	if err != nil || env == nil || deduped {
		return BotWait{}, fmt.Errorf("等待登记入信箱失败: %v", err)
	}
	return botWaitOf(*env), nil
}

// WaitersFor 返回某个机器人作为发起方的等待;界面据此显
// 示「等待唤醒」。批 3:只扫本机器人 pending 索引(侧栏
// 每机器人行调用,不再 O(机器人×全部信封)),无等待计数
// 为零直接返回。
func (a *App) WaitersFor(botID int) []BotWait {
	if a.mailboxWakeCounts(botID).wait == 0 {
		return nil
	}
	var out []BotWait
	now := a.now()
	for _, env := range a.mailboxPendingScan(botID, func(env *MailboxEnvelope) bool {
		return env.Kind == MailboxBotWait
	}) {
		if w := botWaitOf(env); w.FromBotID == botID && !now.After(w.ExpiresAt) {
			out = append(out, w)
		}
	}
	return out
}

// WaitingNames 返回某个机器人正在等待的目标名字;没有等待时返回空切片。
func (a *App) WaitingNames(botID int) []string {
	waits := a.WaitersFor(botID)
	if len(waits) == 0 {
		return nil
	}
	out := make([]string, 0, len(waits))
	for _, w := range waits {
		name := "机器人"
		if b := a.BotByID(w.ToBotID); b != nil {
			name = b.Name
		}
		out = append(out, name)
	}
	return out
}

// DropWaitersForBot 作废与某个机器人相关(发起或目标)的
// 全部等待信封(dead,不唤醒)。
func (a *App) DropWaitersForBot(botID int) {
	for _, w := range a.allWaits() {
		if w.FromBotID == botID || w.ToBotID == botID {
			a.mailboxTransition(w.FromBotID, w.EnvID, "dead", "bot-deleted:机器人已删,等待作废")
		}
	}
}

// dropWaitersForSession 作废与某条会话相关(发起或目标)
// 的全部等待信封。
func (a *App) dropWaitersForSession(sessionID int) {
	for _, w := range a.allWaits() {
		if w.FromSessionID == sessionID || w.ToSessionID == sessionID {
			a.mailboxTransition(w.FromBotID, w.EnvID, "dead", "session-deleted:会话已删/归档,等待作废")
		}
	}
}

// notifyWaiters 在目标机器人某一轮完成(成功或失败)时唤
// 醒等待方:扫描 pending bot.wait 信封,claim+ack 后把结
// 果作为系统信封送回发起方。summary 是这一轮的结果摘
// 要;失败时由调用方传入错误原因。只匹配「等待的正是这
// 一轮」的登记:排队消息在真正开始时才绑定轮次,不会因
// 为目标会话里别的轮次结束就提前唤醒。ack 在投递前落
// 定:崩溃在 ack 后、唤醒信封入队前由唤醒信封自身缺失
// 兜底不了——故先入队唤醒信封再 ack 等待信封,两封都
// 在盘上不丢不重报(重复 notify 时等待信封已 ack 不再
// 匹配)。
func (a *App) notifyWaiters(toBotID, sessionID, turn int, summary string) {
	if turn == 0 {
		return
	}
	var wakes []BotWait
	for _, w := range a.allWaits() {
		if w.ToBotID == toBotID && w.ToTurn == turn {
			wakes = append(wakes, w)
		}
	}
	if len(wakes) == 0 {
		return
	}
	name := "机器人"
	if b := a.BotByID(toBotID); b != nil {
		name = b.Name
	}
	body := Clip(strings.TrimSpace(summary), 2000)
	if body == "" {
		body = "这一轮已经结束。"
	}
	for _, w := range wakes {
		a.deliverWake(w, "【"+name+" 已完成】"+body)
		a.mailboxTransition(w.FromBotID, w.EnvID, "ack", "已送达·目标轮次已完成,已唤醒发起方")
	}
}

// wakeIfTurnFinished 处理「绑定等待时这一轮其实已经结束」:发送当场失败(进程没起来、
// 没有引擎)时,通知可能早于绑定到达;绑定后补一次唤醒,避免等到 TTL 超时。
func (a *App) wakeIfTurnFinished(botID int, s *Session, turn int) {
	if turn == 0 || s == nil {
		return
	}
	m, _ := a.botTurn(botID, turn)
	if m == nil || m.Streaming {
		return
	}
	a.notifyWaiters(botID, s.ID, turn, m.Text)
}

// bindWaitTurn 把一条等待信封绑定到目标真正开始的那一
// 轮(bind 事件 append 落信封,重启后绑定仍在);排队消
// 息出队时调用。
func (a *App) bindWaitTurn(waitEnvID string, turn int) {
	if waitEnvID == "" || turn == 0 {
		return
	}
	for _, w := range a.allWaits() {
		if w.EnvID != waitEnvID {
			continue
		}
		a.mailboxMu.Lock()
		box := a.ensureMailboxLoadedLocked(w.FromBotID)
		if box != nil && box.byID[waitEnvID] != nil {
			_ = a.appendMailboxEventLocked(w.FromBotID, box, mailboxEvent{
				Type: "bind", ID: waitEnvID, Turn: turn})
		}
		a.mailboxMu.Unlock()
		return
	}
}

// lastTurnID 返回会话最后一条消息的 id;sendText 之后它就是这一轮的 turn id。
func lastTurnID(s *Session) int {
	if s == nil || len(s.Messages) == 0 {
		return 0
	}
	return s.Messages[len(s.Messages)-1].ID
}

// deliverWake 把一条唤醒消息送回等待方。发起方会话已删除/归档时直接丢弃。
func (a *App) deliverWake(w BotWait, text string) {
	s := a.SessionByID(w.FromSessionID)
	if s == nil || s.Archived {
		return
	}
	a.wakeSession(s, text)
}

// wakeSession 把一条「机器人完成通知」送进会话:组系统信
// 封入信箱,消费者注入优先——**这正是等待方要的语义**。
// 发起方 bot_wake/bot_send 后通常还停在这一轮里等结果,
// 注入让它下一步就能读到;注入不可用忙则排队、闲则开新
// 一轮(旧 deliverContext 直投整删,全走信封 claim/ack)。
func (a *App) wakeSession(s *Session, text string) {
	if s == nil {
		return
	}
	a.deliverSessionMessage(s, sessionMessage{
		kind: MailboxSystemNotice, legacy: "context",
		text: text, source: "机器人结果",
	})
	if s.ID != a.ActiveID {
		s.Unread++
		a.persist()
	}
}

// WakeBot 是「主动唤醒」:某个机器人(通常经 bot_wake)直接把消息送进另一个机器人的会话
// 并开始一轮。targetSessionID 为 0 时用目标最近一条未归档会话;没有就新建一条。
func (a *App) WakeBot(fromBotID int, ref string, targetSessionID int, text string) (WakeResult, error) {
	from := a.BotByID(fromBotID)
	if from == nil {
		return WakeResult{}, fmt.Errorf("发起方机器人不存在")
	}
	to, err := a.ResolveBot(ref)
	if err != nil {
		return WakeResult{}, err
	}
	if to.ID == from.ID {
		return WakeResult{}, fmt.Errorf("不能唤醒自己")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		text = "请继续处理之前的任务。"
	}
	if len([]rune(text)) > MaxWakeRunes {
		return WakeResult{}, fmt.Errorf("唤醒内容超过 %d 字符", MaxWakeRunes)
	}
	var s *Session
	if targetSessionID != 0 {
		s = a.SessionByID(targetSessionID)
		if s == nil || s.BotID != to.ID {
			return WakeResult{}, fmt.Errorf("会话 #%d 不属于 %s", targetSessionID, to.Name)
		}
		if s.Archived {
			return WakeResult{}, fmt.Errorf("会话 #%d 已归档", targetSessionID)
		}
	} else {
		s = a.latestChatSession(to.ID)
	}
	if s == nil {
		s = &Session{
			ID: a.id(), Title: "唤醒·" + from.Name, BotID: to.ID, Updated: a.now(),
			Preview: "来自 " + from.Name + " 的唤醒",
		}
		a.assignNewSessionKind(s)
		a.assignNewSessionKind(s)
		a.Sessions = append([]*Session{s}, a.Sessions...)
	}
	queued := s.Running()
	a.wakeSession(s, "【"+from.Name+" 唤醒】"+text)
	return WakeResult{To: botOpsInfo(a, to, false), SessionID: s.ID, Queued: queued}, nil
}

// sweepWaiters 给超时的等待信封收尾:唤醒发起方说明超时,
// 然后 ack 等待信封。它由定时任务循环每 20 秒调用一次;
// 过期判断认信封 Payload.ExpiresAt,重启后同样生效。
func (a *App) sweepWaiters(now time.Time) {
	var expired []BotWait
	for _, w := range a.allWaits() {
		if now.After(w.ExpiresAt) {
			expired = append(expired, w)
		}
	}
	for _, w := range expired {
		name := "机器人"
		if b := a.BotByID(w.ToBotID); b != nil {
			name = b.Name
		}
		a.deliverWake(w, "【等待唤醒超时】"+name+" 在 "+WaitTTL.String()+" 内没有完成,请决定是否重试。")
		a.mailboxTransition(w.FromBotID, w.EnvID, "ack", "已送达·等待超时,已唤醒发起方")
	}
}
