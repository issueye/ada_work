package uiarc

import (
	"fmt"
	"runtime"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	defaultTitleBarHeight   = 52
	defaultTrafficLightX    = 16
	defaultTrafficLightDiam = 14
)

// WindowChrome configures native integrated custom titlebar and desktop window options.
type WindowChrome struct {
	Title                string
	Width, Height        int
	MinWidth, MinHeight  int
	TitleBarHeight       int
	TrafficLightPosition *mygo.Point
	HideWindowButtons    bool
	Vibrancy             mygo.Vibrancy
	VibrancyTint         string
	StateKey             string
	Appearance           *Appearance
	Content              mygo.Content
}

func defaultWindowBackground() string {
	return fmt.Sprintf("light-dark(%s, %s)", formatColorHex(light.Background), formatColorHex(dark.Background))
}

func themeSourceFor(appearance *Appearance) mygo.ThemeSource {
	if appearance == nil || appearance.Dark == nil {
		return mygo.ThemeSystem
	}
	if appearance.Dark.Peek() {
		return mygo.ThemeDark
	}
	return mygo.ThemeLight
}

func applyWindowTheme(w *mygo.Window, appearance *Appearance, vibrant bool) {
	if !mygo.App.IsReady() {
		return
	}
	source := themeSourceFor(appearance)
	mygo.Theme.SetSource(source)
	if w == nil || w.IsDestroyed() {
		return
	}
	w.SetWindowButtonsTheme(source)
	if vibrant || w.IsFlyout() {
		return
	}
	if appearance != nil && appearance.Dark != nil {
		_ = w.SetBackgroundColor(formatColorHex(Palette(appearance.Dark.Peek(), Neutral).Background))
		return
	}
	_ = w.SetBackgroundColor(defaultWindowBackground())
}

// ApplyWindowTheme synchronizes the OS app appearance, window button theme, and window
// backing color with appearance so the native chrome never clashes with the canvas theme.
func ApplyWindowTheme(w *mygo.Window, appearance *Appearance) {
	applyWindowTheme(w, appearance, false)
}

// ConfigureWindow applies integrated titlebar, traffic-light alignment, light-dark backing,
// and optional vibrancy/state persistence defaults onto base without discarding set fields.
func ConfigureWindow(base mygo.WindowOptions, chrome WindowChrome) mygo.WindowOptions {
	if chrome.Title != "" {
		base.Title = chrome.Title
	}
	if chrome.Width > 0 {
		base.Width = chrome.Width
	}
	if chrome.Height > 0 {
		base.Height = chrome.Height
	}
	if chrome.MinWidth > 0 {
		base.MinWidth = chrome.MinWidth
	}
	if chrome.MinHeight > 0 {
		base.MinHeight = chrome.MinHeight
	}
	if base.TitleBarStyle == "" {
		base.TitleBarStyle = mygo.TitleBarHiddenInset
	}
	barH := chrome.TitleBarHeight
	if barH <= 0 {
		barH = base.TitleBarHeight
	}
	if barH <= 0 {
		barH = defaultTitleBarHeight
	}
	base.TitleBarHeight = barH
	if chrome.TrafficLightPosition != nil {
		pt := *chrome.TrafficLightPosition
		base.TrafficLightPosition = &pt
	} else if base.TrafficLightPosition == nil && runtime.GOOS == "darwin" {
		base.TrafficLightPosition = &mygo.Point{
			X: defaultTrafficLightX,
			Y: max(0, (barH-defaultTrafficLightDiam)/2),
		}
	}
	if chrome.HideWindowButtons {
		base.HideWindowButtons = true
	}
	if chrome.Vibrancy != "" {
		base.Vibrancy = chrome.Vibrancy
	}
	if base.BackgroundColor == "" && base.Vibrancy == "" {
		base.BackgroundColor = defaultWindowBackground()
	}
	if chrome.VibrancyTint != "" {
		base.VibrancyTint = chrome.VibrancyTint
	}
	if chrome.StateKey != "" {
		base.StateKey = chrome.StateKey
	}
	if chrome.Content != nil {
		base.Content = chrome.Content
	}
	if chrome.Appearance != nil && mygo.App.IsReady() {
		mygo.Theme.SetSource(themeSourceFor(chrome.Appearance))
	}
	return base
}

// WindowOptions creates a mygo.WindowOptions configured for an integrated native titlebar.
func WindowOptions(chrome WindowChrome) mygo.WindowOptions {
	return ConfigureWindow(mygo.WindowOptions{}, chrome)
}

// TitleBarSpan selects which window edges a TitleBar reaches and reserves native controls for.
type TitleBarSpan = headless.TitleBarSpan

const (
	SpanWindow = headless.SpanWindow
	SpanStart  = headless.SpanStart
	SpanEnd    = headless.SpanEnd
)

