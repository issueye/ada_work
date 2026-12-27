package headless

import (
	"maps"
	"slices"
	"strings"

	"github.com/Cyenoch/mygostack/table"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DataGridCell describes a single cell edit produced by paste, cut, or clear.
type DataGridCell[Item any] struct {
	Item   Item
	Column string
	Value  string
}

// DataGridOptions configures selection, layout, sorting, keyboard navigation,
// editing, and TSV clipboard behavior for DataGrid. All fields are optional.
type DataGridOptions[Item any, Key comparable] struct {
	Label    string
	Selected *ui.Set[Key]
	// Cursor is the native row the keyboard moves from, independent of selection.
	Cursor *ui.Signal[Key]
	// Configure runs for each native table, including after Stack column changes.
	Configure      func(*ui.TableElement[Item, Key])
	Cells          *ui.Signal[ui.ColumnRange]
	Layout         *ui.Signal[ui.TableLayout]
	Sort           *ui.Signal[ui.SortOrder]
	SortBy         *ui.Signal[[]ui.SortOrder]
	RowLabel       func(Item) string
	RowHeight      float32
	VirtualColumns bool
	TypeToEdit     bool
	// TabMovesCells lets Tab and Shift+Tab step across columns, wrapping rows,
	// while leaving the grid at its first and last cells.
	TabMovesCells bool
	OnActivate    func(Item)
	// CopyText formats a cell value for TSV copy and cut.
	CopyText func(item Item, colID string) string
	// OnClipboardWrite receives the submitted TSV and the clipboard result
	// for Copy and Cut, including keyboard shortcuts.
	OnClipboardWrite func(tsv string, err error)
	// OnPaste applies cell edits from Paste (Cmd/Ctrl+V), Cut (Cmd/Ctrl+X),
	// and Clear (Delete/Backspace).
	OnPaste func(edits []DataGridCell[Item])
	// Editable reports whether a cell can be modified by cut, paste, or clear.
	// When nil, all non-RowHeader columns are editable if OnPaste is set.
	Editable   func(item Item, colID string) bool
	HeaderMenu func(m *ui.Menu, col int)
	CellMenu   func(m *ui.Menu, item Item, col int)
	HeaderCell func(cell ui.Element, col int)
	Header     func(Item) bool
}

type gridCursorState uint8

const (
	gridCursorAbsent gridCursorState = iota
	gridCursorAutomatic
	gridCursorExplicit
)

// DataGridParts exposes a native ui.TableElement, its shared signals, and
// programmatic clipboard, navigation, and column layout operations.
type DataGridParts[Item any, Key comparable] struct {
	Table    *ui.TableElement[Item, Key]
	Selected *ui.Set[Key]
	Cursor   *ui.Signal[Key]
	Cells    *ui.Signal[ui.ColumnRange]
	Layout   *ui.Signal[ui.TableLayout]
	Sort     *ui.Signal[ui.SortOrder]
	SortBy   *ui.Signal[[]ui.SortOrder]

	ctx              *ui.Context
	readItems        func() []Item
	key              func(Item) Key
	columns          func() []ui.TableColumn
	headers          map[string]ui.Element
	reveal           ui.Element
	anchor           *Key
	nativePivot      *ui.Signal[*Key]
	missingPivot     *ui.Memo[*Key]
	cursorState      gridCursorState
	header           func(Item) bool
	tabMovesCells    bool
	copyText         func(Item, string) string
	onClipboardWrite func(string, error)
	onPaste          func([]DataGridCell[Item])
	editable         func(Item, string) bool
	resetLayout      func()
}

// DataGrid composes MyGo's native Table with multi-row and 2D cell selection,
// sorting, resizable and reorderable columns, type-to-edit, keyboard
// navigation, and TSV copy/cut/paste.
func DataGrid[Item any, Key comparable, Items ui.ListValue[Item]](
	items Items,
	key func(Item) Key,
	columns []ui.TableColumn,
	cell func(Item, int),
	opts ...DataGridOptions[Item, Key],
) *DataGridParts[Item, Key] {
	var opt DataGridOptions[Item, Key]
	if len(opts) > 0 {
		opt = opts[0]
	}
	g := newDataGrid(ListReader[Item](items), key, opt)
	if g.Sort == nil && g.SortBy == nil && hasSortableColumn(columns) {
		g.Sort = ui.NewSignal(ui.SortOrder{})
	}
	cols := slices.Clone(columns)
	g.columns = func() []ui.TableColumn { return cols }
	g.mount(ui.Table(items, key, columns, cell), cols, opt)
	return g
}

func newDataGrid[Item any, Key comparable](read func() []Item, key func(Item) Key, opt DataGridOptions[Item, Key]) *DataGridParts[Item, Key] {
	if opt.Selected == nil {
		opt.Selected = ui.NewSet[Key]()
	}
	if opt.Cursor == nil {
		opt.Cursor = ui.NewSignal(*new(Key))
	}
	if opt.Cells == nil {
		opt.Cells = ui.NewSignal(ui.ColumnRange{})
	}
	if opt.Layout == nil {
		opt.Layout = ui.NewSignalFunc(ui.TableLayout{}, ui.TableLayout.Equal)
	}
	return &DataGridParts[Item, Key]{
		Selected: opt.Selected, Cursor: opt.Cursor, Cells: opt.Cells,
		Layout: opt.Layout, Sort: opt.Sort, SortBy: opt.SortBy,
		ctx: ui.Current(), readItems: read, key: key,
		header: opt.Header, tabMovesCells: opt.TabMovesCells,
		copyText: opt.CopyText, onClipboardWrite: opt.OnClipboardWrite,
		onPaste: opt.OnPaste, editable: opt.Editable,
	}
}

func (g *DataGridParts[Item, Key]) mount(tb *ui.TableElement[Item, Key], cols []ui.TableColumn, opt DataGridOptions[Item, Key]) {
	g.Table = tb
	ui.OnCleanup(func() {
		if cut := pendingGridCuts[g.ctx]; cut != nil && cut.owner == tb.Element {
			delete(pendingGridCuts, g.ctx)
		}
	})
	g.anchor = nil
	g.nativePivot = ui.NewSignal[*Key](nil)
	g.missingPivot = ui.NewMemo(func() *Key {
		pivot := g.nativePivot.Get()
		if pivot != nil {
			for _, item := range g.readItems() {
				if g.key(item) == *pivot && !g.isHeader(item) {
					return nil
				}
			}
		}
		return pivot
	})
	if opt.Label != "" {
		tb.Label(opt.Label)
	}
	if opt.RowHeight > 0 {
		tb.RowHeight(opt.RowHeight)
	}
	if opt.RowLabel != nil {
		tb.RowLabel(opt.RowLabel)
	}
	if opt.Header != nil {
		tb.Header(opt.Header)
	}
	if opt.VirtualColumns {
		tb.VirtualColumns()
	}
	tb.Columns(g.Layout)
	if g.SortBy != nil {
		tb.SortBy(g.SortBy)
	}
	if g.Sort != nil {
		tb.Sort(g.Sort)
	}
	tb.SelectMany(g.Selected)
	// Select treats every key, including zero, as an explicit cursor. Let
	// SelectMany own the initially absent cursor until a row is chosen.
	g.cursorState = gridCursorAbsent
	if opt.Cursor != nil {
		g.cursorState = gridCursorExplicit
		tb.Select(g.Cursor)
		tb.CellSelect(g.Cells)
	} else {
		cells, empty := g.automaticCells(cols)
		tb.CellSelect(cells)
		// Follow single-row selections, including external replacements of
		// equal size. A native choice updates its cursor before OnChange.
		ui.WatchFunc(g.Selected.Len, func(count, _ int) {
			if count == 0 {
				g.resetAnchor()
				if g.cursorState == gridCursorAutomatic {
					cells.Set(empty)
				}
				return
			}
			if cells.Peek().Cursor == empty.Cursor {
				cells.Set(g.Cells.Peek())
			}
			if count == 1 && (g.cursorState == gridCursorAbsent || !g.Selected.PeekHas(g.Cursor.Peek())) {
				key := g.Selected.PeekKeys()[0]
				g.Cursor.Set(key)
				g.anchor = &key
			}
			g.bindCursor()
		}, nil)
	}
	if opt.TypeToEdit {
		tb.TypeToEdit()
	}
	if opt.OnActivate != nil {
		tb.OnActivate(opt.OnActivate)
	}
	if opt.HeaderMenu != nil {
		tb.HeaderMenu(opt.HeaderMenu)
	}
	if opt.CellMenu != nil {
		tb.CellMenu(opt.CellMenu)
	}
	g.headers = make(map[string]ui.Element, len(cols))
	tb.HeaderCell(func(el ui.Element, j int) {
		g.headers[columnID(cols[j])] = el
		if opt.HeaderCell != nil {
			opt.HeaderCell(el, j)
		}
	})
	// Reveal operates on ancestors. One non-layout child reaches the
	// virtual rows' scroller even when the destination cell is unmounted.
	tb.Rows.Children(func() {
		g.reveal = ui.Box().Style(s.Position(s.Absolute), s.Size(0)).PassThrough(true).AccessHidden(true)
	})
	// ExtendTo uses MyGo's private Shift pivot, which custom moves cannot
	// reset. Keep the native pointer target and column range, correcting
	// the row span before application OnChange handlers run.
	shiftPress := false
	tb.Rows.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			shiftPress = ev.Button == 0 && ev.Mods&ui.Shift != 0
			if !shiftPress {
				g.resetAnchor()
			} else if g.needsRangeAnchor() {
				items := g.snapshot()
				rows := g.dataRowIndices(items)
				g.restoreAnchor(items, rows, g.activeRowPos(items, rows))
			}
		case ui.InputPointerUp:
			shiftPress = false
		}
	})
	tb.OnChange(func() {
		if g.cursorState == gridCursorAbsent && g.Selected.PeekLen() == 1 {
			g.Cursor.Set(g.Selected.PeekKeys()[0])
			g.bindCursor()
		}
		if shiftPress && g.anchor != nil {
			g.selectRange(g.snapshot(), *g.anchor, g.Cursor.Peek())
		}
	})
	tb.Rows.OnKey(g.handleKey)
	if opt.Configure != nil {
		opt.Configure(tb)
	}
}

