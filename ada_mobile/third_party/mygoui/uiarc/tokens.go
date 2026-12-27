// Package uiarc styles headless controls and composes native MyGo views. Create them in a
// window view and keep application state in caller-owned signals.
package uiarc

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Accent uint8

const (
	Neutral Accent = iota
	Violet
	Blue
	Green
	Amber
	Orange
	Coral
	Rose
)

func (accent Accent) String() string {
	names := [...]string{"Neutral", "Violet", "Blue", "Green", "Amber", "Orange", "Coral", "Rose"}
	if int(accent) < len(names) {
		return names[accent]
	}
	return fmt.Sprintf("Accent(%d)", accent)
}

type Tones struct {
	Teal, Sky, Orchid, Violet, Rose, Amber, Green s.Color
}

// ControlTokens holds uiarc's selection control tokens (--control-*).
type ControlTokens struct {
	On, Glyph, Track, TrackHover, Thumb, ThumbOn, Fill s.Color
	OnSubtle                                           s.Color
	ThumbShadow                                        [3]s.BoxShadow
}

// ThumbShadowAttr returns a style attribute applying the 3-layer thumb shadow without heap allocations.
func (control ControlTokens) ThumbShadowAttr() s.Attr {
	return s.Shadow(control.ThumbShadow[0], control.ThumbShadow[1], control.ThumbShadow[2])
}

// ShadowTokens holds uiarc's 3-tier elevation shadows.
type ShadowTokens struct {
	Resting  [1]s.BoxShadow
	Raised   [2]s.BoxShadow
	Floating [2]s.BoxShadow
}

func twoLayerShadowAttr(layers [2]s.BoxShadow) s.Attr {
	if layers[1].Color.A == 0 {
		return s.Shadow(layers[0])
	}
	return s.Shadow(layers[0], layers[1])
}

// RestingAttr returns the resting shadow attribute.
func (shadows ShadowTokens) RestingAttr() s.Attr { return s.Shadow(shadows.Resting[0]) }

// RaisedAttr returns the raised shadow attribute.
func (shadows ShadowTokens) RaisedAttr() s.Attr { return twoLayerShadowAttr(shadows.Raised) }

// FloatingAttr returns the floating shadow attribute.
func (shadows ShadowTokens) FloatingAttr() s.Attr { return twoLayerShadowAttr(shadows.Floating) }

// RadiusTokens holds uiarc's corner radius scale in DIPs.
type RadiusTokens struct {
	Control, Panel, Surface, Pill float32
	Checkbox, Badge               float32
}

// Inner returns the concentric inner radius for a container padded by pad.
func (RadiusTokens) Inner(outer, pad float32) float32 { return max(outer-pad, 0) }

// ControlHeightTokens holds uiarc's sm/md/lg control heights in DIPs.
type ControlHeightTokens struct {
	Small, Medium, Large float32
}

// TypographyTokens holds uiarc's type scale, tracking, leading, and restrained weights.
type TypographyTokens struct {
	XS, SM, Base, LG, XL, XL2, XL3, XL4, XL5 float32
	TrackingDisplay, TrackingBody            float32
	LeadingDisplay, LeadingBody              float32
	BodyWeight, LabelWeight, HeadingWeight   s.Weight
}

var (
	// Radii matches uiarc/registry/foundation.css (--radius-*).
	Radii = RadiusTokens{Control: 18, Panel: 26, Surface: 34, Pill: 9999, Checkbox: 5, Badge: 6}
	// ControlHeights matches uiarc/registry/foundation.css (--control-height-*).
	ControlHeights = ControlHeightTokens{Small: 36, Medium: 44, Large: 50}
	// TypeScale matches uiarc/registry/foundation.css (--text-*, --tracking-*, --leading-*).
	TypeScale = TypographyTokens{
		XS: 12, SM: 14, Base: 16, LG: 18, XL: 22, XL2: 28, XL3: 36, XL4: 52, XL5: 72,
		TrackingDisplay: -0.03, TrackingBody: -0.01,
		LeadingDisplay: 1.1, LeadingBody: 1.4,
		BodyWeight: s.Regular, LabelWeight: s.Medium, HeadingWeight: s.Medium,
	}
)

