package ui

// 检查器(机器人模式信息架构批1 壳+批2 内容迁入,浮动
// 弹窗批改承载):头部动作收敛为「对话|看板」分段 +
// 「检查器」开关 + ··· 菜单;子代理/任务/工作台/技能/
// 详情/协作的头部入口全部移除,内容只在检查器三页签
// (运行/产出/能力,恒定存在,空状态明示),旧子代理/
// 工作台/能力/右上浮层壳已整删不留双路。运行页签装当前
// 轮次+计划任务(含 chat.overlay.top_right 插件槽)+子
// 代理列表+轮次详情/协作入口+chat.header_action 插件槽;
// 产出页签装产出文件清单+工作台四文件;能力页签装技能/
// 工具/该机器人插件+记忆块入口+panel.right 插件槽。插件
// 槽常量与插件兼容不动,只改宿主摆放。承载是可收起浮动
// 卡片:浮于对话之上不挤压对话列(宽窄窗同形态,旧停靠
// 列/底部 sheet 已整删),标题栏拖动、右下角拖动缩放,
// 位置/尺寸/开合/页签记住(运行期状态);收起只剩右上
// 胶囊入口(带活跃/异常徽标),✕ 完全关闭。默认关;异常/
// 活跃只亮徽标,不自动弹开。状态条:执行中或最新轮异常
// 时头部下 32px 一行,空闲不占位。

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

// 浮卡默认几何与限幅(设计稿:宽约 396,右上锚定)。
const (
	inspectorFloatDefaultW float32 = 396
	inspectorFloatMinW     float32 = 320
	inspectorFloatMaxW     float32 = 640
	inspectorFloatMinH     float32 = 320
	inspectorFloatMargin   float32 = 16
)

// statusBarHeight 是状态条高(执行中/异常时头部下 32px)。
const statusBarHeight float32 = 32

var inspectorTabLabels = []string{"运行", "产出", "能力"}

// openInspector 展开检查器浮卡并落到指定页签。检查器是
// 唯一承载位:子代理/产出/能力内容只在三页签内(批2 旧壳
// 整删)。胶囊态调用即展开,位置/尺寸沿用记住的几何。
func (u *UI) openInspector(tab int) {
	if tab < inspectorTabRun || tab > inspectorTabCaps {
		tab = inspectorTabRun
	}
	u.inspectorOpen = true
	u.inspectorCollapsed = false
	u.inspectorTab = tab
}

// collapseInspector 收起浮卡为右上胶囊(内容/页签/几何都
// 保留,胶囊或头部按钮再展开)。
func (u *UI) collapseInspector() {
	u.inspectorCollapsed = true
	u.subPanelSendKey = ""
}

// closeInspector 完全关闭检查器(胶囊也不留,头部按钮再开;
// 页签与浮卡几何仍记住)。
func (u *UI) closeInspector() {
	u.inspectorOpen = false
	u.inspectorCollapsed = false
	u.subPanelSendKey = ""
}

// toggleInspector 是头部「检查器」开关:展开态点击收起为
// 胶囊,胶囊/关闭态点击展开,记住上次页签与几何。
func (u *UI) toggleInspector() {
	if u.inspectorOpen && !u.inspectorCollapsed {
		u.collapseInspector()
		return
	}
	u.openInspector(u.inspectorTab)
}

// inspectorExpanded 报告浮卡正展开(胶囊态内容不可见)。
func (u *UI) inspectorExpanded() bool {
	return u.inspectorOpen && !u.inspectorCollapsed
}

// inspectorOutputOpen 报告产出页签正展开(工作台快照据此折算)。
func (u *UI) inspectorOutputOpen() bool {
	return u.inspectorExpanded() && u.inspectorTab == inspectorTabOutput
}

