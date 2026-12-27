package uiarc

import (
	"math"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ToastPosition selects the window corner or edge where ToastStack anchors.
type ToastPosition uint8

const (
	ToastBottomRight ToastPosition = iota
	ToastBottomLeft
	ToastBottomCenter
	ToastTopRight
	ToastTopCenter
	ToastTopLeft
)

func (p ToastPosition) isTop() bool {
	return p == ToastTopRight || p == ToastTopCenter || p == ToastTopLeft
}

type ToastOptions struct {
	Style        []style.Attr
	RowStyle     []style.Attr
	Body         func(ui.Toast) Slot
	Action       Override
	Close        Override
	CloseLabel   string
	Position     ToastPosition
	VisibleCount int
}

const (
	toastDeckPeek      float32 = 12
	toastDeckGap       float32 = 10
	toastDeckStep      float32 = 0.04
	toastTuckedHeight  float32 = 46
	toastDefaultWidth  float32 = 380
	toastSwipeFadeDist float32 = 280
)

var (
	toastBaseViewport = style.Of(style.Position(style.Absolute), style.Width(toastDefaultWidth), style.MaxWidth(style.Percent(90)), style.Gap(0), style.Top(16), style.Bottom(16))
	toastCardShell    = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Start),
		style.Padding(12, 12, 12, 14), style.Gap(10),
		style.Radius(Radii.Control), style.BorderWidth(1),
		style.Overflow(style.Clip),
	)
	toastActionFace = style.Of(
		buttonStyle,
		style.Height(28), style.MinHeight(28), style.Margin(-4, 0), style.Padding(0, 12), style.Radius(Radii.Pill),
		style.BorderWidth(1), style.FontSize(TypeScale.XS),
		buttonPress,
	)
	toastCloseFace = style.Of(
		buttonStyle,
		style.Size(28), style.MinHeight(28), style.Margin(-4, 0), style.Padding(0), style.Radius(Radii.Pill),
		style.BorderWidth(1), style.BorderColor(style.Transparent),
		buttonPress,
	)
	toastContentMotion = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: defaults.Duration.Instant, Ease: ui.EaseInOut}, Opacity: true})
	toastCardMotion    = ui.Animate(&ui.Transition{Animation: defaults.Spring.Smooth, Colors: true, Pose: true, Shadow: true, Position: true})
)

func toastViewportPlacement(pos ToastPosition) style.Attr {
	switch pos {
	case ToastBottomLeft, ToastTopLeft:
		return style.InsetStart(16)
	case ToastBottomCenter, ToastTopCenter:
		return style.Of(style.Left(0), style.Right(0), style.Margin(0, style.AutoMargin))
	default:
		return style.InsetEnd(16)
	}
}

func toastSemanticSVG(toastType string) func() *ui.SVG {
	switch toastType {
	case "info", "accent":
		return lucide.Info
	case "success":
		return lucide.CircleCheck
	case "warning":
		return lucide.TriangleAlert
	case "error", "danger":
		return lucide.CircleAlert
	default:
		return lucide.Bell
	}
}

func toastSemanticColor(toastType string, t Tokens) style.Color {
	switch toastType {
	case "info", "accent":
		return t.Info
	case "success":
		return t.Success
	case "warning":
		return t.Warning
	case "error", "danger":
		return t.Danger
	default:
		return t.TextMuted
	}
}

