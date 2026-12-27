package uiarc

import (
	"slices"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FilterChip represents one active filter displayed inside FilterToolbar.
type FilterChip struct {
	ID    string
	Label string
	Value string
}

// FilterOption represents one selectable value inside a FilterField.
type FilterOption struct {
	Value string
	Label string
	Hint  string
	Icon  func() *ui.SVG
}

func (o FilterOption) text() string {
	if o.Label != "" {
		return o.Label
	}
	return o.Value
}

// FilterField describes a filterable attribute and its available options.
type FilterField struct {
	ID      string
	Label   string
	Icon    func() *ui.SVG
	Options []FilterOption
}

// FilterToolbarOptions configures FilterToolbar.
type FilterToolbarOptions struct {
	Label       string
	Style       []s.Attr
	Query       *ui.Signal[string]
	Search      InputOptions
	Fields      []FilterField
	AddLabel    string
	EmptyText   string
	OnAdd       func(FilterChip)
	OnRemove    func(id string)
	OnClear     func()
	ResultCount func() string
	Trailing    func()
	Borderless  bool
}

var (
	filterToolbarFace = s.Of(
		s.Direction(s.Horizontal), s.Wrap(true), s.Align(s.Start), s.Justify(s.SpaceBetween),
		s.Gap(10), s.Padding(10, 14), s.Radius(Radii.Panel), s.MinWidth(0),
	)
	filterGroupFace = s.Of(
		s.Direction(s.Horizontal), s.Wrap(true), s.Align(s.Center),
		s.Grow(1), s.MinWidth(0), s.Gap(8),
	)
	filterActionsFace = s.Of(
		s.Direction(s.Horizontal), s.Wrap(true), s.Align(s.Center),
		s.NoShrink(true), s.MaxWidth(s.Fill), s.MinWidth(0), s.Gap(8),
	)
	filterChipFace = s.Of(
		choiceRow, s.MinHeight(ControlHeights.Small), s.Padding(0, 6, 0, 12), s.Gap(6),
		s.Radius(Radii.Pill), s.BorderWidth(1),
		s.Enter(s.Opacity(0), s.Scale(.9)), s.Exit(s.Opacity(0), s.Scale(.9)), chipMotion,
	)
	filterSearchOverrides = []s.Attr{
		s.MinHeight(ControlHeights.Small), s.Height(ControlHeights.Small),
		s.MinWidth(150), s.Width(200),
	}
)

func filterToolbarAddMenu(
	fields []FilterField,
	filters *ui.Signal[[]FilterChip],
	label string,
	onSelect func(FilterChip),
	tokens func() Tokens,
) ui.Element {
	if label == "" {
		label = "Add filter"
	}
	open := ui.NewSignal(false)
	activeFieldID := ui.NewSignal("")

	trigger := headless.Button(label).
		BaseStyle(buttonStyle, buttonSizes[Small], s.BorderWidth(1), s.Radius(Radii.Control)).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			base := buttonFaceFor(Secondary, t)
			if open.Get() {
				base = s.Of(base, s.Background(t.SurfaceMuted), s.BorderColor(t.BorderStrong))
			}
			return base
		})).
		OnClick(func() {
			if !open.Peek() {
				activeFieldID.Set("")
			}
			open.Set(!open.Peek())
		}).
		Children(func() {
			ui.Icon(lucide.Plus()).BaseStyle(s.Size(15), s.NoShrink(true)).AccessHidden(true)
			ui.Text(label).BaseStyle(s.NoWrap(true))
		})

	currentVal := func(fieldID string) string {
		for _, f := range filters.Get() {
			if f.ID == fieldID {
				return f.Value
			}
		}
		return ""
	}

	headless.Popover(open, headless.PopoverOptions{Placement: ui.Placement{Offset: 6}}).Attach(trigger, func(panel ui.Element) {
		panel.BaseStyle(pickerPanelFace, s.Width(248)).
			Style(s.Dynamic(func() s.Attr { return pickerPanelColors(tokens()) }))

		ui.Show(func() bool { return activeFieldID.Get() == "" }, func() {
			ui.Row().Style(s.Height(30), s.Padding(0, 10), s.Align(s.Center)).Children(func() {
				ui.Text(label).BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight)).
					Style(s.TextColor(func() s.Color { return tokens().Foreground }))
			})
			for _, f := range fields {
				field := f
				headless.Button(field.Label).
					BaseStyle(pickerOptionFace, s.Width(s.Fill)).
					Style(s.Dynamic(func() s.Attr { return pickerOptionColors(tokens()) })).
					OnClick(func() { activeFieldID.Set(field.ID) }).
					Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
							if field.Icon != nil {
								ui.Icon(field.Icon()).BaseStyle(s.Size(15), s.NoShrink(true)).
									Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
							}
							ui.Text(field.Label).BaseStyle(s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						})
						ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
							ui.Text(func() string { return currentVal(field.ID) }).
								BaseStyle(s.FontSize(TypeScale.XS), s.SingleLine(true)).
								Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
							ui.Icon(lucide.ChevronRight()).BaseStyle(s.Size(14), s.NoShrink(true)).
								Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
						})
					})
			}
		})

		for _, f := range fields {
			field := f
			ui.Show(func() bool { return activeFieldID.Get() == field.ID }, func() {
				ui.Row().Style(s.Height(30), s.Padding(0, 6), s.Gap(4), s.Align(s.Center)).Children(func() {
					headless.Button("Back to fields").
						BaseStyle(s.Size(26), s.Radius(Radii.Pill), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
						Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
						OnClick(func() { activeFieldID.Set("") }).
						Children(func() { ui.Icon(lucide.ChevronLeft()).BaseStyle(s.Size(15)) })
					ui.Text(field.Label).BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight), s.SingleLine(true)).
						Style(s.TextColor(func() s.Color { return tokens().Foreground }))
				})
				for _, opt := range field.Options {
					option := opt
					text := option.text()
					selected := func() bool { return currentVal(field.ID) == text }
					headless.Button(text).
						BaseStyle(pickerOptionFace, s.Width(s.Fill)).
						Style(s.Dynamic(func() s.Attr { return pickerOptionColors(tokens()) })).
						OnClick(func() {
							onSelect(FilterChip{ID: field.ID, Label: field.Label, Value: text})
							open.Set(false)
							trigger.Focus()
						}).
						Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
								if option.Icon != nil {
									ui.Icon(option.Icon()).BaseStyle(s.Size(15), s.NoShrink(true)).
										Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
								}
								ui.Text(text).BaseStyle(s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							})
							ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
								if option.Hint != "" {
									ui.Text(option.Hint).BaseStyle(s.FontSize(TypeScale.XS), s.FontFeatures("tnum")).
										Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
								}
								ui.Box().BaseStyle(s.Size(14), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
									headless.Show(selected, func() { checkGlyph(tokens) })
								})
							})
						})
				}
			})
		}
	})

	return trigger
}

