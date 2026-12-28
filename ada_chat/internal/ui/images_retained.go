package ui

// 消息图片真保留式(批 E 第五轮):用户气泡图与工具卡读图条。
// 位图缓存仍在宿主(bitmapFor),快照只带路径/尺寸/可用性,
// 行重建时按路径取缓存位图;点图打开全窗口预览(宿主状态)。

import (
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/ui/rkit"
)

// imageSnap 是一张消息图片的快照。
type imageSnap struct {
	Path      string
	Name      string
	Bytes     int
	W, H      float32
	Available bool
}

func (u *UI) imageSnapsOf(images []app.ImageAttachment, maxW, maxH float32) []imageSnap {
	if len(images) == 0 {
		return nil
	}
	out := make([]imageSnap, 0, len(images))
	for _, img := range images {
		snap := imageSnap{Path: img.Path, Name: img.Name, Bytes: img.Bytes}
		if bmp := u.bitmapFor(img.Path); bmp != nil {
			snap.Available = true
			snap.W, snap.H = fitImage(bmp, maxW, maxH)
		}
		out = append(out, snap)
	}
	return out
}

// userImagesRetained 是已发送消息里的图片:按比例缩到气泡
// 宽度以内,点开看原图;不可用时一枚灰标签明示。
func (u *UI) userImagesRetained(tk *ui.Signal[*theme.Tokens], images []imageSnap) {
	if len(images) == 0 {
		return
	}
	ui.Row().Style(s.Gap(spaceMD), s.Wrap(true), s.Justify(s.End),
		s.Width(s.Fill)).Children(func() {
		for _, img := range images {
			img := img
			if !img.Available {
				rkit.Tag(tk, "图片不可用: "+img.Name, rkit.TagNeutral)
				continue
			}
			ui.Box().Label("预览图片 "+img.Name).
				OnClick(func() {
					u.openPreview(app.ImageAttachment{
						Path: img.Path, Name: img.Name, Bytes: img.Bytes,
					})
					u.chatInv()
				}).
				Style(s.Cursor(s.CursorZoomIn),
					s.Dynamic(func() s.Attr {
						return s.Radius(tk.Get().BorderRadiusLG)
					}),
					s.Overflow(s.Clip)).Children(func() {
				if bmp := u.bitmapFor(img.Path); bmp != nil {
					ui.Image(bmp).Style(s.Width(img.W), s.Height(img.H),
						s.Dynamic(func() s.Attr {
							return s.Radius(tk.Get().BorderRadiusLG)
						}))
				}
			})
		}
	})
}

// toolImageStripRetained 把一次工具调用读回的图片放在它自己的
// 展开卡片里:缩略图属于对应那张工具卡,点开走全窗口预览。
func (u *UI) toolImageStripRetained(tk *ui.Signal[*theme.Tokens], images []imageSnap) {
	if len(images) == 0 {
		return
	}
	ui.Column().Style(s.Gap(spaceSM), s.Width(s.Fill),
		s.Justify(s.Start)).Children(func() {
		ui.Text("读取的图片").Style(s.FontSize(fontCaption),
			s.FontWeight(s.Weight(600)),
			rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextTertiary }))
		ui.Row().Style(s.Gap(spaceMD), s.Wrap(true)).Children(func() {
			for _, img := range images {
				img := img
				if !img.Available {
					rkit.Tag(tk, "图片不可用: "+img.Name, rkit.TagNeutral)
					continue
				}
				ui.Column().Style(s.Gap(spaceXS), s.Justify(s.Start)).Children(func() {
					ui.Box().Label("预览工具图片 "+img.Name).
						OnClick(func() {
							u.openPreview(app.ImageAttachment{
								Path: img.Path, Name: img.Name, Bytes: img.Bytes,
							})
							u.chatInv()
						}).
						Style(s.Cursor(s.CursorZoomIn),
							s.Dynamic(func() s.Attr {
								t := tk.Get()
								return s.Of(s.Radius(t.BorderRadiusLG),
									s.BorderWidth(style.Pad(1)),
									s.BorderColor(t.BorderSecondary),
									s.BorderStyle(s.Solid))
							}),
							s.Overflow(s.Clip)).Children(func() {
						if bmp := u.bitmapFor(img.Path); bmp != nil {
							ui.Image(bmp).Style(s.Width(img.W), s.Height(img.H))
						}
					})
					ui.Text(img.Name+" · "+humanBytes(int64(img.Bytes))).Style(
						s.FontSize(fontCaption),
						rkit.Fg(tk, func(t *theme.Tokens) s.Color {
							return t.TextSecondary
						}))
				})
			}
		})
	})
}

