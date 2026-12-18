package ui

import (
	"strconv"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/motion"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// 侧栏留出足够宽度，让较长的对话标题也不至于挤到对话区。
const (
	sidebarMin     = 240
	sidebarMax     = 360
	sidebarDefault = 276
)

type sessionGroup struct {
	label string
	items []*app.Session
}

// sidebar 是对话来源列表：添加机器人、搜索框、机器人分组和对话，新的在前。
func (u *UI) sidebar(c *mui.Context) {
	layout.DraggablePanel(c, &u.sidebarWidth, &u.sidebarOpen, layout.DraggablePanelProps{
		Placement: layout.Left,
		MinSize:   sidebarMin,
		MaxSize:   sidebarMax,
		NoToggle:  true,
		NoBorder:  true,
	}, func() {
		tk := theme.TokensOf(c)
		// 搜索框默认收起,但 Ctrl/⌘+K 仍要能直接打开它。
		if mods, key, ok := display.HotkeyBinding("mod+k", display.HotkeyAuto); ok && c.Shortcut(mods, key) {
			u.searchOpen = true
		}
		mui.Column(c).Fill().TextColor(tk.TextSecondary).Children(func() {
			u.sidebarHeader(c)
			if u.searchOpen || strings.TrimSpace(u.query) != "" {
				u.sidebarSearch(c)
			}
			mui.Scroll(c).Grow(1).Basis(0).Children(func() {
				mui.Column(c).PaddingX(spaceSM).PaddingY(spaceSM).Gap(space2XL).Children(func() {
					u.teamSection(c)
					u.botSection(c)
					if strings.TrimSpace(u.query) != "" || len(u.App.Bots) == 0 {
						u.sessionSections(c)
					}
				})
			})
			u.sidebarFooter(c)
		})
	})
}

// sidebarHeader 是侧栏顶部工作行:标题 + 全部收起/搜索 + 一个可切换的
// 新建按钮。旧的导入入口已移除,添加机器人与新建项目组共用一个分段按钮。
func (u *UI) sidebarHeader(c *mui.Context) {
	tk := theme.TokensOf(c)
	mui.Row(c).Shrink(0).Padding(spaceLG, space10, spaceSM, space10).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		kit.Text(c, "机器人", display.TextProps{Type: display.TextSecondary, FontSize: 12, Strong: true})
		mui.Spacer(c)
		u.sidebarIconButton(c, tk, lucide.ListCollapse(), "全部收起", false, u.collapseAllSidebar)
		u.sidebarIconButton(c, tk, lucide.Search(), "搜索对话 (Ctrl+K)", u.searchOpen, func() {
			if u.searchOpen {
				u.searchOpen = false
				u.query = ""
			} else {
				u.searchOpen = true
			}
		})
		u.sidebarCreateSwitch(c, tk)
	})
}

// sidebarCreateSwitch 把原来分散在「机器人」「项目组」两行末尾的添加按钮
// 合并为一个可切换的按钮:主段执行当前目标(添加机器人 / 新建项目组),
// 右侧双箭头在两种目标间切换。默认是添加机器人,和旧入口保持一致的直达操作。
func (u *UI) sidebarCreateSwitch(c *mui.Context, tk *theme.Tokens) {
	label := "添加机器人"
	toggleLabel := "切换为新建项目组"
	if u.createTeamMode {
		label = "新建项目组"
		toggleLabel = "切换为添加机器人"
	}
	group := mui.Row(c).Height(28).Shrink(0).AlignItems(mui.Center).Radius(tk.BorderRadius).
		Background(tk.PrimaryBg).Border(1, tk.PrimaryBorder)
	group.Children(func() {
		main := mui.ButtonBase(c).Label(label).Height(26).PaddingX(7).Gap(spaceSM).
			Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
		if main.Hovered() {
			main.Background(tk.PrimaryBgHover)
		}
		main.Children(func() {
			mui.Icon(c, lucide.Plus()).FontSize(13).TextColor(tk.Primary).Shrink(0)
			mui.Text(c, label).FontSize(fontCaption).FontWeight(600).TextColor(tk.Text).SingleLine()
		})
		if main.Clicked() {
			if u.createTeamMode {
				u.openTeamDialog(c)
			} else {
				u.openBotDialog()
			}
		}
		mui.Box(c).Width(1).Height(14).Shrink(0).Background(tk.PrimaryBorder)
		toggle := mui.ButtonBase(c).Label(toggleLabel).Size(22, 26).Shrink(0).Center().
			Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
		if toggle.Hovered() {
			toggle.Background(tk.PrimaryBgHover)
		}
		toggle.Children(func() {
			mui.Icon(c, lucide.ChevronsUpDown()).FontSize(13).TextColor(tk.Primary)
		})
		kit.Tooltip(c, toggle, toggleLabel, overlay.TooltipProps{})
		if toggle.Clicked() {
			u.createTeamMode = !u.createTeamMode
		}
	})
}

