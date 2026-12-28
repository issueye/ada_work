package kit

// forms.go 把宿主表单里仍在使用的 Lobe 输入控件适配到 Onevra:
// 单行 → components.TextBox,多行 → components.TextBox(Multiline),
// 下拉 → components.Select。调用方继续用原来的 *string / 选项描述,
// 输入法、焦点、校验错误与表单字段绑定仍由 MyGo 的输入基元负责。

import (
	"ada_chat/internal/lobe/field"
	ltheme "ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	components "ada_chat/internal/onevra"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/design"
)

// Input 创建 Onevra 单行输入框。默认 Onevra 表面已覆盖 Outlined 语义;
// Invalid 时改用危险色描边,Focus 状态仍由 TextBox 自己处理。
func Input(c *mui.Context, value *string, p field.InputProps) mui.Element {
	e := components.TextBox(c, value, components.TextBoxOptions{LeadingIcon: p.Prefix})
	if p.Placeholder != "" {
		e.Placeholder(p.Placeholder)
	}
	tk := ltheme.TokensOf(c)
	switch p.Variant {
	case field.InputFilled:
		if tk != nil {
			e.Background(tk.PrimaryFillQuaternary)
		}
	case field.InputBorderless:
		e.Background(mui.Transparent).Border(1, mui.Transparent)
		return e
	default:
		// 暖白底上的输入框不再只靠 1.1:1 的色差辨认；不透明容器底配合
		// ControlBorder ≥3:1，同时让占位符颜色在纯净底上达到 4.5:1。
		if tk != nil {
			e.Background(tk.BgContainer)
		}
	}
	if tk != nil {
		switch {
		case p.Invalid:
			e.Border(1, tk.Error)
		case e.Focused():
			// Onevra 已按主色绘制聚焦描边。
		case e.Hovered():
			e.Border(1, design.ControlBorderHover(tk))
		default:
			e.Border(1, design.ControlBorder(tk))
		}
	}
	return e
}

// TextArea 创建 Onevra 多行输入框。Lines 保留最小/最大行数;
// 聊天输入卡的 Borderless 形态通过覆盖背景/描边得到原有无边框输入区。
func TextArea(c *mui.Context, value *string, p field.TextAreaProps) mui.Element {
	e := components.TextBox(c, value, components.TextBoxOptions{Multiline: true})
	if p.Placeholder != "" {
		e.Placeholder(p.Placeholder)
	}
	minRows, maxRows := p.MinRows, p.MaxRows
	if minRows <= 0 {
		minRows = 2
	}
	if maxRows <= 0 {
		maxRows = 8
	}
	e.Lines(minRows, maxRows)
	tk := ltheme.TokensOf(c)
	switch p.Variant {
	case field.InputFilled:
		if tk != nil {
			e.Background(tk.PrimaryFillQuaternary)
		}
	case field.InputBorderless:
		e.Background(mui.Transparent).Border(1, mui.Transparent)
		return e
	default:
		if tk != nil {
			e.Background(tk.BgContainer)
		}
	}
	if tk != nil {
		switch {
		case p.Invalid:
			e.Border(1, tk.Error)
		case e.Focused():
		case e.Hovered():
			e.Border(1, design.ControlBorderHover(tk))
		default:
			e.Border(1, design.ControlBorder(tk))
		}
	}
	return e
}

// Select 使用 Onevra 的触发器与浮层实现字符串下拉选择:面板走
// 原生 ui.PopoverBase+Placement(MatchWidth 同宽、翻转、夹边)。
// p.Options 的图标进入选项前置插槽,当前项在触发器里回显;点击选项
// 写回 *selected 并关闭,调用方照旧读取绑定值或 Changed。
func Select(c *mui.Context, selected *string, p field.SelectProps) mui.Element {
	sel := components.Select(c, selected)
	tr := sel.Trigger
	if p.Disabled {
		tr.Disabled(true)
	}
	tk := ltheme.TokensOf(c)
	var current *field.SelectOption
	for i := range p.Options {
		if p.Options[i].Value == *selected {
			current = &p.Options[i]
			break
		}
	}
	tr.Children(func() {
		var label string
		if current != nil {
			label = current.Label
		} else {
			label = p.Placeholder
		}
		mui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(8).AlignItems(mui.Center).Children(func() {
			if current != nil && current.Icon != nil {
				components.Icon(c, current.Icon).Size(16, 16).
					TextColor(tk.TextSecondary)
			}
			color := tk.Text
			if current == nil {
				color = tk.TextPlaceholder
			}
			components.Text(c, label).SingleLine().Grow(1).Basis(0).MinWidth(0).TextColor(color)
			// 下拉箭头用 SVG 图标:没有它字段看起来像文本输入框。
			components.Icon(c, lucide.ChevronDown()).Size(14, 14).
				TextColor(tk.TextTertiary).Shrink(0)
		})
	})
	// Popup 每帧描述、展开时挂载;面板样式由 Onevra SelectParts.Popup 统一提供。
	sel.Popup(func(panel mui.Element) {
		for _, opt := range p.Options {
			opt := opt
			item := sel.Item(opt.Value).Label(opt.Label).Disabled(opt.Disabled)
			item.Children(func() {
				if opt.Icon != nil {
					components.Icon(c, opt.Icon).Size(15, 15).TextColor(tk.TextSecondary).Shrink(0)
				}
				components.Text(c, opt.Label).Grow(1).Shrink(1).MinWidth(0).FontSize(13).SingleLine()
				if opt.Value == *selected {
					components.Icon(c, lucide.Check()).Size(14, 14).TextColor(tk.PrimaryText).Shrink(0)
				}
			})
		}
	})
	return tr
}
