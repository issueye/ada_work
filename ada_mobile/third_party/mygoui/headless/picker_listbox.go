package headless

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/Cyenoch/mygostack/selection"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const defaultTypeaheadTimeout = 500 * time.Millisecond

// ListboxOptions configures a [Listbox].
type ListboxOptions struct {
	// Orientation controls layout direction, accessibility orientation, and
	// arrow-key axis (Horizontal uses Left/Right; Vertical/zero uses Up/Down).
	Orientation ui.Orientation
	// ToggleOnClick toggles each item independently on plain click or
	// Space/Enter in selection.Multiple mode (Base UI multiple={true}). When
	// false, plain click replaces the selection and Cmd/Shift extend it
	// (Base UI multiple="opt-in") via selection.Model.Click.
	ToggleOnClick bool
	// ActivateOnFocus selects the item focused by arrow keys, Home/End,
	// PageUp/PageDown, or typeahead. When false (Base UI default), navigation
	// moves highlight only until Space or Enter confirms it.
	ActivateOnFocus bool
	// Disabled prevents interaction on the listbox and marks it disabled for
	// assistive technology.
	Disabled bool
	// HighlightItemOnHover moves focus to enabled items as the pointer enters.
	HighlightItemOnHover bool
	// Multiselectable marks the listbox as multi-selectable for assistive
	// technology (aria-multiselectable). Automatically enabled when
	// ToggleOnClick is true.
	Multiselectable bool
	// TypeaheadTimeout resets the typeahead buffer after this pause between
	// keys. Defaults to 500ms when <= 0.
	TypeaheadTimeout time.Duration
	// PageSize overrides the PageUp/PageDown step size when > 0.
	PageSize int
}

type listboxItemEntry[K comparable] struct {
	index int
	seq   uint64
	key   K
	label string
	el    ui.Element
}

// ListboxParts holds the composable elements of a headless [Listbox].
type ListboxParts[K comparable] struct {
	List ui.Element

	model     *selection.Model[K]
	opts      ListboxOptions
	items     []*listboxItemEntry[K]
	nextSeq   uint64
	byKey     map[K]*listboxItemEntry[K]
	typed     string
	typedAt   time.Time
	listFocus bool
	c         *ui.Context
}

// Listbox builds an unstyled listbox backed by an external [selection.Model].
// Sync the model with the visible (and disabled) keys before interaction and
// mirror disabled states onto individual [ListboxParts.Item] elements.
func Listbox[K comparable](model *selection.Model[K], opts ...ListboxOptions) *ListboxParts[K] {
	var cfg ListboxOptions
	if len(opts) > 0 {
		cfg = opts[0]
	}
	if cfg.TypeaheadTimeout <= 0 {
		cfg.TypeaheadTimeout = defaultTypeaheadTimeout
	}
	if cfg.PageSize <= 0 {
		cfg.PageSize = 10
	}
	axis := cfg.Orientation
	if axis == 0 {
		axis = ui.Vertical
	}
	cfg.Orientation = axis

	c := ui.Current()
	var list ui.Element
	if axis == ui.Horizontal {
		list = ui.Row().BaseStyle(s.Gap(0))
	} else {
		list = ui.Column().BaseStyle(s.Gap(0))
	}
	lb := &ListboxParts[K]{
		List:  list,
		model: model,
		opts:  cfg,
		byKey: make(map[K]*listboxItemEntry[K]),
		c:     c,
	}

	list.Role(ui.RoleListBox).
		Focusable().
		Orientation(axis).
		Multiselectable(cfg.Multiselectable || cfg.ToggleOnClick).
		Disabled(cfg.Disabled).
		AccessDisabled(cfg.Disabled)

	list.OnFocus(func(in bool) {
		lb.listFocus = in
		if in {
			lb.syncActiveDescendant()
		}
	})
	list.OnKey(lb.handleKey)
	ui.Effect(func() {
		_, _ = model.Focused()
		lb.syncActiveDescendant()
	})
	return lb
}

