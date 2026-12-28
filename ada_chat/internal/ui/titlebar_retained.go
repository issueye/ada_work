package ui

// 窗口标题栏真保留式实现(批 E)。拖窗/最大化贴靠走原生
// Element.DragWindow/MaximizeButton;几何与状态进快照。

import (
	"runtime"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

type titleBarSnapshot struct {
	Height       float32
	Inset        float32
	Right        float32
	Custom       bool
	SettingsOpen bool
	Standalone   bool
	Dirty        bool
	SidebarOpen  bool
	Maximized    bool
}

type titleBarBridge struct {
	*rkit.Bridge[titleBarSnapshot]
	muiCtx *mui.Context
}

func (u *UI) titleBarBridge() *titleBarBridge {
	if u.titleBarRetained == nil {
		u.titleBarRetained = &titleBarBridge{Bridge: rkit.NewBridge[titleBarSnapshot]()}
	}
	return u.titleBarRetained
}

// titleBar 在系统窗口按钮下方画出窗口自己的标题栏(mui 每帧推快照)。
// Windows Frameless 三枚按钮自绘;macOS/Linux 系统按钮保留。
func (u *UI) titleBar(c *mui.Context) {
	tk := theme.TokensOf(c)
	bar := c.TitleBar()
	height := float32(TitleBarHeight)
	if bar.Height > 0 {
		height = bar.Height
	}
	inset := float32(10)
	if bar.Left > 0 {
		inset = bar.Left + 8
	}
	right := float32(10)
	custom := runtime.GOOS == "windows"
	if custom {
		right = 0
	} else if bar.Right > 0 {
		right = bar.Right + 8
	}
	br := u.titleBarBridge()
	br.muiCtx = c
	br.Push(&titleBarSnapshot{
		Height: height, Inset: inset, Right: right, Custom: custom,
		SettingsOpen: u.settingsPageOpen,
		Standalone:   u.standaloneSettings,
		Dirty:        u.settingsPageOpen && !u.standaloneSettings && u.settingsDirty(),
		SidebarOpen:  u.sidebarOpen,
		Maximized:    u.win != nil && u.win.IsMaximized(),
	}, tk)
	mui.Custom(c, "titlebar-retained", func() {
		br.Builds++
		br.view(u)
	}).FillWidth().Shrink(0)
}

func (br *titleBarBridge) view(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() *titleBarSnapshot {
		return br.Snap.Get()
	}, func(snap *titleBarSnapshot) {
		if snap == nil {
			return
		}
		ui.Row().Style(
			s.Height(snap.Height), s.NoShrink(true), s.Align(s.Center),
			s.Width(s.Fill),
			s.Padding(style.Pad(0, snap.Right, 0, snap.Inset)),
		).Children(func() {
			ui.Row().DragWindow().Style(
				s.Grow(1), s.Height(s.Fill), s.Align(s.Center),
			).Children(func() {
				br.leftActions(u, snap)
				ui.Row().Style(
					s.Padding(style.Pad(0, 0, 0, space10)),
					s.Gap(spaceLG), s.Align(s.Center),
				).Children(func() {
					ui.Text("A哒").Style(s.FontSize(14), s.FontWeight(s.Weight(600)),
						s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
					ui.Text("本地").Style(s.FontSize(11), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextQuaternary }))
				})
				ui.Spacer()
				if !snap.SettingsOpen {
					rkit.IconButton(tk, lucide.SlidersHorizontal(), "设置 (Ctrl+,)", false, func() {
						u.requestOpenSettings()
						br.muiCtx.Invalidate()
					})
				}
			})
			if snap.Custom {
				br.windowControls(u, snap)
			}
		})
	})
}

func (br *titleBarBridge) leftActions(u *UI, snap *titleBarSnapshot) {
	tk := br.Tk
	if snap.SettingsOpen {
		if snap.Standalone {
			rkit.BackButton(tk, "关闭设置", func() {
				u.finishSettingsExit()
				br.muiCtx.Invalidate()
			})
			return
		}
		label := "返回对话"
		if snap.Dirty {
			label = "保存并返回"
		}
		ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
			rkit.BackButton(tk, label, func() {
				if snap.Dirty {
					u.savePrefs(br.muiCtx)
				} else {
					u.finishSettingsExit()
				}
				br.muiCtx.Invalidate()
			})
			if snap.Dirty {
				ui.ButtonBase().Label("放弃更改").OnClick(func() {
					u.settingsLeaveConfirm = true
					br.muiCtx.Invalidate()
				}).Style(
					s.Height(28), s.PaddingX(10), s.Radius(6), s.NoShrink(true),
					s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						t := tk.Get()
						return s.Of(s.TextColor(t.Error),
							s.Hover(s.Background(t.ErrorBg)))
					}),
				).Children(func() {
					ui.Text("放弃更改").Style(s.FontSize(13), s.SingleLine(true))
				})
			}
		})
		return
	}
	icon := lucide.PanelLeftClose()
	title := "收起侧栏"
	if !snap.SidebarOpen {
		icon, title = lucide.PanelLeftOpen(), "展开侧栏"
	}
	rkit.IconButton(tk, icon, title, false, func() {
		u.sidebarOpen = !u.sidebarOpen
		br.muiCtx.Invalidate()
	})
}

// windowControls 是 Frameless Windows 三枚按钮:圆角工具条面,
// 关闭悬停红色只染按钮本身。
func (br *titleBarBridge) windowControls(u *UI, snap *titleBarSnapshot) {
	tk := br.Tk
	control := func(label string, icon *ui.SVG, isClose, maximize bool, fn func()) {
		el := ui.ButtonBase().Label(label).OnClick(fn).Style(
			s.Width(36), s.Height(28), s.Radius(6),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Padding(style.Pad(0, 2)), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if isClose {
					return s.Of(s.TextColor(t.Text),
						s.Hover(s.Background(s.Hex("#C42B1C")), s.TextColor(s.Hex("#FFFFFF"))),
						s.Pressed(s.Background(s.Hex("#C42B1C")), s.TextColor(s.Hex("#FFFFFF"))))
				}
				return s.Of(s.TextColor(t.Text),
					s.Hover(s.Background(t.PrimaryFillQuaternary)),
					s.Pressed(s.Background(t.PrimaryBg)))
			}),
		)
		if maximize {
			el.MaximizeButton()
		}
		el.Children(func() {
			ui.Icon(icon).Style(s.Width(12), s.Height(12), s.NoShrink(true))
		})
	}
	ui.Row().Style(s.Height(snap.Height), s.Padding(style.Pad(0, 8, 0, 2)),
		s.Align(s.Center)).Children(func() {
		if u.win != nil {
			control("最小化", lucide.Minus(), false, false, func() { u.win.Minimize() })
			if snap.Maximized {
				control("还原", lucide.Copy(), false, true, func() { u.win.Unmaximize() })
			} else {
				control("最大化", lucide.Square(), false, true, func() { u.win.Maximize() })
			}
			control("关闭", lucide.X(), true, false, func() { u.win.Close() })
			return
		}
		control("最小化", lucide.Minus(), false, false, func() {})
		control("最大化", lucide.Square(), false, true, func() {})
		control("关闭", lucide.X(), true, false, func() {})
	})
}
