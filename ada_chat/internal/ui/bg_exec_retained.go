package ui

// 详情弹窗真保留式(批1):壳走 modalPush(Tall 80%),正文
// retained 自绘。头部「详情」打开,顶部轮次选择器可切换
// 本会话各轮;左先回复/契约/计划或汇报体(结论/待办/核对
// 验证折叠/改动产物风险/插件段/用量)/全量过程/回顾,右
// 工具流水/成本/任务图/子任务/运行记录/统一继续。折叠开合
// 真相在宿主 reportOpen,动作回调宿主(切换轮次只改 bgTurn,
// 停止本轮/查看子会话先关弹窗再开抽屉/继续)。

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

type bgFoldSnap struct {
	Section, Title, Summary string
	Tone                    int
	Open                    bool
	Lines                   []string
}

type bgSectionSnap struct {
	Title string
	Lines []string
}

type bgPlanStepSnap struct {
	Label, Status string
	Tone          int // 0 灰 1 主色 2 错误
}

type bgToolSnap struct {
	Name, Param, Took string
	State             int
}

// 子任务段直接消费统一投影 SubagentView(批2),不再另拼
// bgSubSnap 丢字段。

// bgTurnSnap 是步进器下拉/状态条一轮:第 N 轮+状态,异常色调。
type bgTurnSnap struct {
	MsgID     int
	Label     string
	Current   bool
	Streaming bool
	Tone      int
}

type bgExecSnapshot struct {
	TwoCol    bool
	Streaming bool
	Meta      string
	MetaTone  int // 0 灰 1 主色 2 错误
	// MetaCells 元信息四格:状态/用时(含思考占比)/工具(含
	// 失败)/产出文件数。TurnIndex/TurnTotal 步进器口径,
	// StripTurns 状态条窗口(当前附近最多 24 轮)。
	MetaCells  []bgStatCell
	Turns      []bgTurnSnap
	StripTurns []bgTurnSnap
	TurnIndex  int
	TurnTotal  int
	PrevMsgID  int
	NextMsgID  int
	Ack        string
	// ProcessLines 是全量过程(思考/中间正文/工具按真实顺序),
	// ReviewLines 是回顾结果;数据不可得时明示一行,不留空段。
	ProcessLines []string
	ReviewLines  []string

	BriefLines []string
	PlanTitle  string
	PlanSteps  []bgPlanStepSnap

	HasReport  bool
	Conclusion string
	Outputs    []outputFileSnap
	Todos      []string
	ChecksFold *bgFoldSnap
	ValidFold  *bgFoldSnap
	// Changes 改动文件行;ArtifactFiles 改动段外产物文件行;
	// ShellWrites shell 写入未逐文件统计明示。
	Changes       []bgChangeSnap
	ArtifactFiles []outputFileSnap
	ShellWrites   bool
	RiskLines     []string
	ExtraSections []bgSectionSnap
	UsageLine     string
	UsageCells    []bgStatCell
	UsageFee      string
	ReportText    string

	ToolsTitle     string
	Tools          []bgToolSnap
	CostLine       string
	TaskGraph      []string
	Subs           []SubagentView
	RunLines       []string
	RunFiles       []outputFileSnap
	ContinueLabel  string
	ContinueDetail string
}

type bgExecBridge struct {
	*rkit.Bridge[bgExecSnapshot]
	hostCtx *hostui.Context
}

func (u *UI) bgExecBridge() *bgExecBridge {
	if u.bgExecRetained == nil {
		u.bgExecRetained = &bgExecBridge{Bridge: rkit.NewBridge[bgExecSnapshot]()}
	}
	return u.bgExecRetained
}

func (br *bgExecBridge) snap() *bgExecSnapshot { return br.Snap.Peek() }