// collapseAllSidebar 收起侧栏里所有可展开的分组：项目组只留组行（组员隐藏）、
// 机器人只留机器人行（会话隐藏），并把「展开其余 N 个会话」和归档分组也收回。
// 侧栏的全部展开状态只活在当前界面实例里，New 时调用它保证每次打开都先全收起。
func (u *UI) collapseAllSidebar() {
	if u.teamCollapsed == nil {
		u.teamCollapsed = map[int]bool{}
	}
	if u.botCollapsed == nil {
		u.botCollapsed = map[int]bool{}
	}
	for _, t := range u.App.Teams {
		if t != nil {
			u.teamCollapsed[t.ID] = true
		}
	}
	for _, b := range u.App.Bots {
		if b != nil {
			u.botCollapsed[b.ID] = true
		}
	}
	u.botExpanded = map[int]bool{}
	u.archiveOpen = false
}

// sidebarIconButton 是侧栏顶部的小图标按钮;hover 时加底色,tooltip 说明动作。
func (u *UI) sidebarIconButton(c *mui.Context, tk *theme.Tokens, icon *mui.SVG, label string, active bool, onClick func()) {
	b := mui.ButtonBase(c).Label(label).Size(24, 24).Center().
		Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer)
	if active || b.Hovered() {
		b.Background(tk.FillTertiary)
	}
	b.Children(func() {
		col := tk.TextSecondary
		if active {
			col = tk.Text
		}
		mui.Icon(c, icon).FontSize(15).TextColor(col)
	})
	kit.Tooltip(c, b, label, overlay.TooltipProps{})
	if b.Clicked() {
		onClick()
	}
}

func (u *UI) sidebarSearch(c *mui.Context) {
	mui.Box(c).Shrink(0).Padding(0, space10, spaceMD, space10).Children(func() {
		// Onevra TextBox:前置放大镜、暖色表面与聚焦描边;快捷键入口仍由
		// 标题栏搜索图标与 Ctrl/⌘+K 全局快捷键提供。
		components.TextBox(c, &u.query, components.TextBoxOptions{LeadingIcon: lucide.Search()}).
			Label("搜索对话").Placeholder("搜索对话").FillWidth()
	})
}

// sessionSections 是无机器人时/搜索时的平铺会话列表。
//
// 正常状态下会话挂在对应机器人行下面(见 botSection);这里只负责
// 「搜索结果」与没有机器人时的兜底,避免两种导航结构同时出现。
func (u *UI) sessionSections(c *mui.Context) {
	tk := theme.TokensOf(c)
	active := ""
	if s := u.App.Current(); s != nil {
		active = keyOf(s.ID)
	}
	u.sessionGroupsBlock(c, tk, groupSessions(u.App.Sessions, u.query, c.Now()), 0, active)
}

// sessionGroupsBlock 画一组「分组标题 + 会话行」;indent 用于机器人下的二级目录。
func (u *UI) sessionGroupsBlock(c *mui.Context, tk *theme.Tokens, groups []sessionGroup, indent float32, active string) {
	nonEmpty := make([]sessionGroup, 0, len(groups))
	for _, g := range groups {
		if len(g.items) > 0 {
			nonEmpty = append(nonEmpty, g)
		}
	}
	for _, g := range nonEmpty {
		// 只有「今天」一组时不再画分组标题,把一行高度让给会话本身;
		// 多组(置顶/更早/归档)仍保留标题,否则无法区分。
		if len(nonEmpty) > 1 || g.label != "今天" {
			u.sessionGroupHeader(c, tk, g.label, len(g.items), indent, g.label == "归档")
		}
		if g.label == "归档" && !u.archiveOpen {
			continue
		}
		mui.Column(c).Gap(spaceXS).AlignSelf(mui.Stretch).Padding(0, 0, 0, indent).Children(func() {
			for _, s := range g.items {
				if u.sessionRow(c, tk, s, keyOf(s.ID) == active) {
					// 走统一的切会话入口:主区停在团队汇总/记忆/插件页时也能直接回对话。
					u.SelectConversation(s.ID)
				}
			}
		})
	}
}

