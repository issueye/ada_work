package computerwin32

import (
	"bytes"
	"context"
	"errors"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"image"
	"image/color"
	"image/png"
	"testing"

	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// fakePlatform 是合成的平台入口:两块显示器(主屏在原点、副屏在负坐标区),
// grab 按请求的矩形返回一张可预测的渐变图。选屏、裁剪、缩放、编码这条
// 纯 Go 逻辑因此在所有平台上都能验证。
type fakePlatform struct {
	mons    []seamcomputer.Monitor
	cursor  int
	hasCur  bool
	grabbed []image.Rectangle
	grabErr error
	monErr  error
}

func newFakePlatform() *fakePlatform {
	return &fakePlatform{
		mons: []seamcomputer.Monitor{
			{Index: 0, Primary: true, Bounds: image.Rect(0, 0, 200, 100), Scale: 1.5},
			{Index: 1, Bounds: image.Rect(-100, 0, 0, 100), Scale: 1},
		},
	}
}

func (f *fakePlatform) platform() platform {
	return platform{
		monitors: func() ([]seamcomputer.Monitor, error) {
			if f.monErr != nil {
				return nil, f.monErr
			}
			return append([]seamcomputer.Monitor(nil), f.mons...), nil
		},
		cursorMonitor: func([]seamcomputer.Monitor) (int, bool) { return f.cursor, f.hasCur },
		grab: func(rect image.Rectangle) (*image.RGBA, error) {
			if f.grabErr != nil {
				return nil, f.grabErr
			}
			f.grabbed = append(f.grabbed, rect)
			return gradient(rect), nil
		},
	}
}

// gradient 画一张按绝对坐标着色的图:(R,G) = (x mod 256, y mod 256)。
func gradient(rect image.Rectangle) *image.RGBA {
	img := image.NewRGBA(rect)
	w := rect.Dx()
	for y := 0; y < rect.Dy(); y++ {
		row := y * img.Stride
		for x := 0; x < w; x++ {
			p := row + x*4
			img.Pix[p], img.Pix[p+1], img.Pix[p+3] = uint8(rect.Min.X+x), uint8(rect.Min.Y+y), 255
		}
	}
	return img
}

func solid(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
	}
	return img
}

func px(img *image.RGBA, x, y int) color.RGBA {
	return img.RGBAAt(x, y)
}

// 1. fitSize:长边受限、比例不变、不放大。
func TestFitSize(t *testing.T) {
	cases := []struct {
		w, h, max    int
		wantW, wantH int
	}{
		{1920, 1080, 1568, 1568, 882},
		{800, 600, 1568, 800, 600},
		{100, 3000, 1568, 52, 1568},
		{4000, 2000, 1568, 1568, 784},
		{5000, 100, 320, 320, 6},
		{0, 10, 320, 0, 0},
	}
	for _, c := range cases {
		gotW, gotH := fitSize(c.w, c.h, c.max)
		if gotW != c.wantW || gotH != c.wantH {
			t.Errorf("fitSize(%d,%d,%d) = %d×%d,期望 %d×%d", c.w, c.h, c.max, gotW, gotH, c.wantW, c.wantH)
		}
	}
}

