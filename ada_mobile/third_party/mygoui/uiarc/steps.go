package uiarc

import (
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// IntValue accepts an integer or any reactive integer reader.
type IntValue interface {
	~int | func() int | *ui.Signal[int] | *ui.Memo[int] | *ui.Async[int]
}

func readIntValue[V IntValue](value V) func() int {
	switch v := any(value).(type) {
	case func() int:
		return v
	case *ui.Signal[int]:
		return v.Get
	case *ui.Memo[int]:
		return v.Get
	case *ui.Async[int]:
		return v.Get
	case int:
		return func() int { return v }
	default:
		return func() int { return 0 }
	}
}

// StepStatus overrides or reports the state of a step inside Steps.
type StepStatus uint8

const (
	StepAuto StepStatus = iota
	StepCompleted
	StepCurrent
	StepUpcoming
	StepError
)

// StepsOrientation selects horizontal or vertical flow for Steps.
type StepsOrientation uint8

const (
	StepsHorizontal StepsOrientation = iota
	StepsVertical
)

// StepItem describes one step in a Steps sequence.
type StepItem struct {
	ID          string
	Title       string
	Description string
	Error       string
	Status      StepStatus
}

// StepsOptions configures Steps.
type StepsOptions struct {
	Orientation         StepsOrientation
	Label               string
	OnSelect            func(index int)
	AllowUpcomingSelect bool
	Style               []s.Attr
}

func resolveStepState(index, current int, item StepItem) StepStatus {
	if item.Status == StepError || item.Error != "" {
		return StepError
	}
	if item.Status != StepAuto {
		return item.Status
	}
	switch {
	case index < current:
		return StepCompleted
	case index == current:
		return StepCurrent
	default:
		return StepUpcoming
	}
}

const stepMarkerSize float32 = 28

func stepMarker(index int, state func() StepStatus, tokens func() Tokens) ui.Element {
	// Outer 34px slot holds the optional 3px halo ring behind the 28px disc without shifting layout.
	slot := ui.Box().BaseStyle(
		s.Size(stepMarkerSize+6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Radius(Radii.Pill), inputMotion,
	).Style(s.Dynamic(func() s.Attr {
		t := tokens()
		switch state() {
		case StepCurrent:
			return s.Background(t.Control.OnSubtle)
		case StepError:
			return s.Background(t.Danger.Alpha(.14))
		default:
			return s.Background(s.Transparent)
		}
	}))

	return slot.Children(func() {
		disc := ui.Box().BaseStyle(
			s.Size(stepMarkerSize), s.Align(s.Center), s.Justify(s.Center),
			s.Radius(Radii.Pill), s.BorderWidth(1.5), inputMotion,
		).Style(s.Dynamic(func() s.Attr {
			t := tokens()
			switch state() {
			case StepCompleted:
				return s.Of(s.Background(t.Control.On), s.BorderColor(t.Control.On), s.TextColor(t.Control.Glyph))
			case StepCurrent:
				return s.Of(s.Background(t.Surface), s.BorderColor(t.Control.On), s.TextColor(t.Foreground))
			case StepError:
				return s.Of(s.Background(t.Surface.MixOklab(t.Danger, .10)), s.BorderColor(t.Danger), s.TextColor(t.Danger))
			default:
				return s.Of(s.Background(t.Surface), s.BorderColor(t.BorderStrong), s.TextColor(t.TextMuted))
			}
		}))

		disc.Children(func() {
			ui.Show(func() bool {
				st := state()
				return st == StepCompleted || st == StepError
			}, func() {
				ui.Icon(func() *ui.SVG {
					if state() == StepError {
						return lucide.CircleAlert()
					}
					return lucide.Check()
				}).BaseStyle(s.Size(14), s.NoShrink(true)).AccessHidden(true)
			}, func() {
				ui.Text(strconv.Itoa(index+1)).BaseStyle(
					s.FontSize(TypeScale.XS), s.FontWeight(TypeScale.LabelWeight), s.FontFeatures("tnum"),
				)
			})
		})
		disc.AccessHidden(true)
	})
}

func stepTextColumn(item StepItem, state func() StepStatus, centered bool, tokens func() Tokens) {
	colAttrs := s.Of(s.Gap(2), s.MinWidth(0))
	textAlign := s.Start
	if centered {
		colAttrs = s.Of(colAttrs, s.Align(s.Center))
		textAlign = s.Center
	}
	ui.Column().BaseStyle(colAttrs).Children(func() {
		ui.Text(item.Title).BaseStyle(
			s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight),
			s.NoWrap(true), s.TextAlign(textAlign),
		).
			Style(s.TextColor(func() s.Color {
				t := tokens()
				switch state() {
				case StepCurrent, StepError:
					return t.Foreground
				case StepCompleted:
					return t.TextSecondary
				default:
					return t.TextMuted
				}
			}))
		if detail := item.Error; detail != "" {
			ui.Text(detail).BaseStyle(s.FontSize(TypeScale.XS), s.LineHeight(1.35), s.TextAlign(textAlign)).
				Style(s.TextColor(func() s.Color { return tokens().Danger }))
		} else if item.Description != "" {
			ui.Text(item.Description).BaseStyle(s.FontSize(TypeScale.XS), s.LineHeight(1.35), s.TextAlign(textAlign)).
				Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
		}
	})
}

// Steps renders a horizontal or vertical multi-step process indicator with reactive
// current step, completed checkmarks, current ring, error states, and optional step selection.
func Steps[V IntValue](items []StepItem, current V, options StepsOptions) ui.Element {
	tokens := CurrentTokens()
	readCurrent := readIntValue(current)
	vertical := options.Orientation == StepsVertical

	dir := s.Horizontal
	axis := ui.Horizontal
	if vertical {
		dir = s.Vertical
		axis = ui.Vertical
	}
	root := ui.Box().Role(ui.RoleList).
		BaseStyle(s.Direction(dir), s.Align(s.Stretch), s.Width(s.Fill), s.MinWidth(0)).
		FocusGroup(axis).
		Style(options.Style...)
	if options.Label != "" {
		root.Label(options.Label)
	}

	return root.Children(func() {
		for i, it := range items {
			idx := i
			item := it
			last := idx == len(items)-1
			state := func() StepStatus { return resolveStepState(idx, readCurrent(), item) }
			clickable := func() bool {
				if options.OnSelect == nil {
					return false
				}
				st := state()
				return st == StepCompleted || (options.AllowUpcomingSelect && st != StepCurrent)
			}

			makeConnector := func(verticalLine bool) {
				if last {
					return
				}
				base := s.Of(s.Height(2), s.Grow(1), s.MinWidth(16), s.Margin(0, 6, 0, 2), s.Radius(Radii.Pill), inputMotion)
				if verticalLine {
					base = s.Of(s.Width(2), s.Grow(1), s.MinHeight(18), s.Margin(4, 0), s.Radius(Radii.Pill), inputMotion)
				}
				ui.Box().BaseStyle(base).
					Style(s.Background(func() s.Color {
						t := tokens()
						if state() == StepCompleted {
							return t.Control.On
						}
						return t.Border
					})).
					AccessHidden(true)
			}

			wrapSelectable := func(render func()) ui.Element {
				if options.OnSelect == nil {
					return ui.Box().Role(ui.RoleListItem).Children(render)
				}
				btn := headless.Button(item.Title).Role(ui.RoleButton).
					BaseStyle(s.Radius(Radii.Badge), s.Cursor(s.CursorDefault)).
					Style(s.Dynamic(func() s.Attr {
						if clickable() {
							return s.Of(s.Cursor(s.CursorPointer), s.Hover(s.Opacity(.88)))
						}
						return s.Of()
					})).
					Selected(func() bool { return state() == StepCurrent }).
					Disabled(func() bool { return !clickable() && state() != StepCurrent }).
					OnClick(func() {
						if clickable() {
							options.OnSelect(idx)
						}
					})
				return btn.Children(render)
			}

			if vertical {
				ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Stretch), s.Gap(10), s.MinWidth(0)).Children(func() {
					ui.Column().BaseStyle(s.Width(stepMarkerSize+6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						if options.OnSelect != nil {
							wrapSelectable(func() { stepMarker(idx, state, tokens) })
						} else {
							stepMarker(idx, state, tokens)
						}
						makeConnector(true)
					})
					padBottom := float32(18)
					if last {
						padBottom = 2
					}
					vTextBox := ui.Box().BaseStyle(s.Grow(1), s.MinWidth(0), s.Padding(6, 0, padBottom, 0)).Children(func() {
						stepTextColumn(item, state, false, tokens)
					})
					if options.OnSelect != nil {
						vTextBox.OnClick(func() {
							if clickable() {
								options.OnSelect(idx)
							}
						})
					}
				})
				continue
			}

			makeHorizontalHalf := func(visible bool, edgeIdx int) {
				if !visible {
					ui.Box().BaseStyle(s.Grow(1), s.Basis(0), s.MinWidth(4)).AccessHidden(true)
					return
				}
				ui.Box().BaseStyle(s.Height(2), s.Grow(1), s.Basis(0), s.MinWidth(8)).
					Style(s.Background(func() s.Color {
						t := tokens()
						if resolveStepState(edgeIdx, readCurrent(), items[edgeIdx]) == StepCompleted {
							return t.Control.On
						}
						return t.Border
					})).
					AccessHidden(true)
			}

			ui.Column().BaseStyle(s.Direction(s.Vertical), s.Align(s.Center), s.Grow(1), s.Basis(0), s.Gap(6), s.MinWidth(0)).Children(func() {
				ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill), s.Gap(3), s.MinWidth(0)).Children(func() {
					makeHorizontalHalf(idx > 0, idx-1)
					wrapSelectable(func() { stepMarker(idx, state, tokens) })
					makeHorizontalHalf(!last, idx)
				})
				textBox := ui.Box().BaseStyle(s.Padding(0, 4)).Children(func() {
					stepTextColumn(item, state, true, tokens)
				})
				if options.OnSelect != nil {
					textBox.OnClick(func() {
						if clickable() {
							options.OnSelect(idx)
						}
					})
				}
			})
		}
	})
}
