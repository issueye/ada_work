package headless

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	defaultPopoverHoverDelay = 300 * time.Millisecond
	defaultTooltipDelay      = 600 * time.Millisecond
)

// PopoverOptions configures a headless Popover.
type PopoverOptions struct {
	// Placement positions the panel relative to its anchor.
	Placement ui.Placement
	// Modal traps focus and blocks pointer interactions outside the popover.
	Modal bool
	// OpenOnHover opens the popover when the pointer hovers Trigger.
	OpenOnHover bool
	// Delay is how long hover waits before opening when OpenOnHover is true.
	// Zero defaults to 300ms (Base UI default); negative opens immediately.
	Delay time.Duration
	// CloseDelay is how long hover waits after leaving before closing when
	// OpenOnHover is true. Zero closes immediately.
	CloseDelay time.Duration
	// OnOpenChange observes and can cancel open/close requests.
	OnOpenChange func(open bool, details *ChangeDetails)
}

// PopoverParts composes an unstyled popover anchored to an element around an
// external open signal. Attach directly reuses ui.PopoverBase.
type PopoverParts struct {
	state *popoverState
}

type popoverState struct {
	c          *ui.Context
	open       *ui.Signal[bool]
	opts       PopoverOptions
	delay      time.Duration
	closeDelay time.Duration

	panel     ui.Element
	placed    *ui.Signal[ui.Placement]
	hoverTrig *ui.Signal[bool]
	hoverPane bool
	cancel    func()
}

// Popover creates an unstyled composable popover controlled by open.
func Popover(open *ui.Signal[bool], options ...PopoverOptions) PopoverParts {
	var opts PopoverOptions
	if len(options) > 0 {
		opts = options[0]
	}
	st := &popoverState{
		c:          ui.Current(),
		placed:     ui.NewSignal(ui.Placement{}),
		hoverTrig:  ui.NewSignal(false),
		open:       open,
		opts:       opts,
		delay:      normalizeDelay(opts.Delay, defaultPopoverHoverDelay),
		closeDelay: normalizeDelay(opts.CloseDelay, 0),
	}
	ui.OnCleanup(st.stopTimer)
	return PopoverParts{state: st}
}

func normalizeDelay(d, def time.Duration) time.Duration {
	switch {
	case d == 0:
		return def
	case d < 0:
		return 0
	default:
		return d
	}
}

func (st *popoverState) stopTimer() {
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
}

func (st *popoverState) request(next bool, reason ChangeReason) bool {
	st.stopTimer()
	if st.open.Peek() == next {
		return false
	}
	if st.opts.OnOpenChange != nil {
		d := &ChangeDetails{Reason: reason}
		st.opts.OnOpenChange(next, d)
		if d.Canceled() {
			return false
		}
	}
	st.open.Set(next)
	return true
}

func (st *popoverState) scheduleHover(next bool) {
	st.stopTimer()
	if st.open.Peek() == next {
		return
	}
	wait := st.closeDelay
	if next {
		wait = st.delay
	}
	// MyGo delivers leave before enter. Even a zero-delay close must
	// wait until the other half of the hover transition has run.
	if next && wait <= 0 {
		st.request(next, ReasonTriggerHover)
		return
	}
	st.cancel = st.c.After(wait, func() {
		st.cancel = nil
		if next && !st.hoverTrig.Peek() && !st.hoverPane {
			return
		}
		if !next && (st.hoverTrig.Peek() || st.hoverPane) {
			return
		}
		st.request(next, ReasonTriggerHover)
	})
}

// Open returns the external open signal.
func (p PopoverParts) Open() *ui.Signal[bool] { return p.state.open }

// SetOpen imperatively requests an open state change with ReasonImperative.
func (p PopoverParts) SetOpen(open bool) bool { return p.state.request(open, ReasonImperative) }

// TriggerHovered tracks the trigger's hover when OpenOnHover is enabled.
// Pass it to TooltipOptions.Hovered to share the trigger's hover handler.
func (p PopoverParts) TriggerHovered() bool { return p.state.hoverTrig.Get() }

