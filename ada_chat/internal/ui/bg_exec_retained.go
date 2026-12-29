package ui

// 轮次详情真保留式(信息架构批3 下钻,抽屉三点批提到
// 运行页签第一级):旧详情弹窗与旧下钻层整删,打开运行
// 页签即当前轮次详情(抽屉单栏,分段改折叠行不挤叠)。
// 标题+执行中徽标+轮次步进器切换本会话各轮;四格/先
// 回复/契约或汇报体(结论/待办/核对验证折叠/改动产物
// 风险/插件段/用量)/全量过程时间线+筛选/成本/任务图/
// 子任务/统一继续一级纵向滚动。最近工具/运行记录已移除,
// 任务计划与回顾改对话区浮卡,不在此重复。折叠开合真相
// 在宿主 reportOpen,动作回调宿主(切换轮次只改 bgTurn,
// 查看子会话开抽屉覆于检查器之上、关抽屉回详情,深度 ≤1)。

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
	// HasTurn/IsLatest:运行页签一级详情标题口径(无轮次
	// 明示空状态;选中历史轮次标题改历史轮次详情)。
	HasTurn  bool
	IsLatest bool
	Meta     string
	MetaTone int // 0 灰 1 主色 2 错误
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
	// Process 是全量过程时间线结构化事件(注入/正文/思考/工具
	// 按 Parts 真实顺序),ProcessFilter 是段头筛选(0 全部,
	// 其余与事件 Kind 同值)。过程无记录时段内明示一行。
	Process       []bgProcessEvent
	ProcessFilter int

	Brief []briefRowSnap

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

	// 右栏分段:本轮成本/子任务任务图/子任务。Graph 结构化
	// 节点行,GraphOpen 展预期明细;Fold* 是窄窗单栏折叠行
	// 开合,*Summary 折叠行摘要。最近工具/运行记录已移除。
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

// bgLiveInterval 是详情实时刷新间隔:长工具运行期间没有
// 流式事件触发帧,用时/活动/工具状态靠定时帧拾取,不冻在
// 打开那一刻。流式事件本身仍即时触发帧,定时只兜底。
const bgLiveInterval = time.Second

