package ui

// 检查器(机器人模式信息架构批1 壳+批2 内容迁入,右侧
// 抽屉批改承载,抽屉三点批再改):头部动作只剩「对话|
// 看板」分段+「检查器」开关(徽标)+··· 菜单;检查器四
// 页签(运行/子代理/产出/能力,恒定存在,空状态明示)。
// 运行页签第一级即当前轮次详情(四格/先回复/契约/核对/
// 验证/改动/风险/全量过程+筛选纵向滚动,步进器切历史
// 轮次,旧下钻层与返回运行整删),其后协作入口+
// chat.header_action 插件槽+宠物等状态卡;子代理页签装
// 子代理列表;产出页签装产出文件清单+工作台四文件;能力
// 页签装技能/工具/该机器人插件+记忆块入口+panel.right
// 插件槽。任务(todo 卡/计划)与回顾(review 卡/回顾行)
// 不在抽屉也不在 header,改对话区浮窗可收缩卡片(见
// status_cards.go)。承载是右侧抽屉:左缘可拖拽调宽
// (320-720 记住),>=1240 贴右入流对话列收窄重排,<1240
// 右侧覆盖+遮罩同样可拖,显示宽钳制保对话列 360。默认
// 关;异常/活跃只亮徽标,不
// 自动弹开。状态条:执行中或最新轮异常时头部下 32px
// 一行,空闲不占位。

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
	inspectorTabSub
	inspectorTabOutput
	inspectorTabCaps
)

// todoPanelPluginID/reviewPanelPluginID 是内置任务卡/回顾卡
// 插件 id:在 overlay 槽时对话区浮卡只由卡呈现(宿主计划/
// 回顾行兜底,槽兼容不动)。
const (
	todoPanelPluginID   = "todo-panel"
	reviewPanelPluginID = "review-panel"
)

// inspectorDrawerWidth 是右侧抽屉默认宽(设计稿约 400);
// 左缘拖拽调宽钳制 inspectorDrawerMin-Max 并落 Prefs 记住。
// inspectorOverlayBreakpoint 以下抽屉改覆盖式(遮罩分层,
// 零阴影),以上入流贴右;两种承载下显示宽都按
// min(记住宽, 窗宽-侧栏-conversationMinWidth) 钳制,对话列
// 保底 360——900-1240 入流曾把对话列挤到 260 甚至为零
// (UI v2 批2 S1-1)。钳制只影响显示,不覆盖记住值,窗口
// 变宽自动恢复记住宽。
const inspectorDrawerWidth float32 = 400
const (
	inspectorDrawerMin float32 = 320
	inspectorDrawerMax float32 = 720
	// inspectorOverlayBreakpoint 是抽屉入流/覆盖分界(设计稿
	// v2 三列工作台口径)。
	inspectorOverlayBreakpoint float32 = 1240
	// conversationMinWidth 是对话列保底宽,抽屉显示宽钳制
	// 与覆盖留白都以它为准。
	conversationMinWidth float32 = 360
)

// clampInspectorDrawerW 把抽屉宽钳制到 320-720;0/负数回默认。
func clampInspectorDrawerW(w float32) float32 {
	if w <= 0 {
		return inspectorDrawerWidth
	}
	if w < inspectorDrawerMin {
		return inspectorDrawerMin
	}
	if w > inspectorDrawerMax {
		return inspectorDrawerMax
	}
	return w
}

// inspectorOverlay 报告当前窗宽下抽屉是否覆盖式承载
// (<1240 覆盖+遮罩,>=1240 入流贴右对话重排)。
func inspectorOverlay(winW float32) bool {
	return winW > 0 && winW < inspectorOverlayBreakpoint
}

// sidebarEffectiveW 是当前窗宽下侧栏实际占宽:关着 0,
// 窄窗图标轨 56,宽窗记住宽钳制 240-360。抽屉钳制以它
// 为准,不拿默认宽估算。
func (u *UI) sidebarEffectiveW(winW float32) float32 {
	if !u.sidebarOpen {
		return 0
	}
	if winW > 0 && winW < sidebarRailBreakpoint {
		return sidebarRailWidth
	}
	w := u.sidebarWidth
	if w <= 0 {
		w = sidebarDefault
	}
	if w < sidebarMin {
		w = sidebarMin
	}
	if w > sidebarMax {
		w = sidebarMax
	}
	return w
}

// inspectorDrawerEffectiveW 是当前窗口下抽屉显示宽:
// min(记住宽, 窗宽-侧栏-360),对话列保底 360;入流与
// 覆盖同口径(覆盖时左侧留 360 对话+遮罩可达)。只钳
// 显示不写回记住值。窗宽未知(0)用记住宽;极窄于最小窗
// 的测试尺寸下限 200 防抽屉塌没(真实最小窗 640 时
// 公式给 224,保底优先于抽屉最小宽)。
func (u *UI) inspectorDrawerEffectiveW(winW float32) float32 {
	w := clampInspectorDrawerW(u.inspectorDrawerW)
	if winW > 0 {
		if cap := winW - u.sidebarEffectiveW(winW) -
			conversationMinWidth; w > cap {
			w = cap
		}
		if w < 200 {
			w = 200
		}
	}
	return w
}

