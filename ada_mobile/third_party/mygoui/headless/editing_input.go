package headless

import "github.com/egoist/mygo/ui"

type InputGroupParts struct {
	Root   ui.Element
	Editor func(*ui.TextInputElement) *ui.TextInputElement
	Action func(label string, run func()) ui.Element
}

// InputGroup routes clicks on non-interactive affixes to the mounted editor.
// Action keeps the insertion point while a pointer invokes an adjacent command.
func InputGroup(label string) InputGroupParts {
	var editor *ui.TextInputElement
	root := ui.Row().Group().Role(ui.RoleGroup).OnClick(func() {
		if editor != nil && editor.Valid() {
			editor.Focus()
		}
	})
	return InputGroupParts{
		Root: root,
		Editor: func(input *ui.TextInputElement) *ui.TextInputElement {
			editor = input
			if label != "" {
				editor.Label(label)
			}
			return editor
		},
		Action: func(label string, run func()) ui.Element {
			return Button(label).KeepFocus().OnClick(run)
		},
	}
}

type ScrubInputParts struct {
	Root      ui.Element
	Handle    func() *ScrubAreaParts
	Input     func() *ui.TextInputElement
	Scrubbing func() bool
}

// ScrubInput combines a native drag handle and a fixed-precision editor.
// Both share NumberField's bounds, draft and gesture state.
func ScrubInput(value *ui.Signal[float64], lo, hi, step float64, label string, drag ui.ScrubOptions) ScrubInputParts {
	field := NumberField(value, lo, hi, step, NumberFieldOptions{NumberInputMode: true, Scrubbing: drag.Scrubbing})
	return ScrubInputParts{
		Root:      field.Root.Group().Role(ui.RoleGroup).BaseStyle(rowBaseStyle),
		Scrubbing: field.Scrubbing,
		Handle: func() *ScrubAreaParts {
			area := field.ScrubArea(drag)
			if label != "" {
				area.Label("Adjust " + label)
			}
			return area
		},
		Input: func() *ui.TextInputElement {
			editor := field.Input()
			if label != "" {
				editor.Label(label)
			}
			return editor
		},
	}
}
