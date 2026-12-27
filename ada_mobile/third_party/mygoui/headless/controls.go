// Package headless provides unstyled, composable MyGo controls.
// Construct parts in a view. Supply the state, accessible names, children
// and styles. Use OnChange to observe user edits, and signal bindings to
// follow all changes. OnClick replaces the control's activation handler.
package headless

import (
	"github.com/Cyenoch/mygostack/selection"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BaseStyle replaces the native base, including its row layout.
var (
	rowBaseStyle    = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), controlMotion)
	controlRowStyle = s.Of(rowBaseStyle, s.NoShrink(true))
	buttonRowStyle  = s.Of(controlRowStyle, s.Justify(s.Center))
	buttonBaseStyle = s.Of(buttonRowStyle, s.Width(s.Fit))
)

// Button fits its content. Use s.Width(s.Fill) for a full-width action.
func Button[Label ui.StringValue](label Label) ui.Element {
	return ui.ButtonBase().BaseStyle(buttonBaseStyle).Label(label)
}

// Checkbox exposes the checked state to styles and assistive technology.
func Checkbox(checked *ui.Signal[bool], label string) ui.Element {
	return ui.CheckboxBase(checked).BaseStyle(controlRowStyle).Label(label)
}

// TriStateCheckbox activates from mixed to checked.
func TriStateCheckbox(state *ui.Signal[ui.CheckState], label string) ui.Element {
	return ui.CheckboxStateBase(state).BaseStyle(controlRowStyle).Label(label)
}

// Switch toggles a setting. Draw the track and thumb in Children.
func Switch(on *ui.Signal[bool], label string) ui.Element {
	return ui.SwitchBase(on).BaseStyle(controlRowStyle).Label(label)
}

// Toggle is a button that stays pressed while on is true.
func Toggle(on *ui.Signal[bool], label string) ui.Element {
	return ui.ToggleBase(on).BaseStyle(buttonBaseStyle).Label(label)
}

// RadioGroup gives its radios one tab stop and arrow-key selection.
// The item constructor belongs inside the group's children.
func RadioGroup[K comparable](value *ui.Signal[K], label string, children func(item func(K, string) ui.Element)) ui.Element {
	return ui.RadioGroup(func() {
		children(func(key K, name string) ui.Element {
			return ui.RadioBase(value, key).BaseStyle(controlRowStyle).Label(name)
		})
	}).Label(label).BaseStyle(s.Gap(0))
}

// CheckboxGroupParts shares a multiple selection across checkboxes.
type CheckboxGroupParts[K comparable] struct {
	Root  ui.Element
	model *selection.Model[K]
}

// CheckboxGroup uses the model's visible enabled keys for its parent
// checkbox. Sync the model with the displayed keys before use. When using
// SyncDisabled, bind the same disabled state to each affected Item.
func CheckboxGroup[K comparable](model *selection.Model[K], label string) CheckboxGroupParts[K] {
	return CheckboxGroupParts[K]{ui.Column().Role(ui.RoleGroup).Label(label), model}
}

// Parent selects or clears all visible enabled items and reports partial selection.
func (g CheckboxGroupParts[K]) Parent(label string) ui.Element {
	m := g.model
	el := ui.Row().BaseStyle(rowBaseStyle).Focusable().Label(label).Role(ui.RoleCheckBox).
		Checked(func() bool { return m.CheckState() == selection.Checked }).
		AccessMixed(func() bool { return m.CheckState() == selection.Indeterminate })
	return el.OnClick(func() {
		before := ui.Untrack(m.CheckState)
		m.ToggleAllVisible()
		if before != ui.Untrack(m.CheckState) {
			el.SetChanged()
		}
	})
}

// Item makes an independently focusable checkbox in Root.
func (g CheckboxGroupParts[K]) Item(key K, label string) ui.Element {
	el := ui.Row().BaseStyle(rowBaseStyle).Focusable().Label(label).Role(ui.RoleCheckBox).
		Checked(func() bool { return g.model.IsSelected(key) })
	return bindToggle(el, g.model, key)
}

// ToggleSelection is the part of a selection.Model used by toggles and
// disclosures. IsSelected must read the current state reactively.
type ToggleSelection[K comparable] interface {
	IsSelected(K) bool
	Toggle(K)
}

// ToggleSignals binds independently controlled items without mirroring their
// values into another selection model. Each key must resolve to a stable signal.
type ToggleSignals[K comparable] func(K) *ui.Signal[bool]

func (signals ToggleSignals[K]) IsSelected(key K) bool { return signals(key).Get() }

func (signals ToggleSignals[K]) Toggle(key K) {
	on := signals(key)
	on.Set(!on.Peek())
}

// ToggleGroupParts holds a single or multiple selection with roving focus.
type ToggleGroupParts[K comparable] struct {
	Root         ui.Element
	model        ToggleSelection[K]
	boundedItems *[]ui.Element
}

// ToggleGroupOptions controls focus navigation within a toggle group.
type ToggleGroupOptions struct {
	NoLoop bool
}

// ToggleGroup uses the selection model's mode and empty-selection policy.
// Sync the model with the displayed keys and mirror disabled states on Items.
func ToggleGroup[K comparable](model ToggleSelection[K], label string, axis ui.Orientation, opts ...ToggleGroupOptions) ToggleGroupParts[K] {
	if len(opts) > 1 {
		panic("headless: ToggleGroup takes at most one ToggleGroupOptions")
	}
	if axis == 0 {
		axis = ui.Horizontal
	}
	root := ui.Row().Role(ui.RoleGroup).Label(label).Orientation(axis).FocusGroup(axis)
	if axis == ui.Vertical {
		root.BaseStyle(s.Direction(s.Vertical))
	}
	group := ToggleGroupParts[K]{Root: root, model: model}
	if len(opts) == 1 && opts[0].NoLoop {
		group.boundedItems = new([]ui.Element)
		root.OnKey(boundedMenuKeys(axis, group.boundedItems))
	}
	return group
}

// Item makes a toggle in Root. Arrow keys move focus without changing selection.
func (g ToggleGroupParts[K]) Item(key K, label string) ui.Element {
	el := Button(label).Role(ui.RoleToggleButton).Checked(func() bool { return g.model.IsSelected(key) })
	menuRegisterFocusable(g.boundedItems, el)
	return bindToggle(el, g.model, key)
}

func bindToggle[K comparable](el ui.Element, model ToggleSelection[K], key K) ui.Element {
	return el.OnClick(func() {
		selected := func() bool { return model.IsSelected(key) }
		before := ui.Untrack(selected)
		model.Toggle(key)
		if before != ui.Untrack(selected) {
			el.SetChanged()
		}
	})
}