// 2. 盒滤波:整数比例取块平均;非整数比例的边界按向上取整划分,不丢像素。
func TestDownscale(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			var c color.RGBA
			switch {
			case x < 2 && y < 2:
				c = color.RGBA{10, 0, 0, 255}
			case x >= 2 && y < 2:
				c = color.RGBA{0, 120, 0, 255}
			case x < 2:
				c = color.RGBA{0, 0, 230, 255}
			default:
				c = color.RGBA{40, 50, 60, 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	got := downscale(src, 2, 2)
	want := [2][2]color.RGBA{
		{{10, 0, 0, 255}, {0, 120, 0, 255}},
		{{0, 0, 230, 255}, {40, 50, 60, 255}},
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			if p := px(got, x, y); p != want[y][x] {
				t.Errorf("(%d,%d) = %v,期望 %v", x, y, p, want[y][x])
			}
		}
	}

	// 3×3 → 2×2:列块是 {0,1} 与 {2},行块同理。
	g3 := gradient(image.Rect(0, 0, 3, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 3; x++ {
			g3.SetRGBA(x, y, color.RGBA{R: uint8(10 * x), G: uint8(10 * y), A: 255})
		}
	}
	got = downscale(g3, 2, 2)
	want3 := [2][2]color.RGBA{{{5, 5, 0, 255}, {20, 5, 0, 255}}, {{5, 20, 0, 255}, {20, 20, 0, 255}}}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			if p := px(got, x, y); p != want3[y][x] {
				t.Errorf("3×3→2×2 (%d,%d) = %v,期望 %v", x, y, p, want3[y][x])
			}
		}
	}

	// 5×1 → 2×1:块大小分别是 3 和 2。
	g5 := image.NewRGBA(image.Rect(0, 0, 5, 1))
	for x := 0; x < 5; x++ {
		g5.SetRGBA(x, 0, color.RGBA{R: uint8(10 * x), A: 255})
	}
	if a, b := px(downscale(g5, 2, 1), 0, 0).R, px(downscale(g5, 2, 1), 1, 0).R; a != 10 || b != 35 {
		t.Errorf("5×1→2×1 = %d,%d,期望 10,35", a, b)
	}
}

// 3. downscaleToFit:不需要缩小时返回原图本身。
func TestDownscaleToFitIdentity(t *testing.T) {
	src := solid(100, 50, color.RGBA{1, 2, 3, 255})
	if got := downscaleToFit(src, 1568); got != src {
		t.Fatalf("不需要缩放时应返回原图指针")
	}
	got := downscaleToFit(src, 32)
	if got.Bounds() != image.Rect(0, 0, 32, 16) {
		t.Fatalf("缩放后尺寸 = %v", got.Bounds())
	}
	if px(got, 5, 5) != (color.RGBA{1, 2, 3, 255}) {
		t.Fatalf("纯色缩小后颜色应不变,实际 %v", px(got, 5, 5))
	}
}

// 4. 编码:PNG 与 JPEG 都能解回同样的尺寸;normalize 拒绝非法值。
func TestEncodeAndNormalize(t *testing.T) {
	img := gradient(image.Rect(0, 0, 40, 20))
	data, mime, err := encodeImage(img, seamcomputer.FormatPNG)
	if err != nil || mime != "image/png" {
		t.Fatalf("PNG 编码 = (%d 字节, %q, %v)", len(data), mime, err)
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil || decoded.Bounds() != img.Bounds() {
		t.Fatalf("PNG 解码 = (%v, %v)", decoded, err)
	}
	if _, mime, err := encodeImage(img, seamcomputer.FormatJPEG); err != nil || mime != "image/jpeg" {
		t.Fatalf("JPEG 编码 = (%q, %v)", mime, err)
	}

	if edge, format, err := normalize(0, ""); err != nil || edge != seamcomputer.DefaultMaxEdge || format != seamcomputer.FormatPNG {
		t.Fatalf("零值应落到默认 = (%d, %q, %v)", edge, format, err)
	}
	if _, format, err := normalize(0, " JPEG "); err != nil || format != seamcomputer.FormatJPEG {
		t.Fatalf("格式应忽略大小写 = (%q, %v)", format, err)
	}
	for _, bad := range []int{-1, seamcomputer.MinMaxEdge - 1, seamcomputer.MaxMaxEdge + 1} {
		if _, _, err := normalize(bad, ""); !seamerr.Is(err, seamerr.ErrInvalid) {
			t.Fatalf("maxEdge=%d 应返回 EINVALID,实际 %v", bad, err)
		}
	}
	if _, _, err := normalize(0, "webp"); !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("非法格式应返回 EINVALID,实际 %v", err)
	}
}