// prepareTurnDetail 是一级详情宿主帧(prepareInspector
// 调用):检查器开且在运行页签时折算快照推送;选中轮次
// 缺失/会话切换时自动定位当前会话最新一轮(打开运行页签
// 即当前轮次详情),无轮次推空快照明示。关检查器/不在
// 运行页签不折算、不排定时帧(选中保留,重开回原轮次)。
func (u *UI) prepareTurnDetail(c *hostui.Context, tk *theme.Tokens) {
	br := u.bgExecBridge()
	br.hostCtx = c
	if !u.inspectorExpanded() || u.inspectorTab != inspectorTabRun {
		u.bgTickAt = time.Time{}
		return
	}
	sess := u.App.Current()
	if sess == nil {
		u.bgTickAt = time.Time{}
		br.Push(&bgExecSnapshot{}, tk)
		return
	}
	turns := detailTurns(sess)
	if len(turns) == 0 {
		u.bgTickAt = time.Time{}
		br.Push(&bgExecSnapshot{}, tk)
		return
	}
	// 选中失效(换会话/轮次已删/从未选)定位最新一轮并跟随。
	curSess, msg := u.bgExecNow()
	if curSess == nil || msg == nil || curSess.ID != sess.ID {
		msg = turns[len(turns)-1]
		u.bgSessionID, u.bgTurn = sess.ID, msg.ID
		u.bgFollow = true
	}
	// 跟随当前轮:停在最新一轮时新轮次开始自动跟过去;
	// 手动切到旧轮(bgFollow=false)不打断查看。
	if u.bgFollow && turns[len(turns)-1].ID != u.bgTurn {
		msg = turns[len(turns)-1]
		u.bgTurn = msg.ID
	}
	// 实时刷新:详情开着且本会话有执行中轮次时排定时帧
	// (新轮次开始自有发送帧拾取跟随,不空转);关停清零
	// 停链。bgTickAt 防重复链:其它帧先到不重排,定时帧
	// 到点才续下一拍。
	live := false
	for _, m := range sess.Messages {
		if m != nil && m.Streaming {
			live = true
			break
		}
	}
	if !live {
		// 主轮已完成但异步子代理还在跑:子任务段步数/工具/
		// 用时同样要实时拾取,不能只认主轮 Streaming。
		if active, _, _ := subagentCounts(
			subagentViewsOf(sess, time.Now())); active > 0 {
			live = true
		}
	}
	if live {
		now := c.Now()
		if u.bgTickAt.IsZero() || !now.Before(u.bgTickAt) {
			u.bgTickAt = now.Add(bgLiveInterval)
			c.After(bgLiveInterval)
		}
	} else {
		u.bgTickAt = time.Time{}
	}
	// 详情在检查器抽屉单栏:恒单栏折叠形态。
	snap := u.bgExecSnapshotOf(sess, msg, false)
	snap.HasTurn = true
	snap.IsLatest = turns[len(turns)-1].ID == msg.ID
	br.Push(snap, tk)
	if msg.Streaming {
		c.MarkSpinnerActive()
	}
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
	snap.Process = processEventsOf(msg, func(idx int) bool {
		return u.bgOpen(msg, processThinkKey(idx))
	})
	snap.ProcessFilter = u.bgProcessFilter(msg)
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
	if !msg.Streaming && msg.Report != nil {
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

	// 右栏分段:本轮成本/子任务任务图/子任务/继续。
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

// 全量过程时间线事件类型:筛选值与 Kind 同值(0 全部),
// 段头 chips 顺序 全部/正文/思考/工具/注入。
const (
	procFilterAll = iota
	procKindText
	procKindThink
	procKindTool
	procKindInject
)

var procFilterLabels = []string{"全部", "正文", "思考", "工具", "注入"}

// bgProcessEvent 是全量过程一枚结构化事件行(替代纯文本拼串):
// 注入 Text 是来源标签压一行;正文 Text 是 Markdown 全文;
// 思考 Text 是全文、Summary 一行摘要、Runes 字数、Open 展开态;
// 工具 Name/Param/State 一行(用时在右栏最近工具,不重复)。
// Idx 是 Parts 下标(无 Parts 退工具清单时为工具序号),作行键
// 与思考展开键,流式追加不漂移。
type bgProcessEvent struct {
	Idx     int
	Kind    int
	Text    string
	Summary string
	Runes   int
	Open    bool
	Name    string
	Param   string
	State   int
	// Detail 是子会话时间线工具/注入行的展开明细(参数与
	// 结果/注入全文);轮次详情不填,行不可展开,行为不变。
	Detail string
}

func processThinkKey(idx int) string {
	return fmt.Sprintf("process-think-%d", idx)
}

// bgProcessFilter 读段头筛选(与折叠共用 reportOpen,每类一键
// 互斥,全关=全部);bgSetProcessFilter 供 chips 回调切换。
func (u *UI) bgProcessFilter(msg *app.Message) int {
	for kind := procKindText; kind <= procKindInject; kind++ {
		if u.bgOpen(msg, fmt.Sprintf("process-filter-%d", kind)) {
			return kind
		}
	}
	return procFilterAll
}

func (u *UI) bgSetProcessFilter(kind int) {
	if u.reportOpen == nil {
		u.reportOpen = map[string]bool{}
	}
	for k := procKindText; k <= procKindInject; k++ {
		key := fmt.Sprintf("%d:process-filter-%d", u.bgTurn, k)
		if k == kind {
			u.reportOpen[key] = true
		} else {
			delete(u.reportOpen, key)
		}
	}
}

// processEventsOf 折算全量过程:按 Parts 真实顺序出结构化
// 事件;无 Parts(或 Parts 全空)退回工具清单;都没有返回空,
// 段内明示无记录。思考全文只在此处与 AGENT 对话区可见。
func processEventsOf(msg *app.Message,
	thinkOpen func(idx int) bool) []bgProcessEvent {
	toolByID := map[string]*app.ToolCall{}
	for _, c := range msg.Tools {
		if c != nil {
			toolByID[c.ID] = c
		}
	}
	toolEvent := func(idx int, c *app.ToolCall) bgProcessEvent {
		return bgProcessEvent{
			Idx: idx, Kind: procKindTool, Name: c.Name,
			Param: toolParamLine(c), State: int(c.State),
		}
	}
	var events []bgProcessEvent
	for i, part := range msg.Parts {
		switch part.Kind {
		case app.PartReasoning:
			text := strings.TrimSpace(part.Text)
			if text == "" {
				continue
			}
			ev := bgProcessEvent{
				Idx: i, Kind: procKindThink, Text: text,
				Summary: app.Clip(text, 72),
				Runes:   len([]rune(text)),
			}
			if thinkOpen != nil {
				ev.Open = thinkOpen(i)
			}
			events = append(events, ev)
		case app.PartText:
			if text := strings.TrimSpace(part.Text); text != "" {
				events = append(events, bgProcessEvent{
					Idx: i, Kind: procKindText, Text: text,
				})
			}
		case app.PartContext:
			label := strings.TrimSpace(part.Text)
			if label == "" {
				label = "用户上下文"
			}
			events = append(events, bgProcessEvent{
				Idx: i, Kind: procKindInject, Text: label,
			})
		case app.PartTool:
			if c := toolByID[part.ToolID]; c != nil {
				events = append(events, toolEvent(i, c))
			}
		}
	}
	if len(events) == 0 {
		for i, c := range msg.Tools {
			if c != nil {
				events = append(events, toolEvent(i, c))
			}
		}
	}
	return events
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

// runDetailView 是运行页签一级轮次详情:标题(当前/历史
// 轮次详情)+执行中徽标+轮次步进器同行,其下四格/活动条/
// 先回复/契约/核对/验证/改动/风险/全量过程+筛选/成本/
// 任务图/子任务/统一继续,与运行页签共用单滚动列(本件
// 不自带滚动与页脚,旧返回运行整删)。无轮次明示空状态。
// 标题/徽标走绑定,步进器按钮节点稳定不逐秒重建吞点击。
func (br *bgExecBridge) runDetailView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.NoShrink(true), s.Width(s.Fill)).Children(func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil && v.HasTurn &&
					!v.IsLatest {
					return "历史轮次详情"
				}
				return "当前轮次详情"
			}).Style(s.FontSize(14),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.Streaming
			}, func() {
				ui.Box().Style(s.Radius(6), s.NoShrink(true),
					s.Padding(style.Pad(2, spaceLG)),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						return s.Of(s.Background(t.WarningBg),
							s.TextColor(t.WarningText))
					})).Children(func() {
					ui.Text("执行中").Style(s.FontSize(fontCaption),
						s.FontWeight(s.Weight(600)),
						s.SingleLine(true))
				})
			})
			ui.Box().Style(s.Grow(1), s.MinWidth(0))
			br.turnStepperView(u)
		})
		br.turnStripRow(u)
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v == nil || !v.HasTurn
		}, func() {
			inspectorEmptyText(tk,
				"还没有对话轮次。契约、验证、用量与全量过程会在轮次产生后出现在这里。")
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.HasTurn
		}, func() {
			ui.Column().Style(s.Gap(spaceLG), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				ui.DynamicOn(func() string {
					v := br.Snap.Get()
					if v == nil {
						return ""
					}
					return fmt.Sprintf("%+v", v.MetaCells)
				}, func(string) {
					v := br.snap()
					if v != nil {
						statGridRetained(tk, v.MetaCells, false, true)
					}
				})
				br.activityBarView()
				br.leftView(u, true)
				br.rightView(u, true)
				ui.Show(func() bool {
					v := br.Snap.Get()
					return v != nil && v.Streaming
				}, func() {
					ui.Row().Style(s.Justify(s.End),
						s.Width(s.Fill)).Children(func() {
						rkit.Button(tk, "停止本轮", rkit.BtnOutline,
							func() {
								if u.App.StopTurn() {
									hostui.ShowToast(br.hostCtx,
										hostui.ToastProps{
											Title: "已停止本轮",
											Type:  hostui.ToastInfo,
										})
								}
								br.inv()
							})
					})
				})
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

// processView 是全量过程时间线(设计稿):段头标题+步数+
// 类型筛选 chips,下发丝线;事件行竖线串步序,类型标签
// 分层(注入灰/正文靛蓝/思考琥珀/工具中性)。窄窗同单列
// 全宽,chips 保留同行。筛选只隐行不改步数(总步数恒定)。
func (br *bgExecBridge) processView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.DynamicOn(func() string {
			v := br.Snap.Get()
			if v == nil {
				return ""
			}
			return fmt.Sprintf("%d|%d", v.ProcessFilter, len(v.Process))
		}, func(string) {
			v := br.snap()
			if v == nil {
				return
			}
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
				s.Width(s.Fill)).Children(func() {
				ui.Text("全量过程").Style(s.FontSize(13),
					s.FontWeight(s.Weight(600)), s.SingleLine(true),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
				ui.Text(fmt.Sprintf("%d 步", len(v.Process))).Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				ui.Box().Style(s.Grow(1), s.MinWidth(0))
				if len(v.Process) > 0 {
					for kind, label := range procFilterLabels {
						selected := v.ProcessFilter == kind
						processFilterChipView(tk, label,
							"全量过程筛选·"+label,
							func() bool { return selected }, func() {
								u.bgSetProcessFilter(kind)
								br.inv()
							})
					}
				}
			})
		})
		rkit.Divider(tk)
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && len(v.Process) == 0
		}, func() {
			ui.Text("本轮没有过程记录（无思考、工具或中间正文）。").Style(
				s.FontSize(13), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			if v == nil || v.ProcessFilter == procFilterAll {
				return false
			}
			for _, ev := range v.Process {
				if ev.Kind == v.ProcessFilter {
					return false
				}
			}
			return len(v.Process) > 0
		}, func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil &&
					v.ProcessFilter >= procKindText &&
					v.ProcessFilter <= procKindInject {
					return "本轮没有" +
						procFilterLabels[v.ProcessFilter] + "记录。"
				}
				return ""
			}).Style(s.FontSize(13), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
		type procRow struct {
			Ev    bgProcessEvent
			First bool
			Last  bool
		}
		ui.Column().Style(s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.For(func() []procRow {
				v := br.Snap.Get()
				if v == nil {
					return nil
				}
				var rows []procRow
				for _, ev := range v.Process {
					if v.ProcessFilter == procFilterAll ||
						ev.Kind == v.ProcessFilter {
						rows = append(rows, procRow{Ev: ev})
					}
				}
				if len(rows) > 0 {
					rows[0].First = true
					rows[len(rows)-1].Last = true
				}
				return rows
			}, func(r procRow) int { return r.Ev.Idx },
				func(r procRow) {
					ui.DynamicOn(func() string {
						v := br.Snap.Get()
						if v == nil {
							return ""
						}
						for _, ev := range v.Process {
							if ev.Idx == r.Ev.Idx {
								return fmt.Sprintf("%+v|%v|%v", ev, r.First, r.Last)
							}
						}
						return ""
					}, func(string) {
						v := br.snap()
						if v == nil {
							return
						}
						for _, ev := range v.Process {
							if ev.Idx == r.Ev.Idx {
								processEventRowView(tk, ev, r.First, r.Last, "",
									func(ev bgProcessEvent) {
										u.bgToggle(processThinkKey(ev.Idx))
										br.inv()
									})
								return
							}
						}
					})
				})
		})
	})
}