func ToastStack(options ToastOptions) {
	window := ui.Current()
	tokens := CurrentTokens()
	if options.CloseLabel == "" {
		options.CloseLabel = "Dismiss"
	}
	if options.Close.Content.Render == nil {
		options.Close.Content.Render = func() ui.Element {
			return ui.Icon(lucide.X()).BaseStyle(style.Size(14), style.NoShrink(true)).AccessHidden(true)
		}
	}
	isTop := options.Position.isTop()
	motion := headless.ToastMotion()
	motion.Transition.Animation = defaults.Spring.Smooth
	motion.Transition.ExitDuration = 120 * time.Millisecond
	motion.Transition.ExitEase = ui.EaseOut
	enterY := float32(16)
	if isTop {
		enterY = -16
	}
	motion.Enter = style.Of(style.Opacity(0), style.Y(enterY))
	headless.ToastDeck(headless.ToastDeckOptions{
		Top: isTop, VisibleCount: options.VisibleCount, Peek: toastDeckPeek, Motion: &motion,
		Gap: toastDeckGap, HoverGrace: 80 * time.Millisecond,
	}, func(viewport ui.Element) {
		viewport.Style(toastBaseViewport, toastViewportPlacement(options.Position)).Style(options.Style...)
	}, func(parts *headless.ToastDeckItem) {
		parts.Root.Style(style.When(func() bool { return window.Preferences().ReduceMotion }, ui.Animate(nil)))
		var focusTarget ui.Element

		cardEl := ui.Row().BaseStyle(toastCardShell, toastCardMotion).
			Style(sDynamicToastCard(parts, isTop, tokens)).
			Style(options.RowStyle...)
		parts.SwipeDismiss(cardEl, headless.SwipeRight, headless.SwipeDismissOptions{
			Fraction: .28, MinDistance: 56, Overshoot: 40,
			BothDirections: true, Animation: defaults.Spring.Snappy,
		}, nil)
		cardEl.Style(ui.LiveOpacity(func() float32 {
			dist := float32(math.Abs(float64(parts.SwipeOffset().Get())))
			return 1 - min(dist/toastSwipeFadeDist, 1)*0.75
		}))

		cardEl.Children(func() {
			content := ui.Row().BaseStyle(
				style.Direction(style.Horizontal), style.Align(style.Start),
				style.Grow(1), style.MinWidth(0), style.Gap(10), toastContentMotion,
			).IgnoreInput(parts.Tucked).Style(style.Dynamic(func() style.Attr {
				if parts.Tucked() {
					return style.Opacity(0)
				}
				return style.Opacity(1)
			}))

			content.Children(func() {
				ui.Box().BaseStyle(style.Size(20), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
					if parts.Type == "loading" {
						Spinner("", style.Size(16), style.TextColor(func() style.Color { return tokens().Foreground }))
					} else {
						svg := toastSemanticSVG(parts.Type)
						ui.Icon(svg()).BaseStyle(style.Size(17), style.NoShrink(true)).
							Style(style.TextColor(func() style.Color { return toastSemanticColor(parts.Type, tokens()) })).
							AccessHidden(true)
					}
				})

				var body Slot
				if options.Body != nil {
					body = options.Body(parts.Toast)
				}
				body.build(func() ui.Element {
					return ui.Column().BaseStyle(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						if parts.Title != "" {
							ui.Text(parts.Title).BaseStyle(
								style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight),
							).Style(style.TextColor(func() style.Color { return tokens().Foreground }))
						}
						if parts.Description != "" {
							ui.Text(parts.Description).BaseStyle(
								style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.BodyWeight),
							).Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
						}
					})
				})

				if parts.Action != "" {
					actionBtn := parts.ActionButton().BaseStyle(toastActionFace).
						Style(sDynamicToastAction(tokens))
					actionBtn.Draggable(nil, ui.DraggableOptions{Axis: style.Horizontal, Bounds: &ui.Rect{}, Rigid: true})
					labeled(actionBtn, parts.Action, options.Action, nil)
					focusTarget = actionBtn
				}

				closeBtn := parts.CloseButton().BaseStyle(toastCloseFace).
					Style(sDynamicToastClose(tokens))
				closeBtn.Draggable(nil, ui.DraggableOptions{Axis: style.Horizontal, Bounds: &ui.Rect{}, Rigid: true})
				labeled(closeBtn, options.CloseLabel, options.Close, nil)
				if !focusTarget.Valid() {
					focusTarget = closeBtn
				}
				parts.FocusTarget(focusTarget)
			})
		})
	})
}

func sDynamicToastCard(parts *headless.ToastDeckItem, isTop bool, tokens func() Tokens) style.Attr {
	return style.Dynamic(func() style.Attr {
		t := tokens()
		if !parts.Tucked() {
			return style.Of(
				style.Width(style.Fill),
				style.Scale(1),
				style.Background(t.SurfaceRaised),
				style.BorderColor(t.Border),
				style.TextColor(t.Foreground),
				t.Shadows.FloatingAttr(),
			)
		}
		scale := max(0.88, 1-float32(parts.Depth())*toastDeckStep)
		anchorEdge := style.Top(0)
		originY := float32(0)
		if isTop {
			anchorEdge = style.Bottom(0)
			originY = 1
		}
		return style.Of(
			style.Position(style.Absolute), style.Left(0), style.Right(0), anchorEdge,
			style.Height(toastTuckedHeight),
			style.Scale(scale), style.Origin(0.5, originY),
			style.Background(t.SurfaceMuted),
			style.BorderColor(t.Border),
			style.TextColor(t.Foreground),
			t.Shadows.RaisedAttr(),
		)
	})
}

