package ui

// 检查器(机器人模式信息架构批1 壳+批2 内容迁入):头部
// 动作收敛为「对话|看板」分段 + 「检查器」开关 + ··· 菜单;
// 子代理/任务/工作台/技能/详情/协作的头部入口全部移除,
// 内容只在检查器三页签(运行/产出/能力,恒定存在,空状态
// 明示),旧子代理/工作台/能力/右上浮层壳已整删不留双路。
// 运行页签装当前轮次+计划任务(含 chat.overlay.top_right
// 插件槽)+子代理列表+轮次详情/协作入口+chat.header_action
// 插件槽;产出页签装产出文件清单+工作台四文件;能力页签装
// 技能/工具/该机器人插件+记忆块入口+panel.right 插件槽。
// 插件槽常量与插件兼容不动,只改宿主摆放。宽窗右侧单一
// 停靠列 360px,窄窗(<900)底部 sheet 同三页签,队列与
// 输入区在 sheet 之下。默认关,记住开合与页签(运行期
// 状态);异常/活跃只亮头部徽标,不自动弹开。状态条:执行
// 中或最新轮异常时头部下 32px 一行,空闲不占位。

import (
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// 检查器页签:运行/产出/能力,顺序与设计稿一致。
const (
	inspectorTabRun = iota
	inspectorTabOutput
	inspectorTabCaps
)

// todoPanelPluginID 是内置任务卡插件 id:它在 overlay 槽时
// 计划步骤只由卡呈现(批3 去重,槽兼容不动)。
const todoPanelPluginID = "todo-panel"

// inspectorWidth 是宽窗停靠列宽(设计稿 360,单一停靠列)。
const inspectorWidth float32 = 360

// statusBarHeight 是状态条高(执行中/异常时头部下 32px)。
const statusBarHeight float32 = 32

var inspectorTabLabels = []string{"运行", "产出", "能力"}

// openInspector 打开检查器并落到指定页签。检查器是唯一
// 停靠位:子代理/产出/能力内容只在三页签内(批2 旧壳整删)。
func (u *UI) openInspector(tab int) {
	if tab < inspectorTabRun || tab > inspectorTabCaps {
		tab = inspectorTabRun
	}
	u.inspectorOpen = true
	u.inspectorTab = tab
}

// toggleInspector 是头部「检查器」开关:开合记住上次页签。
func (u *UI) toggleInspector() {
	if u.inspectorOpen {
		u.inspectorOpen = false
		u.subPanelSendKey = ""
		return
	}
	u.openInspector(u.inspectorTab)
}

// inspectorOutputOpen 报告产出页签正打开(工作台快照据此折算)。
func (u *UI) inspectorOutputOpen() bool {
	return u.inspectorOpen && u.inspectorTab == inspectorTabOutput
}

// inspectorCapsOpen 报告能力页签正打开(能力快照据此推送)。
func (u *UI) inspectorCapsOpen() bool {
	return u.inspectorOpen && u.inspectorTab == inspectorTabCaps
}

type inspectorStepSnap struct {
	Content string
	Status  string
}

type inspectorRunSnap struct {
	// TurnLine 是当前/最新轮次一行状态;无轮次时明示空状态。
	TurnLine string
	// HasTurns 表示有可打开的轮次详情。
	HasTurns    bool
	Anomaly     int
	AnomalyTone int
	// Plan 计划任务:标题/进度/步骤;无计划时 HasPlan=false
	// 明示空状态,不藏页签段。
	HasPlan   bool
	PlanTitle string
	PlanDone  int
	PlanTotal int
	Steps     []inspectorStepSnap
	// OverlaySlot 是 chat.overlay.top_right 插件槽成员 id 串
	// (批2 从消息区右上浮层迁入运行页签);TodoCard 表示
	// todo-panel 任务卡在槽(批3 计划步骤只由卡呈现,宿主
	// 不重复画;卡不在槽时宿主步骤兜底),StatusCards 表示
	// 槽内还有回顾/宠物等状态卡(状态卡段呈现,不挤计划段)。
	// HeaderSlot 是 chat.header_action 成员 id 串(批2 从
	// 头部迁入运行页签插件动作段)。空串整段不展示。
	OverlaySlot string
	TodoCard    bool
	StatusCards bool
	HeaderSlot  string
	// SubCountLine 是子代理计数口径(与旧面板同源);
	// ActiveSubs 是运行页签徽标计数(活跃子代理)。
	SubCountLine string
	ActiveSubs   int
	// LeaderID 非零时运行页签留协作入口(名单/任务板)。
	LeaderID    int
	CollabTasks int
}

type inspectorSnapshot struct {
	Open bool
	Tab  int
	// DetailDrill:运行页签正下钻轮次详情(批3),运行列表
	// 让位给详情,返回运行恢复;切页签/关检查器保留下钻。
	DetailDrill bool
	// Narrow:窄窗底部 sheet 形态(宽窗停靠列由骨架挂载)。
	Narrow bool
	Run    inspectorRunSnap
	// Outputs 是本会话产出文件清单(全部轮次汇报聚合去重,
	// 新的在前);HasWorkbench/HasPreview 决定产出页签工作
	// 台段装四文件/预览还是明示空状态。两者同页签合并。
	Outputs      []outputFileSnap
	HasWorkbench bool
	HasPreview   bool
	// CapsAvailable 决定能力页签装能力内容还是空状态。
	CapsAvailable bool
}

type inspectorBridge struct {
	*rkit.Bridge[inspectorSnapshot]
	hostCtx *hostui.Context
}

func (u *UI) inspectorBridge() *inspectorBridge {
	if u.inspectorRetained == nil {
		u.inspectorRetained = &inspectorBridge{
			Bridge: rkit.NewBridge[inspectorSnapshot](),
		}
	}
	return u.inspectorRetained
}

func (br *inspectorBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

func (br *inspectorBridge) snap() *inspectorSnapshot {
	if v := br.Snap.Peek(); v != nil {
		return v
	}
	return &inspectorSnapshot{}
}

// snapTracked 同 snap 但读信号被跟踪:DynamicOn 的 key 与
// 绑定文本必须用它——Peek 不跟踪,key 永不变化,整段冻在
// 首次构建(计划/产出/能力段不实时即由此来)。
func (br *inspectorBridge) snapTracked() *inspectorSnapshot {
	if v := br.Snap.Get(); v != nil {
		return v
	}
	return &inspectorSnapshot{}
}

// prepareInspector 折算检查器快照推送;Esc 分层:抽屉开着
// 先归抽屉,下钻中先退回运行列表,否则收起检查器。
func (u *UI) prepareInspector(c *hostui.Context, tk *theme.Tokens) {
	br := u.inspectorBridge()
	br.hostCtx = c
	if u.inspectorOpen && !u.subagentUp &&
		c.Shortcut(0, ui.KeyEscape) {
		if u.detailDrill && u.inspectorTab == inspectorTabRun {
			u.closeTurnDetail()
		} else {
			u.inspectorOpen = false
			u.subPanelSendKey = ""
		}
		c.Invalidate()
	}
	u.prepareTurnDetail(c, tk)
	width, _ := c.Size()
	snap := &inspectorSnapshot{
		Open:          u.inspectorOpen,
		Tab:           u.inspectorTab,
		DetailDrill:   u.detailDrill,
		Narrow:        width > 0 && width < subPanelNarrowBelow,
		CapsAvailable: u.capsAvailable(),
		HasPreview:    u.workbenchPreview != "",
	}
	if u.Plugins != nil {
		snap.Run.OverlaySlot = u.Plugins.SlotViewIDs(
			chatplugins.SlotChatOverlayTopRight)
		for _, id := range u.Plugins.SlotPluginIDs(
			chatplugins.SlotChatOverlayTopRight) {
			if id == todoPanelPluginID {
				snap.Run.TodoCard = true
			} else {
				snap.Run.StatusCards = true
			}
		}
		snap.Run.HeaderSlot = u.Plugins.SlotViewIDs(plugin.SlotChatHeader)
	}
	if sess := u.App.Current(); sess != nil {
		snap.HasWorkbench = u.App.HasTaskWorkbench(sess.BotID, sess.ID)
		run := u.inspectorRunSnapshotOf(sess, time.Now())
		run.OverlaySlot, run.HeaderSlot = snap.Run.OverlaySlot, snap.Run.HeaderSlot
		run.TodoCard, run.StatusCards = snap.Run.TodoCard, snap.Run.StatusCards
		snap.Run = run
		if u.inspectorOutputOpen() {
			snap.Outputs = u.sessionOutputsOf(sess)
		}
	} else {
		snap.Run.TurnLine = "还没有对话轮次"
		snap.Run.SubCountLine = "本会话还没有子代理"
	}
	// 检查器实时兜底:开着且有活跃子代理或主轮执行中时排
	// 1 秒定时帧拾取步数/工具/用时/活动——进度事件不保证
	// 逐秒到达,主轮结束后异步子代理更没有流式帧;无兜底
	// 子任务行冻在打开那一刻。inspectorTickAt 防重复链,
	// 关检查器/无活跃清零停链。
	live := false
	if u.inspectorOpen && snap.Run.ActiveSubs > 0 {
		live = true
	}
	if u.inspectorOpen {
		if sess := u.App.Current(); sess != nil && sess.Running() {
			live = true
		}
	}
	if live {
		now := c.Now()
		if u.inspectorTickAt.IsZero() || !now.Before(u.inspectorTickAt) {
			u.inspectorTickAt = now.Add(bgLiveInterval)
			c.After(bgLiveInterval)
		}
	} else {
		u.inspectorTickAt = time.Time{}
	}
	br.Push(snap, tk)
}

func (u *UI) inspectorRunSnapshotOf(sess *app.Session,
	now time.Time) inspectorRunSnap {
	run := inspectorRunSnap{}
	turns := detailTurns(sess)
	run.HasTurns = len(turns) > 0
	run.Anomaly, run.AnomalyTone = detailAnomaly(sess)
	switch {
	case len(turns) == 0:
		run.TurnLine = "还没有对话轮次"
	case turns[len(turns)-1].Streaming:
		m := turns[len(turns)-1]
		elapsed := time.Duration(0)
		if !m.At.IsZero() {
			elapsed = now.Sub(m.At)
		}
		run.TurnLine = fmt.Sprintf("执行中 · 已用时 %s · %d 个工具 · 正在：%s",
			formatElapsed(elapsed), len(m.Tools),
			robotCurrentStep(sess, m))
	default:
		m := turns[len(turns)-1]
		label := "已完成"
		if m.Failed {
			label = "已中断"
		} else if noTurnOutput(m) {
			label = "本轮无产出"
		}
		run.TurnLine = fmt.Sprintf("最新轮次%s · 共 %d 轮", label, len(turns))
		if m.Elapsed > 0 {
			run.TurnLine += " · 用时 " + formatElapsed(m.Elapsed)
		}
	}
	if sess.Todo != nil {
		if done, total := sess.Todo.Counts(); total > 0 {
			run.HasPlan = true
			run.PlanTitle = sess.Todo.Title
			run.PlanDone, run.PlanTotal = done, total
			for _, step := range sess.Todo.Steps {
				run.Steps = append(run.Steps, inspectorStepSnap{
					Content: step.Content, Status: step.Status,
				})
			}
		}
	}
	active, queued, total := subagentCounts(subagentViewsOf(sess, now))
	run.SubCountLine = subPanelCountLine(active, queued, total)
	run.ActiveSubs = active
	if leaderID := u.sessionLeaderID(sess); leaderID != 0 {
		run.LeaderID = leaderID
		run.CollabTasks = len(u.App.BotTaskList(leaderID, "", 0))
	}
	return run
}

// inspectorHeaderAction 折算头部「检查器」开关:活跃子代理/
// 异常徽标汇总——异常优先占徽标(琥珀/红,不藏),无异常
// 时活跃数占徽标(靛蓝);两者口径都写进 tooltip。
func (u *UI) inspectorHeaderAction(sess *app.Session,
	now time.Time) headerActionSnap {
	act := headerActionSnap{
		Key: "inspector", Label: "检查器", Selected: u.inspectorOpen,
	}
	active, _, _ := subagentCounts(subagentViewsOf(sess, now))
	anomaly, tone := detailAnomaly(sess)
	switch {
	case anomaly > 0:
		act.Badge = strconv.Itoa(anomaly)
		act.BadgeTone = tone
	case active > 0:
		act.Badge = strconv.Itoa(active)
		act.BadgeTone = 0
	}
	tip := "检查器：运行 / 产出 / 能力"
	if active > 0 {
		tip += fmt.Sprintf(" · 活跃子代理 %d", active)
	}
	if anomaly > 0 {
		tip += fmt.Sprintf(" · 异常 %d", anomaly)
	}
	if u.inspectorOpen {
		tip += "，点击收起"
	} else {
		tip += "，点击打开"
	}
	act.Tip = tip
	return act
}

// statusBarSnap 是头部下状态条一行:执行中(活动+已用时+
// 停止)或最新轮异常(查看异常);空闲为 nil 不占位。
// Tone 同汇报色调:1 琥珀/2 红。
type statusBarSnap struct {
	Text    string
	Tone    int
	Running bool
}

// statusBarSnapshotOf 折算状态条。执行中优先;异常只认
// 最新一轮(状态条是当前状态,历史异常汇总在头部徽标与
// 运行页签,不让旧轮异常永久占条)。
func (u *UI) statusBarSnapshotOf(sess *app.Session,
	now time.Time) *statusBarSnap {
	if sess == nil {
		return nil
	}
	turns := detailTurns(sess)
	if len(turns) == 0 {
		return nil
	}
	m := turns[len(turns)-1]
	if m.Streaming {
		elapsed := time.Duration(0)
		if !m.At.IsZero() {
			elapsed = now.Sub(m.At)
		}
		label := "执行中"
		if u.App.EffectiveExecMode(sess) != app.ExecModeRobot {
			label = "生成中"
		}
		text := fmt.Sprintf("%s · 已用时 %s · 当前：%s",
			label, formatElapsed(elapsed), robotCurrentStep(sess, m))
		if active, _, _ := subagentCounts(
			subagentViewsOf(sess, now)); active > 0 {
			text += fmt.Sprintf(" · 子代理 %d 活跃", active)
		}
		return &statusBarSnap{Text: text, Tone: reportToneAmber, Running: true}
	}
	if tone := turnAnomalyTone(m); tone > 0 {
		text := "最新轮次待核对"
		if tone >= reportToneError {
			text = "最新轮次异常 · 验证失败或已中断"
		}
		if n, _ := detailAnomaly(sess); n > 1 {
			text += fmt.Sprintf(" · 共 %d 轮异常", n)
		}
		return &statusBarSnap{Text: text, Tone: tone}
	}
	return nil
}

// inspectorStepStatusLabel 是计划步骤状态的人话标签。
func inspectorStepStatusLabel(status string) string {
	switch status {
	case "completed":
		return "已完成"
	case "in_progress":
		return "进行中"
	case "blocked":
		return "受阻"
	default:
		return "待处理"
	}
}
