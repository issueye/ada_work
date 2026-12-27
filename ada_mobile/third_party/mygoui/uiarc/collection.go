package uiarc

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ListOptions styles a virtual viewport and its rows. RowStyle takes constant
// attributes, including state selectors. Zero RowHeight uses each component's
// default row height.
type ListOptions struct {
	Label           string
	Style, RowStyle []s.Attr
	RowHeight       float32
	Borderless      bool
}

const (
	collectionContainerRadius float32 = 16
	defaultListRowHeight      float32 = 40
	defaultTreeRowHeight      float32 = 36
	defaultTreeIndent         float32 = 18
	treeArrowWidth            float32 = 14
	collectionRowPadX         float32 = 10
)

var (
	collectionRowRadius = Radii.Inner(collectionContainerRadius, 6)

	listContainerFace = s.Of(s.Overflow(s.Scroll), s.MinHeight(0), s.Radius(collectionContainerRadius), s.Padding(6))

	neutralRowHoverBg = s.LightDark(light.SurfaceMuted, dark.SurfaceMuted)
	tableRowHoverBg   = s.LightDark(light.Surface.MixOklab(light.Foreground, .03), dark.Surface.MixOklab(dark.Foreground, .03))

	neutralRowColors = s.Of(
		s.Background(s.Transparent),
		s.TextColor(s.Palette.Text),
		s.Hover(s.Background(neutralRowHoverBg)),
	)

	accentRowColors = s.Of(
		s.Background(s.Transparent),
		s.TextColor(s.Palette.Text),
		s.Hover(s.Background(tableRowHoverBg)),
	)

	listRow = s.Of(choiceRow, s.Gap(8), s.Padding(0, collectionRowPadX), s.Radius(collectionRowRadius), inputMotion, neutralRowColors)
	treeRow = s.Of(listRow, s.Gap(6))
)

func readListValue[Item any, Items ui.ListValue[Item]](items Items) func() []Item {
	return headless.ListReader[Item](items)
}

func collectionContainerStyle(tokens func() Tokens, borderless bool) s.Attr {
	return s.Dynamic(func() s.Attr {
		t := tokens()
		base := s.Of(s.Background(t.Surface), s.TextColor(t.Foreground))
		if borderless {
			return s.Of(base, s.BorderWidth(0))
		}
		return s.Of(base, s.BorderWidth(1), s.BorderColor(t.Border))
	})
}

func drawTreeGuides(p *ui.Painter, r ui.Rect, depth int, indent, leadingOffset float32, activeLevel int, border, activeBorder s.Color) {
	// Visible disables paint replay, so only read it for overflowing guides.
	clipGuides := indent > 0 && leadingOffset+float32(depth-1)*indent+1 > r.W
	var right float32
	if clipGuides {
		clip := p.Visible()
		right = clip.X + clip.W + 1/p.Scale()
	}
	for level := range depth {
		x := r.X + leadingOffset + float32(level)*indent
		if clipGuides && x > right {
			break
		}
		color := border
		if level == activeLevel {
			color = activeBorder
		}
		p.Fill(ui.Rect{X: x, Y: r.Y, W: 1, H: r.H}, color, 0)
	}
}

func rotatingIcon(svg func() *ui.SVG, size float32, open func() bool, openAngle float32, tokens func() Tokens) ui.Element {
	return ui.Icon(svg()).
		BaseStyle(s.Size(size), s.NoShrink(true), chevronMotion).
		Style(
			s.TextColor(func() s.Color { return tokens().TextMuted }),
			s.Rotate(func() float32 {
				if open() {
					return openAngle
				}
				return 0
			}),
		).
		AccessHidden(true)
}

func styleList[Item any, Key comparable](list *ui.ListElement[Item, Key], rowBase s.Attr, defaultHeight float32, options ListOptions, tokens func() Tokens) {
	list.Element.Style(listContainerFace, collectionContainerStyle(tokens, options.Borderless))
	namedControl(list.Element, options.Label, options.Style)
	list.SelectionColor(neutralRowHoverBg).SelectionTextColor(s.Palette.Text)
	list.RowStyle(s.Of(rowBase, s.Of(options.RowStyle...)))
	height := options.RowHeight
	if height <= 0 {
		height = defaultHeight
	}
	if height > 0 {
		list.RowHeight(height)
	}
}

func collectionEmpty[Item any, Key comparable](parent ui.Element, list *ui.ListElement[Item, Key], rows ui.Reader[[]Item], render func()) {
	empty := func() bool { return len(rows.Get()) == 0 }
	list.Hidden(empty)
	parent.Children(func() { ui.Show(empty, render) })
}

// VirtualList needs a bounded viewport and stable, unique keys. The native
// list exposes selection, activation, scrolling and FollowEnd directly.
func VirtualList[Item any, Key comparable, Items ui.ListValue[Item]](items Items, key func(Item) Key, row func(Item, ui.ListRow), options ListOptions) *ui.ListElement[Item, Key] {
	tokens := CurrentTokens()
	list := headless.VirtualList(items, key, row, headless.CollectionOptions[Item, Key]{})
	styleList(list, listRow, defaultListRowHeight, options, tokens)
	return list
}

// TreeView renders a bordered virtual tree with subtle branch guide lines,
// spring-rotated chevrons, and restrained selection styling.
func TreeView[Item any, Key comparable, Items ui.ListValue[Item]](roots Items, key func(Item) Key, children func(Item) []Item, row func(Item, ui.TreeRow), options ListOptions) *ui.TreeElement[Item, Key] {
	tokens := CurrentTokens()
	tree := ui.Tree(roots, key, children, func(item Item, tr ui.TreeRow) {
		depth := tr.Depth()
		if depth > 0 {
			tr.Element().Draw(func(p *ui.Painter, r ui.Rect) {
				t := TokensOf(p.Theme())
				drawTreeGuides(p, r, depth, defaultTreeIndent, collectionRowPadX+treeArrowWidth/2, -1, t.Border, t.BorderStrong)
			})
		}
		row(item, tr)
	}).Indent(defaultTreeIndent).Prefix(func(tr ui.TreeRow) {
		// Group indent + arrow in a Gap(0) row so depth >= 1 chevrons stay aligned with vertical guides.
		ui.Box().BaseStyle(s.Direction(s.Horizontal), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if d := tr.Depth(); d > 0 {
				ui.Box().BaseStyle(s.Width(float32(d)*defaultTreeIndent), s.NoShrink(true))
			}
			arrow := tr.Arrow().BaseStyle(s.Width(treeArrowWidth), s.Height(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
			if tr.HasChildren() {
				arrow.Children(func() { rotatingIcon(lucide.ChevronRight, 14, tr.Expanded, 90, tokens) })
			}
		})
	})
	styleList(tree.ListElement, treeRow, defaultTreeRowHeight, options, tokens)
	tree.ListElement.MoveAnimation(defaults.Spring.Smooth)
	return tree
}
