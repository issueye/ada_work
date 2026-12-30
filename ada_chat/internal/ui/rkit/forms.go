package rkit

// forms.go 是 kit.Input/TextArea 的 retained 对应件:草稿是挂载期
// 信号,变化经 OnChange 回调宿主写回(宿主字段仍是真相,快照下一帧
// 带回;聚焦中不拿快照覆盖正在打的字——同步口径见各页桥)。
// 几何口径同 onevra TextBox:单行高 32/圆角 6/字号 13,容器底 +
// ControlBorder 描边,悬停加深,聚焦主色描边。

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/theme"
)

// Input 是单行输入框。label 是无障碍名(空则用 placeholder)。
// onChange 在每次编辑后调用,宿主把 draft.Peek() 写回字段并
// Invalidate;不要在回调里改 draft 本身。
func Input(tk *ui.Signal[*theme.Tokens], draft *ui.Signal[string], label, placeholder string, onChange func()) ui.Element {
	return input(tk, draft, label, placeholder, false, onChange, nil)
}

// InputSubmit 同 Input,Enter 触发 onSubmit(单行发送框:
// 与主输入区 Enter 发送肌肉记忆一致,不再按了没反应)。
func InputSubmit(tk *ui.Signal[*theme.Tokens], draft *ui.Signal[string], label, placeholder string, onChange, onSubmit func()) {
	input(tk, draft, label, placeholder, false, onChange, onSubmit)
}

// PasswordInput 是密码输入框(API Key 等)。
func PasswordInput(tk *ui.Signal[*theme.Tokens], draft *ui.Signal[string], label, placeholder string, onChange func()) {
	input(tk, draft, label, placeholder, true, onChange, nil)
}

func input(tk *ui.Signal[*theme.Tokens], draft *ui.Signal[string], label, placeholder string, password bool, onChange, onSubmit func()) ui.Element {
	if label == "" {
		label = placeholder
	}
	ti := ui.TextInputBase(draft)
	if onSubmit != nil {
		ti.OnSubmit(onSubmit)
	}
	el := ti.Placeholder(placeholder).Password(password).OnChange(onChange).Label(label)
	return FocusRing(el).Style(
		s.Height(32), s.PaddingX(10), s.Radius(6),
		s.Grow(1), s.MinWidth(0), s.FontSize(13),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.Background(t.BgContainer), s.TextColor(t.Text),
				s.BorderWidth(style.Pad(1)), s.BorderColor(design.ControlBorder(t)),
				s.BorderStyle(s.Solid),
				s.Hover(s.BorderColor(design.ControlBorderHover(t))),
				s.Focused(s.BorderColor(t.Primary)),
			)
		}),
	)
}

// SearchInput 是带放大镜前缀的搜索框(kit.Input Prefix 对应件):
// 输入框占满容器(左内边距让出图标位),图标叠加在左;容器只承载
// 边框/底色,标签与焦点都在输入框本身,整框点击即聚焦。
func SearchInput(tk *ui.Signal[*theme.Tokens], draft *ui.Signal[string], label, placeholder string, onChange func()) ui.Element {
	if label == "" {
		label = placeholder
	}
	var input ui.Element
	// 外层只定位图标,不带 Label/边框:无障碍名与几何都落在
	// 输入框本身(同名外框会让 Access 取到无 Value 的容器)。
	ui.Row().Style(
		s.Height(32), s.Align(s.Center),
		s.Grow(1), s.MinWidth(0), s.Position(s.Relative),
	).Children(func() {
		input = FocusRing(ui.TextInputBase(draft).Placeholder(placeholder).OnChange(onChange).Label(label)).Style(
			s.Grow(1), s.MinWidth(0), s.FontSize(13), s.Height(32),
			s.PaddingLeft(34), s.PaddingRight(10), s.Radius(6),
			s.Dynamic(func() s.Attr {
				t := tk.Get()
				return s.Of(
					s.Background(t.BgContainer), s.TextColor(t.Text),
					s.BorderWidth(style.Pad(1)), s.BorderColor(design.ControlBorder(t)),
					s.BorderStyle(s.Solid),
					s.Hover(s.BorderColor(design.ControlBorderHover(t))),
					s.Focused(s.BorderColor(t.Primary)),
				)
			}),
		)
		ui.Icon(lucide.Search()).Style(
			s.Width(14), s.Height(14), s.NoShrink(true),
			s.Position(s.Absolute), s.Left(10), s.Top(9),
			Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
	})
	return input
}

// TextArea 是多行输入框,行数范围同 kit.TextArea 的 Lines。
func TextArea(tk *ui.Signal[*theme.Tokens], draft *ui.Signal[string], label, placeholder string, minRows, maxRows int, onChange func()) {
	if label == "" {
		label = placeholder
	}
	if minRows <= 0 {
		minRows = 2
	}
	if maxRows <= 0 {
		maxRows = 8
	}
	FocusRing(ui.TextAreaBase(draft).Placeholder(placeholder).Lines(minRows, maxRows).
		OnChange(onChange).Label(label)).Style(
		s.Padding(style.Pad(8, 10)), s.Radius(6),
		s.Grow(1), s.MinWidth(0), s.FontSize(13), s.LineHeight(1.5),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.Background(t.BgContainer), s.TextColor(t.Text),
				s.BorderWidth(style.Pad(1)), s.BorderColor(design.ControlBorder(t)),
				s.BorderStyle(s.Solid),
				s.Hover(s.BorderColor(design.ControlBorderHover(t))),
				s.Focused(s.BorderColor(t.Primary)),
			)
		}),
	)
}

// FieldRow 是设置字段行:左标签+说明,右控件列(宽 360/上限 54%),
// 发丝线分隔。口径同 settingsFieldRowSized。
func FieldRow(tk *ui.Signal[*theme.Tokens], label, desc string, required bool, control func()) {
	ui.Row().Style(
		s.Align(s.Center), s.Width(s.Fill), s.Gap(design.Space2XL),
		s.Dynamic(func() s.Attr {
			t := tk.Get()
			return s.Of(
				s.BorderWidth(style.Pad(0, 0, 1, 0)),
				s.BorderColor(t.BorderSecondary), s.BorderStyle(s.Solid))
		}),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(design.SpaceSM)).Children(func() {
			ui.Row().Style(s.Gap(design.SpaceSM), s.Align(s.Center)).Children(func() {
				ui.Text(label).Tooltip(label).Style(s.FontSize(design.FontBody),
					s.FontWeight(s.Weight(500)), s.SingleLine(true),
					Fg(tk, func(t *theme.Tokens) s.Color { return t.Text }))
				if required {
					ui.Text("*").Style(s.FontSize(design.FontBody),
						Fg(tk, func(t *theme.Tokens) s.Color { return t.Error }))
				}
			})
			if desc != "" {
				ui.Text(desc).Style(s.FontSize(design.FontCaption), s.LineHeight(1.44),
					Fg(tk, func(t *theme.Tokens) s.Color { return t.TextDescription }))
			}
		})
		ui.Column().Style(s.Width(300), s.MaxWidth(s.Percent(54)),
			s.Padding(style.Pad(design.SpaceXL, 0))).Children(control)
	})
}
