package uiarc

import (
	"fmt"
	"math"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CardOptions configures a structured Card container.
type CardOptions struct {
	Style       []style.Attr
	Heading     Override
	Description string
	Footer      func()
}

// BadgeTone selects the semantic or categorical Oklab tint for badges and tags.
type BadgeTone uint8

const (
	BadgeNeutral BadgeTone = iota
	BadgeInfo
	BadgeSuccess
	BadgeWarning
	BadgeDanger
	BadgeTeal
	BadgeSky
	BadgeOrchid
	BadgeViolet
	BadgeRose
	BadgeAmber
	BadgeGreen
)

// BadgeOptions configures BadgeWith.
type BadgeOptions struct {
	Tone     BadgeTone
	Size     Size
	Outline  bool
	Pill     bool
	Dot      bool
	Override Override
}

// TagOptions configures TagWith.
type TagOptions struct {
	Tone     BadgeTone
	Pill     bool
	OnClose  func()
	Close    Override
	Override Override
}

// KbdOptions configures KbdWith and KbdText.
type KbdOptions struct {
	Subtle   bool
	Override Override
}

// AvatarSize picks a uiarc avatar diameter preset.
type AvatarSize uint8

const (
	AvatarMD AvatarSize = iota // 36 DIPs
	AvatarSM                   // 28 DIPs
	AvatarLG                   // 48 DIPs
	AvatarXL                   // 88 DIPs
)

// AvatarStatus indicates online or offline presence at the avatar's corner.
type AvatarStatus uint8

const (
	AvatarStatusNone AvatarStatus = iota
	AvatarOnline
	AvatarOffline
)

// AvatarOptions configures AvatarWith.
type AvatarOptions struct {
	Size   AvatarSize
	Image  *ui.Bitmap
	Status AvatarStatus
	Style  []style.Attr
}

// AvatarItem describes a member inside AvatarGroup.
type AvatarItem struct {
	Name   string
	Image  *ui.Bitmap
	Status AvatarStatus
}

// AvatarGroupOptions configures AvatarGroup.
type AvatarGroupOptions struct {
	Size  AvatarSize
	Max   int
	Label string
	Style []style.Attr
}

// BadgePlacement anchors a badge or notification dot at one corner of BadgeAnchor.
type BadgePlacement uint8

const (
	BadgeTopRight BadgePlacement = iota
	BadgeTopLeft
	BadgeBottomRight
	BadgeBottomLeft
)

// BadgeAnchorOptions configures BadgeAnchor.
type BadgeAnchorOptions struct {
	Placement BadgePlacement
	Count     *ui.Signal[int]
	Label     string
	Tone      BadgeTone
	Dot       bool
	Max       int
	HideZero  bool
	Style     []style.Attr
}

// StatusDotOptions configures StatusDot.
type StatusDotOptions struct {
	Tone    BadgeTone
	Label   string
	Pulse   bool
	Breathe bool
	Size    float32
	Style   []style.Attr
}

// LinkOptions configures Link.
type LinkOptions struct {
	External bool
	Tone     BadgeTone
	Style    []style.Attr
}

type surfaceVariant uint8

const (
	surfaceBase surfaceVariant = iota
	surfaceRaised
	surfaceMuted
)

var (
	cardFace = style.Of(
		style.Radius(Radii.Panel), style.BorderWidth(1), style.Padding(20), style.Gap(16), style.NoShrink(true),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: defaults.Duration.Fast, Ease: defaults.Ease.Standard}, Colors: true, Shadow: true}),
	)
	cardHeading = style.Of(
		choiceRow, style.Justify(style.SpaceBetween), style.Gap(10),
		style.FontSize(TypeScale.LG), style.FontWeight(TypeScale.HeadingWeight),
	)
	compactInline = style.Of(
		choiceRow, style.Justify(style.Center),
		style.FontWeight(TypeScale.LabelWeight), style.FontFeatures("tnum"),
	)
	kbdBaseFace = style.Of(
		compactInline,
		style.MinWidth(22), style.MinHeight(22), style.Height(22),
		style.Padding(0, 6), style.Gap(3), style.Radius(Radii.Badge), style.BorderWidth(1),
		style.FontSize(TypeScale.XS),
	)
	kbdSubtleFace = style.Of(
		compactInline,
		style.Padding(0), style.Gap(2), style.BorderWidth(0), style.Background(style.Transparent),
		style.FontSize(TypeScale.XS),
	)
)

