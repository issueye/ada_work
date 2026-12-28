package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/display"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/layout"
	"ada_chat/internal/lobe/markdown"
	"ada_chat/internal/lobe/overlay"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"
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

func (u *UI) transcript(c *mui.Context, tk *theme.Tokens) {
	s := u.App.Current()
	if s == nil {
		return
	}
	u.resetListIfSwitched()
	msgs := s.Messages
	// 摘要压缩完成:卡从末尾移到顶部、列表骤短,滚到摘要处;
	// 不处理的话滚动偏移还停在旧位置,消息区空白一片。
	for _, m := range msgs {
		if m.Compact != nil && m.Compact.State == app.CompactRunning {
			u.compactWatchID = m.ID
		}
	}
	if u.compactWatchID != 0 && len(msgs) > 0 && msgs[0].ID == u.compactWatchID &&
		msgs[0].Compact != nil && msgs[0].Compact.State == app.CompactDone {
		u.compactWatchID = 0
		u.chatList.ScrollTo(0, mui.Start)
	}
	u.chatList.Key = func(i int) any { return msgs[i].ID }
	u.chatList.Label = func(i int) string {
		name := u.assistantName()
		if msgs[i].Role == app.RoleUser {
			name = u.App.UserName()
		}
		label := name + ": " + app.Clip(msgs[i].Text, 80)
		if n := len(msgs[i].Tools); n > 0 {
			label = name + "（" + strconv.Itoa(n) + " 个工具）：" + app.Clip(msgs[i].Text, 80)
		}
		return label
	}
	u.chatList.FollowEnd = true
	u.chatList.FollowAnimation = &mui.Smooth
	view := messageView{UserName: u.App.UserName(), AssistantName: u.assistantName()}

	list := mui.List(c, &u.chatList, len(msgs), func(i int) {
		u.messageRow(c, tk, msgs[i], view)
	}).Grow(1).Basis(0).Width(conversationWidth).MaxWidthPercent(100).
		Padding(space2XL, space3XL, spaceLG, space3XL).Gap(spaceSM)
	if len(msgs) == 0 {
		list.Justify(mui.Center).Children(func() { u.emptyChat(c) })
	} else {
		list.Justify(mui.End)
	}
	// 列表行可能要求边构建边改动列表：先记下来，等列表建完再执行。
	if fn := u.pending; fn != nil {
		u.pending = nil
		fn()
	}
	// 「回到底部」只在列表被滚离末尾时出现；AtEnd 读的是上一帧的布局结果。
	u.scrollAway = len(msgs) > 0 && !u.chatList.AtEnd()
	// 消息级插件实例按可见消息挂载,滚出视口随 retained 子树回收。
}

// messageFooter 把消息级插件槽位(message.renderer)画在这一条助手消息下面。
//
// props 是这条消息自己的数据:插件按 key 拿到独立实例,不必向宿主查「当前是哪条」。
// 只传稳定字段(id / 角色 / 回顾结果 / 模式投影):正文每帧都在变,传进来会让实例每帧重建。
func (u *UI) messageFooter(c *mui.Context, m *app.Message) {
	if u.Plugins == nil || m.Streaming || !u.hasPluginSlot(plugin.SlotMessageRenderer) {
		return
	}
	u.Plugins.DrawMessage(c, plugin.SlotMessageRenderer, strconv.Itoa(m.ID), u.messageRendererProps(m))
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
		u.chatList.ScrollToEnd()
		u.scrollAway = false
	}
	// 它贴在消息区底部中央,位于输入框正上方,不占消息布局。
	b.Attach(mui.AnchorBottom, mui.AnchorBottom).Margin(0, 0, space10, 0)
}

func (u *UI) emptyChat(c *mui.Context) {
	bot := u.botForSession(u.App.Current())
	title, desc := "开始一次对话", "消息会交给这个工作目录里的机器人进程。"
	if s := u.App.Current(); s != nil && s.IsSideSession() {
		title = "旁聊"
		desc = "支线对话:不带主会话上下文,不动主线 plan;结论可带回主会话,也可转正或丢弃。"
	} else if bot != nil {
		title = "和 " + bot.Name + " 对话"
		ws := u.App.EffectiveWorkspace(bot)
		desc = "它运行在 " + ws + "，第一句话会发到那个进程。"
	}
	emptyState(c, emptyStateProps{
		Icon:        lucide.MessageSquare(),
		Title:       title,
		Description: desc,
	})
}

