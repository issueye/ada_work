package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"

	"ada_chat/internal/app"
)

// 对话区是一条固定宽度的列，和 lobe-chat 在大窗口里保持一致。
const (
	conversationWidth = 880
	chatHeaderHeight  = 54
)

// chatPanel 是放对话的卡片,位于侧栏右侧。宿主帧只折算各桥
// 快照(标题栏/消息流/输入区/骨架),retained 骨架一处挂载。
func (u *UI) chatPanel(c *hostui.Context) {
	// 主会话对话页正在眼前:已汇报条目算真看到,清未读徽标
	// (已汇报不等于已读,在其它整页时不清)。无变化不落盘。
	if cur := u.App.Current(); cur != nil && cur.IsMainSession() {
		u.App.MarkReportedInboxRead(cur.BotID)
	}
	tk := theme.TokensOf(c.Beta())
	if u.App.Current() != nil {
		u.prepareChatHeader(c, tk)
		u.prepareTranscript(c, tk)
		u.prepareComposer(c, tk)
	}
	u.prepareStatusCards(c, tk)
	u.prepareSessionPanels(c, tk)
	u.prepareChatShell(c, tk)
}

// prepareChatHeader 折算标题栏快照推送(视图由骨架挂载)。
func (u *UI) prepareChatHeader(c *hostui.Context, tk *theme.Tokens) {
	s := u.App.Current()
	if s == nil {
		return
	}
	br := u.chatHeaderBridge()
	br.hostCtx = c
	br.Push(u.chatHeaderSnapshotOf(c, s), tk)
}

// chatHeaderSnapshotOf 把标题栏要读的全部状态折算成快照:
// 模式是强调色纯文字,机器人名与会话类型降为灰字副标题,
// 模型/思考/路径/条数降为标题下一行弱化元信息。
func (u *UI) chatHeaderSnapshotOf(c *hostui.Context, s *app.Session) *chatHeaderSnapshot {
	bot := u.botForSession(s)
	width, _ := c.Size()
	snap := &chatHeaderSnapshot{
		SessionID:    s.ID,
		Title:        s.Title,
		ShowSubtitle: width >= 900,
	}
	var sub []string
	if bot != nil {
		snap.BotID = bot.ID
		sub = append(sub, bot.Name)
	}
	if label := sessionKindLabel(s); label != "" {
		sub = append(sub, label)
	}
	snap.Subtitle = strings.Join(sub, " · ")
	if s.TaskID == 0 {
		snap.ModeLabel = execModeLabel(u.App.EffectiveExecMode(s))
	}
	if s.Pinned {
		snap.Chips = append(snap.Chips, headerChipSnap{
			Label: "已置顶", Icon: "pin", Gold: true,
		})
	}
	var meta []string
	if bot != nil {
		if model := u.App.EffectiveModel(bot); model != "" {
			meta = append(meta, model)
		}
		if thinking := u.App.EffectiveThinking(bot); thinking != "" {
			meta = append(meta, "思考 "+thinking)
		}
		meta = append(meta, compactPath(u.App.EffectiveWorkspace(bot)))
	}
	meta = append(meta, messageCount(len(s.Messages)))
	snap.MetaLine = strings.Join(meta, " · ")
	if width < 900 {
		// 窄窗元信息只留条数,不把分段/任务入口挤出画面。
		snap.MetaLine = messageCount(len(s.Messages))
	}
	// 头部:「对话|看板」分段切换+任务(活跃徽标)/产出/
	// 能力直达入口+ ··· 菜单(轮次详情/协作等也在菜单)。
	// 任务/回顾是对话区浮卡。
	snap.ShowBoard = bot != nil
	snap.Narrow = width > 0 && width < sidebarRailBreakpoint
	snap.Tasks = u.taskHeaderAction(s, time.Now())
	snap.Outputs = headerActionSnap{Key: "outputs", Label: "产出",
		Tip: "产出：本会话产出文件与任务工作台"}
	snap.Caps = headerActionSnap{Key: "caps", Label: "能力",
		Tip: "能力：当前机器人可用的技能、工具与插件"}
	// chat.header_action 插件槽在轮次详情弹窗插件动作段,
	// 头部不摆放插件动作(槽常量/兼容不动)。
	snap.Menu = u.conversationMenuItems(s)
	return snap
}

