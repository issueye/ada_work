package mygoui

import (
	"github.com/egoist/mygo/ui"
	mmd "github.com/egoist/mygo/ui/markdown"
)

// renderTSXMarkdown 把 TSX <Markdown text={...}/> 转成 MyGo 的 Markdown 视图：
// 支持标题、列表、引用、表格、链接、行内代码与围栏代码块，颜色继承窗口主题。
func renderTSXMarkdown(c *ui.Context, src string, fontSize float32) ui.Element {
	opts := &mmd.Options{}
	if fontSize > 0 {
		// 其余零值字段由 MyGo 按窗口主题的 DefaultTheme 补齐。
		opts.Theme = &mmd.Theme{FontSize: fontSize}
	}
	return mmd.View(c, src, opts)
}
