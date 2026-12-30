package app

// 批3 异步子代理与 steer 通道(桌面侧)。
//
// 异步派发:工具结果 ok+details.async/running 表示已登记后台
// 运行,卡片 LiveSubagent=true 在父轮结束后继续跟踪;进度与
// 完成回送(final details)经 NoteAsyncSubagentProgress 落卡,
// 不复活已收尾轮次的其它更新。完成时:卡片终态+收件箱里程碑
// +父会话主队列完成 note(结论首句+核对摘要+reportRef 引
// 全文,dedupe 入队去重永不丢;轮次边界 claim 拼 preamble
// 或 idle 消费轮真汇报,ack/release 见 mailbox_consume.go)
// +绑定的排队消息触发。成本口径:异步用量归卡片/收件箱,
// 不计派发轮。
//
// 计划回送(Jessica 口径:主轮只管任务管理与派发,不挂在
// 计划等待上):派发登记释放指令由 agent 层 robot-dispatch
// 轮内注入(下沉批A2)——主轮先回复已派发就结束本轮,不等
// 计划、不编造计划。子代理计划信号(首段
// 发言或 plan_set)到达/变化时异步回送:收件箱计划条目+
// 主队列计划 note(coalesce 只留最新);主会话运行中步边界
// 注入下一步同步方向,空闲时轮次边界消费,计划不单独唤醒
// 开轮。不再有 45s 同步等待/超时明示注入:计划迟到只是
// 迟到,主轮与新消息都不被它挂住。只认机器人模式主会话
// 轮次;AGENT 轮主轮自己执行,不走此机制。
//
// 派发失败不下场(同口径):工具结果失败的轮内注入已下沉
// robot-dispatch;异步终态失败跨轮由宿主完成 note 附同口径
// 兜底——修正参数重试、换档案重派或明示失败汇报,不许主轮
// 自己跑工具补位执行长任务;AGENT 模式口径不变。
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
	"time"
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
	if a == nil {
		return ""
	}
	a.steerNoteMu.Lock()
	defer a.steerNoteMu.Unlock()
	return a.subagentSteerNotes[steerNoteKey(sessionID, toolID)]
}

func (a *App) setSteerNote(sessionID int, toolID, note string) {
	a.steerNoteMu.Lock()
	defer a.steerNoteMu.Unlock()
	if a.subagentSteerNotes == nil {
		a.subagentSteerNotes = map[string]string{}
	}
	a.subagentSteerNotes[steerNoteKey(sessionID, toolID)] = note
}

// subagentHandleOf 是卡片的 steer/stop 句柄:优先 details.handle
// (派发时唯一化,见 Registry.UniqueHandle),旧卡片没有时回退
// 卡片 id(旧口径句柄=工具调用 id)。拿卡片 id 代替新句柄会
// 在注册表里找不到运行、报 EINVAL 不在运行中。
func subagentHandleOf(card *ToolCall) string {
	if d, ok := subagentDetailsOf(card); ok && strings.TrimSpace(d.Subagent.Handle) != "" {
		return strings.TrimSpace(d.Subagent.Handle)
	}
	if card == nil {
		return ""
	}
	return card.ID
}

// steerFailureReason 把 RPC 错误链(EINVAL: control-rpc: …:
// subagent: 该子代理不在运行中…)收成一句人话:取最后一段
// 业务文案,卡片/toast 不再截断在错误码里看不懂。
func steerFailureReason(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	for _, mark := range []string{"subagent: ", "control: ", "control-rpc: "} {
		if i := strings.LastIndex(msg, mark); i >= 0 {
			msg = strings.TrimSpace(msg[i+len(mark):])
			break
		}
	}
	// 残留的错误码前缀(EINVAL: 等)一并剥掉。
	if i := strings.Index(msg, ": "); i > 0 && i <= 16 &&
		strings.Trim(msg[:i], "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
		msg = strings.TrimSpace(msg[i+2:])
	}
	if msg == "" {
		return "发送失败"
	}
	return msg
}

// steerDefinitivelyUndelivered 判定失败是否明确未送达(可安全
// 自动回退排队/新一轮,不怕重复):注册表无此运行/已结束/
// 引擎不支持/进程未运行都是定论;超时/连接类错误送达与否
// 不明,标 dead 明示可重试,不自动重发防双份。
func steerDefinitivelyUndelivered(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, mark := range []string{
		"不在运行中", "已结束", "未登记", "找不到该子代理",
		"不支持运行中发消息", "不支持单独停止", "机器人进程未运行",
		"没有 subagent 服务", "不能 steer", "消息未送达",
		"找不到该子会话", "没有子会话", "不支持子会话续聊",
		"正在运行", "已在另一处运行", "进程还没有运行",
		"主轮正在执行", "消息不能为空", "找不到该子代理所属机器人",
	} {
		if strings.Contains(msg, mark) {
			return true
		}
	}
	return false
}