// TitleBarOptions configures TitleBar.
type TitleBarOptions struct {
	Title              string
	Label              string
	Span               TitleBarSpan
	MinHeight          float32
	Borderless         bool
	Leading            func()
	Center             func()
	Trailing           func()
	LeadingInset       func() float32
	ShowWindowControls bool
	Window             *mygo.Window
	OnDoubleClick      func()
	Embedded           bool
	Role               ui.AccessRole
	Style              []s.Attr
}

var (
	titleBarBaseFace = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill), s.MinWidth(0),
		s.NoShrink(true), s.Gap(8), s.BorderColor(s.Palette.Border),
		inputMotion,
	)
	titleBarGroupFace = s.Of(
		choiceRow, s.Gap(8), s.NoShrink(true),
	)
	titleBarCenterFace = s.Of(
		choiceRow, s.Grow(1), s.MinWidth(0), s.Justify(s.Center),
	)
	windowControlBtnFace = s.Of(
		shellIconButtonFace, s.Size(32), s.MinHeight(32), s.Radius(8), s.Pressed(s.Scale(.94)),
	)
)

// TitleBar builds a native-integrated draggable titlebar that clears macOS traffic lights
// and Windows/Linux window buttons via Context.TitleBar, dims gracefully when the window
// loses focus, and optionally renders custom window controls with MaximizeButton support.
func TitleBar(options TitleBarOptions) ui.Element {
	window := ui.Current()
	tokens := CurrentTokens()
	active := window.WindowActive()
	vibrant := window.Vibrancy()
	isActive := func() bool { return options.Embedded || active.Get() }
	root := headless.TitleBar(headless.TitleBarOptions{
		Title: options.Title, Label: options.Label, Role: options.Role, Span: options.Span, MinHeight: options.MinHeight,
		LeadingInset: options.LeadingInset, Embedded: options.Embedded, OnDoubleClick: options.OnDoubleClick,
	})
	root.Style(titleBarBaseFace, s.Dynamic(func() s.Attr {
		t := tokens()
		bg := t.Background
		if !options.Embedded && vibrant.Get() {
			bg = s.Transparent
		}
		borderW := float32(1)
		if options.Borderless {
			borderW = 0
		}
		return s.Of(
			s.Background(bg),
			s.BorderWidth(0, 0, borderW, 0),
			s.BorderColor(t.Border),
			s.TextColor(titleBarInk(t, isActive())),
		)
	})).Style(options.Style...)

	return root.Children(func() {
		if options.Leading != nil {
			ui.Row().BaseStyle(titleBarGroupFace).Children(options.Leading)
		}
		if options.Center != nil || options.Title != "" {
			ui.Row().BaseStyle(titleBarCenterFace).Children(func() {
				if options.Center != nil {
					options.Center()
					return
				}
				ui.Text(options.Title).BaseStyle(
					s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight),
					s.SingleLine(true), s.MinWidth(0),
				).Style(s.TextColor(func() s.Color {
					return titleBarInk(tokens(), isActive())
				}))
			})
		} else {
			ui.Spacer()
		}
		if options.Trailing != nil || options.ShowWindowControls {
			ui.Row().BaseStyle(titleBarGroupFace, s.MaxWidth(s.Fill), s.Wrap(true)).Children(func() {
				if options.Trailing != nil {
					options.Trailing()
				}
				if options.ShowWindowControls {
					windowControls(options.Window, active, tokens)
				}
			})
		}
	})
}

func titleBarInk(t Tokens, active bool) s.Color {
	if active {
		return t.Foreground
	}
	return t.TextMuted
}

func windowControlButton(icon func() *ui.SVG, label string, active ui.Reader[bool], tokens func() Tokens, danger bool) ui.Element {
	return headless.Button(label).Role(ui.RoleButton).
		BaseStyle(windowControlBtnFace).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			fg := t.TextSecondary
			if !active.Get() {
				fg = t.TextMuted.Alpha(.72)
			}
			hover := s.Hover(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground))
			if danger {
				hover = s.Hover(s.Background(t.Danger.Alpha(.14)), s.TextColor(t.Danger))
			}
			return s.Of(s.Background(s.Transparent), s.TextColor(fg), hover, s.Pressed(s.Background(t.SurfaceMuted)))
		})).
		Children(func() {
			ui.Icon(icon()).BaseStyle(s.Size(14), s.NoShrink(true)).AccessHidden(true)
		})
}

func windowControls(explicit *mygo.Window, active ui.Reader[bool], tokens func() Tokens) {
	ui.Row().BaseStyle(choiceRow, s.Gap(4), s.NoShrink(true)).Children(func() {
		headless.BindWindowControls(explicit,
			windowControlButton(lucide.Minus, "Minimize", active, tokens, false),
			windowControlButton(lucide.Square, "Maximize", active, tokens, false),
			windowControlButton(lucide.X, "Close", active, tokens, true),
		)
	})
}

