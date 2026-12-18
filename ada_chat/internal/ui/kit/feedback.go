package kit

// feedback.go 把宿主里仍在使用的 Lobe 提示与等待指示器换成 Onevra 组件。

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"
)

// Tooltip 使用 Onevra Tooltip(玻璃浮层 + 自动无障碍描述),并保留调用方旧的
// TooltipProps 参数以平滑迁移;当前宿主没有自定义延迟/位置选项。
func Tooltip(c *mui.Context, anchor mui.Element, text string, _ overlay.TooltipProps) mui.Element {
	return components.Tooltip(c, anchor, text)
}

// Spin 使用 Onevra Spinner 的辐射辐条样式。宿主只使用无内容的行内/独立
// 加载态,这里按旧 Size/CustomSize 缩放 Onevra 的直径。
func Spin(c *mui.Context, p feedback.SpinProps, _ func()) mui.Element {
	size := float32(16)
	switch p.Size {
	case theme.Small:
		size = 14
	case theme.Large:
		size = 32
	case theme.Middle:
		size = 20
	}
	if p.CustomSize > 0 {
		size = p.CustomSize
	}
	return components.Spinner(c, components.SpinnerSpokes).Size(size, size)
}
