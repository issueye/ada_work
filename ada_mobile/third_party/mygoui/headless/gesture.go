package headless

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

// LongPress makes a button with a secondary action. Touch uses the system
// hold delay. Mouse and pen holds cancel after eight DIPs of movement.
func LongPress(label string, tap, hold func()) ui.Element {
	c := ui.Current()
	var origin ui.Point
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stop)
	var consumed bool
	button := Button(label).OnLongPress(hold).OnShortcut(ui.Shift, ui.KeyF10, hold).OnShortcut(0, ui.KeyContextMenu, hold)
	button.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			stop()
			consumed = false
			if ev.Button != 0 || ev.Pointer == ui.PointerTouch {
				return
			}
			origin = ev.Window
			cancel = c.After(500*time.Millisecond, func() {
				cancel = nil
				consumed = true
				hold()
			})
		case ui.PointerMove:
			if cancel != nil && (abs32(ev.Window.X-origin.X) > 8 || abs32(ev.Window.Y-origin.Y) > 8) {
				stop()
				consumed = true
			}
		case ui.PointerCancel:
			stop()
			consumed = false
		case ui.PointerRelease:
			stop()
			if consumed {
				c.After(0, func() { consumed = false })
			}
		}
	})
	return button.OnClick(func() {
		if !consumed {
			tap()
		}
	})
}

// PullToRefresh binds a scroll container and returns the same request for
// a visible refresh button. Set refreshing to false when the work finishes.
func PullToRefresh(view ui.Element, refreshing *ui.Signal[bool], refresh func()) func() {
	request := func() {
		if refreshing.Peek() {
			return
		}
		refreshing.Set(true)
		refresh()
	}
	// MyGo sets refreshing before invoking the touch callback.
	view.PullToRefresh(refreshing, refresh).Busy(refreshing).Focusable().OnShortcut(0, ui.KeyF5, request)
	return request
}

// PanZoom shares a single transform between MyGo's pinch, drag and double
// tap gestures and keyboard navigation. Size the returned viewport.
func PanZoom(label string, z *ui.Signal[mobile.Zoom], options mobile.ZoomOptions, content func()) ui.Element {
	if options.Min <= 0 {
		options.Min = 1
	}
	if options.Max <= 0 {
		options.Max = 4
	}
	options.Max = max(options.Min, options.Max)
	scale := func(v mobile.Zoom) float32 {
		if v.Scale == 0 {
			return 1
		}
		return v.Scale
	}
	view := mobile.Zoomable(z, options, content).Focusable().Label(label).Value(func() string {
		return fmt.Sprintf("%.0f%%", scale(z.Get())*100)
	})
	return view.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 && !(k.Mods == ui.Shift && k.Key == ui.KeyEqual) {
			return false
		}
		v := z.Peek()
		old := scale(v)
		v.Scale = old
		switch k.Key {
		case ui.KeyEqual:
			v.Scale *= 1.25
		case ui.KeyMinus:
			v.Scale /= 1.25
		case ui.Key0:
			v = mobile.Zoom{Scale: 1}
		case ui.KeyLeft:
			v.X += 32
		case ui.KeyRight:
			v.X -= 32
		case ui.KeyUp:
			v.Y += 32
		case ui.KeyDown:
			v.Y -= 32
		default:
			return false
		}
		v.Scale = max(options.Min, min(v.Scale, options.Max))
		b := view.Bounds()
		bound := func(pos, extent float32) float32 {
			limit := max(0, extent*(v.Scale-1)/2)
			return max(-limit, min(limit, pos*v.Scale/old))
		}
		v.X, v.Y = bound(v.X, b.W), bound(v.Y, b.H)
		z.Set(v)
		return true
	})
}
