package uiarc

import (
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Choice struct {
	Label          string
	Description    string
	Meta           string
	Disabled       func() bool
	Override       Override
	RadioIndicator Slot
}

type Choices struct {
	Label    string
	Items    []Choice
	Style    []s.Attr
	Bordered bool
}

type ToggleItem struct {
	Choice
	On *ui.Signal[bool]
}

var (
	choiceRow    = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true))
	choiceMotion = ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Colors: true, Shadow: true})
	choiceButton = s.Of(buttonStyle, s.MinHeight(ControlHeights.Small), s.Padding(0, 12), s.BorderWidth(1),
		s.BorderColor(s.Transparent), s.FontWeight(TypeScale.LabelWeight), choiceMotion)

	tabTray = s.Of(choiceRow, s.AlignSelf(s.Start), s.Padding(4), s.Gap(4), s.Radius(Radii.Control), s.BorderWidth(1))
	tabFace = s.Of(choiceButton, s.Radius(Radii.Inner(Radii.Control, 4)))

	tabUnderlineList = s.Of(choiceRow, s.AlignSelf(s.Start), s.Gap(4), s.BorderWidth(0, 0, 1, 0))
	tabUnderlineFace = s.Of(choiceButton, s.Radius(0), s.BorderWidth(0, 0, 2, 0), s.BorderColor(s.Transparent))

	segmentTray = s.Of(choiceRow, s.AlignSelf(s.Start), s.Padding(3), s.Gap(2), s.Radius(Radii.Control), s.BorderWidth(1))
	segmentFace = s.Of(choiceButton, s.Radius(Radii.Inner(Radii.Control, 3)))

	toggleTray = s.Of(choiceRow, s.AlignSelf(s.Start), s.Padding(3), s.Gap(2), s.Radius(Radii.Control), s.BorderWidth(1))
	toggleFace = s.Of(choiceButton, s.Padding(0, 10), s.BorderWidth(0), s.Radius(Radii.Inner(Radii.Control, 3)))

	chipRow  = s.Of(s.Direction(s.Horizontal), s.AlignSelf(s.Start), s.Gap(8), s.Wrap(true))
	chipFace = s.Of(choiceButton, s.Padding(0, 14), s.Radius(Radii.Pill), s.Gap(6), s.Pressed(s.Scale(.97)))

	radioBorderedRow = s.Of(checkRow, s.Padding(12), s.Gap(12), s.Radius(Radii.Control), s.BorderWidth(1), choiceMotion)
	radioCardRow     = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true), s.Gap(12),
		s.Padding(14, 16), s.Radius(20), s.BorderWidth(1), choiceMotion)
)

func (choice Choice) setup(root ui.Element) ui.Element {
	if choice.Disabled != nil {
		root.Disabled(choice.Disabled)
	}
	return root
}

func trayStyle(t Tokens, bg, border s.Color) s.Attr {
	return s.Of(s.Background(bg), s.BorderColor(border))
}

func raisedTabStyle(t Tokens, active s.Color) s.Attr {
	return s.Of(
		s.Background(s.Transparent), s.BorderColor(s.Transparent), s.TextColor(t.TextMuted),
		s.Hover(s.TextColor(t.Foreground)),
		s.Pressed(s.TextColor(t.Foreground)),
		s.Checked(s.TextColor(active)),
		s.Disabled(s.Opacity(.5)),
	)
}