// markSteerUnreachable 记该卡片 steer 明确不可达:路由判定
// 据此不再把去向定给它(见 subagent_route.go)。
func (a *App) markSteerUnreachable(sessionID, turn int, toolID string) {
	a.steerNoteMu.Lock()
	defer a.steerNoteMu.Unlock()
	if a.subagentSteerUnreachable == nil {
		a.subagentSteerUnreachable = map[string]bool{}
	}
	a.subagentSteerUnreachable[fmt.Sprintf("%d/%d/%s", sessionID, turn, toolID)] = true
}

func (a *App) steerUnreachable(sessionID, turn int, toolID string) bool {
	if a == nil {
		return false
	}
	a.steerNoteMu.Lock()
	defer a.steerNoteMu.Unlock()
	return a.subagentSteerUnreachable[fmt.Sprintf("%d/%d/%s", sessionID, turn, toolID)]
}

// SteerSubagent 给子代理发消息（任务弹窗入口），返回受
// 理后送达状态(delivered/queued/continued)。批 4 指令入
// 队：只组 steer 信封入子会话队列+投影气泡（已排入），
// per-child 串行消费者消费时寻址投递（运行中注入、已结
// 束自动转续聊 continued、目标不存在 dead 明示可重试/
// 改道，错误带 ErrUserSendDead 调用方清草稿不双份）；
// 发送时不查 handle 存活，不再当场 EINVAL。
func (a *App) SteerSubagent(sessionID, turn int, toolID, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New("消息不能为空")
	}
	sess := a.SessionByID(sessionID)
	if sess == nil {
		return "", errors.New("找不到该子代理卡片")
	}
	_, _, card := a.findSubagentCard(sessionID, turn, toolID)
	coords := MailboxCoords{Turn: turn, ToolID: toolID}
	if card != nil {
		coords.ChildSessionID = subagentChildID(card)
	}
	sub := a.submitUserSend(sess, text, userSendIntent{kind: "steer", coords: coords})
	return sub.delivery, sub.err
}

// deliverSteerSubagent 是 per-child 消费者内部投递（批
// 4，发送点不再直连）：已结束/找不到/引擎不支持明示报
// 错由消费者再解析终态；成功时把消息记进卡片 transcript
// (进度快照随后以子会话真实记录覆盖)并留送达状态供面板
// 展示，返回送达态与气泡去向文案。气泡/信封由消费者收尾。
func (a *App) deliverSteerSubagent(sessionID, turn int, toolID, text string) (string, string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", errors.New("消息不能为空")
	}
	eng, ok := a.Engine.(BotSteerEngine)
	if !ok || eng == nil {
		return "", "", errors.New("当前引擎不支持运行中发消息(steer)")
	}
	sess, _, card := a.findSubagentCard(sessionID, turn, toolID)
	if sess == nil || card == nil {
		return "", "", errors.New("找不到该子代理卡片")
	}
	if card.State != ToolRunning {
		return "", "", errors.New("该子代理已结束,不能 steer;可续聊/续派同一子会话")
	}
	bot := a.BotByID(sess.BotID)
	if bot == nil {
		return "", "", errors.New("找不到该子代理所属机器人")
	}
	child := subagentChildID(card)
	delivery, err := eng.SteerSubagent(bot, subagentHandleOf(card), child, text)
	if err != nil {
		if steerDefinitivelyUndelivered(err) {
			a.markSteerUnreachable(sessionID, turn, toolID)
		}
		a.setSteerNote(sessionID, toolID, "发送失败:"+steerFailureReason(err))
		return "", "", err
	}
	note := "已送达子会话,下一步读到"
	if delivery == "queued" {
		note = "已排入,子代理启动后送达"
	}
	a.setSteerNote(sessionID, toolID, note)
	route := "发给子代理「" + subagentLabel(card) + "」·已送达"
	if delivery == "queued" {
		route = "发给子代理「" + subagentLabel(card) + "」·已排入"
	}
	a.appendCardTranscript(card, "user", "【补充/纠正 · "+note+"】\n"+text)
	// 编排者下一轮也要知道用户纠偏过:入队主队列 note,
	// 与完成结论同一通道,不另开一轮。
	a.enqueueMainNote(sess, MailboxEnvelope{
		Kind: MailboxSteer,
		From: MailboxParty{Kind: "user", BotID: sess.BotID, SessionID: sess.ID,
			Turn: turn, ToolID: toolID, ChildSessionID: child},
		Coords: MailboxCoords{Turn: turn, ToolID: toolID, ChildSessionID: child},
	}, "【用户已 steer 子代理「"+subagentLabel(card)+"」("+note+")】"+Clip(text, 500))
	a.persist()
	return delivery, route, nil
}

