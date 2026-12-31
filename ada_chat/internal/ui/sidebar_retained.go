package ui

// 侧栏+窄窗图标轨真保留式(批 E 第四轮):品牌行/新建区(分段
// 双标签+实心主按钮)/搜索(高亮片段)/机器人区(botSection 扁平
// 行)/会话行/页脚入口/用户菜单浮层/图标轨/轨搜索浮层全部
// retained 自绘。宿主帧只折算快照推送:机器人与会话扁平成
// 一列行进 For(分组头/机器人行/会话行/展开行同列),未变行
// 复用;右键菜单走原生 ui.Menu 自绘(图标/Danger/禁用),
// 动作回调宿主 botMenuAction/sessionMenuAction。侧栏宽度拖拽
// 是右缘手柄 OnPointer 自绘(DraggablePanel 原件并无手柄,
// 只是定宽容器),夹在 sidebarMin/Max。
//
// 状态真相仍在宿主:query/createMode/botCollapsed/botExpanded/
// archiveOpen/userMenu/railSearch/sidebarWidth;快照单向推送,
// 动作写回宿主 + Invalidate,不双写。

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// menuItemSnap 是右键菜单一项的快照(图标以名字折算,构建菜单
// 时查表;插件贡献项 key 为 plugin:N,动作时按序回查)。
type menuItemSnap struct {
	Key, Label, Icon string
	// Hint 是菜单项右侧快捷键提示(如 Enter):右键菜单走
	// Trailing,··· Popover 菜单行右置灰字,两路同口径。
	Hint             string
	Danger, Disabled bool
	Divider          bool
}

var menuIconsByName = map[string]func() *ui.SVG{
	"message": lucide.MessageSquare, "message-plus": lucide.MessageSquarePlus,
	"database": lucide.Database, "users": lucide.Users,
	"pencil": lucide.Pencil, "chev-down": lucide.ChevronDown,
	"chev-right": lucide.ChevronRight, "power": lucide.Power,
	"refresh": lucide.RefreshCw, "checks": lucide.ListChecks,
	"trash": lucide.Trash2, "copy": lucide.Copy, "branch": lucide.GitBranch,
	"archive": lucide.Archive, "unarchive": lucide.ArchiveRestore,
	"undo": lucide.Undo2, "promote": lucide.ArrowUpCircle,
	"pin": lucide.Pin, "pin-off": lucide.PinOff, "square": lucide.Square,
	"activity": lucide.Activity, "folder": lucide.FolderOpen, "puzzle": lucide.Puzzle,
}

var menuIconCache = map[string]*mygo.MenuIcon{}

func menuIconForName(name string) *mygo.MenuIcon {
	if icon, ok := menuIconCache[name]; ok {
		return icon
	}
	var icon *mygo.MenuIcon
	if fn := menuIconsByName[name]; fn != nil {
		icon, _ = mygo.NewMenuIconSVG(fn(), true)
	}
	menuIconCache[name] = icon
	return icon
}

// attachContextMenu 给 retained 元素挂自绘右键菜单。
func attachContextMenu(el ui.Element, items []menuItemSnap, onPick func(string)) {
	if len(items) == 0 {
		return
	}
	el.ContextMenu(func(m *ui.Menu) {
		for _, it := range items {
			if it.Divider {
				m.Separator()
				continue
			}
			item := m.Item(it.Label).Disabled(it.Disabled)
			if it.Hint != "" {
				item.Trailing(it.Hint)
			}
			if it.Danger {
				item.Danger()
			}
			if icon := menuIconForName(it.Icon); icon != nil {
				item.Icon(icon)
			}
			key := it.Key
			item.OnClick(func() { onPick(key) })
		}
	})
}

// sidebarRow 是侧栏滚动区扁平化的一行。
type sidebarRow struct {
	Key, Kind, Label string
	Count            int
	Indent           float32
	Guide            bool // 机器人下引导线段
	// 机器人行
	BotID       int
	Icon, Color string
	State       int
	Active      bool
	Collapsed   bool
	HasSessions bool
	Tooltip     string
	// 会话行
	SessionID  int
	Title      string
	Snippet    string
	SearchMode bool
	Main       bool
	Running    bool
	Unread     int
	TimeLabel  string
	AgentTag   bool
	// 分组头
	Collapsible bool
	ArchiveOpen bool
	Menu        []menuItemSnap
}

type railBotSnap struct {
	ID          int
	Name        string
	Icon, Color string
	State       int
	Active      bool
	Menu        []menuItemSnap
}

type sidebarSnapshot struct {
	CreateLabel string
	AgentMode   bool
	Query       string
	FocusSearch bool
	Rows        []sidebarRow
	RailRows    []sidebarRow
	RailBots    []railBotSnap
	RailSearch  bool

	UserName     string
	UserMenu     bool
	MenuWidth    float32
	Dark         bool
	SkinFixed    bool
	TaskRunning  int
	QueueCount   int // 信箱待消费+未送达（队列入口徽标）
	QueueTitle   string
	TaskPage     bool
	MemoryPage   bool
	PluginTrayUp bool
	PluginCount  int
	SidebarOpen  bool
	Narrow       bool
	Width        float32
}

// Equal 是侧栏行廉价等值(批2:ui.For 行复用与桥等值判定
// 不走 reflect.DeepEqual)。新增行字段必须同步进 Equal。
func (r sidebarRow) Equal(o sidebarRow) bool {
	return r.Key == o.Key && r.Kind == o.Kind && r.Label == o.Label &&
		r.Count == o.Count && r.Indent == o.Indent && r.Guide == o.Guide &&
		r.BotID == o.BotID && r.Icon == o.Icon && r.Color == o.Color &&
		r.State == o.State && r.Active == o.Active &&
		r.Collapsed == o.Collapsed && r.HasSessions == o.HasSessions &&
		r.Tooltip == o.Tooltip && r.SessionID == o.SessionID &&
		r.Title == o.Title && r.Snippet == o.Snippet &&
		r.SearchMode == o.SearchMode && r.Main == o.Main &&
		r.Running == o.Running && r.Unread == o.Unread &&
		r.TimeLabel == o.TimeLabel && r.AgentTag == o.AgentTag &&
		r.Collapsible == o.Collapsible && r.ArchiveOpen == o.ArchiveOpen &&
		slices.Equal(r.Menu, o.Menu)
}

// Equal 是图标轨机器人行廉价等值。
func (r railBotSnap) Equal(o railBotSnap) bool {
	return r.ID == o.ID && r.Name == o.Name && r.Icon == o.Icon &&
		r.Color == o.Color && r.State == o.State && r.Active == o.Active &&
		slices.Equal(r.Menu, o.Menu)
}

// Equal 是 sidebarSnapshot 的桥等值判定。
func (s *sidebarSnapshot) Equal(o *sidebarSnapshot) bool {
	if s == o {
		return true
	}
	if s == nil || o == nil {
		return false
	}
	return s.CreateLabel == o.CreateLabel && s.AgentMode == o.AgentMode &&
		s.Query == o.Query && s.FocusSearch == o.FocusSearch &&
		s.RailSearch == o.RailSearch && s.UserName == o.UserName &&
		s.UserMenu == o.UserMenu && s.MenuWidth == o.MenuWidth &&
		s.Dark == o.Dark && s.SkinFixed == o.SkinFixed &&
		s.TaskRunning == o.TaskRunning && s.QueueCount == o.QueueCount &&
		s.QueueTitle == o.QueueTitle && s.TaskPage == o.TaskPage &&
		s.MemoryPage == o.MemoryPage && s.PluginTrayUp == o.PluginTrayUp &&
		s.PluginCount == o.PluginCount && s.SidebarOpen == o.SidebarOpen &&
		s.Narrow == o.Narrow && s.Width == o.Width &&
		sidebarRowsEqual(s.Rows, o.Rows) &&
		sidebarRowsEqual(s.RailRows, o.RailRows) &&
		railBotsEqual(s.RailBots, o.RailBots)
}

