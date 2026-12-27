package uiarc

import (
	"github.com/Cyenoch/mygostack/selection"
	"slices"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SelectOptions describes a bounded menu of unique, nonempty values.
// Name maps stored values to display and type-ahead labels.
type SelectOptions struct {
	Label, Placeholder string
	Name               func(string) string
	OnChange           func(string)
	Trigger            Override
	PanelStyle         []s.Attr
	Item               func(string) Override
}

var (
	pickerPanelRadius   = Radii.Control + 2
	pickerTriggerMotion = ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Colors: true, Shadow: true})
	chevronMotion       = ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Pose: true, Colors: true})
	pickerPanelMotion   = ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Pose: true, Opacity: true, ExitDuration: defaults.Duration.Instant})
	chipMotion          = ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Pose: true, Opacity: true, Position: true, Colors: true, ExitDuration: defaults.Duration.Instant})

	// Never scale anchor triggers on press: popups measure them on pointerdown.
	selectTriggerFace = s.Of(
		choiceRow, s.Justify(s.SpaceBetween), s.AlignSelf(s.Start),
		s.MinHeight(ControlHeights.Medium), s.MinWidth(140),
		s.Padding(0, 12), s.Gap(10), s.Radius(Radii.Control), s.BorderWidth(1),
		s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.BodyWeight), s.Cursor(s.CursorPointer),
		pickerTriggerMotion,
	)

	multiTriggerFace = s.Of(selectTriggerFace, s.MinWidth(160), s.Padding(5, 11, 5, 12), s.Gap(8))

	popoverPanelFace = s.Of(
		s.Padding(6), s.Gap(2), s.Radius(pickerPanelRadius), s.Overflow(s.Scroll),
		s.BorderWidth(1),
		s.Enter(s.Opacity(0), s.Y(-6), s.Scale(.97)),
		s.Exit(s.Opacity(0), s.Y(-3), s.Scale(.98)),
		pickerPanelMotion,
	)

	pickerPanelFace = s.Of(popoverPanelFace, s.MaxHeight(300))

	pickerOptionFace = s.Of(
		choiceRow, s.Justify(s.SpaceBetween),
		s.Gap(12), s.MinHeight(36), s.Padding(8, 12), s.Radius(Radii.Inner(pickerPanelRadius, 6)),
		s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.BodyWeight), s.Cursor(s.CursorDefault),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 80 * ms, Ease: defaults.Ease.Standard}, Colors: true}),
	)

	selectChipFace = s.Of(
		choiceRow,
		s.Height(26), s.Padding(0, 5, 0, 9), s.Gap(4), s.Radius(Radii.Pill), s.BorderWidth(1),
		s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.BodyWeight),
		s.Enter(s.Opacity(0), s.Scale(.88)), s.Exit(s.Opacity(0), s.Scale(.88)), chipMotion,
	)

	selectMoreChipFace = s.Of(
		choiceRow, s.Justify(s.Center),
		s.Height(26), s.Padding(0, 8), s.Radius(Radii.Pill), s.BorderWidth(1),
		s.FontSize(TypeScale.XS), s.FontFeatures("tnum"),
		s.Enter(s.Opacity(0), s.Scale(.88)), s.Exit(s.Opacity(0), s.Scale(.88)), chipMotion,
	)

	tagShellFace = s.Of(
		s.Direction(s.Horizontal), s.Wrap(true), s.Align(s.Center), s.AlignContent(s.Center),
		s.MinHeight(ControlHeights.Medium), s.MinWidth(80), s.Padding(7), s.Gap(6),
		s.Radius(Radii.Control), s.BorderWidth(1), s.NoShrink(true), s.Cursor(s.CursorText),
		inputMotion,
	)

	tagChipFace = s.Of(
		choiceRow,
		s.Height(28), s.Padding(0, 6, 0, 10), s.Gap(4), s.Radius(Radii.Pill), s.BorderWidth(1),
		s.Enter(s.Opacity(0), s.Scale(.88)), s.Exit(s.Opacity(0), s.Scale(.88)), chipMotion,
	)

	tagEditorFace = s.Of(
		s.Grow(1), s.Basis(172), s.MinWidth(0), s.Shrink(1), s.MinHeight(28), s.Height(28), s.Padding(0, 4),
		s.Overflow(s.Clip), s.Cursor(s.CursorText),
		s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.BodyWeight),
	)
)

func (options SelectOptions) name(value string) string {
	if options.Name != nil {
		return options.Name(value)
	}
	return value
}

