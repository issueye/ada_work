package ui

// 对话标题栏真保留式:标题+模式标识+置顶标签+灰字副
// 标题+元信息一行+对话|看板分段+任务入口(活跃徽标)+
// 对话菜单(轮次详情/产出/能力/协作入口在此),任务/回顾
// 是对话区浮卡(见 status_cards.go;header_action 插件槽
// 在轮次详情弹窗)。宿主帧只折算快照推送;动作回调宿主
// 原有方法,菜单单层 Popover(深度 1),不弹窗套弹窗。
// 窄窗 header 单行:标题+任务+溢出菜单(看板与对话操作
// 收进 ···),元信息与副标题窄窗隐藏不挤标题。

import (
	"strconv"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"
	"ada_chat/internal/ui/rkit"
)

// headerChipSnap 是标题行里的一枚小标签(置顶等)。
type headerChipSnap struct {
	Label string
	Icon  string
	Tip   string
	Gold  bool
}

// headerActionSnap 是顶栏一枚纯文字动作(任务入口)。
// Badge 非空时在文字后画计数徽标(BadgeTone 同汇报色调:
// 0 靛蓝活跃/1 琥珀/2 红)。Tip 是口径说明,Selected 是
// 选中态。
type headerActionSnap struct {
	Key       string
	Label     string
	Badge     string
	BadgeTone int
	Tip       string
	Selected  bool
}

type chatHeaderSnapshot struct {
	SessionID    int
	BotID        int
	Title        string
	Subtitle     string
	ShowSubtitle bool
	ModeLabel    string
	// ShowBoard:「对话|看板」分段切换(无机器人会话不展示);
	// Tasks 是任务入口(活跃子代理徽标)。Narrow 时 header
	// 单行,分段收进溢出菜单只留任务+···。
	ShowBoard bool
	Narrow    bool
	Tasks     headerActionSnap
	// Outputs/Caps 是 header 直达入口(UED 批3):产出/能力
	// 不只藏在 ··· 菜单里,宽窄窗都可见。
	Outputs  headerActionSnap
	Caps     headerActionSnap
	Chips    []headerChipSnap
	MetaLine string
	Menu     []menuItemSnap
}

type chatHeaderBridge struct {
	*rkit.Bridge[chatHeaderSnapshot]
	hostCtx *hostui.Context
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
	if br.hostCtx != nil {
		br.hostCtx.Invalidate()
	}
}

func (br *chatHeaderBridge) snap() *chatHeaderSnapshot { return br.Snap.Peek() }

// plainTextButtonRetained 是顶栏纯文字动作的 retained 形态:
// 无描边盒子,悬停一档灰底,圆角 6(plainTextButton 对应件)。
func plainTextButtonRetained(tk *ui.Signal[*theme.Tokens], label string, onClick func()) {
	plainTextButtonRetainedState(tk, label, false, onClick)
}

func plainTextButtonRetainedState(tk *ui.Signal[*theme.Tokens], label string, selected bool, onClick func()) {
	rkit.FocusRing(ui.ButtonBase().Label(label).OnClick(onClick)).Style(
		s.MinHeight(28), s.PaddingX(spaceLG), s.Radius(6), s.NoShrink(true),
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
// headerActionButtonRetained 是顶栏动作钮:纯文字+可选异常
// 徽标(计数小 pill,琥珀/红),无徽标与 plainTextButton 同形。
func headerActionButtonRetained(tk *ui.Signal[*theme.Tokens],
	a headerActionSnap, onClick func()) {
	label := a.Label
	if a.Badge != "" && a.BadgeTone > 0 {
		label = a.Label + "（" + a.Badge + " 项异常）"
	} else if a.Badge != "" {
		label = a.Label + "（" + a.Badge + " 个活跃）"
	}
	tip := label
	if a.Tip != "" {
		tip = a.Tip
	}
	rkit.FocusRing(ui.ButtonBase()).Label(label).Tooltip(tip).OnClick(onClick).Style(
		s.MinHeight(28), s.PaddingX(spaceLG), s.Radius(6), s.NoShrink(true),
		s.Gap(spaceSM),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			if a.Selected {
				return s.Of(s.Background(design.SelectedSurface(t)),
					s.TextColor(t.Text),
					s.BorderWidth(style.Pad(1)),
					s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid))
			}
			return s.Of(s.TextColor(t.TextSecondary),
				s.Hover(s.Background(design.HoverSurface(t))))
		}),
	).Children(func() {
		ui.Text(a.Label).Style(s.FontSize(13), s.SingleLine(true))
		if a.Badge != "" {
			ui.Box().Style(s.MinWidth(16), s.Height(16), s.Radius(8),
				s.PaddingX(4), s.NoShrink(true),
				s.Direction(s.Horizontal), s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					bg, fg := t.PrimaryBg, t.PrimaryText
					if a.BadgeTone == 1 {
						bg, fg = t.WarningBg, t.WarningText
					}
					if a.BadgeTone >= 2 {
						bg, fg = t.ErrorBg, t.ErrorText
					}
					return s.Of(s.Background(bg), s.TextColor(fg))
				})).Children(func() {
				ui.Text(a.Badge).Style(s.FontSize(12),
					s.FontWeight(s.Weight(600)), s.SingleLine(true))
			})
		}
	})
}