func (u *UI) messageRow(c *mui.Context, tk *theme.Tokens, m *app.Message, view messageView) {
	if m.Role == app.RoleUser {
		u.userMessage(c, tk, m, view)
		return
	}
	u.assistantMessage(c, tk, m, view)
}

func (u *UI) userMessage(c *mui.Context, tk *theme.Tokens, m *app.Message, view messageView) {
	mui.Row(c).Justify(mui.End).PaddingY(space10).Children(func() {
		mui.Column(c).MaxWidthPercent(80).Gap(spaceSM).AlignItems(mui.End).Children(func() {
			u.userImages(c, tk, m.Images)
			if strings.TrimSpace(m.Text) != "" {
				b := layout.Block(c, layout.BlockProps{Variant: layout.BlockFilled}).Padding(space10, 14).Radius(6)
				// 去 AI 味:用户气泡一档浅灰,无描边无阴影。
				bg, _ := design.UserBubbleSurface(tk)
				b.Background(bg)
				b.Children(func() {
					mui.Text(c, m.Text).FontSize(14).LineHeight(1.5).TextColor(tk.Text)
				})
			}
			mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
				kit.Text(c, app.RelativeTime(c.Now(), m.At)+" · "+view.userName(u), display.TextProps{
					Type: display.TextSecondary, FontSize: fontCaption,
				})
				u.userMessageCopy(c, tk, m)
			})
		})
	})
}

// userMessageCopy 是用户消息旁的小复制按钮。助手消息的复制在 messageActions 里，
// 用户气泡原本只有正文与时间，发出的内容无法再次复制；用同样的剪贴板入口补上。
func (u *UI) userMessageCopy(c *mui.Context, tk *theme.Tokens, m *app.Message) {
	if strings.TrimSpace(m.Text) == "" {
		return
	}
	b := mui.ButtonBase(c).Label("复制消息").Size(22, 22).Center().Radius(tk.BorderRadiusSM).
		Cursor(mui.CursorPointer)
	if b.Hovered() {
		b.Background(tk.PrimaryFillQuaternary)
	}
	b.Children(func() {
		mui.Icon(c, lucide.Copy()).FontSize(12).TextColor(tk.TextTertiary)
	})
	kit.Tooltip(c, b, "复制消息", overlay.TooltipProps{})
	if b.Clicked() {
		c.WriteClipboard(m.Text)
		feedback.ShowToast(c, feedback.ToastProps{Title: "已复制到剪贴板", Type: feedback.ToastSuccess})
	}
}