// processFilterChipView 是段头一枚筛选 chip(轮次详情与
// 子会话抽屉共用):选中靛蓝底靛蓝字,未选描边灰字;
// aria 带段名前缀防两处同挂时同名冲突;selected 走绑定,
// 按钮节点不随筛选/步数变化重建吞点击。
func processFilterChipView(tk *ui.Signal[*theme.Tokens],
	label, aria string, selected func() bool, onClick func()) {
	rkit.FocusRing(ui.ButtonBase()).Label(aria).OnClick(onClick).Style(
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Justify(s.Center), s.NoShrink(true), s.Radius(6),
		s.Padding(style.Pad(spaceSM, space10)),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if selected() {
				return s.Of(s.Background(t.FillTertiary),
					s.TextColor(t.PrimaryText))
			}
			return s.Of(
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid),
				s.TextColor(t.TextSecondary),
				s.Hover(s.Background(t.FillTertiary)))
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(fontCaption),
			s.SingleLine(true))
	})
}

// processTagView 是事件行类型标签:小圆角底+11px 字,色调按类
// (注入灰/正文靛蓝/思考琥珀/工具中性)。
func processTagView(tk *ui.Signal[*theme.Tokens], kind int) {
	ui.Row().Style(s.NoShrink(true), s.Radius(4),
		s.Padding(style.Pad(spaceXS, spaceMD)),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			bg := t.FillTertiary
			switch kind {
			case procKindText:
				bg = t.FillTertiary
			case procKindThink:
				bg = t.WarningBg
			}
			return s.Background(bg)
		})).Children(func() {
		ui.Text(procFilterLabels[kind]).Style(s.FontSize(12),
			s.SingleLine(true), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				fg := t.TextSecondary
				switch kind {
				case procKindText:
					fg = t.PrimaryText
				case procKindThink:
					fg = t.WarningText
				case procKindTool:
					fg = t.Text
				}
				return s.TextColor(fg)
			}))
	})
}

