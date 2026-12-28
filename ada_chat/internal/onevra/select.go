package onevra

import (
	"ada_chat/internal/lobe/theme"
	"ada_chat/internal/mui"
)

// SelectParts 是下拉选择部件:Trigger 触发器、Popup 浮层、Item 选项。
type SelectParts struct {
	Trigger  mui.Element
	c        *mui.Context
	selected *string
	open     bool
	key      string
	// expect 是调用方预告的选项行数,供面板预估高翻转判定。
	expect int
}

var selectOpenState = map[string]bool{}

// Select 建下拉选择(开合状态按触发器身份保存)。
func Select(c *mui.Context, selected *string) *SelectParts {
	tk := theme.TokensOf(c)
	tr := mui.Row(c).AlignItems(mui.Center).Gap(8).PaddingX(10).Height(32).Radius(6).
		FillWidth().Background(tk.BgContainer).Border(1, tk.Border)
	tr.Role(mui.RoleButton)
	key := tr.KeyID()
	if tr.Clicked() && !tr.IsDisabled() {
		selectOpenState[key] = !selectOpenState[key]
	}
	return &SelectParts{Trigger: tr, c: c, selected: selected, open: selectOpenState[key], key: key}
}

// Popup 在展开时画浮层面板(build 收到面板元素,内建 Item)。
// 面板锚定触发器:同宽左对齐贴下方,下方放不下翻上,超高
// 封顶滚动;不得写死窗口坐标(曾漂移到右上角,见 mui/popover.go)。
func (s *SelectParts) Popup(build func(panel mui.Element)) {
	if !s.open {
		return
	}
	c := s.c
	tk := theme.TokensOf(c)
	open := selectOpenState[s.key]
	mui.AnchoredOverlay(c, s.Trigger, &open, mui.AnchoredOptions{
		MinWidth: 200, MaxHeight: 360,
		Height: float32(s.expect)*34 + 8,
	}, func(panel mui.Element, maxHeight float32) {
		panel.Background(tk.BgElevated).Border(1, tk.BorderSecondary).Radius(8).Padding(4).
			Shadow(0, 8, 24, 0, mui.Hex("#000000").Alpha(0.18))
		panel.Role(mui.RoleMenu)
		panel.Children(func() {
			mui.Scroll(c).MaxHeight(maxHeight - 8).Children(func() {
				mui.Column(c).Gap(2).Children(func() {
					if build != nil {
						build(panel)
					}
				})
			})
		})
	})
	if !open && selectOpenState[s.key] {
		selectOpenState[s.key] = false
	}
}

// ExpectItems 告诉 Popup 本次选项行数(含分组标题行),
// 供展开首帧预估面板高决定向下还是翻上;不调用时按
// 上一帧实测高判定,首帧可能先贴下方下一帧再翻。
func (s *SelectParts) ExpectItems(n int) { s.expect = n }

// Item 建一个选项行;点击写回 *selected 并关闭。
func (s *SelectParts) Item(value string) mui.Element {
	c := s.c
	tk := theme.TokensOf(c)
	row := mui.Row(c).AlignItems(mui.Center).Gap(8).Height(32).PaddingX(8).Radius(6)
	row.Role(mui.RoleMenuItem)
	if row.Hovered() && !row.IsDisabled() {
		row.Background(tk.FillSecondary)
	}
	if row.Clicked() && !row.IsDisabled() {
		if s.selected != nil {
			*s.selected = value
		}
		selectOpenState[s.key] = false
		c.Invalidate()
	}
	return row
}

// --- Menu(右键/菜单按钮) ---

// Menu 是菜单构建器:Item/Separator;Chosen 在选中后的下一帧为真。
type Menu struct {
	c       *mui.Context
	key     string
	items   []menuEntry
	chosen  string
	counter int
}

type menuEntry struct {
	label    string
	disabled bool
	divider  bool
	danger   bool
	checked  bool
	icon     *mui.SVG
	trailing string
	id       string
}

// MenuItem 是菜单项句柄。
type MenuItem struct {
	m        *Menu
	id       string
	label    string
	disabled bool
	shortcut string
}

func (m *Menu) Item(label string) *MenuItem {
	id := m.key + "/" + label
	m.counter++
	m.items = append(m.items, menuEntry{label: label, id: id})
	return &MenuItem{m: m, id: id, label: label}
}
func (m *Menu) Separator() {
	m.items = append(m.items, menuEntry{divider: true})
}
func (it *MenuItem) Disabled(d bool) *MenuItem {
	it.disabled = d
	for i := range it.m.items {
		if it.m.items[i].id == it.id {
			it.m.items[i].disabled = d
		}
	}
	return it
}

