package headless

import (
	"slices"

	"github.com/Cyenoch/mygostack/action"
	"github.com/Cyenoch/mygostack/history"
	"github.com/egoist/mygo/ui"
)

// CommandScope registers local actions until unmount. A nil active reader
// keeps the scope active for the entire lifetime of the component.
func CommandScope(r *action.Registry, scope action.Scope, active ui.Reader[bool], specs ...action.Spec) {
	if scope == action.ScopeGlobal {
		panic("headless: a command scope needs a name")
	}
	local := slices.Clone(specs)
	for i := range local {
		local[i].Scopes = []action.Scope{scope}
	}
	ui.OnCleanup(r.RegisterAll(local...))
	if active == nil {
		action.UseScope(r, scope)
	} else {
		action.UseScopeWhen(r, scope, active)
	}
}

// CommandMenu adds actions to a Menu or ContextMenu popup. The renderer
// owns the row content. The registry owns visibility, checks and invocation.
func CommandMenu(menu *MenuParts, r *action.Registry, ids []action.ID, render func(ui.Element, ui.Reader[action.ButtonState])) {
	commandControls(r, ids, action.SourceMenu, menu.Item, render)
}

// ContextActions builds inline buttons for the actions in the current scope.
func ContextActions(r *action.Registry, ids []action.ID, render func(ui.Element, ui.Reader[action.ButtonState])) {
	commandControls(r, ids, action.SourceButton, Button[string], render)
}

func commandControls(r *action.Registry, ids []action.ID, source action.InvokeSource, makeControl func(string) ui.Element, render func(ui.Element, ui.Reader[action.ButtonState])) {
	for _, id := range ids {
		binding := r.Binding(id)
		// Only structural changes replace the control. Keep focus on rebinding.
		type shape struct {
			label           string
			visible, toggle bool
		}
		ui.DynamicOn(func() shape {
			b := binding.Get()
			return shape{b.Label, b.Visible, b.HasChecked}
		}, func(item shape) {
			if !item.visible {
				return
			}
			el := makeControl(item.label).Disabled(func() bool { return !binding.Get().Enabled }).
				Description(func() string { return binding.Get().ShortcutText }).
				OnClick(func() { r.Invoke(id, source) })
			if item.toggle {
				if source == action.SourceMenu {
					el.Role(ui.RoleMenuItemCheckBox)
				} else {
					el.Role(ui.RoleToggleButton)
				}
				el.Checked(func() bool { return binding.Get().Checked })
			}
			render(el, binding)
		})
	}
}

// KeyboardHint follows the registry's hint mode and primary chord.
// Pair it with a control whose accessible description includes the shortcut.
func KeyboardHint(r *action.Registry, id action.ID) ui.Element {
	visible := r.HintVisible(id)
	// HintAll also covers actions outside the active scope, where Binding is empty.
	return ui.Text(func() string {
		if chords := r.Shortcuts(id); len(chords) > 0 {
			return chords[0].String()
		}
		return ""
	}).Hidden(func() bool { return !visible.Get() }).AccessHidden(true)
}

// ShortcutRecorder edits the first single-stroke binding with MyGo's
// native recorder. Other bindings, including multi-step chords, survive.
func ShortcutRecorder(r *action.Registry, id action.ID, label string) *ui.ShortcutRecorderElement {
	value := ui.NewSignal(ui.KeyShortcut{}).OwnedWrite()
	single := func(chord action.Chord) bool { return len(chord) == 1 }
	ui.Watch(func() ui.KeyShortcut {
		chords := r.Shortcuts(id)
		if i := slices.IndexFunc(chords, single); i >= 0 {
			return chords[i][0]
		}
		return ui.KeyShortcut{}
	}, func(key, _ ui.KeyShortcut) { value.Set(key) })
	recorder := ui.ShortcutRecorder(value).Label(label).Validate(r.ValidateShortcut(id))
	recorder.OnChange(func() {
		chords := r.Shortcuts(id)
		i := slices.IndexFunc(chords, single)
		key := value.Peek()
		if key.IsZero() {
			if i < 0 {
				return
			}
			chords = slices.Delete(chords, i, i+1)
		} else if i >= 0 {
			chords[i] = action.Chord{key}
		} else {
			chords = append(chords, action.Chord{key})
		}
		r.SetShortcuts(id, chords...)
	})
	return recorder
}

// UndoRedo returns editable action specs backed by the snapshot stack.
// Register them globally or pass them to CommandScope for a local editor.
func UndoRedo[T any](stack *history.Stack[T], undoID, redoID action.ID) []action.Spec {
	return []action.Spec{
		{
			ID: undoID, Label: "Undo", Category: "Edit",
			Shortcuts: []action.Chord{action.Single(ui.Cmd, ui.KeyZ)},
			Enabled:   stack.CanUndo, Run: func(action.ExecContext) { stack.Undo() },
		},
		{
			ID: redoID, Label: "Redo", Category: "Edit",
			Shortcuts: []action.Chord{action.Single(ui.Cmd|ui.Shift, ui.KeyZ)},
			Enabled:   stack.CanRedo, Run: func(action.ExecContext) { stack.Redo() },
		},
	}
}