// Model returns the external selection model backing the listbox.
func (lb *ListboxParts[K]) Model() *selection.Model[K] { return lb.model }

// Label returns a clickable label element associated with List via LabelledBy.
func (lb *ListboxParts[K]) Label(text string) ui.Element {
	lbl := ui.Text(text)
	lb.List.LabelledBy(lbl)
	lbl.OnClick(func() {
		if !lb.opts.Disabled {
			lb.List.Focus()
		}
	})
	return lbl
}

// Group creates a labeled option group container with RoleGroup.
func (lb *ListboxParts[K]) Group(label string, fn func(group ui.Element)) ui.Element {
	grp := ui.Column().Role(ui.RoleGroup).Label(label).BaseStyle(s.Gap(0))
	grp.Children(func() {
		fn(grp)
	})
	return grp
}

// GroupLabel creates an accessible label for the enclosing [ListboxParts.Group].
func (lb *ListboxParts[K]) GroupLabel(text string) ui.Element {
	return ui.Text(text)
}

// Item returns an unstyled option element for key. Accessibility exposes
// RoleOption and AccessSelected from the external model; Checked mirrors
// selection state for style.Checked styling.
func (lb *ListboxParts[K]) Item(key K, label string) ui.Element {
	el := ui.Row().
		Role(ui.RoleOption).
		Label(label).
		BaseStyle(s.Gap(0), controlMotion).
		Checked(func() bool { return lb.model.IsSelected(key) }).
		AccessSelected(func() bool { return lb.model.IsSelected(key) })

	lb.nextSeq++
	entry := &listboxItemEntry[K]{index: len(lb.items), seq: lb.nextSeq, key: key, label: label, el: el}
	lb.items = append(lb.items, entry)
	lb.byKey[key] = entry
	if fk, ok := peekFocused(lb.model); ok && fk == key {
		lb.List.ActiveDescendant(el)
	}
	ui.OnCleanup(func() {
		// Navigation sorts by layout, so the last row can fill this slot.
		last := len(lb.items) - 1
		lb.items[entry.index] = lb.items[last]
		lb.items[entry.index].index = entry.index
		lb.items[last] = nil
		lb.items = lb.items[:last]
		if lb.byKey[key] == entry {
			delete(lb.byKey, key)
		}
	})

	var modClickHandled bool
	el.OnPointer(func(ev ui.PointerEvent) {
		if lb.opts.Disabled || ev.Kind != ui.PointerPress || ev.Button != 0 {
			return
		}
		modClickHandled = ev.Mods&(ui.Shift|ui.Cmd) != 0
		if !modClickHandled {
			return
		}
		lb.List.Focus()
		lb.changeSelection(el, func() { lb.model.Click(key, ev.Mods) })
	})
	el.OnClick(func() {
		if modClickHandled {
			modClickHandled = false
			return
		}
		if lb.opts.Disabled {
			return
		}
		lb.List.Focus()
		lb.changeSelection(el, func() {
			if lb.opts.ToggleOnClick {
				lb.model.Toggle(key)
			} else {
				lb.model.Click(key, 0)
			}
		})
	})
	if lb.opts.HighlightItemOnHover {
		el.OnHover(func(in bool) {
			if in && !lb.opts.Disabled {
				lb.model.Focus(key)
			}
		})
	}
	return el
}

// ItemIndicator renders fn only while key is selected.
// Apply IndicatorMotion().Attr() to the mark inside fn to animate it in place.
func (lb *ListboxParts[K]) ItemIndicator(key K, fn func()) {
	Show(func() bool { return lb.model.IsSelected(key) }, fn)
}

// IsSelected reports reactively whether key is selected in the model.
func (lb *ListboxParts[K]) IsSelected(key K) bool { return lb.model.IsSelected(key) }