func sidebarRowsEqual(a, b []sidebarRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

func railBotsEqual(a, b []railBotSnap) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

type sidebarBridge struct {
	*rkit.Bridge[sidebarSnapshot]
	hostCtx   *hostui.Context
	userOpen  *ui.Signal[bool]
	syncing   bool
	rowBuilds int
}

func (u *UI) sidebarBridge() *sidebarBridge {
	if u.sidebarRetained == nil {
		u.sidebarRetained = &sidebarBridge{
			Bridge:   rkit.NewBridge[sidebarSnapshot](),
			userOpen: ui.NewSignal(false),
		}
	}
	return u.sidebarRetained
}

func (br *sidebarBridge) snap() *sidebarSnapshot { return br.Snap.Peek() }

func (br *sidebarBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

// sidebar 是侧栏帧入口:折算快照推桥(挂载见 root_build 的
// sidebarMount,窄轨/宽栏/搜索浮层按快照信号切换)。
func (u *UI) sidebar(c *hostui.Context) {
	br := u.sidebarBridge()
	br.hostCtx = c
	if u.sidebarNarrow(c) {
		if !u.sidebarOpen {
			u.railSearch = false
		}
		snap := u.sidebarSnapshotOf(c, true)
		br.Push(snap, theme.TokensOf(c.Beta()))
		u.markRunningSpinner(c, snap)
		br.syncUserMenu(u)
		return
	}
	// 跨宽度残留:窄窗开着搜索浮层时拉宽,浮层状态清掉;搜索词保留。
	u.railSearch = false
	snap := u.sidebarSnapshotOf(c, false)
	br.Push(snap, theme.TokensOf(c.Beta()))
	u.markRunningSpinner(c, snap)
	br.syncUserMenu(u)
}

// syncUserMenu 把宿主 userMenu 同步进浮层 open 信号;用户点外/
// Esc 关闭经 Watch 写回(见 userMenuView)。
func (br *sidebarBridge) syncUserMenu(u *UI) {
	if br.userOpen.Peek() != u.userMenu {
		br.syncing = true
		br.userOpen.Set(u.userMenu)
		br.syncing = false
	}
}

func (u *UI) sidebarSnapshotOf(c *hostui.Context, narrow bool) *sidebarSnapshot {
	tk := theme.TokensOf(c.Beta())
	agent := u.createExecMode() == app.ExecModeAgent
	snap := &sidebarSnapshot{
		CreateLabel: u.createButtonLabel(), AgentMode: agent,
		Query: u.query, FocusSearch: u.focusSearch,
		RailSearch: u.railSearch,
		UserName:   u.App.UserName(), UserMenu: u.userMenu,
		Dark: tk.Dark, SkinFixed: design.SkinFixedMode(u.App.Prefs.Skin) != "",
		TaskRunning: u.taskRunningCount(c.Now()), TaskPage: u.taskPage,
		MemoryPage: u.memoryPage, PluginTrayUp: u.pluginTrayUp,
		SidebarOpen: u.sidebarOpen, Narrow: narrow,
	}
	if u.Plugins != nil {
		snap.PluginCount = len(u.Plugins.Plugins())
	}
	if sess := u.App.Current(); sess != nil {
		qv := u.App.MailboxQueueViewOf(sess.ID)
		snap.QueueCount = qv.Pending + qv.Dead
		snap.QueueTitle = queueBarTitle(qv)
	}
	if narrow {
		snap.MenuWidth = 224
		activeBot := 0
		if sess := u.App.Current(); sess != nil {
			activeBot = sess.BotID
		}
		for _, b := range u.App.Bots {
			if b == nil {
				continue
			}
			snap.RailBots = append(snap.RailBots, railBotSnap{
				ID: b.ID, Name: b.Name, Icon: b.Icon, Color: b.Color,
				State: int(b.State), Active: activeBot == b.ID,
				Menu: u.botMenuItems(b),
			})
		}
		if u.railSearch {
			snap.RailRows = u.sessionSectionRows(c)
		}
		return snap
	}
	snap.Width = u.sidebarWidth
	if snap.Width <= 0 {
		snap.Width = sidebarDefault
	}
	snap.MenuWidth = u.sidebarWidth - 16
	if len(u.App.Bots) > 0 && strings.TrimSpace(u.query) == "" {
		snap.Rows = u.botSectionRows(c)
	} else {
		snap.Rows = u.sessionSectionRows(c)
	}
	return snap
}

// botSectionRows 折算机器人区:标题行+每机器人行+其会话分组+
// 孤儿会话(机器人已删但会话留着)。
func (u *UI) botSectionRows(c *hostui.Context) []sidebarRow {
	activeBot, activeSession := 0, ""
	if sess := u.App.Current(); sess != nil {
		activeBot, activeSession = sess.BotID, keyOf(sess.ID)
	}
	rows := []sidebarRow{{
		Key: "bots-label", Kind: "bots-label", Label: "机器人",
		Count: len(u.App.Bots),
	}}
	for _, b := range u.App.Bots {
		if b == nil {
			continue
		}
		rows = append(rows, sidebarRow{
			Key: fmt.Sprintf("bot-%d", b.ID), Kind: "bot", BotID: b.ID,
			Label: b.Name, Icon: b.Icon, Color: b.Color, State: int(b.State),
			Active: activeBot == b.ID, Collapsed: u.botCollapsed[b.ID],
			HasSessions: u.botSessionCount(b.ID) > 0,
			Tooltip:     botTooltip(u.App, b, u.App.WaitingNames(b.ID), u.App.EffectiveThinking(b)),
			Menu:        u.botMenuItems(b),
		})
		if u.botCollapsed[b.ID] {
			continue
		}
		rows = append(rows, u.botSessionRows(c, b, activeSession)...)
	}
	var orphans []*app.Session
	for _, sess := range u.App.Sessions {
		if sess.BotID == 0 || u.App.BotByID(sess.BotID) == nil {
			orphans = append(orphans, sess)
		}
	}
	if len(orphans) > 0 {
		rows = append(rows, u.groupRows(c, groupSessions(orphans, "", c.Now()), 0, activeSession, false)...)
	}
	return rows
}

// botSessionRows 把机器人下会话按主会话/旁聊/归档分组
// 折算:主会话永远露头,旁聊默认最近 3 条,其余展开行承载。
func (u *UI) botSessionRows(c *hostui.Context, b *app.Bot, active string) []sidebarRow {
	var main, side, archived []*app.Session
	for _, sess := range u.App.Sessions {
		if sess.BotID != b.ID {
			continue
		}
		switch {
		case sess.Archived:
			archived = append(archived, sess)
		case sess.IsMainSession():
			main = append(main, sess)
		default:
			side = append(side, sess)
		}
	}
	if len(main)+len(side)+len(archived) == 0 {
		return nil
	}
	const collapsed = 3
	visibleSide, hidden := side, 0
	if !u.botExpanded[b.ID] && len(side) > collapsed {
		visibleSide = side[:collapsed]
		hidden = len(side) - collapsed
	}
	groups := []sessionGroup{
		{label: "主会话", items: main},
		{label: "旁聊", items: visibleSide},
		{label: "归档", items: archived},
	}
	rows := u.groupRows(c, groups, sessionIndent, active, true)
	if hidden > 0 {
		rows = append(rows, sidebarRow{
			Key: fmt.Sprintf("toggle-%d", b.ID), Kind: "toggle", BotID: b.ID,
			Label: fmt.Sprintf("展开其余 %d 个会话", hidden), Guide: true,
		})
	} else if u.botExpanded[b.ID] && len(side) > collapsed {
		rows = append(rows, sidebarRow{
			Key: fmt.Sprintf("toggle-%d", b.ID), Kind: "toggle", BotID: b.ID,
			Label: "收起会话", Guide: true,
		})
	}
	return rows
}

// sessionSectionRows 是无机器人/搜索时的平铺会话列表。
func (u *UI) sessionSectionRows(c *hostui.Context) []sidebarRow {
	active := ""
	if sess := u.App.Current(); sess != nil {
		active = keyOf(sess.ID)
	}
	groups := groupSessions(u.App.Sessions, u.query, c.Now())
	if strings.TrimSpace(u.query) != "" && (len(groups) == 0 || len(groups[0].items) == 0) {
		return []sidebarRow{
			{Key: "group-搜索结果", Kind: "group", Label: "搜索结果", Count: 0},
			{Key: "search-empty", Kind: "search-empty"},
		}
	}
	return u.groupRows(c, groups, 0, active, false)
}

// groupRows 把分组折算成行:只有「今天」一组时不画分组标题;
// 归档组可折叠,收起时只留标题行。
func (u *UI) groupRows(c *hostui.Context, groups []sessionGroup, indent float32, active string, guide bool) []sidebarRow {
	var nonEmpty []sessionGroup
	for _, g := range groups {
		if len(g.items) > 0 {
			nonEmpty = append(nonEmpty, g)
		}
	}
	var rows []sidebarRow
	for _, g := range nonEmpty {
		if len(nonEmpty) > 1 || g.label != "今天" {
			rows = append(rows, sidebarRow{
				Key: fmt.Sprintf("group-%s-%v", g.label, indent), Kind: "group",
				Label: g.label, Count: len(g.items), Indent: indent, Guide: guide,
				Collapsible: g.label == "归档", ArchiveOpen: u.archiveOpen,
			})
		}
		if g.label == "归档" && !u.archiveOpen {
			continue
		}
		for _, sess := range g.items {
			rows = append(rows, u.sessionRowSnap(c, sess, indent,
				keyOf(sess.ID) == active, g.label == "主会话", guide))
		}
	}
	return rows
}

func (u *UI) sessionRowSnap(c *hostui.Context, sess *app.Session, indent float32, active, main, guide bool) sidebarRow {
	searchMode := strings.TrimSpace(u.query) != ""
	row := sidebarRow{
		Key: keyOf(sess.ID), Kind: "session", SessionID: sess.ID,
		Title: sess.Title, Indent: indent, Guide: guide,
		Active: active, Main: main, SearchMode: searchMode,
		Running: sess.Running(), Unread: sess.Unread,
		TimeLabel: app.RelativeTime(c.Now(), sess.Updated),
		Tooltip:   u.sessionTooltip(sess, c.Now()),
		Menu:      u.sessionMenuItems(sess),
	}
	if searchMode {
		if text := strings.TrimSpace(sess.Preview); text != "" {
			row.Snippet = searchSnippet(text, u.query, 8, 22)
		}
	} else if u.App.EffectiveExecMode(sess) == app.ExecModeAgent {
		row.AgentTag = true
	}
	return row
}

// botMenuItems 折算机器人右键菜单(批3 只留机器人级动作:
// 主会话/旁聊/编辑/收起/启停/重启/插件项/移除)。
func (u *UI) botMenuItems(b *app.Bot) []menuItemSnap {
	startLabel := "重启进程"
	if b.State == app.BotStopped || b.State == app.BotError {
		startLabel = "启动进程"
	}
	running := b.State == app.BotRunning || b.State == app.BotStarting
	stopLabel, stopEnabled := "停止进程", running
	if b.State == app.BotError && !b.NextRetry.IsZero() {
		stopLabel, stopEnabled = "停止自动重启", true
	}
	mainLabel := "打开主会话"
	if main := u.App.MainSession(b.ID); main != nil {
		mainLabel += "（" + execModeLabel(u.App.EffectiveExecMode(main)) + "）"
	}
	collapseLabel, collapseIcon := "收起会话", "chev-down"
	if u.botCollapsed[b.ID] {
		collapseLabel, collapseIcon = "展开会话", "chev-right"
	}
	items := []menuItemSnap{
		{Key: "main", Label: mainLabel, Icon: "message"},
		{Key: "new-side", Label: "新建旁聊（" + execModeLabel(u.createExecMode()) + "）", Icon: "message-plus"},
		// 记忆块与侧栏记忆入口重复,右键只留机器人级动作,
		// 不再重复入口。
		{Key: "edit", Label: "编辑信息", Icon: "pencil"},
		{Key: "collapse", Label: collapseLabel, Icon: collapseIcon,
			Disabled: u.botSessionCount(b.ID) == 0},
		{Key: "stop", Label: stopLabel, Icon: "power", Disabled: !stopEnabled},
		{Key: "restart", Label: startLabel, Icon: "refresh",
			Disabled: b.State == app.BotStarting},
	}
	if u.Plugins != nil {
		if entries := u.Plugins.BotMenuEntries(); len(entries) > 0 {
			items = append(items, menuItemSnap{Divider: true})
			for i, e := range entries {
				items = append(items, menuItemSnap{
					Key: "plugin:" + strconv.Itoa(i), Label: e.Label, Icon: "checks",
				})
			}
		}
	}
	items = append(items, menuItemSnap{Divider: true},
		menuItemSnap{Key: "remove", Label: "移除机器人", Icon: "trash", Danger: true})
	return items
}

// botMenuAction 执行机器人右键菜单动作(宿主原有逻辑)。
func (u *UI) botMenuAction(c *hostui.Context, botID int, key string) {
	b := u.App.BotByID(botID)
	if b == nil {
		return
	}
	if strings.HasPrefix(key, "plugin:") && u.Plugins != nil {
		idx, err := strconv.Atoi(strings.TrimPrefix(key, "plugin:"))
		entries := u.Plugins.BotMenuEntries()
		if err == nil && idx >= 0 && idx < len(entries) {
			if err := u.Plugins.ActivateBotMenu(entries[idx], botMenuInfo(b)); err != nil {
				hostui.ShowToast(c, hostui.ToastProps{
					Title: "插件菜单执行失败", Description: err.Error(), Type: hostui.ToastError,
				})
			}
		}
		c.Invalidate()
		return
	}
	switch key {
	case "main":
		u.closeHostPages()
		u.App.OpenBotChat(b.ID)
	case "new-side":
		u.newSideSessionMode(c, b, u.createExecMode())
	case "edit":
		u.openBotEdit(b)
	case "collapse":
		u.toggleBotCollapsed(b.ID)
	case "stop":
		u.App.StopBot(b.ID)
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "机器人进程已停止", Description: b.Name + " 不会再被自动拉起", Type: hostui.ToastInfo,
		})
	case "restart":
		u.restartBot(c, b)
	case "remove":
		u.botDeleteID = b.ID
		u.botDeleteUp = true
	}
	c.Invalidate()
}

