//go:build windows

package computerwin32

import (
	"bytes"
	"context"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
)

// TestLiveCapture 是真实抓屏冒烟:默认跳过,设 ADA_TEST_SCREEN_LIVE=1 才跑。
//
// 它会读一次真实屏幕,结果依赖机器与当时的桌面内容,所以不进常规门禁;
// 用来确认 DPI 感知、BitBlt 与缩放在真机上都按预期工作。
func TestLiveCapture(t *testing.T) {
	if os.Getenv("ADA_TEST_SCREEN_LIVE") != "1" {
		t.Skip("设 ADA_TEST_SCREEN_LIVE=1 才跑真实抓屏冒烟")
	}
	ctx := context.Background()
	b := New()
	mons, err := b.Monitors(ctx)
	if err != nil || len(mons) == 0 {
		t.Fatalf("枚举显示器失败: %v(%d 块)", err, len(mons))
	}
	for _, m := range mons {
		t.Logf("显示器 %d: primary=%v bounds=%v scale=%.2f", m.Index, m.Primary, m.Bounds, m.Scale)
	}

	// 进程默认(不带 DPI 感知)看到的屏幕尺寸:与上面枚举到的物理像素对比,
	// 缩放比不为 1 的机器上两者应当不同,这正是抓屏前要切换线程 DPI 感知的原因。
	logicalW, _, _ := procGetSystemMetrics.Call(smCXScreen)
	logicalH, _, _ := procGetSystemMetrics.Call(smCYScreen)
	t.Logf("进程默认坐标下的主屏尺寸: %d×%d", int32(logicalW), int32(logicalH))

	cap, err := b.Capture(ctx, seamcomputer.Request{Monitor: 0, MaxEdge: 640})
	if err != nil {
		t.Fatalf("整屏截屏失败: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(cap.Image.Data))
	if err != nil {
		t.Fatalf("PNG 解码失败: %v", err)
	}
	if img.Bounds().Dx() != cap.Image.Width || img.Bounds().Dy() != cap.Image.Height {
		t.Fatalf("解码尺寸 %v 与返回的 %d×%d 不一致", img.Bounds(), cap.Image.Width, cap.Image.Height)
	}
	// 默认落在测试临时目录(跑完即删);设 ADA_TEST_SCREEN_OUT 可把图留下来人工检查。
	path := filepath.Join(t.TempDir(), "screen.png")
	if out := os.Getenv("ADA_TEST_SCREEN_OUT"); out != "" {
		path = out
	}
	if err := os.WriteFile(path, cap.Image.Data, 0o600); err != nil {
		t.Fatalf("写入截图失败: %v", err)
	}
	t.Logf("整屏: 原图 %d×%d → %d×%d(scale %.4f, %s, %d 字节),已写入 %s",
		cap.SourceWidth, cap.SourceHeight, cap.Image.Width, cap.Image.Height,
		cap.Scale, cap.Image.MimeType, len(cap.Image.Data), path)

	// 抽样统计颜色:正常桌面不会是单色。单色只记录不失败——锁屏或无桌面会话时
	// BitBlt 仍会成功但画面为空。
	distinct := map[color.RGBA]bool{}
	var sum, samples int
	for y := 0; y < img.Bounds().Dy(); y += 4 {
		for x := 0; x < img.Bounds().Dx(); x += 4 {
			r, g, b, _ := img.At(x, y).RGBA()
			c := color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 255}
			distinct[c] = true
			sum += int(c.R) + int(c.G) + int(c.B)
			samples++
		}
	}
	t.Logf("抽样 %d 个像素:不同颜色 %d 种,平均通道值 %.1f", samples, len(distinct), float64(sum)/float64(3*samples))
	if len(distinct) <= 1 {
		t.Logf("注意:截图是单色,可能是锁屏、无桌面会话,或屏幕本身就是纯色")
	}

	// 原生分辨率的小区域:不触发缩放,用来确认像素级坐标。
	cap, err = b.Capture(ctx, seamcomputer.Request{
		Monitor: 0, Region: &seamcomputer.Region{X: 0, Y: 0, Width: 64, Height: 64},
	})
	if err != nil {
		t.Fatalf("区域截屏失败: %v", err)
	}
	if cap.Image.Width != 64 || cap.Image.Height != 64 || cap.Scale != 1 {
		t.Fatalf("64×64 区域应原样返回,实际 %d×%d scale %v", cap.Image.Width, cap.Image.Height, cap.Scale)
	}
}