// processDotTone 是时间线点色:正文靛蓝/思考琥珀/注入灰/
// 工具中性深(失败红、运行中琥珀,与状态字同口径)。
func processDotTone(ev bgProcessEvent) int {
	switch ev.Kind {
	case procKindText:
		return rowTonePrimary
	case procKindThink:
		return rowToneAmber
	case procKindTool:
		switch app.ToolState(ev.State) {
		case app.ToolFailed:
			return rowToneError
		case app.ToolRunning:
			return rowToneAmber
		}
		return -1 // 中性深点,非 rowTone 档
	}
	return rowToneGray
}

// processEventRowView 画一枚时间线事件(轮次详情与子会话
// 抽屉共用同一行式):左竖线 rail(点+线段,末行无线)+
// 类型标签+内容。注入压一行 muted;正文 Markdown 段落;
// 思考默认折叠一行摘要+字数+展开,展开左竖线缩进全文;
// 工具一行名加粗+参数 muted+状态右对齐。Detail 非空的
// 注入/工具行整行可点展开明细(子会话参数与结果/注入
// 全文),轮次详情不填 Detail 行为不变。labelPrefix 区分
// 两处同挂时的无障碍名;onToggle 由调用方落展开真相。
func processEventRowView(tk *ui.Signal[*theme.Tokens],
	ev bgProcessEvent, first, last bool, labelPrefix string,
	onToggle func(bgProcessEvent)) {
	ui.Row().Style(s.Gap(spaceMD), s.Align(s.Stretch),
		s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(14), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Start)).Children(func() {
			if !first {
				ui.Box().Style(s.Width(1), s.Height(9),
					s.NoShrink(true),
					rkit.Bg(tk, func(t *theme.Tokens) s.Color {
						return t.BorderSecondary
					}))
			}
			dotTop := float32(0)
			if first {
				dotTop = 9
			}
			ui.Box().Style(s.Margin(style.Pad(dotTop, 0, 0, 0))).
				Children(func() {
					if tone := processDotTone(ev); tone >= 0 {
						rowDot(tk, tone)
					} else {
						ui.Box().Style(s.Width(6), s.Height(6),
							s.Radius(3), s.NoShrink(true),
							rkit.Bg(tk, func(t *theme.Tokens) s.Color {
								return t.Text
							}))
					}
				})
			if !last {
				ui.Box().Style(s.Width(1), s.Grow(1),
					s.Margin(style.Pad(spaceSM, 0, 0, 0)),
					rkit.Bg(tk, func(t *theme.Tokens) s.Color {
						return t.BorderSecondary
					}))
			}
		})
		ui.Box().Style(s.Margin(style.Pad(5, 0, 0, 0)),
			s.NoShrink(true)).Children(func() {
			processTagView(tk, ev.Kind)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0),
			s.PaddingY(spaceSM), s.Justify(s.Start)).Children(func() {
			switch ev.Kind {
			case procKindInject:
				processInjectBody(tk, ev, labelPrefix, onToggle)
			case procKindText:
				markdownRetained(tk, ev.Text, markdownProps{
					Variant: markdownChat, FontSize: 13,
				})
			case procKindThink:
				processThinkBody(tk, ev, labelPrefix, onToggle)
			case procKindTool:
				processToolBody(tk, ev, labelPrefix, onToggle)
			}
		})
	})
}

