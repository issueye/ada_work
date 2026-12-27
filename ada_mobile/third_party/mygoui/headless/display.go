package headless

import (
	"fmt"
	"math"
	"strconv"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ImageStatus reports the loading state of an Avatar image.
type ImageStatus uint8

const (
	ImageIdle ImageStatus = iota
	ImageLoading
	ImageLoaded
	ImageError
)

// AvatarParts groups the unstyled parts of an avatar.
// MyGo's ui.Image has no URL loader or load/error callbacks, so callers drive
// the external status signal from their own image loader.
type AvatarParts struct {
	Root   ui.Element
	status *ui.Signal[ImageStatus]
	label  string
}

// Avatar returns an unstyled avatar whose image and fallback follow status.
func Avatar(status *ui.Signal[ImageStatus], label string) AvatarParts {
	root := ui.Box().Role(ui.RoleImage).Label(label)
	return AvatarParts{Root: root, status: status, label: label}
}

// Status reactively returns the current image loading status.
func (a AvatarParts) Status() ImageStatus {
	return a.status.Get()
}

// Image returns a MyGo image element bound to src. By default it is hidden
// until status is ImageLoaded. When keepMounted is true, the element stays
// mounted in layout and is only hidden from assistive technology until loaded;
// callers control visual hiding from Status.
func (a AvatarParts) Image(src func() ui.ImageSource, keepMounted ...bool) *ui.ImageElement {
	if src == nil {
		src = func() ui.ImageSource { return nil }
	}
	img := ui.Image(src)
	notLoaded := func() bool { return !a.loaded() }
	if len(keepMounted) > 0 && keepMounted[0] {
		img.AccessHidden(notLoaded)
	} else {
		fadeOnShow(img.Element, notLoaded)
	}
	return img
}

// Initials returns a text fallback using the first and last words of the label.
// Like Fallback(0), it is hidden once the image loads.
func (a AvatarParts) Initials() ui.Element {
	return fadeOnShow(ui.Text(avatarInitials(a.label)), a.loaded)
}

func (a AvatarParts) loaded() bool { return a.Status() == ImageLoaded }

func avatarInitials(name string) string {
	var first, last rune
	inWord := false
	for _, r := range name {
		letter := unicode.IsLetter(r) || unicode.IsDigit(r)
		if letter && !inWord {
			if first == 0 {
				first = unicode.ToUpper(r)
			} else {
				last = unicode.ToUpper(r)
			}
		}
		inWord = letter
	}
	switch {
	case first == 0:
		return ""
	case last == 0:
		return string(first)
	default:
		return string([]rune{first, last})
	}
}

// Fallback returns a container shown while status is not ImageLoaded.
// When delay > 0, it waits delay before appearing after mount or after leaving
// ImageLoaded, cancelling the timer on load or unmount.
func (a AvatarParts) Fallback(delay time.Duration) ui.Element {
	if delay <= 0 {
		return fadeOnShow(ui.Box(), a.loaded)
	}
	ready := ui.NewSignal(false)
	c := ui.Current()
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	arm := func() {
		stop()
		cancel = c.After(delay, func() {
			cancel = nil
			ready.Set(true)
		})
	}
	if ui.Untrack(a.status.Get) != ImageLoaded {
		arm()
	}
	ui.Watch(a.status.Get, func(next, _ ImageStatus) {
		if next == ImageLoaded {
			stop()
			ready.Set(false)
			return
		}
		if !ready.Peek() && cancel == nil {
			arm()
		}
	})
	ui.OnCleanup(stop)
	return fadeOnShow(ui.Box(), func() bool {
		return a.loaded() || !ready.Get()
	})
}

// MeterOptions configures a Meter.
type MeterOptions struct {
	// Min and Max define the meter range. When both are zero, the range defaults
	// to [0, 100].
	Min, Max float64
	// Format converts the numeric value to display text. Defaults to a rounded
	// percentage of the range.
	Format func(value float64) string
	// ValueText returns the accessible value text (aria-valuetext) given the
	// formatted value and raw value.
	ValueText func(formatted string, value float64) string
}

// MeterParts groups the unstyled parts of a meter.
type MeterParts struct {
	Root   ui.Element
	value  ui.Reader[float64]
	min    float64
	max    float64
	format func(value float64) string
}

// Meter returns an unstyled numeric meter with RoleMeter accessibility semantics.
func Meter(value ui.Reader[float64], label string, opts ...MeterOptions) MeterParts {
	var o MeterOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	lo, hi := displayRange(o.Min, o.Max)
	format := o.Format
	if format == nil {
		format = func(v float64) string {
			return fmt.Sprintf("%.0f%%", displayFraction(v, lo, hi)*100)
		}
	}
	root := ui.Box().Role(ui.RoleMeter).
		Range(lo, hi, func() float64 {
			v := displayReadFloat(value)
			if math.IsNaN(v) {
				return lo
			}
			return max(lo, min(hi, v))
		})
	if label != "" {
		root.Label(label)
	}
	if o.ValueText != nil {
		root.Value(func() string {
			v := displayReadFloat(value)
			return o.ValueText(format(v), v)
		})
	}
	return MeterParts{Root: root, value: value, min: lo, max: hi, format: format}
}

// Fraction reactively returns the clamped position in [0, 1].
func (m MeterParts) Fraction() float32 {
	return displayFraction(displayReadFloat(m.value), m.min, m.max)
}

// FormattedValue reactively returns the formatted meter value.
func (m MeterParts) FormattedValue() string {
	return m.format(displayReadFloat(m.value))
}

// Label returns a text element linked to Root via LabelledBy.
func (m MeterParts) Label(text string) ui.Element {
	el := ui.Text(text)
	m.Root.LabelledBy(el)
	return el
}

// Value returns a text element displaying the formatted value.
// An optional formatter customizes the rendered text.
func (m MeterParts) Value(format ...func(formatted string, value float64) string) ui.Element {
	if len(format) > 0 && format[0] != nil {
		fn := format[0]
		return ui.Text(func() string {
			v := displayReadFloat(m.value)
			return fn(m.format(v), v)
		})
	}
	return ui.Text(m.FormattedValue)
}

// Track returns a horizontal container for the meter Indicator.
func (m MeterParts) Track() ui.Element {
	return ui.Row()
}

// Indicator returns an element whose width tracks the meter fraction as a
// percentage of its Track.
func (m MeterParts) Indicator() ui.Element {
	return ui.Box().BaseStyle(progressMotion).Style(s.Width(func() s.Length {
		return s.Percent(m.Fraction() * 100)
	}))
}

// ProgressStatus reports whether a Progress indicator is indeterminate,
// progressing, or complete.
type ProgressStatus uint8

const (
	ProgressIndeterminate ProgressStatus = iota
	ProgressProgressing
	ProgressComplete
)

// ProgressOptions configures a Progress indicator.
type ProgressOptions struct {
	// Min and Max define the progress range. When both are zero, the range
	// defaults to [0, 100].
	Min, Max float64
	// Format converts a determinate value to display text. Defaults to a rounded
	// percentage of the range.
	Format func(value float64) string
	// ValueText returns the accessible value text (aria-valuetext).
	ValueText func(formatted string, value float64, indeterminate bool) string
}

// ProgressParts groups the unstyled parts of a progress indicator.
// A nil value reader or math.NaN() represents the indeterminate state, exposed
// to assistive technology as Now < Min per MyGo's accessibility contract.
type ProgressParts struct {
	Root   ui.Element
	value  ui.Reader[float64]
	min    float64
	max    float64
	format func(value float64) string
}

// Progress returns an unstyled progress bar with RoleProgress accessibility
// semantics. Pass nil for value (or emit math.NaN()) for indeterminate progress.
func Progress(value ui.Reader[float64], label string, opts ...ProgressOptions) ProgressParts {
	var o ProgressOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	lo, hi := displayRange(o.Min, o.Max)
	format := o.Format
	if format == nil {
		format = func(v float64) string {
			return fmt.Sprintf("%.0f%%", displayFraction(v, lo, hi)*100)
		}
	}
	p := ProgressParts{value: value, min: lo, max: hi, format: format}
	root := ui.Box().Role(ui.RoleProgress).
		Range(lo, hi, func() float64 {
			v, ind := p.read()
			if ind {
				return math.Nextafter(lo, math.Inf(-1))
			}
			return max(lo, min(hi, v))
		})
	if label != "" {
		root.Label(label)
	}
	if o.ValueText != nil {
		root.Value(func() string {
			v, ind := p.read()
			if ind {
				return o.ValueText("", 0, true)
			}
			return o.ValueText(format(v), v, false)
		})
	}
	p.Root = root
	return p
}

func (p ProgressParts) read() (v float64, indeterminate bool) {
	if p.value == nil {
		return 0, true
	}
	v = p.value.Get()
	return v, math.IsNaN(v)
}

// Status reactively returns ProgressIndeterminate, ProgressProgressing, or
// ProgressComplete.
func (p ProgressParts) Status() ProgressStatus {
	v, ind := p.read()
	if ind {
		return ProgressIndeterminate
	}
	if v >= p.max {
		return ProgressComplete
	}
	return ProgressProgressing
}

// Fraction reactively returns the clamped position in [0, 1], or 0 when
// indeterminate.
func (p ProgressParts) Fraction() float32 {
	v, ind := p.read()
	if ind {
		return 0
	}
	return displayFraction(v, p.min, p.max)
}

// FormattedValue reactively returns the formatted value, or "" when indeterminate.
func (p ProgressParts) FormattedValue() string {
	v, ind := p.read()
	if ind {
		return ""
	}
	return p.format(v)
}

// Label returns a text element linked to Root via LabelledBy.
func (p ProgressParts) Label(text string) ui.Element {
	el := ui.Text(text)
	p.Root.LabelledBy(el)
	return el
}

// Value returns a text element displaying the formatted progress value.
// An optional formatter receives the formatted string, raw value, and
// indeterminate flag.
func (p ProgressParts) Value(format ...func(formatted string, value float64, indeterminate bool) string) ui.Element {
	if len(format) > 0 && format[0] != nil {
		fn := format[0]
		return ui.Text(func() string {
			v, ind := p.read()
			if ind {
				return fn("", 0, true)
			}
			return fn(p.format(v), v, false)
		})
	}
	return ui.Text(p.FormattedValue)
}

// Track returns a horizontal container for the progress Indicator.
func (p ProgressParts) Track() ui.Element {
	return ui.Row()
}

// Indicator returns an element whose width tracks the determinate progress
// fraction as a percentage of its Track (0% while indeterminate).
func (p ProgressParts) Indicator() ui.Element {
	return ui.Box().BaseStyle(progressMotion).Style(s.Width(func() s.Length {
		return s.Percent(p.Fraction() * 100)
	}))
}

// Separator returns an unstyled element with RoleSeparator and the given
// orientation (Horizontal by default, or Vertical).
func Separator(orientation ...ui.Orientation) ui.Element {
	o := ui.Horizontal
	if len(orientation) > 0 && orientation[0] == ui.Vertical {
		o = ui.Vertical
	}
	return ui.Box().Role(ui.RoleSeparator).Orientation(o)
}

// ScrollEdges configures pixel thresholds that must be exceeded before the
// corresponding overflow-edge flags in ScrollAreaState become true.
type ScrollEdges struct {
	XStart, XEnd float32
	YStart, YEnd float32
}

// ScrollAreaOptions configures a ScrollArea.
type ScrollAreaOptions struct {
	Label string
	// Orientation chooses which axes scroll: Horizontal, Vertical, or
	// Horizontal|Vertical. Zero defaults to Vertical so text wraps naturally.
	Orientation ui.Orientation
	// Threshold sets per-edge overflow tolerances in DIPs.
	Threshold ScrollEdges
	// Fade optionally fades the viewport along its scrolling axes.
	Fade ScrollFade
	// NativeScrollbars keeps MyGo's built-in overlay scrollbars enabled on
	// Viewport. By default they are hidden so custom Scrollbar parts do not
	// duplicate them.
	NativeScrollbars bool
}

// ScrollAreaState describes the reactive scroll and overflow state across all
// parts of a ScrollArea.
type ScrollAreaState struct {
	Hovering       bool
	Scrolling      bool
	HasOverflowX   bool
	HasOverflowY   bool
	OverflowXStart bool
	OverflowXEnd   bool
	OverflowYStart bool
	OverflowYEnd   bool
	CornerHidden   bool
}

// ScrollbarParts groups a custom Scrollbar track and its draggable Thumb.
type ScrollbarParts struct {
	Root        ui.Element
	area        *ScrollAreaParts
	orientation ui.Orientation
	drags       *ui.Signal[int]
}

// ScrollAreaParts groups the unstyled parts of a scroll area bound to an
// external *ui.ScrollState.
type ScrollAreaParts struct {
	Root      ui.Element
	state     *ui.ScrollState
	opts      ScrollAreaOptions
	hovering  *ui.Signal[bool]
	moving    *ui.Signal[bool]
	dragCount *ui.Signal[int]
	viewSize  *ui.Signal[ui.Size]
}

// ScrollArea returns an unstyled scroll area bound to state.
// Call Viewport once inside Root, and optionally add Scrollbar and Corner parts.
func ScrollArea(state *ui.ScrollState, opts ...ScrollAreaOptions) ScrollAreaParts {
	var o ScrollAreaOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	hovering := ui.NewSignal(false)
	root := ui.Box().BaseStyle(s.MinWidth(0), s.MinHeight(0)).
		OnHover(func(in bool) { hovering.Set(in) })
	return ScrollAreaParts{
		Root:      root,
		state:     state,
		opts:      o,
		hovering:  hovering,
		moving:    ui.NewSignal(false),
		dragCount: ui.NewSignal(0),
		viewSize:  ui.NewSignal(ui.Size{}),
	}
}

// ScrollState returns the external scroll state bound to this ScrollArea.
func (sa *ScrollAreaParts) ScrollState() *ui.ScrollState {
	return sa.state
}

// State reactively returns the current scroll and overflow flags.
func (sa *ScrollAreaParts) State() ScrollAreaState {
	flags := ScrollOverflow(sa.state, sa.opts.Threshold)
	flags.Hovering = sa.hovering.Get()
	flags.Scrolling = sa.state.Scrolling() || sa.moving.Get() || sa.dragCount.Get() > 0
	return flags
}

// ScrollOverflow reads only the overflow flags for a tracked viewport.
func ScrollOverflow(state *ui.ScrollState, th ScrollEdges) ScrollAreaState {
	x, y, maxX, maxY := state.X(), state.Y(), state.MaxX(), state.MaxY()
	hasX := maxX > 0.5
	hasY := maxY > 0.5
	return ScrollAreaState{
		HasOverflowX:   hasX,
		HasOverflowY:   hasY,
		OverflowXStart: hasX && x > th.XStart+0.5,
		OverflowXEnd:   hasX && maxX-x > th.XEnd+0.5,
		OverflowYStart: hasY && y > th.YStart+0.5,
		OverflowYEnd:   hasY && maxY-y > th.YEnd+0.5,
		CornerHidden:   !hasX || !hasY,
	}
}

// OverflowDistances reactively returns the distances in DIPs from the start and
// end edges along both axes, useful for scroll-fade effects.
func (sa *ScrollAreaParts) OverflowDistances() (xStart, xEnd, yStart, yEnd float32) {
	d := ScrollDistances(sa.state)
	return d.XStart, d.XEnd, d.YStart, d.YEnd
}

// ScrollDistances reads the nonnegative distances to the four scroll limits.
func ScrollDistances(state *ui.ScrollState) ScrollEdges {
	x, y := state.X(), state.Y()
	return ScrollEdges{
		XStart: max(x, 0), XEnd: max(state.MaxX()-x, 0),
		YStart: max(y, 0), YEnd: max(state.MaxY()-y, 0),
	}
}

// ScrollViewport builds a standalone viewport or the viewport of a ScrollArea.
// A nil state enables private tracking only when a fade needs it.
func ScrollViewport(state *ui.ScrollState, opts ScrollAreaOptions) ui.Element {
	mode := displayScrollOverflow(opts.Orientation)
	vp := ui.Box().BaseStyle(s.Overflow(mode), s.MinWidth(0), s.MinHeight(0)).Role(ui.RoleScroll)
	if state != nil {
		vp.TrackScroll(state)
	}
	if opts.Label != "" {
		vp.Label(opts.Label)
	}
	if opts.NativeScrollbars {
		vp.ScrollbarAxes(mode != s.Scroll, mode != s.ScrollX)
	} else {
		vp.Scrollbars(false)
	}
	FadeScrollEdges(vp, state, opts.Orientation, opts.Fade)
	return vp
}

// Viewport returns the scrollable container bound to the external ScrollState.
func (sa *ScrollAreaParts) Viewport() ui.Element {
	vp := ScrollViewport(sa.state, sa.opts)
	c := ui.Current()
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	// Watch actual movement, including touch and inertia. The external state
	// can already have a nonzero offset when this viewport mounts.
	offset := func() ui.Point { return ui.Point{X: sa.state.X(), Y: sa.state.Y()} }
	first := true
	ui.Watch(offset, func(_, _ ui.Point) {
		if first {
			first = false
			return
		}
		stop()
		sa.moving.Set(true)
		cancel = c.After(150*time.Millisecond, func() {
			cancel = nil
			sa.moving.Set(false)
		})
	})
	ui.OnCleanup(func() {
		stop()
		sa.moving.Set(false)
	})
	// A persistent scrollbar must follow the new viewport even when the
	// replacement has exactly the same overflow as its predecessor.
	ui.Watch(vp.Size().Get, func(size, _ ui.Size) { sa.viewSize.Set(size) })
	return vp
}

// Content returns an unstyled wrapper for the scrollable content inside Viewport.
func (sa *ScrollAreaParts) Content() ui.Element {
	return ui.Box()
}

// Scrollbar returns a track and draggable Thumb bound to orientation
// (Vertical by default, or Horizontal). When keepMounted is false (default),
// the scrollbar is hidden when its axis does not overflow.
func (sa *ScrollAreaParts) Scrollbar(orientation ui.Orientation, keepMounted ...bool) ScrollbarParts {
	horiz := orientation == ui.Horizontal
	axis := ui.Vertical
	if horiz {
		axis = ui.Horizontal
	}
	keep := len(keepMounted) > 0 && keepMounted[0]
	sb := ScrollbarParts{area: sa, orientation: axis, drags: ui.NewSignal(0)}
	track := ui.Box().BaseStyle(s.Position(s.Relative))
	if !keep {
		track.Hidden(func() bool {
			if horiz {
				return sa.state.MaxX() <= 0.5
			}
			return sa.state.MaxY() <= 0.5
		})
	}
	// Pressing the track directly centers the thumb at the pointer position
	// and supports continued dragging.
	sb.Root = track
	scrollAt := func(ev ui.PointerEvent) {
		bounds := track.LayoutBounds()
		viewLen, maxScroll := sa.axisMetrics(horiz)
		if maxScroll <= 0 {
			return
		}
		trackLen := bounds.H
		pos := ev.Y
		if horiz {
			trackLen = bounds.W
			pos = ev.X
			if rightToLeft(track) {
				pos = trackLen - pos
			}
		}
		if trackLen <= 0 {
			return
		}
		_, lenFrac := displayThumbMetrics(viewLen, maxScroll, sa.axisOffset(horiz))
		thumbLen := trackLen * lenFrac
		travel := trackLen - thumbLen
		if travel <= 0 {
			return
		}
		frac := max(0, min(1, (pos-thumbLen/2)/travel))
		sa.scrollAxisTo(horiz, frac*maxScroll)
	}
	sb.onDrag(track, scrollAt, scrollAt)
	return sb
}

// Track and thumb can unmount independently while holding the pointer.
func (sb ScrollbarParts) onDrag(el ui.Element, press, move func(ui.PointerEvent)) {
	active := false
	setActive := func(next bool) {
		if next == active {
			return
		}
		active = next
		delta := -1
		if next {
			delta = 1
		}
		sb.drags.Set(sb.drags.Peek() + delta)
		total := sb.area.dragCount
		total.Set(total.Peek() + delta)
	}
	ui.OnCleanup(func() { setActive(false) })
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			setActive(true)
			press(ev)
		case ui.PointerMove:
			if active {
				move(ev)
			}
		case ui.PointerRelease, ui.PointerCancel:
			setActive(false)
		}
	})
}

