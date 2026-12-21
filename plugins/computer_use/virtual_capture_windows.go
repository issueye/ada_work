//go:build windows

package computeruse

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"strconv"
	"strings"
	"time"
	"unsafe"

	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
)

type vBitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type vBitmapInfo struct {
	BmiHeader vBitmapInfoHeader
	BmiColors [1]uint32
}

// selectMonitor 解析 monitor 参数；虚拟桌面没有真实光标，"active" 取虚拟指针
// 所在显示器，虚拟指针未设置或在屏幕外时退回主屏。
func (v *virtualDesktop) selectMonitor(mons []seamcomputer.Monitor, raw json.RawMessage) (seamcomputer.Monitor, error) {
	if len(mons) == 0 {
		return seamcomputer.Monitor{}, fmt.Errorf("没有可用显示器")
	}
	which := "active"
	if len(raw) > 0 && string(raw) != "null" {
		var idx int
		if json.Unmarshal(raw, &idx) == nil {
			for _, m := range mons {
				if m.Index == idx {
					return m, nil
				}
			}
			return seamcomputer.Monitor{}, fmt.Errorf("显示器索引 %d 超出范围（共 %d 块）", idx, len(mons))
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return seamcomputer.Monitor{}, fmt.Errorf("monitor 只能是 active、primary 或索引")
		}
		if strings.TrimSpace(s) != "" {
			which = strings.ToLower(strings.TrimSpace(s))
		}
	}
	switch which {
	case "active":
		if v.pointerSet {
			pt := image.Pt(v.pointerX, v.pointerY)
			for _, m := range mons {
				if pt.In(m.Bounds) {
					return m, nil
				}
			}
		}
		for _, m := range mons {
			if m.Primary {
				return m, nil
			}
		}
		return mons[0], nil
	case "primary":
		for _, m := range mons {
			if m.Primary {
				return m, nil
			}
		}
		return seamcomputer.Monitor{}, fmt.Errorf("没有主显示器")
	default:
		idx, err := strconv.Atoi(which)
		if err != nil {
			return seamcomputer.Monitor{}, fmt.Errorf("monitor 只能是 active、primary 或索引")
		}
		for _, m := range mons {
			if m.Index == idx {
				return m, nil
			}
		}
		return seamcomputer.Monitor{}, fmt.Errorf("显示器索引 %d 超出范围（共 %d 块）", idx, len(mons))
	}
}

// vCompositeWindow 用 PrintWindow(PW_RENDERFULLCONTENT) 把单个顶层窗口画到
// dst 的 target 区域。非活动 Desktop 不会被 DWM 投到物理屏幕，但窗口自己的
// WM_PRINT 渲染可用；不支持该消息的 DirectComposition 窗口可能返回空白或失败。
func vCompositeWindow(dst *image.RGBA, target image.Rectangle, w vWindow) bool {
	clip := w.Rect.Intersect(target)
	ww, wh := w.Rect.Dx(), w.Rect.Dy()
	if clip.Empty() || ww <= 0 || wh <= 0 {
		return false
	}
	hdc, _, _ := vCreateCompatibleDC.Call(0)
	if hdc == 0 {
		return false
	}
	defer vDeleteDC.Call(hdc)
	bi := vBitmapInfo{BmiHeader: vBitmapInfoHeader{
		BiSize: uint32(unsafe.Sizeof(vBitmapInfoHeader{})), BiWidth: int32(ww), BiHeight: -int32(wh),
		BiPlanes: 1, BiBitCount: 32,
	}}
	var bits uintptr
	hbm, _, _ := vCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbm == 0 || bits == 0 {
		return false
	}
	defer vDeleteObject.Call(hbm)
	old, _, _ := vSelectObject.Call(hdc, hbm)
	// PrintWindow 在窗口刚创建/外壳还没完成首绘时可能返回成功但整幅为全零。
	// 全零缓冲视为这一帧未就绪，短暂让步后重试；仍全零则放弃该窗口，不把黑块盖到画布上。
	src := make([]byte, ww*wh*4)
	ready := false
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			vSelectObject.Call(hdc, hbm)
		}
		r, _, _ := vPrintWindow.Call(w.HWND, hdc, vPrintWindowRenderFullContent)
		if r == 0 {
			r, _, _ = vPrintWindow.Call(w.HWND, hdc, 0)
		}
		// 先换回旧 GDI 对象让 DIB 完成写入，再读取像素；位图仍被 SelectObject
		// 选中时直接读 DIB 内存可能拿到尚未刷新的全零/半成品缓冲。
		vSelectObject.Call(hdc, old)
		if r != 0 {
			vRtlMoveMemory.Call(uintptr(unsafe.Pointer(&src[0])), bits, uintptr(len(src)))
			allZero := true
			for i := 0; i < len(src); i += 4 {
				if src[i] != 0 || src[i+1] != 0 || src[i+2] != 0 {
					allZero = false
					break
				}
			}
			if !allZero {
				ready = true
				break
			}
		}
		if attempt < 2 {
			time.Sleep(40 * time.Millisecond)
		}
	}
	if !ready {
		return false
	}
	// src 已是 Go 内存里的 BGRA DIB 副本；逐像素换序合成，不再触碰系统分配的 bits。
	dx0 := clip.Min.X - target.Min.X
	dy0 := clip.Min.Y - target.Min.Y
	sx0 := clip.Min.X - w.Rect.Min.X
	sy0 := clip.Min.Y - w.Rect.Min.Y
	for row := 0; row < clip.Dy(); row++ {
		sp := ((sy0+row)*ww + sx0) * 4
		dp := dst.PixOffset(dx0, dy0+row)
		for col := 0; col < clip.Dx(); col++ {
			dst.Pix[dp+col*4+0] = src[sp+col*4+2] // R ← DIB B
			dst.Pix[dp+col*4+1] = src[sp+col*4+1] // G
			dst.Pix[dp+col*4+2] = src[sp+col*4+0] // B ← DIB R
			dst.Pix[dp+col*4+3] = 255
		}
	}
	return true
}