func (br *bgExecBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

// bgExecDialog 是后台执行弹窗入口(宿主帧):折算快照推送,
// 壳 retained;会话/轮次已删时关壳。每帧调用保 Custom 稳定。
func (u *UI) bgExecDialog(c *hostui.Context) {
	br := u.bgExecBridge()
	br.hostCtx = c
	sess, msg := u.bgExecNow()
	if u.bgUp && (sess == nil || msg == nil) {
		u.bgUp = false
	}
	winW, _ := c.Size()
	twoCol := winW >= 980
	width := float32(560)
	if twoCol {
		width = 880
	}
	if sess != nil && msg != nil {
		br.Push(u.bgExecSnapshotOf(sess, msg, twoCol), theme.TokensOf(c.Beta()))
		if msg.Streaming {
			c.MarkSpinnerActive()
		}
	} else {
		br.Push(&bgExecSnapshot{TwoCol: twoCol}, theme.TokensOf(c.Beta()))
	}
	u.modalPush(c, "bg-exec", &u.bgUp, modalSpec{
		Title: "详情", Width: width, Tall: true, NoFooter: true,
	}, func() {
		br.Builds++
		br.view(u)
	}, nil, func() {
		u.bgUp = false
		br.inv()
	})
}

func (u *UI) bgExecSnapshotOf(sess *app.Session, msg *app.Message, twoCol bool) *bgExecSnapshot {
	snap := &bgExecSnapshot{TwoCol: twoCol, Streaming: msg.Streaming}
	workspace, workbench := "", ""
	if bot := u.botForSession(sess); bot != nil {
		workspace = u.App.EffectiveWorkspace(bot)
	}
	if sess != nil {
		workbench = u.App.TaskWorkbenchDir(sess.BotID, sess.ID)
	}
	if msg.Report != nil {
		snap.Outputs = outputFilesOf(msg.Report, workspace, workbench)
	}
	// 元信息四格:状态/用时(含思考占比)/工具(含失败)/产出。
	elapsed := msg.Elapsed
	if msg.Streaming && !msg.At.IsZero() {
		elapsed = time.Since(msg.At)
	}
	status := "已完成"
	if msg.Streaming {
		status = "执行中"
		snap.MetaTone = 1
	} else if msg.Failed {
		status = "已中断"
		snap.MetaTone = 2
	}
	elapsedLabel, thinkLabel := "—", ""
	if elapsed > 0 {
		elapsedLabel = formatElapsed(elapsed)
	}
	if msg.ReasoningElapsed > 0 && elapsed > 0 {
		pct := int((msg.ReasoningElapsed*100 + elapsed/2) / elapsed)
		if pct > 100 {
			pct = 100
		}
		thinkLabel = fmt.Sprintf("思考 %d%%", pct)
	}
	failedTools := 0
	for _, call := range msg.Tools {
		if call != nil && call.State == app.ToolFailed {
			failedTools++
		}
	}
	toolsSub := ""
	if failedTools > 0 {
		toolsSub = fmt.Sprintf("失败 %d", failedTools)
	}
	statusSub := ""
	if msg.Streaming {
		statusSub = robotCurrentStep(sess, msg)
	}
	snap.MetaCells = []bgStatCell{
		{Label: "状态", Value: status, Sub: statusSub},
		{Label: "用时", Value: elapsedLabel, Sub: thinkLabel},
		{Label: "工具", Value: strconv.Itoa(len(msg.Tools)), Sub: toolsSub},
		{Label: "产出", Value: fmt.Sprintf("%d 个文件", len(snap.Outputs))},
	}
	parts := []string{status}
	if elapsed > 0 {
		parts = append(parts, "已用时 "+formatElapsed(elapsed))
	}
	parts = append(parts, fmt.Sprintf("%d 个工具", len(msg.Tools)))
	snap.Meta = strings.Join(parts, " · ")
	snap.Ack = strings.TrimSpace(msg.Ack)
	snap.ProcessLines = processLinesOf(msg)
	snap.ReviewLines = reviewLinesOf(msg)
	// 步进器:全轮次清单进下拉,状态条只画当前附近 24 轮。
	turns := detailTurns(sess)
	snap.TurnTotal = len(turns)
	for i, m := range turns {
		label := fmt.Sprintf("第 %d 轮", i+1)
		switch {
		case m.Streaming:
			label += " · 执行中"
		case m.Failed:
			label += " · 失败"
		}
		snap.Turns = append(snap.Turns, bgTurnSnap{
			MsgID: m.ID, Label: label, Current: m.ID == msg.ID,
			Streaming: m.Streaming, Tone: turnAnomalyTone(m),
		})
		if m.ID == msg.ID {
			snap.TurnIndex = i + 1
			if i > 0 {
				snap.PrevMsgID = turns[i-1].ID
			}
			if i+1 < len(turns) {
				snap.NextMsgID = turns[i+1].ID
			}
		}
	}
	stripStart := snap.TurnIndex - 13
	if stripStart < 0 {
		stripStart = 0
	}
	stripEnd := min(stripStart+24, len(snap.Turns))
	if stripEnd-stripStart < 24 {
		stripStart = max(0, stripEnd-24)
	}
	snap.StripTurns = snap.Turns[stripStart:stripEnd]
	snap.BriefLines = briefLines(msg.Brief)
	if msg.Streaming {
		if sess.Todo != nil && len(sess.Todo.Steps) > 0 {
			done, total := sess.Todo.Counts()
			snap.PlanTitle = fmt.Sprintf("计划 %d/%d", done, total)
			if t := strings.TrimSpace(sess.Todo.Title); t != "" {
				snap.PlanTitle += " · " + app.Clip(t, 48)
			}
			for _, step := range sess.Todo.Steps {
				label, tone := "待处理", 0
				switch step.Status {
				case "completed":
					label = "已完成"
				case "in_progress":
					label, tone = "进行中", 1
				case "blocked":
					label, tone = "阻塞", 2
				}
				snap.PlanSteps = append(snap.PlanSteps, bgPlanStepSnap{
					Label:  app.Clip(planStepLabel(step), 72),
					Status: label, Tone: tone,
				})
			}
		}
	} else if msg.Report != nil {
		r := msg.Report
		snap.HasReport = true
		snap.Conclusion = linkifyConclusion(
			reportConclusionText(r), snap.Outputs)
		snap.Todos = reportTodos(r)
		if len(r.Checks) > 0 {
			summary, tone := checksFoldSummary(r)
			snap.ChecksFold = u.bgFold(msg, "checks", "契约核对",
				summary, tone, briefCheckLines(r))
		}
		if summary, tone, lines, show := validationFold(r, msg); show {
			snap.ValidFold = u.bgFold(msg, "validation", "验证",
				summary, tone, lines)
		}
		snap.Changes = changeSnapsOf(msg, r, workspace, workbench)
		snap.ShellWrites = r.ShellWrites
		for _, art := range reportArtifacts(r) {
			if isURLRef(art) {
				continue
			}
			snap.ArtifactFiles = append(snap.ArtifactFiles,
				resolveOutputFile(art, workspace, workbench))
		}
		snap.RiskLines = reportRiskLines(r, msg)
		for _, sec := range extraReportSections(r) {
			snap.ExtraSections = append(snap.ExtraSections,
				bgSectionSnap{Title: sec.Title, Lines: sec.Lines})
		}
		snap.UsageLine = reportUsageLine(r)
		snap.UsageCells = usageCellsOf(r, msg)
		snap.UsageFee = usageFeeNote(r)
	} else if text := strings.TrimSpace(msg.Text); text != "" {
		snap.ReportText = app.Clip(text, 600)
	}
	if !msg.Streaming && snap.UsageLine == "" {
		// 无汇报的轮次(AGENT/旧消息)用量认冻结成本行,
		// 没有就留空不编造。
		snap.UsageLine = u.bgExecCost(sess, msg)
	}
	if len(snap.UsageCells) == 0 && !msg.Streaming {
		snap.UsageCells = usageCellsOf(msg.Report, msg)
	}

	// 右栏:工具流水(最近 8)/成本/任务图/子任务/运行记录/继续。
	if len(msg.Tools) > 0 {
		snap.ToolsTitle = fmt.Sprintf("最近工具（共 %d）", len(msg.Tools))
		start := 0
		if len(msg.Tools) > bgRecentTools {
			start = len(msg.Tools) - bgRecentTools
		}
		for _, call := range msg.Tools[start:] {
			if call == nil {
				continue
			}
			snap.Tools = append(snap.Tools, bgToolSnap{
				Name: call.Name, Param: toolParamLine(call),
				Took: toolTook(call), State: int(call.State),
			})
		}
	}
	if msg.Streaming {
		snap.CostLine = u.bgExecCost(sess, msg)
	}
	snap.TaskGraph = app.TaskGraphLines(app.SessionTaskGraphThrough(sess, msg))
	snap.Subs = subagentViewsOfMessage(sess.ID, msg, time.Now())
	snap.RunLines, snap.RunFiles = u.bgExecRunLines(sess, msg,
		workspace, workbench)
	if plan := u.App.ContinuePlanFor(sess, msg); plan.Label != "" && !u.App.Busy() {
		snap.ContinueLabel = plan.Label
		snap.ContinueDetail = plan.Detail
	}
	return snap
}

func (u *UI) bgFold(msg *app.Message, section, title, summary string, tone int, lines []string) *bgFoldSnap {
	return &bgFoldSnap{
		Section: section, Title: title, Summary: summary, Tone: tone,
		Open:  u.reportOpen[fmt.Sprintf("%d:%s", msg.ID, section)],
		Lines: lines,
	}
}

// bgExecRunLines 是运行记录段折算:文本行+文件引用行
// (已完成写入/产物文件可点、右键菜单)。读 Run 事件日志。
func (u *UI) bgExecRunLines(sess *app.Session, msg *app.Message,
	workspace, workbench string) ([]string, []outputFileSnap) {
	st, ok := u.App.RunStateFor(sess.ID, msg.ID)
	if !ok {
		return nil, nil
	}
	var runFiles []outputFileSnap
	seenFile := map[string]bool{}
	addFile := func(raw string) {
		if isURLRef(raw) || seenFile[raw] {
			return
		}
		seenFile[raw] = true
		runFiles = append(runFiles,
			resolveOutputFile(raw, workspace, workbench))
	}
	lines := []string{"状态：" + runStatusLabel(st.Status)}
	if st.Checkpoints > 0 {
		line := fmt.Sprintf("已保存 %d 个恢复点", st.Checkpoints)
		if st.LastStep != "" {
			line += "，最近完成：" + app.Clip(st.LastStep, 60)
		}
		lines = append(lines, line)
	}
	if len(st.CompletedWrites) > 0 {
		seen := map[string]bool{}
		var files []string
		for _, w := range st.CompletedWrites {
			for _, f := range w.Files {
				if !seen[f] {
					seen[f] = true
					files = append(files, f)
				}
			}
		}
		for _, f := range files {
			addFile(f)
		}
		lines = append(lines, fmt.Sprintf(
			"已完成写入 %d 笔，恢复时跳过不重复", len(st.CompletedWrites)))
	}
	if len(st.UnknownWrites) > 0 {
		lines = append(lines, "有写入工具中断未等到结果，是否落盘未知，恢复时先核对现状")
	}
	for _, d := range st.Decisions {
		lines = append(lines, "决定："+d)
	}
	for _, art := range st.Artifacts {
		if isURLRef(art) {
			lines = append(lines, "产物："+art)
		} else {
			addFile(art)
		}
	}
	if st.Status == app.RunInterrupted && msg.Recovery != nil &&
		msg.Recovery.State == "unrecoverable" {
		lines = append(lines, "不可恢复："+msg.Recovery.Reason)
	}
	return lines, runFiles
}

// processLinesOf 折算全量过程:按 Parts 真实顺序列思考/中间
// 正文/工具/上下文注入(各截断一行);无 Parts 退回工具清单;
// 都没有明示无记录。思考全文只在此处与 AGENT 对话区可见。
func processLinesOf(msg *app.Message) []string {
	var lines []string
	clip := func(text string) string {
		return app.Clip(strings.Join(strings.Fields(text), " "), 160)
	}
	toolByID := map[string]*app.ToolCall{}
	for _, c := range msg.Tools {
		if c != nil {
			toolByID[c.ID] = c
		}
	}
	for _, part := range msg.Parts {
		switch part.Kind {
		case app.PartReasoning:
			if t := clip(part.Text); t != "" {
				lines = append(lines, "思考："+t)
			}
		case app.PartText:
			if t := clip(part.Text); t != "" {
				lines = append(lines, "正文："+t)
			}
		case app.PartContext:
			lines = append(lines, "上下文注入："+clip(part.Text))
		case app.PartTool:
			if c := toolByID[part.ToolID]; c != nil {
				lines = append(lines, toolProcessLine(c))
			}
		}
	}
	if len(lines) == 0 {
		for _, c := range msg.Tools {
			if c != nil {
				lines = append(lines, toolProcessLine(c))
			}
		}
	}
	if len(lines) == 0 {
		lines = append(lines, "本轮没有过程记录（无思考、工具或中间正文）。")
	}
	return lines
}

func toolProcessLine(c *app.ToolCall) string {
	state := "已完成"
	switch c.State {
	case app.ToolRunning:
		state = "运行中"
	case app.ToolFailed:
		state = "失败"
	}
	line := "工具 " + c.Name + " · " + state
	if param := toolParamLine(c); param != "" {
		line += " · " + app.Clip(param, 100)
	}
	if took := toolTook(c); took != "" {
		line += " · " + took
	}
	return line
}

// reviewLinesOf 折算回顾段:有结果报记住/生成技能/理由,
// 没有明示未触发或未返回(与「判定不值得记」分清)。
func reviewLinesOf(msg *app.Message) []string {
	r := msg.Review
	if r == nil {
		return []string{"本轮没有回顾记录（未触发或尚未返回）。"}
	}
	var lines []string
	if r.Action == "remember" {
		line := fmt.Sprintf("记住 %d 条", r.Written)
		if r.SkillsWritten > 0 {
			line += fmt.Sprintf(" · 生成 %d 个技能", r.SkillsWritten)
		}
		if len(r.Kinds) > 0 {
			line += " · " + strings.Join(r.Kinds, " / ")
		}
		lines = append(lines, line)
	} else {
		lines = append(lines, "未记录（判定不值得记）")
	}
	if reason := strings.TrimSpace(r.Reason); reason != "" {
		lines = append(lines, "理由："+reason)
	}
	return lines
}

func (br *bgExecBridge) view(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceLG), s.Grow(1), s.MinHeight(0),
		s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		// 步进器+状态条(右对齐),下接元信息四格。
		br.turnStepperView(u)
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			return fmt.Sprintf("%v|%+v", v.TwoCol, v.MetaCells)
		}, func(string) {
			v := br.snap()
			if v != nil {
				statGridRetained(tk, v.MetaCells, v.TwoCol)
			}
		})
		ui.DynamicOn(func() bool {
			v := br.Snap.Get()
			return v != nil && v.TwoCol
		}, func(twoCol bool) {
			if twoCol {
				ui.Row().Style(s.Gap(spaceXL), s.Align(s.Stretch),
					s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					// 左栏加宽约 57%(Grow 57:43)。
					ui.ScrollView().Style(s.Grow(57), s.MinWidth(0),
						s.MinHeight(0)).Children(func() {
						ui.Column().Style(s.Gap(spaceLG),
							s.Padding(style.Pad(0, spaceMD, 0, 0)),
							s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
							br.leftView(u)
						})
					})
					ui.Box().Style(s.Width(1), s.NoShrink(true),
						rkit.Bg(tk, func(t *theme.Tokens) s.Color {
							return t.BorderSecondary
						}))
					ui.ScrollView().Style(s.Grow(43), s.MinWidth(0),
						s.MinHeight(0)).Children(func() {
						ui.Column().Style(s.Gap(spaceLG),
							s.Padding(style.Pad(0, spaceMD, 0, 0)),
							s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
							br.rightView(u)
						})
					})
				})
				return
			}
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
				s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(spaceLG),
					s.Padding(style.Pad(0, spaceMD, 0, 0)),
					s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
					br.leftView(u)
					br.rightView(u)
				})
			})
		})
		rkit.Divider(tk)
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Justify(s.End), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.Streaming
			}, func() {
				rkit.Button(tk, "停止本轮", rkit.BtnOutline, func() {
					if u.App.StopTurn() {
						hostui.ShowToast(br.hostCtx, hostui.ToastProps{
							Title: "已停止本轮", Type: hostui.ToastInfo,
						})
					}
					br.inv()
				})
			})
			rkit.Button(tk, "关闭", rkit.BtnOutline, func() {
				u.bgUp = false
				br.inv()
			})
		})
	})
}

