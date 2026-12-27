package uiarc

import (
	"context"

	"github.com/Cyenoch/mygostack/form"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BoundField renders a styled field bound to a typed *form.Field[T].
// It passes f.Signal() to control inside the package's invalid-border context,
// applies standard field spacing and optional description text, wires
// OnFocusLeave to f.Blur and Error to f.Error, and registers the resolved
// control with form.BindField once.
func BoundField[T any](label string, f *form.Field[T], description string, control func(*ui.Signal[T]), attrs ...s.Attr) *ui.FieldElement {
	if f == nil {
		panic("mygoui.BoundField: nil *form.Field")
	}
	if control == nil {
		panic("mygoui.BoundField: nil control builder")
	}
	return renderField(label, description, headless.ModelField(f), func() {
		control(f.Signal())
	}, attrs)
}

// BoundForm renders a named form with a validation and submission error banner.
// Prepare captures values on the UI thread and returns background work, or
// may be nil for validation alone. Wire submit to OnClick or OnSubmit and
// pending to Disabled on the submit button.
func BoundForm(label string, model *form.Form, prepare func() func(context.Context) error, content func(submit func(), pending func() bool), attrs ...s.Attr) ui.Element {
	tokens := CurrentTokens()
	parts := headless.Form(model, label, prepare)
	return parts.Root.BaseStyle(formFace).Style(attrs...).Children(func() {
		parts.Error().BaseStyle(s.FontSize(TypeScale.SM)).
			Style(s.TextColor(func() s.Color { return tokens().Danger }))
		content(parts.SubmitForm, parts.Pending)
	})
}
