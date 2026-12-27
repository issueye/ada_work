package uiarc

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// NumberOptions describes a bounded control. Step must be positive for
// editors and steppers. For sliders, zero selects continuous movement.
type NumberOptions struct {
	Label          string
	Min, Max, Step float64
	Style          []s.Attr
	Prefix, Suffix string
}

// DecimalOptions keeps exact amounts in decimal notation, with the scale
// specified by Step. An empty Min or Max leaves that end unbounded.
type DecimalOptions struct {
	Label          string
	Min, Max, Step string
	Style          []s.Attr
	Prefix, Suffix string
}

type ScrubInputOptions struct {
	NumberOptions
	Handle   Slot
	Drag     ui.ScrubOptions
	RowStyle []s.Attr
	Unit     string
}

const (
	sliderThumbSize float32 = 22
	sliderThumbHalf float32 = sliderThumbSize / 2
	sliderTrackH    float32 = 6
	sliderTouchH    float32 = 28
	starOutlineSVG          = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M11.525 2.295a.53.53 0 0 1 .95 0l2.31 4.679a2.12 2.12 0 0 0 1.595 1.16l5.166.756a.53.53 0 0 1 .294.904l-3.736 3.638a2.12 2.12 0 0 0-.611 1.878l.882 5.14a.53.53 0 0 1-.771.56l-4.618-2.428a2.12 2.12 0 0 0-1.973 0L6.396 21.01a.53.53 0 0 1-.77-.56l.881-5.139a2.12 2.12 0 0 0-.611-1.879L2.16 9.795a.53.53 0 0 1 .294-.906l5.165-.755a2.12 2.12 0 0 0 1.597-1.16z"/></svg>`
	starSolidSVG            = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M11.525 2.295a.53.53 0 0 1 .95 0l2.31 4.679a2.12 2.12 0 0 0 1.595 1.16l5.166.756a.53.53 0 0 1 .294.904l-3.736 3.638a2.12 2.12 0 0 0-.611 1.878l.882 5.14a.53.53 0 0 1-.771.56l-4.618-2.428a2.12 2.12 0 0 0-1.973 0L6.396 21.01a.53.53 0 0 1-.77-.56l.881-5.139a2.12 2.12 0 0 0-.611-1.879L2.16 9.795a.53.53 0 0 1 .294-.906l5.165-.755a2.12 2.12 0 0 0 1.597-1.16z"/></svg>`
)

var (
	starOutlineIcon = ui.MustParseSVG([]byte(starOutlineSVG))
	starSolidIcon   = ui.MustParseSVG([]byte(starSolidSVG))

	numberShellFace = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true),
		s.Width(180), s.MinWidth(112), s.MinHeight(ControlHeights.Medium),
		s.Padding(4), s.Gap(2), s.Radius(Radii.Control), s.BorderWidth(1),
		s.Overflow(s.Clip),
		inputMotion,
	)

	numberStepBtnFace = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Size(34), s.Radius(Radii.Inner(Radii.Control, 5)),
		s.Cursor(s.CursorPointer), s.Pressed(s.Scale(.92)), checkMotion,
	)

	numberEditorFace = s.Of(
		s.MinWidth(16), s.Padding(0, 2), s.Height(s.Fill), s.MinHeight(28),
		s.TextAlign(s.Center), s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight),
		s.FontFeatures("tnum"), s.Overflow(s.Clip), s.Cursor(s.CursorText),
	)

	scrubShellFace = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true),
		s.Width(200), s.MinWidth(120), s.Height(ControlHeights.Small),
		s.Padding(0, 10, 0, 0), s.Gap(4), s.Radius(Radii.Inner(Radii.Control, 6)),
		s.BorderWidth(1), s.Overflow(s.Clip),
		inputMotion,
	)

	scrubHandleFace = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.MinWidth(30), s.Height(s.Fill), s.Padding(0, 6, 0, 10),
		s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true),
		inputMotion,
	)

	scrubEditorFace = s.Of(
		s.Grow(1), s.MinWidth(36), s.Padding(0, 2), s.Height(s.Fill),
		s.FontSize(TypeScale.SM), s.FontFeatures("tnum"), s.Overflow(s.Clip), s.Cursor(s.CursorText),
	)

	stepperShellFace = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true),
		s.Height(ControlHeights.Small), s.Radius(Radii.Inner(Radii.Control, 6)),
		s.BorderWidth(1), s.Overflow(s.Clip),
		inputMotion,
	)

	stepperCellFace = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Width(34), s.Height(s.Fill), s.Cursor(s.CursorPointer), s.Pressed(s.Scale(.92)),
		checkMotion,
	)
)

