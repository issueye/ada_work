package uiarc

import (
	"fmt"
	"math"
	"reflect"
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// NoticeTone selects the semantic tone for Alert, Callout, Banner, and Result.
type NoticeTone uint8

const (
	InfoTone NoticeTone = iota
	SuccessTone
	WarningTone
	ErrorTone
)

// NoticeOptions configures Alert, Callout, Banner, and EmptyState.
type NoticeOptions struct {
	Tone         NoticeTone
	Description  string
	Icon         Slot
	Override     Override
	OnDismiss    func()
	DismissLabel string
	Inverted     bool
}

// ProgressOptions configures ProgressWith.
type ProgressOptions struct {
	Label     string
	ShowValue bool
	Style     []style.Attr
}

// UsageMeterOptions configures UsageMeter.
type UsageMeterOptions struct {
	Label          string
	Unit           string
	ValueLabel     string
	NearLimitLabel string
	OverLimitLabel string
	Max            float64
	WarnAt         float64
	DangerAt       float64
	Style          []style.Attr
}

// ProgressCircleOptions configures ProgressCircle.
type ProgressCircleOptions struct {
	Size      float32
	Stroke    float32
	ShowValue bool
	Tone      BadgeTone
	Style     []style.Attr
}

// LoadingOverlayOptions configures LoadingOverlay.
type LoadingOverlayOptions struct {
	Label     string
	ShowLabel bool
	Style     []style.Attr
}

// ResultOptions configures Result.
type ResultOptions struct {
	Tone        NoticeTone
	Title       string
	Description string
	Icon        Slot
	Actions     func()
	Content     func()
	Style       []style.Attr
}

var (
	noticeIcons = [...]func() *ui.SVG{
		InfoTone:    lucide.Info,
		SuccessTone: lucide.CircleCheck,
		WarningTone: lucide.TriangleAlert,
		ErrorTone:   lucide.CircleAlert,
	}

	noticeBaseFace = style.Of(choiceRow, style.Gap(12), style.Padding(14, 16), style.Wrap(true), style.Radius(Radii.Control), style.BorderWidth(1))
	bannerBaseFace = style.Of(noticeBaseFace, style.Radius(0), style.BorderWidth(0, 0, 1, 0), style.Padding(10, 16))
	emptyFace      = style.Of(style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center), style.Padding(28), style.Gap(14), style.TextAlign(style.Center))
	emptyText      = style.Of(style.Gap(4), style.MinWidth(0))
	noticeText     = style.Of(emptyText, style.Grow(1))
	noticeLead     = style.Of(style.Direction(style.Horizontal), style.Align(style.Start), style.Gap(12), style.Grow(1), style.Basis(280), style.MinWidth(0))
	noticeTrail    = style.Of(style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(8), style.Wrap(true), style.MinWidth(0), style.MaxWidth(style.Fill))
	emptyIconBox   = style.Of(style.Size(48), style.Radius(16), style.BorderWidth(1), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
	progressFace   = style.Of(style.MinWidth(40), style.Height(7), style.Radius(Radii.Pill), style.NoShrink(true))
	spinnerFace    = style.Of(style.Size(18), style.NoShrink(true))
	skeletonFace   = style.Of(style.NoShrink(true), style.Height(14), style.Radius(6))
)

func noticeToneColor(t Tokens, tone NoticeTone) style.Color {
	switch tone {
	case SuccessTone:
		return t.Success
	case WarningTone:
		return t.Warning
	case ErrorTone:
		return t.Danger
	default:
		return t.Info
	}
}

func textBlock(face style.Attr, description string, descColor func() style.Color, heading func()) ui.Element {
	return ui.Column().BaseStyle(face).Children(func() {
		heading()
		if description != "" {
			ui.Text(description).BaseStyle(style.FontSize(TypeScale.XS)).Style(style.TextColor(descColor))
		}
	})
}

func noticeBody[Title ui.StringValue](title Title, description string, face style.Attr, titleColor, descColor func() style.Color) ui.Element {
	return textBlock(face, description, descColor, func() {
		ui.Text(title).BaseStyle(style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight)).Style(style.TextColor(titleColor))
	})
}

