package uiarc

import (
	"fmt"
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Disclosure configures a single Collapsible or Accordion section.
type Disclosure struct {
	Title      string
	Open       *ui.Signal[bool]
	Disabled   func() bool
	Trigger    Override
	PanelStyle []style.Attr
	Content    func()
}

var (
	collapsibleTriggerFace = style.Of(
		choiceRow, style.Justify(style.SpaceBetween), style.Gap(12),
		style.MinHeight(ControlHeights.Small), style.Padding(6, 8), style.Radius(10),
		style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight),
		style.Cursor(style.CursorPointer), inputMotion,
	)
	accordionTriggerFace = style.Of(
		choiceRow, style.Justify(style.SpaceBetween), style.Gap(20),
		style.MinHeight(ControlHeights.Large), style.Padding(8, 0),
		style.Background(style.Transparent),
		style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight),
		style.Cursor(style.CursorPointer), inputMotion,
	)
	collapsiblePanelFace = style.Of(
		style.NoShrink(true), style.Padding(4, 8, 12, 8), style.Gap(8),
		ui.Animate(&ui.Transition{Animation: defaults.Spring.Smooth}),
		style.Enter(style.Collapse(true)), style.Exit(style.Collapse(true)),
	)
	accordionPanelFace = style.Of(
		style.NoShrink(true), style.Padding(0, 24, 18, 0), style.Gap(8),
		ui.Animate(&ui.Transition{Animation: defaults.Spring.Smooth}),
		style.Enter(style.Collapse(true)), style.Exit(style.Collapse(true)),
	)
	pageRow = style.Of(choiceRow, style.Gap(4), style.AlignSelf(style.Start), style.Wrap(true))
)

func (section Disclosure) build(parts *headless.CollapsibleParts, triggerFace, panelFace style.Attr, hoverBg bool, tokens func() Tokens) {
	trigger := parts.Trigger.BaseStyle(triggerFace).Style(style.Dynamic(func() style.Attr {
		t := tokens()
		if hoverBg {
			return style.Of(
				style.Background(style.Transparent), style.TextColor(t.Foreground),
				style.Hover(style.Background(t.SurfaceMuted)),
				style.Disabled(style.Opacity(.45), style.Cursor(style.CursorDefault)),
			)
		}
		return style.Of(
			style.Background(style.Transparent), style.TextColor(t.Foreground),
			style.Hover(style.TextColor(t.TextSecondary)),
			style.Disabled(style.Opacity(.45), style.Cursor(style.CursorDefault)),
		)
	}))
	if section.Disabled != nil {
		trigger.Disabled(section.Disabled)
	}
	override := section.Trigger
	if override.Trailing == nil {
		override.Trailing = func() {
			rotatingChevron(section.Open.Get, tokens)
		}
	}
	labelContent(trigger, section.Title, override, nil)
	window := ui.Current()
	parts.Panel(func(panel ui.Element) {
		panel.BaseStyle(panelFace).
			Style(style.When(func() bool { return window.Preferences().ReduceMotion }, ui.Animate(nil))).
			Style(style.TextColor(func() style.Color { return tokens().TextSecondary })).
			Style(section.PanelStyle...)
		if section.Content != nil {
			section.Content()
		}
	})
}

// Collapsible renders a standalone disclosure header and spring-animated collapsible panel.
func Collapsible(section Disclosure, attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	return ui.Column().BaseStyle(style.NoShrink(true)).Style(attrs...).Children(func() {
		section.build(headless.Collapsible(section.Open, section.Title), collapsibleTriggerFace, collapsiblePanelFace, true, tokens)
	})
}

// Accordion renders uiarc-style frameless disclosure items separated by 1px Border hairlines.
func Accordion(sections []Disclosure, attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	open := headless.ToggleSignals[int](func(i int) *ui.Signal[bool] { return sections[i].Open })
	parts := headless.Accordion(open, "")
	return parts.Root.BaseStyle(style.BorderWidth(1, 0, 0, 0), style.NoShrink(true)).
		Style(style.BorderColor(func() style.Color { return tokens().Border })).
		Style(attrs...).
		Children(func() {
			for i, section := range sections {
				ui.Column().BaseStyle(style.BorderWidth(0, 0, 1, 0), style.NoShrink(true)).
					Style(style.BorderColor(func() style.Color { return tokens().Border })).
					Children(func() {
						section.build(parts.Item(i, section.Title), accordionTriggerFace, accordionPanelFace, false, tokens)
					})
			}
		})
}

// NavigationStack styles a native router with a draggable title and history controls.
func NavigationStack(router *ui.Router, label string, page func(*ui.Route), attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	stack := headless.NavigationStack(router, label, page)
	if stack.Bar.Valid() {
		stack.Bar.Style(style.Padding(4, 6), style.Gap(4), style.Radius(Radii.Control)).
			Style(style.Background(func() style.Color { return tokens().SurfaceMuted }))
		stack.Title.Style(style.Padding(6, 8), style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight)).
			Style(style.TextColor(func() style.Color { return tokens().Foreground }))
	}
	return stack.Root.Style(style.Gap(8)).Style(attrs...)
}

