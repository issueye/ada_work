package app

// 后台任务收件箱与里程碑汇报（批 C）。
//
// 子任务（subagent / 编排任务）完成、失败、需拍板，以及计划确认、
// 关键产出、阻塞这些里程碑进入收件箱；普通工具流水不进。条目随
// state.json 持久化，按 Key 去重——同一任务/同一里程碑只通知一次，
// 已汇报的条目也保留去重记忆（上限内）。
//
// 汇报口径（主动通知的频率/权限/静默限制，明示）：
//   - 主会话空闲时，待汇报条目自动收敛成一条合并汇报消息落主会话；
//   - 主会话忙碌（生成中或有排队）时只攒不弹，空闲后合并成一条，
//     离开回来只看到这一条，不逐条打扰；
//   - 无新结果不通知：没有待汇报条目时不产生消息、不弹 toast；
//   - 可关闭（Prefs.InboxNotifyOff）：关闭后仍记录进收件箱，只是不
//     自动汇报/不弹 toast，用户自己打开收件箱看；
//   - 合并窗口（Prefs.InboxMergeMinutes）：两次合并汇报的最小间隔，
//     窗口内的新结果攒到窗口结束再合并成一条；0 表示不额外延迟，
//     只靠忙碌合并；
//   - 静默时段（Prefs.InboxQuiet，如 "22-8"）：时段内不自动汇报、
//     不弹 toast，条目攒着，时段结束后合并成一条；提问/审批弹窗
//     本身不受影响（那是等用户决定的门禁，不是主动通知）。
//
// 本轮汇报已覆盖的不重复通知：用户自己会话（主会话/旁聊）一轮结束
// 时，该轮产生的里程碑条目标记为已汇报（汇报卡已包含），不再往主
// 会话追加合并汇报；任务会话的条目归 leader 主会话，不被任务轮次
// 覆盖。需拍板条目在用户回答/审批后即移除，不留过期通知。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 里程碑种类。只报这六类，普通工具流水不进收件箱。
const (
	InboxPlan     = "plan"     // 计划确认
	InboxOutput   = "output"   // 关键产出
	InboxBlocked  = "blocked"  // 阻塞
	InboxDecision = "decision" // 需拍板（提问/审批等待）
	InboxDone     = "done"     // 子任务完成
	InboxFailed   = "failed"   // 子任务失败/取消/超时
	InboxBudget   = "budget"   // 本轮用量达预算分档 80/100/200%(软提醒不中断)
)

// InboxKindLabel 是里程碑种类的中文名，界面与合并汇报共用。
// 插件里程碑 kind 形如 plugin:<插件id>/<本地kind>，标签只报来源
// 插件——本地 kind 是插件自己的词表，宿主不翻译、不冒充宿主种类。
func InboxKindLabel(kind string) string {
	if id, _, ok := strings.Cut(strings.TrimPrefix(kind, "plugin:"), "/"); ok &&
		strings.HasPrefix(kind, "plugin:") && id != "" {
		return "插件 " + id
	}
	switch kind {
	case InboxPlan:
		return "计划确认"
	case InboxOutput:
		return "关键产出"
	case InboxBlocked:
		return "阻塞"
	case InboxDecision:
		return "需拍板"
	case InboxDone:
		return "完成"
	case InboxFailed:
		return "失败"
	case InboxBudget:
		return "成本"
	}
	return kind
}

// inboxCap 是收件箱保留上限；超出时先丢已汇报且已读的最旧条目。
const inboxCap = 200

// InboxEntry 是一条里程碑记录。BotID 是汇报归属机器人（合并汇报落
// 它的主会话；任务会话的条目归 leader）；SessionID/Turn/ToolID/
// ChildSessionID/TaskID 是定位信息，界面据此跳转会话、打开子会话
// 或任务板。Reported 表示已收敛汇报（或被本轮汇报覆盖）；
// ReportedAt 只记合并汇报时刻（合并窗口据此算），覆盖标记不填。
type InboxEntry struct {
	ID             int       `json:"id"`
	Key            string    `json:"key"`
	Kind           string    `json:"kind"`
	BotID          int       `json:"botId"`
	SessionID      int       `json:"sessionId,omitempty"`
	Turn           int       `json:"turn,omitempty"`
	TaskID         int       `json:"taskId,omitempty"`
	LeaderID       int       `json:"leaderId,omitempty"`
	ToolID         string    `json:"toolId,omitempty"`
	ChildSessionID string    `json:"childSessionId,omitempty"`
	Title          string    `json:"title"`
	Detail         string    `json:"detail,omitempty"`
	At             time.Time `json:"at"`
	Reported       bool      `json:"reported,omitempty"`
	ReportedAt     time.Time `json:"reportedAt,omitempty"`
	Read           bool      `json:"read,omitempty"`
	// MailboxID 指回统一信箱信封（批 1）：本条目是信封的
	// 投影视图，汇报/解决/过期/trim 同步迁移信封状态；
	// 旧数据为空，按 dedupeKey "inbox:"+Key 定位。
	MailboxID string `json:"mailboxId,omitempty"`
}

