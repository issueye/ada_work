package ui

// 任务弹窗(任务三段式批2,设计稿 design-taskmodal):
// 宽 1120×760、窄窗(≤760)全屏化,走 modal coordinator
// 单开排队(深度 1),Esc/遮罩关闭与焦点回原处归原生
// Dialog。左栏大步骤(本任务计划/契约关联步)+本任务
// 子代理步骤(只认所点任务的父卡片,同轮其它子代理
// 不进弹窗,免得两个任务弹窗展示同一批子代理串话),
// 点选定位右栏过程(高亮+滚动揭示);右栏结论置顶+
// 用量一行+全量过程筛选(复用子对话过程组件
// processEventRowView/processFilterChipView)。入口统一:
// 任务列表行、对话区任务浮卡、工具卡、
// 收件箱等入口全部 openTaskModal 同一弹窗。底部保留
// steer/续聊/停止(原子对话抽屉功能不丢,批3 抽屉整删)。
// 去 AI 味:中性灰阶、单一靛蓝、圆角≤6、零阴影、
// 字号≥12、tabular 数字、状态带文字、键盘可达。

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// revealRetryLimit 是滚动揭示待定位行的重试上限(批1):
// 16ms 一帧重试约半秒,目标行仍不存在就放弃——行被筛选
// 排除/数据已变时无限排帧等于 62.5 全帧/秒假死。任务
// 弹窗与插件列表共用。
const revealRetryLimit = 30

// taskModalGeometry 折算弹窗几何:宽窗 1120×760(窗内
// 留 28 边距),窄窗 ≤760 全屏化。
func taskModalGeometry(winW, winH float32) (w, h float32, narrow bool) {
	if winW > 0 && winW <= 760 {
		return winW, winH, true
	}
	w, h = 1120, 760
	if winW > 0 && w > winW-56 {
		w = winW - 56
	}
	if winH > 0 && h > winH-56 {
		h = winH - 56
	}
	if w < 320 {
		w = 320
	}
	if h < 320 {
		h = 320
	}
	return w, h, false
}

// openTaskModal 打开任务弹窗(全部入口统一):记住坐标,
// 每帧从 App 读最新卡片,运行中实时刷新。
func (u *UI) openTaskModal(sessionID, turnID int, callID string) {
	u.noteModalOpened("task-detail")
	// 弹窗深度 ≤1:任务弹窗与会话三弹窗互斥,先关面板弹窗
	// 免得任务弹窗在协调器里排队不可见(轮次详情内查看子
	// 会话即此路)。
	u.turnDetailUp, u.outputsUp, u.capsUp = false, false, false
	u.queueModalUp = false
	u.taskModalSessionID = sessionID
	u.taskModalTurn = turnID
	u.taskModalCallID = callID
	u.taskModalChildID = ""
	u.taskModalFallbackTitle, u.taskModalFallbackText = "", ""
	u.taskModalEntryID = 0
	u.taskModalUp = true
	u.userMenu = false
	u.taskModalProcFilter = procFilterAll
	u.taskModalProcOpen = nil
	u.taskModalConclusionOpen = false
	u.taskModalSelStep = ""
	u.taskModalSelProc = -1
	u.taskModalPendingProc = -1
	u.taskModalDraft = ""
}

// openTaskDecision 打开待拍板条目的同一弹窗(无子代理
// 坐标时左栏明示无大步骤,右栏报详情与来源会话入口)。
func (u *UI) openTaskDecision(entryID int) {
	u.noteModalOpened("task-detail")
	u.turnDetailUp, u.outputsUp, u.capsUp = false, false, false
	u.queueModalUp = false
	u.taskModalEntryID = entryID
	u.taskModalSessionID, u.taskModalTurn, u.taskModalCallID = 0, 0, ""
	u.taskModalUp = true
	u.userMenu = false
	u.taskModalProcFilter = procFilterAll
	u.taskModalProcOpen = nil
	u.taskModalConclusionOpen = false
	u.taskModalSelStep = ""
	u.taskModalSelProc = -1
	u.taskModalPendingProc = -1
	u.taskModalDraft = ""
}

// taskStepSnap 是左栏一步:大步骤或子代理分组步骤。
// ProcIdx 是右栏过程事件下标(点选定位),-1 无对应行。
type taskStepSnap struct {
	Key     string
	Content string
	Status  string // completed/in_progress/pending/blocked
	ProcIdx int
}

// taskSubGroup 是左栏本任务子代理分组(只含所点任务
// 自己那一个子代理;Key 是父卡片坐标复合身份,供
// retained For 复用判定,同 call id 的不同任务不串行)。
type taskSubGroup struct {
	Key       string
	Title     string // 子代理
	Meta      string // execute · 已完成
	Steps     []taskStepSnap
	SessionID int
	TurnID    int
	CallID    string
	Current   bool
}

type taskModalSnapshot struct {
	Narrow         bool
	Decision       bool
	Title          string
	Meta           string
	StatusLabel    string
	Tone           int
	BigSteps       []taskStepSnap
	BigDone        int
	Groups         []taskSubGroup
	Conclusion     string
	ConclusionHead string
	ConclusionOpen bool
	Activity       string
	UsageCells     []bgStatCell
	UsageFee       string
	Process        []bgProcessEvent
	ProcessFilter  int
	SelStep        string
	SelProc        int
	View           SubagentView
	SessionID      int // 来源会话(打开来源会话入口)
	// Missing 是坐标卡片已不在会话记录:标题/结论用队列
	// 条目留存文本,空态明示原因,不出空壳假装有过程。
	Missing bool
	// StopConfirm 是停止子代理内联确认武装态。
	StopConfirm bool
}

type taskModalBridge struct {
	*rkit.Bridge[taskModalSnapshot]
	hostCtx *hostui.Context
	rowEls  map[int]ui.Element
}

