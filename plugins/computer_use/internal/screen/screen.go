// Package screen 是 computer_use 独立进程自有的屏幕契约与抓屏实现:
// 显示器、截屏请求/结果与 Win32 GDI 抓屏。原 seam/computer + computer-win32
// 插件三件套已移除(无工具消费者),真实通道只剩本进程,故契约与实现一并收进这里,
// 不再经插件装配。截屏授权(原 computer-guard 的 session/always/never 判定顺序)
// 由宿主审批链在 host.computer.* 调用点承担,本包不做判定。
package screen

import (
	"context"
	"image"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// 错误码(seam-api §1.2 的词汇)。
const (
	CodeDenied  seamerr.Code = "EDENIED"
	CodeInvalid seamerr.Code = "EINVALID"
)

// 默认值与上限。
//
// DefaultMaxEdge 取 1568:主流视觉模型在长边超过约 1568 像素后会自行缩小,
// 再大的图只会增加传输体积,不会让模型看得更清楚。
const (
	DefaultMaxEdge = 1568
	MinMaxEdge     = 320
	MaxMaxEdge     = 4096

	FormatPNG  = "png"
	FormatJPEG = "jpeg"
)

// Monitor 是一块显示器。
//
// Bounds 是物理像素、虚拟桌面坐标:原点在主屏左上角,副屏可能落在负坐标区。
// Scale 是系统缩放(DPI / 96);Scale 不为 1 时,逻辑坐标 = 物理坐标 / Scale。
type Monitor struct {
	Index   int
	Primary bool
	Bounds  image.Rectangle
	Scale   float64
}

// Width 返回显示器的物理像素宽度。
func (m Monitor) Width() int { return m.Bounds.Dx() }

// Height 返回显示器的物理像素高度。
func (m Monitor) Height() int { return m.Bounds.Dy() }

// Region 是显示器内的一个矩形:相对该显示器左上角的物理像素。
type Region struct {
	X, Y, Width, Height int
}

// Rect 把区域平移到虚拟桌面坐标。
func (r Region) Rect(m Monitor) image.Rectangle {
	return image.Rect(m.Bounds.Min.X+r.X, m.Bounds.Min.Y+r.Y, m.Bounds.Min.X+r.X+r.Width, m.Bounds.Min.Y+r.Y+r.Height)
}

// MonitorActive 是 Request.Monitor 的特殊值:鼠标所在的显示器,取不到光标时退回主屏。
// 零值 0 就是索引 0,不含「省略」的意思。
const MonitorActive = -1

// Request 是一次截屏请求。
type Request struct {
	// Monitor 是显示器索引(Monitor.Index,见 Monitors),或 MonitorActive。
	Monitor int
	// Region 为 nil 时截整块显示器。
	Region *Region
	// MaxEdge 是返回图片长边的上限,原图更长时等比缩小;0 表示 DefaultMaxEdge。
	MaxEdge int
	// Format 是 png 或 jpeg;空值表示 png。
	Format string
}

// Image 是编码后的图片。
//
// Data 是完整的文件字节(png/jpeg),不是 base64;它只在 Go 侧流转,
// 需要跨边界的调用方自己决定编码方式。
type Image struct {
	MimeType string
	Data     []byte
	Width    int
	Height   int
}

// Capture 是一次截屏的结果。
type Capture struct {
	Monitor Monitor
	Image   Image
	// SourceWidth / SourceHeight 是截取区域在屏幕上的原始像素尺寸;
	// Scale 是返回图片相对原图的缩放比例(Image.Width / SourceWidth)。
	SourceWidth  int
	SourceHeight int
	Scale        float64
}

// Screen 是「看屏幕」的契约。
//
// 后续的鼠标/键盘/窗口能力以可选扩展接口追加(同 seam/agent.ImageRunner 的做法),
// 不改本接口。
type Screen interface {
	// Monitors 列出当前连接的显示器,索引即 Monitor.Index。
	Monitors(ctx context.Context) ([]Monitor, error)
	// Capture 截取一块显示器或其中的区域,返回缩小并编码后的图片。
	Capture(ctx context.Context, req Request) (Capture, error)
}

// Invalid 构造 EINVALID。
func Invalid(message string) error {
	return &seamerr.Error{Code: CodeInvalid, Provider: "computer", Message: message}
}
