package uiarc

import (
	"fmt"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CalendarElement wraps the rebuilt Calendar and preserves Browse/OnChoose/Style chaining.
type CalendarElement struct {
	ui.Element
	parts *headless.CalendarParts
}

// Browse lets keys and month navigation move the cursor without committing the date until Enter, Space, or click.
func (c *CalendarElement) Browse() *CalendarElement {
	c.parts.Browse()
	return c
}

// OnChoose runs fn when a day is explicitly chosen by click, Enter, or Space.
func (c *CalendarElement) OnChoose(fn func(time.Time)) *CalendarElement {
	c.parts.OnChoose = fn
	return c
}

// Style applies additional style attributes to the calendar root.
func (c *CalendarElement) Style(attrs ...style.Attr) *CalendarElement {
	c.Element.Style(attrs...)
	return c
}

// RangeCalendarElement wraps the rebuilt RangeCalendar and preserves Months/OnChoose/Style chaining.
type RangeCalendarElement struct {
	ui.Element
	parts *headless.RangeCalendarParts
}

// Months sets how many months are displayed side by side (1..3).
func (rc *RangeCalendarElement) Months(n int) *RangeCalendarElement {
	rc.parts.Months(n)
	return rc
}

// OnChoose runs fn when a range is completed by click, Enter, or Space.
func (rc *RangeCalendarElement) OnChoose(fn func(ui.DateRange)) *RangeCalendarElement {
	rc.parts.OnChoose = fn
	return rc
}

// Style applies additional style attributes to the range calendar root.
func (rc *RangeCalendarElement) Style(attrs ...style.Attr) *RangeCalendarElement {
	rc.Element.Style(attrs...)
	return rc
}

const (
	calendarCellW      = float32(38)
	calendarCellH      = float32(38)
	calendarDiscSize   = float32(36)
	calendarTodayDot   = float32(3.5)
	calendarGridW      = 7 * calendarCellW
	calendarMonthGap   = float32(20)
	calendarCardPad    = float32(16)
	calendarCardChrome = 2*calendarCardPad + 2
)

var (
	calendarCardFace = style.Of(
		style.NoShrink(true), style.AlignSelf(style.Start),
		style.MaxWidth(style.Percent(100)),
		style.Padding(calendarCardPad), style.Gap(10), style.Radius(Radii.Panel), style.BorderWidth(1),
	)
	calendarBareFace = style.Of(
		style.NoShrink(true), style.AlignSelf(style.Start),
		style.MaxWidth(style.Percent(100)),
		style.Gap(10),
	)
	calendarHeadFace = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.SpaceBetween),
		style.Width(style.Fill), style.MinWidth(0), style.MinHeight(34),
		style.Wrap(true), style.Gap(8),
	)
	calendarNavBtnFace = style.Of(
		buttonStyle, style.Size(30), style.MinHeight(30), style.Padding(0),
		style.Radius(Radii.Pill), style.BorderWidth(1), buttonPress,
	)
	calendarTodayBtnFace = style.Of(
		buttonStyle, style.Height(30), style.MinHeight(30), style.Padding(0, 10),
		style.Radius(Radii.Pill), style.BorderWidth(1), style.FontSize(TypeScale.XS), buttonPress,
	)
	calendarWeekRowFace = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Center),
		style.Width(style.Fill), style.MinWidth(0), style.Gap(0),
	)
	calendarWeekdayFace = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.Center),
		style.Grow(1), style.Basis(calendarCellW), style.Shrink(1),
		style.MinWidth(0), style.MaxWidth(calendarCellW), style.Height(24),
		style.FontSize(TypeScale.XS), style.FontWeight(TypeScale.LabelWeight),
	)
	colorPickerPanelFace = style.Of(
		style.NoShrink(true), style.AlignSelf(style.Start),
		style.Width(284), style.Padding(14), style.Gap(12),
		style.Radius(Radii.Panel), style.BorderWidth(1),
	)
	colorWellTriggerFace = style.Of(
		choiceRow, style.AlignSelf(style.Start),
		style.Height(ControlHeights.Medium), style.MinHeight(ControlHeights.Medium),
		style.Padding(6, 16, 6, 6), style.Gap(10),
		style.Radius(Radii.Pill), style.BorderWidth(1),
		style.Cursor(style.CursorPointer), pickerTriggerMotion,
	)
)

