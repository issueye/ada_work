package uiarc

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/syntax"
)

// SnippetOptions configures a single-line copyable command bar.
type SnippetOptions struct {
	Prefix      string
	Label       string
	NoCopy      bool
	NotifyToast bool
	Style       []s.Attr
}

// CodeBlockOptions configures CodeBlock.
type CodeBlockOptions struct {
	Filename          string
	Language          string
	Label             string
	HideHeader        bool
	LineNumbers       bool
	LineNumbersToggle bool
	HighlightLines    []int
	Wrap              bool
	MaxLines          int
	MatchQuery        func() string
	NoCopy            bool
	NotifyToast       bool
	Style             []s.Attr
}

const (
	codeBlockFontSize float32 = 13
	codeBlockMinRowH  float32 = 22
	monoFontFamily            = "monospace"
)

var (
	snippetFace = s.Of(
		choiceRow, s.MinHeight(ControlHeights.Medium), s.Width(s.Fill), s.MinWidth(0),
		s.Radius(Radii.Control), s.BorderWidth(1), s.Overflow(s.Clip), s.Gap(8),
		inputMotion,
	)
	codeBlockFace = s.Of(
		s.Width(s.Fill), s.MinWidth(0), s.Radius(Radii.Control), s.BorderWidth(1),
		s.Overflow(s.Clip), s.NoShrink(true),
	)
	codeHeaderFace = s.Of(
		choiceRow, s.Justify(s.SpaceBetween), s.Width(s.Fill), s.MinHeight(46),
		s.Padding(6, 10, 6, 16), s.Gap(10), s.BorderWidth(0, 0, 1, 0), s.NoShrink(true),
	)
	codeExpandFace = s.Of(
		choiceRow, s.Justify(s.Center), s.Width(s.Fill), s.MinHeight(40),
		s.Padding(0, 14), s.Gap(8), s.BorderWidth(1, 0, 0, 0),
		s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight),
		s.Cursor(s.CursorPointer), s.NoShrink(true), inputMotion,
	)
)

func viewerPanel(label string, styleAttrs []s.Attr, tokens func() Tokens) ui.Element {
	root := ui.Column().BaseStyle(
		s.Width(s.Fill), s.MinWidth(0), s.Radius(Radii.Panel), s.BorderWidth(1), s.Overflow(s.Clip),
	).Style(s.Dynamic(func() s.Attr {
		t := tokens()
		return s.Of(s.Background(t.Surface), s.BorderColor(t.Border), s.TextColor(t.Foreground), t.Shadows.RestingAttr())
	})).Style(styleAttrs...)
	if label != "" {
		root.Role(ui.RoleGroup).Label(label)
	}
	return root
}

func iconCopyButton(label string, size, radius float32, text func() string, onCopied func(string)) ui.Element {
	var lastCopied string
	read := text
	if onCopied != nil {
		read = func() string {
			lastCopied = text()
			return lastCopied
		}
	}
	var onSuccess func()
	if onCopied != nil {
		onSuccess = func() { onCopied(lastCopied) }
	}
	return CopyButton("", read, CopyOptions{
		OnSuccess: onSuccess,
		Button: ButtonOptions{
			Variant: Ghost,
			Size:    Small,
			Override: Override{
				Style: []s.Attr{s.Size(size), s.MinHeight(size), s.Radius(radius), s.AlignSelf(s.Center)},
			},
		},
	}).Label(label)
}

func readStringValue[Value ui.StringValue](value Value) func() string {
	switch v := any(value).(type) {
	case func() string:
		return v
	case *ui.Signal[string]:
		return v.Get
	case *ui.Memo[string]:
		return v.Get
	case *ui.Async[string]:
		return v.Get
	default:
		str := fmt.Sprint(value)
		return func() string { return str }
	}
}

