package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/ui/kit"
)

// 对话区是一条固定宽度的列，和 lobe-chat 在大窗口里保持一致。
const (
	conversationWidth = 880
	chatHeaderHeight  = 54
)

// chatPanel 是放对话的卡片，位于侧栏右侧。
func (u *UI) chatPanel(c *mui.Context) {
	// 主会话对话页正在眼前:已汇报条目算真看到,清未读徽标
	// (已汇报不等于已读,在其它整页时不清)。无变化不落盘。
	if cur := u.App.Current(); cur != nil && cur.IsMainSession() {
		u.App.MarkReportedInboxRead(cur.BotID)
	}
	tk := theme.TokensOf(c)
	u.pageFrame(c, tk, func() {
		if u.App.Current() == nil {
			u.welcomePanel(c)
			return
		}
		u.chatHeader(c, tk)
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		// 标题栏铺满整张卡,下面只放消息 + 输入框。能力清单在宽屏是主 Row 的
		// 第三列（由 Root 在同级追加）；普通窗口才以带遮罩侧页覆盖本卡片。
		mui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(mui.Stretch).Children(func() {
			mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				mui.Column(c).Grow(1).Basis(0).MinHeight(0).AlignItems(mui.Center).Children(func() {
					u.transcript(c, tk)
					u.scrollToEndButton(c, tk)
					u.chatTopRightOverlay(c)
					u.workbenchPanel(c, tk)
				})
				u.composerArea(c, tk)
			})
			// 右侧浮层按钮收进 40px 细轨(深色设计稿):发丝分隔线+
			// 中性面板钮+灰图标,宽窗常驻、窄窗不显示(入口回顶栏)。
			if u.chatRailVisible(c) {
				u.chatRail(c, tk)
			}
		})
	})
}

// welcomePanel 是没有任何对话时的空工作台：这里没有预置聊天，只引导添加机器人。
func (u *UI) welcomePanel(c *mui.Context) {
	mui.Column(c).Fill().Center().Padding(design.Space4XL).Children(func() {
		emptyState(c, emptyStateProps{
			Icon:        lucide.Bot(),
			Title:       "还没有对话",
			Description: "添加一个机器人，选择它的工作目录。消息会交给那个工作区里的进程。",
			Action: func() {
				if kit.Button(c, u.createButtonLabel(), action.ButtonProps{Variant: action.Primary}).Clicked() {
					u.openBotDialog()
				}
			},
		})
	})
}

// chatOverlayWidth 是消息区右上角浮动插槽的宽度；展开的插件卡按 100% 填满它，
// 收起的插件只画一枚图标并自己靠右对齐（由贴右的 Right 偏移保证在右缘）。
// chatOverlayTop 让浮窗离标题分隔线留一点呼吸；chatOverlayRight 只留 4 DIP，
// 让右侧浮动插件贴着对话区右边缘停靠，而不是悬在消息中间。
// Attach 之后的 Top/Right 才是相对锚点的偏移；Margin 对这种脱离布局的元素
// 不会增加与边缘的间距。
const (
	chatOverlayWidth       float32 = 288
	chatOverlayTopMargin   float32 = 16
	chatOverlayRightMargin float32 = 8
)

// chatTopRightOverlay 把 chat.overlay.top_right 的插件视图浮在消息区右上角。
// Attach 让它退出布局，不盖出占位、不挤动 transcript 与输入框；任务/回顾/
// 浮窗几张卡按各自的 order 纵向叠放，卡与卡之间留 8 DIP，避免贴成一块。
// 各卡自己在「当前会话无关」时整卡不渲染，宿主不为某张卡判断业务条件。
func (u *UI) chatTopRightOverlay(c *mui.Context) {
	// 浮层默认收起不遮挡消息;顶栏「任务」按钮或右侧细轨展开。
	// 浮卡贴消息区右缘(细轨左侧),不盖细轨按钮。
	if !u.todoOverlayOpen || !u.hasPluginSlot(chatplugins.SlotChatOverlayTopRight) {
		return
	}
	panel := mui.Column(c).Width(chatOverlayWidth).Gap(spaceLG).Shrink(0).
		Attach(mui.AnchorTopRight, mui.AnchorTopRight).
		Top(chatOverlayTopMargin).Right(chatOverlayRightMargin).ZIndex(2)
	panel.Children(func() {
		u.pluginSlot(c, chatplugins.SlotChatOverlayTopRight)
	})
}

// chatHeader 是对话标题栏入口(mui 帧):折算快照推送,
// retained 子树常驻挂载(见 conversation_retained.go)。
func (u *UI) chatHeader(c *mui.Context, tk *theme.Tokens) {
	s := u.App.Current()
	if s == nil {
		return
	}
	br := u.chatHeaderBridge()
	br.muiCtx = c
	br.Push(u.chatHeaderSnapshotOf(c, s), tk)
	mui.Custom(c, "chat-header-retained", func() {
		br.Builds++
		br.view(u)
	}).FillWidth().Shrink(0)
}

