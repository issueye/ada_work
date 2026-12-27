package uiarc

import (
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ScrollOrientation selects which axes ScrollArea scrolls along.
type ScrollOrientation uint8

const (
	ScrollVertical ScrollOrientation = iota
	ScrollHorizontal
	ScrollBoth
)

// ScrollAreaEdges reports which edges currently have additional scrolled content beyond them.
type ScrollAreaEdges struct {
	Top, Bottom, Left, Right bool
}

// ScrollAreaOptions configures ScrollArea.
type ScrollAreaOptions struct {
	Label       string
	Orientation ScrollOrientation
	FadeEdges   bool
	FadeSize    float32
	// FadeColor selects a GPU gradient overlay without an offscreen layer when
	// it resolves to the opaque color behind the view. Leave it unset for
	// images or gradients. Unset and translucent colors use a GPU ColorEffect
	// that fades the content itself, revealing the background underneath.
	FadeColor s.Color
	// FadeColorFunc dynamically supplies the opaque background color behind the
	// view when a static s.Palette.* token is insufficient. When set, it takes
	// precedence over FadeColor.
	FadeColorFunc  func() s.Color
	FollowEnd      bool
	HideScrollbars bool
	State          *ui.ScrollState
	OnEdgeChange   func(ScrollAreaEdges)
	Style          []s.Attr
}

const defaultScrollFadeSize float32 = 28

func (o ScrollOrientation) axes() ui.Orientation {
	switch o {
	case ScrollHorizontal:
		return ui.Horizontal
	case ScrollBoth:
		return ui.Horizontal | ui.Vertical
	default:
		return ui.Vertical
	}
}

func scopedScrollFade(size float32, background func() s.Color) headless.ScrollFade {
	if size <= 0 {
		return headless.ScrollFade{}
	}
	theme := currentTheme()
	return headless.ScrollFade{Size: size, Background: func() s.Color { return theme().Resolve(background()) }}
}

// ScrollArea builds a scroll container with overlay scrollbars and optional
// edge fades proportional to the remaining scroll distance. FadeEdges defaults
// to 28 DIPs. A positive FadeSize also enables fading on its own.
func ScrollArea(options ScrollAreaOptions, content func()) ui.Element {
	bg := options.FadeColorFunc
	if bg == nil {
		bg = func() s.Color { return options.FadeColor }
	}
	return scrollArea(options, bg, content)
}

func scrollArea(options ScrollAreaOptions, background func() s.Color, content func()) ui.Element {
	window := ui.Current()
	tokens := CurrentTokens()
	axes := options.Orientation.axes()
	vertical, horizontal := axes&ui.Vertical != 0, axes&ui.Horizontal != 0
	fadeDepth := options.FadeSize
	if fadeDepth <= 0 && options.FadeEdges {
		fadeDepth = defaultScrollFadeSize
	}

	state := options.State
	if state == nil && options.OnEdgeChange != nil {
		state = ui.NewScrollState()
	}
	el := headless.ScrollViewport(state, headless.ScrollAreaOptions{
		Label: options.Label, Orientation: axes, NativeScrollbars: !options.HideScrollbars,
		Fade: scopedScrollFade(fadeDepth, background),
	}).Style(options.Style...)
	if options.FollowEnd {
		el.FollowEnd()
	}
	if !options.HideScrollbars {
		ui.Effect(func() {
			window.Theme()
			t := tokens()
			el.ScrollbarStyle(ui.ScrollbarStyle{
				TrackWidth: 11,
				ThumbWidth: 5,
				Radius:     999,
				MinLength:  28,
				Thumb:      t.Foreground.Alpha(.28),
				Hover:      t.Foreground.Alpha(.48),
				Active:     t.Foreground.Alpha(.62),
			})
		})
	}

	if options.OnEdgeChange != nil {
		ui.Watch(func() ScrollAreaEdges {
			overflow := headless.ScrollOverflow(state, headless.ScrollEdges{})
			return ScrollAreaEdges{
				Top: vertical && overflow.OverflowYStart, Bottom: vertical && overflow.OverflowYEnd,
				Left: horizontal && overflow.OverflowXStart, Right: horizontal && overflow.OverflowXEnd,
			}
		}, func(edges, _ ScrollAreaEdges) { options.OnEdgeChange(edges) })
	}
	if fadeDepth > 0 && !options.HideScrollbars {
		// DrawOver runs after the thumbs. Keep their ends clear of the
		// strongest part of the fade without changing the content box.
		inset := min(float32(10), fadeDepth/2)
		switch options.Orientation {
		case ScrollHorizontal:
			el.ScrollbarInsets(s.Pad(0, inset))
		case ScrollVertical:
			el.ScrollbarInsets(s.Pad(inset, 0))
		case ScrollBoth:
			el.ScrollbarInsets(s.Pad(inset))
		}
	}

	if content != nil {
		el.Children(content)
	}
	return el
}

// FadeScrollEdges adds ScrollArea's vertical overlay to a self-scrolling
// viewport such as a GridView or List. The background must be opaque.
// It owns the element's scroll tracking and DrawOver slot.
func FadeScrollEdges(el ui.Element, background func() s.Color) {
	el.ScrollbarInsets(s.Pad(10, 0))
	headless.FadeScrollEdges(el, nil, ui.Vertical, scopedScrollFade(defaultScrollFadeSize, background))
}