func buildSurface(variant surfaceVariant, content func(), attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	radius := float32(16)
	if variant == surfaceRaised {
		radius = Radii.Panel
	}
	return ui.Column().
		BaseStyle(style.BorderWidth(1), style.Radius(radius), style.NoShrink(true)).
		Style(style.Dynamic(func() style.Attr {
			t := tokens()
			switch variant {
			case surfaceRaised:
				return style.Of(style.Background(t.SurfaceRaised), style.BorderColor(t.Border), style.TextColor(t.Foreground), t.Shadows.RaisedAttr())
			case surfaceMuted:
				return style.Of(style.Background(t.SurfaceMuted), style.BorderColor(t.BorderSubtle), style.TextColor(t.Foreground))
			default:
				return style.Of(style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground))
			}
		})).
		Style(attrs...).
		Children(content)
}

// Surface renders a standard card-level surface panel.
func Surface(content func(), attrs ...style.Attr) ui.Element {
	return buildSurface(surfaceBase, content, attrs...)
}

// SurfaceRaised renders an elevated surface panel using SurfaceRaised and Raised shadow.
func SurfaceRaised(content func(), attrs ...style.Attr) ui.Element {
	return buildSurface(surfaceRaised, content, attrs...)
}

// SurfaceMuted renders a subtle recessed surface panel using SurfaceMuted and BorderSubtle.
func SurfaceMuted(content func(), attrs ...style.Attr) ui.Element {
	return buildSurface(surfaceMuted, content, attrs...)
}

// Card renders a structured surface card with Medium heading weight, optional description, and footer.
func Card(title string, options CardOptions, content func()) ui.Element {
	tokens := CurrentTokens()
	return ui.Column().BaseStyle(cardFace).
		Style(style.Dynamic(func() style.Attr {
			t := tokens()
			return style.Of(
				style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground),
				t.Shadows.RestingAttr(),
			)
		})).
		Style(options.Style...).
		Children(func() {
			hasHead := title != "" || options.Heading.Leading != nil || options.Heading.Trailing != nil || options.Heading.Content.Render != nil
			if hasHead || options.Description != "" {
				ui.Column().BaseStyle(style.Gap(4), style.MinWidth(0)).Children(func() {
					if hasHead {
						heading := options.Heading
						if heading.Content.Render == nil && title != "" {
							heading.Content.Render = func() ui.Element {
								return ui.Text(title).BaseStyle(style.FontSize(TypeScale.LG), style.FontWeight(TypeScale.HeadingWeight)).
									Style(style.TextColor(func() style.Color { return tokens().Foreground }))
							}
						}
						labeled(ui.Row().BaseStyle(cardHeading), title, heading, nil)
					}
					if options.Description != "" {
						ui.Text(options.Description).BaseStyle(style.FontSize(TypeScale.SM)).
							Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
					}
				})
			}
			if content != nil {
				content()
			}
			if options.Footer != nil {
				options.Footer()
			}
		})
}

func toneColor(t Tokens, tone BadgeTone) style.Color {
	switch tone {
	case BadgeInfo:
		return t.Info
	case BadgeSuccess, BadgeGreen:
		return t.Tones.Green
	case BadgeWarning, BadgeAmber:
		return t.Tones.Amber
	case BadgeDanger, BadgeRose:
		return t.Tones.Rose
	case BadgeTeal:
		return t.Tones.Teal
	case BadgeSky:
		return t.Tones.Sky
	case BadgeOrchid:
		return t.Tones.Orchid
	case BadgeViolet:
		return t.Tones.Violet
	default:
		return t.TextSecondary
	}
}

