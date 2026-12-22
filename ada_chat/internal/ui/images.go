package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"

	"ada_chat/internal/app"
	"ada_chat/internal/ui/kit"
)

// imagePreviewSide 是消息与输入框缩略图的解码上限:只用于屏幕显示,
// 原图仍按原字节发送。640 足够 2x 屏上的缩略图,内存也可控。
const imagePreviewSide = 640

// bitmapFor 按路径缓存解码后的位图;读不到或格式不支持时返回 nil,
// 界面画「图片不可用」占位而不是让整帧失败。
func (u *UI) bitmapFor(path string) *mui.Bitmap {
	if b, ok := u.imageCache[path]; ok {
		return b
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	bmp, err := mui.DecodeBitmapScaled(data, imagePreviewSide)
	if err != nil {
		return nil
	}
	u.imageCache[path] = bmp
	return bmp
}

// fitImage 把图片按比例缩到 maxW×maxH 以内,不放大。
func fitImage(bmp *mui.Bitmap, maxW, maxH float32) (float32, float32) {
	w, h := mui.ImageSize(bmp)
	if w <= 0 || h <= 0 {
		return maxW, maxH
	}
	scale := maxW / w
	if s := maxH / h; s < scale {
		scale = s
	}
	if scale > 1 {
		scale = 1
	}
	return w * scale, h * scale
}

// pickImageFiles 打开系统文件选择器,只列聊天支持的图片格式。
func pickImageFiles() ([]string, error) {
	return mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:    "选择图片",
		Multiple: true,
		Filters: []mygo.FileFilter{{
			Name:       "图片",
			Extensions: []string{"png", "jpg", "jpeg", "gif", "bmp"},
			MIMETypes:  []string{"image/*"},
		}},
	})
}

// pickAndAttach 在后台打开文件选择器,把选中的图片复制进聊天目录。
// 保存后回到 UI 线程写 DraftImages;失败原因显示在输入框上方。
func (u *UI) pickAndAttach() {
	if u.imgPicking {
		return
	}
	u.imgPicking = true
	u.attachErr = ""
	pick := u.pickImages
	if pick == nil {
		pick = pickImageFiles
	}
	apply := func(paths []string, err error) {
		u.imgPicking = false
		if err != nil {
			u.attachErr = "选择图片失败: " + err.Error()
			return
		}
		for _, path := range paths {
			if _, aerr := u.App.AttachImage(path); aerr != nil {
				u.attachErr = aerr.Error()
				return
			}
		}
	}
	if u.dispatch == nil {
		paths, err := pick()
		apply(paths, err)
		return
	}
	go func() {
		paths, err := pick()
		u.dispatch(func() { apply(paths, err) })
	}()
}

// pasteAttachments 接管输入框里的粘贴:剪贴板里有图片就挂成待发送图片,
// 返回 true 表示这次粘贴已被消费(不再往草稿里插入文字)。
//
// 只在剪贴板没有文字时接管。从浏览器「复制图片」常常同时带来一段 alt 文本,
// 那种情况按文字粘贴更符合预期;只有截图这类纯图片的粘贴才走这里。
func (u *UI) pasteAttachments(c *mui.Context, text string) bool {
	if strings.TrimSpace(text) != "" {
		return false
	}
	d := c.Services().ReadClipboardData(transfer.PNG, transfer.FileList)
	if len(d.Items()) == 0 {
		return false
	}
	u.attachErr = ""
	// 位图优先:截图工具写进来的就是图片,mygo 已把系统格式统一转成 PNG。
	if raw, pngErr := d.Read(transfer.PNG); pngErr == nil && len(raw) > 0 {
		// 名字留空,由 AttachImageBytes 按嗅探到的格式补默认名。
		if _, aerr := u.App.AttachImageBytes(raw, ""); aerr != nil {
			u.attachErr = aerr.Error()
		}
		return true
	}
	// 其次是文件列表:在资源管理器里复制图片文件再粘贴,语义上等于「添加图片」。
	if files, err := d.Files(); err == nil {
		attached := false
		for _, path := range files {
			if !isImagePath(path) {
				continue
			}
			attached = true
			if _, aerr := u.App.AttachImage(path); aerr != nil {
				u.attachErr = aerr.Error()
				return true
			}
		}
		if attached {
			return true
		}
	}
	// 剪贴板确实带了图片表示,但 mygo 解不出来(例如压缩过的位图)。
	// 别一声不吭地什么都不做:提示一句,让用户改走「添加图片」。
	if _, ok := d.Preferred(transfer.PNG); ok {
		u.attachErr = "剪贴板里的图片读不出来,请先另存为文件再用「添加图片」"
		return true
	}
	return false
}

