package headless

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Input returns an unstyled single-line text input editing value.
// Compose it with Label, Placeholder, ReadOnly, Disabled, OnChange, or
// FieldParts.Control as needed.
func Input(value *ui.Signal[string]) *ui.TextInputElement {
	if value == nil {
		panic("headless.Input: nil value signal")
	}
	in := ui.TextInputBase(value)
	in.BaseStyle(s.Cursor(s.CursorText), controlMotion)
	return in
}
