package headless

import (
	"github.com/Cyenoch/mygostack/form"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FieldBehavior connects blur and validation to either a native field or
// individually composed parts. Its zero value has no validation.
type FieldBehavior struct {
	Blur    func()
	Error   func() string
	binding form.FieldBinding
}

// ModelField connects validation and first-error focus to a MyGoStack field.
func ModelField[T any](model *form.Field[T]) FieldBehavior {
	if model == nil {
		panic("headless.Field: nil *form.Field")
	}
	return FieldBehavior{Blur: model.Blur, Error: model.Error, binding: model}
}

// Invalid follows the currently visible validation message.
func (b FieldBehavior) Invalid() bool { return b.Error != nil && b.Error() != "" }

func (b FieldBehavior) bind(target ui.Element) {
	if b.binding == nil {
		return
	}
	if target.Valid() {
		form.BindField(b.binding, target)
	} else {
		form.BindField(b.binding)
	}
}

// Attach connects a native field after MyGo resolves the control built by
// its children. FieldElement.Error already links the message and invalid state.
func (b FieldBehavior) Attach(field *ui.FieldElement) {
	if b.Blur != nil {
		field.OnFocusLeave(b.Blur)
	}
	if b.Error != nil {
		field.Error(b.Error)
	}
	b.bind(field.Control())
}

// FieldParts groups an unstyled field container with its label, control link,
// description, and validation error message, backed by a *form.Field[T].
type FieldParts[T any] struct {
	Root     ui.Element
	model    *form.Field[T]
	st       *fieldState
	behavior FieldBehavior
}

type fieldState struct {
	label   ui.Element
	control ui.Element
	descs   []ui.Element
	errEl   ui.Element
}

// Field returns unstyled parts bound to model. Leaving focus from Root blurs
// the field to trigger blur-based validation. Call Control with any composable
// control element to link label, descriptions, error message, invalid state,
// and form.BindField regardless of part construction order.
func Field[T any](model *form.Field[T]) FieldParts[T] {
	behavior := ModelField(model)
	root := ui.Column().OnFocusLeave(behavior.Blur)
	return FieldParts[T]{
		Root:     root,
		behavior: behavior,
		model:    model,
		st:       &fieldState{},
	}
}

// Label returns an unstyled text element that names the field's control and
// forwards clicks to focus or toggle it.
func (f FieldParts[T]) Label(text string) ui.Element {
	el := ui.Text(text)
	f.st.label = el
	if f.st.control.Valid() {
		f.st.control.LabelledBy(el)
	}
	return el
}

// Control attaches el as the field's control, marks it invalid reactively from
// model.Error, links any Label, Description, and Error parts, and registers the focus target
// with form.BindField. For composite controls, pass the actual input as the
// second argument, e.g. field.Control(otp.Root, first.Element).
func (f FieldParts[T]) Control(el ui.Element, focus ...ui.Element) ui.Element {
	if len(focus) > 1 {
		panic("headless.Field.Control: expected at most one focus target")
	}
	if !el.Valid() {
		return el
	}
	st := f.st
	target := el
	if len(focus) == 1 {
		target = focus[0]
	}
	st.control = target
	target.Invalid(f.Invalid)
	if st.label.Valid() {
		target.LabelledBy(st.label)
	}
	for _, desc := range st.descs {
		if desc.Valid() {
			target.DescribedBy(desc)
		}
	}
	if st.errEl.Valid() {
		target.ErrorMessage(st.errEl)
	}
	f.behavior.bind(target)
	return el
}

// Description returns an unstyled text element linked to the field's control
// via DescribedBy. Multiple descriptions are read in construction order.
func (f FieldParts[T]) Description(text string) ui.Element {
	el := ui.Text(text)
	f.st.descs = append(f.st.descs, el)
	if f.st.control.Valid() {
		f.st.control.DescribedBy(el)
	}
	return el
}

// Error returns an unstyled alert element showing model.Error while non-empty
// and linked to the field's control via ErrorMessage.
func (f FieldParts[T]) Error() ui.Element {
	el := validationAlert(f.model.Error)
	f.st.errEl = el
	if f.st.control.Valid() {
		f.st.control.ErrorMessage(el)
	}
	return el
}

// Status returns the field's current validation status reactively.
func (f FieldParts[T]) Status() form.FieldStatus { return f.model.Status() }

// Invalid reports whether the field currently has a non-empty error reactively.
func (f FieldParts[T]) Invalid() bool { return f.behavior.Invalid() }

// Valid reports whether the field has passed validation reactively.
func (f FieldParts[T]) Valid() bool { return f.model.Phase() == form.FieldValid }

// Dirty reports whether the field differs from its baseline reactively.
func (f FieldParts[T]) Dirty() bool { return f.model.Dirty() }

// Touched reports whether the field has been edited or blurred reactively.
func (f FieldParts[T]) Touched() bool { return f.model.Touched() }

// Blurred reports whether the field has lost focus reactively.
func (f FieldParts[T]) Blurred() bool { return f.model.Blurred() }

// Keep the last message painted while its space closes. The control keeps a
// single ErrorMessage relation across repeated validation failures.
func validationAlert(message func() string) ui.Element {
	text := ui.NewSignal("")
	empty := func() bool { return message() == "" }
	el := ui.Text(text).Role(ui.RoleAlert).BaseStyle(disclosureMotion).
		Style(s.When(empty, s.Opacity(0), s.Collapse(true))).
		AccessHidden(empty).IgnoreInput(empty).Hidden(func() bool { return text.Get() == "" })
	moving := el.Transitioning()
	ui.Watch(message, func(next, _ string) {
		if next != "" {
			text.Set(next)
		}
	})
	// Watch owns the frame hook only during exit. An incoming message cancels it.
	ui.Watch(func() bool { return empty() && text.Get() != "" }, func(leaving, _ bool) {
		if leaving {
			ui.AfterFrame(func() {
				if !moving.Peek() {
					text.Set("")
				}
			})
		}
	})
	return el
}
