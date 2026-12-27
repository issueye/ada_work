package headless

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DialogOptions configures a headless Dialog.
type DialogOptions struct {
	// Modal traps focus, blocks pointer input underneath, and hides background
	// content from assistive technology. Nil defaults to true (Base UI default).
	Modal *bool
	// DisablePointerDismissal prevents outside presses and, for non-modal
	// dialogs, focus leaving the popup from closing it.
	DisablePointerDismissal bool
	// DisableEscapeDismissal prevents Escape from closing the popup.
	DisableEscapeDismissal bool
	// OnOpenChange observes and can cancel open/close requests.
	OnOpenChange func(open bool, details *ChangeDetails)
}

// DialogParts composes an unstyled dialog around an external open signal.
// For default modal dialogs with outside and Escape dismissal, Portal directly
// reuses ui.DialogBase.
type DialogParts struct {
	state *dialogState
}

type dialogState struct {
	open            *ui.Signal[bool]
	opts            DialogOptions
	modal           bool
	role            ui.AccessRole
	motion          Motion
	popup           ui.Element
	setPopup        bool
	pressedTrigger  ui.Element
	triggerParent   *overlayLayer
	cancelDismissal func()
}

func (st *dialogState) content(fn func(backdrop, popup ui.Element)) func(ui.Element, ui.Element) {
	declared := enclosingOverlay()
	var scrim, panel overlayExit
	return func(backdrop, popup ui.Element) {
		parent := declared
		if parent == nil {
			parent = enclosingOverlay()
		}
		if st.triggerParent != nil && slices.Contains(overlayLayers[ui.Current()], st.triggerParent) {
			parent = st.triggerParent
		}
		st.triggerParent = nil
		layer := &overlayLayer{
			dialog: st, parent: parent, panel: popup, modal: st.modal,
			close: func() bool {
				return !st.opts.DisableEscapeDismissal && st.request(false, ReasonDismiss)
			},
		}
		defer pushOverlay(layer)()
		if !st.modal {
			// A lazily mounted control may open a child without taking focus.
			// Observe its input on the backdrop so the panel keeps its own hooks.
			backdrop.ObserveInput(func(ev ui.InputEvent) {
				switch ev.Kind {
				case ui.InputPointerDown, ui.InputPointerUp, ui.InputKeyDown, ui.InputKeyUp:
					layer.handlingInput = true
					ui.Current().After(0, func() { layer.handlingInput = false })
				}
			})
			popup.OnPressInside(func() {
				for current := layer; current != nil; current = current.parent {
					if current.dialog != nil {
						current.dialog.stopDismissal()
					}
				}
			})
		}
		if st.modal && !st.opts.DisableEscapeDismissal {
			// DialogBase copies only the panel's entry animation for both
			// directions of the backdrop fade.
			tr := st.motion.Transition
			tr.ExitDuration, tr.ExitEase = tr.Animation.Duration, tr.Animation.Ease
			backdrop.Style(scrim.enter(backdrop, tr))
			popup.BaseStyle(st.motion.Attr(), panel.enter(popup, st.motion.Transition))
		} else {
			backdrop.Style(scrim.enter(backdrop, FadeMotion().Transition))
			popup.BaseStyle(st.motion.Attr())
		}
		st.popup, st.setPopup = popup, true
		defer func() { st.setPopup = false }()
		popup.Children(func() { fn(backdrop, popup) })
	}
}

func (st *dialogState) layersAbove() []*overlayLayer {
	layers := overlayLayers[ui.Current()]
	return layers[slices.IndexFunc(layers, func(l *overlayLayer) bool { return l.dialog == st })+1:]
}

func (st *dialogState) covered() bool {
	for _, layer := range st.layersAbove() {
		if layer.modal || layer.inside(st) && layer.panel.FocusWithin() {
			return true
		}
	}
	return false
}

