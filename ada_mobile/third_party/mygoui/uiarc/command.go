package uiarc

import (
	"math"
	"runtime"
	"sync"
	"weak"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

type CommandGroup struct {
	Label string
	Items []command.Item
}

var commandGroupRegistry struct {
	mu      sync.RWMutex
	byFirst map[weak.Pointer[command.Item]]commandGroupMeta
}

type commandGroupMeta struct {
	length int
	groups []string
}

// GroupCommands preserves catalog order, keeps item details clean, and records
// group structure for CommandPalette section headings while making groups searchable.
func GroupCommands(groups ...CommandGroup) []command.Item {
	count := 0
	for _, group := range groups {
		count += len(group.Items)
	}
	items := make([]command.Item, 0, count)
	groupLabels := make([]string, 0, count)
	for _, group := range groups {
		for _, item := range group.Items {
			if group.Label != "" {
				if item.Keywords != "" {
					item.Keywords = group.Label + " " + item.Keywords
				} else {
					item.Keywords = group.Label
				}
			}
			items = append(items, item)
			groupLabels = append(groupLabels, group.Label)
		}
	}
	if len(items) > 0 {
		wp := weak.Make(&items[0])
		commandGroupRegistry.mu.Lock()
		if commandGroupRegistry.byFirst == nil {
			commandGroupRegistry.byFirst = make(map[weak.Pointer[command.Item]]commandGroupMeta)
		}
		commandGroupRegistry.byFirst[wp] = commandGroupMeta{length: len(items), groups: groupLabels}
		commandGroupRegistry.mu.Unlock()
		runtime.AddCleanup(&items[0], func(k weak.Pointer[command.Item]) {
			commandGroupRegistry.mu.Lock()
			delete(commandGroupRegistry.byFirst, k)
			commandGroupRegistry.mu.Unlock()
		}, wp)
	}
	return items
}

func lookupCommandGroups(items []command.Item) []string {
	if len(items) == 0 {
		return nil
	}
	wp := weak.Make(&items[0])
	commandGroupRegistry.mu.RLock()
	meta, ok := commandGroupRegistry.byFirst[wp]
	commandGroupRegistry.mu.RUnlock()
	if !ok || meta.length != len(items) {
		return nil
	}
	return meta.groups
}

var (
	palettePanelFace = style.Of(
		overlayMotion,
		style.MaxWidth(style.Percent(100)), style.MaxHeight(style.Percent(100)),
		style.Radius(20), style.BorderWidth(1), style.Padding(0), style.Gap(0),
		style.Overflow(style.Clip),
		style.Enter(style.Scale(.97), style.Y(6), style.Opacity(0)),
		style.Exit(style.Scale(.98), style.Y(4), style.Opacity(0)),
	)
	paletteSearchBarFace = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Center),
		style.Width(style.Fill), style.MinHeight(54), style.Padding(8, 14), style.Gap(10),
		style.BorderWidth(0, 0, 1, 0), style.NoShrink(true),
	)
	paletteInputFace = style.Of(
		style.Grow(1), style.MinWidth(0), style.Padding(0), style.BorderWidth(0),
		style.Background(style.Transparent), style.Cursor(style.CursorText),
		style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.BodyWeight),
	)
	paletteEscFace = style.Of(
		buttonStyle,
		style.MinWidth(28), style.Height(24), style.MinHeight(24), style.Padding(0, 7),
		style.Radius(7), style.BorderWidth(1),
		style.FontSize(TypeScale.XS), style.FontWeight(TypeScale.LabelWeight),
	)
	paletteRowFace = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Center),
		style.MinHeight(38), style.Padding(0, 10), style.Gap(10), style.Radius(8),
	)
	paletteGroupFace = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Center),
		style.MinHeight(30), style.Padding(8, 10, 4, 10), style.Radius(0),
	)
	paletteKbdFace = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.Center),
		style.MinWidth(20), style.Height(20), style.Padding(0, 5), style.Radius(5),
		style.BorderWidth(1), style.NoShrink(true),
		style.FontSize(11), style.FontWeight(TypeScale.LabelWeight),
	)
)

// CommandPalette binds Cmd/Ctrl+K for the component's lifetime and renders a uiarc-styled
// modal command palette with real group headers, frameless search header, and neutral selection.
func CommandPalette[Items ui.ListValue[command.Item]](state *command.State, items Items, choose func(string)) {
	readItems := readListValue[command.Item](items)
	ui.Shortcut(ui.Cmd, ui.KeyK, func() { state.Open.Set(true) })

	headless.CommandPaletteItems(state, readItems, lookupCommandGroups, choose, commandView(state))
}

