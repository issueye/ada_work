package uiarc

import (
	"strings"

	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	metricFace = style.Of(
		choiceRow, style.FontSize(TypeScale.XL2), style.FontWeight(TypeScale.HeadingWeight),
		style.FontFeatures("tnum"), style.LetterSpacing(-0.5), style.Gap(8),
	)
	propertyFace = style.Of(choiceRow, style.Gap(12), style.Justify(style.SpaceBetween))
	pageTitle    = style.Of(style.FontSize(24), style.FontWeight(TypeScale.HeadingWeight), style.LetterSpacing(-0.5))
	pageBody     = style.Of(style.Overflow(style.Scroll), style.Grow(1), style.MinHeight(0), style.Padding(20), style.Gap(16))
	filterPane   = style.Of(style.Grow(1), style.MinHeight(0), style.Gap(8))
)

// StatOptions configures StatCard (aligned with uiarc/metric-card).
type StatOptions struct {
	Card    CardOptions
	Value   Override
	Delta   string
	Trend   BadgeTone
	Caption string
}

func compactWindow() bool { return ui.Current().Size().Get().Width < 600 }

// StatCard renders a metric card with 14px TextSecondary title, Medium tabular-nums value,
// optional trend Badge, and bottom caption slot.
func StatCard[Value ui.StringValue](title string, value Value, options StatOptions) ui.Element {
	tokens := CurrentTokens()
	cardOpts := options.Card
	cardOpts.Style = append([]style.Attr{style.When(compactWindow, style.Padding(12), style.Gap(10))}, cardOpts.Style...)
	if cardOpts.Heading.Content.Render == nil && title != "" {
		cardOpts.Heading.Content.Render = func() ui.Element {
			return ui.Text(title).BaseStyle(style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.BodyWeight)).
				Style(style.TextColor(func() style.Color { return tokens().TextSecondary }))
		}
	}
	if options.Delta != "" && cardOpts.Heading.Trailing == nil {
		tone := options.Trend
		if tone == BadgeNeutral {
			trimmed := strings.TrimSpace(options.Delta)
			if strings.HasPrefix(trimmed, "+") {
				tone = BadgeSuccess
			} else if strings.HasPrefix(trimmed, "-") {
				tone = BadgeDanger
			}
		}
		cardOpts.Heading.Trailing = func() {
			BadgeWith(options.Delta, BadgeOptions{Tone: tone, Pill: true})
		}
	}
	return Card(title, cardOpts, func() {
		ui.Column().BaseStyle(style.Gap(6), style.MinWidth(0)).Children(func() {
			labeled(ui.Row().BaseStyle(metricFace), value, options.Value, nil)
			if options.Caption != "" {
				ui.Text(options.Caption).BaseStyle(style.FontSize(TypeScale.XS)).
					Style(style.TextColor(func() style.Color { return tokens().TextMuted }))
			}
		})
	})
}

// PropertyList renders a padded group Surface for KeyValue rows.
func PropertyList(content func(), attrs ...style.Attr) ui.Element {
	merged := append([]style.Attr{style.Padding(16), style.Gap(12)}, attrs...)
	return Surface(content, merged...).Role(ui.RoleGroup)
}

// KeyValue renders a key-value row with muted label and Medium tabular-nums right value.
func KeyValue[Value ui.StringValue](label string, value Value, override Override) ui.Element {
	tokens := CurrentTokens()
	if override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return ui.Text(value).BaseStyle(style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight),
				style.FontFeatures("tnum"), style.NoWrap(true), style.MaxLines(1)).
				Style(style.TextColor(func() style.Color { return tokens().Foreground }))
		}
	}
	return labelContent(ui.Row().BaseStyle(propertyFace), value, override, func() {
		ui.Text(label).BaseStyle(style.FontSize(TypeScale.SM)).
			Style(style.TextColor(func() style.Color { return tokens().TextMuted }))
	})
}

// PageHeaderOptions configures PageHeaderWith with an optional top Breadcrumb slot.
type PageHeaderOptions struct {
	Description   string
	Breadcrumb    []string
	OnBreadcrumb  func(int)
	BreadcrumbFor string
	Override      Override
}

// PageHeader renders a Medium-weight page heading with tracking and optional description.
func PageHeader[Title ui.StringValue](title Title, description string, override Override) ui.Element {
	return PageHeaderWith(title, PageHeaderOptions{Description: description, Override: override})
}

// PageHeaderWith renders a PageHeader with an optional top Breadcrumb trail.
func PageHeaderWith[Title ui.StringValue](title Title, options PageHeaderOptions) ui.Element {
	tokens := CurrentTokens()
	override := options.Override
	if override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return textBlock(style.Of(noticeText, style.MinWidth(0)), options.Description, func() style.Color {
				return tokens().TextSecondary
			}, func() {
				ui.Text(title).BaseStyle(pageTitle).Style(style.When(compactWindow, style.FontSize(22))).
					Style(style.TextColor(func() style.Color { return tokens().Foreground })).
					Role(ui.RoleHeading).Level(1)
			})
		}
	}
	if len(options.Breadcrumb) == 0 {
		return labelContent(ui.Row().BaseStyle(choiceRow, style.Gap(12)).Style(style.When(compactWindow, style.Gap(8), style.Wrap(true))), title, override, nil)
	}
	return ui.Column().BaseStyle(style.Gap(8), style.MinWidth(0)).Children(func() {
		bcLabel := options.BreadcrumbFor
		if bcLabel == "" {
			bcLabel = "Breadcrumb"
		}
		Breadcrumb(options.Breadcrumb, bcLabel, options.OnBreadcrumb)
		labelContent(ui.Row().BaseStyle(choiceRow, style.Gap(12)).Style(style.When(compactWindow, style.Gap(8), style.Wrap(true))), title, override, nil)
	})
}

