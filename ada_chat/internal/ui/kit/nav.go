package kit

// nav.go 收拢跨页面复用的返回导航控件，让设置页、抽屉和其它整页使用同一种
// Onevra 暖色语言，而不是有的页面画成裸文字、有的页面画成普通描边按钮。

import (
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/Cyenoch/mygoicons/lucide"

	"ada_chat/internal/design"
)

// BackButton 创建 28 DIP 高的主色淡底导航胶囊：矢量返回箭头着主色，文案使用
// 高对比正文色，淡底与描边随主色调变化；悬停加深底色与描边，按下时箭头转深。
// label 同时是可见文案和无障碍名称；点击结果仍由调用方通过 Clicked() 读取。
func BackButton(c *mui.Context, label string) mui.Element {
	if label == "" {
		label = "返回对话"
	}
	tk := theme.TokensOf(c)
	iconColor := tk.PrimaryText
	bg, border := tk.PrimaryBg, tk.PrimaryBorder
	b := mui.ButtonBase(c).Label(label).Row().AlignItems(mui.Center).
		Height(28).PaddingX(design.Space10).Gap(design.SpaceMD).
		Radius(tk.BorderRadius).Cursor(mui.CursorPointer)
	if b.Hovered() {
		bg, border = tk.PrimaryBgHover, tk.PrimaryBorderHover
	}
	if b.Pressed() {
		bg, border, iconColor = tk.PrimaryBgHover, tk.PrimaryBorderHover, tk.PrimaryTextActive
	}
	b.Background(bg).Border(1, border)
	b.Children(func() {
		mui.Icon(c, lucide.ArrowLeft()).FontSize(14).TextColor(iconColor).Shrink(0)
		mui.Text(c, label).FontSize(design.FontLabel).FontWeight(600).TextColor(tk.Text).SingleLine()
	})
	return b
}