func commandView(state *command.State) headless.CommandPaletteView {
	tokens := CurrentTokens()
	title := commandTitles(state.Query, tokens)
	return headless.CommandPaletteView{
		Panel: func(backdrop, panel ui.Element) {
			backdrop.Style(dialogBackdrop)
			panel.Style(palettePanelFace, style.Dynamic(func() style.Attr { return overlaySurfaceColors(tokens()) }))
		},
		Search: func(searchBar ui.Element, field func() *ui.TextInputElement) {
			searchBar.BaseStyle(paletteSearchBarFace).
				Style(style.Dynamic(func() style.Attr {
					t := tokens()
					return style.Of(style.Background(t.SurfaceRaised), style.BorderColor(t.BorderSubtle))
				}))
			ui.Icon(lucide.Search()).BaseStyle(style.Size(18), style.NoShrink(true)).
				Style(style.TextColor(func() style.Color {
					t := tokens()
					if state.Query.Get() != "" {
						return t.Foreground
					}
					return t.TextMuted
				})).AccessHidden(true)

			input := field()
			input.BaseStyle(paletteInputFace).
				Style(style.Dynamic(func() style.Attr {
					t := tokens()
					return style.Of(style.TextColor(t.Foreground), style.PlaceholderColor(t.TextMuted))
				}))
			ui.Show(func() bool { return state.Query.Get() != "" }, func() {
				headless.Button("Clear search").KeepFocus().
					BaseStyle(shellIconButtonFace, style.Size(24), style.HitSlop(4), style.Radius(7)).
					Style(style.Dynamic(func() style.Attr { return shellIconColors(tokens()) })).
					OnClick(func() { input.ReplaceText(0, math.MaxInt, "") }).
					Children(func() { ui.Icon(lucide.X()).BaseStyle(style.Size(14)) })
			})

			headless.Button("Close").KeepFocus().TabStop(false).
				BaseStyle(paletteEscFace).
				Style(style.Dynamic(func() style.Attr {
					t := tokens()
					return style.Of(
						style.Background(style.Transparent), style.BorderColor(t.BorderSubtle), style.TextColor(t.TextMuted),
						style.Hover(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground)),
					)
				})).
				OnClick(func() { state.Open.Set(false) }).
				Children(func() { ui.Text("ESC") })
		},
		Heading: func(group string, row ui.ListRow) {
			row.Element().Style(paletteGroupFace).
				Style(style.Background(func() style.Color { return tokens().SurfaceRaised }))
			ui.Text(group).BaseStyle(
				style.FontSize(TypeScale.XS), style.FontWeight(TypeScale.LabelWeight), style.SingleLine(true),
			).Style(style.TextColor(func() style.Color { return tokens().TextMuted })).Role(ui.RoleHeading).Level(3)
		},
		Row: func(it command.Item, row ui.ListRow) {
			ui.Icon(lucide.Command()).BaseStyle(style.Size(15), style.NoShrink(true)).
				Style(style.TextColor(func() style.Color {
					t := tokens()
					if row.Selected() {
						return t.Foreground
					}
					return t.TextMuted
				})).AccessHidden(true)

			ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Grow(1), style.MinWidth(0), style.Align(style.Baseline), style.Gap(8)).Children(func() {
				title(it.Title).BaseStyle(
					style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.BodyWeight), style.SingleLine(true),
				).Style(style.TextColor(func() style.Color { return tokens().Foreground }))
				if it.Detail != "" {
					ui.Text(it.Detail).BaseStyle(
						style.FontSize(TypeScale.XS), style.SingleLine(true), style.MinWidth(0),
					).Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
				}
			})

			if it.Shortcut.Key != ui.KeyUnknown {
				ui.Row().BaseStyle(paletteKbdFace).
					Style(style.Dynamic(func() style.Attr {
						t := tokens()
						return style.Of(style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.TextMuted))
					})).
					Children(func() {
						ui.Text(it.Shortcut.String()).BaseStyle(style.FontSize(11), style.FontWeight(TypeScale.LabelWeight), style.NoWrap(true))
					})
			}
		},
		List: func(list *ui.ListElement[headless.CommandEntry, string]) {
			// Apply selection color before RowStyle: SelectionColor re-applies internal rowStyle in mygo.
			list.SelectionColor(neutralRowHoverBg).SelectionTextColor(style.Palette.Text)
			list.RowStyle(paletteRowFace)
			list.EstimatedRowHeight(38)
			list.Style(style.Padding(0, 8, 6, 8), style.BorderWidth(0), style.Background(style.Transparent))
		},
		Empty: func(emptyText string) {
			ui.Column().BaseStyle(
				style.Width(style.Fill), style.Padding(28, 16),
				style.Align(style.Center), style.Justify(style.Center), style.Gap(6),
			).Role(ui.RoleStatus).Children(func() {
				ui.Icon(lucide.Search()).BaseStyle(style.Size(20)).Style(style.TextColor(func() style.Color { return tokens().TextMuted })).AccessHidden(true)
				ui.Text(emptyText).BaseStyle(style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight)).
					Style(style.TextColor(func() style.Color { return tokens().Foreground }))
				ui.Text("Try a different search or clear the query.").BaseStyle(style.FontSize(TypeScale.XS)).
					Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
			})
		},
	}
}