func (v *virtualDesktop) screenshot(params json.RawMessage) (json.RawMessage, error) {
	return v.screenshotWithCompression(params, png.DefaultCompression)
}

// preview 是操作界面轮询专用的预览入口：成功帧计入 previewFrames 供诊断/测试；
// PNG 用 BestSpeed 压缩换更低编码延迟（界面预览 5Hz 时比最小体积更重要）。
func (v *virtualDesktop) preview(params json.RawMessage) (json.RawMessage, error) {
	out, err := v.screenshotWithCompression(params, png.BestSpeed)
	if err == nil {
		v.previewFrames.Add(1)
	}
	return out, err
}

func (v *virtualDesktop) screenshotWithCompression(params json.RawMessage, pngLevel png.CompressionLevel) (json.RawMessage, error) {
	var in struct {
		Monitor json.RawMessage      `json:"monitor"`
		Region  *seamcomputer.Region `json:"region"`
		MaxEdge int                  `json:"maxEdge"`
		Format  string               `json:"format"`
	}
	if len(params) > 0 && string(params) != "null" {
		if err := json.Unmarshal(params, &in); err != nil {
			return nil, fmt.Errorf("screenshot 参数非法: %w", err)
		}
	}
	maxEdge := in.MaxEdge
	if maxEdge == 0 {
		maxEdge = seamcomputer.DefaultMaxEdge
	}
	if maxEdge < seamcomputer.MinMaxEdge || maxEdge > seamcomputer.MaxMaxEdge {
		return nil, fmt.Errorf("maxEdge 必须在 %d~%d 之间，得到 %d", seamcomputer.MinMaxEdge, seamcomputer.MaxMaxEdge, maxEdge)
	}
	format := strings.ToLower(strings.TrimSpace(in.Format))
	if format == "" {
		format = seamcomputer.FormatPNG
	}
	if format != seamcomputer.FormatPNG && format != seamcomputer.FormatJPEG {
		return nil, fmt.Errorf("format 只支持 png 或 jpeg，得到 %q", in.Format)
	}
	mons, err := v.screen.Monitors(context.Background())
	if err != nil {
		return nil, err
	}
	v.opMu.Lock()
	defer v.opMu.Unlock()
	mon, err := v.selectMonitor(mons, in.Monitor)
	if err != nil {
		return nil, err
	}
	target := mon.Bounds
	if in.Region != nil {
		if in.Region.Width <= 0 || in.Region.Height <= 0 {
			return nil, fmt.Errorf("region 宽高必须为正")
		}
		target = in.Region.Rect(mon).Intersect(mon.Bounds)
		if target.Empty() {
			return nil, fmt.Errorf("region 完全在所选的显示器之外")
		}
	}
	if v.desk == 0 {
		return nil, fmt.Errorf("虚拟桌面尚未创建，请先调用 computer_app_launch 在私有桌面启动应用")
	}
	var canvas *image.RGBA
	captured := 0
	err = vWithPhysicalPixels(func() error {
		wins := v.appWindowsLocked()
		if len(wins) == 0 {
			return fmt.Errorf("虚拟桌面当前没有可见应用窗口")
		}
		canvas = image.NewRGBA(image.Rect(0, 0, target.Dx(), target.Dy()))
		bg := [4]byte{28, 31, 36, 255}
		for i := 0; i < len(canvas.Pix); i += 4 {
			copy(canvas.Pix[i:i+4], bg[:])
		}
		// 窗口清单是上层在前；合成要从底层开始画，所以逆序。
		for i := len(wins) - 1; i >= 0; i-- {
			if vCompositeWindow(canvas, target, wins[i]) {
				captured++
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	img := vDownscaleToFit(canvas, maxEdge)
	encoded, mimeType, err := vEncodeImage(img, format, pngLevel)
	if err != nil {
		return nil, err
	}
	scale := float64(img.Bounds().Dx()) / float64(target.Dx())
	return json.Marshal(ScreenshotResult{
		Monitor: displayInfo(mon), SourceWidth: target.Dx(), SourceHeight: target.Dy(), Scale: scale,
		ImageWidth: img.Bounds().Dx(), ImageHeight: img.Bounds().Dy(), MimeType: mimeType,
		ImageBase64: base64.StdEncoding.EncodeToString(encoded), Backend: "virtual", CapturedWindows: captured,
	})
}

// vFitSize 返回长边不超过 maxEdge 的等比尺寸，不放大。
func vFitSize(w, h, maxEdge int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	long := w
	if h > long {
		long = h
	}
	if long <= maxEdge {
		return w, h
	}
	nw := (w*maxEdge + long/2) / long
	nh := (h*maxEdge + long/2) / long
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	return nw, nh
}

func vDownscaleToFit(src *image.RGBA, maxEdge int) *image.RGBA {
	w, h := vFitSize(src.Bounds().Dx(), src.Bounds().Dy(), maxEdge)
	if w == src.Bounds().Dx() && h == src.Bounds().Dy() {
		return src
	}
	return vDownscale(src, w, h)
}

// vDownscale 用盒滤波求每个目标像素覆盖的源矩形平均色；仅用于缩小。
func vDownscale(src *image.RGBA, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	xEdge := make([]int, dstW+1)
	for x := 0; x <= dstW; x++ {
		xEdge[x] = (x*sw + dstW - 1) / dstW
	}
	yEdge := make([]int, dstH+1)
	for y := 0; y <= dstH; y++ {
		yEdge[y] = (y*sh + dstH - 1) / dstH
	}
	sumR := make([]uint64, dstW)
	sumG := make([]uint64, dstW)
	sumB := make([]uint64, dstW)
	for dy := 0; dy < dstH; dy++ {
		for i := range sumR {
			sumR[i], sumG[i], sumB[i] = 0, 0, 0
		}
		for sy := yEdge[dy]; sy < yEdge[dy+1]; sy++ {
			row := src.PixOffset(sb.Min.X, sb.Min.Y+sy)
			for dx := 0; dx < dstW; dx++ {
				for sx := xEdge[dx]; sx < xEdge[dx+1]; sx++ {
					p := row + sx*4
					sumR[dx] += uint64(src.Pix[p])
					sumG[dx] += uint64(src.Pix[p+1])
					sumB[dx] += uint64(src.Pix[p+2])
				}
			}
		}
		out := dst.PixOffset(0, dy)
		for dx := 0; dx < dstW; dx++ {
			count := uint64(xEdge[dx+1]-xEdge[dx]) * uint64(yEdge[dy+1]-yEdge[dy])
			p := out + dx*4
			dst.Pix[p] = uint8((sumR[dx] + count/2) / count)
			dst.Pix[p+1] = uint8((sumG[dx] + count/2) / count)
			dst.Pix[p+2] = uint8((sumB[dx] + count/2) / count)
			dst.Pix[p+3] = 255
		}
	}
	return dst
}

func vEncodeImage(img *image.RGBA, format string, pngLevel png.CompressionLevel) ([]byte, string, error) {
	var buf bytes.Buffer
	var err error
	mimeType := "image/png"
	if format == seamcomputer.FormatJPEG {
		mimeType = "image/jpeg"
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	} else {
		enc := png.Encoder{CompressionLevel: pngLevel}
		err = enc.Encode(&buf, img)
	}
	if err != nil {
		return nil, "", fmt.Errorf("虚拟桌面截图编码失败: %w", err)
	}
	return buf.Bytes(), mimeType, nil
}
