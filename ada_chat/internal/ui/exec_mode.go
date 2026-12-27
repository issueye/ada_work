package ui

import (
	"fmt"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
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

// robotAssistant 画机器人模式轮次:应答 + 状态行(执行中)/完成报告(结束后),
// 过程可展开回看;ask/审批/强纠正冒泡不吞。
func (u *UI) robotAssistant(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message, view messageView) {
	if ack := strings.TrimSpace(m.Ack); ack != "" {
		mui.Text(c, ack).FontSize(14).LineHeight(1.55).TextColor(tk.Text)
	}
	u.robotBubbleEvents(c, tk, s, m)
	if m.Streaming {
		u.robotStatusRow(c, tk, s, m)
	} else if m.Report != nil {
		u.execReportCard(c, tk, s, m)
	} else {
		u.finalText(c, m)
	}
	// 过程回看:与AGENT 模式同一套折叠行,点开看工具/思考全过程。
	if !m.Streaming && (hasCollapsibleProcess(m) || len(m.Tools) > 0) {
		u.processSummary(c, tk, m)
		if u.processOpen[m.ID] {
			u.processBody(c, tk, m, view)
			if !m.Streaming {
				u.finalText(c, m)
			}
		}
	}
	if m.Retry != nil {
		u.retryStatus(c, m.Retry)
	}
}

// robotStatusRow 是机器人模式执行中的状态行:执行中/已用时/当前步/工具数。
func (u *UI) robotStatusRow(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	elapsed := time.Since(m.At)
	if m.At.IsZero() {
		elapsed = 0
	}
	step := robotCurrentStep(s, m)
	label := fmt.Sprintf("后台执行中 · 已用时 %s · %d 个工具", formatElapsed(elapsed), len(m.Tools))
	if sub := robotSubagentStatus(m, time.Now()); sub != "" {
		label += " · " + sub
	} else if step != "" {
		label += " · 当前：" + step
	}
	// 去 AI 味状态行:强调色状态点 + 灰字一行,无色块底无描边。
	// 整行可点:打开后台执行弹窗看 plan/工具流水/子任务。
	row := mui.ButtonBase(c).Label("查看后台执行").Row().Gap(spaceLG).
		AlignItems(mui.Center).Radius(6).Cursor(mui.CursorPointer)
	if row.Hovered() {
		row.Background(tk.PrimaryFillQuaternary)
	}
	row.Children(func() {
		mui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(tk.Primary)
		mui.Text(c, label).FontSize(fontCaption).TextColor(tk.TextSecondary).
			SingleLine().Grow(1).Basis(0).MinWidth(0)
		mui.Text(c, "查看详情").FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
	})
	if row.Clicked() {
		u.openBgExec(s, m)
		c.Invalidate()
	}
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

// robotBubbleEvents 把必须用户知道的事冒泡到机器人模式状态行上方:
// 待回答提问、待审批。机器人模式不吞关键事件。
func (u *UI) robotBubbleEvents(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	var lines []string
	for _, q := range u.App.Questions {
		if q.Turn == m.ID && len(q.Items) > 0 {
			lines = append(lines, "需要你回答："+app.Clip(q.Items[0].Question, 80))
		}
	}
	for _, ap := range u.App.Approvals {
		if ap.Turn == m.ID {
			lines = append(lines, "等待审批："+app.Clip(ap.Op+" "+ap.Target, 80))
		}
	}
	for _, line := range lines {
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Icon(c, lucide.CircleAlert()).FontSize(13).TextColor(tk.Warning).Shrink(0)
			mui.Text(c, line).FontSize(fontCaption).TextColor(tk.Text).
				Grow(1).Basis(0).MinWidth(0)
		})
	}
}

