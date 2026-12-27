package headless

import (
	"container/list"
	"math"
	"strings"
	"sync"

	"github.com/Cyenoch/mygostack/fuzzy"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FilteredItem represents a single filtered option with its fuzzy score and
// coalesced UTF-8 byte highlight ranges from mygostack/fuzzy.
type FilteredItem[T any] struct {
	Value  T
	Label  string
	Score  int
	Ranges []fuzzy.Range
}

// FilterFunc reports whether item matches query using label to extract text.
type FilterFunc[T any] func(item T, query string, label func(T) string) bool

// FuzzyOptions configures default mygostack/fuzzy filtering.
type FuzzyOptions struct {
	CaseSensitive bool
	// DisableMultiTerm treats the query as a single fuzzy pattern instead
	// of whitespace-separated AND terms.
	DisableMultiTerm bool
	Limit            int
	MinScore         int
	Weights          *fuzzy.Weights
}

func (o FuzzyOptions) toFuzzyOpts() []fuzzy.Option {
	var opts []fuzzy.Option
	if o.CaseSensitive {
		opts = append(opts, fuzzy.WithCaseSensitive(true))
	}
	if o.DisableMultiTerm {
		opts = append(opts, fuzzy.WithMultiTerm(false))
	}
	if o.Limit > 0 {
		opts = append(opts, fuzzy.WithMaxResults(o.Limit))
	}
	if o.MinScore != 0 {
		opts = append(opts, fuzzy.WithMinScore(o.MinScore))
	}
	if o.Weights != nil {
		opts = append(opts, fuzzy.WithWeights(*o.Weights))
	}
	return opts
}

var pickerMatcherPool = sync.Pool{
	New: func() any { return fuzzy.NewMatcher() },
}

// FuzzyFilter filters and ranks items against query using mygostack/fuzzy.
// Empty queries preserve input order (respecting opts.Limit).
func FuzzyFilter[T any](items []T, query string, label func(T) string, opts ...FuzzyOptions) []FilteredItem[T] {
	if len(items) == 0 {
		return nil
	}
	var cfg FuzzyOptions
	if len(opts) > 0 {
		cfg = opts[0]
	}
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		limit := len(items)
		if cfg.Limit > 0 && cfg.Limit < limit {
			limit = cfg.Limit
		}
		out := make([]FilteredItem[T], limit)
		for i := range limit {
			out[i] = FilteredItem[T]{Value: items[i], Label: label(items[i])}
		}
		return out
	}

	pat := fuzzy.Compile(trimmed, cfg.toFuzzyOpts()...)
	m := pickerMatcherPool.Get().(*fuzzy.Matcher)
	defer pickerMatcherPool.Put(m)

	matches := m.SearchInto(nil, pat, len(items), func(i int) string {
		return label(items[i])
	})
	if len(matches) == 0 {
		return nil
	}
	out := make([]FilteredItem[T], len(matches))
	for i, hit := range matches {
		var ranges []fuzzy.Range
		if len(hit.Ranges) > 0 {
			ranges = make([]fuzzy.Range, len(hit.Ranges))
			copy(ranges, hit.Ranges)
		}
		out[i] = FilteredItem[T]{
			Value:  items[hit.Index],
			Label:  label(items[hit.Index]),
			Score:  hit.Score,
			Ranges: ranges,
		}
	}
	return out
}

// HighlightSpans converts fuzzy byte ranges into alternating plain and
// highlighted ui.Span values using caller-supplied highlight attributes.
func HighlightSpans(text string, ranges []fuzzy.Range, highlight s.Attr) []ui.Span {
	return fuzzy.Spans(text, ranges, highlight)
}

type suggestItem[T comparable] struct {
	group    *ui.Signal[bool]
	id       uint64
	disabled bool
	index    int // position among enabled rows, or -1 when disabled
	value    T
	label    string
	el       ui.Element
}

func (item *suggestItem[T]) isDisabled() bool {
	return item.disabled || item.group != nil && item.group.Peek()
}

