package headless

import (
	"cmp"
	"slices"
	"time"

	"github.com/Cyenoch/mygostack/pace"
	"github.com/egoist/mygo/ui"
)

const defaultNavMenuDelay = 50 * time.Millisecond

// NavigationMenuOptions configures a NavigationMenu.
type NavigationMenuOptions struct {
	// Orientation defaults to ui.Horizontal.
	Orientation ui.Orientation
	// Delay before hovering a trigger opens its content. Zero uses Base UI's
	// 50ms default; negative opens immediately.
	Delay time.Duration
	// CloseDelay before leaving both trigger and content closes the content.
	// Zero uses Base UI's 50ms default; negative closes immediately.
	CloseDelay time.Duration
	// Nested omits the RoleNavigation landmark for nested navigation menus.
	Nested bool
	// NoLoop disables arrow-key wrap-around across list triggers and links.
	NoLoop bool
}

// NavigationMenuParts composes an unstyled navigation menu driven by an
// external active signal. The zero value of K represents the closed state.
type NavigationMenuParts[K comparable] struct {
	Root ui.Element
	List ui.Element

	active *ui.Signal[K]
	axis   ui.Orientation

	openDebouncer  *pace.Debouncer[K]
	closeDebouncer *pace.Debouncer[K]
	hoveredTrigger K
	hoveredContent K
	hasTrigHover   bool
	hasContHover   bool

	listItems *[]ui.Element
	entries   map[K]*navMenuEntry
}

type navMenuEntry struct {
	trigger     ui.Element
	disabled    bool
	panel       *NavigationMenuPanel
	open        *ui.Signal[bool]
	focusOnOpen bool
}

// NavigationMenu builds an unstyled navigation menu controlled by active.
// Hover open/close delays reuse mygostack/pace bound to the UI context clock,
// so timers cancel automatically on unmount and advance cleanly in ui.Tester.
func NavigationMenu[K comparable](active *ui.Signal[K], label string, opts ...NavigationMenuOptions) *NavigationMenuParts[K] {
	if len(opts) > 1 {
		panic("headless: NavigationMenu takes at most one NavigationMenuOptions")
	}
	var o NavigationMenuOptions
	if len(opts) == 1 {
		o = opts[0]
	}
	axis := o.Orientation
	if axis == 0 {
		axis = ui.Horizontal
	}
	delay := o.Delay
	switch {
	case delay == 0:
		delay = defaultNavMenuDelay
	case delay < 0:
		delay = 0
	}
	closeDelay := o.CloseDelay
	switch {
	case closeDelay == 0:
		closeDelay = defaultNavMenuDelay
	case closeDelay < 0:
		closeDelay = 0
	}

	var root, list ui.Element
	if axis == ui.Vertical {
		root = ui.Column()
		root.Children(func() { list = ui.Column() })
	} else {
		root = ui.Row()
		root.Children(func() { list = ui.Row() })
	}
	if !o.Nested {
		root.Role(ui.RoleNavigation).Label(label)
	}
	root.Orientation(axis)
	list.Role(ui.RoleGroup).Orientation(axis).FocusGroup(axis)

	nm := &NavigationMenuParts[K]{
		Root:    root,
		List:    list,
		active:  active,
		axis:    axis,
		entries: map[K]*navMenuEntry{},
	}

	if delay > 0 {
		nm.openDebouncer = pace.UseDebouncer(func(val K) {
			e := nm.entries[val]
			if e != nil && e.trigger.Valid() && !e.disabled && nm.hasTrigHover && nm.hoveredTrigger == val {
				nm.active.Set(val)
			}
		}, pace.DebounceOptions{Wait: delay})
	}
	if closeDelay > 0 {
		nm.closeDebouncer = pace.UseDebouncer(func(val K) {
			var zero K
			if (!nm.hasTrigHover || nm.hoveredTrigger != val) &&
				(!nm.hasContHover || nm.hoveredContent != val) &&
				nm.active.Peek() == val {
				nm.active.Set(zero)
			}
		}, pace.DebounceOptions{Wait: closeDelay})
	}

	if o.NoLoop {
		nm.listItems = new([]ui.Element)
		list.OnKey(boundedMenuKeys(axis, nm.listItems))
	}
	ui.Watch(active.Get, func(next, prev K) {
		if next != prev {
			nm.cancelTimers()
		}
	})
	return nm
}