func sDynamicToastAction(tokens func() Tokens) style.Attr {
	return style.Dynamic(func() style.Attr {
		t := tokens()
		return style.Of(
			style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground),
			style.Hover(style.Background(t.SurfaceMuted), style.BorderColor(t.BorderStrong)),
			style.Pressed(style.Background(t.SurfaceMuted), style.BorderColor(t.BorderStrong)),
		)
	})
}

func sDynamicToastClose(tokens func() Tokens) style.Attr {
	return style.Dynamic(func() style.Attr {
		t := tokens()
		return style.Of(
			style.Background(style.Transparent), style.TextColor(t.TextMuted),
			style.Hover(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground)),
			style.Pressed(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground)),
		)
	})
}

type copyState uint8

const (
	copyIdle copyState = iota
	copySuccess
	copyError
)

type CopyOptions struct {
	// Button styles the copy trigger. Zero Variant defaults to Secondary;
	// zero Size defaults to Small (override height via Button.Override.Style if needed).
	Button           ButtonOptions
	Success, Failure string
	OnSuccess        func()
	OnError          func(error)
	NotifyToast      bool
	ResetAfter       time.Duration
}

func CopyButton(label string, text func() string, options CopyOptions) ui.Element {
	window := ui.Current()
	tokens := CurrentTokens()
	if options.Success == "" {
		options.Success = "Copied"
	}
	if options.Failure == "" {
		options.Failure = "Copy failed"
	}
	resetAfter := options.ResetAfter
	if resetAfter <= 0 {
		resetAfter = 2 * time.Second
	}

	btnOpts := options.Button
	if btnOpts.Size == Medium {
		btnOpts.Size = Small
	}
	if btnOpts.Variant == Primary {
		btnOpts.Variant = Secondary
	}

	state := ui.NewSignal(copyIdle)
	displayLabel := ui.NewMemo(func() string {
		switch state.Get() {
		case copySuccess:
			return options.Success
		case copyError:
			return options.Failure
		default:
			return label
		}
	})

	if btnOpts.Override.Leading == nil {
		btnOpts.Override.Leading = func() {
			ui.Icon(func() *ui.SVG {
				switch state.Get() {
				case copySuccess:
					return lucide.Check()
				case copyError:
					return lucide.CircleAlert()
				default:
					return lucide.Copy()
				}
			}).BaseStyle(style.Size(16), style.NoShrink(true)).
				Style(style.TextColor(func() style.Color {
					t := tokens()
					switch state.Get() {
					case copySuccess:
						return t.Success
					case copyError:
						return t.Danger
					default:
						return style.Color{}
					}
				})).
				ContentTransition(ui.ContentTransition{Animation: defaults.Spring.Snappy})
		}
	}
	var button ui.Element
	if label != "" && btnOpts.Override.Content.Render == nil {
		button = Button(displayLabel, btnOpts).Label(label)
	} else {
		if label == "" && btnOpts.Override.Content.Render == nil {
			btnOpts.Override.Style = append([]style.Attr{style.Size(ControlHeights.Small), style.Padding(0)}, btnOpts.Override.Style...)
		}
		button = Button(label, btnOpts)
	}
	var toastID string
	var generation uint64
	var cancelTimer func()
	cancel := func() {
		if cancelTimer != nil {
			cancelTimer()
			cancelTimer = nil
		}
	}
	ui.OnCleanup(cancel)

	return button.OnClick(func() {
		generation++
		attempt := generation
		window.WriteClipboardThen(text(), func(err error) {
			if !button.Valid() || attempt != generation {
				return
			}
			cancel()
			if err != nil {
				state.Set(copyError)
				if options.OnError != nil {
					options.OnError(err)
				}
			} else {
				state.Set(copySuccess)
				if options.OnSuccess != nil {
					options.OnSuccess()
				}
			}
			if options.NotifyToast {
				message := ui.Toast{ID: toastID, Title: options.Success}
				if err != nil {
					message.Title, message.Type = options.Failure, "error"
				}
				toastID = window.AddToast(message)
			}
			cancelTimer = window.After(resetAfter, func() {
				cancelTimer = nil
				if button.Valid() && attempt == generation {
					state.Set(copyIdle)
				}
			})
		})
	})
}
