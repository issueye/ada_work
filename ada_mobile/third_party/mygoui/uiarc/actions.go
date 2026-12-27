package uiarc

import (
	"context"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ButtonGroupOrientation selects horizontal or vertical segment layout.
type ButtonGroupOrientation uint8

const (
	ButtonGroupHorizontal ButtonGroupOrientation = iota
	ButtonGroupVertical
)

// ButtonGroupVariant selects bordered surface or primary solid fill.
type ButtonGroupVariant uint8

const (
	ButtonGroupOutline ButtonGroupVariant = iota
	ButtonGroupSolid
)

// ButtonGroupItem describes one segment inside ButtonGroup.
type ButtonGroupItem struct {
	ID       string
	Label    string
	Icon     *ui.SVG
	IconOnly bool
	Disabled bool
	OnClick  func()
	Override Override
}

// ButtonGroupOptions configures ButtonGroup.
type ButtonGroupOptions struct {
	Label       string
	Orientation ButtonGroupOrientation
	Variant     ButtonGroupVariant
	Size        Size
	Disabled    bool
	Style       []s.Attr
}

func groupCornerRadius(i, total int, vertical bool) s.Attr {
	r := Radii.Control
	if total <= 1 {
		return s.Radius(r)
	}
	first, last := i == 0, i == total-1
	if vertical {
		switch {
		case first:
			return s.Radius(r, r, 0, 0)
		case last:
			return s.Radius(0, 0, r, r)
		default:
			return s.Radius(0)
		}
	}
	switch {
	case first:
		return s.Radius(r, 0, 0, r)
	case last:
		return s.Radius(0, r, r, 0)
	default:
		return s.Radius(0)
	}
}

func groupSegmentFace(variant ButtonGroupVariant, t Tokens) s.Attr {
	if variant == ButtonGroupSolid {
		divider := t.Background.MixOklab(t.Foreground, .22)
		hover := t.Foreground.MixOklab(t.Background, .10)
		press := t.Foreground.MixOklab(t.Background, .18)
		return s.Of(
			s.Background(t.Foreground),
			s.TextColor(t.Background),
			s.BorderColor(divider),
			s.Hover(s.Background(hover), s.ZIndex(1)),
			s.Pressed(s.Background(press), s.ZIndex(1)),
			s.Focused(s.ZIndex(2), s.BorderColor(t.Focus)),
			s.Disabled(s.Opacity(.52)),
		)
	}
	return s.Of(
		s.Background(t.Surface),
		s.TextColor(t.Foreground),
		s.BorderColor(t.Border),
		s.Hover(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderStrong), s.ZIndex(1)),
		s.Pressed(s.Background(t.SurfaceMuted), s.BorderColor(t.BorderStrong), s.ZIndex(1)),
		s.Focused(s.BorderColor(t.Foreground), s.ZIndex(2)),
		s.Disabled(s.Opacity(1), s.Background(t.SurfaceMuted), s.TextColor(t.TextMuted), s.BorderColor(t.Border)),
	)
}

func groupButtonHeight(sz Size) float32 {
	switch sz {
	case Small:
		return ControlHeights.Small
	case Large:
		return ControlHeights.Large
	default:
		return ControlHeights.Medium
	}
}

