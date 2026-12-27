package headless

import (
	"math"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// NumberFieldOptions configures optional behavior for NumberField.
type NumberFieldOptions struct {
	// SmallStep is the step used when Alt is held with ArrowUp/ArrowDown.
	// Defaults to step / 10 when <= 0.
	SmallStep float64
	// LargeStep is the step used when Shift is held with ArrowUp/ArrowDown.
	// Defaults to step * 10 when <= 0.
	LargeStep float64
	// SnapOnStep snaps stepped values to multiples of the active step from lo
	// (or 0 when lo is infinite).
	SnapOnStep bool
	// AllowOutOfRange lets direct text entry keep values outside [lo, hi]
	// without clamping on blur. Step interactions still clamp.
	AllowOutOfRange bool
	// AllowWheelScrub lets vertical wheel scrolling step the value while the
	// input has focus.
	AllowWheelScrub bool
	// ReadOnly keeps the value editable only programmatically while still
	// allowing text selection and copy.
	ReadOnly *ui.Signal[bool]
	// Scrubbing follows whether pointer scrubbing is currently active.
	Scrubbing *ui.Signal[bool]
	// Format converts a numeric value into its displayed input text.
	Format func(float64) string
	// Parse converts trimmed input text into a numeric value.
	Parse func(string) (float64, error)
	// OnCommit runs when a value is committed: on blur or Enter after typing, on button
	// or keyboard or wheel stepping, or at the end of a scrub gesture.
	OnCommit func(float64)
	// NumberInputMode follows MyGo NumberInput: use step's decimal places,
	// revert rejected drafts on blur, step only with plain Up/Down, and
	// keep focus in the editor when pressing the step buttons. Mounting
	// Input or replacing its text from the model also applies the displayed
	// precision to the value, without issuing a user commit.
	NumberInputMode bool
}

// NumberFieldParts groups unstyled parts for a numeric stepper input.
type NumberFieldParts struct {
	Root ui.Element
	st   *numberFieldState
}

type numberFieldState struct {
	value       *ui.Signal[float64]
	readOnly    *ui.Signal[bool]
	scrubbing   *ui.Signal[bool]
	lo, hi      float64
	bottom, top float64
	fixed       bool
	scale       float64
	step        float64
	small       float64
	large       float64
	decimals    int
	snap        bool
	allowOOR    bool
	wheel       bool
	format      func(float64) string
	parse       func(string) (float64, error)
	onCommit    func(float64)
	editor      *numberEditor
}

// The text draft belongs to the mounted input, which can disappear while
// the stepper and the backing model remain live.
type numberEditor struct {
	input     *ui.TextInputElement
	text      *ui.Signal[string]
	shown     float64
	dirty     bool
	notifying bool
}

// NumberField returns unstyled composable parts editing value between lo and hi
// with increment step. Pass math.Inf(-1) / math.Inf(1) for unbounded sides.
func NumberField(value *ui.Signal[float64], lo, hi, step float64, opts ...NumberFieldOptions) NumberFieldParts {
	if value == nil {
		panic("headless.NumberField: nil value signal")
	}
	if len(opts) > 1 {
		panic("headless.NumberField: expected at most one NumberFieldOptions")
	}
	if !(step > 0) || math.IsInf(step, 0) || !(lo <= hi) {
		panic("headless.NumberField: requires finite step > 0 and lo <= hi")
	}
	var o NumberFieldOptions
	if len(opts) == 1 {
		o = opts[0]
	}
	decimals := stepDecimals(step)
	p := math.Pow10(decimals)
	bottom, top := lo, hi
	if o.NumberInputMode {
		bottom, top = math.Round(lo*p)/p, math.Round(hi*p)/p
		if bottom < lo {
			bottom = math.Ceil(lo*p) / p
		}
		if top > hi {
			top = math.Floor(hi*p) / p
		}
		// No value fits at the step's precision. Keep the exact interval
		// and use FormatFloat's shortest round-tripping representation.
		if bottom > top {
			bottom, top = lo, hi
			decimals = -1
		}
	}
	small := o.SmallStep
	if small <= 0 {
		small = step / 10
	}
	large := o.LargeStep
	if large <= 0 {
		large = step * 10
	}
	format := o.Format
	if format == nil {
		format = func(v float64) string {
			if o.NumberInputMode || math.Round(v*p)/p == v {
				return strconv.FormatFloat(v, 'f', decimals, 64)
			}
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	parse := o.Parse
	if parse == nil {
		parse = func(s string) (float64, error) {
			return strconv.ParseFloat(s, 64)
		}
	}
	scrubbing := o.Scrubbing
	if scrubbing == nil {
		scrubbing = ui.NewSignal(false)
	}
	st := &numberFieldState{
		value:     value,
		readOnly:  o.ReadOnly,
		scrubbing: scrubbing,
		lo:        lo,
		hi:        hi,
		bottom:    bottom,
		top:       top,
		scale:     p,
		fixed:     o.NumberInputMode,
		step:      step,
		small:     small,
		large:     large,
		decimals:  decimals,
		snap:      o.SnapOnStep,
		allowOOR:  o.AllowOutOfRange,
		wheel:     o.AllowWheelScrub,
		format:    format,
		parse:     parse,
		onCommit:  o.OnCommit,
	}
	return NumberFieldParts{Root: ui.Column(), st: st}
}

func (st *numberFieldState) fit(v float64) float64 {
	v = st.clamp(v)
	if !st.fixed || st.decimals < 0 {
		return v
	}
	return max(st.bottom, min(st.top, math.Round(v*st.scale)/st.scale))
}

func stepDecimals(step float64) int {
	s := strconv.FormatFloat(step, 'f', -1, 64)
	if _, frac, ok := strings.Cut(s, "."); ok {
		return len(frac)
	}
	return 0
}

func (st *numberFieldState) isReadOnly() bool {
	return st.readOnly != nil && st.readOnly.Get()
}

func (st *numberFieldState) peekReadOnly() bool {
	return st.readOnly != nil && st.readOnly.Peek()
}

func (st *numberFieldState) clamp(v float64) float64 {
	return min(st.hi, max(st.lo, v))
}

func (st *numberFieldState) stepped(delta, by float64) float64 {
	cur := st.value.Peek()
	v := cur + delta
	precision := stepDecimals(cur)
	if st.snap && !math.IsInf(by, 0) {
		base := 0.0
		if !math.IsInf(st.lo, 0) {
			base = st.lo
		}
		v = base + math.Round((v-base)/by)*by
		precision = stepDecimals(base)
	}
	if st.fixed {
		return st.fit(v)
	}
	// Remove decimal addition noise before clamping. A boundary may have
	// more fractional digits than any of the step sizes.
	p := math.Pow10(max(st.decimals, stepDecimals(by), precision))
	if scaled := v * p; !math.IsInf(scaled, 0) && !math.IsNaN(scaled) {
		v = math.Round(scaled) / p
	}
	return st.clamp(v)
}

func (st *numberFieldState) commit(v float64) {
	if st.onCommit != nil {
		st.onCommit(v)
	}
}

func (st *numberFieldState) display(v float64) {
	if ed := st.editor; ed != nil {
		ed.shown = v
		ed.dirty = false
		ed.text.Set(st.format(v))
	}
}

func (st *numberFieldState) stepBy(delta, by float64) {
	st.jumpTo(st.stepped(delta, by))
}

func (st *numberFieldState) jumpTo(next float64) {
	if st.peekReadOnly() {
		return
	}
	changed := next != st.value.Peek()
	st.value.Set(next)
	st.display(next)
	if changed {
		if ed := st.editor; ed != nil {
			ed.notifying = true
			ed.input.SetChanged()
			ed.notifying = false
		}
		st.commit(next)
	}
}

func (st *numberFieldState) parseText(text string, settling bool) (float64, bool) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return 0, false
	}
	v, err := st.parse(raw)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	if st.allowOOR {
		if st.fixed && st.decimals >= 0 {
			v = math.Round(v*st.scale) / st.scale
		}
		return v, true
	}
	// Only the default mode clamps a rejected draft when editing ends.
	if v != st.clamp(v) && (!settling || st.fixed) {
		return 0, false
	}
	return st.fit(v), true
}

func (st *numberFieldState) stepKey(key ui.Key, by float64) bool {
	switch key {
	case ui.KeyUp, ui.KeyRight:
		st.stepBy(by, by)
	case ui.KeyDown, ui.KeyLeft:
		st.stepBy(-by, by)
	case ui.KeyHome:
		if math.IsInf(st.lo, 0) {
			return false
		}
		st.jumpTo(st.fit(st.lo))
	case ui.KeyEnd:
		if math.IsInf(st.hi, 0) {
			return false
		}
		st.jumpTo(st.fit(st.hi))
	default:
		return false
	}
	return true
}

// Group returns an unstyled horizontal group container for Input and steppers.
func (n NumberFieldParts) Group() ui.Element {
	return ui.Row().Role(ui.RoleGroup)
}

// Input returns the unstyled numeric text input with Arrow/Home/End stepping,
// optional wheel scrubbing, formatting on blur, and accessibility metadata.
func (n NumberFieldParts) Input() *ui.TextInputElement {
	st := n.st
	initial := st.value.Peek()
	ed := &numberEditor{shown: initial, text: ui.NewSignal(st.format(initial))}
	in := Input(ed.text)
	ed.input = in
	st.editor = ed
	ui.OnCleanup(func() {
		if st.editor == ed {
			st.editor = nil
		}
	})
	settle := func() {
		if !ed.dirty || st.editor != ed {
			return
		}
		if st.peekReadOnly() || ed.shown != st.value.Peek() {
			st.display(st.value.Peek())
			return
		}
		next := st.value.Peek()
		if v, ok := st.parseText(ed.text.Peek(), true); ok {
			next = v
			st.value.Set(next)
		}
		st.display(next)
		st.commit(next)
	}
	in.Keyboard(ui.KeyboardDecimal)
	if st.readOnly != nil {
		in.ReadOnly(st.readOnly)
	}
	in.RoleDescription("Number field").Step(st.step)
	if !math.IsInf(st.lo, 0) && !math.IsInf(st.hi, 0) {
		in.Range(st.lo, st.hi, st.value.Get)
	}
	in.OnTextKey(func(k ui.TextKey) bool {
		if st.peekReadOnly() {
			return false
		}
		if k.Key == ui.KeyEnter {
			if k.Mods&^ui.Shift == 0 {
				settle()
			}
			return false // Let the editor run the caller's OnSubmit.
		}
		if st.fixed && (k.Mods != 0 || (k.Key != ui.KeyUp && k.Key != ui.KeyDown)) {
			return false
		}
		switch k.Key {
		case ui.KeyUp, ui.KeyDown:
			by := st.step
			switch {
			case k.Mods&ui.Alt != 0:
				by = st.small
			case k.Mods&ui.Shift != 0:
				by = st.large
			}
			return st.stepKey(k.Key, by)
		case ui.KeyHome, ui.KeyEnd:
			return st.stepKey(k.Key, st.step)
		}
		return false
	})
	if st.wheel {
		in.OnScroll(func(ev ui.ScrollEvent) bool {
			if st.peekReadOnly() || !in.Element.Focused() || ev.DY == 0 {
				return false
			}
			if ev.DY < 0 {
				st.stepBy(st.step, st.step)
			} else {
				st.stepBy(-st.step, st.step)
			}
			return true
		})
	}
	applyDraft := func(raw string) {
		if v, ok := st.parseText(raw, false); ok {
			ed.shown = v
			st.value.Set(v)
		}
	}
	in.OnChange(func() {
		if ed.notifying {
			return
		}
		ed.dirty = true
		applyDraft(ed.text.Peek())
	})
	in.OnFocus(func(focused bool) {
		if !focused {
			settle()
		}
	})
	ui.Watch(st.value.Get, func(v, _ float64) {
		if v != ed.shown {
			st.display(v)
		}
		// Different model values can produce identical text. Apply its
		// precision on mount and replacement, even when text.Set is a no-op.
		if st.fixed && !ed.dirty && !st.peekReadOnly() {
			applyDraft(ed.text.Peek())
		}
	})
	return in
}

// Draft reads the mounted input's live text, including incomplete edits.
// Bind it after building Input, for example to measure the text.
func (n NumberFieldParts) Draft() string {
	if ed := n.st.editor; ed != nil {
		return ed.text.Get()
	}
	return n.st.format(n.st.value.Get())
}

// Stepper makes Root a single focusable stepper for use without Input.
func (n NumberFieldParts) Stepper() ui.Element {
	st := n.st
	el := n.Root.Focusable().Role(ui.RoleStepper).Range(st.lo, st.hi, st.value.Get).Step(st.step)
	el.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 || st.peekReadOnly() {
			return false
		}
		return st.stepKey(logicalKey(el, k.Key), st.step)
	})
	return el
}