func badgeColors(t Tokens, tone BadgeTone, outline bool) (bg, fg, mark, border style.Color) {
	base := toneColor(t, tone)
	tint := float32(.10)
	inkMix := float32(.84)
	if t.Dark {
		tint = .12
		inkMix = .94
	} else if tone == BadgeWarning || tone == BadgeAmber {
		// Amber is bright in daylight, so deepen its ink further toward Foreground for AA contrast.
		inkMix = .72
	}
	bg = t.Surface.MixOklab(base, tint)
	fg = t.Foreground.MixOklab(base, inkMix)
	mark = t.Foreground.MixOklab(base, .88)
	border = style.Transparent
	if outline {
		borderMix := float32(.14)
		if t.Dark {
			borderMix = .22
		}
		border = t.Border.MixOklab(base, borderMix)
	}
	return bg, fg, mark, border
}

type badgeMetrics struct {
	height, radius, padX, gap, fontSize, dotSize float32
}

func badgeSizeMetrics(sz Size, pill bool) badgeMetrics {
	m := badgeMetrics{height: 24, radius: Radii.Badge, padX: 10, gap: 5, fontSize: TypeScale.XS, dotSize: 6}
	switch sz {
	case Small:
		m = badgeMetrics{height: 20, radius: 5, padX: 8, gap: 4, fontSize: 11, dotSize: 5}
	case Large:
		m = badgeMetrics{height: 28, radius: 7, padX: 12, gap: 6, fontSize: TypeScale.SM, dotSize: 7}
	}
	if pill {
		m.radius = Radii.Pill
	}
	return m
}

// Badge renders a soft Oklab-tinted neutral badge. Use BadgeWith for tones, outline, dot, or pill shapes.
func Badge[Label ui.StringValue](label Label, override Override) ui.Element {
	return BadgeWith(label, BadgeOptions{Override: override})
}

// BadgeWith renders a uiarc-aligned soft Oklab badge with semantic/categorical tones, outline, pill, or dot.
func BadgeWith[Label ui.StringValue](label Label, options BadgeOptions) ui.Element {
	tokens := CurrentTokens()
	m := badgeSizeMetrics(options.Size, options.Pill)
	padStart := m.padX
	if options.Dot && options.Override.Leading == nil {
		padStart = max(m.padX-1, 4)
	} else if options.Override.Leading != nil {
		padStart = max(m.padX-2, 4)
	}
	override := options.Override
	if options.Dot && override.Leading == nil {
		override.Leading = func() {
			ui.Box().BaseStyle(style.Size(m.dotSize), style.Radius(Radii.Pill), style.NoShrink(true)).
				Style(style.Background(func() style.Color {
					_, _, mark, _ := badgeColors(tokens(), options.Tone, options.Outline)
					return mark
				})).
				AccessHidden(true)
		}
	}
	root := ui.Row().BaseStyle(
		compactInline,
		style.MinHeight(m.height), style.Padding(0, m.padX, 0, padStart),
		style.Gap(m.gap), style.Radius(m.radius), style.BorderWidth(1),
		style.FontSize(m.fontSize), style.Overflow(style.Clip),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: defaults.Duration.Standard, Ease: defaults.Ease.Standard}, Colors: true}),
	).Style(style.Dynamic(func() style.Attr {
		bg, fg, _, border := badgeColors(tokens(), options.Tone, options.Outline)
		return style.Of(style.Background(bg), style.TextColor(fg), style.BorderColor(border))
	}))
	return labeled(root, label, override, nil)
}

// Tag renders a compact 24px bordered tag. Use TagWith for tones or a dismiss button.
func Tag[Label ui.StringValue](label Label, override Override) ui.Element {
	return TagWith(label, TagOptions{Override: override})
}

