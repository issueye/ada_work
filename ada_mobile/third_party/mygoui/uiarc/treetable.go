package uiarc

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygostack/pace"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	treeTableDefaultRowHeight    float32 = 44
	treeTableDefaultHeaderHeight float32 = 40
	treeTableIndent              float32 = 20
	treeTableChevronSize         float32 = 24
	treeTableCheckColWidth       float32 = 44
	treeTableLeadPad             float32 = 10
)

type lazyPhase uint8

const (
	lazyIdle lazyPhase = iota
	lazyLoading
	lazyLoaded
	lazyFailed
)

type lazyState[Item any] struct {
	phase lazyPhase
	kids  []Item
}

// TreeTableCell provides hierarchy metadata to retained cell builders.
// Read the live functions in bindings such as ui.Text or ui.Show.
type TreeTableCell struct {
	Depth       int
	Expanded    func() bool
	HasChildren func() bool
	Loading     func() bool
	LoadError   func() bool
}

// TreeTableColumn configures one column of TreeTable.
type TreeTableColumn[Item any] struct {
	ID       string
	Title    string
	Width    float32 // 0 shares remaining width equally
	MinWidth float32
	MaxWidth float32
	Fixed    bool
	Align    s.Alignment
	Sortable bool
	Compare  func(left, right Item) int
}

func (c TreeTableColumn[Item]) id() string {
	if c.ID != "" {
		return c.ID
	}
	return c.Title
}

// TreeTableOptions configures TreeTable appearance, selection, sorting, and lazy loading.
type TreeTableOptions[Item any, Key comparable] struct {
	Label        string
	Style        []s.Attr
	RowHeight    float32
	HeaderHeight float32
	Selectable   bool
	Selected     *ui.Set[Key]
	Expanded     *ui.Set[Key]
	Sort         *ui.Signal[ui.SortOrder]
	Layout       *ui.Signal[ui.TableLayout]
	CopyText     func(item Item, colID string) string
	Compare      func(column string, left, right Item) int
	HasChildren  func(item Item) bool
	// LoadChildren runs up to four calls concurrently per table. Honor ctx
	// cancellation when the branch is hidden or the table is unmounted.
	LoadChildren func(ctx context.Context, item Item) ([]Item, error)
	RowLabel     func(item Item) string
	OnActivate   func(item Item)
	Empty        func()
	ShowFooter   bool
	Summary      func(selectedKeys []Key) string
	Footer       func()
	OnReset      func()
	Borderless   bool
}

type treeTableLineKind uint8

const (
	treeTableRowLine treeTableLineKind = iota
	treeTableLoadingLine
	treeTableErrorLine
)

type treeTableRowKey[Key comparable] struct {
	key  Key
	kind treeTableLineKind
}

// treeTableLine stores only structural identity fields so toggling expansion
// keeps existing rows mounted in place for smooth chevron spring animations.
type treeTableLine[Item any, Key comparable] struct {
	kind      treeTableLineKind
	key       Key
	parentKey Key
	hasParent bool
	item      Item
	depth     int
}

// TreeTableElement is the returned handle for a TreeTable widget.
type TreeTableElement[Item any, Key comparable] struct {
	ui.Element
	Rows     *ui.ListElement[treeTableLine[Item, Key], treeTableRowKey[Key]]
	Expanded *ui.Set[Key]
	Selected *ui.Set[Key]
	Sort     *ui.Signal[ui.SortOrder]
	Layout   *ui.Signal[ui.TableLayout]
}

type treeTableModel[Item any, Key comparable] struct {
	lines       []treeTableLine[Item, Key]
	roots       []Key
	allKeys     []Key
	expandables []Key
	parent      map[Key]Key
	hasParent   map[Key]bool
	children    map[Key][]Key
	branches    map[Key]lazyPhase
	rowByKey    map[Key]int
	rowLines    []int // Navigable rows exclude loading and error lines.
}

func (m *treeTableModel[Item, Key]) expandable(k Key) bool {
	_, ok := m.branches[k]
	return ok
}

func (col TreeTableColumn[Item]) trackWidth(layout ui.TableLayout) float32 {
	if override := layout.Widths[col.id()]; !col.Fixed && override > 0 {
		return headless.ClampColumnWidth(ui.TableColumn{MinWidth: col.MinWidth, MaxWidth: col.MaxWidth}, override)
	}
	return col.Width
}

func (col TreeTableColumn[Item]) flexibleMin() float32 {
	if col.MinWidth > 0 {
		return col.MinWidth
	}
	return 60
}

func treeTableResizeLimit[Item any](width float32, columns []TreeTableColumn[Item], index int, layout ui.TableLayout, selectable bool) float32 {
	available := width
	if selectable {
		available -= treeTableCheckColWidth
	}

	for i, other := range columns {
		if i == index {
			continue
		}
		w := other.trackWidth(layout)
		if w <= 0 {
			w = other.flexibleMin()
		}
		available -= w
	}
	return available
}