// Dialog creates an unstyled composable dialog controlled by open.
func Dialog(open *ui.Signal[bool], options ...DialogOptions) DialogParts {
	var opts DialogOptions
	if len(options) > 0 {
		opts = options[0]
	}
	return DialogParts{
		state: &dialogState{
			open:   open,
			opts:   opts,
			modal:  boolDefault(opts.Modal, true),
			role:   ui.RoleDialog,
			motion: DialogMotion(),
		},
	}
}

func (st *dialogState) request(next bool, reason ChangeReason) bool {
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

func (st *dialogState) trigger(label string) ui.Element {
	el := Button(label).
		HasPopup(ui.PopupDialog).
		Expanded(st.open.Get)
	el.OnClick(func() {
		opening := !st.open.Peek()
		if opening {
			st.triggerParent = overlayParent(nil, el)
		}
		if !st.request(opening, ReasonTriggerPress) || !opening {
			st.triggerParent = nil
		}
	})
	if !st.modal && !st.opts.DisablePointerDismissal {
		el.OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				st.pressedTrigger = el
			case ui.PointerRelease, ui.PointerCancel:
				st.pressedTrigger = ui.Element{}
			}
		})
		el.OnFocusLeave(st.focusLeft)
	}
	return el
}

// A press moves focus before MyGo dispatches OnPressInside/Outside.
// Give that press priority, even when the owner refuses dismissal.
func (st *dialogState) stopDismissal() {
	if st.cancelDismissal != nil {
		st.cancelDismissal()
		st.cancelDismissal = nil
	}
}

func (st *dialogState) focusLeft() {
	if !st.popup.Valid() || !st.open.Peek() {
		return
	}
	st.deferDismissal(ReasonDismiss)
}

// MyGo dispatches a parent's outside press before the nested popup's
// inside press. Let the latter cancel dismissal, including on static text.
func (st *dialogState) deferDismissal(reason ChangeReason) {
	st.stopDismissal()
	st.cancelDismissal = ui.Current().After(0, func() {
		st.cancelDismissal = nil
		if reason == ReasonDismiss && st.popup.FocusWithin() {
			return
		}
		if !st.covered() {
			st.request(false, reason)
		}
	})
}

func (st *dialogState) closeButton(label string) ui.Element {
	return Button(label).
		OnClick(func() { st.request(false, ReasonClosePress) })
}

func (st *dialogState) title(text string) ui.Element {
	el := ui.Text(text).Role(ui.RoleHeading)
	if st.setPopup {
		st.popup.LabelledBy(el)
	}
	return el
}

func (st *dialogState) description(text string) ui.Element {
	el := ui.Text(text)
	if st.setPopup {
		st.popup.DescribedBy(el)
	}
	return el
}

// Open returns the external open signal.
func (d DialogParts) Open() *ui.Signal[bool] { return d.state.open }

// SetOpen imperatively requests an open state change with ReasonImperative.
func (d DialogParts) SetOpen(open bool) bool { return d.state.request(open, ReasonImperative) }

// Trigger returns an unstyled button toggling the dialog.
func (d DialogParts) Trigger(label string) ui.Element { return d.state.trigger(label) }

// Close returns an unstyled button closing the dialog.
func (d DialogParts) Close(label string) ui.Element { return d.state.closeButton(label) }

// Title returns a heading element that labels the dialog popup.
// Call it inside Portal's callback.
func (d DialogParts) Title(text string) ui.Element { return d.state.title(text) }

// Description returns a text element that describes the dialog popup.
// Call it inside Portal's callback.
func (d DialogParts) Description(text string) ui.Element { return d.state.description(text) }

// Portal renders the dialog backdrop and popup into a top-level layer while
// open is true. DialogBase follows the popup's motion. Non-modal dialogs
// and dialogs with Escape disabled fade as a unit. Style the backdrop with
// ui.Animate(nil) to disable that fade.
func (d DialogParts) Portal(fn func(backdrop, popup ui.Element)) {
	st := d.state
	if st.modal && !st.opts.DisableEscapeDismissal {
		reason := ReasonDismiss
		if st.opts.DisablePointerDismissal {
			reason = ReasonEscapeKey
		}
		st.modalPortal(reason, fn)
		return
	}
	renderOverlayDialog(st, fn)
}

