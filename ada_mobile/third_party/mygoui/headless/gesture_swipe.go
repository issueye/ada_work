package headless

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SwipeAction is a button behind the row. Render styles and fills the button.
type SwipeAction struct {
	Label   string
	OnClick func()
	Render  func(ui.Element)
}

type SwipeActionsOptions struct {
	// Left and Right are the actions revealed by swiping in that direction.
	Left, Right []SwipeAction
	// Width is the width of each action in DIPs. It defaults to 80.
	Width float32
	// OnActivate handles a tap or keyboard activation of the closed row.
	// Omit it to reveal the first available set of actions.
	OnActivate func()
}

// SwipeActions builds a clipped row. Style the face with an opaque background
// and fill it with noninteractive content. A zero direction closes the row.
func SwipeActions(open *ui.Signal[SwipeDirection], label string, options SwipeActionsOptions, face func(ui.Element)) ui.Element {
	width := options.Width
	if width <= 0 {
		width = 80
	}
	left, right := -float32(len(options.Left))*width, float32(len(options.Right))*width
	rest := func() float32 {
		switch open.Get() {
		case SwipeLeft:
			return left
		case SwipeRight:
			return right
		}
		return 0
	}
	c := ui.Current()
	drag := newSwipeDrag(c, SwipeRight)
	const slop = 5
	drag.bounds = func() (float32, float32) {
		x := ui.Untrack(rest)
		return left - x, right - x
	}
	drag.release = func(pos, velocity float32) {
		if abs32(pos) < slop {
			return
		}
		start := ui.Untrack(rest)
		at := start + pos
		target := at + throwDistance(velocity)
		// A quick flick back to center must not open the opposite actions
		// unless the pointer actually crossed the closed position.
		if start*target < 0 && start*at >= 0 {
			target = 0
		}
		stops := []float32{0, left, right}
		open.Set([]SwipeDirection{0, SwipeLeft, SwipeRight}[nearestIndex(target, stops)])
	}
	offset := func() float32 { return rest() + drag.offset.Get() }
	root := ui.Box().BaseStyle(s.Width(s.Fill), s.NoShrink(true), s.Overflow(s.Clip))
	root.Children(func() {
		button := Button(label).BaseStyle(s.Width(s.Fill), s.ZIndex(1)).Expanded(func() bool { return rest() != 0 })
		closeRow := func() {
			drag.stop()
			open.Set(0)
			button.Focus()
		}
		toggle := func(dir SwipeDirection) bool {
			if open.Peek() != 0 {
				closeRow()
				return true
			}
			if dir == SwipeLeft && left == 0 || dir == SwipeRight && right == 0 {
				return false
			}
			open.Set(dir)
			return true
		}
		root.OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyEscape:
				if open.Peek() == 0 && !drag.swiping.Peek() {
					return false
				}
				closeRow()
			case ui.KeyLeft:
				return toggle(SwipeLeft)
			case ui.KeyRight:
				return toggle(SwipeRight)
			default:
				return false
			}
			return true
		})
		var moved bool
		var startY float32
		drag.on(button).OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress, ui.PointerCancel:
				startY = ev.Window.Y
				moved = false
			case ui.PointerMove:
				dx, dy := abs32(ev.Window.X-drag.start), abs32(ev.Window.Y-startY)
				if !moved && dy >= slop && dy > dx {
					drag.stop()
				}
				moved = moved || max(dx, dy) >= slop
			case ui.PointerRelease:
				// A release inside the button also clicks it in this event.
				if moved {
					c.After(0, func() { moved = false })
				}
			}
		}).OnClick(func() {
			if moved {
				return
			}
			if open.Peek() == 0 && options.OnActivate != nil {
				options.OnActivate()
				return
			}
			if !toggle(SwipeLeft) {
				toggle(SwipeRight)
			}
		})
		face(button)
		settle := &ui.Transition{Animation: ui.Snappy, Pose: true}
		button.Style(s.Dynamic(func() s.Attr {
			if drag.swiping.Get() {
				return s.Of(s.X(offset()), ui.Animate(nil))
			}
			return s.Of(s.X(offset()), ui.Animate(settle))
		}))
		rail := func(dir SwipeDirection, actions []SwipeAction, edge s.Attr) {
			if len(actions) == 0 {
				return
			}
			ui.Show(func() bool { return offset()*dir.sign() > 0 }, func() {
				ui.Row().Style(s.Position(s.Absolute), edge, s.Top(0), s.Bottom(0), s.Align(s.Stretch)).Children(func() {
					for _, action := range actions {
						b := Button(action.Label).OnClick(func() {
							closeRow()
							action.OnClick()
						})
						if action.Render != nil {
							action.Render(b)
						} else {
							b.Children(func() { ui.Text(action.Label) })
						}
						b.Style(s.Width(width))
					}
				})
			})
		}
		rail(SwipeLeft, options.Left, s.Right(0))
		rail(SwipeRight, options.Right, s.Left(0))
	})
	return root
}
