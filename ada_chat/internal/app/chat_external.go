package app

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// 外部入口（桌面 UI 插件，如宠物插件）向指定机器人发起一轮用户对话。
//
// 边界：
//   - 走和输入框发送相同的路径：新建/复用机器人最近一条普通会话，忙时排队，
//     不传图片、不切当前会话；不绕过任务会话只读约束（latestChatSession 已跳过）。
//   - 只做转发与会话定位，模型、工具与权限仍由 agent 侧执行。

// ChatMessageInfo 是一条给插件展示的对话消息只读视图。
type ChatMessageInfo struct {
	ID           int    `json:"id"`
	Role         string `json:"role"`
	Text         string `json:"text"`
	Streaming    bool   `json:"streaming,omitempty"`
	SessionID    int    `json:"sessionId,omitempty"`
	SessionTitle string `json:"sessionTitle,omitempty"`
}

// ChatSendResult 是 SendChatMessage 的结果。
type ChatSendResult struct {
	BotID     int    `json:"botId"`
	BotName   string `json:"botName"`
	SessionID int    `json:"sessionId"`
	Queued    bool   `json:"queued"`
}

// ChatReadResult 是 ReadChat 的结果；SessionID 为 0 表示该机器人还没有普通会话。
type ChatReadResult struct {
	BotID        int               `json:"botId"`
	BotName      string            `json:"botName"`
	SessionID    int               `json:"sessionId"`
	Running      bool              `json:"running"`
	Messages     []ChatMessageInfo `json:"messages"`
	SessionCount int               `json:"sessionCount,omitempty"`
}

// ChatResultInfo 是任一会话一轮结束后的结果推送（不按「当前会话」筛选）。
// 文本沿用宠物展示的 4000 字符上限并保留 Markdown 换行；elapsedMs 为这一轮耗时。
type ChatResultInfo struct {
	BotID        int    `json:"botId"`
	BotName      string `json:"botName"`
	SessionID    int    `json:"sessionId"`
	SessionTitle string `json:"sessionTitle,omitempty"`
	TurnID       int    `json:"turnId"`
	Status       string `json:"status"` // done / failed / stopped
	Text         string `json:"text"`
	ElapsedMs    int64  `json:"elapsedMs,omitempty"`
}

// SetChatResultHook 注册会话结果回调；每个会话的一轮结束都会调用（含失败与停止）。
// 插件宿主用它在 UI 线程把结果实时推给宠物，不再只靠宠物轮询某一条会话。
func (a *App) SetChatResultHook(fn func(ChatResultInfo)) {
	if a == nil {
		return
	}
	a.onChatResult = fn
}

// SessionCreatedInfo 是桌面端新建一条会话时的通知载荷。
type SessionCreatedInfo struct {
	BotID     int
	SessionID int
	Title     string
	UpdatedAt time.Time
	Kind      string
	ExecMode  string
}

// SetSessionCreatedHook 注册新建会话回调;Supervisor 用它把桌面新会话实时
// 推给经中继/局域网连接的移动端。只通知桌面入口新建的会话,移动端自己
// 经网关建的会话它已经从 session.create 回包知道,不重复通知。
func (a *App) SetSessionCreatedHook(fn func(SessionCreatedInfo)) {
	if a == nil {
		return
	}
	a.onSessionCreated = fn
}

func (a *App) notifySessionCreated(s *Session) {
	if a.onSessionCreated == nil || s == nil {
		return
	}
	a.onSessionCreated(SessionCreatedInfo{
		BotID: s.BotID, SessionID: s.ID, Title: s.Title, UpdatedAt: s.Updated,
		Kind: s.Kind, ExecMode: a.EffectiveExecMode(s),
	})
}

