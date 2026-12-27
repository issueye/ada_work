package uiarc

import (
	"math"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type SplitOptions struct {
	Vertical, Percent bool
	Style             []style.Attr
	Limits            ui.SplitLimits
	Gap               float32
	Reset             float32
	HasReset          bool
	Second            bool
	Collapsed         func() bool
	GripAlways        bool
}

type SidebarOptions struct {
	Header     func(*SidebarItems)
	Footer     func(*SidebarItems)
	Borderless bool
	FadeEdges  bool
	Style      []style.Attr
}

type SidebarSectionOptions struct {
	Open      *ui.Signal[bool]
	Action    *ui.SidebarAction
	Count     string
	CountFunc func() string
	Style     []style.Attr
}

type SidebarItemOptions struct {
	Icon     *ui.SVG
	Style    []style.Attr
	Trailing func()
	Badge    string
	Disabled func() bool
}

var (
	sidebarFace = style.Of(
		style.Width(224), style.NoShrink(true), style.MinHeight(0),
	)
	sidebarBodyFace = style.Of(
		style.Width(style.Fill), style.Grow(1), style.MinHeight(0),
		style.Padding(10), style.Gap(2),
	)
	sidebarSectionHeadFace = style.Of(
		choiceRow, style.Width(style.Fill), style.Gap(6),
		style.Padding(5, 8), style.Radius(8), style.NoShrink(true),
		style.Cursor(style.CursorPointer), inputMotion,
	)
	sidebarSectionActionFace = style.Of(
		shellIconButtonFace, style.Size(22), style.MinHeight(22), style.Radius(6),
		style.Margin(0, 2, 0, 0),
	)
	sidebarSectionPanelFace = style.Of(
		style.Gap(2), style.Padding(0, 0, 0, 17), style.NoShrink(true),
		ui.Animate(&ui.Transition{Animation: defaults.Spring.Smooth}),
		style.Enter(style.Collapse(true)), style.Exit(style.Collapse(true)),
	)
	sidebarItemFace = style.Of(
		choiceRow, style.Gap(8), style.Padding(7, 10), style.Radius(8),
		style.NoWrap(true), style.NoShrink(true),
		style.FontSize(TypeScale.SM), style.Cursor(style.CursorPointer),
		inputMotion,
	)
	barFace = style.Of(
		style.Direction(style.Horizontal), style.Align(style.Center), style.MinWidth(0),
		style.BorderColor(style.Palette.Border),
	)
	toolbarFace = style.Of(
		barFace, style.MinHeight(48), style.Padding(8, 12), style.Gap(8), style.BorderWidth(0, 0, 1, 0),
	)
	statusFace = style.Of(
		barFace, style.NoShrink(true), style.Wrap(true), style.Padding(6, 12), style.Gap(10),
		style.BorderWidth(1, 0, 0, 0), style.FontSize(TypeScale.XS),
		style.FontFeatures("tnum"),
	)
)

const (
	splitGripThick  float32 = 4
	splitGripLength float32 = 32
	splitHitSlop    float64 = 7
)

type splitGripState struct {
	hovered *ui.Signal[bool]
	active  *ui.Signal[bool]
	anim    *ui.Animated
}

func newSplitGrip(window *ui.Context, tokens func() Tokens, target ui.Element, active *ui.Signal[bool]) *splitGripState {
	hovered := ui.NewSignal(false)
	anim := ui.NewAnimated(0, ui.Animation{Duration: defaults.Duration.Fast, Ease: defaults.Ease.Standard})
	ui.Watch(func() bool {
		return hovered.Get() || active.Get()
	}, func(shown, _ bool) {
		targetVal := float32(0)
		if shown {
			targetVal = 1
		}
		if window.Preferences().ReduceMotion || window.Instant() {
			anim.Jump(targetVal)
		} else {
			anim.Set(targetVal)
		}
	})
	ui.Effect(func() {
		anim.Get()
		hovered.Get()
		active.Get()
		tokens()
		target.Repaint()
	})
	return &splitGripState{hovered: hovered, active: active, anim: anim}
}

func (g *splitGripState) progress(p *ui.Painter) float32 {
	if p.ReduceMotion() {
		if g.hovered.Peek() || g.active.Peek() {
			return 1
		}
		return 0
	}
	return g.anim.Peek()
}

func paintSplitDivider(p *ui.Painter, r ui.Rect, t Tokens, vertical bool, center, prog, alphaScale float32, active, drawLine, gripAlways bool) {
	if alphaScale <= 0.005 {
		return
	}
	if drawLine || prog > 0.01 {
		lineColor := t.Border
		if prog > 0.01 {
			lineColor = t.Border.MixOklab(t.BorderStrong, prog)
		}
		if alphaScale < 1 {
			lineColor = lineColor.Alpha(alphaScale)
		}
		if vertical {
			p.Fill(ui.Rect{X: r.X, Y: r.Y + center - 0.5, W: r.W, H: 1}, lineColor, 0)
		} else {
			p.Fill(ui.Rect{X: r.X + center - 0.5, Y: r.Y, W: 1, H: r.H}, lineColor, 0)
		}
	}

	alpha := prog
	scale := float32(0.6 + 0.4*prog)
	if gripAlways {
		alpha = max(alpha, 0.72)
		if prog == 0 {
			scale = 1
		}
	}
	alpha *= alphaScale
	if alpha <= 0.01 {
		return
	}
	gripColor := t.BorderStrong.Alpha(alpha)
	if active {
		gripColor = t.Foreground.Alpha(alpha)
	}
	gripLen := min(splitGripLength*scale, max(r.H-8, 0))
	if vertical {
		gripLen = min(splitGripLength*scale, max(r.W-8, 0))
	}
	if gripLen <= 0 {
		return
	}
	if vertical {
		gx := r.X + (r.W-gripLen)/2
		gy := r.Y + center - splitGripThick/2
		p.Fill(ui.Rect{X: gx, Y: gy, W: gripLen, H: splitGripThick}, gripColor, splitGripThick/2)
	} else {
		gx := r.X + center - splitGripThick/2
		gy := r.Y + (r.H-gripLen)/2
		p.Fill(ui.Rect{X: gx, Y: gy, W: splitGripThick, H: gripLen}, gripColor, splitGripThick/2)
	}
}

func splitDividerCenter(split, firstProbe, secondProbe ui.Element, vertical bool, collapsed func() bool) (center float32, ok bool) {
	if collapsed != nil && ui.Untrack(collapsed) {
		return 0, false
	}
	if !split.Valid() || !firstProbe.Valid() || !secondProbe.Valid() {
		return 0, false
	}
	rb := split.Bounds()
	fb := firstProbe.Bounds()
	sb := secondProbe.Bounds()
	if fb.W <= 0 || fb.H <= 0 || sb.W <= 0 || sb.H <= 0 {
		return 0, false
	}
	if vertical {
		if sb.Y >= fb.Y+fb.H-0.5 {
			return (fb.Y+fb.H+sb.Y)/2 - rb.Y, true
		}
		if fb.Y >= sb.Y+sb.H-0.5 {
			return (sb.Y+sb.H+fb.Y)/2 - rb.Y, true
		}
		return 0, false
	}
	if sb.X >= fb.X+fb.W-0.5 {
		return (fb.X+fb.W+sb.X)/2 - rb.X, true
	}
	if fb.X >= sb.X+sb.W-0.5 {
		return (sb.X+sb.W+fb.X)/2 - rb.X, true
	}
	return 0, false
}

// SplitPane builds a resizable split container aligned with uiarc/resizable-panels:
// smooth hover/active 4×32px centered pill grip, neutral divider hairline, Limits,
// Reset, Second sizing, and beta.13 Collapsed panel hiding.
func SplitPane(size *ui.Signal[float32], options SplitOptions, first, second func()) *ui.SplitElement {
	window := ui.Current()
	tokens := CurrentTokens()

	var firstProbe, secondProbe ui.Element
	wrapPane := func(fn func(), probe *ui.Element) func() {
		return func() {
			if fn != nil {
				fn()
			}
			ui.Box().BaseStyle(style.Position(style.Absolute), style.Insets(0)).
				PassThrough(true).AccessHidden(true).Ref(probe)
		}
	}

	split := headless.SplitPane(size, headless.SplitOptions{
		Vertical: options.Vertical, Percent: options.Percent, Style: options.Style, Limits: options.Limits, Gap: options.Gap,
		Reset: options.Reset, HasReset: options.HasReset, Second: options.Second, Collapsed: options.Collapsed,
	}, wrapPane(first, &firstProbe), wrapPane(second, &secondProbe))

	grip := newSplitGrip(window, tokens, split.Element, ui.NewSignal(false))

	isNearDivider := func(coord float32) bool {
		center, ok := splitDividerCenter(split.Element, firstProbe, secondProbe, options.Vertical, options.Collapsed)
		if !ok {
			return false
		}
		return math.Abs(float64(coord-center)) <= splitHitSlop
	}

	split.OnPointerMove(func(x, y float32) {
		coord := x
		if options.Vertical {
			coord = y
		}
		grip.hovered.Set(isNearDivider(coord))
	})
	split.OnHover(func(in bool) {
		if !in {
			grip.hovered.Set(false)
		}
	})
	split.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			coord := ev.X
			if options.Vertical {
				coord = ev.Y
			}
			if isNearDivider(coord) {
				grip.active.Set(true)
			}
		case ui.InputPointerUp:
			grip.active.Set(false)
		}
	})

	split.DrawOver(func(p *ui.Painter, r ui.Rect) {
		center, ok := splitDividerCenter(split.Element, firstProbe, secondProbe, options.Vertical, options.Collapsed)
		if !ok {
			return
		}
		paintSplitDivider(p, r, TokensOf(p.Theme()), options.Vertical, center, grip.progress(p), 1, grip.active.Peek(), options.Gap <= 0, options.GripAlways)
	})

	return split
}

