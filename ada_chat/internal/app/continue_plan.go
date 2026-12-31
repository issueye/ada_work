package app

// 统一继续（批 D）：一轮结束后「接着做」只有一个入口，宿主按
// 优先级自动选层，界面只画一个主按钮 + 副文案明示这一层语义，
// 不再恢复横幅与汇报卡各给一个入口让用户猜区别。选层顺序：
//
//  1. 断点恢复：Run 日志判定可恢复，从最近 checkpoint 续跑，
//     已完成写入按幂等键跳过（RecoverRun）。
//  2. 继续未完成：汇报有未完成项，新开一轮带已收集内容与
//     未完成项继续，失败子任务带 childSessionId 续派
//     （ContinueUnfinishedText，沿用同一任务契约）。
//  3. 失败子会话续派：无汇报未完成（AGENT 轮/汇报已收敛）但
//     有带 childSessionId 的失败子任务，新开一轮只续派它们。
//  4. 不可恢复降级明示：断点不可恢复时不压住 2/3——降级为
//     新开一轮继续，副文案明示断点不可恢复的原因与「不按
//     断点跳过已完成写入」；连降级内容都没有时只明示原因，
//     不给假按钮。
//
// 入口失效（评审高 6）：本轮之后已有任何后续消息（用户新发/
// 新一轮/摘要）即 superseded——旧目标可能与最新 Brief/preamble
// 矛盾，不再给入口重复派发；成功执行过一次记 ContinueConsumed
// 落盘，入口不复活。shared 任务与成员自身会话互斥期间入口
// 明示阻塞（不静默排队，排队会重复执行且用户以为已开始）。
// 降级警告同时进发给模型的文本（不可恢复原因+先核对现状），
// 不只给用户副文案。点「知道了/不恢复」只摘提示横幅，警告
// 本身不可绕（赵云复核残余批3）：原因转存 ContinueWarning，
// 之后统一继续文本与手动下一轮 preamble 都仍带先核对现状，
// 直到一轮真完成才清。
//
// 只明示与续跑，不拒绝工具、不停轮；弹窗深度不变（会话内行内）。

import (
	"errors"
	"fmt"
	"strings"
)

// ContinueKind 是统一继续选中的层。
type ContinueKind string

const (
	ContinueNone       ContinueKind = ""
	ContinueRecover    ContinueKind = "recover"
	ContinueUnfinished ContinueKind = "unfinished"
	ContinueSubagents  ContinueKind = "subagents"
	ContinueBlocked    ContinueKind = "blocked"
)

// ContinuePlan 是一轮的统一继续方案：界面据 Label/Detail/
// DismissLabel 画一个主按钮 + 副文案 + 可选关闭按钮，执行走
// ExecuteContinue，选层口径只在 app 层一份。
type ContinuePlan struct {
	Kind ContinueKind
	// Label 是主按钮文案；Blocked 时为空（不给假按钮）。
	Label string
	// Detail 是副文案：明示这一层到底怎么继续（断点/新开一轮/
	// 续派子会话/降级原因），不让用户靠按钮名猜。
	Detail string
	// Text 是 unfinished/subagents 层要发的话；recover 层为空，
	// 执行走 RecoverRun 带断点上下文。
	Text string
	// DismissLabel 是关闭提示的按钮文案（不恢复/知道了）；
	// 空表示这一层没有可关闭的提示。
	DismissLabel string
	// Degraded 表示断点不可恢复、降级为新开一轮继续。
	Degraded bool
	// Reason 是不可恢复原因（Degraded/Blocked 时非空）。
	Reason string
	// FailedSubagents 是带 childSessionId 可续派的失败子任务数。
	FailedSubagents int
}

// failedSubagentChildren 列出可续派的失败子任务（标签+子会话 id）。
// 没有 childSessionId 的失败子任务续派不了，不进清单假装可续。
func failedSubagentChildren(m *Message) []string {
	if m == nil {
		return nil
	}
	var out []string
	for _, c := range m.Tools {
		if c != nil && strings.ToLower(c.Name) == "subagent" && c.State == ToolFailed {
			if id := subagentChildID(c); id != "" {
				out = append(out, subagentLabel(c)+"（childSessionId="+id+"）")
			}
		}
	}
	return out
}