// Trigger returns an unstyled button toggling the popover. Attach it with
// Attach(trigger, fn).
func (p PopoverParts) Trigger(label string) ui.Element {
	st := p.state
	el := Button(label).
		HasPopup(ui.PopupDialog).
		OnClick(func() { st.request(!st.open.Peek(), ReasonTriggerPress) })
	if st.opts.OpenOnHover {
		ui.OnCleanup(func() {
			st.hoverTrig.Set(false)
			st.stopTimer()
		})
		el.OnHover(func(in bool) {
			st.hoverTrig.Set(in)
			if in {
				st.scheduleHover(true)
			} else if !st.hoverPane {
				st.scheduleHover(false)
			}
		})
	}
	return el
}

// Close returns an unstyled button closing the popover.
func (p PopoverParts) Close(label string) ui.Element {
	return Button(label).
		OnClick(func() { p.state.request(false, ReasonClosePress) })
}

// Title returns a heading element that labels the popover popup.
// Call it inside Attach's callback.
func (p PopoverParts) Title(text string) ui.Element {
	el := ui.Text(text).Role(ui.RoleHeading)
	p.state.panel.LabelledBy(el)
	return el
}

// Description returns a text element that describes the popover popup.
// Call it inside Attach's callback.
func (p PopoverParts) Description(text string) ui.Element {
	el := ui.Text(text)
	p.state.panel.DescribedBy(el)
	return el
}

// Placed returns the actual resolved placement of the popover panel (including
// flip fallback) for orienting an arrow or directional motion. Read it in
// a binding to follow layout changes. It is zero while the panel is unmounted.
func (p PopoverParts) Placed() ui.Placement {
	return p.state.placed.Get()
}

func attachedMotion(motion Motion, build func(ui.Element)) func(ui.Element) {
	var exit overlayExit
	return func(panel ui.Element) {
		panel.BaseStyle(motion.Attr(), exit.enter(panel, motion.Transition))
		build(panel)
	}
}

// Attach anchors the popover panel to anchor by directly reusing
// ui.PopoverBase. MyGo retires an attached panel's direct children
// separately. Apply FadeMotion().Attr() to a child to fade its subtree
// out with the panel. The same applies to PreviewCard and native tooltips.
func (p PopoverParts) Attach(anchor ui.Element, fn func(popup ui.Element)) {
	st := p.state
	if st.opts.OpenOnHover {
		ui.OnCleanup(st.stopTimer)
	}
	target := st.open
	if st.opts.OnOpenChange != nil {
		target = refusableProxy(st.open, func() bool {
			return st.request(false, ReasonDismiss)
		})
	}
	var place []ui.Placement
	if st.opts.Placement != (ui.Placement{}) {
		place = []ui.Placement{st.opts.Placement}
	}
	parent := enclosingOverlay()
	ui.PopoverBase(anchor, target, attachedMotion(PopupMotion(), func(panel ui.Element) {
		defer pushOverlay(&overlayLayer{
			parent: overlayParent(parent, anchor), panel: panel, modal: st.opts.Modal,
			close: func() bool { return st.request(false, ReasonDismiss) },
		})()
		if st.opts.Modal {
			panel.Modal()
		}
		if st.opts.OpenOnHover {
			panel.OnHover(func(in bool) {
				st.hoverPane = in
				if in {
					st.stopTimer()
				} else if !st.hoverTrig.Peek() {
					st.scheduleHover(false)
				}
			})
		}
		st.panel = panel
		ui.Watch(panel.AttachedPlacement, func(place, _ ui.Placement) {
			st.placed.Set(place)
		})
		ui.OnCleanup(func() {
			st.stopTimer()
			st.hoverPane = false
			st.panel = ui.Element{}
			st.placed.Set(ui.Placement{})
		})
		fn(panel)
	}), place...)
}

