package ui

// 对话标题栏真保留式(批 E 第五轮):标题+模式标识+置顶标签+
// 灰字副标题+元信息一行+顶栏纯文字动作+插件槽+对话菜单+
// 能力开关。mui 帧只折算快照推送;动作回调宿主原有方法,
// 菜单单层 Popover(深度 1),不弹窗套弹窗。

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/design"
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"ada_chat/internal/ui/rkit"
)

// headerChipSnap 是标题行里的一枚小标签(置顶等)。
type headerChipSnap struct {
	Label string
	Icon  string
	Tip   string
	Gold  bool
}

// headerActionSnap 是顶栏一枚纯文字动作(看板/任务/技能/协作)。
type headerActionSnap struct {
	Key   string
	Label string
}

type chatHeaderSnapshot struct {
	SessionID    int
	BotID        int
	LeaderID     int
	Title        string
	Subtitle     string
	ShowSubtitle bool
	ModeLabel    string
	Actions      []headerActionSnap
	Chips        []headerChipSnap
	MetaLine     string
	Menu         []menuItemSnap
	PluginSlot   string
	CapsToggle   bool
	CapsOpen     bool
}

type chatHeaderBridge struct {
	*rkit.Bridge[chatHeaderSnapshot]
	muiCtx *mui.Context
}

func (u *UI) chatHeaderBridge() *chatHeaderBridge {
	if u.chatHeaderRetained == nil {
		u.chatHeaderRetained = &chatHeaderBridge{
			Bridge: rkit.NewBridge[chatHeaderSnapshot](),
		}
	}
	return u.chatHeaderRetained
}

func (br *chatHeaderBridge) inv() {
	if br.muiCtx != nil {
		br.muiCtx.Invalidate()
	}
}

func (br *chatHeaderBridge) snap() *chatHeaderSnapshot { return br.Snap.Peek() }

// plainTextButtonRetained 是顶栏纯文字动作的 retained 形态:
// 无描边盒子,悬停一档灰底,圆角 6(plainTextButton 对应件)。
func plainTextButtonRetained(tk *ui.Signal[*theme.Tokens], label string, onClick func()) {
	plainTextButtonRetainedState(tk, label, false, onClick)
}

func plainTextButtonRetainedState(tk *ui.Signal[*theme.Tokens], label string, selected bool, onClick func()) {
	ui.ButtonBase().Label(label).OnClick(onClick).Style(
		s.MinHeight(26), s.PaddingX(spaceLG), s.Radius(6), s.NoShrink(true),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if selected {
				return s.Of(s.Background(design.SelectedSurface(t)),
					s.TextColor(t.TextSecondary))
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.Hover(s.Background(design.HoverSurface(t))))
		}),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true))
	})
}

// menuButtonRetained 是图标触发的单层菜单浮层(kit.MenuButton
// 对应件):点触发钮展开,点项执行并收起,点外/Esc 关闭。
// items 在绑定里读快照折算,菜单开着时项变化只重建面板行。
func menuButtonRetained(tk *ui.Signal[*theme.Tokens], triggerLabel string,
	triggerIcon *ui.SVG, items func() []menuItemSnap, onPick func(string)) {
	open := ui.NewSignal(false)
	trigger := rkit.IconButtonEl(tk, triggerIcon, triggerLabel, false, func() {
		open.Set(!open.Peek())
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Role(ui.RoleMenu).Style(
			s.Radius(8), s.Padding(spaceSM), s.MinWidth(200),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgElevated),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid),
					s.Shadow(s.BoxShadow{Y: 8, Blur: 24,
						Color: s.Hex("#000000").Alpha(0.18)}))
			}),
		)
		panel.Children(func() {
			ui.Column().Style(s.Gap(2), s.Width(s.Fill),
				s.Justify(s.Start)).Children(func() {
				ui.For(items, func(it menuItemSnap) string {
					if it.Divider {
						return "divider:" + it.Key
					}
					return it.Key
				}, func(it menuItemSnap) {
					if it.Divider {
						rkit.Divider(tk)
						return
					}
					menuRowRetained(tk, it, func() {
						open.Set(false)
						onPick(it.Key)
					})
				})
			})
		})
	}, ui.Placement{
		Side: ui.SideBottom, Align: s.End, Offset: 4, EdgeMargin: 8,
		SwallowOutside: true,
	})
}

func menuRowRetained(tk *ui.Signal[*theme.Tokens], it menuItemSnap, onClick func()) {
	el := ui.ButtonBase().Label(it.Label).Role(ui.RoleMenuItem).
		Disabled(it.Disabled)
	if !it.Disabled {
		el.OnClick(onClick)
	}
	el.Style(
		s.Height(32), s.PaddingX(spaceLG), s.Radius(6), s.Gap(spaceLG),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			fg := t.Text
			if it.Danger {
				fg = t.Error
			}
			if it.Disabled {
				fg = t.TextTertiary
			}
			return s.Of(s.TextColor(fg),
				s.Hover(s.Background(t.PrimaryFillQuaternary)))
		}),
	).Children(func() {
		if icon := menuIconSVG(it.Icon); icon != nil {
			ui.Icon(icon).Style(s.Width(15), s.Height(15), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					if it.Danger {
						return t.Error
					}
					return t.TextSecondary
				}))
		}
		ui.Text(it.Label).Style(s.FontSize(13), s.SingleLine(true),
			s.Grow(1), s.MinWidth(0))
	})
}

