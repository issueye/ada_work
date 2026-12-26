package main

import (
	"fmt"
	"runtime"
	"sort"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
)

// 自绘托盘面板与 Linux 原生菜单使用的行数据。
const (
	trayPanelWidth     float32 = 300
	panelRowHeight     float32 = 34
	panelPad           float32 = 8
	panelHeaderH       float32 = 36
	panelSectionH      float32 = 28
	panelRuleH         float32 = 9
	trayRecentSessions         = 6
)

type trayPanelEntry struct {
	ID       string
	Label    string
	Hint     string
	Icon     *mui.SVG
	Checked  bool
	Radio    bool
	Disabled bool
	Sep      bool
	Section  bool
	Act      func()
}

// trayPanelEntries 每帧按实时状态生成，面板和原生菜单共用。
func (a *trayApp) trayPanelEntries() []trayPanelEntry {
	// 新建对话带模式:模式创建时定性,菜单点之前明示会建成哪种。
	newLabel := "新建对话"
	if botID := a.trayTargetBotID(); botID != 0 {
		if a.state.NewBotSessionMode(botID) == app.ExecModeRobot {
			newLabel += "（机器人模式）"
		} else {
			newLabel += "（AGENT 模式）"
		}
	}
	entries := []trayPanelEntry{
		{ID: "show", Label: "显示主窗口", Hint: "单击图标", Icon: lucide.AppWindow(), Act: a.showMainWindow},
		{ID: "hide", Label: "隐藏到托盘", Disabled: a.win == nil, Icon: lucide.Minimize2(), Act: a.hideMainWindowToTray},
		{ID: "new-chat", Label: newLabel, Disabled: a.state == nil || len(a.state.Bots) == 0, Icon: lucide.Plus(), Act: a.newConversation},
		{Sep: true},
		{Section: true, Label: "最近对话"},
	}
	active := 0
	var sessions []*app.Session
	if a.state != nil {
		if cur := a.state.Current(); cur != nil {
			active = cur.ID
		}
		// 只列用户能打开的普通对话：归档和任务会话不占托盘菜单。
		for _, s := range a.state.Sessions {
			if s == nil || s.Archived || s.TaskID != 0 || s.BotID == 0 {
				continue
			}
			sessions = append(sessions, s)
		}
	}
	sessions = recentTraySessions(sessions, active, trayRecentSessions)
	if len(sessions) == 0 {
		entries = append(entries, trayPanelEntry{Label: "还没有对话", Disabled: true, Icon: lucide.MessageSquare()})
	}
	for _, s := range sessions {
		s := s
		label := strings.TrimSpace(s.Title)
		if label == "" {
			label = "新对话"
		}
		entries = append(entries, trayPanelEntry{
			ID: "session:" + fmt.Sprint(s.ID), Label: label, Icon: lucide.MessageSquare(),
			Checked: s.ID == active, Radio: true,
			Act: func() { a.selectConversation(s.ID) },
		})
	}
	entries = append(entries,
		trayPanelEntry{Sep: true},
		trayPanelEntry{ID: "quit", Label: "退出", Icon: lucide.Power(), Act: a.quit},
	)
	return entries
}