func buildChoiceItem(choice Choice, root ui.Element, face s.Attr, dynamic func(Tokens) s.Attr, indicator func(), trailingGrow bool) ui.Element {
	tokens := CurrentTokens()
	el := choice.setup(root).BaseStyle(face).Style(s.Dynamic(func() s.Attr { return dynamic(tokens()) }))
	override := choice.Override
	ink := func() s.Color {
		t := tokens()
		if choice.Disabled != nil && choice.Disabled() {
			return t.TextMuted
		}
		return t.Foreground
	}
	if choice.Description != "" && override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return ui.Column().BaseStyle(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(choice.Label).BaseStyle(s.FontWeight(TypeScale.LabelWeight)).Style(s.TextColor(ink))
				ui.Text(choice.Description).BaseStyle(s.FontSize(TypeScale.XS)).
					Style(s.TextColor(func() s.Color {
						t := tokens()
						if choice.Disabled != nil && choice.Disabled() {
							return t.TextMuted
						}
						return t.TextSecondary
					}))
			})
		}
	} else if choice.Meta != "" && override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			base := ui.Text(choice.Label).BaseStyle(s.NoWrap(true), s.MaxLines(1)).Style(s.TextColor(ink))
			if trailingGrow {
				base = base.BaseStyle(s.Grow(1))
			}
			return base
		}
	} else if trailingGrow && choice.Meta != "" {
		override.Content.Style = append([]s.Attr{s.Grow(1)}, override.Content.Style...)
	}
	if choice.Meta != "" {
		prevTrailing := override.Trailing
		override.Trailing = func() {
			if prevTrailing != nil {
				prevTrailing()
			}
			ui.Text(choice.Meta).BaseStyle(s.FontWeight(TypeScale.LabelWeight),
				s.FontFeatures("tnum"), s.NoWrap(true), s.NoShrink(true)).
				Style(s.TextColor(ink))
		}
	}
	return labeled(el, choice.Label, override, indicator)
}

func attachSlidingIndicator(root ui.Element, selected *ui.Signal[int], items []ui.Element, underline bool, defaultRadius float32) {
	headless.SlidingIndicator(root, selected, items, defaults.Spring.Snappy, func(p *ui.Painter, r, rect ui.Rect) {
		t := TokensOf(p.Theme())
		if underline {
			p.Fill(ui.Rect{X: rect.X, Y: r.Y + r.H - 2, W: rect.W, H: 2}, t.Foreground, 1)
			return
		}
		rad := defaultRadius
		if rect.H <= 32 {
			rad = min(rad, max(rect.H*0.28, 6))
		}
		sh := t.Shadows.Resting[0]
		if sh.Color.A > 0 {
			p.Shadow(rect, rad, sh.X, sh.Y, sh.Blur, sh.Spread, sh.Color)
		}
		p.Fill(rect, t.Surface, rad)
		p.Border(rect, t.Border, 1, rad)
	})
}

func (choices Choices) row(selected *ui.Signal[int], root ui.Element, trayFace, itemFace s.Attr, item func() ui.Element, trayDyn, itemDyn func(Tokens) s.Attr, underline bool, pillRadius float32) ui.Element {
	tokens := CurrentTokens()
	itemEls := make([]ui.Element, 0, len(choices.Items))
	el := root.Label(choices.Label).BaseStyle(trayFace).
		Style(s.Dynamic(func() s.Attr { return trayDyn(tokens()) })).
		Style(choices.Style...).
		Children(func() {
			colors := ui.NewMemo(func() s.Attr { return itemDyn(tokens()) })
			shared := func(Tokens) s.Attr { return colors.Get() }
			for _, choice := range choices.Items {
				itemEls = append(itemEls, buildChoiceItem(choice, item(), itemFace, shared, nil, false))
			}
		})
	attachSlidingIndicator(el, selected, itemEls, underline, pillRadius)
	return el
}

func Tabs(selected *ui.Signal[int], choices Choices) ui.Element {
	parts := headless.Tabs(selected, choices.Label)
	return choices.row(selected, parts.List, tabTray, tabFace, parts.Tab,
		func(t Tokens) s.Attr { return trayStyle(t, t.SurfaceMuted, t.Border) },
		func(t Tokens) s.Attr { return raisedTabStyle(t, t.AccentStrong) },
		false, Radii.Inner(Radii.Control, 4))
}