// menuIconSVG 按名字取菜单图标(与 menuIconsByName 同表,
// retained 菜单行直接画 SVG,不走原生菜单图标)。
func menuIconSVG(name string) *ui.SVG {
	if fn := menuIconsByName[name]; fn != nil {
		return fn()
	}
	return nil
}

func (br *chatHeaderBridge) view(u *UI) {
	br.Builds++
	tk := br.Tk
	ui.Row().Style(
		s.Height(chatHeaderHeight), s.NoShrink(true), s.Width(s.Fill),
		s.Padding(style.Pad(spaceLG, space2XL)), s.Gap(spaceLG),
		s.Align(s.Center), s.Justify(s.SpaceBetween),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceXS),
			s.Justify(s.Start)).Children(func() {
			ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if v := br.Snap.Get(); v != nil {
						return v.Title
					}
					return ""
				}).Style(s.FontSize(15), s.FontWeight(s.Weight(600)),
					s.SingleLine(true), s.MaxWidth(560), s.MinWidth(0),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				ui.Show(func() bool {
					v := br.Snap.Get()
					return v != nil && v.ModeLabel != ""
				}, func() {
					ui.Text(func() string {
						if v := br.Snap.Get(); v != nil {
							return v.ModeLabel
						}
						return ""
					}).Style(s.FontSize(12), s.FontWeight(s.Weight(600)),
						s.SingleLine(true), s.NoShrink(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.PrimaryText
						}))
				})
				ui.For(func() []headerChipSnap {
					if v := br.Snap.Get(); v != nil {
						return v.Chips
					}
					return nil
				}, func(ch headerChipSnap) string { return ch.Label },
					func(ch headerChipSnap) {
						headerChipRetained(tk, ch)
					})
				ui.Show(func() bool {
					v := br.Snap.Get()
					return v != nil && v.ShowSubtitle && v.Subtitle != ""
				}, func() {
					ui.Text(func() string {
						if v := br.Snap.Get(); v != nil {
							return v.Subtitle
						}
						return ""
					}).Style(s.FontSize(12), s.SingleLine(true),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				})
			})
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.MetaLine != ""
			}, func() {
				ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center)).Children(func() {
					ui.Text(func() string {
						if v := br.Snap.Get(); v != nil {
							return v.MetaLine
						}
						return ""
					}).Style(s.FontSize(10.5), s.SingleLine(true), s.MinWidth(0),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextTertiary
						}))
				})
			})
		})
		ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center),
			s.NoShrink(true)).Children(func() {
			ui.For(func() []headerActionSnap {
				if v := br.Snap.Get(); v != nil {
					return v.Actions
				}
				return nil
			}, func(a headerActionSnap) string { return a.Key },
				func(a headerActionSnap) {
					plainTextButtonRetained(tk, a.Label, func() {
						u.chatHeaderAction(a.Key)
						br.inv()
					})
				})
			ui.DynamicOn(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.PluginSlot
				}
				return ""
			}, func(string) {
				if u.Plugins != nil {
					u.Plugins.DrawRetained(plugin.SlotChatHeader)
				}
			})
			menuButtonRetained(tk, "对话操作", lucide.Ellipsis(),
				func() []menuItemSnap {
					if v := br.Snap.Get(); v != nil {
						return v.Menu
					}
					return nil
				}, func(key string) {
					u.conversationMenuAction(br.muiCtx, key)
					br.inv()
				})
			ui.Show(func() bool {
				v := br.Snap.Get()
				return v != nil && v.CapsToggle
			}, func() {
				ui.DynamicOn(func() string {
					if v := br.Snap.Get(); v != nil && v.CapsOpen {
						return "open"
					}
					return "closed"
				}, func(state string) {
					icon, label := lucide.PanelRightOpen(), "展开能力栏"
					if state == "open" {
						icon, label = lucide.PanelRightClose(), "收起能力栏"
					}
					rkit.IconButton(tk, icon, label, false, func() {
						u.capsOpen = !u.capsOpen
						u.capsDetail = ""
						u.capsQuery = ""
						br.inv()
					})
				})
			})
		})
	})
}

// headerChipRetained 是标题行小标签(图标+文字,置顶金色走
// warning 色调,同 kit.Tag gold 口径)。
func headerChipRetained(tk *ui.Signal[*theme.Tokens], ch headerChipSnap) {
	el := ui.Row().Style(
		s.Align(s.Center), s.Gap(4), s.PaddingX(6), s.Height(20),
		s.Radius(4), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			fg, bg := t.TextSecondary, t.PrimaryFillQuaternary
			if ch.Gold {
				fg, bg = t.WarningText, t.WarningBg
			}
			return s.Of(s.Background(bg), s.TextColor(fg))
		}),
	)
	if ch.Tip != "" {
		el.Tooltip(ch.Tip)
	}
	el.Children(func() {
		if icon := menuIconSVG(ch.Icon); icon != nil {
			ui.Icon(icon).Style(s.Width(11), s.Height(11), s.NoShrink(true))
		}
		ui.Text(ch.Label).Style(s.FontSize(11), s.SingleLine(true))
	})
}
