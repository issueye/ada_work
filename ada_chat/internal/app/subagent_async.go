package app

// 批3 异步子代理与 steer 通道(桌面侧)。
//
// 异步派发:工具结果 ok+details.async/running 表示已登记后台
// 运行,卡片 LiveSubagent=true 在父轮结束后继续跟踪;进度与
// 完成回送(final details)经 NoteAsyncSubagentProgress 落卡,
// 不复活已收尾轮次的其它更新。完成时:卡片终态+收件箱里程碑
// (合并汇报到主会话)+父会话 PendingContext 结论(下一轮
// preamble 带给模型,发送确认/回滚走既有注入机制)+绑定的
// 排队消息触发。成本口径:异步用量归卡片/收件箱,不计派发轮。
//
// steer/stop:运行中/排队子代理可发消息,送达状态明示
// (delivered 已写入子会话下一步读到/queued 已排入待子会话
// 建好后写入/失败报错),不假成功。孤儿:删会话/删机器人时
// 逐个停其活跃子代理;进程重启后 LiveSubagent 不落盘,旧卡
// 按中断残留展示,不冒充运行中。

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// BotSteerEngine 是 steer/stop 的可选引擎扩展:按句柄(派发
// 工具调用 id)或子会话 id 寻址运行中子代理。不实现时明示
// 不支持,不静默丢消息。
type BotSteerEngine interface {
	SteerSubagent(b *Bot, handleID, childSessionID, text string) (string, error)
	StopSubagent(b *Bot, handleID, childSessionID string) (bool, error)
}

// subagentDetailsOf 解析卡片 details;失败返回零值+false。
func subagentDetailsOf(c *ToolCall) (subagentCardDetails, bool) {
	var d subagentCardDetails
	if c == nil || json.Unmarshal([]byte(c.Details), &d) != nil {
		return d, false
	}
	return d, true
}

// isAsyncSubagentCard 判定卡片是异步派发(details.async)。
func isAsyncSubagentCard(c *ToolCall) bool {
	d, ok := subagentDetailsOf(c)
	return ok && d.Subagent.Async
}

// findSubagentCard 按会话/轮次/卡片 id 找卡片与归属。
func (a *App) findSubagentCard(sessionID, turn int, toolID string) (*Session, *Message, *ToolCall) {
	for _, s := range a.Sessions {
		if s == nil || s.ID != sessionID {
			continue
		}
		for _, m := range s.Messages {
			if m == nil || m.ID != turn {
				continue
			}
			for _, c := range m.Tools {
				if c != nil && c.ID == toolID {
					return s, m, c
				}
			}
			return s, m, nil
		}
		return s, nil, nil
	}
	return nil, nil, nil
}

// steerNoteKey 是送达状态记录的键(会话/卡片)。
func steerNoteKey(sessionID int, toolID string) string {
	return fmt.Sprintf("%d/%s", sessionID, toolID)
}

// SubagentSteerNote 返回该卡片最近一次 steer/stop 的送达
// 状态明示(瞬时,不落盘);无记录为空。
func (a *App) SubagentSteerNote(sessionID int, toolID string) string {
	if a == nil || a.subagentSteerNotes == nil {
		return ""
	}
	return a.subagentSteerNotes[steerNoteKey(sessionID, toolID)]
}

func (a *App) setSteerNote(sessionID int, toolID, note string) {
	if a.subagentSteerNotes == nil {
		a.subagentSteerNotes = map[string]string{}
	}
	a.subagentSteerNotes[steerNoteKey(sessionID, toolID)] = note
}