func (g *DataGridParts[Item, Key]) automaticCells(cols []ui.TableColumn) (*ui.Signal[ui.ColumnRange], ui.ColumnRange) {
	// CellSelect repairs a missing column to the first column. Keep the
	// native target empty after a clear, even when the old row key is zero.
	// The public range remembers the column for keyboard reselection.
	empty := ui.ColumnRange{Cursor: "\x00"}
	for slices.ContainsFunc(cols, func(c ui.TableColumn) bool { return columnID(c) == empty.Cursor }) {
		empty.Cursor += "\x00"
	}
	cells := ui.NewSignalFunc(g.Cells.Peek(), func(a, b ui.ColumnRange) bool {
		return a == b || a == empty && g.Selected.PeekLen() == 0
	})
	ui.Watch(cells.Get, func(c, _ ui.ColumnRange) {
		if c.Cursor != empty.Cursor {
			g.Cells.Set(c)
		}
	})
	ui.Watch(g.Cells.Get, func(c, _ ui.ColumnRange) { cells.Set(c) })
	return cells, empty
}

func (g *DataGridParts[Item, Key]) bindCursor() {
	if g.cursorState == gridCursorAbsent {
		g.Table.Select(g.Cursor)
		g.cursorState = gridCursorAutomatic
	}
}

