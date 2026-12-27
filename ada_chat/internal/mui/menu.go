package mui

import "github.com/egoist/mygo/ui"

// Menu 是 beta 原生菜单的薄封装(右键/下拉菜单)。
type Menu struct {
	m *ui.Menu
	c *Context
}

// MenuItem 是菜单项句柄。
type MenuItem struct {
	it *ui.MenuItem
	c  *Context
}

func (m *Menu) Item(label string) *MenuItem {
	return &MenuItem{it: m.m.Item(label), c: m.c}
}
func (m *Menu) Separator() { m.m.Separator() }
func (m *Menu) Submenu(label string, build func(m *Menu)) *MenuItem {
	return &MenuItem{it: m.m.Submenu(label, func(sub *ui.Menu) {
		build(&Menu{m: sub, c: m.c})
	}), c: m.c}
}

func (it *MenuItem) OnClick(fn func()) *MenuItem {
	it.it.OnClick(func() {
		if fn != nil {
			fn()
		}
		if it.c != nil {
			it.c.bump()
		}
	})
	return it
}
func (it *MenuItem) Checked(on bool) *MenuItem   { it.it.Checked(on); return it }
func (it *MenuItem) Radio(on bool) *MenuItem     { it.it.Radio(on); return it }
func (it *MenuItem) Disabled(d bool) *MenuItem   { it.it.Disabled(d); return it }
func (it *MenuItem) Danger() *MenuItem           { it.it.Danger(); return it }
func (it *MenuItem) Icon(svg *SVG) *MenuItem     { return it }
func (it *MenuItem) Shortcut(mods Modifiers, key Key) *MenuItem {
	it.it.Shortcut(mods, key)
	return it
}

// ToastItem 是待呈现的提示。
type ToastItem = toastItem

// toastItem 是待呈现的提示(feedback.ShowToast 写入,Toasts 绘制)。
type toastItem struct {
	Title       string
	Description string
	Kind        string // info/success/warning/error
	Action      string
	OnAction    func()
}

// ShowToast 把提示加入队列(下一帧由 Toasts 绘制层呈现)。
func (c *Context) ShowToast(title, description, kind, action string, onAction func()) {
	c.toasts = append(c.toasts, toastItem{title, description, kind, action, onAction})
	if len(c.toasts) > 4 {
		c.toasts = c.toasts[len(c.toasts)-4:]
	}
	c.Invalidate()
	// 自动消失。
	c.After(toastTTL)
}

// Toasts 返回当前提示队列(绘制层用)。
func (c *Context) Toasts() []toastItem { return c.toasts }

// DismissToast 关闭第 i 条提示。
func (c *Context) DismissToast(i int) {
	if i >= 0 && i < len(c.toasts) {
		c.toasts = append(c.toasts[:i], c.toasts[i+1:]...)
	}
}

const toastTTL = 6_000_000_000 // 6s