// isImagePath 按扩展名判断文件列表里的条目是不是聊天支持的图片。
func isImagePath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp":
		return true
	}
	return false
}

// composerImages 是输入框上方的待发送图片:缩略图 + 右上角移除按钮。
//
// 没有图片时仍然建一个空 Box 占位:节点 id 按「父节点 + 兄弟序号」算,这块
// 按需出现会把下面的输入框整体挪位,焦点与光标就跟着丢(粘贴/选图之后
// 接着打字会断)。占位让兄弟序号保持不变。
func (u *UI) composerImages(c *mui.Context, tk *theme.Tokens) {
	if len(u.App.DraftImages) == 0 && u.attachErr == "" {
		mui.Box(c)
		return
	}
	remove := -1
	mui.Column(c).Gap(spaceSM).Padding(spaceLG, spaceXL, 0, spaceXL).Children(func() {
		if len(u.App.DraftImages) > 0 {
			mui.Row(c).Gap(spaceLG).Wrap().Children(func() {
				for i, img := range u.App.DraftImages {
					i, img := i, img
					thumb := mui.Box(c).Width(64).Height(64).Radius(8).Clip().Border(1, tk.BorderSecondary).
						Cursor(mui.CursorZoomIn).Background(tk.PrimaryFillQuaternary).
						Label("预览待发送图片 " + strconv.Itoa(i+1)).Children(func() {
						if bmp := u.bitmapFor(img.Path); bmp != nil {
							mui.Image(c, bmp).Width(64).Height(64)
						} else {
							mui.Column(c).Fill().Center().Children(func() {
								mui.Icon(c, lucide.ImageOff()).FontSize(18).TextColor(tk.TextTertiary)
							})
						}
						// 移除按钮浮在右上角;这是宿主「紧凑命中区扩到 32」的明确例外:
						// 缩略图只有 64×64，32px 热区会盖住中心并截走「点图预览」。
						// 保留 Onevra 原生紧凑 20×20，贴着上/右边缘，不挡缩略图主体。
						mui.Box(c).Absolute().Top(2).Right(2).Children(func() {
							if components.IconButton(c, lucide.X(), "移除图片", components.IconButtonCompact).Clicked() {
								remove = i
							}
						})
					})
					// 点缩略图先看一眼大图;移除按钮盖在右上角,不受影响。
					if thumb.Clicked() {
						u.openPreview(img)
					}
				}
			})
		}
		if u.attachErr != "" {
			kit.Text(c, u.attachErr, display.TextProps{
				Type: display.TextSecondary, FontSize: fontCaption,
			})
		}
	})
	if remove >= 0 {
		u.App.RemoveDraftImage(remove)
	}
}

// userImages 是已发送消息里的图片:按比例缩到气泡宽度以内。
func (u *UI) userImages(c *mui.Context, tk *theme.Tokens, images []app.ImageAttachment) {
	if len(images) == 0 {
		return
	}
	mui.Row(c).Gap(spaceMD).Wrap().Justify(mui.End).Children(func() {
		for _, img := range images {
			img := img
			bmp := u.bitmapFor(img.Path)
			if bmp == nil {
				kit.Tag(c, "图片不可用: "+img.Name, display.TagProps{
					Variant: display.TagBorderless, Color: display.TagGray, Size: theme.Small,
				})
				continue
			}
			w, h := fitImage(bmp, 300, 240)
			// 气泡里的图是缩略图,点开看原图。
			box := mui.Box(c).Cursor(mui.CursorZoomIn).Radius(tk.BorderRadiusLG).Clip().
				Label("预览图片 " + img.Name).Children(func() {
				mui.Image(c, bmp).Width(w).Height(h).Radius(tk.BorderRadiusLG)
			})
			if box.Clicked() {
				u.openPreview(img)
			}
		}
	})
}

// messageToolImages 收集一轮回答里所有工具结果带回的图片,按工具调用顺序合并。
func messageToolImages(m *app.Message) []app.ImageAttachment {
	if m == nil {
		return nil
	}
	var out []app.ImageAttachment
	for _, call := range m.Tools {
		if call != nil {
			out = append(out, call.Images...)
		}
	}
	return out
}