// TooltipOptions configures a headless Tooltip.
type TooltipOptions struct {
	// Placement positions the tooltip relative to its anchor.
	Placement ui.Placement
	// FollowAxes makes the tooltip follow the pointer along Horizontal,
	// Vertical, or both axes. Empty disables tracking.
	FollowAxes []s.Axis
	// Disabled suppresses opening the tooltip when returning true.
	Disabled func() bool
	// Open optionally controls the tooltip via an external signal.
	// When nil, MyGo's native ui.TooltipBase manages hover delay,
	// warm grouping across sibling tooltips, keyboard focus, Escape, click,
	// and scroll dismissal.
	Open *ui.Signal[bool]
	// Hovered supplies a reactive hover state for a controlled tooltip when
	// the anchor already handles OnHover. Set a signal in that handler and
	// pass its Get here. If omitted, Tooltip installs OnHover itself.
	Hovered func() bool
	// OnAnchorMove runs alongside controlled FollowAxes tracking. Supply
	// the anchor's pointer move handler here when sharing that callback.
	OnAnchorMove func(x, y float32)
	// Delay is the hover open delay when Open is non-nil (default 600ms).
	Delay time.Duration
	// CloseDelay is the hover close delay when Open is non-nil (default 0).
	CloseDelay time.Duration
	// CloseOnClick closes a controlled tooltip when the anchor is clicked.
	// Nil defaults to true.
	CloseOnClick *bool
	// OnOpenChange observes and can cancel transitions when Open is non-nil.
	OnOpenChange func(open bool, details *ChangeDetails)
}

// Tooltip attaches an unstyled tooltip to anchor.
//
// When opts.Open is nil, Tooltip directly reuses ui.TooltipBase; note that
// fn must add at least one child element to tip, otherwise MyGo falls back to
// its themed dark tooltip. When opts.Open is non-nil, Tooltip drives a
// controlled tooltip with a pointer-transparent attachment. The child
// passed to fn is the visible tip. AttachedPlacement describes the
// attachment origin and does not report the child’s resolved side.
// MyGo has one handler per hover and pointer move event. To compose
// controlled tooltips with other handlers, use Hovered and OnAnchorMove.
func Tooltip[V ui.StringValue](anchor ui.Element, text V, fn func(tip ui.Element), options ...TooltipOptions) {
	var opts TooltipOptions
	if len(options) > 0 {
		opts = options[0]
	}
	build := func(tip ui.Element) {
		if fn != nil {
			fn(tip)
		}
	}
	if opts.Open != nil {
		controlledTooltip(anchor, text, build, opts)
		return
	}
	render := attachedMotion(TooltipMotion(), build)
	if opts.Placement != (ui.Placement{}) {
		anchor.TooltipPlacement(opts.Placement)
	}
	if len(opts.FollowAxes) > 0 {
		anchor.TooltipFollowsPointer(opts.FollowAxes...)
	}
	if opts.Disabled != nil {
		// MyGo's TooltipBase suppresses opening when the bound description is empty.
		readText := stringReader(text)
		ui.TooltipBase(anchor, func() string {
			if opts.Disabled() {
				return ""
			}
			return readText()
		}, render)
		return
	}
	ui.TooltipBase(anchor, text, render)
}

func stringReader[V ui.StringValue](v V) func() string {
	switch x := any(v).(type) {
	case string:
		return func() string { return x }
	case *ui.Signal[string]:
		return x.Get
	case *ui.Memo[string]:
		return x.Get
	case func() string:
		return x
	default:
		return func() string { return "" }
	}
}