func selectTriggerColors(t Tokens, open, invalid bool) s.Attr {
	base := s.Of(
		s.Background(t.Surface), s.TextColor(t.Foreground), s.BorderColor(t.Border),
		s.Hover(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderStrong)),
		s.Pressed(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderStrong)),
		s.Focused(s.BorderColor(t.BorderStrong)),
		s.Invalid(s.BorderColor(t.Danger)),
		s.Disabled(s.Opacity(.5), s.Cursor(s.CursorDefault)),
	)
	if open {
		base = s.Of(base, s.Background(t.SurfaceMuted), s.BorderColor(t.BorderStrong))
	}
	if invalid {
		base = s.Of(base, s.BorderColor(t.Danger), s.Focused(s.BorderColor(t.Danger)))
	}
	return base
}

func pickerPanelColors(t Tokens) s.Attr {
	return s.Of(s.Background(t.SurfaceRaised), s.BorderColor(t.Border), t.Shadows.FloatingAttr())
}

func pickerOptionColors(t Tokens) s.Attr {
	return s.Of(
		s.Background(s.Transparent), s.TextColor(t.Foreground),
		s.Hover(s.Background(t.SurfaceMuted)),
		s.Focused(s.Background(t.SurfaceMuted)),
		s.Disabled(s.Opacity(.45), s.Cursor(s.CursorDefault)),
	)
}

func rotatingChevron(open func() bool, tokens func() Tokens) ui.Element {
	return rotatingIcon(lucide.ChevronDown, 15, open, 180, tokens)
}

func checkGlyph(tokens func() Tokens) ui.Element {
	return ui.Icon(lucide.Check()).
		BaseStyle(s.Size(14), s.NoShrink(true), s.Enter(s.Opacity(0), s.Scale(.5)), s.Exit(s.Opacity(0), s.Scale(.6)), pickerPanelMotion).
		Style(s.TextColor(func() s.Color { return tokens().Foreground })).
		AccessHidden(true)
}

func selectPopup[Values ui.ListValue[string]](
	popup func(func(ui.Element), ...ui.Placement),
	values Values,
	options SelectOptions,
	isSelected func(string) bool,
	item func(string, string) ui.Element,
	tokens func() Tokens,
) {
	popup(func(panel ui.Element) {
		panel.BaseStyle(pickerPanelFace).
			Style(s.Dynamic(func() s.Attr { return pickerPanelColors(tokens()) })).
			Style(options.PanelStyle...)
		colors := ui.NewMemo(func() s.Attr { return pickerOptionColors(tokens()) })
		ui.For(values, func(value string) string { return value }, func(value string) {
			name := options.name(value)
			renderSelectOption(item(value, name), value, name, func() bool { return isSelected(value) }, options.Item, tokens, s.Dynamic(colors))
		})
	}, ui.Placement{Offset: 6, MatchWidth: true})
}

func multiChipColors(t Tokens, open bool, textColor s.Color) s.Attr {
	bg := t.SurfaceMuted
	if open {
		bg = t.Surface
	}
	return s.Of(s.Background(bg), s.BorderColor(t.Border), s.TextColor(textColor))
}

func Select[Values ui.ListValue[string]](selected *ui.Signal[string], values Values, options SelectOptions) ui.Element {
	tokens := CurrentTokens()
	parts := headless.Select(selected, nil)
	summary := ui.NewMemo(func() string {
		if value := selected.Get(); value != "" {
			return options.name(value)
		}
		return options.Placeholder
	})
	override := options.Trigger
	if override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return ui.Text(summary).BaseStyle(s.SingleLine(true), s.Grow(1), s.MinWidth(0)).
				Style(s.TextColor(func() s.Color {
					t := tokens()
					if selected.Get() == "" {
						return t.TextMuted
					}
					return t.Foreground
				}))
		}
	}
	if override.Trailing == nil {
		override.Trailing = func() { rotatingChevron(parts.Open, tokens) }
	}
	fieldInvalid := peekFieldInvalid()
	trigger := parts.Trigger.BaseStyle(selectTriggerFace).
		Style(s.Dynamic(func() s.Attr {
			return selectTriggerColors(tokens(), parts.Open(), fieldInvalid != nil && fieldInvalid())
		})).
		Value(summary)
	if options.OnChange != nil {
		trigger.OnChange(func() {
			options.OnChange(selected.Peek())
		})
	}
	labeled(trigger, options.Label, override, nil)
	selectPopup(parts.Popup, values, options, parts.IsSelected, parts.Item, tokens)
	return trigger
}