// DialogBase keeps focus on a refused dismissal and derives the backdrop
// transition from the final panel style, including Animate(nil).
func (st *dialogState) modalPortal(reason ChangeReason, fn func(backdrop, popup ui.Element)) {
	target := st.open
	if st.opts.OnOpenChange != nil {
		target = refusableProxy(st.open, func() bool {
			return st.request(false, reason)
		})
	}
	ui.DialogBase(target, st.content(func(backdrop, popup ui.Element) {
		if st.opts.DisablePointerDismissal {
			// A hit on the backdrop stays inside the layer in MyGo's pressOutside.
			backdrop.OnPointer(func(ui.PointerEvent) {})
		}
		popup.Role(st.role)
		fn(backdrop, popup)
	}))
}

func renderOverlayDialog(st *dialogState, fn func(backdrop, popup ui.Element)) {
	st.portal(s.Of(s.Align(s.Center), s.Justify(s.Center)), fn)
}

func (st *dialogState) portal(layout s.Attr, fn func(backdrop, popup ui.Element)) {
	content := st.content(func(backdrop, popup ui.Element) {
		backdrop.BaseStyle(fillStyle(), layout, fadeMotion)
		fn(backdrop, popup)
	})
	ui.Show(st.open.Get, func() {
		ui.Overlay(func() {
			// Overlay retires its direct children. Fade the whole subtree on
			// exit, even when the panel is nested inside a transparent backdrop.
			backdrop := ui.Box()
			if st.modal {
				backdrop.Modal()
			} else {
				// A full-window backdrop would hide the parent's hit from
				// OnPressInside even where a press reaches the parent.
				backdrop.PassThrough(true)
			}
			if !st.opts.DisableEscapeDismissal {
				backdrop.OverlayShortcut(0, ui.KeyEscape, func() {
					st.request(false, ReasonEscapeKey)
				})
			}
			backdrop.Children(func() {
				// Static content must take the hit even in a non-modal layer.
				popup := ui.Box().Role(st.role).OnClick(func() {})
				st.bindOutsideDismissal(backdrop, popup)
				content(backdrop, popup)
			})
		})
	})
}

func (st *dialogState) bindOutsideDismissal(backdrop, popup ui.Element) {
	if st.opts.DisablePointerDismissal {
		return
	}
	if st.modal {
		backdrop.OnClick(func() { st.request(false, ReasonOutsidePress) })
		return
	}
	popup.OnFocusLeave(st.focusLeft)
	popup.OnPressOutside(func() {
		st.stopDismissal()
		if st.pressedTrigger.Valid() || st.covered() {
			return
		}
		if len(st.layersAbove()) == 0 {
			st.request(false, ReasonOutsidePress)
			return
		}
		st.deferDismissal(ReasonOutsidePress)
	})
	ui.OnCleanup(st.stopDismissal)
}

// refusableProxy mirrors open onto a proxy signal so MyGo's refusable layer
// dismissal (DialogBase, PopoverBase) can be intercepted and canceled while
// keeping the layer mounted with its content and focus intact.
func refusableProxy(open *ui.Signal[bool], onDismiss func() bool) *ui.Signal[bool] {
	proxy := ui.NewSignal(open.Peek())
	ui.Watch(open.Get, func(on, _ bool) {
		if proxy.Peek() != on {
			proxy.Set(on)
		}
	})
	ui.Watch(proxy.Get, func(on, _ bool) {
		if !on && open.Peek() {
			if !onDismiss() {
				proxy.Set(true)
			}
		}
	})
	return proxy
}

// AlertDialogOptions configures a headless AlertDialog.
// Alert dialogs are always modal and never dismiss on outside pointer presses.
type AlertDialogOptions struct {
	// DisableEscapeDismissal prevents Escape from closing the alert dialog,
	// requiring an explicit action/close button or programmatic close.
	DisableEscapeDismissal bool
	// OnOpenChange observes and can cancel open/close requests.
	OnOpenChange func(open bool, details *ChangeDetails)
}