// InboxUnread 返回未读条目数（侧栏徽标）。已汇报不等于
// 已读:合并汇报落主会话时用户可能不在主会话、或在其它
// 整页上根本没看到,徽标必须留到用户真看到(打开收件箱、
// 打开主会话,或主会话对话页正在眼前)才清,不提前清提示。
func (a *App) InboxUnread() int {
	n := 0
	for _, e := range a.Inbox {
		if e != nil && !e.Read {
			n++
		}
	}
	return n
}

// MarkReportedInboxRead 把某机器人已汇报条目标记已读:只在
// 用户真看到合并汇报时调用(主会话对话页在眼前/打开主
// 会话)。待汇报条目不动——它们还没收敛成汇报,徽标继续
// 提示。有变化才落盘,返回是否改了。
func (a *App) MarkReportedInboxRead(botID int) bool {
	changed := false
	for _, e := range a.Inbox {
		if e != nil && e.BotID == botID && e.Reported && !e.Read {
			e.Read = true
			changed = true
		}
	}
	if changed {
		a.persist()
	}
	return changed
}

// InboxPending 返回待汇报条目数（忙碌/静默/关闭时攒着的）。
func (a *App) InboxPending() int {
	n := 0
	for _, e := range a.Inbox {
		if e != nil && !e.Reported {
			n++
		}
	}
	return n
}

// MarkInboxRead 把全部条目标记已读（打开收件箱时调用）；待汇报状态
// 不受影响，空闲后仍会收敛成一条合并汇报留主会话记录。
func (a *App) MarkInboxRead() {
	changed := false
	for _, e := range a.Inbox {
		if e != nil && !e.Read {
			e.Read = true
			changed = true
		}
	}
	if changed {
		a.persist()
	}
}

// recordInbox 记录一条里程碑；Key 已存在（同一任务/里程碑）时去重
// 返回 false，不重复通知。记录即落盘，重启不丢、去重记忆不丢。
// 它只记录不汇报，调用方在批量事件后统一 FlushInbox 合并。
func (a *App) recordInbox(e InboxEntry) bool {
	if e.Key == "" || e.Kind == "" {
		return false
	}
	for _, x := range a.Inbox {
		if x != nil && x.Key == e.Key {
			return false
		}
	}
	e.ID = a.id()
	if e.At.IsZero() {
		e.At = a.now()
	}
	e.Title = Clip(strings.TrimSpace(e.Title), 120)
	e.Detail = Clip(strings.TrimSpace(e.Detail), 300)
	// 先入统一信箱（fsync 受理）再投影条目（批 1）；信箱
	// 未激活/写失败退化旧路径，不阻断里程碑记录。
	e.MailboxID = a.mailboxForInboxEntry(&e)
	entry := e
	a.Inbox = append(a.Inbox, &entry)
	a.trimInbox()
	a.persist()
	return true
}

// trimInbox 把收件箱压回上限，按 inboxTrimTier 从低到高丢最旧
// 条目：插件条目先于宿主条目被丢，宿主待汇报的需拍板/阻塞
// 最后才丢——插件刷屏不能把宿主 decision/blocked 挤出收件箱。
func (a *App) trimInbox() {
	for len(a.Inbox) > inboxCap {
		idx, tier := -1, 1<<30
		for i, e := range a.Inbox {
			if e == nil {
				idx, tier = i, -1
				break
			}
			if t := inboxTrimTier(e); t < tier {
				idx, tier = i, t
			}
		}
		if idx < 0 {
			idx = 0
		}
		// 信封同步收尾（批 1）：已汇报的 retire 防重放复活，
		// 待汇报被挤掉的 dead 背压计数明示，不静默丢。
		if dropped := a.Inbox[idx]; dropped != nil {
			if dropped.Reported {
				a.mailboxDropInbox(dropped, "retire", "收件箱上限 trim")
			} else {
				a.mailboxDropInbox(dropped, "dead", "backpressure:收件箱上限 trim")
			}
		}
		a.Inbox = append(a.Inbox[:idx], a.Inbox[idx+1:]...)
	}
}

