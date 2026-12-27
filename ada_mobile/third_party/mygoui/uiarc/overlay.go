package uiarc

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DrawerSide chooses which window edge a Drawer docks against.
type DrawerSide uint8

const (
	DrawerRight DrawerSide = iota
	DrawerLeft
	DrawerTop
	DrawerBottom
)

type ModalOptions struct {
	Label         string
	Style         []style.Attr
	BackdropStyle []style.Attr
	Title         string
	Description   string
	HideClose     bool
	CloseLabel    string
	Close         Override
	Footer        func()
	Side          DrawerSide
}

type PopoverOptions struct {
	Placement ui.Placement
	Style     []style.Attr
}

type TooltipOptions struct {
	Override       Override
	Placement      *ui.Placement
	FollowsPointer bool
	FollowAxes     []style.Axis
}

type PopconfirmOptions struct {
	Title        string
	Description  string
	ConfirmLabel string
	CancelLabel  string
	Destructive  bool
	// Loading disables actions and user dismissal. The owner can still close via open.
	Loading   func() bool
	OnConfirm func()
	OnCancel  func()
	Placement ui.Placement
	Style     []style.Attr
}

const (
	modalCornerRadius  float32 = 24
	drawerCornerRadius float32 = 22
	sheetMaxWidth      float32 = 576
)

var (
	overlayMotion = ui.Animate(&ui.Transition{
		Animation: defaults.Spring.Smooth, Pose: true, Opacity: true,
		ExitDuration: defaults.Duration.Exit, ExitEase: defaults.Ease.Exit,
	})
	popupMotion = ui.Animate(&ui.Transition{
		Animation: defaults.Spring.Smooth, Pose: true, Opacity: true, Flip: true,
		ExitDuration: defaults.Duration.Fast, ExitEase: defaults.Ease.Exit,
	})
	tooltipMotion = ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: defaults.Duration.Fast, Ease: defaults.Ease.Enter},
		Pose:      true, Opacity: true, Flip: true,
		ExitDuration: defaults.Duration.Instant, ExitEase: defaults.Ease.Standard,
	})

	modalFace = style.Of(
		overlayMotion,
		style.BorderWidth(1), style.Overflow(style.Scroll),
		style.MaxWidth(style.Fill), style.MaxHeight(style.Fill),
	)
	dialogFace = style.Of(
		modalFace,
		style.Width(440), style.Radius(modalCornerRadius), style.Padding(20), style.Gap(12),
		style.Enter(style.Scale(.96), style.Y(8), style.Opacity(0)),
		style.Exit(style.Scale(.98), style.Y(4), style.Opacity(0)),
	)
	alertPanelFace = style.Of(
		modalFace,
		style.Width(420), style.Radius(modalCornerRadius),
		style.Padding(22), style.Gap(10),
		style.Enter(style.Scale(.96), style.Y(8), style.Opacity(0)),
		style.Exit(style.Scale(.98), style.Y(4), style.Opacity(0)),
	)
	sheetFace = style.Of(
		modalFace,
		style.Width(style.Fill), style.MaxWidth(sheetMaxWidth),
		style.Radius(modalCornerRadius, modalCornerRadius, 0, 0),
		style.BorderWidth(1, 1, 0, 1),
		style.Padding(20), style.Gap(12),
		style.Enter(style.Y(32), style.Opacity(0)),
		style.Exit(style.Y(24), style.Opacity(0)),
	)

	scrim = style.Background(style.LightDark(
		style.RGB(0, 0, 0).Alpha(.42),
		style.RGB(0, 0, 0).Alpha(.56),
	))
	dialogBackdrop = style.Of(scrim, style.Padding(16), style.When(compactWindow, style.Padding(8)))

	popupFace = style.Of(
		popupMotion,
		style.Padding(16), style.Gap(8), style.Radius(Radii.Control),
		style.BorderWidth(1), style.Overflow(style.Scroll),
		style.Enter(style.Opacity(0), style.Y(-5), style.Scale(.97)),
		style.Exit(style.Opacity(0), style.Y(-3), style.Scale(.98)),
	)
	tipFace = style.Of(
		choiceRow, tooltipMotion,
		style.Padding(6, 12), style.Gap(6), style.Radius(11), style.BorderWidth(1), style.MaxWidth(320),
		style.FontSize(TypeScale.XS), style.FontWeight(TypeScale.BodyWeight),
		style.Enter(style.Opacity(0), style.Y(3), style.Scale(.97)),
		style.Exit(style.Opacity(0), style.Scale(.98)),
	)

	modalCloseFace = style.Of(
		buttonStyle,
		style.Size(32), style.MinHeight(32), style.Padding(0),
		style.BorderWidth(1), buttonPress,
	)
)