func (n NumberFieldParts) button() ui.Element {
	if n.st.fixed {
		return ui.Box().BaseStyle(controlMotion).KeepFocus().Role(ui.RoleButton)
	}
	return ui.ButtonBase().BaseStyle(buttonBaseStyle)
}

// Decrement returns an unstyled stepper button that decreases value by step.
func (n NumberFieldParts) Decrement() ui.Element {
	st := n.st
	return n.button().
		Label("Decrease").
		Disabled(func() bool {
			return st.isReadOnly() || st.value.Get() <= st.bottom
		}).
		OnClick(func() { st.stepBy(-st.step, st.step) })
}

// Increment returns an unstyled stepper button that increases value by step.
func (n NumberFieldParts) Increment() ui.Element {
	st := n.st
	return n.button().
		Label("Increase").
		Disabled(func() bool {
			return st.isReadOnly() || st.value.Get() >= st.top
		}).
		OnClick(func() { st.stepBy(st.step, st.step) })
}

// ScrubAreaParts keeps numeric changes separate from MyGo's raw drag
// ticks. The same native element receives clicks, pointer events and drags.
type ScrubAreaParts struct {
	Element ui.Element
	changes []func()
}

// OnChange observes actual model changes, including a cancelled drag's rollback.
func (a *ScrubAreaParts) OnChange(fn func()) *ScrubAreaParts {
	if fn != nil {
		a.changes = append(a.changes, fn)
	}
	return a
}