// ButtonGroup renders joined buttons sharing 1px borders, outer Radii.Control
// corners, square inner seams, and z-index lifting on hover/focus.
func ButtonGroup(items []ButtonGroupItem, options ButtonGroupOptions) ui.Element {
	tokens := CurrentTokens()
	vertical := options.Orientation == ButtonGroupVertical
	dir := s.Horizontal
	if vertical {
		dir = s.Vertical
	}

	root := ui.Box().Role(ui.RoleGroup).
		BaseStyle(s.Direction(dir), s.Align(s.Stretch), s.NoShrink(true)).
		Style(options.Style...)
	if options.Label != "" {
		root.Label(options.Label)
	}
	if options.Disabled {
		root.Disabled(true)
	}

	h := groupButtonHeight(options.Size)
	return root.Children(func() {
		for i, item := range items {
			it := item
			overlap := s.Attr{}
			if i > 0 {
				if vertical {
					overlap = s.MarginTop(-1)
				} else {
					overlap = s.MarginLeft(-1)
				}
			}
			override := it.Override
			if it.Icon != nil && override.Leading == nil && !it.IconOnly {
				icon := it.Icon
				override.Leading = func() {
					ui.Icon(icon).BaseStyle(s.Size(15), s.NoShrink(true)).AccessHidden(true)
				}
			}
			if it.IconOnly && it.Icon != nil && override.Content.Render == nil {
				icon := it.Icon
				override.Content.Render = func() ui.Element {
					return ui.Icon(icon).BaseStyle(s.Size(16), s.NoShrink(true)).AccessHidden(true)
				}
			}

			sizeAttr := buttonSizes[options.Size]
			if it.IconOnly {
				sizeAttr = s.Of(s.Width(h), s.MinHeight(h), s.Padding(0))
			} else if vertical {
				sizeAttr = s.Of(sizeAttr, s.Width(s.Fill), s.Justify(s.Start))
			}

			btn := headless.Button(it.Label).
				BaseStyle(
					buttonStyle,
					sizeAttr,
					s.BorderWidth(1),
					groupCornerRadius(i, len(items), vertical),
					overlap,
				).
				Style(s.Dynamic(func() s.Attr {
					return groupSegmentFace(options.Variant, tokens())
				}))
			if options.Disabled || it.Disabled {
				btn.Disabled(true)
			}
			if it.OnClick != nil {
				btn.OnClick(it.OnClick)
			}
			if it.IconOnly {
				btn.Style(override.Style...).Children(func() {
					override.Content.build(func() ui.Element { return ui.Box() })
				})
			} else {
				labelContent(btn, it.Label, override, nil)
			}
		}
	})
}

// ActionPhase is the explicit state machine of ActionButton.
type ActionPhase uint8

const (
	ActionIdle ActionPhase = iota
	ActionLoading
	ActionSuccess
	ActionError
)

// ActionButtonOptions configures ActionButton.
type ActionButtonOptions struct {
	Variant      ButtonVariant
	Size         Size
	LoadingLabel string
	SuccessLabel string
	ErrorLabel   string
	// ResetAfter restores ActionIdle after Success/Error; negative disables auto-reset.
	ResetAfter time.Duration
	// MinWidth prevents layout jitter between states; zero defaults to 120 DIPs, negative disables.
	MinWidth float32
	// Phase optionally binds an external state signal (useful for observation or presets).
	Phase    *ui.Signal[ActionPhase]
	OnError  func(error)
	Override Override
}

func stopManagedTimer(cancel *func()) {
	if *cancel != nil {
		(*cancel)()
		*cancel = nil
	}
}

func startManagedTimer(window *ui.Context, cancel *func(), d time.Duration, fn func()) {
	stopManagedTimer(cancel)
	if d <= 0 {
		return
	}
	*cancel = window.After(d, func() {
		*cancel = nil
		fn()
	})
}

func actionSemanticColor(primaryBg bool, t Tokens, positive bool) s.Color {
	if primaryBg {
		alt := light
		if !t.Dark {
			alt = dark
		}
		if positive {
			return alt.Tones.Green
		}
		return alt.Tones.Rose
	}
	if positive {
		return t.Success
	}
	return t.Danger
}

func actionButtonFace(variant ButtonVariant, phase ActionPhase, t Tokens) s.Attr {
	base := buttonFaceFor(variant, t)
	if variant == Primary {
		return base
	}
	switch phase {
	case ActionSuccess:
		return s.Of(base, s.BorderColor(t.Border.MixOklab(t.Success, .55)))
	case ActionError:
		return s.Of(base, s.BorderColor(t.Border.MixOklab(t.Danger, .65)))
	default:
		return base
	}
}