// TabsUnderline renders an explicit underline-style tab bar with a neutral Foreground indicator.
func TabsUnderline(selected *ui.Signal[int], choices Choices) ui.Element {
	parts := headless.Tabs(selected, choices.Label)
	return choices.row(selected, parts.List, tabUnderlineList, tabUnderlineFace, parts.Tab,
		func(t Tokens) s.Attr { return s.BorderColor(t.BorderSubtle) },
		func(t Tokens) s.Attr {
			return s.Of(
				s.TextColor(t.TextSecondary),
				s.Hover(s.TextColor(t.Foreground)),
				s.Pressed(s.TextColor(t.Foreground)),
				s.Checked(s.TextColor(t.Foreground)),
				s.Disabled(s.Opacity(.5)),
			)
		},
		true, 0)
}

func SegmentedControl(selected *ui.Signal[int], choices Choices) ui.Element {
	parts := ui.SegmentedBase(selected)
	return choices.row(selected, parts.Group, segmentTray, segmentFace, parts.Segment,
		func(t Tokens) s.Attr { return trayStyle(t, t.SurfaceMuted, t.Border) },
		func(t Tokens) s.Attr { return raisedTabStyle(t, t.Foreground) },
		false, Radii.Inner(Radii.Control, 3))
}

func radioIndicator(active func() bool, size, dotSize, borderWidth float32) ui.Element {
	tokens := CurrentTokens()
	face := s.Of(s.NoShrink(true), s.Size(size), s.Radius(size/2), s.BorderWidth(borderWidth),
		s.Align(s.Center), s.Justify(s.Center), s.GroupPressed(s.Scale(.90)), checkMotion)
	return ui.Box().BaseStyle(face).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			return s.Of(
				s.Background(s.Transparent), s.BorderColor(t.BorderStrong),
				s.GroupHover(s.BorderColor(t.TextMuted)),
				s.Disabled(s.BorderColor(t.Border)),
				s.Checked(s.Background(t.Control.On), s.BorderColor(t.Control.On)),
			)
		})).Checked(active).Children(func() {
		ui.Box().BaseStyle(markGlyph, s.Size(dotSize), s.Radius(dotSize/2)).
			Style(s.Dynamic(func() s.Attr { return s.Background(tokens().Control.Glyph) })).
			Checked(active)
	})
}

func RadioGroup(selected *ui.Signal[int], choices Choices) ui.Element {
	rowFace := checkRow
	groupBase := []s.Attr{s.Gap(8)}
	if choices.Bordered {
		rowFace = radioBorderedRow
	}
	return radios(selected, choices, groupBase, rowFace, 18, 7, 1, func(t Tokens) s.Attr {
		if !choices.Bordered {
			return s.Of(s.TextColor(t.TextSecondary), s.Hover(s.TextColor(t.Foreground)), s.Checked(s.TextColor(t.Foreground)))
		}
		return s.Of(
			s.Background(t.Surface), s.BorderColor(t.Border), s.TextColor(t.TextSecondary),
			s.Hover(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground)),
			s.Checked(s.BorderColor(t.Control.On), s.Background(t.Surface.Mix(t.Control.On, .05)), s.TextColor(t.Foreground)),
		)
	})
}

func RadioCards(selected *ui.Signal[int], choices Choices) ui.Element {
	return radios(selected, choices, []s.Attr{s.Gap(8)}, radioCardRow, 18, 6, 1.5, func(t Tokens) s.Attr {
		return s.Of(
			s.Background(t.Surface), s.BorderColor(t.Border), s.TextColor(t.Foreground),
			s.Shadow(s.BoxShadow{}),
			s.Hover(s.BorderColor(t.BorderStrong)),
			s.Pressed(s.Background(t.SurfaceMuted)),
			s.Checked(
				s.BorderColor(t.Control.On),
				s.Background(t.Surface.Mix(t.Control.On, .04)),
				s.Shadow(s.BoxShadow{Inset: true, Spread: 1, Color: t.Control.On}),
			),
			s.Disabled(s.Opacity(1), s.Background(t.SurfaceMuted), s.BorderColor(t.Border), s.TextColor(t.TextMuted)),
		)
	})
}