func (nm *NavigationMenuParts[K]) entryFor(value K) *navMenuEntry {
	if e, ok := nm.entries[value]; ok {
		return e
	}
	e := &navMenuEntry{
		open: ui.NewSignal(nm.active.Peek() == value),
	}
	nm.entries[value] = e
	ui.OnCleanup(func() {
		delete(nm.entries, value)
		nm.deactivateTrigger(value)
	})

	var zero K
	ui.Watch(func() bool { return nm.active.Get() == value }, func(on, _ bool) {
		if on && e.disabled {
			nm.Close()
			return
		}
		e.open.Set(on)
	})
	ui.Watch(e.open.Get, func(on, prev bool) {
		if !on && prev && nm.active.Peek() == value {
			nm.active.Set(zero)
		}
	})
	return e
}

func (nm *NavigationMenuParts[K]) deactivateTrigger(value K) {
	if nm.hasTrigHover && nm.hoveredTrigger == value {
		nm.hasTrigHover = false
		if nm.openDebouncer != nil {
			nm.openDebouncer.Cancel()
		}
	}
	if nm.active.Peek() == value {
		nm.Close()
	}
}

func (nm *NavigationMenuParts[K]) cancelTimers() {
	if nm.openDebouncer != nil {
		nm.openDebouncer.Cancel()
	}
	if nm.closeDebouncer != nil {
		nm.closeDebouncer.Cancel()
	}
}

func (nm *NavigationMenuParts[K]) scheduleOpen(value K) {
	var zero K
	if nm.closeDebouncer != nil {
		nm.closeDebouncer.Cancel()
	}
	// When another panel is already open, switch immediately without flicker.
	if nm.active.Peek() != zero {
		if nm.openDebouncer != nil {
			nm.openDebouncer.Cancel()
		}
		nm.active.Set(value)
		return
	}
	if nm.openDebouncer == nil {
		nm.active.Set(value)
		return
	}
	nm.openDebouncer.Trigger(value)
}

func (nm *NavigationMenuParts[K]) scheduleClose(value K) {
	var zero K
	if nm.openDebouncer != nil && nm.hoveredTrigger == value {
		nm.openDebouncer.Cancel()
	}
	if nm.closeDebouncer == nil {
		if (!nm.hasTrigHover || nm.hoveredTrigger != value) &&
			(!nm.hasContHover || nm.hoveredContent != value) &&
			nm.active.Peek() == value {
			nm.active.Set(zero)
		}
		return
	}
	nm.closeDebouncer.Trigger(value)
}

// Close clears the active navigation item.
func (nm *NavigationMenuParts[K]) Close() {
	var zero K
	nm.cancelTimers()
	nm.active.Set(zero)
}

// Item registers a custom focus target in List for NoLoop navigation.
func (nm *NavigationMenuParts[K]) Item(el ui.Element) ui.Element {
	menuRegisterFocusable(nm.listItems, el)
	return el
}

