package main

import (
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/egoist/mygo"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// turnNotice 是一轮成功完成后交给系统通知的数据；只含展示用标题与回复摘要，
// 不含访问令牌、完整工具输出或本地配置。
type turnNotice struct {
	ID        string
	SessionID string
	Title     string
	Subtitle  string
	Body      string
	Group     string
}

// messageNotifier 是 App 对系统通知的最小依赖；测试注入内存记录器，
// 生产由 main 注入 mygoMessageNotifier。
type messageNotifier interface {
	Notify(turnNotice)
}

// mygoMessageNotifier 使用 MyGo 的本地通知：Android 首条会申请通知权限，
// 完成后由系统发提示音/横幅；点击通知回到对应会话。
type mygoMessageNotifier struct {
	open func(sessionID string)
}

func newMyGoMessageNotifier(open func(sessionID string)) messageNotifier {
	return &mygoMessageNotifier{open: open}
}

func (n *mygoMessageNotifier) Notify(msg turnNotice) {
	if !mygo.NotificationsSupported() {
		return
	}
	note := mygo.NewNotification(mygo.NotificationOptions{
		ID:       msg.ID,
		Group:    msg.Group,
		Title:    msg.Title,
		Subtitle: msg.Subtitle,
		Body:     msg.Body,
	})
	note.OnClick(func() {
		note.Close()
		if n.open != nil && strings.TrimSpace(msg.SessionID) != "" {
			n.open(msg.SessionID)
		}
	})
	go func() {
		if err := note.Show(); err != nil && !errors.Is(err, mygo.ErrNotificationsDenied) {
			log.Printf("[notify] 会话完成提示发送失败: %v", err)
		}
	}()
}

// notifyTurnCompleted 在成功轮次结束后发一次消息提示。turnID 是首选幂等键：
// 手机自己发起的 Prompt 返回值与实时 turn/end 可能先后到达，两者同 ID 只提示一次。
func (a *app) notifyTurnCompleted(st *chatState, turnID string) {
	if a == nil || st == nil {
		return
	}
	turnID = strings.TrimSpace(turnID)
	if turnID != "" {
		if st.lastNotifiedTurn == turnID {
			return
		}
		st.lastNotifiedTurn = turnID
	}
	// 不在看着该会话时标未读点（与系统通知相互独立，通知器未注入也标）。
	a.markUnreadIfAway(st)
	if a.notifier == nil {
		return
	}
	bot := strings.TrimSpace(st.botName.Peek())
	if bot == "" {
		bot = a.botTitleFor(st.sessionID, control.SessionInfo{ID: st.sessionID})
	}
	title := "A哒 · 回复完成"
	if bot != "" {
		title = bot + " · 回复完成"
	}
	body := assistantNoticePreview(st)
	key := turnID
	if key == "" {
		key = "latest"
	}
	a.notifier.Notify(turnNotice{
		ID:        "ada-turn/" + st.sessionID + "/" + key,
		SessionID: st.sessionID,
		Title:     title,
		Subtitle:  strings.TrimSpace(st.title.Peek()),
		Body:      body,
		Group:     "ada/" + st.sessionID,
	})
}

// notifyPending 在权限审批/提问到达时提醒用户：正看着该会话且应用在前台时
// 卡片就在眼前，不发通知；其他情况（别的页面、别的会话、后台）发本地通知，
// 点击直达会话。kind 是「需要审批」或「提问」，detail 是一行摘要。
func (a *app) notifyPending(sessionID, kind, detail string) {
	if a == nil {
		return
	}
	// 审批/提问到达自动停止朗读，先处理待确认事项；与是否发
	// 系统通知无关，正看着该会话时也要停。
	a.stopSpeech()
	if a.notifier == nil || sessionID == "" {
		return
	}
	viewing := a.appActive.Peek() && a.screen.Peek() == int(screenChat) &&
		a.currentChat.Peek() != nil && a.currentChat.Peek().sessionID == sessionID
	if viewing {
		return
	}
	body := strings.TrimSpace(detail)
	if body == "" {
		body = "点开处理"
	}
	a.notifier.Notify(turnNotice{
		ID:        "ada-pending/" + sessionID + "/" + kind,
		SessionID: sessionID,
		Title:     "A哒 · 需要你处理",
		Subtitle:  kind,
		Body:      oneLine(body, 140),
		Group:     "ada/" + sessionID,
	})
}

// assistantNoticePreview 取最终报告（或兼容的整段助手正文）作为通知摘要。
func assistantNoticePreview(st *chatState) string {
	m := st.lastAssistant
	if m == nil {
		return "回复已完成，点击查看。"
	}
	text := ""
	if block := finalTextBlock(m); block != nil {
		text = block.text.Peek()
	}
	if strings.TrimSpace(text) == "" {
		text = m.text.Peek()
	}
	if preview := oneLine(text, 140); preview != "" {
		return preview
	}
	return "回复已完成，点击查看。"
}

// turnStoppedByUser 判断一轮是否被用户主动中止。agent-control 取消时返回
// StopReason "cancelled"；历史/其它来源可能写成 "canceled" 或 "aborted"。
func turnStoppedByUser(stopReason string) bool {
	switch strings.ToLower(strings.TrimSpace(stopReason)) {
	case "cancelled", "canceled", "aborted":
		return true
	default:
		return false
	}
}

// isSuccessfulTurnEnd 只把 done（以及旧格式缺省 state）当作完成；用户停止的
// aborted 轮次不发送“已完成”提示。
func isSuccessfulTurnEnd(raw []byte) bool {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return true
	}
	var info struct {
		State string `json:"state"`
	}
	if json.Unmarshal(raw, &info) != nil {
		return false
	}
	return info.State == "" || info.State == "done"
}