func (u *UI) sessionGroupHeader(c *mui.Context, tk *theme.Tokens, label string, count int, indent float32, collapsible bool) {
	labelText := strings.ToUpper(label)
	if collapsible {
		row := mui.ButtonBase(c).Label(label).Row().Gap(spaceSM).AlignItems(mui.Center).
			Padding(spaceMD, spaceLG, spaceXS, 8+indent).Radius(tk.BorderRadiusSM).Cursor(mui.CursorPointer).
			AlignSelf(mui.Stretch)
		if row.Hovered() {
			row.Background(tk.FillTertiary)
		}
		row.Children(func() {
			icon := lucide.ChevronRight()
			if u.archiveOpen {
				icon = lucide.ChevronDown()
			}
			mui.Icon(c, icon).FontSize(12).TextColor(tk.TextTertiary)
			kit.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: fontCaption, Strong: true})
			mui.Spacer(c)
			kit.Text(c, strconv.Itoa(count), display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
		})
		if row.Clicked() {
			u.archiveOpen = !u.archiveOpen
		}
		return
	}
	mui.Row(c).Padding(space10, spaceLG, spaceXS, 8+indent).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		kit.Text(c, labelText, display.TextProps{Type: display.TextSecondary, FontSize: fontCaption, Strong: true})
		mui.Spacer(c)
		kit.Text(c, strconv.Itoa(count), display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
	})
}

var listRowTransition = mui.ElementTransition{Duration: 150 * time.Millisecond, Ease: motion.EaseOut, Colors: true}

// sessionRow 画一行会话:单行标题 + 尾部状态;预览放到 tooltip。
//
// 尾部状态按优先级:正在生成 → loading 动画;有未读 → 「新」;其余 → 相对时间。
// 参考工作区列表的做法,行里只保留标题与状态,减少纵向噪音。
func (u *UI) sessionRow(c *mui.Context, tk *theme.Tokens, s *app.Session, active bool) bool {
	row := mui.ButtonBase(c).Label(s.Title).Row().Gap(spaceLG).AlignItems(mui.Center).
		Justify(mui.Start).MinHeight(30).PaddingY(5).PaddingX(spaceLG).Radius(tk.BorderRadius).
		FontSize(13).AlignSelf(mui.Stretch).Transition(listRowTransition)
	fg := tk.TextSecondary
	switch {
	case active:
		fg = tk.Text
		row.Background(tk.FillSecondary).Cursor(mui.CursorPointer)
	case row.Hovered():
		fg = tk.Text
		row.Background(tk.FillTertiary).Cursor(mui.CursorPointer)
	default:
		row.Cursor(mui.CursorPointer)
	}
	row.TextColor(fg)
	kit.Tooltip(c, row, u.sessionTooltip(s, c.Now()), overlay.TooltipProps{})
	row.Children(func() {
		label := mui.Text(c, s.Title).SingleLine().Grow(1).Basis(0).MinWidth(0)
		if active {
			label.FontWeight(500)
		}
		switch {
		case s.Running():
			// 这一行的「正在运行」就是动画本身:spinner 每帧请求帧,直到这一轮结束。
			kit.Spin(c, feedback.SpinProps{CustomSize: 14}, nil).AlignSelf(mui.Center)
		case s.Unread > 0:
			// 未读是「值得先看」的信号:用主题强调色而不是灰色,并给标题加一点
			// 字重,扫列表时比只多一个「新」字更容易发现。
			label.FontWeight(500)
			mui.Text(c, "新").FontSize(fontCaption).FontWeight(600).TextColor(tk.Primary)
		default:
			kit.Text(c, app.RelativeTime(c.Now(), s.Updated), display.TextProps{Type: display.TextSecondary, FontSize: fontCaption})
		}
	})
	// 右键菜单与会话行、机器人行共用 overlay.ContextMenu:
	// 系统菜单(mui.Menu)由宿主绘制,字体、行高、分隔线与阴影都与窗口内的
	// 机器人菜单不同,两条侧栏行摆在一起就会像两个产品。
	archiveLabel, archiveKey, archiveIcon := "归档", "archive", lucide.Archive()
	if s.Archived {
		archiveLabel, archiveKey, archiveIcon = "取消归档", "unarchive", lucide.ArchiveRestore()
	}
	switch kit.ContextMenu(c, row, overlay.DropdownMenuProps{Items: []overlay.MenuItem{
		{Key: "copy", Label: "复制会话 ID", Icon: lucide.Copy()},
		{Key: "branch", Label: "创建分支", Icon: lucide.GitBranch()},
		{Key: archiveKey, Label: archiveLabel, Icon: archiveIcon},
		{Divider: true},
		{Key: "remove", Label: "移除", Icon: lucide.Trash2(), Danger: true},
	}}) {
	case "copy":
		c.WriteClipboard(strconv.Itoa(s.ID))
		feedback.ShowToast(c, feedback.ToastProps{Title: "已复制会话 ID", Description: "s-" + strconv.Itoa(s.ID), Type: feedback.ToastSuccess})
	case "branch":
		u.branchConversation(c, s)
	case "archive":
		u.App.ArchiveSession(s.ID, true)
	case "unarchive":
		u.App.ArchiveSession(s.ID, false)
	case "remove":
		u.deleteID = s.ID
		u.confirmDel = true
	}
	return row.Clicked()
}