// Thumb returns the draggable thumb positioned inside Scrollbar.Root using
// percentage geometry derived from the viewport size, content overflow, and
// scroll offset.
func (sb ScrollbarParts) Thumb() ui.Element {
	horiz := sb.orientation == ui.Horizontal
	sa := sb.area
	geom := func() (startPct, lenPct float32) {
		viewLen, maxScroll := sa.axisMetrics(horiz)
		startFrac, lenFrac := displayThumbMetrics(viewLen, maxScroll, sa.axisOffset(horiz))
		return startFrac * 100, lenFrac * 100
	}
	var attrs []s.Attr
	if horiz {
		attrs = append(attrs,
			s.InsetStart(func() s.Length { p, _ := geom(); return s.Percent(p) }),
			s.Width(func() s.Length { _, l := geom(); return s.Percent(l) }),
		)
	} else {
		attrs = append(attrs,
			s.Top(func() s.Length { p, _ := geom(); return s.Percent(p) }),
			s.Height(func() s.Length { _, l := geom(); return s.Percent(l) }),
		)
	}
	thumb := ui.Box().BaseStyle(s.Position(s.Absolute)).Style(attrs...)
	var startPtr, startOff, travel, maxScroll float32
	sb.onDrag(thumb, func(ev ui.PointerEvent) {
		tb := sb.Root.LayoutBounds()
		th := thumb.LayoutBounds()
		_, maxScroll = sa.axisMetrics(horiz)
		if horiz {
			startPtr = ev.Window.X
			travel = tb.W - th.W
		} else {
			startPtr = ev.Window.Y
			travel = tb.H - th.H
		}
		startOff = sa.axisOffset(horiz)
	}, func(ev ui.PointerEvent) {
		if travel <= 0 || maxScroll <= 0 {
			return
		}
		delta := ev.Window.Y - startPtr
		if horiz {
			delta = ev.Window.X - startPtr
			if rightToLeft(sb.Root) {
				delta = -delta
			}
		}
		next := startOff + delta/travel*maxScroll
		sa.scrollAxisTo(horiz, max(0, min(maxScroll, next)))
	})
	return thumb
}