// AlertDialogParts composes an unstyled modal alert dialog that cannot be
// accidentally dismissed by clicking outside or on the backdrop.
type AlertDialogParts struct {
	state *dialogState
}

// AlertDialog creates an unstyled modal alert dialog controlled by open.
// Unlike Dialog, outside/backdrop clicks never close it, and its popup role is
// ui.RoleAlertDialog.
func AlertDialog(open *ui.Signal[bool], options ...AlertDialogOptions) AlertDialogParts {
	var opts AlertDialogOptions
	if len(options) > 0 {
		opts = options[0]
	}
	return AlertDialogParts{
		state: &dialogState{
			open: open,
			opts: DialogOptions{
				DisablePointerDismissal: true,
				DisableEscapeDismissal:  opts.DisableEscapeDismissal,
				OnOpenChange:            opts.OnOpenChange,
			},
			modal:  true,
			role:   ui.RoleAlertDialog,
			motion: DialogMotion(),
		},
	}
}

// Open returns the external open signal.
func (a AlertDialogParts) Open() *ui.Signal[bool] { return a.state.open }

// SetOpen imperatively requests an open state change with ReasonImperative.
func (a AlertDialogParts) SetOpen(open bool) bool { return a.state.request(open, ReasonImperative) }

// Trigger returns an unstyled button opening the alert dialog.
func (a AlertDialogParts) Trigger(label string) ui.Element { return a.state.trigger(label) }

// Close returns an unstyled button closing the alert dialog.
func (a AlertDialogParts) Close(label string) ui.Element { return a.state.closeButton(label) }

// Action binds a custom button to a close request. A canceled request
// suppresses the action. The callback observes the closed signal.
func (a AlertDialogParts) Action(button ui.Element, action func()) ui.Element {
	return button.OnClick(func() {
		if a.state.request(false, ReasonClosePress) && action != nil {
			action()
		}
	})
}

// Title returns a heading element that labels the alert dialog popup.
// Call it inside Portal's callback.
func (a AlertDialogParts) Title(text string) ui.Element { return a.state.title(text) }

// Description returns a text element that describes the alert dialog popup.
// Call it inside Portal's callback.
func (a AlertDialogParts) Description(text string) ui.Element { return a.state.description(text) }

// Portal renders the modal alert dialog backdrop and popup into a top-level
// layer while open is true. Clicking the backdrop blocks background input and
// does not close the dialog. With Escape disabled, the backdrop controls
// the fade for the entire dialog.
func (a AlertDialogParts) Portal(fn func(backdrop, popup ui.Element)) {
	if a.state.opts.DisableEscapeDismissal {
		renderOverlayDialog(a.state, fn)
		return
	}
	a.state.modalPortal(ReasonEscapeKey, fn)
}

// DrawerOptions configures a headless Drawer with swipe-to-dismiss gestures
// and optional snap points.
type DrawerOptions struct {
	// SwipeDirection sets the physical swipe direction used to dismiss.
	// Defaults to SwipeDown (matching Base UI).
	SwipeDirection SwipeDirection
	// SnapPoints lists resting extents along the swipe axis: values in (0, 1]
	// are fractions of the backdrop size; values > 1 are DIPs.
	SnapPoints []float32
	// SnapPoint optionally controls the active snap point index (0-based).
	SnapPoint *ui.Signal[int]
	// SnapToSequentialPoints prevents fast swipes from skipping snap points.
	SnapToSequentialPoints bool
	// OnSnapPointChange observes and can cancel snap point changes.
	OnSnapPointChange func(index int, details *ChangeDetails)
	// Modal traps focus and blocks outside interaction. Nil defaults to true.
	Modal *bool
	// DisablePointerDismissal prevents outside presses and, for non-modal
	// drawers, focus leaving the popup from closing it.
	DisablePointerDismissal bool
	// DisableEscapeDismissal prevents Escape from closing the drawer.
	DisableEscapeDismissal bool
	// DisableSwipe disables drag/swipe-to-dismiss gestures on the popup.
	DisableSwipe bool
	// SwipeDismiss animates the popup to rest before requesting dismissal.
	// DisableSwipe and SnapPoints take precedence.
	SwipeDismiss *SwipeDismissOptions
	// OnOpenChange observes and can cancel open/close requests.
	OnOpenChange func(open bool, details *ChangeDetails)
}