// inboxTrimTier 是 trim 丢弃优先级(越小越先丢):已汇报已读
// 最先(插件的先于宿主的,仍要保宿主
// 条目不被插件刷掉);插件条目整体先于宿主条目;宿主待汇报
// 需拍板/阻塞垫底。
func inboxTrimTier(e *InboxEntry) int {
	plugin := strings.HasPrefix(e.Kind, "plugin:")
	switch {
	case plugin && e.Reported && e.Read:
		return 0
	case e.Reported && e.Read:
		return 1
	case plugin && (e.Reported || e.Read):
		return 2
	case plugin:
		return 3
	case e.Reported || e.Read:
		return 4
	case e.Kind == InboxDecision || e.Kind == InboxBlocked:
		return 6
	default:
		return 5
	}
}

// inboxPluginIDOf 从插件条目 kind(plugin:<id>/<kind>)取插件 id;
// 非插件条目返回空串。
func inboxPluginIDOf(e *InboxEntry) string {
	if e == nil || !strings.HasPrefix(e.Kind, "plugin:") {
		return ""
	}
	id, _, ok := strings.Cut(strings.TrimPrefix(e.Kind, "plugin:"), "/")
	if !ok {
		return ""
	}
	return id
}

// resolveInboxKey 移除一条待汇报条目（需拍板已被回答/审批/过期）。
// 已汇报的不动——汇报当时是真的，不回溯撤销。
func (a *App) resolveInboxKey(key string) {
	for i, e := range a.Inbox {
		if e != nil && e.Key == key && !e.Reported {
			// 已拍板解决：信封 ack+retire，重放不复活过期通知。
			a.mailboxDropInbox(e, "ack-retire", "已拍板解决")
			a.Inbox = append(a.Inbox[:i], a.Inbox[i+1:]...)
			a.persist()
			return
		}
	}
}

// inboxOwnerBot 是条目的汇报归属：任务会话归 leader（汇报落 leader
// 主会话），普通会话归会话自己的机器人。
func (a *App) inboxOwnerBot(s *Session) int {
	if s == nil {
		return 0
	}
	if s.TaskID != 0 {
		if task := a.BotTaskByID(s.TaskID); task != nil && task.LeaderID != 0 {
			return task.LeaderID
		}
	}
	return s.BotID
}

// FlushInbox 把待汇报条目按机器人收敛成合并汇报：主会话空闲、
// 不在静默时段、通知未关闭、合并窗口已过时，每个机器人最多一条
// 合并汇报消息落主会话。忙碌/静默/关闭/窗口内只攒不弹；无待汇报
// 条目时什么都不做（无新结果不通知）。返回本次产生的汇报条数。
// 界面每帧调用它（忙碌转空闲、静默结束、窗口到期都会在下一帧
// 自动收敛），事件入口与轮次结束也调用。
func (a *App) FlushInbox() int {
	if a == nil || a.Prefs.InboxNotifyOff || a.InboxPending() == 0 {
		return 0
	}
	now := a.now()
	if inboxQuietAt(a.Prefs.InboxQuiet, now) {
		return 0
	}
	byBot := map[int][]*InboxEntry{}
	var bots []int
	for _, e := range a.Inbox {
		if e == nil || e.Reported {
			continue
		}
		if _, ok := byBot[e.BotID]; !ok {
			bots = append(bots, e.BotID)
		}
		byBot[e.BotID] = append(byBot[e.BotID], e)
	}
	sort.Ints(bots)
	digests := 0
	for _, botID := range bots {
		main := a.MainSession(botID)
		if main == nil || main.Running() || len(main.Queue) > 0 {
			continue // 忙碌合并：攒着，空闲后一条汇报
		}
		if window := a.Prefs.InboxMergeMinutes; window > 0 {
			if last := a.lastInboxDigestAt(botID); !last.IsZero() &&
				now.Sub(last) < time.Duration(window)*time.Minute {
				continue // 合并窗口内：攒到窗口结束再合并
			}
		}
		entries := byBot[botID]
		sort.Slice(entries, func(i, j int) bool {
			if !entries[i].At.Equal(entries[j].At) {
				return entries[i].At.Before(entries[j].At)
			}
			return entries[i].ID < entries[j].ID
		})
		text := inboxDigestText(entries)
		main.Messages = append(main.Messages, &Message{
			ID: a.id(), Role: RoleAssistant, At: now, Text: text,
			Parts: []Part{{Kind: PartText, Text: text}},
		})
		main.Preview = Clip(text, 88)
		main.Updated = now
		active := main.ID == a.ActiveID
		var ackIDs []string
		for _, e := range entries {
			e.Reported = true
			e.ReportedAt = now
			if e.MailboxID != "" {
				ackIDs = append(ackIDs, e.MailboxID)
			} else {
				a.mailboxAckInbox(e, "已合并汇报到主会话")
			}
			// 已汇报不等于已读:用户没看到时徽标保留,真看到
			// (打开主会话/收件箱)才清,见 MarkReportedInboxRead。
		}
		// 合并汇报送达主会话 = 信封批量 ack（已读仍是投影态）。
		a.mailboxTransitionMany(botID, ackIDs, "ack", "已合并汇报到主会话")
		if !active {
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
				ID: fmt.Sprintf("notice-%d", a.noticeSeq), BotID: botID,
				Title: "后台任务汇报",
				Text:  fmt.Sprintf("%d 条新结果已合并汇报到主会话", len(entries)),
				Level: level, At: now,
			})
			if len(a.Notices) > 8 {
				a.Notices = a.Notices[len(a.Notices)-8:]
			}
		}
		digests++
	}
	if digests > 0 {
		a.persist()
	}
	return digests
}