func calNavButton(label string, tokens func() Tokens, onClick func(), content func()) {
	headless.Button(label).
		BaseStyle(calendarNavBtnFace).
		Style(style.Dynamic(func() style.Attr { return buttonFaceFor(Ghost, tokens()) })).
		OnClick(onClick).
		Children(content)
}

func calHeaderBar(title func() string, onPrev, onToday, onNext func(), tokens func() Tokens) {
	window := ui.Current()
	ui.Row().BaseStyle(calendarHeadFace).Children(func() {
		ui.Text(title).BaseStyle(
			style.FontSize(TypeScale.Base), style.FontWeight(TypeScale.HeadingWeight),
			style.FontFeatures("tnum"), style.MinWidth(0), style.NoWrap(true),
		).Style(style.TextColor(func() style.Color { return tokens().Foreground }))
		ui.Row().BaseStyle(choiceRow, style.Gap(2)).Children(func() {
			calNavButton("Previous month", tokens, onPrev, func() {
				ui.Icon(func() *ui.SVG {
					if window.Direction() == ui.RightToLeft {
						return lucide.ChevronRight()
					}
					return lucide.ChevronLeft()
				}).BaseStyle(style.Size(15)).AccessHidden(true)
			})
			if onToday != nil {
				headless.Button("Today").
					BaseStyle(calendarTodayBtnFace).
					Style(style.Dynamic(func() style.Attr { return buttonFaceFor(Ghost, tokens()) })).
					OnClick(onToday).
					Children(func() { ui.Text("Today").BaseStyle(style.NoWrap(true)) })
			}
			calNavButton("Next month", tokens, onNext, func() {
				ui.Icon(func() *ui.SVG {
					if window.Direction() == ui.RightToLeft {
						return lucide.ChevronLeft()
					}
					return lucide.ChevronRight()
				}).BaseStyle(style.Size(15)).AccessHidden(true)
			})
		})
	})
}

