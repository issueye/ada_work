package ui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/display"
	"ada_chat/internal/lobe/feedback"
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
			mui.Text(c, "先回复").FontSize(fontCaption).TextColor(tk.TextTertiary).Shrink(0)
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
// 用量+成本一行 muted 小字;空段不展示,有未完成时给一键继续。
// 去 AI 味:上下发丝线分隔的纯文本段落,不再整卡色块底+主色竖条;
// 继续按钮中性实心。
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
		reportSection(c, tk, "改动", changeLines(r))
		reportSection(c, tk, "产物", reportArtifacts(r))
		reportSection(c, tk, "风险", reportRiskLines(r, m))
		// 插件汇报段(批 3)排在宿主判定段之后,恒标来源插件。
		for _, sec := range extraReportSections(r) {
			reportSection(c, tk, sec.title, sec.lines)
		}
		if usage := reportUsageLine(r); usage != "" {
			mui.Text(c, usage).FontSize(fontCaption).TextColor(tk.TextTertiary)
		}
	})
}

// 折叠行状态点色调:灰=无异常,琥珀=未核对/无验证,红=验证失败。
const (
	reportToneMuted = iota
	reportToneAmber
	reportToneError
)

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

// reportQualifierText 汇报头定性:新汇报认落盘值,旧汇报按改动
// 记录推导(有改动报文件数,无改动未改文件)。
func reportQualifierText(r *app.ExecReport) string {
	if r == nil {
		return ""
	}
	if q := strings.TrimSpace(r.Qualifier); q != "" {
		return q
	}
	if len(r.Changes) > 0 {
		return fmt.Sprintf("改动 %d 个文件", len(r.Changes))
	}
	return "未改文件"
}

// reportConclusionText 结论渲染文本:剥旧汇报可能带的「结论」
// 标题/标签,正文直接一段,不再套大标题式段名。
func reportConclusionText(r *app.ExecReport) string {
	if r == nil {
		return ""
	}
	text := strings.TrimSpace(r.Conclusion)
	for {
		line, rest, _ := strings.Cut(text, "\n")
		trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#>*-•· \t"))
		trimmed = strings.TrimSpace(strings.Trim(trimmed, "*"))
		if trimmed == "结论" || trimmed == "汇报" || trimmed == "总结" {
			text = strings.TrimSpace(rest)
			continue
		}
		for _, lb := range []string{"结论", "汇报", "总结"} {
			for _, sep := range []string{"：", ":"} {
				if strings.HasPrefix(trimmed, lb+sep) {
					return strings.TrimSpace(strings.TrimPrefix(trimmed, lb+sep) +
						func() string {
							if rest == "" {
								return ""
							}
							return "\n" + rest
						}())
				}
			}
		}
		return text
	}
}

// reportTodos 待办一行条目:新汇报认 Todos,旧汇报退回未完成段
// (去契约前缀);与结论同源的条目不重复展示。
func reportTodos(r *app.ExecReport) []string {
	if r == nil {
		return nil
	}
	src := r.Todos
	if len(src) == 0 {
		src = r.Unfinished
	}
	var out []string
	for _, it := range src {
		it = strings.TrimSpace(it)
		if strings.HasPrefix(it, "契约未完成 ") {
			if i := strings.Index(it, "："); i > 0 {
				it = strings.TrimSpace(it[i+len("："):])
			}
		}
		if it == "" || it == "无" || it == "无记录" {
			continue
		}
		if sameReportLine(it, r.Conclusion) {
			continue
		}
		dup := false
		for _, kept := range out {
			if sameReportLine(it, kept) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, it)
		}
	}
	return out
}

// checksFoldSummary 契约核对折叠行状态:未核对计数优先明示
// (琥珀点),其次未完成,全核对报总数。
func checksFoldSummary(r *app.ExecReport) (string, int) {
	done, unverified, unfinished := 0, 0, 0
	for _, ck := range r.Checks {
		switch {
		case ck.Done || ck.State == "done":
			done++
		case ck.State == "unfinished":
			unfinished++
		default:
			unverified++
		}
	}
	switch {
	case unverified > 0 && done == 0 && unfinished == 0:
		return fmt.Sprintf("%d 项未核对 · 无工具佐证", unverified), reportToneAmber
	case unverified > 0:
		return fmt.Sprintf("%d/%d 已核对 · %d 项未核对", done, len(r.Checks), unverified), reportToneAmber
	case unfinished > 0:
		return fmt.Sprintf("%d/%d 已核对 · %d 项未完成", done, len(r.Checks), unfinished), reportToneAmber
	default:
		return fmt.Sprintf("%d 项全部核对", len(r.Checks)), reportToneMuted
	}
}