// Dragging reactively reports whether the scrollbar track or thumb is dragged.
func (sb ScrollbarParts) Dragging() bool {
	return sb.drags.Get() > 0
}

// Corner returns an unstyled element hidden when either axis does not overflow.
func (sa *ScrollAreaParts) Corner() ui.Element {
	return ui.Box().Hidden(func() bool {
		return sa.state.MaxX() <= 0.5 || sa.state.MaxY() <= 0.5
	})
}

func (sa *ScrollAreaParts) axisMetrics(horiz bool) (viewLen, maxScroll float32) {
	size := sa.viewSize.Get()
	if horiz {
		return size.Width, max(sa.state.MaxX(), 0)
	}
	return size.Height, max(sa.state.MaxY(), 0)
}

func (sa *ScrollAreaParts) axisOffset(horiz bool) float32 {
	if horiz {
		return sa.state.X()
	}
	return sa.state.Y()
}

func (sa *ScrollAreaParts) scrollAxisTo(horiz bool, offset float32) {
	if horiz {
		sa.state.ScrollTo(offset, ui.Untrack(sa.state.Y))
	} else {
		sa.state.ScrollTo(ui.Untrack(sa.state.X), offset)
	}
}

func displayScrollOverflow(o ui.Orientation) s.OverflowMode {
	switch o {
	case ui.Horizontal:
		return s.ScrollX
	case ui.Horizontal | ui.Vertical:
		return s.ScrollBoth
	default:
		return s.Scroll
	}
}

