package uiarc

import (
	"time"

	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Durations struct{ Instant, Fast, Exit, Standard, Considered time.Duration }
type Easings struct{ Enter, Exit, Standard, InOut ui.Easing }
type Springs struct{ Responsive, Gentle, Snappy, Smooth, Morph ui.Animation }
type Staggers struct{ Char, Word, Line, Item time.Duration }
type Blurs struct{ Subtle, Soft, Text float32 }

type Motion struct {
	Duration Durations
	Ease     Easings
	Spring   Springs
	Stagger  Staggers
	Blur     Blurs
}

const ms = time.Millisecond

var defaults = Motion{
	Duration: Durations{120 * ms, 160 * ms, 180 * ms, 240 * ms, 480 * ms},
	Ease: Easings{
		Enter: ui.CubicBezier(.16, 1, .3, 1), Exit: ui.CubicBezier(.7, 0, .84, 0),
		Standard: ui.CubicBezier(.22, 1, .36, 1), InOut: ui.CubicBezier(.65, 0, .35, 1),
	},
	Spring: Springs{
		Responsive: ui.Animation{Spring: ui.SpringOptions{Stiffness: 520, Damping: 44}},
		Gentle:     ui.Animation{Spring: ui.SpringOptions{Stiffness: 340, Damping: 34}},
		Snappy:     spring(260 * ms), Smooth: spring(400 * ms), Morph: spring(420 * ms),
	},
	Stagger: Staggers{16 * ms, 40 * ms, 80 * ms, 35 * ms},
	Blur:    Blurs{Subtle: 2, Soft: 4, Text: 8},
}

func spring(period time.Duration) ui.Animation {
	return ui.Animation{Spring: ui.SpringOptions{Duration: period, Bounce: 0}}
}

func MotionTokens() Motion { return defaults }

// Scale the incoming label from the space its predecessor actually occupied.
func movingLabel(value func() string) ui.Element {
	text := ui.Text(value).BaseStyle(s.NoWrap(true), s.MaxLines(1), s.NoShrink(true))
	return headless.FitLabel(text, value, defaults.Spring.Snappy)
}
