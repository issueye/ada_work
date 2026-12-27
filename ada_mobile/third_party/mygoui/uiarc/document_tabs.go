package uiarc

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DocumentTab describes one open document tab inside DocumentTabs.
type DocumentTab = headless.DocumentTab

// DocumentTabsOptions configures DocumentTabs.
type DocumentTabsOptions struct {
	Label      string
	NoReorder  bool
	NoClose    bool
	OnClose    func(index int, tab DocumentTab)
	OnReorder  func(from, to int)
	OnAdd      func()
	AddLabel   string
	CloseLabel string
	Style      []s.Attr
}

var (
	docTabBarFace = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill), s.MinWidth(0),
		s.Height(42), s.Padding(4, 6), s.Gap(4),
		s.Radius(Radii.Control), s.BorderWidth(1),
	)
	docTabListFace = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.NoShrink(true),
	)
	docTabItemFace = s.Of(
		choiceRow, s.Height(32), s.Padding(0, 8, 0, 10), s.Gap(7),
		s.Radius(Radii.Inner(Radii.Control, 4)), s.BorderWidth(1), s.NoShrink(true),
		s.Cursor(s.CursorPointer), inputMotion,
	)
)

// DocumentTabs renders a reorderable strip with pinned tabs and dirty close
// confirmation. Supplying OnClose gives the caller full control of closing.
func DocumentTabs(tabs *ui.Signal[[]DocumentTab], selected *ui.Signal[int], options DocumentTabsOptions) ui.Element {
	var parts *headless.DocumentTabParts
	tokens := CurrentTokens()

	addLabel := options.AddLabel
	if addLabel == "" {
		addLabel = "New tab"
	}
	closeLabel := options.CloseLabel
	if closeLabel == "" {
		closeLabel = "Close tab"
	}

	background := func() s.Color {
		t := tokens()
		if t.Dark {
			return t.Background
		}
		return t.SurfaceMuted
	}
	bar := ui.Row().BaseStyle(docTabBarFace).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			return s.Of(s.Background(background()), s.BorderColor(t.Border), s.TextColor(t.Foreground))
		})).
		Style(options.Style...)
	if options.Label != "" {
		bar.Label(options.Label)
	}

	return bar.Children(func() {
		scrollArea(ScrollAreaOptions{
			Orientation:    ScrollHorizontal,
			HideScrollbars: true,
			FadeEdges:      true,
			FadeSize:       20,
			Style:          []s.Attr{s.Grow(1), s.MinWidth(0)},
		}, background, func() {
			parts = headless.DocumentTabs(tabs, selected, headless.DocumentTabsOptions{
				Label: options.Label, NoClose: options.NoClose, NoReorder: options.NoReorder,
				OnClose: options.OnClose, OnReorder: options.OnReorder,
				Alert: AlertDialog[string, func() string],
			})
			parts.List.BaseStyle(docTabListFace)
			parts.List.Children(func() {
				ui.For(tabs, func(t DocumentTab) string { return t.Key }, func(row DocumentTab) {
					tabEl := parts.Tab(row).Group().
						BaseStyle(docTabItemFace).
						Style(s.Dynamic(func() s.Attr {
							t := tokens()
							checkedBg := t.Surface
							checkedBorder := t.Border
							hoverBg := t.Surface.Alpha(.65)
							if t.Dark {
								checkedBg = t.SurfaceRaised
								checkedBorder = t.BorderStrong
								hoverBg = t.SurfaceRaised.Alpha(.55)
							}
							return s.Of(
								s.Background(s.Transparent),
								s.BorderColor(s.Transparent),
								s.TextColor(t.TextSecondary),
								s.Hover(s.Background(hoverBg), s.TextColor(t.Foreground)),
								s.Checked(
									s.Background(checkedBg),
									s.BorderColor(checkedBorder),
									s.TextColor(t.Foreground),
									t.Shadows.RestingAttr(),
								),
								s.Disabled(s.Opacity(.45), s.Cursor(s.CursorDefault)),
							)
						}))

					tabEl.Children(func() {
						if row.Icon != nil {
							ui.Icon(row.Icon).BaseStyle(s.Size(14), s.NoShrink(true)).
								Style(s.TextColor(func() s.Color { return tokens().TextMuted })).
								AccessHidden(true)
						}

						if !row.Pinned || row.Icon == nil {
							ui.Text(row.Title).
								BaseStyle(
									s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.LabelWeight),
									s.SingleLine(true), s.MaxWidth(160),
								)
						}

						if row.Dirty {
							ui.Box().BaseStyle(s.Size(6), s.Radius(Radii.Pill), s.NoShrink(true)).
								Style(s.Background(func() s.Color { return tokens().Tones.Sky })).
								AccessHidden(true)
						}

						if !options.NoClose && !row.Pinned {
							closeBtn := parts.CloseButton(row).Label(closeLabel+" "+row.Title).
								BaseStyle(shellIconButtonFace, s.Size(18), s.HitSlop(4), s.Radius(Radii.Pill), s.MarginLeft(2)).
								Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) }))
							closeBtn.Children(func() {
								ui.Icon(lucide.X()).BaseStyle(s.Size(11)).AccessHidden(true)
							})
						}
					})
				})
			})
		})

		if !options.NoClose && options.OnClose == nil {
			headless.Button("Reopen closed tab").Tooltip("Reopen closed tab").
				Hidden(func() bool { return !parts.CanRestore() }).
				BaseStyle(shellIconButtonFace, s.Size(28), s.Radius(Radii.Inner(Radii.Control, 4))).
				Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
				OnClick(parts.Restore).
				Children(func() {
					ui.Icon(lucide.RotateCcw()).BaseStyle(s.Size(15)).AccessHidden(true)
				})
		}
		if options.OnAdd != nil {
			headless.Button(addLabel).
				BaseStyle(shellIconButtonFace, s.Size(28), s.Radius(Radii.Inner(Radii.Control, 4))).
				Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
				OnClick(options.OnAdd).
				Children(func() {
					ui.Icon(lucide.Plus()).BaseStyle(s.Size(15)).AccessHidden(true)
				})
		}
	})
}