// Trigger creates a navigation menu trigger button for value inside List.
// Click/Enter/Space toggles its content; hover opens after Delay and switches
// immediately while another item is open. Down (horizontal) or Right (vertical)
// moves focus into the open Content panel.
func (nm *NavigationMenuParts[K]) Trigger(value K, label string) MenuTrigger {
	var zero K
	e := nm.entryFor(value)
	el := Button(label).HasPopup(ui.PopupMenu)
	e.trigger = el
	menuRegisterFocusable(nm.listItems, el)

	el.OnClick(func() {
		nm.cancelTimers()
		if nm.active.Peek() == value {
			nm.active.Set(zero)
		} else {
			nm.active.Set(value)
		}
	})
	el.OnHover(func(in bool) {
		if in {
			if e.disabled {
				return
			}
			nm.hasTrigHover = true
			nm.hoveredTrigger = value
			nm.scheduleOpen(value)
		} else if nm.hasTrigHover && nm.hoveredTrigger == value {
			nm.hasTrigHover = false
			nm.scheduleClose(value)
		}
	})
	el.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		enterKey := ui.KeyDown
		if nm.axis == ui.Vertical {
			enterKey = ui.KeyRight
		}
		switch logicalKey(nm.List, k.Key) {
		case enterKey:
			if nm.active.Peek() == value {
				if e.panel != nil {
					e.panel.focusFirst()
				}
				return true
			}
			nm.cancelTimers()
			e.focusOnOpen = true
			nm.active.Set(value)
			return true
		case ui.KeyEscape:
			if nm.active.Peek() == value {
				nm.Close()
				return true
			}
		}
		return false
	})
	return MenuTrigger{
		Element: el,
		setDisabled: func(disabled bool) {
			e.disabled = disabled
			el.Disabled(disabled)
			if disabled {
				e.focusOnOpen = false
				nm.deactivateTrigger(value)
			}
		},
	}
}

// NavigationMenuPanel owns the links of one mounted navigation panel.
// Use its Link method inside Show and For as well as during initial construction.
type NavigationMenuPanel struct {
	ui.Element
	links []ui.Element
	close func()
}

func (panel *NavigationMenuPanel) focusFirst() {
	rtl := rightToLeft(panel.Element)
	slices.SortStableFunc(panel.links, func(a, b ui.Element) int {
		x, y := a.LayoutBounds(), b.LayoutBounds()
		if rtl {
			return cmp.Or(cmp.Compare(x.Y, y.Y), cmp.Compare(y.X, x.X))
		}
		return cmp.Or(cmp.Compare(x.Y, y.Y), cmp.Compare(x.X, y.X))
	})
	if !focusMenuItem(panel.links) {
		panel.Focus()
	}
}

// Content renders the positioned popup panel for value while active holds value.
// Call this after Trigger so it anchors to that trigger element.
func (nm *NavigationMenuParts[K]) Content(value K, fn func(panel *NavigationMenuPanel), place ...ui.Placement) {
	e := nm.entryFor(value)
	if !e.trigger.Valid() {
		return
	}
	ui.PopoverBase(e.trigger, e.open, attachedMotion(PopupMotion(), func(el ui.Element) {
		panel := &NavigationMenuPanel{
			Element: el.TabStop(false),
			close: func() {
				if nm.active.Peek() == value {
					nm.Close()
				}
			},
		}
		e.panel = panel
		panel.OnHover(func(in bool) {
			if in {
				nm.hasContHover = true
				nm.hoveredContent = value
				if nm.closeDebouncer != nil {
					nm.closeDebouncer.Cancel()
				}
			} else {
				if nm.hasContHover && nm.hoveredContent == value {
					nm.hasContHover = false
				}
				nm.scheduleClose(value)
			}
		})
		ui.OnCleanup(func() {
			if e.panel == panel {
				e.panel = nil
				if nm.hoveredContent == value {
					nm.hasContHover = false
				}
			}
		})
		fn(panel)

		if e.focusOnOpen {
			e.focusOnOpen = false
			focusMenuOnMount(panel.AutoFocus(), panel.links)
		}
	}), place...)
}

// Link creates a top-level link in List. Use Current(ui.CurrentPage) to
// mark the active page.
func (nm *NavigationMenuParts[K]) Link(label string, closeOnClick bool, activate func()) ui.Element {
	return nm.Item(navigationLink(label, closeOnClick, activate, nm.Close))
}

// Link adds a focus target to this panel. Closing after activation leaves
// another panel opened by the action alone.
func (panel *NavigationMenuPanel) Link(label string, closeOnClick bool, activate func()) ui.Element {
	el := navigationLink(label, closeOnClick, activate, panel.close).BaseStyle(buttonRowStyle)
	menuRegisterFocusable(&panel.links, el)
	return el
}

func navigationLink(label string, closeOnClick bool, activate, closeMenu func()) ui.Element {
	return Button(label).Role(ui.RoleLink).OnClick(func() {
		if activate != nil {
			activate()
		}
		if closeOnClick {
			closeMenu()
		}
	})
}
