package uiarc

import (
	"fmt"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const defaultReorderRowHeight float32 = 56

// ReorderableOptions configures a ReorderableList.
type ReorderableOptions[Item any, Key comparable] struct {
	Label        string
	Style        []s.Attr
	RowStyle     []s.Attr
	RowHeight    float32
	Selected     *ui.Signal[Key]
	OnReorder    func(rows []int, to int)
	RowLabel     func(Item) string
	ShowPosition bool
	Borderless   bool
}

var (
	reorderRowFace = s.Of(
		choiceRow, s.Gap(12), s.Padding(7, 14, 7, 7), s.Radius(collectionRowRadius),
		s.BorderWidth(1), s.BorderColor(s.Transparent),
		ui.Animate(&ui.Transition{Animation: defaults.Spring.Snappy, Colors: true, Shadow: true, Pose: true}),
		neutralRowColors,
	)
	reorderHandleFace = s.Of(
		s.Size(36), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Cursor(s.CursorGrab), inputMotion,
	)
)

// ReorderableList renders a bordered list whose rows can be reordered by
// dragging or with Alt+Up / Alt+Down while keeping selection and focus intact.
func ReorderableList[Item any, Key comparable, Items ui.ListValue[Item]](
	items Items,
	key func(Item) Key,
	row func(Item, ui.ListRow),
	options ReorderableOptions[Item, Key],
) *ui.ListElement[Item, Key] {
	tokens := CurrentTokens()
	list := headless.ReorderableList(items, key, func(item Item, lr ui.ListRow) {
		dragging := ui.NewSignal(false)
		lr.Element().OnDragging(dragging.Set).Style(s.Dynamic(func() s.Attr {
			if !dragging.Get() {
				return s.Attr{}
			}
			t := tokens()
			return s.Of(
				s.Background(t.SurfaceRaised),
				s.BorderColor(t.BorderStrong),
				s.Scale(1.015),
				t.Shadows.FloatingAttr(),
			)
		}))

		ui.Box().Group().
			BaseStyle(reorderHandleFace).
			Style(s.Dynamic(func() s.Attr {
				t := tokens()
				if dragging.Get() {
					return s.Of(s.Background(t.Border), s.TextColor(t.Foreground), s.Cursor(s.CursorGrabbing))
				}
				return s.Of(
					s.Background(t.SurfaceMuted), s.TextColor(t.TextMuted),
					s.Hover(s.Background(t.Border), s.TextColor(t.Foreground)),
				)
			})).
			Children(func() {
				ui.Icon(lucide.GripVertical()).BaseStyle(s.Size(16), s.NoShrink(true)).AccessHidden(true)
			})

		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
			row(item, lr)
		})

		if options.ShowPosition {
			ui.Text(func() string {
				return fmt.Sprintf("%02d", lr.Index()+1)
			}).BaseStyle(s.FontSize(TypeScale.XS), s.FontFeatures("tnum"), s.NoShrink(true)).
				Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
		}
	}, headless.ReorderableOptions[Item, Key]{
		Selected:  options.Selected,
		RowLabel:  options.RowLabel,
		OnReorder: options.OnReorder,
	})

	rowHeight := options.RowHeight
	if rowHeight <= 0 {
		rowHeight = defaultReorderRowHeight
	}
	styleList(list, reorderRowFace, rowHeight, ListOptions{
		Label:      options.Label,
		Style:      options.Style,
		RowStyle:   options.RowStyle,
		RowHeight:  rowHeight,
		Borderless: options.Borderless,
	}, tokens)

	list.MoveAnimation(defaults.Spring.Smooth).
		Dividers(s.Rule{Width: 1, Color: s.LightDark(light.BorderSubtle, dark.BorderSubtle)})
	return list
}