// continueSubagentsText 生成只有失败子会话可续派时要发的话：
// 以「继续上一轮未完成」开头沿用同一任务契约（inheritBrief）。
func continueSubagentsText(m *Message, children []string) string {
	var b strings.Builder
	b.WriteString("继续上一轮未完成的部分。先用已收集的内容收敛，不要从头重做。")
	if m.Brief != nil {
		b.WriteString("沿用同一任务契约，目标：" + m.Brief.Goal + "。")
	}
	b.WriteString("失败的子任务用 childSessionId 续派同一子会话带上下文继续：" +
		strings.Join(children, "；") + "。\n")
	b.WriteString("做完按契约逐项核对汇报。")
	return b.String()
}

// appendTaskGraphAdvice 把会话合并任务图的调度建议并进续跑
// 提示(批 E):继续/续派/断点恢复的新一轮一开始就知道哪些
// 节点已完成勿重派、失败待续、被阻塞先解依赖,与下一轮
// preamble 同一份口径(TaskGraphAdvice)。图全完成/无图不加。
func appendTaskGraphAdvice(s *Session, m *Message, text string) string {
	if s == nil || text == "" {
		return text
	}
	advice := TaskGraphAdvice(SessionTaskGraphThrough(s, m))
	if advice == "" {
		return text
	}
	return text + "\n【会话任务图】" + advice
}

// recoveryDetail 拼断点恢复副文案：断点位置 + 已完成量 + 写入
// 跳过口径，与原恢复横幅同一口径，现由解析器统一给出。
func recoveryDetail(rec *RunRecovery) string {
	parts := []string{"本轮中断，已停在最近恢复点"}
	if rec.PlanTotal > 0 {
		parts = append(parts, fmt.Sprintf("计划 %d/%d", rec.PlanDone, rec.PlanTotal))
	}
	if rec.ToolsDone > 0 {
		parts = append(parts, fmt.Sprintf("已完成 %d 个工具", rec.ToolsDone))
	}
	if rec.WritesDone > 0 {
		parts = append(parts, fmt.Sprintf("%d 笔写入已完成，恢复时跳过不重复", rec.WritesDone))
	}
	if rec.UnknownWrite {
		parts = append(parts, "有写入结果未知，恢复时先核对现状")
	}
	return strings.Join(parts, " · ")
}

// continueSuperseded 报告本轮继续入口是否已被后续消息取代：
// 会话里本轮之后还有任何消息，说明用户/系统已经推进到新一轮
// （最新 Brief/preamble 以新轮为准），旧入口失效。s 为 nil 时
// 无从判定（旧调用口径），只认 ContinueConsumed；s 非 nil 但
// 本轮不在会话里同样失效，不给无法核对新旧的入口。
func continueSuperseded(s *Session, m *Message) bool {
	if s == nil || m == nil {
		return false
	}
	for i, msg := range s.Messages {
		if msg == m || (msg != nil && msg.ID == m.ID && msg.Role == m.Role) {
			for _, later := range s.Messages[i+1:] {
				if continueAdvance(later) {
					return true
				}
			}
			return false
		}
	}
	return true
}

// degradedContinueText 把降级警告并进发给模型的继续文本：
// 不可恢复原因与「不按断点跳过已完成写入、先核对现状」必须
// 模型也知道，只给用户副文案时模型会按断点语义重做写入。
// 追加在尾部，不动「继续上一轮未完成」首句（inheritBrief 认它）。
func degradedContinueText(text, reason string) string {
	return text + "\n【断点不可恢复】" + reason +
		" 本轮是降级新开一轮，不是断点续跑：不按断点跳过已完成写入，" +
		"动手前先核对现状（文件/记录是否已落盘），现状已符合就跳过，避免重复写入。"
}

// continueAdvance 报告一条消息是否算「真推进」（取代更早
// 轮次的继续入口）：用户新消息或带模式快照的助手轮次
// （含摘要轮）。存量收件箱无模式汇报与信箱消费轮不是用户
// 推进，不取代继续入口（失败续派保留）。
func continueAdvance(m *Message) bool {
	if m == nil || m.ConsumeTurn {
		return false
	}
	return m.Role == RoleUser || m.ExecMode != "" ||
		m.Streaming || m.Compact != nil
}