// TagWith renders a 24px Medium bordered tag with optional tone and dismiss button.
func TagWith[Label ui.StringValue](label Label, options TagOptions) ui.Element {
	tokens := CurrentTokens()
	radius := Radii.Badge
	if options.Pill {
		radius = Radii.Pill
	}
	padEnd := float32(8)
	if options.OnClose != nil {
		padEnd = 4
	}
	override := options.Override
	if options.OnClose != nil && override.Trailing == nil {
		override.Trailing = func() {
			closeOverride := options.Close
			if closeOverride.Content.Render == nil {
				closeOverride.Content.Render = func() ui.Element {
					return ui.Icon(lucide.X()).BaseStyle(style.Size(11), style.NoShrink(true)).AccessHidden(true)
				}
			}
			btn := headless.Button("Remove").
				BaseStyle(shellIconButtonFace, style.Size(16), style.Radius(Radii.Pill), style.Pressed(style.Scale(.92))).
				Style(style.Dynamic(func() style.Attr { return shellIconColors(tokens()) })).
				OnClick(options.OnClose)
			labelContent(btn, "Remove", closeOverride, nil)
		}
	}
	root := ui.Row().BaseStyle(
		compactInline,
		style.MinHeight(24), style.Padding(0, padEnd, 0, 8), style.Gap(4),
		style.Radius(radius), style.BorderWidth(1), style.FontSize(TypeScale.XS),
	).Style(style.Dynamic(func() style.Attr {
		t := tokens()
		if options.Tone == BadgeNeutral {
			return style.Of(style.Background(t.SurfaceMuted), style.BorderColor(t.BorderSubtle), style.TextColor(t.Foreground))
		}
		bg, fg, _, _ := badgeColors(t, options.Tone, true)
		border := t.BorderSubtle.MixOklab(toneColor(t, options.Tone), .22)
		return style.Of(style.Background(bg), style.BorderColor(border), style.TextColor(fg))
	}))
	return labeled(root, label, override, nil)
}

// Kbd renders a flat, vertically centered keyboard shortcut badge without skeuomorphic bottom borders or AlignSelf(Start).
func Kbd(shortcut ui.KeyShortcut, override Override) ui.Element {
	return KbdWith(shortcut, KbdOptions{Override: override})
}

// KbdSubtle renders a borderless, background-free muted shortcut hint aligned vertically in rows.
func KbdSubtle(shortcut ui.KeyShortcut, override Override) ui.Element {
	return KbdWith(shortcut, KbdOptions{Subtle: true, Override: override})
}

// KbdWith renders a keyboard shortcut using KbdOptions.
func KbdWith(shortcut ui.KeyShortcut, options KbdOptions) ui.Element {
	return KbdText(shortcut.String(), options)
}

// KbdText renders arbitrary shortcut text (such as "⌘K" or "ESC") as a flat Kbd badge or subtle hint.
func KbdText(text string, options KbdOptions) ui.Element {
	tokens := CurrentTokens()
	if options.Subtle {
		root := ui.Row().BaseStyle(kbdSubtleFace).
			Style(style.TextColor(func() style.Color { return tokens().TextMuted }))
		return labeled(root, text, options.Override, nil)
	}
	root := ui.Row().BaseStyle(kbdBaseFace).
		Style(style.Dynamic(func() style.Attr {
			t := tokens()
			return style.Of(style.Background(t.SurfaceMuted), style.BorderColor(t.Border), style.TextColor(t.TextMuted))
		}))
	return labeled(root, text, options.Override, nil)
}

func avatarMetrics(size AvatarSize) (dim, fontSize, dotSize, dotInset float32) {
	switch size {
	case AvatarSM:
		return 28, 10, 8, 0
	case AvatarLG:
		return 48, TypeScale.SM, 12, 0
	case AvatarXL:
		return 88, TypeScale.XL, 14, 6
	default:
		return 36, TypeScale.XS, 10, 0
	}
}

