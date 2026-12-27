package ui

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/display"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/field"
	"ada_chat/internal/lobe/overlay"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	components "ada_chat/internal/onevra"
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	chatplugins "ada_chat/internal/plugins"
	"ada_chat/internal/ui/kit"
)

// botGlyph is one icon choice; its color tints the avatar and the process
// status, so bots stay distinguishable without a color picker.
type botGlyph struct {
	key, label, color string
	svg               func() *mui.SVG
}

var botGlyphs = []botGlyph{
	{"bot", "机器人", "#7858f9", lucide.Bot},
	{"sparkles", "灵感", "#eb2f96", lucide.Sparkles},
	{"brain", "思考", "#1677ff", lucide.Brain},
	{"code", "代码", "#13c2c2", lucide.Code},
	{"palette", "设计", "#faad14", lucide.Palette},
	{"book", "知识", "#52c41a", lucide.BookOpen},
	{"rocket", "上手", "#f88c13", lucide.Rocket},
	{"wrench", "工具", "#383838", lucide.Wrench},
}

// botAccentThemes 给机器人身份色一套明/暗变体。
//
// 同一个饱和色不能同时服务两种背景:亮青/亮黄/亮绿在浅色下只有 1.7–2.0:1,
// 近黑灰在暗色下只有 1.7:1。旧值作为持久化数据继续保留,渲染时按当前主题取变体。
var botAccentThemes = func() map[string][2]string {
	pairs := []struct{ base, light, dark string }{
		{"#7858f9", "#6941C6", "#A48AFB"}, // 紫
		{"#eb2f96", "#C11574", "#F670C7"}, // 粉
		{"#1677ff", "#175CD3", "#53B1FD"}, // 蓝
		{"#13c2c2", "#0E7090", "#67E3F9"}, // 青
		{"#faad14", "#B54708", "#FEC84B"}, // 黄
		{"#52c41a", "#067647", "#85E89D"}, // 绿
		{"#f88c13", "#B93815", "#FDB022"}, // 橙
		{"#383838", "#475467", "#98A2B3"}, // 灰
	}
	m := make(map[string][2]string, len(pairs)*3)
	for _, p := range pairs {
		t := [2]string{p.light, p.dark}
		m[p.base], m[p.light], m[p.dark] = t, t, t
	}
	return m
}()

// botAccentColor 返回该机器人色在当前主题下的可读变体;未登记的自定义色原样使用。
func botAccentColor(tk *theme.Tokens, color string) mui.Color {
	if color == "" {
		color = botGlyphs[0].color
	}
	if pair, ok := botAccentThemes[strings.ToLower(color)]; ok {
		if tk.Dark {
			return mui.Hex(pair[1])
		}
		return mui.Hex(pair[0])
	}
	return mui.Hex(color)
}

func botGlyphSVG(key string) *mui.SVG {
	for _, g := range botGlyphs {
		if g.key == key {
			return g.svg()
		}
	}
	return lucide.Bot()
}

func botGlyphColor(key string) string {
	for _, g := range botGlyphs {
		if g.key == key {
			return g.color
		}
	}
	return botGlyphs[0].color
}