func MultiSelect[Values ui.ListValue[string]](selected *ui.Signal[[]string], values Values, options SelectOptions) ui.Element {
	tokens := CurrentTokens()
	parts := headless.SelectMultiple(selected)
	summary := ui.NewMemo(func() string {
		chosen := selected.Get()
		if len(chosen) == 0 {
			return options.Placeholder
		}
		var out strings.Builder
		for index, value := range chosen {
			if index > 0 {
				out.WriteString(", ")
			}
			out.WriteString(options.name(value))
		}
		return out.String()
	})
	visibleChips := ui.NewMemoFunc(func() []string {
		chosen := selected.Get()
		if len(chosen) > 2 {
			return chosen[:2]
		}
		return chosen
	}, slices.Equal[[]string])
	override := options.Trigger
	if override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(5), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Show(func() bool { return len(selected.Get()) == 0 }, func() {
					ui.Text(options.Placeholder).BaseStyle(s.SingleLine(true), s.Grow(1), s.MinWidth(0)).
						Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
				})
				ui.For(visibleChips, func(v string) string { return v }, func(value string) {
					ui.Row().BaseStyle(selectChipFace).
						Style(s.Dynamic(func() s.Attr {
							t := tokens()
							return multiChipColors(t, parts.Open(), t.Foreground)
						})).
						Children(func() {
							ui.Text(options.name(value)).BaseStyle(s.SingleLine(true), s.MaxWidth(110))
							headless.Button("Remove "+options.name(value)).KeepFocus().
								BaseStyle(shellIconButtonFace, s.Size(16), s.HitSlop(4), s.Radius(Radii.Pill), s.Pressed(s.Scale(.92))).
								Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
								OnClick(func() { parts.Remove(value) }).
								Children(func() { ui.Icon(lucide.X()).BaseStyle(s.Size(11)) })
						})
				})
				headless.Show(func() bool { return len(selected.Get()) > 2 }, func() {
					ui.Row().BaseStyle(selectMoreChipFace).
						Style(s.Dynamic(func() s.Attr {
							t := tokens()
							return multiChipColors(t, parts.Open(), t.TextSecondary)
						})).
						Children(func() {
							ui.Text(func() string { return "+" + strconv.Itoa(len(selected.Get())-2) })
						})
				})
			})
		}
	}
	if override.Trailing == nil {
		override.Trailing = func() {
			ui.Row().BaseStyle(choiceRow, s.Gap(4)).Children(func() {
				ui.Show(func() bool { return len(selected.Get()) > 0 }, func() {
					parts.Clear("Clear selection").KeepFocus().
						BaseStyle(shellIconButtonFace, s.Size(22), s.Radius(Radii.Pill)).
						Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
						Children(func() { ui.Icon(lucide.X()).BaseStyle(s.Size(13)) })
				})
				rotatingChevron(parts.Open, tokens)
			})
		}
	}
	fieldInvalid := peekFieldInvalid()
	trigger := parts.Trigger.BaseStyle(multiTriggerFace).
		Style(s.Dynamic(func() s.Attr {
			return selectTriggerColors(tokens(), parts.Open(), fieldInvalid != nil && fieldInvalid())
		})).
		Value(summary)
	labeled(trigger, options.Label, override, nil)
	selectPopup(parts.Popup, values, options, parts.IsSelected, parts.Item, tokens)
	return trigger
}

func renderSelectOption(item ui.Element, value, display string, isSelected func() bool, itemOverride func(string) Override, tokens func() Tokens, colors s.Attr) {
	var override Override
	if itemOverride != nil {
		override = itemOverride(value)
	}
	if override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return ui.Text(display).BaseStyle(s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		}
	}
	prevTrailing := override.Trailing
	override.Trailing = func() {
		ui.Row().BaseStyle(choiceRow, s.Gap(8)).Children(func() {
			if prevTrailing != nil {
				prevTrailing()
			}
			headless.Show(isSelected, func() { checkGlyph(tokens) })
		})
	}
	item.FocusRing(false).BaseStyle(pickerOptionFace).Style(colors)
	labelContent(item, display, override, nil)
}

// ListboxOptions supplies metadata that MyGoStack v0.6.0 does not expose
// on its selection model. Use the same predicate as Model.SyncDisabled.
type ListboxOptions struct {
	Multiselectable bool
	ItemDisabled    func(index int, value string) bool
}

