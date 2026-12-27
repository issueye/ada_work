package uiarc

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type DropdownOptions struct {
	Trigger ButtonOptions
	Menu    ui.PopoverMenuButtonOptions
}

type SplitButtonOptions struct {
	Primary                        bool
	Size                           Size
	ArrowLabel                     string
	Style, ButtonStyle, ArrowStyle []style.Attr
	Menu                           ui.PopoverMenuButtonOptions
}

var (
	menuPanelSurface = style.Of(
		style.Background(style.LightDark(light.SurfaceRaised, dark.SurfaceRaised)),
		style.BorderColor(style.Palette.Border),
		style.TextColor(style.Palette.Text),
		style.Shadow(
			style.BoxShadow{Y: light.Shadows.Floating[0].Y, Blur: light.Shadows.Floating[0].Blur, Color: style.LightDark(light.Shadows.Floating[0].Color, dark.Shadows.Floating[0].Color)},
			style.BoxShadow{Y: light.Shadows.Floating[1].Y, Blur: light.Shadows.Floating[1].Blur, Color: style.LightDark(light.Shadows.Floating[1].Color, dark.Shadows.Floating[1].Color)},
		),
	)
	menuPanelFace = style.Of(
		popupMotion, menuPanelSurface,
		style.Radius(Radii.Control), style.Padding(5), style.BorderWidth(1),
		style.Enter(style.Opacity(0), style.Y(-5), style.Scale(.97)),
		style.Exit(style.Opacity(0), style.Y(-3), style.Scale(.985)),
	)
	menuRowFace = style.Of(
		style.MinHeight(34), style.Padding(0, 11), style.Gap(10),
		style.Radius(Radii.Inner(Radii.Control, 5)),
		style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.BodyWeight),
	)
	menuSeparatorFace = style.Of(
		style.Height(1), style.Margin(4, 0), style.NoShrink(true),
		style.Background(style.LightDark(light.BorderSubtle, dark.BorderSubtle)),
	)

	splitGroupFace = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Stretch), style.AlignSelf(style.Start),
		style.NoShrink(true), style.Radius(Radii.Control), style.BorderWidth(1),
	)
	splitSegmentBase = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.Center),
		style.NoShrink(true), style.Gap(8), style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight),
		ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Colors: true, Pose: true}),
	)
)

func menuThemeMemo(tokens func() Tokens) *ui.Memo[*ui.Theme] {
	return ui.NewMemo(func() *ui.Theme {
		t := tokens()
		th := t.Theme()
		th.Background = t.SurfaceRaised
		th.Surface = t.SurfaceRaised
		th.SurfaceHover = t.SurfaceMuted
		th.SurfacePressed = t.SurfaceMuted
		th.Accent = t.SurfaceMuted
		th.AccentHover = t.SurfaceMuted
		th.AccentPressed = t.SurfaceMuted
		th.AccentText = t.Foreground
		th.Border = t.Border
		th.Text = t.Foreground
		th.TextMuted = t.TextMuted
		th.Danger = t.Danger
		return th
	})
}

func withChevron(override Override, open func() bool, tokens func() Tokens) Override {
	if override.Trailing == nil {
		override.Trailing = func() { rotatingChevron(open, tokens) }
	}
	return override
}

func menuButton(trigger ui.Element, build func(*ui.Menu), options ui.PopoverMenuButtonOptions) ui.Element {
	options.Panel = style.Of(menuPanelFace, options.Panel)
	options.Item = style.Of(menuRowFace, options.Item)
	options.Separator = style.Of(menuSeparatorFace, options.Separator)
	return trigger.PopoverMenuButton(build, options)
}

// DropdownMenu opens an in-window menu. Override.Trailing replaces the chevron.
func DropdownMenu[Label ui.StringValue](label Label, build func(*ui.Menu), options DropdownOptions) ui.Element {
	tokens := CurrentTokens()
	options.Menu.Open = headless.MenuOpen(options.Menu.Open)
	options.Trigger.Override = withChevron(options.Trigger.Override, options.Menu.Open.Get, tokens)
	menuTheme := menuThemeMemo(tokens)
	wrapper := ui.Themed(menuTheme.Get).BaseStyle(style.Background(style.Transparent), style.Padding(0), style.Width(style.Fit))
	wrapper.Children(func() {
		trigger := buildButton(label, options.Trigger, false)
		trigger.Style(style.Width(style.Auto), style.AlignSelf(style.Stretch))
		menuButton(trigger, build, options.Menu)
	})
	return wrapper
}