// StackDataGrid mounts a headless DataGrid backed by a mygostack/table model
// constructed with table.ColumnLayout(). Use Configure for native overrides
// that should survive rebuilding the table when its column structure changes.
func StackDataGrid[T any](
	m *table.Table[T],
	cell func(table.Row[T], string),
	opts ...DataGridOptions[table.Row[T], string],
) *DataGridParts[table.Row[T], string] {
	if m == nil || m.Layout() == nil {
		panic("headless: StackDataGrid requires a non-nil table with table.ColumnLayout()")
	}
	if cell == nil {
		panic("headless: cell callback is required")
	}
	var opt DataGridOptions[table.Row[T], string]
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.Layout == nil {
		opt.Layout = m.Layout()
	}
	if opt.SortBy == nil {
		opt.SortBy = m.SortBy()
	}
	if opt.Selected == nil {
		opt.Selected = m.Selected()
	}
	if opt.Header == nil && m.Grouped() {
		opt.Header = table.Row[T].IsGroup
	}
	g := newDataGrid(m.Rows, table.Row[T].ID, opt)
	g.columns = m.UIColumns
	if g.Layout == m.Layout() {
		// An omitted order preserves the model's last preferred order.
		initial := ui.TableLayout{Order: slices.Clone(g.Layout.Peek().Order)}
		g.resetLayout = func() { m.RestoreLayout(initial) }
	}
	// MyGo snapshots headers at mount. Width changes use Columns directly.
	ui.DynamicOn(m.ColumnsVersion().Get, func(uint64) {
		cols := m.UIColumns()
		tb := ui.Table(m.Rows, table.Row[T].ID, cols, func(row table.Row[T], col int) {
			if len(cols) == 0 {
				cell(row, "")
				return
			}
			cell(row, cols[col].ID)
		})
		g.mount(tb, cols, opt)
	})
	return g
}