func (u *UI) taskModalBridge() *taskModalBridge {
	if u.taskModalRetained == nil {
		u.taskModalRetained = &taskModalBridge{
			Bridge: rkit.NewBridge[taskModalSnapshot](),
			rowEls: map[int]ui.Element{},
		}
	}
	return u.taskModalRetained
}

func (br *taskModalBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

// taskModalDialog 是弹窗帧入口:快照推送+协调器单开。
func (u *UI) taskModalDialog(c *hostui.Context) {
	br := u.taskModalBridge()
	br.hostCtx = c
	winW, winH := c.Size()
	w, h, narrow := taskModalGeometry(winW, winH)
	if u.taskModalUp {
		snap := u.taskModalSnapshotOf(c.Now(), narrow)
		br.Push(snap, theme.TokensOf(c.Beta()))
		if snap.View.Active() {
			c.MarkSpinnerActive()
			now := c.Now()
			if u.taskModalTickAt.IsZero() || !now.Before(u.taskModalTickAt) {
				u.taskModalTickAt = now.Add(bgLiveInterval)
				c.After(bgLiveInterval)
			}
		} else {
			u.taskModalTickAt = time.Time{}
		}
		// 待定位过程行:筛选/切换子代理后行重建,等一帧
		// 布局后再揭示,不在未布局元素上 Reveal。目标行
		// 始终不存在(筛选/数据变化)时重试有上限(批1):
		// 超限放弃,不再以 16ms 节拍无限排全帧假死。
		if u.taskModalPendingProc >= 0 {
			el, ok := br.rowEls[u.taskModalPendingProc]
			switch {
			case ok && u.taskModalPendingFrames > 0:
				el.Reveal(ui.Rect{X: 0, Y: 0, W: 1, H: 1})
				u.taskModalPendingProc = -1
				u.taskModalPendingFrames = 0
			case u.taskModalPendingFrames >= revealRetryLimit:
				u.taskModalPendingProc = -1
				u.taskModalPendingFrames = 0
			default:
				u.taskModalPendingFrames++
				c.After(16 * time.Millisecond)
			}
		}
	} else {
		u.taskModalTickAt = time.Time{}
		u.taskModalPendingProc = -1
		u.taskModalPendingFrames = 0
	}
	title := "任务详情"
	if snap := br.Snap.Peek(); snap != nil && snap.Title != "" {
		title = snap.Title
	}
	u.modalPush(c, "task-detail", &u.taskModalUp, modalSpec{
		Title: title, Width: w, Height: h, Bare: true,
		Fullscreen: narrow, NoFooter: true,
	}, func() {
		br.Builds++
		br.view(u)
	}, nil, func() {
		u.taskModalUp = false
		c.Invalidate()
	})
}

// taskModalSnapshotOf 折算弹窗快照:待拍板形态或子代理
// 形态(投影/大步骤/分组/过程同源折算)。
func (u *UI) taskModalSnapshotOf(now time.Time, narrow bool) *taskModalSnapshot {
	snap := &taskModalSnapshot{
		Narrow: narrow, ProcessFilter: u.taskModalProcFilter,
		SelStep: u.taskModalSelStep, SelProc: u.taskModalSelProc,
		ConclusionOpen: u.taskModalConclusionOpen,
		StopConfirm: u.confirmArmed(stopSubConfirmKey(
			u.taskModalSessionID, u.taskModalTurn, u.taskModalCallID)),
	}
	if u.taskModalEntryID != 0 {
		snap.Decision = true
		snap.StatusLabel = "待拍板"
		snap.Tone = 3
		snap.Title = "待拍板事项"
		for _, e := range u.App.Inbox {
			if e == nil || e.ID != u.taskModalEntryID {
				continue
			}
			if strings.TrimSpace(e.Title) != "" {
				snap.Title = e.Title
			}
			snap.Conclusion = strings.TrimSpace(e.Detail)
			snap.SessionID = e.SessionID
			var parts []string
			if bot := u.App.BotByID(e.BotID); bot != nil {
				parts = append(parts, bot.Name)
			}
			parts = append(parts, e.At.Local().Format("01-02 15:04"))
			snap.Meta = strings.Join(parts, " · ")
			break
		}
		snap.ConclusionHead = firstSentence(snap.Conclusion)
		return snap
	}
	sess, msg, call := u.subagentCardAt(
		u.taskModalSessionID, u.taskModalTurn, u.taskModalCallID)
	if call != nil && u.taskModalChildID != "" {
		// 坐标命中但子会话对不上(同 call id 跨轮/跨会话
		// 撞号、信封坐标错位):这张卡不是所点任务的,
		// 按子会话 id 回查真卡,不拿别人的过程冒充。
		dec := decodeSubagentCard(call)
		if firstNonEmpty(dec.details.Subagent.ChildSessionID,
			dec.args.ChildSessionID) != u.taskModalChildID {
			sess, msg, call = nil, nil, nil
		}
	}
	if call == nil && u.taskModalChildID != "" {
		// 坐标卡片找不到(信封轮次归属错位/卡片已压缩删除):
		// 按子会话 id 回查真卡,找到即修正弹窗坐标,底部
		// 发送/停止寻址随之正确,不停在空壳上。
		if s2, m2, c2 := u.subagentCardByChild(u.taskModalChildID); c2 != nil {
			sess, msg, call = s2, m2, c2
			u.taskModalSessionID, u.taskModalTurn, u.taskModalCallID =
				s2.ID, m2.ID, c2.ID
		}
	}
	var v SubagentView
	var entries []subagentTranscript
	if call != nil {
		v = subagentViewOf(sess.ID, msg, call, now)
		v.ParentRunning = sess.Running()
		v.SteerNote = u.App.SubagentSteerNote(sess.ID, v.CallID)
		entries = decodeSubagentCard(call).details.Subagent.Transcript
		snap.SessionID = sess.ID
	} else {
		snap.Missing = true
		v = SubagentView{Status: SubagentStopped,
			SessionID: u.taskModalSessionID, TurnID: u.taskModalTurn,
			CallID: u.taskModalCallID, ChildSessionID: u.taskModalChildID,
			Description: strings.TrimSpace(u.taskModalFallbackTitle),
			Conclusion:  strings.TrimSpace(u.taskModalFallbackText)}
		v.ConclusionFirst = firstSentence(v.Conclusion)
		snap.SessionID = u.taskModalSessionID
		if u.App.SessionByID(snap.SessionID) == nil {
			snap.SessionID = 0
		}
	}
	snap.View = v
	snap.Title = v.Title()
	snap.StatusLabel = v.StatusLabel()
	snap.Tone = v.Tone()
	if snap.Tone == 0 && v.Status == SubagentDone {
		snap.Tone = 4 // 完成绿(taskToneColor 兜底)
	}
	var meta []string
	if sess != nil {
		if bot := u.botForSession(sess); bot != nil {
			meta = append(meta, bot.Name)
		}
		if n := turnOrdinal(sess, u.taskModalTurn); n > 0 {
			meta = append(meta, fmt.Sprintf("第 %d 轮", n))
		}
	}
	if v.Agent != "" {
		meta = append(meta, v.Agent)
	}
	if v.Model != "" {
		meta = append(meta, v.Model)
	}
	snap.Meta = strings.Join(meta, " · ")
	snap.Conclusion = v.Conclusion
	snap.ConclusionHead = v.ConclusionFirst
	snap.Activity = v.Activity
	snap.Process = subagentProcessEvents(entries, func(idx int) bool {
		return u.taskModalProcOpen[idx]
	})
	snap.BigSteps, snap.BigDone = taskBigSteps(v, sess, snap.Process)
	snap.Groups = u.taskSubGroups(sess, msg, call, now)
	// 用量一行:状态/用时/工具/产出+输入/输出/缓存命中。
	snap.UsageCells = append(subagentMetaCells(v, entries),
		subagentUsageCells(v)[1:]...)
	snap.UsageFee = subagentUsageFeeNote(v, u.App.EstimateUsageUSD)
	return snap
}

// turnOrdinal 折算轮次序号(助手轮次计数,1 起)。
func turnOrdinal(sess *app.Session, turnID int) int {
	for i, m := range detailTurns(sess) {
		if m.ID == turnID {
			return i + 1
		}
	}
	return 0
}

// taskBigSteps 折算大步骤:只认本任务自己的——子代理
// 计划优先;无计划时只取会话 Todo(契约)里与本任务
// briefRefs 有交集的步。整份会话 Todo 是全会话契约,
// 每个任务弹窗都摆一遍会让两个任务看起来是同一个
// (且 Todo 已推进到后续任务时更串),无关联不冒充;
// 都没有返回空,左栏明示无大步骤。
func taskBigSteps(v SubagentView, sess *app.Session,
	process []bgProcessEvent) ([]taskStepSnap, int) {
	plan := v.PlanSteps
	if len(plan) == 0 && sess != nil && sess.Todo != nil &&
		len(v.BriefRefs) > 0 {
		refs := map[string]bool{}
		for _, r := range v.BriefRefs {
			if r = strings.TrimSpace(r); r != "" {
				refs[r] = true
			}
		}
		for _, st := range sess.Todo.Steps {
			for _, r := range st.BriefRefs {
				if refs[strings.TrimSpace(r)] {
					plan = append(plan, SubagentPlanStep{
						Content: st.Content, Status: st.Status})
					break
				}
			}
		}
	}
	var steps []taskStepSnap
	done := 0
	for i, st := range plan {
		if st.Status == "completed" {
			done++
		}
		steps = append(steps, taskStepSnap{
			// 键带任务身份:切到另一任务时 retained 不
			// 复用上一任务的步行元素串内容。
			Key:     fmt.Sprintf("big:%s:%d", v.Key, i),
			Content: st.Content, Status: st.Status,
			ProcIdx: taskStepProcIdx(process, i, len(plan)),
		})
	}
	return steps, done
}

// taskStepProcIdx 把左栏第 i 步映射到右栏过程行:
// plan_update(index=i+1)优先,其次 plan_set,再次按
// 过程行序比例落点;无过程行返回 -1。
func taskStepProcIdx(process []bgProcessEvent, i, total int) int {
	if len(process) == 0 {
		return -1
	}
	planSet := -1
	for _, ev := range process {
		if ev.Kind != procKindTool {
			continue
		}
		if ev.Name == "plan_set" && planSet < 0 {
			planSet = ev.Idx
		}
		if ev.Name == "plan_update" {
			var raw struct {
				Index int `json:"index"`
			}
			// Detail 首段是参数原文。
			args := ev.Detail
			if idx := strings.Index(args, "\n"); idx >= 0 {
				args = args[:idx]
			}
			if json.Unmarshal([]byte(args), &raw) == nil &&
				raw.Index == i+1 {
				return ev.Idx
			}
		}
	}
	if i == 0 && planSet >= 0 {
		return planSet
	}
	if total <= 1 {
		return process[0].Idx
	}
	pos := i * (len(process) - 1) / (total - 1)
	return process[pos].Idx
}

// taskSubGroups 折算本任务子代理分组:只含所点任务
// 父卡片自己那一个子代理——同轮并行派发的其它子代理
// 是别的任务,全摆进每个任务弹窗会串展示(两个任务
// 弹窗都列全部子代理)。认卡片指针本身,不认 call id
// 字符串(同轮/跨轮同 call id 撞号时字符串会误认
// 邻居,句柄验身份的既有修复同理不回退)。步骤=其
// 计划,无计划以活动/结论首句/状态一行兜底。
func (u *UI) taskSubGroups(sess *app.Session, msg *app.Message,
	currentCall *app.ToolCall, now time.Time) []taskSubGroup {
	if sess == nil || msg == nil || currentCall == nil {
		return nil
	}
	var groups []taskSubGroup
	for _, call := range msg.Tools {
		if call != currentCall {
			continue
		}
		v := subagentViewOf(sess.ID, msg, call, now)
		g := taskSubGroup{
			Key: fmt.Sprintf("sub:%d/%d/%s/%s",
				v.SessionID, v.TurnID, v.CallID, v.ChildSessionID),
			Title:     "子代理",
			SessionID: v.SessionID, TurnID: v.TurnID,
			CallID:  v.CallID,
			Current: true,
		}
		var meta []string
		if v.Agent != "" {
			meta = append(meta, v.Agent)
		}
		meta = append(meta, v.StatusLabel())
		g.Meta = strings.Join(meta, " · ")
		if len(v.PlanSteps) > 0 {
			for j, st := range v.PlanSteps {
				g.Steps = append(g.Steps, taskStepSnap{
					Key:     fmt.Sprintf("%s:%d", g.Key, j),
					Content: st.Content, Status: st.Status,
					ProcIdx: -1, // 点选时按目标过程现算
				})
			}
		} else {
			line := v.DetailLine()
			if line == "" {
				line = v.StatusLabel()
			}
			status := "pending"
			switch {
			case v.Status == SubagentDone:
				status = "completed"
			case v.Active():
				status = "in_progress"
			case v.FilterFailed():
				status = "blocked"
			}
			g.Steps = append(g.Steps, taskStepSnap{
				Key: g.Key + ":0", Content: line,
				Status: status, ProcIdx: -1,
			})
		}
		groups = append(groups, g)
	}
	return groups
}

// FilterFailed 报告失败类终态(失败/超时/中断)。
func (v SubagentView) FilterFailed() bool {
	switch v.Status {
	case SubagentFailed, SubagentTimeout, SubagentStopped:
		return true
	}
	return false
}

// locateTaskStep 点选左栏步骤:同子代理直接定位过程行;
// 其它子代理先切换弹窗主体再定位其对应步。筛选挡住
// 目标行时切回全部,不让定位落空。
func (u *UI) locateTaskStep(g *taskSubGroup, step taskStepSnap, stepIndex int) {
	u.taskModalSelStep = step.Key
	if g != nil && !g.Current {
		u.taskModalSessionID = g.SessionID
		u.taskModalTurn = g.TurnID
		u.taskModalCallID = g.CallID
		u.taskModalEntryID = 0
		u.taskModalProcFilter = procFilterAll
		u.taskModalProcOpen = nil
		// 切主体清草稿与结论展开:给 A 打了一半的话不能
		// 串到 B 的发送坐标上(草稿串话止血)。
		u.taskModalDraft = ""
		u.taskModalConclusionOpen = false
		u.clearInlineConfirm()
		// 目标过程现算:读目标卡片 transcript 折事件。
		_, _, call := u.subagentCardAt(g.SessionID, g.TurnID, g.CallID)
		var entries []subagentTranscript
		if call != nil {
			entries = decodeSubagentCard(call).details.Subagent.Transcript
		}
		process := subagentProcessEvents(entries, nil)
		u.taskModalSelProc = taskStepProcIdx(process, stepIndex, len(g.Steps))
	} else {
		u.taskModalSelProc = step.ProcIdx
		if u.taskModalProcFilter != procFilterAll &&
			u.taskModalSelProc >= 0 {
			u.taskModalProcFilter = procFilterAll
		}
	}
	u.taskModalPendingProc = u.taskModalSelProc
	u.taskModalPendingFrames = 0
}

// —— 弹窗 retained 视图 ——

func (br *taskModalBridge) view(u *UI) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
		s.Justify(s.Start)).Children(func() {
		br.header(u)
		rkit.Divider(br.Tk)
		ui.DynamicOn(func() bool {
			v := br.Snap.Get()
			return v != nil && v.Narrow
		}, func(narrow bool) {
			if narrow {
				ui.Column().Style(s.Grow(1), s.MinHeight(0),
					s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
					ui.Box().Style(s.Width(s.Fill),
						s.MaxHeight(s.Percent(38)), s.NoShrink(true),
						s.Justify(s.Start)).Children(func() {
						br.leftColumn(u)
					})
					rkit.Divider(br.Tk)
					br.rightColumn(u)
				})
				return
			}
			ui.Row().Style(s.Grow(1), s.MinHeight(0),
				s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
				ui.Box().Style(s.Width(320), s.NoShrink(true),
					s.Height(s.Fill), s.Justify(s.Start)).Children(func() {
					br.leftColumn(u)
				})
				ui.Box().Style(s.Width(1), s.NoShrink(true),
					rkit.Bg(br.Tk, func(t *theme.Tokens) s.Color {
						return t.BorderSecondary
					}))
				br.rightColumn(u)
			})
		})
		rkit.Divider(br.Tk)
		br.footer(u)
	})
}