type suggestConfig[T comparable] struct {
	autoHighlight         bool
	loopFocus             bool
	openOnClick           bool
	disableHoverHighlight bool
	keepHighlight         bool
	keepHighlightOnEdit   bool
	disabled              bool
	readOnly              bool
	limit                 int
	filter                FilterFunc[T]
	externalFilter        bool
	fuzzyOpts             FuzzyOptions
	autoComplete          ui.AutoComplete
	inlinePreview         bool // true for AutocompleteBoth / AutocompleteInline
	disableFiltering      bool // true for AutocompleteInline / AutocompleteNone
	multiselectable       bool
	selectAllOnClick      bool
	onChoose              func(value T, label string)
	onLeave               func()
	onEscape              func()
	onEmptyBackspace      func() bool
	isSelected            func(value T) bool
}

// A keyboard preview may start before typing or within a filtered list.
// Only the latter keeps the typed query active while showing the completion.
type pickerEdit uint8

const (
	pickerIdle pickerEdit = iota
	pickerFiltering
	pickerPreview
	pickerFilteredPreview
)

func (e pickerEdit) filtering() bool {
	return e == pickerFiltering || e == pickerFilteredPreview
}

func (e pickerEdit) previewing() bool {
	return e == pickerPreview || e == pickerFilteredPreview
}

// Embed privately so the editor and its callbacks stay bound to the same picker.
type ps[T comparable] = SuggestParts[T]

// SuggestParts holds the editor and suggestion list shared by [Combobox] and
// [Autocomplete].
type SuggestParts[T comparable] struct {
	Input *ui.TextInputElement

	text *ui.Signal[string]
	open *ui.Signal[bool]
	cfg  suggestConfig[T]

	edit      *ui.Signal[pickerEdit]
	baseQuery *ui.Signal[string]
	inline    *ui.Signal[bool]
	itemCount *ui.Signal[int]
	hiID      *ui.Signal[uint64]
	hiSel     *ui.Selector[uint64]
	changes   *ui.Signal[int]

	nextSeq    uint64
	seenText   string
	itemsByID  map[uint64]*suggestItem[T]
	itemsList  list.List // registration order, with constant-time removal
	order      []T
	navigation []*suggestItem[T]
	pendingDir int
	// A bound list follows the focused editor and mounts only for nonempty results.
	visible   *ui.Signal[bool]
	onEdit    func(string) string
	onSubmit  func(string) bool
	preferred func(T) bool
}

// MyGo runs OnChange handlers in registration order, before signal watchers.
// Fold the split into the typing edit so callers see only the committed tokens
// and the remaining draft. ReplaceText here would start another undo step.
func (ps *SuggestParts[T]) splitTokens(separator string, add func(string)) {
	ps.onEdit = func(v string) string {
		for {
			part, tail, ok := strings.Cut(v, separator)
			if !ok {
				return v
			}
			add(part)
			v = tail
		}
	}
	ps.Input.OnChange(func() {
		v := ps.text.Peek()
		if v == ps.seenText || !ps.editable() {
			return
		}
		if tail := ps.onEdit(v); tail != v {
			ps.text.Set(tail)
			if strings.TrimSpace(tail) == "" {
				ps.closeInternal()
			}
		}
	})
}

