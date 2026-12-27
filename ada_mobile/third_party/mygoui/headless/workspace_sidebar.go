package headless

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// SidebarRegion orders fixed rows independently of the body's scroll offset.
type SidebarRegion int

const (
	SidebarHeader SidebarRegion = -1
	SidebarBody   SidebarRegion = 0
	SidebarFooter SidebarRegion = 1
)

type SidebarItemOptions struct {
	Region   SidebarRegion
	Disabled func() bool
}

type sidebarItemEntry struct {
	region   SidebarRegion
	id       string
	label    string
	el       ui.Element
	disabled func() bool
}

type SidebarParts struct {
	Root     ui.Element
	selected *ui.Signal[string]
	sel      *ui.Selector[string]
	items    []*sidebarItemEntry
	typed    string
	typedAt  time.Time
}

func (s *SidebarParts) registerItem(entry *sidebarItemEntry) func() {
	s.items = append(s.items, entry)
	return func() {
		if idx := slices.Index(s.items, entry); idx >= 0 {
			s.items = slices.Delete(s.items, idx, idx+1)
		}
	}
}

func (s *SidebarParts) enabledItems() []*sidebarItemEntry {
	out := make([]*sidebarItemEntry, 0, len(s.items))
	for _, item := range s.items {
		if item.disabled != nil && item.disabled() {
			continue
		}
		if !item.el.Valid() {
			continue
		}
		b := item.el.Bounds()
		if b.W <= 0 || b.H <= 0 {
			continue
		}
		out = append(out, item)
	}
	slices.SortStableFunc(out, func(a, b *sidebarItemEntry) int {
		if a.region != b.region {
			return cmp.Compare(a.region, b.region)
		}
		return cmp.Compare(a.el.LayoutBounds().Y, b.el.LayoutBounds().Y)
	})
	return out
}

func keyRune(k ui.Key) rune {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return 'a' + rune(k-ui.KeyA)
	case k >= ui.Key0 && k <= ui.Key9:
		return '0' + rune(k-ui.Key0)
	default:
		return 0
	}
}

func (s *SidebarParts) handleKey(k ui.KeyEvent) bool {
	if k.Mods&^ui.Shift != 0 {
		return false
	}
	items := s.enabledItems()
	if len(items) == 0 {
		return false
	}
	cur := s.selected.Peek()
	at := -1
	for i, item := range items {
		if item.id == cur {
			at = i
			break
		}
	}
	to := -1
	switch k.Key {
	case ui.KeyDown:
		to = min(at+1, len(items)-1)
	case ui.KeyUp:
		to = max(at-1, 0)
	case ui.KeyHome:
		to = 0
	case ui.KeyEnd:
		to = len(items) - 1
	default:
		ch := keyRune(k.Key)
		if ch == 0 {
			return false
		}
		now := ui.Current().Now()
		if now.Sub(s.typedAt) > time.Second {
			s.typed = ""
		}
		s.typed += string(ch)
		s.typedAt = now
		typed, start := s.typed, at
		if strings.Count(typed, typed[:1]) == len(typed) {
			typed = typed[:1]
		} else {
			start = at - 1
		}
		for d := 1; d <= len(items); d++ {
			j := (start + d + len(items)) % len(items)
			if strings.HasPrefix(strings.ToLower(items[j].label), typed) {
				to = j
				break
			}
		}
	}
	if to >= 0 && to < len(items) {
		s.selected.Set(items[to].id)
		items[to].el.ScrollIntoView(ui.ScrollIntoViewOptions{})
		return true
	}
	return false
}

// Sidebar creates one keyboard selection scope. Capture the parts in
// dynamic sections so that items always belong to the correct tree.
func Sidebar(selected *ui.Signal[string], label string) *SidebarParts {
	if selected == nil {
		selected = ui.NewSignal("")
	}
	s := &SidebarParts{Root: ui.Column().Role(ui.RoleTree).Focusable(), selected: selected, sel: ui.NewSelector[string](selected)}
	if label != "" {
		s.Root.Label(label)
	}
	s.Root.OnKey(s.handleKey)
	return s
}

// RightToLeft resolves the tree's local direction even in a style binding.
func (s *SidebarParts) RightToLeft() bool { return workspaceRTL(s.Root) }

// Selected tracks only changes to this item's selection.
func (s *SidebarParts) Selected(id string) bool { return s.sel.Is(id) }

// Item registers a tree row for the lifetime of its view.
func (s *SidebarParts) Item(id, label string, options SidebarItemOptions) ui.Element {
	disabled := options.Disabled
	el := ui.Row().Role(ui.RoleTreeItem).Checked(func() bool { return s.Selected(id) })
	ui.OnCleanup(s.registerItem(&sidebarItemEntry{region: options.Region, id: id, label: label, el: el, disabled: disabled}))
	if disabled != nil {
		el.Disabled(disabled)
	}
	return el.OnClick(func() {
		if disabled == nil || !disabled() {
			s.selected.Set(id)
			s.Root.Focus()
		}
	})
}

// SidebarSection creates a tree heading with an optional disclosure.
func SidebarSection(title string, open *ui.Signal[bool]) ui.Element {
	head := ui.Row().Role(ui.RoleTreeItem).Label(title)
	if open == nil {
		return head
	}
	head.Focusable().Expanded(open)
	head.OnClick(func() { open.Set(!open.Peek()) })
	head.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods == 0 && (k.Key == ui.KeyEnter || k.Key == ui.KeySpace) {
			open.Set(!open.Peek())
			return true
		}
		return false
	})
	return head
}
