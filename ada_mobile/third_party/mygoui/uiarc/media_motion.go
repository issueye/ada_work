package uiarc

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// CarouselOptions configures Carousel.
type CarouselOptions struct {
	Label      string
	Index      *ui.Signal[int]
	SlideWidth float32
	Gap        float32
	Loop       bool
	AutoPlay   time.Duration
	HideDots   bool
	HideArrows bool
	Style      []s.Attr
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Carousel renders a horizontal paged card carousel powered by beta.13 style.SnapPaged,
// circular prev/next buttons, capsule dot indicators, keyboard navigation, and optional AutoPlay.
func Carousel(slides []func(), options CarouselOptions) ui.Element {
	tokens := CurrentTokens()
	window := ui.Current()
	count := len(slides)
	active := options.Index
	if active == nil {
		active = ui.NewSignal(0)
	}
	slideW := options.SlideWidth
	if slideW <= 0 {
		slideW = 300
	}
	gap := options.Gap
	if gap <= 0 {
		gap = 14
	}
	label := options.Label
	if label == "" {
		label = "Carousel"
	}

	scrollState := ui.NewScrollState()
	slideEls := make([]ui.Element, count)
	hovered := ui.NewSignal(false)
	focused := ui.NewSignal(false)

	step := slideW + gap
	progTarget := -1
	sawScrolling := false
	settledActive := false
	settledX := float32(0)

	syncIndexFromX := func(x float32) int {
		if count <= 1 || step <= 0 {
			return 0
		}
		maxX := ui.Untrack(scrollState.MaxX)
		denom := float32(count-1) * step
		if maxX > 0 && maxX < denom {
			// Wide viewports saturate maxX before (count-1)*step; map [0, maxX] across all slides.
			denom = maxX
		}
		if denom <= 0 {
			return 0
		}
		return clampInt(int(math.Round(float64(x/denom)*float64(count-1))), 0, count-1)
	}

	goTo := func(idx int, animated bool) {
		if count == 0 {
			return
		}
		if options.Loop {
			idx = ((idx % count) + count) % count
		} else {
			idx = clampInt(idx, 0, count-1)
		}
		active.Set(idx)
		prevX := ui.Untrack(scrollState.X)
		maxX := ui.Untrack(scrollState.MaxX)
		wantX := float32(idx) * step
		if maxX > 0 && wantX > maxX {
			wantX = maxX
		}
		if maxX == 0 || math.Abs(float64(prevX-wantX)) > 2 {
			progTarget = idx
			sawScrolling = false
		}
		settledX = wantX
		settledActive = true
		if el := slideEls[idx]; el.Valid() {
			var anim *ui.Animation
			if animated && !window.Preferences().ReduceMotion {
				a := defaults.Spring.Smooth
				anim = &a
			}
			el.ScrollIntoView(ui.ScrollIntoViewOptions{
				Align:            s.Start,
				NearestContainer: true,
				Animation:        anim,
			})
		}
	}

	// Keep active index synced when the user scrolls manually via trackpad/wheel/touch.
	ui.Watch(scrollState.Scrolling, func(scrolling, _ bool) {
		if progTarget < 0 {
			return
		}
		if scrolling {
			sawScrolling = true
			return
		}
		if sawScrolling {
			progTarget = -1
			settledX = ui.Untrack(scrollState.X)
			settledActive = true
		}
	})
	ui.Watch(scrollState.X, func(x, _ float32) {
		if count == 0 || step <= 0 {
			return
		}
		if progTarget >= 0 {
			if !ui.Untrack(scrollState.Scrolling) && !sawScrolling {
				progTarget = -1
				settledX = x
				settledActive = true
			}
			return
		}
		if settledActive {
			if math.Abs(float64(x-settledX)) <= 1 {
				return
			}
			settledActive = false
		}
		idx := syncIndexFromX(x)
		if idx != active.Peek() {
			active.Set(idx)
		}
	})

	// Optional AutoPlay timer, paused on hover, focus, or ReduceMotion.
	if options.AutoPlay > 0 && count > 1 {
		var cancelTimer func()
		var scheduleNext func()
		scheduleNext = func() {
			startManagedTimer(window, &cancelTimer, options.AutoPlay, func() {
				if !window.Preferences().ReduceMotion && !hovered.Peek() && !focused.Peek() {
					next := (active.Peek() + 1) % count
					goTo(next, true)
				}
				scheduleNext()
			})
		}
		ui.OnCleanup(func() { stopManagedTimer(&cancelTimer) })
		ui.Effect(func() {
			if window.Preferences().ReduceMotion {
				stopManagedTimer(&cancelTimer)
			} else if cancelTimer == nil {
				scheduleNext()
			}
		})
	}

	root := ui.Column().Role(ui.RoleRegion).Label(label).
		BaseStyle(s.Width(s.Fill), s.MinWidth(0), s.Gap(12)).
		Style(options.Style...).
		Focusable().
		OnHover(func(in bool) { hovered.Set(in) }).
		OnFocus(func(in bool) { focused.Set(in) }).
		OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 || count < 2 {
				return false
			}
			cur := active.Peek()
			switch k.Key {
			case ui.KeyLeft:
				if options.Loop || cur > 0 {
					goTo(cur-1, true)
					return true
				}
			case ui.KeyRight:
				if options.Loop || cur < count-1 {
					goTo(cur+1, true)
					return true
				}
			case ui.KeyHome:
				goTo(0, true)
				return true
			case ui.KeyEnd:
				goTo(count-1, true)
				return true
			}
			return false
		})

	return root.Children(func() {
		// The carousel inherits its backdrop from the host.
		ScrollArea(ScrollAreaOptions{
			Orientation:    ScrollHorizontal,
			FadeEdges:      true,
			FadeSize:       36,
			HideScrollbars: true,
			State:          scrollState,
			Style:          []s.Attr{s.Width(s.Fill), s.MinWidth(0)},
		}, func() {
			ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Stretch), s.Gap(gap), s.Padding(4, 2)).Children(func() {
				for i, slideFn := range slides {
					box := ui.Box().BaseStyle(
						s.Width(slideW), s.NoShrink(true), s.SnapAlign(s.Start),
					)
					if slideFn != nil {
						box.Children(slideFn)
					}
					slideEls[i] = box
				}
			})
		}).ScrollSnap(s.SnapPaged)

		if count > 1 && (!options.HideDots || !options.HideArrows) {
			ui.Row().BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
				s.Width(s.Fill), s.Gap(12),
			).Children(func() {
				if !options.HideDots {
					ui.Row().Role(ui.RoleTabList).Label(label+" slides").
						BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).
						Children(func() {
							for i := range count {
								idx := i
								isCur := func() bool { return active.Get() == idx }
								headless.Button(fmt.Sprintf("Slide %d of %d", idx+1, count)).Role(ui.RoleTab).
									Selected(isCur).
									BaseStyle(
										s.Height(6), s.Radius(Radii.Pill), s.Cursor(s.CursorPointer),
										ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Width: true, Colors: true}),
									).
									Style(s.Dynamic(func() s.Attr {
										t := tokens()
										if isCur() {
											return s.Of(s.Width(22), s.Background(t.Foreground))
										}
										return s.Of(s.Width(6), s.Background(t.BorderStrong), s.Hover(s.Background(t.TextMuted)))
									})).
									OnClick(func() { goTo(idx, true) })
							}
						})
				} else {
					ui.Spacer()
				}

				if !options.HideArrows {
					ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).Children(func() {
						prevBtn := Button("", ButtonOptions{
							Variant: Secondary,
							Size:    Small,
							Override: Override{
								Style: []s.Attr{s.Size(32), s.MinHeight(32), s.Padding(0), s.Radius(Radii.Pill)},
								Content: Slot{
									Render: func() ui.Element {
										return ui.Icon(lucide.ChevronLeft()).BaseStyle(s.Size(16)).AccessHidden(true)
									},
								},
							},
						}).Label("Previous slide").OnClick(func() { goTo(active.Peek()-1, true) })
						if !options.Loop {
							prevBtn.Disabled(func() bool { return active.Get() <= 0 })
						}

						nextBtn := Button("", ButtonOptions{
							Variant: Secondary,
							Size:    Small,
							Override: Override{
								Style: []s.Attr{s.Size(32), s.MinHeight(32), s.Padding(0), s.Radius(Radii.Pill)},
								Content: Slot{
									Render: func() ui.Element {
										return ui.Icon(lucide.ChevronRight()).BaseStyle(s.Size(16)).AccessHidden(true)
									},
								},
							},
						}).Label("Next slide").OnClick(func() { goTo(active.Peek()+1, true) })
						if !options.Loop {
							nextBtn.Disabled(func() bool { return active.Get() >= count-1 })
						}
					})
				}
			})
		}
	})
}