// lastInboxDigestAt 返回某机器人上一次合并汇报时刻（合并窗口锚点）。
func (a *App) lastInboxDigestAt(botID int) time.Time {
	var last time.Time
	for _, e := range a.Inbox {
		if e != nil && e.BotID == botID && e.ReportedAt.After(last) {
			last = e.ReportedAt
		}
	}
	return last
}

// inboxDigestText 拼合并汇报正文：一条消息列全部新结果，里程碑
// 口径，不贴工具流水。
func inboxDigestText(entries []*InboxEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "【后台任务汇报】%d 条新结果（合并汇报）", len(entries))
	for _, e := range entries {
		b.WriteString("\n- [")
		b.WriteString(InboxKindLabel(e.Kind))
		b.WriteString("] ")
		// 标题/正文单行化:插件(或旧存量条目)带换行不能在合并
		// 汇报里伪造宿主行(如另起一行冒充 [需拍板] 条目)。
		b.WriteString(singleLineInboxText(e.Title))
		if detail := singleLineInboxText(e.Detail); detail != "" {
			b.WriteString(" — ")
			b.WriteString(detail)
		}
	}
	return b.String()
}

// inboxQuietAt 判断 now 是否落在静默时段内。spec 形如 "22-8"
// （22:00 到次日 08:00，跨午夜）；空、非法、起止相同都按未设置
// 处理（起止相同不解释成全天静默，避免误关通知）。
func inboxQuietAt(spec string, now time.Time) bool {
	start, end, ok := parseInboxQuiet(spec)
	if !ok || start == end {
		return false
	}
	h := now.Hour()
	if start < end {
		return h >= start && h < end
	}
	return h >= start || h < end
}

func parseInboxQuiet(spec string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(spec), "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || start < 0 || start > 23 || end < 0 || end > 23 {
		return 0, 0, false
	}
	return start, end, true
}

// inboxTurnEnded 在一轮结束（完成/失败/停止）时收尾收件箱：
//   - 本轮未答的需拍板条目已过期，移除不留过期通知；
//   - 用户自己会话本轮的里程碑已被本轮汇报覆盖，标记已汇报不
//     重复通知（任务会话不覆盖，归 leader 主会话合并汇报）；
//   - 随后尝试合并汇报（主会话刚空闲，忙碌期间攒的在这里收敛）。
func (a *App) inboxTurnEnded(s *Session, turn int) {
	if s == nil {
		return
	}
	changed := false
	kept := a.Inbox[:0]
	for _, e := range a.Inbox {
		if e != nil && !e.Reported && e.SessionID == s.ID && e.Turn == turn {
			if e.Kind == InboxDecision {
				a.mailboxDropInbox(e, "dead", "expired:需拍板随轮次结束过期")
				changed = true
				continue // 提问/审批随轮次结束过期
			}
			if s.TaskID == 0 && !strings.HasPrefix(e.Key, "subagent-plan:") {
				// 子代理计划是异步回送:派发轮汇报时计划还没
				// 到、没覆盖它,留待空闲合并成计划更新汇报。
				e.Reported = true // 本轮汇报已覆盖，不重复通知
				a.mailboxAckInbox(e, "本轮汇报已覆盖")
				// 不标已读:用户可能没在看这个会话,徽标留到真看到。
				changed = true
			}
		}
		kept = append(kept, e)
	}
	a.Inbox = kept
	if changed {
		a.persist()
	}
	a.FlushInbox()
}