func renderMonthGrid(month headless.CalendarMonth, showSubheading func() bool, tokens func() Tokens, gridAttrs ...style.Attr) {
	window := ui.Current()
	ui.Column().BaseStyle(style.MinWidth(0), style.Gap(4)).Style(gridAttrs...).Children(func() {
		if showSubheading != nil {
			ui.Show(showSubheading, func() {
				ui.Text(month.Title).BaseStyle(style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight), style.Padding(0, 0, 2, 0), style.AlignSelf(style.Center)).
					Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
			})
		}
		ui.Row().BaseStyle(calendarWeekRowFace).Children(func() {
			for i := range 7 {
				ui.Text(func() string { return month.Weekday(i) }).BaseStyle(calendarWeekdayFace).
					Style(style.TextColor(func() style.Color { return tokens().TextMuted })).
					Role(ui.RoleColumnHeader)
			}
		})
		ui.Column().BaseStyle(style.MinWidth(0), style.Gap(4)).Children(func() {
			for w := range 6 {
				ui.Row().BaseStyle(calendarWeekRowFace).Role(ui.RoleRow).Children(func() {
					for d := range 7 {

						cell := month.Cell(w*7 + d)
						stateFn := cell.State
						slot := ui.Box().BaseStyle(
							style.Grow(1), style.Basis(calendarCellW), style.Shrink(1),
							style.MinWidth(0), style.MaxWidth(calendarCellW),
							style.Height(style.Auto), style.AspectRatio(1),
							style.Align(style.Center), style.Justify(style.Center), style.Padding(1),
						)
						slot.Children(func() {
							// Range band behind the circular disc, inset at endpoints so it stays flush inside the disc rim.
							ui.Show(func() bool { s := stateFn(); return s.InRange && (!s.HideOutside || s.InMonth) }, func() {
								ui.Box().BaseStyle(style.Position(style.Absolute), style.Top(1), style.Bottom(1)).
									Style(style.Dynamic(func() style.Attr {
										s := stateFn()
										t := tokens()
										var rL, rR float32
										var inL, inR float32
										endInset := (calendarCellW-calendarDiscSize)/2 + 1
										if s.RangeLeft {
											rL = Radii.Pill
											if s.IsEndpoint {
												inL = endInset
											}
										}
										if s.RangeRight {
											rR = Radii.Pill
											if s.IsEndpoint {
												inR = endInset
											}
										}
										if window.Direction() == ui.RightToLeft {
											rL, rR = rR, rL
											inL, inR = inR, inL
										}
										return style.Of(style.Background(t.AccentSubtle), style.Left(inL), style.Right(inR), style.Radius(rL, rR, rR, rL))
									})).PassThrough(true).AccessHidden(true)
							})

							btn := cell.Button().
								BaseStyle(
									style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.Center),
									style.Width(style.Fill), style.MaxWidth(calendarDiscSize),
									style.Height(style.Auto), style.AspectRatio(1),
									style.Radius(Radii.Pill), style.BorderWidth(1),
									style.FontSize(TypeScale.SM), style.FontFeatures("tnum"),
									style.Cursor(style.CursorPointer), style.Pressed(style.Scale(.93)),
									choiceMotion,
								).
								Style(style.Dynamic(func() style.Attr {
									s := stateFn()
									t := tokens()
									if s.IsEndpoint {
										return style.Of(
											style.Background(t.Control.On), style.BorderColor(t.Control.On),
											style.TextColor(t.Control.Glyph), style.FontWeight(TypeScale.LabelWeight),
											style.Hover(style.Background(t.Control.On.Mix(t.Control.Glyph, .10))),
										)
									}
									ink := t.Foreground
									if !s.InMonth {
										ink = t.TextMuted
									}
									bg := style.Transparent
									border := style.Transparent
									if s.AtCursor {
										bg = t.SurfaceMuted
										border = t.BorderStrong
									}
									weight := TypeScale.BodyWeight
									if s.IsToday {
										weight = TypeScale.LabelWeight
									}
									return style.Of(
										style.Background(bg), style.BorderColor(border),
										style.TextColor(ink), style.FontWeight(weight),
										style.Hover(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground)),
									)
								}))
							btn.Draw(func(p *ui.Painter, r ui.Rect) {
								s := ui.Untrack(stateFn)
								if !s.IsToday || (s.HideOutside && !s.InMonth) {
									return
								}
								t := TokensOf(p.Theme())
								c := t.Control.On
								if s.IsEndpoint {
									c = t.Control.Glyph
								}
								p.Fill(ui.Rect{
									X: r.X + (r.W-calendarTodayDot)/2,
									Y: r.Y + r.H - calendarTodayDot - 2,
									W: calendarTodayDot,
									H: calendarTodayDot,
								}, c, calendarTodayDot/2)
							})
							ui.Effect(func() {
								stateFn()
								tokens()
								btn.Repaint()
							})
							btn.Children(func() {
								ui.Text(cell.Number).BaseStyle(style.NoWrap(true))
							})
						})
					}
				})
			}
		})
	})
}

func renderCalendar(cal *headless.CalendarParts, framed bool, attrs ...style.Attr) *CalendarElement {
	tokens := CurrentTokens()
	grid := cal.Root
	if framed {
		grid.BaseStyle(calendarCardFace, style.Width(calendarGridW+calendarCardChrome)).Style(style.Dynamic(func() style.Attr {
			t := tokens()
			return style.Of(style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground), t.Shadows.RestingAttr())
		}))
	} else {
		grid.BaseStyle(calendarBareFace, style.Width(calendarGridW))
	}

	grid.Style(attrs...).Children(func() {
		today := cal.Today
		if !framed {
			today = nil
		}
		calHeaderBar(cal.Title, cal.Previous, today, cal.Next, tokens)
		renderMonthGrid(cal.Month(0), nil, tokens, style.Width(style.Fill))
	})
	return &CalendarElement{Element: grid, parts: cal}
}

// Calendar renders a uiarc circular-cell single-date calendar with left month title and aligned [< Today >] controls.
func Calendar(date *ui.Signal[time.Time], label string, attrs ...style.Attr) *CalendarElement {
	return renderCalendar(headless.Calendar(date, label), true, attrs...)
}

