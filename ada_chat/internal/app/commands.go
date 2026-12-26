package app

import (
	"fmt"
	"strings"
)

// commands.go 是输入区「指令」的宿主侧实现。指令不是往主会话里塞一条
// 伪装成用户的话：摘要走旁聊口径——新开一条 AGENT 旁聊、把原会话
// 记录作为待注入上下文随首轮带过去，生成与结果都在旁聊里，主会话的
// plan/上下文/缓存前缀一概不动。用户认可摘要后可用既有的
// 「带回主会话」把结论纳入主线（BringSideConclusionToMain）。

// summaryTranscriptChars 是摘要带过去的会话记录上限（runes）。
// 长会话只带最近一段并在文首明示省略，不假装读了全文。
const summaryTranscriptChars = 48 << 10

// RunSummaryCommand 对 sessionID 的会话生成摘要：新开旁聊并切过去
// 发送摘要请求，返回旁聊会话。原会话为空或不存在时报错，不建空旁聊。
func (a *App) RunSummaryCommand(sessionID int) (*Session, error) {
	src := a.SessionByID(sessionID)
	if src == nil {
		return nil, fmt.Errorf("会话不存在")
	}
	if src.BotID == 0 || a.BotByID(src.BotID) == nil {
		return nil, fmt.Errorf("这个会话没有绑定的机器人")
	}
	transcript := summaryTranscript(src)
	if strings.TrimSpace(transcript) == "" {
		return nil, fmt.Errorf("这个会话还没有可摘要的内容")
	}
	side, err := a.NewSideSessionMode(src.BotID, ExecModeAgent)
	if err != nil {
		return nil, err
	}
	side.PendingContext = []string{
		"【指令 · 摘要】以下是会话「" + src.Title + "」的记录，请只依据它摘要，不要调用工具、不要续做其中的任务：\n\n" + transcript,
	}
	a.sendText(side, "请摘要随附的会话记录，按「目标 / 进展 / 关键结论 / 未完成 / 下一步」输出；记录里没有的不要编。", nil)
	// sendText 会用首条消息定标题,摘要旁聊的标题在发送后定死。
	side.Title = Clip("摘要 · "+src.Title, 48)
	side.Preview = "指令 · 摘要（旁聊，不影响主会话）"
	a.persist()
	return side, nil
}

// summaryTranscript 把会话拼成给摘要旁聊的记录：用户/助手正文为主，
// 汇报结论与工具名作佐证，工具结果只带截断摘要。超限保留最近一段。
func summaryTranscript(s *Session) string {
	var parts []string
	for _, m := range s.Messages {
		if m == nil {
			continue
		}
		var b strings.Builder
		switch m.Role {
		case RoleUser:
			if strings.TrimSpace(m.Text) == "" {
				continue
			}
			b.WriteString("用户：")
			b.WriteString(strings.TrimSpace(m.Text))
		case RoleAssistant:
			text := strings.TrimSpace(m.Text)
			if m.Report != nil && strings.TrimSpace(m.Report.Conclusion) != "" {
				text = strings.TrimSpace(m.Report.Conclusion)
			}
			if text == "" && len(m.Tools) == 0 {
				continue
			}
			b.WriteString("助手：")
			b.WriteString(text)
			if m.Report != nil {
				for _, u := range m.Report.Unfinished {
					b.WriteString("\n- 未完成：" + u)
				}
			}
			for _, c := range m.Tools {
				if c == nil {
					continue
				}
				b.WriteString("\n  [工具 " + c.Name + " " + toolStateText(c.State) + "] " + clipRunes(c.Result, 240))
			}
		default:
			continue
		}
		parts = append(parts, b.String())
	}
	joined := strings.Join(parts, "\n\n")
	if r := []rune(joined); len(r) > summaryTranscriptChars {
		joined = "…（更早的对话已省略，以下是最近一段）\n\n" + string(r[len(r)-summaryTranscriptChars:])
	}
	return joined
}
