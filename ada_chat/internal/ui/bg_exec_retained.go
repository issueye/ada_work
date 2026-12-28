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
	ID, Content, Refs, Status string
	Tone                      int // rowTone*:完成绿/进行琥珀/阻塞红/待处理灰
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
	// MetaCells 元信息四格短值:状态(带点)/用时·思考占比/
	// 工具·失败/产出文件数,横排不换行。Activity 当前活动
	// 移出四格进活动条(执行中)。TurnIndex/TurnTotal 步进器
	// 口径,StripTurns 状态条窗口(封顶 12 刻度)。
	MetaCells       []bgStatCell
	Activity        string
	ActivityElapsed string
	Turns           []bgTurnSnap
	StripTurns      []bgTurnSnap
	TurnIndex       int
	TurnTotal       int
	PrevMsgID       int
	NextMsgID       int
	Ack             string
	// ProcessLines 是全量过程(思考/中间正文/工具按真实顺序),
	// ReviewLines 是回顾结果;数据不可得时明示一行,不留空段。
	ProcessLines []string
	ReviewLines  []string

	Brief       []briefRowSnap
	PlanTitle   string
	PlanSteps   []bgPlanStepSnap
	PlanSummary string // 窄窗折叠行摘要
	FoldPlan    bool   // 窄窗计划折叠行开合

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

	// 右栏分段(设计稿):最近工具/ 本轮成本/子任务任务图/
	// 子任务/运行记录。Tools 全量,默认显最近 3,ToolsAll
	// 展开全部;Graph 结构化节点行,GraphOpen 展预期明细;
	// RunSummary 一行摘要,RunOpen 展明细与文件行。
	// Fold* 是窄窗单栏折叠行开合,*Summary 折叠行摘要。
	ToolsTotal     int
	Tools          []bgToolSnap
	ToolsAll       bool
	ToolsSummary   string
	FoldTools      bool
	CostMain       string
	CostNote       string
	CostSummary    string
	FoldCost       bool
	Graph          []taskNodeSnap
	GraphOpen      bool
	GraphSummary   string
	FoldGraph      bool
	Subs           []SubagentView
	SubsSummary    string
	FoldSubs       bool
	RunSummary     string
	RunDetail      []string
	RunFiles       []outputFileSnap
	RunOpen        bool
	FoldRun        bool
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
	// 元信息四格短值横排:状态点+状态/用时·思考占比/
	// 工具·失败/产出文件数;当前活动移出四格进活动条。
	elapsed := msg.Elapsed
	if msg.Streaming && !msg.At.IsZero() {
		elapsed = time.Since(msg.At)
	}
	status, statusDot := "已完成", rowToneSuccess
	if msg.Streaming {
		status, statusDot = "执行中", rowToneAmber
		snap.MetaTone = 1
	} else if msg.Failed {
		status, statusDot = "已中断", rowToneError
		snap.MetaTone = 2
	}
	elapsedLabel := "—"
	if elapsed > 0 {
		elapsedLabel = formatElapsed(elapsed)
	}
	if msg.ReasoningElapsed > 0 && elapsed > 0 {
		pct := int((msg.ReasoningElapsed*100 + elapsed/2) / elapsed)
		if pct > 100 {
			pct = 100
		}
		elapsedLabel += fmt.Sprintf(" · 思考 %d%%", pct)
	}
	failedTools := 0
	for _, call := range msg.Tools {
		if call != nil && call.State == app.ToolFailed {
			failedTools++
		}
	}
	toolsLabel := strconv.Itoa(len(msg.Tools))
	if failedTools > 0 {
		toolsLabel += fmt.Sprintf(" · 失败 %d", failedTools)
	}
	snap.MetaCells = []bgStatCell{
		{Label: "状态", Value: status, HasDot: true, Dot: statusDot},
		{Label: "用时", Value: elapsedLabel},
		{Label: "工具", Value: toolsLabel},
		{Label: "产出", Value: fmt.Sprintf("%d 个文件", len(snap.Outputs))},
	}
	if msg.Streaming {
		snap.Activity = robotCurrentStep(sess, msg)
		if elapsed > 0 {
			snap.ActivityElapsed = "已用 " + formatElapsed(elapsed)
		}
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
	// 状态条封顶 12 刻度:当前轮尽量靠右,窗口随步进跟随。
	stripStart := snap.TurnIndex - bgStripCap
	if maxStart := len(snap.Turns) - bgStripCap; stripStart > maxStart {
		stripStart = maxStart
	}
	if stripStart < 0 {
		stripStart = 0
	}
	snap.StripTurns = snap.Turns[stripStart:min(
		stripStart+bgStripCap, len(snap.Turns))]
	snap.Brief = briefRowSnaps(msg.Brief)
	snap.FoldPlan = u.bgOpen(msg, "fold-plan")
	if msg.Streaming {
		if sess.Todo != nil && len(sess.Todo.Steps) > 0 {
			done, total := sess.Todo.Counts()
			snap.PlanTitle = fmt.Sprintf("计划 %d/%d", done, total)
			if t := strings.TrimSpace(sess.Todo.Title); t != "" {
				snap.PlanTitle += " · " + app.Clip(t, 48)
			}
			for _, step := range sess.Todo.Steps {
				label, tone := "待处理", rowToneGray
				switch step.Status {
				case "completed":
					label, tone = "已完成", rowToneSuccess
				case "in_progress":
					label, tone = "进行中", rowToneAmber
				case "blocked":
					label, tone = "阻塞", rowToneError
				}
				refs := ""
				if len(step.BriefRefs) > 0 {
					refs = "契约 " + strings.Join(step.BriefRefs, "·")
				}
				snap.PlanSteps = append(snap.PlanSteps, bgPlanStepSnap{
					ID: step.ID, Content: step.Content, Refs: refs,
					Status: label, Tone: tone,
				})
				if step.Status == "in_progress" && snap.PlanSummary == "" {
					snap.PlanSummary = strings.TrimSpace(step.ID+" "+
						app.Clip(step.Content, 24)) + " · 进行中"
				}
			}
			if snap.PlanSummary == "" {
				snap.PlanSummary = fmt.Sprintf("已完成 %d/%d", done, total)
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

	// 右栏分段:最近工具(全量折算,默认显最近 3)/本轮成本/
	// 子任务任务图/子任务/运行记录/继续。
	snap.ToolsTotal = len(msg.Tools)
	snap.ToolsAll = u.bgOpen(msg, "tools-all")
	snap.FoldTools = u.bgOpen(msg, "fold-tools")
	for _, call := range msg.Tools {
		if call == nil {
			continue
		}
		snap.Tools = append(snap.Tools, bgToolSnap{
			Name: call.Name, Param: toolParamLine(call),
			Took: toolTook(call), State: int(call.State),
		})
	}
	snap.ToolsSummary = toolsFoldSummary(msg.Tools, failedTools)
	if msg.Streaming {
		snap.CostMain, snap.CostNote, snap.CostSummary =
			u.bgCostParts(sess, msg)
	}
	snap.FoldCost = u.bgOpen(msg, "fold-cost")
	snap.Graph = taskNodeSnaps(app.SessionTaskGraphThrough(sess, msg))
	snap.GraphOpen = u.bgOpen(msg, "graph")
	snap.GraphSummary = taskGraphSummary(snap.Graph)
	snap.FoldGraph = u.bgOpen(msg, "fold-graph")
	snap.Subs = subagentViewsOfMessage(sess.ID, msg, time.Now())
	if len(snap.Subs) > 0 {
		snap.SubsSummary = snap.Subs[0].Title() + " · " +
			snap.Subs[0].StatusLabel()
	}
	snap.FoldSubs = u.bgOpen(msg, "fold-subs")
	snap.RunSummary, snap.RunDetail, snap.RunFiles =
		u.bgExecRunLines(sess, msg, workspace, workbench)
	snap.RunOpen = u.bgOpen(msg, "run")
	snap.FoldRun = u.bgOpen(msg, "fold-run")
	if plan := u.App.ContinuePlanFor(sess, msg); plan.Label != "" && !u.App.Busy() {
		snap.ContinueLabel = plan.Label
		snap.ContinueDetail = plan.Detail
	}
	return snap
}

// bgOpen 读详情段展开状态(与汇报折叠共用 reportOpen,
// 键 msgID:section);bgToggle 供渲染回调切换。
func (u *UI) bgOpen(msg *app.Message, section string) bool {
	return u.reportOpen[fmt.Sprintf("%d:%s", msg.ID, section)]
}

func (u *UI) bgToggle(section string) {
	if u.reportOpen == nil {
		u.reportOpen = map[string]bool{}
	}
	k := fmt.Sprintf("%d:%s", u.bgTurn, section)
	u.reportOpen[k] = !u.reportOpen[k]
}

// toolsFoldSummary 是窄窗工具折叠行摘要:最近工具名×同名
// 总数+失败数(设计稿「run_shell ×3 · 失败 1」)。
func toolsFoldSummary(tools []*app.ToolCall, failed int) string {
	var last string
	counts := map[string]int{}
	for _, call := range tools {
		if call == nil {
			continue
		}
		last = call.Name
		counts[call.Name]++
	}
	if last == "" {
		return "尚未调用工具"
	}
	summary := last
	if counts[last] > 1 {
		summary += fmt.Sprintf(" ×%d", counts[last])
	}
	if failed > 0 {
		summary += fmt.Sprintf(" · 失败 %d", failed)
	}
	return summary
}

// bgCostParts 折算本轮成本段:主行输入/输出/缓存命中
// (认 msg.Usage 实时快照,k 格式),副行费用口径(认成本行
// 尾巴拆分);无用量快照退成本行文本拆分,不编造数字。
// summary 是窄窗折叠行摘要(缓存命中简写缓存)。
func (u *UI) bgCostParts(sess *app.Session,
	msg *app.Message) (main, note, summary string) {
	line := u.bgExecCost(sess, msg)
	main, note = costSplitOf(line)
	if cells := usageCellsOf(nil, msg); len(cells) == 4 {
		main = "输入 " + cells[1].Value + " · 输出 " + cells[2].Value
		summary = main
		if cells[3].Value != "未记录" {
			main += " · 缓存命中 " + cells[3].Value
			summary += " · 缓存 " + cells[3].Value
		}
	} else {
		summary = main
	}
	return main, note, summary
}

// costSplitOf 把成本行拆主行/费用副行:未配单价与费用约
// 尾巴进副行(口径同 usageFeeNote),其余整行作主行。
func costSplitOf(line string) (main, note string) {
	if i := strings.Index(line, " · 未配"); i > 0 {
		return line[:i], "未配单价，不估费用"
	}
	if i := strings.Index(line, " · 费用约"); i > 0 {
		note = strings.TrimSpace(line[i+len(" · "):])
		if j := strings.Index(note, "（"); j > 0 {
			note = note[:j] + "（按配置单价估算）"
		}
		return line[:i], note
	}
	return line, ""
}

func (u *UI) bgFold(msg *app.Message, section, title, summary string, tone int, lines []string) *bgFoldSnap {
	return &bgFoldSnap{
		Section: section, Title: title, Summary: summary, Tone: tone,
		Open:  u.reportOpen[fmt.Sprintf("%d:%s", msg.ID, section)],
		Lines: lines,
	}
}

// bgExecRunLines 是运行记录段折算:一行摘要(状态·恢复点·
// 已完成写入笔数,含 0 明示)+展开明细行+文件引用行
// (已完成写入/产物文件可点、右键菜单)。读 Run 事件日志。
func (u *UI) bgExecRunLines(sess *app.Session, msg *app.Message,
	workspace, workbench string) (string, []string, []outputFileSnap) {
	st, ok := u.App.RunStateFor(sess.ID, msg.ID)
	if !ok {
		return "", nil, nil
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
	summary := fmt.Sprintf("%s · 恢复点 %d · 已完成写入 %d 笔",
		runStatusLabel(st.Status), st.Checkpoints,
		len(st.CompletedWrites))
	var lines []string
	if st.LastStep != "" {
		lines = append(lines, "最近完成："+app.Clip(st.LastStep, 60))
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
		lines = append(lines, "已完成写入恢复时跳过不重复")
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
	return summary, lines, runFiles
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
		// 步进器+状态条(右对齐),下接元信息四格短值横排,
		// 当前活动移出四格进下方活动条。
		br.turnStepperView(u)
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			return fmt.Sprintf("%+v", v.MetaCells)
		}, func(string) {
			v := br.snap()
			if v != nil {
				statGridRetained(tk, v.MetaCells, v.TwoCol, true)
			}
		})
		br.activityBarView()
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
							br.leftView(u, false)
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
							br.rightView(u, false)
						})
					})
				})
				return
			}
			// 窄窗单栏:正文照常,计划/工具/成本/任务图/子任务/
			// 运行记录改折叠行不挤叠。
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
				s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(spaceLG),
					s.Padding(style.Pad(0, spaceMD, 0, 0)),
					s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
					br.leftView(u, true)
					br.rightView(u, true)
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