func renderRangeCalendar(rc *headless.RangeCalendarParts, framed bool, attrs ...style.Attr) *RangeCalendarElement {
	tokens := CurrentTokens()
	grid := rc.Root
	preferredW := func() float32 {
		n := float32(rc.MonthCount())
		w := n*calendarGridW + (n-1)*calendarMonthGap
		if framed {
			w += calendarCardChrome
		}
		return w
	}
	if framed {
		grid.BaseStyle(calendarCardFace).Style(style.Dynamic(func() style.Attr {
			t := tokens()
			return style.Of(style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground), t.Shadows.RestingAttr())
		}))
	} else {
		grid.BaseStyle(calendarBareFace)
	}
	grid.Style(style.Width(preferredW))

	grid.Style(attrs...).Children(func() {
		calHeaderBar(rc.Title, rc.Previous, rc.Today, rc.Next, tokens)
		ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Gap(calendarMonthGap)).Children(func() {
			for idx := range headless.MaxCalendarMonths {
				ui.Show(func() bool { return rc.MonthCount() > idx }, func() {
					renderMonthGrid(rc.Month(idx), func() bool { return rc.MonthCount() > 1 }, tokens,
						style.Grow(1), style.Basis(calendarGridW), style.Shrink(1), style.MinWidth(0), style.MaxWidth(calendarGridW),
					)
				})
			}
		})
	})

	return &RangeCalendarElement{Element: grid, parts: rc}
}

// RangeCalendar renders a uiarc multi-month range calendar with circular endpoints and pill range bands.
func RangeCalendar(period *ui.Signal[ui.DateRange], label string, attrs ...style.Attr) *RangeCalendarElement {
	return renderRangeCalendar(headless.RangeCalendar(period, label), true, attrs...)
}

func datePopupFooter(tokens func() Tokens, leftSlot func(), canClear func() bool, onClear, onToday func()) {
	ui.Row().BaseStyle(
		choiceRow, style.Justify(style.SpaceBetween), style.Gap(8),
		style.BorderWidth(1, 0, 0, 0), style.Padding(10, 2, 0, 2), style.MarginTop(4),
	).Style(style.BorderColor(func() style.Color { return tokens().BorderSubtle })).Children(func() {
		if leftSlot != nil {
			leftSlot()
		} else {
			ui.Spacer()
		}
		ui.Row().BaseStyle(choiceRow, style.Gap(4)).Children(func() {
			if onClear != nil {
				Button("Clear", ButtonOptions{Variant: Ghost, Size: Small}).
					Style(style.MinHeight(28), style.Padding(0, 10), style.FontSize(TypeScale.XS)).
					Disabled(func() bool { return !canClear() }).
					OnClick(onClear)
			}
			if onToday != nil {
				Button("Today", ButtonOptions{Variant: Ghost, Size: Small}).
					Style(style.MinHeight(28), style.Padding(0, 10), style.FontSize(TypeScale.XS)).
					OnClick(onToday)
			}
		})
	})
}

func buildDateTrigger(p headless.PickerPopup, isEmpty func() bool, tokens func() Tokens, attrs ...style.Attr) {
	fieldInvalid := peekFieldInvalid()
	trigger := p.Trigger.
		BaseStyle(selectTriggerFace, style.Gap(9)).
		Style(style.Dynamic(func() style.Attr {
			return selectTriggerColors(tokens(), p.Open(), fieldInvalid != nil && fieldInvalid())
		}))
	trigger.Style(attrs...)
	trigger.Children(func() {
		ui.Icon(lucide.Calendar()).BaseStyle(style.Size(15), style.NoShrink(true)).
			Style(style.TextColor(func() style.Color {
				t := tokens()
				if p.Open() {
					return t.Foreground
				}
				return t.TextMuted
			})).AccessHidden(true)
		ui.Text(p.Summary).BaseStyle(style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.FontFeatures("tnum")).
			Style(style.TextColor(func() style.Color {
				t := tokens()
				if isEmpty != nil && isEmpty() {
					return t.TextMuted
				}
				return t.Foreground
			}))
		rotatingChevron(p.Open, tokens)
	})
}