// sectionView 是一段标题+逐行文本(空段不展示,占位行过滤
// 口径同 reportSection)。
func (br *bgExecBridge) sectionView(title string, lines func(*bgExecSnapshot) []string) {
	tk := br.Tk
	kept := func(v *bgExecSnapshot) []string {
		if v == nil {
			return nil
		}
		var out []string
		for _, it := range lines(v) {
			it = strings.TrimSpace(it)
			if it == "" || it == "无" || it == "无文件改动记录" ||
				it == "无验证记录" || it == "无记录" {
				continue
			}
			out = append(out, it)
		}
		return out
	}
	ui.Show(func() bool { return len(kept(br.Snap.Get())) > 0 }, func() {
		ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.Text(title).Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			type lineItem struct {
				Idx  int
				Text string
			}
			ui.For(func() []lineItem {
				ls := kept(br.Snap.Get())
				items := make([]lineItem, 0, len(ls))
				for i, l := range ls {
					items = append(items, lineItem{Idx: i, Text: l})
				}
				return items
			}, func(it lineItem) string {
				return title + "-" + strconv.Itoa(it.Idx)
			}, func(it lineItem) {
				ui.Text("– "+it.Text).Style(s.FontSize(13),
					s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			})
		})
	})
}

func (br *bgExecBridge) leftView(u *UI) {
	tk := br.Tk
	// 先回复+契约恒展示(有数据才有段);执行中加计划,
	// 完成后汇报体;末尾全量过程+回顾(批1 从对话区移入)。
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.Ack != ""
	}, func() {
		ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.Text("先回复").Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Ack
				}
				return ""
			}).Style(s.FontSize(13), s.LineHeight(1.55),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		})
	})
	br.sectionView("任务契约", func(v *bgExecSnapshot) []string {
		return v.BriefLines
	})
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.Streaming
	}, func() {
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && len(v.PlanSteps) > 0
		}, func() {
			ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				ui.Text(func() string {
					if v := br.Snap.Get(); v != nil {
						return v.PlanTitle
					}
					return ""
				}).Style(s.FontSize(fontCaption),
					s.FontWeight(s.Weight(600)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				ui.For(func() []bgPlanStepSnap {
					if v := br.Snap.Get(); v != nil {
						return v.PlanSteps
					}
					return nil
				}, func(st bgPlanStepSnap) string { return st.Label },
					func(st bgPlanStepSnap) {
						ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
							s.Width(s.Fill)).Children(func() {
							ui.Box().Style(s.Width(6), s.Height(6),
								s.Radius(3), s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									t := tk.Get()
									dot := t.TextTertiary
									switch st.Tone {
									case 1:
										dot = t.Primary
									case 2:
										dot = t.Error
									}
									return s.Background(dot)
								}))
							ui.Text(st.Label).Style(s.FontSize(13),
								s.SingleLine(true), s.Grow(1), s.MinWidth(0),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.Text
								}))
							ui.Text(st.Status).Style(
								s.FontSize(fontCaption), s.NoShrink(true),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.TextTertiary
								}))
						})
					})
			})
		})
	})
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && !v.Streaming
	}, func() { br.reportView(u) })
	br.sectionView("全量过程", func(v *bgExecSnapshot) []string {
		return v.ProcessLines
	})
	br.sectionView("回顾", func(v *bgExecSnapshot) []string {
		return v.ReviewLines
	})
}