// ContinueSupersededFlags 一趟后缀扫给出会话每条消息的
// superseded 判定（与逐条 continueSuperseded 对会话内消息
// 同口径），供消息流整帧折算预计算（卡顿修复批2：每行向后
// 扫是 O(n²)）。s 为 nil 返回 nil。
func ContinueSupersededFlags(s *Session) []bool {
	if s == nil {
		return nil
	}
	flags := make([]bool, len(s.Messages))
	advance := false
	for i := len(s.Messages) - 1; i >= 0; i-- {
		flags[i] = advance
		if continueAdvance(s.Messages[i]) {
			advance = true
		}
	}
	return flags
}

// ContinuePlanFor 按优先级为一轮选继续层。纯判定不改状态；
// 生成中/摘要轮/已消费/已被后续轮次取代的没有继续入口。
// s 可为 nil（只认消息快照与消费标记，不判 superseded/shared）。
func (a *App) ContinuePlanFor(s *Session, m *Message) ContinuePlan {
	return a.continuePlanFor(s, m, continueSuperseded(s, m))
}

// ContinuePlanForSuperseded 同 ContinuePlanFor，但 superseded
// 判定由调用方预计算传入（ContinueSupersededFlags 整帧一趟），
// 消息流折算不再每行向后扫。m 须是 s.Messages 内的消息，
// superseded 须是它在会话中的判定值。
func (a *App) ContinuePlanForSuperseded(s *Session, m *Message,
	superseded bool) ContinuePlan {
	return a.continuePlanFor(s, m, superseded)
}

func (a *App) continuePlanFor(s *Session, m *Message,
	superseded bool) ContinuePlan {
	if m == nil || m.Streaming || m.Compact != nil || m.ContinueConsumed {
		return ContinuePlan{}
	}
	if superseded {
		return ContinuePlan{}
	}
	plan := a.continuePlanLayers(s, m)
	// 任务弹窗续聊互斥整删（批 4）：续聊运行中不再阻塞主
	// 轮继续入口——并发续聊/续派靠 per-child 串行队列+
	// 消费时寻址串行（运行中转 steer/延后），不靠入口互
	// 斥。异步派发运行中仍不挂继续入口：工作在后台推进，
	// 状态只在任务列表/弹窗报一处，主对话不挂第二处状态；
	// 完成后汇报收敛再按真实未完成选层。只认 LiveSubagent
	// 真运行，永久 running 残留不挡。
	if plan.Label != "" {
		for _, c := range m.Tools {
			if c == nil || strings.ToLower(c.Name) != "subagent" ||
				c.State != ToolRunning || !c.LiveSubagent {
				continue
			}
			if d, ok := subagentDetailsOf(c); ok &&
				d.Subagent.Async && !d.Subagent.Final {
				return ContinuePlan{}
			}
		}
	}
	return plan
}