// DatePicker renders a popover date trigger opening a SurfaceRaised spring calendar popover with footer.
func DatePicker(date *ui.Signal[time.Time], label string, attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	picker := headless.DatePicker(date, label)
	buildDateTrigger(picker.PickerPopup, func() bool { return date.Get().IsZero() }, tokens, attrs...)
	picker.Attach(func(panel ui.Element) {
		panel.BaseStyle(popoverPanelFace, style.Padding(16), style.Gap(8)).
			Style(style.Dynamic(func() style.Attr { return pickerPanelColors(tokens()) }))
		renderCalendar(picker.Calendar(), false)
		datePopupFooter(tokens, nil, func() bool { return !date.Get().IsZero() }, picker.Clear, picker.Today)
	})
	return picker.Trigger
}

// DateRangePicker renders a date-range trigger opening a SurfaceRaised two-month range calendar with quick presets.
func DateRangePicker(period *ui.Signal[ui.DateRange], label string, attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	window := ui.Current()
	picker := headless.DateRangePicker(period, label)
	buildDateTrigger(picker.PickerPopup, func() bool { return period.Get().IsZero() }, tokens, attrs...)
	picker.Attach(func(panel ui.Element) {
		panel.BaseStyle(popoverPanelFace, style.Padding(16), style.Gap(10)).
			Style(style.Dynamic(func() style.Attr { return pickerPanelColors(tokens()) }))
		ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Gap(14), style.Align(style.Start)).Children(func() {
			// Quick range presets rail.
			ui.Column().BaseStyle(style.Gap(2), style.Padding(0, 12, 0, 0), style.BorderWidth(0, 1, 0, 0), style.NoShrink(true)).
				Style(style.BorderColor(func() style.Color { return tokens().BorderSubtle })).
				Children(func() {
					now := window.Now()
					y, m, d := now.Date()
					todayMid := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
					presets := []struct {
						name string
						rng  ui.DateRange
					}{
						{"Last 7 days", ui.DateRange{Start: todayMid.AddDate(0, 0, -6), End: todayMid}},
						{"Last 30 days", ui.DateRange{Start: todayMid.AddDate(0, 0, -29), End: todayMid}},
						{"This month", ui.DateRange{Start: time.Date(y, m, 1, 0, 0, 0, 0, time.Local), End: todayMid}},
					}
					for _, p := range presets {
						preset := p
						headless.Button(preset.name).
							BaseStyle(
								choiceRow, style.Height(32), style.Padding(0, 10), style.Radius(10),
								style.FontSize(TypeScale.XS), style.FontWeight(TypeScale.BodyWeight),
								style.Cursor(style.CursorPointer), inputMotion,
							).
							Style(style.Dynamic(func() style.Attr { return buttonFaceFor(Ghost, tokens()) })).
							OnClick(func() {
								picker.Choose(preset.rng)
							}).
							Children(func() { ui.Text(preset.name).BaseStyle(style.NoWrap(true)) })
					}
				})

			cal := picker.Calendar()
			cal.Months(2)
			renderRangeCalendar(cal, false)
		})
		datePopupFooter(tokens,
			func() {
				ui.Text(func() string {
					days := picker.Days()
					if days == 0 {
						return "Select start and end"
					}

					if days == 1 {
						return "1 day"
					}
					return fmt.Sprintf("%d days", days)
				}).BaseStyle(style.FontSize(TypeScale.XS), style.FontFeatures("tnum")).
					Style(style.TextColor(func() style.Color { return tokens().TextMuted }))
			},
			func() bool { return !period.Get().IsZero() },
			picker.Clear, nil)
	})
	return picker.Trigger
}