// Avatar renders a neutral, 1px-bordered circular avatar with initials or an image.
func Avatar(name string, image *ui.Bitmap, attrs ...style.Attr) ui.Element {
	return AvatarWith(name, AvatarOptions{Image: image, Style: attrs})
}

// AvatarWith renders a uiarc avatar with size preset, image, and optional corner status indicator.
func AvatarWith(name string, options AvatarOptions) ui.Element {
	return avatarCore(name, options, true)
}

func avatarCore(name string, options AvatarOptions, bordered bool) ui.Element {
	tokens := CurrentTokens()
	dim, fontSize, dotSize, dotInset := avatarMetrics(options.Size)
	ringWidth := float32(2)
	if options.Size == AvatarSM {
		ringWidth = 1.5
	}
	borderW := float32(0)
	if bordered {
		borderW = 1
	}
	status := headless.ImageIdle
	if options.Image != nil {
		status = headless.ImageLoaded
	}
	avatar := headless.Avatar(ui.NewSignal(status), name)
	root := avatar.Root.
		BaseStyle(style.Size(dim), style.Radius(Radii.Pill), style.NoShrink(true)).
		Style(options.Style...)
	return root.Children(func() {
		inner := ui.Box().BaseStyle(
			style.Width(style.Fill), style.Height(style.Fill),
			style.Radius(Radii.Pill), style.BorderWidth(borderW), style.Overflow(style.Clip),
			style.Align(style.Center), style.Justify(style.Center),
		).Style(style.Dynamic(func() style.Attr {
			t := tokens()
			if !bordered {
				return style.Of(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground))
			}
			return style.Of(style.Background(t.SurfaceMuted), style.BorderColor(t.Border), style.TextColor(t.Foreground))
		}))
		inner.Children(func() {
			if options.Image != nil {
				avatar.Image(func() ui.ImageSource { return options.Image }).Fit(ui.Cover).BaseStyle(style.Width(style.Fill), style.Height(style.Fill))
			} else {
				avatar.Initials().BaseStyle(
					style.FontSize(fontSize), style.FontWeight(TypeScale.LabelWeight), style.NoWrap(true),
				)
			}
		})
		if options.Status != AvatarStatusNone {
			ui.Box().BaseStyle(
				style.Position(style.Absolute), style.Right(dotInset), style.Bottom(dotInset),
				style.Size(dotSize), style.Radius(Radii.Pill), style.BorderWidth(ringWidth),
			).Style(style.Dynamic(func() style.Attr {
				t := tokens()
				fill := t.TextMuted
				if options.Status == AvatarOnline {
					fill = t.Success
				}
				return style.Of(style.Background(fill), style.BorderColor(t.Surface))
			})).AccessHidden(true)
		}
	})
}

// AvatarGroup renders overlapping avatars with a 2px Surface cutout ring and a +N overflow count.
func AvatarGroup(items []AvatarItem, options AvatarGroupOptions) ui.Element {
	tokens := CurrentTokens()
	maxVisible := options.Max
	if maxVisible <= 0 {
		maxVisible = 4
	}
	visible := items
	overflow := 0
	if len(items) > maxVisible {
		visible = items[:maxVisible]
		overflow = len(items) - maxVisible
	}
	dim, fontSize, _, _ := avatarMetrics(options.Size)
	label := options.Label
	if label == "" {
		label = "Team members"
	}
	ringAttr := style.Dynamic(func() style.Attr {
		t := tokens()
		return style.Of(style.BorderWidth(2), style.BorderColor(t.Surface), style.Shadow(style.BoxShadow{Spread: 1, Color: t.Border}))
	})
	return ui.Row().Role(ui.RoleGroup).Label(label).
		BaseStyle(choiceRow, style.AlignSelf(style.Start), style.Padding(0, 0, 0, 6)).
		Style(options.Style...).
		Children(func() {
			for _, item := range visible {
				ui.Box().BaseStyle(style.Margin(0, 0, 0, -6), style.Radius(Radii.Pill), style.NoShrink(true)).
					Style(ringAttr).
					Children(func() {
						avatarCore(item.Name, AvatarOptions{
							Size:   options.Size,
							Image:  item.Image,
							Status: item.Status,
						}, false)
					})
			}
			if overflow > 0 {
				ui.Row().BaseStyle(
					choiceRow, style.Justify(style.Center),
					style.Size(dim), style.Margin(0, 0, 0, -6),
					style.Radius(Radii.Pill), style.FontSize(fontSize),
					style.FontWeight(TypeScale.LabelWeight), style.FontFeatures("tnum"),
				).Style(ringAttr, style.Dynamic(func() style.Attr {
					t := tokens()
					return style.Of(style.Background(t.SurfaceMuted), style.TextColor(t.TextSecondary))
				})).Label(fmt.Sprintf("%d more", overflow)).Children(func() {
					ui.Text(fmt.Sprintf("+%d", overflow)).BaseStyle(style.NoWrap(true))
				})
			}
		})
}

