package headless

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SearchFieldParts groups unstyled, composable parts for a search editor with
// an optional clear action.
type SearchFieldParts struct {
	query *ui.Signal[string]
	st    *searchFieldState
}

type searchFieldState struct {
	input *ui.TextInputElement
	clear ui.Element
}

// SearchField returns unstyled, composable parts editing query with MyGo's
// searchbox semantics. Escape clears the query while editable and non-empty
// (preserving undo via ReplaceText) and bubbles when already empty.
func SearchField(query *ui.Signal[string]) SearchFieldParts {
	if query == nil {
		panic("headless.SearchField: nil query signal")
	}
	return SearchFieldParts{query: query, st: &searchFieldState{}}
}

// Group returns an unstyled horizontal container grouping search parts.
func (p SearchFieldParts) Group() ui.Element {
	return ui.Row().Role(ui.RoleGroup).BaseStyle(s.Direction(s.Horizontal), s.Gap(0))
}

// Input returns an unstyled search input editing query and linked to Clear.
func (p SearchFieldParts) Input() *ui.TextInputElement {
	in := Input(p.query).Search()
	in.OnKey(func(k ui.KeyEvent) bool {
		if k.Key != ui.KeyEscape || k.Mods != 0 || in.Composing() {
			return false
		}
		if p.query.Peek() == "" || !ui.Current().FocusTakesText() {
			return false
		}
		in.ReplaceText(0, math.MaxInt, "")
		return true
	})
	p.st.input = in
	if p.st.clear.Valid() {
		p.st.clear.Controls(in.Element)
	}
	return in
}

// Clear returns an unstyled button that clears the query while keeping focus
// in Input and preserving undo history.
func (p SearchFieldParts) Clear(label string) ui.Element {
	btn := Button(label).KeepFocus().OnClick(func() {
		p.ClearText()
	})
	p.st.clear = btn
	if p.st.input != nil && p.st.input.Valid() {
		btn.Controls(p.st.input.Element)
	}
	return btn
}

// ClearText focuses Input if needed and clears a non-empty editable query via
// ReplaceText so the user can undo the clear. It reports whether text cleared.
func (p SearchFieldParts) ClearText() bool {
	in := p.st.input
	if in == nil || !in.Valid() {
		return false
	}
	if !in.Focused() {
		in.Focus()
	}
	if !in.Focused() || !ui.Current().FocusTakesText() || p.query.Peek() == "" {
		return false
	}
	in.ReplaceText(0, math.MaxInt, "")
	return true
}

// HasQuery reports reactively whether the query is non-empty.
func (p SearchFieldParts) HasQuery() bool { return p.query.Get() != "" }

// Query returns the current query reactively.
func (p SearchFieldParts) Query() string { return p.query.Get() }

// SearchTokensOptions configures optional behavior for SearchTokens.
type SearchTokensOptions struct {
	// Suggestions supplies live token candidates. When nil, the input acts as
	// a free-form search field with RoleTextField and AutoCompleteNone.
	Suggestions func() []string
	// ExternalFilter skips built-in mygostack/fuzzy filtering so Suggestions
	// are shown in caller order (excluding already-committed tokens).
	ExternalFilter bool
	// Fuzzy configures mygostack/fuzzy filtering when ExternalFilter is false.
	Fuzzy FuzzyOptions
	// Separator splits pasted or typed input into tokens. Defaults to ",".
	Separator string
	// DisableSeparator disables delimiter splitting during typing and paste.
	DisableSeparator bool
	Disabled         bool
	ReadOnly         bool
	// Limit bounds visible suggestions when greater than zero.
	Limit int
	// OnSubmit runs on Enter when the input is empty and no suggestion is
	// highlighted.
	OnSubmit func()
}

// SearchTokensParts combines a search editor with removable filter tokens and
// optional fuzzy-matched suggestions backed by mygostack/fuzzy.
type SearchTokensParts struct {
	*StringSuggestions
	tokens   *ui.Signal[[]string]
	query    *ui.Signal[string]
	disabled bool
	readOnly bool
}

