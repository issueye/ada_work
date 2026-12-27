package headless

import (
	"github.com/Cyenoch/mygostack/selection"
	"github.com/egoist/mygo/ui"
)

// BoxSelection tracks mounted cells and keeps their geometry during an auto-scrolling drag.
type BoxSelection[K comparable] struct {
	model  *selection.Model[K]
	view   ui.Element
	cells  map[K]ui.Element
	drag   *boxGesture[K]
	scroll *ui.ScrollState
	loop   *ui.FrameLoop
}

type boxGesture[K comparable] struct {
	start, pointer ui.Point
	startY, lastY  float32
	visited        map[K]ui.Rect
	rect           ui.Rect
	before         []K
	focus          K
	hadFocus       bool
	additive       bool
}

// BoxSelect adds rectangular selection to a VirtualGrid using the same Multiple
// model. Register each cell with Item and the grid with Attach. A drag starts
// on a cell or in the gutter. Cmd (Ctrl off macOS) keeps the prior selection.
func BoxSelect[K comparable](model *selection.Model[K]) *BoxSelection[K] {
	return &BoxSelection[K]{model: model, cells: make(map[K]ui.Element)}
}

// AutoScroll enables vertical edge scrolling. Call it before Attach, which
// binds state to the viewport. The caller can also use state to scroll the grid.
func (b *BoxSelection[K]) AutoScroll(state *ui.ScrollState) *BoxSelection[K] {
	b.scroll = state
	return b
}

// Item registers a cell for its mounted lifetime, including keyed moves.
func (b *BoxSelection[K]) Item(key K, cell ui.Element) {
	b.cells[key] = cell
	cell.OnPointer(b.pointer)
	ui.OnCleanup(func() {
		if b.cells[key] == cell {
			delete(b.cells, key)
		}
	})
}

// Attach binds a viewport. paint optionally draws the clipped box over its cells.
func (b *BoxSelection[K]) Attach(view ui.Element, paint func(*ui.Painter, ui.Rect)) {
	b.view = view
	if b.scroll != nil {
		view.TrackScroll(b.scroll)
		b.loop = ui.OnFrame(b.step)
		b.loop.Stop()
		ui.OnCleanup(func() { b.drag = nil })
	}
	view.OnPointer(b.pointer)
	if paint != nil {
		view.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if b.drag != nil && !b.drag.rect.Empty() {
				box := b.drag.rect
				origin := view.Bounds()
				box.X += r.X - origin.X
				box.Y += r.Y - origin.Y
				paint(p, box)
			}
		})
	}
	view.OnKey(func(k ui.KeyEvent) bool {
		if k.Key != ui.KeyEscape || b.drag == nil {
			return false
		}
		b.cancel()
		return true
	})
}

func (b *BoxSelection[K]) cancel() {
	d := b.drag
	before := b.model.Set().PeekKeys()
	b.model.Replace(d.before...)
	if d.hadFocus {
		b.model.Focus(d.focus)
	} else {
		b.model.ClearFocus()
	}
	b.finish()
	notifyCollectionEdit(b.view, b.model.Set(), before)
}

func (b *BoxSelection[K]) finish() {
	if b.loop != nil {
		b.loop.Stop()
	}
	b.drag = nil
	b.view.Repaint()
}

func (b *BoxSelection[K]) pointer(ev ui.PointerEvent) {
	if ev.Button != 0 {
		return
	}
	if ev.Kind == ui.PointerPress {
		if ev.Clicks > 1 {
			return
		}
		focus, hadFocus := b.model.Focused()
		b.drag = &boxGesture[K]{
			start: ev.Window, before: b.model.Set().PeekKeys(),
			focus: focus, hadFocus: hadFocus, additive: ev.Mods&ui.Cmd != 0,
		}
		if b.scroll != nil {
			b.drag.startY = b.scroll.Y()
		}
		b.view.Focus()
		return
	}
	d := b.drag
	if d == nil {
		return
	}
	switch ev.Kind {
	case ui.PointerCancel:
		b.cancel()
	case ui.PointerRelease:
		if d.visited != nil && b.scroll.Y() != d.lastY {
			b.update()
		}
		b.finish()
	case ui.PointerMove:
		dx, dy := ev.Window.X-d.start.X, ev.Window.Y-d.start.Y
		if d.visited == nil && d.rect.Empty() && dx*dx+dy*dy < 16 {
			return
		}
		d.pointer = ev.Window
		b.update()
		if b.loop != nil && b.drag != nil {
			if b.speed() != 0 {
				b.loop.Start()
			} else {
				b.loop.Stop()
			}
		}
	}
}

// speed ramps up over the last 24 DIPs and stops at the native scroll limits.
func (b *BoxSelection[K]) speed() float32 {
	view := b.view.Bounds()
	edge := min(float32(24), view.H/2)
	y := b.drag.pointer.Y - view.Y
	switch {
	case y < edge && b.scroll.Y() > 0:
		return -30 * min(edge-y, edge)
	case y > view.H-edge && b.scroll.Y() < b.scroll.MaxY():
		return 30 * min(y-view.H+edge, edge)
	}
	return 0
}

func (b *BoxSelection[K]) step(frame ui.Frame) bool {
	if !b.view.Valid() {
		return false
	}
	// ScrollTo takes effect in layout. Hit-test the last presented frame.
	if b.scroll.Y() != b.drag.lastY {
		b.update()
		if b.drag == nil {
			return false // The change handler unmounted the grid.
		}
	}
	speed := b.speed()
	if speed == 0 {
		return false
	}
	delta := speed * min(float32(frame.Delta.Seconds()), .05)
	b.scroll.ScrollTo(b.scroll.X(), b.scroll.Y()+delta)
	return true
}

func (b *BoxSelection[K]) update() {
	d := b.drag
	view := b.view.Bounds()
	a, z := d.start, d.pointer
	if b.scroll != nil {
		d.lastY = b.scroll.Y()
		a.Y += d.startY - d.lastY
		z.Y = min(max(z.Y, view.Y), view.Y+view.H)
		if d.visited == nil {
			d.visited = make(map[K]ui.Rect)
		}
	}
	dx, dy := z.X-a.X, z.Y-a.Y
	rect := ui.Rect{X: min(a.X, z.X), Y: min(a.Y, z.Y), W: max(dx, -dx, 1), H: max(dy, -dy, 1)}
	d.rect = rect.Intersect(view)
	var keys []K
	if d.additive {
		keys = d.before
	}
	for k, cell := range b.cells {
		bounds := cell.Bounds()
		if bounds.Contains(d.pointer) && !bounds.Intersect(d.rect).Empty() {
			b.model.Focus(k)
		}
		if d.visited == nil {
			if !bounds.Intersect(d.rect).Empty() {
				keys = append(keys, k)
			}
		} else if !bounds.Intersect(view).Empty() {
			bounds.Y += d.lastY
			d.visited[k] = bounds
		}
	}
	// Keep all columns of visited rows so a sideways move can also expand
	// or shrink the selection after those rows have been unmounted.
	if d.visited != nil {
		rect.Y += d.lastY
		for k, bounds := range d.visited {
			if !bounds.Intersect(rect).Empty() {
				keys = append(keys, k)
			}
		}
	}
	before := b.model.Set().PeekKeys()
	b.model.Replace(keys...)
	b.view.Repaint()
	notifyCollectionEdit(b.view, b.model.Set(), before)
}