func (u *UI) assistantMessage(c *mui.Context, tk *theme.Tokens, m *app.Message, view messageView) {
	bot := u.botForSession(u.App.Current())
	name := view.assistantName(u)
	mui.Row(c).Gap(spaceXL).AlignItems(mui.Start).PaddingY(space10).Children(func() {
		mui.Box(c).PaddingY(spaceSM).Shrink(0).Children(func() {
			if bot != nil && !view.ReadOnly {
				botAvatar(c, bot.Icon, bot.Color, 30)
				return
			}
			fallbackBotAvatar(c, tk, 30)
		})
		mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(spaceMD).Children(func() {
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
				kit.Text(c, name, display.TextProps{FontSize: 13, Strong: true})
				kit.Text(c, app.RelativeTime(c.Now(), m.At), display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
				if m.Streaming {
					label := view.streamingLabel()
					if m.Retry != nil {
						label = "正在重试"
					}
					kit.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: fontCaption, Shiny: true})
				}
			})
			if m.Compact != nil {
				// 摘要卡自带状态/原文/撤销,不走机器人汇报与过程折叠。
				u.compactCard(c, tk, u.App.Current(), m)
			} else if !view.ReadOnly && u.robotTurn(u.App.Current(), m) {
				u.robotAssistant(c, tk, u.App.Current(), m, view)
			} else if len(m.Parts) > 0 || len(m.Tools) > 0 {
				// 一轮结束后把过程(思考/工具/中间文字)折成一行,只留最终汇报;
				// 运行中或用户手动展开时,过程按原顺序展开在最终汇报之前。
				if !m.Streaming && !view.ReadOnly && hasCollapsibleProcess(m) {
					u.processSummary(c, tk, m)
					if u.processOpen[m.ID] {
						u.processBody(c, tk, m, view)
					}
					u.finalText(c, m)
				} else {
					u.messageBody(c, tk, m, view)
				}
			}
			// AGENT 轻核对（批 D）：异常时一条折叠核对行，
			// 正常静默；机器人轮次走汇报不在此重复。
			if !view.ReadOnly {
				u.agentCheckFold(c, tk, u.App.Current(), m)
			}
			// 统一继续（批 D）：ContinuePlan 选层后一个主按钮+
			// 副文案明示语义（断点恢复/继续未完成/续派/降级）。
			if !view.ReadOnly {
				u.continueBanner(c, tk, u.App.Current(), m)
			}
			// 重试状态放在内容之后:这一轮没有结束,不显示失败,也不触发上游唤醒。
			if m.Retry != nil {
				u.retryStatus(c, m.Retry)
			}
			u.messageFooter(c, m)
			if !m.Streaming && !view.ReadOnly && m.Compact == nil {
				u.messageActions(c, m)
			}
		})
	})
}

// messageBody 按真实顺序画一轮的全部内容:文字、思考、工具卡片与尾部 loading。
// 运行中、或用户把折起的过程展开后走这里。
func (u *UI) messageBody(c *mui.Context, tk *theme.Tokens, m *app.Message, view messageView) {
	if len(m.Parts) > 0 {
		// 按真实顺序渲染：模型可能先写一句话，再调用工具，工具之后再继续写。
		mui.Column(c).Gap(spaceMD).Children(func() {
			for i, part := range m.Parts {
				switch part.Kind {
				case app.PartTool:
					if call := toolByID(m, part.ToolID); call != nil {
						u.toolCard(c, tk, m, call, view.ReadOnly)
					}
				case app.PartContext:
					u.contextInjectionRow(c, tk, m, i, &m.Parts[i])
				case app.PartText:
					if strings.TrimSpace(part.Text) == "" {
						continue
					}
					// 只有最后一段文本还在流入时做打字动画；被工具打断的那段已经定型。
					animated := m.Streaming && i == len(m.Parts)-1
					markdownView(c, part.Text, markdown.MarkdownProps{
						Variant:  markdown.Chat,
						Animated: animated,
					})
				case app.PartReasoning:
					if strings.TrimSpace(part.Text) == "" {
						continue
					}
					u.reasoningCard(c, tk, m, i, &m.Parts[i], m.Streaming && i == len(m.Parts)-1)
				}
			}
			// 正文、工具都画完后,如果这一轮还在跑,补一个尾部的 loading:
			// 模型在写下一段、或工具在长时间执行时,界面必须有「还在动」的信号。
			// 最后一段是仍在流入的思考块时跳过——思考卡片自己已经有 spinner。
			// 正在自动重试时只画重试行,避免同时出现两个 spinner。
			if m.Streaming && m.Retry == nil && !tailReasoning(m) {
				mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
					kit.Spin(c, feedback.SpinProps{CustomSize: 12}, nil).AlignSelf(mui.Center)
					kit.Text(c, "生成中", display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
				})
			}
		})
		return
	}
	if len(m.Tools) > 0 {
		mui.Column(c).Gap(spaceLG).Children(func() {
			for _, call := range m.Tools {
				u.toolCard(c, tk, m, call, view.ReadOnly)
			}
		})
	}
	switch {
	case m.Text == "" && m.Streaming && len(m.Tools) == 0:
		kit.Spin(c, feedback.SpinProps{Size: theme.Small}, nil)
	case m.Text != "":
		markdownView(c, m.Text, markdown.MarkdownProps{
			Variant:  markdown.Chat,
			Animated: m.Streaming,
		})
	}
}