// StopSubagent 单独停止一条子代理,不连带父轮。批 4 指
// 令入队：只组 stop 信封入子会话队列+投影气泡，per-child
// 消费者优先消费（跳过待消费 steer/continue 并将其标
// dead 明示被停止取代）；运行中发出停止请求、已结束 ack
// 无需停止、目标不存在 dead 明示可重试/改道。返回是否已
// 受理发出/排队停止（目标已结束返回 false 无错误）；最
// 终状态由完成回送/工具结果收尾(stopped)。
func (a *App) StopSubagent(sessionID, turn int, toolID string) (bool, error) {
	sess := a.SessionByID(sessionID)
	if sess == nil {
		return false, errors.New("找不到该子代理卡片")
	}
	_, _, card := a.findSubagentCard(sessionID, turn, toolID)
	coords := MailboxCoords{Turn: turn, ToolID: toolID}
	label := "子代理"
	if card != nil {
		coords.ChildSessionID = subagentChildID(card)
		label = subagentLabel(card)
	}
	sub := a.submitUserSend(sess, "停止子代理「"+label+"」",
		userSendIntent{kind: "stop", coords: coords})
	if sub.err != nil {
		return false, sub.err
	}
	return sub.delivery != "already-ended", nil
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

// subagentIdentityMismatch 判定进度 details 与卡片已有身份
// 是否冲突:句柄/子会话 id 两边都有且不同即不是同一条运行。
// 句柄派发时唯一化,同子会话续派句柄也不同,认句柄最准。
func subagentIdentityMismatch(card *ToolCall, d subagentCardDetails) bool {
	old, ok := subagentDetailsOf(card)
	if !ok {
		return false
	}
	if h := strings.TrimSpace(d.Subagent.Handle); h != "" &&
		strings.TrimSpace(old.Subagent.Handle) != "" &&
		strings.TrimSpace(old.Subagent.Handle) != h {
		return true
	}
	if c := strings.TrimSpace(d.Subagent.ChildSessionID); c != "" &&
		strings.TrimSpace(old.Subagent.ChildSessionID) != "" &&
		strings.TrimSpace(old.Subagent.ChildSessionID) != c {
		return true
	}
	return false
}

// locateAsyncSubagentCard 按身份定位异步进度该落的卡片。
// turn 是控制层当前绑定轮:主会话开新轮后绑定被新轮覆盖,
// 旧轮子代理的进度仍按新轮归属进来,模型工具调用 id 跨轮
// 又可重复——只认 turn+卡片 id 会把旧子代理的过程/句柄写
// 进新轮同 id 卡片(点每个任务都同一子代理、steer 寻址到
// 已结束句柄报不在运行中),或新轮无同 id 卡时整条进度被
// 当孤儿丢弃(卡片停在运行残留/中断空壳)。故先验身份:
// turn+id 卡身份冲突或不存在时,按句柄(其次子会话 id)在
// 本机器人全部会话里找真卡;找不到返回 nil 走孤儿口径,
// 绝不覆盖身份冲突的卡。
func (a *App) locateAsyncSubagentCard(botID, turn int, ev ToolEvent,
	d subagentCardDetails) (*Session, *Message, *ToolCall) {
	m, s := a.botTurn(botID, turn)
	if m != nil {
		for _, c := range m.Tools {
			if c != nil && c.ID == ev.ID &&
				!subagentIdentityMismatch(c, d) {
				return s, m, c
			}
		}
	}
	handle := strings.TrimSpace(d.Subagent.Handle)
	child := strings.TrimSpace(d.Subagent.ChildSessionID)
	if handle == "" && child == "" {
		return nil, nil, nil
	}
	var byChildS *Session
	var byChildM *Message
	var byChildC *ToolCall
	for _, sess := range a.Sessions {
		if sess == nil || sess.BotID != botID {
			continue
		}
		for _, msg := range sess.Messages {
			if msg == nil {
				continue
			}
			for _, c := range msg.Tools {
				if c == nil || !strings.EqualFold(c.Name, "subagent") {
					continue
				}
				old, ok := subagentDetailsOf(c)
				if !ok || !old.Subagent.Async {
					continue
				}
				if handle != "" &&
					strings.TrimSpace(old.Subagent.Handle) == handle {
					return sess, msg, c
				}
				// 子会话兜底取最新一张(同子会话续派多卡时
				// 进度归最近派发);句柄已对不上时不认。
				if child != "" &&
					strings.TrimSpace(old.Subagent.ChildSessionID) == child &&
					!subagentIdentityMismatch(c, d) {
					byChildS, byChildM, byChildC = sess, msg, c
				}
			}
		}
	}
	return byChildS, byChildM, byChildC
}

// NoteAsyncSubagentProgress 落一条异步子代理进度/完成回送。
// 只认已有 async 卡片:父会话已删/卡片不存在时完成仍记收件箱
// (孤儿不静默丢),不复活会话。final 时收尾卡片、记收件箱、
// 结论入队父会话主队列 note、触发绑定排队消息/idle 消费轮。
func (a *App) NoteAsyncSubagentProgress(botID, turn int, ev ToolEvent) {
	a.apply(func() {
		var d subagentCardDetails
		if json.Unmarshal([]byte(ev.Details), &d) != nil || !d.Subagent.Async {
			return
		}
		s, m, card := a.locateAsyncSubagentCard(botID, turn, ev, d)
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
					Detail:         conclusionHead(firstNonEmptyStr(d.Subagent.StageConclusion, d.Subagent.Error, d.Subagent.Summary), 280),
				})
				a.WakeMailboxConsumers()
			}
			return
		}
		if ev.Details != "" {
			// 保留本地 steer 明示条目:进度快照 transcript 以
			// 子会话为准,但本地「已排入」条目在 flush 前可能
			// 还不在子会话记录里,合并去重保留。派发对接字段
			// 同样保真(mergeSteerTranscript),合并后重解析 d,
			// 完成回送/计划回送读的是保真后的全字段,不读
			// 可能缺字段的原始事件。
			card.Details = mergeSteerTranscript(card.Details, ev.Details)
			var merged subagentCardDetails
			if json.Unmarshal([]byte(card.Details), &merged) == nil {
				merged.Subagent.Final = d.Subagent.Final
				merged.Subagent.Async = d.Subagent.Async
				d = merged
			}
		}
		if !d.Subagent.Final {
			card.State = ToolRunning
			card.LiveSubagent = true
			// 释放指令由 robot-dispatch 轮内注入(下沉批A2);
			// 首个计划信号到达异步回送,不挂主轮(宿主兜底)。
			a.maybeReturnSubagentPlan(s, m, card, d)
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
		if card.State == ToolFailed {
			// 失败汇报优先阶段结论/真实原因:Summary 可能是
			// 最后一步中间文本,盖过 Error 会像思考泄漏。
			if stage := strings.TrimSpace(d.Subagent.StageConclusion); stage != "" {
				summary = stage
			} else if errText := strings.TrimSpace(d.Subagent.Error); errText != "" {
				summary = errText
			}
		} else if summary == "" {
			summary = strings.TrimSpace(d.Subagent.StageConclusion)
		}
		if summary != "" {
			card.Result = "[" + d.Subagent.Status + "] " + subagentLabel(card) + "\n" + summary
		} else if d.Subagent.Error != "" {
			card.Result = "[" + d.Subagent.Status + "] " + d.Subagent.Error
		}
		a.setSteerNote(s.ID, card.ID, "")
		// 派发卡状态随完成收敛父轮汇报:委派 plan 步标完成
		// (结论作 evidence)、重建汇报清待办/继续入口、结论
		// 更新为完成结论,不留「异步运行中+继续未完成」过期
		// 状态与消费轮汇报重复报(真机截图 T8)。
		a.convergeAsyncFinalReport(s, m, card, summary)
		a.recordSubagentInbox(s, m, card)
		// 结论回送父会话主队列:轮次边界 preamble 或 idle
		// 消费轮带给模型核对汇报(ack/release 见批 3 三档
		// 获取),用户侧条目走收件箱。失败也回送,明示状态
		// 不假成功。
		note := subagentCompletionNote(m, card, d, summary)
		if card.State == ToolFailed && robotMainTurn(s, m) {
			// 派发/子任务失败不下场:下一轮先重试/换档案/
			// 明示失败汇报,不许主轮自己跑工具补位长任务。
			note += "\n" + dispatchFailureGuidance
		}
		if u := d.Subagent.Usage; u.InputTokens > 0 || u.OutputTokens > 0 {
			note += fmt.Sprintf("\n(用量 输入 %d · 输出 %d token,归子代理不计派发轮)",
				u.InputTokens, u.OutputTokens)
		}
		// 完成回送入队主队列（批 3）：dedupe 认会话/轮次/
		// 卡片，重复终态不重复消费，done/failed 永不丢；
		// 载荷结论首句+核对摘要，结论全文在 note 本体与
		// 子会话卡片，ReportRef 指回子会话不截断丢信息。
		noteKind := MailboxSubagentDone
		if card.State == ToolFailed {
			noteKind = MailboxSubagentFailed
		}
		a.enqueueMainNote(s, MailboxEnvelope{
			Kind: noteKind,
			From: MailboxParty{Kind: "subagent", BotID: s.BotID, SessionID: s.ID,
				Turn: m.ID, ToolID: card.ID, ChildSessionID: subagentChildID(card),
				Label: subagentLabel(card)},
			Coords: MailboxCoords{Turn: m.ID, TaskID: s.TaskID, ToolID: card.ID,
				ChildSessionID: subagentChildID(card), BriefRefs: d.Subagent.BriefRefs},
			DedupeKey: fmt.Sprintf("subagent-note:%d:%d:%s", s.ID, m.ID, card.ID),
			Payload: MailboxPayload{Conclusion: conclusionHead(summary, 280),
				ReportRef: subagentChildID(card)},
		}, note)
		s.Updated = a.now()
		if s.ID != a.ActiveID {
			s.Unread++
		}
		a.persist()
		// 依赖结果的排队消息优先:绑定目标已终态触发发送,
		// 该轮 preamble 轮次边界消费完成 note;没有绑定发送
		// 时 idle 唤醒消费轮真汇报。两者不并发开两轮。
		if eng := a.Engine; eng != nil && !s.Running() {
			a.drainQueue(s, eng)
		}
		a.WakeMailboxConsumers()
	})
}