// sessionTooltip 把列表里放不下的内容收进悬停提示:预览、工作目录、时间与运行态。
func (u *UI) sessionTooltip(s *app.Session, now time.Time) string {
	parts := make([]string, 0, 4)
	if preview := strings.TrimSpace(s.Preview); preview != "" {
		parts = append(parts, preview)
	}
	if b := u.botForSession(s); b != nil && b.Workspace != "" {
		parts = append(parts, b.Workspace)
	}
	if s.BranchFromSessionID > 0 {
		parts = append(parts, "分支自会话 #"+strconv.Itoa(s.BranchFromSessionID))
	}
	state := "空闲"
	if s.Running() {
		state = "正在生成"
	}
	parts = append(parts, app.RelativeTime(now, s.Updated)+" · "+state)
	return strings.Join(parts, "\n")
}

func keyOf(id int) string { return "s-" + strconv.Itoa(id) }

func groupSessions(all []*app.Session, query string, now time.Time) []sessionGroup {
	q := strings.ToLower(strings.TrimSpace(query))
	if q != "" {
		var hits []*app.Session
		for _, s := range all {
			if strings.Contains(strings.ToLower(s.Title), q) || strings.Contains(strings.ToLower(s.Preview), q) {
				hits = append(hits, s)
			}
		}
		return []sessionGroup{{label: "搜索结果", items: hits}}
	}
	var pinned, today, earlier, archived []*app.Session
	for _, s := range all {
		switch {
		case s.Archived:
			archived = append(archived, s)
		case s.Pinned:
			pinned = append(pinned, s)
		case now.Sub(s.Updated) < 24*time.Hour:
			today = append(today, s)
		default:
			earlier = append(earlier, s)
		}
	}
	return []sessionGroup{
		{label: "置顶", items: pinned},
		{label: "今天", items: today},
		{label: "更早", items: earlier},
		{label: "归档", items: archived},
	}
}