// sessionMenuItems 折算会话右键菜单(旁聊专属项与
// sideSessionMenuItems 同口径,图标以名字折算)。
func (u *UI) sessionMenuItems(sess *app.Session) []menuItemSnap {
	items := []menuItemSnap{
		{Key: "copy", Label: "复制会话 ID", Icon: "copy"},
		{Key: "branch", Label: "创建分支", Icon: "branch"},
	}
	if sess.IsSideSession() {
		items = append(items,
			menuItemSnap{Key: "bring-main", Label: "结论带回主会话", Icon: "undo"},
			menuItemSnap{Key: "promote", Label: "转正为主会话", Icon: "promote"},
			menuItemSnap{Key: "discard-side", Label: u.discardSideLabel(sess), Icon: "trash", Danger: true},
		)
	} else {
		items = append(items, menuItemSnap{
			Key:   "new-side",
			Label: "新建旁聊（" + execModeLabel(u.createExecMode()) + "）",
			Icon:  "message-plus",
		})
	}
	archiveLabel, archiveKey, archiveIcon := "归档", "archive", "archive"
	if sess.Archived {
		archiveLabel, archiveKey, archiveIcon = "取消归档", "unarchive", "unarchive"
	}
	items = append(items,
		menuItemSnap{Key: archiveKey, Label: archiveLabel, Icon: archiveIcon},
		menuItemSnap{Divider: true},
		menuItemSnap{Key: "remove", Label: "移除", Icon: "trash", Danger: true},
	)
	return items
}

// sessionMenuAction 执行会话右键菜单动作(宿主原有逻辑)。
func (u *UI) sessionMenuAction(c *hostui.Context, sessionID int, key string) {
	sess := u.App.SessionByID(sessionID)
	if sess == nil {
		return
	}
	if u.handleSideSessionAction(c, sess, key) {
		c.Invalidate()
		return
	}
	switch key {
	case "copy":
		c.WriteClipboard(strconv.Itoa(sess.ID))
		hostui.ShowToast(c, hostui.ToastProps{
			Title: "已复制会话 ID", Description: "s-" + strconv.Itoa(sess.ID),
			Type: hostui.ToastSuccess,
		})
	case "branch":
		u.branchConversation(c, sess)
	case "archive":
		u.App.ArchiveSession(sess.ID, true)
	case "unarchive":
		u.App.ArchiveSession(sess.ID, false)
	case "remove":
		u.deleteID = sess.ID
		u.confirmDel = true
	}
	c.Invalidate()
}

// ---- 宽侧栏视图 ----

func (br *sidebarBridge) wideView(u *UI) {
	tk := br.Tk
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill),
		s.Position(s.Relative)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
			s.Justify(s.Start),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }),
		).Children(func() {
			br.headerView(u)
			br.createView(u)
			br.searchView(u, false)
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
				s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Padding(style.Pad(spaceSM, spaceSM)),
					s.Gap(spaceXS), s.Width(s.Fill), s.Justify(s.Start)).Children(func() {
					br.rowsView(u, false)
				})
			})
			br.footerView(u)
		})
		br.dragHandle(u)
	})
}

// dragHandle 是侧栏右缘宽度拖拽手柄:按下记起点,拖动夹在
// sidebarMin/Max 写回宿主宽度(原 DraggablePanel 无手柄,
// 宽度一直是定值;这里补真拖拽)。键盘替代(UI v2 批3):
// 手柄可聚焦(separator 语义,无障碍名带当前宽),左右
// 方向键 ±16、Shift ±64(右缘右移变宽),Home/End 到
// 最窄/最宽,与拖拽同一钳制语义。
func (br *sidebarBridge) dragHandle(u *UI) {
	var startX, startW float32
	dragging := false
	handle := rkit.FocusRing(ui.Box().Label(func() string {
		w := float32(sidebarDefault)
		if v := br.Snap.Get(); v != nil && v.Width > 0 {
			w = v.Width
		}
		return "调整侧栏宽度（当前 " + strconv.Itoa(int(w+0.5)) +
			"，方向键调整，Shift 加速）"
	}).Role(ui.RoleSeparator).Focusable().
		Tooltip("拖拽或方向键调整侧栏宽度（Shift 加速）"))
	handle.OnKey(func(ev ui.KeyEvent) bool {
		step := float32(16)
		if ev.Mods&ui.Shift != 0 {
			step = 64
		} else if ev.Mods != 0 {
			return false
		}
		w := u.sidebarWidth
		if w <= 0 {
			w = sidebarDefault
		}
		switch ev.Key {
		case ui.KeyRight:
			w += step
		case ui.KeyLeft:
			w -= step
		case ui.KeyHome:
			w = sidebarMin
		case ui.KeyEnd:
			w = sidebarMax
		default:
			return false
		}
		if w < sidebarMin {
			w = sidebarMin
		}
		if w > sidebarMax {
			w = sidebarMax
		}
		u.sidebarWidth = w
		br.inv()
		return true
	})
	handle.Style(
		s.Position(s.Absolute), s.Right(0), s.Top(0), s.Bottom(0),
		s.Width(6), s.Cursor(s.CursorResizeEW),
		s.FocusVisible(s.Background(s.Palette.Focus.Alpha(0.35))),
	).OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				dragging = true
				startX = ev.Window.X
				startW = u.sidebarWidth
				if startW <= 0 {
					startW = sidebarDefault
				}
			}
		case ui.PointerMove:
			if dragging {
				w := startW + ev.Window.X - startX
				if w < sidebarMin {
					w = sidebarMin
				}
				if w > sidebarMax {
					w = sidebarMax
				}
				u.sidebarWidth = w
				br.inv()
			}
		default:
			dragging = false
		}
	})
}