func (a *App) notifyChatResult(botID, sessionID, turnID int, status, text string, elapsed time.Duration) {
	hook := a.onChatResult
	if hook == nil || botID <= 0 {
		return
	}
	info := ChatResultInfo{
		BotID: botID, SessionID: sessionID, TurnID: turnID, Status: status,
		Text: clipMarkdown(text, chatReadTextLimit), ElapsedMs: elapsed.Milliseconds(),
	}
	if bot := a.BotByID(botID); bot != nil {
		info.BotName = bot.Name
	}
	if s := a.SessionByID(sessionID); s != nil {
		info.SessionTitle = s.Title
	}
	hook(info)
}

// SendChatMessage 以用户身份向指定机器人发送一条文本消息。
//
// 复用机器人最近一条普通会话；没有普通会话时新建一条。机器人正在生成时
// 消息以 Queued 信封进入该会话待发送队列，由本轮结束后的 drainQueue 自动发出，行为与
// 输入框发送一致。
func (a *App) SendChatMessage(botID int, text string) (ChatSendResult, error) {
	if a == nil {
		return ChatSendResult{}, fmt.Errorf("应用尚未初始化")
	}
	bot := a.BotByID(botID)
	if bot == nil {
		return ChatSendResult{}, fmt.Errorf("机器人不存在")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return ChatSendResult{}, fmt.Errorf("消息不能为空")
	}
	if utf8.RuneCountInString(text) > MaxBotMessageRunes {
		return ChatSendResult{}, fmt.Errorf("消息超过 %d 字符", MaxBotMessageRunes)
	}

	s := a.latestChatSession(botID)
	if s == nil {
		s = &Session{
			ID: a.id(), Title: "新对话", BotID: botID,
			Updated: a.now(), Preview: "开始聊天",
		}
		a.assignNewSessionKind(s)
		a.assignNewSessionKind(s)
		a.Sessions = append([]*Session{s}, a.Sessions...)
	}

	out := ChatSendResult{BotID: bot.ID, BotName: bot.Name, SessionID: s.ID}
	// 入信箱排队/开新一轮（批 5，旧 s.enqueue 平行数组整
	// 删）：忙/已有排队在前则 Queued 信封等 drain，闲则
	// 消费者 claim 开新一轮 ack。
	queued, _ := a.deliverSessionMessage(s, sessionMessage{
		kind: MailboxUserMessage, legacy: "external", text: text,
		source: "外部入口", queueOnly: true,
		from: MailboxParty{Kind: "user", BotID: botID, SessionID: s.ID},
	})
	s.Updated = a.now()
	a.persist()
	out.Queued = queued
	return out, nil
}

// ReadChat 读取指定机器人的最近对话消息（最多 limit 条，默认 6，上限 20）。
//
// sessionID > 0 时读取指定会话（必须属于该机器人）；为 0 时取该机器人
// 最近更新的普通会话（跳过归档与任务会话）。没有会话时返回空消息列表。
func (a *App) ReadChat(botID, sessionID, limit int) (ChatReadResult, error) {
	if a == nil {
		return ChatReadResult{}, fmt.Errorf("应用尚未初始化")
	}
	bot := a.BotByID(botID)
	if bot == nil {
		return ChatReadResult{}, fmt.Errorf("机器人不存在")
	}
	if limit <= 0 {
		limit = 6
	}
	if limit > 20 {
		limit = 20
	}

	var s *Session
	if sessionID > 0 {
		s = a.SessionByID(sessionID)
		if s == nil || s.BotID != botID {
			return ChatReadResult{}, fmt.Errorf("对话不存在")
		}
	} else {
		s = latestUpdatedChatSession(a, botID)
	}

	out := ChatReadResult{BotID: bot.ID, BotName: bot.Name}
	if s == nil {
		return out, nil
	}
	out.SessionID = s.ID
	out.SessionCount = 1
	out.Running = s.Running()
	start := len(s.Messages) - limit
	if start < 0 {
		start = 0
	}
	out.Messages = make([]ChatMessageInfo, 0, len(s.Messages)-start)
	for _, m := range s.Messages[start:] {
		role := "user"
		if m.Role == RoleAssistant {
			role = "assistant"
		}
		out.Messages = append(out.Messages, ChatMessageInfo{
			ID: m.ID, Role: role, Text: clipMarkdown(m.Text, chatReadTextLimit), Streaming: m.Streaming,
			SessionID: s.ID, SessionTitle: s.Title,
		})
	}
	return out, nil
}

