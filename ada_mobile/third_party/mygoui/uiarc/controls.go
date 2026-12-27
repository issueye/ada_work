package uiarc

import (
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Override applies after component defaults. Use ui.Animate in Style to
// replace transitions, or ui.Animate(nil) to disable them for this instance.
type Override struct {
	Style             []s.Attr
	Leading, Trailing func()
	Content           Slot
}

// Slot replaces or styles the default content without replacing its control.
type Slot struct {
	Style  []s.Attr
	Render func() ui.Element
}

func namedControl(control ui.Element, label string, attrs []s.Attr) ui.Element {
	if label != "" {
		control.Label(label)
	}
	return control.Style(attrs...)
}

func (slot Slot) build(render func() ui.Element) {
	if slot.Render != nil {
		render = slot.Render
	}
	render().Style(slot.Style...)
}

func toggleIcon(override *Override, active *ui.Signal[bool], on, off func() *ui.SVG) {
	if override.Content.Render != nil {
		return
	}
	override.Content.Render = func() ui.Element {
		return ui.Icon(func() *ui.SVG {
			if active.Get() {
				return on()
			}
			return off()
		}).BaseStyle(s.Size(16)).ContentTransition(ui.ContentTransition{Animation: defaults.Spring.Snappy})
	}
}

func labeled[Label ui.StringValue](root ui.Element, label Label, override Override, indicator func()) ui.Element {
	return labelContent(root.Label(label), label, override, indicator)
}

func labelContent[Label ui.StringValue](root ui.Element, label Label, override Override, indicator func()) ui.Element {
	return root.Style(override.Style...).Children(func() {
		if indicator != nil {
			indicator()
		}
		if override.Leading != nil {
			override.Leading()
		}
		if text, ok := any(label).(string); !ok || text != "" || override.Content.Render != nil {
			override.Content.build(func() ui.Element {
				if ok {
					return ui.Text(label).BaseStyle(s.NoWrap(true), s.MaxLines(1))
				}
				value := ui.NewMemo(readStringValue(label))
				return movingLabel(value.Get)
			})
		}
		if override.Trailing != nil {
			override.Trailing()
		}
	})
}

type ButtonVariant uint8

const (
	Primary ButtonVariant = iota
	Secondary
	Ghost
	Danger
)

type Size uint8

const (
	Medium Size = iota
	Small
	Large
)

type ButtonOptions struct {
	Variant  ButtonVariant
	Size     Size
	Override Override
}

var buttonSizes = [...]s.Attr{
	Small:  s.Of(s.MinHeight(ControlHeights.Small), s.Padding(0, 12), s.Radius(Radii.Control)),
	Medium: s.Of(s.MinHeight(ControlHeights.Medium), s.Padding(0, 16), s.Radius(Radii.Control)),
	Large:  s.Of(s.MinHeight(ControlHeights.Large), s.Padding(0, 20), s.Radius(Radii.Control)),
}

var buttonFaces = [...]s.Attr{
	Primary: s.Of(s.Background(s.Palette.Text), s.TextColor(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Text),
		s.Hover(s.Background(s.Palette.Text.Mix(s.Palette.Background, .09))),
		s.Pressed(s.Background(s.Palette.Text.Mix(s.Palette.Background, .16))),
		s.Disabled(s.Opacity(.52))),
	Secondary: s.Of(s.Background(s.Palette.Surface), s.TextColor(s.Palette.Text), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.BorderColor(s.Palette.BorderStrong)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
		s.Disabled(s.Opacity(1), s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.TextMuted))),
	Ghost: s.Of(s.Background(s.Transparent), s.TextColor(s.LightDark(light.TextSecondary, dark.TextSecondary)), s.BorderWidth(1), s.BorderColor(s.Transparent),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.Text)),
		s.Disabled(s.Opacity(1), s.TextColor(s.Palette.TextMuted))),
	Danger: s.Of(s.TextColor(s.Palette.Danger), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.BorderColor(s.Palette.Danger)),
		s.Pressed(s.Background(s.Palette.SurfacePressed), s.BorderColor(s.Palette.Danger)),
		s.Disabled(s.Opacity(1), s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.TextMuted))),
}

