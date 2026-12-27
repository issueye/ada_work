package headless

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// NavigationStackParts exposes the native router view and its desktop controls.
// Bar and Title are absent when the system owns the navigation bar.
type NavigationStackParts struct {
	Root, Bar, Title, View ui.Element
}

// NavigationStack keeps history, page lifetimes, gestures and shortcuts on router.
// Set router.SystemStack before mounting a phone's main stack. Call route.Title
// in page to name each entry. Drag the title toward the trailing edge to go back.
func NavigationStack(router *ui.Router, label string, page func(*ui.Route)) NavigationStackParts {
	stack := NavigationStackParts{Root: ui.Column().BaseStyle(s.Grow(1), s.MinHeight(0), s.MinWidth(0))}
	stack.Root.Children(func() {
		if !router.InSystemStack() {
			stack.Bar = ui.Row().Role(ui.RoleNavigation).Label(label).
				BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true))
			stack.Bar.Children(func() {
				ui.BackButton(router)
				ui.ForwardButton(router)
				stack.Title = ui.Text(router.Title).Role(ui.RoleHeading).Level(2).
					BaseStyle(s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				InteractiveBack(stack.Title, router)
			})
		}
		stack.View = router.View(func(route *ui.Route) {
			if router.Transition == ui.PageAuto {
				route.Transition(ui.PageSlide)
			}
			page(route)
		})
	})
	return stack
}

// InteractiveBack binds a dedicated drag surface to the router's native back
// gesture. A drag across half the surface in reading direction commits it.
func InteractiveBack(handle ui.Element, router *ui.Router) {
	var drag *ui.BackGesture
	var start, width float32
	cancel := func() {
		drag.Cancel()
		drag = nil
	}
	ui.OnCleanup(cancel)
	ui.Watch(router.Location, func(string, string) { cancel() })
	handle.OnPointer(func(p ui.PointerEvent) {
		if p.Button != 0 && p.Kind != ui.PointerCancel {
			return
		}
		switch p.Kind {
		case ui.PointerPress:
			cancel()
			start, width = p.Window.X, max(1, handle.Bounds().W)
			if rightToLeft(handle) {
				width = -width
			}
			drag = router.BeginBack()
		case ui.PointerMove:
			if drag != nil {
				drag.Update((p.Window.X - start) / width)
			}
		case ui.PointerRelease:
			if drag != nil && (p.Window.X-start)/width >= .5 {
				drag.Finish()
				drag = nil
			} else {
				cancel()
			}
		case ui.PointerCancel:
			cancel()
		}
	})
}

// BreadcrumbOverflow keeps the first and last items visible when a path
// exceeds Limit. Render receives the omitted labels in path order. The first
// omitted label is at path index 1.
type BreadcrumbOverflow struct {
	Limit  int
	Render func(labels []string)
}

// Breadcrumb renders a path in reading order. The last item is current.
// Style customizes each link or text item. The optional
// separator runs between items and is hidden from assistive technology.
func Breadcrumb[Path ui.ListValue[string]](path Path, label string, choose func(int), separator func(), style func(item ui.Element, current bool), overflow ...BreadcrumbOverflow) ui.Element {
	var fold BreadcrumbOverflow
	if len(overflow) > 1 {
		panic("headless.Breadcrumb: expected at most one overflow policy")
	}
	if len(overflow) == 1 {
		fold = overflow[0]
		if fold.Limit < 3 || fold.Render == nil {
			panic("headless.Breadcrumb: overflow requires at least three slots and a renderer")
		}
	}
	read := ListReader[string](path)
	return ui.Row().Role(ui.RoleNavigation).Label(label).Children(func() {
		ui.Dynamic(func() {
			items := read()
			for i := 0; i < len(items); i++ {
				if i > 0 && separator != nil {
					ui.Box().AccessHidden(true).Children(separator)
				}
				if i == 1 && fold.Render != nil && len(items) > fold.Limit {
					end := len(items) - fold.Limit + 2
					fold.Render(items[1:end])
					i = end - 1
					continue
				}
				name := items[i]
				current := i == len(items)-1
				var item ui.Element
				if current || choose == nil {
					item = ui.Text(name).Role(ui.RoleText).Label(name)
					if current {
						item.Current(ui.CurrentPage)
					}
				} else {
					item = Button(name).Role(ui.RoleLink).OnClick(func() { choose(i) })
				}
				if style != nil {
					style(item, current)
				}
				if !current && choose != nil {
					item.Children(func() { ui.Text(name).BaseStyle(s.NoWrap(true)) })
				}
			}
		})
	})
}
