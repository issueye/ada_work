// Package action 是 lobe-mygo action 的替代:按钮/图标按钮的
// 描述结构与原生绘制(视觉口径:中性灰阶、主操作 BgSolid 实心)。
package action

import (
	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/mui"
)

type ButtonVariant int

const (
	Default ButtonVariant = iota
	Primary
	Filled
	Dashed
	Text
	Link
)

type ButtonProps struct {
	Variant ButtonVariant
	Size    theme.Size
}

type ActionIconVariant int

const (
	ActionIconBorderless ActionIconVariant = iota
	ActionIconFilled
	ActionIconOutlined
)

type ActionIconProps struct {
	Variant   ActionIconVariant
	Size      theme.Size
	GlyphSize float32
	BlockSize float32
	Active    bool
	Danger    bool
	Title     string
}

// Button 画一个按钮(页面多经 kit.Button,这里供直接调用点)。
func Button(c *mui.Context, label string, p ButtonProps) mui.Element {
	tk := theme.TokensOf(c)
	b := mui.ButtonBase(c).Label(label)
	h, px, fs := float32(32), float32(14), float32(13)
	if p.Size == theme.Small {
		h, px, fs = 28, 10, 12
	}
	if p.Size == theme.Large {
		h, px, fs = 40, 18, 14
	}
	b.Height(h).PaddingX(px).Radius(6).Center()
	switch p.Variant {
	case Primary:
		b.Background(tk.BgSolid).TextColor(tk.TextLightSolid)
	case Filled:
		b.Background(tk.FillSecondary).TextColor(tk.Text)
	case Text, Link:
		b.TextColor(tk.TextSecondary)
	default:
		b.Background(tk.BgContainer).TextColor(tk.Text).Border(1, tk.Border)
	}
	if b.Hovered() && !b.IsDisabled() && p.Variant != Primary {
		b.Background(tk.FillSecondary)
	}
	b.Children(func() {
		mui.Text(c, label).FontSize(fs).SingleLine()
	})
	return b
}

// ActionIcon 画图标按钮。
func ActionIcon(c *mui.Context, svg *mui.SVG, p ActionIconProps) mui.Element {
	tk := theme.TokensOf(c)
	box := float32(32)
	glyph := float32(16)
	if p.Size == theme.Small {
		box, glyph = 28, 14
	}
	if p.BlockSize > 0 {
		box = p.BlockSize
	}
	if p.GlyphSize > 0 {
		glyph = p.GlyphSize
	}
	b := mui.ButtonBase(c).Label(p.Title).Tooltip(p.Title)
	b.Size(box, box).Radius(6).Center().TextColor(tk.TextSecondary)
	if p.Active || b.Hovered() {
		b.Background(tk.FillSecondary).TextColor(tk.Text)
	}
	if p.Danger && (b.Hovered() || b.Focused()) {
		b.TextColor(tk.Error)
	}
	b.Children(func() {
		mui.Icon(c, svg).FontSize(glyph)
	})
	return b
}