func noticeDismissButton(label string, inverted bool, onDismiss func(), tokens func() Tokens) {
	if onDismiss == nil {
		return
	}
	if label == "" {
		label = "Dismiss"
	}
	headless.Button(label).
		BaseStyle(shellIconButtonFace, style.Size(28), style.Margin(-4, -4, -4, 0), style.Radius(Radii.Pill), style.Pressed(style.Scale(.95))).
		Style(style.Dynamic(func() style.Attr {
			t := tokens()
			if inverted {
				return style.Of(
					style.Background(style.Transparent), style.TextColor(t.Background.Alpha(.72)),
					style.Hover(style.Background(t.Background.Alpha(.14)), style.TextColor(t.Background)),
					style.Pressed(style.Background(t.Background.Alpha(.2)), style.TextColor(t.Background)),
				)
			}
			return shellIconColors(t)
		})).
		OnClick(onDismiss).
		Children(func() { ui.Icon(lucide.X()).BaseStyle(style.Size(14)).AccessHidden(true) })
}

type noticeKind uint8

const (
	noticeAlert noticeKind = iota
	noticeCallout
	noticeBanner
)

func renderHorizontalNotice[Title ui.StringValue](title Title, options NoticeOptions, role ui.AccessRole, kind noticeKind) ui.Element {
	tokens := CurrentTokens()
	override := options.Override
	titleColor := func() style.Color {
		t := tokens()
		if kind == noticeBanner && options.Inverted {
			return t.Background
		}
		return t.Foreground
	}
	descColor := func() style.Color {
		t := tokens()
		if kind == noticeBanner && options.Inverted {
			return t.Background.Alpha(.72)
		}
		return t.TextSecondary
	}
	if override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return noticeBody(title, options.Description, noticeText, titleColor, descColor)
		}
	}
	buildIcon := func() ui.Element {
		return ui.Icon(noticeIcons[options.Tone]()).
			BaseStyle(style.Size(18), style.MarginTop(1), style.NoShrink(true)).
			Style(style.TextColor(func() style.Color {
				t := tokens()
				if kind == noticeBanner && options.Inverted {
					return t.Background
				}
				return noticeToneColor(t, options.Tone)
			})).
			AccessHidden(true)
	}
	face := noticeBaseFace
	if kind == noticeBanner {
		face = bannerBaseFace
	}
	root := ui.Box().BaseStyle(face).Role(role).Label(title).
		Style(style.Dynamic(func() style.Attr {
			t := tokens()
			switch kind {
			case noticeCallout:
				tone := noticeToneColor(t, options.Tone)
				return style.Of(
					style.Background(t.Surface.MixOklab(tone, .06)),
					style.BorderColor(t.Surface.MixOklab(tone, .22)),
					style.TextColor(t.Foreground),
				)
			case noticeBanner:
				if options.Inverted {
					return style.Of(style.Background(t.Foreground), style.BorderWidth(0), style.TextColor(t.Background))
				}
				return style.Of(style.Background(t.SurfaceMuted), style.BorderColor(t.Border), style.TextColor(t.Foreground))
			default:
				return style.Of(style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground), t.Shadows.RestingAttr())
			}
		})).
		Style(override.Style...)

	return root.Children(func() {
		ui.Row().BaseStyle(noticeLead).Children(func() {
			options.Icon.build(buildIcon)
			if override.Leading != nil {
				override.Leading()
			}
			override.Content.build(func() ui.Element {
				return noticeBody(title, options.Description, noticeText, titleColor, descColor)
			})
		})
		if override.Trailing != nil || options.OnDismiss != nil {
			ui.Row().BaseStyle(noticeTrail).Children(func() {
				if override.Trailing != nil {
					override.Trailing()
				}
				noticeDismissButton(options.DismissLabel, kind == noticeBanner && options.Inverted, options.OnDismiss, tokens)
			})
		}
	})
}