// 5. 整条截屏管线:选屏、裁剪、缩放、编码与返回的元数据。
func TestCapturePipeline(t *testing.T) {
	ctx := context.Background()
	fake := newFakePlatform()
	b := &backend{plat: fake.platform()}

	got, err := b.Capture(ctx, seamcomputer.Request{})
	if err != nil {
		t.Fatalf("默认截屏失败: %v", err)
	}
	// 零值请求即索引 0(这里是主屏);200×100 不超过默认上限,不缩放。
	if got.Monitor.Index != 0 || !got.Monitor.Primary {
		t.Fatalf("默认应截主屏,实际 %+v", got.Monitor)
	}
	if got.SourceWidth != 200 || got.SourceHeight != 100 || got.Scale != 1 {
		t.Fatalf("原图信息 = %d×%d scale %v", got.SourceWidth, got.SourceHeight, got.Scale)
	}
	if got.Image.Width != 200 || got.Image.Height != 100 || got.Image.MimeType != "image/png" || len(got.Image.Data) == 0 {
		t.Fatalf("返回图片 = %d×%d %s %d 字节", got.Image.Width, got.Image.Height, got.Image.MimeType, len(got.Image.Data))
	}
	if len(fake.grabbed) != 1 || fake.grabbed[0] != image.Rect(0, 0, 200, 100) {
		t.Fatalf("抓取矩形 = %v", fake.grabbed)
	}

	// 指定索引:抓副屏,坐标落在负坐标区。
	if _, err := b.Capture(ctx, seamcomputer.Request{Monitor: 1}); err != nil {
		t.Fatalf("截副屏失败: %v", err)
	}
	if last := fake.grabbed[len(fake.grabbed)-1]; last != image.Rect(-100, 0, 0, 100) {
		t.Fatalf("副屏抓取矩形 = %v", last)
	}
	if _, err := b.Capture(ctx, seamcomputer.Request{Monitor: 2}); !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("越界索引应返回 EINVALID,实际 %v", err)
	}

	// 鼠标在副屏:MonitorActive 选副屏;光标取不到时退回主屏。
	fake.cursor, fake.hasCur = 1, true
	if got, err = b.Capture(ctx, seamcomputer.Request{Monitor: seamcomputer.MonitorActive}); err != nil || got.Monitor.Index != 1 {
		t.Fatalf("鼠标所在显示器 = %d(err %v)", got.Monitor.Index, err)
	}
	fake.hasCur = false
	if got, err = b.Capture(ctx, seamcomputer.Request{Monitor: seamcomputer.MonitorActive}); err != nil || got.Monitor.Index != 0 {
		t.Fatalf("取不到光标应退回主屏 = %d(err %v)", got.Monitor.Index, err)
	}
}

// 6. 区域截图:矩形平移到虚拟桌面坐标;越界部分取交集,完全在外面拒绝。
func TestCaptureRegion(t *testing.T) {
	ctx := context.Background()
	fake := newFakePlatform()
	b := &backend{plat: fake.platform()}

	region := &seamcomputer.Region{X: 10, Y: 20, Width: 50, Height: 30}
	got, err := b.Capture(ctx, seamcomputer.Request{Monitor: 1, Region: region})
	if err != nil {
		t.Fatalf("区域截屏失败: %v", err)
	}
	if last := fake.grabbed[len(fake.grabbed)-1]; last != image.Rect(-90, 20, -40, 50) {
		t.Fatalf("区域抓取矩形 = %v", last)
	}
	if got.SourceWidth != 50 || got.SourceHeight != 30 || got.Image.Width != 50 || got.Image.Height != 30 {
		t.Fatalf("区域尺寸 = 原图 %d×%d,返回 %d×%d", got.SourceWidth, got.SourceHeight, got.Image.Width, got.Image.Height)
	}

	// 略微越界:取交集后仍然成功。
	over := &seamcomputer.Region{X: 190, Y: 0, Width: 50, Height: 20}
	if got, err = b.Capture(ctx, seamcomputer.Request{Region: over}); err != nil || got.SourceWidth != 10 {
		t.Fatalf("越界区域应裁到显示器边缘 = %d(err %v)", got.SourceWidth, err)
	}

	outside := &seamcomputer.Region{X: 500, Y: 500, Width: 10, Height: 10}
	if _, err := b.Capture(ctx, seamcomputer.Request{Region: outside}); !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("完全越界应返回 EINVALID,实际 %v", err)
	}
	empty := &seamcomputer.Region{X: 0, Y: 0, Width: 0, Height: 10}
	if _, err := b.Capture(ctx, seamcomputer.Request{Region: empty}); !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("空区域应返回 EINVALID,实际 %v", err)
	}
}

