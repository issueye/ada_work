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

// 图片按文件字节大小限制:ACP 单行 JSON 上限 8 MiB,base64 约为原文件的 4/3。
// 5 MiB 原图 + 文字还能落在同一行内;更大的图请先压缩。
const (
	// MaxImageBytes 是单张图片上限。
	MaxImageBytes = 5 << 20
	// MaxImagesTotalBytes 是一条消息里所有图片的合计上限:base64 后仍能落在
	// ACP 的 8 MiB 单行消息里。
	MaxImagesTotalBytes = 5 << 20
	MaxImagesPerMessage = 4
)

// imageExt 是允许发送的图片类型;它同时是 MyGo 画布能解码的格式,
// 预览与消息气泡不会出现「发得出、画不出」的格式。
var imageExt = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/bmp":  ".bmp",
}

// imageDir 是图片副本目录:与 state.json 同级,随聊天数据一起备份/清理。
func imageDir() (string, error) {
	p, err := statePath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "images"), nil
}

// AttachImage 把一张本地图片复制进聊天目录,返回可随消息持久化的附件。
//
// 复制而不是引用原路径:原图被移动/删除后，历史消息仍能显示与重发。
// 同一张图按内容哈希去重，不会重复占空间。
func (a *App) AttachImage(src string) (ImageAttachment, error) {
	if len(a.DraftImages) >= MaxImagesPerMessage {
		return ImageAttachment{}, fmt.Errorf("一条消息最多带 %d 张图片", MaxImagesPerMessage)
	}
	src = strings.TrimSpace(src)
	if src == "" {
		return ImageAttachment{}, fmt.Errorf("图片路径为空")
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return ImageAttachment{}, fmt.Errorf("读取图片失败: %w", err)
	}
	if len(data) == 0 {
		return ImageAttachment{}, fmt.Errorf("图片是空文件")
	}
	if len(data) > MaxImageBytes {
		return ImageAttachment{}, fmt.Errorf("图片太大(%d KB),单张上限 %d KB;请先压缩", len(data)/1024, MaxImageBytes/1024)
	}
	var total int
	for _, img := range a.DraftImages {
		total += img.Bytes
	}
	if total+len(data) > MaxImagesTotalBytes {
		return ImageAttachment{}, fmt.Errorf("一条消息的图片合计太大(%d KB),上限 %d KB;请减少图片或先压缩",
			(total+len(data))/1024, MaxImagesTotalBytes/1024)
	}
	mime := strings.Split(http.DetectContentType(data), ";")[0]
	ext, ok := imageExt[mime]
	if !ok {
		return ImageAttachment{}, fmt.Errorf("不支持的图片格式 %q(支持 png/jpeg/gif/bmp)", mime)
	}

	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:]) + ext
	dir, err := imageDir()
	if err != nil {
		return ImageAttachment{}, fmt.Errorf("定位图片目录失败: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ImageAttachment{}, fmt.Errorf("创建图片目录失败: %w", err)
	}
	dst := filepath.Join(dir, name)
	if info, serr := os.Stat(dst); serr != nil || info.Size() != int64(len(data)) {
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			return ImageAttachment{}, fmt.Errorf("保存图片失败: %w", err)
		}
	}
	return ImageAttachment{Path: dst, Mime: mime, Name: filepath.Base(src), Bytes: len(data)}, nil
}

// RemoveDraftImage 从输入框待发送列表里移除一张图(按索引)。
func (a *App) RemoveDraftImage(index int) bool {
	if index < 0 || index >= len(a.DraftImages) {
		return false
	}
	a.DraftImages = append(a.DraftImages[:index], a.DraftImages[index+1:]...)
	return true
}

// ClearDraftImages 清空待发送图片。
func (a *App) ClearDraftImages() {
	a.DraftImages = nil
}