// processDetailBlock 是展开明细块:左竖线缩进灰小字全文
// (注入全文/工具参数与结果)。
func processDetailBlock(tk *ui.Signal[*theme.Tokens], text string) {
	ui.Box().Style(s.Width(s.Fill),
		s.Margin(style.Pad(spaceSM, 0, 0, 0)),
		s.Padding(style.Pad(0, 0, 0, spaceXL)),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(0, 0, 0, 1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		})).Children(func() {
		ui.Text(text).Style(s.FontSize(12),
			s.LineHeight(1.5),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
	})
}

// processInjectBody 是注入行体:压一行 muted;Detail 非空时
// 整行可点展开全文(子会话任务/补充原文不丢)。
func processInjectBody(tk *ui.Signal[*theme.Tokens],
	ev bgProcessEvent, labelPrefix string,
	onToggle func(bgProcessEvent)) {
	if ev.Detail == "" || onToggle == nil {
		ui.Text(ev.Text).Style(s.FontSize(13),
			s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextSecondary
			}))
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		rkit.FocusRing(ui.ButtonBase()).Label(fmt.Sprintf("%s展开注入 %d",
			labelPrefix, ev.Idx+1)).OnClick(func() {
			onToggle(ev)
		}).Style(
			s.Width(s.Fill), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Gap(spaceLG),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Hover(s.Of(
					s.Background(t.FillTertiary),
					s.Radius(6)))
			}),
		).Children(func() {
			ui.Text(ev.Text).Style(s.FontSize(13),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			ui.Text(func() string {
				if ev.Open {
					return "收起 ›"
				}
				return "展开 ›"
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		if ev.Open {
			processDetailBlock(tk, ev.Detail)
		}
	})
}

// processToolBody 是工具行体:名加粗+参数 muted+状态右
// 对齐;Detail 非空时整行可点展开参数与结果。
func processToolBody(tk *ui.Signal[*theme.Tokens],
	ev bgProcessEvent, labelPrefix string,
	onToggle func(bgProcessEvent)) {
	row := func() {
		ui.Text(ev.Name).Style(s.FontSize(13),
			s.FontWeight(s.Weight(600)),
			s.SingleLine(true), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.Text
			}))
		ui.Text(ev.Param).Style(s.FontSize(13),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.TextTertiary
			}))
		processToolStateView(tk, ev)
	}
	if ev.Detail == "" || onToggle == nil {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
			s.Width(s.Fill)).Children(row)
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
		rkit.FocusRing(ui.ButtonBase()).Label(ev.Name).OnClick(func() {
			onToggle(ev)
		}).Style(
			s.Width(s.Fill), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Gap(spaceLG),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Hover(s.Of(
					s.Background(t.FillTertiary),
					s.Radius(6)))
			}),
		).Children(row)
		if ev.Open {
			processDetailBlock(tk, ev.Detail)
		}
	})
}