func columnTrackAttr[Item any](col TreeTableColumn[Item], layout *ui.Signal[ui.TableLayout]) s.Attr {
	return s.Dynamic(func() s.Attr {
		state := layout.Get()
		if w := col.trackWidth(state); w > 0 {
			// Let a user-sized track shrink back to its minimum when the
			// viewport narrows. Its preferred width stays in the layout.
			if !col.Fixed && state.Widths[col.id()] > 0 {
				return s.Of(s.Width(w), s.MinWidth(max(16, col.MinWidth)))
			}
			return s.Of(s.Width(w), s.NoShrink(true))
		}
		return s.Of(s.Grow(1), s.MinWidth(col.flexibleMin()), s.Basis(0))
	})
}

func treeTableSortGlyph(active, desc func() bool, tokens func() Tokens) ui.Element {
	return ui.Icon(lucide.ArrowUp()).
		BaseStyle(s.Size(14), s.NoShrink(true), chevronMotion).
		Style(
			s.TextColor(func() s.Color { return tokens().Foreground }),
			s.Opacity(func() float32 {
				if active() {
					return 1
				}
				return 0
			}),
			s.Rotate(func() float32 {
				if desc() {
					return 180
				}
				return 0
			}),
		).
		AccessHidden(true)
}

func treeTableExpandAllIcon(everyOpen func() bool, tokens func() Tokens) ui.Element {
	return ui.Icon(func() *ui.SVG {
		if everyOpen() {
			return lucide.ChevronsDownUp()
		}
		return lucide.ChevronsUpDown()
	}).
		BaseStyle(s.Size(15), s.NoShrink(true)).
		Style(s.TextColor(func() s.Color { return tokens().TextMuted })).
		ContentTransition(ui.ContentTransition{Animation: defaults.Spring.Snappy}).
		AccessHidden(true)
}

