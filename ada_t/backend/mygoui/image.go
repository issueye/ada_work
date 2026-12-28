package mygoui

import (
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	// 白名单含 webp/bmp，但 mygo 1.0 的 DecodeBitmap 只认
	// PNG/JPEG/GIF：导入 x/image 解码器注册后真解码，不静默失败。
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

const (
	// 只接受内联 data URL；单帧原始字节和解码后的位图都有上限，避免插件把
	// 任意大对象塞进每帧 widget 树把桌面宿主拖垮。预览由 computer_use 输出
	// 约 2.5K 的无损 PNG，远低于压缩字节上限。
	maxInlineImageURLLength = 12 << 20
	maxInlineImageBytes     = 8 << 20
	// 2.5K 预览（2560×…）保持原始像素解码；只有更大的图才缩到这个边。
	maxInlineImageSide    = 2560
	maxCachedImagesPerWin = 16
	// 位图按解码后的像素字节计预算（RGBA 约 4 字节/像素）：2560×1424 一帧约
	// 14.6MB，默认只保留最近 2 帧左右，高清预览每 200ms 换帧不会累积内存。
	maxCachedImageBytes = 32 << 20
)

type cachedImage struct {
	src  string
	bmp  *ui.Bitmap
	size int64
	used int64
}

// decodeInlineImage 解码 <Image src="data:image/…;base64,…">。
// 不接受文件、网络或非图片 MIME：图片是数据面的大对象，只允许可验证的内联图片。
func decodeInlineImage(src string) (*ui.Bitmap, error) {
	if len(src) > maxInlineImageURLLength {
		return nil, fmt.Errorf("内联图片超过 %d 字节上限", maxInlineImageURLLength)
	}
	if !strings.HasPrefix(src, "data:") {
		return nil, fmt.Errorf("Image 只支持 data:image/…;base64 内联图片")
	}
	comma := strings.IndexByte(src, ',')
	if comma < 0 {
		return nil, fmt.Errorf("内联图片缺少数据段")
	}
	header := strings.ToLower(src[len("data:"):comma])
	if !strings.HasSuffix(header, ";base64") {
		return nil, fmt.Errorf("内联图片必须是 base64 编码")
	}
	mime := strings.TrimSuffix(header, ";base64")
	switch mime {
	case "image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp", "image/bmp", "image/x-ms-bmp":
	default:
		return nil, fmt.Errorf("不支持的图片 MIME %q", mime)
	}
	raw, err := base64.StdEncoding.DecodeString(src[comma+1:])
	if err != nil {
		return nil, fmt.Errorf("内联图片 base64 非法: %w", err)
	}
	if len(raw) == 0 || len(raw) > maxInlineImageBytes {
		return nil, fmt.Errorf("内联图片字节数超出范围: %d", len(raw))
	}
	bmp, err := ui.DecodeBitmapScaled(raw, maxInlineImageSide)
	if err != nil {
		return nil, fmt.Errorf("内联图片解码失败: %w", err)
	}
	return bmp, nil
}

// imageBitmap 是渲染线程用的按窗口位图缓存：同一节点同一 src 只解码一次；
// 预览流每帧换新 src 时淘汰最久未用条目并释放位图，内存不随帧数增长。
func (w *winInput) imageBitmap(nodeID, src string) (*ui.Bitmap, error) {
	h := fnv.New64a()
	_, _ = h.Write([]byte(src))
	key := nodeID + ":" + strconv.FormatUint(h.Sum64(), 16)
	w.imgMu.Lock()
	if entry := w.images[key]; entry != nil && entry.src == src {
		w.imgSeq++
		entry.used = w.imgSeq
		bmp := entry.bmp
		w.imgMu.Unlock()
		return bmp, nil
	}
	w.imgMu.Unlock()
	bmp, err := decodeInlineImage(src)
	if err != nil {
		return nil, err
	}
	pw, ph := bmp.Size()
	size := int64(pw) * int64(ph) * 4
	var release []*ui.Bitmap
	w.imgMu.Lock()
	w.imgSeq++
	if old := w.images[key]; old != nil {
		release = append(release, old.bmp)
	}
	w.images[key] = &cachedImage{src: src, bmp: bmp, size: size, used: w.imgSeq}
	total := int64(0)
	for _, entry := range w.images {
		total += entry.size
	}
	for len(w.images) > maxCachedImagesPerWin || (total > maxCachedImageBytes && len(w.images) > 1) {
		oldestKey, oldest := "", int64(0)
		for k, entry := range w.images {
			if k == key {
				continue
			}
			if oldestKey == "" || entry.used < oldest {
				oldestKey, oldest = k, entry.used
			}
		}
		if oldestKey == "" {
			break
		}
		evicted := w.images[oldestKey]
		release = append(release, evicted.bmp)
		total -= evicted.size
		delete(w.images, oldestKey)
	}
	w.imgMu.Unlock()
	for _, old := range release {
		if old != nil {
			old.ReleasePixels()
		}
	}
	return bmp, nil
}