func (br *taskModalBridge) header(u *UI) {
	tk := br.Tk
	ui.Row().Style(s.NoShrink(true), s.Width(s.Fill),
		s.Padding(style.Pad(spaceXL, space2XL, spaceLG, space2XL)),
		s.Gap(spaceXL), s.Align(s.Start)).Children(func() {
		ui.Column().Style(s.Gap(spaceSM), s.Grow(1), s.MinWidth(0),
			s.Justify(s.Start)).Children(func() {
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Radius(6),
					s.Padding(style.Pad(1, spaceLG)),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						tone := 4
						if v := br.Snap.Get(); v != nil {
							tone = v.Tone
						}
						return s.Of(
							s.BorderWidth(style.Pad(1)),
							s.BorderColor(t.BorderSecondary),
							s.BorderStyle(s.Solid),
							s.TextColor(taskToneColor(t, tone)))
					})).Children(func() {
					ui.Text(func() string {
						if v := br.Snap.Get(); v != nil {
							return v.StatusLabel
						}
						return ""
					}).Style(s.FontSize(fontCaption), s.SingleLine(true))
				})
			})
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Title
				}
				return "任务详情"
			}).Style(s.FontSize(16), s.FontWeight(s.Weight(600)),
				s.SingleLine(true), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Meta
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
		rkit.IconButton(tk, lucide.X(), "关闭任务详情", false, func() {
			u.closeModalOrReturn("task-detail", func() {
				u.taskModalUp = false
			})
			br.inv()
		})
	})
}