func (u *UI) sidebarFooter(c *mui.Context) {
	tk := theme.TokensOf(c)
	layout.Divider(c, layout.DividerProps{})
	// 插件入口在用户区上方:插件集中在这一侧,用户菜单只留原生功能。
	// 外边距与下面的用户行对齐,两行左边缘才落在同一条线上。
	mui.Row(c).Shrink(0).Padding(spaceMD, spaceLG, 0, spaceLG).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		u.pluginTrayButton(c, tk)
	})
	mui.Row(c).Shrink(0).Padding(spaceLG).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		// 左下角用户区本身就是入口:点它弹出 Popover,里面分头进供应商、常规设置
		// (其中含 Agent)、运行日志、记忆与明暗切换。
		user := mui.ButtonBase(c).Label(u.App.UserName()).Row().Gap(spaceLG).AlignItems(mui.Center).
			Grow(1).Basis(0).MinWidth(0).Padding(spaceSM, spaceSM, spaceSM, spaceMD).Radius(tk.BorderRadiusSM).
			Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
		if u.userMenu || user.Hovered() {
			user.Background(tk.FillTertiary)
		}
		user.Children(func() {
			userAvatar(c, tk, 26)
			mui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				mui.Text(c, u.App.UserName()).FontSize(13).FontWeight(500).TextColor(tk.Text).SingleLine()
			})
			// 展开时箭头朝下,收起时朝上:同一帧里跟着状态变。
			icon := lucide.ChevronUp()
			if u.userMenu {
				icon = lucide.ChevronDown()
			}
			mui.Icon(c, icon).FontSize(14).TextColor(tk.TextTertiary).Shrink(0)
		})
		if user.Clicked() {
			u.userMenu = !u.userMenu
		}
		mui.Popover(c, user, &u.userMenu, func() {
			mui.Column(c).Gap(spaceXS).Width(300).Padding(spaceSM).Children(func() {
				// 这里只放原生功能。插件(MCP 管理、定时任务、插件列表…)在侧栏底部
				// 的「插件」面板里:自带的与装上去的分开,用户才不会把它们当同类。
				u.menuRow(c, tk, lucide.Cpu(), "供应商", "模型", u.openProviderSettings)
				u.menuRow(c, tk, lucide.SlidersHorizontal(), "常规设置", "名称", u.openSettings)
				u.menuRow(c, tk, lucide.ScrollText(), "运行日志", "宿主 / 机器人", u.openLogs)
				u.menuRow(c, tk, lucide.Database(), "记忆", "统一记忆", u.openMemoryPage)
				icon, hint := lucide.Moon(), "浅色"
				if theme.TokensOf(c).Dark {
					icon, hint = lucide.Sun(), "深色"
				}
				u.menuRow(c, tk, icon, "明暗切换", hint, func() { u.toggleTheme(c) })
			})
		})
	})
}

// menuRow 是 Popover 里的一行入口:图标 + 标题/说明 + 点击回调。
// 行本身是带可访问名字的 ButtonBase,键盘与读屏行为与其它按钮一致。
// menuRow 是 Popover 里的一行入口:左边图标 + 标题,右边一句极短提示。
// 单行、窄高(28),比上下两行的菜单更紧凑;行本身是带可访问名字的 ButtonBase。
func (u *UI) menuRow(c *mui.Context, tk *theme.Tokens, icon *mui.SVG, title, hint string, onClick func()) {
	row := mui.ButtonBase(c).Label(title).Row().Gap(spaceLG).AlignItems(mui.Center).
		PaddingY(spaceSM).PaddingX(spaceLG).MinHeight(28).Radius(tk.BorderRadiusSM).
		Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
	if row.Hovered() {
		row.Background(tk.FillTertiary)
	}
	row.Children(func() {
		mui.Icon(c, icon).FontSize(15).TextColor(tk.TextSecondary).Shrink(0)
		mui.Text(c, title).FontSize(13).TextColor(tk.Text).SingleLine()
		mui.Spacer(c)
		if hint != "" {
			mui.Text(c, hint).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
		}
	})
	if row.Clicked() {
		onClick()
	}
}

// toggleTheme 在浅色/深色之间切换并落盘;跟随系统时按当前实际外观决定切到哪一边。
func (u *UI) toggleTheme(c *mui.Context) {
	dark := theme.TokensOf(c).Dark
	switch u.App.Prefs.Theme {
	case "dark":
		u.App.Prefs.Theme = "light"
	case "light":
		u.App.Prefs.Theme = "dark"
	default:
		if dark {
			u.App.Prefs.Theme = "light"
		} else {
			u.App.Prefs.Theme = "dark"
		}
	}
	_ = u.App.SavePrefs()
}
