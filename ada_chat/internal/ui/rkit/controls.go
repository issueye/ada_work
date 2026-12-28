package rkit

// controls.go 是 onevra Switch/Select 与宿主空态的 retained
// 对应件(批 E 第二轮)。开关走原生 SwitchBase(主题由宿主
// Palette 映射),下拉走原生 PopoverBase+Placement 同宽锚定
// (批 B 口径:翻转/夹边/点外与 Esc 关闭归 mygo),面板外观按
// 主页面令牌自绘。

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/lobe/theme"
)

// Switch 是开关件:checked 读快照(绑定),本地信号承载控件状态,
// 外部变化经 Watch 同步,用户切换经 onToggle 回调宿主写回。
// label 是无障碍名;hideLabel 时不画可见文字。
func Switch(tk *ui.Signal[*theme.Tokens], label string, hideLabel bool, checked func() bool, onToggle func(bool)) {
	on := ui.NewSignal(checked())
	ui.Watch(checked, func(v, _ bool) {
		if on.Peek() != v {
			on.Set(v)
		}
	})
	ui.Row().Style(s.Align(s.Center), s.Gap(design.SpaceLG), s.NoShrink(true)).Children(func() {
		// 原生 Switch 带轨道/旋钮外观(36×20,主题强调色);可见
		// 标签由本件自绘,无障碍名后置覆盖。
		ui.Switch(on, "").Label(label).OnChange(func() {
			onToggle(on.Peek())
		})
		if !hideLabel && label != "" {
			ui.Text(label).Style(s.FontSize(13), s.SingleLine(true),
				Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		}
	})
}

// SelectOption 是下拉的一项。
type SelectOption struct {
	Value    string
	Label    string
	Icon     *ui.SVG
	Disabled bool
}

// Select 是下拉选择件(kit.Select 对应件):触发器高 32/圆角 6/
// 容器底+描边,当前项回显+下拉箭头;面板同宽贴下方,选项行高
// 32,当前项带勾。currentLabel/selectedValue 读快照绑定。
func Select(tk *ui.Signal[*theme.Tokens], label, placeholder string, options []SelectOption, selectedValue func() string, onPick func(string)) {
	open := ui.NewSignal(false)
	trigger := ui.ButtonBase().Label(label).
		OnClick(func() { open.Set(!open.Peek()) }).Style(
		s.Height(32), s.PaddingX(10), s.Radius(6), s.Gap(design.SpaceLG),
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.Grow(1), s.MinWidth(0), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.Background(t.BgContainer), s.TextColor(t.Text),
				s.BorderWidth(style.Pad(1)), s.BorderColor(design.ControlBorder(t)),
				s.BorderStyle(s.Solid),
				s.Hover(s.BorderColor(design.ControlBorderHover(t))),
			)
		}),
	)
	trigger.Children(func() {
		ui.Text(func() string {
			v := selectedValue()
			for _, o := range options {
				if o.Value == v {
					return o.Label
				}
			}
			return placeholder
		}).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				if selectedValue() == "" {
					return s.TextColor(t.TextPlaceholder)
				}
				return s.TextColor(t.Text)
			}))
		ui.Icon(lucide.ChevronDown()).Style(s.Width(14), s.Height(14), s.NoShrink(true),
			Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Role(ui.RoleMenu).Style(
			s.Radius(8), s.Padding(4), s.MaxHeight(360),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(
					s.Background(t.BgElevated),
					s.BorderWidth(style.Pad(1)), s.BorderColor(t.BorderSecondary),
					s.BorderStyle(s.Solid),
					s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.Hex("#000000").Alpha(0.18)}),
				)
			}),
		)
		panel.Children(func() {
			ui.ScrollView().Style(s.MaxHeight(352), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Gap(2)).Children(func() {
					for _, o := range options {
						opt := o
						ui.ButtonBase().Label(opt.Label).Role(ui.RoleMenuItem).
							Disabled(opt.Disabled).
							OnClick(func() {
								open.Set(false)
								onPick(opt.Value)
							}).Style(
							s.Height(32), s.PaddingX(8), s.Radius(6), s.Gap(design.SpaceLG),
							s.Direction(s.Horizontal), s.Align(s.Center),
							s.Width(s.Fill), s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								t := tk.Get()
								return s.Of(s.TextColor(t.Text),
									s.Hover(s.Background(t.PrimaryFillQuaternary)))
							}),
						).Children(func() {
							if opt.Icon != nil {
								ui.Icon(opt.Icon).Style(s.Width(15), s.Height(15), s.NoShrink(true),
									Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
							}
							ui.Text(opt.Label).Style(s.FontSize(13), s.SingleLine(true),
								s.Grow(1), s.MinWidth(0))
							if opt.Value == selectedValue() {
								ui.Icon(lucide.Check()).Style(s.Width(14), s.Height(14), s.NoShrink(true),
									Fg(tk, func(t *theme.Tokens) s.Color { return t.PrimaryText }))
							}
						})
					}
				})
			})
		})
	}, ui.Placement{
		Side: ui.SideBottom, Align: s.Start, Offset: 4, EdgeMargin: 8,
		MatchWidth: true, SwallowOutside: true,
	})
}

// EmptyState 是宿主空态(emptyState 对应件):细线图标+标题+说明,
// 说明宽 380 中文约 27 字一行,色 TextSecondary。
func EmptyState(tk *ui.Signal[*theme.Tokens], icon *ui.SVG, title, desc string, action func()) {
	ui.Column().Style(
		s.Gap(design.SpaceSM), s.Align(s.Center), s.Width(s.Fill),
		s.Padding(style.Pad(design.Space3XL, design.SpaceLG)),
	).Children(func() {
		if icon != nil {
			ui.Row().Style(s.Width(52), s.Height(52), s.NoShrink(true),
				s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Icon(icon).Style(s.Width(28), s.Height(28), s.NoShrink(true),
					Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			})
		}
		if title != "" {
			ui.Text(title).Style(s.FontSize(20), s.FontWeight(s.Weight(600)),
				s.LineHeight(1.35), s.TextAlign(s.Center),
				s.Margin(style.Pad(design.Space10, 0, 0, 0)),
				Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
		}
		if desc != "" {
			ui.Text(desc).Style(s.FontSize(design.FontLabel), s.LineHeight(1.6),
				s.TextAlign(s.Center), s.MaxWidth(380),
				Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
		}
		if action != nil {
			ui.Row().Style(s.Margin(style.Pad(design.SpaceXL, 0, 0, 0))).Children(action)
		}
	})
}
