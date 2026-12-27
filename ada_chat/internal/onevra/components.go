// Package onevra 是 onevra/source/components 的自研替代:
// 按钮/图标按钮/徽章/输入/下拉/菜单/页签/侧栏/对话框/Toast/
// 设置页,建在 mui 对账层 + lobe 令牌之上,视觉口径中性灰阶。
package onevra

import (
	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/mui"
)

// --- Button ---

type ButtonVariant int

const (
	ButtonPrimary ButtonVariant = iota
	ButtonSecondary
	ButtonOutline
	ButtonGhost
	ButtonLink
)

// Button 画按钮(主操作中性实心,次级描边/柔和填充)。
func Button(c *mui.Context, label string, variant ButtonVariant) mui.Element {
	tk := theme.TokensOf(c)
	b := mui.ButtonBase(c).Label(label).Height(32).PaddingX(14).Radius(6).Center().Gap(6)
	switch variant {
	case ButtonPrimary:
		b.Background(tk.BgSolid).TextColor(tk.TextLightSolid)
		if b.Hovered() && !b.IsDisabled() {
			b.Background(tk.BgSolidHover)
		}
		if b.Pressed() {
			b.Background(tk.BgSolidActive)
		}
	case ButtonSecondary:
		b.Background(tk.FillSecondary).TextColor(tk.Text)
	case ButtonGhost, ButtonLink:
		b.TextColor(tk.TextSecondary)
		if b.Hovered() {
			b.Background(tk.FillSecondary).TextColor(tk.Text)
		}
	default: // Outline
		b.Background(tk.BgLayout).TextColor(tk.Text).Border(1, tk.Border)
		if b.Hovered() && !b.IsDisabled() {
			b.Background(tk.FillSecondary)
		}
	}
	b.Children(func() {
		mui.Text(c, label).FontSize(13).SingleLine()
	})
	return b
}

type IconButtonStyle int

const (
	IconButtonPlain IconButtonStyle = iota
	IconButtonCompact
)

// IconButton 画图标按钮。
func IconButton(c *mui.Context, icon *mui.SVG, label string, style IconButtonStyle) mui.Element {
	tk := theme.TokensOf(c)
	box, glyph := float32(32), float32(16)
	if style == IconButtonCompact {
		box, glyph = 28, 14
	}
	b := mui.ButtonBase(c).Label(label).Tooltip(label).Size(box, box).Radius(6).Center().
		TextColor(tk.TextSecondary)
	if b.Hovered() || b.Focused() {
		b.Background(tk.FillSecondary).TextColor(tk.Text)
	}
	b.Children(func() {
		mui.Icon(c, icon).FontSize(glyph)
	})
	return b
}

// Icon 画图标。
func Icon(c *mui.Context, svg *mui.SVG) mui.Element {
	return mui.Icon(c, svg)
}

// TextElement 是文本句柄(带 Element 字段供 kit 取用)。
type TextElement struct {
	Element mui.Element
}

func Text(c *mui.Context, value string) TextElement {
	tk := theme.TokensOf(c)
	return TextElement{Element: mui.Text(c, value).FontSize(13).TextColor(tk.Text)}
}
func (t TextElement) Bold() TextElement          { t.Element.FontWeight(600); return t }
func (t TextElement) SingleLine() TextElement    { t.Element.SingleLine(); return t }
func (t TextElement) Grow(f float32) TextElement { t.Element.Grow(f); return t }
func (t TextElement) Shrink(f float32) TextElement {
	t.Element.Shrink(f)
	return t
}
func (t TextElement) Basis(v float32) TextElement { t.Element.Basis(v); return t }
func (t TextElement) MinWidth(v float32) TextElement {
	t.Element.MinWidth(v)
	return t
}
func (t TextElement) FontSize(v float32) TextElement {
	t.Element.FontSize(v)
	return t
}
func (t TextElement) FontWeight(w int) TextElement {
	t.Element.FontWeight(w)
	return t
}
func (t TextElement) LineHeight(m float32) TextElement {
	t.Element.LineHeight(m)
	return t
}
func (t TextElement) TextColor(col mui.Color) TextElement {
	t.Element.TextColor(col)
	return t
}