// recordSubagentInbox 把 subagent 工具终态记进收件箱（完成/失败）。
// 普通工具不进；同一子任务按工具 id 去重，重复终态事件不重复通知。
func (a *App) recordSubagentInbox(s *Session, m *Message, call *ToolCall) {
	if s == nil || m == nil || call == nil ||
		!strings.EqualFold(call.Name, "subagent") ||
		(call.State != ToolDone && call.State != ToolFailed) {
		return
	}
	kind := InboxDone
	verb := "完成"
	if call.State == ToolFailed {
		kind = InboxFailed
		verb = "失败"
	}
	// 完成汇报必须带结论首句+关键结果:只写子会话 id 时
	// 主对话合并汇报一行无结论,用户还得点开任务弹窗才
	// 知道做成了什么(真机截图 T8)。全文在任务弹窗看,
	// 子会话 id 在条目定位字段里,不占正文。
	detail := conclusionHead(subagentConclusionText(call), 280)
	if detail == "" {
		if id := subagentChildID(call); id != "" {
			detail = "子会话 " + id
		}
	}
	a.recordInbox(InboxEntry{
		Key:            fmt.Sprintf("subagent:%d:%d:%s", s.ID, m.ID, call.ID),
		Kind:           kind,
		BotID:          a.inboxOwnerBot(s),
		SessionID:      s.ID,
		Turn:           m.ID,
		TaskID:         s.TaskID,
		ToolID:         call.ID,
		ChildSessionID: subagentChildID(call),
		Title:          "子任务「" + subagentLabel(call) + "」" + verb,
		Detail:         detail,
	})
}

// recordBotTaskInbox 把编排任务终态记进收件箱（完成/失败/取消/
// 超时），归 leader 主会话；同一任务同一终态只记一次。
func (a *App) recordBotTaskInbox(task *BotTask) {
	if task == nil {
		return
	}
	kind := InboxDone
	verb := "完成"
	switch task.Status {
	case BotTaskDone:
	case BotTaskCanceled:
		kind, verb = InboxFailed, "已取消"
	case BotTaskTimeout:
		kind, verb = InboxFailed, "超时"
	default:
		kind, verb = InboxFailed, "失败"
	}
	detail := strings.TrimSpace(task.Error)
	if detail == "" {
		detail = Clip(task.Result, 200)
	}
	if len(task.Conflicts) > 0 {
		if detail != "" {
			detail += "；"
		}
		detail += "冲突：" + strings.Join(task.Conflicts, ", ")
	}
	a.recordInbox(InboxEntry{
		Key:       fmt.Sprintf("task:%d:%s", task.ID, task.Status),
		Kind:      kind,
		BotID:     task.LeaderID,
		SessionID: task.SessionID,
		Turn:      task.Turn,
		TaskID:    task.ID,
		LeaderID:  task.LeaderID,
		Title:     fmt.Sprintf("任务 #%d「%s」%s", task.ID, task.Title, verb),
		Detail:    detail,
	})
}

// recordPlanInbox 从 plan 变化里提取里程碑：本轮首次计划（计划
// 确认）、步骤转阻塞、带契约引用与证据的步骤完成（关键产出）。
// 普通步骤推进不报。old 是更新前的计划，new 是更新后的。
func (a *App) recordPlanInbox(s *Session, m *Message, old, new *Todo) {
	if s == nil || m == nil || new == nil || len(new.Steps) == 0 {
		return
	}
	owner := a.inboxOwnerBot(s)
	if old == nil || len(old.Steps) == 0 {
		title := strings.TrimSpace(new.Title)
		if title == "" {
			title = new.Steps[0].Content
		}
		var steps []string
		for _, step := range new.Steps {
			steps = append(steps, step.Content)
		}
		a.recordInbox(InboxEntry{
			Key:       fmt.Sprintf("plan:%d:%d", s.ID, m.ID),
			Kind:      InboxPlan,
			BotID:     owner,
			SessionID: s.ID,
			Turn:      m.ID,
			TaskID:    s.TaskID,
			Title:     "计划确认：" + title,
			Detail:    fmt.Sprintf("共 %d 步：%s", len(new.Steps), Clip(strings.Join(steps, "；"), 200)),
		})
	}
	// 步身份认稳定 id(旧数据无 id 退回内容):同内容两步、改名
	// 不再互相覆盖状态判定。
	stepKey := func(step TodoStep) string {
		if step.ID != "" {
			return "id:" + step.ID
		}
		return "content:" + step.Content
	}
	oldStatus := map[string]string{}
	if old != nil {
		for _, step := range old.Steps {
			oldStatus[stepKey(step)] = step.Status
		}
	}
	for _, step := range new.Steps {
		if oldStatus[stepKey(step)] == step.Status {
			continue
		}
		switch {
		case step.Status == "blocked":
			a.recordInbox(InboxEntry{
				Key:       fmt.Sprintf("blocked:%d:%d:%s", s.ID, m.ID, inboxKeyHash(stepKey(step))),
				Kind:      InboxBlocked,
				BotID:     owner,
				SessionID: s.ID,
				Turn:      m.ID,
				TaskID:    s.TaskID,
				Title:     "阻塞：" + step.Content,
				Detail:    step.Evidence,
			})
		case step.Status == "completed" && len(step.BriefRefs) > 0 &&
			strings.TrimSpace(step.Evidence) != "":
			a.recordInbox(InboxEntry{
				Key:       fmt.Sprintf("output:%d:%d:%s", s.ID, m.ID, inboxKeyHash(stepKey(step))),
				Kind:      InboxOutput,
				BotID:     owner,
				SessionID: s.ID,
				Turn:      m.ID,
				TaskID:    s.TaskID,
				Title:     "关键产出：" + step.Content,
				Detail:    "契约 " + strings.Join(step.BriefRefs, ",") + "；" + step.Evidence,
			})
		}
	}
}