// 7. 缩放上限与格式透传:长边缩到 maxEdge,jpeg 返回 image/jpeg。
func TestCaptureScaleAndFormat(t *testing.T) {
	ctx := context.Background()
	fake := newFakePlatform()
	fake.mons = []seamcomputer.Monitor{{Index: 0, Primary: true, Bounds: image.Rect(0, 0, 2560, 1440), Scale: 1}}
	b := &backend{plat: fake.platform()}

	got, err := b.Capture(ctx, seamcomputer.Request{MaxEdge: 640, Format: "jpeg"})
	if err != nil {
		t.Fatalf("截屏失败: %v", err)
	}
	if got.Image.Width != 640 || got.Image.Height != 360 || got.Image.MimeType != "image/jpeg" {
		t.Fatalf("缩放后 = %d×%d %s", got.Image.Width, got.Image.Height, got.Image.MimeType)
	}
	if got.Scale != 0.25 {
		t.Fatalf("缩放比例 = %v,期望 0.25", got.Scale)
	}
	if _, err := b.Capture(ctx, seamcomputer.Request{MaxEdge: seamcomputer.MinMaxEdge - 1}); !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("过小的 maxEdge 应返回 EINVALID,实际 %v", err)
	}
}

// 8. 失败路径:取消、没有显示器、平台错误原样返回。
func TestCaptureFailures(t *testing.T) {
	fake := newFakePlatform()
	b := &backend{plat: fake.platform()}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.Capture(canceled, seamcomputer.Request{}); !seamerr.Is(err, seamerr.ErrCanceled) {
		t.Fatalf("已取消应返回 ECANCELED,实际 %v", err)
	}
	if len(fake.grabbed) != 0 {
		t.Fatalf("取消后不应触底抓屏")
	}

	fake.mons = nil
	if _, err := b.Capture(context.Background(), seamcomputer.Request{}); !seamerr.Is(err, seamerr.ErrUnimplemented) {
		t.Fatalf("没有显示器应返回 EUNIMPLEMENTED,实际 %v", err)
	}

	fake = newFakePlatform()
	fake.grabErr = errors.New("BitBlt 失败")
	b = &backend{plat: fake.platform()}
	if _, err := b.Capture(context.Background(), seamcomputer.Request{}); err == nil || err.Error() != "BitBlt 失败" {
		t.Fatalf("平台错误应原样返回,实际 %v", err)
	}

	if _, err := b.Monitors(canceled); !seamerr.Is(err, seamerr.ErrCanceled) {
		t.Fatalf("Monitors 取消应返回 ECANCELED,实际 %v", err)
	}
	mons, err := b.Monitors(context.Background())
	if err != nil || len(mons) != 2 || mons[1].Bounds.Min.X != -100 {
		t.Fatalf("Monitors = %+v(err %v)", mons, err)
	}
}

// 9. 插件把底座装进 seam:取消的调用不碰平台,所以三个平台的结果一致。
func TestPluginInstallsBase(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if _, err := app.Plugin(seamcomputer.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 seam/computer 失败: %v", err)
	}
	if _, err := app.Plugin(Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 computer-win32 失败: %v", err)
	}
	chain, err := contract.Service[*seamcomputer.Chain](app.Root(), "computer")
	if err != nil {
		t.Fatalf("取 computer 服务失败: %v", err)
	}
	screen, err := chain.Get()
	if err != nil {
		t.Fatalf("底座应已安装: %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := screen.Capture(canceled, seamcomputer.Request{}); !seamerr.Is(err, seamerr.ErrCanceled) {
		t.Fatalf("已取消应返回 ECANCELED,实际 %v", err)
	}
}