// leftColumn 是大步骤+本任务子代理步骤(独立滚动)。
func (br *taskModalBridge) leftColumn(u *UI) {
	tk := br.Tk
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill),
		s.MinHeight(0),
		s.Dynamic(func() s.Attr {
			return s.Background(tk.Get().BgContainerSecondary)
		})).Children(func() {
		ui.Column().Style(
			s.Padding(style.Pad(spaceXL, spaceXL, space2XL, spaceXL)),
			s.Gap(spaceSM), s.Width(s.Fill), s.Justify(s.Start),
			s.Dynamic(func() s.Attr {
				return s.Background(tk.Get().BgContainerSecondary)
			})).Children(func() {
			ui.Text(func() string {
				v := br.Snap.Get()
				if v == nil || len(v.BigSteps) == 0 {
					return "大步骤"
				}
				return fmt.Sprintf("大步骤 契约 %d/%d",
					v.BigDone, len(v.BigSteps))
			}).Style(s.FontSize(13), s.FontWeight(s.Weight(700)),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && len(v.BigSteps) == 0
			}, func() {
				ui.Text(func() string {
					if v := br.Snap.Get(); v != nil && v.Decision {
						return "待拍板事项没有大步骤，在来源会话里处理。"
					}
					if v := br.Snap.Get(); v != nil && v.Missing {
						return "原任务卡片已不在会话记录里（可能已被压缩或删除），大步骤无从回放。"
					}
					return "这个任务没有计划步骤，过程在右侧全量呈现。"
				}).Style(s.FontSize(fontCaption), s.LineHeight(1.5),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
			})
			ui.Column().Style(s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				ui.For(func() []taskStepSnap {
					if v := br.Snap.Get(); v != nil {
						return v.BigSteps
					}
					return nil
				}, func(st taskStepSnap) string { return st.Key },
					func(st taskStepSnap) {
						br.stepRow(u, nil, st, -1)
					})
			})
			ui.Column().Style(s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				ui.For(func() []taskSubGroup {
					if v := br.Snap.Get(); v != nil {
						return v.Groups
					}
					return nil
				}, func(g taskSubGroup) string { return g.Key },
					func(g taskSubGroup) { br.groupSection(u, g) })
			})
		})
	})
}