func (g *DataGridParts[Item, Key]) handleKey(k ui.KeyEvent) bool {
	if !ui.Untrack(g.Table.Rows.Focused) {
		return false
	}
	if g.cursorState == gridCursorAutomatic && g.Selected.PeekLen() == 0 && k.Mods&^ui.Shift == 0 {
		// Select cannot be unbound after an external clear.
		switch logicalKey(g.Table.Rows.Element, k.Key) {
		case ui.KeyEnter:
			return true
		case ui.KeyLeft:
			return g.move(0, -1, false, gridKeyMove)
		case ui.KeyRight:
			return g.move(0, 1, false, gridKeyMove)
		case ui.KeyEnd:
			return g.move(len(g.snapshot()), 0, false, gridKeyMove)
		case ui.KeyDown, ui.KeyUp, ui.KeyHome:
			return g.move(0, 0, false, gridKeyMove)
		}
	}
	switch {
	case k.Key == ui.KeyC && k.Mods == ui.Cmd && g.copyText != nil:
		g.Copy()
		return true
	case k.Key == ui.KeyX && k.Mods == ui.Cmd && g.copyText != nil && g.onPaste != nil:
		g.Cut()
		return true
	case k.Key == ui.KeyV && k.Mods == ui.Cmd && g.onPaste != nil:
		g.Paste()
		return true
	case (k.Key == ui.KeyDelete || k.Key == ui.KeyBackspace) && k.Mods == 0 && g.onPaste != nil:
		return g.Clear()
	case k.Mods == ui.Shift && k.Key == ui.KeyUp && g.needsRangeAnchor():
		return g.move(-1, 0, true, gridKeyMove)
	case k.Mods == ui.Shift && k.Key == ui.KeyDown && g.needsRangeAnchor():
		return g.move(1, 0, true, gridKeyMove)
	case k.Key == ui.KeyHome && k.Mods&^ui.Shift == ui.Cmd:
		return g.jumpCorner(true, k.Mods&ui.Shift != 0)
	case k.Key == ui.KeyEnd && k.Mods&^ui.Shift == ui.Cmd:
		return g.jumpCorner(false, k.Mods&ui.Shift != 0)
	case k.Key == ui.KeyLeft && k.Mods&^ui.Shift == ui.Cmd:
		return g.jumpColumnEdge(true, k.Mods&ui.Shift != 0)
	case k.Key == ui.KeyRight && k.Mods&^ui.Shift == ui.Cmd:
		return g.jumpColumnEdge(false, k.Mods&ui.Shift != 0)
	case k.Key == ui.KeyTab && g.tabMovesCells && (k.Mods == 0 || k.Mods == ui.Shift):
		delta := 1
		if k.Mods == ui.Shift {
			delta = -1
		}
		return g.move(0, delta, false, gridTabMove)
	case k.Mods == 0:
		switch k.Key {
		case ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd, ui.KeyLeft, ui.KeyRight, ui.KeyPageUp, ui.KeyPageDown:
			g.resetAnchor()
		}
	}
	return false
}

// Copy returns the submitted TSV in visual order, or "" for no selection.
// OnClipboardWrite reports whether the write succeeded.
func (g *DataGridParts[Item, Key]) Copy() string {
	return g.writeClipboard(false)
}

// Cut returns the submitted TSV as Copy does. After a successful write,
// it clears matching editable cells in the current rows unless another
// write or a replacement table has superseded this cut.
func (g *DataGridParts[Item, Key]) Cut() string {
	return g.writeClipboard(g.onPaste != nil)
}

// All tables in a window write to the same clipboard on the UI thread.
// A later write supersedes the pending clear, even across grid types.
type gridCut struct{ owner ui.Element }

var pendingGridCuts = make(map[*ui.Context]*gridCut)

func (g *DataGridParts[Item, Key]) writeClipboard(cut bool) string {
	if g.copyText == nil || g.ctx == nil {
		return ""
	}
	rows := g.SelectedRows()
	cols := g.SelectedColumnIDs()
	if len(rows) == 0 || len(cols) == 0 {
		return ""
	}
	var pending []cutCell[Key]
	matrix := make([][]string, len(rows))
	for r, item := range rows {
		line := make([]string, len(cols))
		for c, colID := range cols {
			line[c] = g.copyText(item, colID)
			if cut && g.canEdit(item, colID) {
				pending = append(pending, cutCell[Key]{g.key(item), colID, line[c]})
			}
		}
		matrix[r] = line
	}
	tsv := FormatTSV(matrix)
	delete(pendingGridCuts, g.ctx)
	var request *gridCut
	if len(pending) > 0 {
		request = &gridCut{owner: g.Table.Element}
		pendingGridCuts[g.ctx] = request
	}
	g.ctx.WriteClipboardThen(tsv, func(err error) {
		if request != nil && pendingGridCuts[g.ctx] == request {
			delete(pendingGridCuts, g.ctx)
			if err == nil && request.owner == g.Table.Element && request.owner.Valid() {
				g.clearCut(pending)
			}
		}
		if g.onClipboardWrite != nil {
			g.onClipboardWrite(tsv, err)
		}
	})
	return tsv
}

