package headless

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SelectParts holds the composable elements of a headless [Select] or
// [SelectMultiple], reusing MyGo's pinned ui.SelectBaseOpen and
// ui.SelectBaseMultiple.
type SelectParts[T comparable] struct {
	Trigger ui.Element

	base     *ui.SelectParts[T]
	selected *ui.Signal[T]
	many     *ui.Signal[[]T]
	open     *ui.Signal[bool]
}

// Select builds an unstyled single-selection dropdown backed by external
// selected and open signals via ui.SelectBaseOpen. If open is nil, a local
// signal is created.
func Select[T comparable](selected *ui.Signal[T], open *ui.Signal[bool]) *SelectParts[T] {
	if open == nil {
		open = ui.NewSignal(false)
	}
	base := ui.SelectBaseOpen(selected, open)
	return &SelectParts[T]{
		Trigger:  base.Trigger.BaseStyle(buttonRowStyle),
		base:     base,
		selected: selected,
		open:     open,
	}
}

// SelectMultiple builds an unstyled multi-selection dropdown backed by an
// external selected slice signal via ui.SelectBaseMultiple.
//
// Note: pinned MyGo beta.14 does not provide SelectBaseMultipleOpen, so
// SelectMultiple cannot bind an external open signal without reimplementing
// popupBase. Use [SelectParts.Open] and [SelectParts.Close] instead.
func SelectMultiple[T comparable](selected *ui.Signal[[]T]) *SelectParts[T] {
	base := ui.SelectBaseMultiple(selected)
	return &SelectParts[T]{
		Trigger: base.Trigger.BaseStyle(buttonRowStyle),
		base:    base,
		many:    selected,
	}
}

// Label returns a clickable label associated with Trigger via LabelledBy.
func (sp *SelectParts[T]) Label(text string) ui.Element {
	lbl := ui.Text(text)
	sp.Trigger.LabelledBy(lbl)
	lbl.OnClick(func() {
		sp.Trigger.Focus()
	})
	return lbl
}

// Value renders the formatted selected value for a single-select control, or
// placeholder when format is nil or returns "". Zero is a valid option.
func (sp *SelectParts[T]) Value(format func(T) string, placeholder string) ui.Element {
	return ui.Text(func() string {
		if sp.selected == nil {
			return placeholder
		}
		v := sp.selected.Get()
		if format != nil {
			if label := format(v); label != "" {
				return label
			}
		}
		return placeholder
	})
}

// ValueMany renders the formatted selected values for a multi-select control,
// or placeholder when no values are selected.
func (sp *SelectParts[T]) ValueMany(format func([]T) string, placeholder string) ui.Element {
	return ui.Text(func() string {
		if sp.many == nil {
			return placeholder
		}
		vals := sp.many.Get()
		if len(vals) == 0 {
			return placeholder
		}
		if format != nil {
			return format(vals)
		}
		return placeholder
	})
}

// Clear returns an unstyled button that resets the selection to zero (single)
// or empty (multiple) and notifies OnChange observers on Trigger.
func (sp *SelectParts[T]) Clear(label string, zero ...T) ui.Element {
	btn := Button(label)
	var z T
	if len(zero) > 0 {
		z = zero[0]
	}
	btn.OnClick(func() {
		if sp.many != nil {
			if len(sp.many.Peek()) > 0 {
				sp.many.Set(nil)
				sp.Trigger.SetChanged()
				btn.SetChanged()
			}
			return
		}
		if sp.selected != nil && sp.selected.Peek() != z {
			sp.selected.Set(z)
			sp.Trigger.SetChanged()
			btn.SetChanged()
		}
	})
	return btn
}

func removeChoice[T comparable](selected *ui.Signal[[]T], value T) bool {
	cur := selected.Peek()
	idx := slices.Index(cur, value)
	if idx < 0 {
		return false
	}
	selected.Set(slices.Delete(slices.Clone(cur), idx, idx+1))
	return true
}

// Remove deselects a multi-select chip without activating the trigger.
func (sp *SelectParts[T]) Remove(value T) {
	if sp.many != nil && removeChoice(sp.many, value) {
		sp.Trigger.SetChanged()
	}
}

// Popup builds the option panel while open, delegating directly to MyGo's
// SelectParts.Popup.
func (sp *SelectParts[T]) Popup(fn func(panel ui.Element), place ...ui.Placement) {
	var triggerSize ui.Reader[ui.Size]
	if len(place) == 0 || !place[0].MatchWidth {
		triggerSize = sp.Trigger.Size()
	}
	sp.base.Popup(attachedMotion(PopupMotion(), func(panel ui.Element) {
		// BaseStyle replaces SelectBase's minimum width. MatchWidth already
		// follows the anchor, otherwise let wider content determine the width.
		if triggerSize != nil {
			panel.Style(s.MinWidth(func() float32 { return triggerSize.Get().Width }))
		}
		fn(panel)
	}), place...)
}

// Group creates a labeled option group container inside Popup.
func (sp *SelectParts[T]) Group(label string, fn func(group ui.Element)) ui.Element {
	grp := ui.Column().Role(ui.RoleGroup).Label(label).BaseStyle(s.Gap(0))
	grp.Children(func() {
		fn(grp)
	})
	return grp
}

// GroupLabel creates an unstyled group heading text element.
func (sp *SelectParts[T]) GroupLabel(text string) ui.Element {
	return ui.Text(text)
}

// Separator creates a RoleSeparator element between option groups.
func (sp *SelectParts[T]) Separator() ui.Element {
	return ui.Box().Role(ui.RoleSeparator)
}

// Item returns an option element for value with accessible name label,
// delegating directly to MyGo's SelectParts.Item.
func (sp *SelectParts[T]) Item(value T, label string) ui.Element {
	return sp.base.Item(value).BaseStyle(rowBaseStyle).Label(label)
}

// ItemIndicator renders fn only while value is selected.
// Apply IndicatorMotion().Attr() to the mark inside fn to animate it in place.
func (sp *SelectParts[T]) ItemIndicator(value T, fn func()) {
	Show(func() bool { return sp.IsSelected(value) }, fn)
}

// IsSelected reports reactively whether value is currently selected.
func (sp *SelectParts[T]) IsSelected(value T) bool {
	if sp.many != nil {
		return slices.Contains(sp.many.Get(), value)
	}
	if sp.selected == nil {
		return false
	}
	return sp.selected.Get() == value
}

// Open reports reactively whether the popup is open.
func (sp *SelectParts[T]) Open() bool { return sp.base.Open() }

// Close closes the popup.
func (sp *SelectParts[T]) Close() { sp.base.Close() }

// SetOpen reports whether the requested state was reached. MyGo beta.14
// owns the multi-select open signal. When closed, SetOpen(true) returns
// false for SelectMultiple. Activate Trigger to open it interactively.
func (sp *SelectParts[T]) SetOpen(on bool) bool {
	if sp.open != nil {
		sp.open.Set(on)
	} else if !on {
		sp.Close()
	}
	return ui.Untrack(sp.Open) == on
}
