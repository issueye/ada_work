package kit

import (
	"ada_chat/internal/lobe/overlay"
	mui "ada_chat/internal/mui"
	components "ada_chat/internal/onevra"
)

// menuItems 把宿主的菜单描述填入 Onevra Menu:图标/Danger/对勾/
// 禁用/快捷键提示全部透传,自绘菜单(PopoverMenus)按主题绘制。
func menuItems(m *components.Menu, items []overlay.MenuItem, chosen *string) {
	for _, it := range items {
		if it.Divider {
			m.Separator()
			continue
		}
		item := m.Item(it.Label).Disabled(it.Disabled)
		if it.Icon != nil {
			item.Icon(it.Icon)
		}
		if it.Danger {
			item.Danger()
		}
		if it.Checked {
			item.Checked(true)
		}
		if it.Hotkey != "" {
			item.Shortcut(it.Hotkey)
		} else if it.Extra != "" {
			item.Shortcut(it.Extra)
		}
		if item.Chosen() && !it.Disabled {
			*chosen = it.Key
		}
	}
}

// ContextMenu 使用 自绘 ContextMenu(PopoverMenus,方向键/Enter/Escape)
// 绘制右键菜单,返回本帧被选择项的 Key。
func ContextMenu(c *mui.Context, target mui.Element, p overlay.DropdownMenuProps) string {
	chosen := ""
	components.ContextMenu(c, target, func(m *components.Menu) {
		menuItems(m, p.Items, &chosen)
	})
	return chosen
}

// MenuButton 让 button 通过 自绘 MenuButton(PopoverMenus)展开菜单,返回本帧被选
// 中项的 Key。调用方不再需要自己维护 open 布尔值,打开状态归 Onevra 菜单所有。
func MenuButton(c *mui.Context, button mui.Element, items []overlay.MenuItem) string {
	chosen := ""
	components.MenuButton(c, button, func(m *components.Menu) {
		menuItems(m, items, &chosen)
	})
	return chosen
}