func (br *taskModalBridge) groupSection(u *UI, g taskSubGroup) {
	tk := br.Tk
	groupKey := g.Key
	groupOf := func() (taskSubGroup, bool) {
		if v := br.Snap.Get(); v != nil {
			for _, gg := range v.Groups {
				if gg.Key == groupKey {
					return gg, true
				}
			}
		}
		return taskSubGroup{}, false
	}
	ui.Column().Style(s.Width(s.Fill), s.Justify(s.Start),
		s.Padding(style.Pad(spaceLG, 0, 0, 0))).Children(func() {
		ui.Text(func() string {
			if gg, ok := groupOf(); ok {
				return gg.Title + " " + gg.Meta
			}
			return g.Title
		}).Style(s.FontSize(13), s.FontWeight(s.Weight(700)),
			s.SingleLine(true), s.MinWidth(0),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Column().Style(s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.For(func() []taskStepSnap {
				if gg, ok := groupOf(); ok {
					return gg.Steps
				}
				return nil
			}, func(st taskStepSnap) string { return st.Key },
				func(st taskStepSnap) {
					gg, _ := groupOf()
					idx := 0
					for i, s2 := range gg.Steps {
						if s2.Key == st.Key {
							idx = i
						}
					}
					br.stepRow(u, &gg, st, idx)
				})
		})
	})
}

