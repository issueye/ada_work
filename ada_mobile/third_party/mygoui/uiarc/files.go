package uiarc

import (
	"path/filepath"
	"slices"
	"strconv"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	"github.com/egoist/mygo"
	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FileDropOptions configures FileDropzone.
type FileDropOptions struct {
	Hint     string
	Override Override
	Dialog   mygo.OpenDialogOptions
	// Pick runs off the UI thread and defaults to mygo.Dialog.Open.
	Pick func(mygo.OpenDialogOptions) ([]string, error)
}

var (
	dropzoneFace = style.Of(
		style.Direction(style.Vertical), style.Align(style.Center), style.Justify(style.Center),
		style.Position(style.Relative), style.Overflow(style.Clip),
		style.NoShrink(true), style.MinHeight(96), style.Padding(24, 20), style.Gap(10),
		style.Radius(Radii.Panel), style.BorderWidth(1), style.BorderStyle(style.Dashed),
		style.Cursor(style.CursorPointer), style.TextAlign(style.Center),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: defaults.Duration.Fast, Ease: defaults.Ease.Standard}, Colors: true}),
	)
	dropPreviewChipFace = style.Of(
		choiceRow, style.Height(26), style.Padding(0, 9, 0, 8), style.Gap(5),
		style.Radius(Radii.Pill), style.BorderWidth(1),
		style.FontSize(TypeScale.XS), style.FontWeight(TypeScale.LabelWeight),
	)
)

// FileDropzone delivers dropped paths and picker results on the UI thread, and uses
// transfer.Offer.Files to preview dragged filenames before drop.
func FileDropzone(label string, receive func([]string, error), options FileDropOptions) ui.Element {
	return fileDropzone(label, receive, options, nil)
}

func fileDropzone(label string, receive func([]string, error), options FileDropOptions, previewFiles *ui.Signal[[]string]) ui.Element {
	tokens := CurrentTokens()
	window := ui.Current()
	if options.Pick == nil {
		options.Pick = mygo.Dialog.Open
	}
	if previewFiles == nil {
		previewFiles = ui.NewSignalFunc([]string(nil), slices.Equal)
	}
	picking := ui.NewSignal(false)
	zone := headless.Button(label).BaseStyle(dropzoneFace)
	over := headless.FileDropZone(zone, previewFiles, receive)

	hint := options.Hint
	if hint == "" {
		hint = "Drag & drop files here, or click to browse"
	}

	override := options.Override
	if override.Content.Render == nil {
		override.Content.Render = func() ui.Element {
			return ui.Column().BaseStyle(style.Align(style.Center), style.Gap(10), style.MinWidth(0)).Children(func() {
				ui.Box().BaseStyle(emptyIconBox, inputMotion).
					Style(style.Dynamic(func() style.Attr {
						t := tokens()
						if over() {
							return style.Of(style.Background(t.Surface), style.BorderColor(t.BorderStrong))
						}
						return style.Of(style.Background(t.SurfaceMuted), style.BorderColor(t.Border))
					})).
					AccessHidden(true).
					Children(func() {
						ui.Icon(lucide.Upload()).BaseStyle(style.Size(20), style.NoShrink(true)).
							Style(style.TextColor(func() style.Color {
								t := tokens()
								if over() {
									return t.Foreground
								}
								return t.TextSecondary
							}))
					})
				ui.Column().BaseStyle(style.Align(style.Center), style.Gap(3), style.MinWidth(0)).Children(func() {
					ui.Text(label).BaseStyle(style.FontSize(TypeScale.SM), style.FontWeight(TypeScale.LabelWeight)).
						Style(style.TextColor(func() style.Color { return tokens().Foreground }))
					ui.Text(hint).BaseStyle(style.FontSize(TypeScale.XS)).
						Style(style.TextColor(func() style.Color { return tokens().TextMuted }))
				})
			})
		}
	}

	zone.Style(style.Dynamic(func() style.Attr {
		t := tokens()
		return style.Of(
			style.Background(t.Surface), style.BorderColor(t.BorderStrong), style.TextColor(t.Foreground),
			style.Hover(style.Background(t.SurfaceMuted), style.BorderColor(t.TextMuted)),
			style.Focused(style.BorderColor(t.Foreground)),
			style.Disabled(style.Opacity(.5), style.Cursor(style.CursorDefault)),
		)
	})).
		Style(override.Style...).
		Style(style.Dynamic(func() style.Attr {
			if !over() {
				return style.Of()
			}
			t := tokens()
			return style.Of(
				style.BorderStyle(style.Solid),
				style.BorderColor(t.Focus),
				style.Background(t.Surface.MixOklab(t.Accent, .025)),
			)
		})).
		Busy(picking)

	zone.Children(func() {
		if override.Leading != nil {
			override.Leading()
		}
		override.Content.build(func() ui.Element { return ui.Box() })
		if override.Trailing != nil {
			override.Trailing()
		}
		ui.Show(func() bool { return len(previewFiles.Get()) > 0 }, func() {
			ui.Row().PassThrough(true).BaseStyle(
				style.Position(style.Absolute), style.Bottom(8), style.InsetStart(10), style.InsetEnd(10), style.ZIndex(2),
				style.Direction(style.Horizontal), style.Wrap(true), style.Justify(style.Center), style.Gap(6),
				style.Padding(5, 8), style.Radius(Radii.Control), style.BorderWidth(1),
			).Style(style.Dynamic(func() style.Attr {
				t := tokens()
				return style.Of(style.Background(t.SurfaceRaised.Alpha(.94)), style.BorderColor(t.Border), t.Shadows.RaisedAttr())
			})).Children(func() {
				shown := ui.NewMemoFunc(func() []string {
					list := previewFiles.Get()
					if len(list) > 3 {
						return list[:3]
					}
					return list
				}, slices.Equal)
				ui.For(shown, func(p string) string { return p }, func(path string) {
					ui.Row().BaseStyle(dropPreviewChipFace).
						Style(style.Dynamic(func() style.Attr {
							t := tokens()
							return style.Of(style.Background(t.Surface), style.BorderColor(t.Border), style.TextColor(t.Foreground))
						})).
						Children(func() {
							ui.Icon(lucide.File()).BaseStyle(style.Size(12), style.NoShrink(true)).
								Style(style.TextColor(func() style.Color { return tokens().TextMuted })).AccessHidden(true)
							ui.Text(filepath.Base(path)).BaseStyle(style.SingleLine(true), style.MaxWidth(160))
						})
				})
				ui.Show(func() bool { return len(previewFiles.Get()) > 3 }, func() {
					ui.Row().BaseStyle(dropPreviewChipFace).
						Style(style.Dynamic(func() style.Attr {
							t := tokens()
							return style.Of(style.Background(t.SurfaceMuted), style.BorderColor(t.Border), style.TextColor(t.TextSecondary))
						})).
						Children(func() {
							ui.Text(func() string { return "+" + strconv.Itoa(len(previewFiles.Get())-3) + " more" }).
								BaseStyle(style.FontFeatures("tnum"))
						})
				})
			})
		})
	})

	return zone.OnClick(func() {
		if picking.Peek() {
			return
		}
		picking.Set(true)
		go func() {
			paths, err := options.Pick(options.Dialog)
			window.Post(func() {
				if !zone.Valid() {
					return
				}
				picking.Set(false)
				if err != nil || len(paths) != 0 {
					receive(paths, err)
				}
			})
		}()
	})
}
