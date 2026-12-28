package ui

import (
	"strings"

	mui "ada_chat/internal/mui"
	"github.com/issueye/ada_t/plugin"

	"ada_chat/internal/plugins"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/ui/rkit"
)

// pluginSlot 把某个槽位的插件视图挂进当前布局(retained 子树,
// 槽位成员变化靠 DynamicOn 键重建;批 E 宿主槽位 retained-only)。
func (u *UI) pluginSlot(c *mui.Context, slot string) {
	if u.Plugins == nil {
		return
	}
	ids := u.Plugins.SlotViewIDs(slot)
	el := mui.Custom(c, "slot:"+slot+":"+ids, func() {
		u.Plugins.DrawRetained(slot)
	})
	if slot == plugins.SlotPageMain || slot == plugins.SlotDrawerRight {
		el.Grow(1).Basis(0).MinHeight(0)
	}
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
	title, icon := u.pluginPageIdentity(owner)
	ids := u.Plugins.SlotViewIDs(plugins.SlotPageMain)
	mui.Custom(c, "plugin-page:"+owner+":"+ids, func() {
		tk := u.frameTkSig()
		u.pageFrameMount(tk, func() {
			// 返回栏只属于宿主:它不依赖插件是否记得画退出按钮。
			u.pageHeaderMount(tk, pageHeaderSpec{
				Icon:  icon,
				Title: title,
				Actions: func() {
					rkit.BackButton(tk, "返回对话", func() {
						u.Plugins.ClosePage()
						c.Invalidate()
					})
				},
			})
			pageHeaderRule(tk)
			ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				u.Plugins.DrawRetained(plugins.SlotPageMain)
			})
		})
	}).Grow(1).Basis(0).MinWidth(0).MinHeight(0)
	return true
}

// pluginPageIdentity 给整页插件一个友好页头:优先用 page.main 贡献声明的 title,
// 否则用插件清单 name,最后回落 id;图标与插件抽屉同一套语义图标。
func (u *UI) pluginPageIdentity(owner string) (string, *ui.SVG) {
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

// drawOwnedSlot 把指定插件的槽位视图挂进当前布局(独立窗口用)。
func (u *UI) drawOwnedSlot(c *mui.Context, slot, owner string) bool {
	if u.Plugins == nil {
		return false
	}
	ids := u.Plugins.SlotViewIDs(slot)
	drew := false
	el := mui.Custom(c, "slot-owned:"+slot+":"+owner+":"+ids, func() {
		drew = u.Plugins.DrawOwnedRetained(slot, owner)
	})
	if slot == plugins.SlotWindowMain {
		el.Grow(1).Basis(0).MinHeight(0).MinWidth(0)
	}
	// Custom 构建在对账期同步跑首挂;drew 在首帧后才定,空态文案
	// 下一帧纠正(插件装载本就异步,空态闪一帧可接受)。
	return drew || strings.Contains(ids, owner)
}