// leftView 是左栏:先回复/契约行式/计划步骤行式(执行中)或
// 汇报体/全量过程/回顾。narrow 时计划改折叠行。
func (br *bgExecBridge) leftView(u *UI, narrow bool) {
	tk := br.Tk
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
	// 任务契约结构化行式:类别+id 列+文本+标注。
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return fmt.Sprintf("%+v", v.Brief)
	}, func(string) {
		v := br.snap()
		if v == nil || len(v.Brief) == 0 {
			return
		}
		ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			sectionHeadRow(tk, "任务契约", "", nil)
			for _, row := range v.Brief {
				briefRow(tk, row)
			}
		})
	})
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.Streaming && len(v.PlanSteps) > 0
	}, func() {
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			return fmt.Sprintf("%v|%s|%s|%v|%+v", narrow, v.PlanTitle,
				v.PlanSummary, v.FoldPlan, v.PlanSteps)
		}, func(string) {
			v := br.snap()
			if v == nil || len(v.PlanSteps) == 0 {
				return
			}
			if narrow {
				// 折叠行段名只显「计划 x/y」,计划标题进展开后段头
				// 口径不占行宽(设计稿窄窗)。
				foldTitle, _, _ := strings.Cut(v.PlanTitle, " · ")
				ui.Column().Style(s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					rkit.Divider(tk)
					foldRow(tk, foldTitle, v.PlanSummary, v.FoldPlan,
						func() {
							u.bgToggle("fold-plan")
							br.inv()
						})
					if v.FoldPlan {
						br.planStepsView(v)
					}
					rkit.Divider(tk)
				})
				return
			}
			ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				sectionHeadRow(tk, v.PlanTitle, "", nil)
				br.planStepsView(v)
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