func newPickerSuggest[T comparable](
	text *ui.Signal[string],
	open *ui.Signal[bool],
	cfg suggestConfig[T],
) *SuggestParts[T] {
	if text == nil {
		text = ui.NewSignal("")
	}
	if open == nil {
		open = ui.NewSignal(false)
	}
	in := Input(text)
	ps := &SuggestParts[T]{
		Input:     in,
		text:      text,
		open:      open,
		cfg:       cfg,
		edit:      ui.NewSignal(pickerIdle).OwnedWrite(),
		baseQuery: ui.NewSignal(text.Peek()).OwnedWrite(),
		inline:    ui.NewSignal(false).OwnedWrite(),
		itemCount: ui.NewSignal(0).OwnedWrite(),
		hiID:      ui.NewSignal[uint64](0).OwnedWrite(),
		changes:   ui.NewSignal(0).OwnedWrite(),
		seenText:  text.Peek(),
		itemsByID: make(map[uint64]*suggestItem[T]),
	}
	ps.hiSel = ui.NewSelector[uint64](ps.hiID)

	in.AutoComplete(cfg.autoComplete).
		ReadOnly(cfg.readOnly)
	in.Role(ui.RoleComboBox).
		Expanded(ps.expanded).
		Disabled(cfg.disabled)

	// React to user typing in text signal.
	ui.Watch(text.Get, func(v, _ string) {
		if v == ps.seenText {
			return
		}
		ps.seenText = v
		ps.pendingDir = 0
		if !ps.editable() {
			ps.edit.Set(pickerIdle)
			ps.baseQuery.Set(v)
			return
		}
		if ps.onEdit != nil {
			if tail := ps.onEdit(v); tail != v {
				ps.setTextQuiet(tail, -1, -1)
				v = tail
			}
			if strings.TrimSpace(v) == "" {
				ps.closeInternal()
				return
			}
		}
		ps.baseQuery.Set(v)
		ps.edit.Set(pickerFiltering)
		if !ps.open.Peek() && !ps.inline.Peek() {
			ps.open.Set(true)
		}
		if ps.visible != nil {
			if !ps.cfg.keepHighlightOnEdit {
				ps.setHighlight(0, false)
				ps.changes.Set(ps.changes.Peek() + 1)
			}
		} else if ps.cfg.autoHighlight {
			ps.highlightEdge(1, false)
		} else {
			ps.setHighlight(0, false)
		}
	})

	// Keep highlight valid and follow autoHighlight as filtered items update.
	ui.Watch(ps.changes.Get, func(int, int) {
		if !ps.open.Peek() && !ps.inline.Peek() {
			return
		}
		if ps.pendingDir != 0 {
			if !ps.editable() {
				ps.pendingDir = 0
				return
			}
			ps.highlightEdge(ps.pendingDir, true)
			if ps.hiID.Peek() != 0 {
				ps.pendingDir = 0
			}
			return
		}
		if item := ps.itemsByID[ps.hiID.Peek()]; item != nil && !item.isDisabled() {
			return
		}
		if ps.cfg.autoHighlight && (ps.visible != nil || ps.edit.Peek().filtering() || ps.inline.Peek()) {
			ps.highlightEdge(1, false)
		} else {
			ps.setHighlight(0, false)
		}
	})

	// Keep assistive-tech ActiveDescendant synced with highlighted option.
	ui.Effect(func() {
		id := ps.hiID.Get()
		if id == 0 {
			ps.Input.ActiveDescendant(ui.Element{})
			return
		}
		if it, ok := ps.itemsByID[id]; ok && it.el.Valid() {
			ps.Input.ActiveDescendant(it.el)
			if ps.visible != nil {
				it.el.Reveal(ui.Rect{W: 1, H: it.el.Bounds().H})
			}
		} else {
			ps.Input.ActiveDescendant(ui.Element{})
		}
	})

	in.OnClick(func() {
		if !ps.editable() {
			return
		}
		if cfg.openOnClick && (ps.visible != nil || !ps.open.Peek()) && !ps.inline.Peek() {
			ps.edit.Set(pickerIdle)
			ps.open.Set(true)
			if cfg.selectAllOnClick && text.Peek() != "" {
				in.SetTextSelection(0, len([]rune(text.Peek())))
			}
		}
	})

	in.OnFocusLeave(func() {
		ps.closeInternal()
		if ps.cfg.onLeave != nil {
			ps.cfg.onLeave()
		}
	})

	in.OnTextKey(ps.handleTextKey)
	return ps
}