// SidebarItems binds rows to one sidebar. Capture it in Show and For callbacks.
type SidebarItems struct {
	parts  *headless.SidebarParts
	region headless.SidebarRegion
}

// Sidebar builds a navigation tree with a scrollable body.
func Sidebar(selected *ui.Signal[string], label string, content func(*SidebarItems), attrs ...style.Attr) ui.Element {
	return SidebarWith(selected, label, SidebarOptions{Style: attrs}, content)
}

// SidebarWith builds a configurable sidebar with optional top filter header, bottom status
// footer, edge-fade scrolling, and full keyboard tree navigation.
func SidebarWith(selected *ui.Signal[string], label string, options SidebarOptions, content func(*SidebarItems)) ui.Element {
	tokens := CurrentTokens()
	vibrant := ui.Current().Vibrancy()

	state := headless.Sidebar(selected, label)
	root := state.Root.BaseStyle(sidebarFace)

	background := func() style.Color {
		if vibrant.Get() {
			return style.Transparent
		}
		return tokens().Background
	}
	root.Style(style.Dynamic(func() style.Attr {
		t := tokens()
		var border style.Attr
		if options.Borderless {
			border = style.BorderWidth(0)
		} else if state.RightToLeft() {
			border = style.Of(style.BorderWidth(0, 0, 0, 1), style.BorderColor(t.Border))
		} else {
			border = style.Of(style.BorderWidth(0, 1, 0, 0), style.BorderColor(t.Border))
		}
		return style.Of(style.Background(background()), style.TextColor(t.Foreground), border)
	})).Style(options.Style...)

	return root.Children(func() {
		if options.Header != nil {
			ui.Column().BaseStyle(style.Width(style.Fill), style.NoShrink(true)).Children(func() { options.Header(&SidebarItems{parts: state, region: headless.SidebarHeader}) })
		}
		scrollArea(ScrollAreaOptions{
			FadeEdges: options.FadeEdges,
			Style:     []style.Attr{sidebarBodyFace},
		}, background, func() {
			if content != nil {
				content(&SidebarItems{parts: state, region: headless.SidebarBody})
			}
		})
		if options.Footer != nil {
			ui.Column().BaseStyle(style.Width(style.Fill), style.NoShrink(true)).
				Style(style.Dynamic(func() style.Attr {
					t := tokens()
					return style.Of(style.BorderWidth(1, 0, 0, 0), style.BorderColor(t.BorderSubtle))
				})).
				Children(func() { options.Footer(&SidebarItems{parts: state, region: headless.SidebarFooter}) })
		}
	})
}

