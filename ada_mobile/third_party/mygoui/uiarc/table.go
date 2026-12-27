package uiarc

import (
	"slices"

	"github.com/Cyenoch/mygoui/headless"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type TableOptions struct {
	Label                        string
	Style, RowStyle, HeaderStyle []style.Attr
	RowHeight                    float32
	Empty                        func()
	Borderless                   bool
}

const defaultTableRowHeight float32 = 48

var (
	tableFace = style.Of(style.Overflow(style.Clip), style.MinHeight(0), style.Radius(Radii.Control))
	tableRow  = style.Of(inputMotion, accentRowColors)
)

// TableRows filters before sorting without mutating items. With no predicate
// and no sort column the result shares the input slice. Treat it as read-only.
func TableRows[Item any](items []Item, match func(Item) bool, order ui.SortOrder, compare func(column string, left, right Item) int) []Item {
	rows := items
	if match != nil {
		rows = nil
		for _, item := range items {
			if match(item) {
				rows = append(rows, item)
			}
		}
	} else if order.Column != "" {
		rows = slices.Clone(items)
	}
	if order.Column != "" {
		slices.SortStableFunc(rows, func(left, right Item) int {
			if order.Descending {
				left, right = right, left
			}
			return compare(order.Column, left, right)
		})
	}
	return rows
}

// DataTable returns MyGo's table for Sort, Select, CellSelect and TypeToEdit,
// styled to match uiarc's bordered container, subtle row dividers, gentle
// hover wash, and restrained selection tint without vertical column rules.
func DataTable[Item any, Key comparable, Items ui.ListValue[Item]](items Items, key func(Item) Key, columns []ui.TableColumn, cell func(Item, int), options TableOptions) *ui.TableElement[Item, Key] {
	rows, empty := tableSource[Item, Key](items, options.Empty)
	table := ui.Table(rows, key, columns, tableCell(columns, cell))
	empty(table)
	styleDataTable(table, columns, options, nil)
	return table
}

// The empty state and the native table must observe the same row snapshot.
func tableSource[Item any, Key comparable, Items ui.ListValue[Item]](items Items, render func()) (func() []Item, func(*ui.TableElement[Item, Key])) {
	read := headless.ListReader[Item](items)
	if render != nil {
		if _, static := any(items).([]Item); !static {
			rows := ui.NewMemoFunc(read, nil)
			return rows.Get, func(table *ui.TableElement[Item, Key]) {
				collectionEmpty(table.Element, table.Rows, rows, render)
			}
		}
	}
	return read, func(table *ui.TableElement[Item, Key]) {
		if render != nil && len(read()) == 0 {
			table.Rows.Hidden(true)
			table.Children(render)
		}
	}
}

func tableCell[Item any](columns []ui.TableColumn, cell func(Item, int)) func(Item, int) {
	return func(item Item, col int) {
		var align style.Alignment
		if col >= 0 && col < len(columns) {
			align = columns[col].Align
		}
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Justify(align), style.Gap(4), style.Overflow(style.Clip)).
			Children(func() { cell(item, col) })
	}
}

// DataGrid returns a uiarc-styled headless.DataGrid with 2D cell selection,
// sortable headers, resizable and reorderable columns, keyboard navigation,
// inline editing, and TSV copy/cut/paste.
func DataGrid[Item any, Key comparable, Items ui.ListValue[Item]](
	items Items,
	key func(Item) Key,
	columns []ui.TableColumn,
	cell func(Item, int),
	options TableOptions,
	gridOpts ...headless.DataGridOptions[Item, Key],
) *headless.DataGridParts[Item, Key] {
	var opt headless.DataGridOptions[Item, Key]
	if len(gridOpts) > 0 {
		opt = gridOpts[0]
	}
	if opt.Label != "" {
		options.Label = opt.Label
	}
	if opt.RowHeight > 0 {
		options.RowHeight = opt.RowHeight
	}
	header := opt.HeaderCell
	opt.Label, opt.RowHeight, opt.HeaderCell = "", 0, nil
	rows, empty := tableSource[Item, Key](items, options.Empty)
	grid := headless.DataGrid(rows, key, columns, tableCell(columns, cell), opt)
	empty(grid.Table)
	styleDataTable(grid.Table, columns, options, header)
	return grid
}

func styleDataTable[Item any, Key comparable](table *ui.TableElement[Item, Key], columns []ui.TableColumn, options TableOptions, headerCell func(ui.Element, int)) {
	tokens := CurrentTokens()
	table.Element.Style(tableFace, collectionContainerStyle(tokens, options.Borderless))
	namedControl(table.Element, options.Label, options.Style)

	table.Rows.SelectionColor(style.Palette.Accent.Alpha(.08)).
		SelectionTextColor(style.Palette.Text).
		MoveAnimation(defaults.Spring.Smooth).
		RowStyle(style.Of(tableRow, style.Of(options.RowStyle...))).
		Dividers(style.Rule{Width: 1, Color: style.LightDark(light.BorderSubtle, dark.BorderSubtle)})

	rowHeight := options.RowHeight
	if rowHeight <= 0 {
		rowHeight = defaultTableRowHeight
	}
	table.RowHeight(rowHeight)

	table.HeaderCell(func(header ui.Element, column int) {
		if headerCell != nil {
			headerCell(header, column)
		}
		interactive := column >= 0 && column < len(columns) && (columns[column].Sortable || columns[column].RowHeader)
		header.Style(inputMotion, style.Dynamic(func() style.Attr {
			t := tokens()
			base := style.Of(style.Background(t.Surface), style.TextColor(t.TextMuted))
			if interactive {
				base = style.Of(base, style.Hover(style.Background(t.SurfaceHover), style.TextColor(t.Foreground)))
			}
			return base
		})).Style(options.HeaderStyle...)
		if len(options.HeaderStyle) == 0 {
			// Mask MyGo's native vertical column resize tick "|" while keeping the drag hitbox intact.
			header.DrawOver(func(p *ui.Painter, r ui.Rect) {
				t := TokensOf(p.Theme())
				fill := t.Surface
				if interactive && p.Hovered() {
					fill = t.SurfaceHover
				}
				x := r.X + r.W - 2
				p.Fill(ui.Rect{X: x, Y: r.Y + 1, W: 2, H: max(r.H-2, 0)}, fill, 0)
			})
		}
	})
}