// recentTraySessions 按更新时间倒序，把正在看的对话放在前面并限制行数。
func recentTraySessions(sessions []*app.Session, activeID, limit int) []*app.Session {
	if len(sessions) == 0 || limit <= 0 {
		return nil
	}
	out := append([]*app.Session(nil), sessions...)
	sort.SliceStable(out, func(i, j int) bool {
		ti, tj := out[i].Updated, out[j].Updated
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return out[i].ID > out[j].ID
	})
	if activeID != 0 {
		found := false
		for i, s := range out {
			if s.ID == activeID {
				if i != 0 {
					out = append([]*app.Session{s}, append(append([]*app.Session(nil), out[:i]...), out[i+1:]...)...)
				}
				found = true
				break
			}
		}
		_ = found // 当前对话若是任务/归档，它不在候选里，不需要强行塞回来。
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (a *trayApp) trayPanelHeight() int {
	h := panelPad*2 + panelHeaderH
	for _, e := range a.trayPanelEntries() {
		switch {
		case e.Sep:
			h += panelRuleH
		case e.Section:
			h += panelSectionH
		default:
			h += panelRowHeight
		}
	}
	return int(h)
}

func trayPanelRowCount(entries []trayPanelEntry) int {
	count := 0
	for _, e := range entries {
		if !e.Sep && !e.Section && !e.Disabled {
			count++
		}
	}
	return count
}

func trayPanelRowIndex(entries []trayPanelEntry, n int) int {
	count := 0
	for i, e := range entries {
		if e.Sep || e.Section || e.Disabled {
			continue
		}
		if count == n {
			return i
		}
		count++
	}
	return -1
}

func (a *trayApp) moveTrayPanelSelection(delta int) {
	entries := a.trayPanelEntries()
	n := trayPanelRowCount(entries)
	if n == 0 {
		return
	}
	a.panelSel = ((a.panelSel+delta)%n + n) % n
	if a.panel != nil {
		a.panel.Invalidate()
	}
}

func (a *trayApp) activateTrayPanelSelection() {
	entries := a.trayPanelEntries()
	i := trayPanelRowIndex(entries, a.panelSel)
	if i < 0 {
		return
	}
	entry := entries[i]
	a.dismissTrayPanel()
	if entry.Act != nil {
		entry.Act()
	}
}

func (a *trayApp) applyTrayTheme(c *mui.Context) {
	switch {
	case a != nil && a.state != nil && a.state.Prefs.Theme == "light":
		c.SetTheme(theme.Default().Theme(false))
	case a != nil && a.state != nil && a.state.Prefs.Theme == "dark":
		c.SetTheme(theme.Default().Theme(true))
	default:
		theme.Apply(c)
	}
}

// trayPanelView 是 flyout 的根视图：顶部应用名与版本，下面三组命令、
// 最近对话（当前项为已选中的 radio）与退出。
func (a *trayApp) trayPanelView(c *mui.Context) {
	a.applyTrayTheme(c)
	t := c.Theme()
	// Lobe 的 Surface 来自 FillTertiary（3% 透明），直接把 MyGo 的 t.Surface
	// 当整张面板的底会让后面的窗口/桌面透出来。面板必须是实色：用不透明的
	// BgContainer 同时填根视图和外框，非 Windows 再自己画圆角描边。
	bg := theme.TokensOf(c).BgContainer
	c.Root().Background(bg)
	box := mui.Column(c).Fill()
	switch runtime.GOOS {
	case "windows":
		// Windows 11 的 flyout 自己画圆角与描边。
		box.Background(bg)
	default:
		box.Background(bg).Radius(t.Space(2.5)).Border(1, t.Border)
	}

	entries := a.trayPanelEntries()
	n := trayPanelRowCount(entries)
	if a.panelSel >= n {
		a.panelSel = n - 1
	}
	if a.panelSel < 0 {
		a.panelSel = 0
	}
	box.Padding(panelPad).Children(func() {
		mui.Row(c).Key("panel-header").FillWidth().Height(panelHeaderH).
			AlignItems(mui.Center).Gap(t.Space(1.5)).Padding(0, t.Space(2)).Children(func() {
			mui.Text(c, appTitle).FontSize(t.Rem(.95)).Bold().Grow(1).Shrink(1).MinWidth(0).
				SingleLine().Ellipsis("…")
			mui.Text(c, trayVersionLabel()).FontSize(t.Rem(.7)).TextColor(t.TextMuted)
		})

		row, rule, caption := 0, 0, 0
		for _, e := range entries {
			switch {
			case e.Sep:
				mui.Box(c).Key(fmt.Sprintf("panel-rule-%d", rule)).FillWidth().Height(1).
					Background(t.Border).Margin(t.Space(1), t.Space(2), t.Space(1), t.Space(2))
				rule++
			case e.Section:
				mui.Row(c).Key(fmt.Sprintf("panel-caption-%d", caption)).FillWidth().
					Height(panelSectionH).AlignItems(mui.Center).
					Padding(0, t.Space(2)).Children(func() {
					mui.Text(c, e.Label).FontSize(t.Rem(.7)).Bold().TextColor(t.TextMuted)
				})
				caption++
			default:
				index := -1
				if !e.Disabled {
					index = row
					row++
				}
				a.trayPanelRow(c, index, e, index >= 0 && index == a.panelSel)
			}
		}
	})

	c.OnShortcut(0, mui.KeyUp, func() { a.moveTrayPanelSelection(-1) })
	c.OnShortcut(0, mui.KeyDown, func() { a.moveTrayPanelSelection(1) })
	c.OnShortcut(0, mui.KeyEnter, a.activateTrayPanelSelection)
}

func (a *trayApp) trayPanelRow(c *mui.Context, index int, e trayPanelEntry, selected bool) {
	t := c.Theme()
	role := mui.RoleMenuItem
	if e.Radio {
		role = mui.RoleMenuItemRadio
	}
	row := mui.ButtonBase(c).Key("panel:" + e.ID).Label(e.Label).Row().FillWidth().
		Height(panelRowHeight).AlignItems(mui.Center).Gap(t.Space(1.5)).
		PaddingStart(t.Space(2)).PaddingEnd(t.Space(1.5)).Radius(t.Space(1.5)).
		Role(role).Checked(e.Checked)
	if e.Disabled {
		row.Disabled(true)
	}
	switch {
	case selected:
		row.Background(t.Accent)
	case row.Hovered():
		row.Background(t.SurfaceHover)
	}
	fg, muted := t.Text, t.TextMuted
	if selected {
		fg, muted = t.AccentText, t.AccentText.Alpha(.8)
	}
	if e.Disabled {
		fg, muted = t.TextMuted, t.TextMuted
	}
	row.Children(func() {
		if e.Icon != nil {
			mui.Icon(c, e.Icon).FontSize(t.Rem(.9)).TextColor(muted).Shrink(0)
		}
		mui.Text(c, e.Label).FontSize(t.Rem(.85)).TextColor(fg).
			Grow(1).Shrink(1).MinWidth(0).SingleLine().Ellipsis("…")
		if e.Hint != "" {
			mui.Text(c, e.Hint).FontSize(t.Rem(.7)).TextColor(muted).Shrink(0)
		}
		if e.Checked {
			mui.Icon(c, lucide.Check()).FontSize(t.Rem(.85)).TextColor(fg).Shrink(0)
		}
	})
	if !e.Disabled && row.Clicked() {
		a.panelSel = index
		a.dismissTrayPanel()
		if e.Act != nil {
			e.Act()
		}
	}
}
