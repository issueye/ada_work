package app

import (
	"fmt"
	"strings"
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
	ID        int    `json:"id"`
	Role      string `json:"role"`
	Text      string `json:"text"`
	Streaming bool   `json:"streaming,omitempty"`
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
	BotID     int               `json:"botId"`
	BotName   string            `json:"botName"`
	SessionID int               `json:"sessionId"`
	Running   bool              `json:"running"`
	Messages  []ChatMessageInfo `json:"messages"`
}

// SendChatMessage 以用户身份向指定机器人发送一条文本消息。
//
// 复用机器人最近一条普通会话；没有普通会话时新建一条。机器人正在生成时
// 消息进入该会话的待发送队列，由本轮结束后的 drainQueue 自动发出，行为与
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
		a.Sessions = append([]*Session{s}, a.Sessions...)
	}

	out := ChatSendResult{BotID: bot.ID, BotName: bot.Name, SessionID: s.ID}
	if s.Running() || len(s.Queue) > 0 {
		s.enqueue(text, 0)
		s.Updated = a.now()
		a.persist()
		out.Queued = true
		return out, nil
	}
	a.sendText(s, text, nil)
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