type cutCell[Key comparable] struct {
	key          Key
	column, text string
}

func (g *DataGridParts[Item, Key]) clearCut(snapshot []cutCell[Key]) {
	items := g.snapshot()
	rows := make(map[Key]int, len(items))
	for i, item := range items {
		if !g.isHeader(item) {
			rows[g.key(item)] = i
		}
	}
	columns := make(map[string]bool)
	for _, col := range g.columns() {
		if !col.RowHeader {
			columns[columnID(col)] = true
		}
	}
	var edits []DataGridCell[Item]
	for _, cell := range snapshot {
		i, ok := rows[cell.key]
		if !ok || !columns[cell.column] {
			continue
		}
		item := items[i]
		if g.canEdit(item, cell.column) && g.copyText(item, cell.column) == cell.text {
			edits = append(edits, DataGridCell[Item]{Item: item, Column: cell.column})
		}
	}
	g.apply(edits)
}

// Paste reads text from the clipboard and applies it as TSV edits.
func (g *DataGridParts[Item, Key]) Paste() bool {
	if g.ctx == nil {
		return false
	}
	return g.PasteText(g.ctx.Clipboard().Text())
}

// PasteText parses text as TSV and applies edits starting at the top-left of
// the selection. A single value fills all selected cells. A block matching
// the selected row count follows those rows, including disjoint selections.
func (g *DataGridParts[Item, Key]) PasteText(text string) bool {
	if g.onPaste == nil {
		return false
	}
	matrix := ParseTSV(text)
	if len(matrix) == 0 {
		return false
	}
	if len(matrix) == 1 && len(matrix[0]) == 1 {
		return g.fill(matrix[0][0])
	}
	selected := g.SelectedColumnIDs()
	if len(selected) == 0 {
		return false
	}
	cols := g.VisibleColumnIDs()
	start := slices.Index(cols, selected[0])
	if start < 0 {
		return false
	}
	cols = cols[start:]
	items := g.snapshot()
	if len(matrix) > 1 && g.Selected.PeekLen() >= len(matrix) {
		if selected := g.selectedRows(items); len(selected) == len(matrix) {
			items = selected
		}
	}
	var edits []DataGridCell[Item]
	r := 0
	for _, item := range items {
		if g.isHeader(item) || r == 0 && !g.Selected.PeekHas(g.key(item)) {
			continue
		}
		for c, value := range matrix[r] {
			if c == len(cols) {
				break
			}
			if g.canEdit(item, cols[c]) {
				edits = append(edits, DataGridCell[Item]{Item: item, Column: cols[c], Value: value})
			}
		}
		r++
		if r == len(matrix) {
			break
		}
	}
	return g.apply(edits)
}

// Clear sets every editable selected cell to an empty string via OnPaste.
func (g *DataGridParts[Item, Key]) Clear() bool {
	return g.fill("")
}

func (g *DataGridParts[Item, Key]) fill(value string) bool {
	if g.onPaste == nil {
		return false
	}
	cols := g.SelectedColumnIDs()
	var edits []DataGridCell[Item]
	for _, item := range g.SelectedRows() {
		for _, col := range cols {
			if g.canEdit(item, col) {
				edits = append(edits, DataGridCell[Item]{Item: item, Column: col, Value: value})
			}
		}
	}
	return g.apply(edits)
}

func (g *DataGridParts[Item, Key]) apply(edits []DataGridCell[Item]) bool {
	if len(edits) == 0 {
		return false
	}
	g.onPaste(edits)
	g.Table.Element.SetChanged()
	return true
}

// Edit starts editing the cursor cell's EditableText, matching F2.
func (g *DataGridParts[Item, Key]) Edit() bool {
	return (g.cursorState == gridCursorExplicit || g.Selected.PeekLen() > 0) && g.Table.EditChosen()
}

// SelectAll selects every non-header row and every column.
func (g *DataGridParts[Item, Key]) SelectAll() {
	items := g.snapshot()
	keys := make([]Key, 0, len(items))
	for _, item := range items {
		if g.isHeader(item) {
			continue
		}
		keys = append(keys, g.key(item))
	}
	g.Selected.Replace(keys...)
	cur := g.Cells.Peek()
	cur.All = true
	g.Cells.Set(cur)
}

type gridMoveSource uint8

const (
	gridAppMove gridMoveSource = iota
	gridKeyMove
	gridTabMove
)