func contextMenuRowStyle(t Tokens) style.Attr {
	// Match highlight background luminance polarity to t.AccentForeground so MyGo's
	// AccentText (labels, shortcuts, arrows) stays high-contrast without Palette.Accent purple,
	// and omit TextColor so disabled items (reached by focus on Windows via
	// menusReachUnavailable at ui/menu.go:1902) keep TextMuted (>= 3.00:1 Dark, 4.78:1 Light).
	bg := t.Foreground
	if t.Accent == t.SurfaceMuted || isBrightInk(t.AccentForeground) == t.Dark {
		bg = t.SurfaceMuted
	}
	hi := style.Background(bg)
	return style.Of(menuRowFace, style.Focused(hi), style.FocusVisible(hi))
}

// ContextMenu honors MyGo's menu presentation. System menus ignore drawn styles.
func ContextMenu(target ui.Element, build func(*ui.Menu)) ui.Element {
	tokens := CurrentTokens()
	return target.ContextMenu(func(menu *ui.Menu) {
		menu.Style(menuPanelFace).ItemStyle(contextMenuRowStyle(tokens())).SeparatorStyle(menuSeparatorFace)
		build(menu)
	})
}

func splitPrimarySegmentColors(t Tokens, active bool) style.Attr {
	base := style.Of(
		style.Background(t.Foreground), style.TextColor(t.Background),
		style.Hover(style.Background(t.Foreground.Mix(t.Background, .08))),
		style.Pressed(style.Background(t.Foreground.Mix(t.Background, .14))),
		style.Disabled(style.Opacity(.52)),
	)
	if active {
		base = style.Of(base, style.Background(t.Foreground.Mix(t.Background, .08)))
	}
	return base
}

func splitSecondarySegmentColors(t Tokens, active, arrow bool) style.Attr {
	ink := t.Foreground
	if arrow && !active {
		ink = t.TextSecondary
	}
	base := style.Of(
		style.Background(t.Surface), style.TextColor(ink),
		style.Hover(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground)),
		style.Pressed(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground)),
		style.Disabled(style.Opacity(1), style.Background(t.SurfaceMuted), style.TextColor(t.TextMuted)),
	)
	if active {
		base = style.Of(base, style.Background(t.SurfaceMuted), style.TextColor(t.Foreground))
	}
	return base
}

// SplitButton builds a joined two-segment capsule matching Button sizing and uiarc styling.
// Disable Group for both segments or Button for the main action alone.
func SplitButton(label string, action func(), build func(*ui.Menu), options SplitButtonOptions) ui.SplitButtonParts {
	tokens := CurrentTokens()
	options.Menu.Open = headless.MenuOpen(options.Menu.Open)
	menuOpen := options.Menu.Open
	height := ControlHeights.Medium
	padX := float32(16)
	arrowW := float32(38)
	switch options.Size {
	case Small:
		height, padX, arrowW = ControlHeights.Small, 12, 34
	case Large:
		height, padX, arrowW = ControlHeights.Large, 20, 42
	}
	window := ui.Current()
	innerRadius := Radii.Inner(Radii.Control, 1)
	leadCorners := style.Radius(innerRadius, 0, 0, innerRadius)
	trailCorners := style.Radius(0, innerRadius, innerRadius, 0)
	isRTL := func() bool { return window.Direction() == ui.RightToLeft }

	menuTheme := menuThemeMemo(tokens)
	group := ui.Themed(menuTheme.Get).Role(ui.RoleGroup).
		BaseStyle(splitGroupFace, style.MinHeight(height)).
		Style(style.Dynamic(func() style.Attr {
			t := tokens()
			if options.Primary {
				return style.Of(style.Background(t.Foreground), style.BorderColor(t.Foreground), style.TextColor(t.Background))
			}
			return style.Of(style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground))
		})).
		Style(options.Style...)

	var btn, arrow ui.Element

	group.Children(func() {
		btn = headless.Button(label).
			BaseStyle(splitSegmentBase, style.Padding(0, padX), style.MinHeight(height-2)).
			Style(style.Dynamic(func() style.Attr {
				t := tokens()
				corners := leadCorners
				if isRTL() {
					corners = trailCorners
				}
				if options.Primary {
					return style.Of(corners, splitPrimarySegmentColors(t, false))
				}
				return style.Of(corners, splitSecondarySegmentColors(t, false, false))
			})).
			Style(options.ButtonStyle...).
			OnClick(action)
		btn.Children(func() {
			ui.Text(label).BaseStyle(style.NoWrap(true), style.MaxLines(1))
		})

		ui.Box().BaseStyle(style.Width(1), style.NoShrink(true)).Style(style.Dynamic(func() style.Attr {
			t := tokens()
			if options.Primary {
				return style.Background(t.Foreground.MixOklab(t.Background, .18))
			}
			return style.Background(t.BorderSubtle)
		}))

		arrowLabel := options.ArrowLabel
		if arrowLabel == "" {
			arrowLabel = "More options"
		}
		arrow = headless.Button(arrowLabel).
			BaseStyle(splitSegmentBase, style.Width(arrowW), style.MinHeight(height-2), style.Padding(0)).
			Style(style.Dynamic(func() style.Attr {
				t := tokens()
				corners := trailCorners
				if isRTL() {
					corners = leadCorners
				}
				if options.Primary {
					return style.Of(corners, splitPrimarySegmentColors(t, menuOpen.Get()))
				}
				return style.Of(corners, splitSecondarySegmentColors(t, menuOpen.Get(), true))
			}))
		arrow.Children(func() {
			rotatingChevron(menuOpen.Get, tokens).Style(style.TextColor(func() style.Color {
				t := tokens()
				if options.Primary {
					return t.Background
				}
				if menuOpen.Get() {
					return t.Foreground
				}
				return t.TextMuted
			}))
		})
		menuButton(arrow.Style(options.ArrowStyle...), build, options.Menu)
	})

	parts := ui.SplitButtonParts{Group: group, Button: btn, Arrow: arrow}
	headless.BindSplitButton(parts, menuOpen)
	return parts
}

