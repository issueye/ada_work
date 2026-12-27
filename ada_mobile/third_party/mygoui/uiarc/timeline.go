package uiarc

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TimelineTone selects the semantic color for a Timeline node marker.
type TimelineTone uint8

const (
	TimelineNeutral TimelineTone = iota
	TimelineInfo
	TimelineSuccess
	TimelineWarning
	TimelineDanger
)

// TimelineItem describes one event entry in a Timeline.
type TimelineItem struct {
	ID              string
	Actor           string
	Title           string
	Description     string
	Time            string
	Tone            TimelineTone
	Icon            *ui.SVG
	Avatar          *ui.Bitmap
	Content         func()
	Expandable      bool
	DefaultExpanded bool
	OnClick         func()
}

// TimelineOptions configures Timeline.
type TimelineOptions struct {
	Label   string
	Pending bool
	Style   []s.Attr
}

func timelineToneColor(t Tokens, tone TimelineTone) s.Color {
	switch tone {
	case TimelineInfo:
		return t.Info
	case TimelineSuccess:
		return t.Success
	case TimelineWarning:
		return t.Warning
	case TimelineDanger:
		return t.Danger
	default:
		return t.TextSecondary
	}
}

func timelineMarker(item TimelineItem, pending bool, tokens func() Tokens) ui.Element {
	slot := ui.Box().BaseStyle(
		s.Size(28), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	)
	if pending {
		return slot.Children(func() {
			SpinnerWith(Small, "Pending")
		})
	}
	if item.Avatar != nil {
		return slot.Children(func() {
			AvatarWith(item.Actor, AvatarOptions{Size: AvatarSM, Image: item.Avatar})
		})
	}
	if item.Icon != nil {
		return slot.Children(func() {
			ui.Box().BaseStyle(
				s.Size(28), s.Align(s.Center), s.Justify(s.Center),
				s.Radius(Radii.Pill), s.BorderWidth(1),
			).Style(s.Dynamic(func() s.Attr {
				t := tokens()
				col := timelineToneColor(t, item.Tone)
				bg := t.Surface
				if item.Tone != TimelineNeutral {
					bg = t.Surface.MixOklab(col, .12)
				}
				return s.Of(s.Background(bg), s.BorderColor(t.Border), s.TextColor(col))
			})).Children(func() {
				ui.Icon(item.Icon).BaseStyle(s.Size(14), s.NoShrink(true)).AccessHidden(true)
			})
		})
	}
	return slot.Children(func() {
		ui.Box().BaseStyle(
			s.Size(20), s.Align(s.Center), s.Justify(s.Center),
			s.Radius(Radii.Pill), s.BorderWidth(1),
		).Style(s.Dynamic(func() s.Attr {
			t := tokens()
			col := timelineToneColor(t, item.Tone)
			halo := t.SurfaceMuted
			if item.Tone != TimelineNeutral {
				halo = t.Surface.MixOklab(col, .15)
			}
			return s.Of(s.Background(halo), s.BorderColor(t.Border))
		})).Children(func() {
			dotColor := func() s.Color {
				t := tokens()
				if item.Tone == TimelineNeutral {
					return t.TextMuted
				}
				return timelineToneColor(t, item.Tone)
			}
			ui.Box().BaseStyle(s.Size(8), s.Radius(Radii.Pill)).
				Style(s.Background(dotColor)).AccessHidden(true)
		})
	})
}

func timelineConnector(dashed bool, tokens func() Tokens) {
	line := ui.Box().BaseStyle(
		s.Width(1), s.Grow(1), s.MinHeight(16), s.Margin(4, 0),
	).AccessHidden(true)
	if !dashed {
		line.Style(s.Background(func() s.Color { return tokens().Border }))
		return
	}
	line.Draw(func(p *ui.Painter, r ui.Rect) {
		t := TokensOf(p.Theme())
		for y := r.Y; y < r.Y+r.H; y += 6 {
			h := min(float32(3), r.Y+r.H-y)
			p.Fill(ui.Rect{X: r.X, Y: y, W: 1, H: h}, t.BorderStrong, 0)
		}
	})
}

