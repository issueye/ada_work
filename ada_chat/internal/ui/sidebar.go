package ui

import (
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/lobe/feedback"
	"ada_chat/internal/lobe/overlay"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"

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

// collapseAllSidebar 收起侧栏里所有可展开的分组:机器人只留机器人行
// (会话隐藏),并把「展开其余 N 个会话」和归档分组也收回。
// 侧栏的全部展开状态只活在当前界面实例里,New 时调用它保证每次打开都先全收起。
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
