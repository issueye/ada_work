package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/design"
)

// emptyStateProps 是一次空态的全部内容:图标、标题、说明和一个可选动作。
type emptyStateProps struct {
	Icon        *mui.SVG
	Title       string
	Description string
	Action      func()
}

// emptyState 是宿主自己的空态,替代 lobe-mygo display.Empty。
//
// 两个原因:
//   - display.Empty 的说明宽度按 13*0.55*34≈243px 估算,中文每字 1em,
//     二十字就会折行并把词拆开;这里给 360px,中文约 27 字一行;
//   - 说明色用 TextSecondary(浅色 5.41:1),不再用 3.45:1 的 TextTertiary。
//
// 标题 16/600、图标 32、动作按钮在说明下方 8。
func emptyState(c *mui.Context, p emptyStateProps) {
	tk := theme.TokensOf(c)
	mui.Column(c).Gap(design.SpaceSM).Padding(design.Space2XL, design.SpaceLG).
		AlignItems(mui.Center).FillWidth().Children(func() {
		if p.Icon != nil {
			mui.Icon(c, p.Icon).FontSize(32).TextColor(tk.TextQuaternary)
		}
		if p.Title != "" {
			mui.Text(c, p.Title).FontSize(design.FontTitle).FontWeight(600).TextColor(tk.Text).
				TextAlign(mui.Center).Margin(design.SpaceLG, 0, 0, 0)
		}
		if p.Description != "" {
			mui.Text(c, p.Description).FontSize(design.FontLabel).TextColor(tk.TextSecondary).
				TextAlign(mui.Center).MaxWidth(360)
		}
		if p.Action != nil {
			mui.Row(c).Margin(design.SpaceLG, 0, 0, 0).Children(p.Action)
		}
	})
}