func (br *sidebarBridge) headerView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.NoShrink(true), s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Padding(style.Pad(spaceLG, space10)),
			s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
			ui.Image(func() ui.ImageSource { return AppLogo() }).Label("A哒 Logo").Style(
				s.Width(22), s.Height(22), s.Radius(6), s.NoShrink(true))
			ui.Text("A哒").Style(s.FontSize(14), s.FontWeight(s.Weight(700)),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Box().Style(s.Grow(1))
			ui.Text("本地").Style(s.FontSize(12), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextQuaternary }))
		})
		ui.Box().Style(s.Height(1), s.MarginX(space10),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.BorderSecondary }))
	})
}

// setCreateMode 写回宿主创建模式并落 Prefs(分段/轨图标共用)。
func (br *sidebarBridge) setCreateMode(u *UI, agent bool) {
	if agent {
		u.createMode = app.ExecModeAgent
	} else {
		u.createMode = app.ExecModeRobot
	}
	_ = u.App.SetCreateExecMode(u.createMode)
	br.inv()
}

// agentMode 读快照当前创建模式是否为 AGENT。
func (br *sidebarBridge) agentMode() bool {
	v := br.Snap.Get()
	return v != nil && v.AgentMode
}

// createView 是新建区(设计稿 B):上方分段双标签写明
// 「机器人 / AGENT」,下方中性实心主按钮承接新建,文案随
// 模式变;模式创建时定性固定。分段是 radiogroup:Tab 进
// 选中段,左右/Home/End 移焦点并同步选中(OnKey 先选中
// 再放行给 FocusGroup 移焦点)。
func (br *sidebarBridge) createView(u *UI) {
	tk := br.Tk
	ui.Box().Style(s.NoShrink(true),
		s.Padding(style.Pad(spaceSM, space10, 8, space10))).Children(func() {
		ui.Column().Label("新建操作").Style(s.Width(s.Fill), s.Gap(8),
			s.Justify(s.Start)).Children(func() {
			ui.Row().Label("创建模式").Role(ui.RoleRadioGroup).
				FocusGroup(ui.Horizontal).Style(
				s.Width(s.Fill), s.Height(30), s.Padding(2),
				s.Radius(6), s.Align(s.Center),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(
						s.Background(t.BgContainerSecondary),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(t.Border),
						s.BorderStyle(s.Solid))
				}),
			).Children(func() {
				br.modeSegment(u, false)
				br.modeSegment(u, true)
			})
			ui.DynamicOn(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.CreateLabel
				}
				return ""
			}, func(label string) {
				rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(func() {
					u.openBotDialog()
					br.inv()
				}).Style(
					s.Width(s.Fill), s.Height(36), s.Radius(6),
					s.Gap(7), s.Direction(s.Horizontal),
					s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						return s.Of(
							s.Background(t.BgSolid),
							s.TextColor(t.BgContainer),
							s.BorderWidth(style.Pad(1)),
							s.BorderColor(s.Transparent),
							s.BorderStyle(s.Solid),
							s.Hover(s.Background(t.BgSolidHover)),
							s.Pressed(s.Background(t.BgSolidActive)),
							s.Focused(s.BorderColor(t.Primary)))
					}),
				).Children(func() {
					ui.Icon(lucide.Plus()).Style(s.Width(14),
						s.Height(14), s.NoShrink(true))
					ui.Text(label).Style(s.FontSize(13),
						s.FontWeight(s.Weight(600)),
						s.SingleLine(true))
				})
			})
		})
	})
}

// modeSegment 是分段一格:选中容器底+发丝边+靛蓝模式图标,
// 未选次级字、悬停提亮;焦点环走主色描边(边宽常驻 1 不跳版)。
func (br *sidebarBridge) modeSegment(u *UI, agent bool) {
	tk := br.Tk
	label, icon, tip := "机器人", lucide.Bot(), "机器人模式：先回复、后台执行、最后汇报（创建后定性固定）"
	if agent {
		label, icon, tip = "AGENT", lucide.Terminal(), "AGENT 模式：在当前对话里直接执行（创建后定性固定）"
	}
	seg := rkit.FocusRing(ui.ButtonBase()).Label(label).Tooltip(tip).Role(ui.RoleRadio)
	ui.Effect(func() { seg.Checked(br.agentMode() == agent) })
	seg.OnClick(func() { br.setCreateMode(u, agent) })
	seg.OnKey(func(ev ui.KeyEvent) bool {
		if ev.Mods != 0 {
			return false
		}
		switch ev.Key {
		case ui.KeyLeft, ui.KeyHome:
			br.setCreateMode(u, false)
		case ui.KeyRight, ui.KeyEnd:
			br.setCreateMode(u, true)
		}
		return false // 放行:FocusGroup 负责把焦点移到目标段
	})
	seg.Style(
		s.Grow(1), s.MinWidth(0), s.Height(24), s.Radius(4),
		s.Gap(5), s.Direction(s.Horizontal), s.Align(s.Center),
		s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if br.agentMode() == agent {
				bg := t.BgContainer
				if t.Dark {
					bg = t.BgElevated
				}
				return s.Of(s.Background(bg), s.TextColor(t.Text),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.Border), s.BorderStyle(s.Solid),
					s.Focused(s.BorderColor(t.Primary)))
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(s.Transparent), s.BorderStyle(s.Solid),
				s.Hover(s.TextColor(t.Text)),
				s.Focused(s.BorderColor(t.Primary)))
		}),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(15), s.Height(15), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if br.agentMode() == agent {
					return s.TextColor(t.Primary)
				}
				return s.TextColor(t.TextSecondary)
			}))
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true),
			s.Dynamic(func() s.Attr {
				if br.agentMode() == agent {
					return s.FontWeight(s.Weight(600))
				}
				return s.FontWeight(s.Weight(400))
			}))
	})
}

// searchView 是搜索框:草稿同步宿主 query,Esc 清词(轨浮层
// 里 Esc 同时关浮层);Ctrl/⌘+K 的 focusSearch 经 Effect 聚焦。
func (br *sidebarBridge) searchView(u *UI, rail bool) {
	initial := ""
	if v := br.snap(); v != nil {
		initial = v.Query
	}
	d := newDraftField(initial, func() string {
		if v := br.Snap.Get(); v != nil {
			return v.Query
		}
		return ""
	})
	ui.Box().Style(s.NoShrink(true),
		s.Padding(style.Pad(0, space10, spaceMD, space10))).Children(func() {
		input := rkit.SearchInput(br.Tk, d.draft, "搜索对话", "搜索对话", func() {
			d.written = d.draft.Peek()
			u.query = d.written
			br.inv()
		})
		input.OnKey(func(ev ui.KeyEvent) bool {
			if ev.Key == ui.KeyEscape && ev.Mods == 0 {
				u.query = ""
				if rail {
					u.railSearch = false
				}
				br.inv()
				return true
			}
			return false
		})
		ui.Effect(func() {
			v := br.Snap.Get()
			if v != nil && v.FocusSearch {
				input.Focus()
				u.focusSearch = false
			}
		})
	})
}

// rowsView 把扁平行进 For:未变行复用,变化只重建该行。
func (br *sidebarBridge) rowsView(u *UI, rail bool) {
	ui.For(func() []sidebarRow {
		v := br.Snap.Get()
		if v == nil {
			return nil
		}
		if rail {
			return v.RailRows
		}
		return v.Rows
	}, func(r sidebarRow) string { return r.Key }, func(r sidebarRow) {
		br.rowBuilds++
		br.rowView(u, r, rail)
	})
}