// collapsedBody 是过程折起后留下的内容:只画最终汇报(最后一段非空正文)。
func (u *UI) collapsedBody(c *mui.Context, m *app.Message) {
	if idx := lastTextPartIndex(m); idx >= 0 {
		markdownView(c, m.Parts[idx].Text, markdown.MarkdownProps{Variant: markdown.Chat})
		return
	}
	if len(m.Parts) == 0 && strings.TrimSpace(m.Text) != "" {
		markdownView(c, m.Text, markdown.MarkdownProps{Variant: markdown.Chat})
	}
}

// finalText 画最终汇报:最后一段非空正文;没有 Parts 的旧数据退回 m.Text。
func (u *UI) finalText(c *mui.Context, m *app.Message) {
	if idx := lastTextPartIndex(m); idx >= 0 {
		markdownView(c, m.Parts[idx].Text, markdown.MarkdownProps{Variant: markdown.Chat})
		return
	}
	if len(m.Parts) == 0 && strings.TrimSpace(m.Text) != "" {
		markdownView(c, m.Text, markdown.MarkdownProps{Variant: markdown.Chat})
	}
}

// processSlot 是行首图标槽的边长;悬停时箭头替换图标,位置与宽度都不变。
// processIndent 是行文字所在列,中间段落缩进到这里。
const (
	processSlot   = 14
	processGap    = 6
	processPadX   = 10
	processIndent = processPadX + processSlot + processGap
)

// processBody 展开一轮的过程:工具、思考与中间文字;最终汇报由 finalText 单独画。
func (u *UI) processBody(c *mui.Context, tk *theme.Tokens, m *app.Message, view messageView) {
	final := lastTextPartIndex(m)
	if len(m.Parts) == 0 {
		mui.Column(c).Gap(spaceLG).Children(func() {
			for _, call := range m.Tools {
				u.toolCard(c, tk, m, call, view.ReadOnly)
			}
		})
		return
	}
	mui.Column(c).Gap(spaceMD).Children(func() {
		for i, part := range m.Parts {
			if i == final {
				continue
			}
			switch part.Kind {
			case app.PartTool:
				if call := toolByID(m, part.ToolID); call != nil {
					u.toolCard(c, tk, m, call, view.ReadOnly)
				}
			case app.PartContext:
				u.contextInjectionRow(c, tk, m, i, &m.Parts[i])
			case app.PartText:
				if strings.TrimSpace(part.Text) == "" {
					continue
				}
				mui.Box(c).Padding(0, 0, 0, processIndent).Children(func() {
					markdownView(c, part.Text, markdown.MarkdownProps{Variant: markdown.Chat})
				})
			case app.PartReasoning:
				if strings.TrimSpace(part.Text) == "" {
					continue
				}
				u.reasoningCard(c, tk, m, i, &m.Parts[i], false)
			}
		}
	})
}