func numberField(value *ui.Signal[float64], options NumberOptions) headless.NumberFieldParts {
	step := options.Step
	if step <= 0 {
		step = 1
	}
	return headless.NumberField(value, options.Min, options.Max, step, headless.NumberFieldOptions{
		NumberInputMode: true,
	})
}

func stepButtonColors(t Tokens) s.Attr {
	return s.Of(
		s.Background(s.Transparent), s.TextColor(t.TextSecondary),
		s.Hover(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground)),
		s.Pressed(s.Background(t.Foreground.Alpha(.10)), s.TextColor(t.Foreground)),
		s.Disabled(s.Opacity(.32), s.Cursor(s.CursorDefault)),
	)
}

type numberShellParts struct {
	root                 ui.Element
	input                func() *ui.TextInputElement
	draft                func() string
	decrement, increment func() ui.Element
	invalid              func() bool
}

func buildNumberShell(label, prefix, suffix string, styleAttrs []s.Attr, parts numberShellParts) (ui.Element, *ui.TextInputElement) {
	tokens := CurrentTokens()
	fieldInvalid := peekFieldInvalid()
	var editor *ui.TextInputElement
	shell := parts.root.Group().Role(ui.RoleGroup).BaseStyle(numberShellFace).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			invalid := (parts.invalid != nil && parts.invalid()) || (fieldInvalid != nil && fieldInvalid())
			return inputBorderedStyle(t, t.BorderStrong, true, invalid)
		})).
		Style(styleAttrs...)
	shell.Children(func() {
		parts.decrement().BaseStyle(numberStepBtnFace).
			Style(s.Dynamic(func() s.Attr { return stepButtonColors(tokens()) })).
			Children(func() { ui.Icon(lucide.Minus()).BaseStyle(s.Size(14)) })

		hasAffix := prefix != "" || suffix != ""
		group := headless.InputGroup(label)
		mid := group.Root.BaseStyle(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Gap(2), s.Overflow(s.Clip),
		)
		mid.Children(func() {
			if prefix != "" {
				ui.Text(prefix).BaseStyle(s.FontSize(TypeScale.SM), s.NoShrink(true), s.NoWrap(true)).
					Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
			}

			mount := func(attrs ...s.Attr) {
				editor = group.Editor(parts.input())
				editor.BaseStyle(numberEditorFace).BaseStyle(attrs...).Style(s.Dynamic(func() s.Attr { return s.TextColor(tokens().Foreground) }))
			}
			if hasAffix {
				// Size single-line TextInputBase to the measured value width so prefix/value/suffix stay compactly centered.
				edBox := ui.Box().BaseStyle(
					s.Position(s.Relative), s.Align(s.Center), s.Justify(s.Center),
					s.Height(s.Fill), s.MinHeight(28), s.MinWidth(20), s.Shrink(1),
				)
				edBox.Children(func() {
					mount(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Padding(0, 3))
					ui.Text(parts.draft).BaseStyle(
						s.Padding(0, 3), s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight),
						s.FontFeatures("tnum"), s.NoWrap(true), s.Opacity(0),
					).AccessHidden(true)
				})
			} else {
				mount(s.Grow(1), s.Padding(0, 4))
			}
			if suffix != "" {
				ui.Text(suffix).BaseStyle(s.FontSize(TypeScale.SM), s.NoShrink(true), s.NoWrap(true)).
					Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
			}
		})

		parts.increment().BaseStyle(numberStepBtnFace).
			Style(s.Dynamic(func() s.Attr { return stepButtonColors(tokens()) })).
			Children(func() { ui.Icon(lucide.Plus()).BaseStyle(s.Size(14)) })
	})
	return shell, editor
}