// Shortcut 记快捷键提示文本,自绘菜单里以尾随文本显示
// (只提示不绑键,按键处理仍归页面快捷键)。
func (it *MenuItem) Shortcut(s string) *MenuItem {
	it.shortcut = s
	it.update(func(e *menuEntry) { e.trailing = s })
	return it
}

// Danger 把菜单项标为破坏性操作(自绘菜单红色显示)。
func (it *MenuItem) Danger() *MenuItem {
	it.update(func(e *menuEntry) { e.danger = true })
	return it
}

// Checked 显示对勾(切换类菜单项)。
func (it *MenuItem) Checked(on bool) *MenuItem {
	it.update(func(e *menuEntry) { e.checked = on })
	return it
}

// Icon 给菜单项加 SVG 图标。
func (it *MenuItem) Icon(svg *mui.SVG) *MenuItem {
	it.update(func(e *menuEntry) { e.icon = svg })
	return it
}

func (it *MenuItem) update(fn func(e *menuEntry)) {
	for i := range it.m.items {
		if it.m.items[i].id == it.id {
			fn(&it.m.items[i])
		}
	}
}

// Chosen 报告该项在上一帧被选中。
func (it *MenuItem) Chosen() bool {
	return menuChosen[it.m.key] == it.id
}

var menuChosen = map[string]string{}

// registerMenu 把收集到的菜单项挂到目标元素(beta 原生菜单)。
func registerMenu(c *mui.Context, target mui.Element, m *Menu) {
	items := m.items
	key := m.key
	target.ContextMenu(func(bm *mui.Menu) {
		for _, e := range items {
			if e.divider {
				bm.Separator()
				continue
			}
			entry := e
			mi := bm.Item(entry.label).Disabled(entry.disabled)
			if entry.danger {
				mi.Danger()
			}
			if entry.checked {
				mi.Checked(true)
			}
			if entry.icon != nil {
				mi.Icon(entry.icon)
			}
			if entry.trailing != "" {
				mi.Trailing(entry.trailing)
			}
			mi.OnClick(func() {
				menuChosen[key] = entry.id
				c.Invalidate()
			})
		}
	})
}

// ContextMenu 给目标挂右键菜单;build 每帧执行收集菜单项,
// 选中在下一帧经 MenuItem.Chosen 回报。
func ContextMenu(c *mui.Context, target mui.Element, build func(m *Menu)) {
	key := "ctxmenu:" + target.KeyID()
	m := &Menu{c: c, key: key}
	if build != nil {
		build(m)
	}
	registerMenu(c, target, m)
	delete(menuChosen, key)
}

// MenuButton 让 button 点击展开菜单,选中回报同 ContextMenu。
func MenuButton(c *mui.Context, button mui.Element, build func(m *Menu)) {
	key := "menubtn:" + button.KeyID()
	m := &Menu{c: c, key: key}
	if build != nil {
		build(m)
	}
	items := m.items
	button.Menu(func(bm *mui.Menu) {
		for _, e := range items {
			if e.divider {
				bm.Separator()
				continue
			}
			entry := e
			mi := bm.Item(entry.label).Disabled(entry.disabled)
			if entry.danger {
				mi.Danger()
			}
			if entry.checked {
				mi.Checked(true)
			}
			if entry.icon != nil {
				mi.Icon(entry.icon)
			}
			if entry.trailing != "" {
				mi.Trailing(entry.trailing)
			}
			mi.OnClick(func() {
				menuChosen[key] = entry.id
				c.Invalidate()
			})
		}
	})
	delete(menuChosen, key)
}

// --- Tabs ---

type TabsStyle int

const (
	TabsSegmented TabsStyle = iota
	TabsUnderline
)

// Tabs 画页签条,选中下标绑定 *selected。
func Tabs(c *mui.Context, selected *int, style TabsStyle, labels ...string) mui.TabsParts {
	return tabs(c, selected, style, nil, labels)
}

// TabsWithLeading 画带前置图标的页签条。
func TabsWithLeading(c *mui.Context, selected *int, style TabsStyle, leading func(c *mui.Context, i int, size float32), labels ...string) mui.TabsParts {
	return tabs(c, selected, style, leading, labels)
}

