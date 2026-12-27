package app

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// BotSubagentEngine 是子会话续聊的可选引擎扩展:把一条消息直发到
// 既有子会话(带上下文续跑),完成时回调正文或错误。不实现时
// ContinueSubagent 明示不支持,不静默丢消息。
type BotSubagentEngine interface {
	ContinueSubagent(b *Bot, childSessionID, text string, done func(text string, err error)) error
}

type subagentCardDetails struct {
	Subagent struct {
		ChildSessionID string `json:"childSessionId"`
		Agent          string `json:"agent"`
		Status         string `json:"status"`
		// StageConclusion/Limited 是结构化阶段结论(批 4):宿主汇报
		// 优先读它;旧卡片没有时回退文本标记清洗(退役口径)。
		StageConclusion string `json:"stageConclusion,omitempty"`
		Limited         bool   `json:"limited,omitempty"`
		Transcript      []struct {
			Kind   string `json:"kind"`
			Name   string `json:"name,omitempty"`
			Text   string `json:"text,omitempty"`
			Args   string `json:"args,omitempty"`
			Status string `json:"status,omitempty"`
		} `json:"transcript"`
	} `json:"subagent"`
}

// ContinueSubagent 从子会话抽屉继续发消息给该 subagent:子会话
// 上下文保留、档案范围由 agent 进程按落盘记录续跑。发送与完成
// 都回写父消息的工具卡片(details transcript+状态),抽屉实时可见；
// 成功后重建父轮次汇报（批 D），失败保留原汇报口径。
func (a *App) ContinueSubagent(sessionID, turn int, toolID, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("消息不能为空")
	}
	eng, ok := a.Engine.(BotSubagentEngine)
	if !ok || eng == nil {
		return errors.New("当前引擎不支持子会话续聊")
	}
	var (
		bot   *Bot
		sess  *Session
		msg   *Message
		card  *ToolCall
		child string
	)
	for _, s := range a.Sessions {
		if s.ID != sessionID {
			continue
		}
		bot = a.BotByID(s.BotID)
		sess = s
		for _, m := range s.Messages {
			if m.ID != turn {
				continue
			}
			msg = m
			for _, c := range m.Tools {
				if c.ID == toolID {
					card = c
				}
			}
		}
	}
	if bot == nil || card == nil {
		return errors.New("找不到该子会话的工具卡片")
	}
	var d subagentCardDetails
	if json.Unmarshal([]byte(card.Details), &d) != nil || d.Subagent.ChildSessionID == "" {
		return errors.New("该工具卡片没有子会话 id,不能续聊")
	}
	child = d.Subagent.ChildSessionID
	if strings.EqualFold(d.Subagent.Status, "running") || card.State == ToolRunning {
		return errors.New("子代理正在运行,等这一轮结束再继续发")
	}
	// 与主轮续派互斥（评审中 7）：主轮正在生成时可能正续派
	// 同一子会话（统一继续文本带 childSessionId），抽屉再直发
	// 会并发写同一子会话；同 child 的其它卡片正在运行
	// （新一轮已续派/另一抽屉续聊）同样拒绝。等主轮结束再续聊。
	if sess != nil && sess.Running() {
		return errors.New("主轮正在执行,可能正在续派同一子会话;等主轮结束再从抽屉续聊,避免并发")
	}
	if sess != nil {
		for _, m := range sess.Messages {
			if m == nil {
				continue
			}
			for _, c := range m.Tools {
				if c == nil || c == card || c.State != ToolRunning {
					continue
				}
				if strings.ToLower(c.Name) == "subagent" && subagentChildID(c) == child {
					return errors.New("同一子会话已在另一处运行(主轮续派或抽屉续聊),等它结束再继续发")
				}
			}
		}
	}
	appendTranscript := func(kind, body, status string) {
		var cur subagentCardDetails
		if json.Unmarshal([]byte(card.Details), &cur) != nil {
			cur = d
		}
		cur.Subagent.Status = status
		if body != "" {
			cur.Subagent.Transcript = append(cur.Subagent.Transcript, struct {
				Kind   string `json:"kind"`
				Name   string `json:"name,omitempty"`
				Text   string `json:"text,omitempty"`
				Args   string `json:"args,omitempty"`
				Status string `json:"status,omitempty"`
			}{Kind: kind, Text: body})
		}
		if raw, err := json.Marshal(cur); err == nil {
			card.Details = string(raw)
		}
	}
	appendTranscript("user", text, "running")
	card.State = ToolRunning
	a.persist()
	started := time.Now()
	return eng.ContinueSubagent(bot, child, text, func(reply string, err error) {
		a.apply(func() {
			card.Took += time.Since(started)
			if err != nil {
				card.State = ToolFailed
				appendTranscript("assistant", "续聊失败："+err.Error(), "error")
			} else {
				card.State = ToolDone
				if strings.TrimSpace(reply) == "" {
					reply = "（子代理本轮没有产出文本）"
				}
				appendTranscript("assistant", reply, "ok")
				card.Result += "\n\n【续聊】" + reply
				// 结构化阶段结论同步续聊结论(评审低 12):汇报优先
				// 读 Details.stageConclusion,不更新会停在旧阶段。
				var cur subagentCardDetails
				if json.Unmarshal([]byte(card.Details), &cur) == nil {
					cur.Subagent.StageConclusion = reply
					cur.Subagent.Limited = false
					if raw, err := json.Marshal(cur); err == nil {
						card.Details = string(raw)
					}
				}
				// 续聊成功后重建父轮次汇报（批 D）：失败子任务
				// 转完成，未完成/契约核对/已收集结论现算，
				// 不留过期「子任务未完成」与继续入口。
				a.rebuildExecReport(sess, msg)
			}
			a.persist()
		})
	})
}
