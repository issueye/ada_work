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
// 不只给用户副文案。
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
				if later != nil {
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

// ContinuePlanFor 按优先级为一轮选继续层。纯判定不改状态；
// 生成中/摘要轮/已消费/已被后续轮次取代的没有继续入口。
// s 可为 nil（只认消息快照与消费标记，不判 superseded/shared）。
func (a *App) ContinuePlanFor(s *Session, m *Message) ContinuePlan {
	if m == nil || m.Streaming || m.Compact != nil || m.ContinueConsumed {
		return ContinuePlan{}
	}
	if continueSuperseded(s, m) {
		return ContinuePlan{}
	}
	plan := a.continuePlanLayers(s, m)
	// shared 互斥：成员自身会话现在开不了新一轮。入口明示阻塞
	// 而不是给按钮后静默排队（排队文本会在 shared 结束后与
	// 用户期间的手动推进重复执行）；shared 结束后解析器自动
	// 恢复原层。无按钮层（Blocked 明示原因）不受影响。
	if plan.Label != "" && s != nil && s.TaskID == 0 && a != nil &&
		a.sharedTaskRunningFor(s.BotID) {
		reason := "该机器人的 shared 任务正在执行，与自身会话互斥；等它结束后再继续（不会排队，避免重复执行）"
		return ContinuePlan{
			Kind: ContinueBlocked, Reason: reason,
			Detail:          "暂时不能继续：" + reason,
			FailedSubagents: plan.FailedSubagents,
		}
	}
	return plan
}

// continuePlanLayers 是选层本体（失效/shared 判定在 ContinuePlanFor）。
func (a *App) continuePlanLayers(s *Session, m *Message) ContinuePlan {
	children := failedSubagentChildren(m)
	unfinishedText := appendTaskGraphAdvice(s, m, ContinueUnfinishedText(m))
	degraded := m.Recovery != nil && m.Recovery.State == "unrecoverable"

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
			plan.Degraded, plan.Reason = true, m.Recovery.Reason
			plan.DismissLabel = "知道了"
			plan.Detail = "断点不可恢复：" + m.Recovery.Reason +
				" 降级为" + plan.Detail + "（不按断点跳过已完成写入，先核对现状）"
			plan.Text = degradedContinueText(plan.Text, m.Recovery.Reason)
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
			plan.Degraded, plan.Reason = true, m.Recovery.Reason
			plan.DismissLabel = "知道了"
			plan.Detail = "断点不可恢复：" + m.Recovery.Reason +
				" 降级为" + plan.Detail + "（不按断点跳过已完成写入，先核对现状）"
			plan.Text = degradedContinueText(plan.Text, m.Recovery.Reason)
		}
		return plan
	}
	// 4. 不可恢复且无降级内容：只明示原因，不给假按钮。
	if degraded {
		return ContinuePlan{
			Kind: ContinueBlocked, DismissLabel: "知道了",
			Reason: m.Recovery.Reason,
			Detail: "本轮无法一键恢复：" + m.Recovery.Reason,
		}
	}
	return ContinuePlan{}
}

// ExecuteContinue 执行统一继续选中的层：断点层走 RecoverRun，
// 文本层把继续话术作为新一轮发进同一会话（降级时先关掉不可
// 恢复提示，提示已在副文案明示过）。草稿未清空/会话不在当前
// 时明示拒绝，不覆盖草稿、不串会话发送。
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
		if a.Current() == nil || a.Current().ID != s.ID {
			return errors.New("先切到该会话再继续")
		}
		if strings.TrimSpace(a.Draft) != "" {
			return errors.New("输入框已有草稿，先发送或清空草稿再继续")
		}
		if plan.Degraded {
			a.DismissRunRecovery(sessionID, turn)
		}
		a.Draft = plan.Text
		a.Send()
		// 入口一次性消费：新一轮已发出，旧轮次入口不复活
		// （后续消息 superseded 之外再落一层显式标记）。
		m.ContinueConsumed = true
		a.persist()
		return nil
	case ContinueBlocked:
		return fmt.Errorf("%s", plan.Reason)
	default:
		return errors.New("这一轮没有可继续的内容")
	}
}

// DismissContinue 关闭统一继续的提示（不恢复/知道了）：只摘
// 断点恢复提示并记 dismissed 事件，会话与记录保留；关掉后
// 解析器按下一层重新选（未完成/续派入口仍在，语义变回普通
// 新开一轮，不再带降级说明）。
func (a *App) DismissContinue(sessionID, turn int) {
	a.DismissRunRecovery(sessionID, turn)
}