func overlaySurfaceColors(t Tokens) style.Attr {
	return style.Of(
		style.Background(t.SurfaceRaised),
		style.BorderColor(t.Border),
		style.TextColor(t.Foreground),
		t.Shadows.FloatingAttr(),
	)
}

func drawerFace(side DrawerSide) (headless.SwipeDirection, style.Alignment, style.Attr) {
	switch side {
	case DrawerLeft:
		return headless.SwipeLeft, style.Center,
			style.Of(modalFace, style.Width(360), style.Height(style.Fill),
				style.Radius(0, drawerCornerRadius, drawerCornerRadius, 0), style.BorderWidth(1, 1, 1, 0),
				style.Padding(20), style.Gap(12),
				style.Enter(style.TranslatePercent(-100, 0), style.Opacity(0)),
				style.Exit(style.TranslatePercent(-100, 0), style.Opacity(0)))
	case DrawerTop:
		return headless.SwipeUp, style.Stretch,
			style.Of(modalFace, style.Width(style.Fill), style.MaxHeight(420),
				style.Radius(0, 0, drawerCornerRadius, drawerCornerRadius), style.BorderWidth(0, 0, 1, 0),
				style.Padding(20), style.Gap(12),
				style.Enter(style.TranslatePercent(0, -100), style.Opacity(0)),
				style.Exit(style.TranslatePercent(0, -100), style.Opacity(0)))
	case DrawerBottom:
		return headless.SwipeDown, style.Stretch,
			style.Of(modalFace, style.Width(style.Fill), style.MaxHeight(420),
				style.Radius(drawerCornerRadius, drawerCornerRadius, 0, 0), style.BorderWidth(1, 0, 0, 0),
				style.Padding(20), style.Gap(12),
				style.Enter(style.TranslatePercent(0, 100), style.Opacity(0)),
				style.Exit(style.TranslatePercent(0, 100), style.Opacity(0)))
	default:
		return headless.SwipeRight, style.Center,
			style.Of(modalFace, style.Width(360), style.Height(style.Fill),
				style.Radius(drawerCornerRadius, 0, 0, drawerCornerRadius), style.BorderWidth(1, 0, 1, 1),
				style.Padding(20), style.Gap(12),
				style.Enter(style.TranslatePercent(100, 0), style.Opacity(0)),
				style.Exit(style.TranslatePercent(100, 0), style.Opacity(0)))
	}
}

type modalParts interface {
	Portal(func(backdrop, panel ui.Element))
	Close(string) ui.Element
	Description(string) ui.Element
}

func renderModalCloseButton(dialog modalParts, options ModalOptions, pill bool, tokens func() Tokens) {
	if options.HideClose {
		return
	}
	closeLabel := options.CloseLabel
	if closeLabel == "" {
		closeLabel = "Close"
	}
	override := options.Close
	if override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return ui.Icon(lucide.X()).BaseStyle(style.Size(16), style.NoShrink(true)).AccessHidden(true)
		}
	}
	radius := style.Radius(12)
	if pill {
		radius = style.Radius(Radii.Pill)
	}
	btn := dialog.Close(closeLabel).BaseStyle(modalCloseFace, radius).
		Style(sDynamicModalClose(tokens))
	labelContent(btn, closeLabel, override, nil)
}

func sDynamicModalClose(tokens func() Tokens) style.Attr {
	return style.Dynamic(func() style.Attr {
		t := tokens()
		return style.Of(
			style.Background(t.SurfaceMuted.Alpha(.55)),
			style.BorderColor(t.Border),
			style.TextColor(t.TextSecondary),
			style.Hover(style.Background(t.SurfaceMuted), style.BorderColor(t.BorderStrong), style.TextColor(t.Foreground)),
			style.Pressed(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground)),
		)
	})
}

func renderSheetGrabber(tokens func() Tokens) {
	ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Width(style.Fill), style.Justify(style.Center), style.Padding(10, 0, 2, 0), style.NoShrink(true)).Children(func() {
		ui.Box().BaseStyle(style.Width(36), style.Height(5), style.Radius(Radii.Pill)).
			Style(style.Dynamic(func() style.Attr {
				t := tokens()
				return style.Of(style.Background(t.BorderStrong), style.Hover(style.Background(t.TextMuted)))
			}))
	})
}