// validationFold 验证折叠行:有验证记录报命令结局(自报明示
// 未经宿主核对,不冒充已验证);无记录时按改动/读取情况报
// 状态,展开看证据行。无工具无核对无改动的纯答复不展示。
func validationFold(r *app.ExecReport, m *app.Message) (string, int, []string, bool) {
	lines := reportValidationLines(r)
	if len(lines) > 0 {
		failed, selfReported := 0, 0
		for _, line := range lines {
			if strings.Contains(line, "（失败）") {
				failed++
			}
			if strings.Contains(line, "插件自报") {
				selfReported++
			}
		}
		switch {
		case failed > 0:
			return fmt.Sprintf("%d 项验证失败", failed), reportToneError, lines, true
		case selfReported == len(lines):
			return "插件自报 · 未经宿主核对", reportToneAmber, lines, true
		default:
			summary := validationLineSummary(lines[0])
			if len(lines) > 1 {
				summary += fmt.Sprintf(" · 共 %d 项", len(lines))
			}
			return summary, reportToneMuted, lines, true
		}
	}
	if len(r.Changes) > 0 {
		return "无验证记录 · 有写入未跑验证命令", reportToneAmber,
			[]string{"有写入但无验证记录：未跑项目验证命令，改动未经测试确认"}, true
	}
	reads := reportReadFiles(m)
	switch {
	case len(reads) > 0:
		lines := make([]string, 0, len(reads)+1)
		for _, f := range reads {
			lines = append(lines, "读取 "+f)
		}
		lines = append(lines, "无写入型任务，未跑验证命令")
		return fmt.Sprintf("读取 %d 文件 · 无写入型任务", len(reads)),
			reportToneMuted, lines, true
	case len(m.Tools) > 0 || len(r.Checks) > 0:
		return "无写入型任务 · 未跑验证命令", reportToneMuted,
			[]string{"本轮无写入型任务，未跑验证命令"}, true
	default:
		return "", reportToneMuted, nil, false
	}
}

// reportValidationLines 验证证据行:与结论/契约核对证据同源的
// 行去重(旧汇报同内容三段反复,渲染只留一份)。
func reportValidationLines(r *app.ExecReport) []string {
	var out []string
	for _, line := range r.Validation {
		line = strings.TrimSpace(line)
		if line == "" || line == "无验证记录" || line == "无记录" {
			continue
		}
		if sameReportLine(line, r.Conclusion) {
			continue
		}
		dup := false
		for _, ck := range r.Checks {
			if ck.Evidence != "" && sameReportLine(line, ck.Evidence) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, line)
		}
	}
	return out
}

// validationLineSummary 把验证证据行压成状态摘要:
// "run_shell go test ./...（通过）：ok" → "go test ./... 通过"。
func validationLineSummary(line string) string {
	s := line
	if i := strings.Index(s, "（通过）"); i > 0 {
		s = strings.TrimSpace(s[:i]) + " 通过"
	} else if i := strings.Index(s, "（失败）"); i > 0 {
		s = strings.TrimSpace(s[:i]) + " 失败"
	}
	s = strings.TrimPrefix(s, "run_shell ")
	s = strings.TrimPrefix(s, "shell ")
	return app.Clip(s, 60)
}

// reportReadFiles 取本轮读取的文件路径(去重),供验证折叠行
// 报「读取 N 文件」;只认 read 类工具的 path 参数。
func reportReadFiles(m *app.Message) []string {
	if m == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, c := range m.Tools {
		if c == nil || c.State == app.ToolFailed {
			continue
		}
		name := strings.ToLower(c.Name)
		if name != "read_file" && name != "read" && name != "view_file" {
			continue
		}
		path := ""
		var args map[string]any
		if json.Unmarshal([]byte(c.Args), &args) == nil {
			for _, k := range []string{"path", "file", "filePath"} {
				if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
					path = strings.TrimSpace(v)
					break
				}
			}
		}
		if path == "" {
			if p := strings.TrimSpace(c.Args); p != "" && !strings.Contains(p, " ") &&
				len([]rune(p)) <= 200 {
				path = p
			}
		}
		if path != "" && !seen[path] {
			seen[path] = true
			out = append(out, path)
		}
	}
	return out
}

// reportArtifacts 产物行:已在改动段列出的文件不重复展示。
func reportArtifacts(r *app.ExecReport) []string {
	changed := map[string]bool{}
	for _, f := range r.Changes {
		changed[strings.TrimSpace(f)] = true
	}
	var out []string
	for _, it := range r.Artifacts {
		it = strings.TrimSpace(it)
		if it == "" || changed[it] {
			continue
		}
		out = append(out, it)
	}
	return out
}

// reportRiskLines 风险行:空段不展示;与折叠行同源的状态
// (未核对计数、验证失败、无验证记录)已在折叠行明示,不再
// 重复一段;与结论/待办同源的行去重。
func reportRiskLines(r *app.ExecReport, m *app.Message) []string {
	_, _, _, foldShown := validationFold(r, m)
	var out []string
	for _, line := range r.Risks {
		line = strings.TrimSpace(line)
		if line == "" || line == "无" || line == "无记录" {
			continue
		}
		if strings.Contains(line, "契约无可追溯证据") ||
			(strings.Contains(line, "项契约") && strings.Contains(line, "未核对")) {
			continue
		}
		if foldShown && (strings.HasPrefix(line, "验证失败：") ||
			strings.HasPrefix(line, "有写入但无验证记录")) {
			continue
		}
		if sameReportLine(line, r.Conclusion) {
			continue
		}
		dup := false
		for _, td := range reportTodos(r) {
			if sameReportLine(line, td) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, line)
		}
	}
	return out
}