// chatHeaderAction 执行头部动作(点击时按当前会话回查,
// 不拿快照里的旧 id 冒充现状):看板分段与任务入口。
func (u *UI) chatHeaderAction(key string) {
	s := u.App.Current()
	if s == nil {
		return
	}
	switch key {
	case "board":
		if bot := u.botForSession(s); bot != nil {
			u.openBotBoard(bot.ID)
		}
	case "tasks":
		u.openTaskPage()
	case "outputs":
		u.openOutputs()
	case "caps":
		u.openCaps()
	}
}

// conversationMenuItems 折算对话菜单项(与旧 conversationMenu 同项同序)。
func (u *UI) conversationMenuItems(s *app.Session) []menuItemSnap {
	pinLabel, pinIcon := "置顶对话", "pin"
	if s.Pinned {
		pinLabel, pinIcon = "取消置顶", "pin-off"
	}
	items := make([]menuItemSnap, 0, 8)
	if u.App.Busy() {
		items = append(items,
			menuItemSnap{Key: "stop", Label: "停止生成", Icon: "square"},
			menuItemSnap{Key: "div-stop", Divider: true},
		)
	}
	for _, it := range u.sideSessionMenuItems(s) {
		items = append(items, menuItemSnap{
			Key: it.Key, Label: it.Label, Danger: it.Danger,
			Icon: sideMenuIconName(it.Key),
		})
	}
	// 会话面板入口(检查器移除批):轮次详情/产出/能力单层
	// 弹窗,协作有编排时留名单/任务板直达看板。
	items = append(items,
		menuItemSnap{Key: "turn-detail", Label: "轮次详情", Icon: "activity"},
		menuItemSnap{Key: "outputs", Label: "产出文件", Icon: "folder"},
		menuItemSnap{Key: "caps", Label: "能力", Icon: "puzzle"},
	)
	if leaderID := u.sessionLeaderID(s); leaderID != 0 {
		items = append(items,
			menuItemSnap{Key: "collab-roster", Label: "协作名单", Icon: "users"},
			menuItemSnap{Key: "collab-board", Label: "协作任务板", Icon: "checks"},
		)
	}
	items = append(items, menuItemSnap{Key: "div-panels", Divider: true})
	items = append(items,
		menuItemSnap{Key: "pin", Label: pinLabel, Icon: pinIcon},
		menuItemSnap{Key: "rename", Label: "重命名", Icon: "pencil"},
		menuItemSnap{Key: "copy", Label: "复制对话", Icon: "copy"},
		menuItemSnap{Key: "branch", Label: "创建分支", Icon: "branch"},
		menuItemSnap{Key: "div-delete", Divider: true},
		menuItemSnap{Key: "delete", Label: "删除对话", Icon: "trash", Danger: true},
	)
	return items
}

func sideMenuIconName(key string) string {
	switch key {
	case "bring-main":
		return "undo"
	case "promote":
		return "promote"
	case "discard-side":
		return "trash"
	case "new-side":
		return "message-plus"
	}
	return ""
}

