package ui

import (
	"ada_chat/internal/lobe/theme"
	mui "ada_chat/internal/mui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/plugins"
	"ada_chat/internal/ui/kit"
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

// pluginSettingsPane 是设置页的「插件」页签:插件自己决定内容(只读宿主能力)。
func (u *UI) pluginSettingsPane(c *mui.Context) {
	mui.Column(c).Gap(space10).Children(func() {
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
	u.pageFrame(c, tk, func() {
		// 返回栏只属于宿主:它不依赖插件是否记得画退出按钮。
		title, icon := u.pluginPageIdentity(owner)
		u.pageHeader(c, tk, pageHeaderSpec{
			Icon:  icon,
			Title: title,
			Actions: func() {
				if kit.BackButton(c, "返回对话").Clicked() {
					u.Plugins.ClosePage()
					c.Invalidate()
				}
			},
		})
		mui.Box(c).Height(1).Shrink(0).Background(tk.BorderSecondary)
		mui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
			u.pluginSlot(c, plugins.SlotPageMain)
		})
	})
	return true
}

// pluginPageIdentity 给整页插件一个友好页头:优先用 page.main 贡献声明的 title,
// 否则用插件清单 name,最后回落 id;图标与插件抽屉同一套语义图标。
func (u *UI) pluginPageIdentity(owner string) (string, *mui.SVG) {
	title, name := owner, owner
	if u.Plugins != nil {
		for _, p := range u.Plugins.Plugins() {
			if p.ID != owner {
				continue
			}
			if p.Name != "" {
				name = p.Name
			}
			title = name
			for _, s := range p.Slots {
				if s.Slot == plugins.SlotPageMain && s.Title != "" {
					title = s.Title
					break
				}
			}
			break
		}
	}
	return title, pluginGlyph(owner, name)
}
