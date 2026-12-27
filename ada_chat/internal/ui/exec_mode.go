package ui

import (
	"fmt"
	"path"
	"strings"
	"time"

	"ada_chat/internal/lobe/display"
	"ada_chat/internal/lobe/markdown"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"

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
		if m.Streaming {
			// 执行中先回复全文常显:用户确认接活口径靠它。
			mui.Text(c, ack).FontSize(14).LineHeight(1.55).TextColor(tk.Text)
		} else {
			// 完成后先回复折叠成一行:汇报才是结论面,先回复
			// 不再与汇报同屏占高;点开页内展开全文,不弹窗。
			u.robotAckFold(c, tk, m, ack)
		}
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

// robotAckFold 是完成后折叠的先回复行:灰字一行摘要+展开入口,
// 与汇报折叠行同口径(reportOpen 记展开态),默认折叠。
func (u *UI) robotAckFold(c *mui.Context, tk *theme.Tokens, m *app.Message, ack string) {
	key := fmt.Sprintf("%d:ack", m.ID)
	open := u.reportOpen[key]
	mui.Column(c).Gap(spaceXS).Children(func() {
		label := "展开先回复"
		if open {
			label = "收起先回复"
		}
		row := mui.ButtonBase(c).Label(label).Row().FillWidth().
			Padding(spaceXS, 0).Gap(spaceMD).AlignItems(mui.Center).
			Cursor(mui.CursorPointer).Unselectable()
		if row.Hovered() {
			row.Background(tk.PrimaryFillQuaternary).Radius(6)
		}
		row.Children(func() {
			mui.Text(c, "先回复已折叠").FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
			mui.Text(c, app.Clip(strings.Join(strings.Fields(ack), " "), 72)).
				FontSize(fontCaption).TextColor(tk.TextSecondary).
				SingleLine().Grow(1).Basis(0).MinWidth(0)
			act := "展开 ›"
			if open {
				act = "收起 ‹"
			}
			mui.Text(c, act).FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
		})
		if row.Clicked() {
			if u.reportOpen == nil {
				u.reportOpen = map[string]bool{}
			}
			u.reportOpen[key] = !open
			c.Invalidate()
		}
		if open {
			mui.Text(c, ack).FontSize(14).LineHeight(1.55).TextColor(tk.Text)
		}
	})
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

// execReportCard 画机器人模式完成报告:汇报头带定性,结论一段、
// 待办一行,契约核对/验证折叠成一行状态(点开页内展开证据),
// 用量+成本一行 muted 小字;空段不展示。继续入口统一在
// 会话内继续行（批 D），汇报卡不另设按钮。
// 去 AI 味:上下发丝线分隔的纯文本段落,不再整卡色块底+主色竖条。
func (u *UI) execReportCard(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	r := m.Report
	if r == nil {
		return
	}
	mui.Column(c).Gap(spaceMD).PaddingY(space10).Children(func() {
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			kit.Text(c, "汇报", display.TextProps{Strong: true, FontSize: 14})
			meta := reportQualifierText(r)
			if m.Elapsed > 0 {
				meta = "用时 " + formatElapsed(m.Elapsed) + " · " + meta
			}
			kit.Text(c, meta, display.TextProps{
				Type: display.TextSecondary, FontSize: fontCaption,
			})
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
		u.reportBody(c, tk, m)
		// 继续入口不在汇报卡另设：会话内统一继续行（批 D，
		// ContinuePlan 选层）一个主按钮，汇报只报事实。底部不
		// 再加发丝线:折叠行自带分隔,与过程行之间留白分层。
	})
}

// reportBody 是汇报卡与后台弹窗共用的汇报体(同口径):结论一段
// (无「结论」标题)、待办一行、契约核对/验证折叠状态行、改动/
// 产物/风险(空段不展示、同源去重)、插件段、用量成本一行。
func (u *UI) reportBody(c *mui.Context, tk *theme.Tokens, m *app.Message) {
	r := m.Report
	if r == nil {
		return
	}
	mui.Column(c).Gap(spaceMD).Children(func() {
		if concl := reportConclusionText(r); concl != "" {
			markdownView(c, concl, markdown.MarkdownProps{Variant: markdown.Chat})
		}
		if todos := reportTodos(r); len(todos) > 0 {
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Start).Children(func() {
				mui.Text(c, "待办").FontSize(13).FontWeight(600).TextColor(tk.Text).Shrink(0)
				mui.Text(c, strings.Join(todos, " · ")).FontSize(13).LineHeight(1.5).
					TextColor(tk.Text).Grow(1).Basis(0).MinWidth(0)
			})
		}
		if len(r.Checks) > 0 {
			summary, tone := checksFoldSummary(r)
			u.reportFold(c, tk, m, "checks", "契约核对", summary, tone, briefCheckLines(r))
		}
		if summary, tone, lines, show := validationFold(r, m); show {
			u.reportFold(c, tk, m, "validation", "验证", summary, tone, lines)
		}
		reportMutedLine(c, tk, "改动", changeSummaryLine(r))
		reportMutedLine(c, tk, "产物", strings.Join(reportArtifacts(r), " · "))
		reportSection(c, tk, "风险", reportRiskLines(r, m))
		// 插件汇报段(批 3)排在宿主判定段之后,恒标来源插件。
		for _, sec := range extraReportSections(r) {
			reportSection(c, tk, sec.Title, sec.Lines)
		}
		if usage := reportUsageLine(r); usage != "" {
			mui.Text(c, usage).FontSize(fontCaption).TextColor(tk.TextTertiary)
		}
	})
}

// 折叠行状态点色调:灰=无异常,琥珀=未核对/无验证,红=验证失败。
const (
	reportToneMuted = app.ReportToneMuted
	reportToneAmber = app.ReportToneAmber
	reportToneError = app.ReportToneError
)

// agentCheckFold 画 AGENT 轻核对行（批 D）：app 层判定异常
// （有写入无验证/验证失败/plan 未完/子任务失败）才出一条
// 折叠行，点开页内展开证据；正常轮次与机器人轮次静默，
// 不动模式定性、不弹窗。
func (u *UI) agentCheckFold(c *mui.Context, tk *theme.Tokens, s *app.Session, m *app.Message) {
	check := u.App.AgentTurnCheck(s, m)
	if check == nil {
		return
	}
	tone := reportToneAmber
	if check.Failed {
		tone = reportToneError
	}
	u.reportFold(c, tk, m, "agent-check", "核对", check.Summary, tone, check.Lines)
}

// reportFold 画一行折叠状态:状态点+段名+状态摘要+展开入口,
// 点开页内展开证据行,不弹窗。默认折叠。
func (u *UI) reportFold(c *mui.Context, tk *theme.Tokens, m *app.Message,
	section, title, summary string, tone int, lines []string) {
	key := fmt.Sprintf("%d:%s", m.ID, section)
	open := u.reportOpen[key]
	mui.Column(c).Gap(spaceXS).Children(func() {
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		label := "展开" + title
		if open {
			label = "收起" + title
		}
		row := mui.ButtonBase(c).Label(label).Row().FillWidth().
			Padding(spaceXS, 0).Gap(spaceMD).AlignItems(mui.Center).
			Cursor(mui.CursorPointer).Unselectable()
		if row.Hovered() {
			row.Background(tk.PrimaryFillQuaternary).Radius(6)
		}
		row.Children(func() {
			dot := tk.TextTertiary
			switch tone {
			case reportToneAmber:
				dot = tk.Warning
			case reportToneError:
				dot = tk.Error
			}
			mui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
			mui.Text(c, title).FontSize(13).FontWeight(500).TextColor(tk.Text).Shrink(0)
			mui.Text(c, summary).FontSize(fontCaption).TextColor(tk.TextSecondary).
				SingleLine().Grow(1).Basis(0).MinWidth(0)
			act := "展开 ›"
			if open {
				act = "收起 ‹"
			}
			mui.Text(c, act).FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
		})
		if row.Clicked() {
			if u.reportOpen == nil {
				u.reportOpen = map[string]bool{}
			}
			u.reportOpen[key] = !open
			c.Invalidate()
		}
		if open {
			for _, line := range lines {
				mui.Text(c, "– "+line).FontSize(13).LineHeight(1.5).TextColor(tk.Text)
			}
		}
	})
}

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

// reportMutedLine 是改动/产物的一行 muted 摘要(深色设计稿):
// 段名+摘要同行小字,不再段标题+逐行列表占高;明细在执行详情看。
func reportMutedLine(c *mui.Context, tk *theme.Tokens, title, summary string) {
	if strings.TrimSpace(summary) == "" {
		return
	}
	mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		mui.Text(c, title).FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
		mui.Text(c, summary).FontSize(fontCaption).TextColor(tk.TextSecondary).
			SingleLine().Grow(1).Basis(0).MinWidth(0)
	})
}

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