// SteerSubagent 给运行中/排队子代理发消息,返回送达状态
// (delivered/queued)。已结束/找不到/引擎不支持明示报错;
// 成功时把消息记进卡片 transcript(进度快照随后以子会话
// 真实记录覆盖)并留送达状态供面板/抽屉展示。
func (a *App) SteerSubagent(sessionID, turn int, toolID, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New("消息不能为空")
	}
	eng, ok := a.Engine.(BotSteerEngine)
	if !ok || eng == nil {
		return "", errors.New("当前引擎不支持运行中发消息(steer)")
	}
	sess, _, card := a.findSubagentCard(sessionID, turn, toolID)
	if sess == nil || card == nil {
		return "", errors.New("找不到该子代理卡片")
	}
	if card.State != ToolRunning {
		return "", errors.New("该子代理已结束,不能 steer;可续聊/续派同一子会话")
	}
	bot := a.BotByID(sess.BotID)
	if bot == nil {
		return "", errors.New("找不到该子代理所属机器人")
	}
	child := subagentChildID(card)
	delivery, err := eng.SteerSubagent(bot, toolID, child, text)
	if err != nil {
		a.setSteerNote(sessionID, toolID, "发送失败:"+err.Error())
		return "", err
	}
	note := "已送达子会话,下一步读到"
	if delivery == "queued" {
		note = "已排入,子代理启动后送达"
	}
	a.setSteerNote(sessionID, toolID, note)
	a.appendCardTranscript(card, "user", "【补充/纠正 · "+note+"】\n"+text)
	// 编排者下一轮也要知道用户纠偏过:进待注入上下文,
	// 与完成结论同一通道,不另开一轮。
	sess.PendingContext = append(sess.PendingContext,
		"【用户已 steer 子代理「"+subagentLabel(card)+"」("+note+")】"+Clip(text, 500))
	a.persist()
	return delivery, nil
}

// StopSubagent 单独停止一条运行中子代理,不连带父轮。
// 返回是否真找到并发出取消;最终状态由完成回送/工具结果
// 收尾(stopped),这里只明示已请求。
func (a *App) StopSubagent(sessionID, turn int, toolID string) (bool, error) {
	eng, ok := a.Engine.(BotSteerEngine)
	if !ok || eng == nil {
		return false, errors.New("当前引擎不支持单独停止子代理")
	}
	sess, _, card := a.findSubagentCard(sessionID, turn, toolID)
	if sess == nil || card == nil {
		return false, errors.New("找不到该子代理卡片")
	}
	if card.State != ToolRunning {
		return false, errors.New("该子代理已结束,无需停止")
	}
	bot := a.BotByID(sess.BotID)
	if bot == nil {
		return false, errors.New("找不到该子代理所属机器人")
	}
	stopped, err := eng.StopSubagent(bot, toolID, subagentChildID(card))
	if err != nil {
		a.setSteerNote(sessionID, toolID, "停止失败:"+err.Error())
		return false, err
	}
	if stopped {
		a.setSteerNote(sessionID, toolID, "已请求停止,等待收尾")
	} else {
		a.setSteerNote(sessionID, toolID, "未找到运行中的该子代理(可能刚结束)")
	}
	return stopped, nil
}

// appendCardTranscript 往卡片 details transcript 追加一条
// 本地记录(steer 明示);进度快照到达后以子会话真实记录为准。
func (a *App) appendCardTranscript(card *ToolCall, kind, body string) {
	var d subagentCardDetails
	if json.Unmarshal([]byte(card.Details), &d) != nil {
		return
	}
	d.Subagent.Transcript = append(d.Subagent.Transcript, struct {
		Kind   string `json:"kind"`
		Name   string `json:"name,omitempty"`
		Text   string `json:"text,omitempty"`
		Args   string `json:"args,omitempty"`
		Status string `json:"status,omitempty"`
	}{Kind: kind, Text: body})
	if raw, err := json.Marshal(d); err == nil {
		card.Details = string(raw)
	}
}