type Tokens struct {
	Background, Surface, SurfaceRaised, SurfaceMuted     s.Color
	SurfaceHover                                         s.Color
	BorderSubtle, Border, BorderStrong                   s.Color
	Foreground, TextSecondary, TextMuted                 s.Color
	Accent, AccentStrong, AccentSubtle, AccentForeground s.Color
	AccentBorder                                         s.Color
	Control                                              ControlTokens
	Focus                                                s.Color
	Success, Warning, Danger, Info                       s.Color
	Tones                                                Tones
	Resting, Raised, Floating                            s.BoxShadow
	Shadows                                              ShadowTokens
	Radius                                               RadiusTokens
	ControlHeight                                        ControlHeightTokens
	Typography                                           TypographyTokens
	Dark                                                 bool
}

func gray(lightness float32) s.Color { return s.Oklch(lightness, 0, 0) }

var neutrals = [...]s.Color{
	gray(1), gray(.99), gray(.978), gray(.958), gray(.915), gray(.84),
	gray(.72), gray(.59), gray(.46), gray(.34), gray(.23), gray(.15),
}

// NeutralScale returns Arc's absolute ramp from white to near-black.
func NeutralScale() [12]s.Color { return neutrals }

func shadow(offset, blur, alpha float32) s.BoxShadow {
	return s.BoxShadow{Y: offset, Blur: blur, Color: s.RGB(0, 0, 0).Alpha(alpha)}
}

func thumbShadow(ringAlpha, nearAlpha, farAlpha float32) [3]s.BoxShadow {
	return [3]s.BoxShadow{
		{Spread: .5, Color: s.RGB(0, 0, 0).Alpha(ringAlpha)},
		{Y: 1, Blur: 2, Color: s.RGB(0, 0, 0).Alpha(nearAlpha)},
		{Y: 2, Blur: 6, Color: s.RGB(0, 0, 0).Alpha(farAlpha)},
	}
}

type accentEntry struct {
	day, dayStrong, daySubtle, dayInk, dayBorder             s.Color
	night, nightStrong, nightSubtle, nightInk, nightBorder   s.Color
	ctrlDayOn, ctrlDayGlyph, ctrlDayThumbOn                  s.Color
	ctrlNightOn, ctrlNightGlyph, ctrlNightThumbOn, ctrlFillN s.Color
}