func NumberInput(value *ui.Signal[float64], options NumberOptions) ui.Element {
	field := numberField(value, options)
	shell, _ := buildNumberShell(options.Label, options.Prefix, options.Suffix, options.Style, numberShellParts{
		root: field.Root, input: field.Input, draft: field.Draft, decrement: field.Decrement, increment: field.Increment,
	})
	return shell
}

type decimalLimits struct {
	scale          int
	min, max, unit *big.Int
	minF, maxF     float64
}

type decimalFault uint8

const (
	decimalFine decimalFault = iota
	decimalInvalid
	decimalTooExact
	decimalBelow
	decimalAbove
)

func parseDecimal(raw string, scale int) (*big.Int, decimalFault) {
	raw = strings.TrimSpace(raw)
	neg := strings.HasPrefix(raw, "-")
	if neg || strings.HasPrefix(raw, "+") {
		raw = raw[1:]
	}
	whole, frac, _ := strings.Cut(raw, ".")
	if whole == "" && frac == "" {
		return nil, decimalInvalid
	}
	if strings.Contains(whole, ",") {
		for i, g := range strings.Split(whole, ",") {
			if g == "" || len(g) > 3 || i > 0 && len(g) != 3 {
				return nil, decimalInvalid
			}
		}
		whole = strings.ReplaceAll(whole, ",", "")
	}
	for _, r := range whole + frac {
		if r < '0' || r > '9' {
			return nil, decimalInvalid
		}
	}
	if len(frac) > scale {
		if strings.TrimRight(frac[scale:], "0") != "" {
			return nil, decimalTooExact
		}
		frac = frac[:scale]
	}
	v, _ := new(big.Int).SetString("0"+whole+frac+strings.Repeat("0", scale-len(frac)), 10)
	if neg {
		v.Neg(v)
	}
	return v, decimalFine
}

func formatDecimal(v *big.Int, scale int) string {
	str := v.Text(10)
	sign := ""
	if v.Sign() < 0 {
		sign, str = "-", str[1:]
	}
	if scale == 0 {
		return sign + str
	}
	if len(str) <= scale {
		str = strings.Repeat("0", scale-len(str)+1) + str
	}
	return sign + str[:len(str)-scale] + "." + str[len(str)-scale:]
}

func decimalFloat(v *big.Int, scale int) float64 {
	f, _ := strconv.ParseFloat(formatDecimal(v, scale), 64)
	return f
}

func newDecimalLimits(lo, hi, step string) *decimalLimits {
	d := &decimalLimits{}
	_, frac, _ := strings.Cut(strings.TrimSpace(step), ".")
	d.scale = len(frac)
	u, f := parseDecimal(step, d.scale)
	if f != decimalFine || u.Sign() <= 0 {
		panic("mygoui: DecimalInput step " + strconv.Quote(step) + " is not a positive decimal")
	}
	d.unit = u
	bound := func(str string, inf float64) (*big.Int, float64) {
		if str == "" {
			return nil, inf
		}
		v, bf := parseDecimal(str, d.scale)
		if bf != decimalFine {
			panic("mygoui: DecimalInput bound " + strconv.Quote(str) + " exceeds step precision " + strconv.Quote(step))
		}
		return v, decimalFloat(v, d.scale)
	}
	d.min, d.minF = bound(lo, math.Inf(-1))
	d.max, d.maxF = bound(hi, math.Inf(1))
	return d
}

