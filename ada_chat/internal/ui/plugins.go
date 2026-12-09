package ui

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/issueye/ada_t/plugin"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/plugins"
)

// pluginSlot 把某个槽位的插件视图画进当前布局。
func (u *UI) pluginSlot(c *mui.Context, slot string) {
	if u.Plugins == nil {
		return
	}
	u.Plugins.Draw(c, slot)
}

func (u *UI) hasPluginSlot(slot string) bool {
	return u.Plugins != nil && u.Plugins.Has(slot)
}

// pluginSidebarSection 在侧栏会话列表后加一段「插件」内容。
func (u *UI) pluginSidebarSection(c *mui.Context) {
	if !u.hasPluginSlot(plugin.SlotSidebarItem) {
		return
	}
	mui.Row(c).Padding(10, 8, 2, 8).Gap(6).AlignItems(mui.Center).Children(func() {
		display.Text(c, "插件", display.TextProps{Type: display.TextSecondary, FontSize: 11, Strong: true})
	})
	u.pluginSlot(c, plugin.SlotSidebarItem)
}

// pluginSettingsPane 是设置页的「插件」页签:插件自己决定内容(只读宿主能力)。
func (u *UI) pluginSettingsPane(c *mui.Context) {
	mui.Column(c).Gap(10).Children(func() {
		display.Text(c, "插件通过 host.* 服务读取会话与设置;能力白名单由 plugin.json 决定。",
			display.TextProps{Type: display.TextSecondary, FontSize: 12})
		u.pluginSlot(c, plugin.SlotSettingsTab)
	})
}

// pluginPage 画占用 page.main 的那个插件的整页。返回 true 表示已接管主区。
//
// 宿主自己画一条顶部返回栏,而不是让插件负责:插件忘了做退出入口时,用户会被
// 困在一页里出不来。插件仍可以自己 emitHost("page.close") 主动返回。
func (u *UI) pluginPage(c *mui.Context) bool {
	if u.Plugins == nil {
		return false
	}
	owner := u.Plugins.PageOwner()
	if owner == "" || !u.hasPluginSlot(plugins.SlotPageMain) {
		return false
	}
	tk := theme.TokensOf(c)
	edge := tk.Border
	if tk.Dark {
		edge = tk.BorderSecondary
	}
	mui.Column(c).Grow(1).Basis(0).MinWidth(0).Margin(0, 8, 8, 8).
		Radius(tk.BorderRadiusLG).Background(tk.BgContainer).Border(1, edge).Clip().
		Children(func() {
			// 返回栏只属于宿主:它不依赖插件是否记得画退出按钮。
			mui.Row(c).Height(36).Shrink(0).Padding(0, 8).Gap(6).
				AlignItems(mui.Center).Children(func() {
				if action.Button(c, "← 返回对话", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.Plugins.ClosePage()
					c.Invalidate()
					return
				}
				display.Text(c, owner, display.TextProps{Type: display.TextSecondary, FontSize: 12})
			})
			mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
			mui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
				u.pluginSlot(c, plugins.SlotPageMain)
			})
		})
	return true
}

// pluginDrawer 画占用 drawer.right 的插件的抽屉。
//
// 与子代理抽屉同一形态:右侧滑出、不铺遮罩、不抢主对话输入。关闭入口由宿主
// 提供(标题栏 ×),插件也可以自己 emitHost("drawer.close")。
func (u *UI) pluginDrawer(c *mui.Context) {
	if u.Plugins == nil {
		return
	}
	owner := u.Plugins.DrawerOwner()
	if owner == "" || !u.hasPluginSlot(plugins.SlotDrawerRight) {
		return
	}
	tk := theme.TokensOf(c)
	mui.Overlay(c, func() {
		panel := mui.Box(c).Absolute().Top(TitleBarHeight).Right(0).Bottom(0).
			WidthPercent(50).MinWidth(440).MaxWidth(600).
			Background(tk.BgElevated).TextColor(tk.Text).FontSize(tk.FontSize)
		panel.OnClick(func() {}) // 吃掉面板空白处的点击,不让它落到主对话
		panel.Border(1, tk.BorderSecondary)
		panel.Shadow(-6, 0, 16, 0, mui.RGBA(0, 0, 0, 0.08))
		panel.Children(func() {
			mui.Row(c).Height(36).Shrink(0).Padding(0, 10).Gap(6).
				AlignItems(mui.Center).Children(func() {
				display.Text(c, owner, display.TextProps{Type: display.TextSecondary, FontSize: 12, Strong: true})
				mui.Row(c).Grow(1).Basis(0).Children(func() {})
				if action.Button(c, "×", action.ButtonProps{Size: theme.Small}).Clicked() {
					u.Plugins.CloseDrawer()
					c.Invalidate()
					return
				}
			})
			mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
			mui.Column(c).Grow(1).Basis(0).MinHeight(0).Padding(10).Children(func() {
				u.pluginSlot(c, plugins.SlotDrawerRight)
			})
		})
	})
}