var accents = [...]accentEntry{
	Neutral: {
		day: gray(.33), dayStrong: gray(.24), daySubtle: gray(.33).Alpha(.10), dayInk: neutrals[0],
		night: gray(.80), nightStrong: gray(.91), nightSubtle: gray(.80).Alpha(.13), nightInk: gray(.19),
		ctrlDayOn: neutrals[10], ctrlDayGlyph: neutrals[0], ctrlDayThumbOn: neutrals[0],
		ctrlNightOn: gray(.93), ctrlNightGlyph: gray(.19), ctrlNightThumbOn: gray(.19), ctrlFillN: gray(.62),
	},
	Violet: {
		day: s.Hex("#7747ff"), dayStrong: s.Hex("#5528ce"), daySubtle: s.Hex("#7747ff").Alpha(.13), dayInk: neutrals[0],
		night: s.Hex("#a78bff"), nightStrong: s.Hex("#c7b7ff"), nightSubtle: s.Hex("#7747ff").Alpha(.22), nightInk: gray(.19),
		ctrlDayOn: s.Hex("#7747ff"), ctrlDayGlyph: neutrals[0], ctrlDayThumbOn: neutrals[0],
		ctrlNightOn: s.Hex("#8a66ff"), ctrlNightGlyph: neutrals[0], ctrlNightThumbOn: neutrals[0], ctrlFillN: s.Hex("#8a66ff"),
	},
	Blue: {
		day: s.Hex("#0562ef"), dayStrong: s.Hex("#074db7"), daySubtle: s.Hex("#0562ef").Alpha(.12), dayInk: neutrals[0],
		night: s.Hex("#6ba3ff"), nightStrong: s.Hex("#a4c7ff"), nightSubtle: s.Hex("#0562ef").Alpha(.22), nightInk: gray(.19),
		ctrlDayOn: s.Hex("#0562ef"), ctrlDayGlyph: neutrals[0], ctrlDayThumbOn: neutrals[0],
		ctrlNightOn: s.Hex("#3b82f6"), ctrlNightGlyph: neutrals[0], ctrlNightThumbOn: neutrals[0], ctrlFillN: s.Hex("#3b82f6"),
	},
	Green: {
		day: s.Hex("#0db879"), dayStrong: s.Hex("#087c54"), daySubtle: s.Hex("#0db879").Alpha(.13), dayInk: s.Hex("#102016"),
		night: s.Hex("#53dca6"), nightStrong: s.Hex("#93efd0"), nightSubtle: s.Hex("#0db879").Alpha(.20), nightInk: gray(.19),
		ctrlDayOn: s.Hex("#10a870"), ctrlDayGlyph: neutrals[0], ctrlDayThumbOn: neutrals[0],
		ctrlNightOn: s.Hex("#1fae78"), ctrlNightGlyph: neutrals[0], ctrlNightThumbOn: neutrals[0], ctrlFillN: s.Hex("#1fae78"),
	},
	Amber: {
		day: s.Hex("#f3ad20"), dayStrong: s.Hex("#9c6300"), daySubtle: s.Hex("#f3ad20").Alpha(.16), dayInk: s.Hex("#20190d"),
		night: s.Hex("#ffcb62"), nightStrong: s.Hex("#ffe0a1"), nightSubtle: s.Hex("#f3ad20").Alpha(.20), nightInk: gray(.19),
		ctrlDayOn: s.Hex("#eda11a"), ctrlDayGlyph: s.Hex("#2a1c03"), ctrlDayThumbOn: neutrals[0],
		ctrlNightOn: s.Hex("#e8a52a"), ctrlNightGlyph: s.Hex("#241803"), ctrlNightThumbOn: neutrals[0], ctrlFillN: s.Hex("#e8a52a"),
	},
	Orange: {
		day: s.Hex("#f48120"), dayStrong: s.Hex("#aa4700"), daySubtle: s.Hex("#f48120").Alpha(.13), dayInk: s.Hex("#17130f"),
		night: s.Hex("#ffad5e"), nightStrong: s.Hex("#ffd0a0"), nightSubtle: s.Hex("#f48120").Alpha(.20), nightInk: s.Hex("#17130f"),
		ctrlDayOn: s.Hex("#f07818"), ctrlDayGlyph: neutrals[0], ctrlDayThumbOn: neutrals[0],
		ctrlNightOn: s.Hex("#ef873a"), ctrlNightGlyph: neutrals[0], ctrlNightThumbOn: neutrals[0], ctrlFillN: s.Hex("#ef873a"),
	},
	Coral: {
		day: s.Hex("#f15f55"), dayStrong: s.Hex("#b92c27"), daySubtle: s.Hex("#f15f55").Alpha(.14), dayInk: s.Hex("#21110f"),
		night: s.Hex("#ff9386"), nightStrong: s.Hex("#ffc1ba"), nightSubtle: s.Hex("#f15f55").Alpha(.20), nightInk: gray(.19),
		ctrlDayOn: s.Hex("#ec564b"), ctrlDayGlyph: neutrals[0], ctrlDayThumbOn: neutrals[0],
		ctrlNightOn: s.Hex("#ec6a60"), ctrlNightGlyph: neutrals[0], ctrlNightThumbOn: neutrals[0], ctrlFillN: s.Hex("#ec6a60"),
	},
	Rose: {
		day: s.Hex("#ed4e9d"), dayStrong: s.Hex("#ae2570"), daySubtle: s.Hex("#ed4e9d").Alpha(.14), dayInk: s.Hex("#250f1b"),
		night: s.Hex("#ff8bc5"), nightStrong: s.Hex("#ffc0df"), nightSubtle: s.Hex("#ed4e9d").Alpha(.20), nightInk: gray(.19),
		ctrlDayOn: s.Hex("#e64494"), ctrlDayGlyph: neutrals[0], ctrlDayThumbOn: neutrals[0],
		ctrlNightOn: s.Hex("#e457a0"), ctrlNightGlyph: neutrals[0], ctrlNightThumbOn: neutrals[0], ctrlFillN: s.Hex("#e457a0"),
	},
}