// ImageCompareOptions configures ImageCompare.
type ImageCompareOptions struct {
	Label       string
	Position    *ui.Signal[float64] // 0..100, default 50
	BeforeLabel string
	AfterLabel  string
	HideLabels  bool
	Height      float32
	Vertical    bool
	Style       []s.Attr
}

func clampFloat64(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ImageCompare renders two layered elements clipped along an interactive split divider,
// supporting pointer dragging, click-to-seek, double-click center reset, and arrow keys.
func ImageCompare(before, after func(), options ImageCompareOptions) ui.Element {
	tokens := CurrentTokens()
	pos := options.Position
	if pos == nil {
		pos = ui.NewSignal(50.0)
	}
	height := options.Height
	if height <= 0 {
		height = 240
	}
	beforeLabel := options.BeforeLabel
	if beforeLabel == "" {
		beforeLabel = "Before"
	}
	afterLabel := options.AfterLabel
	if afterLabel == "" {
		afterLabel = "After"
	}
	label := options.Label
	if label == "" {
		label = "Before and after comparison"
	}

	cursor := s.CursorResizeEW
	if options.Vertical {
		cursor = s.CursorResizeNS
	}

	var frame ui.Element
	dragging := false
	setFromPoint := func(win ui.Point) {
		b := frame.Bounds()
		if options.Vertical {
			if b.H > 0 {
				pos.Set(clampFloat64(float64((win.Y-b.Y)/b.H)*100, 0, 100))
			}
			return
		}
		if b.W > 0 {
			pos.Set(clampFloat64(float64((win.X-b.X)/b.W)*100, 0, 100))
		}
	}
	onDragPointer := func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			dragging = true
			setFromPoint(ev.Window)
			if ev.Clicks == 2 {
				pos.Set(50)
			}
		case ui.PointerMove:
			if dragging {
				setFromPoint(ev.Window)
			}
		case ui.PointerRelease, ui.PointerCancel:
			dragging = false
		}
	}

	frame = ui.Box().
		BaseStyle(
			s.Width(s.Fill), s.Height(height), s.Radius(Radii.Panel), s.BorderWidth(1),
			s.Overflow(s.Clip), s.Cursor(cursor), s.NoShrink(true),
		).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			return s.Of(s.Background(t.SurfaceMuted), s.BorderColor(t.Border), t.Shadows.RestingAttr())
		})).
		Style(options.Style...)

	frame.OnPointer(onDragPointer)

	return frame.Children(func() {
		// Base After layer
		ui.Box().BaseStyle(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			if after != nil {
				after()
			}
		})

		// Clipped Before layer using beta.13 style.ClipInset
		ui.Box().BaseStyle(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Fill), s.Height(s.Fill)).
			Hidden(func() bool { return clampFloat64(pos.Get(), 0, 100) <= 0 }).
			Style(s.ClipInset(func() s.Inset {
				p := clampFloat64(pos.Get(), 0, 100)
				if p <= 0 {
					p = 0.01
				}
				if options.Vertical {
					return s.Inset{Bottom: float32(100 - p), Percent: true}
				}
				return s.Inset{Right: float32(100 - p), Percent: true}
			})).
			Children(func() {
				if before != nil {
					before()
				}
			})

		// Optional corner labels
		if !options.HideLabels {
			chipFace := s.Of(
				s.Position(s.Absolute), s.Padding(4, 10), s.Radius(Radii.Pill), s.BorderWidth(1),
				s.FontSize(11), s.FontWeight(TypeScale.LabelWeight),
			)
			ui.Box().BaseStyle(chipFace, s.Top(12), s.Left(12)).
				Style(s.Dynamic(func() s.Attr {
					t := tokens()
					op := float32(1)
					if clampFloat64(pos.Get(), 0, 100) < 18 {
						op = 0.25
					}
					return s.Of(s.Background(t.SurfaceRaised.Alpha(.9)), s.BorderColor(t.Border), s.TextColor(t.Foreground), s.Opacity(op))
				})).PassThrough(true).Children(func() {
				ui.Text(beforeLabel).BaseStyle(s.NoWrap(true))
			})

			afterPos := s.Of(s.Top(12), s.Right(12))
			if options.Vertical {
				afterPos = s.Of(s.Bottom(12), s.Right(12))
			}
			ui.Box().BaseStyle(chipFace, afterPos).
				Style(s.Dynamic(func() s.Attr {
					t := tokens()
					op := float32(1)
					if clampFloat64(pos.Get(), 0, 100) > 82 {
						op = 0.25
					}
					return s.Of(s.Background(t.SurfaceRaised.Alpha(.9)), s.BorderColor(t.Border), s.TextColor(t.Foreground), s.Opacity(op))
				})).PassThrough(true).Children(func() {
				ui.Text(afterLabel).BaseStyle(s.NoWrap(true))
			})
		}

		// Divider line
		dividerShadow := s.Shadow(s.BoxShadow{Spread: 0.75, Blur: 3, Color: neutrals[11].Alpha(.26)})
		if options.Vertical {
			ui.Box().BaseStyle(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Height(2), s.Margin(-1, 0, 0, 0), dividerShadow).
				Style(s.Dynamic(func() s.Attr {
					return s.Of(s.Top(s.Percent(float32(clampFloat64(pos.Get(), 0, 100)))), s.Background(neutrals[0].Alpha(.92)))
				})).PassThrough(true).AccessHidden(true)
		} else {
			ui.Box().BaseStyle(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Width(2), s.Margin(0, 0, 0, -1), dividerShadow).
				Style(s.Dynamic(func() s.Attr {
					return s.Of(s.Left(s.Percent(float32(clampFloat64(pos.Get(), 0, 100)))), s.Background(neutrals[0].Alpha(.92)))
				})).PassThrough(true).AccessHidden(true)
		}

		// Centered circular handle (keyboard focusable slider, shares pointer drag/double-click with frame)
		handle := headless.Button(label).Role(ui.RoleSlider).
			Range(0, 100, pos.Get).
			BaseStyle(
				s.Position(s.Absolute), s.Size(36), s.Margin(-18, 0, 0, -18),
				s.Radius(Radii.Pill), s.BorderWidth(1),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(cursor),
			).
			Style(s.Dynamic(func() s.Attr {
				t := tokens()
				p := float32(clampFloat64(pos.Get(), 0, 100))
				posAttr := s.Of(s.Left(s.Percent(p)), s.Top(s.Percent(50)))
				if options.Vertical {
					posAttr = s.Of(s.Top(s.Percent(p)), s.Left(s.Percent(50)))
				}
				return s.Of(posAttr, s.Background(t.SurfaceRaised), s.BorderColor(t.BorderStrong), s.TextColor(t.Foreground), t.Shadows.RaisedAttr())
			})).
			OnPointer(onDragPointer).
			OnKey(func(k ui.KeyEvent) bool {
				step := 1.0
				if k.Mods&ui.Shift != 0 {
					step = 10.0
				}
				cur := pos.Peek()
				switch k.Key {
				case ui.KeyLeft, ui.KeyUp:
					pos.Set(clampFloat64(cur-step, 0, 100))
					return true
				case ui.KeyRight, ui.KeyDown:
					pos.Set(clampFloat64(cur+step, 0, 100))
					return true
				case ui.KeyHome:
					pos.Set(0)
					return true
				case ui.KeyEnd:
					pos.Set(100)
					return true
				}
				return false
			})

		handle.Children(func() {
			icon := lucide.ChevronsLeftRight()
			if options.Vertical {
				icon = lucide.ChevronsUpDown()
			}
			ui.Icon(icon).BaseStyle(s.Size(16)).AccessHidden(true)
		})
	})
}