// Alert renders a resting-shadow notification card with top-aligned leading icon and optional dismiss button.
func Alert[Title ui.StringValue](title Title, options NoticeOptions) ui.Element {
	return renderHorizontalNotice(title, options, ui.RoleAlert, noticeAlert)
}

// Callout renders a static inline tinted callout block visually distinct from Alert.
func Callout[Title ui.StringValue](title Title, options NoticeOptions) ui.Element {
	return renderHorizontalNotice(title, options, ui.RoleGroup, noticeCallout)
}

// Banner renders a full-width edge-to-edge status banner (with optional Inverted contrast and dismiss button).
func Banner[Title ui.StringValue](title Title, options NoticeOptions) ui.Element {
	return renderHorizontalNotice(title, options, ui.RoleStatus, noticeBanner)
}

// EmptyState renders a centered empty placeholder with a 48x48 neutral icon container, Medium title, and action slot.
func EmptyState[Title ui.StringValue](title Title, options NoticeOptions) ui.Element {
	tokens := CurrentTokens()
	override := options.Override
	if override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return ui.Column().BaseStyle(emptyText, style.MaxWidth(288)).Children(func() {
				ui.Text(title).BaseStyle(style.FontSize(TypeScale.Base), style.FontWeight(TypeScale.LabelWeight)).
					Style(style.TextColor(func() style.Color { return tokens().Foreground }))
				if options.Description != "" {
					ui.Text(options.Description).BaseStyle(style.FontSize(TypeScale.SM)).
						Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
				}
			})
		}
	}
	if override.Trailing != nil {
		trailing := override.Trailing
		override.Trailing = func() {
			ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Wrap(true), style.Justify(style.Center), style.Gap(10), style.MarginTop(4)).
				Children(trailing)
		}
	}
	buildIcon := func() ui.Element {
		return ui.Box().BaseStyle(emptyIconBox).
			Style(style.Dynamic(func() style.Attr {
				t := tokens()
				return style.Of(style.Background(t.SurfaceMuted), style.BorderColor(t.Border))
			})).
			AccessHidden(true).
			Children(func() {
				ui.Icon(lucide.Inbox()).BaseStyle(style.Size(20), style.NoShrink(true)).
					Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
			})
	}
	root := ui.Box().BaseStyle(emptyFace).Role(ui.RoleGroup)
	return labeled(root, title, override, func() { options.Icon.build(buildIcon) })
}

func readBoolValue[V ui.BoolValue](value V) func() bool {
	switch src := any(value).(type) {
	case bool:
		return func() bool { return src }
	case func() bool:
		return src
	case *ui.Signal[bool]:
		return src.Get
	case *ui.Memo[bool]:
		return src.Get
	case *ui.Async[bool]:
		return src.Get
	default:
		return func() bool { return false }
	}
}

func readFloatValue[Value ui.FloatValue](value Value) func() float64 {
	switch src := any(value).(type) {
	case float64:
		return func() float64 { return src }
	case float32:
		return func() float64 { return float64(src) }
	case int:
		return func() float64 { return float64(src) }
	case func() float64:
		return src
	case *ui.Signal[float64]:
		return src.Get
	case *ui.Memo[float64]:
		return src.Get
	case *ui.Async[float64]:
		return src.Get
	default:
		// FloatValue also accepts named int, float32 and float64 types.
		n := reflect.ValueOf(value).Convert(reflect.TypeFor[float64]()).Float()
		return func() float64 { return n }
	}
}

func paintProgressTrack(p *ui.Painter, r ui.Rect, t Tokens, fillColor style.Color, frac float64, rtl bool) {
	radius := r.H / 2
	p.Fill(r, t.SurfaceMuted, radius)
	if frac < 0 {
		if !p.ReduceMotion() {
			p.AnimationFrame()
		}
		phase := float32(p.Now().UnixMilli()%1400) / 1400
		if p.ReduceMotion() {
			phase = 0.35
		}
		w := r.W * 0.32
		x := r.X - w + (r.W+w)*phase
		if rtl {
			x = r.X + r.W - (r.W+w)*phase
		}
		p.Clip(r, radius, func() {
			p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, fillColor, radius)
		})
	} else if f := float32(max(0, min(frac, 1))); f > 0 {
		w := max(r.W*f, r.H)
		if w > r.W {
			w = r.W
		}
		x := r.X
		if rtl {
			x = r.X + r.W - w
		}
		p.Clip(r, radius, func() {
			p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, fillColor, radius)
		})
	}
	p.Border(r, t.Border, 1, radius)
}

