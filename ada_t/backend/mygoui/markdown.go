package mygoui

import (
	"github.com/egoist/mygo/ui"
	mmd "github.com/egoist/mygo/ui/markdown"
)

// renderMarkdown 把 TSX <Markdown text={...}/> 转成 mygo 的 Markdown 视图:
// 支持标题、列表、引用、表格、链接、行内代码与围栏代码块,颜色继承窗口主题。
// src 是绑定函数,文本变化时视图增量更新(retained)。
func renderMarkdown(src func() string, fontSize float32) ui.Element {
	opts := &mmd.Options{}
	if fontSize > 0 {
		// 其余零值字段由 mygo 按窗口主题的 DefaultTheme 补齐。
		opts.Theme = &mmd.Theme{FontSize: fontSize}
	}
	return mmd.View(src, opts).Element
}