// subagentCompletionNote 拼完成汇报的结构化回送(对接审计
// 批):结论全文+契约条目原文(按 briefRefs 从派发轮契约
// 取,下一轮是新契约、不带原文主轮无从核对)+预期产出+
// 子代理计划完成情况+子会话坐标+核对指令。只回摘要时
// 主轮拿到的是无上下文的一段话,容易只报「已完成」不核对
// 契约/不衔接下一步(真机 T9:任务弹窗有完整核对,主代理
// 侧断裂)。失败同样结构化,明示未完成与续派口径。
func subagentCompletionNote(m *Message, card *ToolCall,
	d subagentCardDetails, summary string) string {
	var b strings.Builder
	b.WriteString("【后台子代理「" + subagentLabel(card) + "」" +
		inboxVerbOfStatus(d.Subagent.Status) + "·完成汇报】")
	if d.Subagent.TaskID != "" {
		b.WriteString("\n任务图节点: " + d.Subagent.TaskID)
	}
	if child := subagentChildID(card); child != "" {
		b.WriteString("\n子会话: " + child +
			"(需追问/补充时传 childSessionId 续派同一子会话,不要新建重调研)")
	}
	if len(d.Subagent.BriefRefs) > 0 {
		b.WriteString("\n契约条目(本子任务关联,逐项核对):")
		for _, ref := range d.Subagent.BriefRefs {
			line := "\n- " + ref
			if text := briefItemText(m, ref); text != "" {
				line += "：" + text
			} else {
				line += "：(派发轮契约里找不到原文,核对时明示无从对照)"
			}
			b.WriteString(line)
		}
	}
	if eo := strings.TrimSpace(d.Subagent.ExpectedOutput); eo != "" {
		b.WriteString("\n预期产出: " + Clip(eo, 500))
	}
	if len(d.Subagent.PlanSteps) > 0 {
		done := 0
		for _, st := range d.Subagent.PlanSteps {
			if st.Status == "completed" {
				done++
			}
		}
		b.WriteString(fmt.Sprintf("\n子代理计划: %d/%d 步完成", done,
			len(d.Subagent.PlanSteps)))
		for _, st := range d.Subagent.PlanSteps {
			if st.Status != "completed" {
				b.WriteString("\n- 未完成步: " + Clip(st.Content, 120) +
					"(" + firstNonEmptyStr(st.Status, "pending") + ")")
			}
		}
	}
	b.WriteString("\n结论:\n")
	if summary != "" {
		b.WriteString(Clip(summary, 4000))
	} else if d.Subagent.Error != "" {
		b.WriteString(Clip(d.Subagent.Error, 1000))
	} else {
		b.WriteString("(子代理没有产出文本结论,核对时明示无结论可核)")
	}
	if card.State == ToolFailed {
		b.WriteString("\n核对要求: 这是失败/未完成汇报,不要报成完成;" +
			"向用户明示失败原因与未完成项,决定缩小范围续派同一子会话、" +
			"换档案重派或等用户拍板。")
	} else {
		b.WriteString("\n核对要求: 向用户汇报前先对照上面契约条目与预期产出" +
			"逐项核对结论(完成/未完成/无证据),结论没覆盖的条目明示未覆盖," +
			"不要只报「已完成」;还有依赖本结果的下一步就接着派发/续派," +
			"全部核对完再收尾汇报。")
	}
	return b.String()
}