// SearchTokens returns unstyled, composable parts managing committed tokens
// and a live search query. Passing a nil query creates an internal signal.
func SearchTokens(tokens *ui.Signal[[]string], query *ui.Signal[string], opts ...SearchTokensOptions) *SearchTokensParts {
	if tokens == nil {
		panic("headless.SearchTokens: nil tokens signal")
	}
	if len(opts) > 1 {
		panic("headless.SearchTokens: expected at most one SearchTokensOptions")
	}
	var cfg SearchTokensOptions
	if len(opts) == 1 {
		cfg = opts[0]
	}
	if query == nil {
		query = ui.NewSignal("").OwnedWrite()
	}
	sep := cfg.Separator
	if sep == "" {
		sep = ","
	}
	hasSuggestions := cfg.Suggestions != nil
	values := cfg.Suggestions
	if values == nil {
		values = func() []string { return nil }
	}

	cb := ComboboxMultiple(tokens, query, nil, ComboboxOptions[string]{
		AutoHighlight:      true,
		DisableOpenOnClick: true,
		Disabled:           cfg.Disabled,
		ReadOnly:           cfg.ReadOnly,
		Limit:              cfg.Limit,
		ExternalFilter:     cfg.ExternalFilter,
		Fuzzy:              cfg.Fuzzy,
	})
	ps := cb.ps
	ps.cfg.keepHighlightOnEdit = true
	ps.Input.Search()
	if !hasSuggestions {
		ps.Input.AutoComplete(ui.AutoCompleteNone)
		ps.Input.Role(ui.RoleTextField)
	}

	parts := &SearchTokensParts{
		tokens:   tokens,
		query:    query,
		disabled: cfg.Disabled,
		readOnly: cfg.ReadOnly,
	}

	if !cfg.DisableSeparator {
		ps.splitTokens(sep, func(v string) { parts.Add(v) })
	}

	ps.onSubmit = func(v string) bool {
		if strings.TrimSpace(v) == "" {
			if cfg.OnSubmit != nil {
				cfg.OnSubmit()
				return true
			}
			return false
		}
		parts.Add(v)
		ps.closeInternal()
		ps.commitText("")
		return true
	}
	ps.cfg.onChoose = func(v, _ string) {
		parts.Add(v)
		ps.closeInternal()
		ps.commitText("")
	}

	// Escape closes a visible suggestion popup first, then clears a non-empty
	// editable query (undoable), and bubbles once both are clear.
	ps.Input.OnKey(func(k ui.KeyEvent) bool {
		if k.Key != ui.KeyEscape || k.Mods != 0 || ps.Input.Composing() {
			return false
		}
		if ps.visible != nil && ps.visible.Peek() {
			return false
		}
		if ps.text.Peek() == "" || !ps.editable() {
			return false
		}
		ps.Input.ReplaceText(0, math.MaxInt, "")
		ps.closeInternal()
		return true
	})

	list := bindStringResults(ps, func() []string {
		all := values()
		q := ps.FilterQuery()
		if len(all) == 0 {
			return nil
		}
		members := make(map[string]bool)
		for _, v := range tokens.Get() {
			members[v] = true
		}
		var out []string
		for _, v := range all {
			if !members[v] {
				out = append(out, v)
				members[v] = true
			}
		}
		if !cfg.ExternalFilter && strings.TrimSpace(q) != "" {
			fo := cfg.Fuzzy
			if cfg.Limit > 0 && (fo.Limit <= 0 || cfg.Limit < fo.Limit) {
				fo.Limit = cfg.Limit
			}
			matches := FuzzyFilter(out, q, func(v string) string { return v }, fo)
			out = out[:0]
			for _, m := range matches {
				out = append(out, m.Value)
			}
		}
		if cfg.Limit > 0 && len(out) > cfg.Limit {
			out = out[:cfg.Limit]
		}
		return out
	})
	parts.StringSuggestions = list
	return parts
}

// Add trims raw and appends it if non-empty and not already present.
func (p *SearchTokensParts) Add(raw string) bool {
	if p.disabled || p.readOnly {
		return false
	}
	v := strings.TrimSpace(raw)
	cur := p.tokens.Peek()
	if v == "" || slices.Contains(cur, v) {
		return false
	}
	p.tokens.Set(append(slices.Clip(cur), v))
	return true
}

// Group returns an unstyled horizontal container wrapping tokens and Input.
// Clicking empty space inside the group moves focus to Input.
func (p *SearchTokensParts) Group() ui.Element {
	group := ui.Row().Role(ui.RoleGroup).BaseStyle(s.Direction(s.Horizontal), s.Gap(0)).OnClick(func() {
		p.Input.Focus()
	})
	if !p.Input.ReparentTo(group) {
		panic("headless: mount the search tokens group in the same scope as its input")
	}
	return group
}

// Token returns an unstyled row representing a committed token.
func (p *SearchTokensParts) Token(value, label string) ui.Element {
	return ui.Row().Label(label).Value(value).BaseStyle(s.Direction(s.Horizontal), s.Gap(0), fadeMotion)
}

// TokenRemove returns an unstyled button that removes value while keeping
// keyboard focus on Input.
func (p *SearchTokensParts) TokenRemove(value, label string) ui.Element {
	btn := Button(label).KeepFocus().Disabled(p.disabled || p.readOnly)
	btn.OnClick(func() {
		if !p.ps.focusEditor() {
			return
		}
		if p.Remove(value) {
			p.Input.SetChanged()
			btn.SetChanged()
		}
	})
	return btn
}