func init() {
	for i := range accents {
		accents[i].dayBorder = light.Border.MixOklab(accents[i].day, .42)
		accents[i].nightBorder = dark.Border.MixOklab(accents[i].night, .42)
	}
	light = applyAccent(light, Neutral)
	dark = applyAccent(dark, Neutral)
}

func withBaseTokens(tokens Tokens) Tokens {
	tokens.Success, tokens.Warning = tokens.Tones.Green, tokens.Tones.Amber
	tokens.Danger, tokens.Info = tokens.Tones.Rose, tokens.Tones.Sky
	tokens.Resting = tokens.Shadows.Resting[0]
	tokens.Raised = tokens.Shadows.Raised[0]
	tokens.Floating = tokens.Shadows.Floating[0]
	tokens.Radius = Radii
	tokens.ControlHeight = ControlHeights
	tokens.Typography = TypeScale
	return tokens
}

var light = withBaseTokens(Tokens{
	Background: neutrals[0], Surface: neutrals[0], SurfaceRaised: neutrals[0],
	SurfaceMuted: neutrals[2], SurfaceHover: neutrals[2],
	BorderSubtle: gray(.965), Border: gray(.935), BorderStrong: gray(.82),
	Foreground: neutrals[11], TextSecondary: neutrals[8], TextMuted: neutrals[7],
	Focus: neutrals[8],
	Control: ControlTokens{
		Track: gray(.895), TrackHover: gray(.86), Thumb: neutrals[0],
		ThumbShadow: thumbShadow(.07, .14, .06),
	},
	Tones: Tones{
		Teal: s.Oklch(.50, .095, 182), Sky: s.Oklch(.51, .11, 240), Orchid: s.Oklch(.52, .17, 322),
		Violet: s.Oklch(.51, .16, 290), Rose: s.Oklch(.53, .18, 10),
		Amber: s.Oklch(.55, .12, 68), Green: s.Oklch(.50, .12, 162),
	},
	Shadows: ShadowTokens{
		Resting:  [1]s.BoxShadow{shadow(1, 2, .035)},
		Raised:   [2]s.BoxShadow{shadow(6, 18, .065), shadow(1, 3, .035)},
		Floating: [2]s.BoxShadow{shadow(20, 48, .105), shadow(3, 10, .045)},
	},
})

var dark = withBaseTokens(Tokens{
	Dark:       true,
	Background: gray(.19), Surface: gray(.215), SurfaceRaised: gray(.24),
	SurfaceMuted: gray(.26), SurfaceHover: gray(.26),
	BorderSubtle: gray(.25), Border: gray(.29), BorderStrong: gray(.40),
	Foreground: gray(.96), TextSecondary: gray(.77), TextMuted: gray(.64),
	Focus: gray(.77),
	Control: ControlTokens{
		Track: gray(.33), TrackHover: gray(.37), Thumb: gray(.97),
		ThumbShadow: thumbShadow(.30, .35, .20),
	},
	Tones: Tones{
		Teal: s.Oklch(.79, .13, 182), Sky: s.Oklch(.79, .095, 236), Orchid: s.Oklch(.76, .15, 322),
		Violet: s.Oklch(.74, .125, 290), Rose: s.Oklch(.71, .155, 8),
		Amber: s.Oklch(.83, .12, 78), Green: s.Oklch(.79, .14, 162),
	},
	Shadows: ShadowTokens{
		Resting:  [1]s.BoxShadow{shadow(1, 2, .18)},
		Raised:   [2]s.BoxShadow{shadow(8, 22, .22), {}},
		Floating: [2]s.BoxShadow{shadow(22, 55, .34), {}},
	},
})