// DrawerParts composes an unstyled drawer with swipe gestures and optional snap
// points around an external open signal.
type DrawerParts struct {
	state *drawerState
}

type drawerState struct {
	dialogState
	dir        SwipeDirection
	snapPoints []float32
	snapPoint  *ui.Signal[int]
	seqSnap    bool
	onSnap     func(index int, details *ChangeDetails)
	noSwipe    bool
	dismiss    *SwipeDismissOptions
	drag       *swipeDrag
}

// Drawer creates an unstyled composable drawer controlled by open.
func Drawer(open *ui.Signal[bool], options ...DrawerOptions) DrawerParts {
	var opts DrawerOptions
	if len(options) > 0 {
		opts = options[0]
	}
	dir := opts.SwipeDirection
	if dir == 0 {
		dir = SwipeDown
	}
	snap := opts.SnapPoint
	if snap == nil {
		snap = ui.NewSignal(0)
	}
	c := ui.Current()
	st := &drawerState{
		dialogState: dialogState{
			open: open,
			opts: DialogOptions{
				Modal:                   opts.Modal,
				DisablePointerDismissal: opts.DisablePointerDismissal,
				DisableEscapeDismissal:  opts.DisableEscapeDismissal,
				OnOpenChange:            opts.OnOpenChange,
			},
			modal:  boolDefault(opts.Modal, true),
			role:   ui.RoleDialog,
			motion: DrawerMotion(dir),
		},
		dir:        dir,
		snapPoints: slices.Clone(opts.SnapPoints),
		snapPoint:  snap,
		seqSnap:    opts.SnapToSequentialPoints,
		onSnap:     opts.OnSnapPointChange,
		noSwipe:    opts.DisableSwipe,
		dismiss:    opts.SwipeDismiss,
		drag:       newSwipeDrag(c, dir),
	}
	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			st.drag.stop()
		}
	})
	return DrawerParts{state: st}
}

func (st *drawerState) requestSnap(index int, reason ChangeReason) bool {
	if len(st.snapPoints) == 0 || index < 0 || index >= len(st.snapPoints) {
		return false
	}
	if st.snapPoint.Peek() == index {
		return false
	}
	if st.onSnap != nil {
		d := &ChangeDetails{Reason: reason}
		st.onSnap(index, d)
		if d.Canceled() {
			return false
		}
	}
	st.snapPoint.Set(index)
	return true
}

func (st *drawerState) resolvedSnaps(container float32) (extents []float32, maxExt float32) {
	extents = make([]float32, len(st.snapPoints))
	for i, sp := range st.snapPoints {
		ext := sp
		if sp <= 1 {
			ext = sp * container
		}
		extents[i] = ext
		if ext > maxExt {
			maxExt = ext
		}
	}
	return extents, maxExt
}

// restOffset returns the signed DIP offset from the fully-open position for
// snap index i. Zero means at the largest snap point.
func (st *drawerState) restOffset(container float32, idx int) float32 {
	if len(st.snapPoints) == 0 || container <= 0 {
		return 0
	}
	extents, maxExt := st.resolvedSnaps(container)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(extents) {
		idx = len(extents) - 1
	}
	return st.dir.sign() * (maxExt - extents[idx])
}

// Open returns the external open signal.
func (d DrawerParts) Open() *ui.Signal[bool] { return d.state.open }