// SidebarSection renders a collapsible sidebar group header with 12px Medium muted title,
// optional action button, and optional item count badge.
func SidebarSection(title string, open *ui.Signal[bool], action *ui.SidebarAction, content func(), attrs ...style.Attr) ui.Element {
	return SidebarSectionWith(title, SidebarSectionOptions{
		Open:   open,
		Action: action,
		Style:  attrs,
	}, content)
}

// SidebarSectionWith renders a collapsible sidebar group header aligned with uiarc.dev
// (left rotating chevron, 12px Medium TextMuted label, right tabular-nums Count, and optional Action).
func SidebarSectionWith(title string, options SidebarSectionOptions, content func()) ui.Element {
	tokens := CurrentTokens()
	open := options.Open
	countText := func() string {
		if options.CountFunc != nil {
			return options.CountFunc()
		}
		return options.Count
	}

	section := ui.Column().BaseStyle(style.Gap(2), style.NoShrink(true), style.Padding(8, 0, 0, 0)).
		Style(options.Style...)

	return section.Children(func() {
		buildHeadContent := func() {
			if open != nil {
				rotatingIcon(lucide.ChevronRight, 13, open.Get, 90, tokens)
			}
			ui.Text(title).BaseStyle(
				style.FontSize(TypeScale.XS), style.FontWeight(TypeScale.LabelWeight),
				style.Grow(1), style.SingleLine(true), style.MinWidth(0),
			).Style(style.TextColor(func() style.Color { return tokens().TextMuted }))
			if options.Count != "" || options.CountFunc != nil {
				ui.Text(countText).BaseStyle(
					style.FontSize(TypeScale.XS), style.FontWeight(TypeScale.BodyWeight),
					style.FontFeatures("tnum"), style.NoShrink(true),
				).Style(style.TextColor(func() style.Color { return tokens().TextMuted }))
			}
		}

		headColors := style.Dynamic(func() style.Attr {
			t := tokens()
			if open == nil {
				return style.Of(style.Background(style.Transparent), style.Cursor(style.CursorDefault))
			}
			return style.Of(
				style.Background(style.Transparent),
				style.Hover(style.Background(t.SurfaceMuted)),
			)
		})

		if options.Action != nil {
			action := options.Action
			ui.Row().BaseStyle(choiceRow, style.Width(style.Fill), style.NoShrink(true)).Children(func() {
				headless.SidebarSection(title, open).BaseStyle(sidebarSectionHeadFace, style.Grow(1)).Style(headColors).
					Children(buildHeadContent)
				btn := headless.Button(action.Label).BaseStyle(sidebarSectionActionFace).
					Style(style.Dynamic(func() style.Attr { return shellIconColors(tokens()) })).
					Tooltip(action.Label).
					OnClick(func() {
						if action.OnClick != nil {
							action.OnClick()
						}
					})
				if action.Icon != nil {
					btn.Children(func() {
						ui.Icon(action.Icon).BaseStyle(style.Size(14), style.NoShrink(true)).AccessHidden(true)
					})
				}
			})
		} else {
			headless.SidebarSection(title, open).BaseStyle(sidebarSectionHeadFace).Style(headColors).
				Children(buildHeadContent)
		}

		if open == nil {
			if content != nil {
				content()
			}
			return
		}

		ui.Show(open, func() {
			panel := ui.Column().BaseStyle(sidebarSectionPanelFace)
			if content != nil {
				panel.Children(content)
			}
		})
	})
}

