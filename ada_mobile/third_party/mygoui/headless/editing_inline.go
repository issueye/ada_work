package headless

import "github.com/egoist/mygo/ui"

// InlineEditPhase is the explicit state machine of InlineEdit.
type InlineEditPhase uint8

const (
	InlineIdle InlineEditPhase = iota
	InlineEditing
	InlineError
)

// InlineEditBlurAction determines how InlineEdit responds when focus leaves the editor.
type InlineEditBlurAction uint8

const (
	InlineBlurCommit InlineEditBlurAction = iota
	InlineBlurCancel
)

type InlineEditOptions struct {
	Label       string
	Placeholder string
	BlurAction  InlineEditBlurAction
	Validate    func(string) string
	OnCommit    func(string) error
	Phase       *ui.Signal[InlineEditPhase]
}

type InlineEditParts struct {
	Editing      func() bool
	Invalid      func() bool
	Error        func() string
	Text         func() string
	Trigger      func() ui.Element
	Input        func() *ui.TextInputElement
	Save, Cancel func()
}

// InlineEdit keeps the draft local until validation and persistence both succeed.
// Mount Input and Trigger in opposing branches of ui.Show(Editing, ...).
func InlineEdit(value *ui.Signal[string], options InlineEditOptions) InlineEditParts {
	window := ui.Current()
	phase := options.Phase
	if phase == nil {
		phase = ui.NewSignal(InlineIdle)
	}
	draft := ui.NewSignal(value.Peek())
	errMsg := ui.NewSignal("")

	placeholder := options.Placeholder
	if placeholder == "" {
		placeholder = "Click to edit"
	}
	ariaLabel := options.Label
	if ariaLabel == "" {
		ariaLabel = "Edit text"
	}

	var displayBtn ui.Element
	var editor *ui.TextInputElement

	isEditing := func() bool { return phase.Get() != InlineIdle }
	invalid := func() bool { return phase.Get() == InlineError }
	start := func() {
		if phase.Peek() != InlineIdle {
			return
		}
		draft.Set(value.Peek())
		errMsg.Set("")
		phase.Set(InlineEditing)
		window.Post(func() {
			if editor != nil && editor.Valid() && phase.Peek() != InlineIdle {
				editor.Focus()
			}
		})
	}
	finish := func(refocus bool) {
		draft.Set(value.Peek())
		errMsg.Set("")
		phase.Set(InlineIdle)
		if refocus {
			window.Post(func() {
				if displayBtn.Valid() && phase.Peek() == InlineIdle {
					displayBtn.Focus()
				}
			})
		}
	}
	commit := func(refocus bool) {
		if phase.Peek() == InlineIdle {
			return
		}
		next := draft.Peek()
		if options.Validate != nil {
			if msg := options.Validate(next); msg != "" {
				errMsg.Set(msg)
				phase.Set(InlineError)
				return
			}
		}
		if options.OnCommit != nil {
			if err := options.OnCommit(next); err != nil {
				errMsg.Set(err.Error())
				phase.Set(InlineError)
				return
			}
		}

		value.Set(next)
		finish(refocus)
	}
	save := func() { commit(true) }
	cancel := func() { finish(true) }
	ui.Watch(draft.Get, func(_, _ string) {
		if phase.Peek() == InlineError {
			errMsg.Set("")
			phase.Set(InlineEditing)
		}
	})

	return InlineEditParts{
		Editing: isEditing, Invalid: invalid, Error: errMsg.Get,
		Text: func() string {
			if v := value.Get(); v != "" {
				return v
			}
			return placeholder
		},
		Save: save, Cancel: cancel,
		Trigger: func() ui.Element {
			displayBtn = Button(ariaLabel).Value(value).OnClick(start).OnKey(func(k ui.KeyEvent) bool {
				if k.Mods == 0 && (k.Key == ui.KeyEnter || k.Key == ui.KeySpace || k.Key == ui.KeyF2) {
					start()
					return true
				}
				return false
			})
			return displayBtn
		},
		Input: func() *ui.TextInputElement {
			ed := Input(draft)
			editor = ed
			ed.Label(ariaLabel).Placeholder(placeholder)
			ed.Element.Invalid(invalid)
			ed.OnSubmit(save)
			ed.OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEscape && k.Mods == 0 {
					cancel()
					return true
				}
				return false
			})
			ed.OnFocus(func(in bool) {
				if in || phase.Peek() == InlineIdle {
					return
				}
				if options.BlurAction == InlineBlurCancel {
					finish(false)
				} else {
					commit(false)
				}
			})
			return ed
		},
	}
}