func renderStructuredModalBody(dialog modalParts, options ModalOptions, isSheet bool, tokens func() Tokens, content func()) {
	structured := options.Title != "" || options.Description != "" || options.Footer != nil
	if !structured {
		if isSheet {
			renderSheetGrabber(tokens)
		}
		if content != nil {
			content()
		}
		return
	}

	if isSheet {
		renderSheetGrabber(tokens)
	}
	if options.Title != "" || options.Description != "" {
		headPad := style.Padding(18, 20)
		if isSheet {
			headPad = style.Padding(6, 20, 14, 20)
		}
		ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Width(style.Fill), style.Align(style.Start), style.Justify(style.SpaceBetween), style.Gap(16), headPad, style.BorderWidth(0, 0, 1, 0), style.NoShrink(true)).Style(style.When(compactWindow, style.Padding(12))).
			Style(style.BorderColor(func() style.Color { return tokens().BorderSubtle })).
			Children(func() {
				ui.Column().BaseStyle(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					if options.Title != "" {
						ui.Text(options.Title).BaseStyle(
							style.FontSize(TypeScale.LG), style.FontWeight(TypeScale.HeadingWeight),
						).Style(style.TextColor(func() style.Color { return tokens().Foreground })).Role(ui.RoleHeading).Level(2)
					}
					if options.Description != "" {
						dialog.Description(options.Description).BaseStyle(
							style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.BodyWeight),
						).Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
					}
				})
				renderModalCloseButton(dialog, options, isSheet, tokens)
			})
	}

	bodyStyle := []style.Attr{style.Width(style.Fill), style.Grow(1), style.MinHeight(0)}
	if options.Footer == nil {
		bodyStyle = append(bodyStyle, style.When(compactWindow, style.MarginBottom(16)))
	}
	scrollArea(ScrollAreaOptions{FadeEdges: true, Style: bodyStyle}, func() style.Color { return tokens().SurfaceRaised }, func() {
		ui.Column().BaseStyle(style.Width(style.Fill), style.Padding(20), style.Gap(12)).Style(style.When(compactWindow, style.Padding(10, 8, 16, 8))).Children(func() {
			if content != nil {
				content()
			}
		})
	})

	if options.Footer != nil {
		ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.End), style.Gap(8), style.Padding(14, 20), style.BorderWidth(1, 0, 0, 0), style.NoShrink(true)).Style(style.When(compactWindow, style.Padding(12), style.Wrap(true))).
			Style(style.BorderColor(func() style.Color { return tokens().BorderSubtle })).
			Children(options.Footer)
	}
}

func modal(dialog modalParts, options ModalOptions, backdropFace, panelFace style.Attr, isSheet bool, content func()) {
	tokens := CurrentTokens()
	structured := options.Title != "" || options.Description != "" || options.Footer != nil
	if structured {
		panelFace = style.Of(panelFace, style.Padding(0), style.Gap(0), style.Overflow(style.Clip))
	} else if isSheet {
		panelFace = style.Of(panelFace, style.Padding(0, 20, 20, 20))
	}
	dialog.Portal(func(backdrop, panel ui.Element) {
		backdrop.Style(backdropFace).Style(options.BackdropStyle...)
		panel.BaseStyle(panelFace).Style(style.Dynamic(func() style.Attr {
			return overlaySurfaceColors(tokens())
		}))
		if !structured {
			panel.Style(style.When(compactWindow, style.Padding(12, 12, 16, 12)))
		}
		a11yLabel := options.Label
		if a11yLabel == "" {
			a11yLabel = options.Title
		}
		namedControl(panel, a11yLabel, options.Style)
		renderStructuredModalBody(dialog, options, isSheet, tokens, content)
	})
}

func Dialog(open *ui.Signal[bool], options ModalOptions, content func()) {
	modal(headless.Dialog(open), options, dialogBackdrop, dialogFace, false, content)
}

func Sheet(open *ui.Signal[bool], options ModalOptions, content func()) {
	sheet := headless.Drawer(open, headless.DrawerOptions{
		SwipeDirection: headless.SwipeDown,
		SwipeDismiss: &headless.SwipeDismissOptions{
			Fraction: .28, MinDistance: 72, Overshoot: 32,
			Bounds: &ui.Rect{H: 1000}, Animation: defaults.Spring.Snappy,
		},
	})
	modal(sheet, options, style.Of(scrim, sheet.Dock(style.Center)), sheetFace, true, content)
}