// ExpandableCardOptions configures ExpandableCard.
type ExpandableCardOptions struct {
	Description string
	Open        *ui.Signal[bool]
	DefaultOpen bool
	Leading     func()
	Footer      func()
	Style       []s.Attr
}

// ExpandableCard renders a surface card whose details expand smoothly in place
// with rotatingChevron and a spring Collapse/Opacity transition respecting ReduceMotion.
func ExpandableCard(title string, options ExpandableCardOptions, content func()) ui.Element {
	tokens := CurrentTokens()
	open := options.Open
	if open == nil {
		open = ui.NewSignal(options.DefaultOpen)
	}

	var trigger ui.Element
	card := ui.Column().BaseStyle(
		s.Width(s.Fill), s.Radius(Radii.Panel), s.BorderWidth(1), s.Overflow(s.Clip), s.NoShrink(true),
		ui.Animate(&ui.Transition{Animation: defaults.Spring.Smooth, Colors: true, Shadow: true}),
	).Style(s.Dynamic(func() s.Attr {
		t := tokens()
		if open.Get() {
			return s.Of(s.Background(t.Surface), s.BorderColor(t.BorderStrong), s.TextColor(t.Foreground), t.Shadows.RaisedAttr())
		}
		return s.Of(s.Background(t.Surface), s.BorderColor(t.Border), s.TextColor(t.Foreground), t.Shadows.RestingAttr())
	})).Style(options.Style...).OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 && open.Peek() {
			open.Set(false)
			if trigger.Valid() {
				trigger.Focus()
			}
			return true
		}
		return false
	})

	return card.Children(func() {
		trigger = headless.Button(title).Role(ui.RoleButton).Expanded(open.Get).
			BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
				s.Width(s.Fill), s.Padding(16, 18), s.Gap(12), s.Cursor(s.CursorPointer), inputMotion,
			).
			Style(s.Dynamic(func() s.Attr {
				t := tokens()
				return s.Of(s.Background(s.Transparent), s.Hover(s.Background(t.SurfaceMuted.Alpha(.6))))
			})).
			OnClick(func() { open.Set(!open.Peek()) }).
			Children(func() {
				ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12), s.Grow(1), s.MinWidth(0)).Children(func() {
					if options.Leading != nil {
						options.Leading()
					}
					ui.Column().BaseStyle(s.Gap(3), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Text(title).BaseStyle(s.FontSize(TypeScale.Base), s.FontWeight(TypeScale.HeadingWeight)).
							Style(s.TextColor(func() s.Color { return tokens().Foreground }))
						if options.Description != "" {
							ui.Text(options.Description).BaseStyle(s.FontSize(TypeScale.XS)).
								Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
						}
					})
				})
				rotatingChevron(open.Get, tokens)
			})

		ui.Show(open, func() {
			ui.Column().BaseStyle(
				s.Width(s.Fill), s.MinWidth(0), s.Padding(0, 18, 18, 18), s.Gap(12),
				ui.Animate(&ui.Transition{Animation: defaults.Spring.Smooth, Opacity: true, Height: true}),
				s.Enter(s.Collapse(true), s.Opacity(0)),
				s.Exit(s.Collapse(true), s.Opacity(0)),
			).Children(func() {
				Separator()
				if content != nil {
					content()
				}
				if options.Footer != nil {
					ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.End), s.Gap(8), s.Width(s.Fill)).
						Children(options.Footer)
				}
			})
		})
	})
}