// Progress renders a 7px SurfaceMuted bordered linear track whose fill turns Success at 100% without layout reflow.
func Progress[Value ui.FloatValue](value Value, label string, attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	read := readFloatValue(value)
	window := ui.Current()
	// UIArc uses negative values for indeterminate progress and NaN for an empty track.
	progress := headless.Progress(ui.NewMemo(func() float64 {
		v := read()
		if math.IsNaN(v) {
			return 0
		}
		if v < 0 {
			return math.NaN()
		}
		return v
	}), label, headless.ProgressOptions{Max: 1})
	el := progress.Root.BaseStyle(progressFace)
	var current float64
	var status headless.ProgressStatus
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		t := TokensOf(p.Theme())
		fill := t.Control.Fill
		if status == headless.ProgressComplete {
			fill = t.Success
		}
		paintProgressTrack(p, r, t, fill, current, window.Direction() == ui.RightToLeft)
	})
	ui.Effect(func() {
		status = progress.Status()
		current = float64(progress.Fraction())
		if status == headless.ProgressIndeterminate {
			current = -1
		}
		tokens()
		el.Repaint()
	})
	return el.Style(attrs...)
}

// ProgressWith renders a linear Progress bar with an optional header label, tabular-nums percentage, and completion tinting.
func ProgressWith[Value ui.FloatValue](value Value, options ProgressOptions) ui.Element {
	tokens := CurrentTokens()
	read := readFloatValue(value)
	return ui.Column().BaseStyle(style.Gap(8), style.MinWidth(0)).Style(options.Style...).Children(func() {
		if options.Label != "" || options.ShowValue {
			ui.Row().BaseStyle(choiceRow, style.Justify(style.SpaceBetween), style.Gap(12), style.Width(style.Fill)).Children(func() {
				if options.Label != "" {
					ui.Text(options.Label).BaseStyle(style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight), style.Grow(1), style.MinWidth(0), style.SingleLine(true)).
						Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
				} else {
					ui.Spacer()
				}
				if options.ShowValue {
					ui.Text(func() string {
						v := read()
						if v < 0 || math.IsNaN(v) {
							return "…"
						}
						pct := int(math.Round(max(0, min(v, 1)) * 100))
						return strconv.Itoa(pct) + "%"
					}).BaseStyle(style.FontSize(TypeScale.XS), style.FontFeatures("tnum"), style.NoShrink(true), style.SingleLine(true)).
						Style(style.TextColor(func() style.Color {
							t := tokens()
							if read() >= 1 {
								return t.Success
							}
							return t.TextMuted
						}))
				}
			})
		}
		Progress(value, options.Label)
	})
}