// briefItemText 从派发轮契约按 id 取条目原文(交付/验收)。
func briefItemText(m *Message, ref string) string {
	if m == nil || m.Brief == nil {
		return ""
	}
	for _, it := range m.Brief.Deliverables {
		if it.ID == ref {
			return it.Text
		}
	}
	for _, it := range m.Brief.Acceptance {
		if it.ID == ref {
			return it.Text
		}
	}
	return ""
}

// convergeAsyncFinalReport 在异步子代理终态回送时收敛父轮
// 汇报与 plan:派发轮汇报是在子代理运行中拼的(结论「已
// 派出…异步运行中」、待办挂委派步、继续入口挂未完成),
// 完成后不收敛就会与消费轮汇报/任务弹窗的已完成状态打架,
// 状态报两处且过期一处不清。成功时:认领委派 plan 步
// (步内容含子任务名/taskId,或 briefRefs 与卡片关联)
// 标 completed+结论 evidence,重建汇报后清掉正文抽取的
// 同源待办,结论换成完成结论首段;失败只重建(未完成/
// 继续续派保留)并把运行中结论换成失败明示。
func (a *App) convergeAsyncFinalReport(s *Session, m *Message, card *ToolCall, summary string) {
	if s == nil || m == nil || card == nil {
		return
	}
	label := subagentLabel(card)
	head := conclusionHead(summary, 280)
	d, _ := subagentDetailsOf(card)
	taskID := d.Subagent.TaskID
	if taskID == "" {
		var args struct {
			TaskID string `json:"taskId"`
		}
		_ = json.Unmarshal([]byte(card.Args), &args)
		taskID = strings.TrimSpace(args.TaskID)
	}
	refs := map[string]bool{}
	for _, ref := range d.Subagent.BriefRefs {
		refs[strings.ToUpper(strings.TrimSpace(ref))] = true
	}
	matchesStep := func(step TodoStep) bool {
		for _, ref := range step.BriefRefs {
			if refs[strings.ToUpper(strings.TrimSpace(ref))] {
				return true
			}
		}
		if label != "" && label != "子任务" &&
			strings.Contains(step.Content, label) {
			return true
		}
		return taskID != "" && strings.Contains(step.Content, taskID)
	}
	var marked []string
	if card.State == ToolDone {
		mark := func(steps []TodoStep) {
			for i := range steps {
				if steps[i].Status == "completed" || !matchesStep(steps[i]) {
					continue
				}
				steps[i].Status = "completed"
				if strings.TrimSpace(steps[i].Evidence) == "" {
					steps[i].Evidence = head
				}
				marked = append(marked, steps[i].Content)
			}
		}
		mark(m.PlanSteps)
		if s.Todo != nil {
			mark(s.Todo.Steps)
		}
	}
	a.rebuildExecReport(s, m)
	r := m.Report
	if r == nil {
		return
	}
	verb := "完成"
	if card.State != ToolDone {
		verb = "失败"
	}
	if head != "" {
		line := "子任务「" + label + "」" + verb + "：" + head
		switch {
		case r.Conclusion == "" ||
			strings.Contains(r.Conclusion, "运行中") ||
			strings.Contains(r.Conclusion, "已派出") ||
			strings.Contains(r.Conclusion, "异步"):
			r.Conclusion = line
		case !strings.Contains(r.Conclusion, head):
			r.Conclusion += "\n" + line
		}
	}
	if card.State != ToolDone {
		return
	}
	// 清同源待办/未完成:正文抽取的待办(派发文本里的
	// 「待办 s7 …」)重建后仍在,认领步/子任务名/taskId
	// 命中的一并清;契约未完成只清卡片 briefRefs 关联的,
	// 核对降未核对明示,不冒充契约已核对完成。
	drop := func(items []string) []string {
		var kept []string
		for _, it := range items {
			hit := false
			for _, content := range marked {
				if strings.Contains(it, content) ||
					strings.Contains(content, strings.TrimSpace(it)) && it != "" {
					hit = true
				}
			}
			if label != "" && label != "子任务" && strings.Contains(it, label) {
				hit = true
			}
			if taskID != "" && strings.Contains(it, taskID) &&
				!strings.HasPrefix(it, "契约未完成 ") {
				hit = true
			}
			if strings.HasPrefix(it, "契约未完成 ") {
				for ref := range refs {
					if strings.HasPrefix(it, "契约未完成 "+ref+"：") {
						hit = true
					}
				}
			}
			if !hit {
				kept = append(kept, it)
			}
		}
		return kept
	}
	r.Unfinished = drop(r.Unfinished)
	r.Todos = drop(r.Todos)
	for i := range r.Checks {
		if r.Checks[i].State == "unfinished" && refs[strings.ToUpper(r.Checks[i].ID)] {
			r.Checks[i].State = "unverified"
			r.Checks[i].Evidence = "子任务「" + label +
				"」已完成,结论见任务弹窗;契约条目未经宿主核对"
		}
	}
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
	// 派发对接字段保真:旧快照(工具结果 details)带
	// briefRefs/expectedOutput/taskId 等,新快照缺失/为空时
	// 从旧的补回——旧版 hostmod 进度快照不带这些字段,首个
	// 快照就会冲掉契约关联(对接审计批,新版已每次透出,
	// 这里兜存量卡片与混版本)。
	for _, f := range []string{"briefRefs", "expectedOutput",
		"taskId", "role", "dependsOn", "joinCondition"} {
		var oldSub map[string]json.RawMessage
		if json.Unmarshal([]byte(oldRaw), &struct {
			Subagent *map[string]json.RawMessage `json:"subagent"`
		}{Subagent: &oldSub}) == nil && oldSub != nil {
			if v, ok := oldSub[f]; ok && len(v) > 0 &&
				string(v) != "null" && string(v) != `""` &&
				string(v) != "[]" {
				if cur, ok := sub[f]; !ok || len(cur) == 0 ||
					string(cur) == "null" || string(cur) == `""` ||
					string(cur) == "[]" {
					sub[f] = v
				}
			}
		}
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
// 结论走主队列 note 回送,不在此重复。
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
			if d, ok := subagentDetailsOf(c); ok {
				if len(d.Subagent.BriefRefs) > 0 {
					line += " 契约 " + strings.Join(d.Subagent.BriefRefs, "、")
				}
				if eo := strings.TrimSpace(d.Subagent.ExpectedOutput); eo != "" {
					line += " 预期产出: " + Clip(eo, 120)
				}
			}
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "【后台子代理】以下子任务已异步派发、尚未完成,不要重复派发同一任务,也不要宣称其已完成;完成结论会经信箱消费轮/下一轮上下文回送:\n" +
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

// dispatchFailureGuidance 是派发失败不下场的统一口径。轮内
// 工具失败的注入已下沉 robot-dispatch(下沉批A2,同文案);宿主
// 保留此常量给跨轮兜底:异步子任务终态失败的完成 note 附此句,
// 下一轮先重试/换档案/明示失败,不许主轮自己补位长任务。
const dispatchFailureGuidance = "派发失败不要自己下场补位执行长任务:先按失败原因修正参数重试派发,或换档案重派;" +
	"仍派不出去就向用户明示派发失败与原因、结束本轮等用户决定,不要在主轮长跑探索/执行占着会话。"

func subagentPlanKey(sessionID, turn int, toolID string) string {
	return fmt.Sprintf("%d/%d/%s", sessionID, turn, toolID)
}

// robotMainTurn 判定计划回送适用轮次:机器人模式主会话
// (编排任务会话/AGENT 轮不走,主轮自己执行或由 leader 管)。
func robotMainTurn(s *Session, m *Message) bool {
	return s != nil && m != nil && s.TaskID == 0 &&
		NormalizeExecMode(m.ExecMode) == ExecModeRobot
}

// subagentPlanOf 从进度 details 提取子代理首个计划信号:
// 按 transcript 顺序,首段 assistant 发言(纪律要求子代理
// 第一步先给计划和方向)或 plan_set 步骤,先到者为准。
// 无计划信号返回 false,不拿进展/结论冒充计划。
func subagentPlanOf(d subagentCardDetails) (string, bool) {
	// 计划投影优先:子会话 plan 事件的最新计划全量在
	// details.planSteps,比 transcript 里猜 plan_set 参数
	// 可靠(plan_set 工具名/参数形态变了也不断)。
	if len(d.Subagent.PlanSteps) > 0 {
		var lines []string
		for i, st := range d.Subagent.PlanSteps {
			if text := strings.TrimSpace(st.Content); text != "" {
				lines = append(lines, fmt.Sprintf("%d. %s", i+1, text))
			}
		}
		if len(lines) > 0 {
			return Clip(strings.Join(lines, "\n"), 800), true
		}
	}
	for _, e := range d.Subagent.Transcript {
		switch {
		case e.Kind == "assistant" && strings.TrimSpace(e.Text) != "":
			return Clip(strings.TrimSpace(e.Text), 800), true
		case e.Kind == "tool" && e.Name == "plan_set":
			if plan := planStepsText(e.Args); plan != "" {
				return Clip(plan, 800), true
			}
		}
	}
	return "", false
}

// planStepsText 把 plan_set 参数里的步骤拼成计划文本:
// 容忍 steps 为字符串数组或对象数组(title/content/text)。
func planStepsText(args string) string {
	var raw struct {
		Steps []json.RawMessage `json:"steps"`
	}
	if json.Unmarshal([]byte(args), &raw) != nil || len(raw.Steps) == 0 {
		return ""
	}
	var lines []string
	for i, step := range raw.Steps {
		var text string
		if json.Unmarshal(step, &text) != nil {
			var obj struct {
				Title   string `json:"title"`
				Content string `json:"content"`
				Text    string `json:"text"`
			}
			if json.Unmarshal(step, &obj) != nil {
				continue
			}
			text = firstNonEmptyStr(obj.Title, obj.Content, obj.Text)
		}
		if text = strings.TrimSpace(text); text != "" {
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, text))
		}
	}
	return strings.Join(lines, "\n")
}