// continuePlanLayers 是选层本体（失效判定在 ContinuePlanFor）。
func (a *App) continuePlanLayers(s *Session, m *Message) ContinuePlan {
	children := failedSubagentChildren(m)
	unfinishedText := appendTaskGraphAdvice(s, m, ContinueUnfinishedText(m))
	// 降级来源两处:断点不可恢复提示还在,或提示已被「知道了」
	// 摘掉但警告转存 ContinueWarning(批3,不可绕)。后者不再给
	// 关闭按钮——警告只能靠真继续一轮并带核对来解除。
	degraded := (m.Recovery != nil && m.Recovery.State == "unrecoverable") ||
		m.ContinueWarning != ""
	degradedReason := m.ContinueWarning
	if m.Recovery != nil && m.Recovery.State == "unrecoverable" {
		degradedReason = m.Recovery.Reason
	}
	dismissable := m.Recovery != nil && m.Recovery.State == "unrecoverable"

	// 1. 断点恢复优先：能从 checkpoint 续跑就不新开一轮重做。
	if m.Recovery != nil && m.Recovery.State == "recoverable" {
		return ContinuePlan{
			Kind: ContinueRecover, Label: "一键恢复",
			Detail: recoveryDetail(m.Recovery), DismissLabel: "不恢复",
			FailedSubagents: len(children),
		}
	}
	// 2. 继续未完成（失败子任务续派清单已并进文本）。
	if unfinishedText != "" {
		plan := ContinuePlan{
			Kind: ContinueUnfinished, Label: "继续未完成", Text: unfinishedText,
			Detail:          "新开一轮带已收集内容与未完成项继续，不从头重做",
			FailedSubagents: len(children),
		}
		if len(children) > 0 {
			plan.Detail += "；失败子任务续派同一子会话"
		}
		if degraded {
			plan.Degraded, plan.Reason = true, degradedReason
			if dismissable {
				plan.DismissLabel = "知道了"
			}
			plan.Detail = "断点不可恢复：" + degradedReason +
				" 降级为" + plan.Detail + "（不按断点跳过已完成写入，先核对现状）"
			plan.Text = degradedContinueText(plan.Text, degradedReason)
		}
		return plan
	}
	// 3. 只有失败子会话可续派。
	if len(children) > 0 {
		plan := ContinuePlan{
			Kind: ContinueSubagents, Label: "续派失败子任务",
			Text: appendTaskGraphAdvice(s, m, continueSubagentsText(m, children)),
			Detail: fmt.Sprintf("新开一轮用 childSessionId 续派 %d 个失败子会话，带原上下文继续，不从头重做",
				len(children)),
			FailedSubagents: len(children),
		}
		if degraded {
			plan.Degraded, plan.Reason = true, degradedReason
			if dismissable {
				plan.DismissLabel = "知道了"
			}
			plan.Detail = "断点不可恢复：" + degradedReason +
				" 降级为" + plan.Detail + "（不按断点跳过已完成写入，先核对现状）"
			plan.Text = degradedContinueText(plan.Text, degradedReason)
		}
		return plan
	}
	// 4. 不可恢复且无降级内容：只明示原因，不给假按钮。警告
	// 已转存(提示摘过)时不再给「知道了」重复绕过;手动下一轮
	// preamble 仍带先核对现状(见 turn_lifecycle 警告段)。
	if degraded {
		plan := ContinuePlan{
			Kind:   ContinueBlocked,
			Reason: degradedReason,
			Detail: "本轮无法一键恢复：" + degradedReason,
		}
		if dismissable {
			plan.DismissLabel = "知道了"
		}
		return plan
	}
	return ContinuePlan{}
}

// rollbackFailedContinueSend 回滚一次派发失败的继续/恢复发送
// 追加的用户+失败助手消息（评审中 7）：失败已由返回值明示给
// 点击方，留着失败轮次会让旧入口 superseded、checkpoint
// 入口实际丢失无法重试。只回滚恰好本次追加的两条（排队消息
// 已被收尾排空等情况不乱删）；失败轮次 run 日志落墓碑，
// 对账不复活。
func (a *App) rollbackFailedContinueSend(s *Session, snapshot int) {
	if s == nil || snapshot < 0 || len(s.Messages) < snapshot+2 {
		return
	}
	failed := s.Messages[snapshot+1]
	// Failed 或仍 Streaming 都回滚(批3):真实窗口里收尾经
	// dispatch 异步 apply,同步派发失败返回时 Failed 可能还没
	// 落上,只认 Failed 会让失败轮留下来 supersede 旧入口。
	// 摘掉后迟到的收尾回调找不到本轮即空操作。
	if failed == nil || failed.Role != RoleAssistant || (!failed.Failed && !failed.Streaming) {
		return
	}
	a.recordRunTombstone(s.BotID, s.ID, failed.ID, "continue-dispatch-failed")
	// 只摘本次追加的用户+失败助手两条；收尾期间追加的收件箱
	// 存量无模式汇报等保留（它不 supersede 入口，见 continueSuperseded）。
	s.Messages = append(s.Messages[:snapshot], s.Messages[snapshot+2:]...)
	if n := len(s.Messages); n > 0 && s.Messages[n-1] != nil {
		s.Preview = Clip(s.Messages[n-1].Text, 88)
	} else {
		s.Preview = ""
	}
	a.persist()
}

