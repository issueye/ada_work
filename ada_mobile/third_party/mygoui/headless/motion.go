package headless

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Motion describes how a part appears, changes and leaves.
// Enter and Exit contain plain constant properties,
// e.g. s.Of(s.Opacity(0), s.Y(6)). Presets return independent values.
type Motion struct {
	Transition  ui.Transition
	Enter, Exit s.Attr
}

// Attr captures the motion for use in Element.Style. MyGo drives the frames
// and removes exiting elements from input and accessibility immediately.
// Use Apply to replace a built-in preset, or ui.Animate(nil) to disable it.
func (m Motion) Attr() s.Attr {
	animation := ui.Animate(&m.Transition)
	var enter, exit s.Attr
	if m.Enter != (s.Attr{}) {
		enter = s.Enter(m.Enter)
	}
	if m.Exit != (s.Attr{}) {
		exit = s.Exit(m.Exit)
	}
	return s.Of(animation, enter, exit)
}

// Apply replaces a part's running preset before its first frame. MyGo starts
// Enter as soon as the base style is installed. Stop that track first so a
// custom duration or pose governs the entire entry, including its first frame.
// Call Apply in the part builder, before the element is laid out.
func (m Motion) Apply(el ui.Element) ui.Element {
	el.Style(ui.Animate(nil))
	// MyGo merges individual state properties over the base, so explicitly
	// reset the properties a preset may have supplied.
	enter, exit := s.Enter(), s.Exit()
	if m.Enter != (s.Attr{}) {
		enter = s.Enter(restPose, m.Enter)
	}
	if m.Exit != (s.Attr{}) {
		exit = s.Exit(restPose, m.Exit)
	}
	return el.Style(ui.Animate(&m.Transition), enter, exit)
}

func timedMotion(in, out time.Duration, enter, exit s.Attr) Motion {
	return Motion{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: in, Ease: ui.EaseOut},
			ExitDuration: out,
			ExitEase:     ui.EaseIn,
			Opacity:      true,
		},
		Enter: enter, Exit: exit,
	}
}

// FadeMotion fades content in place, including under reduced motion.
func FadeMotion() Motion {
	return timedMotion(160*time.Millisecond, 120*time.Millisecond, s.Opacity(0), s.Opacity(0))
}

// PopupMotion follows the anchor when MyGo flips a popup to the other side.
func PopupMotion() Motion {
	m := timedMotion(160*time.Millisecond, 110*time.Millisecond,
		s.Of(s.Opacity(0), s.Y(-5), s.Scale(.98)),
		s.Of(s.Opacity(0), s.Y(-3), s.Scale(.99)))
	m.Transition.Flip = true
	return m
}

// DialogMotion lifts a dialog gently into place.
func DialogMotion() Motion {
	return timedMotion(200*time.Millisecond, 140*time.Millisecond,
		s.Of(s.Opacity(0), s.Y(8), s.Scale(.97)),
		s.Of(s.Opacity(0), s.Y(4), s.Scale(.985)))
}

// DrawerMotion travels one drawer extent in the dismissal direction.
// Only entry and exit translate the panel. Drag updates stay under the finger.
func DrawerMotion(direction SwipeDirection) Motion {
	offset := direction.sign() * 100
	move := s.TranslatePercent(0, offset)
	if direction.axis() == s.Horizontal {
		move = s.TranslatePercent(offset, 0)
	}
	pose := s.Of(s.Opacity(0), move)
	return timedMotion(240*time.Millisecond, 180*time.Millisecond, pose, pose)
}

// Show builds content while visible. If it returns during an exit, MyGo
// resumes the same elements and their animations from the current frame.
func Show(visible func() bool, build func()) {
	ui.For(func() []bool {
		if visible() {
			return []bool{true}
		}
		return nil
	}, func(key bool) bool { return key }, func(bool) { build() })
}

// DisclosureMotion animates the natural extent of a collapsible panel.
func DisclosureMotion() Motion {
	pose := s.Of(s.Collapse(true), s.Opacity(0))
	return timedMotion(200*time.Millisecond, 160*time.Millisecond, pose, pose)
}

// ControlMotion interpolates state styles such as Hover, Pressed and Checked.
// It imposes no colors, dimensions or resting pose.
func ControlMotion() Motion {
	return Motion{Transition: ui.Transition{
		Animation: ui.Animation{Duration: 120 * time.Millisecond, Oklab: true},
		Colors:    true, Opacity: true, Pose: true, Shadow: true, Radius: true,
	}}
}

// IndicatorMotion reveals a check mark or other conditional decoration.
func IndicatorMotion() Motion {
	pose := s.Of(s.Opacity(0), s.Scale(.8))
	m := timedMotion(140*time.Millisecond, 100*time.Millisecond, pose, pose)
	m.Transition.Pose = true
	return m
}

// PositionMotion follows layout changes, e.g. a switch thumb changing ends.
func PositionMotion() Motion {
	m := ControlMotion()
	m.Transition.Position = true
	m.Transition.Animation = ui.Animation{Spring: ui.SpringOptions{Duration: 240 * time.Millisecond}, Oklab: true}
	return m
}

// ProgressMotion smooths changes in the length of a determinate fill.
func ProgressMotion() Motion {
	return Motion{Transition: ui.Transition{
		Animation: ui.Animation{Duration: 180 * time.Millisecond},
		Width:     true, Height: true, Colors: true, Pose: true,
	}}
}

// TooltipMotion fades a small hint without adding to its hover delay.
func TooltipMotion() Motion {
	return timedMotion(120*time.Millisecond, 90*time.Millisecond, s.Opacity(0), s.Opacity(0))
}

// ToastMotion settles a notification into its place in the stack.
func ToastMotion() Motion {
	m := timedMotion(200*time.Millisecond, 140*time.Millisecond,
		s.Of(s.Opacity(0), s.Y(8)), s.Opacity(0))
	m.Transition.Position = true
	return m
}

// AnimatedNumber follows a reactive value without rounding its endpoints to
// float32. Use the returned function in text or a custom drawing. Non-finite
// inputs display as zero. Keep the original signal for logic and accessibility.
func AnimatedNumber(value func() float64, animation ui.Animation) func() float64 {
	target := func() float64 {
		n := value()
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0
		}
		return n
	}
	to := ui.Untrack(target)
	from := to
	phase := ui.NewAnimated(1, animation)
	current := func() float64 {
		t := float64(phase.Get())
		return from*(1-t) + to*t
	}
	ui.Watch(target, func(next, _ float64) {
		if next == to {
			return
		}
		from, to = current(), next
		phase.Jump(0)
		phase.Set(1)
	})
	return current
}

var (
	restPose         = s.Of(s.Pose(s.Transform{}), s.Collapse(false), s.Opacity(1))
	fadeMotion       = FadeMotion().Attr()
	disclosureMotion = DisclosureMotion().Attr()
	controlMotion    = ControlMotion().Attr()
	progressMotion   = ProgressMotion().Attr()
	toastMotion      = ToastMotion().Attr()
)