// MoveCell moves the active cell by rowDelta and colDelta, optionally
// extending the current selection range.
func (g *DataGridParts[Item, Key]) MoveCell(rowDelta, colDelta int, extend bool) bool {
	return g.move(rowDelta, colDelta, extend, gridAppMove)
}

func (g *DataGridParts[Item, Key]) move(dr, dc int, extend bool, source gridMoveSource) bool {
	cols := g.VisibleColumnIDs()
	items := g.snapshot()
	rows := g.dataRowIndices(items)
	if len(cols) == 0 || len(rows) == 0 {
		return false
	}
	current := g.activeRowPos(items, rows)
	row := max(current, 0) + dr
	col := max(0, slices.Index(cols, g.Cells.Peek().Cursor)) + dc
	if source == gridTabMove {
		if col >= len(cols) {
			col = 0
			row++
		} else if col < 0 {
			col = len(cols) - 1
			row--
		}
		if current < 0 || row < 0 || row >= len(rows) {
			return false
		}
	}
	row = max(0, min(row, len(rows)-1))
	col = max(0, min(col, len(cols)-1))
	return g.moveTo(items, rows, current, row, cols[col], extend, source != gridAppMove)
}

// SetColumnWidth sets an explicit width override clamped to the column's limits.
func (g *DataGridParts[Item, Key]) SetColumnWidth(colID string, width float32) {
	cols := g.columns()
	idx := slices.IndexFunc(cols, func(c ui.TableColumn) bool { return columnID(c) == colID })
	if idx < 0 {
		return
	}
	SetColumnWidth(g.Layout, cols[idx], width)
}

// SetColumnWidth updates one resizable column without mutating a shared layout.
func SetColumnWidth(layout *ui.Signal[ui.TableLayout], col ui.TableColumn, width float32) {
	if col.Fixed {
		return
	}
	id := columnID(col)
	clamped := ClampColumnWidth(col, width)
	lay := layout.Peek()
	if lay.Widths[id] == clamped {
		return
	}
	lay.Widths = maps.Clone(lay.Widths)
	if lay.Widths == nil {
		lay.Widths = make(map[string]float32, 1)
	}
	lay.Widths[id] = clamped
	layout.Set(lay)
}

// ResetLayout restores the initial column order and default widths.
func (g *DataGridParts[Item, Key]) ResetLayout() {
	if g.resetLayout != nil {
		g.resetLayout()
		return
	}
	g.Layout.Set(ui.TableLayout{})
}

// VisibleColumnIDs returns non-RowHeader column IDs in the displayed order,
// honoring Fixed columns and Layout.Order.
func (g *DataGridParts[Item, Key]) VisibleColumnIDs() []string {
	cols := g.columns()
	order := ColumnOrder(cols, g.Layout.Peek())
	ids := make([]string, 0, len(order))
	for _, idx := range order {
		if !cols[idx].RowHeader {
			ids = append(ids, columnID(cols[idx]))
		}
	}
	return ids
}

// SelectedRows returns selected non-header items in visual row order.
func (g *DataGridParts[Item, Key]) SelectedRows() []Item {
	return g.selectedRows(g.snapshot())
}

func (g *DataGridParts[Item, Key]) selectedRows(items []Item) []Item {
	var out []Item
	for _, item := range items {
		if g.isHeader(item) {
			continue
		}
		if g.Selected.PeekHas(g.key(item)) {
			out = append(out, item)
		}
	}
	return out
}

// SelectedColumnIDs returns selected non-RowHeader column IDs in visual order.
func (g *DataGridParts[Item, Key]) SelectedColumnIDs() []string {
	return g.Table.SelectedColumns()
}

func (g *DataGridParts[Item, Key]) jumpCorner(first, extend bool) bool {
	visCols := g.VisibleColumnIDs()
	items := g.snapshot()
	dataIdx := g.dataRowIndices(items)
	if len(visCols) == 0 || len(dataIdx) == 0 {
		return false
	}
	row, col := len(dataIdx)-1, len(visCols)-1
	if first {
		row, col = 0, 0
	}
	return g.moveTo(items, dataIdx, g.activeRowPos(items, dataIdx), row, visCols[col], extend, true)
}

func (g *DataGridParts[Item, Key]) jumpColumnEdge(first, extend bool) bool {
	cols := g.VisibleColumnIDs()
	if len(cols) == 0 {
		return false
	}
	col := len(cols) - 1
	if first {
		col = 0
	}
	if !extend {
		items := g.snapshot()
		rows := g.dataRowIndices(items)
		if current := g.activeRowPos(items, rows); current >= 0 {
			return g.moveTo(items, rows, current, current, cols[col], false, true)
		}
	}
	if g.moveColumn(cols[col], extend) {
		g.Table.SetChanged()
	}
	return true
}