func (d *decimalLimits) inRange(v *big.Int) decimalFault {
	switch {
	case d.min != nil && v.Cmp(d.min) < 0:
		return decimalBelow
	case d.max != nil && v.Cmp(d.max) > 0:
		return decimalAbove
	}
	return decimalFine
}

func (d *decimalLimits) message(fault decimalFault) string {
	switch fault {
	case decimalFine:
		return ""
	case decimalTooExact:
		if d.scale == 0 {
			return "Enter a whole number"
		}
		return "Enter at most " + strconv.Itoa(d.scale) + " decimal places"
	case decimalBelow:
		return "Enter at least " + formatDecimal(d.min, d.scale)
	case decimalAbove:
		return "Enter at most " + formatDecimal(d.max, d.scale)
	}
	return "Enter a valid number"
}

func DecimalInput(value *ui.Signal[string], options DecimalOptions) ui.Element {
	d := newDecimalLimits(options.Min, options.Max, options.Step)
	display := func(raw string) string {
		if v, f := parseDecimal(raw, d.scale); f == decimalFine && strings.TrimSpace(raw) != "" {
			return formatDecimal(v, d.scale)
		}
		return raw
	}
	text := ui.NewSignal(display(value.Peek()))
	fault := ui.NewSignal(decimalFine)
	shown := value.Peek()

	set := func(v *big.Int) {
		if d.min != nil && v.Cmp(d.min) < 0 {
			v = d.min
		}
		if d.max != nil && v.Cmp(d.max) > 0 {
			v = d.max
		}
		shown = formatDecimal(v, d.scale)
		value.Set(shown)
	}
	stepDir := func(sign int) {
		v := new(big.Int)
		if cur, f := parseDecimal(value.Peek(), d.scale); f == decimalFine {
			v.Set(cur)
		}
		if sign > 0 {
			v.Add(v, d.unit)
		} else {
			v.Sub(v, d.unit)
		}
		set(v)
		text.Set(shown)
		fault.Set(decimalFine)
	}
	at := func(sign int) bool {
		v, f := parseDecimal(value.Get(), d.scale)
		if f != decimalFine {
			return false
		}
		return sign < 0 && d.min != nil && v.Cmp(d.min) <= 0 || sign > 0 && d.max != nil && v.Cmp(d.max) >= 0
	}

	root := ui.Row()
	root.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyUp:
			stepDir(1)
		case ui.KeyDown:
			stepDir(-1)
		default:
			return false
		}
		return true
	})
	button := func(label string, dir int) ui.Element {
		return ui.Box().KeepFocus().Role(ui.RoleButton).Label(label).Disabled(func() bool { return at(dir) }).OnClick(func() { stepDir(dir) })
	}
	shell, editor := buildNumberShell(options.Label, options.Prefix, options.Suffix, options.Style, numberShellParts{
		root: root, draft: text.Get,
		input: func() *ui.TextInputElement {
			editor := headless.Input(text)
			editor.Step(decimalFloat(d.unit, d.scale))
			return editor
		},
		decrement: func() ui.Element { return button("Decrease", -1) },
		increment: func() ui.Element { return button("Increase", 1) },
		invalid:   func() bool { return fault.Get() != decimalFine },
	})

	editor.Error(func() string { return d.message(fault.Get()) })
	editor.OnFocus(func(in bool) {
		if !in && fault.Peek() == decimalFine {
			text.Set(display(value.Peek()))
		}
	})
	ui.Watch(text.Get, func(raw, _ string) {
		if strings.TrimSpace(raw) == "" {
			fault.Set(decimalFine)
			return
		}
		v, f := parseDecimal(raw, d.scale)
		if f == decimalFine {
			f = d.inRange(v)
		}
		if f == decimalFine {
			if cur, cf := parseDecimal(value.Peek(), d.scale); cf != decimalFine || cur.Cmp(v) != 0 {
				set(v)
			}
		}
		fault.Set(f)
	})
	ui.Watch(value.Get, func(raw, _ string) {
		now := 0.0
		if v, f := parseDecimal(raw, d.scale); f == decimalFine {
			now = decimalFloat(v, d.scale)
		}
		editor.Range(d.minF, d.maxF, now)
		if raw != shown {
			shown = raw
			text.Set(display(raw))
		}
	})
	return shell
}