// TreeTable renders a bordered hierarchical table matching uiarc's TreeTable:
// 1px vertical ancestor guide lines, spring-rotated chevrons, tri-state
// cascading checkboxes, hierarchy-preserving sibling sort, and optional lazy loading.
func TreeTable[Item any, Key comparable, Items ui.ListValue[Item]](
	roots Items,
	key func(Item) Key,
	children func(Item) []Item,
	columns []TreeTableColumn[Item],
	cell func(item Item, column int, ctx TreeTableCell),
	options TreeTableOptions[Item, Key],
) *TreeTableElement[Item, Key] {
	tokens := CurrentTokens()
	expanded := options.Expanded
	if expanded == nil {
		expanded = ui.NewSet[Key]()
	}
	selected := options.Selected
	if selected == nil {
		selected = ui.NewSet[Key]()
	}
	sortOrder := options.Sort
	if sortOrder == nil {
		sortOrder = ui.NewSignal(ui.SortOrder{})
	}
	layout := options.Layout
	if layout == nil {
		layout = ui.NewSignalFunc(ui.TableLayout{}, ui.TableLayout.Equal)
	}
	rowHeight := options.RowHeight
	if rowHeight <= 0 {
		rowHeight = treeTableDefaultRowHeight
	}
	headerHeight := options.HeaderHeight
	if headerHeight <= 0 {
		headerHeight = treeTableDefaultHeaderHeight
	}

	lazyMap := map[Key]lazyState[Item]{}
	lazyVer := ui.NewSignal(0)
	type branchKey struct {
		key Key
		ok  bool
	}
	focusKey := ui.NewSignal(branchKey{})
	hoverKey := ui.NewSignal(branchKey{})
	tracks := make([]ui.TableColumn, len(columns))
	for i, col := range columns {
		tracks[i] = ui.TableColumn{ID: col.id(), Fixed: col.Fixed, MinWidth: col.MinWidth, MaxWidth: col.MaxWidth}
	}
	order := ui.NewMemoFunc(func() []int {
		return headless.ColumnOrder(tracks, layout.Get())
	}, slices.Equal[[]int])
	forColumns := func(render func(int, TreeTableColumn[Item])) {
		ui.For(order, func(idx int) int { return idx }, func(idx int) {
			render(idx, columns[idx])
		})
	}

	readRoots := readListValue[Item](roots)

	kidsOf := func(item Item, k Key) ([]Item, lazyPhase) {
		if children != nil {
			if direct := children(item); direct != nil {
				return direct, lazyLoaded
			}
		}
		if entry, ok := lazyMap[k]; ok {
			return entry.kids, entry.phase
		}
		return nil, lazyIdle
	}

	sortSiblings := func(list []Item, order ui.SortOrder) []Item {
		if order.Column == "" || len(list) < 2 {
			return list
		}
		var cmpFn func(left, right Item) int
		for _, col := range columns {
			if col.id() == order.Column {
				cmpFn = col.Compare
				break
			}
		}
		if cmpFn == nil && options.Compare != nil {
			colID := order.Column
			cmpFn = func(left, right Item) int { return options.Compare(colID, left, right) }
		}
		if cmpFn == nil {
			return list
		}
		return TableRows(list, nil, order, func(_ string, left, right Item) int {
			return cmpFn(left, right)
		})
	}

	// Keep only pending siblings on the stack, even for a fully expanded chain.
	walk := func(items []Item, visit func(Item, Key, Key, int) []Item) {
		type frame struct {
			items  []Item
			parent Key
			depth  int
		}
		stack := []frame{{items: items}}
		for len(stack) > 0 {
			i := len(stack) - 1
			f := stack[i]
			stack = stack[:i]
			if len(f.items) == 0 {
				continue
			}
			it := f.items[0]
			if len(f.items) > 1 {
				stack = append(stack, frame{f.items[1:], f.parent, f.depth})
			}
			k := key(it)
			if kids := visit(it, k, f.parent, f.depth); len(kids) > 0 {
				stack = append(stack, frame{kids, k, f.depth + 1})
			}
		}
	}

	model := ui.NewMemo(func() *treeTableModel[Item, Key] {
		_ = lazyVer.Get()
		order := sortOrder.Get()
		m := &treeTableModel[Item, Key]{
			parent:    map[Key]Key{},
			hasParent: map[Key]bool{},
			children:  map[Key][]Key{},
			branches:  map[Key]lazyPhase{},
			rowByKey:  map[Key]int{},
		}
		rootList := readRoots()
		walk(rootList, func(it Item, k, parent Key, depth int) []Item {
			m.allKeys = append(m.allKeys, k)
			if depth > 0 {
				m.parent[k] = parent
				m.hasParent[k] = true
				m.children[parent] = append(m.children[parent], k)
			} else {
				m.roots = append(m.roots, k)
			}
			kids, phase := kidsOf(it, k)
			if len(kids) > 0 || (phase != lazyLoaded && options.HasChildren != nil && options.HasChildren(it)) {
				m.expandables = append(m.expandables, k)
				m.branches[k] = phase
			}
			return kids
		})

		walk(sortSiblings(rootList, order), func(it Item, k, parent Key, depth int) []Item {
			phase, exp := m.branches[k]
			m.rowByKey[k] = len(m.rowLines)
			m.rowLines = append(m.rowLines, len(m.lines))
			m.lines = append(m.lines, treeTableLine[Item, Key]{
				kind: treeTableRowLine, key: k,
				parentKey: parent, hasParent: depth > 0, item: it, depth: depth,
			})
			if !exp || !expanded.Has(k) {
				return nil
			}
			if phase == lazyLoaded {
				kids, _ := kidsOf(it, k)
				return sortSiblings(kids, order)
			}
			kind := treeTableLoadingLine
			if phase == lazyFailed {
				kind = treeTableErrorLine
			} else {
				m.branches[k] = lazyLoading
			}
			m.lines = append(m.lines, treeTableLine[Item, Key]{
				kind: kind, key: k,
				parentKey: k, hasParent: true, item: it, depth: depth + 1,
			})
			return nil
		})
		return m
	})

	if load := options.LoadChildren; load != nil {
		type request struct {
			key    Key
			item   Item
			handle pace.TaskHandle
		}
		type result struct {
			req  *request
			kids []Item
		}
		pending := make(map[Key]*request)
		queue := pace.UseAsyncQueuer(func(ctx context.Context, req *request) (result, error) {
			if err := ctx.Err(); err != nil {
				return result{req: req}, err
			}
			kids, err := load(ctx, req.item)
			return result{req, kids}, err
		}, pace.AsyncQueueOptions[result]{
			Concurrency: 4,
			OnSettled: func(out result, err error) {
				k, kids := out.req.key, out.kids
				// A completed task may already have posted before collapse and reopen.
				if pending[k] != out.req {
					return
				}
				delete(pending, k)
				if model.Peek().branches[k] != lazyLoading {
					return
				}
				if err != nil {
					lazyMap[k] = lazyState[Item]{phase: lazyFailed}
				} else {
					lazyMap[k] = lazyState[Item]{phase: lazyLoaded, kids: kids}
					if options.Selectable && selected.PeekHas(k) && len(kids) > 0 {
						next := selected.PeekKeys()
						walk(kids, func(child Item, ck, _ Key, _ int) []Item {
							next = append(next, ck)
							sub, _ := kidsOf(child, ck)
							return sub
						})
						selected.Replace(next...)
					}
				}
				lazyVer.Set(lazyVer.Peek() + 1)
			},
		})

		// The visible loading rows are the single source of work for every
		// expansion path, including initially expanded keys and retries.
		ui.Effect(func() {
			m := model.Get()
			if len(pending) > 0 && expanded.PeekLen() == 0 {
				// Cancel the FIFO in one pass when collapsing a large tree.
				queue.CancelAll()
				clear(pending)
				return
			}
			for k, req := range pending {
				if m.branches[k] != lazyLoading {
					req.handle.Cancel()
					delete(pending, k)
				}
			}
			for _, line := range m.lines {
				if line.kind != treeTableLoadingLine || pending[line.key] != nil {
					continue
				}
				req := &request{key: line.key, item: line.item}
				if handle, ok := queue.Enqueue(req); ok {
					req.handle = handle
					pending[line.key] = req
				}
			}
		})
	}

	retry := func(k Key) {
		if lazyMap[k].phase == lazyFailed {
			delete(lazyMap, k)
			lazyVer.Set(lazyVer.Peek() + 1)
		}
	}

	normalizeSelection := func(next map[Key]bool) []Key {
		m := model.Peek()
		// Reverse preorder visits every child before its parent, including hidden rows.
		for i := len(m.allKeys) - 1; i >= 0; i-- {
			k := m.allKeys[i]
			kids := m.children[k]
			if len(kids) == 0 {
				continue
			}
			next[k] = true
			for _, kid := range kids {
				if !next[kid] {
					delete(next, k)
					break
				}
			}
		}
		out := make([]Key, 0, len(next))
		for k := range next {
			out = append(out, k)
		}
		return out
	}

	toggleSelect := func(k Key) {
		m := model.Peek()
		turnOn := !selected.PeekHas(k)
		next := make(map[Key]bool, selected.PeekLen()+8)
		for _, cur := range selected.PeekKeys() {
			next[cur] = true
		}
		stack := []Key{k}
		for len(stack) > 0 {
			i := len(stack) - 1
			node := stack[i]
			stack = stack[:i]
			if turnOn {
				next[node] = true
			} else {
				delete(next, node)
			}
			stack = append(stack, m.children[node]...)
		}
		selected.Replace(normalizeSelection(next)...)
	}

	isMixed := func(k Key) bool {
		if selected.Len() == 0 || selected.PeekHas(k) {
			return false
		}
		m := model.Get()
		stack := []Key{k}
		for len(stack) > 0 {
			i := len(stack) - 1
			kids := m.children[stack[i]]
			stack = stack[:i]
			for _, kid := range kids {
				if selected.PeekHas(kid) {
					return true
				}
				if len(m.children[kid]) > 0 {
					stack = append(stack, kid)
				}
			}
		}
		return false
	}

	everyExpanded := func() bool {
		m := model.Get()
		if len(m.expandables) == 0 {
			return false
		}
		for _, k := range m.expandables {
			if !expanded.Has(k) {
				return false
			}
		}
		return true
	}

	toggleExpandAll := func() {
		m := model.Peek()
		all := len(m.expandables) > 0
		for _, k := range m.expandables {
			if !expanded.PeekHas(k) {
				all = false
				break
			}
		}
		if all {
			expanded.Clear()
			return
		}
		for _, k := range m.expandables {
			expanded.Set(k, true)
		}
	}

	cycleSort := func(colID string) {
		cur := sortOrder.Peek()
		var next ui.SortOrder
		switch {
		case cur.Column != colID:
			next = ui.SortOrder{Column: colID, Descending: false}
		case !cur.Descending:
			next = ui.SortOrder{Column: colID, Descending: true}
		default:
			next = ui.SortOrder{}
		}
		sortOrder.Set(next)
	}

	activeBranchKey := ui.NewMemo(func() branchKey {
		m := model.Get()
		active := hoverKey.Get()
		if !active.ok {
			active = focusKey.Get()
		}
		if !active.ok {
			return branchKey{}
		}
		k := active.key
		if idx, found := m.rowByKey[k]; found {
			line := m.lines[m.rowLines[idx]]
			if m.expandable(line.key) && expanded.Has(line.key) {
				return branchKey{key: k, ok: true}
			}
			if line.hasParent {
				return branchKey{key: line.parentKey, ok: true}
			}
		}
		return branchKey{}
	})

	rowsMemo := ui.NewMemoFunc(func() []treeTableLine[Item, Key] {
		return model.Get().lines
	}, nil)

	var list *ui.ListElement[treeTableLine[Item, Key], treeTableRowKey[Key]]

	rootCol := ui.Column().Style(s.Gap(10), s.MinWidth(0))
	rootCol.Children(func() {
		panel := ui.Column().Style(s.Overflow(s.Clip), s.MinWidth(0), s.Radius(Radii.Panel)).
			Style(collectionContainerStyle(tokens, options.Borderless))
		namedControl(panel, options.Label, options.Style)

		panel.Children(func() {
			// Header
			header := ui.Row().Role(ui.RoleRow).
				Style(s.Align(s.Center), s.Height(headerHeight), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
				Style(s.Dynamic(func() s.Attr {
					t := tokens()
					return s.Of(s.Background(t.Surface), s.BorderColor(t.Border))
				}))

			var toggleAll func()
			header.Children(func() {
				if options.Selectable {
					state := ui.NewMemo(func() ui.CheckState {
						if selected.Len() == 0 {
							return ui.CheckOff
						}
						m := model.Get()
						all := len(m.roots) > 0
						for _, root := range m.roots {
							if !selected.PeekHas(root) {
								all = false
								break
							}
						}
						if all {
							return ui.CheckOn
						}
						for _, k := range m.allKeys {
							if selected.PeekHas(k) {
								return ui.CheckMixed
							}
						}
						return ui.CheckOff
					})
					toggleAll = func() {
						if state.Peek() == ui.CheckOn {
							selected.Clear()
						} else {
							selected.Replace(model.Peek().allKeys...)
						}
					}
					headless.Button("Select all rows").Group().Role(ui.RoleColumnHeader).
						BaseStyle(s.Direction(s.Horizontal), s.Width(treeTableCheckColWidth), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(0, 0, 0, 6), s.NoShrink(true), s.Cursor(s.CursorPointer)).
						OnClick(toggleAll).
						Children(func() {
							checkMark(func() bool { return state.Get() != ui.CheckOff }, func() bool { return state.Get() == ui.CheckMixed }, false)
						})
				}
				forColumns(func(colIdx int, col TreeTableColumn[Item]) {
					colID := col.id()
					cellBox := ui.Row().Role(ui.RoleColumnHeader).
						Style(columnTrackAttr(col, layout), s.Align(s.Center), s.Height(s.Fill))
					if colIdx == 0 {
						cellBox.Style(s.Padding(0, 12, 0, 8), s.Gap(2))
					} else {
						cellBox.Style(s.Padding(0, 12), s.Justify(col.Align))
					}
					if col.Sortable {
						ui.Effect(func() {
							order := sortOrder.Get()
							dir := ui.SortNone
							if order.Column == colID {
								dir = ui.SortAscending
								if order.Descending {
									dir = ui.SortDescending
								}
							}
							cellBox.Sort(dir)
						})
					}
					cellBox.Children(func() {
						if colIdx == 0 {
							ui.Show(func() bool { return len(model.Get().expandables) > 0 }, func() {
								headless.Button("Expand or collapse all").
									BaseStyle(s.Size(28), s.Radius(10), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer), inputMotion).
									Style(s.Dynamic(func() s.Attr {
										t := tokens()
										return s.Of(s.Background(s.Transparent), s.Hover(s.Background(t.SurfaceMuted)), s.Pressed(s.Scale(.94)))
									})).
									OnClick(toggleExpandAll).
									Children(func() { treeTableExpandAllIcon(everyExpanded, tokens) })
							}, func() {
								ui.Box().BaseStyle(s.Width(treeTableChevronSize), s.MarginRight(4), s.NoShrink(true))
							})
						}
						if col.Sortable {
							sortBtn := headless.Button(col.Title).
								BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Height(28), s.Padding(0, 8), s.Margin(0, -8), s.Gap(4), s.Radius(10), s.Cursor(s.CursorPointer), inputMotion).
								Style(s.Dynamic(func() s.Attr {
									t := tokens()
									ink := t.TextMuted
									if sortOrder.Get().Column == colID {
										ink = t.Foreground
									}
									return s.Of(
										s.Background(s.Transparent), s.TextColor(ink),
										s.Hover(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground)),
									)
								})).
								OnClick(func() { cycleSort(colID) })
							sortBtn.Children(func() {
								glyph := func() {
									treeTableSortGlyph(
										func() bool { return sortOrder.Get().Column == colID },
										func() bool { return sortOrder.Get().Descending },
										tokens,
									)
								}
								if col.Align == s.End {
									glyph()
								}
								ui.Text(col.Title).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight), s.SingleLine(true))
								if col.Align != s.End {
									glyph()
								}
							})
						} else {
							ui.Text(col.Title).BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight), s.SingleLine(true)).
								Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
						}
						if !col.Fixed {
							var dragOn bool
							var dragX, startW float32
							handle := ui.Box().AccessHidden(true).
								BaseStyle(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(0), s.Width(8), s.Cursor(s.CursorResizeColumn))
							if col.Width == 0 {
								handle.Hidden(func() bool { return order.Get()[len(columns)-1] == colIdx })
							}
							handle.OnPointer(func(ev ui.PointerEvent) {
								switch ev.Kind {
								case ui.PointerPress:
									if ev.Button != 0 {
										return
									}
									if ev.Clicks == 2 {
										cur := layout.Peek()
										if cur.Widths != nil {
											nextWidths := maps.Clone(cur.Widths)
											delete(nextWidths, colID)
											cur.Widths = nextWidths
											layout.Set(cur)
											panel.SetChanged()
										}
										return
									}
									dragOn = true
									dragX = ev.Window.X
									startW = cellBox.Bounds().W
									if startW <= 0 {
										startW = col.Width
									}
								case ui.PointerMove:
									if !dragOn {
										return
									}
									available := treeTableResizeLimit(header.Bounds().W, columns, colIdx, layout.Peek(), options.Selectable)
									headless.SetColumnWidth(layout, tracks[colIdx], min(available, startW+ev.Window.X-dragX))
								case ui.PointerRelease, ui.PointerCancel:
									if dragOn {
										dragOn = false
										panel.SetChanged()
									}
								}
							})
						}
					})
				})
			})

			// Body list
			list = ui.List(rowsMemo, func(line treeTableLine[Item, Key]) treeTableRowKey[Key] {
				return treeTableRowKey[Key]{line.key, line.kind}
			}, func(line treeTableLine[Item, Key], row ui.ListRow) {
				rowEl := row.Element().Role(ui.RoleRow)
				rowKey := branchKey{key: line.key, ok: true}
				if options.RowLabel != nil && line.kind == treeTableRowLine {
					rowEl.Label(options.RowLabel(line.item))
				}
				rowEl.BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.MinWidth(0), inputMotion).
					Style(s.Dynamic(func() s.Attr {
						t := tokens()
						isSel := options.Selectable && line.kind == treeTableRowLine && selected.Has(line.key)
						isFoc := focusKey.Get() == rowKey && line.kind == treeTableRowLine
						bg := t.Surface
						hoverBg := t.SurfaceMuted
						if isSel {
							bg = t.AccentSubtle
							hoverBg = t.AccentSubtle.MixOklab(t.Foreground, .04)
						} else if isFoc {
							bg = t.SurfaceMuted
						}
						return s.Of(s.Background(bg), s.TextColor(t.Foreground), s.Hover(s.Background(hoverBg)))
					}))

				if line.kind == treeTableRowLine {
					rowEl.OnHover(func(in bool) {
						if in {
							hoverKey.Set(rowKey)
						} else if hoverKey.Peek() == rowKey {
							hoverKey.Set(branchKey{})
						}
					})
					rowEl.OnClick(func() {
						focusKey.Set(rowKey)
						list.Focus()
						if model.Peek().expandable(line.key) {
							expanded.Toggle(line.key)
						} else if options.OnActivate != nil {
							options.OnActivate(line.item)
						}
					})
				}

				// Checkbox cell
				if options.Selectable {
					checkCell := ui.Row().Role(ui.RoleCell).Style(s.Width(treeTableCheckColWidth), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(0, 0, 0, 6), s.NoShrink(true))
					if line.kind == treeTableRowLine {
						checkCell.Children(func() {
							headless.Button(func() string {
								if options.RowLabel != nil {
									return "Select " + options.RowLabel(line.item)
								}
								return "Select row"
							}()).Group().
								BaseStyle(s.Size(32), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
								OnClick(func() {
									focusKey.Set(rowKey)
									toggleSelect(line.key)
								}).
								Children(func() {
									checkMark(
										func() bool { return selected.Has(line.key) || isMixed(line.key) },
										func() bool { return isMixed(line.key) },
										false,
									)
								})
						})
					}
				}

				ctx := TreeTableCell{
					Depth:       line.depth,
					Expanded:    func() bool { return expanded.Has(line.key) },
					HasChildren: func() bool { return model.Get().expandable(line.key) },
					Loading:     func() bool { return model.Get().branches[line.key] == lazyLoading },
					LoadError:   func() bool { return model.Get().branches[line.key] == lazyFailed },
				}
				// Tree + Data cells
				forColumns(func(colIdx int, col TreeTableColumn[Item]) {
					cellBox := ui.Row().Role(ui.RoleCell).
						Style(columnTrackAttr(col, layout), s.Align(s.Center), s.Height(s.Fill))
					if colIdx == 0 {
						cellBox.Style(s.Padding(0, 12, 0, treeTableLeadPad), s.Gap(4))
						if line.depth > 0 {
							activeLevel := -1
							cellBox.Draw(func(p *ui.Painter, r ui.Rect) {
								t := TokensOf(p.Theme())
								drawTreeGuides(p, r, line.depth, treeTableIndent, treeTableLeadPad+treeTableChevronSize/2, activeLevel, t.Border, t.BorderStrong)
							})
							ui.Effect(func() {
								branch := activeBranchKey.Get()
								m := model.Get()
								activeLevel = -1
								if branch.ok {
									cur := line.parentKey
									has := line.hasParent
									for level := line.depth - 1; level >= 0 && has; level-- {
										if cur == branch.key {
											activeLevel = level
											break
										}
										cur, has = m.parent[cur], m.hasParent[cur]
									}
								}
								cellBox.Repaint()
							})
						}
						cellBox.Children(func() {
							switch line.kind {
							case treeTableLoadingLine:
								ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(0, 0, 0, float32(line.depth)*treeTableIndent+treeTableChevronSize+4)).Children(func() {
									ui.Icon(lucide.LoaderCircle()).BaseStyle(s.Size(15), s.NoShrink(true)).
										Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
									ui.Text("Loading…").BaseStyle(s.FontSize(TypeScale.SM)).
										Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
								})
							case treeTableErrorLine:
								ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(0, 0, 0, float32(line.depth)*treeTableIndent+treeTableChevronSize+4)).Children(func() {
									ui.Text("Couldn't load").BaseStyle(s.FontSize(TypeScale.SM)).
										Style(s.TextColor(func() s.Color { return tokens().Danger }))
									headless.Button("Retry").
										BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(5), s.Height(26), s.Padding(0, 10), s.Radius(Radii.Pill), s.Cursor(s.CursorPointer)).
										Style(s.Dynamic(func() s.Attr {
											t := tokens()
											return s.Of(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground), s.Hover(s.Background(t.Border)))
										})).
										OnClick(func() { retry(line.key) }).
										Children(func() {
											ui.Icon(lucide.RotateCw()).BaseStyle(s.Size(13), s.NoShrink(true))
											ui.Text("Retry").BaseStyle(s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight))
										})
								})
							default:
								// Group indent + chevron/leaf inside a Gap(0) box so depth >= 1 arrows align with guides.
								ui.Box().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true)).Children(func() {
									if line.depth > 0 {
										ui.Box().BaseStyle(s.Width(float32(line.depth)*treeTableIndent), s.NoShrink(true))
									}
									ui.Show(ctx.HasChildren, func() {
										headless.Button("Toggle expand").
											BaseStyle(s.Size(treeTableChevronSize), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer), inputMotion).
											Style(s.Dynamic(func() s.Attr {
												t := tokens()
												return s.Of(s.Background(s.Transparent), s.Hover(s.Background(t.SurfaceMuted)))
											})).
											OnClick(func() {
												focusKey.Set(rowKey)
												expanded.Toggle(line.key)
											}).
											Children(func() {
												rotatingIcon(lucide.ChevronRight, 15, ctx.Expanded, 90, tokens)
											})
									}, func() {
										ui.Box().BaseStyle(s.Width(treeTableChevronSize), s.Height(treeTableChevronSize), s.NoShrink(true))
									})
								})
								ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(8), s.Overflow(s.Clip)).Children(func() {
									cell(line.item, 0, ctx)
								})
							}
						})
					} else {
						cellBox.Style(s.Padding(0, 12), s.Justify(col.Align))
						if col.Align == s.End {
							cellBox.Style(s.FontFeatures("tnum"))
						}
						cellBox.Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
						if line.kind == treeTableRowLine {
							cellBox.Children(func() {
								ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(col.Align), s.Gap(4), s.Overflow(s.Clip)).Children(func() {
									cell(line.item, colIdx, ctx)
								})
							})
						}
					}
				})
			})

			list.SelectionColor(s.Transparent).
				SelectionTextColor(s.Palette.Text).
				MoveAnimation(defaults.Spring.Smooth).
				RowHeight(rowHeight).
				Style(s.Grow(1), s.MinHeight(0)).
				Role(ui.RoleTreeGrid).
				Focusable().
				Dividers(s.Rule{Width: 1, Color: s.LightDark(light.BorderSubtle, dark.BorderSubtle)})

			setSubtreeExpanded := func(m *treeTableModel[Item, Key], root Key, open bool) {
				stack := []Key{root}
				for len(stack) > 0 {
					i := len(stack) - 1
					node := stack[i]
					stack = stack[:i]
					if m.expandable(node) {
						expanded.Set(node, open)
					}
					stack = append(stack, m.children[node]...)
				}
			}

			list.OnKey(func(k ui.KeyEvent) bool {
				if !ui.Untrack(list.Focused) {
					return false
				}
				m := model.Peek()
				rowIndices := m.rowLines
				if len(rowIndices) == 0 {
					return false
				}
				curIdx, posInRows := -1, -1
				if focus := focusKey.Peek(); focus.ok {
					if pos, ok := m.rowByKey[focus.key]; ok {
						posInRows = pos
						curIdx = rowIndices[pos]
					}
				}
				moveToRow := func(rowPos int) bool {
					if rowPos < 0 {
						rowPos = 0
					}
					if rowPos >= len(rowIndices) {
						rowPos = len(rowIndices) - 1
					}
					target := m.lines[rowIndices[rowPos]]
					focusKey.Set(branchKey{key: target.key, ok: true})
					list.ScrollTo(rowIndices[rowPos], 0)
					return true
				}
				pageStep := func() int {
					if h := list.Bounds().H; h > rowHeight {
						return max(1, int(h/rowHeight))
					}
					return 8
				}
				if k.Mods == 0 {
					switch k.Key {
					case ui.KeyDown:
						if posInRows < 0 {
							return moveToRow(0)
						}
						return moveToRow(posInRows + 1)
					case ui.KeyUp:
						if posInRows < 0 {
							return moveToRow(len(rowIndices) - 1)
						}
						return moveToRow(posInRows - 1)
					case ui.KeyPageDown:
						if posInRows < 0 {
							return moveToRow(0)
						}
						return moveToRow(posInRows + pageStep())
					case ui.KeyPageUp:
						if posInRows < 0 {
							return moveToRow(len(rowIndices) - 1)
						}
						return moveToRow(posInRows - pageStep())
					case ui.KeyHome:
						return moveToRow(0)
					case ui.KeyEnd:
						return moveToRow(len(rowIndices) - 1)
					case ui.KeyRight:
						if curIdx < 0 {
							return moveToRow(0)
						}
						ln := m.lines[curIdx]
						if m.expandable(ln.key) && !expanded.PeekHas(ln.key) {
							expanded.Set(ln.key, true)
							return true
						}
						if curIdx+1 < len(m.lines) && m.lines[curIdx+1].kind == treeTableRowLine && m.lines[curIdx+1].depth > ln.depth {
							focusKey.Set(branchKey{key: m.lines[curIdx+1].key, ok: true})
							list.ScrollTo(curIdx+1, 0)
							return true
						}
						return false
					case ui.KeyLeft:
						if curIdx < 0 {
							return false
						}
						ln := m.lines[curIdx]
						if m.expandable(ln.key) && expanded.PeekHas(ln.key) {
							expanded.Set(ln.key, false)
							return true
						}
						if ln.hasParent {
							focusKey.Set(branchKey{key: ln.parentKey, ok: true})
							if pIdx, ok := m.rowByKey[ln.parentKey]; ok {
								list.ScrollTo(m.rowLines[pIdx], 0)
							}
							return true
						}
						return false
					case ui.KeySpace:
						if !options.Selectable || curIdx < 0 {
							return false
						}
						toggleSelect(m.lines[curIdx].key)
						return true
					case ui.KeyEnter:
						if curIdx < 0 {
							return false
						}
						ln := m.lines[curIdx]
						if m.expandable(ln.key) {
							expanded.Toggle(ln.key)
						} else if options.OnActivate != nil {
							options.OnActivate(ln.item)
						}
						return true
					}
				}
				if k.Mods == ui.Shift || k.Mods == ui.Alt {
					switch k.Key {
					case ui.KeyRight:
						if curIdx < 0 {
							return false
						}
						ln := m.lines[curIdx]
						if !m.expandable(ln.key) {
							return false
						}
						setSubtreeExpanded(m, ln.key, true)
						return true
					case ui.KeyLeft:
						if curIdx < 0 {
							return false
						}
						ln := m.lines[curIdx]
						target := ln.key
						if !(m.expandable(target) && expanded.PeekHas(target)) {
							if !ln.hasParent {
								return false
							}
							target = ln.parentKey
							focusKey.Set(branchKey{key: target, ok: true})
						}
						setSubtreeExpanded(m, target, false)
						return true
					}
				}
				if k.Mods == ui.Cmd {
					switch k.Key {
					case ui.KeyHome:
						return moveToRow(0)
					case ui.KeyEnd:
						return moveToRow(len(rowIndices) - 1)
					case ui.KeyC:
						if options.CopyText == nil {
							return false
						}
						var matrix [][]string
						for _, idx := range rowIndices {
							ln := m.lines[idx]
							include := false
							if options.Selectable && selected.PeekLen() > 0 {
								include = selected.PeekHas(ln.key)
							} else if idx == curIdx {
								include = true
							}
							if !include {
								continue
							}
							rowVals := make([]string, len(columns))
							for pos, idx := range order.Peek() {
								rowVals[pos] = options.CopyText(ln.item, columns[idx].id())
							}
							matrix = append(matrix, rowVals)
						}
						if len(matrix) == 0 {
							return false
						}
						if ctx := ui.Current(); ctx != nil {
							ctx.Clipboard().SetText(headless.FormatTSV(matrix))
						}
						return true
					}
				}
				if options.Selectable && (k.Mods == ui.Cmd || k.Mods == ui.Ctrl) && k.Key == ui.KeyA {
					toggleAll()
					return true
				}
				return false
			})

			if options.Empty != nil {
				collectionEmpty(panel, list, rowsMemo, options.Empty)
			}
			// Bottom padding matching uiarc's .grid { padding-bottom: 6px; }
			ui.Box().BaseStyle(s.Height(6), s.NoShrink(true))
		})

		if options.Footer != nil {
			options.Footer()
		} else if options.ShowFooter || options.Summary != nil || options.OnReset != nil {
			ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Padding(2, 4), s.Gap(10)).Children(func() {
				ui.Text(func() string {
					if options.Summary != nil {
						return options.Summary(selected.Keys())
					}
					if n := selected.Len(); n > 0 {
						return fmt.Sprintf("%d selected", n)
					}
					return "No rows selected"
				}).BaseStyle(s.FontSize(TypeScale.SM), s.FontFeatures("tnum")).
					Style(s.TextColor(func() s.Color {
						t := tokens()
						if selected.Len() > 0 {
							return t.Foreground
						}
						return t.TextMuted
					}))
				ui.Spacer()
				Button("Clear", ButtonOptions{
					Variant: Ghost,
					Size:    Small,
					Override: Override{
						Leading: func() { ui.Icon(lucide.X()).BaseStyle(s.Size(14)) },
						Style:   []s.Attr{s.MinHeight(32), s.Padding(0, 10), s.Radius(12)},
					},
				}).OnClick(func() { selected.Clear() })
				Button("Reset", ButtonOptions{
					Variant: Secondary,
					Size:    Small,
					Override: Override{
						Leading: func() { ui.Icon(lucide.RotateCcw()).BaseStyle(s.Size(14)) },
						Style:   []s.Attr{s.MinHeight(32), s.Padding(0, 12), s.Radius(12)},
					},
				}).OnClick(func() {
					if options.OnReset != nil {
						options.OnReset()
						return
					}
					selected.Clear()
					sortOrder.Set(ui.SortOrder{})
				})
			})
		}
	})

	return &TreeTableElement[Item, Key]{
		Element:  rootCol,
		Rows:     list,
		Expanded: expanded,
		Selected: selected,
		Sort:     sortOrder,
		Layout:   layout,
	}
}
