package ui

// 消息图片真保留式(批 E 第五轮):用户气泡图与工具卡读图条。
// 位图缓存仍在宿主(bitmapFor),快照只带路径/尺寸/可用性,
// 行重建时按路径取缓存位图;点图打开全窗口预览(宿主状态)。

import (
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
