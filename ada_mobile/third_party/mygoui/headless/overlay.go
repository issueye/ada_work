package headless

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ChangeReason identifies what triggered an overlay state change request.
type ChangeReason uint8

const (
	ReasonNone ChangeReason = iota
	ReasonTriggerPress
	ReasonClosePress
	ReasonOutsidePress
	ReasonEscapeKey
	// ReasonDismiss is reported when a reused MyGo *Base overlay dismisses via
	// either outside press or Escape without distinguishing between them.
	ReasonDismiss
	ReasonSwipe
	ReasonTriggerHover
	ReasonTriggerFocus
	ReasonImperative
)

// ChangeDetails accompanies overlay change callbacks. Call Cancel to keep the
// current state before the external signal is updated (or while MyGo's
// refusable dismissal holds a *Base layer mounted).
type ChangeDetails struct {
	Reason   ChangeReason
	canceled bool
}

// Cancel rejects the requested state change.
func (d *ChangeDetails) Cancel() { d.canceled = true }

// Canceled reports whether Cancel was called.
func (d *ChangeDetails) Canceled() bool { return d.canceled }

// SwipeDirection identifies the physical swipe direction that dismisses a
// Drawer or Toast.
type SwipeDirection uint8

const (
	SwipeDown SwipeDirection = iota + 1
	SwipeUp
	SwipeLeft
	SwipeRight
)

func (d SwipeDirection) axis() s.Axis {
	if d == SwipeLeft || d == SwipeRight {
		return s.Horizontal
	}
	return s.Vertical
}

func (d SwipeDirection) sign() float32 {
	if d == SwipeUp || d == SwipeLeft {
		return -1
	}
	return 1
}

func (d SwipeDirection) opposite() SwipeDirection {
	switch d {
	case SwipeUp:
		return SwipeDown
	case SwipeLeft:
		return SwipeRight
	case SwipeRight:
		return SwipeLeft
	default:
		return SwipeUp
	}
}

func (d SwipeDirection) extent(r ui.Rect) float32 {
	if d.axis() == s.Horizontal {
		return r.W
	}
	return r.H
}

func (d SwipeDirection) offsetAttr(v float32) s.Attr {
	if d.axis() == s.Horizontal {
		return s.X(v)
	}
	return s.Y(v)
}

func boolDefault(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// SwipeDismissOptions configures a projected drag that closes after settling.
// Distances and bounds are in DIPs along the gesture axis.
type SwipeDismissOptions struct {
	// Fraction of the element extent required to close. Defaults to half.
	Fraction    float32
	MinDistance float32
	// Overshoot moves the element this far beyond its extent on dismissal.
	Overshoot float32
	// BothDirections also accepts a swipe opposite the configured direction.
	BothDirections bool
	Bounds         *ui.Rect
	Animation      ui.Animation
}

func (d *swipeDrag) animateDismiss(el ui.Element, opts SwipeDismissOptions, dismiss func() bool) {
	if opts.Fraction <= 0 {
		opts.Fraction = .5
	}
	shown := ui.NewSignal(ui.Point{})
	offset := ui.NewSignal(ui.Point{})
	d.scale = func() float32 { return d.dir.extent(el.Bounds()) }
	ui.Watch(shown.Get, func(p, _ ui.Point) {
		distance := d.along(p)
		d.offset.Set(distance)

		if opts.BothDirections {
			distance = abs32(distance) * d.dir.sign()
		}
		d.updateProgress(distance)
	})
	// A canceled press caught mid-animation settles at its starting
	// offset, which can be nonzero without being a dismissal.
	var dismissOnSettle bool
	ui.OnCleanup(func() {
		// An exiting layer may keep animating after its owner is gone.
		dismissOnSettle = false
		d.stop()
	})
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerCancel {
			dismissOnSettle = false
		}
	})
	el.Draggable(offset, ui.DraggableOptions{
		Axis: d.dir.axis(), Bounds: opts.Bounds, Animation: opts.Animation,
		Dragging: d.swiping, Shown: shown,
		Snap: func(projected ui.Point) ui.Point {
			size := d.scale()
			distance := d.along(projected)
			sign := d.dir.sign()
			if opts.BothDirections && distance*sign < 0 {
				sign = -sign
			}
			dismissOnSettle = size > 0 && distance*sign >= max(opts.MinDistance, size*opts.Fraction)
			if !dismissOnSettle {
				return ui.Point{}
			}
			end := sign * (size + opts.Overshoot)
			if d.dir.axis() == s.Horizontal {
				return ui.Point{X: end}
			}
			return ui.Point{Y: end}
		},
		OnSettle: func(at ui.Point) {
			if dismissOnSettle {
				dismissOnSettle = false
				// Keep a dismissed surface offscreen while its layer fades.
				if dismiss() {
					return
				}
			}
			// Return a refused dismissal or interrupted gesture to rest.
			if at != (ui.Point{}) {
				offset.Set(ui.Point{})
			}
		},
	})
}