func Drawer(open *ui.Signal[bool], options ModalOptions, content func()) {
	direction, cross, panelFace := drawerFace(options.Side)
	drawer := headless.Drawer(open, headless.DrawerOptions{SwipeDirection: direction, DisableSwipe: true})
	modal(drawer, options, style.Of(scrim, drawer.Dock(cross)), panelFace, false, content)
}

func destructiveButtonFace(t Tokens) style.Attr {
	fill := t.Danger
	ink := t.Background
	edge := neutrals[0]
	if !t.Dark {
		ink = neutrals[0]
		edge = neutrals[11]
	}
	hover := fill.MixOklab(edge, .08)
	press := fill.MixOklab(edge, .16)
	return style.Of(
		style.Background(fill), style.TextColor(ink), style.BorderColor(fill),
		style.Hover(style.Background(hover), style.BorderColor(hover), t.Shadows.RestingAttr()),
		style.Pressed(style.Background(press), style.BorderColor(press)),
		style.Disabled(style.Opacity(.52)),
	)
}

func destructiveButton(label string, tokens func() Tokens) ui.Element {
	el := headless.Button(label).BaseStyle(buttonStyle, buttonSizes[Small], style.BorderWidth(1), buttonPress).
		Style(style.Dynamic(func() style.Attr { return destructiveButtonFace(tokens()) }))
	labelContent(el, label, Override{}, nil)
	return el
}

func AlertDialog[Title, Message ui.StringValue](open *ui.Signal[bool], title Title, message Message, buttons ...ui.AlertButton) {
	tokens := CurrentTokens()
	def := -1
	hasDestructive := false
	for i, b := range buttons {
		if b.Destructive {
			hasDestructive = true
		} else {
			def = i
		}
	}
	alert := headless.AlertDialog(open)
	alert.Portal(func(backdrop, panel ui.Element) {
		backdrop.Style(dialogBackdrop)
		panel.BaseStyle(alertPanelFace).Style(style.When(compactWindow, style.Padding(14))).
			Style(style.Dynamic(func() style.Attr { return overlaySurfaceColors(tokens()) })).
			Label(title).Description(message)

		if def < 0 && len(buttons) > 0 {
			panel.TabStop(false).FocusRing(false)
			panel.Focus()
		}

		ui.Text(title).BaseStyle(
			style.FontSize(TypeScale.LG), style.FontWeight(TypeScale.HeadingWeight),
		).Style(style.TextColor(func() style.Color { return tokens().Foreground })).Role(ui.RoleHeading).Level(2)

		if msgStr, ok := any(message).(string); !ok || msgStr != "" {
			msg := ui.Text(message).BaseStyle(
				style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.BodyWeight),
			).Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
			if !ok {
				msg.Hidden(func() bool {
					switch v := any(message).(type) {
					case func() string:
						return v() == ""
					case *ui.Signal[string]:
						return v.Get() == ""
					case *ui.Memo[string]:
						return v.Get() == ""
					default:
						return false
					}
				})
			}
		}

		ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(10, 0, 0, 0)).Children(func() {
			for i, b := range buttons {
				var el ui.Element
				switch {
				case b.Destructive:
					el = destructiveButton(b.Label, tokens)
				case !hasDestructive && i == def:
					el = Button(b.Label, ButtonOptions{Variant: Primary, Size: Small})
				default:
					el = Button(b.Label, ButtonOptions{Variant: Secondary, Size: Small})
				}
				alert.Action(el, b.OnClick).Style(style.MaxWidth(style.Fill))
				if i == def {
					el.AutoFocus()
				}
			}
		})
	})
}

func popup(attrs []style.Attr, content func()) func(ui.Element) {
	tokens := CurrentTokens()
	return func(panel ui.Element) {
		panel.BaseStyle(popupFace).
			Style(style.Dynamic(func() style.Attr { return overlaySurfaceColors(tokens()) })).
			Style(attrs...)
		if content != nil {
			content()
		}
	}
}

func Popover(anchor ui.Element, open *ui.Signal[bool], options PopoverOptions, content func()) {
	headless.Popover(open, headless.PopoverOptions{Placement: options.Placement}).Attach(anchor, popup(options.Style, content))
}

