package uiarc

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/syntax"
)

// DiffLayout selects unified or side-by-side split diff presentation.
type DiffLayout = editor.DiffLayout

const (
	DiffSplit   DiffLayout = editor.DiffSplit
	DiffUnified DiffLayout = editor.DiffUnified
)

// DiffViewerOptions configures DiffViewer.
type DiffViewerOptions struct {
	Filename         string
	Language         string
	Layout           DiffLayout
	LayoutSignal     *ui.Signal[DiffLayout]
	HideHeader       bool
	HideLayoutToggle bool
	Wrap             bool
	ExpandUnchanged  bool
	ContextLines     int
	MaxHeight        float32
	Label            string
	State            *editor.DiffState
	Style            []s.Attr
}

func diffEditorTheme() *editor.Theme {
	th := &editor.Theme{
		Background:        s.LightDark(light.Surface, dark.Surface),
		Text:              s.LightDark(light.Foreground, dark.Foreground),
		LineNumber:        s.LightDark(light.TextMuted, dark.TextMuted),
		ActiveLineNumber:  s.LightDark(light.Foreground, dark.Foreground),
		GutterBorder:      s.LightDark(light.BorderSubtle, dark.BorderSubtle),
		Selection:         s.LightDark(light.Foreground.Alpha(.12), dark.Foreground.Alpha(.18)),
		InactiveSelection: s.LightDark(light.Foreground.Alpha(.08), dark.Foreground.Alpha(.12)),
		Cursor:            s.LightDark(light.Foreground, dark.Foreground),
		Added:             s.LightDark(light.Tones.Green, dark.Tones.Green),
		Deleted:           s.LightDark(light.Tones.Rose, dark.Tones.Rose),
		Modified:          s.LightDark(light.Tones.Sky, dark.Tones.Sky),
	}
	for kind := range syntax.TokenKinds {
		tk := syntax.TokenKind(kind)
		lc, lItalic, lBold := syntaxTokenColor(tk, light)
		dc, dItalic, dBold := syntaxTokenColor(tk, dark)
		th.Tokens[kind] = editor.TokenStyle{
			Color:  s.LightDark(lc, dc),
			Italic: lItalic || dItalic,
			Bold:   lBold || dBold,
		}
	}
	return th
}

