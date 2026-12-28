package main

import (
	"fmt"
	"reflect"
	"runtime"
	"sort"
	"strings"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	Icon     *ui.SVG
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

func (a *trayApp) applyTrayTheme(c *hostui.Context) {
	switch {
	case a != nil && a.state != nil && a.state.Prefs.Theme == "light":
		c.SetTheme(theme.Default().Theme(false))
	case a != nil && a.state != nil && a.state.Prefs.Theme == "dark":
		c.SetTheme(theme.Default().Theme(true))
	default:
		c.SetThemes(theme.Themes())
	}
}

// trayPanelItem 是面板一行的快照(动作不进快照,点击按下标回查
// 帧内最新 entries)。
type trayPanelItem struct {
	ID, Label, Hint   string
	Icon              *ui.SVG
	Checked, Radio    bool
	Disabled, Sep     bool
	Section, Selected bool
	Index             int
	Key               string
}

type trayPanelSnapshot struct {
	Items                                                            []trayPanelItem
	Version                                                          string
	Bg                                                               s.Color
	Border                                                           s.Color
	Text                                                             s.Color
	Muted                                                            s.Color
	Accent                                                           s.Color
	AccentText                                                       s.Color
	Hover                                                            s.Color
	Radius                                                           float32
	Pad                                                              float32
	Gap                                                              float32
	TitleSize, VersionSize, SectionSize, RowSize, HintSize, IconSize float32
}

type trayPanelBridge struct {
	snap   *ui.Signal[*trayPanelSnapshot]
	builds int
	pushes int
	skips  int
}

func (a *trayApp) trayBridge() *trayPanelBridge {
	if a.panelBridge == nil {
		a.panelBridge = &trayPanelBridge{
			snap: ui.NewSignalFunc[*trayPanelSnapshot](nil, func(x, y *trayPanelSnapshot) bool {
				return reflect.DeepEqual(x, y)
			}),
		}
	}
	return a.panelBridge
}

// trayRoot 是 flyout 的宿主根:帧折算快照,Build 挂 retained 面板。
func (a *trayApp) trayRoot() hostui.Root {
	return hostui.Root{
		Frame: a.trayPanelFrame,
		Build: func(c *hostui.Context) {
			a.trayBridge().builds++
			a.trayPanelMount()
		},
	}
}

// trayPanelFrame 是 flyout 帧:应用主题、折算条目快照推桥;
// 键盘 ↑↓/Enter 帧内处理。
func (a *trayApp) trayPanelFrame(c *hostui.Context) {
	a.applyTrayTheme(c)
	t := c.Theme()
	// 面板必须是实色:用不透明的 BgContainer 填根与外框。
	bg := theme.TokensOf(c.Beta()).BgContainer
	c.SetRootBackground(bg)
	entries := a.trayPanelEntries()
	a.panelEntries = entries
	n := trayPanelRowCount(entries)
	if a.panelSel >= n {
		a.panelSel = n - 1
	}
	if a.panelSel < 0 {
		a.panelSel = 0
	}
	snap := &trayPanelSnapshot{
		Version: trayVersionLabel(), Bg: bg, Border: t.Border,
		Text: t.Text, Muted: t.TextMuted, Accent: t.Accent,
		AccentText: t.AccentText, Hover: t.SurfaceHover,
		Radius: t.Space(2.5), Pad: t.Space(2), Gap: t.Space(1.5),
		TitleSize: t.Rem(.95), VersionSize: t.Rem(.7),
		SectionSize: t.Rem(.7), RowSize: t.Rem(.85),
		HintSize: t.Rem(.7), IconSize: t.Rem(.9),
	}
	row := 0
	for i, e := range entries {
		item := trayPanelItem{
			ID: e.ID, Label: e.Label, Hint: e.Hint, Icon: e.Icon,
			Checked: e.Checked, Radio: e.Radio, Disabled: e.Disabled,
			Sep: e.Sep, Section: e.Section, Index: -1,
			Key: fmt.Sprintf("item-%d", i),
		}
		if !e.Sep && !e.Section && !e.Disabled {
			item.Index = row
			item.Selected = row == a.panelSel
			row++
		}
		snap.Items = append(snap.Items, item)
	}
	br := a.trayBridge()
	if reflect.DeepEqual(br.snap.Peek(), snap) {
		br.skips++
	} else {
		br.pushes++
		br.snap.Set(snap)
	}
	c.OnShortcut(0, ui.KeyUp, func() { a.moveTrayPanelSelection(-1) })
	c.OnShortcut(0, ui.KeyDown, func() { a.moveTrayPanelSelection(1) })
	c.OnShortcut(0, ui.KeyEnter, a.activateTrayPanelSelection)
}

// trayPanelMount 挂 retained 面板:页头 + 条目 For(键=行 id/分隔序)。
func (a *trayApp) trayPanelMount() {
	br := a.trayBridge()
	snap := br.snap
	ui.Column().Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Padding(panelPad),
		s.Dynamic(func() s.Attr {
			v := snap.Get()
			attrs := []s.Attr{s.Background(v.Bg)}
			if runtime.GOOS != "windows" {
				// Windows 11 的 flyout 自己画圆角与描边。
				attrs = append(attrs, s.Radius(v.Radius),
					s.BorderWidth(1), s.BorderColor(v.Border), s.BorderStyle(s.Solid))
			}
			return s.Of(attrs...)
		}),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(panelHeaderH), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				v := snap.Get()
				return s.Of(s.Gap(v.Gap), s.PaddingX(v.Pad))
			})).Children(func() {
			ui.Text(appTitle).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					return s.Of(s.FontSize(v.TitleSize), s.FontWeight(700), s.TextColor(v.Text))
				}))
			ui.Text(func() string { return snap.Get().Version }).Style(
				s.Dynamic(func() s.Attr {
					v := snap.Get()
					return s.Of(s.FontSize(v.VersionSize), s.TextColor(v.Muted))
				}))
		})
		ui.For(func() []trayPanelItem { return snap.Get().Items },
			func(it trayPanelItem) string { return it.Key },
			func(it trayPanelItem) { a.trayPanelRowMount(snap, it) })
	})
}