// recordDecisionInbox 把需拍板（提问/审批等待）记进收件箱；回答/
// 审批后由 resolveInboxKey 移除，不留过期通知。
func (a *App) recordDecisionInbox(botID, turn int, key, title, detail string) {
	_, s := a.botTurn(botID, turn)
	owner := botID
	sessionID, taskID := 0, 0
	if s != nil {
		owner = a.inboxOwnerBot(s)
		sessionID, taskID = s.ID, s.TaskID
	}
	a.recordInbox(InboxEntry{
		Key:       key,
		Kind:      InboxDecision,
		BotID:     owner,
		SessionID: sessionID,
		Turn:      turn,
		TaskID:    taskID,
		Title:     title,
		Detail:    detail,
	})
}

func inboxKeyHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:6])
}

// —— 插件里程碑贡献（批 2）——
//
// 第三方插件经 host.inbox.record（UI 插件）/ inbox.record（agent
// 侧反向方法）把自己的里程碑报进收件箱。分工：插件只供内容
// （本地 kind/标题/正文/去重键），状态真相与策略留宿主——
//   - kind 命名空间化：插件只报本地 kind，宿主落成
//     plugin:<插件id>/<本地kind>，报不出宿主种类（done/failed…），
//     也报不了别的插件的 kind；
//   - 归属当前机器人：BotID/SessionID 由宿主按当前会话/会话绑定
//     填，插件自带的目标与会话不一致时明示拒绝，不跨机器人投递；
//   - 去重/合并/静默时段/上限沿用收件箱既有策略（Key 去重、
//     FlushInbox 合并汇报、inboxCap），插件不能改序/改判定；
//   - 速率与条目配额在宿主:每插件每分钟上限(无键更严)、单
//     插件条目配额,超限明示拒绝;trim 优先丢插件旧条目,宿主
//     待汇报需拍板/阻塞不被刷掉;
//   - 标题/正文限长在入口校验，超限明示报错，不静默截断;
//     换行/控制字符剥成单行,伪造不了宿主汇报行。

// PluginInboxInput 是插件里程碑的入参。Kind 是插件本地 kind
// （小写字母开头，字母/数字/连字符，≤32），不要带 plugin: 前缀，
// 宿主负责命名空间化。Key 是插件自己的去重键（≤64，字母/数字/
// ._-）：同一插件同 Key 只记一次；缺省不去重（每次一条，仍受
// 合并汇报与上限约束）。BotID/SessionID 由宿主调用方填归属，
// 插件作者面不暴露这两个字段。
type PluginInboxInput struct {
	PluginID  string
	Kind      string
	Key       string
	Title     string
	Detail    string
	BotID     int
	SessionID int
	Turn      int
}

// PluginInboxResult 是记录结果：Recorded=false 表示同 Key 已记过
// （去重命中，不是失败）；Kind/Key 是宿主命名空间化后的全名，
// 作者可据此对照收件箱条目。
type PluginInboxResult struct {
	Recorded bool   `json:"recorded"`
	Kind     string `json:"kind"`
	Key      string `json:"key"`
}

