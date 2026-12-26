package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// pageFrame 是主区独立页面的统一卡片外框：主对话、记忆、插件列表、协作页
// 汇总以及 page.main 插件整页都共用同一套外边距、圆角、边框和容器底。
//
// 左边距随侧栏开合收放：侧栏展开时贴住侧栏，收起时补 8px；顶部不留边，
// 右、下各留 8px。这里是「一致」的唯一来源，新增主区整页不要再逐页复制
// 颜色与圆角路径。
func (u *UI) pageFrame(c *mui.Context, tk *theme.Tokens, children func()) {
	inset := float32(0)
	if !u.sidebarOpen {
		inset = spaceLG
	}
	// 卡片边界用次级边框:外部区域与对话卡已拉开明度,边框再深一档收口。
	edge := tk.BorderSecondary
	mui.Column(c).Grow(1).Basis(0).MinWidth(0).MinHeight(0).
		Margin(0, spaceLG, spaceLG, inset).Radius(tk.BorderRadiusLG).
		Background(tk.BgContainer).Border(1, edge).Clip().Children(children)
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