// ExecuteContinue 执行统一继续选中的层：断点层走 RecoverRun，
// 文本层把继续话术作为新一轮直发同一会话（不经输入框草稿：
// Send 的静默失败面——无机器人/带图排队——曾让继续
// 报假成功、摘提示、污染草稿、误带待发图片，评审中 7）。
// 前置条件逐项明示拒绝；直发后核对派发结果，真发出才摘降级
// 提示并消费入口，派发失败保留提示与入口状态并返回原因。
func (a *App) ExecuteContinue(sessionID, turn int) error {
	s := a.SessionByID(sessionID)
	if s == nil {
		return errors.New("会话不存在")
	}
	var m *Message
	for _, msg := range s.Messages {
		if msg != nil && msg.ID == turn {
			m = msg
		}
	}
	if m == nil {
		return errors.New("找不到这一轮")
	}
	plan := a.ContinuePlanFor(s, m)
	switch plan.Kind {
	case ContinueRecover:
		return a.RecoverRun(sessionID, turn)
	case ContinueUnfinished, ContinueSubagents:
		if s.Running() {
			return errors.New("本会话正在执行，先等它结束或停止本轮")
		}
		if s.BotID == 0 || a.BotByID(s.BotID) == nil {
			return errors.New("这个会话没有可用的机器人，无法继续；会话与记录保留")
		}
		if a.Current() == nil || a.Current().ID != s.ID {
			return errors.New("先切到该会话再继续")
		}
		if strings.TrimSpace(a.Draft) != "" || len(a.DraftImages) > 0 {
			return errors.New("输入框已有草稿或待发图片，先发送或清空再继续（继续不会带走它们）")
		}
		// 直发并核对：派发失败明示返回并回滚本次追加消息，
		// 不摘降级提示、不消费入口、不动草稿与待发图片。
		snapshot := len(s.Messages)
		if err := a.sendText(s, plan.Text, nil); err != nil {
			a.rollbackFailedContinueSend(s, snapshot)
			return fmt.Errorf("继续没有发出去：%w（提示保留，可修复后重试）", err)
		}
		// 派发返回成功只代表已交给引擎 goroutine:BotStarting
		// 异步初始化仍可能失败(批3)。入口先摘提示/标记消费防
		// 重复点击,但登记待确认快照——新轮有真进展才落
		// dismissed 事件并清警告,无进展失败/停止则回滚失败轮
		// 并恢复入口,不报假成功。
		a.registerPendingContinue(s, m, snapshot, plan.Degraded, false)
		a.persist()
		return nil
	case ContinueBlocked:
		return fmt.Errorf("%s", plan.Reason)
	default:
		return errors.New("这一轮没有可继续的内容")
	}
}

// DismissContinue 关闭统一继续的提示（不恢复/知道了）：只摘
// 断点恢复提示横幅并记 dismissed 事件，会话与记录保留；但
// 降级警告不可绕（批3）——原因转存 ContinueWarning，解析器
// 重新选层后继续文本仍带先核对现状且不再给关闭按钮，手动
// 下一轮 preamble 同样带警告。警告已转存时再 dismiss 是空
// 操作，不给第二次绕过。
func (a *App) DismissContinue(sessionID, turn int) {
	s := a.SessionByID(sessionID)
	if s != nil {
		for _, m := range s.Messages {
			if m != nil && m.ID == turn && m.Recovery == nil && m.ContinueWarning != "" {
				return
			}
		}
	}
	a.DismissRunRecovery(sessionID, turn)
}

// pendingContinueRestore 是已派发未确认的统一继续/断点恢复
// 入口快照（批3）：新轮真进展确认前保留旧入口的恢复提示与
// 警告，异步初始化失败时原样恢复。
type pendingContinueRestore struct {
	sessionID int
	fromTurn  int
	// recovery/warning 是派发前旧轮的提示与警告快照。
	recovery *RunRecovery
	warning  string
	// degraded 表示文本层降级继续（确认时落 dismissed 事件）；
	// recover 表示断点恢复（确认时落 recovered 事件）。
	degraded bool
	recover  bool
}