func (br *sidebarBridge) rowView(u *UI, r sidebarRow, rail bool) {
	tk := br.Tk
	// 引导线:机器人下各行左侧发丝竖线段,上下各探 2px 桥接行距。
	guide := func() {
		if r.Guide {
			ui.Box().Style(s.Position(s.Absolute), s.Left(18),
				s.Top(-2), s.Bottom(-2), s.Width(1),
				rkit.Bg(tk, func(t *theme.Tokens) s.Color {
					return t.BorderSecondary
				}))
		}
	}
	switch r.Kind {
	case "bots-label":
		ui.Row().Style(s.Width(s.Fill), s.Position(s.Relative),
			s.Padding(style.Pad(space10, spaceLG, spaceXS, spaceLG)),
			s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
			ui.Text(r.Label).Style(s.FontSize(12), s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			ui.Box().Style(s.Grow(1))
			ui.Text(strconv.Itoa(r.Count)).Style(s.FontSize(12),
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextQuaternary }))
			br.iconButton(lucide.ListCollapse(), "全部收起", false, func() {
				u.collapseAllSidebar()
				br.inv()
			})
		})
	case "bot":
		row := rkit.FocusRing(ui.ButtonBase()).Label(r.Label).Tooltip(r.Tooltip).
			OnClick(func() {
				u.closeHostPages()
				u.App.OpenBotChat(r.BotID)
				br.inv()
			}).Style(
			s.Height(28), s.Padding(style.Pad(0, spaceLG, 0, 8)),
			s.Gap(spaceLG), s.Align(s.Center), s.Radius(6),
			s.Direction(s.Horizontal), s.Width(s.Fill),
			s.Cursor(s.CursorPointer), s.Position(s.Relative),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if r.Active {
					return s.Background(design.SelectedSurface(t))
				}
				return s.Hover(s.Background(design.HoverSurface(t)))
			}),
		)
		row.Children(func() {
			botAvatarRetained(tk, r.Icon, r.Color, 20)
			ui.Text(r.Label).Style(s.FontSize(13),
				s.FontWeight(s.Weight(600)), s.SingleLine(true),
				s.Shrink(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Box().Label("状态："+botStateLabel(app.BotState(r.State))).
				Tooltip("状态："+botStateLabel(app.BotState(r.State))).
				Style(s.Width(6), s.Height(6), s.Radius(3),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						return s.Background(botStateColor(tk.Get(),
							app.BotState(r.State)))
					}))
			ui.Box().Style(s.Grow(1))
			if r.HasSessions {
				label, icon := "收起会话", lucide.ChevronDown()
				if r.Collapsed {
					label, icon = "展开会话", lucide.ChevronRight()
				}
				rkit.FocusRing(ui.ButtonBase().Label(label).Tooltip(label).OnClick(func() {
					u.toggleBotCollapsed(r.BotID)
					br.inv()
				})).Style(
					s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(4),
					s.Direction(s.Horizontal), s.Align(s.Center),
					s.Justify(s.Center), s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						return s.Of(
							s.TextColor(t.TextTertiary),
							s.Hover(s.Background(design.HoverSurface(t))))
					}),
				).Children(func() {
					ui.Icon(icon).Style(s.Width(14), s.Height(14),
						s.NoShrink(true))
				})
			}
		})
		attachContextMenu(row, r.Menu, func(key string) {
			u.botMenuAction(br.hostCtx, r.BotID, key)
		})
	case "group":
		if r.Collapsible {
			icon := lucide.ChevronRight()
			if r.ArchiveOpen {
				icon = lucide.ChevronDown()
			}
			rkit.FocusRing(ui.ButtonBase()).Label(r.Label).OnClick(func() {
				u.archiveOpen = !u.archiveOpen
				br.inv()
			}).Style(
				s.Gap(spaceSM), s.Align(s.Center), s.Width(s.Fill),
				s.Padding(style.Pad(spaceMD, spaceLG, spaceXS, 8+r.Indent)),
				s.Radius(4), s.Direction(s.Horizontal),
				s.Cursor(s.CursorPointer), s.Position(s.Relative),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Hover(s.Background(design.HoverSurface(t)))
				}),
			).Children(func() {
				guide()
				ui.Icon(icon).Style(s.Width(12), s.Height(12),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
				ui.Text(r.Label).Style(s.FontSize(fontCaption),
					s.FontWeight(s.Weight(600)), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
				ui.Box().Style(s.Grow(1))
				ui.Text(strconv.Itoa(r.Count)).Style(
					s.FontSize(fontCaption), s.SingleLine(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
			})
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Position(s.Relative),
			s.Padding(style.Pad(spaceLG, spaceLG, spaceXS, 8+r.Indent)),
			s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
			guide()
			ui.Text(strings.ToUpper(r.Label)).Style(s.FontSize(12),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			ui.Box().Style(s.Grow(1))
			ui.Text(strconv.Itoa(r.Count)).Style(s.FontSize(12),
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextQuaternary }))
		})
	case "toggle":
		rkit.FocusRing(ui.ButtonBase()).Label(r.Label).OnClick(func() {
			if u.botExpanded == nil {
				u.botExpanded = map[int]bool{}
			}
			u.botExpanded[r.BotID] = !u.botExpanded[r.BotID]
			br.inv()
		}).Style(
			s.Gap(spaceSM), s.Align(s.Center), s.Justify(s.Start),
			s.Width(s.Fill), s.Position(s.Relative),
			s.Padding(style.Pad(spaceSM, spaceLG, spaceSM, 8+sessionIndent)),
			s.Radius(4), s.Direction(s.Horizontal),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Hover(s.Background(design.HoverSurface(t)))
			}),
		).Children(func() {
			guide()
			ui.Text(r.Label).Style(s.FontSize(fontCaption),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
	case "search-empty":
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center),
			s.Gap(spaceMD), s.Justify(s.Start),
			s.Padding(style.Pad(space3XL, spaceXL))).Children(func() {
			ui.Icon(lucide.SearchX()).Style(s.Width(26), s.Height(26),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			ui.Text("没有找到相关对话").Style(s.FontSize(fontLabel),
				s.FontWeight(s.Weight(500)), s.TextAlign(s.Center),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Text("试试更短的标题或正文关键词").Style(
				s.FontSize(fontCaption), s.LineHeight(1.5),
				s.TextAlign(s.Center),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
			rkit.Button(tk, "清除搜索", rkit.BtnOutline, func() {
				u.query = ""
				br.inv()
			})
		})
	case "session":
		br.sessionRowView(u, r, rail, guide)
	}
}

// sessionRowView 是一行会话:标题+尾部状态,搜索模式标题/
// 片段高亮;选中浅灰底+左侧 2px 靛蓝条。
func (br *sidebarBridge) sessionRowView(u *UI, r sidebarRow, rail bool, guide func()) {
	tk := br.Tk
	row := rkit.FocusRing(ui.ButtonBase()).Label(r.Title).Tooltip(r.Tooltip).
		OnClick(func() {
			u.SelectConversation(r.SessionID)
			if rail {
				u.railSearch = false
			}
			br.inv()
		}).Style(
		s.Gap(spaceMD), s.Align(s.Center), s.Justify(s.Start),
		s.MinHeight(27), s.PaddingY(3), s.PaddingX(spaceLG),
		s.MarginLeft(r.Indent), s.Radius(6), s.FontSize(13),
		s.Direction(s.Horizontal), s.AlignSelf(s.Stretch),
		s.Cursor(s.CursorPointer), s.Position(s.Relative),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			fg := t.TextSecondary
			if r.Active {
				fg = t.Text
				return s.Of(s.Background(design.SelectedSurface(t)),
					s.TextColor(fg))
			}
			return s.Of(s.TextColor(fg),
				s.Hover(s.Background(design.HoverSurface(t)),
					s.TextColor(t.Text)))
		}),
	)
	row.Children(func() {
		guide()
		if r.Active {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0),
				s.Top(4), s.Bottom(4), s.Width(2), s.Radius(1),
				rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.Primary }))
		}
		if r.SearchMode {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceXS),
				s.Justify(s.Start)).Children(func() {
				ui.Spans(func() []ui.Span {
					t := tk.Get()
					return highlightSpansRetained(r.Title, br.query(),
						t.Text, t.PrimaryTextActive, t.FillSecondary)
				}).Style(s.FontSize(fontLabel), s.SingleLine(true),
					s.Width(s.Fill), s.MinWidth(0))
				if r.Snippet != "" {
					ui.Spans(func() []ui.Span {
						t := tk.Get()
						return highlightSpansRetained(r.Snippet, br.query(),
							t.TextDescription, t.PrimaryTextActive,
							t.FillSecondary)
					}).Style(s.FontSize(fontCaption), s.LineHeight(1.45),
						s.MaxLines(2), s.Width(s.Fill), s.MinWidth(0))
				}
			})
		} else {
			title := ui.Text(r.Title).Style(s.SingleLine(true),
				s.Grow(1), s.MinWidth(0))
			if r.Active || r.Main || r.Unread > 0 {
				weight := 500
				if r.Unread > 0 {
					weight = 600
				}
				title.Style(s.FontWeight(s.Weight(weight)))
			}
		}
		switch {
		case r.Running:
			ui.Spinner().Style(s.Width(14), s.Height(14), s.NoShrink(true))
		case r.Unread > 0:
			ui.Box().Label("未读").Tooltip("未读").
				Style(s.Width(6), s.Height(6), s.Radius(3),
					s.NoShrink(true),
					rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.Primary }))
			ui.Text(r.TimeLabel).Style(s.FontSize(12), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		default:
			ui.Text(r.TimeLabel).Style(s.FontSize(12), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		}
		if r.AgentTag {
			ui.Text("AGENT").Style(s.FontSize(12), s.SingleLine(true),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextQuaternary }))
		}
	})
	attachContextMenu(row, r.Menu, func(key string) {
		u.sessionMenuAction(br.hostCtx, r.SessionID, key)
	})
}