// headerSegmentRetained 是「对话|看板」分段切换:外框发丝线
// 圆角 6,对话选中态灰底(本页),看板点击进看板页。
func (br *chatHeaderBridge) headerSegmentRetained(u *UI,
	tk *ui.Signal[*theme.Tokens]) {
	ui.Row().Label("对话与看板").Role(ui.RoleTabList).Style(
		s.NoShrink(true), s.Radius(6), s.Padding(2), s.Gap(2),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(1)),
				s.BorderColor(t.BorderSecondary),
				s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		for _, seg := range []struct {
			label    string
			selected bool
		}{{"对话", true}, {"看板", false}} {
			seg := seg
			rkit.FocusRing(ui.ButtonBase()).Label(seg.label).Tooltip(seg.label).
				Role(ui.RoleTab).AccessSelected(seg.selected).Checked(seg.selected).
				OnClick(func() {
					if !seg.selected {
						u.chatHeaderAction("board")
						br.inv()
					}
				}).Style(
				s.MinHeight(28), s.PaddingX(spaceLG), s.Radius(5),
				s.NoShrink(true), s.Direction(s.Horizontal),
				s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Dynamic(func() s.Attr {
					t := tk.Get()
					if seg.selected {
						return s.Of(
							s.Background(design.SelectedSurface(t)),
							s.TextColor(t.Text),
							s.BorderWidth(style.Pad(1)),
							s.BorderColor(t.BorderSecondary),
							s.BorderStyle(s.Solid))
					}
					return s.Of(s.TextColor(t.TextSecondary),
						s.Hover(s.Background(design.HoverSurface(t))))
				}),
			).Children(func() {
				ui.Text(seg.label).Style(s.FontSize(13),
					s.SingleLine(true), s.Dynamic(func() s.Attr {
						if seg.selected {
							return s.FontWeight(s.Weight(600))
						}
						return s.Attr{}
					}))
			})
		}
	})
}

func menuButtonRetained(u *UI, tk *ui.Signal[*theme.Tokens],
	triggerLabel string, triggerIcon *ui.SVG,
	items func() []menuItemSnap, onPick func(string)) {
	open := ui.NewSignal(false)
	if u != nil {
		if len(u.menuSignals) > 64 {
			kept := u.menuSignals[:0]
			for _, sig := range u.menuSignals {
				if sig.Peek() {
					kept = append(kept, sig)
				}
			}
			u.menuSignals = kept
		}
		u.menuSignals = append(u.menuSignals, open)
	}
	trigger := rkit.IconButtonEl(tk, triggerIcon, triggerLabel, false, func() {
		open.Set(!open.Peek())
	})
	// Esc 分层(批7):菜单开着时 Esc 只关菜单并记时刻,
	// 宿主抽屉 Esc 查询据此不连关抽屉。
	escClose := func(ev ui.KeyEvent) bool {
		if ev.Key == ui.KeyEscape && ev.Mods == 0 && open.Peek() {
			open.Set(false)
			if u != nil {
				u.menuEscAt = time.Now()
			}
			return true
		}
		return false
	}
	trigger.OnKey(escClose)
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Role(ui.RoleMenu).Style(
			s.Radius(6), s.Padding(spaceSM), s.MinWidth(200),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(s.Background(t.BgElevated),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid))
			}),
		)
		panel.Children(func() {
			// 键盘可达(批7):菜单列 FocusGroup 上下方向键移
			// 焦点,Enter 触发聚焦项,Esc/点外关(PopoverBase)。
			ui.Column().FocusGroup(ui.Vertical).OnKey(escClose).
				Style(s.Gap(2), s.Width(s.Fill),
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
	el := rkit.FocusRing(ui.ButtonBase()).Label(it.Label).Role(ui.RoleMenuItem).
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
				s.Hover(s.Background(t.FillTertiary)))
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
		if it.Hint != "" {
			ui.Text(it.Hint).Style(s.FontSize(fontCaption),
				s.SingleLine(true), s.NoShrink(true),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextQuaternary
				}))
		}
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
	// header 恒单行;结构只随 Narrow 切换重建(窄窗标题
	// 精简+动作收拢),动作按钮本身走绑定不逐帧重建。
	ui.DynamicOn(func() bool {
		v := br.Snap.Get()
		return v != nil && v.Narrow
	}, func(narrow bool) {
		ui.Row().Style(
			s.Height(chatHeaderHeight), s.NoShrink(true), s.Width(s.Fill),
			s.Padding(style.Pad(spaceLG, space2XL)), s.Gap(spaceLG),
			s.Align(s.Center), s.Justify(s.SpaceBetween),
		).Children(func() {
			br.headerTitleRetained(tk, narrow)
			br.headerActionsRetained(u, tk, narrow)
		})
	})
}