// conversationMenuAction 执行对话菜单动作(与旧 conversationMenu 同口径)。
func (u *UI) conversationMenuAction(c *hostui.Context, chosen string) {
	s := u.App.Current()
	if s == nil || c == nil {
		return
	}
	if u.handleSideSessionAction(c, s, chosen) {
		return
	}
	switch chosen {
	case "turn-detail":
		u.openLatestTurnDetail(s)
	case "outputs":
		u.openOutputs()
	case "caps":
		u.openCaps()
	case "collab-roster":
		if leaderID := u.sessionLeaderID(s); leaderID != 0 {
			u.openBoardCollab(leaderID, collabTabRoster)
		}
	case "collab-board":
		if leaderID := u.sessionLeaderID(s); leaderID != 0 {
			u.openBoardCollab(leaderID, collabTabBoard)
		}
	case "stop":
		if u.App.StopTurn() {
			hostui.ShowToast(c, hostui.ToastProps{Title: "已停止生成", Type: hostui.ToastInfo})
		}
	case "pin":
		s.Pinned = !s.Pinned
	case "rename":
		u.renameDraft = s.Title
		u.renameUp = true
	case "copy":
		c.WriteClipboard(u.conversationText(s))
		hostui.ShowToast(c, hostui.ToastProps{Title: "已复制对话", Type: hostui.ToastSuccess})
	case "branch":
		u.branchConversation(c, s)
	case "delete":
		u.deleteID = s.ID
		u.confirmDel = true
	}
}

// botForSession 返回这条对话绑定的机器人。
func (u *UI) botForSession(s *app.Session) *app.Bot {
	if s == nil || s.BotID == 0 {
		return nil
	}
	return u.App.BotByID(s.BotID)
}

// assistantName 是当前对话里回答者的名字。
func (u *UI) assistantName() string {
	if b := u.botForSession(u.App.Current()); b != nil {
		return b.Name
	}
	return "机器人"
}

func messageCount(n int) string {
	switch {
	case n == 0:
		return "暂无消息"
	case n == 1:
		return "1 条消息"
	}
	return strconv.Itoa(n) + " 条消息"
}

func (u *UI) conversationText(s *app.Session) string {
	var b strings.Builder
	for i, m := range s.Messages {
		if i > 0 {
			b.WriteString("\n\n")
		}
		if m.Role == app.RoleUser {
			b.WriteString("**" + u.App.UserName() + "：** ")
		} else {
			name := "机器人"
			if bot := u.botForSession(s); bot != nil {
				name = bot.Name
			}
			b.WriteString("**" + name + "：** ")
		}
		b.WriteString(m.Text)
	}
	return b.String()
}

// branchConversation 从当前会话创建带上下文的新分支；成功后切到分支，原会话不动。
func (u *UI) branchConversation(c *hostui.Context, s *app.Session) {
	ns, err := u.App.BranchSession(s.ID)
	if err != nil {
		hostui.ShowToast(c, hostui.ToastProps{Title: "创建分支失败", Description: err.Error(), Type: hostui.ToastError})
		return
	}
	u.SelectConversation(ns.ID)
	hostui.ShowToast(c, hostui.ToastProps{Title: "已创建分支", Description: ns.Title, Type: hostui.ToastSuccess})
}

// messageRendererProps 折算 message.renderer 的 props:模式投影(批 1)
// 取该轮快照(execMode 为消息发送时模式,旧消息无快照回退会话有效
// 模式;kind 为会话类型;brief 为该轮契约投影,无契约不带键)。
// 插件据此按机器人/AGENT 分流渲染,不解析正文嗅探。
func (u *UI) messageRendererProps(m *app.Message) map[string]any {
	props := map[string]any{
		"messageId": m.ID,
		"role":      roleName(m.Role),
		"review":    m.Review,
	}
	mode := app.NormalizeExecMode(m.ExecMode)
	kind := ""
	if cur := u.App.Current(); cur != nil {
		kind = app.SessionKindOf(cur)
		if mode == "" {
			mode = u.App.EffectiveExecMode(cur)
		}
	}
	props["execMode"] = mode
	props["kind"] = kind
	if brief := app.BriefInfoOf(m.Brief); brief != nil {
		props["brief"] = brief
	}
	return props
}

// roleName 把消息角色折成插件能认的稳定字符串(与 manifest 文案无关)。
func roleName(r app.Role) string {
	if r == app.RoleUser {
		return "user"
	}
	return "assistant"
}