// AnimatedCounterOptions configures AnimatedCounter.
type AnimatedCounterOptions struct {
	Label     string
	Prefix    string
	Suffix    string
	Decimals  int
	NoComma   bool
	Style     []s.Attr
	TextStyle []s.Attr
}

func formatGroupedFloat(v float64, decimals int, commas bool) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		v = 0
	}
	if decimals < 0 {
		decimals = 0
	}
	neg := v < 0
	if neg {
		v = -v
	}
	raw := strconv.FormatFloat(v, 'f', decimals, 64)
	if neg && strings.Trim(raw, "0.") == "" {
		neg = false
	}
	intPart, fracPart, hasDot := strings.Cut(raw, ".")
	if commas && len(intPart) > 3 {
		var b strings.Builder
		lead := len(intPart) % 3
		if lead == 0 {
			lead = 3
		}
		b.WriteString(intPart[:lead])
		for i := lead; i < len(intPart); i += 3 {
			b.WriteByte(',')
			b.WriteString(intPart[i : i+3])
		}
		intPart = b.String()
	}
	var out strings.Builder
	if neg {
		out.WriteByte('-')
	}
	out.WriteString(intPart)
	if hasDot {
		out.WriteByte('.')
		out.WriteString(fracPart)
	}
	return out.String()
}