// FilterToolbar combines search input, add-filter field/value picker, removable
// active filter pills, tabular-nums result counts, and one-click clear/reset.
func FilterToolbar(filters *ui.Signal[[]FilterChip], options FilterToolbarOptions) ui.Element {
	tokens := CurrentTokens()
	if filters == nil {
		filters = ui.NewSignalFunc([]FilterChip(nil), slices.Equal)
	}

	addChip := func(chip FilterChip) {
		if options.OnAdd != nil {
			options.OnAdd(chip)
			return
		}
		cur := slices.Clone(filters.Peek())
		idx := slices.IndexFunc(cur, func(existing FilterChip) bool { return existing.ID == chip.ID })
		if idx >= 0 {
			cur[idx] = chip
		} else {
			cur = append(cur, chip)
		}
		filters.Set(cur)
	}

	removeChip := func(id string) {
		if options.OnRemove != nil {
			options.OnRemove(id)
			return
		}
		cur := slices.DeleteFunc(slices.Clone(filters.Peek()), func(c FilterChip) bool { return c.ID == id })
		filters.Set(cur)
	}

	clearAll := func() {
		if options.OnClear != nil {
			options.OnClear()
			return
		}
		filters.Set(nil)
		if options.Query != nil {
			options.Query.Set("")
		}
	}

	hasAnyActive := func() bool {
		if len(filters.Get()) > 0 {
			return true
		}
		return options.Query != nil && options.Query.Get() != ""
	}

	toolbar := ui.Row().Role(ui.RoleGroup).
		BaseStyle(filterToolbarFace).
		Style(collectionContainerStyle(tokens, options.Borderless))
	namedControl(toolbar, options.Label, options.Style)

	return toolbar.Children(func() {
		ui.Row().BaseStyle(filterGroupFace).Children(func() {
			if options.Query != nil {
				searchOpts := options.Search
				if searchOpts.Placeholder == "" {
					searchOpts.Placeholder = "Search…"
				}
				searchOpts.Style = append(slices.Clone(filterSearchOverrides), searchOpts.Style...)
				SearchInput(options.Query, searchOpts)
			}

			ui.For(filters, func(c FilterChip) string { return c.ID }, func(chip FilterChip) {
				ui.Row().BaseStyle(filterChipFace).
					Style(s.Dynamic(func() s.Attr {
						t := tokens()
						return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.Border))
					})).
					Children(func() {
						ui.Text(chip.Label).BaseStyle(s.FontSize(TypeScale.XS), s.NoWrap(true)).
							Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
						if chip.Value != "" {
							ui.Text("·").BaseStyle(s.FontSize(TypeScale.XS)).
								Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
							ui.Text(chip.Value).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true)).
								Style(s.TextColor(func() s.Color { return tokens().Foreground }))
						}
						headless.Button("Remove "+chip.Label).
							BaseStyle(shellIconButtonFace, s.Size(22), s.Radius(Radii.Pill), s.Pressed(s.Scale(.94))).
							Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
							OnClick(func() { removeChip(chip.ID) }).
							Children(func() {
								ui.Icon(lucide.X()).BaseStyle(s.Size(13)).AccessHidden(true)
							})
					})
			})

			emptyText := options.EmptyText
			if emptyText == "" && options.Query == nil {
				emptyText = "No filters applied"
			}
			if emptyText != "" {
				ui.Show(func() bool { return len(filters.Get()) == 0 && (options.Query == nil || options.Query.Get() == "") }, func() {
					ui.Text(emptyText).BaseStyle(s.FontSize(TypeScale.SM)).
						Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
				})
			}
		})

		ui.Row().BaseStyle(filterActionsFace).Children(func() {
			if len(options.Fields) > 0 {
				filterToolbarAddMenu(options.Fields, filters, options.AddLabel, addChip, tokens)
			}
			if options.Trailing != nil {
				options.Trailing()
			}
			if options.ResultCount != nil {
				ui.Text(options.ResultCount).BaseStyle(s.FontSize(TypeScale.SM), s.FontFeatures("tnum"), s.NoWrap(true)).
					Style(s.TextColor(func() s.Color {
						t := tokens()
						if hasAnyActive() {
							return t.Foreground
						}
						return t.TextMuted
					}))
			}
			ui.Show(hasAnyActive, func() {
				Button("Clear all", ButtonOptions{
					Variant: Ghost,
					Size:    Small,
					Override: Override{
						Leading: func() { ui.Icon(lucide.X()).BaseStyle(s.Size(14)) },
						Style:   []s.Attr{s.MinHeight(ControlHeights.Small), s.Padding(0, 10), s.AlignSelf(s.Center)},
					},
				}).OnClick(clearAll)
			})
		})
	})
}