// processThinkBody 是思考行体:折叠态整行可点(摘要省略+
// 字数+展开 ›),展开态收起 › 右对齐+左竖线缩进全文。
func processThinkBody(tk *ui.Signal[*theme.Tokens],
	ev bgProcessEvent, labelPrefix string,
	onToggle func(bgProcessEvent)) {
	toggle := func() {
		if onToggle != nil {
			onToggle(ev)
		}
	}
	if !ev.Open {
		rkit.FocusRing(ui.ButtonBase()).Label(fmt.Sprintf("%s展开思考 %d",
			labelPrefix, ev.Idx+1)).
			OnClick(toggle).Style(
			s.Width(s.Fill), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Gap(spaceLG),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Hover(s.Of(
					s.Background(t.FillTertiary),
					s.Radius(6)))
			}),
		).Children(func() {
			ui.Text(ev.Summary).Style(s.FontSize(13),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			ui.Text(fmt.Sprintf("%d 字", ev.Runes)).Style(
				s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
			ui.Text("展开 ›").Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		return
	}
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End),
			s.Align(s.Center)).Children(func() {
			textAction(tk, fmt.Sprintf("%s收起思考 %d",
				labelPrefix, ev.Idx+1), "收起 ›", toggle)
		})
		ui.Box().Style(s.Width(s.Fill),
			s.Padding(style.Pad(0, 0, 0, spaceXL)),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(
					s.BorderWidth(style.Pad(0, 0, 0, 1)),
					s.BorderColor(t.WarningBorder),
					s.BorderStyle(s.Solid))
			})).Children(func() {
			ui.Text(ev.Text).Style(s.FontSize(13),
				s.LineHeight(1.55),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
	})
}

// processToolStateView 是时间线工具状态右对齐字:已完成绿/
// 失败红/运行中琥珀+转圈(设计稿脚注口径)。
func processToolStateView(tk *ui.Signal[*theme.Tokens],
	ev bgProcessEvent) {
	switch app.ToolState(ev.State) {
	case app.ToolRunning:
		ui.Spinner().Style(s.Width(11), s.Height(11),
			s.NoShrink(true))
		ui.Text("运行中").Style(s.FontSize(fontCaption),
			s.SingleLine(true), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.WarningText
			}))
	case app.ToolFailed:
		ui.Text("失败").Style(s.FontSize(fontCaption),
			s.SingleLine(true), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.ErrorText
			}))
	default:
		ui.Text("已完成").Style(s.FontSize(fontCaption),
			s.SingleLine(true), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color {
				return t.SuccessText
			}))
	}
}

// leftView 是详情正文:先回复/契约行式或汇报体/全量过程。
// 任务计划与回顾改对话区浮卡,不在此重复。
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
		return v != nil && !v.Streaming
	}, func() { br.reportView(u) })
	br.processView(u)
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
			rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(func() {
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
						s.Background(t.FillTertiary), s.Radius(6)))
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