func displayThumbMetrics(viewLen, maxScroll, offset float32) (startFrac, lenFrac float32) {
	if maxScroll <= 0 || viewLen <= 0 {
		return 0, 1
	}
	content := viewLen + maxScroll
	lenFrac = max(0, min(1, viewLen/content))
	pos := max(0, min(1, offset/maxScroll))
	startFrac = pos * (1 - lenFrac)
	return startFrac, lenFrac
}

// SliderOptions configures a single-thumb headless Slider backed by ui.SliderBase.
type SliderOptions struct {
	// Min and Max define the slider range. When both are zero, the range
	// defaults to [0, 100].
	Min, Max float64
	// Step snaps pointer drags and keyboard arrows to multiples of Step from Min.
	Step float64
	// LargeStep is used by Page Up, Page Down, and Shift+Arrow.
	// Defaults to a tenth of the range (aligned to Step when Step > 0).
	LargeStep float64
	// Orientation defaults to Horizontal.
	Orientation ui.Orientation
	// Format converts the numeric value to display text.
	Format func(value float64) string
	// OnCommit fires when a pointer drag finishes or after a non-drag change
	// (keyboard step or assistive technology action).
	OnCommit func(value float64)
}

// SliderParts groups the unstyled parts of a single-thumb slider.
// Control is the native ui.SliderBase element handling pointer drag, keyboard,
// focus, RTL, touch pan axis, and RoleSlider accessibility.
type SliderParts struct {
	Root        ui.Element
	Control     ui.Element
	value       *ui.Signal[float64]
	min         float64
	max         float64
	orientation ui.Orientation
	format      func(value float64) string
	dragging    *ui.Signal[bool]
	onThumb     func(ui.PointerEvent)
	track       *ui.Element
}

