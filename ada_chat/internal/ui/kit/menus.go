package kit

import (
	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/oneo-me/onevra/source/components"
)

// menuItems 把宿主的菜单描述填入 Onevra Menu。Onevra 的菜单项只保留文字、
// 禁用与快捷键提示;旧 Lobe 的图标/Danger 着色不在一一映射范围内。
func menuItems(m *components.Menu, items []overlay.MenuItem, chosen *string) {
	for _, it := range items {
		if it.Divider {
			m.Separator()
			continue
		}
		item := m.Item(it.Label).Disabled(it.Disabled)
		if it.Hotkey != "" {
			item.Shortcut(it.Hotkey)
		}
		if item.Chosen() && !it.Disabled {
			*chosen = it.Key
		}
	}
}

// ContextMenu 使用 Onevra ContextMenu(暖色玻璃 Popover、方向键/Enter/Escape)
// 绘制右键菜单,返回本帧被选择项的 Key。
func ContextMenu(c *mui.Context, target mui.Element, p overlay.DropdownMenuProps) string {
	chosen := ""
	components.ContextMenu(c, target, func(m *components.Menu) {
		menuItems(m, p.Items, &chosen)
	})
	return chosen
}

// MenuButton 让 button 通过 Onevra MenuButton 展开暖色玻璃菜单,返回本帧被选
// 中项的 Key。调用方不再需要自己维护 open 布尔值,打开状态归 Onevra 菜单所有。
func MenuButton(c *mui.Context, button mui.Element, items []overlay.MenuItem) string {
	chosen := ""
	components.MenuButton(c, button, func(m *components.Menu) {
		menuItems(m, items, &chosen)
	})
	return chosen
}