// AnimatedCounter displays a reactive tabular-nums numeric readout that smoothly
// interpolates to each new target value (or snaps immediately under ReduceMotion).
func AnimatedCounter[Value ui.FloatValue](value Value, options AnimatedCounterOptions) ui.Element {
	tokens := CurrentTokens()
	read := readFloatValue(value)
	switch any(value).(type) {
	case func() float64, ui.Reader[float64]:
		read = headless.AnimatedNumber(read, defaults.Spring.Smooth)
	}
	formatted := func() string {
		return options.Prefix + formatGroupedFloat(read(), options.Decimals, !options.NoComma) + options.Suffix
	}

	return ui.Column().BaseStyle(s.Gap(2), s.NoShrink(true)).Style(options.Style...).Children(func() {
		if options.Label != "" {
			ui.Text(options.Label).BaseStyle(s.FontSize(TypeScale.XS)).
				Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
		}
		ui.Text(formatted).
			BaseStyle(
				s.FontSize(TypeScale.XL2), s.FontWeight(TypeScale.HeadingWeight),
				s.FontFeatures("tnum"), s.LetterSpacing(-0.5), s.NoWrap(true),
			).
			Style(s.TextColor(func() s.Color { return tokens().Foreground })).
			Style(options.TextStyle...)
	})
}

