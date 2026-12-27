package headless

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ToolbarOptions configures a Toolbar container.
type ToolbarOptions struct {
	// Orientation defaults to ui.Horizontal.
	Orientation ui.Orientation
	// NoLoop disables wrap-around for toolbar controls and registered Items.
	NoLoop bool
	// Disabled marks every toolbar control created under this bar disabled.
	Disabled bool
}

// ToolbarItemOptions configures an individual toolbar control or group.
type ToolbarItemOptions struct {
	// Disabled disables interaction with the control.
	Disabled bool
	// NotFocusableWhenDisabled skips disabled controls during navigation.
	NotFocusableWhenDisabled bool
}

// ToolbarAction carries the activation policy through composition with MenuOn.
// Pass the action itself to MenuOn before extracting the underlying Element.
type ToolbarAction struct {
	label    string
	Element  ui.Element
	disabled bool
}

// MenuBase preserves focus while preventing a disabled action from opening a menu.
func (a ToolbarAction) MenuBase(open *ui.Signal[bool]) *ui.MenuParts {
	if !a.disabled {
		return a.Element.MenuBase(open)
	}
	// MenuBase installs its own activation handlers. Use a disabled anchor
	// covering the action so the real control remains a roving focus stop,
	// and the application can still open the menu through its signal.
	var menu *ui.MenuParts
	a.Element.HasPopup(ui.PopupMenu).Expanded(open).Children(func() {
		anchor := ui.Box().Label(a.label).BaseStyle(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0)).
			Disabled(true).IgnoreInput(true).AccessHidden(true)
		menu = anchor.MenuBase(open)
	})
	menu.Trigger = a.Element
	return menu
}

// OnFocus observes keyboard focus without changing activation policy.
func (a ToolbarAction) OnFocus(fn func(bool)) ToolbarAction {
	a.Element.OnFocus(fn)
	return a
}

// Disabled applies native disabling in addition to the toolbar policy.
func (a ToolbarAction) Disabled[V ui.BoolValue](value V) ToolbarAction {
	if !a.disabled {
		a.Element.Disabled(value)
	}
	return a
}

// Children adds custom content and retains the action's disabled policy.
func (a ToolbarAction) Children(fn func()) ToolbarAction {
	a.Element.Children(fn)
	return a
}

// Style applies attributes and retains the action's disabled policy.
func (a ToolbarAction) Style(attrs ...s.Attr) ToolbarAction {
	a.Element.Style(attrs...)
	return a
}

// ToolbarParts composes an unstyled RoleToolbar container with a single tab
// stop and arrow/Home/End roving focus.
type ToolbarParts struct {
	Root ui.Element

	axis     ui.Orientation
	disabled bool
	items    *[]ui.Element
}

// ToolbarGroupParts represents a logical group of controls inside a Toolbar.
type ToolbarGroupParts struct {
	Root     ui.Element
	bar      *ToolbarParts
	disabled bool
}

// OverflowToolbar uses MyGo's horizontal toolbar layout. Its children must be
// built in content so MyGo can transfer hidden actions to the More menu.
// Use Toolbar for a custom layout, vertical navigation or wrapping focus.
func OverflowToolbar(label string, content func()) ui.Element {
	root := ui.Toolbar(func() {
		if content != nil {
			content()
		}
	})
	return toolbarRoot(root, label, ui.Horizontal).BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center))
}

func toolbarRoot(root ui.Element, label string, axis ui.Orientation) ui.Element {
	return root.Role(ui.RoleToolbar).Orientation(axis).Label(label).FocusGroup(axis)
}

// Toolbar returns an unstyled toolbar container using MyGo's FocusGroup.
// Toolbar keeps Tab entry on the last focused control (or the first control),
// never jumping directly to a pressed toggle.
func Toolbar(label string, opts ...ToolbarOptions) *ToolbarParts {
	if len(opts) > 1 {
		panic("headless: Toolbar takes at most one ToolbarOptions")
	}
	var o ToolbarOptions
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
	tb := &ToolbarParts{
		Root:     toolbarRoot(root, label, axis),
		axis:     axis,
		disabled: o.Disabled,
	}
	if o.NoLoop {
		tb.items = new([]ui.Element)
		root.OnKey(boundedMenuKeys(axis, tb.items))
	}
	return tb
}

// Item registers a custom native focus target. Use it for every custom
// control participating in a NoLoop toolbar, including controls in groups.
func (tb *ToolbarParts) Item(el ui.Element) ui.Element {
	if tb.disabled {
		return el.Disabled(true)
	}
	menuRegisterFocusable(tb.items, el)
	return el
}

func toolbarItemOpts(opts []ToolbarItemOptions) ToolbarItemOptions {
	if len(opts) > 1 {
		panic("headless: toolbar item takes at most one ToolbarItemOptions")
	}
	if len(opts) == 1 {
		return opts[0]
	}
	return ToolbarItemOptions{}
}

func (tb *ToolbarParts) applyDisabled(el ui.Element, parentDisabled bool, o ToolbarItemOptions) bool {
	disabled := tb.disabled || parentDisabled || o.Disabled
	if disabled && o.NotFocusableWhenDisabled {
		el.Disabled(true)
		return true
	}
	menuRegisterFocusable(tb.items, el)
	if !disabled {
		return false
	}
	el.AccessDisabled(true)
	el.OnKey(func(k ui.KeyEvent) bool {
		return k.Mods == 0 && (k.Key == ui.KeyEnter || k.Key == ui.KeySpace)
	})
	return true
}