// maybeReturnSubagentPlan 在子代理计划信号到达/变化时异步
// 回送(批 3 plan coalesce 只留最新):同计划进度快照按哈希
// 去重不重复入队,计划真变化才新一封 note 并 coalesce 旧
// pending、收件箱条目就地更新为最新计划。获取分档:主会话
// 运行中经②步边界注入下一步(ack 随注入确认,不挂主轮等
// 计划,主轮该释放仍释放);空闲时 note 留主队列待①轮次
// 边界消费,计划本身不触发③idle 唤醒开轮。
func (a *App) maybeReturnSubagentPlan(s *Session, m *Message,
	card *ToolCall, d subagentCardDetails) {
	if a == nil || card == nil || !robotMainTurn(s, m) {
		return
	}
	plan, ok := subagentPlanOf(d)
	if !ok {
		return
	}
	key := subagentPlanKey(s.ID, m.ID, card.ID)
	hash := inboxKeyHash(plan)
	if a.subagentPlanHash[key] == hash {
		return // 同计划快照不重复回送
	}
	inboxKey := fmt.Sprintf("subagent-plan:%d:%d:%s", s.ID, m.ID, card.ID)
	noteDedupe := "main-note:" + inboxKey + ":" + hash
	// 落盘去重:重启后同一计划 note 已在信箱(pending/claimed/
	// acked/dead)即已回送,不重复注入/汇报。
	if a.mailboxByDedupe(s.BotID, noteDedupe) != nil {
		if a.subagentPlanHash == nil {
			a.subagentPlanHash = map[string]string{}
		}
		a.subagentPlanHash[key] = hash
		return
	}
	if a.subagentPlanHash == nil {
		a.subagentPlanHash = map[string]string{}
	}
	a.subagentPlanHash[key] = hash
	label := subagentLabel(card)
	// 收件箱条目:首个计划新建,后续变化就地更新最新计划
	// (已汇报的重新待汇报,新方向用户还没看到),用户队列
	// 信封 coalesce 只留最新。
	var entry *InboxEntry
	for _, e := range a.Inbox {
		if e != nil && e.Key == inboxKey {
			entry = e
			break
		}
	}
	if entry == nil {
		a.recordInbox(InboxEntry{
			Key:   inboxKey,
			Kind:  InboxPlan,
			BotID: a.inboxOwnerBot(s), SessionID: s.ID, Turn: m.ID,
			ToolID: card.ID, ChildSessionID: subagentChildID(card),
			Title:      "子代理「" + label + "」计划/方向已回送",
			Detail:     plan,
			NoMainNote: true,
		})
		for _, e := range a.Inbox {
			if e != nil && e.Key == inboxKey {
				entry = e
				break
			}
		}
	} else {
		entry.Title = "子代理「" + label + "」计划/方向已更新"
		entry.Detail = Clip(plan, 300)
		entry.At = a.now()
		entry.Reported = false
		entry.ReportedAt = time.Time{}
		entry.Read = false
		if id := a.mailboxForInboxEntryUpdate(entry, hash); id != "" {
			entry.MailboxID = id
		}
		a.persist()
	}
	text := "【子代理「" + label + "」计划/方向】\n" + plan +
		"\n(计划已异步回送并记收件箱;据此向用户同步方向,不要重复派发同一任务,也不要自己执行。)"
	env, _ := a.enqueueMainNote(s, MailboxEnvelope{
		Kind: MailboxSubagentPlan,
		From: MailboxParty{Kind: "subagent", BotID: s.BotID, SessionID: s.ID,
			Turn: m.ID, ToolID: card.ID, ChildSessionID: subagentChildID(card), Label: label},
		Coords: MailboxCoords{Turn: m.ID, ToolID: card.ID,
			ChildSessionID: subagentChildID(card), BriefRefs: d.Subagent.BriefRefs},
		DedupeKey:   noteDedupe,
		CoalesceKey: fmt.Sprintf("plan:%d:%s:main", s.ID, card.ID),
		Payload:     MailboxPayload{Conclusion: Clip(plan, 280), ReportRef: subagentChildID(card)},
	}, text)
	// ②步边界注入:运行中注入下一步;空闲/注入失败留待
	// ①轮次边界消费,计划不单独唤醒开轮。
	if !a.injectPlanNoteStep(s, env, text) {
		a.WakeMailboxConsumers()
	}
}