// stepRow 是左栏一步:状态圆(完成绿勾/进行中靛蓝点/
// 待办空心/阻塞红)+内容,整行可点定位右栏过程。
func (br *taskModalBridge) stepRow(u *UI, g *taskSubGroup,
	st taskStepSnap, stepIndex int) {
	tk := br.Tk
	key := st.Key
	stepOf := func() (taskStepSnap, *taskSubGroup, int, bool) {
		v := br.Snap.Get()
		if v == nil {
			return taskStepSnap{}, nil, -1, false
		}
		for i, s2 := range v.BigSteps {
			if s2.Key == key {
				return s2, nil, i, true
			}
		}
		for gi := range v.Groups {
			for i, s2 := range v.Groups[gi].Steps {
				if s2.Key == key {
					gg := v.Groups[gi]
					return s2, &gg, i, true
				}
			}
		}
		return taskStepSnap{}, nil, -1, false
	}
	_ = g
	_ = stepIndex
	rkit.FocusRing(ui.ButtonBase().
		Label(func() string {
			if s2, _, _, ok := stepOf(); ok {
				return "步骤·" + s2.Content
			}
			return "步骤"
		}).
		OnClick(func() {
			if s2, gg, idx, ok := stepOf(); ok {
				u.locateTaskStep(gg, s2, idx)
			}
			br.inv()
		})).Style(
		s.Width(s.Fill), s.MinHeight(30),
		s.Padding(style.Pad(spaceSM, spaceMD)),
		s.Gap(spaceLG), s.Direction(s.Horizontal),
		s.Align(s.Start), s.Radius(6), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if v := br.Snap.Get(); v != nil && v.SelStep == key {
				return s.Background(design.SelectedSurface(t))
			}
			return s.Hover(s.Background(design.HoverSurface(t)))
		})).Children(func() {
		ui.Box().Style(s.Width(16), s.Height(16), s.Radius(8),
			s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
			s.Margin(style.Pad(2, 0, 0, 0)),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				s2, _, _, _ := stepOf()
				switch s2.Status {
				case "completed":
					return s.Of(s.Background(t.Success),
						s.TextColor(s.Hex("#FFFFFF")))
				case "in_progress":
					return s.Of(s.Background(t.Primary),
						s.TextColor(s.Hex("#FFFFFF")))
				case "blocked":
					return s.Of(s.Background(t.Error),
						s.TextColor(s.Hex("#FFFFFF")))
				}
				return s.Of(s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.TextTertiary),
					s.BorderStyle(s.Solid),
					s.TextColor(t.TextTertiary))
			})).Children(func() {
			ui.DynamicOn(func() string {
				s2, _, _, _ := stepOf()
				return s2.Status
			}, func(status string) {
				switch status {
				case "completed":
					ui.Icon(lucide.Check()).Style(s.Width(10),
						s.Height(10), s.NoShrink(true))
				case "in_progress":
					ui.Box().Style(s.Width(6), s.Height(6),
						s.Radius(3), s.NoShrink(true),
						s.Background(s.Hex("#FFFFFF")))
				case "blocked":
					ui.Icon(lucide.X()).Style(s.Width(10),
						s.Height(10), s.NoShrink(true))
				}
			})
		})
		ui.Text(func() string {
			if s2, _, _, ok := stepOf(); ok {
				return s2.Content
			}
			return ""
		}).Style(s.FontSize(13), s.LineHeight(1.45),
			s.Grow(1), s.MinWidth(0),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				s2, _, _, _ := stepOf()
				if s2.Status == "completed" {
					return s.TextColor(t.TextSecondary)
				}
				return s.TextColor(t.Text)
			}))
	})
}

// rightColumn 是结论置顶+用量一行+全量过程(独立滚动,
// 运行中跟随最新)。
func (br *taskModalBridge) rightColumn(u *UI) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		state := "done"
		if v.View.Active() {
			state = "active"
		}
		return v.View.Key + "\x00" + strconv.Itoa(v.View.SessionID) +
			"\x00" + strconv.Itoa(v.View.TurnID) + "\x00" +
			v.View.CallID + "\x00" + state + "\x00" +
			strconv.Itoa(u.taskModalEntryID)
	}, func(key string) {
		sv := ui.ScrollView()
		if strings.HasSuffix(key, "\x00active") {
			sv = sv.FollowEnd()
		}
		sv.Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0),
			s.Height(s.Fill)).Children(func() {
			br.rightContent(u)
		})
	})
}

func (br *taskModalBridge) rightContent(u *UI) {
	tk := br.Tk
	ui.Column().Style(
		s.Padding(style.Pad(space2XL, space20, space2XL, space20)),
		s.Gap(spaceXL), s.Width(s.Fill), s.Justify(s.Start),
	).Children(func() {
		br.conclusionSection(u)
		// 运行中活动一行。
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.View.Active() && v.Activity != ""
		}, func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Activity
				}
				return ""
			}).Style(s.FontSize(13), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
		br.usageLine(u)
		br.processSection(u)
	})
}

// conclusionSection 是结论置顶:靛蓝左脊线+首句,完整
// 结论可展开;无结论明示(运行中/待拍板无详情)。
func (br *taskModalBridge) conclusionSection(u *UI) {
	tk := br.Tk
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && (v.Conclusion != "" || !v.View.Active())
	}, func() {
		ui.Box().Style(s.Width(s.Fill),
			s.Padding(style.Pad(spaceXS, 0, spaceXS, spaceXL)),
			s.Dynamic(func() s.Attr {
				return s.Of(
					s.BorderWidth(style.Pad(0, 0, 0, 3)),
					s.BorderColor(tk.Get().Primary),
					s.BorderStyle(s.Solid))
			})).Children(func() {
			ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				ui.Row().Style(s.Align(s.Center),
					s.Width(s.Fill)).Children(func() {
					ui.Text("结论").Style(s.FontSize(13),
						s.FontWeight(s.Weight(600)),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.Text
						}))
					ui.Box().Style(s.Grow(1), s.MinWidth(0))
					textActionBound(tk, "展开完整结论",
						func() string {
							if v := br.Snap.Get(); v != nil &&
								v.ConclusionOpen {
								return "收起 ›"
							}
							return "展开 ›"
						},
						func() bool {
							v := br.Snap.Get()
							return v != nil &&
								strings.TrimSpace(v.Conclusion) !=
									strings.TrimSpace(v.ConclusionHead)
						},
						func() {
							u.taskModalConclusionOpen =
								!u.taskModalConclusionOpen
							br.inv()
						})
				})
				ui.Text(func() string {
					v := br.Snap.Get()
					if v == nil {
						return ""
					}
					if v.ConclusionHead != "" {
						return v.ConclusionHead
					}
					if v.Decision {
						return "没有详情，在来源会话里查看并拍板。"
					}
					if v.Missing {
						return "原任务卡片已不在会话记录里，以下是队列条目留存内容。"
					}
					return "暂无结论记录。"
				}).Style(s.FontSize(13), s.LineHeight(1.55),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.Text
					}))
				ui.Show(func() bool {
					v := br.Snap.Get()
					return v != nil && v.ConclusionOpen &&
						v.Conclusion != ""
				}, func() {
					ui.DynamicOn(func() string {
						if v := br.Snap.Get(); v != nil {
							return v.Conclusion
						}
						return ""
					}, func(conclusion string) {
						markdownRetained(tk, conclusion,
							markdownProps{})
					})
				})
			})
		})
	})
}

