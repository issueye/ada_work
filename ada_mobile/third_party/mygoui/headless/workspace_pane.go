package headless

import (
	"math"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// PaneOptions sizes the leading navigation pane or trailing inspector.
// Limits always describe the panes in visual reading order.
type PaneOptions struct {
	Width     *ui.Signal[float32]
	Collapsed *ui.Signal[bool]
	Limits    ui.SplitLimits
	Reset     float32
	Label     string
	Animation ui.Animation
	Divider   func(handle ui.Element, active *ui.Signal[bool], progress func() float32)
}

const splitMinPane float32 = 40

func clampSplitPaneWidth(v, total float32, lim ui.SplitLimits, second bool) float32 {
	if second {
		lim = ui.SplitLimits{
			FirstMin:  lim.SecondMin,
			FirstMax:  lim.SecondMax,
			SecondMin: lim.FirstMin,
			SecondMax: lim.FirstMax,
		}
	}
	firstMin, secondMin := max(lim.FirstMin, splitMinPane), max(lim.SecondMin, splitMinPane)
	if lim.FirstMax > 0 {
		v = min(v, max(lim.FirstMax, firstMin))
	}
	if total > 0 {
		if lim.SecondMax > 0 {
			at := total - max(lim.SecondMax, secondMin)
			if lim.FirstMax > 0 {
				at = min(at, max(lim.FirstMax, firstMin))
			}
			v = max(v, at)
		}
		v = min(v, total-secondMin)
	}
	return max(v, firstMin)
}

// Animated panes clip a retained, full-size child while the neighboring
// title bar follows the visible width. Native Split hides its pane instantly.
func mountPane(row ui.Element, pane PaneOptions, end bool, collapsed func() bool, render, fallbackFocus func()) func() float32 {
	window := ui.Current()
	size := row.Size()
	room := func() float32 { return size.Get().Width }
	if pane.Reset <= 0 {
		pane.Reset = 240
		if end {
			pane.Reset = 220
		}
	}
	if pane.Width == nil {
		pane.Width = ui.NewSignal(pane.Reset)
	}
	if pane.Label == "" {
		pane.Label = "Navigation divider"
		if end {
			pane.Label = "Inspector divider"
		}
	}
	reduceMotion := func() bool { return window.Preferences().ReduceMotion || window.Instant() }
	target := func() float32 {
		if collapsed() {
			return 0
		}
		return 1
	}
	canCollapse := !end || pane.Collapsed != nil
	progress := target
	if canCollapse {
		animated := ui.AnimateTo(target, pane.Animation)
		progress = func() float32 {
			if reduceMotion() {
				return target()
			}
			return min(max(animated.Get(), 0), 1)
		}
	}
	expanded := func() float32 { return clampSplitPaneWidth(pane.Width.Get(), room(), pane.Limits, end) }
	currentWidth := func() float32 { return float32(math.Round(float64(expanded() * progress()))) }
	settledClosed := func() bool { return collapsed() && progress() <= 0.005 }
	anchorEdge := s.InsetEnd(0)
	handlePos := s.InsetStart(func() float32 { return currentWidth() - 6 })
	if end {
		anchorEdge = s.InsetStart(0)
		handlePos = s.InsetEnd(func() float32 { return currentWidth() - 6 })
	}

	var innerBox ui.Element
	clipBox := ui.Box().BaseStyle(
		s.Position(s.Relative), s.Overflow(s.Clip), s.NoShrink(true),
		s.Height(s.Fill),
	).Style(s.Width(currentWidth)).Hidden(settledClosed)

	clipBox.Children(func() {
		innerBox = ui.Box().BaseStyle(
			s.Position(s.Absolute), s.Top(0), s.Bottom(0), anchorEdge,
			s.NoShrink(true),
		).Style(s.Width(expanded), ui.LiveOpacity(func() float32 {
			p := progress()
			return min(1, max(0, p*1.15))
		})).IgnoreInput(collapsed).AccessHidden(collapsed)
		innerBox.Children(render)
	})

	divHandle := ui.Box().BaseStyle(
		s.Position(s.Absolute), s.Top(0), s.Bottom(0),
		s.Width(12), s.ZIndex(6), s.Cursor(s.CursorResizeEW),
	).Style(handlePos).Focusable().Role(ui.RoleSplitter).Label(pane.Label).
		Hidden(settledClosed).IgnoreInput(collapsed).AccessHidden(collapsed)

	active := ui.NewSignal(false)
	if canCollapse {
		ui.Watch(collapsed, func(now, _ bool) {
			if now {
				active.Set(false)
				if innerBox.FocusWithin() || divHandle.FocusWithin() {
					fallbackFocus()
				}
			}
		})
	}
	if pane.Divider != nil {
		if canCollapse {
			ui.Watch(progress, func(_, _ float32) { divHandle.Repaint() })
		}
		pane.Divider(divHandle, active, progress)
	} else {
		divHandle.Children(func() {
			ui.Box().PassThrough(true).AccessHidden(true).Style(s.Width(1), s.Height(s.Fill), s.AlignSelf(s.Center), s.Background(s.Palette.Border))
		})
	}

	var dragFrom, dragPointer float32

	const splitStep float32 = 10

	setWidth := func(v float32) {
		total := ui.Untrack(room)
		pane.Width.Set(clampSplitPaneWidth(v, total, pane.Limits, end))
	}
	divHandle.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 && (ev.Kind == ui.PointerPress || ev.Kind == ui.PointerMove) {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			divHandle.Focus()
			if ev.Clicks == 2 {
				setWidth(pane.Reset)
				return
			}
			dragFrom, dragPointer = ui.Untrack(expanded), ev.Window.X
			active.Set(true)
		case ui.PointerMove:
			if !active.Peek() {
				return
			}
			d := ev.Window.X - dragPointer
			if rightToLeft(divHandle) {
				d = -d
			}
			if end {
				d = -d
			}
			setWidth(dragFrom + d)
		case ui.PointerRelease, ui.PointerCancel:
			active.Set(false)
		}
	})
	divHandle.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		toward := float32(1)
		if end {
			toward = -1
		}
		switch logicalKey(divHandle, k.Key) {
		case ui.KeyLeft:
			setWidth(ui.Untrack(expanded) - toward*splitStep)
		case ui.KeyRight:
			setWidth(ui.Untrack(expanded) + toward*splitStep)
		default:
			return false
		}
		return true
	})

	divHandle.Step(float64(splitStep))
	ui.Effect(func() {
		total := room()
		lo := clampSplitPaneWidth(0, total, pane.Limits, end)
		hi := clampSplitPaneWidth(total, total, pane.Limits, end)
		at := expanded()
		if end {
			// Like Split.Second, report the space left for the first pane.
			position := func(width float32) float32 {
				return clampSplitPaneWidth(total-width, 0, pane.Limits, false)
			}
			at, lo, hi = position(at), position(hi), position(lo)
		}
		divHandle.Range(float64(lo), float64(hi), float64(at)).
			Value(strconv.FormatFloat(float64(at), 'f', 0, 64))
	})
	return currentWidth
}
