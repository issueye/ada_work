package headless

import (
	"slices"

	"github.com/Cyenoch/mygostack/history"
	"github.com/egoist/mygo/ui"
)

// DocumentTab identifies an open document. Keys must be unique and stable.
// Keep editor buffers in the application, keyed by Key, across close and restore.
type DocumentTab struct {
	Key, Title              string
	Icon                    *ui.SVG
	Dirty, Pinned, Disabled bool
	Tooltip                 string
}

// DocumentTabsOptions configures the tab list. OnClose takes ownership of
// close requests, including confirmation and recovery, when supplied. Synchronous removal
// preserves selection unless the callback changes it explicitly.
type DocumentTabsOptions struct {
	Label              string
	NoReorder, NoClose bool
	OnClose            func(index int, tab DocumentTab)
	OnReorder          func(from, to int)
	// Alert customizes the presentation of the default dirty close prompt.
	Alert func(open *ui.Signal[bool], title string, message func() string, buttons ...ui.AlertButton)
}

type closedDocument struct {
	tab   DocumentTab
	index int
}

// DocumentTabParts manages actions against the caller's live documents.
type DocumentTabParts struct {
	List     ui.Element
	window   *ui.Context
	parts    TabParts
	tabs     *ui.Signal[[]DocumentTab]
	selected *ui.Signal[int]
	options  DocumentTabsOptions
	elements map[string]ui.Element
	closed   *history.Stack[closedDocument]
	prompt   *ui.Signal[bool]
	pending  string
}

// DocumentTabs binds a zero-based selection and a list with pinned items first.
// Build each Tab in List.Children with ui.For keyed by DocumentTab.Key.
func DocumentTabs(tabs *ui.Signal[[]DocumentTab], selected *ui.Signal[int], options DocumentTabsOptions) *DocumentTabParts {
	parts := Tabs(selected, options.Label)
	d := &DocumentTabParts{
		List: parts.List, window: ui.Current(), parts: parts, tabs: tabs, selected: selected,
		options: options, elements: make(map[string]ui.Element),
	}
	if !options.NoReorder {
		parts.Reorder(d.move)
	}
	if options.NoClose || options.OnClose != nil {
		return d
	}
	d.closed = history.NewStack(closedDocument{}, history.WithLimit(20))
	d.prompt = ui.NewSignal(false)
	alert := options.Alert
	if alert == nil {
		alert = ui.AlertDialog[string, func() string]
	}
	// Dismiss a stale prompt if the application closes, saves or locks its target.
	ui.Watch(func() bool {
		if !d.prompt.Get() {
			return false
		}
		list := tabs.Get()
		i := documentIndex(list, d.pending)
		return i < 0 || !list[i].Dirty || list[i].Pinned || list[i].Disabled
	}, func(stale, _ bool) {
		if stale {
			d.prompt.Set(false)
		}
	})
	alert(d.prompt, "Close without saving?", func() string {
		list := tabs.Get()
		if i := documentIndex(list, d.pending); i >= 0 {
			return list[i].Title + " has unsaved changes."
		}
		return ""
	}, ui.AlertButton{Label: "Close without saving", Destructive: true, OnClick: func() {
		d.close(d.pending, true)
	}}, ui.AlertButton{Label: "Cancel"})
	d.List.OnShortcut(ui.Cmd|ui.Shift, ui.KeyT, d.Restore)
	return d
}

func documentIndex(list []DocumentTab, key string) int {
	return slices.IndexFunc(list, func(tab DocumentTab) bool { return tab.Key == key })
}

func pinnedCount(list []DocumentTab) int {
	i := 0
	for i < len(list) && list[i].Pinned {
		i++
	}
	return i
}

func (d *DocumentTabParts) move(from, to int) {
	list := d.tabs.Peek()
	boundary := pinnedCount(list)
	target := max(to, boundary)
	if list[from].Pinned {
		target = min(to, boundary)
	}
	if target != from && target != from+1 {
		d.tabs.Set(ui.MoveItems(list, []int{from}, target))
		if d.options.OnReorder != nil {
			d.options.OnReorder(from, target)
		}
	}
	if target != to {
		// TabsBase selects the raw drop position after this callback.
		key := list[from].Key
		d.window.Post(func() {
			if i := documentIndex(d.tabs.Peek(), key); i >= 0 && d.List.Valid() {
				d.selected.Set(i)
			}
		})
	}
}