// contextInjectionRow 是「上下文注入 · 来源」的过程行，和工具/思考行并列：
// 同样的行首缩进、固定图标槽与悬停高亮，点开看插进这一轮的实际内容（Part.Detail）。
func (u *UI) contextInjectionRow(c *mui.Context, tk *theme.Tokens, m *app.Message, index int, part *app.Part) {
	label := strings.TrimSpace(part.Text)
	if label == "" {
		label = "用户上下文"
	}
	body := strings.TrimSpace(part.Detail)
	if body == "" {
		// 旧状态里没存正文：至少把标签展开给用户，别点了什么都没有。
		body = label
	}
	p := mui.CollapsibleBase(c.Key("context:"+strconv.Itoa(m.ID)+":"+strconv.Itoa(index)), &part.Open)
	tr := p.Trigger.Label("上下文注入 · "+label).Row().FillWidth().Padding(spaceXS, processPadX).
		Gap(processGap).AlignItems(mui.Center).Cursor(mui.CursorPointer).Unselectable()
	hovered := tr.Hovered()
	if hovered {
		tr.Background(tk.PrimaryFillQuaternary).Radius(tk.BorderRadiusSM)
	}
	tr.Children(func() {
		rowIcon(c, tk, lucide.MessageSquare(), tk.TextTertiary, part.Open, hovered)
		mui.Text(c, "上下文注入").FontSize(fontCaption).FontWeight(500).TextColor(tk.TextTertiary).AlignSelf(mui.Center)
		mui.Text(c, "· "+label).FontSize(fontCaption).TextColor(tk.TextTertiary).AlignSelf(mui.Center).
			SingleLine().Grow(1).Basis(0).MinWidth(0)
	})
	p.Panel(func() {
		card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined}).FillWidth()
		card.Background(tk.PrimaryFillQuaternary)
		card.Children(func() {
			// 插入的可能是整段说明/文档，限高并在卡片内部滚动，别把对话顶穿。
			mui.Scroll(c).MaxHeight(320).MaxWidthPercent(100).Children(func() {
				mui.Column(c).Padding(spaceLG, space10, space10, space10).Gap(spaceMD).Children(func() {
					mui.Text(c, "插入内容").FontSize(fontCaption).FontWeight(600).TextColor(tk.TextTertiary)
					markdownView(c, body, markdown.MarkdownProps{Variant: markdown.Chat, FontSize: 12})
				})
			})
		})
	})
}

// rowIcon 是行首的图标槽:平时显示工具/状态图标,悬停时原位置换成折叠箭头。
// 槽位固定大小,图标与箭头互换不会推挤文字。
func rowIcon(c *mui.Context, tk *theme.Tokens, icon *mui.SVG, color mui.Color, open, hovered bool) {
	slot := mui.Row(c).Size(processSlot, processSlot).Shrink(0).Center()
	slot.Children(func() {
		if hovered {
			arrow := lucide.ChevronRight()
			if open {
				arrow = lucide.ChevronDown()
			}
			mui.Icon(c, arrow).FontSize(12).TextColor(tk.TextTertiary)
			return
		}
		mui.Icon(c, icon).FontSize(13).TextColor(color)
	})
}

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

// processSummary 是折起过程后的那一行:结果、耗时、工具数;点开才看过程。
// 默认收起,只留最终汇报,和 DSH 的「已完成,用时 …」一致。
func (u *UI) processSummary(c *mui.Context, tk *theme.Tokens, m *app.Message) {
	label := processSummaryLabel(m)
	tone := tk.TextSecondary
	icon := lucide.CheckCircle2()
	if noTurnOutput(m) && m.Report == nil {
		tone, icon = tk.Warning, lucide.CircleAlert()
	}
	if m.Failed {
		tone, icon = tk.Error, lucide.CircleAlert()
	} else if strings.Contains(m.Text, "（已停止生成）") {
		icon = lucide.CircleX()
	}
	row := mui.ButtonBase(c).Label(label).Row().FillWidth().Padding(spaceXS, processPadX).Gap(processGap).
		AlignItems(mui.Center).Cursor(mui.CursorPointer).Unselectable()
	hovered := row.Hovered()
	if hovered {
		row.Background(design.HoverSurface(tk)).Radius(6)
	}
	open := u.processOpen[m.ID]
	row.Children(func() {
		// 悬停时状态图标原地换成展开/收起箭头。
		rowIcon(c, tk, icon, tone, open, hovered)
		mui.Text(c, label).FontSize(fontCaption).FontWeight(500).TextColor(tone).AlignSelf(mui.Center)
		mui.Spacer(c)
	})
	if row.Clicked() {
		if u.processOpen == nil {
			u.processOpen = map[int]bool{}
		}
		u.processOpen[m.ID] = !u.processOpen[m.ID]
	}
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

// retryStatus 显示「连接中断，正在重试(N/M)」:这一轮还没判失败,只是传输层在重发。
// 它替代「生成中」行,让用户看到进展,也让等待结果的其它机器人继续等。
func (u *UI) retryStatus(c *mui.Context, r *app.RetryState) {
	if r == nil {
		return
	}
	label := fmt.Sprintf("连接中断，正在重试（%d/%d）", r.Attempt, r.Max)
	if reason := strings.TrimSpace(r.Reason); reason != "" {
		label += " · " + app.Clip(reason, 60)
	}
	mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		kit.Spin(c, feedback.SpinProps{CustomSize: 12}, nil).AlignSelf(mui.Center)
		kit.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: fontCaption, Rows: 1})
	})
}

