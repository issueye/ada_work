// wake.go 是「等待唤醒 / 主动唤醒」的宿主侧登记与投递。
//
// 场景:机器人 A 用 bot_send 把任务交给 B 并登记等待,自己的这一轮就结束了;
// B 完成一轮(或主动调 bot_wake)时,宿主把结果作为一条唤醒消息送回 A 的会话,
// A 因此继续一轮。登记只存在内存里:宿主重启后机器人本来就要重新启动,
// 旧的等待没有意义,不落盘。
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

// BotWait 是一次「等待唤醒」登记:A 在等 B 的某个会话完成。
//
// ToSessionID 为 0 表示「B 的任意一轮完成都算」;!=0 时只认 bot_send 实际发到的会话。
type BotWait struct {
	ID            int `json:"id"`
	FromBotID     int `json:"fromBotId"`
	FromSessionID int `json:"fromSessionId"`
	ToBotID       int `json:"toBotId"`
	ToSessionID   int `json:"toSessionId,omitempty"`
	// ToTurn 是目标机器人的哪一轮完成后唤醒;0 表示还没绑定
	// (排队消息在真正发出时由 drainQueue 绑定)。
	ToTurn    int       `json:"toTurn,omitempty"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// WakeResult 是一次主动唤醒的结果。
type WakeResult struct {
	To        BotOpsInfo `json:"to"`
	SessionID int        `json:"sessionId"`
	Queued    bool       `json:"queued"`
}

// AddWaiter 登记一次等待。它只在 UI 线程调用(由 RPC 反向请求经 OnUI 投递)。
// toTurn 为 0 时表示目标会话里还没开始这一轮(排队消息),由 drainQueue 之后再绑定。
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
	// 直接互等会死锁:两边都在等对方完成,谁也不会先动。
	for _, w := range a.Waiters {
		if w.FromBotID == to.ID && w.ToBotID == from.ID {
			return BotWait{}, fmt.Errorf("%s 正在等待你,互相等待会死锁", to.Name)
		}
	}
	// 同一条发起会话对同一个目标会话只登记一次,避免 B 每完成一轮就唤醒 A 一遍。
	for _, w := range a.Waiters {
		if w.FromSessionID == fromSessionID && w.ToBotID == to.ID && w.ToSessionID == toSessionID {
			return BotWait{}, fmt.Errorf("已经在等待 %s 完成", to.Name)
		}
	}
	fromWaits := 0
	for _, w := range a.Waiters {
		if w.FromBotID == from.ID {
			fromWaits++
		}
	}
	if fromWaits >= MaxWaitsPerBot {
		return BotWait{}, fmt.Errorf("等待数已达上限 %d,先处理已有的等待", MaxWaitsPerBot)
	}
	if len(a.Waiters) >= MaxWaitsTotal {
		return BotWait{}, fmt.Errorf("工作台的等待数已达上限 %d", MaxWaitsTotal)
	}
	now := a.now()
	a.nextWaitID++
	w := BotWait{
		ID: a.nextWaitID, FromBotID: from.ID, FromSessionID: fromSessionID,
		ToBotID: to.ID, ToSessionID: toSessionID, ToTurn: toTurn,
		Note: strings.TrimSpace(note), CreatedAt: now, ExpiresAt: now.Add(WaitTTL),
	}
	a.Waiters = append(a.Waiters, w)
	return w, nil
}

// WaitersFor 返回某个机器人作为发起方的等待;界面据此显示「等待唤醒」。
func (a *App) WaitersFor(botID int) []BotWait {
	out := make([]BotWait, 0, len(a.Waiters))
	now := a.now()
	for _, w := range a.Waiters {
		if w.FromBotID == botID && !now.After(w.ExpiresAt) {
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

// DropWaitersForBot 移除与某个机器人相关(发起或目标)的全部等待。
func (a *App) DropWaitersForBot(botID int) {
	kept := a.Waiters[:0]
	for _, w := range a.Waiters {
		if w.FromBotID == botID || w.ToBotID == botID {
			continue
		}
		kept = append(kept, w)
	}
	a.Waiters = kept
}

// dropWaitersForSession 移除与某条会话相关(发起或目标)的全部等待。
func (a *App) dropWaitersForSession(sessionID int) {
	kept := a.Waiters[:0]
	for _, w := range a.Waiters {
		if w.FromSessionID == sessionID || w.ToSessionID == sessionID {
			continue
		}
		kept = append(kept, w)
	}
	a.Waiters = kept
}

// notifyWaiters 在目标机器人某一轮完成(成功或失败)时唤醒等待方。
// summary 是这一轮的结果摘要;失败时由调用方传入错误原因。
// 只匹配「等待的正是这一轮」的登记:排队消息在真正开始时才绑定轮次,
// 不会因为目标会话里别的轮次结束就提前唤醒。
func (a *App) notifyWaiters(toBotID, sessionID, turn int, summary string) {
	if len(a.Waiters) == 0 || turn == 0 {
		return
	}
	kept := a.Waiters[:0]
	var wakes []BotWait
	for _, w := range a.Waiters {
		if w.ToBotID == toBotID && w.ToTurn == turn {
			wakes = append(wakes, w)
			continue
		}
		kept = append(kept, w)
	}
	a.Waiters = kept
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

// bindWaitTurn 把一条等待绑定到目标真正开始的那一轮;排队消息在出队时调用。
func (a *App) bindWaitTurn(waiterID, turn int) {
	if waiterID == 0 || turn == 0 {
		return
	}
	for i := range a.Waiters {
		if a.Waiters[i].ID == waiterID {
			a.Waiters[i].ToTurn = turn
			return
		}
	}
}

// enqueue 把一条消息放进待发送队列;tag>0 时记下这条消息对应的等待 id。
// 队列与标记必须逐项对齐:排在前面的消息先出队、先绑定。
func (s *Session) enqueue(text string, tag int) { s.enqueueBound(text, tag, "") }

// enqueueBound 同 enqueue,另带子任务绑定(批3 路由依赖结果):
// taskKey 非空时该条等对应子代理终态才可发送。系统排队
// 无用户发送记录(sentID=0),不产生主对话气泡。
func (s *Session) enqueueBound(text string, tag int, taskKey string) {
	s.enqueueBoundSent(text, tag, taskKey, 0)
}

// enqueueBoundSent 同 enqueueBound,另带用户发送记录 id
// (用户排队入口 enqueueUser 用):四队列逐项对齐,排空/
// 撤回/改道据 sentID 维护记录生命周期(见 user_sent.go)。
func (s *Session) enqueueBoundSent(text string, tag int, taskKey string, sentID int) {
	for len(s.QueueTags) < len(s.Queue) {
		s.QueueTags = append(s.QueueTags, 0)
	}
	for len(s.QueueTaskIDs) < len(s.Queue) {
		s.QueueTaskIDs = append(s.QueueTaskIDs, "")
	}
	for len(s.QueueSentIDs) < len(s.Queue) {
		s.QueueSentIDs = append(s.QueueSentIDs, 0)
	}
	s.Queue = append(s.Queue, text)
	s.QueueTags = append(s.QueueTags, tag)
	s.QueueTaskIDs = append(s.QueueTaskIDs, taskKey)
	s.QueueSentIDs = append(s.QueueSentIDs, sentID)
}

// dequeue 弹出队首与它的等待标记;标记缺失(旧状态/直接构造的测试)按 0 处理。
func (s *Session) dequeue() (string, int) {
	text, tag, _ := s.dequeueAt(0)
	return text, tag
}

// dequeueAt 弹出指定下标的排队消息与等待标记,四队列逐项
// 对齐移除;sentID 是用户发送记录 id(0=系统排队),调用方
// 据此删/改记录,本函数不碰记录本身。
func (s *Session) dequeueAt(index int) (string, int, int) {
	if index < 0 || index >= len(s.Queue) {
		return "", 0, 0
	}
	text := s.Queue[index]
	s.Queue = append(s.Queue[:index], s.Queue[index+1:]...)
	tag := 0
	if index < len(s.QueueTags) {
		tag = s.QueueTags[index]
		s.QueueTags = append(s.QueueTags[:index], s.QueueTags[index+1:]...)
	}
	if index < len(s.QueueTaskIDs) {
		s.QueueTaskIDs = append(s.QueueTaskIDs[:index], s.QueueTaskIDs[index+1:]...)
	}
	sentID := 0
	if index < len(s.QueueSentIDs) {
		sentID = s.QueueSentIDs[index]
		s.QueueSentIDs = append(s.QueueSentIDs[:index], s.QueueSentIDs[index+1:]...)
	}
	return text, tag, sentID
}

// queueSendableIndex 返回第一条可发送的排队下标:无绑定,或
// 绑定子任务已终态。依赖未完成的条目不阻塞其后独立消息。
func (s *Session) queueSendableIndex() int {
	for i := range s.Queue {
		key := ""
		if i < len(s.QueueTaskIDs) {
			key = s.QueueTaskIDs[i]
		}
		if key == "" || s.subagentTaskDone(key) {
			return i
		}
	}
	return -1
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

// wakeSession 把一条「机器人完成通知」送进会话。
//
// 走 deliverContext:回合还活着就注入——**这正是等待方要的语义**。
// 发起方 bot_wake/bot_send 后通常还停在这一轮里等结果,注入让它下一步就能读到;
// 早先只看 s.Running() 直接 enqueue,结果进了「待发送」,模型这一轮永远等不到,
// 用户还得手动点「插入」。
func (a *App) wakeSession(s *Session, text string) {
	if s == nil {
		return
	}
	a.deliverContext(s, text, "机器人结果")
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
		if s.TaskID != 0 {
			return WakeResult{}, fmt.Errorf("会话 #%d 是编排的托管任务会话，只读，不能唤醒", targetSessionID)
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

// sweepWaiters 给超时的等待收尾:唤醒发起方说明超时,然后删掉登记。
// 它由定时任务循环每 20 秒调用一次;过期判断在 UI 线程完成。
func (a *App) sweepWaiters(now time.Time) {
	if len(a.Waiters) == 0 {
		return
	}
	kept := a.Waiters[:0]
	var expired []BotWait
	for _, w := range a.Waiters {
		if now.After(w.ExpiresAt) {
			expired = append(expired, w)
			continue
		}
		kept = append(kept, w)
	}
	a.Waiters = kept
	name := "机器人"
	for _, w := range expired {
		if b := a.BotByID(w.ToBotID); b != nil {
			name = b.Name
		}
		a.deliverWake(w, "【等待唤醒超时】"+name+" 在 "+WaitTTL.String()+" 内没有完成,请决定是否重试。")
	}
}