func sliderFraction(v, lo, hi float64) float32 {
	if hi <= lo || math.IsNaN(v) {
		return 0
	}
	return float32(max(0, min(1, (v-lo)/(hi-lo))))
}

func lineKey(k ui.Key, rtl bool) ui.Key {
	if rtl {
		if k == ui.KeyLeft {
			return ui.KeyRight
		}
		if k == ui.KeyRight {
			return ui.KeyLeft
		}
	}
	return k
}

func ScrubInput(value *ui.Signal[float64], options ScrubInputOptions) ui.Element {
	tokens := CurrentTokens()
	fieldInvalid := peekFieldInvalid()
	ctx := ui.Current()
	step := options.Step
	if step <= 0 {
		step = 1
	}
	field := headless.ScrubInput(value, options.Min, options.Max, step, options.Label, options.Drag)
	shell := field.Root.BaseStyle(scrubShellFace, s.Disabled(s.Opacity(.5), s.Cursor(s.CursorDefault))).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			invalid := fieldInvalid != nil && fieldInvalid()
			base := s.Of(
				s.Background(t.SurfaceMuted), s.BorderColor(s.Transparent),
				s.Hover(s.BorderColor(t.Border)),
				s.FocusWithin(s.Background(t.Surface), s.BorderColor(t.BorderStrong)),
			)
			if field.Scrubbing() {
				base = s.Of(base, s.BorderColor(t.BorderStrong))
			}
			if invalid {
				base = s.Of(base, s.BorderColor(t.Danger), s.Hover(s.BorderColor(t.Danger)), s.FocusWithin(s.BorderColor(t.Danger)))
			}
			return base
		})).
		Style(options.Style...).
		Style(options.RowStyle...)

	shell.Draw(func(p *ui.Painter, r ui.Rect) {
		frac := sliderFraction(ui.Untrack(value.Get), options.Min, options.Max)
		if frac <= 0 {
			return
		}
		t := TokensOf(p.Theme())
		alpha := float32(.06)
		if ui.Untrack(field.Scrubbing) {
			alpha = .10
		}
		inner := ui.Rect{X: r.X + 1, Y: r.Y + 1, W: max(r.W-2, 0), H: max(r.H-2, 0)}
		fillW := inner.W * frac
		fillX := inner.X
		if ui.Untrack(ctx.Direction) == ui.RightToLeft {
			fillX = inner.X + inner.W - fillW
		}
		p.Clip(inner, max(Radii.Inner(Radii.Control, 6)-1, 0), func() {
			p.Fill(ui.Rect{X: fillX, Y: inner.Y, W: fillW, H: inner.H}, t.Foreground.Alpha(alpha), 0)
		})
	})

	shell.Children(func() {
		handle := field.Handle().Element.BaseStyle(scrubHandleFace).
			Style(s.Dynamic(func() s.Attr {
				t := tokens()
				if field.Scrubbing() {
					return s.TextColor(t.Foreground)
				}
				return s.Of(s.TextColor(t.TextMuted), s.Hover(s.TextColor(t.Foreground)))
			}))
		handle.Children(func() {
			options.Handle.build(func() ui.Element {
				return ui.Icon(lucide.MoveHorizontal()).BaseStyle(s.Size(14))
			})
		})

		editor := field.Input()
		editor.BaseStyle(scrubEditorFace).
			Style(s.Dynamic(func() s.Attr { return s.TextColor(tokens().Foreground) }))
		if options.Unit != "" {
			ui.Text(options.Unit).BaseStyle(s.FontSize(TypeScale.XS), s.NoShrink(true)).
				Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
		}
	})

	ui.Effect(func() {
		value.Get()
		field.Scrubbing()
		tokens()
		ctx.Direction()
		shell.Repaint()
	})
	return shell
}

