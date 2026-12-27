package headless

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CollapsibleParts adds default panel motion to MyGo's disclosure.
type CollapsibleParts struct {
	*ui.CollapsibleParts
	open *ui.Signal[bool]
}

// Panel builds a column on expansion. Use Motion.Apply to replace the preset
// or panel.Style(ui.Animate(nil)) for instant expansion and collapse.
func (p *CollapsibleParts) Panel(fn func(ui.Element)) {
	Show(p.open.Get, func() {
		panel := ui.Column().BaseStyle(s.NoShrink(true), disclosureMotion)
		panel.Children(func() { fn(panel) })
	})
}

// Hidden removes layout, focus and accessibility immediately, without a
// native exit. Bind opacity too so retained elements fade back into view.
func fadeOnShow(el ui.Element, hidden func() bool) ui.Element {
	return el.BaseStyle(fadeMotion).Style(s.When(hidden, s.Opacity(0))).Hidden(hidden)
}

// Collapsible returns a disclosure trigger and a lazily mounted panel.
func Collapsible(open *ui.Signal[bool], label string) *CollapsibleParts {
	return disclosure(ui.CollapsibleBase(open), open, label)
}

func disclosure(parts *ui.CollapsibleParts, open *ui.Signal[bool], label string) *CollapsibleParts {
	parts.Trigger.BaseStyle(controlRowStyle).Label(label)
	return &CollapsibleParts{parts, open}
}

// AccordionParts groups disclosures with arrow, Home and End navigation.
type AccordionParts[K comparable] struct {
	Root  ui.Element
	base  *ui.AccordionParts
	model ToggleSelection[K]
}

// Accordion takes a selection of open keys. Sync the model before use.
// Use selection.Single for exclusive panels, or Multiple for independent
// panels. Set DisallowEmpty to require an open panel.
func Accordion[K comparable](open ToggleSelection[K], label string) AccordionParts[K] {
	base := ui.AccordionBase()
	return AccordionParts[K]{base.Root.Label(label), base, open}
}

// Item makes a trigger in Root. Build its Panel after the trigger.
// The model owns expansion. MyGo needs a per-trigger signal for its
// disclosure role and panel lifetime, including external selection changes.
func (a AccordionParts[K]) Item(key K, label string) *CollapsibleParts {
	if signals, ok := a.model.(ToggleSignals[K]); ok {
		open := signals(key)
		return disclosure(a.base.Item(open), open, label)
	}
	selected := func() bool { return a.model.IsSelected(key) }
	open := ui.NewSignal(ui.Untrack(selected))
	ui.Watch(selected, func(next, _ bool) {
		open.Set(next)
	})
	parts := disclosure(a.base.Item(open), open, label)
	bindToggle(parts.Trigger, a.model, key)
	return parts
}

// TabParts pairs MyGo's tab list with panels outside the list.
type TabParts struct {
	*ui.TabsParts
	selected *ui.Signal[int]
}

// Tabs builds an automatically activated tab list, indexed from zero.
func Tabs(selected *ui.Signal[int], label string) TabParts {
	parts := ui.TabsBase(selected)
	parts.List.Label(label)
	return TabParts{parts, selected}
}

// Tab returns a tab with animated interaction states.
func (t TabParts) Tab() ui.Element {
	return t.TabsParts.Tab().BaseStyle(controlRowStyle)
}

// Panel keeps its children mounted while inactive, preserving local state.
// Pass the matching Tab and its position in List.
func (t TabParts) Panel(index int, tab ui.Element, label string) ui.Element {
	// LabelledBy would replace the tab’s own activation handler.
	panel := fadeOnShow(ui.Column().Role(ui.RoleTabPanel).Label(label), func() bool { return t.selected.Get() != index })
	tab.Controls(panel)
	return panel
}

// SlidingIndicator draws a moving selection behind a row of tabs or segments.
// It owns root.Draw. The callback receives the tray and indicator in painter
// coordinates. Resize and reflow follow layout immediately. An out-of-range
// selection hides the indicator. Supply items in selection order.
func SlidingIndicator(root ui.Element, selected ui.Reader[int], items []ui.Element, animation ui.Animation, draw func(p *ui.Painter, tray, indicator ui.Rect)) {
	if selected == nil || len(items) == 0 {
		return
	}
	window := ui.Current()
	phase := ui.NewAnimated(1, animation)
	lastIndex := -1
	var from, target, painted ui.Rect
	root.Draw(func(p *ui.Painter, tray ui.Rect) {
		index := selected.Peek()
		if index < 0 || index >= len(items) || !items[index].Valid() {
			lastIndex = -1
			phase.Stop()
			return
		}
		item := items[index].LayoutBounds()
		if item.W <= 0 || item.H <= 0 {
			lastIndex = -1
			phase.Stop()
			return
		}
		origin := root.LayoutBounds()
		item.X -= origin.X
		item.Y -= origin.Y
		if lastIndex >= 0 && index != lastIndex {
			// The clock already advanced the previous animation this frame.
			// Reverse from the rectangle the user actually saw.
			from, target = painted, item
			phase.Jump(0)
			phase.Set(1)
		} else if lastIndex < 0 || item != target {
			from, target = item, item
			// Clear Jump velocity before the next selection starts a spring.
			phase.Jump(1)
			phase.Stop()
		}
		lastIndex = index
		t := phase.Peek()
		mix := func(a, b float32) float32 { return a*(1-t) + b*t }
		painted = ui.Rect{
			X: mix(from.X, target.X), Y: mix(from.Y, target.Y),
			W: mix(from.W, target.W), H: mix(from.H, target.H),
		}
		draw(p, tray, ui.Rect{X: tray.X + painted.X, Y: tray.Y + painted.Y, W: painted.W, H: painted.H})
	})
	ui.Effect(func() {
		selected.Get()
		window.Theme()
		phase.Get()
		root.Repaint()
	})
}