func (g *DataGridParts[Item, Key]) moveColumn(id string, extend bool) bool {
	prev := g.Cells.Peek()
	next := prev
	next.Cursor, next.All = id, false
	if !extend {
		next.Anchor = id
	}
	g.Cells.Set(next)
	g.revealColumn(id)
	return next != prev
}

func (g *DataGridParts[Item, Key]) revealColumn(id string) {
	// Headers share the cells' measured geometry even with VirtualColumns.
	head := g.headers[id].LayoutBounds()
	body := g.Table.Rows.LayoutBounds()
	layout := g.Layout.Peek()
	// Reveal treats a rectangle wholly inside the pinned strip as fixed.
	// Include the first DIP outside it for a cell scrolled under that strip.
	cols := g.columns()
	for _, j := range ColumnOrder(cols, layout) {
		col := cols[j]
		width := col.Width
		if w, ok := layout.Widths[columnID(col)]; ok && !col.Fixed {
			width = w
		}
		if !col.Frozen || width <= 0 {
			break
		}
		if columnID(col) == id {
			return
		}
		pinned := g.headers[columnID(col)].LayoutBounds()
		if ui.Untrack(g.ctx.Direction) == ui.RightToLeft {
			if head.X >= pinned.X && head.X+head.W <= body.X+body.W {
				head.W += head.X - pinned.X + 1
				head.X = pinned.X - 1
			}
		} else if head.X >= body.X && head.X+head.W <= pinned.X+pinned.W {
			head.W = pinned.X + pinned.W - head.X + 1
		}
	}
	origin := g.reveal.LayoutBounds()
	g.reveal.Reveal(ui.Rect{X: head.X - origin.X, Y: body.Y - origin.Y, W: head.W})
}

func (g *DataGridParts[Item, Key]) selectRange(items []Item, from, to Key) bool {
	lo := slices.IndexFunc(items, func(item Item) bool { return g.key(item) == from })
	hi := slices.IndexFunc(items, func(item Item) bool { return g.key(item) == to })
	if lo < 0 || hi < 0 {
		return false
	}
	if hi < lo {
		lo, hi = hi, lo
	}
	keys := make([]Key, 0, hi-lo+1)
	changed := false
	for _, item := range items[lo : hi+1] {
		if !g.isHeader(item) {
			key := g.key(item)
			keys = append(keys, key)
			changed = changed || !g.Selected.PeekHas(key)
		}
	}
	if !changed && len(keys) == g.Selected.PeekLen() {
		return false
	}
	g.Selected.Replace(keys...)
	return true
}

func (g *DataGridParts[Item, Key]) moveTo(items []Item, rows []int, current, target int, col string, extend, user bool) bool {
	key := g.key(items[rows[target]])
	changed := g.moveColumn(col, extend)
	if extend && current >= 0 && user && !g.needsRangeAnchor() {
		if current != target {
			g.Table.Rows.ExtendTo(rows[target])
		} else if changed {
			g.Table.SetChanged()
		}
		return true
	}
	if !extend || current < 0 {
		g.anchor = &key
	} else {
		g.restoreAnchor(items, rows, current)
	}
	g.Cursor.Set(key)
	changed = g.selectRange(items, *g.anchor, key) || changed
	g.Table.Rows.ScrollTo(rows[target], 0)
	if user && changed {
		g.Table.SetChanged()
	}
	return true
}

func (g *DataGridParts[Item, Key]) resetAnchor() {
	g.anchor = nil
	g.nativePivot.Set(nil)
}

// Remember the cursor before MyGo extends from it. Leave native selection
// intact until that specific row disappears, even with other hidden selections.
func (g *DataGridParts[Item, Key]) needsRangeAnchor() bool {
	if g.anchor != nil {
		return true
	}
	if g.nativePivot.Peek() == nil {
		if g.cursorState == gridCursorAbsent || g.Selected.PeekLen() == 0 {
			return false
		}
		pivot := g.Cursor.Peek()
		g.nativePivot.Set(&pivot)
	}
	g.anchor = g.missingPivot.Peek()
	return g.anchor != nil
}

// Filtering can leave a selected key outside the visible data rows.
func (g *DataGridParts[Item, Key]) restoreAnchor(items []Item, rows []int, current int) {
	if current < 0 {
		g.anchor = nil
		return
	}
	if g.anchor == nil || !g.Selected.PeekHas(*g.anchor) || !slices.ContainsFunc(rows, func(i int) bool {
		return g.key(items[i]) == *g.anchor
	}) {
		pivot := current
		for pivot > 0 && g.Selected.PeekHas(g.key(items[rows[pivot-1]])) {
			pivot--
		}
		if pivot == current {
			for pivot+1 < len(rows) && g.Selected.PeekHas(g.key(items[rows[pivot+1]])) {
				pivot++
			}
		}
		start := g.key(items[rows[pivot]])
		g.anchor = &start
	}
}