// IsHighlighted reports reactively whether key holds listbox active focus.
func (lb *ListboxParts[K]) IsHighlighted(key K) bool { return lb.model.IsFocused(key) }

func (lb *ListboxParts[K]) syncActiveDescendant() {
	k, ok := lb.model.Focused()
	if !ok {
		lb.List.ActiveDescendant(ui.Element{})
		return
	}
	if entry, found := lb.byKey[k]; found && entry.el.Valid() {
		lb.List.ActiveDescendant(entry.el)
		if lb.listFocus {
			bounds := entry.el.Bounds()
			// Reveal uses the outer scroll box. Leave a DIP for its border.
			entry.el.Reveal(ui.Rect{X: -1, Y: -1, W: bounds.W + 2, H: bounds.H + 2})
		}
	} else {
		lb.List.ActiveDescendant(ui.Element{})
	}
}

// Shift ranges and single replacements can change membership at the same size.
func (lb *ListboxParts[K]) changeSelection(item ui.Element, change func()) {
	set := lb.model.Set()
	before := set.PeekKeys()
	change()
	if len(before) == set.PeekLen() && slices.IndexFunc(before, func(k K) bool { return !set.PeekHas(k) }) < 0 {
		return
	}
	lb.List.SetChanged()
	if item.Valid() {
		item.SetChanged()
	}
}

func (lb *ListboxParts[K]) handleKey(ev ui.KeyEvent) bool {
	if lb.opts.Disabled {
		return false
	}
	// Do not swallow Escape to clear selection; let enclosing popups/dialogs handle it.
	if ev.Key == ui.KeyEscape {
		return false
	}

	// Space continues an active typeahead sequence if one is in progress.
	if ev.Key == ui.KeySpace && ev.Mods == 0 && lb.typeaheadActive() {
		if lb.runTypeahead(' ') {
			return true
		}
	}

	// Enter / Space confirm or toggle the focused item.
	if (ev.Key == ui.KeyEnter || ev.Key == ui.KeySpace) && ev.Mods == 0 {
		k, ok := lb.model.Focused()
		if !ok {
			return false
		}
		lb.changeSelection(ui.Element{}, func() {
			if lb.opts.ToggleOnClick {
				lb.model.Toggle(k)
			} else {
				lb.model.SelectOnly(k)
			}
		})
		return true
	}

	if ev.Key == ui.KeyA && ev.Mods == ui.Cmd {
		lb.changeSelection(ui.Element{}, lb.model.SelectAll)
		return true
	}

	if ev.Mods == 0 || ev.Mods == ui.Shift {
		if delta, ok := lb.navDelta(ev.Key); ok {
			if ev.Mods == ui.Shift {
				var moved bool
				lb.changeSelection(ui.Element{}, func() { moved = lb.model.MoveFocus(delta, true) })
				return moved
			}
			if !lb.model.MoveFocus(delta, false) {
				return false
			}
			lb.activateFocused()
			return true
		}
		if ev.Key == ui.KeyHome || ev.Key == ui.KeyEnd {
			if ev.Mods == ui.Shift {
				var handled bool
				lb.changeSelection(ui.Element{}, func() { handled = lb.model.HandleKey(ev) })
				return handled
			}
			return lb.jumpEdge(ev.Key == ui.KeyHome)
		}
	}

	// Typeahead search for printable ASCII letters and digits.
	if ev.Mods&^(ui.Shift) == 0 {
		if r := pickerKeyRune(ev.Key); r != 0 {
			return lb.runTypeahead(r)
		}
	}
	return false
}