// buttonStyle stays free of press scale so menu/picker anchors reusing it never shrink before popups measure them.
var (
	buttonStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Gap(8), s.FontWeight(TypeScale.LabelWeight),
		ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Colors: true, Pose: true, Shadow: true}))
	buttonPress = s.Pressed(s.Scale(.97))
)

func buttonFaceFor(variant ButtonVariant, t Tokens) s.Attr {
	switch variant {
	case Secondary:
		return s.Of(
			s.Background(t.Surface), s.TextColor(t.Foreground), s.BorderColor(t.Border),
			s.Hover(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderStrong), t.Shadows.RestingAttr()),
			s.Pressed(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderStrong)),
			s.Disabled(s.Opacity(1), s.Background(t.SurfaceMuted), s.TextColor(t.TextMuted), s.BorderColor(t.Border), s.Shadow(s.BoxShadow{})),
		)
	case Ghost:
		return s.Of(
			s.Background(s.Transparent), s.TextColor(t.TextSecondary), s.BorderColor(s.Transparent),
			s.Hover(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground)),
			s.Pressed(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground)),
			s.Disabled(s.Opacity(1), s.TextColor(t.TextMuted)),
		)
	case Danger:
		return s.Of(
			s.Background(t.Surface), s.TextColor(t.Danger), s.BorderColor(t.Border),
			s.Hover(s.Background(t.SurfaceMuted), s.BorderColor(t.Danger), s.TextColor(t.Danger)),
			s.Pressed(s.Background(t.SurfaceMuted), s.BorderColor(t.Danger), s.TextColor(t.Danger)),
			s.Disabled(s.Opacity(1), s.Background(t.SurfaceMuted), s.TextColor(t.Danger.MixOklab(t.TextMuted, .28)), s.BorderColor(t.Border)),
		)
	default:
		return s.Of(
			s.Background(t.Foreground), s.TextColor(t.Background), s.BorderColor(t.Foreground),
			s.Hover(s.Background(t.Foreground.Mix(t.Background, .09)), t.Shadows.RestingAttr()),
			s.Pressed(s.Background(t.Foreground.Mix(t.Background, .16))),
			s.Disabled(s.Opacity(.52)),
		)
	}
}

func isIconOnlyButton[Label ui.StringValue](label Label, override Override) bool {
	text, ok := any(label).(string)
	return (ok && text == "") || override.Content.Render != nil
}

func buildButton[Label ui.StringValue](label Label, options ButtonOptions, pressScale bool) ui.Element {
	tokens := CurrentTokens()
	window := ui.Current()
	pressVal := float32(.97)
	if isIconOnlyButton(label, options.Override) {
		pressVal = .95
	}
	transition := buttonStyle
	if _, static := any(label).(string); !static {
		transition = s.Of(buttonStyle, ui.Animate(&ui.Transition{
			Animation: defaults.Spring.Snappy,
			Colors:    true,
			Pose:      true,
			Shadow:    true,
			Width:     true,
		}))
	}
	root := headless.Button(label).BaseStyle(transition, buttonSizes[options.Size], s.Width(s.Fit), s.Height(s.Fit), s.BorderWidth(1)).
		Style(s.Dynamic(func() s.Attr {
			face := buttonFaceFor(options.Variant, tokens())
			if !pressScale {
				return face
			}
			if window.Preferences().ReduceMotion {
				return s.Of(face, s.Pressed(s.Scale(1)))
			}
			return s.Of(face, s.Pressed(s.Scale(pressVal)))
		}))
	return labelContent(root, label, options.Override, nil)
}

func Button[Label ui.StringValue](label Label, options ButtonOptions) ui.Element {
	return buildButton(label, options, true)
}
