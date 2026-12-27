package headless

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BottomSheetParts shares the drawer's dismissal policy and controlled detent.
// Dragging the handle resizes the viewport; the body keeps its own scrolling.
type BottomSheetParts struct {
	DialogParts
	drawer *drawerState
}

// BottomSheet accepts ascending fractions of the usable window height.
// Use Drawer for side panels and for mixed DIP and fractional snap points.
func BottomSheet(open *ui.Signal[bool], options DrawerOptions) BottomSheetParts {
	if len(options.SnapPoints) == 0 {
		options.SnapPoints = []float32{.5, .9}
	}
	var last float32
	for _, point := range options.SnapPoints {
		if !(point > last && point <= 1) {
			panic("headless: bottom sheet snap points must increase in (0, 1]")
		}
		last = point
	}
	options.SwipeDirection = SwipeDown
	st := Drawer(open, options).state
	return BottomSheetParts{DialogParts: DialogParts{state: &st.dialogState}, drawer: st}
}

// SnapPoint returns the controlled index, clamped to the available detents.
func (b BottomSheetParts) SnapPoint() int {
	return max(0, min(b.drawer.snapPoint.Get(), len(b.drawer.snapPoints)-1))
}

// SetSnapPoint requests a detent change through the same callback as a drag.
func (b BottomSheetParts) SetSnapPoint(index int) bool {
	return b.drawer.requestSnap(index, ReasonImperative)
}

// Portal lays out the sheet above system bars and the software keyboard.
// Style and populate the handle before adding a scrollable body to the panel.
func (b BottomSheetParts) Portal(build func(backdrop, panel, handle ui.Element)) {
	window := ui.Current()
	safe := window.SafeArea()
	size := window.Size()
	st := b.drawer
	available := func() float32 {
		in := safe.Get()
		return max(0, size.Get().Height-in.Top-in.Bottom)
	}
	st.drawerPortal(func(back, panel ui.Element) {
		back.Style(s.Align(s.Center), s.Justify(s.End), SafePadding(ui.Insets{}))
		height := func() float32 { return available() * st.snapPoints[b.SnapPoint()] }
		drag := st.drag
		var startHeight float32
		var dragged bool
		shown := ui.NewAnimated(ui.Untrack(height), PositionMotion().Transition.Animation)
		ui.Effect(func() {
			if drag.swiping.Get() {
				shown.Jump(max(0, min(available(), startHeight-drag.offset.Get())))
			} else {
				shown.Set(height())
			}
		})
		panel.Style(s.Width(s.Fill), s.Overflow(s.Clip), s.Height(func() float32 {
			return max(0, min(available(), shown.Get()))
		}))
		handle := Button("Resize sheet").Style(s.AlignSelf(s.Center)).OnClick(func() {
			if dragged {
				return
			}
			st.requestSnap((st.snapPoint.Peek()+1)%len(st.snapPoints), ReasonTriggerPress)
		}).OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			index := st.snapPoint.Peek()
			switch k.Key {
			case ui.KeyUp:
				index++
			case ui.KeyDown:
				index--
			case ui.KeyHome:
				index = 0
			case ui.KeyEnd:
				index = len(st.snapPoints) - 1
			default:
				return false
			}
			st.requestSnap(index, ReasonTriggerPress)
			return true
		})
		if !st.noSwipe {
			drag.on(handle).OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress, ui.PointerCancel:
					dragged = false
				case ui.PointerMove:
					const slop = 5
					if drag.swiping.Peek() && abs32(ev.Window.Y-drag.start) >= slop {
						dragged = true
					}
				}
			})
			drag.scale = func() float32 { return startHeight }
			drag.bounds = func() (float32, float32) {
				room := ui.Untrack(available)
				startHeight = max(0, min(room, shown.Peek()))
				return startHeight - room*st.snapPoints[len(st.snapPoints)-1], startHeight
			}
			drag.release = func(pos, velocity float32) {
				if !dragged {
					return
				}
				// MyGo clicks the handle after release if it followed the pointer.
				window.After(0, func() { dragged = false })
				// releaseSnap measures displacement from the controlled detent.
				st.releaseSnap(ui.Untrack(available), ui.Untrack(height)-startHeight+pos, velocity)
			}
			ui.OnCleanup(drag.stop)
		}
		build(back, panel, handle)
	})
}

// SafePadding adds the live system insets to an overlay's own padding.
// Window roots already respect these insets.
func SafePadding(padding ui.Insets) s.Attr {
	safe := ui.Current().SafeArea()
	return s.Dynamic(func() s.Attr {
		in := safe.Get()
		return s.Padding(padding.Top+in.Top, padding.Right+in.Right, padding.Bottom+in.Bottom, padding.Left+in.Left)
	})
}

// ActionSheet shows a vertical group of actions. A refused close leaves the
// action unexecuted. Use the returned drawer for the trigger and dismissal.
func ActionSheet(open *ui.Signal[bool], label string, options DrawerOptions, build func(back, panel ui.Element, action func(string, func()) ui.Element)) DrawerParts {
	options.SwipeDirection = SwipeDown
	sheet := Drawer(open, options)
	sheet.Portal(func(back, panel ui.Element) {
		back.Style(sheet.Dock(s.Center), SafePadding(ui.Insets{}))
		panel.Label(label).FocusGroup(ui.Vertical)
		build(back, panel, func(name string, run func()) ui.Element {
			return Button(name).Style(s.Width(s.Fill)).OnClick(func() {
				if sheet.state.request(false, ReasonClosePress) && run != nil {
					run()
				}
			})
		})
	})
	return sheet
}