// Breadcrumb renders a reactive navigation path with chevron separators.
func Breadcrumb[Path ui.ListValue[string]](path Path, label string, choose func(int), attrs ...style.Attr) ui.Element {
	tokens := CurrentTokens()
	window := ui.Current()
	return headless.Breadcrumb(path, label, choose, func() {
		ui.Icon(func() *ui.SVG {
			if window.Direction() == ui.RightToLeft {
				return lucide.ChevronLeft()
			}
			return lucide.ChevronRight()
		}).BaseStyle(style.Size(14), style.NoShrink(true)).
			Style(style.TextColor(func() style.Color { return tokens().BorderStrong }))
	}, func(item ui.Element, current bool) {
		item.Style(style.Padding(4, 2), style.FontSize(TypeScale.SM))
		if current {
			item.BaseStyle(style.FontWeight(TypeScale.LabelWeight)).
				Style(style.TextColor(func() style.Color { return tokens().Foreground }))
		} else {
			item.BaseStyle(style.Radius(6), inputMotion).
				Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
			if choose != nil {
				item.Style(style.Cursor(style.CursorPointer), style.Dynamic(func() style.Attr {
					t := tokens()
					return style.Of(style.Hover(style.TextColor(t.Foreground), style.Underline(true)),
						style.Pressed(style.TextColor(t.Foreground)))
				}))
			}
		}
	}).BaseStyle(choiceRow, style.Wrap(true), style.Gap(6)).Style(attrs...)
}

// PaginationState holds reactive pagination state for a collection.
type PaginationState struct {
	count ui.Reader[int]
	size  int
	page  *ui.Signal[int]
}

// NewPagination creates a retained PaginationState for a collection count and page size.
func NewPagination(count ui.Reader[int], size int) *PaginationState {
	if size <= 0 {
		panic("mygoui: page size must be positive")
	}
	pages := &PaginationState{count: count, size: size, page: ui.NewSignal(1)}
	ui.Watch(pages.Pages, func(_, _ int) {
		pages.GoTo(pages.page.Peek())
	})
	return pages
}

func (pages *PaginationState) Pages() int {
	count := pages.count.Get()
	if count <= 0 {
		return 0
	}
	return 1 + (count-1)/pages.size
}

func (pages *PaginationState) Page() int {
	return min(pages.page.Get(), pages.Pages())
}

func (pages *PaginationState) GoTo(page int) {
	pages.page.Set(max(1, min(page, pages.Pages())))
}

func (pages *PaginationState) Bounds() (start, end int) {
	start = max(0, pages.Page()-1) * pages.size
	return start, start + min(pages.size, max(0, pages.count.Get())-start)
}

// PaginationOptions configures Pagination. Set Compact for a compact "3 / 10" summary instead of page buttons.
type PaginationOptions struct {
	Label          string
	Style          []style.Attr
	Previous, Next Override
	Summary        Slot
	Compact        bool
}

type pageSlotKind uint8

const (
	pageSlotHidden pageSlotKind = iota
	pageSlotNumber
	pageSlotEllipsis
)

type pageSlot struct {
	kind pageSlotKind
	page int
}

const maxPaginationSlots = 7

func computePaginationSlots(current, total int) [maxPaginationSlots]pageSlot {
	var slots [maxPaginationSlots]pageSlot
	if total <= 0 {
		return slots
	}
	if total <= maxPaginationSlots {
		for i := range total {
			slots[i] = pageSlot{kind: pageSlotNumber, page: i + 1}
		}
		return slots
	}
	switch {
	case current <= 4:
		for i := range 5 {
			slots[i] = pageSlot{kind: pageSlotNumber, page: i + 1}
		}
		slots[5] = pageSlot{kind: pageSlotEllipsis}
		slots[6] = pageSlot{kind: pageSlotNumber, page: total}
	case current >= total-3:
		slots[0] = pageSlot{kind: pageSlotNumber, page: 1}
		slots[1] = pageSlot{kind: pageSlotEllipsis}
		for i := range 5 {
			slots[2+i] = pageSlot{kind: pageSlotNumber, page: total - 4 + i}
		}
	default:
		slots[0] = pageSlot{kind: pageSlotNumber, page: 1}
		slots[1] = pageSlot{kind: pageSlotEllipsis}
		slots[2] = pageSlot{kind: pageSlotNumber, page: current - 1}
		slots[3] = pageSlot{kind: pageSlotNumber, page: current}
		slots[4] = pageSlot{kind: pageSlotNumber, page: current + 1}
		slots[5] = pageSlot{kind: pageSlotEllipsis}
		slots[6] = pageSlot{kind: pageSlotNumber, page: total}
	}
	return slots
}