// UsageMeter renders a bounded resource meter with tabular-nums reading, semantic threshold dot, and hover tooltip.
func UsageMeter[Value ui.FloatValue](value Value, options UsageMeterOptions) ui.Element {
	tokens := CurrentTokens()
	reading := ui.NewMemo(readFloatValue(value))
	window := ui.Current()
	maxVal := options.Max
	if maxVal <= 0 {
		maxVal = 100
	}
	warnAt := options.WarnAt
	if warnAt <= 0 {
		warnAt = .80
	}
	dangerAt := options.DangerAt
	if dangerAt <= 0 {
		dangerAt = .95
	}
	fraction := func() float64 {
		v := reading.Get()
		if math.IsNaN(v) {
			return 0
		}
		return max(0, v/maxVal)
	}
	nearLabel := options.NearLimitLabel
	if nearLabel == "" {
		nearLabel = "Near limit"
	}
	overLabel := options.OverLimitLabel
	if overLabel == "" {
		overLabel = "Over limit"
	}
	thresholdLabel := func() string {
		f := fraction()
		if f >= dangerAt {
			return overLabel
		}
		if f >= warnAt {
			return nearLabel
		}
		return ""
	}

	meter := ui.Column().BaseStyle(style.Gap(8), style.MinWidth(0)).Style(options.Style...).Children(func() {
		ui.Row().BaseStyle(choiceRow, style.Justify(style.SpaceBetween), style.Gap(12), style.Width(style.Fill)).Children(func() {
			if options.Label != "" {
				ui.Text(options.Label).BaseStyle(style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight), style.Grow(1), style.MinWidth(0), style.SingleLine(true)).
					Style(style.TextColor(func() style.Color { return tokens().Foreground }))
			} else {
				ui.Spacer()
			}
			ui.Row().BaseStyle(choiceRow, style.Gap(6), style.NoShrink(true)).Children(func() {
				ui.Box().BaseStyle(style.Size(6), style.Radius(Radii.Pill), style.NoShrink(true)).
					Style(style.Background(func() style.Color {
						t := tokens()
						f := fraction()
						if f >= dangerAt {
							return t.Danger
						}
						if f >= warnAt {
							return t.Warning
						}
						return t.BorderStrong
					})).
					AccessHidden(true)
				ui.Text(func() string {
					if options.ValueLabel != "" {
						return options.ValueLabel
					}
					v := reading.Get()
					if math.IsNaN(v) {
						v = 0
					}
					if options.Unit != "" {
						return fmt.Sprintf("%.0f / %.0f %s", v, maxVal, options.Unit)
					}
					return fmt.Sprintf("%.0f%%", min(fraction()*100, 999))
				}).BaseStyle(style.FontSize(TypeScale.XS), style.FontWeight(TypeScale.LabelWeight), style.FontFeatures("tnum"), style.NoShrink(true), style.SingleLine(true)).
					Style(style.TextColor(func() style.Color {
						t := tokens()
						f := fraction()
						if f >= dangerAt {
							return t.Danger
						}
						if f >= warnAt {
							return t.Warning
						}
						return t.TextSecondary
					}))
			})
		})
		level := headless.Meter(reading, options.Label, headless.MeterOptions{Max: maxVal})
		animated := ui.AnimateTo(level.Fraction, defaults.Spring.Smooth)
		bar := level.Root.BaseStyle(style.MinWidth(60), style.Height(10), style.Radius(Radii.Pill), style.NoShrink(true))
		var currentFrac float64
		bar.Draw(func(p *ui.Painter, r ui.Rect) {
			t := TokensOf(p.Theme())
			fill := t.Control.Fill
			if currentFrac >= dangerAt {
				fill = t.Danger
			} else if currentFrac >= warnAt {
				fill = t.Warning
			}
			paintProgressTrack(p, r, t, fill, float64(animated.Peek()), window.Direction() == ui.RightToLeft)
		})
		ui.Effect(func() {
			animated.Get()
			currentFrac = fraction()
			tokens()
			bar.Repaint()
		})
	})
	TooltipWith(meter, thresholdLabel, TooltipOptions{})
	return meter
}

func circlePathFromTop(cx, cy, r float32) *ui.Path {
	const k = 0.5522847498
	var p ui.Path
	p.MoveTo(cx, cy-r)
	p.CubeTo(cx+r*k, cy-r, cx+r, cy-r*k, cx+r, cy)
	p.CubeTo(cx+r, cy+r*k, cx+r*k, cy+r, cx, cy+r)
	p.CubeTo(cx-r*k, cy+r, cx-r, cy+r*k, cx-r, cy)
	p.CubeTo(cx-r, cy-r*k, cx-r*k, cy-r, cx, cy-r)
	return p.Close()
}

