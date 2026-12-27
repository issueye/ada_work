package headless

import (
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

func matchSuggestions(all []string, query string, excludeExact bool) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return all
	}
	var starts, contains []string
	for _, option := range all {
		if excludeExact && strings.EqualFold(option, q) {
			continue
		}
		lower := strings.ToLower(option)
		switch {
		case strings.HasPrefix(lower, q):
			starts = append(starts, option)
		case strings.Contains(lower, q):
			contains = append(contains, option)
		}
	}
	return append(starts, contains...)
}

// StringSuggestions binds a text picker to live, unique string options.
// Matching prefixes precede other substrings. Empty results hide the popup
// without losing the search, so asynchronous results can appear later.
type StringSuggestions struct {
	Input    *ui.TextInputElement
	ps       *SuggestParts[string]
	shown    *ui.Memo[[]string]
	selected *ui.Signal[string]
}

// StringCombobox edits a separate draft and commits only a chosen option.
func StringCombobox(selected, draft *ui.Signal[string], values func() []string) *StringSuggestions {
	cb := Combobox(selected, draft, nil, ComboboxOptions[string]{AutoHighlight: true, FormatLabel: func(v string) string { return v }})
	cb.ps.preferred = func(v string) bool { return cb.selected.Peek() == v }
	list := bindStrings(cb.ps, values, func(all []string, q string) []string { return matchSuggestions(all, q, false) })
	list.selected = cb.selected
	return list
}

// StringAutocomplete edits value directly and omits exact matches while typing.
func StringAutocomplete(value *ui.Signal[string], values func() []string) *StringSuggestions {
	ac := Autocomplete(value, nil, AutocompleteOptions[string]{AutoHighlight: true, OpenOnInputClick: true})
	ac.ps.preferred = func(v string) bool { return ac.ps.text.Peek() == v }
	return bindStrings(ac.ps, values, func(all []string, q string) []string { return matchSuggestions(all, q, true) })
}

func bindStrings(ps *SuggestParts[string], values func() []string, filter func([]string, string) []string) *StringSuggestions {
	return bindStringResults(ps, func() []string {
		all := values()
		if !ps.Filtering() {
			return all
		}
		return filter(all, ps.baseQuery.Get())
	})
}

func bindStringResults(ps *SuggestParts[string], results func() []string) *StringSuggestions {
	ps.visible = ui.NewSignal(false)
	ps.cfg.keepHighlight = true
	ps.cfg.onEscape = nil
	shown := ui.NewMemoFunc(func() []string {
		if !ps.open.Get() {
			return nil
		}
		return results()
	}, slices.Equal[[]string])
	ui.WatchFunc(shown.Get, func(items, _ []string) {
		ps.order = items
		ps.visible.Set(len(items) > 0)
		ps.itemsChanged()
	}, slices.Equal[[]string])
	ui.Watch(ps.visible.Get, func(on, _ bool) {
		if !on && len(shown.Peek()) != 0 {
			ps.closeInternal()
		}
	})
	return &StringSuggestions{Input: ps.Input, ps: ps, shown: shown}
}

// Open includes a pending search. Expanded reports actual popup visibility.
func (l *StringSuggestions) Open() bool     { return l.ps.Open() }
func (l *StringSuggestions) Expanded() bool { return l.ps.expanded() }

// Terms returns the active search text for highlighting.
func (l *StringSuggestions) Terms() []string {
	if q := strings.TrimSpace(l.ps.FilterQuery()); q != "" {
		return []string{q}
	}
	return nil
}

// Clear resets the editor and shows all choices.
func (l *StringSuggestions) Clear(label string) ui.Element {
	return l.ps.clearButton(label, func() {
		if l.selected != nil {
			l.selected.Set("")
		}
		l.ps.commitText("")
	})
}

// Trigger toggles the options while keeping keyboard focus in the editor.
func (l *StringSuggestions) Trigger(label string) ui.Element { return l.ps.Trigger(label) }

// Popup anchors the list to the full field. The renderer styles registered rows.
func (l *StringSuggestions) Popup(anchor ui.Element, panel func(ui.Element), row func(ui.Element, string), place ...ui.Placement) {
	anchor.OnClick(func() { l.Input.Focus() })
	ui.PopoverBase(anchor, l.ps.visible, attachedMotion(PopupMotion(), func(el ui.Element) {
		l.ps.fillPanel(el, func(el ui.Element) {
			panel(el)
			ui.For(l.shown, func(v string) string { return v }, func(v string) {
				item := l.ps.item(v, v, nil)
				row(item.Element, v)
			})
		})
	}), place...)
}

// TagInputParts adds comma-separated and free-form entry to a suggestion list.
type TagInputParts struct {
	*StringSuggestions
	external *ui.Signal[bool]
}

// TagInput accepts unique trimmed tags and excludes existing tags from results.
func TagInput(tags *ui.Signal[[]string], values func() []string) *TagInputParts {
	external := ui.NewSignal(false).OwnedWrite()
	draft := ui.NewSignal("").OwnedWrite()
	cb := ComboboxMultiple(tags, draft, nil, ComboboxOptions[string]{AutoHighlight: true, DisableOpenOnClick: true})
	ps := cb.ps
	ps.cfg.keepHighlightOnEdit = true
	if values == nil {
		ps.Input.AutoComplete(ui.AutoCompleteNone)
		ps.Input.Role(ui.RoleTextField)
		values = func() []string { return nil }
	}
	add := func(raw string) {
		v := strings.TrimSpace(raw)
		if v != "" && !slices.Contains(cb.many.Peek(), v) {
			cb.many.Set(append(slices.Clip(cb.many.Peek()), v))
		}
	}
	ps.splitTokens(",", add)
	ps.onSubmit = func(v string) bool {
		if strings.TrimSpace(v) == "" {
			return false
		}
		add(v)
		ps.closeInternal()
		ps.commitText("")
		return true
	}
	ps.cfg.onChoose = func(v, _ string) { ps.onSubmit(v) }
	list := bindStrings(ps, values, func(all []string, q string) []string {
		if !external.Get() {
			all = matchSuggestions(all, q, false)
		}
		have := cb.many.Get()
		members := make(map[string]bool, len(have))
		for _, v := range have {
			members[v] = true
		}
		var out []string
		for _, v := range all {
			if !members[v] {
				out = append(out, v)
			}
		}
		return out
	})
	return &TagInputParts{StringSuggestions: list, external: external}
}

// Query binds a caller-filtered source to the editor, preserving source order.
func (t *TagInputParts) Query(q *ui.Signal[string]) {
	t.Input.AutoComplete(ui.AutoCompleteList)
	t.Input.Role(ui.RoleComboBox)
	t.external.Set(true)
	syncText := func(v string) {
		if v != t.ps.text.Peek() {
			t.Input.ReplaceText(0, math.MaxInt, v)
		}
	}
	syncText(q.Peek())
	ui.Watch(t.ps.text.Get, func(v, _ string) { q.Set(v) })
	ui.Watch(q.Get, func(v, _ string) { syncText(v) })
}

// TagRemove keeps the editor as the field's sole tab stop.
func TagRemove(tags *ui.Signal[[]string], value, label string) ui.Element {
	return ui.Box().BaseStyle(controlMotion).KeepFocus().Role(ui.RoleButton).Label(label).OnClick(func() {
		removeChoice(tags, value)
	})
}