// SetOpen imperatively requests an open state change with ReasonImperative.
func (d DrawerParts) SetOpen(open bool) bool { return d.state.request(open, ReasonImperative) }

// SwipeDirection returns the configured dismissal swipe direction.
func (d DrawerParts) SwipeDirection() SwipeDirection { return d.state.dir }

// Dock positions the popup against the edge it swipes toward. Apply this
// attribute to the backdrop. cross aligns the popup along that edge.
func (d DrawerParts) Dock(cross s.Alignment) s.Attr {
	edge := s.End
	if d.state.dir.sign() < 0 {
		edge = s.Start
	}
	if d.state.dir.axis() == s.Horizontal {
		return s.Of(s.Align(edge), s.Justify(cross))
	}
	return s.Of(s.Align(cross), s.Justify(edge))
}

// SwipeOffset returns the live drag offset in DIPs along the swipe axis.
func (d DrawerParts) SwipeOffset() *ui.Signal[float32] { return d.state.drag.offset }

// SwipeProgress returns normalized 0..1 dismissal progress during a swipe.
func (d DrawerParts) SwipeProgress() *ui.Signal[float32] { return d.state.drag.progress }

// Swiping reports whether the user is currently dragging the drawer.
func (d DrawerParts) Swiping() *ui.Signal[bool] { return d.state.drag.swiping }

// SnapPoint returns the active snap point index signal.
func (d DrawerParts) SnapPoint() *ui.Signal[int] { return d.state.snapPoint }

// SetSnapPoint imperatively switches to snap point index with ReasonImperative.
func (d DrawerParts) SetSnapPoint(index int) bool {
	return d.state.requestSnap(index, ReasonImperative)
}

// Trigger returns an unstyled button toggling the drawer.
func (d DrawerParts) Trigger(label string) ui.Element { return d.state.trigger(label) }

// Close returns an unstyled button closing the drawer.
func (d DrawerParts) Close(label string) ui.Element { return d.state.closeButton(label) }

// Title returns a heading element that labels the drawer popup.
func (d DrawerParts) Title(text string) ui.Element { return d.state.title(text) }

// Description returns a text element that describes the drawer popup.
func (d DrawerParts) Description(text string) ui.Element { return d.state.description(text) }

// SwipeArea returns an unstyled element that opens the drawer when swiped in
// direction (defaults to the opposite of the drawer's dismissal SwipeDirection).
func (d DrawerParts) SwipeArea(direction ...SwipeDirection) ui.Element {
	st := d.state
	openDir := st.dir.opposite()
	if len(direction) > 0 && direction[0] != 0 {
		openDir = direction[0]
	}
	area := ui.Box()
	drag := newSwipeDrag(ui.Current(), openDir)
	drag.on(area)
	drag.release = func(pos, velocity float32) {
		if st.open.Peek() {
			return
		}
		if openDir.sign()*(pos+throwDistance(velocity)) >= 40 {
			st.request(true, ReasonSwipe)
		}
	}
	return area
}

// Portal renders the drawer backdrop and popup into a top-level layer while
// open is true, wiring swipe-to-dismiss and snap-point tracking onto popup.
// No colors, scrims, shadows, or fixed dimensions are applied.
// Non-modal drawers and drawers with Escape disabled fade as a unit using
// the backdrop's transition.
func (d DrawerParts) Portal(fn func(backdrop, popup ui.Element)) {
	st := d.state
	st.drawerPortal(func(backdrop, popup ui.Element) {
		st.bindSwipe(backdrop, popup)
		fn(backdrop, popup)
	})
}

// BottomSheet shares drawer dismissal but binds dragging only to its handle.
func (st *drawerState) drawerPortal(render func(backdrop, popup ui.Element)) {
	if st.modal && !st.opts.DisableEscapeDismissal {
		st.modalPortal(ReasonEscapeKey, func(backdrop, popup ui.Element) {
			// A clickable backdrop takes outside presses itself, leaving only
			// Escape to DialogBase's combined dismissal callback.
			if st.opts.OnOpenChange != nil && !st.opts.DisablePointerDismissal {
				popup.OnClick(func() {})
				st.bindOutsideDismissal(backdrop, popup)
			}
			// Restore the drawer's normal flow before applying user placement.
			backdrop.Style(s.Align(s.Stretch), s.Justify(s.Start))
			render(backdrop, popup)
		})
		return
	}
	st.portal(s.Of(), render)
}

