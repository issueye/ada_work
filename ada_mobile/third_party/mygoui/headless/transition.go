package headless

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// LayoutMotion animates the space an element occupies and its position.
// Set Transition.Width or Height individually instead of Size for one axis.
func LayoutMotion() Motion {
	m := PositionMotion()
	m.Transition.Size = true
	return m
}

// SharedElement pairs two views of one object, even across parents. Use a
// comparable key scoped to the view, for example a pointer to a document.
func (m Motion) SharedElement(key any) Motion {
	m.Transition.Match = key
	m.Transition.Fly = true
	return m
}

// Stagger offsets the entry of a row without delaying removal. Supply the
// visible index, not the absolute index of a virtualized data set.
func (m Motion) Stagger(index int, interval time.Duration) Motion {
	if index > 0 && interval > 0 {
		m.Transition.Animation.Delay += time.Duration(index) * interval
		m.Transition.ExitDelay = -1
	}
	return m
}

// MotionGroup runs related parts on a single clock. A gesture can Jump to a
// fraction as it moves, then Set the destination or Cancel to return.
type MotionGroup struct {
	progress *ui.Animated
	target   float32
}

// NewMotionGroup starts at rest at either end of the transition.
func NewMotionGroup(active bool, animation ui.Animation) *MotionGroup {
	var target float32
	if active {
		target = 1
	}
	return &MotionGroup{progress: ui.NewAnimated(target, animation), target: target}
}

// Set commits an endpoint and settles from the current position.
func (g *MotionGroup) Set(active bool) {
	g.target = 0
	if active {
		g.target = 1
	}
	g.progress.Set(g.target)
}

// Jump scrubs the transition without changing its committed endpoint.
func (g *MotionGroup) Jump(fraction float32) {
	g.progress.Jump(max(0, min(1, fraction)))
}

// Cancel returns to the last committed endpoint without a release fling.
func (g *MotionGroup) Cancel() {
	g.progress.Stop()
	g.progress.Set(g.target)
}

// Progress is a reactive fraction safe to bind to opacity or sizes.
func (g *MotionGroup) Progress() float32 { return max(0, min(1, g.progress.Get())) }

// Range maps progress to a value, preserving spring overshoot for poses.
func (g *MotionGroup) Range(start, end float32) float32 {
	return start + (end-start)*g.progress.Get()
}

// ScrollProgress maps a scroll offset to a clamped fraction. Reversing the
// endpoints reverses the mapping. Read inside a binding or drawing effect.
func ScrollProgress(offset, start, end float32) float32 {
	if start == end {
		if offset >= end {
			return 1
		}
		return 0
	}
	return max(0, min(1, (offset-start)/(end-start)))
}

// FitLabel grows a replacement label from the previous painted width. Apply
// after typography and before mounting the next sibling. Pair it with a
// Width transition of the same duration on the parent.
func FitLabel(text ui.Element, value func() string, anim ui.Animation) ui.Element {
	scale := ui.NewAnimated(1, anim)
	ui.Watch(value, func(_, _ string) {
		previous := text.Bounds().W
		if previous <= 0 {
			return
		}
		width, _ := text.MeasureWithin(1e30, 1e30)
		if width > 0 {
			scale.Jump(min(1, previous/width))
			scale.Stop()
			scale.Set(1)
		}
	})
	return text.Style(InlineOrigin(), ui.LivePose(ui.AnimatedPose{Scale: scale}))
}

// InlineOrigin anchors a scale to the leading edge in the local direction.
func InlineOrigin() s.Attr {
	window := ui.Current()
	return s.Dynamic(func() s.Attr {
		if window.Direction() == ui.RightToLeft {
			return s.Origin(1, .5)
		}
		return s.Origin(0, .5)
	})
}

// TextMorph animates shared glyphs and maintains their footprint through
// exit. Style only the label in configure. The returned box owns its width.
func TextMorph(read func() string, anim ui.Animation, configure func(ui.Element)) ui.Element {
	value := ui.NewMemo(read)
	box := ui.Box().BaseStyle(
		s.Width(s.Fit), s.Overflow(s.Clip), s.NoShrink(true),
		ui.Animate(&ui.Transition{Animation: anim, Width: true}),
	)
	box.Children(func() {
		label := ui.Text(value).BaseStyle(s.NoWrap(true))
		if configure != nil {
			configure(label)
		}
		label.ContentTransition(ui.ContentTransition{Morph: true, Animation: anim})
		FitLabel(label, value.Get, anim)
		// Outgoing glyphs still paint at their original coordinates.
		moving := label.Transitioning()
		previous := ui.NewSignal(float32(0))
		ui.Watch(value.Get, func(_, _ string) { previous.Set(box.LayoutBounds().W) })
		ui.AfterFrame(func() {
			if previous.Peek() > 0 && !moving.Peek() {
				previous.Set(0)
			}
		})
		box.Style(s.MinWidth(previous))
	})
	return box
}
