package computerwin32

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"strings"

	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// jpegQuality 兼顾体积与文字边缘:UI 截图在 85 以下开始出现可见的振铃。
const jpegQuality = 85

// normalize 把请求里的长边上限与图片格式补成合法值。
func normalize(maxEdge int, format string) (int, string, error) {
	if maxEdge == 0 {
		maxEdge = seamcomputer.DefaultMaxEdge
	}
	if maxEdge < seamcomputer.MinMaxEdge || maxEdge > seamcomputer.MaxMaxEdge {
		return 0, "", seamcomputer.Invalid(fmt.Sprintf("maxEdge 必须在 %d~%d 之间,得到 %d",
			seamcomputer.MinMaxEdge, seamcomputer.MaxMaxEdge, maxEdge))
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", seamcomputer.FormatPNG:
		return maxEdge, seamcomputer.FormatPNG, nil
	case seamcomputer.FormatJPEG:
		return maxEdge, seamcomputer.FormatJPEG, nil
	}
	return 0, "", seamcomputer.Invalid("format 只支持 png 或 jpeg,得到 " + format)
}

// fmtIndexRange 生成索引越界的错误文案。
func fmtIndexRange(want, total int) string {
	return fmt.Sprintf("显示器索引 %d 超出范围(共 %d 块显示器)", want, total)
}

// fitSize 返回长边不超过 maxEdge 的等比尺寸;原图不长于上限时原样返回,不放大。
func fitSize(w, h, maxEdge int) (int, int) {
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
	// 四舍五入而不是截断:截断会让 16:9 这类比例在缩小后差一行。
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

// downscaleToFit 等比缩小到长边不超过 maxEdge;不需要缩小时返回原图本身。
func downscaleToFit(src *image.RGBA, maxEdge int) *image.RGBA {
	w, h := fitSize(src.Bounds().Dx(), src.Bounds().Dy(), maxEdge)
	if w == src.Bounds().Dx() && h == src.Bounds().Dy() {
		return src
	}
	return downscale(src, w, h)
}

// downscale 用盒滤波把 src 缩到 dstW×dstH:每个目标像素取对应源矩形的平均色。
//
// 源矩形的边界按「向上取整」划分:相邻块共享边界,既不重叠也不留缝,
// 非整数比例下也不会整行整列地丢像素。这里只做缩小,调用方先经 fitSize。
func downscale(src *image.RGBA, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))

	xEdge := make([]int, dstW+1)
	for x := 0; x <= dstW; x++ {
		xEdge[x] = ceilDiv(x*sw, dstW)
	}
	yEdge := make([]int, dstH+1)
	for y := 0; y <= dstH; y++ {
		yEdge[y] = ceilDiv(y*sh, dstH)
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

// ceilDiv 是整数的向上取整除法;a、b 均为非负。
func ceilDiv(a, b int) int {
	return (a + b - 1) / b
}

// encodeImage 按格式编码;format 必须已经过 normalize。
func encodeImage(img *image.RGBA, format string) ([]byte, string, error) {
	var buf bytes.Buffer
	var err error
	mimeType := "image/png"
	switch format {
	case seamcomputer.FormatJPEG:
		mimeType = "image/jpeg"
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQuality})
	default:
		err = png.Encode(&buf, img)
	}
	if err != nil {
		return nil, "", seamerr.Wrap(seamerr.ErrInternal, ProviderName, "图片编码失败", err)
	}
	return buf.Bytes(), mimeType, nil
}