// --- Badge ---

type BadgeTone int

const (
	BadgeNeutral BadgeTone = iota
	BadgeAccent
	BadgeSuccess
	BadgeWarning
	BadgeDanger
)

type BadgeOptions struct {
	Tone BadgeTone
	Icon *mui.SVG
}

// Badge 画语义徽章。
func Badge(c *mui.Context, label string, o BadgeOptions) mui.Element {
	tk := theme.TokensOf(c)
	fg, bg := tk.TextSecondary, tk.FillSecondary
	switch o.Tone {
	case BadgeDanger:
		fg, bg = tk.ErrorText, tk.ErrorBg
	case BadgeWarning:
		fg, bg = tk.WarningText, tk.WarningBg
	case BadgeSuccess:
		fg, bg = tk.SuccessText, tk.SuccessBg
	case BadgeAccent:
		fg, bg = tk.InfoText, tk.InfoBg
	}
	e := mui.Row(c).AlignItems(mui.Center).Gap(4).PaddingX(6).Height(20).Radius(4).
		Background(bg).TextColor(fg)
	e.Children(func() {
		if o.Icon != nil {
			mui.Icon(c, o.Icon).FontSize(12)
		}
		mui.Text(c, label).FontSize(11).SingleLine()
	})
	return e
}

// --- TextBox / Switch / Spinner / Tooltip ---

type TextBoxOptions struct {
	LeadingIcon *mui.SVG
	Multiline   bool
	Password    bool
}

// TextBox 画输入框(单行/多行)。
func TextBox(c *mui.Context, value *string, o TextBoxOptions) mui.Element {
	tk := theme.TokensOf(c)
	if o.Multiline {
		e := mui.Row(c).AlignItems(mui.Start).Gap(6).PaddingX(10).PaddingY(8).Radius(8).
			Background(tk.BgLayout).Border(1, tk.Border)
		e.Children(func() {
			mui.TextAreaBase(c, value).Grow(1).Basis(0).MinWidth(0).
				FontSize(13).TextColor(tk.Text)
		})
		return e
	}
	// 内层输入框铺满整个描边容器(负 margin 抵掉 1px 边框盒),前置图标
	// 绝对定位叠在左内边距里:旧 Onevra/lobe 输入框是单元素,标签落在
	// 容器上经 mui inheritLabel 转给内框后,无障碍边界仍应是整个控件,
	// 而不是被 padding+图标挤窄的文本区(侧栏搜索与工具条同宽、供应商
	// 搜索与列表项同左边距都靠这个几何)。
	e := mui.Row(c).AlignItems(mui.Center).Height(32).Radius(6).
		Background(tk.BgLayout).Border(1, tk.Border)
	e.Children(func() {
		leftPad := float32(10)
		if o.LeadingIcon != nil {
			leftPad = 10 + 14 + 6
		}
		in := mui.TextInputBase(c, value).Grow(1).Basis(0).MinWidth(0).
			AlignSelf(mui.Stretch).MarginX(-1).MarginY(-1).
			Padding(0, 10, 0, leftPad).
			FontSize(13).TextColor(tk.Text)
		if o.Password {
			in.Password()
		}
		if o.LeadingIcon != nil {
			mui.Icon(c, o.LeadingIcon).Absolute().Left(10).Top(9).
				FontSize(14).TextColor(tk.TextTertiary).Shrink(0)
		}
	})
	return e
}

type SwitchOptions struct {
	HideLabel bool
}

// Switch 画开关(绑定 *bool)。
func Switch(c *mui.Context, on *bool, label string, o SwitchOptions) mui.Element {
	e := mui.Row(c).AlignItems(mui.Center).Gap(8)
	e.Children(func() {
		mui.SwitchBase(c, on).Label(label)
		if !o.HideLabel && label != "" {
			tk := theme.TokensOf(c)
			mui.Text(c, label).FontSize(13).TextColor(tk.Text)
		}
	})
	return e
}