// rightView 是右栏分段:本轮成本/子任务任务图/子任务,
// 段头+发丝分隔;窄窗改单栏折叠行。最近工具/运行记录
// 已移除。
// 各段结构用 Show/For 认身份,易变文本(步数/工具/用时/
// 摘要/成本)走绑定——旧实现整段按快照键 DynamicOn 重建,
// 运行中逐秒重建全部按钮,按下与抬起落在不同元素上,
// 右侧按钮要点几次才生效。
func (br *bgExecBridge) rightView(u *UI, narrow bool) {
	tk := br.Tk
	sep := func() {
		if !narrow {
			rkit.Divider(tk)
		}
	}
	snap := func() *bgExecSnapshot {
		if v := br.Snap.Get(); v != nil {
			return v
		}
		return &bgExecSnapshot{}
	}
	// 本轮成本(执行中):输入/输出/缓存命中一行+费用副行。
	ui.Show(func() bool { return snap().CostMain != "" }, func() {
		sep()
		br.sectionShellBound(u, narrow,
			func() string { return "本轮成本" },
			func() string { return snap().CostSummary },
			"fold-cost", func() bool { return snap().FoldCost },
			"", "", "", nil, nil, nil, func() {
				ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					ui.Text(func() string {
						return snap().CostMain
					}).Style(s.FontSize(13), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
					ui.Show(func() bool {
						return snap().CostNote != ""
					}, func() {
						ui.Text(func() string {
							return snap().CostNote
						}).Style(s.FontSize(fontCaption),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextTertiary
							}))
					})
				})
			})
	})
	// 子任务任务图 · N:一行式节点,预期/依赖/契约进展开。
	ui.Show(func() bool { return len(snap().Graph) > 0 }, func() {
		sep()
		hasDetail := func() bool {
			for _, n := range snap().Graph {
				if len(n.Detail) > 0 {
					return true
				}
			}
			return false
		}
		br.sectionShellBound(u, narrow,
			func() string {
				return fmt.Sprintf("子任务任务图 · %d",
					len(snap().Graph))
			},
			func() string { return snap().GraphSummary },
			"fold-graph", func() bool { return snap().FoldGraph },
			"子任务任务图", "展开 ›", "收起 ‹",
			func() bool { return hasDetail() && !snap().GraphOpen },
			func() bool { return hasDetail() && snap().GraphOpen },
			func() {
				u.bgToggle("graph")
				br.inv()
			}, func() {
				ui.Column().Style(s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					ui.For(func() []string {
						v := snap()
						ids := make([]string, 0, len(v.Graph))
						for _, n := range v.Graph {
							ids = append(ids, n.ID)
						}
						return ids
					}, func(id string) string { return id },
						func(id string) {
							br.taskNodeRowBound(id)
						})
					if narrow {
						br.narrowActionRow("子任务任务图",
							"展开 ›", "收起 ‹",
							func() bool {
								return hasDetail() && !snap().GraphOpen
							},
							func() bool {
								return hasDetail() && snap().GraphOpen
							},
							func() {
								u.bgToggle("graph")
								br.inv()
							})
					}
				})
			})
	})
	// 子任务:紧凑行(名称+指标同行,结论首句第二行,子会话 ›)。
	ui.Show(func() bool { return len(snap().Subs) > 0 }, func() {
		sep()
		br.sectionShellBound(u, narrow,
			func() string {
				return fmt.Sprintf("子任务 · %d", len(snap().Subs))
			},
			func() string { return snap().SubsSummary },
			"fold-subs", func() bool { return snap().FoldSubs },
			"", "", "", nil, nil, nil, func() {
				ui.Column().Style(s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					ui.For(func() []string {
						v := snap()
						keys := make([]string, 0, len(v.Subs))
						for _, sub := range v.Subs {
							keys = append(keys, sub.Key)
						}
						return keys
					}, func(key string) string { return key },
						func(key string) {
							// 首行外发丝分隔:显隐随位置绑定,
							// 不随指标重建行。
							ui.Show(func() bool {
								v := snap()
								return len(v.Subs) > 0 &&
									v.Subs[0].Key != key
							}, func() { rkit.Divider(tk) })
							subagentCompactRowBound(tk,
								func() (SubagentView, bool) {
									for _, sub := range snap().Subs {
										if sub.Key == key {
											return sub, true
										}
									}
									return SubagentView{}, false
								}, func() {
									var callID string
									for _, sub := range snap().Subs {
										if sub.Key == key {
											callID = sub.CallID
										}
									}
									sess, msg := u.bgExecNow()
									if sess == nil || msg == nil {
										return
									}
									for _, call := range msg.Tools {
										if call != nil &&
											call.ID == callID {
											d, _ := decodeSubagentDetails(
												call.Details)
											// 抽屉覆于检查器之上,
											// 关抽屉回详情。
											u.openSubagent(sess.ID,
												msg.ID, call.ID, d)
											break
										}
									}
									br.inv()
								})
						})
				})
			})
	})
	// 统一继续行:按钮文案随快照绑定,元素只建一次。
	ui.Show(func() bool { return snap().ContinueLabel != "" },
		func() {
			sep()
			ui.Row().Style(s.Gap(spaceMD), s.Align(s.Start),
				s.Width(s.Fill)).Children(func() {
				// 文案罕变(计划种类切换),按文案 key 重建保
				// 无障碍名与可见一致;指标变化不重建。
				ui.DynamicOn(func() string {
					return snap().ContinueLabel
				}, func(label string) {
					rkit.Button(tk, label, rkit.BtnPrimary, func() {
						sess, msg := u.bgExecNow()
						if sess == nil || msg == nil {
							return
						}
						if err := u.App.ExecuteContinue(sess.ID,
							msg.ID); err != nil {
							hostui.ShowToast(br.hostCtx,
								hostui.ToastProps{
									Title:       "无法继续",
									Description: err.Error(),
									Type:        hostui.ToastInfo,
								})
						}
						// 继续成功停在一级详情跟随新轮次,不再有下钻要退。
						br.inv()
					})
				})
				ui.Text(func() string {
					return snap().ContinueDetail
				}).Style(s.FontSize(fontCaption),
					s.LineHeight(1.44), s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		})
}

// sectionShellBound 是右栏一段外壳的绑定版:宽窗段头
// (标题绑定+右动作两态各一枚稳定按钮),窄窗折叠行
// (摘要绑定)页内展开;body 段内容。动作显隐走 Show,
// 不随标题/摘要变化重建按钮吞点击。
func (br *bgExecBridge) sectionShellBound(u *UI, narrow bool,
	title, summary func() string, foldKey string,
	foldOpen func() bool, actionPrefix, actionOpen,
	actionClose string, showOpen, showClose func() bool,
	onAction func(), body func()) {
	tk := br.Tk
	if narrow {
		// 折叠行无障碍名取标题首段定名,标题文本绑定实时
		// (含计数后缀,同旧口径)。
		name := title()
		if cut, _, ok := strings.Cut(name, " · "); ok {
			name = cut
		}
		ui.Column().Style(s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			foldRowBound(tk, name, title, summary, foldOpen, func() {
				u.bgToggle(foldKey)
				br.inv()
			})
			ui.Show(foldOpen, body)
		})
		return
	}
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill)).Children(func() {
			ui.Text(title).Style(s.FontSize(13),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			if onAction != nil {
				textActionBound(tk, actionPrefix+actionOpen,
					func() string { return actionOpen },
					showOpen, onAction)
				textActionBound(tk, actionPrefix+actionClose,
					func() string { return actionClose },
					showClose, onAction)
			}
		})
		body()
	})
}