// Separator renders a crisp 1px BorderSubtle divider.
func Separator(attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	// Let MyGo infer the axis after layout, including vertical dividers in rows.
	return headless.Separator().Orientation(0).BaseStyle(style.MinHeight(1), style.MinWidth(1), style.AlignSelf(style.Stretch)).
		Style(style.Background(func() style.Color { return tokens().BorderSubtle })).Style(attrs...)
}

// BadgeAnchor overlays a count pill or notification dot at one corner of content without shifting layout.
func BadgeAnchor(options BadgeAnchorOptions, content func()) ui.Element {
	tokens := CurrentTokens()
	maxCount := options.Max
	if maxCount <= 0 {
		maxCount = 99
	}
	tone := options.Tone
	if tone == BadgeNeutral && (options.Dot || options.Count != nil) {
		tone = BadgeDanger
	}
	isDot := options.Dot || (options.Count == nil && options.Label == "")
	visible := func() bool {
		if options.HideZero && options.Count != nil && options.Count.Get() <= 0 {
			return false
		}
		return true
	}
	posAttr := style.Of(style.Top(-4), style.Right(-4))
	switch options.Placement {
	case BadgeTopLeft:
		posAttr = style.Of(style.Top(-4), style.Left(-4))
	case BadgeBottomRight:
		posAttr = style.Of(style.Bottom(-4), style.Right(-4))
	case BadgeBottomLeft:
		posAttr = style.Of(style.Bottom(-4), style.Left(-4))
	}
	return ui.Box().BaseStyle(style.NoShrink(true)).Style(options.Style...).Children(func() {
		if content != nil {
			content()
		}
		ui.Show(visible, func() {
			if isDot {
				ui.Box().BaseStyle(
					style.Position(style.Absolute), posAttr,
					style.Size(10), style.Radius(Radii.Pill), style.BorderWidth(2),
				).Style(style.Dynamic(func() style.Attr {
					t := tokens()
					return style.Of(style.Background(toneColor(t, tone)), style.BorderColor(t.Surface))
				})).PassThrough(true).AccessHidden(true)
				return
			}
			labelText := func() string {
				if options.Label != "" {
					return options.Label
				}
				n := options.Count.Get()
				if n > maxCount {
					return fmt.Sprintf("%d+", maxCount)
				}
				return fmt.Sprintf("%d", n)
			}
			ui.Row().BaseStyle(
				compactInline, style.Position(style.Absolute), posAttr,
				style.MinWidth(18), style.Height(18), style.Padding(0, 5),
				style.Radius(Radii.Pill), style.BorderWidth(2),
				style.FontSize(10),
			).Style(style.Dynamic(func() style.Attr {
				t := tokens()
				fill := toneColor(t, tone)
				ink := neutrals[0]
				if isBrightInk(fill) {
					ink = neutrals[11]
				}
				return style.Of(style.Background(fill), style.TextColor(ink), style.BorderColor(t.Surface))
			})).PassThrough(true).Children(func() {
				ui.Text(labelText).BaseStyle(style.NoWrap(true))
			})
		})
	})
}