// PaginationModel supplies reactive, one-based page numbers. Page and Pages
// both return zero for an empty collection.
type PaginationModel interface {
	Page() int
	Pages() int
	GoTo(page int)
}

// Pagination renders a page bar with ellipsis folding or a compact summary.
func Pagination(pages PaginationModel, options PaginationOptions) ui.Element {
	tokens := CurrentTokens()
	slotsMemo := ui.NewMemo(func() [maxPaginationSlots]pageSlot {
		return computePaginationSlots(pages.Page(), pages.Pages())
	})
	return namedControl(ui.Row().BaseStyle(pageRow).Role(ui.RoleNavigation), options.Label, options.Style).Children(func() {
		pageStepButton(pages, -1, "Previous page", options.Previous, tokens)
		if options.Compact || options.Summary.Render != nil {
			options.Summary.build(func() ui.Element {
				return ui.Text(func() string { return fmt.Sprintf("%d / %d", pages.Page(), pages.Pages()) }).
					BaseStyle(style.NoWrap(true), style.Padding(0, 8), style.FontSize(TypeScale.XS), style.FontFeatures("tnum")).
					Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
			})
		} else {
			for index := range maxPaginationSlots {
				slot := func() pageSlot { return slotsMemo.Get()[index] }
				ui.Show(func() bool { return slot().kind == pageSlotNumber }, func() {
					isCurrent := func() bool { s := slot(); return s.kind == pageSlotNumber && s.page == pages.Page() }
					pageLabel := func() string { return fmt.Sprintf("Page %d", slot().page) }
					btn := headless.Button(pageLabel).
						BaseStyle(
							choiceRow, style.Justify(style.Center),
							style.Size(ControlHeights.Small), style.Radius(Radii.Control), style.BorderWidth(1),
							style.FontSize(TypeScale.XS), style.FontFeatures("tnum"), style.Cursor(style.CursorPointer),
							choiceMotion,
						).
						AccessSelected(isCurrent).
						Style(style.Dynamic(func() style.Attr {
							t := tokens()
							if isCurrent() {
								return style.Of(
									style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground),
									style.FontWeight(TypeScale.LabelWeight), t.Shadows.RestingAttr(),
								)
							}
							return style.Of(
								style.Background(style.Transparent), style.BorderColor(style.Transparent), style.TextColor(t.TextSecondary),
								style.FontWeight(TypeScale.BodyWeight),
								style.Hover(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground)),
								style.Pressed(style.Background(t.SurfaceMuted), style.TextColor(t.Foreground)),
							)
						})).
						OnClick(func() {
							if s := slot(); s.kind == pageSlotNumber {
								pages.GoTo(s.page)
							}
						}).
						Children(func() {
							ui.Text(func() string { return strconv.Itoa(slot().page) }).BaseStyle(style.NoWrap(true))
						})
					ui.Effect(func() {
						if isCurrent() {
							btn.Current(ui.CurrentPage)
						} else {
							btn.Current(ui.CurrentNone)
						}
					})
				})
				ui.Show(func() bool { return slot().kind == pageSlotEllipsis }, func() {
					ui.Row().BaseStyle(
						choiceRow, style.Justify(style.Center),
						style.Size(ControlHeights.Small), style.FontSize(TypeScale.XS),
					).Style(style.TextColor(func() style.Color { return tokens().TextMuted })).
						AccessHidden(true).
						Children(func() { ui.Text("…") })
				})
			}
		}
		pageStepButton(pages, 1, "Next page", options.Next, tokens)
	})
}

func pageStepButton(pages PaginationModel, step int, label string, override Override, tokens func() Tokens) {
	if override.Content.Render == nil {
		window := ui.Current()
		override.Content.Render = func() ui.Element {
			return ui.Icon(func() *ui.SVG {
				if (step < 0) != (window.Direction() == ui.RightToLeft) {
					return lucide.ChevronLeft()
				}
				return lucide.ChevronRight()
			}).BaseStyle(style.Size(16)).AccessHidden(true)
		}
	}
	btn := headless.Button(label).
		BaseStyle(
			buttonStyle, style.Size(ControlHeights.Small), style.MinHeight(ControlHeights.Small),
			style.Padding(0), style.Radius(Radii.Control), style.BorderWidth(1), buttonPress,
		).
		Style(style.Dynamic(func() style.Attr {
			t := tokens()
			return style.Of(
				buttonFaceFor(Ghost, t),
				style.Disabled(style.Opacity(.4), style.Background(style.Transparent), style.TextColor(t.TextMuted)),
			)
		})).
		Disabled(func() bool {
			if step < 0 {
				return pages.Page() <= 1
			}
			return pages.Page() >= pages.Pages()
		}).
		OnClick(func() { pages.GoTo(pages.Page() + step) })
	labelContent(btn, label, override, nil)
}