func Stepper(value *ui.Signal[float64], options NumberOptions) ui.Element {
	tokens := CurrentTokens()
	field := numberField(value, options)
	el := field.Stepper().BaseStyle(stepperShellFace).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			return s.Of(
				s.Background(t.Surface), s.BorderColor(t.BorderStrong),
				s.Hover(s.BorderColor(t.Foreground)),
				s.Focused(s.BorderColor(t.Foreground)),
				s.Disabled(s.Opacity(.5)),
			)
		}))
	namedControl(el, options.Label, options.Style)

	el.Children(func() {
		field.Decrement().BaseStyle(stepperCellFace).
			Style(s.Dynamic(func() s.Attr { return stepButtonColors(tokens()) })).
			Children(func() { ui.Icon(lucide.Minus()).BaseStyle(s.Size(14)) })

		ui.Box().BaseStyle(s.Width(1), s.Height(s.Fill), s.NoShrink(true)).
			Style(s.Dynamic(func() s.Attr { return s.Background(tokens().BorderSubtle) }))

		field.Increment().BaseStyle(stepperCellFace).
			Style(s.Dynamic(func() s.Attr { return stepButtonColors(tokens()) })).
			Children(func() { ui.Icon(lucide.Plus()).BaseStyle(s.Size(14)) })
	})
	return el
}

type thumbMotion struct {
	lift     *ui.Animated
	hovering bool
	pressing bool
}

func newThumbMotion() *thumbMotion {
	return &thumbMotion{lift: ui.NewAnimated(0, defaults.Spring.Snappy)}
}

func (m *thumbMotion) update() {
	target := float32(0)
	switch {
	case m.pressing:
		target = 1.35
	case m.hovering:
		target = 1
	}
	m.lift.Set(target)
}

func (m *thumbMotion) attach(el ui.Element) {
	el.OnHover(func(in bool) {
		m.hovering = in
		m.update()
	})
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 && (ev.Kind == ui.PointerPress || ev.Kind == ui.PointerMove) {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			m.pressing = true
			m.update()
		case ui.PointerRelease, ui.PointerCancel:
			m.pressing = false
			m.update()
		}
	})
}

func drawSliderThumb(p *ui.Painter, t Tokens, cx, cy, lift float32) {
	if p.ReduceMotion() {
		lift = 0
	}
	size := sliderThumbSize + 2*lift
	half := size / 2
	thumb := ui.Rect{X: cx - half, Y: cy - half - 0.5*min(lift, 1), W: size, H: size}
	for _, sh := range t.Control.ThumbShadow {
		p.Shadow(thumb, half, sh.X, sh.Y+0.6*lift, sh.Blur+1.5*lift, sh.Spread, sh.Color)
	}
	p.Fill(thumb, t.Control.Thumb, half)
}

func drawSliderTicks(p *ui.Painter, t Tokens, track ui.Rect, lo, hi, step, f0, f1 float32, rtl bool) {
	if step <= 0 || hi <= lo {
		return
	}
	count := int(math.Floor(float64(hi-lo)/float64(step)+1e-9)) + 1
	if count < 2 || count > 21 || track.W < float32(count)*10 {
		return
	}
	cy := track.Y + track.H/2
	for i := 1; i < count-1; i++ {
		frac := float32(i) / float32(count-1)
		x := track.X + track.W*frac
		if rtl {
			x = track.X + track.W*(1-frac)
		}
		color := t.Foreground.Alpha(.28)
		if frac >= f0 && frac <= f1 {
			color = t.Control.Glyph.Alpha(.60)
		}
		p.Fill(ui.Rect{X: x - 1.5, Y: cy - 1.5, W: 3, H: 3}, color, 1.5)
	}
}