// Listbox displays unique values. The caller synchronizes the model with Sync or SyncDisabled.
func Listbox(model *selection.Model[string], values []string, label string, opts ...ListboxOptions) ui.Element {
	if len(opts) > 1 {
		panic("uiarc.Listbox: expected at most one ListboxOptions")
	}
	var options ListboxOptions
	if len(opts) > 0 {
		options = opts[0]
	}
	parts := headless.Listbox(model, headless.ListboxOptions{Multiselectable: options.Multiselectable})
	tokens := CurrentTokens()
	parts.List.Label(label).BaseStyle(s.Padding(6), s.Gap(2), s.Radius(pickerPanelRadius), s.BorderWidth(1), s.Overflow(s.Scroll)).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			return s.Of(s.Background(t.Surface), s.BorderColor(t.Border))
		})).
		Children(func() {
			colors := ui.NewMemo(func() s.Attr { return pickerOptionColors(tokens()) })
			for i, v := range values {
				item := parts.Item(v, v)
				if options.ItemDisabled != nil {
					item.Disabled(func() bool { return options.ItemDisabled(i, v) })
				}
				renderSelectOption(item, v, v, func() bool { return parts.IsSelected(v) }, nil, tokens, s.Dynamic(colors))
				item.Style(s.Dynamic(func() s.Attr {
					if parts.IsHighlighted(v) && parts.List.Focused() {
						return s.Background(tokens().SurfaceMuted)
					}
					return s.Background(s.Transparent)
				}))
			}
		})
	return parts.List
}

func matchHighlightColor(t Tokens) s.Color {
	if t.Accent == Palette(t.Dark, Neutral).Accent {
		return t.Foreground.Alpha(.13)
	}
	alpha := float32(.18)
	if t.Dark {
		alpha = .24
	}
	return t.Accent.Alpha(alpha)
}

func newMatchHighlight(terms func() []string, tokens func() Tokens) *ui.TextHighlight {
	win := ui.Current()
	hl := &ui.TextHighlight{Terms: terms, Color: matchHighlightColor(ui.Untrack(tokens))}
	ui.Watch(func() s.Color {
		win.Theme()
		return matchHighlightColor(tokens())
	}, func(c, _ s.Color) { hl.Color = c })
	return hl
}

func suggestionPopover(shell ui.Element, list *headless.StringSuggestions, tokens func() Tokens, selected *ui.Signal[string]) {
	hl := newMatchHighlight(list.Terms, tokens)
	colors := ui.NewMemo(func() s.Attr {
		t := tokens()
		return s.Of(pickerOptionColors(t), s.Checked(s.Background(t.SurfaceMuted)))
	})
	list.Popup(shell, func(panel ui.Element) {
		panel.BaseStyle(pickerPanelFace).Style(s.Dynamic(func() s.Attr { return pickerPanelColors(tokens()) }))
	}, func(row ui.Element, opt string) {
		row.FocusRing(false).BaseStyle(pickerOptionFace).Style(s.Dynamic(colors)).Children(func() {
			ui.Text(opt).BaseStyle(s.SingleLine(true), s.Grow(1), s.MinWidth(0)).HighlightText(hl)
			if selected != nil {
				headless.Show(func() bool { return selected.Get() == opt }, func() { checkGlyph(tokens) })
			}
		})
	}, ui.Placement{Offset: 6, MatchWidth: true})
}

func buildCombo[Values ui.ListValue[string]](committed *ui.Signal[string], values Values, options InputOptions, freeText bool) *ui.TextInputElement {
	tokens := CurrentTokens()
	fieldInvalid := peekFieldInvalid()
	draft := committed
	if !freeText {
		draft = ui.NewSignal(committed.Peek()).OwnedWrite()
	}
	var list *headless.StringSuggestions
	shell := ui.Row().Group().BaseStyle(shellBoxFace, s.Padding(0, 10, 0, 12), s.Gap(8))

	shell.Children(func() {
		searchLeadingIcon(draft, tokens)

		source := readListValue[string](values)
		if freeText {
			list = headless.StringAutocomplete(draft, source)
		} else {
			list = headless.StringCombobox(committed, draft, source)
		}
		configureShellEditor(list.Input, options, tokens)
		ui.Show(func() bool { return draft.Get() != "" }, func() {
			list.Clear("Clear").BaseStyle(shellIconButtonFace, s.Size(22), s.Radius(Radii.Pill)).
				Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
				Children(func() { ui.Icon(lucide.X()).BaseStyle(s.Size(13)) })
		})
		list.Trigger("Toggle options").BaseStyle(shellIconButtonFace, s.Size(24), s.Radius(Radii.Pill)).
			Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
			Children(func() { rotatingChevron(list.Expanded, tokens) })
	})
	shell.Style(s.Dynamic(func() s.Attr {
		t := tokens()
		invalid := fieldInvalid != nil && fieldInvalid()
		base := inputBorderedStyle(t, t.Border, true, invalid)
		if list.Open() && !invalid {
			base = s.Of(base, s.BorderColor(t.BorderStrong), s.Background(t.SurfaceMuted))
		}
		return base
	})).
		Style(options.Style...)
	var selected *ui.Signal[string]
	if !freeText {
		selected = committed
	}
	suggestionPopover(shell, list, tokens, selected)
	return list.Input
}

