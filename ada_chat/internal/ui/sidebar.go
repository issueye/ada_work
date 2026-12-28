package ui

import (
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/lobe/action"
	"ada_chat/internal/lobe/display"
	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/field"
	"ada_chat/internal/lobe/layout"
	"ada_chat/internal/lobe/motion"
	"ada_chat/internal/lobe/overlay"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	components "ada_chat/internal/onevra"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui/kit"
)

// 侧栏留出足够宽度，让较长的对话标题也不至于挤到对话区。
const (
	sidebarMin     = 240
	sidebarMax     = 360
	sidebarDefault = 240
	// sidebarRailWidth 是窄窗图标轨宽度(设计稿约 56px):只留图标,
	// 主区不被完整侧栏挤叠;宽窗恢复完整侧栏。
	sidebarRailWidth = 56
	// sidebarRailBreakpoint 是切到图标轨的窗口宽度断点:窄于它完整
	// 侧栏(≥240)会把主区压到不可读,改图标轨。
	sidebarRailBreakpoint = 900
)

type sessionGroup struct {
	label string
	items []*app.Session
}

// sidebarNarrow 报告当前窗口是否窄到要把侧栏收成图标轨。
func (u *UI) sidebarNarrow(c *mui.Context) bool {
	w, _ := c.Size()
	return w > 0 && w < sidebarRailBreakpoint
}