// processSlot 是行首图标槽的边长;悬停时箭头替换图标,位置与宽度都不变。
// processIndent 是行文字所在列,中间段落缩进到这里。
const (
	processSlot   = 14
	processGap    = 6
	processPadX   = 10
	processIndent = processPadX + processSlot + processGap
)

// lastTextPartIndex 返回最后一段非空正文的下标;没有时返回 -1。
func lastTextPartIndex(m *app.Message) int {
	for i := len(m.Parts) - 1; i >= 0; i-- {
		if m.Parts[i].Kind == app.PartText && strings.TrimSpace(m.Parts[i].Text) != "" {
			return i
		}
	}
	return -1
}

// hasCollapsibleProcess 判断有没有可折起的过程:工具卡片、思考段,或最终汇报之前的正文。
func hasCollapsibleProcess(m *app.Message) bool {
	if len(m.Tools) > 0 {
		return true
	}
	final := lastTextPartIndex(m)
	for i, part := range m.Parts {
		if part.Kind == app.PartText && strings.TrimSpace(part.Text) == "" {
			continue
		}
		if i != final {
			return true
		}
	}
	return false
}

// processSummaryLabel 是过程行的文字:结果 + 耗时 + 工具数。
// noTurnOutput 报告这一轮跑了工具却没有最终正文:探索到死/流截断的
// 空收尾不能显示「已完成」,明示本轮无产出。
func noTurnOutput(m *app.Message) bool {
	return !m.Failed && len(m.Tools) > 0 && lastTextPartIndex(m) < 0 &&
		strings.TrimSpace(m.Text) == ""
}

// processSummaryLabel 只供 AGENT 轮次折叠行;机器人轮次
// 对话区无过程行,全量过程在轮次详情弹窗。
func processSummaryLabel(m *app.Message) string {
	label := "已完成"
	if m.Failed {
		label = "已中断"
	} else if noTurnOutput(m) {
		label = "本轮无产出"
	} else if strings.Contains(m.Text, "（已停止生成）") {
		label = "已停止"
	}
	if m.Elapsed > 0 {
		label += " · 用时 " + formatElapsed(m.Elapsed)
	}
	// 批 S 思考耗时占比:思考增量流入时长是下界估计,文案带「约」;
	// 占比高说明这一轮主要烧在思考上,下一轮可考虑降档/拆任务。
	if m.ReasoningElapsed > 0 && m.Elapsed > 0 {
		pct := int(m.ReasoningElapsed * 100 / m.Elapsed)
		if pct > 100 {
			pct = 100
		}
		label += fmt.Sprintf(" · 思考约 %s(%d%%)", formatElapsed(m.ReasoningElapsed), pct)
	}
	if n := len(m.Tools); n > 0 {
		label += fmt.Sprintf(" · %d 个工具", n)
	}
	return label
}

// formatElapsed 把耗时写成「2 分 36 秒」;不足 1 秒时不显示假的 0 秒。
func formatElapsed(d time.Duration) string {
	if d < time.Second {
		return "不到 1 秒"
	}
	secs := int(d / time.Second)
	if secs < 60 {
		return fmt.Sprintf("%d 秒", secs)
	}
	mins, rem := secs/60, secs%60
	if mins < 60 {
		if rem == 0 {
			return fmt.Sprintf("%d 分钟", mins)
		}
		return fmt.Sprintf("%d 分 %d 秒", mins, rem)
	}
	hours, mins := mins/60, mins%60
	if mins == 0 {
		return fmt.Sprintf("%d 小时", hours)
	}
	return fmt.Sprintf("%d 小时 %d 分", hours, mins)
}

// tailReasoning 报告这一轮最后一个可见 part 是不是仍在流入的思考块。
// 那种情况下思考卡片自己带着 spinner,正文尾部不必再放一个。
func tailReasoning(m *app.Message) bool {
	if m == nil || len(m.Parts) == 0 {
		return false
	}
	last := m.Parts[len(m.Parts)-1]
	return last.Kind == app.PartReasoning && strings.TrimSpace(last.Text) != ""
}