func (br *sidebarBridge) query() string {
	if v := br.Snap.Get(); v != nil {
		return v.Query
	}
	return ""
}

// highlightSpansRetained 把命中片段标成强调色/加重/淡底
// (highlightSearchSpans 的 retained 形态)。
func highlightSpansRetained(text, query string, base, accent, mark s.Color) []ui.Span {
	plain := func(t string) ui.Span {
		return ui.Span{Text: t, Style: s.TextColor(base)}
	}
	runes := []rune(text)
	q := []rune(strings.TrimSpace(query))
	if len(q) == 0 || len(runes) == 0 {
		return []ui.Span{plain(text)}
	}
	var spans []ui.Span
	plainStart := 0
	for i := 0; i < len(runes); {
		idx := indexFold(runes[i:], q)
		if idx < 0 {
			break
		}
		matchStart := i + idx
		if matchStart > plainStart {
			spans = append(spans, plain(string(runes[plainStart:matchStart])))
		}
		spans = append(spans, ui.Span{
			Text: string(runes[matchStart : matchStart+len(q)]),
			Style: s.Of(s.TextColor(accent), s.FontWeight(s.Weight(600)),
				s.Background(mark), s.Radius(3)),
		})
		i = matchStart + len(q)
		plainStart = i
	}
	if plainStart < len(runes) {
		spans = append(spans, plain(string(runes[plainStart:])))
	}
	return spans
}

// iconButton 是侧栏小图标键(28×28,悬停/选中灰底)。
func (br *sidebarBridge) iconButton(icon *ui.SVG, label string, active bool, onClick func()) {
	tk := br.Tk
	rkit.FocusRing(ui.ButtonBase()).Label(label).Tooltip(label).OnClick(onClick).Style(
		s.Width(28), s.Height(28), s.Radius(4), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if active {
				return s.Of(s.Background(design.SelectedSurface(t)),
					s.TextColor(t.Text))
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.Hover(s.Background(design.HoverSurface(t))))
		}),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(15), s.Height(15), s.NoShrink(true))
	})
}

// footerView 是侧栏底部:任务(运行中计数徽标)/记忆/插件入口+用户区(点开
// 用户菜单浮层)。
func (br *sidebarBridge) footerView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.NoShrink(true), s.Justify(s.Start)).Children(func() {
		rkit.Divider(tk)
		// 队列入口常驻占位(UED 批3):计数归零也不消失,
		// 下方任务/记忆/插件不随条目到达整体位移跳动;
		// 无待消费时无徽标,点开可确认已送达/已清空。
		br.footerRow(lucide.ListOrdered(), "队列", queueScopeNote,
			func(v *sidebarSnapshot) bool { return false },
			func(v *sidebarSnapshot) string {
				if v.QueueCount > 0 {
					return strconv.Itoa(v.QueueCount)
				}
				return ""
			}, true, func() {
				u.openQueueModal()
				br.inv()
			})
		br.footerRow(lucide.ListTodo(), "任务", "",
			func(v *sidebarSnapshot) bool { return v.TaskPage },
			func(v *sidebarSnapshot) string {
				if v.TaskRunning > 0 {
					return strconv.Itoa(v.TaskRunning)
				}
				return ""
			}, true, func() {
				u.openTaskPage()
				br.inv()
			})
		br.footerRow(lucide.Database(), "记忆", "",
			func(v *sidebarSnapshot) bool { return v.MemoryPage },
			nil, false, func() {
				u.openMemoryPage()
				br.inv()
			})
		br.footerRow(lucide.Puzzle(), "插件", "",
			func(v *sidebarSnapshot) bool { return v.PluginTrayUp },
			func(v *sidebarSnapshot) string { return strconv.Itoa(v.PluginCount) },
			false, func() {
				u.pluginTrayUp = !u.pluginTrayUp
				br.inv()
			})
		ui.Row().Style(s.NoShrink(true), s.Padding(spaceLG),
			s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
			br.userButton(u, false)
		})
	})
}

// footerRow 是底部入口行:图标+文字+尾随计数/徽标。
func (br *sidebarBridge) footerRow(icon *ui.SVG, label, tip string,
	active func(*sidebarSnapshot) bool,
	trailing func(*sidebarSnapshot) string, badge bool, onClick func()) {
	tk := br.Tk
	ui.Row().Style(s.NoShrink(true),
		s.Padding(style.Pad(spaceMD, spaceLG, 0, spaceLG)),
		s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
		btn := rkit.FocusRing(ui.ButtonBase()).Label(label).OnClick(onClick)
		if tip != "" {
			btn.Tooltip(tip)
		}
		btn.Style(
			s.Grow(1), s.MinWidth(0), s.MinHeight(28),
			s.Padding(style.Pad(spaceSM, spaceSM, spaceSM, spaceMD)),
			s.Radius(6), s.Gap(spaceLG), s.Direction(s.Horizontal),
			s.Align(s.Center), s.Width(s.Fill),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if v := br.Snap.Get(); v != nil && active(v) {
					return s.Background(design.SelectedSurface(t))
				}
				return s.Hover(s.Background(design.HoverSurface(t)))
			}),
		).Children(func() {
			ui.Icon(icon).Style(s.Width(15), s.Height(15), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			ui.Text(label).Style(s.FontSize(13), s.SingleLine(true),
				s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			if trailing != nil {
				if badge {
					ui.Show(func() bool {
						v := br.Snap.Get()
						return v != nil && trailing(v) != ""
					}, func() {
						ui.Row().Style(s.MinWidth(18), s.Height(18),
							s.PaddingX(5), s.Radius(9), s.NoShrink(true),
							s.Align(s.Center), s.Justify(s.Center),
							rkit.Bg(tk, func(t *theme.Tokens) s.Color {
								return t.Primary
							})).Children(func() {
							ui.Text(func() string {
								if v := br.Snap.Get(); v != nil {
									return trailing(v)
								}
								return ""
							}).Style(s.FontSize(12), s.FontWeight(s.Weight(600)),
								s.SingleLine(true),
								s.TextColor(s.Hex("#FFFFFF")))
						})
					})
				} else {
					ui.Text(func() string {
						if v := br.Snap.Get(); v != nil {
							return trailing(v)
						}
						return ""
					}).Style(s.FontSize(fontCaption), s.SingleLine(true),
						s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
					ui.Icon(lucide.ChevronRight()).Style(s.Width(14),
						s.Height(14), s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				}
			}
		})
	})
}

// userButton 是用户区入口+菜单浮层(宽侧栏带名字,图标轨
// 只头像;菜单内容共用)。
func (br *sidebarBridge) userButton(u *UI, rail bool) {
	tk := br.Tk
	anchor := rkit.FocusRing(ui.ButtonBase()).Label(func() string {
		if v := br.Snap.Get(); v != nil {
			return v.UserName
		}
		return ""
	}).OnClick(func() {
		u.userMenu = !u.userMenu
		br.inv()
	})
	if rail {
		anchor.Style(
			s.Width(sidebarRailWidth), s.Height(38), s.NoShrink(true),
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Justify(s.Center), s.Cursor(s.CursorPointer),
		).Children(func() {
			ui.Row().Style(s.Width(40), s.Height(34), s.Radius(6),
				s.Align(s.Center), s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if v := br.Snap.Get(); v != nil && v.UserMenu {
						return s.Background(design.SelectedSurface(t))
					}
					return s.Hover(s.Background(design.HoverSurface(t)))
				})).Children(func() {
				tonedIconRetained(tk, lucide.UserRound(), 22)
			})
		})
	} else {
		anchor.Style(
			s.Grow(1), s.MinWidth(0), s.Gap(spaceLG),
			s.Padding(style.Pad(spaceSM, spaceSM, spaceSM, spaceMD)),
			s.Radius(4), s.Direction(s.Horizontal), s.Align(s.Center),
			s.Width(s.Fill), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if v := br.Snap.Get(); v != nil && v.UserMenu {
					return s.Background(design.SelectedSurface(t))
				}
				return s.Hover(s.Background(design.HoverSurface(t)))
			}),
		).Children(func() {
			tonedIconRetained(tk, lucide.UserRound(), 26)
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.UserName
				}
				return ""
			}).Style(s.FontSize(13), s.FontWeight(s.Weight(500)),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.DynamicOn(func() bool {
				v := br.Snap.Get()
				return v != nil && v.UserMenu
			}, func(open bool) {
				icon := lucide.ChevronUp()
				if open {
					icon = lucide.ChevronDown()
				}
				ui.Icon(icon).Style(s.Width(14), s.Height(14),
					s.NoShrink(true),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextTertiary
					}))
			})
		})
	}
	br.userMenuPopover(u, anchor)
}