// planStepsView 是计划步骤行式:状态点+id 列+内容省略+
// 契约引用+右状态(进行中琥珀/完成绿/阻塞红/待处理灰)。
func (br *bgExecBridge) planStepsView(v *bgExecSnapshot) {
	tk := br.Tk
	for _, st := range v.PlanSteps {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill), s.PaddingY(spaceXS)).Children(func() {
			rowDot(tk, st.Tone)
			if st.ID != "" {
				ui.Text(st.ID).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
			ui.Text(st.Content).Style(s.FontSize(13),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			if st.Refs != "" {
				ui.Text(st.Refs).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			}
			ui.Text(st.Status).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					return s.TextColor(rowToneColor(tk.Get(), st.Tone))
				}))
		})
	}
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
				statGridRetained(tk, v.UsageCells, v.TwoCol, false)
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

// rightView 是右栏分段(设计稿):最近工具/本轮成本/子任务
// 任务图/子任务/运行记录,段头+发丝分隔;窄窗改单栏折叠行。
// 整段按快照摘要键重建(段结构随数据变,等值帧桥层跳过)。
func (br *bgExecBridge) rightView(u *UI, narrow bool) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return fmt.Sprintf("%v|%d|%v|%s|%v|%+v|%s|%s|%s|%v|%+v|%v|%s|%v|%+v|%s|%v|%s|%v|%v|%s|%s",
			narrow, v.ToolsTotal, v.ToolsAll, v.ToolsSummary, v.FoldTools,
			v.Tools, v.CostMain, v.CostNote, v.CostSummary, v.FoldCost,
			v.Graph, v.GraphOpen, v.GraphSummary, v.FoldGraph,
			v.Subs, v.SubsSummary, v.FoldSubs,
			v.RunSummary, v.RunOpen, v.FoldRun,
			v.ContinueLabel, v.ContinueDetail)
	}, func(string) {
		v := br.snap()
		if v == nil {
			return
		}
		br.rightSections(u, v, narrow)
	})
}

