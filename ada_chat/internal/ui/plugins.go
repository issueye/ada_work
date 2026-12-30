package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ada_chat/internal/plugins"
	"ada_chat/internal/ui/rkit"
)

// slotMount 把某个槽位的插件视图挂进 retained 布局:槽位成员
// 变化靠帧同步的成员信号 DynamicOn 重建(批 E 宿主槽位
// retained-only;PTY/computer_use 等整页插件同路)。
func (u *UI) slotMount(slot string) {
	ui.DynamicOn(func() string { return u.slotIDsSig().Get() + "\x00" + slot },
		func(string) {
			if u.Plugins != nil {
				u.Plugins.DrawRetained(slot)
			}
		})
}

func (u *UI) hasPluginSlot(slot string) bool {
	return u.Plugins != nil && u.Plugins.Has(slot)
}

// pluginPageOwner 返回占用 page.main 的插件(空串表示没人占)。
func (u *UI) pluginPageOwner() string {
	if u.Plugins == nil {
		return ""
	}
	owner := u.Plugins.PageOwner()
	// 查 owner 本人视图:owner 槽位被停用而别的插件还有 page.main
	// 时不能路由进空白整页(ReconcileSlotOwners 会清残留)。
	if owner == "" || !u.Plugins.SlotOwnerPresent(plugins.SlotPageMain, owner) {
		return ""
	}
	return owner
}

// pluginPageMount 挂插件整页:宿主返回栏 + page.main 槽位。
// 返回栏只属于宿主:插件忘了做退出入口时用户不会被困在一页里;
// 插件仍可自己 emitHost("page.close") 主动返回。
func (u *UI) pluginPageMount(owner string) {
	title, icon := u.pluginPageIdentity(owner)
	tk := u.frameTkSig()
	u.pageFrameMount(tk, func() {
		u.pageHeaderMount(tk, pageHeaderSpec{
			Icon:  icon,
			Title: title,
			Actions: func() {
				rkit.BackButton(tk, "返回对话", func() {
					u.Plugins.ClosePage()
					u.invalidateHost()
				})
			},
		})
		pageHeaderRule(tk)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
			u.slotMount(plugins.SlotPageMain)
		})
	})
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
			name = pluginDisplayName(p.ID, p.Name)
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

// ownedSlotMount 把指定插件的槽位视图挂进 retained 布局(独立
// 窗口用);成员变化靠成员信号重建,空态由调用方按信号显隐。
func (u *UI) ownedSlotMount(slot, owner string) {
	ui.DynamicOn(func() string { return u.slotIDsSig().Get() },
		func(string) {
			if u.Plugins != nil {
				u.Plugins.DrawOwnedRetained(slot, owner)
			}
		})
}

// ownedSlotPresent 报告指定插件在槽位里是否有视图(帧内判定空态)。
func (u *UI) ownedSlotPresent(slot, owner string) bool {
	return u.Plugins != nil && strings.Contains(u.Plugins.SlotViewIDs(slot), owner)
}