// ReadChatAll 返回指定机器人**所有会话**的最近消息（按消息时间合并，最多 limit 条）。
//
// 与 ReadChat(sessionID=0) 的「最近一条普通会话」不同：分页/轮询不能因为只盯
// 当前会话而漏掉同机器人其它会话的回复。每条消息带 SessionID/SessionTitle，
// 宠物可据此在合并列表里标明来源；SessionCount 为纳入汇总的会话数。
// 不限定归档/任务会话——「所有会话」包括它们，调用方自行决定是否隐藏来源。
func (a *App) ReadChatAll(botID, limit int) (ChatReadResult, error) {
	if a == nil {
		return ChatReadResult{}, fmt.Errorf("应用尚未初始化")
	}
	bot := a.BotByID(botID)
	if bot == nil {
		return ChatReadResult{}, fmt.Errorf("机器人不存在")
	}
	if limit <= 0 {
		limit = 6
	}
	if limit > 20 {
		limit = 20
	}
	type feedItem struct {
		msg  *Message
		sess *Session
		at   time.Time
	}
	items := make([]feedItem, 0)
	out := ChatReadResult{BotID: bot.ID, BotName: bot.Name}
	for _, s := range a.Sessions {
		if s == nil || s.BotID != botID {
			continue
		}
		out.SessionCount++
		if s.Running() {
			out.Running = true
		}
		for _, m := range s.Messages {
			if m == nil {
				continue
			}
			at := m.At
			if at.IsZero() {
				at = s.Updated
			}
			items = append(items, feedItem{msg: m, sess: s, at: at})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].at.Equal(items[j].at) {
			return items[i].at.Before(items[j].at)
		}
		// 同一时刻的消息（或都是零时间）按全局自增 id 兜底；ID 大的是后写入的。
		return items[i].msg.ID < items[j].msg.ID
	})
	if len(items) > limit {
		items = items[len(items)-limit:]
	}
	out.Messages = make([]ChatMessageInfo, 0, len(items))
	for _, it := range items {
		role := "user"
		if it.msg.Role == RoleAssistant {
			role = "assistant"
		}
		out.Messages = append(out.Messages, ChatMessageInfo{
			ID: it.msg.ID, Role: role, Text: clipMarkdown(it.msg.Text, chatReadTextLimit),
			Streaming: it.msg.Streaming, SessionID: it.sess.ID, SessionTitle: it.sess.Title,
		})
	}
	return out, nil
}

// chatReadTextLimit 是给宠物对话窗的单条 Markdown 正文上限；足够容纳列表、
// 表格和代码块，同时不让 20 条历史把 RPC/UI 状态撑得过大。
const chatReadTextLimit = 4000

// clipMarkdown 保留换行与连续空白：宠物对话窗要按 Markdown 渲染标题、列表
// 与代码块，不能用 Clip 把正文压平成单行；仍按字符数限制上下文体积。
func clipMarkdown(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// latestUpdatedChatSession 返回机器人最近更新的普通会话（未归档、非任务会话）。
//
// latestChatSession 按切片顺序取第一条；外部入口多次新建会话或会话顺序变化时，
// 按 Updated 取最新更贴近用户预期。
func latestUpdatedChatSession(a *App, botID int) *Session {
	var latest *Session
	for _, s := range a.Sessions {
		if s == nil || s.BotID != botID || s.Archived || s.TaskID != 0 {
			continue
		}
		if latest == nil || s.Updated.After(latest.Updated) {
			latest = s
		}
	}
	return latest
}