// swipeDrag tracks a single-axis pointer or touch drag gesture with velocity
// sampling and rubber-band damping past bounds, matching MyGo's mobile drag math.
type swipeDrag struct {
	c        *ui.Context
	dir      SwipeDirection
	offset   *ui.Signal[float32]
	progress *ui.Signal[float32]
	swiping  *ui.Signal[bool]

	bounds  func() (lo, hi float32)
	scale   func() float32
	release func(pos, velocity float32)

	start   float32
	lo, hi  float32
	samples [4]dragSample
	n       int
}

type dragSample struct {
	t time.Time
	v float32
}

func newSwipeDrag(c *ui.Context, dir SwipeDirection) *swipeDrag {
	return &swipeDrag{
		c:        c,
		dir:      dir,
		offset:   ui.NewSignal[float32](0),
		progress: ui.NewSignal[float32](0),
		swiping:  ui.NewSignal(false),
	}
}

func (d *swipeDrag) on(el ui.Element) ui.Element {
	return el.DragAxis(d.dir.axis()).OnPointer(d.pointer)
}

func (d *swipeDrag) along(p ui.Point) float32 {
	if d.dir.axis() == s.Horizontal {
		return p.X
	}
	return p.Y
}

func (d *swipeDrag) pointer(ev ui.PointerEvent) {
	v := d.along(ev.Window)
	now := d.c.Now()
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		d.start = v - d.offset.Peek()
		d.lo, d.hi = float32(math.Inf(-1)), float32(math.Inf(1))
		if d.bounds != nil {
			d.lo, d.hi = d.bounds()
		}
		d.n = 0
		d.sample(now, v)
		d.swiping.Set(true)
	case ui.PointerMove:
		if !d.swiping.Peek() {
			return
		}
		d.sample(now, v)
		off := rubberBand(v-d.start, d.lo, d.hi)
		d.offset.Set(off)
		d.updateProgress(off)
	case ui.PointerCancel:
		d.stop()
	case ui.PointerRelease:
		if !d.swiping.Peek() {
			return
		}
		d.sample(now, v)
		pos := d.offset.Peek()
		vel := d.velocity(now)
		d.stop()
		if d.release != nil {
			d.release(pos, vel)
		}
	}
}

func (d *swipeDrag) updateProgress(off float32) {
	if d.scale == nil {
		return
	}
	size := d.scale()
	if size <= 0 {
		d.progress.Set(0)
		return
	}
	p := d.dir.sign() * off / size
	d.progress.Set(max(0, min(p, 1)))
}

func (d *swipeDrag) stop() {
	d.swiping.Set(false)
	d.offset.Set(0)
	d.progress.Set(0)
}

func (d *swipeDrag) sample(t time.Time, v float32) {
	copy(d.samples[1:], d.samples[:len(d.samples)-1])
	d.samples[0] = dragSample{t: t, v: v}
	d.n = min(d.n+1, len(d.samples))
}

func (d *swipeDrag) velocity(now time.Time) float32 {
	last := d.samples[0]
	first := last
	for i := 1; i < d.n; i++ {
		if now.Sub(d.samples[i].t) > 100*time.Millisecond {
			break
		}
		first = d.samples[i]
	}
	dt := float32(last.t.Sub(first.t).Seconds())
	if dt <= 0 {
		return 0
	}
	return (last.v - first.v) / dt
}

func throwDistance(velocity float32) float32 { return velocity * 0.15 }

func rubberBand(v, lo, hi float32) float32 {
	switch {
	case v < lo:
		return lo + (v-lo)/3
	case v > hi:
		return hi + (v-hi)/3
	}
	return v
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func nearestIndex(v float32, points []float32) int {
	best := 0
	for i, p := range points {
		if abs32(p-v) < abs32(points[best]-v) {
			best = i
		}
	}
	return best
}

func fillStyle() s.Attr {
	return s.Of(
		s.Position(s.Absolute),
		s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
	)
}

// A closed MyGo layer is no longer eligible for Transition.Match. Carry
// the last painted geometry and the preset's fade into its replacement.
type overlayExit struct {
	el     ui.Element
	closed time.Time
	alpha  float32
}

func (x *overlayExit) enter(el ui.Element, tr ui.Transition) s.Attr {
	enter, _ := x.resume(el, tr)
	return enter
}

func (x *overlayExit) resume(el ui.Element, tr ui.Transition) (s.Attr, float32) {
	c := ui.Current()
	start := c.Now()
	var from float32
	var enter s.Attr
	if x.el.Valid() {
		elapsed := start.Sub(x.closed)
		from = x.alpha * (1 - tr.ExitEase(min(1, float32(elapsed)/float32(tr.ExitDuration))))
		box, shown := x.el.LayoutBounds(), x.el.Bounds()
		if box.W > 0 && box.H > 0 {
			dx, dy := shown.Center().X-box.Center().X, shown.Center().Y-box.Center().Y
			enter = s.Enter(restPose, s.Opacity(from), s.Scale(shown.W/box.W), s.Translate(dx, dy))
		}
		x.el.Hidden(true)
	}
	ui.OnCleanup(func() {
		now := c.Now()
		elapsed := now.Sub(start)
		alpha := from + (1-from)*tr.Animation.Ease(min(1, float32(elapsed)/float32(tr.Animation.Duration)))
		*x = overlayExit{el: el, closed: now, alpha: alpha}
	})
	return enter, from
}