// TimePicker styles MyGo's localized time segments with neutral Foreground focus instead of purple.
func TimePicker(clock *ui.Signal[time.Time], label string, attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	fieldInvalid := peekFieldInvalid()
	timeTheme := ui.NewMemo(func() *ui.Theme {
		t := tokens()
		th := t.Theme()
		th.Accent = t.Foreground
		th.AccentText = t.Background
		th.Border = t.BorderStrong
		return th
	})
	var inner ui.Element
	wrapper := ui.Themed(timeTheme.Get).BaseStyle(style.Background(style.Transparent), style.Padding(0), style.AlignSelf(style.Start)).Children(func() {
		inner = headless.TimePicker(clock, label).Input.BaseStyle(
			choiceRow, style.AlignSelf(style.Start),
			style.MinHeight(ControlHeights.Medium), style.Padding(0, 12),
			style.Radius(Radii.Control), style.BorderWidth(1),
			style.FontSize(TypeScale.SM), style.FontFeatures("tnum"),
			inputMotion,
		).Style(style.Dynamic(func() style.Attr {
			t := tokens()
			invalid := fieldInvalid != nil && fieldInvalid()
			return inputBorderedStyle(t, t.BorderStrong, true, invalid)
		}))
		inner.Style(attrs...)
	})
	return wrapper
}

func paintCheckerboard(p *ui.Painter, r ui.Rect, cell float32, dark bool) {
	a, b := style.RGB(255, 255, 255), style.RGB(216, 216, 220)
	if dark {
		a, b = style.Oklch(.30, 0, 0), style.Oklch(.42, 0, 0)
	}
	p.Fill(r, a, 0)
	for y, row := r.Y, 0; y < r.Y+r.H; y, row = y+cell, row+1 {
		for x, col := r.X, 0; x < r.X+r.W; x, col = x+cell, col+1 {
			if (row+col)%2 == 0 {
				p.Fill(ui.Rect{X: x, Y: y, W: min(cell, r.X+r.W-x), H: min(cell, r.Y+r.H-y)}, b, 0)
			}
		}
	}
}

func paintCircularThumb(p *ui.Painter, cx, cy, diam float32, fill style.Color) {
	k := ui.Rect{X: cx - diam/2, Y: cy - diam/2, W: diam, H: diam}
	p.Shadow(k, diam/2, 0, 2, 6, 0, style.RGB(0, 0, 0).Alpha(.28))
	p.Fill(k, fill, diam/2)
	p.Border(k, style.RGB(255, 255, 255), 2.5, diam/2)
	p.Border(ui.Rect{X: k.X - 0.5, Y: k.Y - 0.5, W: k.W + 1, H: k.H + 1}, style.RGB(0, 0, 0).Alpha(.14), 1, (diam+1)/2)
}

var colorSwatches = [...]struct {
	name  string
	color string
}{
	{"Red", "#ef4444"}, {"Orange", "#f97316"}, {"Amber", "#eab308"}, {"Green", "#22c55e"},
	{"Teal", "#14b8a6"}, {"Blue", "#3b82f6"}, {"Indigo", "#6366f1"}, {"Violet", "#7747ff"},
	{"Rose", "#ec4899"}, {"Brown", "#92400e"}, {"Slate", "#71717a"}, {"Black", "#18181b"},
}

func swatchRimColor(t Tokens) style.Color {
	return t.Foreground.Alpha(.15)
}

func renderColorChip(color *ui.Signal[style.Color], size float32, tokens func() Tokens) ui.Element {
	chip := ui.Box().BaseStyle(style.Size(size), style.Radius(Radii.Pill), style.Overflow(style.Clip), style.NoShrink(true)).
		Draw(func(p *ui.Painter, r ui.Rect) {
			t := TokensOf(p.Theme())
			p.Clip(r, r.H/2, func() {
				paintCheckerboard(p, r, 5, t.Dark)
				p.Fill(r, color.Peek(), 0)
			})
			p.Border(r, swatchRimColor(t), 1, r.H/2)
		})
	ui.Effect(func() {
		color.Get()
		tokens()
		chip.Repaint()
	})
	return chip
}

const colorThumbDiameter float32 = 20