// ActionButton executes an asynchronous callback with explicit Idle/Loading/Success/Error
// states, re-entry protection, spinner/check feedback, stable minimum width, and automatic cleanup.
func ActionButton(label string, action func(context.Context) error, options ActionButtonOptions) ui.Element {
	window := ui.Current()
	tokens := CurrentTokens()

	loadingLabel := options.LoadingLabel
	if loadingLabel == "" {
		loadingLabel = label
	}
	successLabel := options.SuccessLabel
	if successLabel == "" {
		successLabel = "Done"
	}
	errorLabel := options.ErrorLabel
	if errorLabel == "" {
		errorLabel = "Failed"
	}
	resetAfter := options.ResetAfter
	if resetAfter == 0 {
		resetAfter = 2200 * time.Millisecond
	}
	minW := options.MinWidth
	if minW == 0 {
		minW = 120
	}

	phase := options.Phase
	if phase == nil {
		phase = ui.NewSignal(ActionIdle)
	}

	displayText := ui.NewMemo(func() string {
		switch phase.Get() {
		case ActionLoading:
			return loadingLabel
		case ActionSuccess:
			return successLabel
		case ActionError:
			return errorLabel
		default:
			return label
		}
	})

	override := options.Override
	if override.Leading == nil {
		override.Leading = func() {
			ui.Show(func() bool { return phase.Get() == ActionLoading }, func() {
				SpinnerWith(Small, "", s.TextColor(func() s.Color {
					t := tokens()
					if options.Variant == Primary {
						return t.Background
					}
					return t.Foreground
				}))
			})
			ui.Show(func() bool {
				p := phase.Get()
				return p == ActionSuccess || p == ActionError
			}, func() {
				ui.Icon(func() *ui.SVG {
					if phase.Get() == ActionError {
						return lucide.CircleAlert()
					}
					return lucide.Check()
				}).BaseStyle(s.Size(15), s.NoShrink(true)).
					Style(s.TextColor(func() s.Color {
						return actionSemanticColor(options.Variant == Primary, tokens(), phase.Get() == ActionSuccess)
					})).
					ContentTransition(ui.ContentTransition{Morph: true, Animation: defaults.Spring.Snappy}).
					AccessHidden(true)
			})
		}
	}
	if override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return movingLabel(displayText.Get)
		}
	}

	var widthAttr s.Attr
	if minW > 0 {
		widthAttr = s.MinWidth(minW)
	}
	btn := headless.Button(label).
		BaseStyle(
			buttonStyle,
			buttonSizes[options.Size],
			s.Width(s.Fit),
			s.Height(s.Fit),
			widthAttr,
			s.BorderWidth(1),
			ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Colors: true, Pose: true, Shadow: true, Width: true}),
		).
		Style(s.Dynamic(func() s.Attr {
			face := actionButtonFace(options.Variant, phase.Get(), tokens())
			if window.Preferences().ReduceMotion {
				return s.Of(face, s.Pressed(s.Scale(1)))
			}
			return s.Of(face, buttonPress)
		})).
		Busy(func() bool { return phase.Get() == ActionLoading })

	labelContent(btn, label, override, nil)

	var generation uint64
	var cancelReset func()
	var cancelWork context.CancelFunc
	cleanup := func() {
		stopManagedTimer(&cancelReset)
		if cancelWork != nil {
			cancelWork()
			cancelWork = nil
		}
	}
	ui.OnCleanup(cleanup)

	return btn.OnClick(func() {
		if phase.Peek() == ActionLoading {
			return
		}
		cleanup()
		generation++
		runID := generation
		if action == nil {
			phase.Set(ActionSuccess)
			startManagedTimer(window, &cancelReset, resetAfter, func() {
				if btn.Valid() && generation == runID {
					phase.Set(ActionIdle)
				}
			})
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancelWork = cancel
		phase.Set(ActionLoading)
		go func() {
			err := action(ctx)
			window.Post(func() {
				if !btn.Valid() || generation != runID || ctx.Err() != nil {
					return
				}
				cancelWork = nil
				if err != nil {
					phase.Set(ActionError)
					if options.OnError != nil {
						options.OnError(err)
					}
				} else {
					phase.Set(ActionSuccess)
				}
				startManagedTimer(window, &cancelReset, resetAfter, func() {
					if btn.Valid() && generation == runID {
						phase.Set(ActionIdle)
					}
				})
			})
		}()
	})
}

// ConfirmMorphPhase is the explicit state machine of ConfirmMorph.
type ConfirmMorphPhase uint8