// composerImagesRetained 是输入框上方的待发送图片:64×64
// 缩略图 + 右上角移除按钮;无图无错时零高度。段键含路径/
// 可用性/错误文案,打字不重建缩略图段。
func (u *UI) composerImagesRetained(tk *ui.Signal[*theme.Tokens], br *composerBridge) {
	ui.DynamicOn(func() string {
		v := br.Snap.Get()
		if v == nil {
			return ""
		}
		var b strings.Builder
		b.WriteString(v.AttachErr)
		for _, img := range v.DraftImages {
			b.WriteString("\x00" + img.Path + "\x00" + strconv.FormatBool(img.Available))
		}
		return b.String()
	}, func(string) {
		snap := br.snap()
		if len(snap.DraftImages) == 0 && snap.AttachErr == "" {
			return
		}
		ui.Column().Style(
			s.Gap(spaceSM),
			s.Padding(style.Pad(spaceLG, spaceXL, 0, spaceXL)),
			s.Justify(s.Start),
		).Children(func() {
			if len(snap.DraftImages) > 0 {
				ui.Row().Style(s.Gap(spaceLG), s.Wrap(true)).Children(func() {
					for i, img := range snap.DraftImages {
						i, img := i, img
						ui.Box().Label("预览待发送图片 "+strconv.Itoa(i+1)).
							OnClick(func() {
								u.openPreview(app.ImageAttachment{
									Path: img.Path, Name: img.Name, Bytes: img.Bytes,
								})
								br.inv()
							}).
							Style(
								s.Width(64), s.Height(64), s.Radius(8),
								s.Overflow(s.Clip), s.Cursor(s.CursorZoomIn),
								s.Position(s.Relative),
								s.Dynamic(func() s.Attr {
									t := tk.Get()
									return s.Of(s.Background(t.PrimaryFillQuaternary),
										s.BorderWidth(style.Pad(1)),
										s.BorderColor(t.BorderSecondary),
										s.BorderStyle(s.Solid))
								}),
							).Children(func() {
							if bmp := u.bitmapFor(img.Path); bmp != nil {
								ui.Image(bmp).Style(s.Width(64), s.Height(64))
							} else {
								ui.Column().Style(
									s.Width(s.Fill), s.Height(s.Fill),
									s.Align(s.Center), s.Justify(s.Center),
								).Children(func() {
									ui.Icon(lucide.ImageOff()).Style(
										s.Width(18), s.Height(18),
										rkit.Fg(tk, func(t *theme.Tokens) s.Color {
											return t.TextTertiary
										}))
								})
							}
							// 移除按钮浮在右上角;紧凑 20×20 是宿主
							// 「命中区扩到 32」的明确例外,免得盖住
							// 缩略图中心截走「点图预览」。
							ui.ButtonBase().Label("移除图片").OnClick(func() {
								u.App.RemoveDraftImage(i)
								br.inv()
							}).Style(
								s.Position(s.Absolute), s.Top(2), s.Right(2),
								s.Width(20), s.Height(20), s.Radius(6),
								s.Direction(s.Horizontal), s.Align(s.Center),
								s.Justify(s.Center), s.Cursor(s.CursorPointer),
								s.Dynamic(func() s.Attr {
									t := tk.Get()
									return s.Of(s.Background(t.BgElevated),
										s.TextColor(t.TextSecondary),
										s.Hover(s.Background(t.ErrorBg),
											s.TextColor(t.Error)))
								}),
							).Children(func() {
								ui.Icon(lucide.X()).Style(
									s.Width(12), s.Height(12), s.NoShrink(true))
							})
						})
					}
				})
			}
			if snap.AttachErr != "" {
				ui.Text(snap.AttachErr).Style(
					s.FontSize(fontCaption),
					rkit.Fg(tk, func(t *theme.Tokens) s.Color { return t.TextSecondary }))
			}
		})
	})
}
