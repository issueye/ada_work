package mygoui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"golang.org/x/image/bmp"

	"github.com/issueye/ada_t/widget"
)

func solidPNGDataURL(t *testing.T, c color.RGBA) string {
	return solidPNGDataURLSize(t, 8, 8, c)
}

func solidPNGDataURLSize(t *testing.T, w, h int, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// TestImageWidgetRenders: <Image> 把内联 data URL 真正画成位图；容器尺寸
// 由 width/height 控制，背景围绕图片但不覆盖中心像素。
func TestImageWidgetRenders(t *testing.T) {
	red := solidPNGDataURL(t, color.RGBA{R: 230, G: 30, B: 40, A: 255})
	tree := &widget.Node{ID: "preview", Tag: "Image", Props: map[string]any{
		"src": red, "width": "100%", "height": "100%", "fit": "contain", "radius": float64(8), "label": "虚拟桌面预览",
	}}
	tt, ren := mountTree(t, tree, 160, 120, nil)
	if tt.HasText("[图片无法显示]") {
		t.Fatalf("合法内联 PNG 不应显示解码失败: %v", tt.Texts())
	}
	r, g, b, a := tt.Image().At(80, 60).RGBA()
	if a == 0 || r>>8 < 180 || g>>8 > 90 || b>>8 > 100 {
		t.Fatalf("预览中心应为红色位图，实际 RGBA=(%d,%d,%d,%d)", r>>8, g>>8, b>>8, a>>8)
	}
	// 非法数据不能拖垮窗口：画占位文字而不是 panic。
	tree.Props["src"] = "data:image/png;base64,AAAA"
	updateTree(ren, tt, tree)
	if !tt.HasText("[图片无法显示]") {
		t.Fatalf("损坏图片应显示占位文案: %v", tt.Texts())
	}
}

// TestImageBitmapCacheAndEviction: 同节点同 src 跨帧复用已解码位图；连续
// 预览帧产生新 src 时缓存有上限，避免每秒解码造成内存随帧数无限增长。
func TestImageBitmapCacheAndEviction(t *testing.T) {
	in := newWinInput()
	red := solidPNGDataURL(t, color.RGBA{R: 200, G: 0, B: 0, A: 255})
	first, err := in.imageBitmap("preview", red)
	if err != nil {
		t.Fatal(err)
	}
	again, err := in.imageBitmap("preview", red)
	if err != nil {
		t.Fatal(err)
	}
	if first != again {
		t.Fatal("同节点同 src 应命中位图缓存，不重新解码")
	}
	for i := 0; i < maxCachedImagesPerWin+4; i++ {
		src := solidPNGDataURL(t, color.RGBA{R: uint8(i*9 + 10), G: 80, B: uint8(240 - i*8), A: 255})
		if _, err := in.imageBitmap("preview", src); err != nil {
			t.Fatalf("第 %d 帧解码失败: %v", i, err)
		}
	}
	in.imgMu.Lock()
	got := len(in.images)
	in.imgMu.Unlock()
	if got != maxCachedImagesPerWin {
		t.Fatalf("位图缓存应淘汰到 %d，实际 %d", maxCachedImagesPerWin, got)
	}
}

// TestImageBitmapMemoryBudgetEvictsOldFrames: 2560 级高清预览每帧可达十几 MB，
// 即使帧数没到条数上限，也按解码后像素字节预算淘汰旧位图，内存不随播放时长增长。
func TestImageBitmapMemoryBudgetEvictsOldFrames(t *testing.T) {
	in := newWinInput()
	for i := 0; i < 12; i++ {
		src := solidPNGDataURLSize(t, 1280, 720, color.RGBA{R: uint8(20 + i*15), G: 90, B: 210, A: 255})
		if _, err := in.imageBitmap("preview", src); err != nil {
			t.Fatalf("第 %d 帧解码失败: %v", i, err)
		}
	}
	in.imgMu.Lock()
	var total int64
	for _, entry := range in.images {
		total += entry.size
	}
	count := len(in.images)
	in.imgMu.Unlock()
	if total > maxCachedImageBytes {
		t.Fatalf("位图缓存应按字节预算淘汰: total=%d budget=%d", total, maxCachedImageBytes)
	}
	if count >= 10 {
		t.Fatalf("12 帧 1280×720 约 44MB 应淘汰到 32MB 预算内，实际保留 %d 张", count)
	}
	if count == 0 {
		t.Fatal("预算淘汰不应把当前帧也删掉")
	}
}

// TestDecodeInlineImageGuards: 只接受白名单 MIME 的 base64 data URL；
// 文件/网络 URL、非图片 MIME、坏 base64 与超限数据都拒绝并给明确错误。
func TestDecodeInlineImageGuards(t *testing.T) {
	cases := map[string]string{
		"空串":       "",
		"网络 URL":   "https://example.com/a.png",
		"本地文件":     `C:\shot.png`,
		"非 base64": "data:image/png,abc",
		"非图片 MIME": "data:text/html;base64,PGgxPmhpPC9oMT4=",
		"坏 base64": "data:image/png;base64,***",
		"不是 PNG":   "data:image/png;base64,AAAA",
		"超大 URL":   "data:image/png;base64," + strings.Repeat("A", maxInlineImageURLLength),
	}
	for name, src := range cases {
		if _, err := decodeInlineImage(src); err == nil {
			t.Errorf("%s 应被拒绝", name)
		}
	}
}

// TestDecodeInlineImageBMPWebP: 白名单里的 bmp/webp 必须真解码
// (mygo DecodeBitmap 只认 PNG/JPEG/GIF，靠导入 x/image 解码器扩展)，
// 不能过了白名单却在解码处失败成占位。
func TestDecodeInlineImageBMPWebP(t *testing.T) {
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 6, 4))); err != nil {
		t.Fatal(err)
	}
	src := "data:image/bmp;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	if bmpImg, err := decodeInlineImage(src); err != nil || bmpImg == nil {
		t.Fatalf("BMP 内联图应真解码: %v", err)
	}
	// 1×1 WebP（与 mygo 上游 bitmap_formats_test 同一样本）。
	webp := "data:image/webp;base64,UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAwA0JaQAA3AA/vuUAAA="
	if webpImg, err := decodeInlineImage(webp); err != nil || webpImg == nil {
		t.Fatalf("WebP 内联图应真解码: %v", err)
	}
}