// Item renders a navigation row with the sidebar's selection and keyboard behavior.
func (items *SidebarItems) Item(id, label string, options SidebarItemOptions) ui.Element {
	tokens := CurrentTokens()
	el := items.parts.Item(id, label, headless.SidebarItemOptions{Region: items.region, Disabled: options.Disabled})
	el.BaseStyle(sidebarItemFace, style.Of(options.Style...))

	el.Style(style.Dynamic(func() style.Attr {
		t := tokens()
		if items.parts.Selected(id) {
			return style.Of(
				style.Background(t.SurfaceMuted),
				style.TextColor(t.Foreground),
				style.FontWeight(TypeScale.LabelWeight),
				style.Hover(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground)),
			)
		}
		return style.Of(
			style.TextColor(t.TextSecondary),
			style.FontWeight(TypeScale.BodyWeight),
			style.Hover(style.Background(t.SurfaceHover), style.TextColor(t.Foreground)),
			style.Disabled(style.Opacity(.45), style.Cursor(style.CursorDefault)),
		)
	}))

	return el.Children(func() {
		if options.Icon != nil {
			ui.Icon(options.Icon).BaseStyle(style.Size(16), style.NoShrink(true)).
				Style(style.TextColor(func() style.Color {
					t := tokens()
					if items.parts.Selected(id) {
						return t.Foreground
					}
					return t.TextSecondary
				})).
				AccessHidden(true)
		}
		ui.Text(label).BaseStyle(style.Grow(1), style.SingleLine(true), style.MinWidth(0))
		if options.Badge != "" {
			Badge(options.Badge, Override{})
		}
		if options.Trailing != nil {
			options.Trailing()
		}
	})
}