// usageLine 是用量一行(可换行):状态/用时/工具/产出/
// 输入/输出/缓存命中+费用口径;待拍板不出。
func (br *taskModalBridge) usageLine(u *UI) {
	tk := br.Tk
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && !v.Decision
	}, func() {
		ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			rkit.Divider(tk)
			ui.DynamicOn(func() string {
				v := br.Snap.Get()
				if v == nil {
					return ""
				}
				return fmt.Sprintf("%+v", v.UsageCells)
			}, func(string) {
				v := br.Snap.Peek()
				if v == nil {
					return
				}
				ui.Row().Style(s.Gap(space20), s.Wrap(true),
					s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					for _, cell := range v.UsageCells {
						cell := cell
						ui.Row().Style(s.Gap(spaceMD),
							s.Align(s.Center), s.NoShrink(true)).Children(func() {
							ui.Text(cell.Label).Style(
								s.FontSize(fontCaption),
								s.SingleLine(true),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.TextTertiary
								}))
							ui.Text(cell.Value).Style(
								s.FontSize(13),
								s.FontWeight(s.Weight(600)),
								s.SingleLine(true),
								rkit.Fg(tk, func(t *theme.Tokens) s.Color {
									return t.Text
								}))
						})
					}
				})
			})
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.UsageFee
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
			rkit.Divider(tk)
		})
	})
}

// processSection 是全量过程段:段头+筛选 chips+事件行
// (复用子对话过程组件),选中行高亮底。
func (br *taskModalBridge) processSection(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Gap(spaceMD), s.Align(s.Center),
			s.Wrap(true), s.Width(s.Fill)).Children(func() {
			ui.Text("全量过程").Style(s.FontSize(13),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return fmt.Sprintf("%d 步", len(v.Process))
				}
				return ""
			}).Style(s.FontSize(fontCaption), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
			for kind, label := range procFilterLabels {
				kind := kind
				processFilterChipView(tk, label,
					"任务过程筛选·"+label,
					func() bool {
						v := br.Snap.Get()
						return v != nil && v.ProcessFilter == kind
					}, func() {
						u.taskModalProcFilter = kind
						br.inv()
					})
			}
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && len(v.Process) == 0
		}, func() {
			ui.Text(func() string {
				v := br.Snap.Get()
				if v == nil {
					return "没有可回放的内容。"
				}
				if v.Decision {
					return "待拍板事项没有执行过程。"
				}
				if v.Missing {
					return "原任务卡片已不在会话记录里，过程无从回放；可在主对话里重新派发。"
				}
				switch v.View.Status {
				case SubagentQueued:
					return "子任务已派发，排队等待执行，启动后这里实时显示过程。"
				case SubagentRunning:
					return "子代理已启动，正在等待第一条记录…"
				}
				return "没有可回放的内容。"
			}).Style(s.FontSize(13), s.LineHeight(1.5),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			if v == nil || v.ProcessFilter == procFilterAll ||
				len(v.Process) == 0 {
				return false
			}
			for _, ev := range v.Process {
				if ev.Kind == v.ProcessFilter {
					return false
				}
			}
			return true
		}, func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil &&
					v.ProcessFilter >= procKindText &&
					v.ProcessFilter <= procKindInject {
					return "本任务没有" +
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
					el := ui.Box().Style(s.Width(s.Fill),
						s.Radius(6), s.Justify(s.Start),
						s.Dynamic(func() s.Attr {
							if v := br.Snap.Get(); v != nil &&
								v.SelProc == r.Ev.Idx {
								return s.Background(
									design.SelectedSurface(tk.Get()))
							}
							return s.Attr{}
						}))
					br.rowEls[r.Ev.Idx] = el
					el.Children(func() {
						ui.DynamicOn(func() string {
							v := br.Snap.Get()
							if v == nil {
								return ""
							}
							for _, ev := range v.Process {
								if ev.Idx == r.Ev.Idx {
									return fmt.Sprintf("%+v|%v|%v",
										ev, r.First, r.Last)
								}
							}
							return ""
						}, func(string) {
							v := br.Snap.Peek()
							if v == nil {
								return
							}
							for _, ev := range v.Process {
								if ev.Idx == r.Ev.Idx {
									processEventRowView(tk, ev,
										r.First, r.Last, "任务",
										func(ev bgProcessEvent) {
											if u.taskModalProcOpen == nil {
												u.taskModalProcOpen = map[int]bool{}
											}
											u.taskModalProcOpen[ev.Idx] =
												!u.taskModalProcOpen[ev.Idx]
											br.inv()
										})
									return
								}
							}
						})
					})
				})
		})
	})
}