// headerTitleRetained 是标题列:标题+模式+标签+副标题一行,
// 元信息弱化一行。
func (br *chatHeaderBridge) headerTitleRetained(tk *ui.Signal[*theme.Tokens], narrow bool) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(spaceXS),
		s.Justify(s.Start)).Children(func() {
		ui.Row().Style(s.Gap(spaceLG), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.Title
				}
				return ""
			}).Style(s.FontSize(16), s.FontWeight(s.Weight(600)),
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
				return !narrow && v != nil && v.ShowSubtitle &&
					v.Subtitle != ""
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
			return !narrow && v != nil && v.MetaLine != ""
		}, func() {
			ui.Text(func() string {
				if v := br.Snap.Get(); v != nil {
					return v.MetaLine
				}
				return ""
			}).Style(s.FontSize(12), s.SingleLine(true), s.MinWidth(0),
				rkit.Fg(tk, func(t *theme.Tokens) s.Color {
					return t.TextTertiary
				}))
		})
	})
}

// headerActionSlot 是一枚 header 文字动作的绑定槽:快照
// 变化只重建这一枚,不逐帧重建整行。
func (br *chatHeaderBridge) headerActionSlot(u *UI,
	tk *ui.Signal[*theme.Tokens], key string,
	pick func(*chatHeaderSnapshot) headerActionSnap) {
	ui.DynamicOn(func() string {
		if v := br.Snap.Get(); v != nil {
			a := pick(v)
			return a.Label + "|" + a.Badge + "|" +
				strconv.Itoa(a.BadgeTone) + "|" + a.Tip +
				"|" + strconv.FormatBool(a.Selected)
		}
		return ""
	}, func(string) {
		if v := br.snap(); v != nil {
			headerActionButtonRetained(tk, pick(v), func() {
				u.chatHeaderAction(key)
				br.inv()
			})
		}
	})
}

// headerActionsRetained 是 header 动作行:宽窗对话|看板
// 分段+任务(徽标)/产出/能力直达+··· 菜单;窄窗分段不
// 占行,「看板」并入 ··· 溢出菜单首项,任务/产出/能力
// 仍可见不藏菜单。菜单仍单层自绘 Popover。
func (br *chatHeaderBridge) headerActionsRetained(u *UI,
	tk *ui.Signal[*theme.Tokens], narrow bool) {
	ui.Row().Style(s.Gap(spaceSM), s.Align(s.Center),
		s.NoShrink(true)).Children(func() {
		ui.Show(func() bool {
			v := br.Snap.Get()
			return !narrow && v != nil && v.ShowBoard
		}, func() {
			br.headerSegmentRetained(u, tk)
		})
		br.headerActionSlot(u, tk, "tasks",
			func(v *chatHeaderSnapshot) headerActionSnap { return v.Tasks })
		br.headerActionSlot(u, tk, "outputs",
			func(v *chatHeaderSnapshot) headerActionSnap { return v.Outputs })
		br.headerActionSlot(u, tk, "caps",
			func(v *chatHeaderSnapshot) headerActionSnap { return v.Caps })
		menuButtonRetained(u, tk, "对话操作", lucide.Ellipsis(),
			func() []menuItemSnap {
				v := br.Snap.Get()
				if v == nil {
					return nil
				}
				if !narrow || !v.ShowBoard {
					return v.Menu
				}
				// 窄窗溢出菜单:看板入口首项+分隔线+对话操作。
				items := []menuItemSnap{
					{Key: "board", Label: "看板", Icon: "board"},
					{Key: "board-divider", Divider: true},
				}
				return append(items, v.Menu...)
			}, func(key string) {
				if key == "board" {
					u.chatHeaderAction("board")
				} else {
					u.conversationMenuAction(br.hostCtx, key)
				}
				br.inv()
			})
	})
}

// headerChipRetained 是标题行小标签(图标+文字,置顶金色走
// warning 色调,同 kit.Tag gold 口径)。
func headerChipRetained(tk *ui.Signal[*theme.Tokens], ch headerChipSnap) {
	el := ui.Row().Style(
		s.Align(s.Center), s.Gap(4), s.PaddingX(6), s.Height(22),
		s.Radius(4), s.NoShrink(true),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			fg, bg := t.TextSecondary, t.FillTertiary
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
		ui.Text(ch.Label).Style(s.FontSize(12), s.SingleLine(true))
	})
}