// registerPendingContinue 在继续/恢复新轮派发成功后登记待
// 确认入口并先摘旧提示防重复点击：旧轮标记消费、Recovery
// 摘掉（界面即时反馈不变），但 dismissed/recovered 事件与
// 警告清除等真进展确认（confirmPendingContinue）；无进展
// 失败/停止走 restorePendingContinue 恢复入口。snapshot 是
// 派发前消息数，新轮助手消息在 snapshot+1。
func (a *App) registerPendingContinue(s *Session, m *Message, snapshot int, degraded, recover bool) {
	if s == nil || m == nil || snapshot+1 >= len(s.Messages) {
		return
	}
	newTurn := s.Messages[snapshot+1]
	if newTurn == nil || newTurn.Role != RoleAssistant {
		return
	}
	p := &pendingContinueRestore{
		sessionID: s.ID, fromTurn: m.ID,
		recovery: m.Recovery, warning: m.ContinueWarning,
		degraded: degraded, recover: recover,
	}
	m.Recovery = nil
	m.ContinueConsumed = true
	if a.pendingContinue == nil {
		a.pendingContinue = map[int]*pendingContinueRestore{}
	}
	a.pendingContinue[newTurn.ID] = p
	// 引擎同步收尾（无异步窗口）时立即按结局确认/恢复，
	// 不留永远等不到回调的待确认登记。
	if !newTurn.Streaming {
		if newTurn.Failed {
			a.restorePendingContinue(s, newTurn)
		} else {
			a.confirmPendingContinue(newTurn.ID)
		}
	}
}

// confirmPendingContinue 在继续/恢复新轮出现真进展（首个
// 增量/思考/工具/用量）或 done 收尾时确认消费入口：落
// dismissed/recovered 事件、清降级警告。幂等：无登记空操作。
// 必须在 UI 线程调用（各进展回调的 apply 内）。
func (a *App) confirmPendingContinue(newTurn int) {
	p, ok := a.pendingContinue[newTurn]
	if !ok {
		return
	}
	delete(a.pendingContinue, newTurn)
	s := a.SessionByID(p.sessionID)
	if s == nil {
		return
	}
	for _, m := range s.Messages {
		if m != nil && m.ID == p.fromTurn {
			m.ContinueWarning = ""
			break
		}
	}
	switch {
	case p.recover:
		a.appendRunEvent(RunEvent{
			Type: RunEventRecovered, SessionID: p.sessionID, BotID: s.BotID, RunID: p.fromTurn,
			Status: RunRecovered,
		})
	case p.degraded && p.recovery != nil:
		a.appendRunEvent(RunEvent{
			Type: RunEventDismissed, SessionID: p.sessionID, BotID: s.BotID, RunID: p.fromTurn,
			Status: RunDismissed,
		})
	}
	a.persist()
}

// restorePendingContinue 在继续/恢复新轮无真进展就失败/停止
// 时恢复旧入口（批3）：回滚本次追加的用户+失败助手消息
// （不 supersede 旧入口）、旧轮恢复提示/警告/未消费状态
// 原样放回，checkpoint 入口保留可修复后重试。收尾的收件箱
// 存量无模式汇报等其它消息保留。幂等：无登记空操作。
func (a *App) restorePendingContinue(s *Session, failed *Message) {
	if s == nil || failed == nil {
		return
	}
	p, ok := a.pendingContinue[failed.ID]
	if !ok || p.sessionID != s.ID {
		return
	}
	delete(a.pendingContinue, failed.ID)
	a.recordRunTombstone(s.BotID, s.ID, failed.ID, "continue-dispatch-failed")
	kept := make([]*Message, 0, len(s.Messages))
	for i, msg := range s.Messages {
		if msg == failed {
			continue
		}
		// 本次追加的用户消息紧挨失败助手之前，一并回滚；
		// 其余消息（含收尾期间的存量无模式汇报/排队新轮）保留。
		if i+1 < len(s.Messages) && s.Messages[i+1] == failed && msg != nil && msg.Role == RoleUser {
			continue
		}
		kept = append(kept, msg)
	}
	s.Messages = kept
	for _, m := range s.Messages {
		if m != nil && m.ID == p.fromTurn {
			m.Recovery = p.recovery
			m.ContinueWarning = p.warning
			m.ContinueConsumed = false
			break
		}
	}
	if n := len(s.Messages); n > 0 && s.Messages[n-1] != nil {
		s.Preview = Clip(s.Messages[n-1].Text, 88)
	} else {
		s.Preview = ""
	}
	a.persist()
}
