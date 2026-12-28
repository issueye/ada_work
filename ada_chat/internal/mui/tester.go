package mui

import (
	"fmt"
	"image"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// AccessInfo 是无障碍节点信息(beta 原生)。
type AccessInfo = ui.AccessInfo

// TesterOptions 是无头测试选项。
type TesterOptions = ui.TesterOptions

// Tester 是 beta Tester 的薄封装:页面描述函数经对账渲染器挂载,
// 点击/按键/输入都走 beta 原生事件,再触发下一帧描述。
type Tester struct {
	t *ui.Tester
	c *Context
	// w/h 是窗口尺寸:判断同名节点是否真的在窗内可点(折叠下方
	// 的节点 beta 给零尺寸,Click 却返回成功但点不中)。
	w, h float32
}

func NewTester(view func(c *Context), width, height int) *Tester {
	c := newContext(view)
	t := ui.NewTester(func() { c.mount() }, float32(width), float32(height))
	return &Tester{t: t, c: c, w: float32(width), h: float32(height)}
}

func NewTesterWith(view func(c *Context), width, height int, o TesterOptions) *Tester {
	c := newContext(view)
	t := ui.NewTesterWith(func() { c.mount() }, float32(width), float32(height), o)
	return &Tester{t: t, c: c, w: float32(width), h: float32(height)}
}

// SetLocale 设置测试窗口语言(如 zh-Hans),mygo 自带字符串随之本地化。
func (t *Tester) SetLocale(tag string) { t.t.SetLocale(tag) }

// Context 返回测试上下文(注入事件/查状态)。
func (t *Tester) Context() *Context { return t.c }

// Frame 跑下一帧:先重跑页面描述(旧 immediate 每帧重画,外部状态
// 变化如插件占页靠下一帧拾取),再让 beta 布局绘制。
func (t *Tester) Frame() {
	t.c.bump()
	t.t.Frame()
}
func (t *Tester) Advance(d time.Duration) {
	t.t.Advance(d)
	t.c.bump()
}
func (t *Tester) FramePending() bool { return t.t.FrameRequested() || t.c.spinnerActive }

// visibleCenter 找同名可见节点中心:关闭的菜单项也留在无障碍树里
// (零尺寸),beta Click 会先命中它而报被盖住;回退按坐标点可见的那个。
func (t *Tester) visibleCenter(s string) (Point, bool) {
	all := t.t.AccessAll()
	for i, a := range all {
		if a.Name == s && a.Bounds.W > 0 && a.Bounds.H > 0 && a.Bounds.X >= 0 && a.Bounds.Y >= 0 {
			p := Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2}
			// 后面的全窗遮罩盖住候选时不回退坐标点(预览层下的
			// 移除按钮:点坐标只会点中遮罩,却误报成功)。
			for _, b := range all[i+1:] {
				if b.Bounds.W >= 400 && b.Bounds.H >= 300 &&
					p.X >= b.Bounds.X && p.X <= b.Bounds.X+b.Bounds.W &&
					p.Y >= b.Bounds.Y && p.Y <= b.Bounds.Y+b.Bounds.H {
					return Point{}, false
				}
			}
			return p, true
		}
	}
	// 文本节点不在无障碍树时按文本矩形中心点(下拉触发器里的当前值)。
	if r, ok := t.t.Find(s); ok && r.W > 0 && r.H > 0 {
		return Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, true
	}
	return Point{}, false
}

// invisibleNamed 报告同名节点存在但没有一个在窗内可点:滚动区
// 折叠下方的节点 beta 给零尺寸,Click 仍返回成功却点不中,调用方
// 以为点到了就不会再滚动。此时必须报错,让调用方先滚动/展开。
// 原生菜单项不在元素树里,不受此限。
func (t *Tester) invisibleNamed(s string) bool {
	for _, item := range t.t.Menu() {
		if item == s {
			return false
		}
	}
	found := false
	for _, a := range t.t.AccessAll() {
		if a.Name != s {
			continue
		}
		found = true
		cx, cy := a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2
		if a.Bounds.W > 0 && a.Bounds.H > 0 &&
			cx >= 0 && cy >= 0 && cx < t.w && cy < t.h {
			return false
		}
	}
	if found {
		return true
	}
	// 文本节点不在无障碍树时按文本矩形判断(下拉触发器当前值)。
	if r, ok := t.t.Find(s); ok {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		return r.W <= 0 || r.H <= 0 || cx < 0 || cy < 0 || cx >= t.w || cy >= t.h
	}
	return false
}

