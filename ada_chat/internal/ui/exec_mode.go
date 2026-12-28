package ui

import (
	"fmt"
	"path"
	"strings"
	"time"

	"ada_chat/internal/app"
)

// execModeLabel 是标题栏的对话模式标识:模式创建时选定、之后固定,
// 顶部只展示不切换;如需改模式新建会话。
func execModeLabel(mode string) string {
	if mode == app.ExecModeRobot {
		return "机器人模式"
	}
	return "AGENT 模式"
}

// createExecMode 是侧栏创建切换的当前模式:空值按机器人模式。
func (u *UI) createExecMode() string {
	if app.NormalizeExecMode(u.createMode) == app.ExecModeAgent {
		return app.ExecModeAgent
	}
	return app.ExecModeRobot
}

// createButtonLabel 是创建切换左侧按钮文案:随右侧切换的模式变。
func (u *UI) createButtonLabel() string {
	if u.createExecMode() == app.ExecModeAgent {
		return "新建 AGENT"
	}
	return "新建机器人"
}

// robotTurn 判断这一轮现在是否按机器人模式呈现:发送时快照为机器人模式,或会话
// 当前模式为机器人模式(模式创建时固定)。
func (u *UI) robotTurn(s *app.Session, m *app.Message) bool {
	if m == nil {
		return false
	}
	if m.Streaming {
		return u.App.EffectiveExecMode(s) == app.ExecModeRobot
	}
	return app.NormalizeExecMode(m.ExecMode) == app.ExecModeRobot
}

// robotSubagentStatus 汇总正在跑的子任务:几个并行、谁在跑、跑了多久。
// 状态行直接可见,不用展开过程。无子任务在跑时返回空。
func robotSubagentStatus(m *app.Message, now time.Time) string {
	type running struct {
		label   string
		elapsed time.Duration
	}
	var list []running
	for _, c := range m.Tools {
		if c == nil || c.Name != "subagent" || c.State != app.ToolRunning {
			continue
		}
		r := running{label: "子任务"}
		if d, ok := parseSubagentDetails(c.Details); ok {
			if desc := strings.TrimSpace(d.Subagent.Description); desc != "" {
				r.label = app.Clip(desc, 24)
			} else if ag := strings.TrimSpace(d.Subagent.Agent); ag != "" {
				r.label = ag + " 子任务"
			}
			if !d.Subagent.StartedAt.IsZero() && now.After(d.Subagent.StartedAt) {
				r.elapsed = now.Sub(d.Subagent.StartedAt)
			}
		}
		list = append(list, r)
	}
	if len(list) == 0 {
		return ""
	}
	if len(list) == 1 {
		s := "子任务「" + list[0].label + "」"
		if list[0].elapsed > 0 {
			s += "已跑 " + formatElapsed(list[0].elapsed)
		} else {
			s += "运行中"
		}
		return s
	}
	var longest time.Duration
	var names []string
	for _, r := range list {
		names = append(names, r.label)
		if r.elapsed > longest {
			longest = r.elapsed
		}
	}
	s := fmt.Sprintf("%d 个子任务并行（%s）", len(list), app.Clip(strings.Join(names, "、"), 48))
	if longest > 0 {
		s += "，最久 " + formatElapsed(longest)
	}
	return s
}

func robotCurrentStep(s *app.Session, m *app.Message) string {
	if s != nil && s.Todo != nil {
		for _, step := range s.Todo.Steps {
			if step.Status == "in_progress" {
				return app.Clip(step.Content, 48)
			}
		}
	}
	for i := len(m.Tools) - 1; i >= 0; i-- {
		if m.Tools[i].State == app.ToolRunning {
			return m.Tools[i].Name
		}
	}
	if n := len(m.Tools); n > 0 {
		return m.Tools[n-1].Name
	}
	return "思考中"
}

// 折叠行状态点色调:灰=无异常,琥珀=未核对/无验证,红=验证失败。
const (
	reportToneMuted = app.ReportToneMuted
	reportToneAmber = app.ReportToneAmber
	reportToneError = app.ReportToneError
)

// 以下汇报折叠纯逻辑已下沉 app/report_fold.go（批 F：桌面汇报卡
// 与移动端汇报投影同源判定），这里只留旧名薄包装供渲染与测试。
func reportQualifierText(r *app.ExecReport) string  { return app.ReportQualifierText(r) }
func reportConclusionText(r *app.ExecReport) string { return app.ReportConclusionText(r) }
func reportTodos(r *app.ExecReport) []string        { return app.ReportTodos(r) }
func checksFoldSummary(r *app.ExecReport) (string, int) {
	return app.ChecksFoldSummary(r)
}
func validationFold(r *app.ExecReport, m *app.Message) (string, int, []string, bool) {
	return app.ValidationFold(r, m)
}
func reportArtifacts(r *app.ExecReport) []string { return app.ReportArtifacts(r) }
func reportRiskLines(r *app.ExecReport, m *app.Message) []string {
	return app.ReportRiskLines(r, m)
}
func reportUsageLine(r *app.ExecReport) string { return app.ReportUsageLine(r) }
func reportValidationLines(r *app.ExecReport) []string {
	return app.ReportValidationLines(r)
}

type extraReportSection = app.ExtraReportSection

func extraReportSections(r *app.ExecReport) []extraReportSection {
	return app.ExtraReportSections(r)
}
func briefCheckLines(r *app.ExecReport) []string { return app.BriefCheckLines(r) }
func changeLines(r *app.ExecReport) []string     { return app.ChangeLines(r) }

// changeSummaryLine 把改动文件压成一行:前两个文件名 · 等 N 个文件。
func changeSummaryLine(r *app.ExecReport) string {
	if r == nil || len(r.Changes) == 0 {
		return ""
	}
	names := make([]string, 0, 2)
	for _, f := range r.Changes {
		if len(names) == 2 {
			break
		}
		names = append(names, path.Base(strings.ReplaceAll(strings.TrimSpace(f), "\\", "/")))
	}
	line := strings.Join(names, " · ")
	if len(r.Changes) > len(names) {
		line += fmt.Sprintf(" 等 %d 个文件", len(r.Changes))
	}
	return line
}

// briefLines 执行中展示任务契约:目标/交付/验收,用户能核对接活口径。
func briefLines(b *app.TaskBrief) []string {
	if b == nil {
		return nil
	}
	out := []string{"目标：" + b.Goal}
	for _, it := range b.Deliverables {
		line := "交付 " + it.ID + "：" + it.Text
		if it.SupersededBy != "" {
			line += "（已被 " + it.SupersededBy + " 取代，核对以 " + it.SupersededBy + " 为准）"
		}
		out = append(out, line)
	}
	for _, it := range b.Acceptance {
		line := "验收 " + it.ID + "：" + it.Text
		if it.SupersededBy != "" {
			line += "（已被 " + it.SupersededBy + " 取代，核对以 " + it.SupersededBy + " 为准）"
		}
		out = append(out, line)
	}
	for _, a := range b.Amendments {
		switch {
		case a.Rejected != "":
			out = append(out, "修订被拒（口径未变）："+a.Rejected)
		case a.Supersedes != "":
			out = append(out, "修订 "+a.ID+" 取代 "+a.Supersedes+"（原因："+a.Reason+"）")
		default:
			out = append(out, "修订新增 "+a.ID+"（原因："+a.Reason+"）")
		}
	}
	for _, d := range b.Decisions {
		out = append(out, "需拍板："+d)
	}
	return out
}