const (
	statusDotPulsePeriod   = 2 * time.Second
	statusDotBreathePeriod = 1600 * time.Millisecond
)

// StatusDot renders a semantic status indicator with optional pulse ring or breathing animation (respecting ReduceMotion).
func StatusDot(options StatusDotOptions) ui.Element {
	tokens := CurrentTokens()
	window := ui.Current()
	size := options.Size
	if size <= 0 {
		size = 8
	}
	var loop *ui.Animated
	if options.Pulse {
		loop = ui.Loop(statusDotPulsePeriod, ui.Linear)
	} else if options.Breathe {
		loop = ui.Loop(statusDotBreathePeriod, ui.Linear)
	}
	return ui.Row().BaseStyle(choiceRow, style.Gap(8), style.MinWidth(0)).Style(options.Style...).Children(func() {
		dot := ui.Box().BaseStyle(style.Size(size), style.NoShrink(true)).Role(ui.RoleImage)
		if options.Label == "" {
			dot.Label("Status")
		} else {
			dot.AccessHidden(true)
		}
		dot.Draw(func(p *ui.Painter, r ui.Rect) {
			t := TokensOf(p.Theme())
			ink := toneColor(t, options.Tone)
			reduced := p.ReduceMotion() || window.Preferences().ReduceMotion
			if loop != nil && !reduced {
				phase := loop.Peek()
				if options.Pulse {
					grow := ui.EaseOut(phase)
					ringSide := r.W * (1 + grow*1.35)
					ringRect := ui.Rect{
						X: r.X + (r.W-ringSide)/2,
						Y: r.Y + (r.H-ringSide)/2,
						W: ringSide,
						H: ringSide,
					}
					p.Fill(ringRect, ink.Alpha(.38*(1-grow)), ringSide/2)
				} else if options.Breathe {
					ink = ink.Alpha(.58 + .42*float32(math.Cos(2*math.Pi*float64(phase))+1)/2)
				}
			}
			p.Fill(r, ink, r.W/2)
		})
		if loop != nil {
			ui.Effect(func() {
				loop.Get()
				tokens()
				dot.Repaint()
			})
		} else {
			ui.Effect(func() {
				tokens()
				dot.Repaint()
			})
		}
		if options.Label != "" {
			ui.Text(options.Label).BaseStyle(style.FontSize(TypeScale.SM), style.MinWidth(0)).
				Style(style.TextColor(func() style.Color { return tokens().Foreground }))
		}
	})
}

// Link renders a crisp hyperlink with subtle hover underline and optional external-link indicator.
func Link[Label ui.StringValue](label Label, url string, options LinkOptions) ui.Element {
	tokens := CurrentTokens()
	linkStyle := func() style.Attr {
		t := tokens()
		ink := t.Foreground
		if options.Tone != BadgeNeutral {
			_, fg, _, _ := badgeColors(t, options.Tone, false)
			ink = fg
		}
		return style.Of(
			style.TextColor(ink),
			style.FontSize(TypeScale.SM),
			style.FontWeight(TypeScale.LabelWeight),
			style.Hover(style.Underline(true), style.TextColor(ink.Mix(t.Background, .15))),
		)
	}
	makeLink := func() ui.Element {
		return ui.Link(label, url).Style(style.Dynamic(linkStyle))
	}
	if !options.External {
		return makeLink().Style(options.Style...)
	}
	return ui.Row().BaseStyle(choiceRow, style.Gap(3)).Style(options.Style...).Children(func() {
		makeLink().Style(style.NoWrap(true))
		ui.Icon(lucide.ArrowUpRight()).BaseStyle(style.Size(13), style.NoShrink(true)).
			Style(style.TextColor(func() style.Color {
				t := tokens()
				if options.Tone != BadgeNeutral {
					_, fg, _, _ := badgeColors(t, options.Tone, false)
					return fg
				}
				return t.TextMuted
			})).AccessHidden(true)
	})
}