func Slider(value *ui.Signal[float64], options NumberOptions) ui.Element {
	tokens := CurrentTokens()
	ctx := ui.Current()
	el := headless.SliderControl(value, options.Label, options.Min, options.Max, ui.SliderOptions{Step: options.Step}).
		BaseStyle(s.Height(sliderTouchH), s.MinWidth(80), s.Padding(0, sliderThumbHalf), s.Cursor(s.CursorPointer), s.NoShrink(true),
			s.Disabled(s.Opacity(.5), s.Cursor(s.CursorDefault))).
		Style(options.Style...)
	motion := newThumbMotion()
	motion.attach(el)

	el.Draw(func(p *ui.Painter, r ui.Rect) {
		t := TokensOf(p.Theme())
		f := sliderFraction(ui.Untrack(value.Get), options.Min, options.Max)
		rtl := ui.Untrack(ctx.Direction) == ui.RightToLeft

		trackX := r.X + sliderThumbHalf
		trackW := max(r.W-sliderThumbSize, 0)
		trackY := r.Y + (r.H-sliderTrackH)/2
		track := ui.Rect{X: trackX, Y: trackY, W: trackW, H: sliderTrackH}
		p.Fill(track, t.Control.Track, sliderTrackH/2)

		thumbX := trackX + trackW*f
		fill := ui.Rect{X: trackX, Y: trackY, W: trackW * f, H: sliderTrackH}
		if rtl {
			thumbX = trackX + trackW*(1-f)
			fill = ui.Rect{X: thumbX, Y: trackY, W: trackW * f, H: sliderTrackH}
		}
		p.Fill(fill, t.Control.Fill, sliderTrackH/2)
		drawSliderTicks(p, t, track, float32(options.Min), float32(options.Max), float32(options.Step), 0, f, rtl)
		drawSliderThumb(p, t, thumbX, r.Y+r.H/2, motion.lift.Peek())
	})

	ui.Effect(func() {
		value.Get()
		tokens()
		ctx.Direction()
		motion.lift.Get()
		el.Repaint()
	})
	return el
}

func RangeSlider(low, high *ui.Signal[float64], options NumberOptions) ui.Element {
	tokens := CurrentTokens()
	ctx := ui.Current()
	lo, hi, step := options.Min, options.Max, options.Step
	slider := headless.RangeSlider(low, high, options.Label, lo, hi, step, sliderThumbSize)
	el := slider.Root.BaseStyle(s.Height(sliderTouchH), s.MinWidth(100), s.NoShrink(true), s.Disabled(s.Opacity(.5))).Style(options.Style...)
	thumbMotions := [2]*thumbMotion{newThumbMotion(), newThumbMotion()}
	for k, thumb := range slider.Thumbs {
		thumb.Style(s.Top((sliderTouchH-sliderThumbSize)/2), s.Height(sliderThumbSize), s.HitSlop(4), s.Radius(Radii.Pill), s.Cursor(s.CursorPointer))
		motion := thumbMotions[k]
		thumb.OnHover(func(in bool) {
			motion.hovering = in
			if ui.Untrack(slider.ActiveThumb) < 0 {
				motion.update()
			}
		})
	}
	ui.Watch(slider.ActiveThumb, func(active, _ int) {
		for i, motion := range thumbMotions {
			motion.pressing = active == i
			if active >= 0 && !motion.pressing {
				motion.lift.Set(0)
			} else {
				motion.update()
			}
		}
	})

	el.Draw(func(p *ui.Painter, r ui.Rect) {
		t := TokensOf(p.Theme())
		f0 := sliderFraction(ui.Untrack(low.Get), lo, hi)
		f1 := sliderFraction(ui.Untrack(high.Get), lo, hi)
		rtl := ui.Untrack(ctx.Direction) == ui.RightToLeft

		trackX := r.X + sliderThumbHalf
		trackW := max(r.W-sliderThumbSize, 0)
		trackY := r.Y + (r.H-sliderTrackH)/2
		track := ui.Rect{X: trackX, Y: trackY, W: trackW, H: sliderTrackH}
		p.Fill(track, t.Control.Track, sliderTrackH/2)

		x0 := trackX + trackW*f0
		x1 := trackX + trackW*f1
		if rtl {
			x0 = trackX + trackW*(1-f0)
			x1 = trackX + trackW*(1-f1)
		}
		p.Fill(ui.Rect{X: min(x0, x1), Y: trackY, W: max(x1, x0) - min(x0, x1), H: sliderTrackH}, t.Control.Fill, sliderTrackH/2)
		drawSliderTicks(p, t, track, float32(lo), float32(hi), float32(step), f0, f1, rtl)
		drawSliderThumb(p, t, x0, r.Y+r.H/2, thumbMotions[0].lift.Peek())
		drawSliderThumb(p, t, x1, r.Y+r.H/2, thumbMotions[1].lift.Peek())
	})

	ui.Effect(func() {
		low.Get()
		high.Get()
		tokens()
		ctx.Direction()
		thumbMotions[0].lift.Get()
		thumbMotions[1].lift.Get()
		el.Repaint()
	})
	return el
}