// Label returns a clickable label associated with Input via LabelledBy.
func (ps *SuggestParts[T]) Label(text string) ui.Element {
	lbl := ui.Text(text)
	ps.Input.LabelledBy(lbl)
	lbl.OnClick(func() {
		if !ps.cfg.disabled {
			ps.Input.Focus()
		}
	})
	return lbl
}

func (ps *SuggestParts[T]) focusEditor() bool {
	if !ps.Input.Focused() {
		ps.Input.Focus()
	}
	return ps.editable()
}

func (ps *SuggestParts[T]) clearButton(label string, clear func()) ui.Element {
	btn := Button(label).KeepFocus().Disabled(ps.cfg.disabled || ps.cfg.readOnly)
	btn.OnClick(func() {
		if !ps.focusEditor() {
			return
		}
		clear()
		ps.closeInternal()
		if ps.visible != nil {
			ps.SetOpen(true)
		}
		ps.Input.SetChanged()
		btn.SetChanged()
	})
	return btn
}

// Trigger returns an unstyled toggle button that opens/closes the popup.
func (ps *SuggestParts[T]) Trigger(label string) ui.Element {
	btn := Button(label).
		KeepFocus().
		Disabled(ps.cfg.disabled || ps.cfg.readOnly).
		Expanded(ps.expanded)
	// ObserveInput runs before PopoverBase dismisses a press outside
	// the input. By the time OnClick runs, open may already be false.
	closeOnClick := false
	btn.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			closeOnClick = ev.Button == 0 && ps.open.Peek()
		case ui.InputKeyDown:
			closeOnClick = false
		}
	})
	btn.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerCancel || ev.Kind == ui.PointerRelease && !btn.Bounds().Contains(ev.Window) {
			closeOnClick = false
		}
	})
	btn.OnClick(func() {
		if !ps.focusEditor() {
			closeOnClick = false
			return
		}
		if closeOnClick || ps.open.Peek() {
			ps.closeInternal()
			if ps.visible == nil && ps.cfg.onLeave != nil {
				ps.cfg.onLeave()
			}
		} else {
			ps.SetOpen(true)
		}
		closeOnClick = false
	})
	return btn
}

// Popup builds the floating listbox anchored to Input while open.
func (ps *SuggestParts[T]) Popup(fn func(panel ui.Element), place ...ui.Placement) {
	ui.PopoverBase(ps.Input.Element, ps.open, attachedMotion(PopupMotion(), func(panel ui.Element) {
		ps.fillPanel(panel, fn)
	}), place...)
}

// Inline builds an always-mounted listbox in the current layout flow.
func (ps *SuggestParts[T]) Inline(fn func(panel ui.Element)) ui.Element {
	ps.inline.Set(true)
	panel := ui.Column().BaseStyle(s.Gap(0))
	panel.Children(func() {
		ps.fillPanel(panel, fn)
	})
	ui.OnCleanup(func() {
		ps.inline.Set(false)
	})
	return panel
}

func (ps *SuggestParts[T]) fillPanel(panel ui.Element, fn func(ui.Element)) {
	panel.Role(ui.RoleListBox).
		KeepFocus().
		Multiselectable(ps.cfg.multiselectable)
	ps.Input.Controls(panel)
	fn(panel)
	ui.OnCleanup(func() {
		ps.pendingDir = 0
		if ps.visible == nil {
			ps.order = nil
			ps.navigation = nil
		}
		ps.setHighlight(0, false)
		ps.Input.Controls(ui.Element{})
	})
}

// SuggestGroup provides the item constructor for a group, including rows
// mounted later by Show or For. Group and row disabling combine with OR.
type SuggestGroup[T comparable] struct {
	SuggestOption
	picker   *SuggestParts[T]
	disabled *ui.Signal[bool]
}

// Group creates a labeled option group container.
func (ps *SuggestParts[T]) Group(label string) SuggestGroup[T] {
	disabled := ui.NewSignal(false).OwnedWrite()
	ui.Watch(disabled.Get, func(next, prev bool) {
		if next != prev {
			ps.itemsChanged()
		}
	})
	return SuggestGroup[T]{
		SuggestOption: SuggestOption{Element: ui.Column().Role(ui.RoleGroup).Label(label), setDisabled: disabled.Set},
		picker:        ps, disabled: disabled,
	}
}