// Toolbar builds a horizontal toolbar with FocusGroup navigation and automatic More overflow
// menu while keeping Secondary button borders and backgrounds intact.
func Toolbar(label string, content func(), attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	vibrant := ui.Current().Vibrancy()
	el := headless.OverflowToolbar(label, content).BaseStyle(toolbarFace).
		Style(style.Dynamic(func() style.Attr {
			t := tokens()
			bg := t.Background
			if vibrant.Get() {
				bg = style.Transparent
			}
			return style.Of(style.Background(bg), style.BorderColor(t.Border), style.TextColor(t.Foreground))
		}))
	return el.Style(attrs...)
}

// StatusBar builds a bottom status strip consuming surface, border, and muted text tokens.
func StatusBar(label string, content func(), attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	vibrant := ui.Current().Vibrancy()
	el := ui.Row().BaseStyle(statusFace).Role(ui.RoleStatus).
		Style(style.Dynamic(func() style.Attr {
			t := tokens()
			bg := t.Background
			if vibrant.Get() {
				bg = style.Transparent
			}
			return style.Of(style.Background(bg), style.BorderColor(t.Border), style.TextColor(t.TextMuted))
		}))
	return namedControl(el, label, attrs).Children(content)
}

func ZStack(content func(), attrs ...style.Attr) ui.Element {
	return ui.ZStack().Style(attrs...).Children(content)
}

// BindShortcut follows a user-editable window shortcut. A zero key unbinds it.
func BindShortcut(key ui.Reader[ui.KeyShortcut], run func()) {
	ui.For(func() []ui.KeyShortcut {
		current := key.Get()
		if current.IsZero() {
			return nil
		}
		return []ui.KeyShortcut{current}
	}, func(current ui.KeyShortcut) ui.KeyShortcut { return current }, func(current ui.KeyShortcut) {
		ui.Shortcut(current.Mods, current.Key, run)
	})
}

// BackDrag attaches a back gesture to a dedicated handle. Distance is the
// full slide in DIPs, negative for a right-to-left drag.
func BackDrag(handle ui.Element, router *ui.Router, distance float32) ui.Element {
	if distance == 0 {
		panic("mygoui: BackDrag requires a nonzero distance")
	}
	var gesture *ui.BackGesture
	var start float32
	cancel := func() {
		gesture.Cancel()
		gesture = nil
	}
	ui.OnCleanup(cancel)
	ui.Watch(router.Location, func(string, string) { cancel() })
	return handle.OnPointer(func(event ui.PointerEvent) {
		if event.Button != 0 && event.Kind != ui.PointerCancel {
			return
		}
		progress := (event.Window.X - start) / distance
		switch event.Kind {
		case ui.PointerPress:
			cancel()
			gesture, start = router.BeginBack(), event.Window.X
		case ui.PointerMove:
			gesture.Update(progress)
		case ui.PointerRelease:
			if progress >= .5 {
				gesture.Finish()
				gesture = nil
			} else {
				cancel()
			}
		case ui.PointerCancel:
			cancel()
		}
	})
}
