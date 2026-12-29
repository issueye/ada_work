package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// subagentContinueTimeout 是弹窗续聊无回调的收尾上限(批3):
// 引擎同步报错已即时回滚,但异步回调永不回来(进程假死等)
// 不能让卡片永久 running 挡继续。略大于 Supervisor 的
// 31 分钟续聊超时,正常超时先由引擎回调收尾。变量供测试缩短。
var subagentContinueTimeout = 32 * time.Minute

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
		Description    string `json:"description,omitempty"`
		TaskID         string `json:"taskId,omitempty"`
		Status         string `json:"status"`
		// Async/Final/Handle 是批3 异步派发标记:Async 卡在父轮
		// 结束后继续跟踪,Final 是完成回送的最终 details,
		// Handle 是 steer/stop 句柄(派发工具调用 id)。
		Async   bool   `json:"async,omitempty"`
		Final   bool   `json:"final,omitempty"`
		Handle  string `json:"handle,omitempty"`
		Summary string `json:"summary,omitempty"`
		Model   string `json:"model,omitempty"`
		Steps   int    `json:"steps,omitempty"`
		// ToolCalls/Usage 是完成回送的指标与用量(成本归子代理
		// 卡片/收件箱,不计派发轮)。
		ToolCalls int `json:"toolCalls,omitempty"`
		Usage     struct {
			InputTokens  int `json:"inputTokens,omitempty"`
			OutputTokens int `json:"outputTokens,omitempty"`
			CacheRead    int `json:"cacheRead,omitempty"`
		} `json:"usage,omitempty"`
		Error string `json:"error,omitempty"`
		// StageConclusion/Limited 是结构化阶段结论(批 4):宿主汇报
		// 优先读它;旧卡片没有时回退文本标记清洗(退役口径)。
		StageConclusion string `json:"stageConclusion,omitempty"`
		Limited         bool   `json:"limited,omitempty"`
		// 以下字段本结构不消费,但 appendTranscript 等重编码
		// 路径必须原样保留,不能因结构体缺字段把 details
		// 里的计划投影/契约关联/起止时刻丢掉。
		BriefRefs      []string `json:"briefRefs,omitempty"`
		ExpectedOutput string   `json:"expectedOutput,omitempty"`
		Role           string   `json:"role,omitempty"`
		DependsOn      []string `json:"dependsOn,omitempty"`
		JoinCondition  string   `json:"joinCondition,omitempty"`
		Truncated      bool     `json:"truncated,omitempty"`
		StartedAt      string   `json:"startedAt,omitempty"`
		EndedAt        string   `json:"endedAt,omitempty"`
		PlanSteps      []struct {
			ID      string `json:"id,omitempty"`
			Content string `json:"content"`
			Status  string `json:"status,omitempty"`
		} `json:"planSteps,omitempty"`
		Transcript []struct {
			Kind   string `json:"kind"`
			Name   string `json:"name,omitempty"`
			Text   string `json:"text,omitempty"`
			Args   string `json:"args,omitempty"`
			Status string `json:"status,omitempty"`
		} `json:"transcript"`
	} `json:"subagent"`
}

// ContinueSubagent 从任务弹窗继续发消息给该 subagent（批
// 2 入队先行）：先组 continue 信封入队+投影气泡，消费者
// deliverContinueSubagent 投递；失败信封 dead、气泡明示
// 未送达可重试/改道，错误带 ErrUserSendDead。
func (a *App) ContinueSubagent(sessionID, turn int, toolID, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("消息不能为空")
	}
	sess := a.SessionByID(sessionID)
	if sess == nil {
		return errors.New("找不到该子会话的工具卡片")
	}
	coords := MailboxCoords{Turn: turn, ToolID: toolID}
	if _, _, card := a.findSubagentCard(sessionID, turn, toolID); card != nil {
		coords.ChildSessionID = subagentChildID(card)
	}
	sub := a.submitUserSend(sess, text, userSendIntent{kind: "continue", coords: coords})
	return sub.err
}