// Item creates an option that follows this group's disabled state.
func (g SuggestGroup[T]) Item(value T, label string) SuggestOption {
	return g.picker.item(value, label, g.disabled)
}

// GroupLabel creates an unstyled group heading text element.
func (ps *SuggestParts[T]) GroupLabel(text string) ui.Element {
	return ui.Text(text)
}

// Separator creates a RoleSeparator element between groups.
func (ps *SuggestParts[T]) Separator() ui.Element {
	return ui.Box().Role(ui.RoleSeparator)
}

// Empty renders fn while no options are mounted, announcing to assistive tech.
func (ps *SuggestParts[T]) Empty(fn func()) {
	Show(func() bool { return ps.itemCount.Get() == 0 }, func() {
		box := ui.Column().Role(ui.RoleStatus).BaseStyle(s.Gap(0), fadeMotion)
		box.Children(fn)
	})
}

// Status creates a RoleStatus live region inside the popup or inline panel.
func (ps *SuggestParts[T]) Status(fn func()) ui.Element {
	st := ui.Box().Role(ui.RoleStatus)
	st.Children(fn)
	return st
}

// SuggestOption couples a suggestion's native disabled state to keyboard
// navigation. Use its Element field to access other native properties.
type SuggestOption struct {
	Element     ui.Element
	setDisabled func(bool)
}

// Disabled binds both the native row and picker to the same state.
func (o SuggestOption) Disabled[V ui.BoolValue](value V) SuggestOption {
	watchBool(value, func(disabled bool) {
		o.Element.Disabled(disabled)
		o.setDisabled(disabled)
	})
	return o
}

// Style applies attributes while retaining the option's Disabled method.
func (o SuggestOption) Style(attrs ...s.Attr) SuggestOption {
	o.Element.Style(attrs...)
	return o
}

// Label sets the accessible name while retaining the option's state bindings.
func (o SuggestOption) Label[V ui.StringValue](v V) SuggestOption {
	o.Element.Label(v)
	return o
}

// Children mounts custom content and preserves the option's disabled policy.
func (o SuggestOption) Children(fn func()) SuggestOption {
	o.Element.Children(fn)
	return o
}

// Item creates an option element for value with accessible label.
func (ps *SuggestParts[T]) Item(value T, label string) SuggestOption {
	return ps.item(value, label, nil)
}

func (ps *SuggestParts[T]) item(value T, label string, group *ui.Signal[bool]) SuggestOption {
	ps.nextSeq++
	id := ps.nextSeq
	el := ui.Row().
		Role(ui.RoleOption).
		Label(label).
		KeepFocus().
		BaseStyle(s.Gap(0), controlMotion)

	rec := &suggestItem[T]{id: id, value: value, label: label, el: el, group: group}
	ps.itemsByID[id] = rec
	row := ps.itemsList.PushBack(rec)
	ps.itemCount.Set(len(ps.itemsByID))
	ps.itemsChanged()

	ui.OnCleanup(func() {
		delete(ps.itemsByID, id)
		ps.itemsList.Remove(row)
		ps.itemCount.Set(len(ps.itemsByID))
		ps.itemsChanged()
	})

	if ps.cfg.isSelected != nil {
		el.AccessSelected(func() bool { return ps.cfg.isSelected(value) })
	} else {
		el.AccessSelected(func() bool { return ps.hiSel.Is(id) })
	}
	el.Checked(func() bool { return ps.hiSel.Is(id) })

	if !ps.cfg.disableHoverHighlight {
		el.OnHover(func(in bool) {
			if ps.cfg.disabled || ps.cfg.readOnly || ps.Input.Focused() && !ui.Current().FocusTakesText() {
				return
			}
			if in {
				ps.setHighlight(id, false)
			} else if !ps.cfg.keepHighlight && ps.hiID.Peek() == id {
				ps.setHighlight(0, false)
			}
		})
	}
	el.OnClick(func() { ps.chooseItem(rec) })
	setDisabled := func(disabled bool) {
		if rec.disabled != disabled {
			rec.disabled = disabled
			ps.itemsChanged()
		}
	}
	return SuggestOption{Element: el, setDisabled: setDisabled}
}

