package headless

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FloatingPanelParts is a non-modal tool window. The app owns its preferred
// bounds, so temporarily shrinking the window does not discard its geometry.
type FloatingPanelParts struct {
	DialogParts
	bounds  *ui.Signal[ui.Rect]
	minimum ui.Size
}

// FloatingPanel remains open when focus moves to the workspace underneath.
func FloatingPanel(open *ui.Signal[bool], bounds *ui.Signal[ui.Rect], minimum ui.Size) FloatingPanelParts {
	modal := false
	dialog := Dialog(open, DialogOptions{Modal: &modal, DisablePointerDismissal: true})
	return FloatingPanelParts{DialogParts: dialog, bounds: bounds, minimum: minimum}
}

func (p FloatingPanelParts) constrain(r ui.Rect, window *ui.Context) ui.Rect {
	size, in := window.Size().Get(), window.SafeArea().Get()
	right, bottom := size.Width-in.Right, size.Height-in.Bottom
	r.W = max(0, min(right-in.Left, max(p.minimum.Width, r.W)))
	r.H = max(0, min(bottom-in.Top, max(p.minimum.Height, r.H)))
	r.X = max(in.Left, min(r.X, right-r.W))
	r.Y = max(in.Top, min(r.Y, bottom-r.H))
	return r
}

// Portal builds a panel with independently placeable move and resize handles.
// The handles respond to arrow keys and Escape cancels an active drag.
func (p FloatingPanelParts) Portal(build func(panel, move, resize ui.Element)) {
	window := ui.Current()
	p.DialogParts.Portal(func(_, panel ui.Element) {
		panel.Style(s.Position(s.Absolute), s.Overflow(s.Clip), s.Dynamic(func() s.Attr {
			r := p.constrain(p.bounds.Get(), window)
			return s.Of(s.Left(r.X), s.Top(r.Y), s.Width(r.W), s.Height(r.H))
		}))
		move, resize := ui.Box().Focusable().Label("Move panel"), ui.Box().Focusable().Label("Resize panel")
		p.bindHandle(move, window, false)
		p.bindHandle(resize, window, true)
		build(panel, move, resize)
	})
}

func (p FloatingPanelParts) bindHandle(handle ui.Element, window *ui.Context, resize bool) {
	var origin ui.Point
	var start, preferred ui.Rect
	dragging := false
	apply := func(r ui.Rect, dx, dy float32) {
		if resize {
			size, in := window.Size().Peek(), window.SafeArea().Peek()
			r.W = min(size.Width-in.Right-r.X, r.W+dx)
			r.H = min(size.Height-in.Bottom-r.Y, r.H+dy)
		} else {
			r.X += dx
			r.Y += dy
		}
		p.bounds.Set(p.constrain(r, window))
	}
	current := func() ui.Rect { return p.constrain(p.bounds.Peek(), window) }
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				preferred = p.bounds.Peek()
				start, origin, dragging = current(), ev.Window, true
			}
		case ui.PointerMove:
			if dragging {
				apply(start, ev.Window.X-origin.X, ev.Window.Y-origin.Y)
			}
		case ui.PointerCancel:
			if dragging {
				p.bounds.Set(preferred)
			}
			dragging = false
		case ui.PointerRelease:
			dragging = false
		}
	}).OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyEscape:
			if !dragging {
				return false
			}
			dragging = false
			p.bounds.Set(preferred)
		case ui.KeyLeft:
			apply(current(), -8, 0)
		case ui.KeyRight:
			apply(current(), 8, 0)
		case ui.KeyUp:
			apply(current(), 0, -8)
		case ui.KeyDown:
			apply(current(), 0, 8)
		default:
			return false
		}
		return true
	})
}

// QuickPreview binds Space to a collection and keeps the selected key in
// sync while the user browses with arrow keys. Remove a key to close its preview.
func QuickPreview[K comparable](anchor ui.Element, keys func() []K, selected *ui.Signal[K], open *ui.Signal[bool], render func(panel ui.Element, key K)) {
	dialog := Dialog(open)
	window := ui.Current()
	anchor.OnKey(func(k ui.KeyEvent) bool {
		if k.Key != ui.KeySpace || k.Mods != 0 || !anchor.Focused() || window.FocusTakesText() || !slices.Contains(ui.Untrack(keys), selected.Peek()) {
			return false
		}
		return dialog.SetOpen(true)
	})
	ui.Watch(func() bool { return open.Get() && !slices.Contains(keys(), selected.Get()) }, func(invalid, _ bool) {
		if invalid {
			dialog.SetOpen(false)
		}
	})
	dialog.Portal(func(back, panel ui.Element) {
		back.Style(SafePadding(ui.Insets{}))
		panel.TabStop(false).AutoFocus().OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 || !panel.Focused() || window.FocusTakesText() {
				return false
			}
			switch k.Key {
			case ui.KeySpace:
				return dialog.SetOpen(false)
			case ui.KeyLeft, ui.KeyRight:
				list := ui.Untrack(keys)
				i := slices.Index(list, selected.Peek())
				if i < 0 {
					return false
				}
				if (k.Key == ui.KeyRight) != rightToLeft(panel) {
					i++
				} else {
					i--
				}
				if i >= 0 && i < len(list) {
					selected.Set(list[i])
				}
				return true
			}
			return false
		})
		ui.DynamicOn(selected.Get, func(key K) {
			if slices.Contains(ui.Untrack(keys), key) {
				render(panel, key)
			}
		})
	})
}