func applyAccent(palette Tokens, accent Accent) Tokens {
	colors := accents[accent]
	if palette.Dark {
		palette.Accent, palette.AccentStrong = colors.night, colors.nightStrong
		palette.AccentSubtle, palette.AccentForeground = colors.nightSubtle, colors.nightInk
		palette.AccentBorder = colors.nightBorder
		palette.Control.On, palette.Control.Glyph = colors.ctrlNightOn, colors.ctrlNightGlyph
		palette.Control.ThumbOn, palette.Control.Fill = colors.ctrlNightThumbOn, colors.ctrlFillN
	} else {
		palette.Accent, palette.AccentStrong = colors.day, colors.dayStrong
		palette.AccentSubtle, palette.AccentForeground = colors.daySubtle, colors.dayInk
		palette.AccentBorder = colors.dayBorder
		palette.Control.On, palette.Control.Glyph = colors.ctrlDayOn, colors.ctrlDayGlyph
		palette.Control.ThumbOn, palette.Control.Fill = colors.ctrlDayThumbOn, colors.ctrlDayOn
	}
	palette.Control.OnSubtle = palette.Control.On.Alpha(.10)
	return palette
}

// Palette returns independent, concrete colors for custom drawing or editing.
// In styles prefer s.Palette, CurrentTokens, or TokensOf, which follow the active theme.
func Palette(isDark bool, accent Accent) Tokens {
	if isDark {
		return applyAccent(dark, accent)
	}
	return applyAccent(light, accent)
}

func isBrightInk(color s.Color) bool {
	return 299*int(color.R)+587*int(color.G)+114*int(color.B) > 128000
}

// TokensOf resolves any *ui.Theme (including Painter.Theme() or ui.Current().Theme())
// back to full uiarc Tokens with zero allocations.
func TokensOf(theme *ui.Theme) Tokens {
	if theme == nil {
		return Palette(false, Neutral)
	}
	accent := Neutral
	matched := false
	resolvedAccent := theme.Resolve(theme.Accent)
	for i := range accents {
		candidate := accents[i].day
		if theme.Dark {
			candidate = accents[i].night
		}
		if resolvedAccent == candidate {
			accent = Accent(i)
			matched = true
			break
		}
	}
	tokens := Palette(theme.Dark, accent)
	if !matched {
		tokens.Accent = resolvedAccent
		tokens.AccentStrong = theme.Resolve(theme.AccentHover)
		if !tokens.AccentStrong.IsSet() {
			tokens.AccentStrong = resolvedAccent
		}
		if theme.AccentText.IsSet() {
			tokens.AccentForeground = theme.Resolve(theme.AccentText)
		}
		if theme.Dark {
			tokens.AccentSubtle = resolvedAccent.Alpha(.20)
		} else {
			tokens.AccentSubtle = resolvedAccent.Alpha(.13)
		}
		tokens.Control.On = resolvedAccent
		tokens.Control.Fill = resolvedAccent
		if isBrightInk(resolvedAccent) {
			tokens.Control.Glyph = neutrals[11]
		} else {
			tokens.Control.Glyph = neutrals[0]
		}
		tokens.Control.ThumbOn = neutrals[0]
		tokens.Control.OnSubtle = resolvedAccent.Alpha(.10)
	}
	base := tokens
	if theme.Background.IsSet() {
		tokens.Background = theme.Resolve(theme.Background)
	}
	if theme.Surface.IsSet() {
		tokens.Surface = theme.Resolve(theme.Surface)
	} else if theme.Background.IsSet() && tokens.Background != base.Background {
		tokens.Surface = tokens.Background
	}
	if theme.SurfaceHover.IsSet() {
		tokens.SurfaceHover = theme.Resolve(theme.SurfaceHover)
	}
	if theme.Text.IsSet() {
		tokens.Foreground = theme.Resolve(theme.Text)
	}
	if theme.TextMuted.IsSet() {
		tokens.TextMuted = theme.Resolve(theme.TextMuted)
	}
	if theme.Border.IsSet() {
		tokens.Border = theme.Resolve(theme.Border)
		tokens.AccentBorder = tokens.Border.MixOklab(tokens.Accent, .42)
	}
	if theme.BorderStrong.IsSet() {
		tokens.BorderStrong = theme.Resolve(theme.BorderStrong)
	}
	customSurface := tokens.Background != base.Background || tokens.Surface != base.Surface
	if customSurface {
		mutedMix := float32(.04)
		if theme.Dark {
			mutedMix = .06
		}
		if !theme.SurfaceHover.IsSet() {
			tokens.SurfaceHover = tokens.Surface.MixOklab(tokens.Foreground, mutedMix)
		}
		if theme.SurfaceHover.IsSet() && tokens.SurfaceHover != tokens.Surface {
			tokens.SurfaceMuted = tokens.SurfaceHover
		} else {
			tokens.SurfaceMuted = tokens.Surface.MixOklab(tokens.Foreground, mutedMix)
		}
		if theme.Dark {
			tokens.SurfaceRaised = tokens.Surface.MixOklab(tokens.Foreground, .045)
		} else {
			tokens.SurfaceRaised = tokens.Surface.MixOklab(neutrals[0], .45)
		}
		tokens.Control.Track = tokens.Surface.MixOklab(tokens.Foreground, .14)
		tokens.Control.TrackHover = tokens.Surface.MixOklab(tokens.Foreground, .20)
	}
	if tokens.Border != base.Border || customSurface {
		if !theme.Border.IsSet() {
			tokens.Border = tokens.Surface.MixOklab(tokens.Foreground, .16)
			tokens.AccentBorder = tokens.Border.MixOklab(tokens.Accent, .42)
		}
		tokens.BorderSubtle = tokens.Surface.MixOklab(tokens.Border, .55)
		if !theme.BorderStrong.IsSet() {
			tokens.BorderStrong = tokens.Border.MixOklab(tokens.Foreground, .22)
		}
	}
	if tokens.Foreground != base.Foreground || customSurface {
		tokens.TextSecondary = tokens.Foreground.MixOklab(tokens.Surface, .28)
		if !theme.TextMuted.IsSet() {
			tokens.TextMuted = tokens.Foreground.MixOklab(tokens.Surface, .48)
		}
	}
	if theme.Focus.IsSet() {
		tokens.Focus = theme.Resolve(theme.Focus)
	}
	if theme.Danger.IsSet() {
		tokens.Danger = theme.Resolve(theme.Danger)
	}
	if theme.Warning.IsSet() {
		tokens.Warning = theme.Resolve(theme.Warning)
	}
	if theme.Success.IsSet() {
		tokens.Success = theme.Resolve(theme.Success)
	}
	return tokens
}