// Snippet renders a single-line monospace command bar with an uncopied Prefix (e.g. "$")
// and a CopyButton for one-click copying.
func Snippet[Code ui.StringValue](command Code, options SnippetOptions) ui.Element {
	tokens := CurrentTokens()
	readCmd := readStringValue(command)

	endPad := float32(8)
	if options.NoCopy {
		endPad = 14
	}
	root := ui.Row().BaseStyle(snippetFace, s.Padding(0, endPad, 0, 14)).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			return s.Of(s.Background(t.Surface), s.BorderColor(t.Border), s.TextColor(t.Foreground), t.Shadows.RestingAttr())
		})).
		Style(options.Style...)
	if options.Label != "" {
		root.Role(ui.RoleGroup).Label(options.Label)
	}

	return root.Children(func() {
		ui.Row().BaseStyle(choiceRow, s.Grow(1), s.MinWidth(0), s.Gap(8)).Direction(ui.LeftToRight).Children(func() {
			if options.Prefix != "" {
				ui.Text(options.Prefix).BaseStyle(
					s.Font(monoFontFamily), s.FontSize(codeBlockFontSize),
					s.NoShrink(true), s.NoWrap(true),
				).Style(s.TextColor(func() s.Color { return tokens().TextMuted })).Unselectable()
			}
			ui.Text(readCmd).BaseStyle(
				s.Font(monoFontFamily), s.FontSize(codeBlockFontSize),
				s.SingleLine(true), s.MinWidth(0),
			).Style(s.TextColor(func() s.Color { return tokens().Foreground })).Selectable()
		})
		if !options.NoCopy {
			copyLabel := "Copy command"
			if options.Label != "" {
				copyLabel = "Copy " + options.Label
			}
			CopyButton("", readCmd, CopyOptions{
				NotifyToast: options.NotifyToast,
				Button: ButtonOptions{
					Variant: Ghost,
					Size:    Small,
					Override: Override{
						Style: []s.Attr{s.Size(30), s.MinHeight(30), s.Radius(Radii.Inner(Radii.Control, 7)), s.AlignSelf(s.Center)},
					},
				},
			}).Label(copyLabel)
		}
	})
}

func syntaxTokenColor(kind syntax.TokenKind, t Tokens) (c s.Color, italic, bold bool) {
	switch kind {
	case syntax.TokenComment:
		return t.TextMuted, true, false
	case syntax.TokenString, syntax.TokenRegexp:
		if t.Dark {
			return s.Oklch(.77, .15, 150), false, false
		}
		return s.Oklch(.46, .13, 150), false, false
	case syntax.TokenNumber, syntax.TokenConstant, syntax.TokenEscape:
		if t.Dark {
			return s.Oklch(.80, .14, 75), false, false
		}
		return s.Oklch(.50, .14, 55), false, false
	case syntax.TokenKeyword, syntax.TokenOperator:
		if t.Dark {
			return s.Oklch(.78, .16, 285), false, false
		}
		return s.Oklch(.48, .15, 285), false, false
	case syntax.TokenType, syntax.TokenTag:
		if t.Dark {
			return s.Oklch(.79, .13, 230), false, false
		}
		return s.Oklch(.46, .13, 230), false, false
	case syntax.TokenFunction, syntax.TokenMeta:
		if t.Dark {
			return s.Oklch(.80, .13, 25), false, false
		}
		return s.Oklch(.43, .12, 25), false, false
	case syntax.TokenProperty, syntax.TokenAttribute:
		if t.Dark {
			return s.Oklch(.79, .12, 85), false, false
		}
		return s.Oklch(.44, .12, 85), false, false
	case syntax.TokenPunctuation:
		return t.TextSecondary, false, false
	case syntax.TokenInserted:
		return t.Success, false, false
	case syntax.TokenDeleted, syntax.TokenInvalid:
		return t.Danger, false, false
	case syntax.TokenHeading, syntax.TokenStrong:
		return t.Foreground, false, true
	case syntax.TokenEmphasis:
		return t.Foreground, true, false
	default:
		return t.Foreground, false, false
	}
}

