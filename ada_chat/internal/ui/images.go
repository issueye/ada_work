package ui

import (
	"os"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/app"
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

// composerImages 是输入框上方的待发送图片:缩略图 + 右上角移除按钮。
func (u *UI) composerImages(c *mui.Context, tk *theme.Tokens) {
	if len(u.App.DraftImages) == 0 && u.attachErr == "" {
		return
	}
	remove := -1
	mui.Column(c).Gap(4).Padding(8, 12, 0, 12).Children(func() {
		if len(u.App.DraftImages) > 0 {
			mui.Row(c).Gap(8).Wrap().Children(func() {
				for i, img := range u.App.DraftImages {
					i, img := i, img
					mui.Box(c).Width(64).Height(64).Radius(8).Clip().Border(1, tk.BorderSecondary).
						Background(tk.FillTertiary).Children(func() {
						if bmp := u.bitmapFor(img.Path); bmp != nil {
							mui.Image(c, bmp).Width(64).Height(64)
						} else {
							mui.Column(c).Fill().Center().Children(func() {
								mui.Icon(c, lucide.ImageOff()).FontSize(18).TextColor(tk.TextTertiary)
							})
						}
						// 移除按钮浮在右上角;命中区 20×20,不挡缩略图主体。
						mui.Box(c).Absolute().Top(2).Right(2).Children(func() {
							if action.ActionIcon(c, lucide.X(), action.ActionIconProps{
								Size: theme.Small, Title: "移除图片",
							}).Clicked() {
								remove = i
							}
						})
					})
				}
			})
		}
		if u.attachErr != "" {
			display.Text(c, u.attachErr, display.TextProps{
				Type: display.TextSecondary, FontSize: 11,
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
	mui.Row(c).Gap(6).Wrap().Justify(mui.End).Children(func() {
		for _, img := range images {
			bmp := u.bitmapFor(img.Path)
			if bmp == nil {
				display.Tag(c, "图片不可用: "+img.Name, display.TagProps{
					Variant: display.TagBorderless, Color: display.TagGray, Size: theme.Small,
				})
				continue
			}
			w, h := fitImage(bmp, 300, 240)
			mui.Image(c, bmp).Width(w).Height(h).Radius(tk.BorderRadiusLG)
		}
	})
}
