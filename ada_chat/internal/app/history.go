package app

// HistoryPrompt 把「最后一条用户消息之前」的会话压成给新 agent 会话的上下文。
//
// ACP agent 的会话在进程内存里;宿主重启后新会话没有旧 transcript。宿主的
// 对话记录还在 state.json,所以首条消息重建 agent 会话时把历史作为一段
// preamble 发过去。它不是界面消息,只用于让模型接上之前的讨论。
//
// 只保留最近的内容(总量约 12K runes),工具调用只带名字、状态与结果摘要,
// 避免把整页日志重新塞进上下文。

import (
	"strings"
)

const historyPromptChars = 12 << 10

func (a *App) HistoryPrompt(sessionID int) string {
	s := a.SessionByID(sessionID)
	if s == nil {
		return ""
	}
	lastUser := -1
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i].Role == RoleUser {
			lastUser = i
			break
		}
	}
	if lastUser <= 0 {
		return ""
	}
	var parts []string
	for i := 0; i < lastUser; i++ {
		m := s.Messages[i]
		if m == nil {
			continue
		}
		role := "助手"
		if m.Role == RoleUser {
			role = "用户"
		}
		var b strings.Builder
		b.WriteString(role)
		b.WriteString(": ")
		b.WriteString(m.Text)
		if m.Role == RoleAssistant {
			for _, c := range m.Tools {
				if c == nil {
					continue
				}
				b.WriteString("\n  [工具 ")
				b.WriteString(c.Name)
				b.WriteString(" ")
				b.WriteString(toolStateText(c.State))
				b.WriteString("] ")
				b.WriteString(clipRunes(c.Result, 240))
			}
		}
		parts = append(parts, b.String())
	}
	joined := strings.Join(parts, "\n\n")
	if len([]rune(joined)) > historyPromptChars {
		r := []rune(joined)
		joined = "…（更早的对话已省略）\n\n" + string(r[len(r)-historyPromptChars:])
	}
	return joined
}

// TakeHistoryPrompt 取走本轮预先算好的历史 preamble;只在新建 agent
// 会话时由 bot 调用。取走后清空,避免下一轮误用。
func (a *App) TakeHistoryPrompt(sessionID int) string {
	s := a.SessionByID(sessionID)
	if s == nil || s.PendingHistory == "" {
		return ""
	}
	h := s.PendingHistory
	s.PendingHistory = ""
	return h
}

func toolStateText(st ToolState) string {
	switch st {
	case ToolRunning:
		return "运行中"
	case ToolFailed:
		return "失败"
	default:
		return "完成"
	}
}

func clipRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