func controlledTooltip[V ui.StringValue](anchor ui.Element, text V, fn func(tip ui.Element), opts TooltipOptions) {
	c := ui.Current()
	open := opts.Open
	delay := normalizeDelay(opts.Delay, defaultTooltipDelay)
	closeDelay := normalizeDelay(opts.CloseDelay, 0)
	closeOnClick := boolDefault(opts.CloseOnClick, true)

	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stop)
	// External changes supersede a pending hover request in either direction.
	ui.Watch(open.Get, func(_, _ bool) { stop() })

	request := func(next bool, reason ChangeReason) {
		stop()
		if opts.Disabled != nil && next && opts.Disabled() {
			return
		}
		if open.Peek() == next {
			return
		}
		if opts.OnOpenChange != nil {
			d := &ChangeDetails{Reason: reason}
			opts.OnOpenChange(next, d)
			if d.Canceled() {
				return
			}
		}
		open.Set(next)
	}

	schedule := func(next bool, wait time.Duration, reason ChangeReason) {
		stop()
		if opts.Disabled != nil && next && opts.Disabled() {
			return
		}
		if wait <= 0 {
			request(next, reason)
			return
		}
		cancel = c.After(wait, func() {
			cancel = nil
			request(next, reason)
		})
	}

	anchor.Description(text)
	ui.Watch(anchor.Focused, func(in, prev bool) {
		if in != prev {
			request(in, ReasonTriggerFocus)
		}
	})

	var point *ui.Signal[tooltipPointer]
	if len(opts.FollowAxes) > 0 {
		point = ui.NewSignal(tooltipPointer{})
		anchor.OnPointerMove(func(x, y float32) {
			wx, wy := anchor.LocalToWindow(x, y)
			point.Set(tooltipPointer{ui.Point{X: wx, Y: wy}, true})
			if opts.OnAnchorMove != nil {
				opts.OnAnchorMove(x, y)
			}
		})
	}
	hover := func(in bool) {
		if in {
			schedule(true, delay, ReasonTriggerHover)
		} else {
			if point != nil {
				point.Set(tooltipPointer{})
			}
			if !anchor.FocusVisible() {
				schedule(false, closeDelay, ReasonTriggerHover)
			}
		}
	}
	if opts.Hovered == nil {
		anchor.OnHover(hover)
	} else {
		ui.Watch(opts.Hovered, func(in, prev bool) {
			if in || prev {
				hover(in)
			}
		})
	}
	if closeOnClick {
		// OnPointer chains with any caller-supplied OnClick on anchor.
		anchor.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress {
				request(false, ReasonTriggerPress)
			}
		})
	}

	place := opts.Placement
	if place.Side == 0 {
		place.Side = ui.SideTop
	}
	if place.Align == 0 {
		place.Align = s.Center
	}
	// MyGo consumes hits anywhere inside an attached panel, even with
	// IgnoreInput. Attach a zero-size origin so the visible child moves
	// with the anchor during layout and the pointer passes through.
	var exit overlayExit
	motion := TooltipMotion()
	ui.Watch(open.Get, func(visible, _ bool) {
		if !visible {
			return
		}
		initial := ui.NewSignal(true)
		ui.AttachTo(anchor, ui.Placement{EdgeMargin: -1}, func(origin ui.Element) {
			origin.IgnoreInput(true)
			layout := &tooltipLayout{origin: origin, anchor: anchor, place: place, axes: opts.FollowAxes}
			origin.Placer(layout)
			layout.tip = ui.Box().Role(ui.RoleTooltip).
				OverlayShortcut(0, ui.KeyEscape, func() { request(false, ReasonEscapeKey) })
			// Virtual children skip MyGo's automatic Enter. Establish the
			// initial pose before transitioning the visible tip to rest.
			_, from := exit.resume(layout.tip, motion.Transition)
			layout.tip.BaseStyle(motion.Attr()).Style(s.When(initial.Get, s.Opacity(from)))
			layout.tip.Children(func() { fn(layout.tip) })
			layout.Place(0, 0)
			if point != nil {
				ui.Watch(point.Get, func(p, _ tooltipPointer) {
					layout.pointer = p
					origin.Relayout()
				})
			}
			ui.AfterFrame(func() {
				if anchor.Bounds() != layout.lastAnchor || c.Root().LayoutBounds() != layout.window {
					origin.Relayout()
				}
			})
		})
		initial.Set(false)
	})
}

type tooltipPointer struct {
	ui.Point
	active bool
}

