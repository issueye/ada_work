package ui

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"ada_chat/internal/lobe/display"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/overlay"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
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
		u.closeHostPages()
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
		u.closeHostPages()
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
	u.closeHostPages()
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
	u.closeHostPages()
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