const (
	ConfirmIdle ConfirmMorphPhase = iota
	ConfirmConfirming
	ConfirmPending
	ConfirmDone
	ConfirmError
)

// ConfirmMorphOptions configures ConfirmMorph.
type ConfirmMorphOptions struct {
	Icon           *ui.SVG
	Prompt         string
	ConfirmLabel   string
	CancelLabel    string
	PendingLabel   string
	DoneLabel      string
	ErrorLabel     string
	Destructive    bool
	ConfirmTimeout time.Duration // default 5s; negative disables
	ResultTimeout  time.Duration // default 2.5s; negative disables
	Size           Size
	Phase          *ui.Signal[ConfirmMorphPhase]
	OnCancel       func()
	OnError        func(error)
	Style          []s.Attr
}

// ConfirmMorph renders an in-place morphing confirmation pill that expands into
// inline Confirm/Cancel actions without interrupting with a modal dialog.
func ConfirmMorph(label string, onConfirm func(context.Context) error, options ConfirmMorphOptions) ui.Element {
	window := ui.Current()
	tokens := CurrentTokens()

	confirmLabel := options.ConfirmLabel
	if confirmLabel == "" {
		if options.Destructive {
			confirmLabel = "Delete"
		} else {
			confirmLabel = "Confirm"
		}
	}
	cancelLabel := options.CancelLabel
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	pendingLabel := options.PendingLabel
	if pendingLabel == "" {
		pendingLabel = "Working..."
	}
	doneLabel := options.DoneLabel
	if doneLabel == "" {
		doneLabel = "Done"
	}
	errorLabel := options.ErrorLabel
	if errorLabel == "" {
		errorLabel = "Failed"
	}
	confirmTimeout := options.ConfirmTimeout
	if confirmTimeout == 0 {
		confirmTimeout = 5 * time.Second
	}
	resultTimeout := options.ResultTimeout
	if resultTimeout == 0 {
		resultTimeout = 2500 * time.Millisecond
	}

	pillH := ControlHeights.Small
	if options.Size == Large {
		pillH = ControlHeights.Large
	} else if options.Size == Medium {
		pillH = 40
	}

	phase := options.Phase
	if phase == nil {
		phase = ui.NewSignal(ConfirmIdle)
	}

	var generation uint64
	var cancelTimer func()
	var cancelWork context.CancelFunc
	hovered := false
	cleanup := func() {
		stopManagedTimer(&cancelTimer)
		if cancelWork != nil {
			cancelWork()
			cancelWork = nil
		}
	}
	ui.OnCleanup(cleanup)

	var triggerBtn, confirmBtn, doneBox, retryBtn, pill ui.Element
	var returnFocus bool
	returnToIdle := func(refocus bool) {
		stopManagedTimer(&cancelTimer)
		p := phase.Peek()
		if p != ConfirmConfirming && p != ConfirmDone && p != ConfirmError {
			return
		}
		phase.Set(ConfirmIdle)
		if p == ConfirmConfirming && options.OnCancel != nil {
			options.OnCancel()
		}
		wasOwned := refocus || returnFocus
		returnFocus = false
		if wasOwned {
			window.Post(func() {
				if triggerBtn.Valid() && phase.Peek() == ConfirmIdle {
					triggerBtn.Focus()
				}
			})
		}
	}

	armTimeout := func(runID uint64) {
		if hovered {
			return
		}
		switch phase.Peek() {
		case ConfirmConfirming:
			if confirmTimeout <= 0 {
				return
			}
			startManagedTimer(window, &cancelTimer, confirmTimeout, func() {
				if pill.Valid() && generation == runID && phase.Peek() == ConfirmConfirming {
					phase.Set(ConfirmIdle)
					if options.OnCancel != nil {
						options.OnCancel()
					}
				}
			})
		case ConfirmDone, ConfirmError:
			if resultTimeout <= 0 {
				return
			}
			startManagedTimer(window, &cancelTimer, resultTimeout, func() {
				if pill.Valid() && generation == runID {
					p := phase.Peek()
					if p == ConfirmDone || p == ConfirmError {
						phase.Set(ConfirmIdle)
					}
				}
			})
		}
	}

	pill = ui.Row().Role(ui.RoleGroup).Label(label).
		BaseStyle(
			s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true),
			s.Width(s.Fit), s.Height(pillH), s.Radius(Radii.Pill), s.BorderWidth(1), s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: defaults.Spring.Morph, Width: true, Colors: true, Opacity: true}),
		).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			border := t.Border
			bg := t.SurfaceRaised
			if phase.Get() == ConfirmConfirming {
				border = t.BorderStrong
			}
			return s.Of(s.Background(bg), s.BorderColor(border), s.TextColor(t.Foreground), t.Shadows.RestingAttr())
		})).
		Style(options.Style...)

	pill.OnHover(func(in bool) {
		hovered = in
		if in {
			stopManagedTimer(&cancelTimer)
			return
		}
		armTimeout(generation)
	})

	pill.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 {
			p := phase.Peek()
			if p == ConfirmConfirming || p == ConfirmDone || p == ConfirmError {
				returnToIdle(true)
				return true
			}
		}
		return false
	})

	pill.OnFocusLeave(func() {
		if phase.Peek() == ConfirmConfirming {
			returnToIdle(false)
		}
	})

	runConfirm := func() {
		if phase.Peek() == ConfirmPending {
			return
		}
		cleanup()
		generation++
		runID := generation
		returnFocus = pill.FocusWithin()
		if onConfirm == nil {
			phase.Set(ConfirmDone)
			armTimeout(runID)
			if returnFocus {
				window.Post(func() {
					if doneBox.Valid() && phase.Peek() == ConfirmDone {
						doneBox.Focus()
					}
				})
			}
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancelWork = cancel
		phase.Set(ConfirmPending)
		go func() {
			err := onConfirm(ctx)
			window.Post(func() {
				if !pill.Valid() || generation != runID || ctx.Err() != nil {
					return
				}
				cancelWork = nil
				if err != nil {
					phase.Set(ConfirmError)
					if options.OnError != nil {
						options.OnError(err)
					}
					if returnFocus {
						window.Post(func() {
							if retryBtn.Valid() && phase.Peek() == ConfirmError {
								retryBtn.Focus()
							}
						})
					}
				} else {
					phase.Set(ConfirmDone)
					if returnFocus {
						window.Post(func() {
							if doneBox.Valid() && phase.Peek() == ConfirmDone {
								doneBox.Focus()
							}
						})
					}
				}
				armTimeout(runID)
			})
		}()
	}

	innerBtnH := max(pillH-8, 26)
	// Start wider states at the current pill width and grow with its spring.
	fit := func(el ui.Element) {
		available := pill.LayoutBounds().W - 2
		if available <= 0 {
			return
		}
		width, _ := el.MeasureWithin(1e30, 1e30)
		if width > available {
			el.Style(s.NoShrink(true), headless.InlineOrigin(), s.Enter(s.Scale(available/width)),
				ui.Animate(&ui.Transition{Animation: defaults.Spring.Morph, Pose: true}))
		}
	}
	pill.Children(func() {
		ui.Show(func() bool { return phase.Get() == ConfirmIdle }, func() {
			btn := headless.Button(label).Ref(&triggerBtn).
				BaseStyle(
					buttonStyle, s.Height(s.Fill), s.Padding(0, 14), s.Radius(Radii.Pill),
					s.FontSize(TypeScale.SM), s.Cursor(s.CursorPointer),
				).
				Style(s.Dynamic(func() s.Attr {
					t := tokens()
					return s.Of(
						s.Background(s.Transparent), s.TextColor(t.Foreground),
						s.Hover(s.Background(t.SurfaceMuted)),
						s.Pressed(s.Background(t.Foreground.Alpha(.09))),
					)
				})).
				OnClick(func() {
					generation++
					runID := generation
					phase.Set(ConfirmConfirming)
					armTimeout(runID)
					window.Post(func() {
						if confirmBtn.Valid() && phase.Peek() == ConfirmConfirming {
							confirmBtn.Focus()
						}
					})
				})
			btn.Children(func() {
				if options.Icon != nil {
					ui.Icon(options.Icon).BaseStyle(s.Size(15), s.NoShrink(true)).
						Style(s.TextColor(func() s.Color { return tokens().TextSecondary })).
						AccessHidden(true)
				}
				ui.Text(label).BaseStyle(s.NoWrap(true))
			})
			fit(btn)
		})

		ui.Show(func() bool { return phase.Get() == ConfirmConfirming }, func() {
			row := ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Padding(0, 4), s.Gap(4))
			row.Children(func() {
				if options.Prompt != "" {
					ui.Text(options.Prompt).BaseStyle(
						s.Padding(0, 6, 0, 10), s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true),
					).Style(s.TextColor(func() s.Color { return tokens().Foreground }))
				}
				headless.Button(cancelLabel).
					BaseStyle(
						buttonStyle, s.Height(innerBtnH), s.Padding(0, 11), s.Radius(Radii.Pill),
						s.FontSize(TypeScale.SM), s.Cursor(s.CursorPointer), buttonPress,
					).
					Style(s.Dynamic(func() s.Attr {
						t := tokens()
						return s.Of(
							s.Background(s.Transparent), s.TextColor(t.TextSecondary),
							s.Hover(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground)),
						)
					})).
					OnClick(func() { returnToIdle(true) }).
					Children(func() { ui.Text(cancelLabel).BaseStyle(s.NoWrap(true)) })

				headless.Button(confirmLabel).Ref(&confirmBtn).
					BaseStyle(
						buttonStyle, s.Height(innerBtnH), s.Padding(0, 12), s.Radius(Radii.Pill),
						s.BorderWidth(1), s.FontSize(TypeScale.SM), s.Cursor(s.CursorPointer), buttonPress,
					).
					Style(s.Dynamic(func() s.Attr {
						t := tokens()
						if options.Destructive {
							return destructiveButtonFace(t)
						}
						return buttonFaceFor(Primary, t)
					})).
					OnClick(runConfirm).
					Children(func() { ui.Text(confirmLabel).BaseStyle(s.NoWrap(true)) })
			})
			fit(row)
		})

		ui.Show(func() bool { return phase.Get() == ConfirmPending }, func() {
			row := ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Padding(0, 14, 0, 12), s.Gap(8)).Children(func() {
				SpinnerWith(Small, "", s.TextColor(func() s.Color { return tokens().TextSecondary }))
				ui.Text(pendingLabel).BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true)).
					Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
			})
			fit(row)
		})

		ui.Show(func() bool { return phase.Get() == ConfirmDone }, func() {
			row := ui.Row().Ref(&doneBox).Focusable().FocusRing(false).
				BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Padding(0, 14, 0, 12), s.Gap(7)).Children(func() {
				ui.Icon(lucide.Check()).BaseStyle(s.Size(15), s.NoShrink(true)).
					Style(s.TextColor(func() s.Color { return tokens().Success })).AccessHidden(true)
				ui.Text(doneLabel).BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true)).
					Style(s.TextColor(func() s.Color { return tokens().Foreground }))
			})
			fit(row)
		})

		ui.Show(func() bool { return phase.Get() == ConfirmError }, func() {
			row := ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Padding(0, 4, 0, 12), s.Gap(6)).Children(func() {
				ui.Icon(lucide.CircleAlert()).BaseStyle(s.Size(15), s.NoShrink(true)).
					Style(s.TextColor(func() s.Color { return tokens().Danger })).AccessHidden(true)
				ui.Text(errorLabel).BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight), s.NoWrap(true)).
					Style(s.TextColor(func() s.Color { return tokens().Danger }))
				headless.Button("Retry").Ref(&retryBtn).
					BaseStyle(buttonStyle, s.Height(innerBtnH), s.Padding(0, 10), s.Radius(Radii.Pill), s.BorderWidth(1), s.FontSize(TypeScale.XS), s.Cursor(s.CursorPointer)).
					Style(s.Dynamic(func() s.Attr { return buttonFaceFor(Secondary, tokens()) })).
					OnClick(runConfirm).
					Children(func() { ui.Text("Retry").BaseStyle(s.NoWrap(true)) })
			})
			fit(row)
		})
	})

	return pill
}