// footer 按状态分流(原子对话抽屉口径):运行中 steer+
// 停止,已结束续聊,不可续聊明示;左侧打开来源会话,待
// 拍板只给打开来源会话。批 4 弹窗互斥整删:主轮运行中也可
// 续聊/steer,指令入信箱 per-child 串行消费,不再挡发送。
func (br *taskModalBridge) footer(u *UI) {
	tk := br.Tk
	field := newDraftField(u.taskModalDraft, func() string {
		_ = br.Snap.Get()
		return u.taskModalDraft
	})
	// 发送动作按钮与 Enter 共用同一路,不各写一份。
	sendActive := func() {
		text := strings.TrimSpace(u.taskModalDraft)
		if text == "" {
			return
		}
		delivery, err := u.App.SteerSubagent(
			u.taskModalSessionID, u.taskModalTurn,
			u.taskModalCallID, text)
		if err != nil {
			// 批 4：指令已入信箱标 dead（气泡+队列
			// 条可重试/改道，通知已明示），清草稿
			// 不双份，不再叠一层 toast。
			if errors.Is(err, app.ErrUserSendDead) {
				u.taskModalDraft = ""
			} else {
				br.toastError("发送失败，未送达", err.Error())
			}
			br.inv()
			return
		}
		u.taskModalDraft = ""
		if br.hostCtx != nil {
			title := "已送达子会话，下一步读到"
			if delivery == "queued" {
				title = "已排入信箱，串行送达子代理"
			} else if delivery == "continued" {
				title = "子代理已结束，已自动转续聊"
			}
			hostui.ShowToast(br.hostCtx, hostui.ToastProps{
				Title: title, Type: hostui.ToastSuccess,
			})
		}
		br.inv()
	}
	sendContinue := func() {
		text := strings.TrimSpace(u.taskModalDraft)
		if text == "" {
			return
		}
		if err := u.App.ContinueSubagent(
			u.taskModalSessionID, u.taskModalTurn,
			u.taskModalCallID, text); err != nil {
			// dead 已入信箱明示（气泡+队列条+通知），
			// 清草稿不双份；其它错误才 toast。
			if errors.Is(err, app.ErrUserSendDead) {
				u.taskModalDraft = ""
			} else {
				br.toastError("续聊发送失败", err.Error())
			}
			br.inv()
			return
		}
		u.taskModalDraft = ""
		br.inv()
	}
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return "idle"
		}
		// 来源会话有无/卡片缺失进键:底部文案与「打开来源
		// 会话」按钮随之重建,不留点不动的按钮与矛盾文案。
		src := ":src"
		if v.SessionID == 0 {
			src = ":nosrc"
		}
		if v.Decision {
			return "decision" + src
		}
		if v.View.Active() {
			if v.StopConfirm {
				return "active-stop-confirm"
			}
			return "active"
		}
		if !v.View.CanSend {
			if v.Missing {
				return "no-send-missing" + src
			}
			return "no-send" + src
		}
		return "idle"
	}, func(key string) {
		openSession := func() {
			if v := br.Snap.Peek(); v != nil && v.SessionID != 0 {
				u.taskModalUp = false
				u.clearModalReturn()
				u.SelectConversation(v.SessionID)
			}
			br.inv()
		}
		switch {
		case strings.HasPrefix(key, "decision"),
			strings.HasPrefix(key, "no-send"):
			note := "在来源会话里查看并拍板。"
			if strings.HasPrefix(key, "no-send-missing") {
				note = "原任务卡片已不在会话记录里，不能续聊；可在主对话里重新派发。"
			} else if strings.HasPrefix(key, "no-send") {
				note = "这个子任务没有子会话 id，不能续聊；可在主对话里重新派发。"
			}
			ui.Row().Style(s.NoShrink(true), s.Width(s.Fill),
				s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
				s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Text(note).Style(s.FontSize(fontCaption),
					s.LineHeight(1.5), s.Grow(1), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				// 来源会话已删时不给点不动的按钮:文案与
				// 按钮一致(真机:不能续聊与打开会话并存)。
				if strings.HasSuffix(key, ":src") {
					rkit.Button(tk, "打开来源会话", rkit.BtnOutline, openSession)
				}
			})
		case key == "active", key == "active-stop-confirm":
			ui.Column().Style(s.NoShrink(true), s.Width(s.Fill),
				s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
				s.Gap(spaceSM), s.Justify(s.Start)).Children(func() {
				// SteerNote 走绑定不 Peek 冻结:送达状态
				// 变化时提示行跟随更新,不重建底部区。
				ui.Show(func() bool {
					v := br.Snap.Get()
					return v != nil && v.View.SteerNote != ""
				}, func() {
					ui.Text(func() string {
						if v := br.Snap.Get(); v != nil {
							return v.View.SteerNote
						}
						return ""
					}).Style(
						s.FontSize(fontCaption), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				})
				ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center),
					s.Width(s.Fill)).Children(func() {
					rkit.Button(tk, "打开来源会话", rkit.BtnOutline, openSession)
					ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						field.inputSubmit(tk, "给运行中子代理发消息",
							"继续发消息给这个子代理…（Enter 发送）",
							func(v string) { u.taskModalDraft = v }, br.inv, sendActive)
					})
					rkit.Button(tk, "发送", rkit.BtnPrimary, sendActive)
					// 停止是不可逆动作:先武装内联确认,
					// 原地变「确认停止/取消」,不叠弹窗。
					if key == "active-stop-confirm" {
						rkit.Button(tk, "确认停止", rkit.BtnDanger, func() {
							u.clearInlineConfirm()
							if _, err := u.App.StopSubagent(
								u.taskModalSessionID, u.taskModalTurn,
								u.taskModalCallID); err != nil {
								br.toastError("停止子代理失败", err.Error())
							}
							br.inv()
						})
						rkit.Button(tk, "取消", rkit.BtnGhost, func() {
							u.clearInlineConfirm()
							br.inv()
						})
					} else {
						rkit.Button(tk, "停止子代理", rkit.BtnOutline, func() {
							u.armInlineConfirm(stopSubConfirmKey(
								u.taskModalSessionID, u.taskModalTurn,
								u.taskModalCallID))
							br.inv()
						})
					}
				})
			})
		default:
			ui.Row().Style(s.NoShrink(true), s.Width(s.Fill),
				s.Padding(style.Pad(spaceLG, space2XL, spaceXL, space2XL)),
				s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				rkit.Button(tk, "打开来源会话", rkit.BtnOutline, openSession)
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					field.inputSubmit(tk, "子会话续聊",
						"继续发消息给这个子代理…（Enter 发送）",
						func(v string) { u.taskModalDraft = v }, br.inv, sendContinue)
				})
				rkit.Button(tk, "发送", rkit.BtnPrimary, sendContinue)
			})
		}
	})
}

func (br *taskModalBridge) toastError(title, desc string) {
	if br.hostCtx != nil {
		hostui.ShowToast(br.hostCtx, hostui.ToastProps{
			Title: title, Description: desc, Type: hostui.ToastError,
		})
	}
}