// Tab wires keyboard close before TabsBase can change focus or selection.
func (d *DocumentTabParts) Tab(row DocumentTab) ui.Element {
	tab := d.parts.Tab().Label(row.Title).Disabled(row.Disabled)
	d.elements[row.Key] = tab
	ui.OnCleanup(func() { delete(d.elements, row.Key) })
	if row.Dirty {
		tab.Description("Unsaved changes")
	}
	if row.Pinned {
		tab.Description("Pinned")
	}
	if row.Tooltip != "" {
		tab.Tooltip(row.Tooltip)
	}
	if !d.options.NoClose {
		tab.OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 || (k.Key != ui.KeyDelete && k.Key != ui.KeyBackspace) {
				return false
			}
			d.RequestClose(row.Key)
			return true
		})
	}
	return tab
}

// CloseButton retains MyGo's focus and hit handling inside a tab.
func (d *DocumentTabParts) CloseButton(row DocumentTab) ui.Element {
	return d.parts.CloseButton().Disabled(row.Disabled || row.Pinned || d.options.NoClose).
		OnClick(func() { d.RequestClose(row.Key) })
}

// RequestClose resolves the key again when a dirty close is confirmed.
func (d *DocumentTabParts) RequestClose(key string) {
	if d.prompt == nil || !d.prompt.Peek() {
		d.close(key, false)
	}
}

func (d *DocumentTabParts) close(key string, confirmed bool) {
	list := d.tabs.Peek()
	i := documentIndex(list, key)
	if d.options.NoClose || i < 0 || list[i].Pinned || list[i].Disabled {
		return
	}
	row := list[i]
	selected := d.selected.Peek()
	// OnClose may delete from the same backing array.
	hasSelection := selected >= 0 && selected < len(list)
	var selectedKey string
	if hasSelection {
		selectedKey = list[selected].Key
	}
	focus := d.elements[key].FocusWithin() || confirmed
	if d.options.OnClose != nil {
		d.options.OnClose(i, row)
		if d.selected.Peek() != selected || documentIndex(d.tabs.Peek(), key) >= 0 {
			return
		}
	} else {
		if !confirmed && row.Dirty {
			d.pending = key
			d.prompt.Set(true)
			return
		}
		d.closed.Push(closedDocument{row, i})
		d.tabs.Set(slices.Delete(slices.Clone(list), i, i+1))
	}
	next := d.tabs.Peek()
	index := -1
	if hasSelection {
		index = documentIndex(next, selectedKey)
		if index < 0 {
			index = nextDocument(next, i)
		}
	}
	d.selected.Set(index)
	if focus && index >= 0 {
		d.elements[next[index].Key].Focus()
	}
}

func nextDocument(list []DocumentTab, start int) int {
	for i := start; i < len(list); i++ {
		if !list[i].Disabled {
			return i
		}
	}
	for i := min(start, len(list)) - 1; i >= 0; i-- {
		if !list[i].Disabled {
			return i
		}
	}
	return -1
}

// CanRestore reports whether the built-in close history has an entry.
func (d *DocumentTabParts) CanRestore() bool {
	if d.closed == nil || !d.closed.CanUndo() {
		return false
	}
	list := d.tabs.Get()
	i := documentIndex(list, d.closed.State().tab.Key)
	return i < 0 || !list[i].Disabled
}

// Restore reopens the last closed tab at its former position or selects an
// already reopened copy. Its original dirty flag survives recovery.
func (d *DocumentTabParts) Restore() {
	if !d.CanRestore() {
		return
	}
	entry := d.closed.Peek()
	list := d.tabs.Peek()
	index := documentIndex(list, entry.tab.Key)
	d.closed.Undo()
	if index < 0 {
		index = max(pinnedCount(list), min(entry.index, len(list)))
		d.tabs.Set(slices.Insert(slices.Clone(list), index, entry.tab))
	}
	d.selected.Set(index)
	d.window.Post(func() {
		if d.List.Valid() && documentIndex(d.tabs.Peek(), entry.tab.Key) == d.selected.Peek() {
			d.elements[entry.tab.Key].Focus()
		}
	})
}
