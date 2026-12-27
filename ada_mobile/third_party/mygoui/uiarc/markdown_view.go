package uiarc

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/syntax"
)

// MarkdownOptions configures MarkdownView and MarkdownStream.
type MarkdownOptions struct {
	Extensions         parser.Extensions
	PreserveLineBreaks bool
	WrapCode           bool
	OnLink             func(url string)
	OnTask             func(line int, checked bool)
	CodeBlock          func(*markdown.CodeBlockView)
	Theme              *markdown.Theme
	Style              []s.Attr
}

func markdownCodeColors() *markdown.CodeColors {
	cc := &markdown.CodeColors{
		Text: s.LightDark(light.Foreground, dark.Foreground),
	}
	for kind := range syntax.TokenKinds {
		tk := syntax.TokenKind(kind)
		lc, lItalic, lBold := syntaxTokenColor(tk, light)
		dc, dItalic, dBold := syntaxTokenColor(tk, dark)
		cc.Tokens[kind] = markdown.TokenStyle{
			Color:  s.LightDark(lc, dc),
			Italic: lItalic || dItalic,
			Bold:   lBold || dBold,
		}
	}
	return cc
}

// MarkdownTheme returns a markdown.Theme aligned with mygoui Tokens,
// TypeScale, Radii, and Oklab syntax colors using LightDark pairs so live
// theme switches apply immediately.
func MarkdownTheme() *markdown.Theme {
	th := &markdown.Theme{
		FontSize:            TypeScale.SM,
		CodeFont:            monoFontFamily,
		LineHeight:          1.5,
		CodeLineHeight:      1.45,
		Text:                s.LightDark(light.Foreground, dark.Foreground),
		Muted:               s.LightDark(light.TextMuted, dark.TextMuted),
		Link:                s.LightDark(light.Tones.Sky, dark.Tones.Sky),
		Strong:              s.LightDark(light.Foreground, dark.Foreground),
		StrongWeight:        TypeScale.LabelWeight,
		Code:                s.LightDark(light.Foreground, dark.Foreground),
		CodeBackground:      s.LightDark(light.SurfaceMuted, dark.SurfaceMuted),
		CodeSize:            0.9,
		InlineCodeSize:      0.9,
		InlineCodeMargin:    0.125,
		BlockSpacing:        0.8,
		ItemSpacing:         0.3,
		ListIndent:          1.6,
		QuoteBar:            s.LightDark(light.BorderStrong, dark.BorderStrong),
		QuoteText:           s.LightDark(light.TextSecondary, dark.TextSecondary),
		QuoteBarWidth:       3,
		Rule:                s.LightDark(light.Border, dark.Border),
		CodeBlockBackground: s.LightDark(light.SurfaceMuted, dark.SurfaceMuted),
		CodeBlockBorder:     s.LightDark(light.Border, dark.Border),
		CodeBlockRadius:     Radii.Control,
		CodeBlockPadding:    0.85,
		CodeColors:          markdownCodeColors(),
		TableBorder:         s.LightDark(light.Border, dark.Border),
		TableHeader:         s.LightDark(light.SurfaceMuted, dark.SurfaceMuted),
		TableStripe:         s.LightDark(light.Surface, dark.Surface.MixOklab(dark.SurfaceMuted, .35)),
		TableCellPadding:    [2]float32{0.65, 0.45},
		Mark:                s.LightDark(light.Tones.Amber.Alpha(.24), dark.Tones.Amber.Alpha(.22)),
		Checkbox:            s.Palette.Accent,
		Alerts: [5]s.Color{
			s.LightDark(light.Info, dark.Info),
			s.LightDark(light.Success, dark.Success),
			s.LightDark(light.Tones.Violet, dark.Tones.Violet),
			s.LightDark(light.Warning, dark.Warning),
			s.LightDark(light.Danger, dark.Danger),
		},
	}
	sizes := [6]float32{1.55, 1.32, 1.16, 1.02, 0.95, 0.9}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:   sizes[i],
			Weight: TypeScale.HeadingWeight,
			Color:  s.LightDark(light.Foreground, dark.Foreground),
			Top:    1.25,
			Bottom: 0.45,
			Rule:   i == 0,
		}
	}
	th.Headings[5].Color = s.LightDark(light.TextMuted, dark.TextMuted)
	return th
}

func buildMarkdownOptions(options MarkdownOptions) *markdown.Options {
	th := options.Theme
	if th == nil {
		th = MarkdownTheme()
	}
	// ada_work fork patch (mygo v1.0.0-beta.16): markdown.Options.OnLink
	// now returns bool (true = handled/suppress default). The old
	// semantics of a set OnLink was full handling with no default, so
	// wrap it and return true; nil stays nil so defaults still apply.
	var onLink func(url string) bool
	if options.OnLink != nil {
		onLink = func(url string) bool {
			options.OnLink(url)
			return true
		}
	}
	return &markdown.Options{
		Theme:              th,
		Extensions:         options.Extensions,
		PreserveLineBreaks: options.PreserveLineBreaks,
		WrapCode:           options.WrapCode,
		OnLink:             onLink,
		OnTask:             options.OnTask,
		CodeBlock:          options.CodeBlock,
	}
}

// MarkdownView renders Markdown content using beta.13 ui/markdown with mygoui
// typography, Oklab code highlighting, tables, task lists, and alert blocks.
func MarkdownView[V ui.StringValue](source V, options MarkdownOptions) *markdown.ViewElement {
	el := markdown.View(source, buildMarkdownOptions(options))
	el.BaseStyle(s.Width(s.Fill), s.MinWidth(0)).Style(options.Style...)
	return el
}

// MarkdownStream renders streaming Markdown content as tokens arrive until done is true.
func MarkdownStream[V ui.StringValue, D ui.BoolValue](source V, done D, options MarkdownOptions) *markdown.ViewElement {
	el := markdown.Stream(source, done, buildMarkdownOptions(options))
	el.BaseStyle(s.Width(s.Fill), s.MinWidth(0)).Style(options.Style...)
	return el
}