// persistInspectorDrawerW 松手落盘抽屉宽(沿用 Prefs 偏好
// 存储);落盘失败保留运行期宽度,不阻断拖拽。
func (u *UI) persistInspectorDrawerW() {
	u.App.Prefs.InspectorDrawerWidth = int(
		clampInspectorDrawerW(u.inspectorDrawerW) + 0.5)
	_ = u.App.SavePrefs()
}

// statusBarHeight 是状态条高(执行中/异常时头部下 32px)。
const statusBarHeight float32 = 32

var inspectorTabLabels = []string{"运行", "子代理", "产出", "能力"}

// openInspector 打开检查器抽屉并落到指定页签。检查器是
// 唯一承载位:运行/子代理/产出/能力内容只在四页签内。
func (u *UI) openInspector(tab int) {
	if tab < inspectorTabRun || tab > inspectorTabCaps {
		tab = inspectorTabRun
	}
	u.inspectorOpen = true
	u.inspectorTab = tab
}

// closeInspector 关闭检查器抽屉(头部按钮再开,记住页签)。
func (u *UI) closeInspector() {
	u.inspectorOpen = false
	u.subPanelSendKey = ""
	u.subPanelStopKey = ""
}

// toggleInspector 是头部「检查器」开关:开着点击关闭抽屉,
// 关着点击打开并记住上次页签。
func (u *UI) toggleInspector() {
	if u.inspectorOpen {
		u.closeInspector()
		return
	}
	u.openInspector(u.inspectorTab)
}

// inspectorExpanded 报告抽屉正打开(旧浮卡口径名保留)。
func (u *UI) inspectorExpanded() bool {
	return u.inspectorOpen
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
	// OverlaySlot 是 chat.overlay.top_right 插件槽成员 id 串;
	// StatusCards 表示槽内还有宠物等状态卡(状态卡段呈现)。
	// todo-panel 任务卡与 review-panel 回顾卡不在此呈现,已
	// 移对话区浮卡。HeaderSlot 是
	// chat.header_action 成员 id 串(运行页签插件动作段)。
	// 空串整段不展示。
	OverlaySlot string
	StatusCards bool
	HeaderSlot  string
	// SubCountLine 是子代理计数口径(与旧面板同源);
	// ActiveSubs 是子代理页签徽标计数(活跃子代理)。
	SubCountLine string
	ActiveSubs   int
	// OutputCount/CapsCount 是产出/能力页签计数徽标(设计稿
	// inspector2:产出 0、能力 12 恒显示,不藏零)。产出认本
	// 会话产出清单长度;能力认该机器人技能数(能力页签首类,
	// 扫描走缓存),无机器人 -1 不显示。CtxLine 是抽屉头
	// 上下文(机器人名 · 第 N 轮,选中轮次口径)。
	OutputCount int
	CapsCount   int
	CtxLine     string
	// LeaderID 非零时运行页签留协作入口(名单/任务板)。
	LeaderID    int
	CollabTasks int
}