// MenuCheckbox toggles checked on selection. OnClick replaces that binding.
func MenuCheckbox(menu *ui.Menu, label string, checked *ui.Signal[bool]) *ui.MenuItem {
	return headless.BindMenuCheckbox(menu.Item(label), checked)
}

// MenuRadio writes value to selected when chosen. OnClick replaces that binding.
func MenuRadio[Value comparable](menu *ui.Menu, label string, selected *ui.Signal[Value], value Value) *ui.MenuItem {
	return headless.BindMenuRadio(menu.Item(label), selected, value)
}

// MenuItems builds the visible rows of an open menu or submenu.
type MenuItems struct {
	parts  *headless.MenuParts
	colors style.Attr
}

func drawnMenuPanel(panel ui.Element) style.Attr {
	panel.BaseStyle(menuPanelFace, style.MinWidth(160))
	tokens := CurrentTokens()
	colors := ui.NewMemo(func() style.Attr { return pickerOptionColors(tokens()) })
	return style.Dynamic(colors)
}

func menuPopup(parts *headless.MenuParts, build func(*MenuItems)) ui.Element {
	parts.Popup(func(panel ui.Element) {
		build(&MenuItems{parts: parts, colors: drawnMenuPanel(panel)})
	})
	return parts.Trigger
}

// Menu opens a UIArc menu from a button.
func Menu(label string, build func(*MenuItems)) ui.Element {
	open := headless.MenuOpen(nil)
	trigger := buildButton(label, ButtonOptions{Variant: Secondary,
		Override: withChevron(Override{}, open.Get, CurrentTokens())}, false)
	return menuPopup(headless.MenuOn(trigger, open), build)
}

// DrawnContextMenu opens UIArc rows at the pointer or by keyboard even
// when the window uses system menus.
func DrawnContextMenu(target ui.Element, build func(*MenuItems)) ui.Element {
	return menuPopup(headless.ContextMenu(target, headless.MenuOpen(nil)), build)
}

func drawnMenuRow(row ui.Element, label string, colors style.Attr, trailing func()) ui.Element {
	row.FocusRing(false).BaseStyle(pickerOptionFace, menuRowFace).Style(colors)
	return labelContent(row, label, Override{Trailing: trailing}, nil)
}

// Item runs action after selection closes the menu tree.
func (m *MenuItems) Item(label string, action func()) ui.Element {
	return drawnMenuRow(m.parts.Item(label).OnClick(action), label, m.colors, nil)
}