// reportView 是汇报体 retained 形态(与对话区汇报卡同口径)。
func (br *bgExecBridge) reportView(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return fmt.Sprintf("%v|%v|%s|%s|%+v|%+v|%+v|%s",
			v.HasReport, v.TwoCol, v.Conclusion, v.ReportText,
			v.Changes, v.ArtifactFiles, v.UsageCells, v.UsageFee)
	}, func(string) {
		v := br.snap()
		if v == nil {
			return
		}
		if !v.HasReport {
			if v.ReportText != "" {
				ui.Text(v.ReportText).Style(s.FontSize(13),
					s.LineHeight(1.55),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			} else {
				ui.Text("本轮没有汇报内容。").Style(s.FontSize(13),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
			}
			return
		}
		ui.Column().Style(s.Gap(spaceMD), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			if v.Conclusion != "" {
				ui.Text("结论").Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				markdownRetained(tk, v.Conclusion,
					u.conclusionProps(br.hostCtx, v.Outputs))
			}
			ui.Show(func() bool {
				cur := br.Snap.Get()
				return cur != nil && len(cur.Todos) > 0
			}, func() {
				ui.Row().Style(s.Gap(spaceLG), s.Align(s.Start),
					s.Width(s.Fill)).Children(func() {
					ui.Text("待办").Style(s.FontSize(13),
						s.FontWeight(s.Weight(600)), s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
					ui.Text(func() string {
						if cur := br.Snap.Get(); cur != nil {
							return strings.Join(cur.Todos, " · ")
						}
						return ""
					}).Style(s.FontSize(13), s.LineHeight(1.5),
						s.Grow(1), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
				})
			})
			br.foldView(u, func(cur *bgExecSnapshot) *bgFoldSnap {
				return cur.ChecksFold
			})
			br.foldView(u, func(cur *bgExecSnapshot) *bgFoldSnap {
				return cur.ValidFold
			})
			br.changesView(u, v)
			br.sectionView("风险", func(cur *bgExecSnapshot) []string {
				return cur.RiskLines
			})
			// 插件汇报段排在宿主判定段之后,恒标来源(标题已带)。
			ui.For(func() []bgSectionSnap {
				if cur := br.Snap.Get(); cur != nil {
					return cur.ExtraSections
				}
				return nil
			}, func(sec bgSectionSnap) string { return sec.Title },
				func(sec bgSectionSnap) {
					br.sectionView(sec.Title, func(cur *bgExecSnapshot) []string {
						for _, s2 := range cur.ExtraSections {
							if s2.Title == sec.Title {
								return s2.Lines
							}
						}
						return nil
					})
				})
			if len(v.UsageCells) > 0 {
				ui.Text("用量").Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				statGridRetained(tk, v.UsageCells, v.TwoCol)
				if v.UsageFee != "" {
					ui.Text(v.UsageFee).Style(s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				}
			} else if v.UsageLine != "" {
				ui.Text(v.UsageLine).Style(s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
		})
	})
}

func (br *bgExecBridge) foldView(u *UI, pick func(*bgExecSnapshot) *bgFoldSnap) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil || pick(v) == nil {
			return ""
		}
		f := pick(v)
		return fmt.Sprintf("%s|%s|%d|%v|%s", f.Section, f.Summary,
			f.Tone, f.Open, strings.Join(f.Lines, "\x00"))
	}, func(key string) {
		if key == "" {
			return
		}
		v := br.snap()
		if v == nil || pick(v) == nil {
			return
		}
		f := pick(v)
		ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			rkit.Divider(tk)
			label := "展开" + f.Title
			act := "展开 ›"
			if f.Open {
				label = "收起" + f.Title
				act = "收起 ‹"
			}
			ui.ButtonBase().Label(label).OnClick(func() {
				if u.reportOpen == nil {
					u.reportOpen = map[string]bool{}
				}
				k := fmt.Sprintf("%d:%s", u.bgTurn, f.Section)
				u.reportOpen[k] = !u.reportOpen[k]
				br.inv()
			}).Style(
				s.Width(s.Fill), s.PaddingY(spaceXS), s.Gap(spaceMD),
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Hover(s.Of(
						s.Background(t.PrimaryFillQuaternary), s.Radius(6)))
				}),
			).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
					s.NoShrink(true), s.Dynamic(func() s.Attr {
						t := tk.Get()
						dot := t.TextTertiary
						switch f.Tone {
						case reportToneAmber:
							dot = t.Warning
						case reportToneError:
							dot = t.Error
						}
						return s.Background(dot)
					}))
				ui.Text(f.Title).Style(s.FontSize(13),
					s.FontWeight(s.Weight(500)), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Text(f.Summary).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				ui.Text(act).Style(s.FontSize(fontCaption),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
			if f.Open {
				for _, line := range f.Lines {
					ui.Text("– "+line).Style(s.FontSize(13),
						s.LineHeight(1.5),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
				}
			}
		})
	})
}

