package mui

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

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

// EditItems 添加文本编辑命令(剪切/复制/粘贴/全选),自绘菜单
// 里同样可用;自定义菜单挂在输入框上时用它保留编辑命令。
func (m *Menu) EditItems() { m.m.EditItems() }

// MaxWidth 限制自绘菜单宽度,过长标签省略。
func (m *Menu) MaxWidth(w float32) { m.m.MaxWidth(w) }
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
func (it *MenuItem) Checked(on bool) *MenuItem { it.it.Checked(on); return it }
func (it *MenuItem) Radio(on bool) *MenuItem   { it.it.Radio(on); return it }
func (it *MenuItem) Disabled(d bool) *MenuItem { it.it.Disabled(d); return it }
func (it *MenuItem) Danger() *MenuItem         { it.it.Danger(); return it }

// Icon 给菜单项加 SVG 图标(模板图,随文字/高亮色染色)。
// MenuIcon 按 SVG 指针缓存,只造一次,不在菜单构建时反复造。
func (it *MenuItem) Icon(svg *SVG) *MenuItem {
	if svg != nil {
		if icon := menuIconFor(svg); icon != nil {
			it.it.Icon(icon)
		}
	}
	return it
}

// Trailing 在菜单项末尾显示次要文本(快捷键提示等)。
func (it *MenuItem) Trailing(text string) *MenuItem {
	it.it.Trailing(text)
	return it
}

var menuIcons = map[*SVG]*mygo.MenuIcon{}

func menuIconFor(svg *SVG) *mygo.MenuIcon {
	if icon, ok := menuIcons[svg]; ok {
		return icon
	}
	icon, err := mygo.NewMenuIconSVG(svg, true)
	if err != nil {
		menuIcons[svg] = nil
		return nil
	}
	menuIcons[svg] = icon
	return icon
}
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
	// expires 是过期时刻:到期真移除,不再无限堆在窗口上。
	expires time.Time
}

// toastNow 是 Toast 计时用的时钟:有窗口时走 beta 时钟(测试可 Advance),
// 无窗口时走真实时间。
func (c *Context) toastNow() time.Time {
	if c.beta != nil {
		return c.beta.Now()
	}
	return time.Now()
}

// ShowToast 把提示加入队列(下一帧由 Toasts 绘制层呈现),toastTTL 后过期移除。
func (c *Context) ShowToast(title, description, kind, action string, onAction func()) {
	c.pruneToasts()
	c.toasts = append(c.toasts, toastItem{
		Title: title, Description: description, Kind: kind,
		Action: action, OnAction: onAction,
		expires: c.toastNow().Add(toastTTL),
	})
	if len(c.toasts) > 4 {
		c.toasts = c.toasts[len(c.toasts)-4:]
	}
	c.Invalidate()
	// 到期唤醒一帧,由 Toasts/runFrame 把过期条目真移除。
	c.After(toastTTL)
}

// pruneToasts 移除已过期的提示。
func (c *Context) pruneToasts() {
	if len(c.toasts) == 0 {
		return
	}
	now := c.toastNow()
	kept := c.toasts[:0]
	for _, t := range c.toasts {
		if t.expires.After(now) {
			kept = append(kept, t)
		}
	}
	// 清掉尾部引用,避免已移除条目的回调被切片底层数组留住。
	for i := len(kept); i < len(c.toasts); i++ {
		c.toasts[i] = toastItem{}
	}
	c.toasts = kept
}

// Toasts 返回当前未过期的提示队列(绘制层用);过期条目在此真移除。
func (c *Context) Toasts() []toastItem {
	c.pruneToasts()
	return c.toasts
}

// DismissToast 关闭第 i 条提示。
func (c *Context) DismissToast(i int) {
	if i >= 0 && i < len(c.toasts) {
		c.toasts = append(c.toasts[:i], c.toasts[i+1:]...)
	}
}

const toastTTL = 6_000_000_000 // 6s