func HoverCard(anchor ui.Element, options ui.PreviewCardOptions, content func(), attrs ...style.Attr) {
	headless.PreviewCard(anchor, popup(attrs, content), headless.PreviewCardOptions{
		Placement: options.Placement, Delay: options.Delay, CloseDelay: options.CloseDelay, Open: options.Open,
	})
}

func Tooltip[Text ui.StringValue](anchor ui.Element, text Text, override Override) {
	TooltipWith(anchor, text, TooltipOptions{Override: override})
}

func TooltipWith[Text ui.StringValue](anchor ui.Element, text Text, options TooltipOptions) {
	tokens := CurrentTokens()
	// An explicit zero placement overrides MyGo’s default tooltip placement.
	if options.Placement != nil {
		anchor.TooltipPlacement(*options.Placement)
	}
	if options.FollowsPointer && len(options.FollowAxes) == 0 {
		options.FollowAxes = []style.Axis{style.Horizontal, style.Vertical}
	}
	headless.Tooltip(anchor, text, func(tip ui.Element) {
		tip.BaseStyle(tipFace).Style(style.Dynamic(func() style.Attr {
			t := tokens()
			return style.Of(
				style.Background(t.Foreground),
				style.TextColor(t.Background),
				style.BorderColor(t.Foreground.MixOklab(t.Background, .14)),
				t.Shadows.RaisedAttr(),
			)
		}))
		labeled(tip, text, options.Override, nil)
	}, headless.TooltipOptions{FollowAxes: options.FollowAxes})
}

// Popconfirm displays a compact confirmation bubble anchored to anchor.
func Popconfirm(anchor ui.Element, open *ui.Signal[bool], options PopconfirmOptions) {
	tokens := CurrentTokens()
	confirmLabel := options.ConfirmLabel
	if confirmLabel == "" {
		confirmLabel = "Confirm"
	}
	cancelLabel := options.CancelLabel
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	if options.Placement.Offset == 0 {
		options.Placement.Offset = 6
	}
	isLoading := func() bool { return options.Loading != nil && options.Loading() }
	opts := headless.PopoverOptions{Placement: options.Placement}
	if options.Loading != nil {
		opts.OnOpenChange = func(next bool, details *headless.ChangeDetails) {
			if !next && isLoading() {
				details.Cancel()
			}
		}
	}
	popover := headless.Popover(open, opts)
	styleAttrs := append([]style.Attr{style.Width(280), style.Padding(14), style.Gap(12)}, options.Style...)
	popover.Attach(anchor, popup(styleAttrs, func() {
		ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Width(style.Fill), style.Align(style.Start), style.Gap(10)).Children(func() {
			iconSVG := lucide.CircleHelp
			if options.Destructive {
				iconSVG = lucide.TriangleAlert
			}
			ui.Icon(iconSVG()).BaseStyle(style.Size(17), style.MarginTop(1), style.NoShrink(true)).
				Style(style.TextColor(func() style.Color {
					t := tokens()
					if options.Destructive {
						return t.Danger
					}
					return t.TextSecondary
				})).AccessHidden(true)
			ui.Column().BaseStyle(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				if options.Title != "" {
					ui.Text(options.Title).BaseStyle(
						style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight),
					).Style(style.TextColor(func() style.Color { return tokens().Foreground })).Role(ui.RoleHeading).Level(3)
				}
				if options.Description != "" {
					ui.Text(options.Description).BaseStyle(
						style.FontSize(TypeScale.XS), style.FontWeight(TypeScale.BodyWeight),
					).Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
				}
			})
		})
		ui.Row().BaseStyle(style.Direction(style.Horizontal), style.Width(style.Fill), style.Justify(style.End), style.Align(style.Center), style.Gap(8)).Children(func() {
			cancelBtn := Button(cancelLabel, ButtonOptions{Variant: Secondary, Size: Small}).
				Disabled(isLoading).
				OnClick(func() {
					if popover.SetOpen(false) && options.OnCancel != nil {
						options.OnCancel()
					}
				})
			var confirmBtn ui.Element
			if options.Destructive {
				confirmBtn = destructiveButton(confirmLabel, tokens)
			} else {
				confirmBtn = Button(confirmLabel, ButtonOptions{Variant: Primary, Size: Small})
			}
			confirmBtn.Disabled(isLoading).OnClick(func() {
				if options.OnConfirm != nil {
					options.OnConfirm()
				}
				popover.SetOpen(false)
			})
			if options.Destructive {
				cancelBtn.AutoFocus()
			} else {
				confirmBtn.AutoFocus()
			}
		})
	}))
}