// SidebarToggle renders a compact titlebar button that toggles collapsed sidebar state.
func SidebarToggle(collapsed *ui.Signal[bool], label string, override Override) ui.Element {
	if label == "" {
		label = "Toggle sidebar"
	}
	override.Style = append([]s.Attr{
		s.Size(ControlHeights.Small), s.MinHeight(ControlHeights.Small),
		s.Padding(0), s.Radius(10), s.AlignSelf(s.Center),
	}, override.Style...)
	toggleIcon(&override, collapsed, lucide.PanelLeftOpen, lucide.PanelLeftClose)
	return Button(label, ButtonOptions{Variant: Ghost, Size: Small, Override: override}).
		OnClick(func() { collapsed.Set(!collapsed.Peek()) })
}

// ScaffoldOptions configures a desktop window shell combining TitleBar, collapsible Sidebar,
// main Content, optional right Inspector/TOC pane, and optional StatusBar.
type ScaffoldOptions struct {
	TitleBar           TitleBarOptions
	StartBar           TitleBarOptions
	StartBarBordered   bool
	FullWidthTitleBar  bool
	Sidebar            func()
	SidebarWidth       *ui.Signal[float32]
	SidebarCollapsed   *ui.Signal[bool]
	CompactDrawer      *ui.Signal[bool]
	SidebarLimits      ui.SplitLimits
	Inspector          func()
	InspectorWidth     *ui.Signal[float32]
	InspectorCollapsed *ui.Signal[bool]
	InspectorLimits    ui.SplitLimits
	CompactWidth       float32
	Embedded           bool
	Content            func()
	StatusBar          func()
	Style              []s.Attr
}

// Scaffold composes native window chrome with retained workspace panes.
func Scaffold(options ScaffoldOptions) ui.Element {
	window := ui.Current()
	tokens := CurrentTokens()
	vibrant := window.Vibrancy()
	surface := s.Dynamic(func() s.Attr {
		t := tokens()
		bg := t.Background
		if !options.Embedded && vibrant.Get() {
			bg = s.Transparent
		}
		return s.Of(s.Background(bg), s.TextColor(t.Foreground))
	})
	divider := func(handle ui.Element, active *ui.Signal[bool], progress func() float32) {
		grip := newSplitGrip(window, tokens, handle, active)
		handle.OnHover(func(in bool) {
			grip.hovered.Set(in)
		})
		handle.DrawOver(func(p *ui.Painter, r ui.Rect) {
			paintSplitDivider(p, r, TokensOf(p.Theme()), false, 6, grip.progress(p), ui.Untrack(progress), grip.active.Peek(), true, false)
		})
	}
	size := window.Size()
	nav := headless.NavigationOptions{
		AvailableWidth: func() float32 { return size.Get().Width },
		Pane: headless.PaneOptions{
			Width: options.SidebarWidth, Collapsed: options.SidebarCollapsed, Limits: options.SidebarLimits,
			Animation: defaults.Spring.Smooth, Divider: divider,
		},
		CompactWidth: options.CompactWidth, CompactDrawer: options.CompactDrawer,
		FullWidthTitleBar: options.FullWidthTitleBar,
		TitleBar: func(inset func() float32) {
			bar := options.TitleBar
			bar.Embedded = bar.Embedded || options.Embedded
			bar.Span = SpanWindow
			if bar.LeadingInset == nil {
				bar.LeadingInset = inset
			}
			TitleBar(bar)
		},
		Drawer: func(open *ui.Signal[bool], content func()) {
			Drawer(open, ModalOptions{Side: DrawerLeft, Label: "Navigation", Style: []s.Attr{s.Padding(0), s.Width(280)}}, func() {
				ui.Column().BaseStyle(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(content)
			})
		},
	}
	if options.Embedded && options.CompactWidth <= 0 {
		nav.CompactWidth = -1
	}
	if !options.FullWidthTitleBar {
		nav.StartBar = func() {
			startBar := options.StartBar
			startBar.Embedded = startBar.Embedded || options.Embedded
			startBar.Span = SpanStart
			startBar.Borderless = !options.StartBarBordered
			if startBar.MinHeight <= 0 {
				startBar.MinHeight = options.TitleBar.MinHeight
			}
			if startBar.Role == 0 {
				startBar.Role = ui.RoleGroup
			}
			if startBar.Label == "" {
				startBar.Label = "Sidebar header"
			}
			TitleBar(startBar)
		}
	}
	return headless.Workspace(headless.WorkspaceOptions{
		Navigation: nav, Sidebar: options.Sidebar, Content: options.Content, Inspector: options.Inspector,
		InspectorPane: headless.PaneOptions{
			Width: options.InspectorWidth, Collapsed: options.InspectorCollapsed, Limits: options.InspectorLimits,
			Animation: defaults.Spring.Smooth, Divider: divider,
		},
		StatusBar: options.StatusBar,
	}).Style(surface).Style(options.Style...)
}