// SliderControl creates a single slider element for custom drawing, with no
// wrapper or styles. The range is used as given. Padding insets the track.
func SliderControl(value *ui.Signal[float64], label string, lo, hi float64, opts ...ui.SliderOptions) ui.Element {
	ctrl := ui.SliderBase(value, lo, hi, opts...)
	if label != "" {
		ctrl.Label(label)
	}
	return ctrl
}

// Slider returns an unstyled single-thumb slider backed by ui.SliderBase.
func Slider(value *ui.Signal[float64], label string, opts ...SliderOptions) SliderParts {
	var o SliderOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	lo, hi := displayRange(o.Min, o.Max)
	orient := ui.Horizontal
	if o.Orientation == ui.Vertical {
		orient = ui.Vertical
	}
	format := o.Format
	if format == nil {
		format = func(v float64) string {
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	root := ui.Column()
	var ctrl ui.Element
	root.Children(func() {
		ctrl = SliderControl(value, label, lo, hi, ui.SliderOptions{
			Orientation: orient,
			Step:        o.Step,
			LargeStep:   o.LargeStep,
		})
	})
	setValue := func(next float64) {
		if next != value.Peek() {
			value.Set(next)
			ctrl.SetChanged()
		}
	}
	dragging := ui.NewSignal(false)
	var dragStart float64
	pointer := func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			dragStart = value.Peek()
			dragging.Set(true)
		case ui.PointerRelease:
			if dragging.Peek() {
				dragging.Set(false)
				if o.OnCommit != nil && value.Peek() != dragStart {
					o.OnCommit(value.Peek())
				}
			}
		case ui.PointerCancel:
			dragging.Set(false)
		}
	}
	ctrl.OnPointer(pointer)
	track := ctrl
	// Drag from the grab point anywhere on the thumb. SliderBase would
	// instead jump to the absolute pointer position on press.
	var start ui.Point
	onThumb := func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		pointer(ev)
		switch ev.Kind {
		case ui.PointerPress:
			ctrl.Focus()
			start = ev.Window
		case ui.PointerMove:
			b := track.Bounds()
			delta, length := ev.Window.X-start.X, b.W
			if orient == ui.Vertical {
				delta, length = start.Y-ev.Window.Y, b.H
			} else if rightToLeft(ctrl) {
				delta = -delta
			}
			fraction := float64(delta) / float64(max(length, 1))
			next := max(lo, min(hi, dragStart+fraction*(hi-lo)))
			setValue(displaySnap(next, lo, hi, o.Step))
		}
	}
	// ui.SliderBase ignores keys with modifiers; add Shift+Arrow for LargeStep
	// to match Base UI's keyboard behavior.
	ctrl.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != ui.Shift {
			return false
		}
		large := o.LargeStep
		if large <= 0 {
			step := o.Step
			if step <= 0 {
				step = (hi - lo) / 100
			}
			large = max(step, (hi-lo)/10)
			if o.Step > 0 {
				large = max(o.Step, math.Round(large/o.Step)*o.Step)
			}
		}
		v := value.Peek()
		key := k.Key
		if orient == ui.Horizontal && (key == ui.KeyLeft || key == ui.KeyRight) && rightToLeft(ctrl) {
			key = ui.KeyLeft + ui.KeyRight - key
		}
		switch key {
		case ui.KeyLeft, ui.KeyDown:
			v -= large
		case ui.KeyRight, ui.KeyUp:
			v += large
		default:
			return false
		}
		next := displaySnap(max(lo, min(hi, v)), lo, hi, o.Step)
		setValue(next)
		return true
	})
	if o.OnCommit != nil {
		ctrl.OnChange(func() {
			if !dragging.Peek() {
				o.OnCommit(value.Peek())
			}
		})
	}
	return SliderParts{
		Root:        root,
		Control:     ctrl,
		value:       value,
		min:         lo,
		max:         hi,
		orientation: orient,
		format:      format,
		dragging:    dragging,
		onThumb:     onThumb,
		track:       &track,
	}
}