// ProgressCircle draws an anti-aliased vector ring progress indicator with optional centered tabular-nums percentage.
func ProgressCircle[Value ui.FloatValue](value Value, label string, options ProgressCircleOptions) ui.Element {
	tokens := CurrentTokens()
	read := readFloatValue(value)
	size := options.Size
	if size <= 0 {
		size = 44
	}
	stroke := options.Stroke
	if stroke <= 0 {
		stroke = 4
	}
	progress := headless.Progress(ui.NewMemo(func() float64 {
		v := read()
		if math.IsNaN(v) {
			return 0
		}
		return v
	}), label, headless.ProgressOptions{Max: 1})
	animated := ui.AnimateTo(progress.Fraction, defaults.Spring.Smooth)
	root := progress.Root.BaseStyle(style.Size(size), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center))
	root.Draw(func(p *ui.Painter, r ui.Rect) {
		t := TokensOf(p.Theme())
		rad := min(r.W, r.H)/2 - stroke/2 - 0.5
		if rad <= 0 {
			return
		}
		ring := circlePathFromTop(r.X+r.W/2, r.Y+r.H/2, rad).Cap(ui.RoundCap)
		p.StrokePath(ring, stroke, t.SurfaceMuted)
		p.StrokePath(ring, 1, t.Border)
		frac := animated.Peek()
		if frac > 0 {
			fill := t.Control.Fill
			if options.Tone != BadgeNeutral {
				fill = toneColor(t, options.Tone)
			} else if frac >= 1 {
				fill = t.Success
			}
			p.StrokePath(ring.Trim(0, frac), stroke, fill)
		}
	})
	ui.Effect(func() {
		animated.Get()
		tokens()
		root.Repaint()
	})
	if options.ShowValue {
		root.Children(func() {
			fontSize := max(float32(9), size*0.24)
			ui.Text(func() string {
				v := read()
				if math.IsNaN(v) {
					v = 0
				}
				return strconv.Itoa(int(math.Round(max(0, min(v, 1))*100))) + "%"
			}).BaseStyle(style.FontSize(fontSize), style.FontWeight(TypeScale.LabelWeight), style.FontFeatures("tnum")).
				Style(style.TextColor(func() style.Color { return tokens().Foreground }))
		})
	}
	return root.Style(options.Style...)
}

// Spinner renders an 18px spinning indicator with ReduceMotion static fallback.
func Spinner(label string, attrs ...style.Attr) ui.Element {
	return SpinnerWith(Medium, label, attrs...)
}

// SpinnerWith renders a sized spinning indicator (Small=14, Medium=18, Large=24) with ReduceMotion fallback.
func SpinnerWith(size Size, label string, attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	window := ui.Current()
	dim := float32(18)
	switch size {
	case Small:
		dim = 14
	case Large:
		dim = 24
	}
	root := ui.Box().BaseStyle(spinnerFace, style.Size(dim)).
		Style(style.TextColor(func() style.Color { return tokens().TextMuted })).
		Role(ui.RoleProgress).Range(0, 1, -1)
	return namedControl(root, label, attrs).Children(func() {
		ui.Show(func() bool { return window.Preferences().ReduceMotion }, func() {
			ui.Icon(lucide.LoaderCircle()).BaseStyle(style.Size(style.Fill)).AccessHidden(true)
		}, func() {
			ui.Spinner().BaseStyle(style.Size(style.Fill)).AccessHidden(true)
		})
	})
}

// Skeleton renders a high-visibility breathing placeholder block that rests immediately under ReduceMotion.
func Skeleton(attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	pulse := ui.Keyframes([]ui.Keyframe{
		{At: 0, Value: 1},
		{At: 900 * ms, Value: .52, Ease: ui.EaseInOut},
		{At: 1800 * ms, Value: 1, Ease: ui.EaseInOut},
	}, ui.KeyframeOptions{Repeat: 10})
	return ui.Box().BaseStyle(skeletonFace).
		Style(
			style.Background(func() style.Color {
				t := tokens()
				return t.Surface.MixOklab(t.BorderStrong, .38)
			}),
			style.Opacity(pulse.Get),
		).
		Style(attrs...).
		AccessHidden(true).
		PassThrough(true)
}

