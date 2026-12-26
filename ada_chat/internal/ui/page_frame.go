package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// pageFrame 是主区独立页面的统一外框：主对话、记忆、插件列表、协作页
// 汇总以及 page.main 插件整页共用。去 AI 味口径:主区全幅铺开,不再套
// 圆角卡片外框;与侧栏之间只留一条发丝线,分层靠底色与分隔线。
func (u *UI) pageFrame(c *mui.Context, tk *theme.Tokens, children func()) {
	frame := mui.Column(c).Grow(1).Basis(0).MinWidth(0).MinHeight(0).
		Background(tk.BgContainer).Clip()
	if u.sidebarOpen {
		frame.BorderWidth(0, 0, 0, 1).BorderColor(tk.Border)
	}
	frame.Children(children)
}

// pageHeaderSpec 是主区独立页面页头的统一内容：左边是标题（可带图标、统计
// 信息和说明按钮），右边是动作按钮。所有页头共用固定高度，和主对话标题栏
// 对齐，切换页面时不会因为标题或按钮数量不同而跳动。
type pageHeaderSpec struct {
	Icon    *mui.SVG
	Title   string
	Meta    string
	Hint    string
	Actions func()
}

// pageHeader 画出和主对话标题栏同高的页头；标题在左，动作按钮在右。
func (u *UI) pageHeader(c *mui.Context, tk *theme.Tokens, h pageHeaderSpec) {
	mui.Row(c).Height(chatHeaderHeight).Shrink(0).Padding(spaceLG, space2XL).Gap(spaceLG).
		AlignItems(mui.Center).Children(func() {
		if h.Icon != nil {
			mui.Icon(c, h.Icon).FontSize(16).TextColor(tk.TextSecondary)
		}
		mui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(spaceLG).AlignItems(mui.Center).Children(func() {
			mui.Text(c, h.Title).FontSize(15).FontWeight(600).TextColor(tk.Text).SingleLine()
			if h.Meta != "" {
				mui.Text(c, h.Meta).FontSize(fontCaption).TextColor(tk.TextTertiary).SingleLine()
			}
			if h.Hint != "" {
				hintTip(c, tk, h.Hint)
			}
		})
		if h.Actions != nil {
			mui.Row(c).Gap(spaceSM).AlignItems(mui.Center).Children(h.Actions)
		}
	})
}
