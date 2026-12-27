package headless

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// RangeSliderParts exposes the track container and its minimum and maximum
// thumbs in logical order. Callers supply heights and paint.
type RangeSliderParts struct {
	Root     ui.Element
	Thumbs   [2]ui.Element
	dragging *ui.Signal[int]
}

// ActiveThumb reports the pressed thumb (minimum 0, maximum 1), or -1 at
// rest. Coincident thumbs start on the maximum until drag direction is known.
func (r RangeSliderParts) ActiveThumb() int {
	switch index := r.dragging.Get(); index {
	case rangeIdle:
		return -1
	case rangeOverlap:
		return 1
	default:
		return index
	}
}

const (
	rangeIdle    = -1
	rangeOverlap = -2
	rangeTrack   = -3
)

// RangeSlider positions two equal-width thumbs within Root. Pressing the track
// moves the nearer thumb. When both coincide, drag direction selects one.
// A nonpositive step allows continuous dragging and 1% keyboard increments.
func RangeSlider(low, high *ui.Signal[float64], label string, lo, hi, step float64, thumbWidth float32) RangeSliderParts {
	keyStep := step
	if keyStep <= 0 {
		keyStep = (hi - lo) / 100
	}

	el := ui.Box().Role(ui.RoleGroup)
	if label != "" {
		el.Label(label)
	}
	vals := [2]*ui.Signal[float64]{low, high}
	bounds := func(k int) (float64, float64) {
		if k == 0 {
			return lo, high.Peek()
		}
		return low.Peek(), hi
	}
	set := func(k int, v float64) {
		from, to := bounds(k)
		snapped := displaySnap(max(lo, min(v, hi)), lo, hi, step)
		vals[k].Set(max(from, min(snapped, to)))
	}

	var thumbs [2]ui.Element
	active := ui.NewSignal(rangeIdle)
	var pressX float32
	var pressValue float64

	valueAt := func(wx float32, box ui.Rect) float64 {
		x := wx - box.X
		if rightToLeft(el) {
			x = box.W - x
		}
		f := float64(max(0, min((x-thumbWidth/2)/max(box.W-thumbWidth, 1), 1)))
		return lo + f*(hi-lo)
	}

	drag := func(kind ui.PointerEventKind, k int, wx float32) {
		dragging := active.Peek()
		switch kind {
		case ui.PointerRelease, ui.PointerCancel:
			active.Set(rangeIdle)
			return
		case ui.PointerPress:
			dragging, pressX = k, wx
			if k == rangeTrack {
				v := valueAt(wx, el.Bounds())
				l, h := low.Peek(), high.Peek()
				dragging = 0
				if math.Abs(v-h) < math.Abs(v-l) || v > h {
					dragging = 1
				}
				set(dragging, v)
			}
			active.Set(dragging)
			// Preserve the grab point even for a press near a thumb's edge.
			if dragging == rangeOverlap {
				pressValue = high.Peek()
				thumbs[1].Focus()
			} else {
				pressValue = vals[dragging].Peek()
				thumbs[dragging].Focus()
			}
			return
		case ui.PointerMove:
			if dragging == rangeIdle {
				return
			}
		default:
			return
		}
		delta := wx - pressX
		if rightToLeft(el) {
			delta = -delta
		}
		if dragging == rangeOverlap {
			if delta == 0 {
				return
			}
			dragging = 0
			if delta > 0 {
				dragging = 1
			}
			active.Set(dragging)
		}
		if k == rangeTrack {
			set(dragging, valueAt(wx, el.Bounds()))
		} else {
			length := max(el.Bounds().W-thumbWidth, 1)
			set(dragging, pressValue+float64(delta)/float64(length)*(hi-lo))
		}
		thumbs[dragging].Focus()
	}

	pointer := func(which int) func(ui.PointerEvent) {
		return func(ev ui.PointerEvent) {
			if ev.Button != 0 && (ev.Kind == ui.PointerPress || ev.Kind == ui.PointerMove) {
				return
			}
			k := which
			if k >= 0 && ev.Kind == ui.PointerPress {
				// The topmost hit target can cover the other thumb's center.
				x := ev.Window.X
				a, b := thumbs[0].Bounds().Center().X, thumbs[1].Bounds().Center().X
				if low.Peek() == high.Peek() {
					k = rangeOverlap
				} else if math.Abs(float64(x-a)) < math.Abs(float64(x-b)) {
					k = 0
				} else {
					k = 1
				}
			}
			drag(ev.Kind, k, ev.Window.X)
		}
	}
	el.OnPointer(pointer(rangeTrack))
	el.Children(func() {
		rail := ui.Box().BaseStyle(s.Position(s.Absolute), s.InsetStart(0), s.Top(0), s.InsetEnd(thumbWidth), s.Bottom(0))
		rail.Children(func() {
			for k, suffix := range [2]string{"minimum", "maximum"} {
				sig := vals[k]
				thumbName := suffix
				if label != "" {
					thumbName = label + " " + suffix
				}
				thumb := ui.Box().BaseStyle(s.Position(s.Absolute), s.Width(thumbWidth), controlMotion).Focusable().Role(ui.RoleSlider).Label(thumbName).
					Range(lo, hi, sig.Get).Step(keyStep).
					Style(s.Dynamic(func() s.Attr {
						return s.InsetStart(s.Percent(displayFraction(sig.Get(), lo, hi) * 100))
					}))
				thumb.OnPointer(pointer(k))
				thumb.OnKey(func(ke ui.KeyEvent) bool {
					if ke.Mods != 0 {
						return false
					}
					key := logicalKey(el, ke.Key)
					from, to := bounds(k)
					switch key {
					case ui.KeyLeft, ui.KeyDown:
						set(k, sig.Peek()-keyStep)
					case ui.KeyRight, ui.KeyUp:
						set(k, sig.Peek()+keyStep)
					case ui.KeyHome:
						set(k, from)
					case ui.KeyEnd:
						set(k, to)
					default:
						return false
					}
					return true
				})
				thumbs[k] = thumb
			}
		})
	})

	return RangeSliderParts{Root: el, Thumbs: thumbs, dragging: active}
}