// Filtered filters items according to the active query (using mygostack/fuzzy
// by default) and records keyboard order. Equal values are matched to mounted
// rows in registration order, including disabled rows.
func (ps *SuggestParts[T]) Filtered(items []T, label func(T) string) []FilteredItem[T] {
	query := ps.FilterQuery()

	var out []FilteredItem[T]
	switch {
	case ps.cfg.externalFilter || ps.cfg.disableFiltering || query == "":
		limit := len(items)
		if ps.cfg.limit > 0 && ps.cfg.limit < limit {
			limit = ps.cfg.limit
		}
		out = make([]FilteredItem[T], limit)
		for i := range limit {
			out[i] = FilteredItem[T]{Value: items[i], Label: label(items[i])}
		}
	case ps.cfg.filter != nil:
		limit := ps.cfg.limit
		for _, it := range items {
			if ps.cfg.filter(it, query, label) {
				out = append(out, FilteredItem[T]{Value: it, Label: label(it)})
				if limit > 0 && len(out) >= limit {
					break
				}
			}
		}
	default:
		fo := ps.cfg.fuzzyOpts
		if ps.cfg.limit > 0 && (fo.Limit <= 0 || ps.cfg.limit < fo.Limit) {
			fo.Limit = ps.cfg.limit
		}
		out = FuzzyFilter(items, query, label, fo)
	}

	if len(ps.order) != len(out) {
		ps.navigation = nil
		clear(ps.order)
		ps.order = ps.order[:0]
	}
	for i, item := range out {
		if i == len(ps.order) {
			ps.order = append(ps.order, item.Value)
		} else if ps.order[i] != item.Value {
			ps.navigation = nil
			ps.order[i] = item.Value
		}
	}
	return out
}

func (ps *SuggestParts[T]) expanded() bool {
	if ps.visible != nil {
		return ps.visible.Get()
	}
	return ps.Open()
}

// Open reports reactively whether the popup is open.
func (ps *SuggestParts[T]) Open() bool { return ps.open.Get() || ps.inline.Get() }

// SetOpen sets the popup open state.
func (ps *SuggestParts[T]) SetOpen(on bool) {
	if on == ps.open.Peek() {
		return
	}
	if !on {
		ps.closeInternal()
		return
	}
	ps.edit.Set(pickerIdle)
	ps.open.Set(true)
}

// Close closes the popup (inline panels remain visible).
func (ps *SuggestParts[T]) Close() { ps.closeInternal() }

func (ps *SuggestParts[T]) closeInternal() {
	ps.pendingDir = 0
	ps.restoreBaseQuery()
	ps.edit.Set(pickerIdle)
	ps.seenText = ps.text.Peek()
	ps.setHighlight(0, false)
	if !ps.inline.Peek() {
		ps.open.Set(false)
	}
}

// Filtering reports reactively whether user typing is actively filtering items.
func (ps *SuggestParts[T]) Filtering() bool { return ps.edit.Get().filtering() }

// FilterQuery returns the active filter query (empty when not filtering).
func (ps *SuggestParts[T]) FilterQuery() string {
	if !ps.Filtering() {
		return ""
	}
	return ps.baseQuery.Get()
}

// Highlighted returns the currently highlighted option value and true, or zero
// and false when no option is highlighted.
func (ps *SuggestParts[T]) Highlighted() (T, bool) {
	id := ps.hiID.Get()
	if id == 0 {
		var zero T
		return zero, false
	}
	if it, ok := ps.itemsByID[id]; ok {
		return it.value, true
	}
	var zero T
	return zero, false
}

