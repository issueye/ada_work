package ui

// 插件托盘+插件抽屉真保留式(批 E 第四轮):左侧启动器抽屉
// (遮罩+滑入动画+分类图标栅格+插件自绘入口槽+底部列表
// 入口)与右侧插件抽屉壳(宿主标题栏+关闭,正文插件槽
// DrawRetained)脱旧对账。同意段已在插件列表页 retained
// (plugin_list_retained consentSection),不在此重复。
// 宿主帧折算快照推送,进入插件回调宿主 enterPlugin。

import (
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/hostui"
	"ada_chat/internal/plugins"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

type trayTileSnap struct {
	ID, Name, Tooltip string
	// Action 是无障碍名动词:可直达「打开插件 X」,随对话类
	// 实际落点是列表详情,念「查看插件 X 详情」名实一致。
	Action string
}

type trayGroupSnap struct {
	Label string
	Tiles []trayTileSnap
}

type pluginTraySnapshot struct {
	Open      bool
	Count     int
	Groups    []trayGroupSnap
	HasCustom bool
	CustomIDs string
	// 右侧插件抽屉
	DrawerOwner string
	DrawerTitle string
	DrawerIDs   string
	// DrawerW 是抽屉壳宽:半窗宽钳在 440–600,窄窗再钳到
	// 窗宽-16 不越左缘(UED 批3;此前 MinWidth 440 硬顶)。
	DrawerW float32
}

type pluginTrayBridge struct {
	*rkit.Bridge[pluginTraySnapshot]
	hostCtx *hostui.Context
}

func (u *UI) pluginTrayBridge() *pluginTrayBridge {
	if u.pluginTrayRetained == nil {
		u.pluginTrayRetained = &pluginTrayBridge{
			Bridge: rkit.NewBridge[pluginTraySnapshot](),
		}
	}
	return u.pluginTrayRetained
}

func (br *pluginTrayBridge) snap() *pluginTraySnapshot { return br.Snap.Peek() }

func (br *pluginTrayBridge) inv() {
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

func (u *UI) pluginTraySnapshotOf(winW float32) *pluginTraySnapshot {
	snap := &pluginTraySnapshot{Open: u.pluginTrayUp, DrawerW: 520}
	if winW > 0 {
		snap.DrawerW = winW / 2
		if snap.DrawerW < 440 {
			snap.DrawerW = 440
		}
		if snap.DrawerW > 600 {
			snap.DrawerW = 600
		}
		if snap.DrawerW > winW-16 {
			snap.DrawerW = winW - 16
		}
	}
	list := u.trayPlugins()
	snap.Count = len(list)
	for _, group := range groupTrayPlugins(list) {
		g := trayGroupSnap{Label: group.Category.Label}
		for _, p := range group.Plugins {
			action := "打开插件 "
			if !u.pluginEnterable(p) {
				action = "查看插件 "
			}
			g.Tiles = append(g.Tiles, trayTileSnap{
				ID: p.ID, Name: pluginDisplayName(p.ID, p.Name),
				Tooltip: u.trayTooltip(p), Action: action,
			})
		}
		snap.Groups = append(snap.Groups, g)
	}
	snap.HasCustom = u.hasPluginSlot(plugin.SlotSidebarItem)
	if u.Plugins != nil {
		snap.CustomIDs = u.Plugins.SlotViewIDs(plugin.SlotSidebarItem)
		snap.DrawerOwner = u.Plugins.DrawerOwner()
		if snap.DrawerOwner != "" && u.Plugins.SlotOwnerPresent(plugins.SlotDrawerRight, snap.DrawerOwner) {
			title, _ := u.pluginPageIdentity(snap.DrawerOwner)
			snap.DrawerTitle = title
			snap.DrawerIDs = u.Plugins.SlotViewIDs(plugins.SlotDrawerRight)
		} else {
			snap.DrawerOwner = ""
		}
	}
	return snap
}

// pluginTray 是左侧插件抽屉入口(宿主帧):Esc 关闭,快照推送,
// retained 子树常驻挂载(滑入动画靠 Animated,关着不画)。
func (u *UI) pluginTray(c *hostui.Context, tk *theme.Tokens) {
	br := u.pluginTrayBridge()
	br.hostCtx = c
	// Esc 优先级:启动器抽屉 > 右侧插件抽屉 > 插件整页/插件
	// 列表返回对话;任一弹窗已放行时 Esc 归弹窗,不在此消费。
	modalGranted := u.modalCoordinator != nil && u.modalCoordinator.Active() != ""
	switch {
	case u.pluginTrayUp && c.Shortcut(0, ui.KeyEscape):
		u.pluginTrayUp = false
		c.Invalidate()
	case !modalGranted && u.Plugins != nil && u.Plugins.DrawerOwner() != "" && c.Shortcut(0, ui.KeyEscape):
		u.Plugins.CloseDrawer()
		c.Invalidate()
	case !u.overlayOpen() && c.Shortcut(0, ui.KeyEscape):
		if u.taskPage || u.memoryPage || u.pluginListPage {
			// 整页 Esc 与 header「← 返回会话」同路:回
			// 来源会话(弹窗开着时 overlayOpen 挡住,
			// Esc 归弹窗)。
			u.backToReturnSession()
			c.Invalidate()
		} else if u.Plugins != nil && u.pluginPageOwner() != "" {
			u.Plugins.ClosePage()
			c.Invalidate()
		}
	}
	winW, _ := c.Size()
	br.Push(u.pluginTraySnapshotOf(winW), tk)
}

func (br *pluginTrayBridge) trayView(u *UI) {
	tk := br.Tk
	shown := ui.AnimateTo(func() float32 {
		if v := br.Snap.Get(); v != nil && v.Open {
			return 1
		}
		return 0
	}, ui.Animation{Duration: rkit.DrawerSlide, Ease: ui.EaseOut})
	ui.Show(func() bool {
		v := br.Snap.Get()
		return (v != nil && v.Open) || shown.Get() > 0.01
	}, func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill),
			s.Position(s.Relative)).Children(func() {
			// 遮罩:点击空白关闭,随滑入淡入。
			ui.Box().Style(s.Position(s.Absolute),
				s.Top(TitleBarHeight), s.Left(0), s.Right(0), s.Bottom(0),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(s.Background(t.BgMask),
						s.Opacity(shown.Get()*0.66))
				})).OnClick(func() {
				u.pluginTrayUp = false
				br.inv()
			})
			ui.Box().Style(s.Position(s.Absolute),
				s.Top(TitleBarHeight), s.Left(0), s.Bottom(0),
				s.Width(pluginTrayWidth),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					return s.Of(
						s.Background(t.BgElevated), s.TextColor(t.Text),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(t.BorderSecondary),
						s.BorderStyle(s.Solid),
						s.TranslatePercent(-100*(1-shown.Get()), 0))
				})).OnClick(func() {}).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
					s.Justify(s.Start)).Children(func() {
					br.trayHeader(u)
					rkit.Divider(tk)
					ui.ScrollView().Style(s.Grow(1), s.MinHeight(0),
						s.Width(s.Fill)).Children(func() {
						ui.Column().Style(s.Padding(space10),
							s.Gap(spaceXL), s.Width(s.Fill),
							s.Justify(s.Start)).Children(func() {
							br.trayGrid(u)
							br.trayCustom(u)
						})
					})
					rkit.Divider(tk)
					br.trayFooter(u)
				})
			})
		})
	})
}

