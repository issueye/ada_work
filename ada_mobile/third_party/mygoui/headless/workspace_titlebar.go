package headless

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TitleBarSpan selects which native controls need clearance.
type TitleBarSpan uint8

const (
	// SpanWindow spans the full window width and clears both left and right window controls.
	SpanWindow TitleBarSpan = iota
	// SpanStart clears only the start edge controls (for a full-height sidebar header).
	SpanStart
	// SpanEnd clears only the end edge controls (beside a full-height sidebar).
	SpanEnd
)

type TitleBarOptions struct {
	Title, Label  string
	Role          ui.AccessRole
	Span          TitleBarSpan
	MinHeight     float32
	LeadingInset  func() float32
	Embedded      bool
	OnDoubleClick func()
}

// Bindings may run after the view builder has left its local direction
// scope. Subscribe to direction changes and resolve them at the element.
func workspaceRTL(el ui.Element) bool {
	ui.Current().Direction()
	return rightToLeft(el)
}

// TitleBar returns a row for custom controls. Embedded bars ignore host
// insets and window gestures. LeadingInset tracks a neighboring pane.
func TitleBar(options TitleBarOptions) ui.Element {
	window := ui.Current()
	bar := window.TitleBar()

	minHeight := options.MinHeight
	if minHeight <= 0 {
		minHeight = 52
	}
	role := options.Role
	if role == 0 {
		role = ui.RoleBanner
	}
	label := options.Label
	if label == "" {
		label = options.Title
	}
	if label == "" {
		label = "Title bar"
	}

	root := ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Width(s.Fill), s.Align(s.Center), s.NoShrink(true), s.MinWidth(0)).Role(role).Label(label)
	if !options.Embedded {
		root.DragWindow()
		if options.OnDoubleClick != nil {
			root.OnWindowDoubleClick(options.OnDoubleClick)
		}
	}

	root.Style(s.MinHeight(func() float32 {
		if options.Embedded {
			return minHeight
		}
		b := bar.Get()
		return max(minHeight/max(window.Zoom(), 0.25), b.Height, b.Bottom)
	}), s.Padding(func() s.Edges {
		var startInset, endInset, controlsStart, controlsEnd float32
		rtl := workspaceRTL(root)
		if !options.Embedded {
			b := bar.Get()
			startInset, endInset = b.Left, b.Right
			controlsStart, controlsEnd = b.ControlsLeft, b.ControlsRight
			if rtl {
				startInset, endInset = b.Right, b.Left
				controlsStart, controlsEnd = b.ControlsRight, b.ControlsLeft
			}
			switch options.Span {
			case SpanStart:
				endInset, controlsEnd = 0, 0
			case SpanEnd:
				startInset, controlsStart = 0, 0
			}
			if options.LeadingInset != nil {
				startInset = max(0, startInset-max(0, options.LeadingInset()))
			}
		}
		padStart := float32(16)
		if startInset > 0 {
			padStart = max(16, startInset+max(12, controlsStart))
		}
		padEnd := float32(16)
		if endInset > 0 {
			padEnd = max(16, endInset+max(12, controlsEnd))
		}
		padLeft, padRight := padStart, padEnd
		if rtl {
			padLeft, padRight = padRight, padLeft
		}
		return s.Pad(0, padRight, 0, padLeft)
	}))
	return root
}

func resolveTargetWindow(explicit *mygo.Window) *mygo.Window {
	if explicit != nil {
		return explicit
	}
	return mygo.CurrentWindow()
}

// BindWindowControls connects custom buttons to the current or explicit
// window and marks the maximize hit target for native snap layouts.
func BindWindowControls(explicit *mygo.Window, minimize, maximize, closeButton ui.Element) {
	minimize.OnClick(func() {
		if w := resolveTargetWindow(explicit); w != nil {
			w.Minimize()
		}
	})
	maximize.MaximizeButton().OnClick(func() {
		if w := resolveTargetWindow(explicit); w != nil {
			if w.IsMaximized() {
				w.Unmaximize()
			} else {
				w.Maximize()
			}
		}
	})
	closeButton.OnClick(func() {
		if w := resolveTargetWindow(explicit); w != nil {
			w.Close()
		}
	})
}
