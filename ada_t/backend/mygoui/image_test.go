package mygoui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/widget"
)

func solidPNGDataURL(t *testing.T, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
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
	in := newWinInput()
	tt := ui.NewTester(func(c *ui.Context) { replay(c, tree, "w", in, nil) }, 160, 120)
	if tt.HasText("[图片无法显示]") {
		t.Fatalf("合法内联 PNG 不应显示解码失败: %v", tt.Texts())
	}
	r, g, b, a := tt.Image().At(80, 60).RGBA()
	if a == 0 || r>>8 < 180 || g>>8 > 90 || b>>8 > 100 {
		t.Fatalf("预览中心应为红色位图，实际 RGBA=(%d,%d,%d,%d)", r>>8, g>>8, b>>8, a>>8)
	}
	// 非法数据不能拖垮窗口：画占位文字而不是 panic。
	tree.Props["src"] = "data:image/png;base64,AAAA"
	tt.Frame()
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
	in.mu.Lock()
	got := len(in.images)
	in.mu.Unlock()
	if got != maxCachedImagesPerWin {
		t.Fatalf("位图缓存应淘汰到 %d，实际 %d", maxCachedImagesPerWin, got)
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
