package headless

import "github.com/egoist/mygo/ui"

// PasswordFieldOptions configures optional behavior for PasswordField.
type PasswordFieldOptions struct {
	// NewPassword sets AutofillNewPassword instead of AutofillPassword while
	// hidden. While revealed, autofill is always turned off (AutofillNone).
	NewPassword bool
}

// PasswordFieldParts groups unstyled, composable parts for a password input
// with a visibility toggle.
type PasswordFieldParts struct {
	value       *ui.Signal[string]
	revealed    *ui.Signal[bool]
	newPassword bool
	st          *passwordFieldState
}

type passwordFieldState struct {
	input  ui.Element
	toggle ui.Element
}

// PasswordField returns unstyled parts editing value with visibility controlled
// by revealed. If revealed is nil, an internal signal initialized to false is
// created.
func PasswordField(value *ui.Signal[string], revealed *ui.Signal[bool], opts ...PasswordFieldOptions) PasswordFieldParts {
	if value == nil {
		panic("headless.PasswordField: nil value signal")
	}
	if len(opts) > 1 {
		panic("headless.PasswordField: expected at most one PasswordFieldOptions")
	}
	var o PasswordFieldOptions
	if len(opts) == 1 {
		o = opts[0]
	}
	if revealed == nil {
		revealed = ui.NewSignal(false)
	}
	return PasswordFieldParts{
		value:       value,
		revealed:    revealed,
		newPassword: o.NewPassword,
		st:          &passwordFieldState{},
	}
}

// Group returns an unstyled horizontal container grouping Input and Toggle.
func (p PasswordFieldParts) Group() ui.Element {
	return ui.Row().Role(ui.RoleGroup)
}

// Input returns the unstyled password input, masked while revealed is false.
// Autofill switches to AutofillNone while revealed.
func (p PasswordFieldParts) Input() *ui.TextInputElement {
	in := p.InputWithAutofill(p.hiddenAutofill())
	ui.Effect(func() {
		if p.Revealed() {
			in.Autofill(ui.AutofillNone)
		} else {
			in.Autofill(p.hiddenAutofill())
		}
	})
	return in
}

func (p PasswordFieldParts) hiddenAutofill() ui.AutofillKind {
	if p.newPassword {
		return ui.AutofillNewPassword
	}
	return ui.AutofillPassword
}

// InputWithAutofill sets the initial hint once. Visibility changes preserve
// any later Autofill override on the returned editor.
func (p PasswordFieldParts) InputWithAutofill(kind ui.AutofillKind) *ui.TextInputElement {
	in := Input(p.value).Password(func() bool { return !p.Revealed() }).Autofill(kind)
	p.st.input = in.Element
	if p.st.toggle.Valid() {
		p.st.toggle.Controls(in.Element)
	}
	return in
}

// Toggle returns an unstyled toggle button controlling password visibility,
// linked to Input via Controls regardless of construction order.
func (p PasswordFieldParts) Toggle(label string) ui.Element {
	btn := Toggle(p.revealed, label)
	p.st.toggle = btn
	if p.st.input.Valid() {
		btn.Controls(p.st.input)
	}
	return btn
}

// ToggleIndicator returns an unstyled decorative element hidden from assistive
// technology. Pass true to show only while revealed, false to show only while
// hidden, or omit to always show.
func (p PasswordFieldParts) ToggleIndicator(match ...bool) ui.Element {
	el := ui.Box().AccessHidden(true)
	if len(match) > 0 {
		want := match[0]
		fadeOnShow(el, func() bool { return p.revealed.Get() != want })
	}
	return el
}

// Revealed reports whether the password is currently shown in plain text.
func (p PasswordFieldParts) Revealed() bool { return p.revealed.Get() }
