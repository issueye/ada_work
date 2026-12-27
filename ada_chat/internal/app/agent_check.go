package app

// AGENT 轻核对（批 D）：AGENT 轮次不生成机器人汇报、不动模式
// 定性；只在本轮出现异常时给一条折叠核对行，正常轮次静默。
// 异常四类：有写入无验证 / 验证失败 / plan 未完 / 子任务失败。
// 判定口径与机器人汇报同源（写入认 tag+内置兜底、验证结局
// 按模块、插件自报 validation 不算宿主验证、plan 只认本轮
// 更新过的步），只明示不拒绝工具、不停轮、不弹窗。

import (
	"fmt"
	"sort"
	"strings"
)

// AgentCheck 是一条 AGENT 轻核对行：Summary 一行摘要，Lines
// 展开证据，Failed 表示含验证/子任务失败（红点），否则琥珀。
type AgentCheck struct {
	Summary string
	Lines   []string
	Failed  bool
}

// validationOutcomes 按模块收敛一轮验证结局（批 B 口径）：
// 本模块任何验证失败保守记失败并清本模块先前通过；只有本
// 模块宿主观察验证通过才清失败记通过；插件自报通过只记
// SelfReportedPassed，不清失败、不算已验证。机器人汇报与
// AGENT 轻核对共用这一份，不设两套口径。
type validationOutcomes struct {
	Passed             []string
	Failed             []string
	SelfReportedPassed string
}

func turnValidationOutcomes(m *Message) validationOutcomes {
	type moduleOutcome struct{ passed, failed string }
	outcomes := map[string]*moduleOutcome{}
	var selfReported string
	if m != nil {
		for _, c := range m.Tools {
			if c == nil || !isValidationTool(c) || c.State == ToolRunning {
				continue
			}
			label := validationLabel(c)
			if declaredValidation(c) {
				label += selfReportedValidationLabel(c)
			}
			mod := validationModule(c)
			oc := outcomes[mod]
			if oc == nil {
				oc = &moduleOutcome{}
				outcomes[mod] = oc
			}
			switch {
			case c.State == ToolFailed:
				oc.failed, oc.passed = label, ""
			case declaredValidation(c):
				selfReported = label
			default:
				oc.passed, oc.failed = label, ""
			}
		}
	}
	mods := make([]string, 0, len(outcomes))
	for mod := range outcomes {
		mods = append(mods, mod)
	}
	sort.Strings(mods)
	out := validationOutcomes{SelfReportedPassed: selfReported}
	for _, mod := range mods {
		if outcomes[mod].failed != "" {
			out.Failed = append(out.Failed, outcomes[mod].failed)
		} else if outcomes[mod].passed != "" {
			out.Passed = append(out.Passed, outcomes[mod].passed)
		}
	}
	return out
}

// AgentTurnCheck 判定一轮 AGENT 轮次要不要出轻核对行：模式
// 认发送时快照（旧消息无快照认会话定性），机器人轮次走汇报
// 不在此重复；生成中/摘要轮不出；无异常返回 nil（静默）。
func (a *App) AgentTurnCheck(s *Session, m *Message) *AgentCheck {
	if m == nil || m.Streaming || m.Compact != nil {
		return nil
	}
	mode := NormalizeExecMode(m.ExecMode)
	if mode == "" && a != nil {
		mode = a.EffectiveExecMode(s)
	}
	if mode != ExecModeAgent {
		return nil
	}
	var summary []string
	var lines []string
	failed := false

	// 写入与验证：有改动文件才算有写入（与汇报同口径）。
	changed := map[string]bool{}
	var changedFiles []string
	for _, c := range m.Tools {
		if c != nil && isWriteTool(c) && c.State == ToolDone {
			for _, f := range toolChangedFiles(c) {
				if !changed[f] {
					changed[f] = true
					changedFiles = append(changedFiles, f)
				}
			}
		}
	}
	outcomes := turnValidationOutcomes(m)
	if len(outcomes.Failed) > 0 {
		failed = true
		summary = append(summary, fmt.Sprintf("验证失败 %d 项", len(outcomes.Failed)))
		for _, label := range outcomes.Failed {
			lines = append(lines, "验证失败："+label)
		}
	} else if len(changedFiles) > 0 && len(outcomes.Passed) == 0 {
		summary = append(summary, "有写入无验证")
		line := fmt.Sprintf("改动 %d 个文件（%s）无验证记录：未跑项目验证命令，改动未经测试确认",
			len(changedFiles), Clip(strings.Join(changedFiles, "、"), 120))
		if outcomes.SelfReportedPassed != "" {
			line = fmt.Sprintf("改动 %d 个文件（%s）无宿主验证记录：仅有插件自报验证，未经宿主核对，改动未经测试确认",
				len(changedFiles), Clip(strings.Join(changedFiles, "、"), 120))
		}
		lines = append(lines, line)
	}
	// plan 未完：只认本轮更新过的步，旧步不重复报。
	var planLeft []string
	for _, step := range turnTodoSteps(s, m.At) {
		if step.Status != "completed" {
			label := step.Content
			if step.Status == "blocked" {
				label += "（阻塞）"
			}
			planLeft = append(planLeft, label)
		}
	}
	if len(planLeft) > 0 {
		summary = append(summary, fmt.Sprintf("plan 未完 %d 步", len(planLeft)))
		for _, label := range planLeft {
			lines = append(lines, "plan 未完："+label)
		}
	}
	// 子任务失败：逐个点名，可续派的走统一继续行。
	var subFailed []string
	for _, c := range m.Tools {
		if c != nil && strings.ToLower(c.Name) == "subagent" && c.State == ToolFailed {
			subFailed = append(subFailed, subagentLabel(c))
		}
	}
	if len(subFailed) > 0 {
		failed = true
		summary = append(summary, fmt.Sprintf("子任务失败 %d 个", len(subFailed)))
		for _, label := range subFailed {
			lines = append(lines, "子任务失败："+label)
		}
	}
	if len(summary) == 0 {
		return nil
	}
	return &AgentCheck{
		Summary: strings.Join(summary, " · "),
		Lines:   lines,
		Failed:  failed,
	}
}