type SpinnerStyle int

const SpinnerSpokes SpinnerStyle = iota

// Spinner 画加载指示。
func Spinner(c *mui.Context, _ SpinnerStyle) mui.Element {
	return mui.Spinner(c, 20)
}

// Tooltip 给锚点挂提示。
func Tooltip(c *mui.Context, anchor mui.Element, text string) mui.Element {
	return anchor.Tooltip(text)
}

// --- Dialog ---

type DialogOptions struct {
	Label string
}

// Dialog 画模态对话框:遮罩+居中面板,content 收到面板元素;
// Esc/遮罩关闭(*open=false)。
func Dialog(c *mui.Context, open *bool, o DialogOptions, content func(panel mui.Element)) {
	if open == nil || !*open {
		return
	}
	tk := theme.TokensOf(c)
	mui.Overlay(c, func() {
		scrim := mui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(tk.BgMask.Alpha(0.45))
		if scrim.Clicked() {
			*open = false
			c.Invalidate()
		}
		center := mui.Column(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			AlignItems(mui.Center).Justify(mui.Center).Padding(16)
		center.Children(func() {
			panel := mui.Column(c).Width(520).MaxWidthPercent(100).
				Background(tk.BgLayout).Border(1, tk.BorderSecondary).Radius(12).
				Padding(20).Gap(14).TextColor(tk.Text)
			panel.Role(mui.RoleDialog).Label(o.Label).Modal()
			panel.OnClick(func() {})
			panel.Children(func() {
				if content != nil {
					content(panel)
				}
			})
		})
		if c.Shortcut(0, mui.KeyEscape) {
			*open = false
			c.Invalidate()
		}
	})
}

// --- Toasts ---

type ToastPlacement int

const ToastTop ToastPlacement = iota

type ToastOptions struct {
	Placement ToastPlacement
}

// Toasts 绘制提示队列(顶部居中浮层)。
func Toasts(c *mui.Context, o ToastOptions) {
	toasts := c.Toasts()
	if len(toasts) == 0 {
		return
	}
	tk := theme.TokensOf(c)
	mui.Overlay(c, func() {
		col := mui.Column(c).Absolute().Left(0).Right(0).Top(44).
			AlignItems(mui.Center).Gap(8)
		col.Children(func() {
			for i, t := range toasts {
				card := mui.Row(c).AlignItems(mui.Center).Gap(10).
					Background(tk.BgLayout).Border(1, tk.BorderSecondary).Radius(8).
					PaddingX(14).PaddingY(10).MaxWidth(520)
				card.Role(mui.RoleStatus)
				card.Children(func() {
					dot := tk.InfoText
					switch t.Kind {
					case "success":
						dot = tk.Success
					case "warning":
						dot = tk.Warning
					case "error":
						dot = tk.Error
					}
					mui.Box(c).Size(8, 8).Radius(4).Background(dot).Shrink(0)
					mui.Column(c).Gap(2).Grow(1).Children(func() {
						if t.Title != "" {
							mui.Text(c, t.Title).FontSize(13).FontWeight(600).TextColor(tk.Text)
						}
						if t.Description != "" {
							mui.Text(c, t.Description).FontSize(12).TextColor(tk.TextSecondary)
						}
					})
					if t.Action != "" && t.OnAction != nil {
						idx, act := i, t.OnAction
						b := mui.ButtonBase(c).Label(t.Action).Height(26).PaddingX(10).Radius(6).
							TextColor(tk.PrimaryText).Center()
						b.Children(func() { mui.Text(c, t.Action).FontSize(12) })
						if b.Clicked() {
							act()
							c.DismissToast(idx)
							c.Invalidate()
						}
					}
					idx := i
					x := mui.ButtonBase(c).Label("关闭提示").Size(24, 24).Radius(6).Center().
						TextColor(tk.TextTertiary)
					x.Children(func() { mui.Text(c, "✕").FontSize(11) })
					if x.Clicked() {
						c.DismissToast(idx)
						c.Invalidate()
					}
				})
			}
		})
	})
}