func (a *trayApp) trayPanelRowMount(snap *ui.Signal[*trayPanelSnapshot], it trayPanelItem) {
	switch {
	case it.Sep:
		ui.Box().Style(s.Width(s.Fill), s.Height(1),
			s.Dynamic(func() s.Attr {
				v := snap.Get()
				return s.Of(s.Background(v.Border),
					s.Margin(style.Pad(v.Gap*0.67, v.Pad, v.Gap*0.67, v.Pad)))
			}))
	case it.Section:
		ui.Row().Style(s.Width(s.Fill), s.Height(panelSectionH), s.Align(s.Center),
			s.Dynamic(func() s.Attr { return s.PaddingX(snap.Get().Pad) })).Children(func() {
			ui.Text(it.Label).Style(s.Dynamic(func() s.Attr {
				v := snap.Get()
				return s.Of(s.FontSize(v.SectionSize), s.FontWeight(700), s.TextColor(v.Muted))
			}))
		})
	default:
		role := ui.RoleMenuItem
		if it.Radio {
			role = ui.RoleMenuItemRadio
		}
		btn := ui.ButtonBase().Label(it.Label).Role(role).Checked(it.Checked)
		if it.Disabled {
			btn.Disabled(true)
		}
		btn.OnClick(func() {
			if it.Disabled || it.Index < 0 {
				return
			}
			a.panelSel = it.Index
			a.dismissTrayPanel()
			if i := trayPanelRowIndex(a.panelEntries, it.Index); i >= 0 && a.panelEntries[i].Act != nil {
				a.panelEntries[i].Act()
			}
		}).Style(
			s.Width(s.Fill), s.Height(panelRowHeight), s.Align(s.Center),
			s.Direction(s.Horizontal), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				v := snap.Get()
				fg := v.Text
				attrs := []s.Attr{s.Gap(v.Gap), s.PaddingStart(v.Pad),
					s.PaddingEnd(v.Gap), s.Radius(v.Gap)}
				switch {
				case it.Selected:
					attrs = append(attrs, s.Background(v.Accent))
					fg = v.AccentText
				default:
					attrs = append(attrs, s.Hover(s.Background(v.Hover)))
				}
				if it.Disabled {
					fg = v.Muted
				}
				return s.Of(append(attrs, s.TextColor(fg))...)
			}),
		).Children(func() {
			if it.Icon != nil {
				ui.Icon(it.Icon).Style(s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						v := snap.Get()
						muted := v.Muted
						if it.Selected {
							muted = v.AccentText.Alpha(.8)
						}
						return s.Of(s.Width(v.IconSize), s.Height(v.IconSize), s.TextColor(muted))
					}))
			}
			ui.Text(it.Label).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.Dynamic(func() s.Attr { return s.FontSize(snap.Get().RowSize) }))
			if it.Hint != "" {
				ui.Text(it.Hint).Style(s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						v := snap.Get()
						muted := v.Muted
						if it.Selected {
							muted = v.AccentText.Alpha(.8)
						}
						return s.Of(s.FontSize(v.HintSize), s.TextColor(muted))
					}))
			}
			if it.Checked {
				ui.Icon(lucide.Check()).Style(s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						v := snap.Get()
						return s.Of(s.Width(v.HintSize+2), s.Height(v.HintSize+2))
					}))
			}
		})
	}
}
