package kit

// text.go 将宿主的 display.Text 文本原语适配到 Onevra Text。

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	ltheme "github.com/lobehub/lobe-mygo/pkg/theme"
	"github.com/oneo-me/onevra/source/components"
)

// Text 创建 Onevra 文本并映射宿主的语义类型/字号/强调样式。颜色取当前帧
// Onevra 令牌;Onevra Text 没有 Shiny 流光动画,该特例继续交由旧实现,
// 用于「生成中/正在重试」的状态文字。
func Text(c *mui.Context, value string, p display.TextProps) mui.Element {
	if p.Shiny {
		return display.Text(c, value, p)
	}
	tk := ltheme.TokensOf(c)
	tc := components.Text(c, value)
	e := tc.Element
	color := tk.Text
	switch p.Type {
	case display.TextSecondary:
		color = tk.TextDescription
	case display.TextSuccess:
		color = tk.Success
	case display.TextWarning:
		color = tk.Warning
	case display.TextDanger:
		color = tk.Error
	case display.TextInfo:
		color = tk.InfoText
	}
	e.TextColor(color)
	if p.FontSize > 0 {
		e.FontSize(p.FontSize)
	}
	if p.Strong {
		e.FontWeight(600)
	}
	if p.Italic {
		e.Italic()
	}
	if p.Underline {
		e.Underline()
	}
	if p.Delete {
		e.Strikethrough()
	}
	if p.Code {
		e.Font("monospace")
	}
	if p.Disabled {
		e.TextColor(tk.TextDisabled).Cursor(mui.CursorNotAllowed)
	}
	switch {
	case p.Rows == 1:
		e.SingleLine()
	case p.Rows > 1:
		e.MaxLines(p.Rows)
	}
	return e
}