type tooltipLayout struct {
	origin, anchor, tip ui.Element
	place               ui.Placement
	axes                []s.Axis
	pointer             tooltipPointer
	lastAnchor, window  ui.Rect
}

func (*tooltipLayout) ContentSize() (float32, float32) { return 0, 0 }

func (l *tooltipLayout) Place(_, _ float32) {
	l.window = ui.Current().Root().LayoutBounds()
	width, height := l.window.W, l.window.H
	a := l.anchor.Bounds()
	l.lastAnchor = a
	if l.pointer.active {
		if slices.Contains(l.axes, s.Horizontal) {
			a.X, a.W = l.pointer.X, 0
		}
		if slices.Contains(l.axes, s.Vertical) {
			a.Y, a.H = l.pointer.Y, 0
		}
	}
	p := l.place
	margin := max(p.EdgeMargin, 0)
	if p.EdgeMargin == 0 {
		margin = 4
	}
	maxWidth := max(width-2*margin, 0)
	match := p.MatchWidth && a.W > 0
	if match {
		maxWidth = min(maxWidth, a.W)
	}
	w, h := l.tip.MeasureWithin(maxWidth, 1e30)
	w = min(w, maxWidth)
	if match {
		w = maxWidth
	}
	along := func(start, extent, size, limit float32, rtl bool) float32 {
		if p.Align == s.Center {
			start += (extent - size) / 2
		} else if (p.Align == s.End) != rtl {
			start += extent - size
		}
		return max(margin, min(start, limit-margin-size))
	}
	// Flip only if the preferred side is too small and the other has more room.
	beside := func(start, extent, size, limit float32, before bool) (float32, float32) {
		near := start - p.Offset - margin
		far := limit - margin - start - extent - p.Offset
		if before && size > near && far > near || !before && size > far && near > far {
			before = !before
		}
		if before {
			return start - p.Offset - size, max(near, 0)
		}
		return start + extent + p.Offset, max(far, 0)
	}
	var x, y float32
	if p.Side == ui.SideLeft || p.Side == ui.SideRight {
		x, _ = beside(a.X, a.W, w, width, p.Side == ui.SideLeft)
		// Keep the measured width when neither side fits. Narrowing it
		// here would rewrap the text after its height has been measured.
		x = max(margin, min(x, width-margin-w))
		h = min(h, max(height-2*margin, 0))
		y = along(a.Y, a.H, h, height, false)
	} else {
		var room float32
		y, room = beside(a.Y, a.H, h, height, p.Side == ui.SideTop)
		h = min(h, room)
		y = max(margin, y)
		var rtl bool
		l.anchor.Children(func() { rtl = ui.Untrack(ui.Current().Direction) == ui.RightToLeft })
		x = along(a.X, a.W, w, width, rtl)
	}
	origin := l.origin.LayoutBounds()
	l.tip.Place(x-origin.X, y-origin.Y, w, h)
}

// PreviewCardOptions configures a headless PreviewCard.
type PreviewCardOptions struct {
	// Placement positions the card relative to its trigger.
	Placement ui.Placement
	// Delay is how long hover/focus rests before opening (default 600ms;
	// negative opens immediately).
	Delay time.Duration
	// CloseDelay is how long the card stays open after leaving (default 300ms;
	// negative closes immediately).
	CloseDelay time.Duration
	// Open optionally controls the card via an external signal.
	Open *ui.Signal[bool]
	// OnOpenChange observes open state transitions.
	OnOpenChange func(open bool)
}

// PreviewCard attaches an unstyled hover/focus preview card to trigger by
// directly reusing ui.PreviewCardBase (including its safe-polygon pointer
// bridge, touch suppression, and non-tabbable supplementary semantics).
func PreviewCard(trigger ui.Element, fn func(panel ui.Element), options ...PreviewCardOptions) {
	var opts PreviewCardOptions
	if len(options) > 0 {
		opts = options[0]
	}
	open := opts.Open
	if open == nil && opts.OnOpenChange != nil {
		open = ui.NewSignal(false)
	}
	if opts.OnOpenChange != nil {
		prev := open.Peek()
		ui.Watch(open.Get, func(on, _ bool) {
			if on != prev {
				prev = on
				opts.OnOpenChange(on)
			}
		})
	}
	ui.PreviewCardBase(trigger, attachedMotion(PopupMotion(), fn), ui.PreviewCardOptions{
		Placement:  opts.Placement,
		Delay:      opts.Delay,
		CloseDelay: opts.CloseDelay,
		Open:       open,
	})
}