// Theme maps tokens to native roles. Hover and press move away from the ink
// to preserve label contrast even on lighter accents with dark labels.
func (tokens Tokens) Theme() *ui.Theme {
	theme := ui.LightTheme()
	if tokens.Dark {
		theme = ui.DarkTheme()
	}
	theme.Background, theme.Surface = tokens.Background, tokens.Surface
	theme.SurfaceHover, theme.SurfacePressed = tokens.SurfaceHover, tokens.Surface.Mix(tokens.Foreground, .10)
	theme.Text, theme.TextMuted = tokens.Foreground, tokens.TextMuted
	theme.Border, theme.BorderStrong = tokens.Border, tokens.BorderStrong
	theme.Accent, theme.AccentText = tokens.Accent, tokens.AccentForeground
	theme.InactiveAccent = tokens.TextMuted
	edge := neutrals[0]
	if isBrightInk(tokens.AccentForeground) {
		edge = neutrals[11]
	}
	theme.AccentHover, theme.AccentPressed = tokens.Accent.Mix(edge, .08), tokens.Accent.Mix(edge, .16)
	selectionAlpha := float32(.22)
	if tokens.Dark {
		selectionAlpha = .24
	}
	theme.Focus, theme.Selection = tokens.Focus, tokens.Accent.Alpha(selectionAlpha)
	theme.FocusRingWidth, theme.FocusRingOffset = 2, 2
	theme.Danger, theme.Warning, theme.Success = tokens.Danger, tokens.Warning, tokens.Success
	theme.Inverse, theme.InverseText = tokens.Foreground, tokens.Background
	theme.FontSize, theme.Radius, theme.Spacing = TypeScale.SM, 6, 4
	return theme
}