// NoteAsyncSubagentProgress 落一条异步子代理进度/完成回送。
// 只认已有 async 卡片:父会话已删/卡片不存在时完成仍记收件箱
// (孤儿不静默丢),不复活会话。final 时收尾卡片、记收件箱、
// 结论进父会话待注入、触发绑定排队消息。
func (a *App) NoteAsyncSubagentProgress(botID, turn int, ev ToolEvent) {
	a.apply(func() {
		m, s := a.botTurn(botID, turn)
		var card *ToolCall
		if m != nil {
			for _, c := range m.Tools {
				if c != nil && c.ID == ev.ID {
					card = c
					break
				}
			}
		}
		var d subagentCardDetails
		if json.Unmarshal([]byte(ev.Details), &d) != nil || !d.Subagent.Async {
			return
		}
		if card == nil {
			// 孤儿完成:父会话/卡片已删,只记收件箱明示,
			// 不重建会话、不假装已汇报到原会话。
			if d.Subagent.Final {
				title := d.Subagent.Description
				if title == "" {
					title = "子任务"
				}
				a.recordInbox(InboxEntry{
					Key:   fmt.Sprintf("subagent-orphan:%d:%d:%s", botID, turn, ev.ID),
					Kind:  inboxKindOfStatus(d.Subagent.Status),
					BotID: botID, Turn: turn, ToolID: ev.ID,
					ChildSessionID: d.Subagent.ChildSessionID,
					Title:          "子任务「" + Clip(title, 80) + "」" + inboxVerbOfStatus(d.Subagent.Status) + "(原会话已删)",
					Detail:         Clip(firstNonEmptyStr(d.Subagent.Summary, d.Subagent.Error), 300),
				})
				a.FlushInbox()
			}
			return
		}
		if ev.Details != "" {
			// 保留本地 steer 明示条目:进度快照 transcript 以
			// 子会话为准,但本地「已排入」条目在 flush 前可能
			// 还不在子会话记录里,合并去重保留。
			card.Details = mergeSteerTranscript(card.Details, ev.Details)
		}
		if !d.Subagent.Final {
			card.State = ToolRunning
			card.LiveSubagent = true
			a.persist()
			return
		}
		// 完成回送收尾。
		card.LiveSubagent = false
		switch strings.ToLower(d.Subagent.Status) {
		case "ok", "done", "completed":
			card.State = ToolDone
		default:
			card.State = ToolFailed
		}
		summary := strings.TrimSpace(d.Subagent.Summary)
		if summary == "" {
			summary = strings.TrimSpace(d.Subagent.StageConclusion)
		}
		if summary != "" {
			card.Result = "[" + d.Subagent.Status + "] " + subagentLabel(card) + "\n" + summary
		} else if d.Subagent.Error != "" {
			card.Result = "[" + d.Subagent.Status + "] " + d.Subagent.Error
		}
		a.setSteerNote(s.ID, card.ID, "")
		a.recordSubagentInbox(s, m, card)
		// 结论回送父会话:下一轮 preamble 带给模型(发送确认/
		// 回滚走 PendingContext 既有机制),用户侧合并汇报走
		// 收件箱。失败也回送,明示状态不假成功。
		note := "【后台子代理「" + subagentLabel(card) + "」" +
			inboxVerbOfStatus(d.Subagent.Status) + "】"
		if summary != "" {
			note += "\n" + Clip(summary, 2000)
		} else if d.Subagent.Error != "" {
			note += "\n" + Clip(d.Subagent.Error, 500)
		}
		if u := d.Subagent.Usage; u.InputTokens > 0 || u.OutputTokens > 0 {
			note += fmt.Sprintf("\n(用量 输入 %d · 输出 %d token,归子代理不计派发轮)",
				u.InputTokens, u.OutputTokens)
		}
		s.PendingContext = append(s.PendingContext, note)
		s.Updated = a.now()
		if s.ID != a.ActiveID {
			s.Unread++
		}
		a.persist()
		a.FlushInbox()
		// 依赖结果的排队消息:绑定目标已终态,触发发送。
		if eng := a.Engine; eng != nil && !s.Running() {
			a.drainQueue(s, eng)
		}
	})
}

// mergeSteerTranscript 把旧 details 里本地 steer 明示条目
// 合并进新快照:新 transcript 已含同文(子会话真实记录)时
// 不重复;解析失败原样用新快照。
func mergeSteerTranscript(oldRaw, newRaw string) string {
	var oldD, newD subagentCardDetails
	if json.Unmarshal([]byte(oldRaw), &oldD) != nil ||
		json.Unmarshal([]byte(newRaw), &newD) != nil {
		return newRaw
	}
	for _, e := range oldD.Subagent.Transcript {
		if !strings.Contains(e.Text, "【补充/纠正 ·") {
			continue
		}
		found := false
		for _, n := range newD.Subagent.Transcript {
			if strings.Contains(n.Text, strings.TrimSpace(strings.SplitN(e.Text, "\n", 2)[min(1, len(strings.SplitN(e.Text, "\n", 2))-1)])) && n.Kind == "user" {
				found = true
				break
			}
		}
		if !found {
			newD.Subagent.Transcript = append(newD.Subagent.Transcript, e)
		}
	}
	// details 全量字段以新快照为准,但 subagentCardDetails
	// 不是全字段结构,重编码会丢 briefRefs 等——只在真有
	// 本地条目要合并时才重编码,且先把新快照未知字段保留:
	// 用 map 合并 transcript 一个字段。
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(newRaw), &m) != nil {
		return newRaw
	}
	var sub map[string]json.RawMessage
	if json.Unmarshal(m["subagent"], &sub) != nil {
		return newRaw
	}
	raw, err := json.Marshal(newD.Subagent.Transcript)
	if err != nil {
		return newRaw
	}
	sub["transcript"] = raw
	subRaw, err := json.Marshal(sub)
	if err != nil {
		return newRaw
	}
	m["subagent"] = subRaw
	out, err := json.Marshal(m)
	if err != nil {
		return newRaw
	}
	return string(out)
}