func (t *Tester) Click(s string) error {
	if t.invisibleNamed(s) {
		return fmt.Errorf("mui: %q 不在窗内可点区域(需先滚动或展开)", s)
	}
	if err := t.t.Click(s); err != nil {
		// beta 原生菜单项不在元素树里,按菜单选择。
		for _, item := range t.t.Menu() {
			if item == s {
				return t.t.ChooseMenuItem(s)
			}
		}
		if p, ok := t.visibleCenter(s); ok {
			t.t.ClickAt(p)
			return nil
		}
		return err
	}
	return nil
}
func (t *Tester) ClickAt(x, y float32) { t.t.ClickAt(Point{X: x, Y: y}) }
func (t *Tester) RightClick(s string) error {
	if t.invisibleNamed(s) {
		return fmt.Errorf("mui: %q 不在窗内可点区域(需先滚动或展开)", s)
	}
	if err := t.t.RightClick(s); err != nil {
		if p, ok := t.visibleCenter(s); ok {
			t.t.RightClickAt(p)
			return nil
		}
		return err
	}
	return nil
}
func (t *Tester) Hover(s string) error {
	if t.invisibleNamed(s) {
		return fmt.Errorf("mui: %q 不在窗内可点区域(需先滚动或展开)", s)
	}
	if err := t.t.Hover(s); err != nil {
		if p, ok := t.visibleCenter(s); ok {
			t.t.MoveTo(p)
			return nil
		}
		return err
	}
	return nil
}
func (t *Tester) Move(x, y float32)           { t.t.MoveTo(Point{X: x, Y: y}) }
func (t *Tester) MoveTo(p Point)              { t.t.MoveTo(p) }
func (t *Tester) Key(mods Modifiers, key Key) { t.t.Key(mods, key) }
func (t *Tester) Type(s string)               { t.t.Type(s) }
func (t *Tester) Scroll(x, y, dx, dy float32) { t.t.Scroll(Point{X: x, Y: y}, dx, dy) }
func (t *Tester) Drag(from, to Point)         { t.t.Drag(from, to) }
func (t *Tester) Find(s string) (Rect, bool) {
	if r, ok := t.t.Find(s); ok {
		return r, true
	}
	for _, item := range t.t.Menu() {
		if item == s {
			return Rect{}, true
		}
	}
	return Rect{}, false
}

// Texts 含打开的原生菜单项(旧 mygo 菜单是窗口内元素)。
func (t *Tester) Texts() []string {
	return append(t.t.Texts(), t.t.Menu()...)
}
func (t *Tester) HasText(s string) bool {
	if t.t.HasText(s) {
		return true
	}
	for _, item := range t.t.Menu() {
		if item == s {
			return true
		}
	}
	return false
}
func (t *Tester) HasExactText(s string) bool { return t.t.HasExactText(s) }
func (t *Tester) Access(name string) (AccessInfo, bool) {
	return t.t.AccessNamed(name)
}
func (t *Tester) AccessByRole(r Role, name string) (AccessInfo, bool) {
	return t.t.AccessByRole(r, name)
}
func (t *Tester) AccessAll() []AccessInfo          { return t.t.AccessAll() }
func (t *Tester) Focused(s string) bool            { return t.t.Focused(s) }
func (t *Tester) Focus(s string) error             { return t.t.Focus(s) }
func (t *Tester) Checked(s string) bool            { return t.t.Checked(s) }
func (t *Tester) Image() *image.RGBA               { return t.t.Image() }
func (t *Tester) Clipboard() string                { return t.t.Clipboard() }
func (t *Tester) SetClipboard(s string)            { t.t.SetClipboard(s) }
func (t *Tester) SetClipboardData(d transfer.Data) { t.t.SetClipboardData(d) }
func (t *Tester) Resize(w, h int) {
	t.w, t.h = float32(w), float32(h)
	t.t.Resize(float32(w), float32(h))
}
func (t *Tester) Menu() []string { return t.t.Menu() }
func (t *Tester) ChooseMenuItem(path ...string) error {
	return t.t.ChooseMenuItem(path...)
}
func (t *Tester) Close() { t.t.Close() }