// toolImageStrip 把工具读回的图片(如 image_read 的画面)直接展示在助手消息里:
// 过程折起、展开或仍在生成时都可见,点缩略图走全窗口预览;没有图片时不占位。
func (u *UI) toolImageStrip(c *mui.Context, tk *theme.Tokens, m *app.Message) {
	images := messageToolImages(m)
	if len(images) == 0 {
		return
	}
	mui.Column(c).Gap(spaceSM).Children(func() {
		mui.Text(c, "读取的图片").FontSize(fontCaption).FontWeight(600).TextColor(tk.TextTertiary)
		mui.Row(c).Gap(spaceMD).Wrap().Children(func() {
			for _, img := range images {
				img := img
				bmp := u.bitmapFor(img.Path)
				if bmp == nil {
					kit.Tag(c, "图片不可用: "+img.Name, display.TagProps{
						Variant: display.TagBorderless, Color: display.TagGray, Size: theme.Small,
					})
					continue
				}
				w, h := fitImage(bmp, 300, 220)
				mui.Column(c).Gap(spaceXS).Children(func() {
					box := mui.Box(c).Cursor(mui.CursorZoomIn).Radius(tk.BorderRadiusLG).Clip().
						Border(1, tk.BorderSecondary).Label("预览工具图片 " + img.Name).Children(func() {
						mui.Image(c, bmp).Width(w).Height(h)
					})
					if box.Clicked() {
						u.openPreview(img)
					}
					kit.Text(c, img.Name+" · "+humanBytes(int64(img.Bytes)), display.TextProps{
						Type: display.TextSecondary, FontSize: fontCaption,
					})
				})
			}
		})
	})
}

// previewDecodeSide 是预览图解码的边长上限。气泡与缩略图只解到 640,
// 直接放大来看是糊的,所以预览另解一份;上限挡住超大截图的内存开销。
const previewDecodeSide = 1600

// openPreview 记下要看的图片;预览层在 Root 末尾统一画。
func (u *UI) openPreview(img app.ImageAttachment) { u.previewImg = img }

// PreviewPath 是正在预览的图片路径,空表示预览层没打开。
func (u *UI) PreviewPath() string { return u.previewImg.Path }

// closePreview 关掉预览,并把预览专用的位图放掉。
func (u *UI) closePreview() {
	u.previewImg, u.previewBmp, u.previewFor = app.ImageAttachment{}, nil, ""
}

// previewBitmap 按窗口尺寸解一份预览用的位图;同一张图在窗口变大时重解。
func (u *UI) previewBitmap(img app.ImageAttachment, w, h float32) *mui.Bitmap {
	side := int(w)
	if int(h) > side {
		side = int(h)
	}
	if side < 800 {
		side = 800
	}
	if side > previewDecodeSide {
		side = previewDecodeSide
	}
	if u.previewBmp != nil && u.previewFor == img.Path && u.previewSide >= side {
		return u.previewBmp
	}
	data, err := os.ReadFile(img.Path)
	if err != nil {
		return nil
	}
	bmp, err := mui.DecodeBitmapScaled(data, side)
	if err != nil {
		return nil
	}
	u.previewBmp, u.previewFor, u.previewSide = bmp, img.Path, side
	return bmp
}

// imagePreview 是全窗口的图片预览层:深色遮罩 + 居中大图。
//
// 点任意位置或按 Esc 关闭,包括点在图上——这是「看一眼就回去」的查看器,
// 不是编辑器,不留需要瞄准的关闭按钮。遮罩盖满窗口,所以点哪里都算。
func (u *UI) imagePreview(c *mui.Context, tk *theme.Tokens) {
	if u.previewImg.Path == "" {
		return
	}
	w, h := c.Size()
	img := u.previewImg
	close := false
	mui.Overlay(c, func() {
		scrim := mui.Box(c).Absolute().Fill().Background(mui.RGBA(0, 0, 0, 0.72))
		if scrim.Clicked() || scrim.OverlayShortcut(0, mui.KeyEscape) {
			close = true
		}
		// 这一层铺满窗口,盖在遮罩上面;它也得接住点击,否则点在图片四周的
		// 空白处会落到空处,预览关不掉。
		body := mui.Column(c).Absolute().Fill().Padding(48).Center().Gap(spaceXL)
		if body.Clicked() || body.OverlayShortcut(0, mui.KeyEscape) {
			close = true
		}
		body.Children(func() {
			bmp := u.previewBitmap(img, w, h)
			if bmp == nil {
				kit.Text(c, "图片不可用: "+img.Name, display.TextProps{
					Type: display.TextSecondary, FontSize: 13,
				})
				return
			}
			bw, bh := fitImage(bmp, w-96, h-140)
			shot := mui.Box(c).Cursor(mui.CursorZoomOut).Radius(tk.BorderRadiusLG).Clip().
				Shadow(0, 8, 32, 0, mui.RGBA(0, 0, 0, 0.45)).Children(func() {
				mui.Image(c, bmp).Width(bw).Height(bh)
			})
			if shot.Clicked() {
				close = true
			}
			kit.Text(c, img.Name+" · "+humanBytes(int64(img.Bytes)), display.TextProps{
				FontSize: fontCaption,
			}).TextColor(mui.RGBA(255, 255, 255, 0.75))
		})
	})
	if close {
		u.closePreview()
	}
}
