package ui

// tabs.go 集中放置宿主页面级页签的 Onevra 适配。
//
// 设置页的「跟随系统 / 浅色 / 深色」是 Onevra TabsSegmented;能力抽屉、供应商详情
// 与名单/任务板属于页面分区,统一使用 Onevra TabsUnderline + 图标插槽。页签只负责
// 选择与外观,当前选中的内容仍由各页面自己的状态与布局决定。

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
)

// onevraPageTabs 创建带前置图标的一行 Onevra 页签,并把选中下标绑定到 selected。
// label 是页签列表的无障碍名称。
func onevraPageTabs(c *mui.Context, selected *int, label string, icons []*mui.SVG, labels []string) mui.TabsParts {
	tabs := components.TabsWithLeading(c, selected, components.TabsUnderline,
		func(c *mui.Context, i int, size float32) {
			if i >= 0 && i < len(icons) && icons[i] != nil {
				components.Icon(c, icons[i]).Size(size, size)
			}
		}, labels...)
	tabs.List.Label(label)
	return tabs
}