// Clear returns an unstyled button that clears both the search query and all
// committed tokens while keeping focus on Input.
func (p *SearchTokensParts) Clear(label string) ui.Element {
	btn := Button(label).KeepFocus().Disabled(p.disabled || p.readOnly)
	btn.OnClick(func() {
		if !p.ps.focusEditor() {
			return
		}
		hasQuery := p.query.Peek() != ""
		hasTokens := len(p.tokens.Peek()) > 0
		p.ClearTokens()
		p.ps.closeInternal()
		if hasQuery {
			p.ps.commitText("")
		} else if hasTokens {
			p.Input.SetChanged()
		}
		if hasQuery || hasTokens {
			btn.SetChanged()
		}
	})
	return btn
}

// Remove deletes value from tokens if present and reports whether it changed.
func (p *SearchTokensParts) Remove(value string) bool {
	if p.disabled || p.readOnly {
		return false
	}
	cur := p.tokens.Peek()
	idx := slices.Index(cur, value)
	if idx < 0 {
		return false
	}
	p.tokens.Set(slices.Delete(slices.Clone(cur), idx, idx+1))
	return true
}

// RemoveLast deletes the last token if present and reports whether it changed.
func (p *SearchTokensParts) RemoveLast() bool {
	if p.disabled || p.readOnly {
		return false
	}
	cur := p.tokens.Peek()
	if len(cur) == 0 {
		return false
	}
	p.tokens.Set(slices.Clone(cur[:len(cur)-1]))
	return true
}

// ClearTokens removes all committed tokens.
func (p *SearchTokensParts) ClearTokens() {
	if p.disabled || p.readOnly || len(p.tokens.Peek()) == 0 {
		return
	}
	p.tokens.Set(nil)
}

// Tokens returns the committed tokens reactively.
func (p *SearchTokensParts) Tokens() []string { return p.tokens.Get() }

// Count returns the number of committed tokens reactively.
func (p *SearchTokensParts) Count() int { return len(p.tokens.Get()) }

// HasTokens reports reactively whether at least one token is committed.
func (p *SearchTokensParts) HasTokens() bool { return len(p.tokens.Get()) > 0 }

// HasQuery reports reactively whether the draft text is non-empty.
func (p *SearchTokensParts) HasQuery() bool { return p.query.Get() != "" }

// Query returns the current draft text reactively.
func (p *SearchTokensParts) Query() string { return p.query.Get() }

// FindBarOptions configures optional behavior for FindBar.
type FindBarOptions struct {
	// Label names the toolbar and default input label. Defaults to "Find".
	Label string
	// DisableAutoFocus leaves keyboard focus unchanged when the bar opens.
	DisableAutoFocus bool
}

// FindBarParts groups unstyled, composable parts for an in-view find bar.
type FindBarParts struct {
	open             *ui.Signal[bool]
	query            *ui.Signal[string]
	count            *ui.Memo[int]
	current          *ui.Signal[int]
	label            string
	disableAutoFocus bool
}

// FindBar returns unstyled, composable parts for finding matches while open is
// true. matches counts matches for query reactively, and current tracks the
// zero-based active match index (clamped within available matches). Passing a
// nil current creates an internal signal initialized to 0.
func FindBar(
	open *ui.Signal[bool],
	query *ui.Signal[string],
	matches func() int,
	current *ui.Signal[int],
	opts ...FindBarOptions,
) FindBarParts {
	if open == nil {
		panic("headless.FindBar: nil open signal")
	}
	if query == nil {
		panic("headless.FindBar: nil query signal")
	}
	if matches == nil {
		panic("headless.FindBar: nil matches function")
	}
	if len(opts) > 1 {
		panic("headless.FindBar: expected at most one FindBarOptions")
	}
	var cfg FindBarOptions
	if len(opts) == 1 {
		cfg = opts[0]
	}
	if current == nil {
		current = ui.NewSignal(0)
	}
	label := cfg.Label
	if label == "" {
		label = "Find"
	}
	return FindBarParts{
		open:             open,
		query:            query,
		count:            ui.NewMemo(matches),
		current:          current,
		label:            label,
		disableAutoFocus: cfg.DisableAutoFocus,
	}
}

func clampIndex(index, count int) int {
	if count <= 0 {
		return 0
	}
	return max(0, min(index, count-1))
}

func clampCurrent(current *ui.Signal[int], count, index int) {
	if next := clampIndex(index, count); next != index {
		current.Set(next)
	}
}

