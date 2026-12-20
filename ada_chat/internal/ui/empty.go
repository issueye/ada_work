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
// Onevra 风格:顶部是暖色淡底的圆角图标章,下面是更清晰的大标题与
// 行高舒展的说明,动作按钮(若有)紧跟其后。整套空态只用一个强调色。
func emptyState(c *mui.Context, p emptyStateProps) {
	tk := theme.TokensOf(c)
	mui.Column(c).Gap(design.SpaceSM).Padding(design.Space3XL, design.SpaceLG).
		AlignItems(mui.Center).FillWidth().Children(func() {
		if p.Icon != nil {
			mui.Row(c).Size(52, 52).Shrink(0).Radius(design.RadiusDialog).Center().
				Background(tk.PrimaryBg).Border(1, tk.PrimaryBorder).
				Shadow(0, design.SpaceSM, design.Space2XL, -4, tk.Primary.Alpha(0.12)).
				Children(func() {
					mui.Icon(c, p.Icon).FontSize(24).TextColor(tk.PrimaryText)
				})
		}
		if p.Title != "" {
			mui.Text(c, p.Title).FontSize(20).FontWeight(600).LineHeight(1.35).TextColor(tk.Text).
				TextAlign(mui.Center).Margin(design.Space10, 0, 0, 0)
		}
		if p.Description != "" {
			mui.Text(c, p.Description).FontSize(design.FontLabel).LineHeight(1.6).TextColor(tk.TextSecondary).
				TextAlign(mui.Center).MaxWidth(380)
		}
		if p.Action != nil {
			mui.Row(c).Margin(design.SpaceXL, 0, 0, 0).Children(p.Action)
		}
	})
}
