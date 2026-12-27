package headless

import (
	"cmp"
	"reflect"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// MenuOptions configures Menu, MenuOn, ContextMenu, and Submenu behavior.
type MenuOptions struct {
	// CloseParentOnEsc closes the entire menu tree when Escape is pressed
	// inside a submenu, instead of closing only that submenu.
	CloseParentOnEsc bool
}

// MenuParts composes an unstyled menu trigger and popup over MyGo's MenuBase
// or ContextMenuBase. External open signals stay owned by the caller.
type MenuParts struct {
	Trigger ui.Element

	base             *ui.MenuParts
	panelMotion      Motion
	parent           *MenuParts
	closeParentOnEsc bool

	// Internal hooks used by Menubar to switch sibling menus cleanly.
	onItemKey        func(k ui.KeyEvent, isSubTrigger bool) bool
	inRowGroup       bool
	focusFirstOnOpen bool
	candidates       []ui.Element
}

// Menu returns an unstyled menu button bound to open.
// Item, CheckItem, and RadioItem close the menu on activation by default to
// match MyGo's MenuBase; chain KeepOpen on an item to match Base UI's
// stay-open default for checkbox and radio items.
func Menu(open *ui.Signal[bool], label string, opts ...MenuOptions) *MenuParts {
	base := ui.MenuBase(open)
	base.Trigger.BaseStyle(buttonBaseStyle).Label(label)
	return newMenuParts(base, nil, menuOpts(opts))
}

// MenuOn attaches an unstyled menu to an existing element such as a split
// button arrow or toolbar button, preserving the element's own look and role
// (unless its role is unset or RoleButton, which MyGo promotes to RoleMenuButton).
func MenuOn(trigger interface {
	MenuBase(*ui.Signal[bool]) *ui.MenuParts
}, open *ui.Signal[bool], opts ...MenuOptions) *MenuParts {
	return newMenuParts(trigger.MenuBase(open), nil, menuOpts(opts))
}

// ContextMenu attaches an unstyled context menu to target. It opens on
// secondary click (Control-click on macOS), Menu key, or Shift+F10.
func ContextMenu(target ui.Element, open *ui.Signal[bool], opts ...MenuOptions) *MenuParts {
	m := newMenuParts(ui.ContextMenuBase(target, open), nil, menuOpts(opts))
	// Keep pointer targets fixed while the context menu appears.
	m.panelMotion = FadeMotion()
	return m
}

func menuOpts(opts []MenuOptions) MenuOptions {
	if len(opts) > 1 {
		panic("headless: menu takes at most one MenuOptions")
	}
	if len(opts) == 1 {
		return opts[0]
	}
	return MenuOptions{}
}

func newMenuParts(base *ui.MenuParts, parent *MenuParts, o MenuOptions) *MenuParts {
	return &MenuParts{
		Trigger:          base.Trigger,
		base:             base,
		panelMotion:      PopupMotion(),
		parent:           parent,
		closeParentOnEsc: o.CloseParentOnEsc,
	}
}

func (m *MenuParts) root() *MenuParts {
	if m == nil {
		return nil
	}
	for m.parent != nil {
		m = m.parent
	}
	return m
}

// Close closes this menu or submenu.
func (m *MenuParts) Close() {
	if m != nil && m.base != nil {
		m.base.Close()
	}
}

// CloseAll closes this menu and every ancestor menu up to the root, restoring
// keyboard focus to the root trigger.
func (m *MenuParts) CloseAll() {
	if r := m.root(); r != nil && r.base != nil {
		r.base.Close()
		if r.Trigger.Valid() {
			r.Trigger.Focus()
		}
	}
}

// Popup builds the menu panel while open. Pass optional Placement to control
// side, alignment, offset, and width matching.
func (m *MenuParts) Popup(fn func(panel ui.Element), place ...ui.Placement) {
	if m == nil || m.base == nil {
		return
	}
	parent := enclosingOverlay()
	m.base.Popup(attachedMotion(m.panelMotion, func(panel ui.Element) {
		defer pushOverlay(&overlayLayer{
			parent: overlayParent(parent, m.Trigger), panel: panel,
			close: func() bool { m.Close(); return true },
		})()
		if m.Trigger.Valid() {
			if rightToLeft(m.Trigger) {
				panel.Direction(ui.RightToLeft)
			} else {
				panel.Direction(ui.LeftToRight)
			}
		}
		m.candidates = nil
		if m.parent != nil && m.closeParentOnEsc {
			// Chained after popupBase.key so Escape runs before layerEscape.
			panel.OnKey(func(k ui.KeyEvent) bool {
				if k.Key == ui.KeyEscape && k.Mods == 0 {
					m.CloseAll()
					return true
				}
				return false
			})
		}
		fn(panel)
		if m.focusFirstOnOpen {
			m.focusFirstOnOpen = false
			focusMenuOnMount(panel, m.candidates)
			m.candidates = nil
		}
	}), place...)
}

func (m *MenuParts) wireItem(el ui.Element, isSubTrigger bool) ui.Element {
	el.BaseStyle(rowBaseStyle)
	if m.focusFirstOnOpen {
		m.candidates = append(m.candidates, el)
	}
	if m.onItemKey != nil && !m.inRowGroup {
		el.OnKey(func(k ui.KeyEvent) bool {
			return m.onItemKey(k, isSubTrigger)
		})
	}
	return el
}

// Item returns a named menu item. Its OnClick runs after the menu closes
// unless KeepOpen is called.
func (m *MenuParts) Item(label string) ui.Element {
	if m == nil || m.base == nil {
		return ui.Element{}
	}
	return m.wireItem(m.base.Item().Label(label), false)
}

// LinkItem returns a menu item intended for navigation. Attach navigation via
// OnClick (for example ui.Current().OpenURL).
func (m *MenuParts) LinkItem(label string) ui.Element {
	return m.Item(label)
}

// CheckItem returns a checkbox menu item toggling checked on activation.
// Like MyGo's MenuBase, it closes on activation unless KeepOpen is chained.
func (m *MenuParts) CheckItem(checked *ui.Signal[bool], label string) ui.Element {
	if m == nil || m.base == nil {
		return ui.Element{}
	}
	return m.wireItem(m.base.CheckItem(checked).Label(label), false)
}

// RadioItem returns a radio menu item that sets selected to value on activation.
// Like MyGo's MenuBase, it closes on activation unless KeepOpen is chained.
func (m *MenuParts) RadioItem[T comparable](selected *ui.Signal[T], value T, label string) ui.Element {
	if m == nil || m.base == nil {
		return ui.Element{}
	}
	return m.wireItem(m.base.RadioItem(selected, value).Label(label), false)
}

// Group creates a vertical accessible group of menu items while preserving
// vertical Up/Down roving focus. Pair with GroupLabel to name the group.
func (m *MenuParts) Group(fn func(group ui.Element)) ui.Element {
	if m == nil || m.base == nil {
		return ui.Element{}
	}
	// MyGo's access tree keeps PosInSet/SetSize for RoleGroup inside RoleMenu.
	g := ui.Column().Role(ui.RoleGroup)
	g.Children(func() { fn(g) })
	return g
}

// GroupLabel names the group and returns its visible caption.
func (m *MenuParts) GroupLabel(group ui.Element, text string) ui.Element {
	group.Label(text)
	return ui.Text(text)
}

// RadioGroup creates a vertical accessible group for RadioItem entries.
func (m *MenuParts) RadioGroup(fn func(group ui.Element)) ui.Element {
	return m.Group(fn)
}

// RadioRow wraps MyGo's horizontal MenuParts.Group: Up and Down treat the row
// as a single stop while Left and Right cycle across its items.
func (m *MenuParts) RadioRow(label string, fn func(row ui.Element)) ui.Element {
	if m == nil || m.base == nil {
		return ui.Element{}
	}
	prev := m.inRowGroup
	m.inRowGroup = true
	row := m.base.Group(func(r ui.Element) {
		r.Label(label)
		fn(r)
	})
	m.inRowGroup = prev
	return row
}

// Separator returns an accessible separator between menu sections.
func (m *MenuParts) Separator() ui.Element {
	if m == nil || m.base == nil {
		return ui.Element{}
	}
	return m.base.Separator()
}

// Submenu returns a nested menu whose Trigger is an item inside m's Popup.
// It inherits CloseParentOnEsc from m unless opts overrides it.
func (m *MenuParts) Submenu(label string, opts ...MenuOptions) *MenuParts {
	if m == nil || m.base == nil {
		return &MenuParts{}
	}
	o := MenuOptions{CloseParentOnEsc: m.closeParentOnEsc}
	if len(opts) > 1 {
		panic("headless: Submenu takes at most one MenuOptions")
	}
	if len(opts) == 1 {
		o = opts[0]
	}
	sub := m.base.Submenu()
	m.wireItem(sub.Trigger.Label(label), true)
	return newMenuParts(sub, m, o)
}

// MenuTrigger binds a menubar or navigation button to its menu's input policy.
// Bind Disabled on the trigger before extracting its native Element.
type MenuTrigger struct {
	ui.Element
	setDisabled func(bool)
}

// Disabled updates native input, keyboard switching and hover together.
func (t MenuTrigger) Disabled[V ui.BoolValue](value V) MenuTrigger {
	watchBool(value, t.setDisabled)
	return t
}

func watchBool[V ui.BoolValue](value V, set func(bool)) {
	apply := func(next, _ bool) { set(next) }
	switch v := any(value).(type) {
	case func() bool:
		ui.Watch(v, apply)
	case ui.Reader[bool]:
		ui.Watch(v.Get, apply)
	default:
		// BoolValue also permits named boolean types.
		set(reflect.ValueOf(value).Bool())
	}
}

// Style retains the trigger's Disabled binding API.
func (t MenuTrigger) Style(attrs ...style.Attr) MenuTrigger {
	t.Element.Style(attrs...)
	return t
}

// Children retains the trigger's Disabled binding API.
func (t MenuTrigger) Children(fn func()) MenuTrigger {
	t.Element.Children(fn)
	return t
}

// Retained For rows can move without re-registering. Use the layout before
// transforms so an animation cannot change the keyboard order.
func menuPosition(el ui.Element, axis ui.Orientation) float32 {
	center := el.LayoutBounds().Center()
	if axis == ui.Vertical {
		return center.Y
	}
	return center.X
}

// menuRegisterFocusable keeps a dynamic list of registered focusables aligned
// with owner cleanup so boundary checks never retain unmounted elements.
func menuRegisterFocusable(list *[]ui.Element, el ui.Element) {
	if list == nil {
		return
	}
	*list = append(*list, el)
	ui.OnCleanup(func() {
		*list = slices.DeleteFunc(*list, func(x ui.Element) bool { return x == el })
	})
}

// MyGo resolves disabled and hidden state after callers finish building the
// items. Move from the panel only once, when the layer gives it focus.
func focusMenuOnMount(panel ui.Element, items []ui.Element) {
	pending := true
	ui.Watch(panel.Focused, func(focused, _ bool) {
		if focused && pending {
			pending = false
			focusMenuItem(items)
		}
	})
}

func focusMenuItem(items []ui.Element) bool {
	for _, el := range items {
		el.Focus()
		if ui.Untrack(el.Focused) {
			return true
		}
	}
	return false
}

// FocusGroup wraps unconditionally. For a bounded bar, walk the current
// layout along the physical arrow direction. This also follows RTL and
// retained rows moved by For. Focus skips unavailable items.
func boundedMenuKeys(axis ui.Orientation, items *[]ui.Element) func(ui.KeyEvent) bool {
	return func(k ui.KeyEvent) bool {
		if k.Mods != 0 || ui.Current().FocusTakesText() {
			return false
		}
		horizontal := axis == ui.Horizontal
		if horizontal && k.Key != ui.KeyLeft && k.Key != ui.KeyRight {
			return false
		}
		if !horizontal && k.Key != ui.KeyUp && k.Key != ui.KeyDown {
			return false
		}
		ordered := slices.Clone(*items)
		slices.SortStableFunc(ordered, func(a, b ui.Element) int { return cmp.Compare(menuPosition(a, axis), menuPosition(b, axis)) })
		if k.Key == ui.KeyLeft || k.Key == ui.KeyUp {
			slices.Reverse(ordered)
		}
		for i, el := range ordered {
			if el.Focused() {
				focusMenuItem(ordered[i+1:])
				return true
			}
		}
		return false
	}
}

// MenuOpen shares the caller's open signal or supplies local state for a menu.
func MenuOpen(open *ui.Signal[bool]) *ui.Signal[bool] {
	if open == nil {
		return ui.NewSignal(false)
	}
	return open
}

// BindMenuCheckbox snapshots the mark when MyGo builds the menu and toggles
// the live value when the user chooses the item.
func BindMenuCheckbox(item *ui.MenuItem, checked *ui.Signal[bool]) *ui.MenuItem {
	return item.Checked(checked.Get()).OnClick(func() { checked.Set(!checked.Peek()) })
}

// BindMenuRadio selects value when the user chooses this MyGo menu item.
func BindMenuRadio[T comparable](item *ui.MenuItem, selected *ui.Signal[T], value T) *ui.MenuItem {
	return item.Radio(selected.Get() == value).OnClick(func() { selected.Set(value) })
}

// BindSplitButton coordinates focus between the two segments and opens the
// arrow's menu with Alt+Down from the primary action.
func BindSplitButton(parts ui.SplitButtonParts, menuOpen *ui.Signal[bool]) {
	parts.Button.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyDown && k.Mods == ui.Alt {
			menuOpen.Set(true)
			return true
		}
		if k.Key == ui.KeyRight && k.Mods == 0 {
			parts.Arrow.Focus()
			return true
		}
		return false
	})
	parts.Arrow.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyLeft && k.Mods == 0 {
			parts.Button.Focus()
			return true
		}
		return false
	})
}
