package headless

import (
	"fmt"
	"math"
	"runtime"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// FlyoutOptions configures NewFlyout / FlyoutHost.
type FlyoutOptions struct {
	Parent              *mygo.Window
	Tray                *mygo.Tray
	Anchor              mygo.Rectangle
	AnchorFunc          func() mygo.Rectangle
	Placement           mygo.Placement
	Gap                 int
	Width, Height       int
	FitContent          bool
	MinWidth, MinHeight int
	MaxWidth, MaxHeight int
	Focusable           bool
	DismissOnBlur       bool
	Hidden              bool
	Panel               bool
	Vibrancy            mygo.Vibrancy
	CornerRadius        int
	Content             mygo.Content
}

func (o FlyoutOptions) standalonePanel() bool {
	return o.Panel && o.Parent == nil && o.Tray == nil
}

// flyoutWindow is the minimal window surface FlyoutHost relies on, satisfied
// directly by *mygo.Window so lifecycle logic stays testable without OS windows.
type flyoutWindow interface {
	IsDestroyed() bool
	IsVisible() bool
	SetAnchor(mygo.Rectangle)
	Show()
	ShowInactive()
	Hide()
	Close()
	OnClose(func(*mygo.CloseEvent)) func()
	OnBlur(func()) func()
}

// FlyoutHost manages a native OS-level flyout or floating panel window with
// dynamic anchor repositioning before Show and configurable blur-dismissal.
type FlyoutHost struct {
	window        *mygo.Window
	ctrl          flyoutWindow
	anchorFunc    func() mygo.Rectangle
	anchor        mygo.Rectangle
	trayAnchored  bool
	dismissOnBlur atomic.Bool
	explicitClose atomic.Bool
}

// ValidateFlyoutOptions validates flyout options without creating any native
// window or panicking inside mygo.NewFlyout.
func ValidateFlyoutOptions(options FlyoutOptions) error {
	if runtime.GOOS == "js" {
		return fmt.Errorf("mygoui: native flyouts are unavailable on WebAssembly")
	}
	if options.Parent != nil && options.Tray != nil {
		return fmt.Errorf("mygoui: flyout cannot have both Parent and Tray")
	}
	if options.Parent == nil && options.Tray == nil && !options.Panel {
		return fmt.Errorf("mygoui: flyout requires Parent, Tray, or a standalone Panel")
	}
	if options.standalonePanel() && options.Content != nil && options.FitContent {
		return fmt.Errorf("mygoui: native panel content requires a fixed size")
	}
	if !options.FitContent && (options.Width <= 0 || options.Height <= 0) {
		return fmt.Errorf("mygoui: flyout Width and Height must be positive when FitContent is false")
	}
	if !isValidFlyoutPlacement(options.Placement) {
		return fmt.Errorf("mygoui: unknown flyout placement %q", options.Placement)
	}
	return nil
}

// KeepLastFlyoutAnchor adapts a dynamic anchor that reports a zero rectangle
// while layout is unavailable. Use the original callback directly when zero
// is an explicit point at the parent origin.
func KeepLastFlyoutAnchor(initial mygo.Rectangle, read func() mygo.Rectangle) func() mygo.Rectangle {
	if read == nil {
		return nil
	}
	return func() mygo.Rectangle {
		if latest := read(); latest != (mygo.Rectangle{}) {
			initial = latest
		}
		return initial
	}
}

// NewFlyout creates a native OS-level flyout (or floating Panel when Panel is
// true without Parent/Tray). Calling Show dynamically refreshes AnchorFunc (or
// Tray bounds) before presenting so hidden-at-creation flyouts never drift
// onto the primary display center across multi-monitor moves.
func NewFlyout(options FlyoutOptions) (*FlyoutHost, error) {
	if err := ValidateFlyoutOptions(options); err != nil {
		return nil, err
	}

	if !mygo.App.IsReady() {
		return nil, fmt.Errorf("mygoui: create flyouts after the application is ready")
	}
	if options.Content == nil && !mygo.WebViewAvailable() {
		return nil, fmt.Errorf("mygoui: provide native flyout content when no webview is available")
	}
	if options.Parent != nil && options.Parent.IsDestroyed() {
		return nil, fmt.Errorf("mygoui: flyout parent was destroyed")
	}
	width, height := options.Width, options.Height
	if width <= 0 {
		width = 240
	}
	if height <= 0 {
		height = 200
	}
	if options.standalonePanel() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Width:             width,
			Height:            height,
			FitContent:        options.FitContent,
			MinWidth:          options.MinWidth,
			MinHeight:         options.MinHeight,
			MaxWidth:          options.MaxWidth,
			MaxHeight:         options.MaxHeight,
			UseContentSize:    true,
			Frameless:         true,
			Transparent:       true,
			Panel:             true,
			Hidden:            options.Hidden,
			Vibrancy:          options.Vibrancy,
			CornerRadius:      options.CornerRadius,
			DisableResize:     true,
			DisableMinimize:   true,
			DisableMaximize:   true,
			DisableFullScreen: true,
			Content:           options.Content,
		})
		return attachFlyoutHost(win, options), nil
	}

	if options.Parent != nil && options.AnchorFunc != nil {
		options.Anchor = options.AnchorFunc()
	}
	win := mygo.NewFlyout(mygo.FlyoutOptions{
		Parent:       options.Parent,
		Tray:         options.Tray,
		Anchor:       options.Anchor,
		Placement:    options.Placement,
		Gap:          options.Gap,
		Width:        width,
		Height:       height,
		FitContent:   options.FitContent,
		MinWidth:     options.MinWidth,
		MinHeight:    options.MinHeight,
		MaxWidth:     options.MaxWidth,
		MaxHeight:    options.MaxHeight,
		Focusable:    options.Focusable || options.DismissOnBlur,
		Hidden:       options.Hidden,
		Shadow:       true,
		Vibrancy:     options.Vibrancy,
		CornerRadius: options.CornerRadius,
		Content:      options.Content,
	})
	return attachFlyoutHost(win, options), nil
}