// sectionShell 是右栏一段的外壳:宽窗段头(标题+右动作),
// 窄窗折叠行(段名+摘要+展开 ›)页内展开;body 段内容。
func (br *bgExecBridge) sectionShell(u *UI, narrow bool,
	title, summary, foldKey string, foldOpen bool,
	action string, onAction func(), body func()) {
	tk := br.Tk
	if narrow {
		ui.Column().Style(s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			foldRow(tk, title, summary, foldOpen, func() {
				u.bgToggle(foldKey)
				br.inv()
			})
			if foldOpen {
				body()
			}
		})
		return
	}
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		sectionHeadRow(tk, title, action, onAction)
		body()
	})
}

func (br *bgExecBridge) rightSections(u *UI, v *bgExecSnapshot,
	narrow bool) {
	tk := br.Tk
	sep := func() {
		if !narrow {
			rkit.Divider(tk)
		}
	}
	// 最近工具 · 共 N:默认最近 3 行三列对齐,展开全部看全量。
	toolsAction, toolsAct := "", func() {}
	if v.ToolsTotal > bgRecentTools {
		toolsAction = "展开全部 ›"
		if v.ToolsAll {
			toolsAction = "收起 ‹"
		}
		toolsAct = func() {
			u.bgToggle("tools-all")
			br.inv()
		}
	}
	br.sectionShell(u, narrow,
		fmt.Sprintf("最近工具 · 共 %d", v.ToolsTotal),
		v.ToolsSummary, "fold-tools", v.FoldTools,
		toolsAction, toolsAct, func() {
			if len(v.Tools) == 0 {
				ui.Text("还在思考，尚未调用工具。").Style(
					s.FontSize(13),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				return
			}
			shown := v.Tools
			if !v.ToolsAll && len(shown) > bgRecentTools {
				shown = shown[len(shown)-bgRecentTools:]
			}
			ui.Column().Style(s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				for _, tool := range shown {
					br.toolRow(tool)
				}
				if narrow && toolsAction != "" {
					ui.Row().Style(s.Justify(s.End),
						s.Width(s.Fill)).Children(func() {
						textAction(tk, "最近工具"+toolsAction, toolsAction,
							toolsAct)
					})
				}
			})
		})
	// 本轮成本(执行中):输入/输出/缓存命中一行+费用副行。
	if v.CostMain != "" {
		sep()
		br.sectionShell(u, narrow, "本轮成本", v.CostSummary,
			"fold-cost", v.FoldCost, "", nil, func() {
				ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					ui.Text(v.CostMain).Style(s.FontSize(13),
						s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
					if v.CostNote != "" {
						ui.Text(v.CostNote).Style(
							s.FontSize(fontCaption),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextTertiary
							}))
					}
				})
			})
	}
	// 子任务任务图 · N:一行式节点,预期/依赖/契约进展开。
	if len(v.Graph) > 0 {
		sep()
		graphAction, graphAct := "", func() {}
		hasDetail := false
		for _, n := range v.Graph {
			if len(n.Detail) > 0 {
				hasDetail = true
			}
		}
		if hasDetail {
			graphAction = "展开 ›"
			if v.GraphOpen {
				graphAction = "收起 ‹"
			}
			graphAct = func() {
				u.bgToggle("graph")
				br.inv()
			}
		}
		br.sectionShell(u, narrow,
			fmt.Sprintf("子任务任务图 · %d", len(v.Graph)),
			v.GraphSummary, "fold-graph", v.FoldGraph,
			graphAction, graphAct, func() {
				ui.Column().Style(s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					for _, n := range v.Graph {
						taskNodeRow(tk, n, n.Meta)
						if v.GraphOpen {
							taskNodeDetailRows(tk, n)
						}
					}
					if narrow && graphAction != "" {
						ui.Row().Style(s.Justify(s.End),
							s.Width(s.Fill)).Children(func() {
							textAction(tk, "子任务任务图"+graphAction, graphAction,
								graphAct)
						})
					}
				})
			})
	}
	// 子任务:紧凑行(名称+指标同行,结论首句第二行,子会话 ›)。
	if len(v.Subs) > 0 {
		sep()
		br.sectionShell(u, narrow,
			fmt.Sprintf("子任务 · %d", len(v.Subs)),
			v.SubsSummary, "fold-subs", v.FoldSubs, "", nil, func() {
				ui.Column().Style(s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					for i, sub := range v.Subs {
						if i > 0 {
							rkit.Divider(tk)
						}
						sub := sub
						subagentCompactRow(tk, sub, func() {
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
					}
				})
			})
	}
	// 运行记录:一行摘要,明细与文件行进展开。
	if v.RunSummary != "" {
		sep()
		runAction, runAct := "", func() {}
		if len(v.RunDetail) > 0 || len(v.RunFiles) > 0 {
			runAction = "展开 ›"
			if v.RunOpen {
				runAction = "收起 ‹"
			}
			runAct = func() {
				u.bgToggle("run")
				br.inv()
			}
		}
		br.sectionShell(u, narrow, "运行记录", v.RunSummary,
			"fold-run", v.FoldRun, runAction, runAct, func() {
				ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					if !narrow {
						ui.Text(v.RunSummary).Style(s.FontSize(13),
							s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextSecondary
							}))
					}
					if v.RunOpen {
						for _, line := range v.RunDetail {
							ui.Text(line).Style(s.FontSize(fontCaption),
								s.LineHeight(1.5),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.TextSecondary
								}))
						}
						br.runFilesView(u)
					}
					if narrow && runAction != "" {
						ui.Row().Style(s.Justify(s.End),
							s.Width(s.Fill)).Children(func() {
							textAction(tk, "运行记录"+runAction, runAction, runAct)
						})
					}
				})
			})
	}
	// 统一继续行
	if v.ContinueLabel != "" {
		sep()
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
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
	}
}

// toolRow 是最近工具一行三列对齐:名定宽列/摘要省略/
// 状态右对齐(已完成绿/失败红/运行中转圈+靛蓝,用时拼后)。
func (br *bgExecBridge) toolRow(tool bgToolSnap) {
	tk := br.Tk
	ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
		s.Width(s.Fill), s.PaddingY(spaceXS)).Children(func() {
		ui.Text(tool.Name).Style(s.FontSize(12),
			s.FontWeight(s.Weight(600)), s.SingleLine(true),
			s.NoShrink(true), s.MinWidth(88),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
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
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.PrimaryText
				}))
		case app.ToolFailed:
			ui.Text(toolStateLabel("失败", tool.Took)).Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.ErrorText
				}))
		default:
			ui.Text(toolStateLabel("已完成", tool.Took)).Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.SuccessText
				}))
		}
	})
}

func toolStateLabel(state, took string) string {
	if took != "" {
		return state + " · " + took
	}
	return state
}