// execReportCard 画机器人模式完成报告:结论/契约核对/改动/产物/验证/未完成/风险,
// 空段不展示;有未完成时给一键继续入口。
// 去 AI 味:上下发丝线分隔的纯文本段落,不再整卡色块底+主色竖条;
// 段名小号弱化,条目用短横;继续按钮中性实心。
func (u *UI) execReportCard(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	r := m.Report
	if r == nil {
		return
	}
	mui.Column(c).Gap(spaceMD).PaddingY(space10).Children(func() {
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			kit.Text(c, "汇报", display.TextProps{Strong: true, FontSize: 14})
			if m.Elapsed > 0 {
				kit.Text(c, "用时 "+formatElapsed(m.Elapsed), display.TextProps{
					Type: display.TextSecondary, FontSize: fontCaption,
				})
			}
			mui.Spacer(c)
			detail := mui.ButtonBase(c).Label("查看执行详情").Radius(6).
				Cursor(mui.CursorPointer).Padding(spaceXS, spaceMD)
			if detail.Hovered() {
				detail.Background(tk.PrimaryFillQuaternary)
			}
			detail.Children(func() {
				mui.Text(c, "执行详情").FontSize(fontCaption).TextColor(tk.TextTertiary)
			})
			if detail.Clicked() {
				u.openBgExec(s, m)
				c.Invalidate()
			}
		})
		reportSection(c, tk, "结论", []string{r.Conclusion})
		reportSection(c, tk, "契约核对", briefCheckLines(r))
		reportSection(c, tk, "改动", changeLines(r))
		reportSection(c, tk, "产物", r.Artifacts)
		reportSection(c, tk, "验证", r.Validation)
		reportSection(c, tk, "模型用量", r.Models)
		if r.Cost != "" {
			reportSection(c, tk, "成本", []string{r.Cost})
		}
		reportSection(c, tk, "未完成", r.Unfinished)
		reportSection(c, tk, "风险", r.Risks)
		// 插件汇报段(批 3)排在宿主判定段之后,恒标来源插件。
		for _, sec := range extraReportSections(r) {
			reportSection(c, tk, sec.title, sec.lines)
		}
		// 有断点恢复提示时以恢复为准，不再并排「继续未完成」双入口。
		if text := app.ContinueUnfinishedText(m); text != "" && m.Recovery == nil && s != nil &&
			u.App.Current() != nil && u.App.Current().ID == s.ID && !u.App.Busy() {
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				btn := kit.Button(c, "继续未完成", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
				// 主操作中性实心:强调色只绑小信号,不做整块按钮底。
				bg := tk.BgSolid
				if btn.Hovered() {
					bg = tk.BgSolidHover
				}
				btn.Background(bg).TextColor(tk.BgContainer).Border(1, bg).Radius(6)
				if btn.Clicked() {
					if strings.TrimSpace(u.App.Draft) != "" {
						feedback.ShowToast(c, feedback.ToastProps{
							Title: "输入框已有草稿", Description: "先发送或清空草稿，再一键继续。", Type: feedback.ToastInfo,
						})
					} else {
						u.App.Draft = text
						u.App.Send()
					}
				}
				kit.Text(c, "带已收集内容与子会话续派，不从头重做", display.TextProps{
					Type: display.TextSecondary, FontSize: fontCaption,
				})
			})
		}
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
	})
}

func reportSection(c *mui.Context, tk *theme.Tokens, title string, items []string) {
	var kept []string
	for _, it := range items {
		it = strings.TrimSpace(it)
		// 旧汇报的空段占位不展示:有内容才展示该段。
		if it == "" || it == "无" || it == "无文件改动记录" || it == "无验证记录" || it == "无记录" {
			continue
		}
		kept = append(kept, it)
	}
	if len(kept) == 0 {
		return
	}
	mui.Column(c).Gap(spaceXS).Children(func() {
		mui.Text(c, title).FontSize(fontCaption).TextColor(tk.TextSecondary)
		for _, it := range kept {
			if title == "结论" {
				markdownView(c, it, markdown.MarkdownProps{Variant: markdown.Chat})
			} else {
				mui.Text(c, "– "+it).FontSize(13).LineHeight(1.5).TextColor(tk.Text)
			}
		}
	})
}

// extraReportSection 是插件汇报段的渲染形态:标题恒带来源
// 插件,空行/空段过滤。汇报卡与后台弹窗共用,同口径。
type extraReportSection struct {
	title string
	lines []string
}

func extraReportSections(r *app.ExecReport) []extraReportSection {
	if r == nil {
		return nil
	}
	var out []extraReportSection
	for _, sec := range r.Extra {
		var lines []string
		for _, line := range sec.Lines {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
		if len(lines) == 0 {
			continue
		}
		out = append(out, extraReportSection{
			title: sec.Title + " · 插件 " + sec.PluginID, lines: lines,
		})
	}
	return out
}

// briefCheckLines 把契约核对渲染成逐项一行:状态+条目+证据,可追溯。
func briefCheckLines(r *app.ExecReport) []string {
	if r == nil || len(r.Checks) == 0 {
		return nil
	}
	var out []string
	for _, ck := range r.Checks {
		state := "未核对"
		switch {
		case ck.Done || ck.State == "done":
			state = "完成"
		case ck.State == "unfinished":
			state = "未完成"
		}
		line := state + " " + ck.ID + " " + ck.Text
		if ck.Evidence != "" {
			line += "（" + ck.Evidence + "）"
		}
		out = append(out, line)
	}
	return out
}

// changeLines 改动段:diff stat 在前、改动文件逐行;无改动返回空,
// 界面不展示改动段,不伪造。
func changeLines(r *app.ExecReport) []string {
	if r == nil || len(r.Changes) == 0 {
		return nil
	}
	out := make([]string, 0, len(r.Changes)+1)
	if r.DiffStat != "" {
		out = append(out, r.DiffStat)
	}
	return append(out, r.Changes...)
}

// briefLines 执行中展示任务契约:目标/交付/验收,用户能核对接活口径。
func briefLines(b *app.TaskBrief) []string {
	if b == nil {
		return nil
	}
	out := []string{"目标：" + b.Goal}
	for _, it := range b.Deliverables {
		out = append(out, "交付 "+it.ID+"："+it.Text)
	}
	for _, it := range b.Acceptance {
		out = append(out, "验收 "+it.ID+"："+it.Text)
	}
	for _, d := range b.Decisions {
		out = append(out, "需拍板："+d)
	}
	return out
}