func resolveCodeLanguage(language, filename string) (*syntax.Language, string) {
	lang := strings.TrimSpace(language)
	if lang != "" {
		if resolved := syntax.LanguageNamed(lang); resolved != nil {
			return resolved, strings.ToLower(strings.TrimPrefix(lang, "."))
		}
	}
	if filename != "" {
		if resolved := syntax.LanguageFor(filename); resolved != nil {
			display := strings.ToLower(resolved.Name)
			if lang != "" {
				display = strings.ToLower(strings.TrimPrefix(lang, "."))
			}
			return resolved, display
		}
	}
	return nil, strings.ToLower(strings.TrimPrefix(lang, "."))
}

type codeLineItem struct {
	number int
	text   string
	tokens []syntax.Token
}

func tokenizeCodeLines(source string, lang *syntax.Language) []codeLineItem {
	trimmed := strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(source, "\r\n"), "\n"), " \t\r\n")
	raw := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	lines := make([]codeLineItem, len(raw))
	var state uint64
	for i, line := range raw {
		lines[i] = codeLineItem{number: i + 1, text: line}
		if lang != nil && lang.Tokenizer != nil {
			lines[i].tokens, state = lang.Tokenizer.Tokenize(line, state, nil)
		}
	}
	return lines
}

func codeSpans(lines []codeLineItem, t Tokens) []ui.Span {
	var spans []ui.Span
	styles := map[syntax.TokenKind]s.Attr{}
	for i, line := range lines {
		if i > 0 {
			spans = append(spans, ui.Span{Text: "\n"})
		}
		start := 0
		for _, tok := range line.tokens {
			st, ok := styles[tok.Kind]
			if !ok {
				col, italic, bold := syntaxTokenColor(tok.Kind, t)
				st = s.TextColor(col)
				if bold {
					st = s.Of(st, s.FontWeight(s.Semibold))
				}
				if italic {
					st = s.Of(st, s.Italic(true))
				}
				styles[tok.Kind] = st
			}
			spans = append(spans, ui.Span{Text: line.text[start:tok.End], Style: st})
			start = tok.End
		}
		if start < len(line.text) {
			spans = append(spans, ui.Span{Text: line.text[start:]})
		}
	}
	return spans
}