// Button returns a toolbar button participating in roving focus.
// Pass the activation handler here so disabled buttons stay inert.
func (tb *ToolbarParts) Button(label string, activate func(), opts ...ToolbarItemOptions) ToolbarAction {
	return tb.button(false, label, activate, toolbarItemOpts(opts))
}

func (tb *ToolbarParts) button(parentDisabled bool, label string, activate func(), o ToolbarItemOptions) ToolbarAction {
	el := Button(label)
	disabled := tb.applyDisabled(el, parentDisabled, o)
	if !disabled && activate != nil {
		el.OnClick(activate)
	}
	return ToolbarAction{Element: el, disabled: disabled, label: label}
}

// Toggle returns a toolbar toggle button bound to on. Disabled toggles remain
// focusable by default and ignore both pointer and keyboard activation.
func (tb *ToolbarParts) Toggle(on *ui.Signal[bool], label string, opts ...ToolbarItemOptions) ToolbarAction {
	return tb.toggle(false, on, label, toolbarItemOpts(opts))
}

func (tb *ToolbarParts) toggle(parentDisabled bool, on *ui.Signal[bool], label string, o ToolbarItemOptions) ToolbarAction {
	el := Button(label).Role(ui.RoleToggleButton).Checked(on)
	disabled := tb.applyDisabled(el, parentDisabled, o)
	el.OnClick(func() {
		if disabled {
			return
		}
		on.Set(!on.Peek())
		el.SetChanged()
	})
	return ToolbarAction{Element: el, disabled: disabled, label: label}
}

// Link returns a focusable toolbar link.
func (tb *ToolbarParts) Link(label string, activate func(), opts ...ToolbarItemOptions) ToolbarAction {
	a := tb.button(false, label, activate, toolbarItemOpts(opts))
	a.Element.Role(ui.RoleLink)
	return a
}

// Input returns an unstyled text input integrated into toolbar roving focus.
// Arrow keys stay inside the input while it has focus.
func (tb *ToolbarParts) Input(value *ui.Signal[string], label string, opts ...ToolbarItemOptions) *ui.TextInputElement {
	return tb.input(false, value, label, toolbarItemOpts(opts))
}

func (tb *ToolbarParts) input(parentDisabled bool, value *ui.Signal[string], label string, o ToolbarItemOptions) *ui.TextInputElement {
	el := Input(value)
	el.Label(label)
	disabled := tb.disabled || parentDisabled || o.Disabled
	if disabled && o.NotFocusableWhenDisabled {
		el.Disabled(true)
		return el
	}
	if disabled {
		el.ReadOnly(true).AccessDisabled(true)
	}
	menuRegisterFocusable(tb.items, el.Element)
	return el
}

// Separator returns an accessible separator oriented perpendicular to the
// toolbar unless orientation is explicitly provided.
func (tb *ToolbarParts) Separator(orientation ...ui.Orientation) ui.Element {
	if len(orientation) > 1 {
		panic("headless: Toolbar.Separator takes at most one orientation")
	}
	sepAxis := ui.Vertical
	if tb.axis == ui.Vertical {
		sepAxis = ui.Horizontal
	}
	if len(orientation) == 1 && orientation[0] != 0 {
		sepAxis = orientation[0]
	}
	return ui.Box().Role(ui.RoleSeparator).Orientation(sepAxis)
}

// Group creates a logical group container inside the toolbar. Controls created
// via the returned ToolbarGroupParts inherit its disabled state.
func (tb *ToolbarParts) Group(label string, opts ...ToolbarItemOptions) ToolbarGroupParts {
	o := toolbarItemOpts(opts)
	var root ui.Element
	if tb.axis == ui.Vertical {
		root = ui.Column()
	} else {
		root = ui.Row()
	}
	root.Role(ui.RoleGroup).Orientation(tb.axis).Label(label)
	return ToolbarGroupParts{
		Root:     root,
		bar:      tb,
		disabled: tb.disabled || o.Disabled,
	}
}

// Button returns a button inside the group.
func (g ToolbarGroupParts) Button(label string, activate func(), opts ...ToolbarItemOptions) ToolbarAction {
	return g.bar.button(g.disabled, label, activate, toolbarItemOpts(opts))
}

// Toggle returns a toggle button inside the group.
func (g ToolbarGroupParts) Toggle(on *ui.Signal[bool], label string, opts ...ToolbarItemOptions) ToolbarAction {
	return g.bar.toggle(g.disabled, on, label, toolbarItemOpts(opts))
}

// Link returns a link inside the group.
func (g ToolbarGroupParts) Link(label string, activate func(), opts ...ToolbarItemOptions) ToolbarAction {
	a := g.bar.button(g.disabled, label, activate, toolbarItemOpts(opts))
	a.Element.Role(ui.RoleLink)
	return a
}

// Input returns a text input inside the group.
func (g ToolbarGroupParts) Input(value *ui.Signal[string], label string, opts ...ToolbarItemOptions) *ui.TextInputElement {
	return g.bar.input(g.disabled, value, label, toolbarItemOpts(opts))
}
