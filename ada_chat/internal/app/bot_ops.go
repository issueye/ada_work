// bot_ops.go 是桌面宿主提供给 agent 的机器人操作:列表与跨机器人发消息。
//
// 这些方法都只能在 UI 线程调用(由 ACP 反向请求经 App.OnUI 投递),因为
// 会话、消息与 nextID 都由 UI 线程独占;工具层只拿到返回的快照。
package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxBotMessageRunes 是一条跨机器人消息的正文上限;它是交互消息,不是文件传输。
const MaxBotMessageRunes = 8000

// BotOpsInfo 是 bot/list 返回的机器人只读视图。
type BotOpsInfo struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Workspace   string `json:"workspace"`
	Permission  string `json:"permission"`
	Model       string `json:"model,omitempty"`
	State       string `json:"state"`
	Self        bool   `json:"self,omitempty"`
}

// BotSendResult 是一次跨机器人发送的结果。
type BotSendResult struct {
	To        BotOpsInfo `json:"to"`
	SessionID int        `json:"sessionId"`
	Queued    bool       `json:"queued"`
}

// BotMessageInfo 是 bot/read 返回的一条消息只读视图。
type BotMessageInfo struct {
	ID        int       `json:"id"`
	Role      string    `json:"role"`
	Text      string    `json:"text"`
	At        time.Time `json:"at,omitempty"`
	Streaming bool      `json:"streaming,omitempty"`
}

// BotReadResult 是 bot/read 的结果。
type BotReadResult struct {
	To        BotOpsInfo       `json:"to"`
	SessionID int              `json:"sessionId,omitempty"`
	Messages  []BotMessageInfo `json:"messages"`
}

// BotList 返回当前工作台里的机器人;selfID 标记调用方自己。
func (a *App) BotList(selfID int) []BotOpsInfo {
	out := make([]BotOpsInfo, 0, len(a.Bots))
	for _, b := range a.Bots {
		out = append(out, botOpsInfo(a, b, b.ID == selfID))
	}
	return out
}

// ResolveBot 按 id 或名字解析机器人;名字必须唯一,否则要求调用方改用 id。
func (a *App) ResolveBot(ref string) (*Bot, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("目标机器人不能为空")
	}
	if id, err := strconv.Atoi(ref); err == nil {
		if b := a.BotByID(id); b != nil {
			return b, nil
		}
		return nil, fmt.Errorf("没有 id 为 %d 的机器人", id)
	}
	var match *Bot
	for _, b := range a.Bots {
		if !strings.EqualFold(b.Name, ref) {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("有多个机器人叫 %q,请改用 id", ref)
		}
		match = b
	}
	if match == nil {
		return nil, fmt.Errorf("没有叫 %q 的机器人", ref)
	}
	return match, nil
}

// SendBotMessage 把 from 的一条消息发给 to:默认复用 to 最近一条未归档会话,
// newSession 为 true 时强制新建一条;to 正在生成时进队列,等这一轮结束再发。
//
// 消息正文带「来自 X」前缀,让目标机器人看到的用户消息自带来源;否则同一个
// 会话里用户与机器人之间的消息无法区分。
func (a *App) SendBotMessage(fromID, toID int, text string, newSession bool) (BotSendResult, error) {
	from, to := a.BotByID(fromID), a.BotByID(toID)
	if from == nil {
		return BotSendResult{}, fmt.Errorf("发送方机器人不存在")
	}
	if to == nil {
		return BotSendResult{}, fmt.Errorf("目标机器人不存在")
	}
	if from.ID == to.ID {
		return BotSendResult{}, fmt.Errorf("不能给自己的机器人发消息")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return BotSendResult{}, fmt.Errorf("消息不能为空")
	}
	if utf8.RuneCountInString(text) > MaxBotMessageRunes {
		return BotSendResult{}, fmt.Errorf("消息超过 %d 字符", MaxBotMessageRunes)
	}

	var s *Session
	if !newSession {
		for _, cand := range a.Sessions {
			if cand.BotID == toID && !cand.Archived {
				s = cand
				break
			}
		}
	}
	if s == nil {
		s = &Session{
			ID: a.id(), Title: "来自 " + from.Name, BotID: toID,
			Updated: a.now(), Preview: "来自 " + from.Name + " 的消息",
		}
		a.Sessions = append([]*Session{s}, a.Sessions...)
	}
	body := "【来自 " + from.Name + "】" + text
	res := BotSendResult{To: botOpsInfo(a, to, false), SessionID: s.ID}
	if s.Running() {
		s.Queue = append(s.Queue, body)
		s.Updated = a.now()
		a.persist()
		res.Queued = true
	} else {
		a.sendText(s, body, nil)
	}
	// 用户不在目标会话上时给未读标记,让侧栏能提示收到跨机器人消息。
	if s.ID != a.ActiveID {
		s.Unread++
		a.persist()
	}
	return res, nil
}

// BotRecentMessages 返回目标机器人指定会话的最后 limit 条消息;targetSessionID
// 为 0 时取最近一条未归档会话。它用于 A 查看 B 对自己消息的回复;没有会话时
// 返回空列表而不是报错,让调用方区分「还没发过消息」与「目标不存在」。
func (a *App) BotRecentMessages(toID, targetSessionID, limit int) (BotReadResult, error) {
	to := a.BotByID(toID)
	if to == nil {
		return BotReadResult{}, fmt.Errorf("目标机器人不存在")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	res := BotReadResult{To: botOpsInfo(a, to, false)}
	var s *Session
	if targetSessionID != 0 {
		s = a.SessionByID(targetSessionID)
		if s == nil || s.BotID != toID {
			return BotReadResult{}, fmt.Errorf("会话 #%d 不属于 %s", targetSessionID, to.Name)
		}
	} else {
		for _, cand := range a.Sessions {
			if cand.BotID == toID && !cand.Archived {
				s = cand
				break
			}
		}
	}
	if s == nil {
		res.Messages = []BotMessageInfo{}
		return res, nil
	}
	res.SessionID = s.ID
	start := len(s.Messages) - limit
	if start < 0 {
		start = 0
	}
	res.Messages = make([]BotMessageInfo, 0, len(s.Messages)-start)
	for _, m := range s.Messages[start:] {
		role := "user"
		if m.Role == RoleAssistant {
			role = "assistant"
		}
		res.Messages = append(res.Messages, BotMessageInfo{
			ID: m.ID, Role: role, Text: m.Text, At: m.At, Streaming: m.Streaming,
		})
	}
	return res, nil
}

// botOpsInfo 把 Bot 映射成只读快照,状态用界面可读的中文。
func botOpsInfo(a *App, b *Bot, self bool) BotOpsInfo {
	return BotOpsInfo{
		ID: b.ID, Name: b.Name, Description: b.Description, Workspace: b.Workspace,
		Permission: EffectivePermission(b.Permission), Model: a.EffectiveModel(b),
		State: botStateName(b.State), Self: self,
	}
}

func botStateName(s BotState) string {
	switch s {
	case BotRunning:
		return "运行中"
	case BotStarting:
		return "启动中"
	case BotError:
		return "异常"
	default:
		return "已停止"
	}
}