// IsHighlighted reports reactively whether value is currently highlighted.
func (ps *SuggestParts[T]) IsHighlighted(value T) bool {
	id := ps.hiID.Get()
	if id == 0 {
		return false
	}
	it, ok := ps.itemsByID[id]
	return ok && it.value == value
}

func (ps *SuggestParts[T]) setTextQuiet(v string, selectFrom, selectTo int) {
	ps.seenText = v
	ps.Input.ReplaceText(0, math.MaxInt, v)
	if selectFrom >= 0 && selectTo >= selectFrom {
		ps.Input.SetTextSelection(selectFrom, selectTo)
	}
}

func (ps *SuggestParts[T]) commitText(label string) {
	ps.edit.Set(pickerIdle)
	ps.baseQuery.Set(label)
	n := len([]rune(label))
	ps.setTextQuiet(label, n, n)
}

func (ps *SuggestParts[T]) applyPreview(label string) {
	if !ps.cfg.inlinePreview {
		return
	}
	base := ps.baseQuery.Peek()
	if ps.edit.Peek().filtering() {
		ps.edit.Set(pickerFilteredPreview)
	} else {
		ps.edit.Set(pickerPreview)
	}
	baseRunes := len([]rune(base))
	labelRunes := len([]rune(label))
	if base != "" && strings.HasPrefix(strings.ToLower(label), strings.ToLower(base)) && labelRunes >= baseRunes {
		ps.setTextQuiet(label, baseRunes, labelRunes)
		return
	}
	ps.setTextQuiet(label, 0, labelRunes)
}

func (ps *SuggestParts[T]) restoreBaseQuery() {
	switch ps.edit.Peek() {
	case pickerFilteredPreview:
		ps.edit.Set(pickerFiltering)
	case pickerPreview:
		ps.edit.Set(pickerIdle)
	default:
		return
	}
	base := ps.baseQuery.Peek()
	n := len([]rune(base))
	ps.setTextQuiet(base, n, n)
}

func (ps *SuggestParts[T]) itemsChanged() {
	ps.navigation = nil
	ps.changes.Set(ps.changes.Peek() + 1)
}

// Filtered and bound strings supply display order. Rows retained by ui.For
// can move without registering again. Unranked rows follow in mount order.
func (ps *SuggestParts[T]) orderedItems() []*suggestItem[T] {
	if ps.navigation != nil {
		return ps.navigation
	}
	rows := make([]*suggestItem[T], len(ps.order), max(len(ps.order), len(ps.itemsByID)))
	// Chain equal values by occurrence so even disabled rows take their slot.
	first := make(map[T]int, len(ps.order))
	next := make([]int, len(ps.order))
	for i := len(ps.order) - 1; i >= 0; i-- {
		value := ps.order[i]
		next[i] = first[value]
		first[value] = i + 1
	}
	for row := ps.itemsList.Front(); row != nil; row = row.Next() {
		item := row.Value.(*suggestItem[T])
		if len(ps.order) > 0 {
			if pos := first[item.value]; pos != 0 {
				rows[pos-1] = item
				first[item.value] = next[pos-1]
				continue
			}
		}
		rows = append(rows, item)
	}
	enabled := rows[:0]
	for _, item := range rows {
		if item == nil {
			continue
		}
		item.index = -1
		if !item.isDisabled() {
			item.index = len(enabled)
			enabled = append(enabled, item)
		}
	}
	clear(rows[len(enabled):])
	ps.navigation = enabled
	return enabled
}

func (ps *SuggestParts[T]) setHighlight(id uint64, byKey bool) {
	if item := ps.itemsByID[id]; item != nil && item.isDisabled() {
		return
	}
	if ps.hiID.Peek() == id {
		return
	}
	ps.hiID.Set(id)
	if it := ps.itemsByID[id]; byKey && it != nil {
		ps.applyPreview(it.label)
		return
	}
	ps.restoreBaseQuery()
}

