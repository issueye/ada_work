package headless

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// NavigationOptions switches the leading pane to a drawer below CompactWidth.
// Zero uses 760 DIPs. A negative width keeps the split at every size.
type NavigationOptions struct {
	Pane         PaneOptions
	CompactWidth float32
	// AvailableWidth overrides the measured container for window breakpoints.
	AvailableWidth    func() float32
	CompactDrawer     *ui.Signal[bool]
	Drawer            func(open *ui.Signal[bool], content func())
	FullWidthTitleBar bool
	TitleBar          func(leadingInset func() float32)
	StartBar          func()
}

type WorkspaceOptions struct {
	Navigation                             NavigationOptions
	InspectorPane                          PaneOptions
	Sidebar, Content, Inspector, StatusBar func()
}

var workspaceFill = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))
var workspaceBody = s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Overflow(s.Clip))

func paneRow() ui.Element {
	return ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Position(s.Relative), s.Align(s.Stretch), s.Width(s.Fill), workspaceBody)
}

// Keep the focus fallback outside the content ancestry. A focusable
// wrapper would intercept presses on labels next to their controls.
func paneFocusTarget() func() {
	target := ui.Box().BaseStyle(s.Position(s.Absolute), s.Size(0)).
		TabStop(false).FocusRing(false).PassThrough(true).AccessHidden(true)
	return func() { target.Focus() }
}

// Inspector adds a retained, resizable trailing panel to content.
func Inspector(pane PaneOptions, content, inspector func()) ui.Element {
	if pane.Limits == (ui.SplitLimits{}) {
		pane.Limits = ui.SplitLimits{FirstMin: 360, SecondMin: 180, SecondMax: 320}
	}
	row := paneRow()
	return row.Children(func() {
		focus := paneFocusTarget()
		ui.Column().BaseStyle(workspaceBody, s.Height(s.Fill)).Children(content)
		hidden := func() bool { return pane.Collapsed != nil && pane.Collapsed.Get() }
		mountPane(row, pane, true, hidden, inspector, focus)
	})
}

// NavigationSplitView keeps the detail subtree mounted while the sidebar
// folds into a drawer. Pass CompactDrawer to control it independently.
func NavigationSplitView(options NavigationOptions, sidebar, detail func()) ui.Element {
	root := ui.Column().BaseStyle(workspaceBody, s.Width(s.Fill))
	available := options.AvailableWidth
	if available == nil {
		size := root.Size()
		available = func() float32 { return size.Get().Width }
	}
	if options.CompactWidth == 0 {
		options.CompactWidth = 760
	}
	window := ui.Current().Size()
	compact := func() bool {
		width := available()
		if options.AvailableWidth == nil && width == 0 {
			width = window.Get().Width
		}
		return width < options.CompactWidth
	}
	pane := options.Pane
	if pane.Limits == (ui.SplitLimits{}) {
		pane.Limits = ui.SplitLimits{FirstMin: 180, FirstMax: 340, SecondMin: 360}
	}
	open := options.CompactDrawer
	if open == nil {
		open = ui.NewSignal(false)
	}
	hidden := func() bool { return compact() || (pane.Collapsed != nil && pane.Collapsed.Get()) }
	return root.Children(func() {
		if options.FullWidthTitleBar && options.TitleBar != nil {
			options.TitleBar(nil)
		}
		row := paneRow()
		row.Children(func() {
			var inset func() float32
			if sidebar != nil {
				focus := paneFocusTarget()
				width := mountPane(row, pane, false, hidden, func() {
					if !options.FullWidthTitleBar && options.StartBar != nil {
						options.StartBar()
					}
					ui.Column().BaseStyle(workspaceBody, s.Width(s.Fill)).Children(sidebar)
				}, focus)
				inset = func() float32 {
					if compact() {
						return 0
					}
					return width()
				}
			}
			body := ui.Column().BaseStyle(workspaceBody, s.Height(s.Fill))
			body.Children(func() {
				if !options.FullWidthTitleBar && options.TitleBar != nil {
					options.TitleBar(inset)
				}
				ui.Column().BaseStyle(workspaceBody, s.Width(s.Fill)).Children(detail)
			})
		})
		if sidebar == nil || options.CompactWidth < 0 {
			return
		}
		if pane.Collapsed != nil {
			prev := pane.Collapsed.Peek()
			ui.Watch(pane.Collapsed.Get, func(now, _ bool) {
				if now != prev && compact() {
					open.Set(!open.Peek())
				}
				prev = now
			})
		}
		// Only a measured compact-to-wide transition dismisses the drawer.
		ui.Watch(available, func(width, prev float32) {
			if prev > 0 && prev < options.CompactWidth && width >= options.CompactWidth {
				open.Set(false)
			}
		})
		ui.Show(compact, func() {
			if options.Drawer != nil {
				options.Drawer(open, sidebar)
				return
			}
			ui.DynamicOn(func() bool { return workspaceRTL(root) }, func(rtl bool) {
				direction := SwipeLeft
				if rtl {
					direction = SwipeRight
				}
				drawer := Drawer(open, DrawerOptions{SwipeDirection: direction})
				drawer.Portal(func(back, panel ui.Element) {
					// Swipes are physical, but the portal aligns in its own direction.
					edge := s.Start
					if rtl != rightToLeft(back) {
						edge = s.End
					}
					back.Style(s.Align(edge), s.Justify(s.Start))
					panel.Label("Navigation").Style(s.Width(280), s.MaxWidth(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface))
					sidebar()
				})
			})
		})
	})
}

// Workspace composes the title and status regions around a navigation
// split, with an optional independently resizable inspector below the title.
func Workspace(options WorkspaceOptions) ui.Element {
	return ui.Column().BaseStyle(workspaceFill).Children(func() {
		detail := options.Content
		if options.Inspector != nil {
			detail = func() { Inspector(options.InspectorPane, options.Content, options.Inspector) }
		}
		NavigationSplitView(options.Navigation, options.Sidebar, detail)
		if options.StatusBar != nil {
			options.StatusBar()
		}
	})
}