func renderChannelSlider(channel headless.ColorChannel, track func(*ui.Painter, ui.Rect, Tokens), tokens func() Tokens) {
	el := channel.Element.BaseStyle(style.Height(20), style.MinWidth(80), style.NoShrink(true), style.Cursor(style.CursorPointer))
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		t := TokensOf(p.Theme())
		bar := ui.Rect{X: r.X, Y: r.Y + (r.H-14)/2, W: r.W, H: 14}
		p.Clip(bar, bar.H/2, func() { track(p, bar, t) })
		p.Border(bar, swatchRimColor(t), 1, bar.H/2)
		v := ui.Untrack(channel.Fraction)
		cx := r.X + colorThumbDiameter/2 + (r.W-colorThumbDiameter)*float32(v)
		paintCircularThumb(p, cx, r.Y+r.H/2, colorThumbDiameter, style.RGB(255, 255, 255))
	})
	ui.Effect(func() {
		channel.Fraction()
		tokens()
		el.Repaint()
	})
}

func buildColorPickerPanel(color *ui.Signal[style.Color], label string, framed bool, tokens func() Tokens, attrs ...style.Attr) ui.Element {

	picker := headless.ColorPicker(color, label)
	panel := picker.Root
	if framed {
		panel.BaseStyle(colorPickerPanelFace).Style(style.Dynamic(func() style.Attr {
			t := tokens()
			return style.Of(style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground), t.Shadows.RestingAttr())
		}))
	} else {
		panel.BaseStyle(style.NoShrink(true), style.Width(264), style.Gap(12))
	}
	panel.Style(attrs...)

	panel.Children(func() {
		// 2D Saturation / Brightness area.
		sq := picker.Area().BaseStyle(style.Height(156), style.Radius(16), style.NoShrink(true), style.Cursor(style.CursorCrosshair))
		sq.Draw(func(p *ui.Painter, r ui.Rect) {
			t := TokensOf(p.Theme())
			x := ui.Untrack(picker.HSVA)
			pureHue := headless.HSVA{H: x.H, S: 1, V: 1, A: 1}.Color()
			p.FillGradient(r, ui.LinearGradient{From: style.RGB(255, 255, 255), To: pureHue, Angle: 90}, 16)
			p.FillGradient(r, ui.LinearGradient{From: style.RGBA(0, 0, 0, 0), To: style.RGB(0, 0, 0), Angle: 180}, 16)
			p.Border(r, swatchRimColor(t), 1, 16)
			cx, cy := r.X+r.W*float32(x.S), r.Y+r.H*float32(1-x.V)
			x.A = 1
			opaque := x.Color()
			paintCircularThumb(p, cx, cy, 18, opaque)
		})
		ui.Effect(func() {
			picker.HSVA()
			sq.Repaint()
		})

		// Circular-thumb Hue & Opacity pill sliders.
		hueStops := [...]style.Color{
			style.RGB(255, 0, 0), style.RGB(255, 255, 0), style.RGB(0, 255, 0),
			style.RGB(0, 255, 255), style.RGB(0, 0, 255), style.RGB(255, 0, 255), style.RGB(255, 0, 0),
		}

		renderChannelSlider(picker.Hue(colorThumbDiameter), func(p *ui.Painter, r ui.Rect, _ Tokens) {
			w := r.W / 6
			for i := range 6 {
				p.FillGradient(ui.Rect{X: r.X + w*float32(i), Y: r.Y, W: w + .5, H: r.H},
					ui.LinearGradient{From: hueStops[i], To: hueStops[i+1], Angle: 90}, 0)
			}
		}, tokens)

		renderChannelSlider(picker.Opacity(colorThumbDiameter), func(p *ui.Painter, r ui.Rect, t Tokens) {
			x := ui.Untrack(picker.HSVA)
			x.A = 1
			opaque := x.Color()
			paintCheckerboard(p, r, 5, t.Dark)
			p.FillGradient(r, ui.LinearGradient{From: opaque.Alpha(0), To: opaque, Angle: 90}, 0)
		}, tokens)

		// Unified neutral HEX input row (no purple focus ring).

		group := headless.InputGroup("")
		hexShell := group.Root.BaseStyle(
			choiceRow, style.Height(38), style.Padding(0, 10, 0, 6), style.Gap(8),
			style.Radius(14), style.BorderWidth(1), inputMotion,
		).Style(style.Dynamic(func() style.Attr {
			t := tokens()
			return style.Of(
				style.Background(t.SurfaceMuted), style.BorderColor(t.Border),
				style.Hover(style.BorderColor(t.BorderStrong)),
				style.FocusWithin(style.BorderColor(t.Foreground)),
			)
		}))
		hexShell.Children(func() {
			renderColorChip(color, 24, tokens)
			ui.Text("HEX").BaseStyle(style.FontSize(11), style.FontWeight(TypeScale.LabelWeight), style.NoShrink(true)).
				Style(style.TextColor(func() style.Color { return tokens().TextMuted }))
			group.Editor(picker.HexInput()).
				BaseStyle(shellEditorFace, style.FontSize(TypeScale.XS), style.FontFeatures("tnum")).
				Style(style.Dynamic(func() style.Attr {
					t := tokens()
					return style.Of(style.TextColor(t.Foreground), style.PlaceholderColor(t.TextMuted))
				}))
		})

		// Circular swatches (2 rows of 6).
		for row := range 2 {
			ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Justify(style.SpaceBetween), style.Gap(6)).Children(func() {
				for i := row * 6; i < row*6+6; i++ {
					sw := colorSwatches[i]
					v := style.Hex(sw.color)
					picker.Swatch(sw.name, v).Tooltip(sw.name).
						BaseStyle(
							choiceRow, style.Justify(style.Center),
							style.Size(28), style.Radius(Radii.Pill), style.BorderWidth(2),
							style.Cursor(style.CursorPointer), style.Pressed(style.Scale(.92)),
							choiceMotion,
						).
						Style(style.Dynamic(func() style.Attr {
							t := tokens()
							if color.Get() == v {
								return style.Of(style.BorderColor(t.Foreground), style.Background(t.Surface))
							}
							return style.Of(style.BorderColor(style.Transparent), style.Background(style.Transparent),
								style.Hover(style.BorderColor(t.BorderStrong)))
						})).
						Children(func() {
							ui.Box().BaseStyle(style.Size(20), style.Radius(Radii.Pill), style.Background(v), style.BorderWidth(1)).
								Style(style.BorderColor(func() style.Color { return swatchRimColor(tokens()) })).
								PassThrough(true).AccessHidden(true)
						})
				}
			})
		}
	})
	return panel
}