// 插件里程碑限长（rune），与 recordInbox 的落盘截断同值：入口
// 先校验，超限报错而不是截断后落盘。
const (
	PluginInboxTitleMax  = 120
	PluginInboxDetailMax = 300
	// 速率配额(每插件每分钟调用上限,含去重命中):带去重键的
	// 里程碑可稍宽,无键每次都新增条目故更严。超限明示拒绝,
	// 不静默丢——插件据此退避,宿主条目不被刷屏挤掉。
	PluginInboxRatePerMinute      = 20
	PluginInboxRateNoKeyPerMinute = 5
	// PluginInboxMaxEntriesPerPlugin 是单插件在收件箱里的条目
	// 配额:满额时先丢自己已汇报已读的旧条目腾位,仍满则明示
	// 拒绝,不挤占宿主与其它插件的空间。
	PluginInboxMaxEntriesPerPlugin = 40
)

// RecordPluginInbox 校验并记录一条插件里程碑，随后尝试合并汇报
// （忙碌/静默/关闭/合并窗口内只攒不弹，与宿主里程碑同口径）。
// 非法输入一律明示报错，不静默丢弃。
func (a *App) RecordPluginInbox(in PluginInboxInput) (PluginInboxResult, error) {
	pluginID := strings.TrimSpace(in.PluginID)
	if !validPluginInboxID(pluginID) {
		return PluginInboxResult{}, fmt.Errorf("inbox.record: pluginId %q 非法（kebab-case 插件 id）", in.PluginID)
	}
	kind := strings.TrimSpace(in.Kind)
	if !validPluginInboxKind(kind) {
		return PluginInboxResult{}, fmt.Errorf(
			"inbox.record: kind %q 非法（只报本地 kind：小写字母开头、字母/数字/连字符、≤32，不要带 plugin: 前缀，宿主会命名空间化为 plugin:%s/<kind>）",
			in.Kind, pluginID)
	}
	key := strings.TrimSpace(in.Key)
	if key != "" && !validPluginInboxKey(key) {
		return PluginInboxResult{}, fmt.Errorf("inbox.record: key %q 非法（≤64，字母/数字/._-）", in.Key)
	}
	// 标题/正文剥换行与控制字符并折叠空白:单行化后落盘,
	// 合并汇报里伪造不了宿主行。
	title := singleLineInboxText(in.Title)
	if title == "" {
		return PluginInboxResult{}, fmt.Errorf("inbox.record: title 不能为空")
	}
	if n := len([]rune(title)); n > PluginInboxTitleMax {
		return PluginInboxResult{}, fmt.Errorf("inbox.record: title %d 字超过上限 %d", n, PluginInboxTitleMax)
	}
	detail := singleLineInboxText(in.Detail)
	if n := len([]rune(detail)); n > PluginInboxDetailMax {
		return PluginInboxResult{}, fmt.Errorf("inbox.record: detail %d 字超过上限 %d", n, PluginInboxDetailMax)
	}
	// 归属：会话优先（任务会话归 leader），与 BotID 不一致明示拒绝。
	botID := in.BotID
	taskID := 0
	if in.SessionID != 0 {
		s := a.SessionByID(in.SessionID)
		if s == nil {
			return PluginInboxResult{}, fmt.Errorf("inbox.record: 会话 %d 不存在", in.SessionID)
		}
		owner := a.inboxOwnerBot(s)
		if botID != 0 && botID != owner {
			return PluginInboxResult{}, fmt.Errorf(
				"inbox.record: 归属机器人 %d 与当前会话所属机器人 %d 不一致，插件里程碑只能归当前机器人", botID, owner)
		}
		botID = owner
		taskID = s.TaskID
	}
	if botID == 0 || a.BotByID(botID) == nil {
		return PluginInboxResult{}, fmt.Errorf("inbox.record: 归属机器人未知（当前没有可用会话），里程碑未记录")
	}
	if err := a.checkPluginInboxRate(pluginID, key != ""); err != nil {
		return PluginInboxResult{}, err
	}
	fullKind := "plugin:" + pluginID + "/" + kind
	fullKey := ""
	if key != "" {
		fullKey = "plugin:" + pluginID + ":" + key
	} else {
		fullKey = fmt.Sprintf("plugin:%s:auto:%d", pluginID, a.id())
	}
	// 条目配额:去重命中不占新位,不查配额;新条目满额先丢
	// 自己已汇报已读旧条目,仍满明示拒绝。
	if !a.inboxKeyExists(fullKey) {
		if err := a.makePluginInboxRoom(pluginID); err != nil {
			return PluginInboxResult{}, err
		}
	}
	recorded := a.recordInbox(InboxEntry{
		Key:       fullKey,
		Kind:      fullKind,
		BotID:     botID,
		SessionID: in.SessionID,
		Turn:      in.Turn,
		TaskID:    taskID,
		Title:     title,
		Detail:    detail,
	})
	if recorded {
		a.FlushInbox()
	}
	return PluginInboxResult{Recorded: recorded, Kind: fullKind, Key: fullKey}, nil
}