func inboxKindOfStatus(status string) string {
	switch strings.ToLower(status) {
	case "ok", "done", "completed":
		return InboxDone
	}
	return InboxFailed
}

func inboxVerbOfStatus(status string) string {
	switch strings.ToLower(status) {
	case "ok", "done", "completed":
		return "完成"
	case "stopped", "cancelled", "canceled":
		return "已停止"
	case "timeout":
		return "已超时"
	}
	return "失败"
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// stopSessionSubagents 停掉一个会话全部活跃子代理(删会话/
// 删机器人孤儿处理):逐个发取消,失败不阻塞删除但返回计数
// 供调用方明示。引擎不支持时返回 0。
func (a *App) stopSessionSubagents(s *Session) int {
	eng, ok := a.Engine.(BotSteerEngine)
	if !ok || eng == nil || s == nil {
		return 0
	}
	bot := a.BotByID(s.BotID)
	if bot == nil {
		return 0
	}
	n := 0
	for _, m := range s.Messages {
		if m == nil {
			continue
		}
		for _, c := range m.Tools {
			if c == nil || c.State != ToolRunning ||
				!strings.EqualFold(c.Name, "subagent") {
				continue
			}
			if stopped, err := eng.StopSubagent(bot, c.ID, subagentChildID(c)); err == nil && stopped {
				n++
			}
		}
	}
	return n
}

// SubagentParentOf 按子会话 id 反查父卡片(审批冒泡用):
// 子代理工具审批的 sessionId 是子会话,桌面据此把审批面板
// 归到父机器人/轮次并标明子代理,不再因无绑定自动拒绝。
func (a *App) SubagentParentOf(childSessionID string) (botID, turn, sessionID int, label string, ok bool) {
	childSessionID = strings.TrimSpace(childSessionID)
	if a == nil || childSessionID == "" {
		return 0, 0, 0, "", false
	}
	for _, s := range a.Sessions {
		if s == nil {
			continue
		}
		for _, m := range s.Messages {
			if m == nil {
				continue
			}
			for _, c := range m.Tools {
				if c != nil && strings.EqualFold(c.Name, "subagent") &&
					subagentChildID(c) == childSessionID {
					return s.BotID, m.ID, s.ID, subagentLabel(c), true
				}
			}
		}
	}
	return 0, 0, 0, "", false
}

// asyncSubagentPreamble 是 preamble 段:本会话后台子代理
// 现状(运行中清单),防模型重复派发/误以为已完成。已完成
// 结论走 PendingContext 回送,不在此重复。
func (a *App) asyncSubagentPreamble(s *Session) string {
	if s == nil {
		return ""
	}
	var lines []string
	for _, m := range s.Messages {
		if m == nil {
			continue
		}
		for _, c := range m.Tools {
			if c == nil || c.State != ToolRunning || !isAsyncSubagentCard(c) {
				continue
			}
			line := "- 「" + subagentLabel(c) + "」后台运行中"
			if child := subagentChildID(c); child != "" {
				line += "(子会话 " + child + ")"
			}
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "【后台子代理】以下子任务已异步派发、尚未完成,不要重复派发同一任务,也不要宣称其已完成;完成结论会经收件箱/下一轮上下文回送:\n" +
		strings.Join(lines, "\n")
}

// subagentTaskDone 判定排队绑定目标是否已终态:按 taskId
// 或卡片 id 匹配;目标卡片不存在视为已解除(不永久卡队列,
// 结论缺失会在对话里可见)。
func (s *Session) subagentTaskDone(key string) bool {
	if s == nil || key == "" {
		return true
	}
	found := false
	for _, m := range s.Messages {
		if m == nil {
			continue
		}
		for _, c := range m.Tools {
			if c == nil || !strings.EqualFold(c.Name, "subagent") {
				continue
			}
			d, _ := subagentDetailsOf(c)
			var args struct {
				TaskID string `json:"taskId"`
			}
			_ = json.Unmarshal([]byte(c.Args), &args)
			if c.ID != key && d.Subagent.TaskID != key && args.TaskID != key {
				continue
			}
			found = true
			if c.State == ToolRunning {
				return false
			}
		}
	}
	_ = found
	return true
}
