package headless

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"
)

// MenubarOptions configures a Menubar container.
type MenubarOptions struct {
	// Orientation defaults to ui.Horizontal.
	Orientation ui.Orientation
	// NoLoop disables arrow-key wrap-around across menubar triggers.
	NoLoop bool
	// Disabled disables every menu trigger in the bar and closes open menus.
	Disabled bool
}

// MenubarParts coordinates an application menubar of unstyled MenuParts.
// Only one menu in the bar stays open at a time; while any menu is open,
// hovering or arrowing to another enabled trigger switches directly to it.
type MenubarParts struct {
	Root ui.Element

	axis     ui.Orientation
	loop     bool
	disabled bool
	entries  []*menubarEntry
}

type menubarEntry struct {
	menu     *MenuParts
	open     *ui.Signal[bool]
	disabled bool
}

// Menubar returns an unstyled RoleMenuBar container with roving single tab-stop
// focus. Build its menus inside Root.Children using Menu.
func Menubar(label string, opts ...MenubarOptions) *MenubarParts {
	if len(opts) > 1 {
		panic("headless: Menubar takes at most one MenubarOptions")
	}
	var o MenubarOptions
	if len(opts) == 1 {
		o = opts[0]
	}
	axis := o.Orientation
	if axis == 0 {
		axis = ui.Horizontal
	}
	var root ui.Element
	if axis == ui.Vertical {
		root = ui.Column()
	} else {
		root = ui.Row()
	}
	root.Role(ui.RoleMenuBar).Orientation(axis).Label(label).FocusGroup(axis)
	return &MenubarParts{
		Root:     root,
		axis:     axis,
		loop:     !o.NoLoop,
		disabled: o.Disabled,
	}
}

func (mb *MenubarParts) anyOpen() bool {
	for _, e := range mb.entries {
		if e.open.Peek() {
			return true
		}
	}
	return false
}

func (mb *MenubarParts) closeOthers(except *menubarEntry) {
	for _, e := range mb.entries {
		if e != except && e.open.Peek() {
			e.open.Set(false)
		}
	}
}

// focusNext walks the current layout, letting MyGo skip hidden and inert targets.
func (mb *MenubarParts) focusNext(from *menubarEntry, dir int) *menubarEntry {
	rtl := mb.axis == ui.Horizontal && rightToLeft(mb.Root)
	slices.SortStableFunc(mb.entries, func(a, b *menubarEntry) int {
		if rtl {
			a, b = b, a
		}
		return cmp.Compare(menuPosition(a.menu.Trigger, mb.axis), menuPosition(b.menu.Trigger, mb.axis))
	})
	i := slices.Index(mb.entries, from)
	if i < 0 {
		return nil
	}
	for n := len(mb.entries); n > 1; n-- {
		i += dir
		if i < 0 || i >= len(mb.entries) {
			if !mb.loop {
				return nil
			}
			i = (i + len(mb.entries)) % len(mb.entries)
		}
		if target := mb.entries[i]; !target.disabled {
			target.menu.Trigger.Focus()
			if ui.Untrack(target.menu.Trigger.Focused) {
				return target
			}
		}
	}
	return nil
}

func (mb *MenubarParts) switchTo(from *menubarEntry, dir int) bool {
	target := mb.focusNext(from, dir)
	if target == nil {
		return !mb.loop
	}
	from.open.Set(false)
	target.menu.focusFirstOnOpen = true
	target.open.Set(true)
	return true
}

// MenubarMenuOptions configures an individual menu within a Menubar.
type MenubarMenuOptions struct {
	MenuOptions
	// Disabled disables this menu trigger and skips it during arrow-key
	// navigation and hover switching.
	Disabled bool
}

// MenubarMenuParts adds a trigger that participates in sibling navigation.
type MenubarMenuParts struct {
	*MenuParts
	Trigger MenuTrigger
}

// Menu creates a menu trigger inside Root and coordinates it with sibling menus.
// Call this inside mb.Root.Children.
func (mb *MenubarParts) Menu(label string, open *ui.Signal[bool], opts ...MenubarMenuOptions) *MenubarMenuParts {
	if len(opts) > 1 {
		panic("headless: Menubar.Menu takes at most one MenubarMenuOptions")
	}
	var o MenubarMenuOptions
	if len(opts) == 1 {
		o = opts[0]
	}
	// RoleMenuItem inside RoleMenuBar preserves MyGo's PosInSet/SetSize counts.
	trigger := Button(label).Role(ui.RoleMenuItem).HasPopup(ui.PopupMenu)
	menu := MenuOn(trigger, open, o.MenuOptions)
	entry := &menubarEntry{
		menu:     menu,
		open:     open,
		disabled: mb.disabled || o.Disabled,
	}
	if entry.disabled {
		trigger.Disabled(true)
	}
	mb.entries = append(mb.entries, entry)
	ui.OnCleanup(func() {
		mb.entries = slices.DeleteFunc(mb.entries, func(e *menubarEntry) bool { return e == entry })
	})

	// Enforce single-open invariant even when open signals are written externally.
	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			return
		}
		if entry.disabled {
			open.Set(false)
			return
		}
		mb.closeOthers(entry)
	})

	// Switch open menus on hover once any menu in the bar is open.
	trigger.OnHover(func(in bool) {
		if !in || entry.disabled || entry.open.Peek() || !mb.anyOpen() {
			return
		}
		mb.closeOthers(entry)
		entry.open.Set(true)
	})

	// Trigger keyboard handling (chained ahead of MenuBase's OnKey and FocusGroup).
	trigger.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 || open.Peek() {
			return false
		}
		// MenuBase takes Up/Down to open. Intercept them on vertical
		// bars and leave Home/End and horizontal looping to FocusGroup.
		if mb.axis == ui.Horizontal && mb.loop {
			return false
		}
		key := logicalKey(mb.Root, k.Key)
		var dir int
		switch {
		case mb.axis == ui.Vertical && key == ui.KeyRight:
			menu.focusFirstOnOpen = true
			open.Set(true)
			return true
		case mb.axis == ui.Vertical && key == ui.KeyDown, mb.axis == ui.Horizontal && key == ui.KeyRight:
			dir = 1
		case mb.axis == ui.Vertical && key == ui.KeyUp, mb.axis == ui.Horizontal && key == ui.KeyLeft:
			dir = -1
		default:
			return false
		}
		mb.focusNext(entry, dir)
		return true
	})

	// Horizontal menubar: Left/Right inside an open root menu switches menus.
	// Submenu triggers keep Right to open their submenu; items inside submenus
	// or horizontal RadioRows do not carry this hook.
	if mb.axis == ui.Horizontal {
		menu.onItemKey = func(k ui.KeyEvent, isSubTrigger bool) bool {
			if k.Mods != 0 {
				return false
			}
			switch logicalKey(mb.Root, k.Key) {
			case ui.KeyRight:
				if isSubTrigger {
					return false
				}
				return mb.switchTo(entry, 1)
			case ui.KeyLeft:
				return mb.switchTo(entry, -1)
			}
			return false
		}
	}

	return &MenubarMenuParts{MenuParts: menu, Trigger: MenuTrigger{
		Element: trigger,
		setDisabled: func(disabled bool) {
			entry.disabled = mb.disabled || o.Disabled || disabled
			trigger.Disabled(entry.disabled)
			if entry.disabled && open.Peek() {
				menu.focusFirstOnOpen = false
				open.Set(false)
			}
		},
	}}
}