func (lb *ListboxParts[K]) navDelta(key ui.Key) (int, bool) {
	if lb.opts.Orientation == ui.Horizontal {
		switch logicalKey(lb.List, key) {
		case ui.KeyRight:
			return 1, true
		case ui.KeyLeft:
			return -1, true
		case ui.KeyPageDown:
			return lb.opts.PageSize, true
		case ui.KeyPageUp:
			return -lb.opts.PageSize, true
		}
		return 0, false
	}
	switch key {
	case ui.KeyDown:
		return 1, true
	case ui.KeyUp:
		return -1, true
	case ui.KeyPageDown:
		return lb.opts.PageSize, true
	case ui.KeyPageUp:
		return -lb.opts.PageSize, true
	}
	return 0, false
}

func (lb *ListboxParts[K]) activateFocused() {
	if lb.opts.ActivateOnFocus {
		if key, ok := lb.model.Focused(); ok {
			lb.changeSelection(ui.Element{}, func() { lb.model.SelectOnly(key) })
		}
	}
}

// ui.For moves retained rows without calling Item again. Read layout at
// navigation time so typeahead follows the visible axis after a reorder.
// Registration order breaks ties when layout positions coincide.
func (lb *ListboxParts[K]) sortByLayout() {
	rtl := lb.opts.Orientation == ui.Horizontal && rightToLeft(lb.List)
	slices.SortFunc(lb.items, func(a, b *listboxItemEntry[K]) int {
		x, y := a.el.LayoutBounds(), b.el.LayoutBounds()
		if lb.opts.Orientation == ui.Horizontal {
			if rtl {
				return cmp.Or(cmp.Compare(y.X, x.X), cmp.Compare(x.Y, y.Y), cmp.Compare(a.seq, b.seq))
			}
			return cmp.Or(cmp.Compare(x.X, y.X), cmp.Compare(x.Y, y.Y), cmp.Compare(a.seq, b.seq))
		}
		return cmp.Or(cmp.Compare(x.Y, y.Y), cmp.Compare(x.X, y.X), cmp.Compare(a.seq, b.seq))
	})
	for i, item := range lb.items {
		item.index = i
	}
}

func (lb *ListboxParts[K]) jumpEdge(first bool) bool {
	lb.sortByLayout()
	for i := range lb.items {
		idx := i
		if !first {
			idx = len(lb.items) - 1 - i
		}
		if lb.model.Focus(lb.items[idx].key) {
			lb.activateFocused()
			return true
		}
	}
	return false
}

func (lb *ListboxParts[K]) typeaheadActive() bool {
	if lb.typed == "" {
		return false
	}
	now := lb.c.Now()
	return now.Sub(lb.typedAt) <= lb.opts.TypeaheadTimeout
}

func (lb *ListboxParts[K]) runTypeahead(r rune) bool {
	if len(lb.items) == 0 {
		return false
	}
	now := lb.c.Now()
	if now.Sub(lb.typedAt) > lb.opts.TypeaheadTimeout {
		lb.typed = ""
	}
	lb.typedAt = now

	lb.sortByLayout()
	ch := string(r)
	curKey, hasCur := lb.model.Focused()
	from := 0
	if current := lb.byKey[curKey]; hasCur && current != nil {
		from = current.index
	}

	var prefix string
	if strings.Trim(lb.typed+ch, ch) == "" {
		lb.typed += ch
		prefix = ch
		if hasCur {
			from++
		}
	} else {
		lb.typed += ch
		prefix = lb.typed
	}

	n := len(lb.items)
	for offset := range n {
		entry := lb.items[(from+offset)%n]
		if strings.HasPrefix(strings.ToLower(entry.label), prefix) {
			if lb.model.Focus(entry.key) {
				lb.activateFocused()
				return true
			}
		}
	}
	return false
}

func peekFocused[K comparable](m *selection.Model[K]) (K, bool) {
	var k K
	var ok bool
	ui.Untrack(func() bool {
		k, ok = m.Focused()
		return ok
	})
	return k, ok
}

func pickerKeyRune(k ui.Key) rune {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return rune('a' + k - ui.KeyA)
	case k >= ui.Key0 && k <= ui.Key9:
		return rune('0' + k - ui.Key0)
	}
	return 0
}
