package headless

import (
	"slices"

	"github.com/Cyenoch/mygostack/selection"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CollectionOptions names a virtual collection and optionally connects a
// Multiple model to native selection. Use Select on the result for single choice.
// Native OnChange reports edits to the view, including a native choice that
// Multiple rejects: MyGo runs all handlers in order and cannot veto the edit.
// Use WatchCollectionSelection for changes to the accepted selection.
type CollectionOptions[T any, K comparable] struct {
	Label     string
	ItemLabel func(T) string
	Multiple  *selection.Model[K]
	// Unfocused reserves a nonzero key outside the data when zero is a valid key.
	Unfocused K
}

// WatchCollectionSelection follows membership changes in model.Set() after
// registration, once per reactive batch. Register once for a shared model.
// This includes programmatic changes and item reconciliation (including an
// initial DisallowEmpty choice), and excludes focus changes and rejected edits.
func WatchCollectionSelection[K comparable](model *selection.Model[K], changed func()) {
	selected := model.Set()
	initial := true
	ui.WatchFunc(selected.Keys, func(_, previous []K) {
		if initial {
			initial = false
			return
		}
		if !sameCollectionKeys(selected, previous) {
			changed()
		}
	}, nil)
}

// ListReader normalizes MyGo list sources for commands and selection bindings.
func ListReader[T any, V ui.ListValue[T]](items V) func() []T {
	switch source := any(items).(type) {
	case []T:
		return func() []T { return source }
	case func() []T:
		return source
	default:
		return any(items).(ui.Reader[[]T]).Get
	}
}

func bindCollection[T any, K comparable, V ui.ListValue[T]](view ui.Element, items V, key func(T) K, o CollectionOptions[T, K]) (*ui.Set[K], *ui.Signal[K]) {
	model := o.Multiple
	if rows, static := any(items).([]T); static {
		// Sync writes model signals, so run it outside the view's owned scope.
		ui.OnCleanup(ui.Current().After(0, func() { selection.SyncItems(model, rows, key, nil) }))
	} else {
		ui.WatchFunc(ListReader[T](items), func(items, _ []T) {
			selection.SyncItems(model, items, key, nil)
		}, nil)
	}
	focus := model.FocusSignal()
	var zero K
	if o.Unfocused != zero {
		focus = model.BindFocus(o.Unfocused)
	}
	// SelectMany mutates its set before OnChange. Keep the previous model
	// selection intact so Replace can reject an empty or invalid choice.
	selected := model.Set()
	native := ui.NewSet[K]()
	ui.WatchFunc(selected.Keys, func(keys, _ []K) {
		if !sameCollectionKeys(native, keys) {
			native.Replace(keys...)
		}
	}, nil)
	view.OnChange(func() {
		keys := native.PeekKeys()
		if sameCollectionKeys(selected, keys) {
			return
		}
		// Single mode takes the first key. Prefer the native range lead.
		if i := slices.Index(keys, focus.Peek()); i > 0 {
			keys[0], keys[i] = keys[i], keys[0]
		}
		model.Replace(keys...)
		// A rejected edit leaves the model unchanged, so no watch will run.
		if !sameCollectionKeys(selected, keys) {
			native.Replace(selected.PeekKeys()...)
		}
	})
	view.OnKey(func(event ui.KeyEvent) bool {
		if event.Key != ui.KeySpace && event.Key != ui.KeyEscape {
			return false
		}
		before := selected.PeekKeys()
		handled := model.HandleKey(event)
		notifyCollectionEdit(view, selected, before)
		return handled
	})
	return native, focus
}

func notifyCollectionEdit[K comparable](view ui.Element, selected *ui.Set[K], before []K) {
	if !sameCollectionKeys(selected, before) {
		// SetChanged synchronously re-enters OnChange. Apply the model to
		// the native set first so it cannot write the old choice back.
		ui.Flush()
		view.SetChanged()
	}
}

func sameCollectionKeys[K comparable](set *ui.Set[K], keys []K) bool {
	return set.PeekLen() == len(keys) && !slices.ContainsFunc(keys, func(k K) bool { return !set.PeekHas(k) })
}

// VirtualList keeps native scrolling, activation and range selection. Give the
// viewport a bounded height and style selected rows with s.Checked.
func VirtualList[T any, K comparable, V ui.ListValue[T]](items V, key func(T) K, row func(T, ui.ListRow), options CollectionOptions[T, K]) *ui.ListElement[T, K] {
	list := ui.List(items, key, row).RowStyle(s.Radius(0)).SelectionColor(s.Transparent)
	if options.Label != "" {
		list.Label(options.Label)
	}
	if options.ItemLabel != nil {
		list.RowLabel(options.ItemLabel)
	}
	if options.Multiple != nil {
		native, focus := bindCollection(list.Element, items, key, options)
		list.SelectMany(native).Select(focus).DragSelect()
	}
	return list
}

// VirtualGrid shares the native grid's responsive column sizing and two-axis
// keyboard navigation. CellSize sets the minimum width and fixed height.
func VirtualGrid[T any, K comparable, V ui.ListValue[T]](items V, key func(T) K, cell func(T, ui.ListRow), options CollectionOptions[T, K]) *ui.GridElement[T, K] {
	grid := ui.GridView(items, key, func(item T, r ui.ListRow) {
		r.Element().Style(s.Padding(0), s.Radius(0), s.Background(s.Transparent), s.TextColor(s.Palette.Text), s.Align(s.Stretch), s.Justify(s.Start))
		cell(item, r)
	})
	grid.Element.BaseStyle(s.Overflow(s.Scroll))
	if options.Label != "" {
		grid.Label(options.Label)
	}
	if options.ItemLabel != nil {
		grid.ItemLabel(options.ItemLabel)
	}
	if options.Multiple != nil {
		native, focus := bindCollection(grid.Element, items, key, options)
		grid.SelectMany(native).Select(focus)
	}
	return grid
}

// TreeOptions supplies the disclosure slot and optional controlled expansion.
type TreeOptions[T any, K comparable] struct {
	Label     string
	ItemLabel func(T) string
	Expanded  *ui.Set[K]
	Prefix    func(ui.TreeRow)
}

// TreeView leaves indentation and the disclosure glyph to Prefix. Use
// TreeRow.Arrow for native pointer handling. Keys must be unique across branches.
func TreeView[T any, K comparable, V ui.ListValue[T]](roots V, key func(T) K, children func(T) []T, row func(T, ui.TreeRow), options TreeOptions[T, K]) *ui.TreeElement[T, K] {
	tree := ui.TreeBase(roots, key, children, func(item T, r ui.TreeRow) {
		if options.Prefix != nil {
			options.Prefix(r)
		}
		row(item, r)
	})
	tree.Style(s.Overflow(s.Scroll))
	tree.ListElement.SelectionColor(s.Transparent).RowStyle(s.Direction(s.Horizontal))
	if options.Label != "" {
		tree.Label(options.Label)
	}
	if options.ItemLabel != nil {
		tree.RowLabel(options.ItemLabel)
	}
	if options.Expanded != nil {
		tree.Expanded(options.Expanded)
	}
	return tree
}

// ReorderableOptions configures a single-choice list. OnReorder receives
// original indexes and the insertion gap before removal, as in ui.MoveItems.
// Writable slice signals supply the default move operation.
type ReorderableOptions[T any, K comparable] struct {
	Label     string
	RowLabel  func(T) string
	Selected  *ui.Signal[K]
	OnReorder func(rows []int, to int)
}

// ReorderableList uses the same move operation for native drops and Alt+arrows.
func ReorderableList[T any, K comparable, V ui.ListValue[T]](items V, key func(T) K, row func(T, ui.ListRow), options ReorderableOptions[T, K]) *ui.ListElement[T, K] {
	list := VirtualList(items, key, row, CollectionOptions[T, K]{Label: options.Label, ItemLabel: options.RowLabel})
	selected := options.Selected
	if selected == nil {
		selected = ui.NewSignal(*new(K))
	}
	list.Select(selected)
	move := options.OnReorder
	if move == nil {
		signal, ok := any(items).(*ui.Signal[[]T])
		if !ok {
			return list
		}
		move = func(rows []int, to int) { signal.Set(ui.MoveItems(signal.Peek(), rows, to)) }
	}
	list.Reorder(move)
	read := ListReader[T](items)
	list.OnKey(func(event ui.KeyEvent) bool {
		if event.Mods != ui.Alt || (event.Key != ui.KeyUp && event.Key != ui.KeyDown) {
			return false
		}
		current := ui.Untrack(read)
		chosen := selected.Peek()
		index := slices.IndexFunc(current, func(item T) bool { return key(item) == chosen })
		if index < 0 {
			return false
		}
		target, gap := index-1, index-1
		if event.Key == ui.KeyDown {
			target, gap = index+1, index+2
		}
		if target >= 0 && target < len(current) {
			move([]int{index}, gap)
			list.ScrollTo(target, 0)
			list.Focus()
		}
		return true
	})
	return list
}
