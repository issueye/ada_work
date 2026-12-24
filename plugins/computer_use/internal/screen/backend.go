// 本文件是 screen 的本地实现:用 Win32 GDI 截取本机屏幕,只做抓屏+缩放+编码,
// 不做任何判定(授权在宿主审批链)。图片字节经 host.computer.* 返回宿主。
//
// 抓屏部分参考了 Kutius/koma(MIT)的 GDI 实现,见 docs/third-party-licenses.md。
package screen

import (
	"context"
	"image"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// ProviderName 是错误归因名(历史插件 id,保留便于日志对照)。
const ProviderName = "computer-win32"

// platform 是平台相关入口:Windows 接 Win32,其它平台接「未实现」桩。
//
// 做成函数指针是为了让选屏、裁剪、缩放、编码这条纯 Go 逻辑能在所有平台上
// 用合成画面验证,不必真的去抓屏幕。
type platform struct {
	// monitors 枚举显示器(物理像素)。
	monitors func() ([]Monitor, error)
	// cursorMonitor 返回鼠标所在显示器的索引;取不到光标时返回 false。
	cursorMonitor func(mons []Monitor) (int, bool)
	// grab 抓取虚拟桌面上的一个矩形(物理像素)。
	grab func(rect image.Rectangle) (*image.RGBA, error)
}

// backend 是 Screen 的本地实现。
type backend struct {
	plat platform
}

// New 构造本地截屏实现。
func New() Screen {
	return &backend{plat: nativePlatform()}
}

// Monitors 列出当前连接的显示器。
func (b *backend) Monitors(ctx context.Context) ([]Monitor, error) {
	if err := ctx.Err(); err != nil {
		return nil, seamerr.Wrap(seamerr.ErrCanceled, ProviderName, "枚举显示器前已取消", err)
	}
	mons, err := b.plat.monitors()
	if err != nil {
		return nil, err
	}
	return mons, nil
}

// Capture 截取一块显示器或其中的区域,返回缩小并编码后的图片。
func (b *backend) Capture(ctx context.Context, req Request) (Capture, error) {
	if err := ctx.Err(); err != nil {
		return Capture{}, seamerr.Wrap(seamerr.ErrCanceled, ProviderName, "截屏前已取消", err)
	}
	maxEdge, format, err := normalize(req.MaxEdge, req.Format)
	if err != nil {
		return Capture{}, err
	}
	mons, err := b.plat.monitors()
	if err != nil {
		return Capture{}, err
	}
	if len(mons) == 0 {
		return Capture{}, seamerr.Unimplemented(ProviderName, "没有可截取的显示器")
	}
	idx, err := b.selectMonitor(mons, req.Monitor)
	if err != nil {
		return Capture{}, err
	}
	mon := mons[idx]

	rect := mon.Bounds
	if req.Region != nil {
		if req.Region.Width < 1 || req.Region.Height < 1 {
			return Capture{}, Invalid("截取区域的宽高必须大于 0")
		}
		// 区域可以略超出显示器:取交集,模型按返回的原图尺寸对齐即可。
		rect = req.Region.Rect(mon).Intersect(mon.Bounds)
		if rect.Empty() {
			return Capture{}, Invalid("截取区域不在所选显示器范围内")
		}
	}
	src, err := b.plat.grab(rect)
	if err != nil {
		return Capture{}, err
	}
	out := downscaleToFit(src, maxEdge)
	data, mimeType, err := encodeImage(out, format)
	if err != nil {
		return Capture{}, err
	}
	return Capture{
		Monitor:      mon,
		SourceWidth:  rect.Dx(),
		SourceHeight: rect.Dy(),
		Scale:        float64(out.Bounds().Dx()) / float64(rect.Dx()),
		Image: Image{
			MimeType: mimeType, Data: data,
			Width: out.Bounds().Dx(), Height: out.Bounds().Dy(),
		},
	}, nil
}

// selectMonitor 解析显示器索引:非负必须是合法索引;负数表示鼠标所在,
// 取不到光标时退回主屏,再退回第一块。
func (b *backend) selectMonitor(mons []Monitor, want int) (int, error) {
	if want >= 0 {
		if want >= len(mons) {
			return 0, Invalid(fmtIndexRange(want, len(mons)))
		}
		return want, nil
	}
	if idx, ok := b.plat.cursorMonitor(mons); ok && idx >= 0 && idx < len(mons) {
		return idx, nil
	}
	for i := range mons {
		if mons[i].Primary {
			return i, nil
		}
	}
	return 0, nil
}
