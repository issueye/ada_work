package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// 本文件是移动端 UI 评审 P1 的核心状态逻辑：外观三态、系统返回键、
// 未读点、离线发送队列、轻量 toast 与长列表分页。视图接线在各 view_*.go。

// ---- 外观三态：跟随系统 / 浅色 / 深色 ----

const (
	themeSystem = iota // 跟随系统（默认）
	themeLight
	themeDark
)

func themeModeName(mode int) string {
	switch mode {
	case themeLight:
		return "light"
	case themeDark:
		return "dark"
	default:
		return "system"
	}
}

// parseThemeMode 解析落盘的外观模式；ok=false 表示旧配置没有该字段。
func parseThemeMode(raw string) (int, bool) {
	switch strings.TrimSpace(raw) {
	case "system":
		return themeSystem, true
	case "light":
		return themeLight, true
	case "dark":
		return themeDark, true
	}
	return themeSystem, false
}

// setThemeMode 切换外观模式并立即落盘，不等下一次连接/保存。
// appearance.Dark 是「当前实际是否深色」的派生状态：浅/深模式直接确定，
// 跟随系统时由 brandProvider 按系统主题同步。
func (a *app) setThemeMode(mode int) {
	if mode < themeSystem || mode > themeDark {
		mode = themeSystem
	}
	a.themeMode.Set(mode)
	switch mode {
	case themeLight:
		a.appearance.Dark.Set(false)
	case themeDark:
		a.appearance.Dark.Set(true)
	}
	a.saveConfig()
}

// ---- 轻量 toast ----

// toast 显示一条轻量提示（mygo 内置 Toast，底部浮层、自动消失，不算弹窗层）。
// 同时记入 lastToast 便于测试断言与去重；无窗口上下文时只记录不显示。
func (a *app) toast(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	a.lastToast.Set(msg)
	// 只用 view 时记下的窗口上下文：ui.Current() 在窗口外会 panic，
	// 无窗口（测试直调/首帧前）时只记录 lastToast 不显示。
	if a.uiCtx != nil {
		a.uiCtx.AddToast(ui.Toast{ID: msg, Title: msg, Timeout: 2500 * time.Millisecond})
	}
}

// ---- Android 系统返回键 ----

// backConsumable 表示当前返回键应被应用消费（而不是退出应用）：
// 有覆盖层/内联菜单/确认条打开，或不在首页。用 Get 订阅信号，
// view 根部的条件快捷键注册随状态变化挂载/卸载。
func (a *app) backConsumable() bool {
	return a.previewOpen.Get() || a.drawerOpen.Get() ||
		a.sessionMenu.Get() != "" || a.confirmAction.Get().kind != confirmNone ||
		a.screen.Get() != int(screenHome)
}

// handleBack 是系统返回键的处理逻辑，返回是否已消费：
// 图片预览→关闭；抽屉内编辑表单→回列表，抽屉→关闭；会话菜单/内联确认→收起；
// 聊天/能力/我的→回首页；首页→不消费，交给系统退出应用。
// 平台接线：mygo 把 Android 返回键先以 Escape（关弹窗/抽屉层）、再以
// KeyBack 键事件送进内容；view 根部只在 backConsumable 时注册 KeyBack
// 快捷键，首页不注册，返回键自然落到系统退出。
func (a *app) handleBack() bool {
	switch {
	case a.previewOpen.Peek():
		a.previewOpen.Set(false)
	case a.drawerOpen.Peek() && a.botEditorOpen.Peek():
		a.closeBotEditor()
	case a.drawerOpen.Peek():
		a.drawerOpen.Set(false)
	case a.sessionMenu.Peek() != "":
		a.sessionMenu.Set("")
	case a.confirmAction.Peek().kind != confirmNone:
		a.cancelPendingAction()
	case a.screen.Peek() != int(screenHome):
		// 离开聊天页回首页先停听写，不在后台占麦克风。
		a.stopDictation()
		a.screen.Set(int(screenHome))
	default:
		return false
	}
	return true
}

