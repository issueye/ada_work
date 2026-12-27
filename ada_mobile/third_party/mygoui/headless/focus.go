package headless

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// FocusScope groups related controls into one Tab stop. Restore returns to
// the last focused member, falling back to the first available member.
type FocusScope struct {
	Root  ui.Element
	items []ui.Element
	last  ui.Element
}

// NewFocusScope leaves arrow navigation to MyGo, including local RTL,
// nested text editors and disabled items. Register focus targets with Item.
func NewFocusScope(root ui.Element, axis ui.Orientation) *FocusScope {
	return &FocusScope{Root: root.FocusGroup(axis)}
}

// Item tracks a target until its row or component is disposed. Existing
// focus callbacks on the control are left intact.
func (f *FocusScope) Item(el ui.Element) ui.Element {
	f.items = append(f.items, el)
	ui.Watch(el.Focused, func(on, _ bool) {
		if on {
			f.last = el
		}
	})
	ui.OnCleanup(func() {
		if i := slices.Index(f.items, el); i >= 0 {
			f.items = slices.Delete(f.items, i, i+1)
		}
		if f.last == el {
			f.last = ui.Element{}
		}
	})
	return el
}

// Restore reports whether a member accepted focus.
func (f *FocusScope) Restore() bool {
	if f.last.Valid() {
		f.last.Focus()
		if f.last.Focused() {
			return true
		}
	}
	for _, el := range f.items {
		el.Focus()
		if el.Focused() {
			return true
		}
	}
	return false
}

// OverlayStack is the ordered set of Headless dialogs, drawers, popovers
// and menus in one window. Query it from handlers, such as a Back action.
type OverlayStack struct{ window *ui.Context }

type overlayLayer struct {
	dialog        *dialogState
	parent        *overlayLayer
	panel         ui.Element
	modal         bool
	building      bool
	handlingInput bool
	close         func() bool
}

// MyGo runs the layer callbacks on the UI thread. Each mounted layer owns
// one entry, even if the same controller is opened again during an exit.
var overlayLayers = make(map[*ui.Context][]*overlayLayer)

// Overlays returns the current window's stack.
func Overlays() OverlayStack { return OverlayStack{window: ui.Current()} }

// Capture the declaration site before the portal opens.
func enclosingOverlay() *overlayLayer {
	for _, layer := range slices.Backward(overlayLayers[ui.Current()]) {
		if layer.building || layer.handlingInput {
			return layer
		}
	}
	return nil
}

// Show can build the trigger after its enclosing panel has mounted. Only
// infer ownership when the trigger and panel contain the same focus.
func overlayParent(declared *overlayLayer, trigger ui.Element) *overlayLayer {
	if !ui.Untrack(trigger.FocusWithin) {
		return declared
	}
	for _, layer := range slices.Backward(overlayLayers[ui.Current()]) {
		if ui.Untrack(layer.panel.FocusWithin) {
			return layer
		}
	}
	return declared
}

func (l *overlayLayer) inside(dialog *dialogState) bool {
	for parent := l.parent; parent != nil; parent = parent.parent {
		if parent.dialog == dialog {
			return true
		}
	}
	return false
}

func pushOverlay(entry *overlayLayer) func() {
	window := ui.Current()
	entry.building = true
	overlayLayers[window] = append(overlayLayers[window], entry)
	ui.OnCleanup(func() {
		layers := overlayLayers[window]
		i := slices.Index(layers, entry)
		layers = slices.Delete(layers, i, i+1)
		if len(layers) == 0 {
			delete(overlayLayers, window)
		} else {
			overlayLayers[window] = layers
		}
	})
	return func() { entry.building = false }
}

// Depth counts mounted layers, excluding toasts and passive hints.
func (s OverlayStack) Depth() int { return len(overlayLayers[s.window]) }

// DismissTop requests dismissal of one layer. A locked or canceled layer
// blocks the request without passing it to the layer below.
func (s OverlayStack) DismissTop() bool {
	stack := overlayLayers[s.window]
	return len(stack) > 0 && stack[len(stack)-1].close()
}