// inspectorCapsOpen 报告能力页签正展开(能力快照据此推送)。
func (u *UI) inspectorCapsOpen() bool {
	return u.inspectorExpanded() && u.inspectorTab == inspectorTabCaps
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

// inspectorFloatRect 是浮卡解析后几何(右/上偏移+宽高,
// 已按容器钳制;ContainerW/H 是对话列近似尺寸,拖动/缩放
// 钳制同口径)。
type inspectorFloatRect struct {
	Right, Top, W, H       float32
	ContainerW, ContainerH float32
}

type inspectorSnapshot struct {
	Open bool
	// Collapsed:胶囊收起态,只画右上胶囊入口不画浮卡。
	Collapsed bool
	Tab       int
	// Float 是浮卡几何(展开态用;胶囊固定右上不随它走)。
	Float inspectorFloatRect
	// DetailDrill:运行页签正下钻轮次详情(批3),运行列表
	// 让位给详情,返回运行恢复;切页签/关检查器保留下钻。
	DetailDrill bool
	Run         inspectorRunSnap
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
// 先归抽屉,下钻中先退回运行列表,展开态收起为胶囊,
// 胶囊态完全关闭。
func (u *UI) prepareInspector(c *hostui.Context, tk *theme.Tokens) {
	br := u.inspectorBridge()
	br.hostCtx = c
	if u.inspectorOpen && !u.subagentUp &&
		c.Shortcut(0, ui.KeyEscape) {
		switch {
		case u.inspectorExpanded() && u.detailDrill &&
			u.inspectorTab == inspectorTabRun:
			u.closeTurnDetail()
		case u.inspectorExpanded():
			u.collapseInspector()
		default:
			u.closeInspector()
		}
		c.Invalidate()
	}
	u.prepareTurnDetail(c, tk)
	winW, winH := c.Size()
	snap := &inspectorSnapshot{
		Open:          u.inspectorOpen,
		Collapsed:     u.inspectorCollapsed,
		Tab:           u.inspectorTab,
		Float:         u.inspectorFloatRectOf(winW, winH),
		DetailDrill:   u.detailDrill,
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

// inspectorFloatRectOf 解析浮卡几何:记住的右/上偏移与宽高
// (0=默认右上 396 宽、高随容器)按对话列近似尺寸钳制——
// 窗口变小卡片不跑出可达范围,窗口恢复后记住的位置还在
// (钳制只作用于快照,不写回记住值)。
func (u *UI) inspectorFloatRectOf(winW, winH float32) inspectorFloatRect {
	sidebar := float32(0)
	if u.sidebarOpen {
		if winW > 0 && winW < sidebarRailBreakpoint {
			sidebar = sidebarRailWidth
		} else {
			sidebar = u.sidebarWidth
			if sidebar <= 0 {
				sidebar = sidebarDefault
			}
		}
	}
	// 容器是消息区(浮卡只覆盖消息区,不盖队列/输入区):
	// 高扣标题栏/头部/状态条/输入区/页脚的近似值。
	cw, ch := winW-sidebar, winH-TitleBarHeight-264
	if cw < 280 {
		cw = 280
	}
	if ch < 280 {
		ch = 280
	}
	r := inspectorFloatRect{
		Right: u.inspectorFloatR, Top: u.inspectorFloatT,
		W: u.inspectorFloatW, H: u.inspectorFloatH,
		ContainerW: cw, ContainerH: ch,
	}
	if r.W <= 0 {
		r.W = inspectorFloatDefaultW
	}
	if r.H <= 0 {
		// 默认高约消息区九成,留出拖动空间。
		r.H = ch * 0.9
		if r.H > 680 {
			r.H = 680
		}
	}
	if r.Right <= 0 {
		r.Right = inspectorFloatMargin
	}
	if r.Top <= 0 {
		r.Top = 12
	}
	maxW := inspectorFloatMaxW
	if cw-16 < maxW {
		maxW = cw - 16
	}
	r.W = clampInspectorFloat(r.W, inspectorFloatMinW, maxW)
	r.H = clampInspectorFloat(r.H, inspectorFloatMinH, ch-16)
	r.Right = clampInspectorFloat(r.Right, 8, cw-r.W-8)
	r.Top = clampInspectorFloat(r.Top, 8, ch-r.H-8)
	return r
}

func clampInspectorFloat(v, lo, hi float32) float32 {
	if hi < lo {
		hi = lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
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
		Key: "inspector", Label: "检查器", Selected: u.inspectorExpanded(),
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
	switch {
	case u.inspectorExpanded():
		tip += "，点击收起为胶囊"
	case u.inspectorOpen:
		tip += "，已收起，点击展开"
	default:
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