// Fraction reactively returns the clamped value position in [0, 1].
func (sl SliderParts) Fraction() float32 {
	return displayFraction(sl.value.Get(), sl.min, sl.max)
}

// Dragging reactively reports whether the slider is being dragged.
func (sl SliderParts) Dragging() bool {
	return sl.dragging.Get()
}

// FormattedValue reactively returns the formatted slider value.
func (sl SliderParts) FormattedValue() string {
	return sl.format(sl.value.Get())
}

// Label returns a text element linked to Control via LabelledBy.
func (sl SliderParts) Label(text string) ui.Element {
	el := ui.Text(text)
	sl.Control.LabelledBy(el)
	return el
}

// Value returns a text element displaying the formatted slider value.
func (sl SliderParts) Value(format ...func(formatted string, value float64) string) ui.Element {
	if len(format) > 0 && format[0] != nil {
		fn := format[0]
		return ui.Text(func() string {
			v := sl.value.Get()
			return fn(sl.format(v), v)
		})
	}
	return ui.Text(sl.FormattedValue)
}

// Track returns a relative-positioned container for Indicator and Thumb.
func (sl SliderParts) Track() ui.Element {
	return ui.Box().BaseStyle(s.Position(s.Relative)).Ref(sl.track)
}

// Indicator returns an element positioned along Track from min to the current value.
func (sl SliderParts) Indicator() ui.Element {
	if sl.orientation == ui.Vertical {
		return ui.Box().BaseStyle(s.Position(s.Absolute), s.Bottom(0)).
			Style(s.Height(func() s.Length { return s.Percent(sl.Fraction() * 100) }))
	}
	return ui.Box().BaseStyle(s.Position(s.Absolute), s.InsetStart(0)).
		Style(s.Width(func() s.Length { return s.Percent(sl.Fraction() * 100) }))
}