// deliverContinueSubagent 是续聊消费者投递:子会话上下文
// 保留、档案范围由 agent 进程按落盘记录续跑。发送与完成
// 都回写父消息的工具卡片(details transcript+状态),弹窗
// 实时可见；成功后重建父轮次汇报（批 D），失败保留原汇
// 报口径。onRead 在续聊回复到达时回调（routeNote 已读）。
// 气泡/信封由消费者收尾，本函数不落发送记录。
func (a *App) deliverContinueSubagent(sessionID, turn int, toolID, text string, onRead func()) error {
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
	// 只认 LiveSubagent 真运行(批3):落盘残留的永久 running
	// (引擎同步报错旧账/重启后无回调)不是真运行,修复为失败
	// 后允许续聊,不永久拒绝。
	if card.State == ToolRunning && card.LiveSubagent {
		return errors.New("子代理正在运行,等这一轮结束再继续发")
	}
	if card.State == ToolRunning && !card.LiveSubagent {
		card.State = ToolFailed
		if card.Result == "" {
			card.Result = "子代理上一轮续聊未收尾（进程重启或引擎报错），已按中断处理，可继续发"
		}
	}
	// 与主轮续派互斥（评审中 7）：主轮正在生成时可能正续派
	// 同一子会话（统一继续文本带 childSessionId），抽屉再直发
	// 会并发写同一子会话；同 child 的其它卡片正在运行
	// （新一轮已续派/另一弹窗续聊）同样拒绝。等主轮结束再续聊。
	if sess != nil && sess.Running() {
		return errors.New("主轮正在执行,可能正在续派同一子会话;等主轮结束再从弹窗续聊,避免并发")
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
				if strings.ToLower(c.Name) != "subagent" || subagentChildID(c) != child {
					continue
				}
				// 真运行才互斥:弹窗续聊认 LiveSubagent,主轮
				// 续派认所在轮仍在生成;永久 running 残留不挡。
				if c.LiveSubagent || m.Streaming {
					return errors.New("同一子会话已在另一处运行(主轮续派或弹窗续聊),等它结束再继续发")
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
	prevState, prevDetails, prevResult := card.State, card.Details, card.Result
	appendTranscript("user", text, "running")
	card.State = ToolRunning
	card.LiveSubagent = true
	a.persist()
	started := time.Now()
	// finish 只收尾一次:引擎回调与无回调超时看门狗谁先到谁
	// 收尾,迟到的另一方空操作,不重复追加 transcript/耗时。
	var finishOnce sync.Once
	finish := func(reply string, err error) {
		finishOnce.Do(func() {
			a.apply(func() {
				card.LiveSubagent = false
				card.Took += time.Since(started)
				// 续聊结论同步主轮(对接审计批):此前续聊只回写
				// 卡片 transcript/重建汇报,主轮上下文不知道用户
				// 续聊了什么、子代理回了什么,下一轮对接断裂。
				// 结论入队主队列 note+收件箱里程碑(唯一 key,
				// 不与原完成条目去重碰撞,note dedupe 关联条目
				// ack 标记已汇报),失败同样明示不假成功。
				if sess != nil {
					label := subagentLabel(card)
					noteKind, noteText := MailboxSubagentDone,
						"【用户续聊子代理「"+label+"」结论】\n"+Clip(reply, 2000)+
							"\n(汇报前对照契约条目/预期产出核对,不要只报已完成。)"
					if err != nil {
						noteKind = MailboxSubagentFailed
						noteText = "【用户续聊子代理「" + label + "」失败】" + Clip(err.Error(), 500) +
							"\n(向用户明示失败与未完成项,不要报成已续聊完成。)"
					}
					entryKey := fmt.Sprintf("subagent-continue:%d:%d:%s:%d",
						sess.ID, turn, toolID, a.now().UnixNano())
					a.enqueueMainNote(sess, MailboxEnvelope{
						Kind: noteKind,
						From: MailboxParty{Kind: "subagent", BotID: sess.BotID, SessionID: sess.ID,
							Turn: turn, ToolID: toolID, ChildSessionID: child, Label: label},
						Coords:    MailboxCoords{Turn: turn, ToolID: toolID, ChildSessionID: child},
						DedupeKey: "main-note:" + entryKey,
						Payload:   MailboxPayload{Conclusion: conclusionHead(reply, 280), ReportRef: child},
					}, noteText)
					kind, verb, detail := InboxDone, "续聊完成", conclusionHead(reply, 280)
					if err != nil {
						kind, verb, detail = InboxFailed, "续聊失败", Clip(err.Error(), 280)
					}
					a.recordInbox(InboxEntry{
						Key:       entryKey,
						Kind:      kind, BotID: a.inboxOwnerBot(sess),
						SessionID: sess.ID, Turn: turn, ToolID: toolID,
						ChildSessionID: child,
						Title:          "子任务「" + label + "」" + verb,
						Detail:         detail,
						NoMainNote:     true,
					})
				}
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
				if err == nil && onRead != nil {
					onRead()
				}
				a.persist()
				// 卡片终态落定后再 idle 唤醒消费轮,preamble
				// 后台清单不把已续聊完成误报运行中。
				a.WakeMailboxConsumers()
			})
		})
	}
	if err := eng.ContinueSubagent(bot, child, text, finish); err != nil {
		// 引擎同步报错且无回调(批3):回滚卡片到发送前状态,
		// 不留永久 running 挡继续/抽屉再发;错误明示给点击方。
		// 若引擎已同步回调收尾,finishOnce 已消费,不回滚结局。
		rolled := false
		finishOnce.Do(func() { rolled = true })
		if rolled {
			card.State, card.Details, card.Result = prevState, prevDetails, prevResult
			card.LiveSubagent = false
			a.persist()
		}
		return err
	}
	// 主轮感知同步:用户续聊内容入队主队列 note,与 steer 同口径,
	// 下一轮主轮知道用户已直接纠偏/补充过该子代理。
	if sess != nil {
		a.enqueueMainNote(sess, MailboxEnvelope{
			Kind: MailboxContinue,
			From: MailboxParty{Kind: "user", BotID: sess.BotID, SessionID: sess.ID,
				Turn: turn, ToolID: toolID, ChildSessionID: child},
			Coords: MailboxCoords{Turn: turn, ToolID: toolID, ChildSessionID: child},
		}, "【用户已续聊子代理「"+subagentLabel(card)+"」】"+Clip(text, 500))
	}
	a.persist()
	// 无回调看门狗:超时按失败收尾,卡片转 failed 可再续聊,
	// 不永久 running。正常回调先到时 finishOnce 让它空操作。
	time.AfterFunc(subagentContinueTimeout, func() {
		finish("", errors.New("子会话续聊超时未收尾，已按中断处理，可重新发送"))
	})
	return nil
}