// singleLineInboxText 把标题/正文收成单行:换行/控制字符换
// 空格、空白折叠。插件内容进合并汇报与收件箱列表时恒是一行,
// 伪造不了宿主条目行。
func singleLineInboxText(text string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, text)
	return strings.Join(strings.Fields(cleaned), " ")
}

// checkPluginInboxRate 是每插件速率配额:滑动 1 分钟窗口,带键
// 与无键分开计数(无键更严)。超限明示拒绝并给出配额,调用
// 本身不入窗(拒绝不延长惩罚窗口)。
func (a *App) checkPluginInboxRate(pluginID string, hasKey bool) error {
	limit := PluginInboxRateNoKeyPerMinute
	bucket := pluginID + "|nokey"
	if hasKey {
		limit = PluginInboxRatePerMinute
		bucket = pluginID + "|key"
	}
	now := a.now()
	a.contribMu.Lock()
	defer a.contribMu.Unlock()
	if a.inboxPluginRate == nil {
		a.inboxPluginRate = map[string][]time.Time{}
	}
	cutoff := now.Add(-time.Minute)
	kept := a.inboxPluginRate[bucket][:0]
	for _, at := range a.inboxPluginRate[bucket] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) >= limit {
		a.inboxPluginRate[bucket] = kept
		return fmt.Errorf("inbox.record: 插件 %s 里程碑速率超限（每分钟上限 %d 条%s），本条未记录，请退避后重试",
			pluginID, limit, map[bool]string{true: "", false: "，无去重键更严"}[hasKey])
	}
	a.inboxPluginRate[bucket] = append(kept, now)
	return nil
}

// inboxKeyExists 报告去重键是否已在收件箱。
func (a *App) inboxKeyExists(key string) bool {
	for _, e := range a.Inbox {
		if e != nil && e.Key == key {
			return true
		}
	}
	return false
}

// makePluginInboxRoom 给插件新条目腾配额位:未满直接放行;满额
// 先丢自己已汇报且已读的最旧条目,丢完仍满明示拒绝(不挤宿主
// 与其它插件条目)。
func (a *App) makePluginInboxRoom(pluginID string) error {
	count := 0
	for _, e := range a.Inbox {
		if inboxPluginIDOf(e) == pluginID {
			count++
		}
	}
	for count >= PluginInboxMaxEntriesPerPlugin {
		idx := -1
		for i, e := range a.Inbox {
			if inboxPluginIDOf(e) == pluginID && e.Reported && e.Read {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("inbox.record: 插件 %s 在收件箱已有 %d 条，达到每插件配额 %d（待汇报/未读条目未清），本条未记录",
				pluginID, count, PluginInboxMaxEntriesPerPlugin)
		}
		a.mailboxDropInbox(a.Inbox[idx], "retire", "插件配额腾位")
		a.Inbox = append(a.Inbox[:idx], a.Inbox[idx+1:]...)
		count--
	}
	return nil
}

func validPluginInboxID(id string) bool {
	if len(id) == 0 || len(id) > 64 || id[0] < 'a' || id[0] > 'z' {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			continue
		}
		return false
	}
	return !strings.HasSuffix(id, "-") && !strings.Contains(id, "--")
}

func validPluginInboxKind(kind string) bool {
	if len(kind) == 0 || len(kind) > 32 || kind[0] < 'a' || kind[0] > 'z' {
		return false
	}
	for i := 0; i < len(kind); i++ {
		c := kind[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			continue
		}
		return false
	}
	return !strings.HasSuffix(kind, "-")
}

func validPluginInboxKey(key string) bool {
	if len(key) > 64 {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// normalizeInbox 恢复时清洗收件箱：丢空条目/无 Key 条目、按 Key
// 去重、压回上限，并把 id 计数抬到条目 id 之上。
func (a *App) normalizeInbox() {
	seen := map[string]bool{}
	kept := a.Inbox[:0]
	for _, e := range a.Inbox {
		if e == nil || e.Key == "" || seen[e.Key] {
			continue
		}
		seen[e.Key] = true
		// 旧存量 reported+unread 不清:已汇报不等于已读,用户
		// 没看到的提示不能在恢复时被抹掉。
		if e.ID > a.nextID {
			a.nextID = e.ID
		}
		kept = append(kept, e)
	}
	a.Inbox = kept
	a.trimInbox()
}
