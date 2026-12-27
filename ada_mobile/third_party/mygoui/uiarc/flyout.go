package uiarc

import (
	"github.com/Cyenoch/mygoui/headless"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FlyoutSurfaceOptions describes a structured popover surface inside a native Flyout.
type FlyoutSurfaceOptions struct {
	Title       string
	Description string
	Label       string
	Header      func()
	Body        func()
	Footer      func()
	Style       []s.Attr
}

// FlyoutOptions configures NewFlyout / FlyoutHost.
type FlyoutOptions struct {
	Parent              *mygo.Window
	Tray                *mygo.Tray
	Anchor              mygo.Rectangle
	AnchorFunc          func() mygo.Rectangle
	Placement           mygo.Placement
	Gap                 int
	Width, Height       int
	FitContent          bool
	MinWidth, MinHeight int
	MaxWidth, MaxHeight int
	Focusable           bool
	DismissOnBlur       bool
	Hidden              bool
	Panel               bool
	Vibrancy            mygo.Vibrancy
	CornerRadius        int
	Appearance          *Appearance
	Surface             *FlyoutSurfaceOptions
	Content             mygo.Content
}

// FlyoutHost manages a native OS-level flyout or floating panel window with dynamic
// anchor repositioning before Show and configurable blur-dismissal behavior.
type FlyoutHost = headless.FlyoutHost

// NewFlyout creates a native OS-level flyout (or floating Panel when Panel is true without Parent/Tray).
// Calling Show dynamically refreshes AnchorFunc (or Tray bounds) before presenting so hidden-at-creation
// flyouts never drift onto the primary display center across multi-monitor moves.
func NewFlyout(options FlyoutOptions) (*FlyoutHost, error) {
	radius := options.CornerRadius
	if radius <= 0 {
		radius = int(Radii.Control)
	}
	content := options.Content
	if content == nil {
		surface := options.Surface
		appearance := options.Appearance
		content = ui.View(func() {
			render := func() {
				ui.Current().Root().Style(s.Background(s.Transparent))
				if surface != nil {
					FlyoutSurface(*surface)
				}
			}
			if appearance != nil {
				KitProvider(appearance, render)
			} else {
				render()
			}
		})
	}
	return headless.NewFlyout(headless.FlyoutOptions{
		Parent:        options.Parent,
		Tray:          options.Tray,
		Anchor:        options.Anchor,
		AnchorFunc:    headless.KeepLastFlyoutAnchor(options.Anchor, options.AnchorFunc),
		Placement:     options.Placement,
		Gap:           options.Gap,
		Width:         options.Width,
		Height:        options.Height,
		FitContent:    options.FitContent,
		MinWidth:      options.MinWidth,
		MinHeight:     options.MinHeight,
		MaxWidth:      options.MaxWidth,
		MaxHeight:     options.MaxHeight,
		Focusable:     options.Focusable,
		DismissOnBlur: options.DismissOnBlur,
		Hidden:        options.Hidden,
		Panel:         options.Panel,
		Vibrancy:      options.Vibrancy,
		CornerRadius:  radius,
		Content:       content,
	})
}

// FlyoutAnchor converts an element's committed Bounds from view DIPs into parent-window
// DIPs scaled by the current UI zoom factor, ready for FlyoutOptions.Anchor or SetAnchor.
func FlyoutAnchor(anchor ui.Element) mygo.Rectangle {
	return headless.FlyoutAnchor(anchor)
}

// FlyoutSurface builds a uiarc-aligned elevated popover panel for native flyouts,
// automatically adapting to Vibrancy when active.
func FlyoutSurface(options FlyoutSurfaceOptions) ui.Element {
	tokens := CurrentTokens()
	vibrant := ui.Current().Vibrancy()
	label := options.Label
	if label == "" {
		label = options.Title
	}
	background := func() s.Color {
		if vibrant.Get() {
			return s.Transparent
		}
		return tokens().SurfaceRaised
	}
	panel := ui.Column().BaseStyle(
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0),
		s.Radius(Radii.Control), s.BorderWidth(1), s.Overflow(s.Clip),
	).Style(s.Dynamic(func() s.Attr {
		t := tokens()
		return s.Of(s.Background(background()), s.BorderColor(t.Border), s.TextColor(t.Foreground))
	})).Style(options.Style...)
	if label != "" {
		panel.Label(label)
	}
	if options.Description != "" {
		panel.Description(options.Description)
	}
	return panel.Children(func() {
		scrollArea(ScrollAreaOptions{
			FadeEdges: true,
			Style:     []s.Attr{s.Grow(1), s.Width(s.Fill), s.MinHeight(0)},
		}, background, func() {
			ui.Column().BaseStyle(s.Width(s.Fill), s.Padding(16), s.Gap(12), s.MinWidth(0)).Children(func() {
				if options.Header != nil || options.Title != "" || options.Description != "" {
					ui.Column().BaseStyle(s.Gap(4), s.MinWidth(0)).Children(func() {
						if options.Header != nil {
							options.Header()
							return
						}
						if options.Title != "" {
							ui.Text(options.Title).BaseStyle(s.FontSize(TypeScale.Base), s.FontWeight(TypeScale.HeadingWeight)).
								Style(s.TextColor(func() s.Color { return tokens().Foreground })).
								Role(ui.RoleHeading).Level(3)
						}
						if options.Description != "" {
							ui.Text(options.Description).BaseStyle(s.FontSize(TypeScale.SM)).
								Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
						}
					})
				}
				if options.Body != nil {
					ui.Column().BaseStyle(s.Width(s.Fill), s.MinWidth(0)).Children(options.Body)
				}
				if options.Footer != nil {
					ui.Row().BaseStyle(choiceRow, s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(options.Footer)
				}
			})
		})
	})
}