func (br *bgExecBridge) rightView(u *UI) {
	tk := br.Tk
	// 工具流水
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return v.ToolsTitle
	}, func(title string) {
		if title == "" {
			ui.Text("还在思考，尚未调用工具。").Style(s.FontSize(13),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			return
		}
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.Text(title).Style(s.FontSize(fontCaption),
				s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			ui.For(func() []bgToolSnap {
				if v := br.Snap.Get(); v != nil {
					return v.Tools
				}
				return nil
			}, func(tool bgToolSnap) string {
				return tool.Name + "|" + tool.Param
			}, func(tool bgToolSnap) {
				ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
					s.Width(s.Fill)).Children(func() {
					ui.Text(tool.Name).Style(s.FontSize(12),
						s.FontWeight(s.Weight(500)), s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
					ui.Text(tool.Param).Style(s.FontSize(fontCaption),
						s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
					switch app.ToolState(tool.State) {
					case app.ToolRunning:
						ui.Spinner().Style(s.Width(11), s.Height(11),
							s.NoShrink(true))
						ui.Text("运行中").Style(s.FontSize(fontCaption),
							s.NoShrink(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextSecondary
							}))
					case app.ToolFailed:
						ui.Text("失败").Style(s.FontSize(fontCaption),
							s.NoShrink(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.Error
							}))
					default:
						ui.Text("已完成").Style(s.FontSize(fontCaption),
							s.NoShrink(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextTertiary
							}))
					}
					if tool.Took != "" {
						ui.Text(tool.Took).Style(s.FontSize(fontCaption),
							s.NoShrink(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextTertiary
							}))
					}
				})
			})
		})
	})
	br.sectionView("本轮成本", func(v *bgExecSnapshot) []string {
		if v.CostLine == "" {
			return nil
		}
		return []string{v.CostLine}
	})
	br.sectionView("子任务任务图（会话合并）", func(v *bgExecSnapshot) []string {
		return v.TaskGraph
	})
	// 子任务
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && len(v.Subs) > 0
	}, func() {
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return fmt.Sprintf("子任务（%d）", len(v.Subs))
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.FontWeight(s.Weight(600)),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			ui.For(func() []SubagentView {
				if v := br.Snap.Get(); v != nil {
					return v.Subs
				}
				return nil
			}, func(sub SubagentView) string { return sub.Key },
				func(sub SubagentView) {
					ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
						s.Width(s.Fill)).Children(func() {
						ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
							s.NoShrink(true), s.Margin(style.Pad(5, 0, 0, 0)),
							s.Dynamic(func() s.Attr {
								return s.Background(subagentDotColor(tk.Get(), sub))
							}))
						ui.Column().Style(s.Gap(spaceXS), s.Grow(1),
							s.MinWidth(0), s.Justify(s.Start)).Children(func() {
							ui.Text(sub.Title()).Style(s.FontSize(13),
								s.SingleLine(true),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.Text
								}))
							ui.Text(sub.StatusLine()).Style(
								s.FontSize(fontCaption), s.SingleLine(true),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.TextTertiary
								}))
							if detail := sub.DetailLine(); detail != "" {
								ui.Text(detail).Style(
									s.FontSize(fontCaption),
									s.SingleLine(true),
									rkit.Fg(tk, func(t *theme.Tokens) s.Color {
										return t.TextSecondary
									}))
							}
						})
						rkit.Button(tk, "查看子会话", rkit.BtnOutline,
							func() {
								sess, msg := u.bgExecNow()
								if sess == nil || msg == nil {
									return
								}
								for _, call := range msg.Tools {
									if call != nil && call.ID == sub.CallID {
										d, _ := decodeSubagentDetails(call.Details)
										u.bgUp = false
										u.openSubagent(sess.ID, msg.ID, call.ID, d)
										break
									}
								}
								br.inv()
							})
					})
				})
		})
	})
	br.sectionView("运行记录", func(v *bgExecSnapshot) []string {
		return v.RunLines
	})
	br.runFilesView(u)
	// 统一继续行
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return v.ContinueLabel + "\x00" + v.ContinueDetail
	}, func(key string) {
		v := br.snap()
		if v == nil || v.ContinueLabel == "" {
			return
		}
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
			s.Width(s.Fill)).Children(func() {
			rkit.Button(tk, v.ContinueLabel, rkit.BtnPrimary, func() {
				sess, msg := u.bgExecNow()
				if sess == nil || msg == nil {
					return
				}
				if err := u.App.ExecuteContinue(sess.ID, msg.ID); err != nil {
					hostui.ShowToast(br.hostCtx, hostui.ToastProps{
						Title: "无法继续", Description: err.Error(),
						Type: hostui.ToastInfo,
					})
				} else {
					u.bgUp = false
				}
				br.inv()
			})
			ui.Text(v.ContinueDetail).Style(s.FontSize(fontCaption),
				s.LineHeight(1.44), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
	})
}