var textShimmerShader = shader.MustCompile(`package main

var Phase float
var BaseColor vec4
var HighlightColor vec4

func ColorEffect(pos vec2, color vec4) vec4 {
	if color.a <= 0.0 {
		return color
	}
	w := max(rectSize().x, 1.0)
	u := pos.x / w
	center := Phase*1.6 - 0.3
	dist := abs(u - center)
	band := 1.0 - smoothstep(0.0, 0.24, dist)
	rgb := mix(BaseColor.rgb, HighlightColor.rgb, band)
	return vec4(rgb * color.a, color.a)
}
`)

// TextShimmerOptions configures TextShimmer.
type TextShimmerOptions struct {
	Active   func() bool
	Duration time.Duration
	Style    []s.Attr
}

// TextShimmer renders an AI thinking/loading status line with a smooth GPU/CPU
// ColorEffect light sweep across the glyphs, gracefully falling back to static
// TextSecondary under ReduceMotion.
func TextShimmer[Text ui.StringValue](text Text, options TextShimmerOptions) ui.Element {
	tokens := CurrentTokens()
	window := ui.Current()
	dur := options.Duration
	if dur <= 0 {
		dur = 1800 * time.Millisecond
	}
	readText := readStringValue(text)

	isActive := func() bool {
		if options.Active == nil {
			return true
		}
		return options.Active()
	}

	loop := ui.NewAnimated(0, ui.Animation{})
	frames := []ui.Keyframe{
		{Value: 0},
		{At: max(dur, time.Millisecond), Value: 1, Ease: ui.Linear},
	}
	playing := false
	syncLoop := func(run bool) {
		if run == playing {
			return
		}
		playing = run
		if run {
			loop.Jump(0)
			loop.Play(frames, ui.KeyframeOptions{Repeat: ui.RepeatForever})
		} else {
			loop.Stop()
		}
	}
	ui.Effect(func() {
		// Depend on tokens() so static Active callbacks never register a StaticEffect.
		_ = tokens()
		syncLoop(isActive() && !window.Preferences().ReduceMotion)
	})
	ui.OnCleanup(func() { loop.Stop() })

	el := ui.Text(readText).
		BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true)).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			if !isActive() {
				return s.TextColor(t.Foreground)
			}
			if window.Preferences().ReduceMotion {
				return s.TextColor(t.TextSecondary)
			}
			return s.TextColor(neutrals[0])
		})).
		Style(options.Style...)

	ui.Effect(func() {
		t := tokens()
		active := isActive()
		reduced := window.Preferences().ReduceMotion
		if !active || reduced {
			el.Effect(nil)
			return
		}
		phase := loop.Get()
		el.Effect(textShimmerShader.Effect(shader.Options{
			Uniforms: map[string]any{
				"Phase":          phase,
				"BaseColor":      t.TextMuted,
				"HighlightColor": t.Foreground,
			},
		}))
	})

	return el
}

