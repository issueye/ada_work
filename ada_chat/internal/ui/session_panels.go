package ui

// 会话面板(检查器移除批):右侧检查器抽屉与四页签整删,
// 功能由任务体系与单层弹窗承接——子代理归任务列表/任务
// 弹窗(header「任务」入口),运行详情归轮次详情弹窗
// (状态条/执行行/对话菜单进入,四格/契约/核对/验证/
// 改动/风险/全量过程+协作入口+状态卡+插件动作同在),
// 产出归产出弹窗(本会话产出聚合+任务工作台,文件预览
// 直达),能力归能力弹窗(技能/工具/该机器人插件+记忆块
// 入口+panel.right 插件槽)。弹窗走 modal coordinator
// 单开排队,深度 ≤1,不弹窗套弹窗。任务/回顾仍是对话区
// 浮卡(见 status_cards.go)。状态条:执行中或最新轮异常
// 时头部下 32px 一行,空闲不占位。

import (
	"fmt"
	"strconv"
	"time"

	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// todoPanelPluginID/reviewPanelPluginID 是内置任务卡/回顾卡
// 插件 id:在 overlay 槽时对话区浮卡只由卡呈现(宿主计划/
// 回顾行兜底,槽兼容不动)。
const (
	todoPanelPluginID   = "todo-panel"
	reviewPanelPluginID = "review-panel"
	// petBuddyPluginID 的主窗卡是唯一例外:它随轮次详情状态卡段
	// 展示(桌面宠物独立窗常驻),不进对话区浮列;其余 overlay
	// 占用者(含第三方 ambient 卡)一律进对话区右上浮列。
	petBuddyPluginID = "pet-buddy"
)

// statusBarHeight 是状态条高(执行中/异常时头部下 32px)。
const statusBarHeight float32 = 32

// openOutputs 打开产出弹窗(对话菜单/文件预览共用)。与
// 任务弹窗互斥(深度 ≤1,协调器单开不排队不可见)。
func (u *UI) openOutputs() {
	u.noteModalOpened("session-outputs")
	u.taskModalUp = false
	u.outputsUp = true
}

// openCaps 打开能力弹窗(header/对话菜单进入),与任务弹窗互斥。
func (u *UI) openCaps() {
	u.noteModalOpened("session-caps")
	u.taskModalUp = false
	u.capsUp = true
}

// priorOutputFiles 折算「此前轮次」组:本会话全部产出
// 排除本轮已列文件(按路径),本轮文件不再同屏出现两遍。
// 计数行仍报本轮 N · 本会话 M(全部),两组不重叠相加=M。
func priorOutputFiles(all, turn []outputFileSnap) []outputFileSnap {
	if len(turn) == 0 {
		return all
	}
	inTurn := make(map[string]bool, len(turn))
	for _, f := range turn {
		inTurn[f.Path] = true
	}
	var out []outputFileSnap
	for _, f := range all {
		if !inTurn[f.Path] {
			out = append(out, f)
		}
	}
	return out
}

// panelStepSnap 是计划步骤一行投影(任务浮卡/看板共用)。
type panelStepSnap struct {
	Content string
	Status  string
}

// runPanelSnap 是轮次详情弹窗的附加段口径:OverlaySlot 是
// chat.overlay.top_right 插件槽成员 id 串;StatusCards 表示
// 槽内还有宠物等状态卡(状态卡段呈现,todo/review 卡在
// 对话区浮卡不在此重复);HeaderSlot 是 chat.header_action
// 成员 id 串(插件动作段);LeaderID 非零时留协作入口
// (名单/任务板),CollabTasks 是协作任务计数。空串/零
// 整段不展示。
type runPanelSnap struct {
	OverlaySlot string
	StatusCards bool
	HeaderSlot  string
	LeaderID    int
	CollabTasks int
	ActiveSubs  int
}

// sessionPanelSnapshot 是三弹窗共用快照:轮次详情附加段、
// 产出清单、能力可用性一次折算,各弹窗按需取段。
type sessionPanelSnapshot struct {
	Run runPanelSnap
	// Narrow 是窄窗(弹窗全屏化)口径,产出行排布据此收紧。
	Narrow bool
	// Outputs 是本会话产出文件清单(全部轮次汇报聚合去重,
	// 新的在前);HasWorkbench/HasPreview 决定产出弹窗工作
	// 台段装四文件/预览还是明示空状态。
	Outputs []outputFileSnap
	// TurnOutputs/OutputTurn 是选中轮次的产出与轮次号;
	// OutputEmptyBody/Next 是本轮无产出时按真实记录折算的
	// 原因与下一步;OutputBotName 供空状态下一步点名机器人。
	TurnOutputs     []outputFileSnap
	OutputTurn      int
	OutputEmptyBody string
	OutputEmptyNext string
	OutputBotName   string
	HasWorkbench    bool
	HasPreview      bool
	// CapsAvailable 决定能力弹窗装能力内容还是空状态。
	CapsAvailable bool
}

type sessionPanelBridge struct {
	*rkit.Bridge[sessionPanelSnapshot]
	hostCtx *hostui.Context
}

func (u *UI) sessionPanelBridge() *sessionPanelBridge {
	if u.sessionPanelRetained == nil {
		u.sessionPanelRetained = &sessionPanelBridge{
			Bridge: rkit.NewBridge[sessionPanelSnapshot](),
		}
	}
	return u.sessionPanelRetained
}

func (br *sessionPanelBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

func (br *sessionPanelBridge) snap() *sessionPanelSnapshot {
	if v := br.Snap.Peek(); v != nil {
		return v
	}
	return &sessionPanelSnapshot{}
}

// snapTracked 同 snap 但读信号被跟踪:DynamicOn 的 key 与
// 绑定文本必须用它——Peek 不跟踪,key 永不变化,整段冻在
// 首次构建。
func (br *sessionPanelBridge) snapTracked() *sessionPanelSnapshot {
	if v := br.Snap.Get(); v != nil {
		return v
	}
	return &sessionPanelSnapshot{}
}

// selectedTurnOf 折算选中轮次(轮次详情/产出弹窗本轮口径
// 共用):选中失效定位最新一轮并跟随,跟随中新轮次自动跟
// 过去,手动切旧轮不打断。
func (u *UI) selectedTurnOf(sess *app.Session) (*app.Message, int) {
	turns := detailTurns(sess)
	if len(turns) == 0 {
		return nil, 0
	}
	latest := turns[len(turns)-1]
	turnBase := app.CompactedAssistantTurns(sess)
	if u.bgSessionID == sess.ID {
		for i, m := range turns {
			if m.ID != u.bgTurn {
				continue
			}
			if u.bgFollow && latest.ID != m.ID {
				u.bgTurn = latest.ID
				return latest, turnBase + len(turns)
			}
			return m, turnBase + i + 1
		}
	}
	u.bgSessionID, u.bgTurn, u.bgFollow = sess.ID, latest.ID, true
	return latest, turnBase + len(turns)
}

// prepareSessionPanels 折算三弹窗快照推送:轮次详情开着时
// 折算轮次详情快照,产出开着时折算产出清单(关着不折算
// 不读盘)。任一弹窗开着且有活跃子代理或主轮执行中时排
// 1 秒定时帧拾取步数/工具/用时/活动——进度事件不保证
// 逐秒到达;panelTickAt 防重复链,全关/无活跃清零停链。
func (u *UI) prepareSessionPanels(c *hostui.Context, tk *theme.Tokens) {
	br := u.sessionPanelBridge()
	br.hostCtx = c
	winW, _ := c.Size()
	u.winWidth = winW
	u.prepareTurnDetail(c, tk)
	snap := &sessionPanelSnapshot{
		Narrow:        winW > 0 && winW <= 760,
		CapsAvailable: u.capsAvailable(),
		HasPreview:    u.workbenchPreview != "",
	}
	if u.Plugins != nil {
		snap.Run.OverlaySlot = u.Plugins.SlotViewIDs(
			chatplugins.SlotChatOverlayTopRight)
		for _, id := range u.Plugins.SlotPluginIDs(
			chatplugins.SlotChatOverlayTopRight) {
			// 只有宠物主窗卡进状态卡段;任务/回顾/第三方
			// ambient 卡都在对话区浮列,不在此重复。
			if id == petBuddyPluginID {
				snap.Run.StatusCards = true
			}
		}
		snap.Run.HeaderSlot = u.Plugins.SlotViewIDs(plugin.SlotChatHeader)
	}
	if sess := u.App.Current(); sess != nil {
		snap.HasWorkbench = u.App.HasTaskWorkbench(sess.BotID, sess.ID)
		active, _, _ := subagentCounts(subagentViewsOf(sess, time.Now()))
		snap.Run.ActiveSubs = active
		if leaderID := u.sessionLeaderID(sess); leaderID != 0 {
			snap.Run.LeaderID = leaderID
			snap.Run.CollabTasks = len(u.App.BotTaskList(leaderID, "", 0))
		}
		if u.outputsUp || u.turnDetailUp {
			// 轮次详情标题上下文(机器人 · 第 N 轮)与产出
			// 弹窗同源折算,不另算一份轮次号。
			outs := u.sessionOutputsOf(sess)
			snap.OutputTurn = outs.Turn
			if bot := u.botForSession(sess); bot != nil {
				snap.OutputBotName = bot.Name
			}
			if u.outputsUp {
				snap.Outputs = outs.All
				snap.TurnOutputs = outs.TurnFiles
				snap.OutputEmptyBody, snap.OutputEmptyNext =
					outputTurnEmptyText(outs.TurnMsg, outs.Turn)
			}
		}
	}
	live := false
	if u.turnDetailUp || u.outputsUp || u.capsUp {
		if snap.Run.ActiveSubs > 0 {
			live = true
		}
		if sess := u.App.Current(); sess != nil && sess.Running() {
			live = true
		}
	}
	if live {
		now := c.Now()
		if u.panelTickAt.IsZero() || !now.Before(u.panelTickAt) {
			u.panelTickAt = now.Add(bgLiveInterval)
			c.After(bgLiveInterval)
		}
	} else {
		u.panelTickAt = time.Time{}
	}
	br.Push(snap, tk)
}

// panelGeometry 折算会话弹窗几何:宽窗定宽 880×760(窗内
// 留 28 边距),窄窗 ≤760 全屏化(与任务弹窗同口径)。
func panelGeometry(winW, winH float32) (w, h float32, narrow bool) {
	w, h, narrow = taskModalGeometry(winW, winH)
	if !narrow && w > 880 {
		w = 880
	}
	return w, h, narrow
}

// turnDetailDialog 是轮次详情弹窗帧入口:正文为轮次详情
// 一级呈现+状态卡/协作/插件动作段,Esc/遮罩关闭归原生
// Dialog 与协调器单开排队。
func (u *UI) turnDetailDialog(c *hostui.Context) {
	br := u.sessionPanelBridge()
	br.hostCtx = c
	winW, winH := c.Size()
	w, h, narrow := panelGeometry(winW, winH)
	u.modalPush(c, "bg-exec", &u.turnDetailUp, modalSpec{
		Title: "轮次详情", Width: w, Height: h, Bare: true,
		Fullscreen: narrow, NoFooter: true,
	}, func() {
		br.Builds++
		br.turnDetailView(u)
	}, nil, func() {
		u.turnDetailUp = false
		c.Invalidate()
	})
}

// outputsDialog 是产出弹窗帧入口:产出文件清单+任务工作台
// 单滚动列。
func (u *UI) outputsDialog(c *hostui.Context) {
	br := u.sessionPanelBridge()
	br.hostCtx = c
	winW, winH := c.Size()
	w, h, narrow := panelGeometry(winW, winH)
	u.modalPush(c, "session-outputs", &u.outputsUp, modalSpec{
		Title: "产出", Width: w, Height: h, Bare: true,
		Fullscreen: narrow, NoFooter: true,
	}, func() {
		br.Builds++
		br.outputsView(u)
	}, nil, func() {
		u.outputsUp = false
		c.Invalidate()
	})
}

// capsDialog 是能力弹窗帧入口:技能/工具/该机器人插件+
// 记忆块入口+panel.right 插件槽。
func (u *UI) capsDialog(c *hostui.Context) {
	br := u.sessionPanelBridge()
	br.hostCtx = c
	winW, winH := c.Size()
	w, h, narrow := panelGeometry(winW, winH)
	u.modalPush(c, "session-caps", &u.capsUp, modalSpec{
		Title: "能力", Width: w, Height: h, Bare: true,
		Fullscreen: narrow, NoFooter: true,
	}, func() {
		br.Builds++
		br.capsView(u)
	}, nil, func() {
		u.capsUp = false
		c.Invalidate()
	})
}

// taskHeaderAction 折算头部「任务」入口(检查器开关的替代):
// 点击打开任务整页(子代理/待拍板跨机器人列表,行点击开
// 任务弹窗);活跃子代理计数占徽标,异常归状态条主报不
// 在此重复。
func (u *UI) taskHeaderAction(sess *app.Session,
	now time.Time) headerActionSnap {
	act := headerActionSnap{Key: "tasks", Label: "任务"}
	active, _, _ := subagentCounts(subagentViewsOf(sess, now))
	if active > 0 {
		act.Badge = strconv.Itoa(active)
		act.BadgeTone = 0
	}
	tip := "任务：子代理与待拍板列表，点击行看任务详情"
	if active > 0 {
		tip += fmt.Sprintf(" · 活跃子代理 %d", active)
	}
	act.Tip = tip
	return act
}

// statusBarSnap 是头部下状态条一行:执行中(活动+已用时+
// 停止)或最新轮异常(查看异常);空闲为 nil 不占位。
// Tone 同汇报色调:0 中性(执行中)/1 琥珀(待核对)/2 红
// (异常)。执行中不是警告,不走暖黄底。
type statusBarSnap struct {
	Text    string
	Tone    int
	Running bool
}

// statusBarSnapshotOf 折算状态条。执行中优先;异常只认
// 最新一轮(状态条是当前状态,历史异常在轮次详情步进器
// 查看,不让旧轮异常永久占条)。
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
		// 状态只报一处:状态条主报活动+已用时;子代理计数
		// 归头部「任务」徽标与对话内执行行,任务计数归浮卡。
		text := fmt.Sprintf("%s · 已用时 %s · 当前：%s",
			label, formatElapsed(elapsed), robotCurrentStep(sess, m))
		// 展开状态明示:声明短任务展开本轮工具面后,状态条
		// 带「本轮已展开直做」与理由,不藏在过程里。
		if expanded, ok := app.ExpandedDirectLabel(m); ok {
			text += " · " + expanded
		}
		return &statusBarSnap{Text: text, Tone: 0, Running: true}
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

// panelStepStatusLabel 是计划步骤状态的人话标签。
func panelStepStatusLabel(status string) string {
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