// LoadingOverlay blocks interaction on content while visible is true and overlays a centered Spinner.
func LoadingOverlay[V ui.BoolValue](visible V, options LoadingOverlayOptions, content func()) ui.Element {
	tokens := CurrentTokens()
	isVisible := readBoolValue(visible)
	label := options.Label
	if label == "" {
		label = "Loading"
	}
	opacity := ui.AnimateTo(func() float32 {
		if isVisible() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: defaults.Duration.Fast, Ease: defaults.Ease.Standard, NonMotion: true})

	return ui.Box().BaseStyle(style.MinWidth(0), style.MinHeight(0)).
		Busy(isVisible).
		Style(options.Style...).
		Children(func() {
			ui.Column().BaseStyle(style.Width(style.Fill), style.Grow(1), style.MinWidth(0), style.MinHeight(0)).
				IgnoreInput(isVisible).
				Children(content)
			ui.Show(func() bool { return isVisible() || opacity.Get() > 0 }, func() {
				cover := ui.Box().
					BaseStyle(
						style.Position(style.Absolute), style.Top(0), style.Right(0), style.Bottom(0), style.Left(0),
						style.Align(style.Center), style.Justify(style.Center),
					).
					Role(ui.RoleStatus).Label(label).
					Style(
						style.Background(func() style.Color { return tokens().Surface.Alpha(.72) }),
						style.Opacity(opacity.Get),
					).
					PassThrough(func() bool { return !isVisible() })
				cover.Children(func() {
					if !options.ShowLabel {
						SpinnerWith(Large, label)
						return
					}
					ui.Column().BaseStyle(
						style.Align(style.Center), style.Gap(8),
						style.Padding(14, 18), style.Radius(Radii.Control), style.BorderWidth(1),
					).Style(style.Dynamic(func() style.Attr {
						t := tokens()
						return style.Of(style.Background(t.SurfaceRaised), style.BorderColor(t.Border), t.Shadows.RaisedAttr())
					})).Children(func() {
						SpinnerWith(Large, label)
						ui.Text(label).BaseStyle(style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight)).
							Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
					})
				})
			})
		})
}

// Result renders a page- or section-level outcome block with tinted status icon box, title, description, and actions.
func Result(options ResultOptions) ui.Element {
	tokens := CurrentTokens()
	return ui.Column().BaseStyle(
		style.Align(style.Center), style.Justify(style.Center),
		style.Padding(32, 24), style.Gap(16), style.TextAlign(style.Center), style.MinWidth(0),
	).Role(ui.RoleGroup).Label(options.Title).Style(options.Style...).Children(func() {
		buildIcon := func() ui.Element {
			return ui.Box().BaseStyle(
				style.Size(56), style.Radius(18), style.BorderWidth(1),
				style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
			).Style(style.Dynamic(func() style.Attr {
				t := tokens()
				tone := noticeToneColor(t, options.Tone)
				return style.Of(
					style.Background(t.Surface.MixOklab(tone, .10)),
					style.BorderColor(t.Surface.MixOklab(tone, .26)),
				)
			})).AccessHidden(true).Children(func() {
				ui.Icon(noticeIcons[options.Tone]()).BaseStyle(style.Size(26), style.NoShrink(true)).
					Style(style.TextColor(func() style.Color { return noticeToneColor(tokens(), options.Tone) }))
			})
		}
		options.Icon.build(buildIcon)
		if options.Title != "" || options.Description != "" {
			ui.Column().BaseStyle(style.Gap(6), style.Align(style.Center), style.MaxWidth(360)).Children(func() {
				if options.Title != "" {
					ui.Text(options.Title).BaseStyle(style.FontSize(TypeScale.LG), style.FontWeight(TypeScale.HeadingWeight)).
						Style(style.TextColor(func() style.Color { return tokens().Foreground }))
				}
				if options.Description != "" {
					ui.Text(options.Description).BaseStyle(style.FontSize(TypeScale.SM)).
						Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
				}
			})
		}
		if options.Actions != nil {
			ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Wrap(true), style.Justify(style.Center), style.Gap(10)).
				Children(options.Actions)
		}
		if options.Content != nil {
			ui.Column().BaseStyle(style.MinWidth(0), style.Align(style.Center)).Children(options.Content)
		}
	})
}
