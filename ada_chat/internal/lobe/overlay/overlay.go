// Package overlay 是 lobe-mygo overlay 的替代:下拉菜单/上下文菜单/
// 提示描述。菜单本体走 beta 菜单,窗口已设 PopoverMenus 自绘。
package overlay

import (
	"ada_chat/internal/mui"
)

type MenuItem struct {
	Key      string
	Label    string
	Icon     *mui.SVG
	Hotkey   string
	Extra    string
	Danger   bool
	Checked  bool
	Disabled bool
	Divider  bool
}

type DropdownMenuProps struct {
	Items []MenuItem
}

type Placement int

const (
	PlacementBottom Placement = iota
	PlacementTop
	PlacementLeft
	PlacementRight
)

type TooltipProps struct {
	Placement Placement
	Hotkey    string
}

// Tooltip 给锚点挂提示文本。
func Tooltip(c *mui.Context, anchor mui.Element, text string, p TooltipProps) mui.Element {
	return anchor.Tooltip(text)
}

// ContextMenu 给目标挂右键菜单;选中项的 Key 在点击帧经回调回报,
// 这里返回空串(调用方多用 kit.ContextMenu 的状态版)。
func ContextMenu(c *mui.Context, target mui.Element, p DropdownMenuProps) string {
	chosen := ""
	target.ContextMenu(func(m *mui.Menu) {
		for _, it := range p.Items {
			if it.Divider {
				m.Separator()
				continue
			}
			item := it
			mi := m.Item(item.Label).Disabled(item.Disabled)
			if item.Danger {
				mi.Danger()
			}
			if item.Checked {
				mi.Checked(true)
			}
			if item.Icon != nil {
				mi.Icon(item.Icon)
			}
			if item.Hotkey != "" {
				mi.Trailing(item.Hotkey)
			} else if item.Extra != "" {
				mi.Trailing(item.Extra)
			}
			mi.OnClick(func() { chosen = item.Key })
		}
	})
	return chosen
}

// DropdownMenu 画下拉菜单触发器(开合由 *open 控制)。
func DropdownMenu(c *mui.Context, open *bool, p DropdownMenuProps, trigger func(t mui.Element)) string {
	chosen := ""
	t := mui.Box(c)
	if trigger != nil {
		trigger(t)
	}
	if open != nil && *open {
		t.Menu(func(m *mui.Menu) {
			for _, it := range p.Items {
				if it.Divider {
					m.Separator()
					continue
				}
				item := it
				mi := m.Item(item.Label).Disabled(item.Disabled)
				if item.Danger {
					mi.Danger()
				}
				if item.Checked {
					mi.Checked(true)
				}
				if item.Icon != nil {
					mi.Icon(item.Icon)
				}
				mi.OnClick(func() {
					chosen = item.Key
					*open = false
				})
			}
		})
	}
	return chosen
}