// TextRevealMode selects word-by-word or line-by-line staggered reveal in TextReveal.
type TextRevealMode uint8

const (
	RevealByWord TextRevealMode = iota
	RevealByLine
)

// TextRevealOptions configures TextReveal.
type TextRevealOptions struct {
	Mode      TextRevealMode
	Replay    *ui.Signal[int]
	Stagger   time.Duration
	OffsetY   float32
	Style     []s.Attr
	TextStyle []s.Attr
}

// TextReveal animates text words or lines rising into view with staggered opacity
// and Y translation via LivePose/LiveOpacity, settling immediately under ReduceMotion.
func TextReveal(text string, opts ...TextRevealOptions) ui.Element {
	var opt TextRevealOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	tokens := CurrentTokens()
	window := ui.Current()
	stagger := opt.Stagger
	if stagger <= 0 {
		if opt.Mode == RevealByLine {
			stagger = defaults.Stagger.Line
		} else {
			stagger = defaults.Stagger.Word
		}
	}
	offsetY := opt.OffsetY
	if offsetY == 0 {
		offsetY = 8
	}

	var parts []string
	if opt.Mode == RevealByLine {
		if text != "" {
			parts = strings.Split(text, "\n")
		}
	} else {
		parts = strings.Fields(text)
	}
	if len(parts) == 0 {
		return ui.Text("").BaseStyle(s.FontSize(TypeScale.LG)).Style(opt.Style...)
	}

	root := ui.Row().Role(ui.RoleGroup).Label(text).
		BaseStyle(s.Direction(s.Horizontal), s.Wrap(true), s.GapX(5), s.GapY(2), s.MinWidth(0))
	if opt.Mode == RevealByLine {
		root = ui.Column().Role(ui.RoleGroup).Label(text).
			BaseStyle(s.Gap(4), s.MinWidth(0))
	}
	root.Style(opt.Style...)

	return root.Children(func() {
		for i, chunk := range parts {
			delay := time.Duration(i) * stagger
			op := ui.NewAnimated(0, ui.Animation{})
			y := ui.NewAnimated(offsetY, ui.Animation{})
			play := func() {
				if ui.Untrack(window.Preferences).ReduceMotion {
					op.Jump(1)
					y.Jump(0)
					return
				}
				op.Jump(0)
				y.Jump(offsetY)
				op.Animate(1, ui.Animation{
					Duration:  defaults.Duration.Standard,
					Ease:      defaults.Ease.Enter,
					Delay:     delay,
					NonMotion: true,
				})
				yAnim := defaults.Spring.Smooth
				yAnim.Delay = delay
				y.Animate(0, yAnim)
			}
			if opt.Replay != nil {
				ui.Watch(opt.Replay.Get, func(_, _ int) { play() })
			} else {
				play()
			}
			ui.Watch(func() bool { return window.Preferences().ReduceMotion }, func(red, _ bool) {
				if red {
					op.Jump(1)
					y.Jump(0)
				}
			})

			ui.Text(chunk).
				BaseStyle(s.FontSize(TypeScale.LG), s.FontWeight(TypeScale.HeadingWeight)).
				Style(s.TextColor(func() s.Color { return tokens().Foreground })).
				Style(opt.TextStyle...).
				Style(ui.LiveOpacity(op), ui.LivePose(ui.AnimatedPose{Y: y}))
		}
	})
}

// TextMorphOptions configures TextMorph.
type TextMorphOptions struct {
	Animation ui.Animation
	Style     []s.Attr
	TextStyle []s.Attr
}