// userMenuPopover 是用户菜单单层浮层:锚点上方展开,点外/
// Esc 关闭经 Watch 写回宿主;只放原生功能,插件在底部面板。
func (br *sidebarBridge) userMenuPopover(u *UI, anchor ui.Element) {
	tk := br.Tk
	ui.Watch(func() bool { return br.userOpen.Get() }, func(v, prev bool) {
		if prev && !v && !br.syncing {
			u.userMenu = false
			br.inv()
		}
	})
	ui.PopoverBase(anchor, br.userOpen, func(panel ui.Element) {
		panel.Style(s.Dynamic(func() s.Attr {
			t := tk.Get()
			width := float32(224)
			if v := br.Snap.Get(); v != nil && v.MenuWidth > 0 {
				width = v.MenuWidth
			}
			return s.Of(s.Width(width), s.Padding(spaceSM), s.Radius(6),
				s.Background(t.BgElevated),
				s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}))
		panel.Children(func() {
			ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				br.menuRow(lucide.CPU(), "供应商", "模型", func() {
					u.openProviderSettings()
				})
				br.menuRow(lucide.SlidersHorizontal(), "常规设置", "偏好与外观", func() {
					u.requestOpenSettings()
				})
				br.menuRow(lucide.ScrollText(), "运行日志", "宿主 / 机器人", func() {
					u.openLogs()
				})
				br.menuRow(lucide.Database(), "记忆", "统一记忆", func() {
					u.openMemoryPage()
				})
				// 固定明暗皮肤不显示点了没变化的明暗入口。
				ui.DynamicOn(func() string {
					v := br.Snap.Get()
					if v == nil || v.SkinFixed {
						return ""
					}
					if v.Dark {
						return "dark"
					}
					return "light"
				}, func(mode string) {
					if mode == "" {
						return
					}
					icon, hint := lucide.Moon(), "浅色"
					if mode == "dark" {
						icon, hint = lucide.Sun(), "深色"
					}
					// 明暗切换不关菜单:切完还要能切回来(旧口径)。
					br.menuRowKeep(icon, "明暗切换", hint, func() {
						u.toggleTheme(br.hostCtx)
					})
				})
			})
		})
	}, ui.Placement{
		Side: ui.SideTop, Align: s.Start, Offset: 6, EdgeMargin: 8,
		SwallowOutside: true,
	})
}

func (br *sidebarBridge) menuRow(icon *ui.SVG, title, hint string, onClick func()) {
	br.menuRowMode(icon, title, hint, false, onClick)
}

// menuRowKeep 是不关菜单的行(明暗切换)。
func (br *sidebarBridge) menuRowKeep(icon *ui.SVG, title, hint string, onClick func()) {
	br.menuRowMode(icon, title, hint, true, onClick)
}

func (br *sidebarBridge) menuRowMode(icon *ui.SVG, title, hint string, keepOpen bool, onClick func()) {
	tk := br.Tk
	rkit.FocusRing(ui.ButtonBase()).Label(title).OnClick(func() {
		onClick()
		if !keepOpen {
			br.userOpen.Set(false)
		}
		br.inv()
	}).Style(
		s.Gap(spaceLG), s.Align(s.Center), s.PaddingY(spaceSM),
		s.PaddingX(spaceLG), s.MinHeight(28), s.Radius(4),
		s.Direction(s.Horizontal), s.Width(s.Fill),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Hover(s.Background(design.HoverSurface(t)))
		}),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(15), s.Height(15), s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		ui.Text(title).Style(s.FontSize(13), s.SingleLine(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Box().Style(s.Grow(1))
		if hint != "" {
			ui.Text(hint).Style(s.FontSize(fontCaption),
				s.SingleLine(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		}
	})
}

// ---- 窄窗图标轨视图 ----

func (br *sidebarBridge) railView(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.Width(sidebarRailWidth), s.Height(s.Fill),
		s.PaddingY(spaceLG), s.Gap(spaceSM), s.Align(s.Center),
		s.Justify(s.Start)).Children(func() {
		ui.Image(func() ui.ImageSource { return AppLogo() }).Label("A哒 Logo").Style(
			s.Width(22), s.Height(22), s.Radius(6), s.NoShrink(true))
		ui.Box().Style(s.Height(1), s.Width(32), s.NoShrink(true),
			rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.BorderSecondary }))
		ui.DynamicOn(func() string {
			if v := br.Snap.Get(); v != nil {
				return v.CreateLabel
			}
			return ""
		}, func(label string) {
			br.railCreateButton(u, label)
		})
		// 窄轨模式分段(设计稿 B):两枚模式图标上下排,
		// radiogroup 上下/Home/End 移焦点并同步选中。
		ui.Column().Label("创建模式").Role(ui.RoleRadioGroup).
			FocusGroup(ui.Vertical).Style(
			s.Gap(spaceSM), s.Align(s.Center), s.Justify(s.Start),
			s.NoShrink(true),
		).Children(func() {
			br.railModeButton(u, false)
			br.railModeButton(u, true)
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
			s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Gap(spaceSM), s.Align(s.Center),
				s.Justify(s.Start), s.Width(s.Fill)).Children(func() {
				ui.For(func() []railBotSnap {
					if v := br.Snap.Get(); v != nil {
						return v.RailBots
					}
					return nil
				}, func(b railBotSnap) string {
					return fmt.Sprintf("rail-bot-%d", b.ID)
				}, func(b railBotSnap) {
					br.railBotButton(u, b)
				})
				br.railButton(lucide.Search(), "搜索对话",
					func() bool { v := br.Snap.Get(); return v != nil && v.RailSearch }, func() {
						u.railSearch = !u.railSearch
						if u.railSearch {
							u.focusSearch = true
						}
						br.inv()
					})
			})
		})
		br.railQueueButton(u)
		br.railTaskButton(u)
		br.railButton(lucide.Database(), "记忆",
			func() bool { v := br.Snap.Get(); return v != nil && v.MemoryPage }, func() {
				u.openMemoryPage()
				br.inv()
			})
		br.railButton(lucide.Puzzle(), "插件",
			func() bool { v := br.Snap.Get(); return v != nil && v.PluginTrayUp }, func() {
				u.pluginTrayUp = !u.pluginTrayUp
				br.inv()
			})
		br.userButton(u, true)
	})
}

// railButton 是图标轨一枚图标键:40×34 命中面,选中/悬停灰底。
// active 是绑定函数,在 Dynamic 样式内读快照求值——旧版
// 构建时捕获 bool,窄轨只在宽窄切换时重建,搜索/记忆/
// 插件选中底过期不跟随(UED 批5,M7)。
func (br *sidebarBridge) railButton(icon *ui.SVG, label string, active func() bool, onClick func()) {
	tk := br.Tk
	rkit.FocusRing(ui.ButtonBase()).Label(label).Tooltip(label).OnClick(onClick).Style(
		s.Width(sidebarRailWidth), s.Height(38), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Justify(s.Center), s.Cursor(s.CursorPointer),
	).Children(func() {
		ui.Row().Style(s.Width(40), s.Height(34), s.Radius(6),
			s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if active != nil && active() {
					return s.Of(s.Background(design.SelectedSurface(t)),
						s.TextColor(t.Text))
				}
				return s.Of(s.TextColor(t.TextSecondary),
					s.Hover(s.Background(design.HoverSurface(t))))
			})).Children(func() {
			ui.Icon(icon).Style(s.Width(17), s.Height(17), s.NoShrink(true))
		})
	})
}

// railCreateButton 是图标轨实心新建键(设计稿 B):中性实心
// 与宽侧栏主按钮同口径,label 随模式变进无障碍名/tooltip。
func (br *sidebarBridge) railCreateButton(u *UI, label string) {
	tk := br.Tk
	rkit.FocusRing(ui.ButtonBase()).Label(label).Tooltip(label).OnClick(func() {
		u.openBotDialog()
		br.inv()
	}).Style(
		s.Width(sidebarRailWidth), s.Height(38), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Justify(s.Center), s.Cursor(s.CursorPointer),
	).Children(func() {
		ui.Row().Style(s.Width(40), s.Height(34), s.Radius(6),
			s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgSolid),
					s.TextColor(t.BgContainer),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(s.Transparent), s.BorderStyle(s.Solid),
					s.Hover(s.Background(t.BgSolidHover)),
					s.Pressed(s.Background(t.BgSolidActive)),
					s.Focused(s.BorderColor(t.Primary)))
			})).Children(func() {
			ui.Icon(lucide.Plus()).Style(s.Width(17), s.Height(17),
				s.NoShrink(true))
		})
	})
}