// CheckItem toggles checked. Chain KeepOpen to adjust several items at once.
func (m *MenuItems) CheckItem(label string, checked *ui.Signal[bool]) ui.Element {
	tokens := CurrentTokens()
	return drawnMenuRow(m.parts.CheckItem(checked, label), label, m.colors, func() {
		ui.Box().BaseStyle(style.Size(14)).Children(func() {
			headless.Show(checked.Get, func() { checkGlyph(tokens) })
		})
	})
}

// Separator divides adjacent groups of actions.
func (m *MenuItems) Separator() ui.Element {
	return m.parts.Separator().BaseStyle(menuSeparatorFace)
}

// Submenu opens another panel from this row.
func (m *MenuItems) Submenu(label string, build func(*MenuItems)) ui.Element {
	sub := m.parts.Submenu(label)
	drawnMenuRow(sub.Trigger, label, m.colors, func() {
		window := ui.Current()
		ui.Icon(func() *ui.SVG {
			if window.Direction() == ui.RightToLeft {
				return lucide.ChevronLeft()
			}
			return lucide.ChevronRight()
		}).BaseStyle(style.Size(14), style.NoShrink(true)).AccessHidden(true)
	})
	return menuPopup(sub, build)
}

// MenubarItems adds sibling menus to the same keyboard focus group.
type MenubarItems struct {
	bar *headless.MenubarParts
}

// Menubar builds a horizontal application menu.
func Menubar(label string, build func(*MenubarItems)) ui.Element {
	bar := headless.Menubar(label)
	return bar.Root.Style(style.Gap(2)).Children(func() {
		build(&MenubarItems{bar: bar})
	})
}

func menuBarButton(el ui.Element, label string, open func() bool, trailing func()) ui.Element {
	tokens := CurrentTokens()
	el.BaseStyle(buttonStyle, buttonSizes[Small], style.Width(style.Fit)).Style(style.Dynamic(func() style.Attr {
		t := tokens()
		face := buttonFaceFor(Ghost, t)
		if open != nil && open() {
			return style.Of(face, style.Background(t.SurfaceMuted), style.TextColor(t.Foreground))
		}
		return face
	}))
	return labelContent(el, label, Override{Trailing: trailing}, nil)
}

// Menu adds a trigger and its popup to the bar.
func (b *MenubarItems) Menu(label string, build func(*MenuItems)) headless.MenuTrigger {
	open := headless.MenuOpen(nil)
	menu := b.bar.Menu(label, open)
	menuBarButton(menu.Trigger.Element, label, open.Get, nil)
	menuPopup(menu.MenuParts, build)
	return menu.Trigger
}

// NavigationItems builds a row of disclosure buttons and direct links.
type NavigationItems struct {
	nav    *headless.NavigationMenuParts[*headless.MenuTrigger]
	active *ui.Signal[*headless.MenuTrigger]
}

// NavigationLinks builds links inside one navigation panel.
type NavigationLinks struct {
	panel  *headless.NavigationMenuPanel
	colors style.Attr
}

// NavigationMenu builds a navigation landmark with hover and keyboard access.
func NavigationMenu(label string, build func(*NavigationItems)) ui.Element {
	active := ui.NewSignal[*headless.MenuTrigger](nil)
	nav := headless.NavigationMenu(active, label)
	nav.List.Style(style.Gap(2)).Children(func() {
		build(&NavigationItems{nav: nav, active: active})
	})
	return nav.Root
}

// Menu adds a disclosure with its own identity even when labels repeat.
func (n *NavigationItems) Menu(label string, build func(*NavigationLinks)) headless.MenuTrigger {
	var trigger headless.MenuTrigger
	trigger = n.nav.Trigger(&trigger, label)
	open := func() bool { return n.active.Get() == &trigger }
	menuBarButton(trigger.Element, label, open, func() { rotatingChevron(open, CurrentTokens()) })
	n.nav.Content(&trigger, func(panel *headless.NavigationMenuPanel) {
		build(&NavigationLinks{panel: panel, colors: drawnMenuPanel(panel.Element)})
	}, ui.Placement{Offset: 4})
	return trigger
}

// Link adds a direct destination to the top level.
func (n *NavigationItems) Link(label string, action func()) ui.Element {
	return menuBarButton(n.nav.Link(label, true, action), label, nil, nil)
}

// Link activates a destination and closes its panel.
func (l *NavigationLinks) Link(label string, action func()) ui.Element {
	return drawnMenuRow(l.panel.Link(label, true, action), label, l.colors, nil)
}
