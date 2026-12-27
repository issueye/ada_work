// Package display 是 lobe-mygo display 的替代:文本/标签/空状态/
// 快捷键绑定描述。
package display

import (
	"runtime"
	"strings"

	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/mui"
)

type TextType int

const (
	TextDefault TextType = iota
	TextSecondary
	TextTertiary
	TextDanger
	TextWarning
	TextSuccess
	TextInfo
)

type TextProps struct {
	Type     TextType
	Heading  int
	FontSize float32
	Strong   bool
	Italic   bool
	Underline bool
	Delete   bool
	Code     bool
	Mark     bool
	Disabled bool
	Rows     int
	Shiny    bool
}

// Text 画一段文本。
func Text(c *mui.Context, value string, p TextProps) mui.Element {
	tk := theme.TokensOf(c)
	e := mui.Text(c, value)
	fs := p.FontSize
	if fs == 0 {
		fs = tk.FontSize
		if p.Heading > 0 {
			fs = tk.FontSize * (1 + float32(6-p.Heading)*0.15)
		}
	}
	e.FontSize(fs).LineHeight(1.5)
	switch p.Type {
	case TextSecondary:
		e.TextColor(tk.TextSecondary)
	case TextTertiary:
		e.TextColor(tk.TextTertiary)
	case TextDanger:
		e.TextColor(tk.ErrorText)
	case TextWarning:
		e.TextColor(tk.WarningText)
	case TextSuccess:
		e.TextColor(tk.SuccessText)
	case TextInfo:
		e.TextColor(tk.InfoText)
	default:
		e.TextColor(tk.Text)
	}
	if p.Strong || p.Heading > 0 {
		e.FontWeight(600)
	}
	if p.Code {
		e.Font("monospace")
	}
	if p.Rows > 0 {
		e.MaxLines(p.Rows)
	}
	if p.Disabled {
		e.Opacity(0.5)
	}
	return e
}

type TagVariant int

const (
	TagFilled TagVariant = iota
	TagOutlined
	TagBorderless
	TagSolid
)

type TagColor string

const (
	TagGray       TagColor = "gray"
	TagRed        TagColor = "red"
	TagMagenta    TagColor = "magenta"
	TagVolcano    TagColor = "volcano"
	TagOrange     TagColor = "orange"
	TagGold       TagColor = "gold"
	TagYellow     TagColor = "yellow"
	TagLime       TagColor = "lime"
	TagGreen      TagColor = "green"
	TagCyan       TagColor = "cyan"
	TagBlue       TagColor = "blue"
	TagGeekblue   TagColor = "geekblue"
	TagPurple     TagColor = "purple"
	TagError      TagColor = "error"
	TagWarning    TagColor = "warning"
	TagSuccess    TagColor = "success"
	TagInfo       TagColor = "info"
	TagProcessing TagColor = "processing"
)

type TagProps struct {
	Variant  TagVariant
	Color    TagColor
	Size     theme.Size
	Round    bool
	Icon     *mui.SVG
	Closable bool
	OnClose  func()
}

// Tag 画语义标签(中性底 + 状态色字)。
func Tag(c *mui.Context, label string, p TagProps) mui.Element {
	tk := theme.TokensOf(c)
	fg := tk.TextSecondary
	bg := tk.FillSecondary
	switch p.Color {
	case TagError, TagRed, TagMagenta, TagVolcano:
		fg, bg = tk.ErrorText, tk.ErrorBg
	case TagWarning, TagGold, TagOrange, TagYellow:
		fg, bg = tk.WarningText, tk.WarningBg
	case TagSuccess, TagGreen, TagLime:
		fg, bg = tk.SuccessText, tk.SuccessBg
	case TagInfo, TagProcessing, TagBlue, TagGeekblue, TagCyan, TagPurple:
		fg, bg = tk.InfoText, tk.InfoBg
	}
	e := mui.Row(c).AlignItems(mui.Center).Gap(4).PaddingX(6).Height(20).Radius(4)
	if p.Round {
		e.Radius(10)
	}
	if p.Variant != TagBorderless {
		e.Background(bg)
	}
	if p.Variant == TagOutlined {
		e.Border(1, tk.BorderSecondary)
	}
	e.TextColor(fg)
	e.Children(func() {
		if p.Icon != nil {
			mui.Icon(c, p.Icon).FontSize(12)
		}
		mui.Text(c, label).FontSize(11).SingleLine()
	})
	return e
}

type EmptyProps struct {
	Icon        *mui.SVG
	Title       string
	Description string
	Action      func()
	Page        bool
}

// Empty 画空状态。
func Empty(c *mui.Context, p EmptyProps) mui.Element {
	tk := theme.TokensOf(c)
	e := mui.Column(c).AlignItems(mui.Center).Gap(8).Padding(24)
	e.Children(func() {
		if p.Icon != nil {
			mui.Icon(c, p.Icon).FontSize(32).TextColor(tk.TextQuaternary)
		}
		if p.Title != "" {
			mui.Text(c, p.Title).FontSize(14).FontWeight(600).TextColor(tk.Text)
		}
		if p.Description != "" {
			mui.Text(c, p.Description).FontSize(12).TextColor(tk.TextSecondary)
		}
		if p.Action != nil {
			p.Action()
		}
	})
	return e
}

// HotkeyAuto 表示 mod 按平台取 ⌘/Ctrl。
const HotkeyAuto = 0

// HotkeyBinding 把 "mod+k" 解析为修饰键+按键。
func HotkeyBinding(s string, _ int) (mui.Modifiers, mui.Key, bool) {
	var mods mui.Modifiers
	var key mui.Key
	for _, part := range strings.Split(strings.ToLower(s), "+") {
		switch part {
		case "mod":
			mods |= mui.Cmd
		case "ctrl", "control":
			mods |= mui.ModControl
		case "alt", "option":
			mods |= mui.ModAlt
		case "shift":
			mods |= mui.ModShift
		case "meta", "cmd", "command":
			mods |= mui.ModMeta
		case "comma":
			key = mui.KeyComma
		case "enter":
			key = mui.KeyEnter
		case "escape", "esc":
			key = mui.KeyEscape
		default:
			if len(part) == 1 {
				key = keyForLetter(rune(part[0]))
			}
		}
	}
	_ = runtime.GOOS
	return mods, key, key != 0
}

func keyForLetter(r rune) mui.Key {
	switch r {
	case 'a':
		return mui.KeyA
	case 'c':
		return mui.KeyC
	case 'f':
		return mui.KeyF
	case 'k':
		return mui.KeyK
	case 'n':
		return mui.KeyN
	case 's':
		return mui.KeyS
	case 'v':
		return mui.KeyV
	case 'x':
		return mui.KeyX
	case 'z':
		return mui.KeyZ
	}
	return 0
}
