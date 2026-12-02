// bot_ops.go 是桌面宿主提供给 agent 的机器人操作:列表与跨机器人发消息。
//
// 这些方法都只能在 UI 线程调用(由 ACP 反向请求经 App.OnUI 投递),因为
// 会话、消息与 nextID 都由 UI 线程独占;工具层只拿到返回的快照。
package app

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxBotMessageRunes 是一条跨机器人消息的正文上限;它是交互消息,不是文件传输。
const MaxBotMessageRunes = 8000

// BotOpsInfo 是 bot/list 返回的机器人只读视图。
type BotOpsInfo struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Workspace  string `json:"workspace"`
	Permission string `json:"permission"`
	State      string `json:"state"`
	Self       bool   `json:"self,omitempty"`
}

// BotSendResult 是一次跨机器人发送的结果。
type BotSendResult struct {
	To        BotOpsInfo `json:"to"`
	SessionID int        `json:"sessionId"`
	Queued    bool       `json:"queued"`
}

// BotList 返回当前工作台里的机器人;selfID 标记调用方自己。
func (a *App) BotList(selfID int) []BotOpsInfo {
	out := make([]BotOpsInfo, 0, len(a.Bots))
	for _, b := range a.Bots {
		out = append(out, botOpsInfo(b, b.ID == selfID))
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

// SendBotMessage 把 from 的一条消息发给 to:复用 to 最近一条未归档会话,
// 没有会话就新建一条;to 正在生成时进队列,等这一轮结束再发。
//
// 消息正文带「来自 X」前缀,让目标机器人看到的用户消息自带来源;否则同一个
// 会话里用户与机器人之间的消息无法区分。
func (a *App) SendBotMessage(fromID, toID int, text string) (BotSendResult, error) {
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
	for _, cand := range a.Sessions {
		if cand.BotID == toID && !cand.Archived {
			s = cand
			break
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
	res := BotSendResult{To: botOpsInfo(to, false), SessionID: s.ID}
	if s.Running() {
		s.Queue = append(s.Queue, body)
		s.Updated = a.now()
		a.persist()
		res.Queued = true
		return res, nil
	}
	a.sendText(s, body, nil)
	return res, nil
}

// botOpsInfo 把 Bot 映射成只读快照,状态用界面可读的中文。
func botOpsInfo(b *Bot, self bool) BotOpsInfo {
	return BotOpsInfo{
		ID: b.ID, Name: b.Name, Workspace: b.Workspace,
		Permission: EffectivePermission(b.Permission), State: botStateName(b.State),
		Self: self,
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