func Combobox[Values ui.ListValue[string]](selected *ui.Signal[string], values Values, options InputOptions) *ui.TextInputElement {
	return buildCombo(selected, values, options, false)
}

func Autocomplete[Values ui.ListValue[string]](value *ui.Signal[string], suggestions Values, options InputOptions) *ui.TextInputElement {
	return buildCombo(value, suggestions, options, true)
}

// TagInputElement exposes the field shell and forwards editor operations.
type TagInputElement struct {
	ui.Element
	editor *ui.TextInputElement
	parts  *headless.TagInputParts
}

func (t *TagInputElement) Label(s string) *TagInputElement {
	t.editor.Label(s)
	return t
}

func (t *TagInputElement) Tooltip[V ui.StringValue](v V) *TagInputElement {
	t.Element.Tooltip(v)
	t.editor.Description(v)
	return t
}

func (t *TagInputElement) Placeholder[V ui.StringValue](v V) *TagInputElement {
	t.editor.Placeholder(v)
	return t
}

func (t *TagInputElement) Focus() { t.editor.Focus() }

func (t *TagInputElement) AutoFocus(options ...ui.FocusOptions) *TagInputElement {
	t.editor.AutoFocus(options...)
	return t
}

func (t *TagInputElement) Query(q *ui.Signal[string]) *TagInputElement {
	t.parts.Query(q)
	return t
}

func TagInput[Values ui.ListValue[string]](tags *ui.Signal[[]string], suggestions Values, options InputOptions) *TagInputElement {
	tokens := CurrentTokens()
	fieldInvalid := peekFieldInvalid()
	var parts *headless.TagInputParts
	shell := ui.Row().Role(ui.RoleNone).BaseStyle(tagShellFace).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			return inputBorderedStyle(t, t.Border, true, fieldInvalid != nil && fieldInvalid())
		})).
		Style(options.Style...)

	shell.Children(func() {
		chipColors := ui.NewMemo(func() s.Attr {
			t := tokens()
			return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.Border), s.TextColor(t.Foreground))
		})
		removeColors := ui.NewMemo(func() s.Attr {
			t := tokens()
			return s.Of(
				s.Background(s.Transparent), s.TextColor(t.TextSecondary),
				s.Hover(s.Background(t.Surface), s.TextColor(t.Foreground)),
			)
		})
		ui.For(tags, func(v string) string { return v }, func(tok string) {
			ui.Row().BaseStyle(tagChipFace).
				Style(s.Dynamic(chipColors)).
				Children(func() {
					ui.Text(tok).BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.BodyWeight), s.NoWrap(true))
					headless.TagRemove(tags, tok, "Remove "+tok).
						BaseStyle(shellIconButtonFace, s.Size(18), s.HitSlop(3), s.Radius(Radii.Pill), s.Pressed(s.Scale(.92))).
						Style(s.Dynamic(removeColors)).
						Children(func() { ui.Icon(lucide.X()).BaseStyle(s.Size(12)) })
				})
		})
		source := readListValue[string](suggestions)
		if items, static := any(suggestions).([]string); static && len(items) == 0 {
			source = nil
		}
		parts = headless.TagInput(tags, source)
		editor := parts.Input
		editor.BaseStyle(tagEditorFace).
			Style(s.Dynamic(func() s.Attr {
				t := tokens()
				return s.Of(s.TextColor(t.Foreground), s.PlaceholderColor(t.TextMuted))
			}))
		if options.Label != "" {
			editor.Label(options.Label)
		}
		if options.Placeholder != "" {
			editor.Placeholder(options.Placeholder)
		}
	})
	suggestionPopover(shell, parts.StringSuggestions, tokens, nil)
	return &TagInputElement{Element: shell, editor: parts.Input, parts: parts}
}