// railModeButton 是图标轨一枚模式图标:选中灰底+靛蓝图标,
// 未选次级色悬停灰底;焦点环主色描边(边宽常驻不跳版)。
func (br *sidebarBridge) railModeButton(u *UI, agent bool) {
	tk := br.Tk
	label, icon, tip := "创建模式：机器人", lucide.Bot(), "机器人模式：先回复、后台执行、最后汇报（创建后定性固定）"
	if agent {
		label, icon, tip = "创建模式：AGENT", lucide.Terminal(), "AGENT 模式：在当前对话里直接执行（创建后定性固定）"
	}
	btn := rkit.FocusRing(ui.ButtonBase()).Label(label).Tooltip(tip).Role(ui.RoleRadio)
	ui.Effect(func() { btn.Checked(br.agentMode() == agent) })
	btn.OnClick(func() { br.setCreateMode(u, agent) })
	btn.OnKey(func(ev ui.KeyEvent) bool {
		if ev.Mods != 0 {
			return false
		}
		switch ev.Key {
		case ui.KeyUp, ui.KeyHome:
			br.setCreateMode(u, false)
		case ui.KeyDown, ui.KeyEnd:
			br.setCreateMode(u, true)
		}
		return false // 放行:FocusGroup 负责把焦点移到目标图标
	})
	btn.Style(
		s.Width(sidebarRailWidth), s.Height(38), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Justify(s.Center), s.Cursor(s.CursorPointer),
	).Children(func() {
		ui.Row().Style(s.Width(40), s.Height(34), s.Radius(6),
			s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if br.agentMode() == agent {
					return s.Of(
						s.Background(design.SelectedSurface(t)),
						s.TextColor(t.Primary),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(s.Transparent),
						s.BorderStyle(s.Solid),
						s.Focused(s.BorderColor(t.Primary)))
				}
				return s.Of(s.TextColor(t.TextSecondary),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(s.Transparent), s.BorderStyle(s.Solid),
					s.Hover(s.Background(design.HoverSurface(t)),
						s.TextColor(t.Text)),
					s.Focused(s.BorderColor(t.Primary)))
			})).Children(func() {
			ui.Icon(icon).Style(s.Width(17), s.Height(17),
				s.NoShrink(true))
		})
	})
}

func (br *sidebarBridge) railBotButton(u *UI, b railBotSnap) {
	tk := br.Tk
	btn := rkit.FocusRing(ui.ButtonBase()).Label(b.Name).
		Tooltip(b.Name+" · "+botStateLabel(app.BotState(b.State))).
		OnClick(func() {
			u.closeHostPages()
			u.App.OpenBotChat(b.ID)
			br.inv()
		}).Style(
		s.Width(sidebarRailWidth), s.Height(38), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.Position(s.Relative),
	)
	btn.Children(func() {
		if b.Active {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0),
				s.Top(5), s.Bottom(5), s.Width(2), s.Radius(1),
				rkit.Bg(tk, func(t *theme.Tokens) s.Color { return t.Primary }))
		}
		ui.Box().Style(s.Width(40), s.Height(34), s.Radius(6),
			s.Position(s.Relative),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if b.Active {
					return s.Background(design.SelectedSurface(t))
				}
				return s.Hover(s.Background(design.HoverSurface(t)))
			})).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill),
				s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				botAvatarRetained(tk, b.Icon, b.Color, 20)
			})
			ui.Box().Label("状态："+botStateLabel(app.BotState(b.State))).
				Tooltip("状态："+botStateLabel(app.BotState(b.State))).
				Style(s.Position(s.Absolute), s.Right(5),
					s.Top(4), s.Width(6), s.Height(6), s.Radius(3),
					s.Dynamic(func() s.Attr {
						return s.Background(botStateColor(tk.Get(),
							app.BotState(b.State)))
					}))
		})
	})
	attachContextMenu(btn, b.Menu, func(key string) {
		u.botMenuAction(br.hostCtx, b.ID, key)
	})
}

// railQueueButton 是窄轨队列入口（任务上方）：队列图标+
// 待消费计数徽标，点击开队列明细弹窗；常驻占轨不跳动,
// 无待消费时只无徽标。
func (br *sidebarBridge) railQueueButton(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return strconv.Itoa(v.QueueCount) + "|" + v.QueueTitle
	}, func(string) {
		v := br.snap()
		if v == nil {
			return
		}
		label := "队列"
		if v.QueueTitle != "" && v.QueueTitle != "队列" {
			label = "队列：" + v.QueueTitle
		}
		label += "。" + queueScopeNote
		rkit.FocusRing(ui.ButtonBase()).Label("队列").Tooltip(label).
			OnClick(func() {
				u.openQueueModal()
				br.inv()
			}).Style(
			s.Width(sidebarRailWidth), s.Height(38), s.NoShrink(true),
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Justify(s.Center), s.Cursor(s.CursorPointer),
		).Children(func() {
			ui.Box().Style(s.Width(40), s.Height(34), s.Radius(6),
				s.Position(s.Relative),
				s.Dynamic(func() s.Attr {
					return s.Hover(s.Background(design.HoverSurface(tk.Get())))
				})).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill),
					s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(lucide.ListOrdered()).Style(s.Width(17), s.Height(17),
						s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				})
				if v.QueueCount > 0 {
					ui.Row().Style(s.Position(s.Absolute), s.Right(0),
						s.Top(-4), s.MinWidth(18), s.Height(18),
						s.PaddingX(5), s.Radius(9), s.NoShrink(true),
						s.Align(s.Center), s.Justify(s.Center),
						rkit.Bg(tk, func(t *theme.Tokens) s.Color {
							return t.Primary
						})).Children(func() {
						ui.Text(strconv.Itoa(v.QueueCount)).Style(
							s.FontSize(12), s.FontWeight(s.Weight(600)),
							s.SingleLine(true), s.TextColor(s.Hex("#FFFFFF")))
					})
				}
			})
		})
	})
}

func (br *sidebarBridge) railTaskButton(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return fmt.Sprintf("%v|%d", v.TaskPage, v.TaskRunning)
	}, func(string) {
		v := br.snap()
		if v == nil {
			return
		}
		label := "任务"
		if v.TaskRunning > 0 {
			label += "（" + strconv.Itoa(v.TaskRunning) + " 个运行中）"
		}
		rkit.FocusRing(ui.ButtonBase()).Label("任务").Tooltip(label).
			OnClick(func() {
				u.openTaskPage()
				br.inv()
			}).Style(
			s.Width(sidebarRailWidth), s.Height(38), s.NoShrink(true),
			s.Direction(s.Horizontal), s.Align(s.Center),
			s.Justify(s.Center), s.Cursor(s.CursorPointer),
		).Children(func() {
			ui.Box().Style(s.Width(40), s.Height(34), s.Radius(6),
				s.Position(s.Relative),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if v.TaskPage {
						return s.Background(design.SelectedSurface(t))
					}
					return s.Hover(s.Background(design.HoverSurface(t)))
				})).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill),
					s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(lucide.ListTodo()).Style(s.Width(17), s.Height(17),
						s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				})
				if v.TaskRunning > 0 {
					ui.Row().Style(s.Position(s.Absolute), s.Right(0),
						s.Top(-4), s.MinWidth(18), s.Height(18),
						s.PaddingX(5), s.Radius(9), s.NoShrink(true),
						s.Align(s.Center), s.Justify(s.Center),
						rkit.Bg(tk, func(t *theme.Tokens) s.Color {
							return t.Primary
						})).Children(func() {
						ui.Text(strconv.Itoa(v.TaskRunning)).Style(
							s.FontSize(12), s.FontWeight(s.Weight(600)),
							s.SingleLine(true), s.TextColor(s.Hex("#FFFFFF")))
					})
				}
			})
		})
	})
}

// railSearchView 是图标轨搜索浮层:贴轨右侧单层面板,点外/
// Esc 关闭,选会话后自动关。
func (br *sidebarBridge) railSearchView(u *UI) {
	tk := br.Tk
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill),
		s.Position(s.Relative)).Children(func() {
		ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0),
			s.Right(0), s.Bottom(0)).OnClick(func() {
			u.railSearch = false
			br.inv()
		})
		ui.Column().Style(s.Position(s.Absolute),
			s.Left(sidebarRailWidth+8), s.Top(96),
			s.Width(280), s.Height(440), s.MaxHeight(s.Percent(80)),
			s.Padding(spaceLG), s.Gap(spaceLG), s.Radius(6),
			s.Justify(s.Start),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgElevated),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.BorderSecondary), s.BorderStyle(s.Solid))
			})).Children(func() {
			br.searchView(u, true)
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
				s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
					s.Justify(s.Start)).Children(func() {
					br.rowsView(u, true)
				})
			})
		})
	})
}

// markRunningSpinner 在有会话生成时标记 spinner 活跃:
// 动画靠持续请求帧推进(旧 旧对账 Spin 同口径),停了就静下来。
func (u *UI) markRunningSpinner(c *hostui.Context, snap *sidebarSnapshot) {
	for _, r := range snap.Rows {
		if r.Running {
			c.MarkSpinnerActive()
			return
		}
	}
	for _, r := range snap.RailRows {
		if r.Running {
			c.MarkSpinnerActive()
			return
		}
	}
}