type inspectorSnapshot struct {
	Open bool
	Tab  int
	// DrawerW/Dragging 是抽屉有效宽与拖动中标记:宽度走
	// 绑定不重建抽屉节点,拖动中浮出宽度提示。
	DrawerW  float32
	Dragging bool
	Run      inspectorRunSnap
	// Outputs 是本会话产出文件清单(全部轮次汇报聚合去重,
	// 新的在前);HasWorkbench/HasPreview 决定产出页签工作
	// 台段装四文件/预览还是明示空状态。两者同页签合并。
	Outputs []outputFileSnap
	// TurnOutputs/OutputTurn 是选中轮次(抽屉头第 N 轮)的
	// 产出与轮次号;OutputEmptyBody/Next 是本轮无产出时按
	// 真实记录折算的原因与下一步;OutputBotName 供空状态
	// 下一步文案点名机器人。计数行本轮/本会话据此。
	TurnOutputs     []outputFileSnap
	OutputTurn      int
	OutputEmptyBody string
	OutputEmptyNext string
	OutputBotName   string
	HasWorkbench    bool
	HasPreview      bool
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

// selectedTurnOf 折算检查器选中轮次(抽屉头第 N 轮/本轮
// 产出口径,批7):与运行页签 prepareTurnDetail 同一选中
// 状态——选中失效定位最新一轮并跟随,跟随中新轮次自动跟
// 过去,手动切旧轮不打断。产出页签直接打开时也走这里,
// 本轮不拿旧 bgTurn 猜。
func (u *UI) selectedTurnOf(sess *app.Session) (*app.Message, int) {
	turns := detailTurns(sess)
	if len(turns) == 0 {
		return nil, 0
	}
	latest := turns[len(turns)-1]
	if u.bgSessionID == sess.ID {
		for i, m := range turns {
			if m.ID != u.bgTurn {
				continue
			}
			if u.bgFollow && latest.ID != m.ID {
				u.bgTurn = latest.ID
				return latest, len(turns)
			}
			return m, i + 1
		}
	}
	u.bgSessionID, u.bgTurn, u.bgFollow = sess.ID, latest.ID, true
	return latest, len(turns)
}

// prepareInspector 折算检查器快照推送;Esc 分层:子会话
// 抽屉开着先归它(其 Esc 在子抽屉侧处理),否则关检查器
// (运行页签已是一级详情,无下钻层要先退)。
func (u *UI) prepareInspector(c *hostui.Context, tk *theme.Tokens) {
	br := u.inspectorBridge()
	br.hostCtx = c
	winW, _ := c.Size()
	u.winWidth = winW
	// Esc 分层(批7):自绘 ··· 菜单开着时 Esc 只关菜单
	// (PopoverBase 自行收起),不连抽屉一起关;菜单已关
	// 的下一次 Esc 才关抽屉。
	menuOpen := false
	for _, sig := range u.menuSignals {
		if sig.Peek() {
			menuOpen = true
			break
		}
	}
	if u.inspectorOpen && !u.taskModalUp &&
		c.Shortcut(0, ui.KeyEscape) {
		if !menuOpen && time.Since(u.menuEscAt) > 500*time.Millisecond {
			u.closeInspector()
			c.Invalidate()
		}
	}
	u.prepareTurnDetail(c, tk)
	snap := &inspectorSnapshot{
		Open:          u.inspectorOpen,
		Tab:           u.inspectorTab,
		DrawerW:       u.inspectorDrawerEffectiveW(winW),
		Dragging:      u.inspectorDragging,
		CapsAvailable: u.capsAvailable(),
		HasPreview:    u.workbenchPreview != "",
	}
	if u.Plugins != nil {
		snap.Run.OverlaySlot = u.Plugins.SlotViewIDs(
			chatplugins.SlotChatOverlayTopRight)
		for _, id := range u.Plugins.SlotPluginIDs(
			chatplugins.SlotChatOverlayTopRight) {
			// 任务/回顾卡移对话区浮卡,不进抽屉状态卡段。
			if id != todoPanelPluginID && id != reviewPanelPluginID {
				snap.Run.StatusCards = true
			}
		}
		snap.Run.HeaderSlot = u.Plugins.SlotViewIDs(plugin.SlotChatHeader)
	}
	if sess := u.App.Current(); sess != nil {
		snap.HasWorkbench = u.App.HasTaskWorkbench(sess.BotID, sess.ID)
		run := u.inspectorRunSnapshotOf(sess, time.Now())
		run.OverlaySlot, run.HeaderSlot = snap.Run.OverlaySlot, snap.Run.HeaderSlot
		run.StatusCards = snap.Run.StatusCards
		run.CapsCount = -1
		if u.inspectorOpen {
			// 页签计数徽标恒显示(设计稿 inspector2):产出清单
			// 全页签折算供计数,产出页签直接复用同一份。
			outs := u.sessionOutputsOf(sess)
			snap.Outputs = outs.All
			snap.TurnOutputs = outs.TurnFiles
			snap.OutputTurn = outs.Turn
			snap.OutputEmptyBody, snap.OutputEmptyNext =
				outputTurnEmptyText(outs.TurnMsg, outs.Turn)
			run.OutputCount = len(snap.Outputs)
			if bot := u.botForSession(sess); bot != nil {
				run.CapsCount = len(u.App.SkillsForBot(bot))
				run.CtxLine = bot.Name
				snap.OutputBotName = bot.Name
			}
			if outs.Turn > 0 {
				if run.CtxLine != "" {
					run.CtxLine += " · "
				}
				run.CtxLine += fmt.Sprintf("第 %d 轮", outs.Turn)
			}
		}
		snap.Run = run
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
	tip := "检查器：运行 / 子代理 / 产出 / 能力"
	if active > 0 {
		tip += fmt.Sprintf(" · 活跃子代理 %d", active)
	}
	if anomaly > 0 {
		tip += fmt.Sprintf(" · 异常 %d", anomaly)
	}
	if u.inspectorOpen {
		tip += "，点击关闭抽屉"
	} else {
		tip += "，点击打开任务弹窗"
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
		// 状态只报一处(UI v2 批2):状态条是主报,只报活动+
		// 已用时;子代理计数归对话内执行条入口与检查器徽标,
		// 任务计数归浮卡收缩条,不在此重复文案。
		text := fmt.Sprintf("%s · 已用时 %s · 当前：%s",
			label, formatElapsed(elapsed), robotCurrentStep(sess, m))
		// 展开状态明示(C):声明短任务展开本轮工具面后,
		// 状态条带「本轮已展开直做」与理由,不藏在过程里。
		if expanded, ok := app.ExpandedDirectLabel(m); ok {
			text += " · " + expanded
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