func Rating(value *ui.Signal[int], maximum int, label string, attrs ...s.Attr) ui.Element {
	tokens := CurrentTokens()
	ctx := ui.Current()
	hover := ui.NewSignal(-1)

	set := func(v int) {
		value.Set(max(0, min(v, maximum)))
	}

	el := ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(2), s.NoShrink(true), s.Disabled(s.Opacity(.5))).
		Focusable().Role(ui.RoleSlider).
		Range(0, float64(maximum), func() float64 { return float64(value.Get()) }).
		Step(1)
	namedControl(el, label, attrs)

	el.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		key := lineKey(k.Key, ctx.Direction() == ui.RightToLeft)
		switch key {
		case ui.KeyRight, ui.KeyUp:
			set(value.Peek() + 1)
		case ui.KeyLeft, ui.KeyDown:
			set(value.Peek() - 1)
		case ui.KeyHome:
			set(0)
		case ui.KeyEnd:
			set(maximum)
		default:
			return false
		}
		return true
	})

	el.Children(func() {
		for index := range maximum {
			star := ui.Row().BaseStyle(
				s.Size(32), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true),
				s.Radius(Radii.Inner(Radii.Control, 6)), s.Hover(s.Scale(1.12)), s.Pressed(s.Scale(.88)), checkMotion,
			)
			star.OnHover(func(in bool) {
				if in {
					hover.Set(index)
				} else if hover.Peek() == index {
					hover.Set(-1)
				}
			})
			star.OnClick(func() {
				if value.Peek() == index+1 {
					set(0)
				} else {
					set(index + 1)
				}
			})
			star.Children(func() {
				ui.Icon(func() *ui.SVG {
					if value.Get() > 0 || hover.Get() >= 0 {
						return starSolidIcon
					}
					return starOutlineIcon
				}).BaseStyle(s.Size(24), s.NoShrink(true), checkMotion).
					Style(s.TextColor(func() s.Color {
						t := tokens()
						cur := value.Get()
						h := hover.Get()
						if h >= 0 {
							if index <= h {
								if index >= cur && cur > 0 {
									return t.Tones.Amber.Alpha(.78)
								}
								return t.Tones.Amber
							}
							if index < cur {
								return t.Tones.Amber.Alpha(.30)
							}
							return t.Border
						}
						if cur == 0 {
							return t.BorderStrong
						}
						if index < cur {
							return t.Tones.Amber
						}
						return t.Border
					}))
			})
		}
	})
	return el
}