// ToastOptions configures a headless ToastViewport.
type ToastOptions struct {
	// SwipeDirection optionally attaches swipe-to-dismiss gestures onto each
	// toast's Root element. Zero disables swipe gestures.
	SwipeDirection SwipeDirection
}

// ToastParts wraps MyGo's ui.ToastParts with optional swipe gesture state.
type ToastParts struct {
	ui.ToastParts
	swipe *swipeDrag
}

// SwipeDismiss attaches an animated swipe to a custom toast surface instead
// of ToastOptions.SwipeDirection on Root. beforeClose runs at rest, before
// Dismiss, so a stack can update focus and order while the row is mounted.
func (t *ToastParts) SwipeDismiss(surface ui.Element, direction SwipeDirection, opts SwipeDismissOptions, beforeClose func()) {
	t.swipe = newSwipeDrag(ui.Current(), direction)
	t.swipe.animateDismiss(surface, opts, func() bool {
		if beforeClose != nil {
			beforeClose()
		}
		t.Dismiss()
		return true
	})
}

// Swiping reports whether this toast is currently being dragged.
// Returns nil until a swipe gesture is configured.
func (t ToastParts) Swiping() *ui.Signal[bool] {
	if t.swipe == nil {
		return nil
	}
	return t.swipe.swiping
}

// SwipeOffset returns the live drag offset in DIPs along SwipeDirection.
// Returns nil until a swipe gesture is configured.
func (t ToastParts) SwipeOffset() *ui.Signal[float32] {
	if t.swipe == nil {
		return nil
	}
	return t.swipe.offset
}

// SwipeProgress returns normalized 0..1 dismissal progress during a swipe.
// Returns nil until a swipe gesture is configured.
func (t ToastParts) SwipeProgress() *ui.Signal[float32] {
	if t.swipe == nil {
		return nil
	}
	return t.swipe.progress
}

// ToastViewport configures the window's unstyled toast viewport by directly
// reusing ui.ToastViewportBase. Use Context.Toast, Context.ToastAction,
// Context.AddToast, and Context.CloseToast to enqueue and dismiss toasts.
func ToastViewport(viewport func(v ui.Element), toast func(t ToastParts), options ...ToastOptions) {
	var opts ToastOptions
	if len(options) > 0 {
		opts = options[0]
	}
	ui.ToastViewportBase(viewport, func(base ui.ToastParts) {
		base.Root.BaseStyle(toastMotion)
		parts := ToastParts{ToastParts: base}
		if opts.SwipeDirection != 0 {
			dir := opts.SwipeDirection
			drag := newSwipeDrag(ui.Current(), dir)
			drag.on(base.Root)
			drag.scale = func() float32 { return dir.extent(base.Root.Bounds()) }
			drag.bounds = func() (lo, hi float32) {
				size := dir.extent(base.Root.Bounds())
				if size <= 0 {
					size = 96
				}
				if dir.sign() > 0 {
					return 0, size
				}
				return -size, 0
			}
			drag.release = func(pos, velocity float32) {
				size := dir.extent(base.Root.Bounds())
				threshold := size / 2
				if threshold <= 0 {
					threshold = 48
				}
				if dir.sign()*(pos+throwDistance(velocity)) > threshold {
					base.Dismiss()
				}
			}
			base.Root.Style(s.Dynamic(func() s.Attr {
				return dir.offsetAttr(drag.offset.Get())
			}))
			parts.swipe = drag
		}
		toast(parts)
	})
}