// CodeBlock renders a uiarc-aligned syntax-highlighted code block powered by mygo/ui/syntax,
// with optional filename/language header, line numbers toggle, highlighted lines, search
// match highlighting, collapsible MaxLines, and integrated CopyButton.
func CodeBlock[Code ui.StringValue](code Code, options CodeBlockOptions) ui.Element {
	tokens := CurrentTokens()
	readCode := readStringValue(code)
	langSpec, displayLang := resolveCodeLanguage(options.Language, options.Filename)

	showLineNums := ui.NewSignal(options.LineNumbers)
	expanded := ui.NewSignal(false)

	var matchHighlight *ui.TextHighlight
	if options.MatchQuery != nil {
		matchHighlight = newMatchHighlight(func() []string {
			q := strings.TrimSpace(options.MatchQuery())
			if q == "" {
				return nil
			}
			return []string{q}
		}, tokens)
	}

	highlightedSet := make(map[int]struct{}, len(options.HighlightLines))
	for _, n := range options.HighlightLines {
		highlightedSet[n] = struct{}{}
	}

	// The language is fixed for this block. Only source edits invalidate the lexer.
	allLines := ui.NewMemoFunc(func() []codeLineItem { return tokenizeCodeLines(readCode(), langSpec) }, nil)

	// Small batches allow mygo to reuse whole paragraphs while scrolling.
	// Wrapped and highlighted lines need their own rows.
	batch := 8
	if options.Wrap || len(highlightedSet) > 0 {
		batch = 1
	}
	groups := ui.NewMemoFunc(func() [][]codeLineItem {
		all := allLines.Get()
		if options.MaxLines > 0 && len(all) > options.MaxLines && !expanded.Get() {
			all = all[:options.MaxLines]
		}
		return slices.Collect(slices.Chunk(all, batch))
	}, nil)

	gutterWidth := ui.NewMemo(func() float32 {
		n := len(allLines.Get())
		digits := len(fmt.Sprintf("%d", max(1, n)))
		return max(28, float32(digits)*9+14)
	})

	showHeader := !options.HideHeader && (options.Filename != "" || displayLang != "" || options.LineNumbersToggle || !options.NoCopy)

	label := options.Label
	if label == "" {
		switch {
		case options.Filename != "":
			label = options.Filename + " source code"
		case displayLang != "":
			label = displayLang + " source code"
		default:
			label = "Source code"
		}
	}

	root := ui.Column().BaseStyle(codeBlockFace).Role(ui.RoleGroup).Label(label).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			return s.Of(s.Background(t.Surface), s.BorderColor(t.Border), s.TextColor(t.Foreground), t.Shadows.RestingAttr())
		})).
		Style(options.Style...)

	renderCopy := func(compact bool) {
		copyLabel := "Copy code"
		btnLabel := "Copy code"
		btnOpts := ButtonOptions{
			Variant:  Secondary,
			Size:     Small,
			Override: Override{Style: []s.Attr{s.AlignSelf(s.Center)}},
		}
		if compact {
			btnLabel = ""
			btnOpts = ButtonOptions{
				Variant: Secondary,
				Size:    Small,
				Override: Override{
					Style: []s.Attr{s.Size(30), s.MinHeight(30), s.Radius(Radii.Inner(Radii.Control, 6)), s.AlignSelf(s.Center)},
				},
			}
		}
		CopyButton(btnLabel, readCode, CopyOptions{
			NotifyToast: options.NotifyToast,
			Button:      btnOpts,
		}).Label(copyLabel)
	}

	return root.Children(func() {
		if showHeader {
			ui.Row().BaseStyle(codeHeaderFace).
				Style(s.Dynamic(func() s.Attr {
					t := tokens()
					return s.Of(s.Background(t.SurfaceRaised), s.BorderColor(t.BorderSubtle))
				})).
				Children(func() {
					ui.Row().BaseStyle(choiceRow, s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
						ui.Icon(lucide.FileCode2()).BaseStyle(s.Size(16), s.NoShrink(true)).
							Style(s.TextColor(func() s.Color { return tokens().TextMuted })).AccessHidden(true)
						if options.Filename != "" {
							ui.Text(options.Filename).BaseStyle(
								s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight),
								s.SingleLine(true), s.MinWidth(0),
							).Style(s.TextColor(func() s.Color { return tokens().Foreground }))
						}
						if options.Filename != "" && displayLang != "" {
							ui.Text("·").BaseStyle(s.FontSize(TypeScale.XS), s.NoShrink(true)).
								Style(s.TextColor(func() s.Color { return tokens().BorderStrong }))
						}
						if displayLang != "" {
							ui.Text(displayLang).BaseStyle(
								s.Font(monoFontFamily), s.FontSize(TypeScale.XS), s.NoShrink(true),
							).Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
						}
					})
					ui.Row().BaseStyle(choiceRow, s.Gap(6), s.NoShrink(true)).Children(func() {
						if options.LineNumbersToggle {
							Button("", ButtonOptions{
								Variant: Ghost,
								Size:    Small,
								Override: Override{
									Style: []s.Attr{s.Size(32), s.MinHeight(32), s.Padding(0), s.Radius(10), s.AlignSelf(s.Center)},
									Leading: func() {
										ui.Icon(lucide.Hash()).BaseStyle(s.Size(15), s.NoShrink(true)).
											Style(s.TextColor(func() s.Color {
												t := tokens()
												if showLineNums.Get() {
													return t.Foreground
												}
												return t.TextMuted
											})).AccessHidden(true)
									},
								},
							}).Label("Toggle line numbers").Checked(showLineNums).OnClick(func() {
								showLineNums.Set(!showLineNums.Peek())
							})
						}
						if !options.NoCopy {
							renderCopy(false)
						}
					})
				})
		}

		ui.Box().BaseStyle(s.Width(s.Fill), s.MinWidth(0)).Direction(ui.LeftToRight).Children(func() {
			renderLines := func() {
				ui.Column().BaseStyle(s.Padding(14, 0), s.MinWidth(s.Fill), s.NoShrink(true)).Selectable().Children(func() {
					ui.For(groups, func(lines []codeLineItem) int { return lines[0].number }, func(lines []codeLineItem) {
						el := ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Width(s.Fill), s.MinHeight(codeBlockMinRowH), s.Align(s.Start),
							s.Padding(0, 16), s.Gap(12), s.NoShrink(true),
							s.Font(monoFontFamily), s.FontSize(codeBlockFontSize), s.FixedLineHeight(codeBlockMinRowH))
						if _, highlight := highlightedSet[lines[0].number]; highlight {
							el.Style(s.Dynamic(func() s.Attr {
								t := tokens()
								return s.Of(s.Background(t.AccentSubtle), s.BorderWidth(0, 0, 0, 2), s.BorderColor(t.Accent), s.Padding(0, 16, 0, 14))
							}))
						}
						el.Children(func() {
							ui.Show(showLineNums, func() {
								var nums strings.Builder
								for i, line := range lines {
									if i > 0 {
										nums.WriteByte('\n')
									}
									fmt.Fprint(&nums, line.number)
								}
								ui.Text(nums.String()).BaseStyle(s.NoShrink(true), s.TextAlign(s.End), s.FontFeatures("tnum"), s.NoWrap(true)).
									Style(s.Width(gutterWidth.Get), s.TextColor(func() s.Color { return tokens().TextMuted })).Unselectable()
							})
							text := ui.Spans(func() []ui.Span { return codeSpans(lines, tokens()) }).BaseStyle(s.TabSize(4), s.NoWrap(!options.Wrap), s.Grow(1), s.MinWidth(0))
							if matchHighlight != nil {
								text.HighlightText(matchHighlight)
							}
						})
					})
				})
			}
			if options.Wrap {
				renderLines()
			} else {
				ScrollArea(ScrollAreaOptions{
					Orientation: ScrollHorizontal,
					FadeEdges:   true,
					FadeColor:   s.Palette.Surface,
					Style:       []s.Attr{s.Width(s.Fill)},
				}, renderLines)
			}
			if !showHeader && !options.NoCopy {
				ui.Box().BaseStyle(s.Position(s.Absolute), s.Top(10), s.Right(10)).Children(func() {
					renderCopy(true)
				})
			}
		})

		collapsible := func() bool {
			return options.MaxLines > 0 && len(allLines.Get()) > options.MaxLines
		}
		ui.Show(collapsible, func() {
			expandLabel := func() string {
				total := len(allLines.Get())
				if expanded.Get() {
					return "Show fewer lines"
				}
				return fmt.Sprintf("Show all %d lines", total)
			}
			headless.Button(expandLabel).Expanded(expanded).
				BaseStyle(codeExpandFace).
				Style(s.Dynamic(func() s.Attr {
					t := tokens()
					return s.Of(
						s.Background(t.SurfaceRaised), s.BorderColor(t.BorderSubtle), s.TextColor(t.TextSecondary),
						s.Hover(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground)),
					)
				})).
				OnClick(func() { expanded.Set(!expanded.Peek()) }).
				Children(func() {
					ui.Text(expandLabel).BaseStyle(s.NoWrap(true))
					rotatingChevron(expanded.Get, tokens)
				})
		})
	})
}