// reasoningCard 显示模型这一段思考内容：默认展开，用户也可以收起；思考流式进行时带 spinner。
//
// 它是「过程」而不是「结论」:不套外框、不用填充底色,只用低对比度的一行标题与正文,
// 让报告(正文 markdown)始终是视觉重点。
func (u *UI) reasoningCard(c *mui.Context, tk *theme.Tokens, m *app.Message, index int, part *app.Part, streaming bool) {
	p := mui.CollapsibleBase(c.Key("reasoning:"+strconv.Itoa(m.ID)+":"+strconv.Itoa(index)), &part.Open)
	tr := p.Trigger.Label("思考过程").Row().FillWidth().Padding(spaceXS, processPadX).Gap(processGap).AlignItems(mui.Center).
		Cursor(mui.CursorPointer).Unselectable()
	hovered := tr.Hovered()
	if hovered {
		tr.Background(tk.PrimaryFillQuaternary).Radius(tk.BorderRadiusSM)
	}
	tr.Children(func() {
		rowIcon(c, tk, lucide.Brain(), tk.TextTertiary, part.Open, hovered)
		mui.Text(c, "思考过程").FontSize(fontCaption).FontWeight(500).TextColor(tk.TextTertiary).AlignSelf(mui.Center)
		if streaming {
			// Spin 自带 AlignSelf(Start);在居中行里要改回 Center，否则会比文字高一截。
			kit.Spin(c, feedback.SpinProps{CustomSize: 10}, nil).AlignSelf(mui.Center)
		}
		mui.Spacer(c)
	})
	p.Panel(func() {
		// 展开后的思考正文是卡片;收起时只留一行低对比度标题。
		card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined}).FillWidth()
		card.Background(tk.PrimaryFillQuaternary)
		card.Children(func() {
			mui.Column(c).Padding(spaceLG, space10, space10, space10).Opacity(0.85).Children(func() {
				renderMarkdown(c, part.Text, markdown.MarkdownProps{
					Variant:  markdown.Chat,
					FontSize: 12,
					Animated: streaming,
				})
			})
		})
	})
}

func (u *UI) messageActions(c *mui.Context, m *app.Message) {
	s := u.App.Current()
	if s == nil {
		return
	}
	chosen := ""
	mui.Row(c).Gap(design.SpaceXS).AlignItems(mui.Center).Children(func() {
		if kit.ActionIcon(c, lucide.Copy(), action.ActionIconProps{Size: theme.Small, Title: "复制回复"}).Clicked() {
			chosen = "copy"
		}
		if kit.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{Size: theme.Small, Title: "重新生成"}).Clicked() {
			chosen = "regenerate"
		}
		more := kit.ActionIcon(c, lucide.Ellipsis(), action.ActionIconProps{Size: theme.Small, Title: "更多操作"})
		if pick := kit.MenuButton(c, more, []overlay.MenuItem{{Key: "delete", Label: "删除消息"}}); pick != "" {
			chosen = pick
		}
	})
	switch chosen {
	case "copy":
		c.WriteClipboard(m.Text)
		feedback.ShowToast(c, feedback.ToastProps{Title: "已复制到剪贴板", Type: feedback.ToastSuccess})
	case "regenerate", "delete":
		// 列表正在构建：等它建完再改。
		u.pending = func() {
			if chosen == "regenerate" {
				u.App.Regenerate(s)
				return
			}
			u.App.DeleteMessage(s, m.ID)
			feedback.ShowToast(c, feedback.ToastProps{Title: "消息已删除", Type: feedback.ToastInfo})
		}
	}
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
