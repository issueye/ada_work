// Package code 是 lobe-mygo code 的替代:代码块/片段绘制。
// 语法着色走 beta markdown 的默认代码块渲染(经 Custom 挂载
// ui/markdown),这里保留容器、语言标签与复制按钮口径。
package code

import (
	"strings"

	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/mui"

	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/syntax"
)

type Variant int

const (
	Outlined Variant = iota
	Filled
	Borderless
)

type HighlighterProps struct {
	Language         string
	Variant          Variant
	NoCopy           bool
	HideLanguage     bool
	Wrap             bool
	Shadow           bool
	FullFeatured     bool
	FileName         string
	DefaultCollapsed bool
	Actions          func()
	FontSize         float32
}

type SnippetProps struct {
	Language string
	Prefix   string
	Variant  Variant
	NoCopy   bool
	Shadow   bool
	FontSize float32
}

// Bounds 是旧布局回读占位。
type Bounds struct{ X, Y, W, H float32 }

// Pix 是像素尺寸占位。
type Pix = float32

// Theme 返回由令牌映射的代码语法色(markdown CodeColors)。
func Theme(tk *theme.Tokens) *mmd.CodeColors {
	cc := &mmd.CodeColors{Text: tk.Text}
	set := func(kind syntax.TokenKind, col mui.Color) {
		cc.Tokens[kind] = mmd.TokenStyle{Color: col}
	}
	set(syntax.TokenKeyword, tk.Info)
	set(syntax.TokenType, tk.Warning)
	set(syntax.TokenFunction, tk.Geekblue)
	set(syntax.TokenVariable, tk.Text)
	set(syntax.TokenProperty, tk.Volcano)
	set(syntax.TokenConstant, tk.Warning)
	set(syntax.TokenNumber, tk.Warning)
	set(syntax.TokenString, tk.Success)
	set(syntax.TokenEscape, tk.Success)
	set(syntax.TokenRegexp, tk.Success)
	set(syntax.TokenComment, tk.TextQuaternary)
	set(syntax.TokenOperator, tk.TextSecondary)
	set(syntax.TokenPunctuation, tk.TextSecondary)
	set(syntax.TokenTag, tk.Error)
	set(syntax.TokenAttribute, tk.Purple)
	set(syntax.TokenMeta, tk.Purple)
	set(syntax.TokenHeading, tk.Text)
	set(syntax.TokenLink, tk.Link)
	set(syntax.TokenCode, tk.Text)
	set(syntax.TokenInserted, tk.Success)
	set(syntax.TokenDeleted, tk.Error)
	set(syntax.TokenInvalid, tk.Error)
	return cc
}

// Highlighter 画代码块。
func Highlighter(c *mui.Context, src string, p HighlighterProps) mui.Element {
	tk := theme.TokensOf(c)
	fs := p.FontSize
	if fs == 0 {
		fs = 12
	}
	e := mui.Column(c).Radius(8).Clip()
	switch p.Variant {
	case Borderless:
	default:
		e.Background(tk.FillQuaternary).Border(1, tk.BorderSecondary)
	}
	e.Children(func() {
		if p.FullFeatured {
			mui.Row(c).AlignItems(mui.Center).Gap(8).PaddingX(12).Height(32).Children(func() {
				name := p.FileName
				if name == "" {
					name = p.Language
				}
				mui.Text(c, name).FontSize(11).TextColor(tk.TextSecondary).Grow(1)
				if p.Actions != nil {
					p.Actions()
				}
				if !p.NoCopy {
					copyButton(c, src)
				}
			})
		}
		body := mui.Box(c).Padding(12)
		body.Children(func() {
			mui.Text(c, strings.TrimRight(src, "\n")).Font("monospace").
				FontSize(fs).LineHeight(1.55).TextColor(tk.Text).Selectable()
		})
		if !p.FullFeatured && !p.NoCopy {
			mui.Row(c).Justify(mui.End).PaddingX(8).PaddingY(4).Children(func() {
				copyButton(c, src)
			})
		}
	})
	return e
}

// Snippet 画单行代码片段。
func Snippet(c *mui.Context, src string, p SnippetProps) mui.Element {
	tk := theme.TokensOf(c)
	fs := p.FontSize
	if fs == 0 {
		fs = 12
	}
	e := mui.Row(c).AlignItems(mui.Center).Gap(8).PaddingX(10).PaddingY(6).Radius(6).
		Background(tk.FillQuaternary).Border(1, tk.BorderSecondary)
	e.Children(func() {
		if p.Prefix != "" {
			mui.Text(c, p.Prefix).Font("monospace").FontSize(fs).TextColor(tk.TextTertiary)
		}
		mui.Text(c, strings.TrimSpace(src)).Font("monospace").FontSize(fs).
			TextColor(tk.Text).Grow(1).SingleLine().Selectable()
		if !p.NoCopy {
			copyButton(c, src)
		}
	})
	return e
}

func copyButton(c *mui.Context, src string) {
	tk := theme.TokensOf(c)
	b := mui.ButtonBase(c).Label("复制代码").Tooltip("复制").Height(24).PaddingX(8).Radius(4).
		TextColor(tk.TextSecondary).Center()
	b.Children(func() { mui.Text(c, "复制").FontSize(11) })
	if b.Clicked() {
		c.WriteClipboard(src)
	}
}