func (a *ScrubAreaParts) Label[V ui.StringValue](label V) *ScrubAreaParts {
	a.Element.Label(label)
	return a
}

func (a *ScrubAreaParts) Style(attrs ...s.Attr) *ScrubAreaParts {
	a.Element.Style(attrs...)
	return a
}

func (a *ScrubAreaParts) Children(fn func()) *ScrubAreaParts {
	a.Element.Children(fn)
	return a
}

func (a *ScrubAreaParts) OnPointer(fn func(ui.PointerEvent)) *ScrubAreaParts {
	a.Element.OnPointer(fn)
	return a
}

func (a *ScrubAreaParts) OnClick(fn func()) *ScrubAreaParts {
	a.Element.OnClick(fn)
	return a
}

// ScrubArea returns an unstyled element that adjusts value while dragged,
// reusing MyGo's native Element.Scrub.
func (n NumberFieldParts) ScrubArea(opts ...ui.ScrubOptions) *ScrubAreaParts {
	if len(opts) > 1 {
		panic("headless.NumberField.ScrubArea: expected at most one ui.ScrubOptions")
	}
	st := n.st
	var o ui.ScrubOptions
	if len(opts) == 1 {
		o = opts[0]
	}
	if external := o.Scrubbing; external != nil && external != st.scrubbing {
		ui.Watch(st.scrubbing.Get, func(active, _ bool) { external.Set(active) })
		ui.OnCleanup(func() { external.Set(false) })
	}
	// Let MyGo handle pointer capture, direction, modifiers and fractional
	// movement. Consume whole ticks here so native rounding never changes
	// the model before our step and boundary rules run.
	ticks := ui.NewSignal(0.0)
	var from float64
	var moved bool
	el := ui.Box().Scrub(ticks, math.Inf(-1), math.Inf(1), 1, ui.ScrubOptions{
		Axis: o.Axis, Pixels: o.Pixels, Scrubbing: st.scrubbing,
	})
	area := &ScrubAreaParts{Element: el}
	setValue := func(next float64) {
		if next == st.value.Peek() {
			return
		}
		st.value.Set(next)
		st.display(next)
		for _, fn := range area.changes {
			fn()
		}
	}
	el.OnChange(func() {
		delta := ticks.Peek()
		ticks.Set(0)
		if st.peekReadOnly() {
			return
		}
		moved = true
		setValue(st.stepped(delta*st.step, st.step))
	})
	// OnPointer runs before Scrub. The tick counter is consumed on each
	// move, so release and cancellation compare the actual model values.
	el.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				from = st.value.Peek()
				moved = false
			}
		case ui.PointerCancel:
			if st.scrubbing.Peek() {
				setValue(from)
			}
		case ui.PointerRelease:
			if !moved || !st.scrubbing.Peek() {
				return
			}
			to := st.value.Peek()
			if to == from {
				return
			}
			st.scrubbing.Set(false)
			// The reactive mirror runs after this handler. End callbacks
			// must already observe the released state.
			if o.Scrubbing != nil {
				o.Scrubbing.Set(false)
			}
			if o.OnScrubEnd != nil {
				o.OnScrubEnd(from, to)
			}
			st.commit(to)
		}
	})
	if st.readOnly != nil {
		el.Disabled(st.readOnly)
	}
	return area
}

// Scrubbing reports whether pointer scrubbing is currently active reactively.
func (n NumberFieldParts) Scrubbing() bool { return n.st.scrubbing.Get() }