func (g *DataGridParts[Item, Key]) dataRowIndices(items []Item) []int {
	indices := make([]int, 0, len(items))
	for i, item := range items {
		if g.isHeader(item) {
			continue
		}
		indices = append(indices, i)
	}
	return indices
}

func (g *DataGridParts[Item, Key]) activeRowPos(items []Item, dataIdx []int) int {
	cursor := g.Cursor.Peek()
	first := -1
	for pos, idx := range dataIdx {
		k := g.key(items[idx])
		if k == cursor && (g.cursorState == gridCursorExplicit || g.Selected.PeekHas(k)) {
			return pos
		}
		if first < 0 && g.Selected.PeekHas(k) {
			first = pos
		}
	}
	return first
}

func (g *DataGridParts[Item, Key]) isHeader(item Item) bool {
	return g.header != nil && g.header(item)
}

func (g *DataGridParts[Item, Key]) snapshot() []Item {
	return ui.Untrack(g.readItems)
}

func (g *DataGridParts[Item, Key]) canEdit(item Item, colID string) bool {
	return g.editable == nil || g.editable(item, colID)
}

// ClampColumnWidth clamps width to col's MinWidth, MaxWidth, and MyGo's
// 16 DIP minimum column width.
func ClampColumnWidth(col ui.TableColumn, width float32) float32 {
	if col.MaxWidth > 0 {
		width = min(width, col.MaxWidth)
	}
	return max(width, col.MinWidth, 16)
}

func columnID(col ui.TableColumn) string {
	if col.ID != "" {
		return col.ID
	}
	return col.Title
}

func hasSortableColumn(cols []ui.TableColumn) bool {
	for _, col := range cols {
		if col.Sortable && !col.RowHeader {
			return true
		}
	}
	return false
}

// ColumnOrder returns declaration indices in MyGo's visual order. Fixed
// columns keep their slots. Unnamed columns follow in declaration order.
func ColumnOrder(cols []ui.TableColumn, lay ui.TableLayout) []int {
	order := make([]int, len(cols))
	for i := range cols {
		order[i] = i
	}
	if len(lay.Order) == 0 {
		return order
	}
	byID := make(map[string]int, len(cols))
	for i, col := range cols {
		if _, seen := byID[columnID(col)]; !seen {
			byID[columnID(col)] = i
		}
	}
	placed := make([]bool, len(cols))
	next := 0
	place := func(i int) {
		if cols[i].Fixed || placed[i] {
			return
		}
		for cols[next].Fixed {
			next++
		}
		order[next] = i
		placed[i] = true
		next++
	}
	for _, id := range lay.Order {
		if i, ok := byID[id]; ok {
			place(i)
		}
	}
	for i := range cols {
		place(i)
	}
	return order
}

// FormatTSV encodes rows as tab-separated text, quoting cells that contain
// tabs, line breaks, or double quotes.
func FormatTSV(rows [][]string) string {
	var b strings.Builder
	for r, row := range rows {
		if r > 0 {
			b.WriteByte('\n')
		}
		for c, val := range row {
			if c > 0 {
				b.WriteByte('\t')
			}
			if (len(row) == 1 && val == "") || strings.ContainsAny(val, "\t\n\r\"") {
				b.WriteByte('"')
				b.WriteString(strings.ReplaceAll(val, `"`, `""`))
				b.WriteByte('"')
			} else {
				b.WriteString(val)
			}
		}
	}
	return b.String()
}

// ParseTSV decodes spreadsheet-style tab-separated text, handling CRLF/LF/CR
// line breaks, a single trailing newline, and double-quoted cells.
func ParseTSV(text string) [][]string {
	if text == "" {
		return nil
	}
	var rows [][]string
	var row []string
	var field strings.Builder
	quoted := false
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch {
		case ch == '"' && quoted && i+1 < len(text) && text[i+1] == '"':
			field.WriteByte('"')
			i++
		case ch == '"' && (quoted || field.Len() == 0):
			quoted = !quoted
		case quoted || ch != '\t' && ch != '\r' && ch != '\n':
			field.WriteByte(ch)
		default:
			row = append(row, field.String())
			field.Reset()
			if ch == '\t' {
				continue
			}
			rows = append(rows, row)
			row = nil
			if ch == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			if i == len(text)-1 {
				return rows
			}
		}
	}
	return append(rows, append(row, field.String()))
}
