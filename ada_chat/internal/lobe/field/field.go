// Package field 是 lobe-mygo field 的替代:输入框/文本域/下拉描述
// 与原生绘制(外观由 kit 或本包统一:描边容器、6px 圆角)。
package field

import (
	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/mui"

	"github.com/Cyenoch/mygoicons/lucide"
)

type InputVariant int

const (
	InputOutlined InputVariant = iota
	InputFilled
	InputBorderless
)

type InputProps struct {
	Variant     InputVariant
	Size        theme.Size
	Placeholder string
	Prefix      *mui.SVG
	Suffix      *mui.SVG
	Invalid     bool
	Password    bool
}

type TextAreaProps struct {
	Variant     InputVariant
	Placeholder string
	MinRows     int
	MaxRows     int
	Invalid     bool
}

type SelectOption struct {
	Value    string
	Label    string
	Icon     *mui.SVG
	Disabled bool
}

type SelectProps struct {
	Options     []SelectOption
	Placeholder string
	Variant     InputVariant
	Size        theme.Size
	Disabled    bool
}

// Bounds 是控件边界占位(旧 lobe 布局回读,替代件返回零值)。
type Bounds struct{ X, Y, W, H float32 }

// Value 是字段值包装占位。
type Value = any

func surface(c *mui.Context, variant InputVariant, invalid bool) mui.Element {
	tk := theme.TokensOf(c)
	e := mui.Row(c).AlignItems(mui.Center).Gap(6).PaddingX(10).Radius(6)
	switch variant {
	case InputFilled:
		e.Background(tk.FillSecondary)
	case InputBorderless:
	default:
		e.Background(tk.BgContainer).Border(1, tk.Border)
	}
	if invalid {
		e.Border(1, tk.Error)
	}
	return e
}

// Input 画单行输入框。
func Input(c *mui.Context, value *string, p InputProps) mui.Element {
	tk := theme.TokensOf(c)
	h := float32(32)
	if p.Size == theme.Small {
		h = 28
	}
	if p.Size == theme.Large {
		h = 40
	}
	e := surface(c, p.Variant, p.Invalid).Height(h)
	e.Children(func() {
		if p.Prefix != nil {
			mui.Icon(c, p.Prefix).FontSize(14).TextColor(tk.TextTertiary).Shrink(0)
		}
		in := mui.TextInputBase(c, value).Grow(1).Basis(0).MinWidth(0)
		in.Placeholder(p.Placeholder).FontSize(13).TextColor(tk.Text)
		if p.Password {
			in.Password()
		}
		if p.Suffix != nil {
			mui.Icon(c, p.Suffix).FontSize(14).TextColor(tk.TextTertiary).Shrink(0)
		}
	})
	return e
}

// TextArea 画多行输入框。
func TextArea(c *mui.Context, value *string, p TextAreaProps) mui.Element {
	tk := theme.TokensOf(c)
	rows := p.MinRows
	if rows <= 0 {
		rows = 2
	}
	e := surface(c, p.Variant, p.Invalid).PaddingY(8).AlignItems(mui.Start)
	e.Children(func() {
		mui.TextAreaBase(c, value).Grow(1).Basis(0).MinWidth(0).
			Placeholder(p.Placeholder).FontSize(13).TextColor(tk.Text).
			MinHeight(float32(rows) * 20)
	})
	return e
}

// Select 画下拉选择(触发器 + 浮层选项,弹窗深度 1)。
func Select(c *mui.Context, selected *string, p SelectProps) mui.Element {
	tk := theme.TokensOf(c)
	label := p.Placeholder
	for _, o := range p.Options {
		if selected != nil && o.Value == *selected {
			label = o.Label
		}
	}
	h := float32(32)
	if p.Size == theme.Small {
		h = 28
	}
	trigger := surface(c, p.Variant, false).Height(h)
	trigger.Role(mui.RoleButton).Label(label).Disabled(p.Disabled)
	trigger.Children(func() {
		mui.Text(c, label).FontSize(13).TextColor(tk.Text).Grow(1).SingleLine()
		mui.Icon(c, lucide.ChevronDown()).Size(14, 14).TextColor(tk.TextTertiary).Shrink(0)
	})
	open := selectOpen(c, trigger)
	if open && !p.Disabled {
		// 面板锚定触发器(同宽贴下方、放不下翻上、超高滚动),
		// 不写死窗口坐标;与 onevra 下拉共用 mui 锚定几何。
		mui.AnchoredOverlay(c, trigger, &open, mui.AnchoredOptions{
			MinWidth: 200, MaxHeight: 360, Height: float32(len(p.Options))*32 + 8,
		}, func(panel mui.Element, maxHeight float32) {
			panel.Background(tk.BgElevated).Border(1, tk.BorderSecondary).Radius(8).Padding(4).
				Shadow(0, 8, 24, 0, mui.Hex("#000000").Alpha(0.18))
			panel.Children(func() {
				mui.Scroll(c).MaxHeight(maxHeight - 8).Children(func() {
					mui.Column(c).Gap(2).Children(func() {
						for _, o := range p.Options {
							row := mui.Row(c).AlignItems(mui.Center).Gap(8).Height(30).PaddingX(8).Radius(6)
							row.Role(mui.RoleMenuItem).Label(o.Label).Disabled(o.Disabled)
							if row.Hovered() && !o.Disabled {
								row.Background(tk.FillSecondary)
							}
							row.Children(func() {
								if o.Icon != nil {
									mui.Icon(c, o.Icon).FontSize(14).TextColor(tk.TextSecondary)
								}
								mui.Text(c, o.Label).FontSize(13).TextColor(tk.Text).SingleLine()
							})
							if row.Clicked() && !o.Disabled {
								if selected != nil {
									*selected = o.Value
								}
								setSelectOpen(c, trigger, false)
								c.Invalidate()
							}
						}
					})
				})
			})
		})
		if !open {
			// 遮罩/Esc 关闭经 AnchoredOverlay 回写 open,同步回状态表。
			selectStates[trigger.KeyID()] = false
		}
	}
	return trigger
}

// 下拉开合状态按触发器身份存放在 Context 的帧外状态里:
// 用包级 map 以元素 key 索引(单窗口足够,关窗即弃)。
var selectStates = map[string]bool{}

func selectOpen(c *mui.Context, trigger mui.Element) bool {
	if trigger.Clicked() {
		selectStates[trigger.KeyID()] = !selectStates[trigger.KeyID()]
	}
	return selectStates[trigger.KeyID()]
}

func setSelectOpen(c *mui.Context, trigger mui.Element, open bool) {
	selectStates[trigger.KeyID()] = open
	c.Invalidate()
}
