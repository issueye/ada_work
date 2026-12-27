package headless

import (
	"strconv"

	"github.com/Cyenoch/mygostack/action"
	"github.com/Cyenoch/mygostack/fuzzy"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

// CommandEntry is a virtual list row. Group is nonempty only for headings.
type CommandEntry struct {
	key   string
	Group string
	Item  command.Item
}

// CommandPaletteView customizes the dialog without taking over focus or selection.
// Search builds the search bar around a single call to field.
type CommandPaletteView struct {
	Panel   func(backdrop, panel ui.Element)
	Search  func(bar ui.Element, field func() *ui.TextInputElement)
	Row     func(command.Item, ui.ListRow)
	Heading func(string, ui.ListRow)
	List    func(*ui.ListElement[CommandEntry, string])
	Empty   func(string)
}

// CommandPalette searches the active registry. The host owns the opener.
// Pass its ID as toggle to exclude it and handle its shortcuts while open.
func CommandPalette(state *command.State, r *action.Registry, toggle action.ID, view CommandPaletteView) {
	catalog := commandCatalog{items: r.CommandItems().Get, registry: r, toggle: toggle}
	catalog.mount(state, r.PaletteChoose(), view)
}

// CommandPaletteItems shows a caller-owned catalog. Optional groups returns
// one heading per item in the original order, or nil for an ungrouped list.
func CommandPaletteItems(state *command.State, items func() []command.Item, groups func([]command.Item) []string, choose func(string), view CommandPaletteView) {
	catalog := commandCatalog{items: items, groups: groups}
	catalog.mount(state, choose, view)
}

type commandCatalog struct {
	items    func() []command.Item
	groups   func([]command.Item) []string
	registry *action.Registry
	toggle   action.ID
	matcher  *fuzzy.Matcher
	matches  []fuzzy.FieldMatch
}

func (c commandCatalog) mount(state *command.State, choose func(string), view CommandPaletteView) {
	c.matcher = fuzzy.NewMatcher()
	ui.Watch(state.Open.Get, func(open, _ bool) {
		if !open {
			state.Query.Set("")
		}
	})

	Dialog(state.Open).Portal(func(backdrop, panel ui.Element) {
		label := state.Label
		if label == "" {
			label = "Command palette"
		}
		placeholder := state.Placeholder
		if placeholder == "" {
			placeholder = "Search commands"
		}
		emptyText := state.EmptyText
		if emptyText == "" {
			emptyText = "No results"
		}
		width := state.Width
		if width <= 0 {
			width = 560
		}
		height := state.Height
		if height <= 0 {
			height = 320
		}

		panel.Label(label).BaseStyle(style.Width(width), style.MaxWidth(style.Percent(100)), style.MaxHeight(style.Percent(100)))
		if view.Panel != nil {
			view.Panel(backdrop, panel)
		}
		chosen := ui.NewSignal("").OwnedWrite()
		var list *ui.ListElement[CommandEntry, string]
		var previousQuery string
		shownEntries := ui.NewMemoFunc(func() []CommandEntry {
			return c.rank(state.Query.Get())
		}, nil)
		selectAt := func(entries []CommandEntry, index int) {
			if index < 0 {
				chosen.Set("")
				return
			}
			chosen.Set(entries[index].key)
			if list != nil {
				list.ScrollTo(index, 0)
			}
		}
		ui.Effect(func() {
			query := state.Query.Get()
			entries := shownEntries.Get()
			if query != previousQuery || commandIndex(entries, chosen.Peek()) < 0 {
				selectAt(entries, nextCommand(entries, -1, 1))
			}
			previousQuery = query
		})
		pick := func(key string) {
			entries := shownEntries.Peek()
			if index := commandIndex(entries, key); index >= 0 {
				state.Open.Set(false)
				if choose != nil {
					choose(entries[index].Item.ID)
				}
			}
		}
		bar := ui.Row()
		bar.OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			entries := shownEntries.Peek()
			index := commandIndex(entries, chosen.Peek())
			steps := 1
			switch k.Key {
			case ui.KeyUp:
				steps = -1
			case ui.KeyDown:
			case ui.KeyPageUp:
				steps = -8
			case ui.KeyPageDown:
				steps = 8
			case ui.KeyHome:
				index = -1
			case ui.KeyEnd:
				index = len(entries)
				steps = -1
			default:
				return false
			}
			selectAt(entries, nextCommand(entries, index, steps))
			return true
		})
		var input *ui.TextInputElement
		bar.Children(func() {
			field := func() *ui.TextInputElement {
				input = Input(state.Query).Placeholder(placeholder).OnSubmit(func() { pick(chosen.Peek()) })
				input.AutoComplete(ui.AutoCompleteList)
				input.Label(label).Role(ui.RoleComboBox).HasPopup(ui.PopupListBox).Expanded(state.Open).Focus()
				action.UseOverlayInput(c.registry, input, action.OverlayInputOptions{Toggle: c.toggle})
				return input
			}
			if view.Search != nil {
				view.Search(bar, field)
			} else {
				field().Style(style.Grow(1))
			}
		})
		list = ui.List(shownEntries, func(e CommandEntry) string { return e.key }, func(entry CommandEntry, row ui.ListRow) {
			if entry.Group != "" {
				row.Element().FocusRing(false)
				if view.Heading != nil {
					view.Heading(entry.Group, row)
				} else {
					ui.Text(entry.Group).Role(ui.RoleHeading).Level(3)
				}
				return
			}
			it := entry.Item
			row.Element().
				Disabled(it.Disabled).
				OnHover(func(in bool) {
					if in && !it.Disabled {
						chosen.Set(entry.key)
					}
				}).
				OnClick(func() { pick(entry.key) })
			if it.Detail != "" {
				row.Element().Description(it.Detail)
			}
			ui.Effect(func() {
				if row.Selected() {
					input.ActiveDescendant(row.Element())
				}
			})

			if view.Row != nil {
				view.Row(it, row)
			} else {
				ui.Text(it.Title)
			}
		}).Select(chosen).RowLabel(func(e CommandEntry) string {
			if e.Group != "" {
				return e.Group
			}
			return e.Item.Title
		})
		list.Header(func(e CommandEntry) bool { return e.Group != "" })
		list.KeepFocus()
		list.Label(label).Style(style.Height(height), style.MinHeight(0))
		if view.List != nil {
			view.List(list)
		}
		list.Hidden(func() bool { return len(shownEntries.Get()) == 0 })

		input.Controls(list.Element)
		ui.Effect(func() {
			if chosen.Get() == "" {
				input.ActiveDescendant(ui.Element{})
			}
		})

		ui.Show(func() bool { return len(shownEntries.Get()) == 0 }, func() {
			if view.Empty != nil {
				view.Empty(emptyText)
			} else {
				ui.Text(emptyText).Role(ui.RoleStatus)
			}
		})
	})
}