func attachFlyoutHost(ctrl flyoutWindow, options FlyoutOptions) *FlyoutHost {
	raw, _ := ctrl.(*mygo.Window)
	host := &FlyoutHost{
		window:       raw,
		ctrl:         ctrl,
		anchorFunc:   options.AnchorFunc,
		anchor:       options.Anchor,
		trayAnchored: options.Tray != nil,
	}
	host.dismissOnBlur.Store(options.DismissOnBlur)

	if options.standalonePanel() {
		host.anchorFunc = nil
		host.anchor = mygo.Rectangle{}
		ctrl.OnBlur(func() {
			if host.dismissOnBlur.Load() && !host.explicitClose.Load() {
				host.Hide()
			}
		})
		return host
	}

	focusable := options.Focusable || options.DismissOnBlur
	if focusable {
		ctrl.OnClose(func(e *mygo.CloseEvent) {
			if host.explicitClose.Load() || e.Quitting {
				return
			}
			e.PreventDefault()
			if host.dismissOnBlur.Load() {
				ctrl.Hide()
			}
		})
	}
	return host
}

func isValidFlyoutPlacement(p mygo.Placement) bool {
	switch p {
	case "",
		mygo.PlacementBottomStart, mygo.PlacementBottom, mygo.PlacementBottomEnd,
		mygo.PlacementTopStart, mygo.PlacementTop, mygo.PlacementTopEnd,
		mygo.PlacementRightStart, mygo.PlacementRight, mygo.PlacementRightEnd,
		mygo.PlacementLeftStart, mygo.PlacementLeft, mygo.PlacementLeftEnd:
		return true
	default:
		return false
	}
}

// Window returns the underlying *mygo.Window.
func (h *FlyoutHost) Window() *mygo.Window {
	if h == nil {
		return nil
	}
	return h.window
}

// SetDismissOnBlur controls dismissal for panels and focusable flyouts.
// MyGo reports outside presses and unhandled Escape through the same OnClose
// event. Wayland can dismiss a flyout regardless of this setting.
func (h *FlyoutHost) SetDismissOnBlur(dismiss bool) {
	if h != nil {
		h.dismissOnBlur.Store(dismiss)
	}
}

// Reposition recalculates anchor bounds and updates the flyout's screen placement.
func (h *FlyoutHost) Reposition() {
	if h == nil || h.ctrl == nil || h.ctrl.IsDestroyed() {
		return
	}
	switch {
	case h.trayAnchored:
		h.ctrl.SetAnchor(mygo.Rectangle{})
	case h.anchorFunc != nil:
		h.ctrl.SetAnchor(h.anchorFunc())
	case h.anchor != (mygo.Rectangle{}):
		h.ctrl.SetAnchor(h.anchor)
	}
}

// Show refreshes the anchor placement for the current display/bounds and shows the flyout.
func (h *FlyoutHost) Show() {
	if h == nil || h.ctrl == nil || h.ctrl.IsDestroyed() {
		return
	}
	h.Reposition()
	h.ctrl.Show()
}

// ShowInactive refreshes the anchor placement and shows the flyout without taking focus.
func (h *FlyoutHost) ShowInactive() {
	if h == nil || h.ctrl == nil || h.ctrl.IsDestroyed() {
		return
	}
	h.Reposition()
	h.ctrl.ShowInactive()
}

// Hide hides the flyout while keeping its window state intact.
func (h *FlyoutHost) Hide() {
	if h != nil && h.ctrl != nil && !h.ctrl.IsDestroyed() {
		h.ctrl.Hide()
	}
}

// Toggle shows the flyout if hidden, or hides it if visible.
func (h *FlyoutHost) Toggle() {
	if h == nil || h.ctrl == nil || h.ctrl.IsDestroyed() {
		return
	}
	if h.ctrl.IsVisible() {
		h.Hide()
		return
	}
	h.Show()
}

// Close explicitly closes the flyout regardless of DismissOnBlur.
func (h *FlyoutHost) Close() {
	if h == nil || h.ctrl == nil || h.ctrl.IsDestroyed() {
		return
	}
	h.explicitClose.Store(true)
	defer h.explicitClose.Store(false)
	h.ctrl.Close()
}

// FlyoutAnchor converts an element's committed Bounds from view DIPs into
// parent-window DIPs scaled by the current UI zoom factor, ready for
// FlyoutOptions.Anchor or Window.SetAnchor.
func FlyoutAnchor(anchor ui.Element) mygo.Rectangle {
	if !anchor.Valid() {
		return mygo.Rectangle{}
	}
	return scaleAnchorRect(anchor.Bounds(), ui.Current().Zoom())
}

func scaleAnchorRect(r ui.Rect, zoom float32) mygo.Rectangle {
	z := float64(max(zoom, 0.25))
	x := math.Floor(float64(r.X) * z)
	y := math.Floor(float64(r.Y) * z)
	right := math.Ceil(float64(r.X+r.W) * z)
	bottom := math.Ceil(float64(r.Y+r.H) * z)
	return mygo.Rectangle{
		X:      int(x),
		Y:      int(y),
		Width:  max(0, int(right-x)),
		Height: max(0, int(bottom-y)),
	}
}