// compactPath 让侧栏的机器人行只显示最后两级目录；完整路径在提示里。
func compactPath(path string) string {
	path = strings.TrimRight(path, `/\`)
	base := filepath.Base(path)
	parent := filepath.Base(filepath.Dir(path))
	if parent == "" || parent == "." || parent == string(filepath.Separator) {
		return base
	}
	return parent + string(filepath.Separator) + base
}

// tintedBotAvatar 画细线图标,无色块底衬；机器人头像与无绑定
// 会话的占位头像共用它，保证尺寸、圆角和图标比例完全相同。
func tintedBotAvatar(c *mui.Context, icon *mui.SVG, accent, glyph mui.Color, size float32) {
	_ = accent
	mui.Row(c).Size(size, size).Shrink(0).Center().Children(func() {
		mui.Icon(c, icon).FontSize(size * 0.72).TextColor(glyph)
	})
}

// botAvatar 用机器人自选图标的身份色画头像，侧栏的行、对话与任务板共用它。
func botAvatar(c *mui.Context, icon, color string, size float32) {
	identity := botAccentColor(theme.TokensOf(c), color)
	tintedBotAvatar(c, botGlyphSVG(icon), identity, identity, size)
}

// fallbackBotAvatar 是会话尚未绑定机器人或只读查看时的占位头像:灰色线稿。
func fallbackBotAvatar(c *mui.Context, tk *theme.Tokens, size float32) {
	tintedBotAvatar(c, lucide.Bot(), tk.TextSecondary, tk.TextSecondary, size)
}

// botSection 列出全部机器人(平铺,一机器人一行):成员被多个 leader
// 引用也不会在侧栏重复出现,名单关系在各 leader 的协作页里看。
func (u *UI) botSection(c *mui.Context) {
	tk := theme.TokensOf(c)
	if len(u.App.Bots) == 0 || strings.TrimSpace(u.query) != "" {
		return
	}
	active := 0
	if s := u.App.Current(); s != nil {
		active = s.BotID
	}
	mui.Column(c).Gap(spaceXS).Children(func() {
		u.sectionLabel(c, tk, "机器人", true)
		for _, b := range u.App.Bots {
			if b == nil {
				continue
			}
			u.botRow(c, tk, b, active == b.ID)
			u.botSessions(c, tk, b)
		}
		u.orphanSessions(c, tk)
	})
}

// sectionLabel 是侧栏的分组小标题。
// collapse=true 时把全局「全部收起」贴在标题行右侧。
func (u *UI) sectionLabel(c *mui.Context, tk *theme.Tokens, label string, collapse bool) {
	mui.Row(c).FillWidth().Padding(space10, spaceLG, spaceXS, spaceLG).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		mui.Text(c, label).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		if collapse {
			mui.Spacer(c)
			mui.Text(c, strconv.Itoa(len(u.App.Bots))).FontSize(11).
				TextColor(tk.TextQuaternary).SingleLine().Shrink(0)
			u.sidebarIconButton(c, tk, lucide.ListCollapse(), "全部收起", false, u.collapseAllSidebar)
		}
	})
}

// botSessions 把机器人下的会话按主会话/旁聊/任务/归档分组缩进展示:
// 主会话永远露头(主线),旁聊默认露最近 3 条,其余展开行承载。
// 任务会话也挂在执行成员下面(只读),不列出来只能从任务板反查。
func (u *UI) botSessions(c *mui.Context, tk *theme.Tokens, b *app.Bot) {
	if u.botCollapsed[b.ID] {
		return
	}
	var main, side, task, archived []*app.Session
	for _, s := range u.App.Sessions {
		if s.BotID != b.ID {
			continue
		}
		switch {
		case s.Archived:
			archived = append(archived, s)
		case s.TaskID != 0:
			task = append(task, s)
		case s.IsMainSession():
			main = append(main, s)
		default:
			side = append(side, s)
		}
	}
	if len(main)+len(side)+len(task)+len(archived) == 0 {
		return
	}
	active := ""
	if s := u.App.Current(); s != nil {
		active = keyOf(s.ID)
	}
	groups := []sessionGroup{{label: "主会话", items: main}}
	const collapsed = 3
	visibleSide, hidden := side, 0
	if !u.botExpanded[b.ID] && len(side) > collapsed {
		visibleSide = side[:collapsed]
		hidden = len(side) - collapsed
	}
	groups = append(groups,
		sessionGroup{label: "旁聊", items: visibleSide},
		sessionGroup{label: "任务", items: task},
		sessionGroup{label: "归档", items: archived},
	)
	// 引导线:机器人行图标中心下方一条发丝竖线贯穿主会话/旁聊分组,
	// 会话靠缩进+字重分层,不套卡片。线位 = 内容边距(4)+行内边距(8)
	// +图标半径(10)-内容列起点(4) ≈ 18。
	mui.Column(c).AlignSelf(mui.Stretch).Children(func() {
		mui.Box(c).Absolute().Left(18).Top(2).Bottom(2).Width(1).
			Background(tk.BorderSecondary)
		u.sessionGroupsBlock(c, tk, groups, sessionIndent, active)
		if hidden > 0 {
			u.botSessionToggle(c, tk, b.ID, hidden, false)
		} else if u.botExpanded[b.ID] && len(side) > collapsed {
			u.botSessionToggle(c, tk, b.ID, 0, true)
		}
	})
}

// botSessionToggle 是机器人下的「展开其余 N 个会话 / 收起会话」小行。
func (u *UI) botSessionToggle(c *mui.Context, tk *theme.Tokens, botID, hidden int, expanded bool) {
	label := "收起会话"
	if !expanded {
		label = fmt.Sprintf("展开其余 %d 个会话", hidden)
	}
	b := mui.ButtonBase(c).Label(label).Row().Gap(spaceSM).AlignItems(mui.Center).
		Justify(mui.Start).Padding(spaceSM, spaceLG, spaceSM, 8+sessionIndent).Radius(tk.BorderRadiusSM).
		Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
	if b.Hovered() {
		b.Background(tk.PrimaryFillQuaternary)
	}
	b.Children(func() {
		kit.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
	})
	if b.Clicked() {
		u.botExpanded[botID] = !u.botExpanded[botID]
	}
}

// sessionIndent 是会话行相对机器人行再缩进的宽度;机器人行本身缩进多少另算。
const sessionIndent = 30

// orphanSessions 兜底:机器人已经被删除,但会话还留着;放在机器人列表末尾。
func (u *UI) orphanSessions(c *mui.Context, tk *theme.Tokens) {
	var items []*app.Session
	for _, s := range u.App.Sessions {
		if s.BotID == 0 || u.App.BotByID(s.BotID) == nil {
			items = append(items, s)
		}
	}
	if len(items) == 0 {
		return
	}
	active := ""
	if s := u.App.Current(); s != nil {
		active = keyOf(s.ID)
	}
	u.sessionGroupsBlock(c, tk, groupSessions(items, "", c.Now()), 0, active)
}

// botRow 画一行机器人。Row() 不能省:旧 mygo ButtonBase 默认横排,
// mui 对账层的 button 是 Box(默认竖排),不写会把头像/名字/折叠钮
// 竖着叠,状态点与折叠钮都落到行外。
func (u *UI) botRow(c *mui.Context, tk *theme.Tokens, b *app.Bot, active bool) {
	row := mui.ButtonBase(c).Label(b.Name).Row().Height(28).Padding(0, spaceLG, 0, 8).Gap(spaceLG).
		AlignItems(mui.Center).Radius(6).Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
	// 选中一档浅灰底(竖条只给选中的会话行,机器人行不重复)。
	bg := mui.Transparent
	if active {
		bg = design.SelectedSurface(tk)
	} else if row.Hovered() {
		bg = design.HoverSurface(tk)
	}
	row.Background(bg)
	kit.Tooltip(c, row, botTooltip(u.App, b, u.App.WaitingNames(b.ID), u.App.EffectiveThinking(b)), overlay.TooltipProps{})
	hasSessions := u.botSessionCount(b.ID) > 0
	collapsed := u.botCollapsed[b.ID]
	var chev mui.Element
	hasChev := false
	row.Children(func() {
		botAvatar(c, b.Icon, b.Color, 20)
		// 名字字重与会话行拉开层级;状态点紧跟名字(设计稿),长名截断。
		mui.Text(c, b.Name).FontSize(13).FontWeight(600).TextColor(tk.Text).SingleLine().
			Shrink(1).MinWidth(0)
		mui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(botStateColor(tk, b.State))
		mui.Spacer(c)
		// 折叠按钮只负责收起/展开会话;机器人行本身仍是「打开对话」。
		if hasSessions {
			hasChev = true
			label := "收起会话"
			icon := lucide.ChevronDown()
			if collapsed {
				label, icon = "展开会话", lucide.ChevronRight()
			}
			chev = mui.ButtonBase(c).Label(label).Size(22, 22).Shrink(0).Center().
				Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer)
			if chev.Hovered() {
				chev.Background(design.HoverSurface(tk))
			}
			chev.Children(func() {
				mui.Icon(c, icon).FontSize(14).TextColor(tk.TextTertiary)
			})
		}
	})
	u.botContextMenu(c, row, b)
	if hasChev && chev.Clicked() {
		u.toggleBotCollapsed(b.ID)
		return
	}
	if row.Clicked() {
		u.collabPage = false
		u.settingsPageOpen = false
		u.providerPageOpen = false
		u.App.OpenBotChat(b.ID)
	}
}

// botSessionCount 数一个机器人名下有多少条会话(折叠按钮只在有会话时出现)。
func (u *UI) botSessionCount(botID int) int {
	n := 0
	for _, s := range u.App.Sessions {
		if s.BotID == botID {
			n++
		}
	}
	return n
}

// toggleBotCollapsed 收起/展开一个机器人下面的全部会话。
func (u *UI) toggleBotCollapsed(botID int) {
	if u.botCollapsed == nil {
		u.botCollapsed = map[int]bool{}
	}
	u.botCollapsed[botID] = !u.botCollapsed[botID]
}

// botMenuInfo 把侧栏机器人转成插件可见的摘要(与 plugins.BotInfo 同构)。
func botMenuInfo(b *app.Bot) chatplugins.BotInfo {
	return chatplugins.BotInfo{
		ID: b.ID, Name: b.Name, State: int(b.State), Workspace: b.Workspace, Model: b.Model,
		DefaultExecMode: app.NormalizeExecMode(b.DefaultExecMode),
	}
}

// botCollapseMenu 生成「收起会话 / 展开会话」菜单项;机器人名下没有会话时置灰。
func botCollapseMenu(collapsed, hasSessions bool) overlay.MenuItem {
	label, icon := "收起会话", lucide.ChevronDown()
	if collapsed {
		label, icon = "展开会话", lucide.ChevronRight()
	}
	return overlay.MenuItem{Key: "collapse", Label: label, Icon: icon, Disabled: !hasSessions}
}

// botContextMenu 让机器人的侧栏行可以右键：新建会话、编辑资料、启停进程。
func (u *UI) botContextMenu(c *mui.Context, row mui.Element, b *app.Bot) {
	startLabel := "重启进程"
	if b.State == app.BotStopped || b.State == app.BotError {
		startLabel = "启动进程"
	}
	running := b.State == app.BotRunning || b.State == app.BotStarting
	stopLabel, stopEnabled := "停止进程", running
	if b.State == app.BotError && !b.NextRetry.IsZero() {
		// 崩溃后正在等下一次自动重启:同样要能「停下来」。
		stopLabel, stopEnabled = "停止自动重启", true
	}
	mainLabel := "打开主会话"
	if main := u.App.MainSession(b.ID); main != nil {
		mainLabel += "（" + execModeLabel(u.App.EffectiveExecMode(main)) + "）"
	}
	items := []overlay.MenuItem{
		{Key: "main", Label: mainLabel, Icon: lucide.MessageSquare()},
		// 旁聊模式跟随侧栏新建 switch,菜单项带模式,点之前明示定性。
		{Key: "new-side", Label: "新建旁聊（" + execModeLabel(u.createExecMode()) + "）", Icon: lucide.MessageSquarePlus()},
		{Key: "board", Label: "看板", Icon: lucide.ListTodo()},
		{Key: "memory", Label: "记忆块", Icon: lucide.Database()},
		{Key: "collab", Label: "协作", Icon: lucide.Users()},
		{Key: "edit", Label: "编辑信息", Icon: lucide.Pencil()},
		botCollapseMenu(u.botCollapsed[b.ID], u.botSessionCount(b.ID) > 0),
		// 停止是「别再自动拉起」:保活会把该机器人从期望运行集合里摘掉。
		{Key: "stop", Label: stopLabel, Icon: lucide.Power(), Disabled: !stopEnabled},
		{Key: "restart", Label: startLabel, Icon: lucide.RefreshCw(), Disabled: b.State == app.BotStarting},
	}
	// 插件贡献的菜单项(bot.menu 点位):宿主只画 title,选中后把机器人交给插件。
	var pluginItems map[string]chatplugins.BotMenuEntry
	if u.Plugins != nil {
		entries := u.Plugins.BotMenuEntries()
		if len(entries) > 0 {
			items = append(items, overlay.MenuItem{Divider: true})
			pluginItems = make(map[string]chatplugins.BotMenuEntry, len(entries))
			for i, e := range entries {
				key := "plugin:" + strconv.Itoa(i)
				pluginItems[key] = e
				items = append(items, overlay.MenuItem{Key: key, Label: e.Label, Icon: lucide.ListChecks()})
			}
		}
	}
	// 移除单独成组:它有确认弹窗与撤销,但仍属于「少点一次」的那类操作,
	// 所以放在最后,并与常规操作之间留一条分隔线。
	items = append(items, overlay.MenuItem{Divider: true},
		overlay.MenuItem{Key: "remove", Label: "移除机器人", Icon: lucide.Trash2(), Danger: true})
	chosen := kit.ContextMenu(c, row, overlay.DropdownMenuProps{Items: items})
	if e, ok := pluginItems[chosen]; ok {
		if err := u.Plugins.ActivateBotMenu(e, botMenuInfo(b)); err != nil {
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "插件菜单执行失败", Description: err.Error(), Type: feedback.ToastError,
			})
		}
		return
	}
	switch chosen {
	case "main":
		u.collabPage = false
		u.settingsPageOpen = false
		u.providerPageOpen = false
		u.App.OpenBotChat(b.ID)
	case "new-side":
		u.newSideSessionMode(c, b, u.createExecMode())
	case "board":
		u.openBotBoard(b.ID)
	case "memory":
		u.openMemoryPageForBot(b.ID)
	case "collab":
		u.openCollabPage(b.ID, collabTabRoster)
	case "edit":
		u.openBotEdit(b)
	case "collapse":
		u.toggleBotCollapsed(b.ID)
	case "stop":
		u.App.StopBot(b.ID)
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "机器人进程已停止", Description: b.Name + " 不会再被自动拉起", Type: feedback.ToastInfo,
		})
	case "restart":
		u.restartBot(c, b)
	case "remove":
		u.botDeleteID = b.ID
		u.botDeleteUp = true
	}
}

// newBotSession 新开一条对话并切过去；runtime 侧会为它建独立的 agent session。
func (u *UI) newBotSession(c *mui.Context, b *app.Bot) {
	u.collabPage = false
	u.settingsPageOpen = false
	u.providerPageOpen = false
	if _, err := u.App.NewBotSession(b.ID); err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "新建会话失败", Description: err.Error(), Type: feedback.ToastError,
		})
		return
	}
	u.App.StartBot(b.ID)
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "已新建会话", Description: b.Name, Type: feedback.ToastSuccess,
	})
	c.Invalidate()
}

// newSideSessionMode 新开一条旁聊并切过去;不带主会话上下文。菜单不分
// 类型,模式由调用方传侧栏新建 switch 的当前状态,toast 明示定性结果。
func (u *UI) newSideSessionMode(c *mui.Context, b *app.Bot, mode string) {
	u.collabPage = false
	u.settingsPageOpen = false
	u.providerPageOpen = false
	if _, err := u.App.NewSideSessionMode(b.ID, mode); err != nil {
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "新建旁聊失败", Description: err.Error(), Type: feedback.ToastError,
		})
		return
	}
	u.App.StartBot(b.ID)
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "已新建旁聊", Description: b.Name + " · " + execModeLabel(mode) + " · 不影响主会话", Type: feedback.ToastSuccess,
	})
	c.Invalidate()
}

func (u *UI) restartBot(c *mui.Context, b *app.Bot) {
	if b.State == app.BotStarting {
		return
	}
	if b.State == app.BotRunning {
		u.App.StopBot(b.ID)
	}
	u.App.StartBot(b.ID)
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "机器人进程已重启", Description: b.Name, Type: feedback.ToastSuccess,
	})
}

// botDeleteDialog 是「移除机器人」的确认框：写清楚会连同名下对话一起移除，
// 并说明提示里的「撤销」能把机器人和对话一起放回来。
func (u *UI) botDeleteDialog(c *mui.Context) {
	// Modal 只在「确认」那一帧返回 true,其余帧都返回 false(取消/关闭由它自己把
	// botDeleteUp 置空)。所以不能拿 false 当作「弹窗已结束」,否则目标机器人会在
	// 第一帧就被清掉,弹窗立刻消失。
	if !u.botDeleteUp {
		u.botDeleteID = 0
		return
	}
	b := u.App.BotByID(u.botDeleteID)
	if b == nil {
		u.botDeleteUp, u.botDeleteID = false, 0
		return
	}
	tk := theme.TokensOf(c)
	sessions := 0
	for _, s := range u.App.Sessions {
		if s.BotID == b.ID {
			sessions++
		}
	}
	detail := "这个机器人会从侧栏移除，它的进程会停下。"
	if sessions > 0 {
		detail = fmt.Sprintf("它名下的 %d 条对话会一起移除；提示里的「撤销」能把机器人和对话一起放回来。", sessions)
	}
	ok := kit.Modal(c, &u.botDeleteUp, feedback.ModalProps{
		Title: "移除机器人", Width: 440, OkText: "确认移除", CancelText: "保留",
	}, func() {
		mui.Column(c).Gap(spaceLG).Children(func() {
			mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
				mui.Box(c).Shrink(0).Children(func() { botAvatar(c, b.Icon, b.Color, 26) })
				mui.Text(c, b.Name).FontSize(14).FontWeight(500).TextColor(tk.Text).SingleLine()
			})
			mui.Text(c, b.Workspace).FontSize(12).TextColor(tk.TextTertiary).SingleLine()
			mui.Text(c, detail).FontSize(13).TextColor(tk.TextTertiary)
		})
	})
	if !ok {
		return
	}
	rem, removed := u.App.DeleteBot(b.ID)
	u.botDeleteUp, u.botDeleteID = false, 0
	if !removed {
		return
	}
	svc := c.Services()
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "机器人已移除", Description: app.Clip(b.Name, 40), Type: feedback.ToastInfo,
		Action: "撤销",
		OnAction: func() {
			u.App.RestoreBot(rem)
			svc.Invalidate()
		},
	})
}

// botTooltip 把机器人状态、模型、思考等级、等待与保活信息拼成悬停提示。
func botTooltip(a *app.App, b *app.Bot, waiting []string, thinking string) string {
	state := botStateLabel(b.State)
	if a != nil {
		if home := a.BotHome(b.ID); home != "" {
			state += "\n家目录 " + home
		}
	}
	if len(waiting) > 0 {
		state += " · 等待 " + strings.Join(waiting, "、") + " 完成后唤醒"
	}
	if a != nil {
		// 总线订阅与队列是瞬时状态；只显示非零值，避免每行多一段噪音。
		if sum := a.BusSnapshot(b.ID); sum.Subscriptions > 0 || sum.Queue > 0 || sum.Dropped > 0 {
			if sum.Subscriptions > 0 {
				state += " · 总线订阅 " + strconv.Itoa(sum.Subscriptions)
			}
			if sum.Queue > 0 {
				state += " · 总线队列 " + strconv.Itoa(sum.Queue)
			}
			if sum.Dropped > 0 {
				state += " · 总线丢弃 " + strconv.Itoa(sum.Dropped)
			}
		}
	}
	if b.PID > 0 && b.State == app.BotRunning {
		state += " · pid " + strconv.Itoa(b.PID)
	}
	if b.Retries > 0 && !b.NextRetry.IsZero() {
		state += " · 自动重启第 " + strconv.Itoa(b.Retries) + " 次"
	}
	if b.Retries < 0 {
		state += " · 自动重启已暂停"
	}
	if b.Err != "" && b.State == app.BotError {
		state += " · " + b.Err
	}
	if b.Model != "" {
		state += "\n模型 " + b.Model
	}
	if thinking != "" {
		state += "\n思考 " + thinking
	}
	return b.Name + "\n" + b.Workspace + "\n" + state
}

func botStateLabel(s app.BotState) string {
	switch s {
	case app.BotStarting:
		return "启动中"
	case app.BotRunning:
		return "运行中"
	case app.BotError:
		return "启动失败"
	default:
		return "已停止"
	}
}

func botStateColor(tk *theme.Tokens, s app.BotState) mui.Color {
	switch s {
	case app.BotStarting:
		return tk.Warning
	case app.BotRunning:
		return tk.Success
	case app.BotError:
		return tk.Error
	default:
		return tk.TextQuaternary
	}
}

// applyBotTemplate 把模板资料写进草稿,**不覆盖用户已经填过的名字与目录**。
func (u *UI) applyBotTemplate(t app.BotTemplate) {
	d := &u.botDraft
	// 角色模板可以一键创建：名字没填，或仍是上一张角色卡自动填的名字时，
	// 自动换成本角色在当前工作台里唯一的名字。用户自己改过名字则不碰。
	if t.Builtin && (strings.TrimSpace(d.Name) == "" || d.Name == u.botAutoName) {
		d.Name = u.App.NextBotName(t.Name)
		u.botAutoName = d.Name
	}
	d.Description = t.Description
	d.Instruction = t.Instruction
	if strings.TrimSpace(t.Soul) != "" {
		d.Soul = t.Soul
	}
	if t.Permission != "" {
		d.Permission = t.Permission
	}
	d.Model = t.Model
	d.Thinking = t.Thinking
	if t.Icon != "" {
		d.Icon = t.Icon
		d.Color = botGlyphColor(t.Icon)
	}
	if t.Color != "" {
		d.Color = t.Color
	}
	d.Template = t.Key
}

func (u *UI) openBotDialog() {
	icon := botGlyphs[0].key
	u.botEditID = 0
	u.botCollabLeaderID = 0
	u.botCollabPick = 0
	u.botTemplateKey = ""
	u.botAutoName = ""
	u.botDisciplineConfirm = false
	u.botSoulOrig = ""
	u.botSoulTruncated = false
	u.botDraft = app.Bot{
		Soul:       app.DefaultSoulTemplate(""),
		Workspace:  u.App.Workspace,
		Icon:       icon,
		Color:      botGlyphColor(icon),
		Permission: app.PermissionWorkspace,
		// 创建切换选定的模式预置进表单:创建时定性,主会话按此模式固定。
		DefaultExecMode: u.createExecMode(),
	}
	u.botErr = ""
	u.botDirErr = ""
	u.botEnvErr = ""
	u.botEnvRows = nil
	u.botTab = 0
	u.botUp = true
}

// openBotEdit 用现有机器人的资料填满同一个表单；保存走 UpdateBot。
func (u *UI) openBotEdit(b *app.Bot) {
	if b == nil {
		return
	}
	u.botEditID = b.ID
	u.botTemplateKey = ""
	u.botAutoName = ""
	u.botDisciplineConfirm = false
	soul, truncated, _ := u.App.ReadBotSoul(b.ID)
	u.botSoulOrig = soul
	u.botSoulTruncated = truncated
	u.botDraft = app.Bot{
		Soul:        soul,
		Name:        b.Name,
		Description: b.Description,
		Instruction: b.Instruction,
		Workspace:   b.Workspace,
		Permission:  app.EffectivePermission(b.Permission),
		Icon:        b.Icon,
		Model:       b.Model,
		// 分工模型与单轮预算必须回填:表单保存走 UpdateBot 全量
		// patch,漏回填等于编辑一次就静默清空分工/预算。
		PlannerModel:    b.PlannerModel,
		ExecutorModel:   b.ExecutorModel,
		TurnTokenBudget: b.TurnTokenBudget,
		Thinking:        b.Thinking,
		Color:           b.Color,
		DefaultExecMode: b.DefaultExecMode,
	}
	u.botErr = ""
	u.botEnvErr = ""
	u.botEnvRows = envRowsOf(b.Env)
	u.botDirErr = ""
	u.botTab = 0
	u.botUp = true
}

// openOrchMemberDialog 在协作页里直接新建一名成员：保存时机器人记录与
// 成员身份一次写成（见 App.CreateOrchMember）。新成员的常驻工作区默认
// 用编排基准，之后可单独改。
func (u *UI) openOrchMemberDialog(c *mui.Context, view *orchView) {
	if view == nil {
		return
	}
	if len(view.Members) >= app.MaxOrchMembers {
		feedback.ShowToast(c, feedback.ToastProps{
			Title:       "编排名单已满",
			Description: "每份编排最多 " + strconv.Itoa(app.MaxOrchMembers) + " 个成员",
			Type:        feedback.ToastWarning,
		})
		return
	}
	u.openBotDialog()
	u.botCollabLeaderID = view.ID
	u.botDraft.Workspace = view.Workspace
	// 协作页保持打开、画在表单下面：取消就回到协作页，创建完也能直接看到新成员。
}

func (u *UI) botDialog(c *mui.Context) {
	tk := theme.TokensOf(c)
	u.botDraft.Color = botGlyphColor(u.botDraft.Icon)
	title, okText := "新建机器人", "创建"
	if app.NormalizeExecMode(u.botDraft.DefaultExecMode) == app.ExecModeAgent {
		title = "新建 AGENT"
	}
	if u.botEditID != 0 {
		title, okText = "编辑机器人", "保存"
	}
	if u.botCollabLeaderID != 0 {
		title = "新建成员"
	}
	ok := kit.Modal(c, &u.botUp, feedback.ModalProps{
		Title: title, Width: formDialogWidth, OkText: okText, CancelText: "取消",
	}, func() {
		u.botFormBody(c, tk)
	})
	if !ok {
		// 注意：Modal 在「还没点确认」时也返回 false，这里不能据此当作取消去改状态，
		// 否则每一帧都会把成员上下文清掉。botCollabLeaderID 由下一次 openBotDialog 统一重置。
		return
	}
	// 每次提交都从干净的错误状态开始，失败原因只保留到下一次提交。
	u.botErr, u.botDirErr, u.botEnvErr = "", "", ""
	u.botDraft.Name = strings.TrimSpace(u.botDraft.Name)
	if u.botDraft.Name == "" {
		u.botErr = "给它起个名字，侧栏里才认得出来"
		u.botTab = 0
		c.Invalidate()
		return
	}
	env, envErr := rowsToEnv(u.botEnvRows)
	if envErr != "" {
		u.botEnvErr = envErr
		u.botTab = 3
		c.Invalidate()
		return
	}
	u.botDraft.Env = env
	if u.botEditID != 0 {
		// 灵魂正本是家目录 SOUL.md,不在 Bot 记录里:改了才写,写失败就停在
		// 灵魂页报错,不先把其它资料存了再让用户以为灵魂也存上了。
		if strings.TrimSpace(u.botDraft.Soul) != strings.TrimSpace(u.botSoulOrig) {
			if err := u.App.WriteBotSoul(u.botEditID, u.botDraft.Soul); err != nil {
				u.botErr = err.Error()
				u.botTab = 2
				c.Invalidate()
				return
			}
			u.botSoulOrig = strings.TrimSpace(u.botDraft.Soul)
		}
		bot, err := u.App.UpdateBot(u.botEditID, u.botDraft)
		if err != nil {
			u.botDirErr = err.Error()
			u.botTab = 0
			c.Invalidate()
			return
		}
		u.botUp = false
		u.botEditID = 0
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "机器人信息已更新", Description: bot.Name, Type: feedback.ToastSuccess,
		})
		return
	}
	leaderID := u.botCollabLeaderID
	var bot *app.Bot
	var err error
	if leaderID != 0 {
		// 成员的机器人记录、成员身份与进程一次成型。
		bot, err = u.App.CreateOrchMember(leaderID, u.botDraft)
	} else {
		bot, err = u.App.AddBot(u.botDraft)
	}
	if err != nil {
		u.botDirErr = err.Error()
		u.botTab = 0
		c.Invalidate()
		return
	}
	// 表单里选了编排:机器人已建成,再补成员身份。入名单失败不必回滚
	// 机器人——名单满这类错误只影响成员身份,机器人本身仍然可用。
	// 失败要明说,不能让用户以为它进了名单。
	picked := u.botCollabPick
	if err == nil && leaderID == 0 && picked != 0 {
		if joinErr := u.App.AddOrchMember(picked, bot.ID, ""); joinErr != nil {
			u.botUp = false
			u.botCollabPick = 0
			feedback.ShowToast(c, feedback.ToastProps{
				Title:       "机器人已添加，但没能加入编排名单",
				Description: bot.Name + "：" + joinErr.Error(),
				Type:        feedback.ToastWarning,
			})
			u.App.OpenBotChat(bot.ID)
			return
		}
	}
	u.botUp = false
	u.botCollabLeaderID = 0
	u.botCollabPick = 0
	if leaderID != 0 {
		if view := u.orchViewOf(leaderID); view != nil {
			// 等成员表单退场后再回协作页（协作页本来就开着时这个调用是幂等的）。
			u.deferAfterDialogClose(c, func() { u.openCollabPage(view.ID, collabTabRoster) })
			feedback.ShowToast(c, feedback.ToastProps{
				Title: "成员已创建", Description: bot.Name + " 已加入「" + view.Name + "」的名单",
				Type: feedback.ToastSuccess,
			})
			return
		}
	}
	u.App.OpenBotChat(bot.ID)
	feedback.ShowToast(c, feedback.ToastProps{
		Title: "机器人已添加", Description: bot.Name, Type: feedback.ToastSuccess,
	})
}

// botFormBody 是机器人对话框的主体:左右布局(左栏大项、右栏明细),不再占用
// 顶部空间放预览,让表单在较矮的窗口里也能完整显示。
// 左栏复用常规设置的 ui.Sidebar，右栏复用同一套 settingsFieldRow 字段行；宽弹窗也用
// 同一 formDialogWidth，与设置页是一套视觉语言。
func (u *UI) botFormBody(c *mui.Context, tk *theme.Tokens) {
	mui.Column(c).Gap(space10).Children(func() {
		// 弹窗高度跟随当前页的真实信息量：基本页给足空间，让末尾的图标选择器也
		// 在首屏可见；提示词与环境变量页不再保留半屏空白。内容超出仍由右侧
		// Scroll 承载，标题栏与底部动作固定。
		height := float32(620)
		if u.botTab == 1 || u.botTab == 2 {
			height = 360
		} else if u.botTab == 3 {
			height = 300
		}
		mui.Row(c).AlignItems(mui.Stretch).Height(height).Gap(0).Children(func() {
			mui.Column(c).Width(settingsNavWidth).Shrink(0).Padding(0, space2XL, 0, 0).Children(func() {
				u.botTabs(c)
			})
			mui.Column(c).Width(1).Shrink(0).Background(tk.Border)
			if u.botTab == 1 || u.botTab == 2 {
				mui.Column(c).Grow(1).Basis(0).Padding(0, space2XL, 0, space2XL).Children(func() {
					u.botPane(c, tk, u.botTab)
				})
				return
			}
			mui.Scroll(c).Grow(1).Basis(0).Children(func() {
				mui.Column(c).Padding(0, space2XL, 0, space2XL).Children(func() {
					u.botPane(c, tk, u.botTab)
				})
			})
		})
	})
}

// botDisciplineSyncRow 是编辑页提示词页的「同步工具纪律」行内区
// (批 R):旧机器人设定缺纪律段/旧版时一键同步当前模板纪律段。
// 行内展开差异要点+确认/取消,不叠弹窗;同步只改草稿文本域,
// 点「保存」才落盘,取消编辑不生效。已是最新时只明示状态。
func (u *UI) botDisciplineSyncRow(c *mui.Context, tk *theme.Tokens) {
	preview := app.PreviewToolDisciplineSync(u.botDraft.Instruction)
	if !preview.Needed {
		mui.Text(c, "工具纪律:已是当前版,无需同步。").
			FontSize(fontCaption).TextColor(tk.TextDescription)
		return
	}
	if !u.botDisciplineConfirm {
		mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Text(c, "工具纪律:与当前模板不一致,可一键同步(只动纪律段,不改你写的内容)。").
				FontSize(fontCaption).TextColor(tk.TextDescription)
			if kit.Button(c, "同步工具纪律", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.botDisciplineConfirm = true
				c.Invalidate()
			}
		})
		return
	}
	mui.Column(c).Gap(spaceSM).Children(func() {
		mui.Text(c, "将同步以下差异到下方提示词,点「保存」后生效:").
			FontSize(fontCaption).FontWeight(500).TextColor(tk.Text)
		for _, point := range preview.Points {
			mui.Text(c, "· "+point).FontSize(fontCaption).TextColor(tk.TextDescription)
		}
		mui.Row(c).Gap(spaceLG).Children(func() {
			if kit.Button(c, "确认同步", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.botDraft.Instruction = app.SyncToolDiscipline(u.botDraft.Instruction)
				u.botDisciplineConfirm = false
				c.Invalidate()
			}
			if kit.Button(c, "取消", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.botDisciplineConfirm = false
				c.Invalidate()
			}
		})
	})
}

// botTabs 是机器人对话框左栏的三项导航。使用 Onevra SidebarItem:
// 选中项覆写为主色淡底 + 赤陶图标,与设置页/供应商页同一语言。
func (u *UI) botTabs(c *mui.Context) {
	tk := theme.TokensOf(c)
	items := []struct {
		label string
		icon  *mui.SVG
	}{
		{"基本", lucide.Bot()},
		{"提示词", lucide.MessageSquare()},
		{"灵魂", lucide.Sparkles()},
		{"环境变量", lucide.Terminal()},
	}
	mui.Scroll(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		components.Sidebar(c).Children(func() {
			for i, it := range items {
				selected := u.botTab == i
				item := components.SidebarItem(c, it.label, it.icon, selected)
				if selected {
					item.Background(tk.PrimaryBg)
				}
				if item.Clicked() {
					u.botTab = i
				}
			}
		})
	})
}

// botPane 是机器人对话框的一页。校验错误按页归位:保存失败时由 botDialog
// 切到对应页,不把用户丢在一屏之外。
func (u *UI) botPane(c *mui.Context, tk *theme.Tokens, tab int) {
	d := &u.botDraft
	switch tab {
	case 1:
		// 提示词页是整宽文本域：标题与说明放在输入框上方，不套两栏字段行，也不画行底分割线。
		mui.Column(c).Gap(spaceSM).Children(func() {
			mui.Text(c, "系统提示词").FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
			mui.Text(c, "每轮对话都会放在最前面，告诉它该怎么做").
				FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextDescription)
			if u.botEditID != 0 {
				u.botDisciplineSyncRow(c, tk)
			}
			kit.TextArea(c, &d.Instruction, field.TextAreaProps{
				Variant: field.InputOutlined, Placeholder: "例如：回答前先读一遍相关代码，再给出具体改动",
				// 提示词是这一页唯一的输入框:给足行数(约一屏),长提示词不用在小框里滚。
				MinRows: 12, MaxRows: 18,
			}).Label("系统提示词")
		})
	case 2:
		// 灵魂页与提示词页同形:整宽文本域。灵魂是人格底色,注入在职责
		// (系统提示词)之前;正本是家目录 SOUL.md,也可以直接改那个文件。
		mui.Column(c).Gap(spaceSM).Children(func() {
			mui.Text(c, "灵魂 SOUL.md").FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
			mui.Text(c, "人格、语气与价值观。进程启动时注入在系统提示词之前，冲突时以职责为准；保存后下次启动生效。新建机器人会自动生成模板，编辑时清空保存则删除该文件。").
				FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextDescription)
			if u.botSoulTruncated {
				mui.Text(c, "当前 SOUL.md 超过注入上限，注入时会被截断并明示；请精简。").
					FontSize(fontCaption).TextColor(tk.Error)
			}
			if u.botErr != "" {
				mui.Text(c, u.botErr).FontSize(fontCaption).TextColor(tk.Error)
			}
			kit.TextArea(c, &d.Soul, field.TextAreaProps{
				Variant: field.InputOutlined, Placeholder: "# 人格\n- 直接、可靠…",
				MinRows: 12, MaxRows: 18,
			}).Label("灵魂 SOUL.md")
		})
	case 3:
		mui.Column(c).Gap(spaceSM).Children(func() {
			mui.Text(c, "环境变量").FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
			mui.Text(c, "只对这个机器人的进程生效；同名变量覆盖全局设置，环境不同会各起一个进程。").
				FontSize(fontCaption).LineHeight(1.44).TextColor(tk.TextDescription)
			u.botEnvEditor(c, tk)
		})
	default:
		mui.Column(c).Children(func() {
			if u.botEditID == 0 {
				// 只在新建时给模板入口:编辑已有机器人时用模板覆盖会毁掉它的资料。
				u.roleTemplateGallery(c, tk)
			}
			settingsFieldRowSized(c, "名称", "侧栏和对话里都用这个名字", true, spaceXL, func() {
				kit.Input(c, &d.Name, field.InputProps{
					Variant: field.InputOutlined, Placeholder: "例如：代码助手", Invalid: u.botErr != "",
				}).Label("名称")
			})
			if u.botErr != "" {
				mui.Text(c, u.botErr).FontSize(fontCaption).TextColor(tk.Error).Padding(spaceSM, 0)
			}
			settingsFieldRowSized(c, "模型", "仅对本机器人生效；换模型后下次启动时重新装配", false, spaceXL, func() {
				u.botModelPicker(c, tk, &d.Model, "跟随供应商")
			})
			settingsFieldRowSized(c, "规划/审查模型", "可选；规划与审查子任务用它，空=跟随主模型", false, spaceXL, func() {
				u.botModelPicker(c, tk, &d.PlannerModel, "跟随主模型")
			})
			settingsFieldRowSized(c, "执行模型", "可选；批量执行子任务用它，空=跟随主模型", false, spaceXL, func() {
				u.botModelPicker(c, tk, &d.ExecutorModel, "跟随主模型")
			})
			settingsFieldRowSized(c, "单轮预算", "80/100/200% 分档软提醒并注入模型收敛提示，里程碑汇报，不中断任务；不限=不提醒", false, spaceXL, func() {
				u.botBudgetPicker(c, tk)
			})
			settingsFieldRowSized(c, "思考等级", "仅对本机器人生效；决定回答前的思考时间。"+u.botThinkingHint(d), false, spaceXL, func() {
				u.botThinkingPicker(c, tk)
			})
			{
				settingsFieldRowSized(c, "工作目录", "机器人进程在这个目录里启动，也是它的工作区", true, spaceXL, func() {
					mui.Row(c).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
						mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
							kit.Input(c, &d.Workspace, field.InputProps{
								Variant: field.InputOutlined, Placeholder: "选择或输入一个目录",
								Invalid: u.botDirErr != "",
							}).Label("工作目录")
						})
						label := "选择目录"
						if u.dirPicking {
							label = "选择中…"
						}
						if kit.Button(c, label, action.ButtonProps{Size: theme.Small}).Clicked() && !u.dirPicking {
							u.pickWorkspaceDir()
						}
					})
					if u.botDirErr != "" {
						mui.Text(c, u.botDirErr).FontSize(fontCaption).TextColor(tk.Error).Padding(spaceSM, 0, 0, 0)
					}
				})
			}
			settingsFieldRowSized(c, "权限", "决定它能改哪些文件、能不能执行命令；改档位会重启进程。当前："+permissionDesc(d.Permission)+"。", false, spaceXL, func() {
				u.botPermissionPicker(c, tk)
			})
			// 只有「添加」能选编排：编辑时不提供，因为成员身份由协作页管
			// （已有 AddOrchMember/RemoveOrchMember），在这里改会让两处入口互相打架。
			// 从协作页「创建成员」进来时 botCollabLeaderID 已定，也不再给选择。
			if u.botEditID == 0 && u.botCollabLeaderID == 0 && len(u.orchViews()) > 0 {
				settingsFieldRowSized(c, "编排", "加入该 leader 的名单；常驻工作区仍是上面填的目录，任务在编排基准工作区执行", false, spaceXL, func() {
					u.botCollabPicker(c)
				})
			}
			settingsFieldRowSized(c, "介绍", "一句话说明它擅长什么", false, spaceXL, func() {
				kit.TextArea(c, &d.Description, field.TextAreaProps{
					Variant: field.InputOutlined, Placeholder: "例如：帮我读代码，算清楚每一步",
					MinRows: 2, MaxRows: 3,
				}).Label("介绍")
			})
			settingsFieldRowSized(c, "默认对话模式", "新建会话默认机器人模式还是 AGENT 模式;模式创建时选定、之后固定", false, spaceXL, func() {
				// 弹窗滚动区内不用分段控件(Onevra Tabs 会留 stale element),
				// 两枚按钮同义切换。
				mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
					detailProps := action.ButtonProps{Size: theme.Small}
					quietProps := action.ButtonProps{Size: theme.Small}
					if d.DefaultExecMode == app.ExecModeRobot {
						quietProps.Variant = action.Primary
					} else {
						detailProps.Variant = action.Primary
					}
					if kit.Button(c, "AGENT 模式", detailProps).Clicked() {
						d.DefaultExecMode = app.ExecModeAgent
					}
					if kit.Button(c, "机器人模式", quietProps).Clicked() {
						d.DefaultExecMode = app.ExecModeRobot
					}
				})
			})
			settingsFieldRowSized(c, "图标", "挑一个一眼认得出的符号", false, spaceXL, func() { u.iconPicker(c, tk) })
		})
	}
}

// botCollabPicker 是「添加机器人」表单里的编排选择:第一项「不加入」,
// 其余是现有 leader。它只决定保存后要不要顺带调用 AddOrchMember;
// 机器人记录本身仍走 AddBot,入名单的校验(成员上限)属于 App。
func (u *UI) botCollabPicker(c *mui.Context) {
	options := []field.SelectOption{{Value: "", Label: "不加入编排"}}
	for _, t := range u.orchViews() {
		label := t.Name
		if len(t.Members) >= app.MaxOrchMembers {
			// 满了就别让用户白填一遍表单再报错。
			label += "（成员已满）"
		}
		options = append(options, field.SelectOption{Value: strconv.Itoa(t.ID), Label: label})
	}
	// 选中值用字符串承载 Select,回写时再解析回 int;非法值一律当「不加入」。
	current := ""
	if u.botCollabPick != 0 {
		current = strconv.Itoa(u.botCollabPick)
	}
	mui.Column(c).Gap(spaceSM).Children(func() {
		kit.Select(c, &current, field.SelectProps{
			Variant: field.InputOutlined, Options: options, Placeholder: "不加入编排",
		}).Label("编排")
		id, err := strconv.Atoi(strings.TrimSpace(current))
		if err != nil || id <= 0 || u.App.OrchestrationOf(id) == nil {
			u.botCollabPick = 0
			return
		}
		u.botCollabPick = id
	})
}

// botField 是对话框里紧凑的一栏：标题、说明在上，控件在下。
func botField(c *mui.Context, tk *theme.Tokens, label string, required bool, desc string, control func()) {
	// 类 macOS 设置行:标题与感叹号提示在左,控件在右列。
	mui.Row(c).AlignItems(mui.Center).AlignSelf(mui.Stretch).PaddingY(spaceMD).Children(func() {
		mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Shrink(0).Children(func() {
			mui.Text(c, label).FontSize(fontBody).FontWeight(500).TextColor(tk.Text)
			if required {
				mui.Text(c, "*").FontSize(fontBody).TextColor(tk.Error)
			}
			hintTip(c, tk, desc)
		})
		mui.Spacer(c)
		settingControlColumn(c, control)
	})
}

// botModelPicker 是机器人自己的模型选择:第一项「跟随供应商」,其余是当前供应商的模型。
//
// 它只改 Bot.Model(空 = 跟随);保存时 supervisor 把这个值作为 ADA_LLM_MODEL
// 注入该机器人的进程,所以同工作区的不同机器人可以用不同模型(各起一个进程)。
func (u *UI) botModelPicker(c *mui.Context, tk *theme.Tokens, target *string, followLabel string) {
	choices := u.App.ModelChoices()
	def := u.App.EffectiveModel(nil)
	follow := followLabel
	if def != "" && followLabel == "跟随供应商" {
		follow += "（" + def + "）"
	}
	options := []field.SelectOption{{Value: "", Label: follow}}
	for _, id := range choices {
		options = append(options, field.SelectOption{Value: id, Label: id})
	}
	// 保存过的模型可能已经不在当前供应商列表里(换过供应商):仍然列出来,
	// 否则下拉里看不到当前选择,用户会以为没设置。
	if *target != "" {
		known := false
		for _, id := range choices {
			if id == *target {
				known = true
				break
			}
		}
		if !known {
			options = append(options, field.SelectOption{Value: *target, Label: *target})
		}
	}
	kit.Select(c, target, field.SelectProps{
		Variant: field.InputOutlined, Options: options, Placeholder: followLabel,
	}).Label("模型")
	if len(choices) == 0 {
		// 状态说明:只有当前供应商确实没有模型时才出现(不是常驻副标题)。
		mui.Text(c, "当前供应商还没有模型；先在「供应商」里添加模型。").
			FontSize(fontCaption).TextColor(tk.TextSecondary)
	}
}

// botThinkingPicker 是机器人自己的思考等级选择:第一项「跟随模型」,其余是
// 「供应商」页维护的标签;已保存但不在当前集合里的标签仍然列出来,避免选择消失。
//
// 它只改 Bot.Thinking(空 = 跟随);保存时 supervisor 把这个值作为 ADA_LLM_THINKING
// 注入该机器人的进程,最终变成模型请求里的 reasoning_effort。
func (u *UI) botThinkingPicker(c *mui.Context, tk *theme.Tokens) {
	d := &u.botDraft
	choices := u.App.ThinkingChoices()
	options := []field.SelectOption{{Value: "", Label: "跟随模型"}}
	for _, tag := range choices {
		options = append(options, field.SelectOption{Value: tag, Label: tag})
	}
	if d.Thinking != "" {
		known := false
		for _, tag := range choices {
			if tag == d.Thinking {
				known = true
				break
			}
		}
		if !known {
			options = append(options, field.SelectOption{Value: d.Thinking, Label: d.Thinking})
		}
	}
	mui.Column(c).FillWidth().Children(func() {
		kit.Select(c, &d.Thinking, field.SelectProps{
			Variant: field.InputOutlined, Options: options, Placeholder: "跟随模型",
		}).Label("思考等级")
	})
}

// botThinkingHint 是「思考等级」标题旁 tooltip 的动态部分:不管跟随还是覆盖,
// 都说明最终发给模型的 reasoning_effort 是什么。
func (u *UI) botThinkingHint(d *app.Bot) string {
	desc := "当前跟随模型"
	if def := u.App.ModelThinking(d); def != "" {
		desc += "（" + def + "）"
	} else {
		desc += "（未配置）"
	}
	if d.Thinking != "" {
		desc = "当前使用「" + d.Thinking + "」"
	}
	return desc + "。"
}

// botPermissionOptions 与 ada_go 的 sandbox 模式同名:宿主把值注入
// ADA_BOT_PERMISSION,agent 装配前据此改沙箱模式与 fs 策略。
var botPermissionOptions = []struct {
	value, label, desc string
	icon               func() *mui.SVG
}{
	{app.PermissionReadOnly, "仅可查看", "可读文件与搜索；不能写文件，命令工具停用", lucide.Eye},
	{app.PermissionWorkspace, "工作区修改", "仅可改工作目录及 .ada_tmp，命令沿用 preset", lucide.PenLine},
	{app.PermissionFull, "完全权限", "文件、命令与网络全开；仅建议用于可信任务", lucide.ShieldAlert},
}

// permissionDesc 给出档位的一句话说明;空值按工作区修改。
func permissionDesc(value string) string {
	value = app.EffectivePermission(value)
	for _, opt := range botPermissionOptions {
		if opt.value == value {
			return opt.desc
		}
	}
	return ""
}

// botPermissionPicker 是三档权限的下拉:选择立刻写进草稿;档位说明收进紧邻的
// 感叹号 tooltip,不再在控件下方常驻一行副标题。
func (u *UI) botPermissionPicker(c *mui.Context, tk *theme.Tokens) {
	d := &u.botDraft
	if !app.ValidPermission(d.Permission) {
		d.Permission = app.EffectivePermission(d.Permission)
	}
	options := make([]field.SelectOption, 0, len(botPermissionOptions))
	for _, opt := range botPermissionOptions {
		options = append(options, field.SelectOption{
			Value: opt.value, Label: opt.label, Icon: opt.icon(),
		})
	}
	mui.Column(c).FillWidth().Children(func() {
		kit.Select(c, &d.Permission, field.SelectProps{
			Variant: field.InputOutlined, Options: options,
		}).Label("权限")
	})
}

func (u *UI) iconPicker(c *mui.Context, tk *theme.Tokens) {
	f := &u.botDraft
	mui.RadioGroup(c, func() {
		for _, g := range botGlyphs {
			chosen := f.Icon == g.key
			b := mui.RadioBase(c.Key(g.key), &f.Icon, g.key).Size(32, 32).Radius(8).
				Center().Cursor(mui.CursorPointer)
			b.Label(g.label)
			kit.Tooltip(c, b, g.label, overlay.TooltipProps{})
			// 未选中的图标也用主色淡底,不再出现一排中性灰方块;选中态加深一档。
			bg, fg := tk.PrimaryFillQuaternary, tk.TextSecondary
			if chosen {
				bg, fg = tk.PrimaryBg, botAccentColor(tk, g.color)
			}
			if b.Hovered() {
				if chosen {
					bg = tk.PrimaryBgHover
				} else {
					bg = tk.PrimaryBg
				}
			}
			b.Background(bg).Children(func() {
				mui.Icon(c, g.svg()).FontSize(17).TextColor(fg)
			})
		}
	}).Label("图标").Row().Wrap().Gap(spaceMD)
}

// pickWorkspaceDir opens the native folder picker off the UI thread and puts
// the chosen directory into the draft. It is the only way to pick a workspace:
// there is no dropdown, because a workspace is a process working directory.
func (u *UI) pickWorkspaceDir() {
	if u.dirPicking {
		return
	}
	u.dirPicking = true
	pick := u.pickDir
	if pick == nil {
		pick = pickFolder
	}
	apply := func(dir string, err error) {
		u.dirPicking = false
		if err == nil && dir != "" {
			u.botDraft.Workspace = dir
			u.botDirErr = ""
		}
	}
	dispatch := u.dispatch
	if dispatch == nil {
		dir, err := pick()
		apply(dir, err)
		return
	}
	go func() {
		dir, err := pick()
		dispatch(func() { apply(dir, err) })
	}()
}

func pickFolder() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Directory: true})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

type botEnvRow struct{ Key, Value string }

// envNameRe 与 shell 的变量名一致:字母、数字、下划线,不能以数字开头。
var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envRowsOf 把机器人保存的环境变量摊成可编辑的行(按键名排序,避免每帧跳动)。
func envRowsOf(env map[string]string) []botEnvRow {
	if len(env) == 0 {
		return nil
	}
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	rows := make([]botEnvRow, 0, len(names))
	for _, name := range names {
		rows = append(rows, botEnvRow{Key: name, Value: env[name]})
	}
	return rows
}

// rowsToEnv 校验并合并编辑行:空行忽略、空值等于不设置、重名与非法名报错。
func rowsToEnv(rows []botEnvRow) (map[string]string, string) {
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		name := strings.TrimSpace(row.Key)
		value := row.Value
		if name == "" && strings.TrimSpace(value) == "" {
			continue
		}
		if !envNameRe.MatchString(name) {
			return nil, "环境变量名只能由字母、数字与下划线组成,且不能以数字开头: " + name
		}
		if _, dup := out[name]; dup {
			return nil, "环境变量名重复: " + name
		}
		if strings.TrimSpace(value) == "" {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil, ""
	}
	return out, ""
}

// botEnvEditor 是「环境变量」一栏:每行 变量名 + 值 + 删除,底部一个添加按钮。
// 这些值只对这个机器人的进程生效(环境不同会另起进程);它们写进 state.json(0600),
// 与全局供应商设置是两回事:同名变量时以这里为准。
func (u *UI) botEnvEditor(c *mui.Context, tk *theme.Tokens) {
	remove := -1
	mui.Column(c).Gap(spaceMD).Children(func() {
		for i := range u.botEnvRows {
			i := i
			mui.Row(c).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
				mui.Column(c).Width(170).Children(func() {
					kit.Input(c, &u.botEnvRows[i].Key, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "ADA_LLM_API_KEY",
					}).Label("变量名")
				})
				mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					kit.Input(c, &u.botEnvRows[i].Value, field.InputProps{
						Variant: field.InputOutlined, Placeholder: "值（留空等于不设置）",
					}).Label("变量值")
				})
				if kit.ActionIcon(c, lucide.Trash2(), small("删除变量")).Clicked() {
					remove = i
				}
			})
		}
		if u.botEnvErr != "" {
			mui.Text(c, u.botEnvErr).FontSize(fontCaption).TextColor(tk.Error)
		}
		mui.Row(c).Children(func() {
			if kit.Button(c, "添加变量", action.ButtonProps{Size: theme.Small}).Clicked() {
				u.botEnvRows = append(u.botEnvRows, botEnvRow{})
			}
		})
	})
	if remove >= 0 {
		u.botEnvRows = append(u.botEnvRows[:remove], u.botEnvRows[remove+1:]...)
	}
}

// botBudgetPicker 是单轮 token 预算阈值选择:80/100/200% 分档
// 软提醒+注入收敛提示+里程碑汇报,不硬停轮。自定义值不在档位
// 里时仍列出来。
func (u *UI) botBudgetPicker(c *mui.Context, tk *theme.Tokens) {
	d := &u.botDraft
	cur := strconv.Itoa(d.TurnTokenBudget)
	options := []field.SelectOption{
		{Value: "0", Label: "不限"},
		{Value: "200000", Label: "20 万 token"},
		{Value: "500000", Label: "50 万 token"},
		{Value: "1000000", Label: "100 万 token"},
		{Value: "2000000", Label: "200 万 token"},
	}
	known := false
	for _, o := range options {
		if o.Value == cur {
			known = true
		}
	}
	if !known {
		options = append(options, field.SelectOption{Value: cur, Label: cur + " token"})
	}
	kit.Select(c, &cur, field.SelectProps{
		Variant: field.InputOutlined, Options: options, Placeholder: "不限",
	}).Label("单轮预算")
	if n, err := strconv.Atoi(cur); err == nil {
		d.TurnTokenBudget = n
	}
}