// ---- 未读点 ----

// unreadKey 与草稿同理按客户端隔离。
func (a *app) unreadKey(sessionID string) string {
	return draftKey(a.activeBot.Peek(), sessionID)
}

func (a *app) sessionUnread(sessionID string) bool {
	return a.unread.Get()[a.unreadKey(sessionID)]
}

func (a *app) unreadCount() int {
	prefix := a.activeBot.Peek() + "/"
	n := 0
	for k, v := range a.unread.Get() {
		if v && strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

// setUnread 标记/清除会话未读并落盘，重启后未读点仍在。
func (a *app) setUnread(sessionID string, unread bool) {
	if sessionID == "" {
		return
	}
	key := a.unreadKey(sessionID)
	cur := a.unread.Peek()
	if cur[key] == unread {
		return
	}
	next := make(map[string]bool, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	if unread {
		next[key] = true
	} else {
		delete(next, key)
	}
	a.unread.Set(next)
	a.saveConfig()
}

// markUnreadIfAway 在一轮回复完成时调用：正看着该会话（前台+聊天页）不标，
// 否则标未读，首页会话行与底部「对话」Tab 显示未读点。
func (a *app) markUnreadIfAway(st *chatState) {
	if st == nil {
		return
	}
	viewing := a.appActive.Peek() && a.screen.Peek() == int(screenChat) &&
		a.currentChat.Peek() != nil && a.currentChat.Peek().sessionID == st.sessionID
	if !viewing {
		a.setUnread(st.sessionID, true)
	}
}

// ---- 离线发送队列 ----

// queuedMessage 是一条离线待发送消息；落盘到 mobile.json 的 outbox，
// 按客户端隔离，连上后按序自动发送，可在发送前撤销。
type queuedMessage struct {
	ID        string `json:"id"`
	BotID     string `json:"botId"`
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
}

var outboxSeq int64

func nextOutboxID() string {
	outboxSeq++
	return "q" + strconv.FormatInt(time.Now().UnixMilli(), 36) + "-" + strconv.FormatInt(outboxSeq, 10)
}

// queuedFor 返回当前客户端某会话的待发送条数。
func (a *app) queuedFor(sessionID string) int {
	n := 0
	for _, q := range a.outbox.Get() {
		if q.BotID == a.activeBot.Peek() && q.SessionID == sessionID {
			n++
		}
	}
	return n
}

// enqueueOffline 把消息加入离线队列：本地先显示带「待发送」标记的用户气泡，
// 落盘后即使杀进程重启也在，连上自动发。
func (a *app) enqueueOffline(st *chatState, text string) {
	q := queuedMessage{
		ID: nextOutboxID(), BotID: a.activeBot.Peek(),
		SessionID: st.sessionID, Text: text,
	}
	a.outbox.Set(append(append([]queuedMessage(nil), a.outbox.Peek()...), q))
	m := st.addUser(text)
	m.queuedID = q.ID
	m.queued.Set(true)
	a.saveConfig()
	a.toast("未连接，已加入发送队列")
}

// restoreQueuedBubbles 把队列里该会话的待发送消息补回本地气泡：
// 重启后或历史重载（applyHistory 清空消息）后气泡不在，但队列还在。
func (a *app) restoreQueuedBubbles(st *chatState) {
	if st == nil {
		return
	}
	for _, q := range a.outbox.Peek() {
		if q.BotID != a.activeBot.Peek() || q.SessionID != st.sessionID {
			continue
		}
		found := false
		for _, m := range st.messages.Peek() {
			if m.queuedID == q.ID {
				found = true
				break
			}
		}
		if !found {
			m := st.addUser(q.Text)
			m.queuedID = q.ID
			m.queued.Set(true)
		}
	}
}

// undoQueued 撤销一条待发送消息：移出队列并撤下本地气泡。
func (a *app) undoQueued(id string) {
	list := a.outbox.Peek()
	next := make([]queuedMessage, 0, len(list))
	var removed *queuedMessage
	for i := range list {
		if list[i].ID == id {
			removed = &list[i]
			continue
		}
		next = append(next, list[i])
	}
	if removed == nil {
		return
	}
	a.outbox.Set(next)
	if st := a.chats[removed.SessionID]; st != nil {
		msgs := st.messages.Peek()
		kept := make([]*chatMessage, 0, len(msgs))
		for _, m := range msgs {
			if m.queuedID != id {
				kept = append(kept, m)
			}
		}
		st.messages.Set(kept)
	}
	a.saveConfig()
	a.toast("已撤销待发送消息")
}

// undoLastQueued 撤销某会话最近一条待发送消息（输入区队列条的「撤销」）。
func (a *app) undoLastQueued(sessionID string) {
	list := a.outbox.Peek()
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].BotID == a.activeBot.Peek() && list[i].SessionID == sessionID {
			a.undoQueued(list[i].ID)
			return
		}
	}
}

// flushOutbox 在连上后按序自动发送队列：同一时刻只发一条（等这一轮
// Prompt 返回再发下一条，避免同会话并发被服务端拒绝）；目标会话正在
// 生成（桌面端轮次）时留队，等轮次结束再由 flushOutbox 触发。
func (a *app) flushOutbox() {
	if a.status.Peek() != statusConnected || a.outboxSending {
		return
	}
	tr := a.currentTransport()
	if tr == nil {
		return
	}
	list := a.outbox.Peek()
	idx := -1
	for i := range list {
		if list[i].BotID == a.activeBot.Peek() {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	q := list[idx]
	st := a.ensureChat(q.SessionID, "")
	if st.streaming.Peek() || st.promptInFlight {
		return
	}
	next := append(append([]queuedMessage(nil), list[:idx]...), list[idx+1:]...)
	a.outbox.Set(next)
	a.saveConfig()
	// 本地气泡若还在（未重启）直接转为正式发送；重启后气泡不在，补一条。
	found := false
	for _, m := range st.messages.Peek() {
		if m.queuedID == q.ID {
			m.queued.Set(false)
			m.queuedID = ""
			found = true
			break
		}
	}
	if !found {
		st.addUser(q.Text)
	}
	a.outboxSending = true
	a.runPrompt(st, tr, q.Text)
}

// outboxPromptDone 在每轮 Prompt 收尾后调用：释放队列发送闸并继续下一条。
func (a *app) outboxPromptDone() {
	a.outboxSending = false
	a.flushOutbox()
}

// ---- 长列表分页渲染 ----
//
// 评估过 mygo ui.List（虚拟列表）：它自带滚动容器，适合独占一块区域的
// 均匀行列表；本应用的长列表都嵌在页面 ScrollView 里（首页是「机器人→
// 会话」分组树、能力页带分类与搜索、聊天带悬浮计划/用量与 FollowEnd），
// 把 List 嵌进 ScrollView 会让它按全部行高展开（官方文档：最多一次建
// 4096 行），虚拟化失效。故采用分页渲染：只渲染前 N 条/最近 N 条，
// 点「显示更多/加载更早」再扩一页，渲染节点数有界。

const (
	sessionPageSize = 30 // 首页每个机器人首屏渲染的会话数
	messagePageSize = 60 // 聊天首屏渲染的最近消息数
	capsPageSize    = 40 // 能力页每类首屏渲染的条目数
)

// pageLimit 返回 map 里记录的分页上限，缺省为首屏页大小。
func pageLimit(limits map[int]int, key, size int) int {
	if n := limits[key]; n > size {
		return n
	}
	return size
}

// growPage 把某键的分页上限扩一页（信号 map 每次写新副本）。
func growPage(sig *ui.Signal[map[int]int], key, size int) {
	cur := sig.Peek()
	next := make(map[int]int, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	next[key] = pageLimit(cur, key, size) + size
	sig.Set(next)
}