func (ps *SuggestParts[T]) highlightEdge(dir int, byKey bool) {
	list := ps.orderedItems()
	if len(list) == 0 {
		ps.setHighlight(0, byKey)
		return
	}
	if dir >= 0 {
		if ps.preferred != nil && !ps.edit.Peek().filtering() {
			for _, item := range list {
				if ps.preferred(item.value) {
					ps.setHighlight(item.id, byKey)
					return
				}
			}
		}
		ps.setHighlight(list[0].id, byKey)
		return
	}
	ps.setHighlight(list[len(list)-1].id, byKey)
}

func (ps *SuggestParts[T]) moveHighlight(dir int) {
	list := ps.orderedItems()
	if len(list) == 0 {
		return
	}
	idx := -1
	if current := ps.itemsByID[ps.hiID.Peek()]; current != nil {
		idx = current.index
	}
	if idx < 0 {
		if dir > 0 {
			ps.setHighlight(list[0].id, true)
		} else {
			ps.setHighlight(list[len(list)-1].id, true)
		}
		return
	}
	next := idx + dir
	if next < 0 || next >= len(list) {
		if ps.cfg.loopFocus {
			ps.setHighlight(0, true)
		}
		return
	}
	ps.setHighlight(list[next].id, true)
}

func (ps *SuggestParts[T]) chooseItem(rec *suggestItem[T]) {
	if rec.isDisabled() || ps.itemsByID[rec.id] != rec {
		return
	}
	if !ps.focusEditor() {
		return
	}
	before := ps.text.Peek()
	ps.cfg.onChoose(rec.value, rec.label)
	// ReplaceText already notified listeners when the choice edited the draft.
	if ps.text.Peek() == before {
		ps.Input.SetChanged()
	}
}

// FocusTakesText checks the live native ReadOnly and ancestor Disabled
// bindings. It only describes this editor while the editor has focus.
func (ps *SuggestParts[T]) editable() bool {
	return !ps.cfg.disabled && !ps.cfg.readOnly && ps.Input.Focused() && ui.Current().FocusTakesText()
}

func (ps *SuggestParts[T]) handleTextKey(k ui.TextKey) bool {
	if !ps.editable() || ps.Input.Composing() {
		return false
	}
	open := ps.open.Peek() || ps.inline.Peek()
	switch k.Key {
	case ui.KeyDown, ui.KeyUp:
		if k.Mods != 0 {
			return false
		}
		dir := 1
		if k.Key == ui.KeyUp {
			dir = -1
		}
		if ps.onSubmit != nil && len(ps.itemsByID) == 0 {
			return false
		}
		if !open {
			// The popup mounts after this event. Its changes watcher
			// applies the first arrow once the rows have registered.
			ps.pendingDir = dir
			ps.SetOpen(true)
		} else {
			ps.moveHighlight(dir)
		}
		return true
	case ui.KeyEnter:
		if k.Mods != 0 {
			return false
		}
		if id := ps.hiID.Peek(); open && id != 0 {
			if rec, ok := ps.itemsByID[id]; ok {
				ps.chooseItem(rec)
				return true
			}
		}
		return ps.onSubmit != nil && ps.onSubmit(ps.text.Peek())
	case ui.KeyEscape:
		if k.Mods != 0 || !open {
			return false
		}
		if ps.inline.Peek() {
			if ps.edit.Peek().previewing() {
				ps.restoreBaseQuery()
				ps.setHighlight(0, false)
				return true
			}
			return false
		}
		ps.closeInternal()
		if ps.cfg.onEscape != nil {
			ps.cfg.onEscape()
		}
		return true
	case ui.KeyTab:
		if open && !ps.inline.Peek() {
			ps.closeInternal()
			if ps.visible == nil && ps.cfg.onLeave != nil {
				ps.cfg.onLeave()
			}
		}
		return false
	case ui.KeyBackspace:
		if k.Mods == 0 && k.Text() == "" && ps.cfg.onEmptyBackspace != nil {
			return ps.cfg.onEmptyBackspace()
		}
	}
	return false
}