// Bar renders build inside a RoleToolbar container while open is true, wiring
// match clamping, Cmd+G/Shift+Cmd+G (macOS) or F3/Shift+F3 (elsewhere), and
// Escape dismissal.
func (p FindBarParts) Bar(build func(bar ui.Element)) {
	Show(p.open.Get, func() {
		bar := ui.Row().Role(ui.RoleToolbar).Label(p.label).BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), fadeMotion)
		nextKey, mods := ui.KeyF3, ui.Modifiers(0)
		if runtime.GOOS == "darwin" {
			nextKey, mods = ui.KeyG, ui.Cmd
		}
		bar.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 && p.open.Peek() {
				p.SetOpen(false)
				return true
			}
			return false
		})
		bar.Children(func() {
			ui.Watch(func() [2]int { return [2]int{p.count.Get(), p.current.Get()} }, func(ni, _ [2]int) {
				clampCurrent(p.current, ni[0], ni[1])
			})
			ui.Shortcut(mods, nextKey, func() {
				if p.open.Peek() {
					p.Step(1)
				}
			})
			ui.Shortcut(ui.Shift|mods, nextKey, func() {
				if p.open.Peek() {
					p.Step(-1)
				}
			})
			build(bar)
		})
	})
}

// Input returns an unstyled search input wired to Enter (next) and Shift+Enter
// (previous). Unless DisableAutoFocus is set, opening selects the last query
// and focuses the input.
func (p FindBarParts) Input() *ui.TextInputElement {
	in := Input(p.query).Search()
	in.Label(p.label)
	in.OnSubmit(func() {
		if ui.Current().Modifiers()&ui.Shift != 0 {
			p.Step(-1)
			return
		}
		p.Step(1)
	})
	if !p.disableAutoFocus {
		focusAndSelect := func() {
			in.SetTextSelection(0, utf8.RuneCountInString(p.query.Peek()))
			in.Focus()
		}
		ui.Watch(p.open.Get, func(on, prev bool) {
			if on && !prev {
				focusAndSelect()
			}
		})
	}
	return in
}

// Status returns a RoleStatus live region announcing match progress. Pass an
// optional formatter receiving the clamped zero-based index, total count, and
// query.
func (p FindBarParts) Status(format ...func(current, total int, query string) string) ui.Element {
	if len(format) > 1 {
		panic("headless.FindBar.Status: expected at most one formatter")
	}
	fn := p.StatusText
	if len(format) == 1 && format[0] != nil {
		fmtFn := format[0]
		fn = func() string {
			q := p.query.Get()
			n := p.count.Get()
			i := clampIndex(p.current.Get(), n)
			return fmtFn(i, n, q)
		}
	}
	return ui.Text(fn).Role(ui.RoleStatus)
}

// Previous returns an unstyled button moving to the previous match. It is
// disabled while there are no matches.
func (p FindBarParts) Previous(label string) ui.Element {
	return Button(label).Disabled(func() bool { return p.count.Get() <= 0 }).OnClick(func() {
		p.Step(-1)
	})
}

// Next returns an unstyled button moving to the next match. It is disabled
// while there are no matches.
func (p FindBarParts) Next(label string) ui.Element {
	return Button(label).Disabled(func() bool { return p.count.Get() <= 0 }).OnClick(func() {
		p.Step(1)
	})
}

// Done returns an unstyled button closing the find bar.
func (p FindBarParts) Done(label string) ui.Element {
	return Button(label).OnClick(func() {
		p.SetOpen(false)
	})
}

// Step advances the active match index by delta, wrapping around match bounds.
func (p FindBarParts) Step(delta int) {
	n := p.count.Peek()
	if n <= 0 {
		return
	}
	offset := delta % n
	p.current.Set((clampIndex(p.current.Peek(), n) + offset + n) % n)
}

// SetOpen updates whether the find bar is open.
func (p FindBarParts) SetOpen(on bool) { p.open.Set(on) }

// Open reports reactively whether the find bar is open.
func (p FindBarParts) Open() bool { return p.open.Get() }

// Count returns the reactive match count.
func (p FindBarParts) Count() int { return p.count.Get() }

// Current returns the reactive zero-based active match index.
func (p FindBarParts) Current() int { return clampIndex(p.current.Get(), p.count.Get()) }

// HasMatches reports reactively whether at least one match exists.
func (p FindBarParts) HasMatches() bool { return p.count.Get() > 0 }

// StatusText returns the default match summary for query and count.
func (p FindBarParts) StatusText() string {
	q := p.query.Get()
	n := p.count.Get()
	switch {
	case q == "":
		return ""
	case n <= 0:
		return "No matches"
	default:
		return fmt.Sprintf("%d of %d", clampIndex(p.current.Get(), n)+1, n)
	}
}