// maybeCancelTakenOverSubagents 接管清理(派发修复批3):机器人
// 主轮本轮已异步派发子代理,随后自己又跑写/执行工具——说明
// 主轮接管了同一任务,原子代理还在后台跑就是重复工作(只读
// 档案空跑、execute 档案并行写冲突)。自动取消本轮运行中
// 的异步子代理并明示,不静默双跑。只认同轮卡片:上一轮派的
// 后台任务与本轮短写无关,不误杀。
func (a *App) maybeCancelTakenOverSubagents(s *Session, m *Message, call *ToolCall) {
	if a == nil || call == nil || !robotMainTurn(s, m) {
		return
	}
	if strings.EqualFold(call.Name, "subagent") {
		return
	}
	write := false
	switch strings.ToLower(call.Name) {
	case "write_file", "edit_file", "run_shell", "background_run",
		"image_edit", "plugin_scaffold", "plugin_activate":
		write = true
	}
	for _, t := range call.Tags {
		if t == "write" {
			write = true
		}
	}
	if !write {
		return
	}
	eng, ok := a.Engine.(BotSteerEngine)
	if !ok || eng == nil {
		return
	}
	bot := a.BotByID(s.BotID)
	if bot == nil {
		return
	}
	for _, c := range m.Tools {
		if c == nil || c == call || c.State != ToolRunning ||
			!strings.EqualFold(c.Name, "subagent") || !isAsyncSubagentCard(c) {
			continue
		}
		if strings.Contains(a.SubagentSteerNote(s.ID, c.ID), "接管") {
			continue
		}
		stopped, err := eng.StopSubagent(bot, c.ID, subagentChildID(c))
		label := subagentLabel(c)
		switch {
		case err != nil:
			a.setSteerNote(s.ID, c.ID, "主轮接管,自动取消失败:"+err.Error())
			a.BotNotice(s.BotID, "子代理接管清理失败",
				"主轮已自己执行写工具,但取消子代理「"+label+"」失败("+err.Error()+
					"),可能重复工作,请在任务弹窗手动停止。", "warning")
		case stopped:
			a.setSteerNote(s.ID, c.ID, "主轮接管执行,已自动取消该子代理避免重复工作")
			a.enqueueMainNote(s, MailboxEnvelope{
				Kind:      MailboxStop,
				Coords:    MailboxCoords{Turn: m.ID, ToolID: c.ID, ChildSessionID: subagentChildID(c)},
				DedupeKey: fmt.Sprintf("takeover-stop:%d:%d:%s", s.ID, m.ID, c.ID),
			}, "【接管清理】主轮已自己执行写工具,同轮子代理「"+label+
				"」已自动取消,不要再等它的结论,也不要重复派发同一任务。")
		default:
			a.setSteerNote(s.ID, c.ID, "主轮接管;该子代理未找到运行实例(可能刚结束)")
		}
	}
}