// TextMorph smoothly morphs shared glyphs and springs container width when its
// reactive string changes, degrading to a crisp fade under ReduceMotion.
func TextMorph(text func() string, opts ...TextMorphOptions) ui.Element {
	var opt TextMorphOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	tokens := CurrentTokens()
	anim := opt.Animation
	if anim.Duration == 0 && anim.Ease == nil && anim.Spring == (ui.SpringOptions{}) {
		anim = defaults.Spring.Morph
	}
	read := text
	if read == nil {
		read = func() string { return "" }
	}

	return headless.TextMorph(read, anim, func(label ui.Element) {
		label.Style(s.FontSize(TypeScale.Base), s.FontWeight(TypeScale.LabelWeight),
			s.TextColor(func() s.Color { return tokens().Foreground })).Style(opt.TextStyle...)
	}).Style(opt.Style...)
}

// SlotTextDirection selects vertical roll direction for SlotText.
type SlotTextDirection uint8

const (
	SlotUp SlotTextDirection = iota
	SlotDown
)

// SlotTextOptions configures SlotText.
type SlotTextOptions struct {
	Direction SlotTextDirection
	OffsetY   float32
	Style     []s.Attr
	TextStyle []s.Attr
}

// SlotText rolls changing numeric or short status labels vertically inside a
// clipped slot via LivePose/LiveOpacity, replacing immediately under ReduceMotion.
func SlotText(text func() string, opts ...SlotTextOptions) ui.Element {
	var opt SlotTextOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	tokens := CurrentTokens()
	window := ui.Current()
	read := text
	if read == nil {
		read = func() string { return "" }
	}
	offsetY := opt.OffsetY
	if offsetY <= 0 {
		offsetY = 18
	}

	curVal := ui.NewSignal(ui.Untrack(read))
	prevVal := ui.NewSignal("")
	hasPrev := ui.NewSignal(false)

	inY := ui.NewAnimated(0, ui.Animation{})
	inOp := ui.NewAnimated(1, ui.Animation{})
	outY := ui.NewAnimated(0, ui.Animation{})
	outOp := ui.NewAnimated(0, ui.Animation{})

	if text != nil {
		ui.Watch(read, func(next, _ string) {
			old := curVal.Peek()
			if next == old {
				return
			}
			curVal.Set(next)
			if window.Preferences().ReduceMotion {
				hasPrev.Set(false)
				inY.Jump(0)
				inOp.Jump(1)
				outY.Jump(0)
				outOp.Jump(0)
				return
			}
			prevVal.Set(old)
			hasPrev.Set(true)
			dir := float32(1)
			if opt.Direction == SlotDown {
				dir = -1
			}
			inY.Jump(dir * offsetY)
			inY.Animate(0, defaults.Spring.Snappy)
			inOp.Jump(0)
			inOp.Animate(1, ui.Animation{Duration: defaults.Duration.Fast, Ease: defaults.Ease.Enter, NonMotion: true})

			outY.Jump(0)
			outY.Animate(-dir*offsetY, defaults.Spring.Snappy)
			outOp.Jump(1)
			outOp.Animate(0, ui.Animation{Duration: defaults.Duration.Fast, Ease: defaults.Ease.Exit, NonMotion: true})
		})
	}

	baseText := s.Of(s.FontSize(TypeScale.Base), s.FontWeight(TypeScale.LabelWeight), s.FontFeatures("tnum"), s.NoWrap(true))

	return ui.ZStack().
		BaseStyle(
			s.Direction(s.Stacked), s.Align(s.Start), s.Justify(s.Start), s.Width(s.Fit), s.Overflow(s.Clip), s.NoShrink(true),
			ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Width: true}),
		).
		Style(opt.Style...).
		Children(func() {
			ui.Text(curVal).
				BaseStyle(baseText).
				Style(s.TextColor(func() s.Color { return tokens().Foreground })).
				Style(opt.TextStyle...).
				Style(ui.LivePose(ui.AnimatedPose{Y: inY}), ui.LiveOpacity(inOp))

			ui.Show(func() bool { return hasPrev.Get() && outOp.Get() > 0 }, func() {
				ui.Text(prevVal).
					BaseStyle(baseText).
					Style(s.TextColor(func() s.Color { return tokens().Foreground })).
					Style(opt.TextStyle...).
					Style(ui.LivePose(ui.AnimatedPose{Y: outY}), ui.LiveOpacity(outOp)).
					PassThrough(true).AccessHidden(true)
			})
		})
}