func (br *pluginTrayBridge) trayHeader(u *UI) {
	tk := br.Tk
	ui.Row().Style(s.Height(36), s.NoShrink(true),
		s.PaddingX(space10), s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
		ui.Icon(lucide.Puzzle()).Style(s.Width(15), s.Height(15),
			s.NoShrink(true),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		ui.Text("桌面插件").Style(s.FontSize(13),
			s.FontWeight(s.Weight(600)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		ui.Text(func() string {
			if v := br.Snap.Get(); v != nil {
				return "已装载 " + strconv.Itoa(v.Count)
			}
			return ""
		}).Style(s.FontSize(fontCaption),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Box().Style(s.Grow(1))
		rkit.IconButton(tk, lucide.X(), "关闭插件面板", false, func() {
			u.pluginTrayUp = false
			br.inv()
		})
	})
}

func (br *pluginTrayBridge) trayGrid(u *UI) {
	tk := br.Tk
	ui.Show(func() bool {
		v := br.Snap.Get()
		return v != nil && v.Count == 0
	}, func() {
		ui.Column().Style(s.Padding(style.Pad(spaceLG, spaceSM)),
			s.Gap(spaceSM), s.Justify(s.Start)).Children(func() {
			ui.Text("没有装载插件。").Style(s.FontSize(12),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			ui.Text("在下面的「插件列表」里查看可用插件与启停状态。").Style(
				s.FontSize(fontCaption), s.LineHeight(1.44),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
	})
	ui.For(func() []trayGroupSnap {
		if v := br.Snap.Get(); v != nil {
			return v.Groups
		}
		return nil
	}, func(g trayGroupSnap) string { return g.Label },
		func(g trayGroupSnap) {
			ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center),
					s.PaddingX(spaceXS)).Children(func() {
					ui.Text(g.Label).Style(s.FontSize(fontCaption),
						s.FontWeight(s.Weight(600)), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
					ui.Text(strconv.Itoa(len(g.Tiles))).Style(
						s.FontSize(fontCaption), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				})
				ui.Row().Style(s.Wrap(true), s.Gap(spaceLG)).Children(func() {
					ui.For(func() []trayTileSnap { return g.Tiles },
						func(tile trayTileSnap) string { return tile.ID },
						func(tile trayTileSnap) {
							rkit.FocusRing(ui.ButtonBase()).Label(tile.Action+tile.Name+func() string {
								if tile.Action == "查看插件 " {
									return " 详情"
								}
								return ""
							}()).
								Tooltip(tile.Tooltip).
								OnClick(func() {
									for _, p := range u.trayPlugins() {
										if p.ID == tile.ID {
											u.enterPlugin(br.hostCtx, p)
											break
										}
									}
									br.inv()
								}).Style(
								s.Width(pluginTrayTileWidth),
								s.Padding(style.Pad(spaceMD, spaceXS)),
								s.Radius(6), s.Gap(spaceMD),
								s.Direction(s.Vertical), s.Align(s.Center),
								s.Cursor(s.CursorPointer),
								s.Dynamic(func() s.Attr {
									t := tk.Get()
									return s.Hover(s.Background(
										t.FillTertiary))
								}),
							).Children(func() {
								tonedIconRetained(tk,
									pluginGlyph(tile.ID, tile.Name), 40)
								ui.Text(tile.Name).Style(
									s.FontSize(fontCaption),
									s.MaxLines(2), s.LineHeight(1.2),
									s.MaxWidth(pluginTrayTileWidth-4),
									s.TextAlign(s.Center),
									rkit.Fg(tk, func(t *theme.Tokens) s.Color {
										return t.TextSecondary
									}))
							})
						})
				})
			})
		})
}

// trayCustom 是插件自绘侧栏入口一节:槽位成员变化重建挂载。
func (br *pluginTrayBridge) trayCustom(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil || !v.HasCustom {
			return ""
		}
		return "custom\x00" + v.CustomIDs
	}, func(key string) {
		if key == "" || u.Plugins == nil {
			return
		}
		ui.Column().Style(s.Gap(spaceXS), s.Width(s.Fill),
			s.Justify(s.Start)).Children(func() {
			ui.Row().Style(s.Padding(style.Pad(spaceMD, spaceSM, spaceXS, spaceSM)),
				s.Gap(spaceMD), s.Align(s.Center)).Children(func() {
				ui.Text("插件入口").Style(s.FontSize(fontCaption),
					s.FontWeight(s.Weight(600)),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color {
						return t.TextSecondary
					}))
			})
			u.Plugins.DrawRetained(plugin.SlotSidebarItem)
		})
	})
}

func (br *pluginTrayBridge) trayFooter(u *UI) {
	tk := br.Tk
	ui.Column().Style(s.NoShrink(true),
		s.Padding(style.Pad(spaceMD, spaceLG, spaceLG, spaceLG)),
		s.Gap(spaceXS), s.Justify(s.Start)).Children(func() {
		rkit.FocusRing(ui.ButtonBase()).Label("插件列表").OnClick(func() {
			u.openPluginList()
			br.inv()
		}).Style(
			s.Gap(spaceLG), s.Align(s.Center),
			s.Padding(style.Pad(spaceMD, spaceLG)), s.Radius(4),
			s.Direction(s.Horizontal), s.Width(s.Fill),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Hover(s.Background(t.FillTertiary))
			}),
		).Children(func() {
			ui.Icon(lucide.ListOrdered()).Style(s.Width(15), s.Height(15),
				s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
			ui.Text("插件列表").Style(s.FontSize(13),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
			ui.Box().Style(s.Grow(1))
			ui.Text("启停 · 详情").Style(s.FontSize(fontCaption),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		})
		ui.Show(func() bool {
			v := br.Snap.Get()
			return v != nil && v.Count == 0
		}, func() {
			ui.Text("桌面插件在窗口内即时生效;机器人插件下一次启动进程时生效。").Style(
				s.FontSize(fontCaption), s.LineHeight(1.44),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextSecondary
				}))
		})
	})
}

// pluginDrawer 是右侧插件抽屉入口(宿主帧):与托盘共用桥与
// 快照;壳 retained,正文插件槽 DrawRetained。
func (u *UI) pluginDrawer(c *hostui.Context) {
	br := u.pluginTrayBridge()
	br.hostCtx = c
	winW, _ := c.Size()
	br.Push(u.pluginTraySnapshotOf(winW), theme.TokensOf(c.Beta()))
}

func (br *pluginTrayBridge) drawerView(u *UI) {
	tk := br.Tk
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		return v.DrawerOwner + "\x00" + v.DrawerIDs
	}, func(key string) {
		v := br.snap()
		if v == nil || v.DrawerOwner == "" {
			return
		}
		owner := v.DrawerOwner
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill),
			s.Position(s.Relative)).Children(func() {
			ui.Box().Style(s.Position(s.Absolute),
				s.Top(TitleBarHeight), s.Right(0), s.Bottom(0),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					w := float32(520)
					if snap := br.Snap.Get(); snap != nil && snap.DrawerW > 0 {
						w = snap.DrawerW
					}
					return s.Of(s.Width(w), s.Background(t.BgElevated),
						s.TextColor(t.Text),
						s.BorderWidth(style.Pad(1)),
						s.BorderColor(t.BorderSecondary),
						s.BorderStyle(s.Solid))
				})).OnClick(func() {}).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
					s.Justify(s.Start)).Children(func() {
					ui.Row().Style(s.Height(36), s.NoShrink(true),
						s.PaddingX(space10), s.Gap(spaceMD),
						s.Align(s.Center)).Children(func() {
						_, icon := u.pluginPageIdentity(owner)
						ui.Icon(icon).Style(s.Width(14), s.Height(14),
							s.NoShrink(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextSecondary
							}))
						ui.Text(v.DrawerTitle).Style(s.FontSize(12),
							s.FontWeight(s.Weight(600)),
							s.SingleLine(true),
							rkit.Fg(tk, func(t *theme.Tokens) s.Color {
								return t.TextSecondary
							}))
						ui.Box().Style(s.Grow(1))
						rkit.IconButton(tk, lucide.X(), "关闭插件抽屉",
							false, func() {
								if u.Plugins != nil {
									u.Plugins.CloseDrawer()
								}
								br.inv()
							})
					})
					rkit.Divider(tk)
					ui.Column().Style(s.Grow(1), s.MinHeight(0),
						s.Padding(space10), s.Width(s.Fill),
						s.Justify(s.Start)).Children(func() {
						if u.Plugins != nil {
							u.Plugins.DrawRetained(plugins.SlotDrawerRight)
						}
					})
				})
			})
		})
	})
}