func (c *commandCatalog) rank(query string) []CommandEntry {
	items := c.items()
	var labels []string
	if c.registry != nil {
		labels = make([]string, len(items))
		for i, item := range items {
			labels[i] = c.registry.Category(action.ID(item.ID))
		}
	} else if c.groups != nil {
		labels = c.groups(items)
	}
	pattern := fuzzy.Compile(query, fuzzy.WithCrossFieldTerms(true))
	weights := [...]int{2, 1, 1}
	c.matches = c.matcher.SearchFieldsInto(c.matches, pattern, len(items), len(weights),
		func(field int) int { return weights[field] }, func(i, field int) string {
			switch field {
			case 0:
				return items[i].Title
			case 1:
				return items[i].Keywords
			default:
				if labels != nil {
					return labels[i]
				}
				return ""
			}
		})
	// First appearance in ranked results determines group order.
	var order []string
	groups := make(map[string][]CommandEntry)
	for _, match := range c.matches {
		i := match.Index
		item := items[i]
		if c.toggle != "" && action.ID(item.ID) == c.toggle {
			continue
		}
		group := ""
		if labels != nil {
			group = labels[i]
		}
		if _, seen := groups[group]; !seen {
			order = append(order, group)
		}
		key := "id:" + item.ID
		if item.ID == "" {
			key = "index:" + strconv.Itoa(i)
		}
		groups[group] = append(groups[group], CommandEntry{key: key, Item: item})
	}
	entries := make([]CommandEntry, 0, len(c.matches)+len(order))
	for _, group := range order {
		if group != "" {
			entries = append(entries, CommandEntry{key: "group:" + group, Group: group})
		}
		entries = append(entries, groups[group]...)
	}
	return entries
}

func commandIndex(entries []CommandEntry, key string) int {
	for i, e := range entries {
		if e.key == key && e.Group == "" && !e.Item.Disabled {
			return i
		}
	}
	return -1
}

func nextCommand(entries []CommandEntry, index, steps int) int {
	delta := 1
	if steps < 0 {
		delta = -1
		steps = -steps
	}
	best := -1
	if index >= 0 && index < len(entries) {
		best = index
	}
	for i := index + delta; i >= 0 && i < len(entries); i += delta {
		if entries[i].Group != "" || entries[i].Item.Disabled {
			continue
		}
		best = i
		steps--
		if steps == 0 {
			break
		}
	}
	return best
}
