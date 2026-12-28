package rkit

// forms.go 是 kit.Input/TextArea 的 retained 对应件:草稿是挂载期
// 信号,变化经 OnChange 回调宿主写回(宿主字段仍是真相,快照下一帧
// 带回;聚焦中不拿快照覆盖正在打的字——同步口径见各页桥)。
// 几何口径同 onevra TextBox:单行高 32/圆角 6/字号 13,容器底 +
// ControlBorder 描边,悬停加深,聚焦主色描边。

import (
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/design"
	"ada_chat/internal/lobe/theme"
)

// Input 是单行输入框。label 是无障碍名(空则用 placeholder)。
// onChange 在每次编辑后调用,宿主把 draft.Peek() 写回字段并
// Invalidate;不要在回调里改 draft 本身。
func Input(tk *ui.Signal[*theme.Tokens], draft *ui.Signal[string], label, placeholder string, onChange func()) {
	if label == "" {
		label = placeholder
	}
	ui.TextInputBase(draft).Placeholder(placeholder).OnChange(onChange).Label(label).Style(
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
	ui.TextAreaBase(draft).Placeholder(placeholder).Lines(minRows, maxRows).
		OnChange(onChange).Label(label).Style(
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
