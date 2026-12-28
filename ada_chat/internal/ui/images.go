package ui

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// imagePreviewSide 是消息与输入框缩略图的解码上限:只用于屏幕显示,
// 原图仍按原字节发送。640 足够 2x 屏上的缩略图,内存也可控。
const imagePreviewSide = 640

// bitmapFor 按路径缓存解码后的位图;读不到或格式不支持时返回 nil,
// 界面画「图片不可用」占位而不是让整帧失败。
func (u *UI) bitmapFor(path string) *ui.Bitmap {
	if b, ok := u.imageCache[path]; ok {
		return b
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(data, imagePreviewSide)
	if err != nil {
		return nil
	}
	u.imageCache[path] = bmp
	return bmp
}

// fitImage 把图片按比例缩到 maxW×maxH 以内,不放大。
func fitImage(bmp *ui.Bitmap, maxW, maxH float32) (float32, float32) {
	w, h := ui.ImageSize(bmp)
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
			Extensions: []string{"png", "jpg", "jpeg", "gif", "bmp", "webp"},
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
func (u *UI) pasteAttachments(readClipboard func(...transfer.Format) transfer.Data, text string) bool {
	if strings.TrimSpace(text) != "" {
		return false
	}
	d := readClipboard(transfer.PNG, transfer.FileList)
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
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp":
		return true
	}
	return false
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
func (u *UI) previewBitmap(img app.ImageAttachment, w, h float32) *ui.Bitmap {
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
	bmp, err := ui.DecodeBitmapScaled(data, side)
	if err != nil {
		return nil
	}
	u.previewBmp, u.previewFor, u.previewSide = bmp, img.Path, side
	return bmp
}