var reportUsageNumRe = regexp.MustCompile(`(输入|输出|缓存读)\s*(\d+)`)

// reportUsageLine 模型用量+成本合并一行 muted 小字:模型名 ·
// 输入/输出(k 记法) · 缓存命中 · 费用口径。Models 与 Cost
// 的输入/输出同源只留一份;未配单价明示不估费用。
func reportUsageLine(r *app.ExecReport) string {
	if r == nil {
		return ""
	}
	cost := strings.TrimSpace(r.Cost)
	cache := ""
	if i := strings.Index(cost, "缓存命中"); i >= 0 {
		rest := cost[i:]
		if j := strings.Index(rest, "·"); j > 0 {
			rest = rest[:j]
		}
		cache = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "）"))
		if k := strings.Index(cache, "（"); k > 0 {
			cache = strings.TrimSpace(cache[:k])
		}
	}
	fee := ""
	switch {
	case strings.Contains(cost, "未配"):
		fee = "未配单价，不估费用"
	case strings.Contains(cost, "费用约"):
		rest := cost[strings.Index(cost, "费用约"):]
		if j := strings.Index(rest, "（"); j > 0 {
			rest = rest[:j]
		}
		fee = strings.TrimSpace(rest)
	}
	formatNums := func(s string) string {
		return reportUsageNumRe.ReplaceAllStringFunc(s, func(m string) string {
			parts := reportUsageNumRe.FindStringSubmatch(m)
			n, _ := strconv.Atoi(parts[2])
			return parts[1] + " " + formatTokenCount(n)
		})
	}
	var parts []string
	if len(r.Models) == 1 {
		line := r.Models[0]
		name, rest, _ := strings.Cut(line, "：")
		rest = formatNums(strings.TrimSpace(rest))
		rest = strings.Replace(rest, " · 输出 ", " / 输出 ", 1)
		// 缓存读与成本段缓存命中同源:有命中率时去掉缓存读。
		if cache != "" {
			if i := strings.Index(rest, " · 缓存读 "); i > 0 {
				rest = rest[:i]
			}
		}
		parts = append(parts, strings.TrimSpace(name), rest)
	} else if len(r.Models) > 1 {
		for _, line := range r.Models {
			name, rest, _ := strings.Cut(line, "：")
			rest = formatNums(strings.TrimSpace(rest))
			rest = strings.Replace(rest, " · 输出 ", " / 输出 ", 1)
			if i := strings.Index(rest, " · 缓存读 "); i > 0 {
				rest = rest[:i]
			}
			parts = append(parts, strings.TrimSpace(name)+" "+rest)
		}
	} else if cost != "" {
		// 只有成本行:去掉 token 后缀与单价说明,数字 k 记法。
		line := cost
		if i := strings.Index(line, " · 缓存命中"); i > 0 {
			line = line[:i]
		}
		if i := strings.Index(line, " · 费用约"); i > 0 {
			line = line[:i]
		}
		if i := strings.Index(line, " · 未配"); i > 0 {
			line = line[:i]
		}
		line = strings.Replace(line, " token", "", 1)
		line = formatNums(line)
		line = strings.Replace(line, " · 输出 ", " / 输出 ", 1)
		parts = append(parts, line)
	}
	if cache != "" {
		parts = append(parts, cache)
	}
	if fee != "" {
		parts = append(parts, fee)
	}
	var kept []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " · ")
}

// formatTokenCount token 数 k/M 记法:100500 → 100.5k。
func formatTokenCount(n int) string {
	switch {
	case n >= 1000000:
		return trimDecimal(float64(n)/1000000) + "M"
	case n >= 1000:
		return trimDecimal(float64(n)/1000) + "k"
	default:
		return strconv.Itoa(n)
	}
}

func trimDecimal(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64)
	return strings.TrimSuffix(s, ".0")
}

// sameReportLine 渲染侧同源判定:归一化(只留字母/数字/CJK)
// 后包含即重复,短条目只认近等包含。与生成侧同口径。
func sameReportLine(a, b string) bool {
	na, nb := normalizeReportLine(a), normalizeReportLine(b)
	la, lb := len([]rune(na)), len([]rune(nb))
	if na == "" || nb == "" {
		return false
	}
	if la < 8 || lb < 8 {
		short, long := la, lb
		if short > long {
			short, long = long, short
		}
		return short >= 3 && long-short <= 4 &&
			(strings.Contains(na, nb) || strings.Contains(nb, na))
	}
	return strings.Contains(na, nb) || strings.Contains(nb, na)
}

func normalizeReportLine(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
		}
	}
	return b.String()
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
		// 验收/证据对照:步级 acceptance 与条目文案不同才单列验收,
		// 相同(带 briefRefs 省略 acceptance 的常态)不重复占行。
		if ck.Acceptance != "" && ck.Acceptance != ck.Text {
			line += "｜验收：" + ck.Acceptance
		}
		if ck.Evidence != "" {
			line += "｜证据：" + ck.Evidence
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