// DiffViewer renders a virtualized unified or side-by-side diff powered by
// beta.13 ui/editor.DiffView, framed with filename, +N/-M stats badges,
// Oklab semantic diff tints, and an inline Unified/Split layout switcher.
func DiffViewer(oldText, newText string, options DiffViewerOptions) ui.Element {
	tokens := CurrentTokens()

	lang, _ := resolveCodeLanguage(options.Language, options.Filename)
	state := options.State
	if state == nil {
		oldBuf := editor.NewBuffer(oldText)
		newBuf := editor.NewBuffer(newText)
		if lang != nil {
			oldBuf.SetLanguage(lang)
			newBuf.SetLanguage(lang)
		}
		state = &editor.DiffState{
			Old:             oldBuf,
			New:             newBuf,
			Layout:          options.Layout,
			Indicators:      editor.DiffClassic,
			Wrap:            options.Wrap,
			ExpandUnchanged: options.ExpandUnchanged,
			ContextLines:    options.ContextLines,
			Theme:           diffEditorTheme(),
			Font:            editor.Font{Family: monoFontFamily, Size: codeBlockFontSize},
			LineHeight:      1.55,
		}
	} else {
		if state.Theme == nil {
			state.Theme = diffEditorTheme()
		}
		if lang != nil {
			if state.Old != nil {
				state.Old.SetLanguage(lang)
			}
			if state.New != nil {
				state.New.SetLanguage(lang)
			}
		}
	}

	layoutSig := options.LayoutSignal
	if layoutSig == nil {
		layoutSig = ui.NewSignal(state.Layout)
	}

	maxH := options.MaxHeight
	if maxH == 0 {
		maxH = 340
	}
	if maxH < 0 {
		state.FitContent = true
	}

	root := viewerPanel(options.Label, options.Style, tokens)

	initialMode := 0
	if layoutSig.Peek() == DiffUnified {
		initialMode = 1
	}
	modeIdx := ui.NewSignal(initialMode)
	ui.Watch(modeIdx.Get, func(idx, _ int) {
		if idx == 1 {
			layoutSig.Set(DiffUnified)
		} else {
			layoutSig.Set(DiffSplit)
		}
	})
	ui.Watch(layoutSig.Get, func(l, _ DiffLayout) {
		if l == DiffUnified && modeIdx.Peek() != 1 {
			modeIdx.Set(1)
		} else if l == DiffSplit && modeIdx.Peek() != 0 {
			modeIdx.Set(0)
		}
	})

	return root.Children(func() {
		if !options.HideHeader {
			ui.Row().BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill), s.MinHeight(46),
				s.Padding(6, 10, 6, 14), s.Gap(8), s.BorderWidth(0, 0, 1, 0),
			).Style(s.Dynamic(func() s.Attr {
				return s.BorderColor(tokens().BorderSubtle)
			})).Children(func() {
				title := options.Filename
				if title == "" {
					title = "Changes"
				}
				ui.Icon(fileTypeIcon(title)).BaseStyle(s.Size(15), s.NoShrink(true)).
					Style(s.TextColor(func() s.Color { return tokens().TextMuted })).AccessHidden(true)
				ui.Text(title).BaseStyle(
					s.Font(monoFontFamily), s.FontSize(codeBlockFontSize),
					s.FontWeight(TypeScale.LabelWeight), s.SingleLine(true), s.MinWidth(0),
				).Style(s.TextColor(func() s.Color { return tokens().Foreground }))

				addedText := func() string {
					add, _ := state.Stats()
					return "+" + strconv.Itoa(add)
				}
				deletedText := func() string {
					_, del := state.Stats()
					return "-" + strconv.Itoa(del)
				}
				BadgeWith(addedText, BadgeOptions{Tone: BadgeSuccess, Size: Small, Override: Override{Style: []s.Attr{s.FontFeatures("tnum")}}})
				BadgeWith(deletedText, BadgeOptions{Tone: BadgeDanger, Size: Small, Override: Override{Style: []s.Attr{s.FontFeatures("tnum")}}})

				ui.Spacer()

				if !options.HideLayoutToggle {
					SegmentedControl(modeIdx, Choices{
						Label: "Diff layout",
						Style: []s.Attr{s.Height(30), s.Padding(2), s.Radius(10)},
						Items: []Choice{
							{Label: "Split", Override: Override{Style: []s.Attr{s.MinHeight(24), s.Padding(0, 10), s.Radius(8), s.FontSize(TypeScale.XS)}}},
							{Label: "Unified", Override: Override{Style: []s.Attr{s.MinHeight(24), s.Padding(0, 10), s.Radius(8), s.FontSize(TypeScale.XS)}}},
						},
					})
				}

				iconCopyButton("Copy updated text", 30, 10, func() string {
					if state.New != nil {
						return state.New.String()
					}
					return ""
				}, nil)
			})
		}

		viewportStyle := s.Of(s.Width(s.Fill), s.MinWidth(0))
		if maxH > 0 {
			viewportStyle = s.Of(viewportStyle, s.Height(maxH))
		}
		ui.Box().BaseStyle(viewportStyle).Children(func() {
			ui.Show(func() bool { return layoutSig.Get() == DiffUnified }, func() {
				state.Layout = DiffUnified
				editor.DiffView(state).Style(s.Width(s.Fill), s.Height(s.Fill))
			}, func() {
				state.Layout = DiffSplit
				editor.DiffView(state).Style(s.Width(s.Fill), s.Height(s.Fill))
			})
		})
	})
}
