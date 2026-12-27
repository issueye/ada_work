package headless

import "github.com/egoist/mygo/ui"

// FieldsetParts groups an unstyled fieldset container with its legend element.
type FieldsetParts struct {
	Root   ui.Element
	legend string
}

// Fieldset returns an unstyled group of related fields named legend.
// Disabling Root disables all controls inside it.
func Fieldset(legend string) FieldsetParts {
	// Use Label rather than LabelledBy on Root: MyGo's LabelledBy on a
	// RoleGroup delegates naming to the first descendant control instead of
	// naming the group itself.
	root := ui.Column().Role(ui.RoleGroup).Label(legend)
	return FieldsetParts{
		Root:   root,
		legend: legend,
	}
}

// Legend returns an unstyled text element displaying the fieldset's legend.
func (f FieldsetParts) Legend() ui.Element {
	return ui.Text(f.legend)
}