// Thumb centers the thumb on the current value along Track.
func (sl SliderParts) Thumb() ui.Element {
	position := func() s.Length { return s.Percent(sl.Fraction() * 100) }
	thumb := ui.Box()
	axis := s.Horizontal
	if sl.orientation == ui.Vertical {
		axis = s.Vertical
		thumb.BaseStyle(controlMotion, s.Attach(s.AnchorBottomStart, s.AnchorStart)).Style(s.Bottom(position))
	} else {
		thumb.BaseStyle(controlMotion, s.Attach(s.AnchorTopStart, s.AnchorTop)).Style(s.InsetStart(position))
	}
	held := false
	ui.OnCleanup(func() {
		if held {
			sl.dragging.Set(false)
		}
	})
	thumb.DragAxis(axis).OnPointer(func(ev ui.PointerEvent) {
		if ev.Button == 0 {
			switch ev.Kind {
			case ui.PointerPress:
				held = true
			case ui.PointerCancel, ui.PointerRelease:
				held = false
			}
		}
		sl.onThumb(ev)
	})
	return thumb
}

func displayRange(lo, hi float64) (float64, float64) {
	if lo == 0 && hi == 0 {
		return 0, 100
	}
	return lo, hi
}

func displayReadFloat(r ui.Reader[float64]) float64 {
	if r == nil {
		return 0
	}
	return r.Get()
}

func displayFraction(v, lo, hi float64) float32 {
	if hi <= lo || math.IsNaN(v) {
		return 0
	}
	return float32(max(0, min(1, (v-lo)/(hi-lo))))
}

func displaySnap(v, lo, hi, step float64) float64 {
	if step <= 0 {
		return v
	}
	snapped := lo + math.Round((v-lo)/step)*step
	if snapped > hi+step*1e-9 {
		snapped -= step
	}
	d := max(displayDecimals(step), displayDecimals(lo))
	if d >= 15 {
		return min(snapped, hi)
	}
	if r, err := strconv.ParseFloat(strconv.FormatFloat(snapped, 'f', d, 64), 64); err == nil {
		return min(r, hi)
	}
	return min(snapped, hi)
}

func displayDecimals(v float64) int {
	text := strconv.FormatFloat(v, 'f', -1, 64)
	for i := range len(text) {
		if text[i] == '.' {
			return len(text) - i - 1
		}
	}
	return 0
}
