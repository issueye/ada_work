package headless

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SplitOptions uses DIPs for limits and gaps. Percent changes size and reset to 0–100.
type SplitOptions struct {
	Vertical, Percent bool
	Style             []style.Attr
	Limits            ui.SplitLimits
	Gap               float32
	Reset             float32
	HasReset          bool
	Second            bool
	Collapsed         func() bool
}

// SplitPane retains both panes and delegates sizing, input and accessibility to MyGo.
func SplitPane(size *ui.Signal[float32], options SplitOptions, first, second func()) *ui.SplitElement {
	horizontal, vertical := ui.Split, ui.SplitVertical
	if options.Percent {
		horizontal, vertical = ui.SplitPercent, ui.SplitVerticalPercent
	}
	makeSplit, direction := horizontal, style.Horizontal
	if options.Vertical {
		makeSplit, direction = vertical, style.Vertical
	}

	split := makeSplit(size, first, second)
	split.BaseStyle(style.Grow(1), style.Align(style.Stretch), style.MinWidth(0), style.MinHeight(0), style.Direction(direction)).Style(options.Style...)
	if options.Limits != (ui.SplitLimits{}) {
		split.Limits(options.Limits)
	}
	if options.Gap > 0 {
		split.Gap(options.Gap)
	}
	if options.HasReset || options.Reset > 0 {
		split.Reset(options.Reset)
	}
	if options.Second {
		split.Second()
	}
	if options.Collapsed != nil {
		split.Collapsed(options.Collapsed)
	}

	return split
}

// ResizablePanel sizes a panel from the start of the remaining space.
type ResizablePanel struct {
	Size     *ui.Signal[float32]
	Min, Max float32
	Reset    float32
	Content  func()
}

// ResizableGroup leaves the last pane flexible. Each divider reserves the
// minimum of every following panel, including MyGo's one-DIP dividers.
func ResizableGroup(vertical bool, panels []ResizablePanel, lastMin float32, last func()) ui.Element {
	remaining := max(lastMin, splitMinPane)
	build := last
	for i := len(panels) - 1; i >= 0; i-- {
		panel, rest := panels[i], build
		limits := ui.SplitLimits{FirstMin: panel.Min, FirstMax: panel.Max, SecondMin: remaining}
		build = func() {
			SplitPane(panel.Size, SplitOptions{Vertical: vertical, Limits: limits, Reset: panel.Reset}, panel.Content, rest)
		}
		remaining += max(panel.Min, splitMinPane) + 1
	}
	return ui.Column().BaseStyle(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch)).Children(build)
}