// SettingsSection renders a Card-based settings section with Medium heading and optional CardOptions.Description.
func SettingsSection(title string, options CardOptions, content func()) ui.Element {
	tokens := CurrentTokens()
	if options.Heading.Content.Render == nil {
		options.Heading.Content.Render = func() ui.Element {
			return ui.Text(title).BaseStyle(style.FontSize(TypeScale.LG), style.FontWeight(TypeScale.HeadingWeight)).
				Style(style.TextColor(func() style.Color { return tokens().Foreground })).
				Role(ui.RoleHeading).Level(2)
		}
	}
	options.Style = append([]style.Attr{style.When(compactWindow, style.Padding(12), style.Gap(12))}, options.Style...)
	return Card(title, options, content)
}

// SettingsOptions configures SettingsShell.
type SettingsOptions struct {
	Label                   string
	Split                   SplitOptions
	SidebarStyle, BodyStyle []style.Attr
}

// SettingsShell renders a split-pane settings layout with navigation sidebar and scrollable body.
func SettingsShell(width *ui.Signal[float32], selected *ui.Signal[string], options SettingsOptions, navigation func(*SidebarItems), body func()) *ui.SplitElement {
	return SplitPane(width, options.Split, func() {
		Sidebar(selected, options.Label, navigation, options.SidebarStyle...).BaseStyle(sidebarFace, style.Width(style.Fill), style.Height(style.Fill))
	}, func() {
		// The split pane can sit over a custom or translucent backdrop.
		ScrollArea(ScrollAreaOptions{
			FadeEdges: true,
			Style:     append([]style.Attr{pageBody}, options.BodyStyle...),
		}, body)
	})
}

// Collection configures FilterableCollection.
type Collection[Item any, Key comparable] struct {
	Items     func() []Item
	Key       func(Item) Key
	Name      func(Item) string
	Row       func(Item, ui.ListRow)
	Selected  *ui.Signal[Key]
	Query     *ui.Signal[string]
	Search    InputOptions
	List      ListOptions
	Style     []style.Attr
	Empty     string
	EmptyView NoticeOptions
}

// FilterableCollection renders a SearchInput paired with a VirtualList and match highlights.
func FilterableCollection[Item any, Key comparable](collection Collection[Item, Key]) *ui.ListElement[Item, Key] {
	tokens := CurrentTokens()
	rows := ui.NewMemoFunc(func() []Item {
		items := collection.Items()
		query := strings.ToLower(strings.TrimSpace(collection.Query.Get()))
		if query == "" {
			return items
		}
		return TableRows(items, func(item Item) bool {
			return strings.Contains(strings.ToLower(collection.Name(item)), query)
		}, ui.SortOrder{}, nil)
	}, nil)
	rowFn := collection.Row
	if rowFn == nil {
		rowFn = func(item Item, row ui.ListRow) { ui.Text(collection.Name(item)).BaseStyle(style.SingleLine(true)) }
	}
	highlight := newMatchHighlight(func() []string {
		q := strings.TrimSpace(collection.Query.Get())
		if q == "" {
			return nil
		}
		return []string{q}
	}, tokens)
	var list *ui.ListElement[Item, Key]
	pane := ui.Column().BaseStyle(filterPane).Style(collection.Style...)
	pane.Children(func() {
		SearchInput(collection.Query, collection.Search)
		list = VirtualList(rows, collection.Key, func(item Item, row ui.ListRow) {
			row.Element().HighlightText(highlight)
			rowFn(item, row)
		}, collection.List).RowLabel(collection.Name)
		if collection.Selected != nil {
			list.Select(collection.Selected)
		}
	})
	collectionEmpty(pane, list, rows, func() { EmptyState(collection.Empty, collection.EmptyView) })
	return list
}

// DetailOptions configures MasterDetail.
type DetailOptions struct {
	Split     SplitOptions
	Present   func() bool
	Content   func()
	Empty     string
	EmptyView NoticeOptions
}

// MasterDetail renders a split master list and detail view with an EmptyState fallback.
func MasterDetail[Item any, Key comparable](size *ui.Signal[float32], collection Collection[Item, Key], detail DetailOptions) *ui.SplitElement {
	return SplitPane(size, detail.Split, func() { FilterableCollection(collection) }, func() {
		ui.Show(detail.Present, detail.Content, func() { EmptyState(detail.Empty, detail.EmptyView) })
	})
}

// ConfirmOptions configures ConfirmFlow.
type ConfirmOptions struct {
	Title, Message, Confirm, Cancel string
	Trigger                         ButtonOptions
	Destructive                     bool
	Disabled                        func() bool
}

// ConfirmFlow renders a trigger button backed by a destructive-safe AlertDialog confirmation flow.
func ConfirmFlow(label string, options ConfirmOptions, run func()) ui.Element {
	open := ui.NewSignal(false)
	cancelLabel := options.Cancel
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	confirmLabel := options.Confirm
	if confirmLabel == "" {
		confirmLabel = "Confirm"
	}
	trigger := Button(label, options.Trigger).OnClick(func() { open.Set(true) })
	if options.Disabled != nil {
		trigger.Disabled(options.Disabled)
		ui.Watch(func() bool { return open.Get() && options.Disabled() }, func(disabled, _ bool) {
			if disabled {
				open.Set(false)
			}
		})
	}
	AlertDialog(open, options.Title, options.Message, ui.AlertButton{Label: cancelLabel}, ui.AlertButton{
		Label: confirmLabel, Destructive: options.Destructive, OnClick: func() {
			if options.Disabled == nil || !options.Disabled() {
				run()
			}
		},
	})
	return trigger
}