func radios(selected *ui.Signal[int], choices Choices, groupBase []s.Attr, rowFace s.Attr, ringSize, dotSize, ringBorder float32, rowDyn func(Tokens) s.Attr) ui.Element {
	active := ui.NewSelector(selected)
	return headless.RadioGroup(selected, choices.Label, func(item func(int, string) ui.Element) {
		for index, choice := range choices.Items {
			root := item(index, choice.Label).Group()
			wrapChoiceLabel(&choice.Override)
			isActive := func() bool { return active.Is(index) }
			buildChoiceItem(choice, root, rowFace, rowDyn, func() {
				choice.RadioIndicator.build(func() ui.Element {
					return radioIndicator(isActive, ringSize, dotSize, ringBorder)
				})
			}, true)
		}
	}).BaseStyle(groupBase...).Style(choices.Style...)
}

func itemToggles(label string, items []ToggleItem) headless.ToggleGroupParts[int] {
	signals := headless.ToggleSignals[int](func(i int) *ui.Signal[bool] { return items[i].On })
	return headless.ToggleGroup(signals, label, ui.Horizontal)
}

func ToggleGroup(label string, items []ToggleItem, attrs ...s.Attr) ui.Element {
	tokens := CurrentTokens()
	outerRadius := Radii.Inner(Radii.Control, 3)
	isOn := func(i int) bool {
		return i >= 0 && i < len(items) && items[i].On != nil && items[i].On.Get()
	}
	group := itemToggles(label, items)
	return group.Root.FocusGroup(ui.Horizontal | ui.Vertical).BaseStyle(toggleTray).
		Style(s.Dynamic(func() s.Attr { t := tokens(); return trayStyle(t, t.Surface, t.Border) })).
		Style(attrs...).Children(func() {
		for index, item := range items {
			buildChoiceItem(item.Choice, group.Item(index, item.Label), toggleFace, func(t Tokens) s.Attr {
				alpha := float32(.11)
				if t.Dark {
					alpha = .14
				}
				fill := t.Surface.MixOklab(t.Control.On, alpha)
				tl, tr, br, bl := outerRadius, outerRadius, outerRadius, outerRadius
				if isOn(index) {
					if isOn(index - 1) {
						tl, bl = 0, 0
					}
					if isOn(index + 1) {
						tr, br = 0, 0
					}
				}
				return s.Of(
					s.Radius(outerRadius),
					s.Background(s.Transparent), s.TextColor(t.TextSecondary),
					s.Hover(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground)),
					s.Pressed(s.TextColor(t.Foreground)),
					s.Checked(s.Radius(tl, tr, br, bl), s.Background(fill), s.TextColor(t.Foreground)),
					s.Disabled(s.Opacity(.45)),
				)
			}, nil, false)
		}
	})
}

func chipColors(t Tokens) s.Attr {
	return s.Of(
		s.Background(t.Surface), s.BorderColor(t.Border), s.TextColor(t.TextSecondary),
		s.Shadow(s.BoxShadow{}),
		s.Hover(s.BorderColor(t.BorderStrong), s.TextColor(t.Foreground)),
		s.Checked(
			s.BorderColor(t.AccentBorder),
			s.Background(t.AccentSubtle),
			s.TextColor(t.AccentStrong),
			s.Shadow(s.BoxShadow{Inset: true, Spread: 0.5, Color: t.AccentBorder}),
		),
		s.Disabled(s.Opacity(.5)),
	)
}

// Toggle renders a single independently pressed chip. Use ChipGroup for
// related choices that share one tab stop.
func Toggle(on *ui.Signal[bool], choice Choice) ui.Element {
	return buildChoiceItem(choice, headless.Toggle(on, choice.Label), chipFace, chipColors, nil, false)
}

func ChipGroup(label string, items []ToggleItem, attrs ...s.Attr) ui.Element {
	group := itemToggles(label, items)
	return group.Root.BaseStyle(chipRow).Style(attrs...).Children(func() {
		for i, item := range items {
			buildChoiceItem(item.Choice, group.Item(i, item.Label), chipFace, chipColors, nil, false)
		}
	})
}
