package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// 图片按文件字节大小限制:RPC 单行 JSON 上限 8 MiB,base64 约为原文件的 4/3。
// 5 MiB 原图 + 文字还能落在同一行内;更大的图请先压缩。
const (
	// MaxImageBytes 是单张图片上限。
	MaxImageBytes = 5 << 20
	// MaxImagesTotalBytes 是一条消息里所有图片的合计上限:base64 后仍能落在
	// RPC 的 8 MiB 单行消息里。
	MaxImagesTotalBytes = 5 << 20
	MaxImagesPerMessage = 4
	// MaxToolImages 是一次工具结果最多展示的图片数;image_read 通常只回一张。
	MaxToolImages = 4
)

// imageExt 是允许发送的图片类型;它同时是画布能解码的格式
// (PNG/JPEG/GIF 由 mygo DecodeBitmap 解，BMP/WebP 由 mui 层导入的
// x/image 解码器解),预览与消息气泡不会出现「发得出、画不出」的格式。
var imageExt = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/bmp":  ".bmp",
	"image/webp": ".webp",
}

// imageDir 是图片副本目录:与 state.json 同级,随聊天数据一起备份/清理。
func imageDir() (string, error) {
	p, err := statePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "images"), nil
}

// AttachImage 把一张本地图片复制进聊天目录,并挂到输入框的待发送列表。
//
// 复制而不是引用原路径:原图被移动/删除后，历史消息仍能显示与重发。
// 同一张图按内容哈希去重，不会重复占空间。
func (a *App) AttachImage(src string) (ImageAttachment, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return ImageAttachment{}, fmt.Errorf("图片路径为空")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return ImageAttachment{}, fmt.Errorf("读取图片失败: %w", err)
	}
	return a.AttachImageBytes(data, filepath.Base(src))
}

// AttachImageBytes 把内存里的图片字节存进聊天目录,并挂到输入框的待发送列表。
//
// 给没有源文件的来源用:剪贴板里粘贴进来的截图只有字节,没有路径。
// name 只用于「图片不可用」这类提示上的显示名,不影响落盘文件名。
func (a *App) AttachImageBytes(data []byte, name string) (ImageAttachment, error) {
	if len(a.DraftImages) >= MaxImagesPerMessage {
		return ImageAttachment{}, fmt.Errorf("一条消息最多带 %d 张图片", MaxImagesPerMessage)
	}
	var total int
	for _, img := range a.DraftImages {
		total += img.Bytes
	}
	if total+len(data) > MaxImagesTotalBytes {
		return ImageAttachment{}, fmt.Errorf("一条消息的图片合计太大(%d KB),上限 %d KB;请减少图片或先压缩",
			(total+len(data))/1024, MaxImagesTotalBytes/1024)
	}
	img, err := storeImage(data, name)
	if err != nil {
		return ImageAttachment{}, err
	}
	a.DraftImages = append(a.DraftImages, img)
	return img, nil
}

// storeImage 按内容哈希把图片字节写入聊天目录 images/ 并返回附件。
// 同一张图反复读取(用户附件或工具结果)只占一份,调用方自己做数量/总量限制。
func storeImage(data []byte, name string) (ImageAttachment, error) {
	if len(data) == 0 {
		return ImageAttachment{}, fmt.Errorf("图片是空文件")
	}
	if len(data) > MaxImageBytes {
		return ImageAttachment{}, fmt.Errorf("图片太大(%d KB),单张上限 %d KB;请先压缩", len(data)/1024, MaxImageBytes/1024)
	}
	mime := strings.Split(http.DetectContentType(data), ";")[0]
	ext, ok := imageExt[mime]
	if !ok {
		return ImageAttachment{}, fmt.Errorf("不支持的图片格式 %q(支持 png/jpeg/gif/bmp/webp)", mime)
	}
	if strings.TrimSpace(name) == "" {
		// 没有来源文件名(剪贴板粘贴):按嗅探到的格式给个默认名。
		name = "图片" + ext
	}

	sum := sha256.Sum256(data)
	file := hex.EncodeToString(sum[:]) + ext
	dir, err := imageDir()
	if err != nil {
		return ImageAttachment{}, fmt.Errorf("定位图片目录失败: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ImageAttachment{}, fmt.Errorf("创建图片目录失败: %w", err)
	}
	dst := filepath.Join(dir, file)
	if info, serr := os.Stat(dst); serr != nil || info.Size() != int64(len(data)) {
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			return ImageAttachment{}, fmt.Errorf("保存图片失败: %w", err)
		}
	}
	return ImageAttachment{Path: dst, Mime: mime, Name: name, Bytes: len(data)}, nil
}

// storeToolImages 把工具结果带回的图片落盘;失败/超限的图片跳过,不影响工具卡片本身。
func (a *App) storeToolImages(images []ToolImage) []ImageAttachment {
	if len(images) == 0 {
		return nil
	}
	if len(images) > MaxToolImages {
		images = images[:MaxToolImages]
	}
	out := make([]ImageAttachment, 0, len(images))
	seen := make(map[string]bool, len(images))
	for _, img := range images {
		name := strings.TrimSpace(img.Name)
		if name == "" {
			name = "工具图片"
		}
		att, err := storeImage(img.Data, name)
		if err != nil || seen[att.Path] {
			continue
		}
		seen[att.Path] = true
		out = append(out, att)
	}
	return out
}

// RemoveDraftImage 从输入框待发送列表里移除一张图(按索引)。
func (a *App) RemoveDraftImage(index int) bool {
	if index < 0 || index >= len(a.DraftImages) {
		return false
	}
	a.DraftImages = append(a.DraftImages[:index], a.DraftImages[index+1:]...)
	return true
}