// chatHeaderSnapshotOf 把标题栏要读的全部状态折算成快照:
// 模式是强调色纯文字,机器人名与会话类型降为灰字副标题,
// 模型/思考/路径/条数降为标题下一行弱化元信息。
func (u *UI) chatHeaderSnapshotOf(c *mui.Context, s *app.Session) *chatHeaderSnapshot {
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
	// 顶栏纯文字动作:看板/任务进度/技能与对话菜单同排,不再悬浮遮挡。
	// 看板是当前会话机器人的单机器人看板,一步直达,不必绕右键菜单。
	if bot != nil {
		snap.Actions = append(snap.Actions, headerActionSnap{Key: "board", Label: "看板"})
	}
	if s.Todo != nil {
		if done, total := s.Todo.Counts(); total > 0 {
			snap.Actions = append(snap.Actions, headerActionSnap{
				Key: "todo", Label: "任务 " + strconv.Itoa(done) + "/" + strconv.Itoa(total),
			})
		}
	}
	// 工作台只读入口（记忆批 D）：长任务四文件在此查看，
	// 不必去家目录翻；没建工作台的会话不显示。
	if u.App.HasTaskWorkbench(s.BotID, s.ID) {
		snap.Actions = append(snap.Actions, headerActionSnap{Key: "workbench", Label: "工作台"})
	}
	if u.capsAvailable() {
		snap.Actions = append(snap.Actions, headerActionSnap{Key: "skills", Label: "技能"})
	}
	if leaderID := u.sessionLeaderID(s); leaderID != 0 {
		snap.LeaderID = leaderID
		n := len(u.App.BotTaskList(leaderID, "", 0))
		snap.Actions = append(snap.Actions,
			headerActionSnap{Key: "collab", Label: "协作"},
			headerActionSnap{Key: "collab-tasks", Label: "任务 " + strconv.Itoa(n)},
		)
	}
	if u.Plugins != nil {
		snap.PluginSlot = u.Plugins.SlotViewIDs(plugin.SlotChatHeader)
	}
	snap.Menu = u.conversationMenuItems(s)
	// 能力栏开关:宽窗收进右侧细轨,窄窗(无细轨)留顶栏最右。
	snap.CapsToggle = !u.chatRailVisible(c) && u.capsAvailable()
	snap.CapsOpen = u.capsOpen
	return snap
}

// chatHeaderAction 执行顶栏纯文字动作(点击时按当前会话回查,
// 不拿快照里的旧 id 冒充现状)。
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
	case "todo":
		u.todoOverlayOpen = !u.todoOverlayOpen
	case "workbench":
		u.workbenchOpen = !u.workbenchOpen
	case "skills":
		u.capsOpen = true
		u.capsTab = 1
		u.capsDetail = ""
	case "collab":
		if leaderID := u.sessionLeaderID(s); leaderID != 0 {
			u.openCollabPage(leaderID, collabTabRoster)
		}
	case "collab-tasks":
		if leaderID := u.sessionLeaderID(s); leaderID != 0 {
			u.openCollabPage(leaderID, collabTabBoard)
		}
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
func (u *UI) conversationMenuAction(c *mui.Context, chosen string) {
	s := u.App.Current()
	if s == nil || c == nil {
		return
	}
	if u.handleSideSessionAction(c, s, chosen) {
		return
	}
	switch chosen {
	case "stop":
		if u.App.StopTurn() {
			feedback.ShowToast(c, feedback.ToastProps{Title: "已停止生成", Type: feedback.ToastInfo})
		}
	case "pin":
		s.Pinned = !s.Pinned
	case "rename":
		u.renameDraft = s.Title
		u.renameUp = true
	case "copy":
		c.WriteClipboard(u.conversationText(s))
		feedback.ShowToast(c, feedback.ToastProps{Title: "已复制对话", Type: feedback.ToastSuccess})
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
func (u *UI) branchConversation(c *mui.Context, s *app.Session) {
	ns, err := u.App.BranchSession(s.ID)
	if err != nil {
		feedback.ShowToast(c, feedback.ToastProps{Title: "创建分支失败", Description: err.Error(), Type: feedback.ToastError})
		return
	}
	u.SelectConversation(ns.ID)
	feedback.ShowToast(c, feedback.ToastProps{Title: "已创建分支", Description: ns.Title, Type: feedback.ToastSuccess})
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

// scrollToEndButton 是消息区底部中央的浮动按钮:列表不在末尾时出现,点击回到底部。
// 它挂消息区底部(Attach 不进布局),所以不会挤动消息与输入框;位置在输入框正上方。
func (u *UI) scrollToEndButton(c *mui.Context, tk *theme.Tokens) {
	if !u.scrollAway {
		return
	}
	const size float32 = 32
	b := mui.ButtonBase(c).Label("回到底部").Size(size, size).Radius(size / 2).Center().Cursor(mui.CursorPointer)
	bg := tk.BgElevated
	if b.Hovered() {
		bg = tk.PrimaryBg
	}
	b.Background(bg).Border(1, tk.BorderSecondary)
	b.Children(func() {
		mui.Icon(c, lucide.ChevronDown()).FontSize(15).TextColor(tk.TextSecondary)
	})
	if b.Clicked() {
		u.transcriptBridge().scroll.ScrollTo(0, math.MaxFloat32, mygoui.Smooth)
		u.scrollAway = false
	}
	// 它贴在消息区底部中央,位于输入框正上方,不占消息布局。
	b.Attach(mui.AnchorBottom, mui.AnchorBottom).Margin(0, 0, space10, 0)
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

func processSummaryLabel(m *app.Message) string {
	if app.NormalizeExecMode(m.ExecMode) == app.ExecModeRobot && m.Report != nil {
		// 用时只在汇报头写一份,过程行不再双写,只报工具数。
		label := "查看过程"
		if n := len(m.Tools); n > 0 {
			label += fmt.Sprintf(" · %d 个工具", n)
		}
		return label
	}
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