// narrowActionRow 是窄窗段内尾部动作行(展开/收起两态
// 各一枚稳定按钮,显隐走 Show)。
func (br *bgExecBridge) narrowActionRow(prefix, openLabel,
	closeLabel string, showOpen, showClose func() bool,
	onAction func()) {
	tk := br.Tk
	ui.Row().Style(s.Justify(s.End), s.Width(s.Fill)).
		Children(func() {
			textActionBound(tk, prefix+openLabel,
				func() string { return openLabel },
				showOpen, onAction)
			textActionBound(tk, prefix+closeLabel,
				func() string { return closeLabel },
				showClose, onAction)
		})
}

// taskNodeRowBound 是任务图节点行:点/名称/meta/展开明细
// 走绑定,行按节点 id 复用。
func (br *bgExecBridge) taskNodeRowBound(id string) {
	tk := br.Tk
	get := func() (taskNodeSnap, bool) {
		if v := br.Snap.Get(); v != nil {
			for _, n := range v.Graph {
				if n.ID == id {
					return n, true
				}
			}
		}
		return taskNodeSnap{}, false
	}
	ui.Column().Style(s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Width(s.Fill), s.PaddingY(spaceXS)).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3),
				s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					n, _ := get()
					return s.Background(rowToneColor(tk.Get(), n.Tone))
				}))
			ui.Text(id).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
			ui.Text(func() string {
				n, _ := get()
				return n.Label
			}).Style(s.FontSize(13), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.Text
				}))
			ui.Show(func() bool {
				n, ok := get()
				return ok && n.Meta != ""
			}, func() {
				ui.Text(func() string {
					n, _ := get()
					return n.Meta
				}).Style(s.FontSize(fontCaption),
					s.SingleLine(true), s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.GraphOpen
		}, func() {
			ui.For(func() []int {
				n, ok := get()
				if !ok {
					return nil
				}
				idx := make([]int, 0, len(n.Detail))
				for i := range n.Detail {
					idx = append(idx, i)
				}
				return idx
			}, func(i int) int { return i },
				func(i int) {
					ui.Row().Style(s.Width(s.Fill),
						s.Padding(s.Pad(0, 0, 0, 12))).Children(func() {
						ui.Text(func() string {
							n, ok := get()
							if ok && i < len(n.Detail) {
								return n.Detail[i]
							}
							return ""
						}).Style(s.FontSize(fontCaption),
							s.LineHeight(1.5), s.Grow(1),
							s.MinWidth(0),
							rkit.Fg(tk,
								func(t *theme.Tokens) s.Color {
									return t.TextSecondary
								}))
					})
				})
		})
	})
}
