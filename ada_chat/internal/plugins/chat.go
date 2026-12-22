package plugins

// 面向界面的按机器人对话服务：宠物等 UI 插件通过 host.chat.send 以用户身份
// 向指定机器人发一条消息，再用 host.chat.read 读回最近几条对话内容。
//
// 边界：
//   - 只在 UI 线程读写会话（经 h.onUI 投递），插件拿到的都是只读快照；
//   - 发送复用 App.SendChatMessage：复用/新建机器人最近一条普通会话，忙时排队，
//     与输入框发送同一条路径；不暴露切换当前会话、删除消息等能力；
//   - 能力白名单仍由 plugin.json 声明（host.chat.send / host.chat.read）。

import (
	"fmt"

	"ada_chat/internal/app"
)

// ChatSendInput 是 host.chat.send 的入参。
type ChatSendInput struct {
	BotID int    `json:"botId"`
	Text  string `json:"text"`
}

// ChatReadInput 是 host.chat.read 的入参；SessionID 为 0 表示取该机器人最近会话。
// AllSessions=true 时把该机器人所有会话的最近消息按时间合并（忽略 SessionID）。
type ChatReadInput struct {
	BotID       int  `json:"botId"`
	SessionID   int  `json:"sessionId,omitempty"`
	Limit       int  `json:"limit,omitempty"`
	AllSessions bool `json:"allSessions,omitempty"`
}

// exposeChat 暴露按机器人发送/读取对话的宿主服务。
func (h *Host) exposeChat() {
	_ = h.adat.ExposeHost("host", "chat.send", h.chatSend)
	_ = h.adat.ExposeHost("host", "chat.read", h.chatRead)
}

func (h *Host) chatSend(in ChatSendInput) (app.ChatSendResult, error) {
	var (
		out app.ChatSendResult
		err error
	)
	if h.app == nil {
		return out, fmt.Errorf("宿主应用不可用")
	}
	if !h.onUI(func() { out, err = h.app.SendChatMessage(in.BotID, in.Text) }) {
		return out, fmt.Errorf("宿主忙，消息未发送")
	}
	return out, err
}

func (h *Host) chatRead(in ChatReadInput) (app.ChatReadResult, error) {
	var (
		out app.ChatReadResult
		err error
	)
	if h.app == nil {
		return out, fmt.Errorf("宿主应用不可用")
	}
	if !h.onUI(func() {
		if in.AllSessions {
			out, err = h.app.ReadChatAll(in.BotID, in.Limit)
		} else {
			out, err = h.app.ReadChat(in.BotID, in.SessionID, in.Limit)
		}
	}) {
		return out, fmt.Errorf("宿主忙，读取失败")
	}
	return out, err
}