// ColorPicker renders a uiarc SV area, circular-thumb Hue/Opacity sliders, neutral HEX field, and circular swatches.
func ColorPicker(color *ui.Signal[style.Color], label string, attrs ...style.Attr) ui.Element {
	return buildColorPickerPanel(color, label, true, CurrentTokens(), attrs...)
}

// ColorWell renders a uiarc pill color trigger with circular checkerboard swatch and HEX readout.
func ColorWell(color *ui.Signal[style.Color], label string, attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()

	popup := headless.ColorWell(color, label)
	well := popup.Trigger.
		BaseStyle(colorWellTriggerFace).
		Style(style.Dynamic(func() style.Attr {
			t := tokens()
			base := style.Of(
				style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground),
				t.Shadows.RestingAttr(),
				style.Hover(style.BorderColor(t.BorderStrong), style.Background(t.SurfaceMuted)),
				style.Pressed(style.BorderColor(t.BorderStrong), style.Background(t.SurfaceMuted)),
			)
			if popup.Open() {
				base = style.Of(base, style.BorderColor(t.BorderStrong), style.Background(t.SurfaceMuted))
			}
			return base
		}))
	well.Style(attrs...)

	well.Children(func() {
		renderColorChip(color, 30, tokens)
		ui.Column().BaseStyle(style.Gap(1), style.MinWidth(0)).Children(func() {
			if label != "" {
				ui.Text(label).BaseStyle(style.FontSize(11), style.NoWrap(true)).
					Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
			}
			ui.Text(popup.Summary).BaseStyle(style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight), style.FontFeatures("tnum"), style.NoWrap(true)).
				Style(style.TextColor(func() style.Color { return tokens().Foreground }))
		})
	})

	popup.Attach(func(panel ui.Element) {
		panel.BaseStyle(popoverPanelFace, style.Padding(14)).
			Style(style.Dynamic(func() style.Attr { return pickerPanelColors(tokens()) }))
		buildColorPickerPanel(color, label, false, tokens)
	})
	return well
}

func formatColorHex(c style.Color) string { return headless.ColorHex(c) }