func tabs(c *mui.Context, selected *int, style TabsStyle, leading func(c *mui.Context, i int, size float32), labels []string) mui.TabsParts {
	tk := theme.TokensOf(c)
	bar := mui.Row(c).AlignItems(mui.Center).Gap(2)
	if style == TabsSegmented {
		bar.Background(tk.FillSecondary).Radius(8).Padding(2)
	}
	bar.Role(mui.RoleTabList)
	bar.Children(func() {
		for i, label := range labels {
			idx := i
			on := selected != nil && *selected == idx
			tab := mui.Row(c).AlignItems(mui.Center).Gap(6).Height(30).PaddingX(12).Radius(6)
			tab.Role(mui.RoleTab).Label(label).Selected(on)
			if on {
				if style == TabsSegmented {
					tab.Background(tk.BgContainer).TextColor(tk.Text)
				} else {
					tab.TextColor(tk.Text).Border(0, tk.Primary)
				}
			} else {
				tab.TextColor(tk.TextSecondary)
				if tab.Hovered() {
					tab.Background(tk.FillSecondary)
				}
			}
			tab.Children(func() {
				if leading != nil {
					leading(c, idx, 14)
				}
				mui.Text(c, label).FontSize(13).SingleLine()
			})
			if tab.Clicked() && selected != nil {
				*selected = idx
				c.Invalidate()
			}
		}
	})
	return mui.TabsParts{Bar: bar, List: bar}
}

// --- Sidebar ---

// Sidebar 画侧栏容器。横向内边距 12 是旧 Onevra 的内置口径:
// 调用方(供应商页)按「搜索行 PaddingX 12 与列表项共用对齐线」
// 排版,这里写 8 会让选中项比搜索框左移 4px。
func Sidebar(c *mui.Context) mui.Element {
	tk := theme.TokensOf(c)
	return mui.Column(c).Gap(2).PaddingY(8).PaddingX(12).Background(tk.BgLayout)
}

// SidebarSection 画侧栏分组(标题 + 内容)。
func SidebarSection(c *mui.Context, title string, content func()) mui.Element {
	tk := theme.TokensOf(c)
	e := mui.Column(c).Gap(2)
	e.Children(func() {
		mui.Text(c, title).FontSize(11).FontWeight(600).TextColor(tk.TextTertiary).PaddingX(8)
		if content != nil {
			content()
		}
	})
	return e
}

// SidebarItemWithContent 画侧栏行(前置/内容/尾随插槽,selected 高亮)。
func SidebarItemWithContent(c *mui.Context, label string, selected bool, leading func(c *mui.Context, size float32), content func(c *mui.Context) mui.Element, trailing func(c *mui.Context, size float32)) mui.Element {
	tk := theme.TokensOf(c)
	e := mui.Row(c).AlignItems(mui.Center).Gap(8).PaddingX(8).PaddingY(6).Radius(6)
	e.Role(mui.RoleButton).Label(label).Selected(selected)
	if selected {
		e.Background(tk.FillSecondary)
	} else if e.Hovered() {
		e.Background(tk.FillQuaternary)
	}
	e.Children(func() {
		if leading != nil {
			leading(c, 16)
		}
		if content != nil {
			content(c).Grow(1).Basis(0).MinWidth(0)
		}
		if trailing != nil {
			trailing(c, 14)
		}
	})
	return e
}

// --- Stepper ---

type StepperStep struct {
	Label string
}

type StepperOptions struct {
	Label string
}

// Stepper 画步骤指示。
func Stepper(c *mui.Context, steps []StepperStep, current int, o StepperOptions) mui.Element {
	tk := theme.TokensOf(c)
	e := mui.Row(c).AlignItems(mui.Center).Gap(8).Label(o.Label)
	e.Children(func() {
		for i, s := range steps {
			idx := i
			mui.Row(c).AlignItems(mui.Center).Gap(6).Children(func() {
				dot := mui.Box(c).Size(22, 22).Radius(11).Center()
				if idx < current {
					dot.Background(tk.BgSolid).TextColor(tk.TextLightSolid)
				} else if idx == current {
					dot.Background(tk.Primary).TextColor(tk.PrimaryForeground)
				} else {
					dot.Background(tk.FillSecondary).TextColor(tk.TextTertiary)
				}
				dot.Children(func() {
					mui.Text(c, itoa(idx+1)).FontSize(11)
				})
				mui.Text(c, s.Label).FontSize(12).TextColor(tk.TextSecondary).SingleLine()
			})
			if idx < len(steps)-1 {
				mui.Box(c).Width(24).Height(1).Background(tk.BorderSecondary)
			}
		}
	})
	return e
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	s := ""
	for i > 0 {
		s = string(rune('0'+i%10)) + s
		i /= 10
	}
	return s
}

// SidebarItem 画带图标的侧栏行。
func SidebarItem(c *mui.Context, label string, icon *mui.SVG, selected bool) mui.Element {
	return SidebarItemWithContent(c, label, selected,
		func(c *mui.Context, size float32) {
			if icon != nil {
				mui.Icon(c, icon).FontSize(size)
			}
		},
		func(c *mui.Context) mui.Element {
			return mui.Text(c, label).FontSize(13).SingleLine()
		}, nil)
}
