package uiarc

import (
	"github.com/Cyenoch/mygostack/action"
	"github.com/Cyenoch/mygostack/fuzzy"
	"github.com/Cyenoch/mygoui/headless"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

// ActionPaletteOptions identifies the host action that opens the palette.
type ActionPaletteOptions struct {
	// Toggle omits the opener from results and lets its primary Cmd/Ctrl
	// shortcut close the palette while the dialog holds root keys.
	Toggle action.ID
}

// ActionPalette shows the registry's available commands grouped by category.
// The host mounts the registry with action.Mount and owns the opening shortcut.
func ActionPalette(state *command.State, r *action.Registry, opts ...ActionPaletteOptions) {
	var toggle action.ID
	if len(opts) > 0 {
		toggle = opts[0].Toggle
	}
	headless.CommandPalette(state, r, toggle, commandView(state))
}

func commandTitles(query *ui.Signal[string], tokens func() Tokens) func(string) ui.Element {
	pattern := ui.NewMemoFunc(func() fuzzy.Pattern {
		return fuzzy.Compile(query.Get())
	}, nil)
	return func(title string) ui.Element {
		var spans []ui.Span
		return ui.Spans(func() []ui.Span {
			spans = fuzzy.HighlightSpansInto(spans, title, pattern.Get(), style.Background(matchHighlightColor(tokens())))
			return spans
		})
	}
}
