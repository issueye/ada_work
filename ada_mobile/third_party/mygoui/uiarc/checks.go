package uiarc

import (
	"time"

	"github.com/Cyenoch/mygostack/selection"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type CheckOptions struct {
	Override    Override
	Indicator   Slot
	Description string
}

var (
	checkRow    = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true), s.Gap(9), s.MinHeight(28), s.Radius(6))
	checkMotion = ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Pose: true, Colors: true})
	markFace    = s.Of(s.NoShrink(true), s.Size(18), s.Radius(Radii.Checkbox), s.BorderWidth(1), s.Align(s.Center), s.Justify(s.Center), s.GroupPressed(s.Scale(.95)), checkMotion)
	markGlyph   = s.Of(s.Scale(0), s.Checked(s.Scale(1)), checkMotion)
	switchRow   = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true), s.Gap(12), s.MinHeight(28), s.Radius(6))
	switchFace  = s.Of(s.NoShrink(true), s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start),
		s.Width(42), s.Height(24), s.Radius(Radii.Pill), s.Padding(3), s.Checked(s.Justify(s.End)),
		ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Colors: true}))
	switchThumb = s.Of(s.Size(18), s.Radius(Radii.Pill), s.GroupPressed(s.Width(23)),
		ui.Animate(&ui.Transition{Animation: spring(300 * time.Millisecond), Position: true, Width: true, Colors: true}))
)

func wrapChoiceLabel(override *Override) {
	override.Content.Style = append([]s.Attr{s.MinWidth(0), s.Shrink(1), s.NoWrap(false), s.MaxLines(0)}, override.Content.Style...)
}

func (options CheckOptions) build(root ui.Element, label string, row s.Attr, render func() ui.Element) ui.Element {
	tokens := CurrentTokens()
	override := options.Override
	wrapChoiceLabel(&override)
	if options.Description != "" {
		row = s.Of(row, s.Align(s.Start))
		if override.Content.Render == nil {
			override.Content.Render = func() ui.Element {
				return ui.Column().BaseStyle(s.Gap(2), s.MinWidth(0)).Children(func() {
					if label != "" {
						ui.Text(label).BaseStyle(s.FontWeight(TypeScale.LabelWeight)).
							Style(s.TextColor(func() s.Color { return tokens().Foreground }))
					}
					ui.Text(options.Description).BaseStyle(s.FontSize(TypeScale.XS)).
						Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
				})
			}
		}
	}
	return labelContent(root.Group().BaseStyle(row), label, override, func() { options.Indicator.build(render) })
}

func checkMark(active, mixed func() bool, opticalTop bool) ui.Element {
	tokens := CurrentTokens()
	face := markFace
	if opticalTop {
		face = s.Of(markFace, s.MarginTop(1))
	}
	box := ui.Box().BaseStyle(face).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			return s.Of(
				s.Background(t.Surface), s.BorderColor(t.BorderStrong),
				s.GroupHover(s.BorderColor(t.TextMuted)),
				s.Checked(s.Background(t.Control.On), s.BorderColor(t.Control.On)),
			)
		})).Checked(active)
	return box.Children(func() {
		checked := active
		if mixed != nil {
			checked = func() bool { return active() && !mixed() }
		}
		ui.Box().BaseStyle(markGlyph, s.Size(18)).Checked(checked).Draw(func(p *ui.Painter, r ui.Rect) {
			ink := TokensOf(p.Theme()).Control.Glyph
			sx, sy := r.W/18, r.H/18
			var path ui.Path
			path.MoveTo(r.X+4.25*sx, r.Y+9.25*sy).LineTo(r.X+7.25*sx, r.Y+12.25*sy).LineTo(r.X+13.75*sx, r.Y+5.75*sy)
			p.StrokePath(&path, 1.85*sx, ink)
		})
		if mixed != nil {
			ui.Box().BaseStyle(s.Position(s.Absolute), s.Insets(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Box().BaseStyle(markGlyph, s.Size(18)).Checked(mixed).Draw(func(p *ui.Painter, r ui.Rect) {
					sx := r.W / 18
					var path ui.Path
					path.MoveTo(r.X+3.75*sx, r.Y+r.H/2).LineTo(r.X+14.25*sx, r.Y+r.H/2)
					p.StrokePath(&path, 2*sx, TokensOf(p.Theme()).Control.Glyph)
				})
			})
		}
	})
}

func Checkbox(checked *ui.Signal[bool], label string, options CheckOptions) ui.Element {
	return options.build(headless.Checkbox(checked, label), label, checkRow, func() ui.Element {
		return checkMark(checked.Get, nil, options.Description != "")
	})
}

func CheckboxState(state *ui.Signal[ui.CheckState], label string, options CheckOptions) ui.Element {
	return options.build(headless.TriStateCheckbox(state, label), label, checkRow, func() ui.Element {
		return checkMark(
			func() bool { return state.Get() != ui.CheckOff },
			func() bool { return state.Get() == ui.CheckMixed },
			options.Description != "",
		)
	})
}

func Switch(on *ui.Signal[bool], label string, options CheckOptions) ui.Element {
	tokens := CurrentTokens()
	return options.build(headless.Switch(on, label), label, switchRow, func() ui.Element {
		track := ui.Box().BaseStyle(switchFace).
			Style(s.Dynamic(func() s.Attr {
				t := tokens()
				return s.Of(
					s.Background(t.Control.Track),
					s.GroupHover(s.Background(t.Control.TrackHover)),
					s.Checked(s.Background(t.Control.On)),
				)
			})).Checked(on)
		return track.Children(func() {
			ui.Box().BaseStyle(switchThumb).
				Style(s.Dynamic(func() s.Attr {
					t := tokens()
					return s.Of(
						s.Background(t.Control.Thumb),
						t.Control.ThumbShadowAttr(),
						s.Checked(s.Background(t.Control.ThumbOn)),
					)
				})).Checked(on)
		})
	})
}

// CheckboxOption maps one visible key to a labeled row. When using
// SyncDisabled, pass the same disabled predicate to the corresponding row.
type CheckboxOption[K comparable] struct {
	Key      K
	Label    string
	Disabled func() bool
	Options  CheckOptions
}

// CheckboxGroup displays the visible keys of a multiple selection. Sync the
// model with the items in display order. An empty parent omits the bulk action.
func CheckboxGroup[K comparable](model *selection.Model[K], label, parent string, items []CheckboxOption[K], attrs ...s.Attr) ui.Element {
	group := headless.CheckboxGroup(model, label)
	return group.Root.BaseStyle(s.Gap(4), s.MinWidth(0)).Style(attrs...).Children(func() {
		if parent != "" {
			CheckOptions{}.build(group.Parent(parent), parent, checkRow, func() ui.Element {
				return checkMark(func() bool { return model.CheckState() != selection.Unchecked },
					func() bool { return model.CheckState() == selection.Indeterminate }, false)
			})
		}
		for _, item := range items {
			row := group.Item(item.Key, item.Label)
			if parent != "" {
				row.Style(s.MarginStart(27))
			}
			if item.Disabled != nil {
				row.Disabled(item.Disabled)
			}
			item.Options.build(row, item.Label, checkRow, func() ui.Element {
				return checkMark(func() bool { return model.IsSelected(item.Key) }, nil, item.Options.Description != "")
			})
		}
	})
}