// sidebar 是对话来源列表：添加机器人、搜索框、机器人分组和对话，新的在前。
// 窄窗收成图标轨(见 sidebar_rail.go),宽窗恢复完整侧栏。
func (u *UI) sidebar(c *mui.Context) {
	if u.sidebarNarrow(c) {
		if !u.sidebarOpen {
			// 轨收起时搜索浮层状态不残留,重开不突然弹浮层。
			u.railSearch = false
		}
		u.sidebarRail(c)
		return
	}
	// 跨宽度残留(评审低 13):窄窗开着搜索浮层时拉宽,浮层
	// 状态清掉,之后再收窄不突然弹回;搜索词保留在宽侧栏
	// 搜索框里可见可清,不静默丢。
	u.railSearch = false
	layout.DraggablePanel(c, &u.sidebarWidth, &u.sidebarOpen, layout.DraggablePanelProps{
		Placement: layout.Left,
		MinSize:   sidebarMin,
		MaxSize:   sidebarMax,
		NoToggle:  true,
		NoBorder:  true,
	}, func() {
		tk := theme.TokensOf(c)
		mui.Column(c).Fill().TextColor(tk.TextSecondary).Children(func() {
			u.sidebarHeader(c)
			u.sidebarCreateGroup(c)
			u.sidebarSearch(c)
			mui.Scroll(c).Grow(1).Basis(0).Children(func() {
				mui.Column(c).PaddingX(spaceSM).PaddingY(spaceSM).Gap(space2XL).Children(func() {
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

// sidebarHeader 是侧栏顶部品牌行：嵌入的 A哒 图标 + 项目名。
// 「全部收起」在机器人列表标题行的右侧。
func (u *UI) sidebarHeader(c *mui.Context) {
	tk := theme.TokensOf(c)
	mui.Column(c).Shrink(0).Children(func() {
		mui.Row(c).Padding(spaceLG, space10, spaceLG, space10).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Image(c, AppLogo()).Size(22, 22).Radius(6).Shrink(0).Label("A哒 Logo")
			mui.Text(c, "A哒").FontSize(14).FontWeight(700).TextColor(tk.Text).SingleLine()
			mui.Spacer(c)
			mui.Text(c, "本地").FontSize(11).TextColor(tk.TextQuaternary).SingleLine()
		})
		mui.Box(c).Height(1).MarginX(space10).Background(tk.BorderSecondary)
	})
}

// sidebarCreateGroup 是侧栏顶部的新建区:左边是创建动作,文案随模式变
// (新建机器人/新建 AGENT);右边是一个无文字 switch,关=机器人模式、
// 开=AGENT 模式。点击左边按当前模式打开创建表单,模式在创建时定性并
// 固定到新机器人的主会话;右键新建旁聊也跟随这个 switch 的当前状态。
// 整行横向铺满侧栏内容区(与搜索框同宽)。
func (u *UI) sidebarCreateGroup(c *mui.Context) {
	tk := theme.TokensOf(c)
	mui.Box(c).Shrink(0).Padding(spaceSM, space10, spaceSM, space10).Children(func() {
		// 去 AI 味:新建区纯文字行,无白底描边卡。
		mui.Row(c).Label("新建操作").FillWidth().AlignItems(mui.Center).Gap(spaceXS).Children(func() {
			// 左边:创建动作。文案随右侧 switch 的模式变。
			create := mui.ButtonBase(c).Label(u.createButtonLabel()).Row().Gap(spaceSM).
				AlignItems(mui.Center).Justify(mui.Start).Grow(1).Basis(0).MinWidth(0).
				MinHeight(28).PaddingX(spaceSM).Radius(6).Cursor(mui.CursorPointer)
			if create.Hovered() {
				create.Background(design.HoverSurface(tk))
			}
			create.Children(func() {
				mui.Icon(c, lucide.Plus()).FontSize(15).TextColor(tk.Text).Shrink(0)
				mui.Text(c, u.createButtonLabel()).FontSize(13).FontWeight(500).
					TextColor(tk.Text).SingleLine()
			})
			if create.Clicked() {
				u.openBotDialog()
			}
			// 右边:无文字 switch。关=机器人模式,开=AGENT 模式;模式名只进
			// 可达性标签与 tooltip,不占可见文字。点它只切换待创建模式,
			// 不创建、不改已有会话(已有会话模式创建时已固定)。
			agent := u.createExecMode() == app.ExecModeAgent
			label := "创建模式：机器人模式，切换为 AGENT 模式"
			if agent {
				label = "创建模式：AGENT 模式，切换为机器人模式"
			}
			sw := components.Switch(c, &agent, label, components.SwitchOptions{HideLabel: true})
			kit.Tooltip(c, sw, label, overlay.TooltipProps{})
			if agent != (u.createExecMode() == app.ExecModeAgent) {
				if agent {
					u.createMode = app.ExecModeAgent
				} else {
					u.createMode = app.ExecModeRobot
				}
				// 记住 switch 选择,重启恢复(落 Prefs)。
				_ = u.App.SetCreateExecMode(u.createMode)
				c.Invalidate()
			}
		})
	})
}

// collapseAllSidebar 收起侧栏里所有可展开的分组：机器人只留机器人行
// （会话隐藏），并把「展开其余 N 个会话」和归档分组也收回。
// 侧栏的全部展开状态只活在当前界面实例里，New 时调用它保证每次打开都先全收起。
func (u *UI) collapseAllSidebar() {
	if u.botCollapsed == nil {
		u.botCollapsed = map[int]bool{}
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
	if active {
		b.Background(design.SelectedSurface(tk))
	} else if b.Hovered() {
		b.Background(design.HoverSurface(tk))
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
		// Onevra TextBox:前置放大镜、暖色表面与聚焦描边。输入框常显；全局
		// Ctrl/⌘+K 通过一次性的 focusSearch 请求把键盘焦点送到这里，Esc 清词。
		input := kit.Input(c, &u.query, field.InputProps{Placeholder: "搜索对话", Prefix: lucide.Search()}).
			Label("搜索对话").FillWidth()
		if u.focusSearch {
			input.Focus()
			u.focusSearch = false
		}
		if input.Focused() && c.Shortcut(0, mui.KeyEscape) {
			u.query = ""
			c.Invalidate()
		}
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
	groups := groupSessions(u.App.Sessions, u.query, c.Now())
	if strings.TrimSpace(u.query) != "" && (len(groups) == 0 || len(groups[0].items) == 0) {
		u.sessionGroupHeader(c, tk, "搜索结果", 0, 0, false)
		u.sidebarSearchEmpty(c, tk)
		return
	}
	u.sessionGroupsBlock(c, tk, groups, 0, active)
}

// sidebarSearchEmpty 是有搜索词但零命中时的空态：说明「发生了什么」，并给出
// 一个可点击的恢复动作，而不是留下一块无法判断是否在加载的空白。
func (u *UI) sidebarSearchEmpty(c *mui.Context, tk *theme.Tokens) {
	mui.Column(c).AlignSelf(mui.Stretch).AlignItems(mui.Center).Gap(spaceMD).
		Padding(space3XL, spaceXL).Children(func() {
		mui.Icon(c, lucide.SearchX()).FontSize(26).TextColor(tk.TextTertiary)
		mui.Text(c, "没有找到相关对话").FontSize(fontLabel).FontWeight(500).TextColor(tk.Text).TextAlign(mui.Center)
		mui.Text(c, "试试更短的标题或正文关键词").FontSize(fontCaption).LineHeight(1.5).
			TextColor(tk.TextTertiary).TextAlign(mui.Center)
		if kit.Button(c, "清除搜索", action.ButtonProps{Size: theme.Small}).Clicked() {
			u.query = ""
			c.Invalidate()
		}
	})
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
				if u.sessionRow(c, tk, s, keyOf(s.ID) == active, g.label == "主会话") {
					// 走统一的切会话入口:主区停在协作/记忆/插件页时也能直接回对话。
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
			row.Background(design.HoverSurface(tk))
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
	// 分组头靠小字号+灰阶与会话行拉开层级,不用卡片/色块:左标签右计数。
	mui.Row(c).Padding(spaceLG, spaceLG, spaceXS, 8+indent).Gap(spaceMD).AlignItems(mui.Center).Children(func() {
		mui.Text(c, labelText).FontSize(11).TextColor(tk.TextTertiary).SingleLine()
		mui.Spacer(c)
		mui.Text(c, strconv.Itoa(count)).FontSize(11).TextColor(tk.TextQuaternary).SingleLine().Shrink(0)
	})
}

var listRowTransition = mui.ElementTransition{Duration: 150 * time.Millisecond, Ease: motion.EaseOut, Colors: true}

// sessionRow 画一行会话:单行标题 + 尾部状态;预览放到 tooltip。
//
// 尾部状态按优先级:正在生成 → loading 动画;有未读 → 「新」;其余 → 相对时间。
// 参考工作区列表的做法,行里只保留标题与状态,减少纵向噪音。
// 层级靠字重与间距:主会话标题 500、旁聊常规,选中行浅灰底+左侧
// 2px 靛蓝条;机器人模式是默认不打标,只有 AGENT 会话带小字标。
// 长标题单行截断(Grow+MinWidth 0),时间/标 Shrink 0 留位不挤叠。
func (u *UI) sessionRow(c *mui.Context, tk *theme.Tokens, s *app.Session, active, main bool) bool {
	row := mui.ButtonBase(c).Label(s.Title).Row().Gap(spaceMD).AlignItems(mui.Center).
		Justify(mui.Start).MinHeight(27).PaddingY(3).PaddingX(spaceLG).Radius(6).
		FontSize(13).AlignSelf(mui.Stretch).Transition(listRowTransition)
	fg := tk.TextSecondary
	switch {
	case active:
		fg = tk.Text
		// 选中行:一档浅灰底,左侧 2px 靛蓝条在 Children 里叠。
		row.Background(design.SelectedSurface(tk)).Cursor(mui.CursorPointer)
	case row.Hovered():
		fg = tk.Text
		row.Background(design.HoverSurface(tk)).Cursor(mui.CursorPointer)
	default:
		row.Cursor(mui.CursorPointer)
	}
	row.TextColor(fg)
	kit.Tooltip(c, row, u.sessionTooltip(s, c.Now()), overlay.TooltipProps{})
	searchMode := strings.TrimSpace(u.query) != ""
	row.Children(func() {
		if active {
			mui.Box(c).Absolute().Left(0).Top(4).Bottom(4).Width(2).Radius(1).
				Background(tk.Primary)
		}
		var label mui.Element
		if searchMode {
			// 搜索结果不再只有原会话标题：在标题下给出正文命中片段，并用
			// 主色下划线/淡底 + 加粗标出关键词，让用户一眼知道为何命中。
			row.MinHeight(48)
			mui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(spaceXS).Children(func() {
				title := mui.RichText(c, highlightSearchSpans(s.Title, u.query, tk.Text, tk.PrimaryTextActive, tk.PrimaryFillTertiary)...).
					FontSize(fontLabel).SingleLine().FillWidth().MinWidth(0)
				if active {
					title.FontWeight(500)
				}
				// 命中在正文时截取关键词周围的上下文；标题命中而正文不含关键词
				// 时仍显示开头摘要，作为识别这条会话的线索。
				if text := strings.TrimSpace(s.Preview); text != "" {
					snippet := searchSnippet(text, u.query, 8, 22)
					mui.RichText(c, highlightSearchSpans(snippet, u.query, tk.TextDescription, tk.PrimaryTextActive, tk.PrimaryFillQuaternary)...).
						FontSize(fontCaption).LineHeight(1.45).MaxLines(2).FillWidth().MinWidth(0)
				}
			})
		} else {
			label = mui.Text(c, s.Title).SingleLine().Grow(1).Basis(0).MinWidth(0)
			if active || main {
				label.FontWeight(500)
			}
		}
		switch {
		case s.Running():
			// 这一行的「正在运行」就是动画本身:spinner 每帧请求帧,直到这一轮结束。
			kit.Spin(c, feedback.SpinProps{CustomSize: 14}, nil).AlignSelf(mui.Center)
		case s.Unread > 0:
			// 未读:标题加粗 + 强调色点(强调色只绑未读等小信号)+ 时间弱化。
			if !searchMode {
				label.FontWeight(600)
			}
			mui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(tk.Primary)
			mui.Text(c, app.RelativeTime(c.Now(), s.Updated)).FontSize(11).
				TextColor(tk.TextTertiary).SingleLine().Shrink(0)
		default:
			mui.Text(c, app.RelativeTime(c.Now(), s.Updated)).FontSize(11).
				TextColor(tk.TextTertiary).SingleLine().Shrink(0)
		}
		// 模式标只给非默认的 AGENT:机器人模式不打标,行尾少一段噪音;
		// 任务会话钉 AGENT,不重复标。标在时间之后(设计稿顺序)。
		if s.TaskID == 0 && !searchMode && u.App.EffectiveExecMode(s) == app.ExecModeAgent {
			mui.Text(c, "AGENT").FontSize(10).TextColor(tk.TextQuaternary).SingleLine().Shrink(0)
		}
	})
	// 右键菜单与会话行、机器人行共用 kit.ContextMenu:窗口已设
	// PopoverMenus,菜单在窗口内按主题自绘,不用操作系统样式。
	archiveLabel, archiveKey, archiveIcon := "归档", "archive", lucide.Archive()
	if s.Archived {
		archiveLabel, archiveKey, archiveIcon = "取消归档", "unarchive", lucide.ArchiveRestore()
	}
	menuItems := []overlay.MenuItem{
		{Key: "copy", Label: "复制会话 ID", Icon: lucide.Copy()},
		{Key: "branch", Label: "创建分支", Icon: lucide.GitBranch()},
	}
	menuItems = append(menuItems, u.sideSessionMenuItems(s)...)
	menuItems = append(menuItems,
		overlay.MenuItem{Key: archiveKey, Label: archiveLabel, Icon: archiveIcon},
		overlay.MenuItem{Divider: true},
		overlay.MenuItem{Key: "remove", Label: "移除", Icon: lucide.Trash2(), Danger: true},
	)
	chosen := kit.ContextMenu(c, row, overlay.DropdownMenuProps{Items: menuItems})
	if u.handleSideSessionAction(c, s, chosen) {
		return false
	}
	switch chosen {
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

// indexFold 在没有大小写敏感的全角/半角统一规则下，用 Unicode 简单折叠
// 比较寻找 needle 在 hay 中的起始 rune 下标；未找到返回 -1。
func indexFold(hay, needle []rune) int {
	if len(needle) == 0 || len(needle) > len(hay) {
		return -1
	}
	for i := 0; i+len(needle) <= len(hay); i++ {
		if strings.EqualFold(string(hay[i:i+len(needle)]), string(needle)) {
			return i
		}
	}
	return -1
}

// searchSnippet 折叠空白后截取关键词附近 before/after 个字符，并在截断处加省略号。
func searchSnippet(text, query string, before, after int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) == 0 {
		return ""
	}
	q := []rune(strings.TrimSpace(query))
	idx := indexFold(runes, q)
	start, end := 0, 0
	if idx < 0 {
		end = before + after + len(q)
	} else {
		start = idx - before
		if start < 0 {
			start = 0
		}
		end = idx + len(q) + after
	}
	if end > len(runes) {
		end = len(runes)
	}
	if start > len(runes) {
		start = len(runes)
	}
	out := string(runes[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out += "…"
	}
	return out
}

// highlightSearchSpans 把 text 中与 query 匹配的片段标成强调色/加重/淡底，
// 其余部分沿用正文色。没有匹配时返回单个普通片段，调用方无需分支。
func highlightSearchSpans(text, query string, base, accent, mark mui.Color) []mui.Span {
	runes := []rune(text)
	q := []rune(strings.TrimSpace(query))
	if len(q) == 0 || len(runes) == 0 {
		return []mui.Span{{Text: text, Color: base}}
	}
	var spans []mui.Span
	plainStart := 0
	for i := 0; i < len(runes); {
		if idx := indexFold(runes[i:], q); idx >= 0 {
			matchStart := i + idx
			if matchStart > plainStart {
				spans = append(spans, mui.Span{Text: string(runes[plainStart:matchStart]), Color: base})
			}
			spans = append(spans, mui.Span{
				Text: string(runes[matchStart : matchStart+len(q)]), Color: accent, Weight: 600,
				Background: mark, Radius: 3,
			})
			i = matchStart + len(q)
			plainStart = i
			continue
		}
		break
	}
	if plainStart < len(runes) {
		spans = append(spans, mui.Span{Text: string(runes[plainStart:]), Color: base})
	}
	return spans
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
	if label := sessionKindLabel(s); label != "" {
		parts = append(parts, label+" · "+execModeLabel(u.App.EffectiveExecMode(s)))
	} else if s.TaskID != 0 {
		parts = append(parts, "任务会话 · "+execModeLabel(u.App.EffectiveExecMode(s)))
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
		u.inboxSidebarButton(c, tk)
	})
	mui.Row(c).Shrink(0).Padding(spaceMD, spaceLG, 0, spaceLG).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		u.memorySidebarButton(c, tk)
	})
	mui.Row(c).Shrink(0).Padding(spaceMD, spaceLG, 0, spaceLG).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		u.pluginTrayButton(c, tk)
	})
	mui.Row(c).Shrink(0).Padding(spaceLG).Gap(spaceSM).AlignItems(mui.Center).Children(func() {
		// 左下角用户区本身就是入口:点它弹出 Popover,里面分头进供应商、常规设置
		// (其中含 Agent)、运行日志、记忆与明暗切换。
		user := mui.ButtonBase(c).Label(u.App.UserName()).Row().Gap(spaceLG).AlignItems(mui.Center).
			Grow(1).Basis(0).MinWidth(0).Padding(spaceSM, spaceSM, spaceSM, spaceMD).Radius(tk.BorderRadiusSM).
			Cursor(mui.CursorPointer).AlignSelf(mui.Stretch)
		if u.userMenu {
			user.Background(design.SelectedSurface(tk))
		} else if user.Hovered() {
			user.Background(design.HoverSurface(tk))
		}
		user.Children(func() {
			userAvatar(c, tk, 26)
			// 版本已移到全局 footer 常驻展示,侧栏用户区只留名字,不重复。
			mui.Text(c, u.App.UserName()).FontSize(13).FontWeight(500).TextColor(tk.Text).
				SingleLine().Grow(1).Basis(0).MinWidth(0)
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
		u.userMenuPopover(c, tk, user, u.sidebarWidth-16)
	})
}

// userMenuPopover 是用户菜单单层 Popover,宽侧栏与窄窗图标轨共用;
// width 由调用方按侧栏形态给,窄轨不沿用完整侧栏宽度。
func (u *UI) userMenuPopover(c *mui.Context, tk *theme.Tokens, anchor mui.Element, width float32) {
	// 原生 ui.PopoverBase(批 B):优先锚点上方展开,上方放不下
	// 翻下,夹进窗口;点外/Esc 关闭经 onClose 回报。
	mui.Popover(c, anchor, u.userMenu, mui.Placement{
		Side: mui.SideTop, Align: mui.Start, Offset: 6, EdgeMargin: 8,
		SwallowOutside: true,
	}, func() { u.userMenu = false }, func(panel mui.Element) {
		panel.Children(func() {
			mui.Column(c).Gap(spaceXS).Width(width).Padding(spaceSM).
				Background(tk.BgElevated).Border(1, tk.BorderSecondary).Radius(6).
				Shadow(0, 8, 24, 0, mui.Hex("#000000").Alpha(0.18)).Children(func() {
				// 这里只放原生功能。插件(MCP 管理、定时任务、插件列表…)在侧栏底部
				// 的「插件」面板里:自带的与装上去的分开,用户才不会把它们当同类。
				u.menuRow(c, tk, lucide.CPU(), "供应商", "模型", u.openProviderSettings)
				u.menuRow(c, tk, lucide.SlidersHorizontal(), "常规设置", "偏好与外观", u.requestOpenSettings)
				u.menuRow(c, tk, lucide.ScrollText(), "运行日志", "宿主 / 机器人", u.openLogs)
				u.menuRow(c, tk, lucide.Database(), "记忆", "统一记忆", u.openMemoryPage)
				// 固定明暗的单色皮肤由皮肤决定外观：不显示一个点了没有
				// 视觉变化、却悄悄写 Theme 的入口。切回默认或双色皮肤后恢复。
				if design.SkinFixedMode(u.App.Prefs.Skin) == "" {
					icon, hint := lucide.Moon(), "浅色"
					if theme.TokensOf(c).Dark {
						icon, hint = lucide.Sun(), "深色"
					}
					u.menuRow(c, tk, icon, "明暗切换", hint, func() { u.toggleTheme(c) })
				}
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
		row.Background(design.HoverSurface(tk))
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
	if design.SkinFixedMode(u.App.Prefs.Skin) != "" {
		return // 固定外观的皮肤不篡改其不生效的持久 Theme
	}
	dark := theme.TokensOf(c).Dark
	old := u.App.Prefs.Theme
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
	if err := u.App.SavePrefs(); err != nil {
		u.App.Prefs.Theme = old
		feedback.ShowToast(c, feedback.ToastProps{
			Title: "切换明暗失败", Description: "写入配置文件失败: " + err.Error(), Type: feedback.ToastError,
		})
		return
	}
	if u.sharedPrefsChanged != nil {
		u.sharedPrefsChanged()
	}
}