func (st *drawerState) bindSwipe(backdrop, popup ui.Element) {
	if len(st.snapPoints) == 0 {
		if st.noSwipe {
			return
		}
		if st.dismiss != nil {
			st.drag.animateDismiss(popup, *st.dismiss, func() bool {
				return st.request(false, ReasonSwipe)
			})
			return
		}
	}
	popup.Style(s.Dynamic(func() s.Attr {
		var base float32
		if len(st.snapPoints) > 0 {
			box := backdrop.Size().Get()
			container := box.Height
			if st.dir.axis() == s.Horizontal {
				container = box.Width
			}
			base = st.restOffset(container, st.snapPoint.Get())
		}
		return st.dir.offsetAttr(base + st.drag.offset.Get())
	}))
	if !st.noSwipe {
		st.configureDrag(backdrop, popup)
		ui.OnCleanup(st.drag.stop)
	}
}

func (st *drawerState) configureDrag(backdrop, popup ui.Element) {
	sign := st.dir.sign()
	st.drag.on(popup)
	st.drag.scale = func() float32 {
		return st.dir.extent(popup.Bounds())
	}
	st.drag.bounds = func() (lo, hi float32) {
		container := st.dir.extent(backdrop.Bounds())
		size := st.dir.extent(popup.Bounds())
		if len(st.snapPoints) > 0 && container > 0 {
			cur := st.restOffset(container, st.snapPoint.Peek())
			_, maxExt := st.resolvedSnaps(container)
			if sign > 0 {
				return -cur, maxExt - cur
			}
			return -maxExt - cur, -cur
		}
		if size <= 0 {
			size = 96
		}
		if sign > 0 {
			return 0, size
		}
		return -size, 0
	}
	st.drag.release = func(pos, velocity float32) {
		container := st.dir.extent(backdrop.Bounds())
		if len(st.snapPoints) > 0 && container > 0 {
			st.releaseSnap(container, pos, velocity)
			return
		}
		size := st.dir.extent(popup.Bounds())
		threshold := size / 2
		if threshold <= 0 {
			threshold = 48
		}
		if sign*(pos+throwDistance(velocity)) > threshold {
			st.request(false, ReasonSwipe)
		}
	}
}

func (st *drawerState) releaseSnap(container, pos, velocity float32) {
	sign := st.dir.sign()
	extents, maxExt := st.resolvedSnaps(container)
	n := len(extents)
	curIdx := max(0, min(st.snapPoint.Peek(), n-1))
	curDist := maxExt - extents[curIdx]
	delta := sign * pos
	if !st.seqSnap {
		delta = sign * (pos + throwDistance(velocity))
	}
	target := curDist + delta

	points := make([]float32, n+1)
	for i := range n {
		points[i] = maxExt - extents[i]
	}
	points[n] = maxExt // dismiss point
	pick := nearestIndex(target, points)

	if st.seqSnap {
		// Map points sorted by distance from open to prevent skipping detents.
		order := make([]int, len(points))
		for i := range order {
			order[i] = i
		}
		slices.SortFunc(order, func(a, b int) int {
			switch {
			case points[a] < points[b]:
				return -1
			case points[a] > points[b]:
				return 1
			}
			return 0
		})
		curPos := slices.Index(order, curIdx)
		pickPos := slices.Index(order, pick)
		if pickPos > curPos+1 {
			pick = order[curPos+1]
		} else if pickPos < curPos-1 {
			pick = order[curPos-1]
		}
	}

	if pick == n {
		st.request(false, ReasonSwipe)
		return
	}
	st.requestSnap(pick, ReasonSwipe)
}