// Timeline renders a vertical activity feed with 1px t.Border connectors,
// semantic dot/icon/avatar nodes, monospace tabular timestamps, descriptions,
// and custom content slots.
func Timeline(items []TimelineItem, options TimelineOptions) ui.Element {
	tokens := CurrentTokens()
	root := ui.Column().Role(ui.RoleList).
		BaseStyle(s.Width(s.Fill), s.MinWidth(0)).
		Style(options.Style...)
	if options.Label != "" {
		root.Label(options.Label)
	}

	return root.Children(func() {
		for i, it := range items {
			idx := i
			item := it
			last := idx == len(items)-1
			isPending := options.Pending && last
			dashed := options.Pending && idx == len(items)-2
			expanded := ui.NewSignal(!item.Expandable || item.DefaultExpanded)

			ui.Row().Role(ui.RoleListItem).
				BaseStyle(s.Direction(s.Horizontal), s.Align(s.Stretch), s.Gap(12), s.MinWidth(0)).
				Children(func() {
					ui.Column().BaseStyle(s.Width(28), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						timelineMarker(item, isPending, tokens)
						if !last {
							timelineConnector(dashed, tokens)
						}
					})

					padBottom := float32(20)
					if last {
						padBottom = 2
					}
					body := ui.Column().BaseStyle(
						s.Grow(1), s.MinWidth(0), s.Padding(4, 0, padBottom, 0), s.Gap(4),
					)
					body.Children(func() {
						headerContent := func() {
							ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Width(s.Fill), s.MinWidth(0)).Children(func() {
								ui.Row().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Baseline), s.Gap(5), s.Grow(1), s.MinWidth(0), s.Wrap(true)).Children(func() {
									if item.Actor != "" {
										ui.Text(item.Actor).BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight)).
											Style(s.TextColor(func() s.Color { return tokens().Foreground }))
									}
									titleColor := func() s.Color {
										t := tokens()
										if item.Actor != "" {
											return t.TextSecondary
										}
										return t.Foreground
									}
									titleWeight := TypeScale.LabelWeight
									if item.Actor != "" {
										titleWeight = TypeScale.BodyWeight
									}
									ui.Text(item.Title).BaseStyle(s.FontSize(TypeScale.SM), s.FontWeight(titleWeight)).
										Style(s.TextColor(titleColor))
								})
								if item.Time != "" {
									ui.Text(item.Time).BaseStyle(
										s.Font(monoFontFamily), s.FontSize(TypeScale.XS),
										s.FontFeatures("tnum"), s.NoWrap(true), s.NoShrink(true),
									).Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
								}
								if item.Expandable && item.Content != nil {
									rotatingIcon(lucide.ChevronDown, 14, expanded.Get, 180, tokens)
								}
							})
						}

						if item.Expandable && item.Content != nil || item.OnClick != nil {
							trigger := headless.Button(item.Title).Role(ui.RoleButton).
								BaseStyle(s.Width(s.Fill), s.Padding(4, 6), s.Margin(-4, -6), s.Radius(Radii.Badge), s.Cursor(s.CursorPointer), inputMotion).
								Style(s.Dynamic(func() s.Attr {
									t := tokens()
									return s.Of(s.Background(s.Transparent), s.Hover(s.Background(t.SurfaceMuted)))
								})).
								OnClick(func() {
									if item.Expandable && item.Content != nil {
										expanded.Set(!expanded.Peek())
									}
									if item.OnClick != nil {
										item.OnClick()
									}
								})
							if item.Expandable && item.Content != nil {
								trigger.Expanded(expanded.Get)
							}
							trigger.Children(headerContent)
						} else {
							headerContent()
						}

						if item.Description != "" {
							ui.Text(item.Description).BaseStyle(s.FontSize(TypeScale.XS), s.LineHeight(1.45)).
								Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
						}

						if item.Content != nil {
							ui.Show(expanded, func() {
								detailAttrs := []s.Attr{s.Align(s.Start), s.Padding(4, 0, 0, 0), s.Width(s.Fill), s.MinWidth(0)}
								if item.Expandable {
									detailAttrs = append(detailAttrs,
										ui.Animate(&ui.Transition{Animation: defaults.Spring.Smooth, Opacity: true, Height: true}),
										s.Enter(s.Collapse(true), s.Opacity(0)),
										s.Exit(s.Collapse(true), s.Opacity(0)),
									)
								}
								ui.Column().BaseStyle(detailAttrs...).Children(item.Content)
							})
						}
					})
				})
		}
	})
}
