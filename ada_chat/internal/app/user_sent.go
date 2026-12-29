package app

// 用户发送记录(紧急 bug:后续发送的消息在主对话区不显示):
// 插话注入当前轮/steer 子代理/续聊子会话/排队这四条去向
// 成功后都不落 RoleUser 消息——主对话区没有气泡,用户以为
// 消息被吞。修法不用「在 streaming assistant 后追加
// RoleUser 消息」(会破坏 Session.Running 只认最后一条、
// 收尾与 continueSuperseded 语义),而是持久化发送记录:
// 每条用户发送成功受理即落一条 UserSentRecord,UI 快照按
// AnchorTurnID 把它投影成带去向标记的用户行(见
// ui/chat_retained.go transcriptSnapshotOf)。记录只做展示
// 与去向明示,不进模型上下文、不参与轮次语义;排队记录在
// 排空变真气泡/撤回/停止清队列时删除防双份,改道插话时
// 更新去向保留气泡。系统 enqueue(bus/定时/deliverContext
// 等 s.enqueue 直调)不产生记录,只有用户入口产生。
//
// 批 1 起本记录是统一信箱信封的投影视图；批 2 起全部
// 发送入口统一入队先行（mailbox_send.go submitUserSend）：
// 入队 fsync→投影本记录（已排入气泡）→消费者 claim 投递，
// routeNote 已排入→已送达→已读与本记录 Route 同步；排队
// 中=信封 pending,排空/改道注入=ack,撤回/停止清队列=
// dead,投递失败=dead 气泡保留可重试/改道。信箱未激活时
// 退化投影+直投,气泡与去向行为不变。旧 recordUserSent
// 发送后落记录路径已整删（无调用）。

import "time"

// UserSentRecord 是用户一条已受理发送的展示记录。Route 是
// 去向标记文案(已插话当前轮/发给子代理「x」·已送达/
// 排队中…),气泡时间行旁展示;AnchorTurnID 是投影锚点
// (气泡排在该消息行之后),0 表示附尾部。
type UserSentRecord struct {
	ID           int       `json:"id"`
	Text         string    `json:"text"`
	At           time.Time `json:"at"`
	AnchorTurnID int       `json:"anchorTurnId,omitempty"`
	Route        string    `json:"route,omitempty"`
	// MailboxID 指回统一信箱信封（批 1）：本记录是信封的
	// 投影视图，排空/撤回/改道同步迁移信封状态；旧数据
	// 为空。BotID 是信封所在机器人（会话归属可能已变时
	// 仍能定位信箱），旧数据为 0 时用会话 BotID。
	MailboxID string `json:"mailboxId,omitempty"`
	BotID     int    `json:"botId,omitempty"`
}

// removeUserSent 删除一条发送记录(排空变真气泡/撤回/停止
// 清队列);id 为 0(系统排队)或不存在时空操作。只删投影,
// 信封迁移由 App 版 removeUserSentAs 负责;无 App 上下文
// 的旧调用点保持原行为。
func (s *Session) removeUserSent(id int) {
	if s == nil || id == 0 {
		return
	}
	for i := range s.UserSent {
		if s.UserSent[i].ID == id {
			s.UserSent = append(s.UserSent[:i], s.UserSent[i+1:]...)
			return
		}
	}
}

// removeUserSentAs 删投影记录并迁移信封:排空送达 ack,
// 撤回/清队列 dead。typ: ack|dead。
func (a *App) removeUserSentAs(s *Session, id int, typ, note string) {
	if s == nil || id == 0 {
		return
	}
	for _, rec := range s.UserSent {
		if rec.ID == id && rec.MailboxID != "" {
			botID := rec.BotID
			if botID == 0 {
				botID = s.BotID
			}
			a.mailboxTransition(botID, rec.MailboxID, typ, note)
			break
		}
	}
	s.removeUserSent(id)
}

// updateUserSentRoute 改一条记录的去向与锚点(排队改道
// 插话注入当前轮:气泡保留,标记从「排队中」变已注入)。
func (s *Session) updateUserSentRoute(id, anchorTurnID int, route string) {
	if s == nil || id == 0 {
		return
	}
	for i := range s.UserSent {
		if s.UserSent[i].ID == id {
			s.UserSent[i].Route = route
			if anchorTurnID != 0 {
				s.UserSent[i].AnchorTurnID = anchorTurnID
			}
			return
		}
	}
}

// updateUserSentRouteAck 改道已送达版:投影去向更新 + 信封
// route 事件留痕并 ack(排队改道注入当前轮)。
func (a *App) updateUserSentRouteAck(s *Session, id, anchorTurnID int, route string) {
	if s == nil || id == 0 {
		return
	}
	for _, rec := range s.UserSent {
		if rec.ID == id && rec.MailboxID != "" {
			botID := rec.BotID
			if botID == 0 {
				botID = s.BotID
			}
			a.mailboxSetRoute(botID, rec.MailboxID, "已送达·"+route, route)
			a.mailboxTransition(botID, rec.MailboxID, "ack", "已送达·"+route)
			break
		}
	}
	s.updateUserSentRoute(id, anchorTurnID, route)
}

// userSentAnchor 是无明确目标轮次时的锚点:当前生成轮优先,
// 否则最新一条消息(气泡附尾部);空会话为 0(附尾部)。
func userSentAnchor(s *Session) int {
	if s == nil {
		return 0
	}
	if turn := currentTurnID(s); turn != 0 {
		return turn
	}
	return lastTurnID(s)
}

// enqueueUser 是用户排队入口（批 2 统一入队）：组信封入
// 队+投影「排队中」气泡，消费者转排队子态与队列逐项对
// 齐(QueueSentIDs),排空/撤回时据此删记录。route 为空按
// 「排队中」；绑定等结果的排队带明示文案与 taskKey。
func (a *App) enqueueUser(s *Session, text, taskKey, route string) {
	a.submitUserSend(s, text, userSendIntent{
		kind: "queue", queueRoute: route, taskKey: taskKey})
}

// clearQueuedUserSent 是 App 版清队列:排队信封先 dead
// (停止=不要再继续,不复活重发),再删投影清队列。
func (a *App) clearQueuedUserSent(s *Session) {
	if s == nil {
		return
	}
	for _, id := range append([]int(nil), s.QueueSentIDs...) {
		a.removeUserSentAs(s, id, "dead", "stopped:停止生成清队列")
	}
	s.clearQueuedUserSent()
}

// clearQueuedUserSent 停止生成清队列时一并删排队记录并
// 清三队列对齐数组:队列没了,「排队中」气泡不能留着
// 冒充还会发送。非排队记录(插话/steer/续聊)保留。
func (s *Session) clearQueuedUserSent() {
	if s == nil {
		return
	}
	for _, id := range s.QueueSentIDs {
		s.removeUserSent(id)
	}
	s.Queue = nil
	s.QueueTags = nil
	s.QueueTaskIDs = nil
	s.QueueSentIDs = nil
}
