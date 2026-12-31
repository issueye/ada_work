package hostui

import (
	"fmt"
	"image"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// Tester 是 beta Tester 的薄封装:宿主根经 mount 挂载,点击/按键/
// 输入走 beta 原生事件,Frame 先重跑宿主帧(外部状态变化靠下一帧
// 拾取)再让 beta 布局绘制。可见性守卫同旧 旧对账 Tester 口径:
// 同名节点不在窗内可点区域时报错,不假装点中。
type Tester struct {
	t    *ui.Tester
	c    *Context
	w, h float32
}

// NewTester 建无头测试窗口。
func NewTester(r Root, width, height int) *Tester {
	c := newContext(r)
	t := ui.NewTester(func() { c.mount() }, float32(width), float32(height))
	return &Tester{t: t, c: c, w: float32(width), h: float32(height)}
}

// NewTesterWith 建带选项的无头测试窗口。
func NewTesterWith(r Root, width, height int, o ui.TesterOptions) *Tester {
	c := newContext(r)
	t := ui.NewTesterWith(func() { c.mount() }, float32(width), float32(height), o)
	return &Tester{t: t, c: c, w: float32(width), h: float32(height)}
}

// SetLocale 设置测试窗口语言。
func (t *Tester) SetLocale(tag string) { t.t.SetLocale(tag) }

// Context 返回宿主上下文。
func (t *Tester) Context() *Context { return t.c }

// Frame 跑下一帧:先重跑宿主帧,再让 beta 布局绘制。
func (t *Tester) Frame() {
	t.c.bump()
	t.t.Frame()
}

// Advance 推进测试时钟并跑一帧。
func (t *Tester) Advance(d time.Duration) {
	t.t.Advance(d)
	t.c.bump()
}

// FramePending 报告是否有待跑帧(spinner 活跃也算)。
func (t *Tester) FramePending() bool { return t.t.FrameRequested() || t.c.spinnerActive }

func (t *Tester) visibleCenter(s string) (ui.Point, bool) {
	all := t.t.AccessAll()
	for i, a := range all {
		if a.Name == s && a.Bounds.W > 0 && a.Bounds.H > 0 && a.Bounds.X >= 0 && a.Bounds.Y >= 0 {
			p := ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2}
			for _, b := range all[i+1:] {
				if b.Bounds.W >= 400 && b.Bounds.H >= 300 &&
					p.X >= b.Bounds.X && p.X <= b.Bounds.X+b.Bounds.W &&
					p.Y >= b.Bounds.Y && p.Y <= b.Bounds.Y+b.Bounds.H {
					return ui.Point{}, false
				}
			}
			return p, true
		}
	}
	if r, ok := t.t.Find(s); ok && r.W > 0 && r.H > 0 {
		return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, true
	}
	return ui.Point{}, false
}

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
	if r, ok := t.t.Find(s); ok {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		return r.W <= 0 || r.H <= 0 || cx < 0 || cy < 0 || cx >= t.w || cy >= t.h
	}
	return false
}

// Click 按无障碍名/文本点击。
func (t *Tester) Click(s string) error {
	if t.invisibleNamed(s) {
		return fmt.Errorf("hostui: %q 不在窗内可点区域(需先滚动或展开)", s)
	}
	if err := t.t.Click(s); err != nil {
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

// ClickAt 按坐标点击。
func (t *Tester) ClickAt(x, y float32) { t.t.ClickAt(ui.Point{X: x, Y: y}) }

// RightClick 按名右键。
func (t *Tester) RightClick(s string) error {
	if t.invisibleNamed(s) {
		return fmt.Errorf("hostui: %q 不在窗内可点区域(需先滚动或展开)", s)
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

// Hover 按名悬停。
func (t *Tester) Hover(s string) error {
	if t.invisibleNamed(s) {
		return fmt.Errorf("hostui: %q 不在窗内可点区域(需先滚动或展开)", s)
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

// Move 移动指针到坐标。
func (t *Tester) Move(x, y float32) { t.t.MoveTo(ui.Point{X: x, Y: y}) }

// MoveTo 移动指针。
func (t *Tester) MoveTo(p ui.Point) { t.t.MoveTo(p) }

// Key 发送按键。
func (t *Tester) Key(mods ui.Modifiers, key ui.Key) { t.t.Key(mods, key) }

// Type 输入文本。
func (t *Tester) Type(s string) { t.t.Type(s) }

// Scroll 在坐标处滚动。
func (t *Tester) Scroll(x, y, dx, dy float32) { t.t.Scroll(ui.Point{X: x, Y: y}, dx, dy) }

// Drag 拖拽。
func (t *Tester) Drag(from, to ui.Point) { t.t.Drag(from, to) }

// Find 找文本矩形(含原生菜单项)。
func (t *Tester) Find(s string) (ui.Rect, bool) {
	if r, ok := t.t.Find(s); ok {
		return r, true
	}
	for _, item := range t.t.Menu() {
		if item == s {
			return ui.Rect{}, true
		}
	}
	return ui.Rect{}, false
}

// Texts 返回全部文本(含打开的原生菜单项)。
func (t *Tester) Texts() []string { return append(t.t.Texts(), t.t.Menu()...) }

// HasText 报告文本是否存在(含菜单项)。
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

// HasExactText 报告整段文本是否存在。
func (t *Tester) HasExactText(s string) bool { return t.t.HasExactText(s) }

// Access 按名取无障碍节点。
func (t *Tester) Access(name string) (ui.AccessInfo, bool) { return t.t.AccessNamed(name) }

// AccessByRole 按角色+名取无障碍节点。
func (t *Tester) AccessByRole(r ui.AccessRole, name string) (ui.AccessInfo, bool) {
	return t.t.AccessByRole(r, name)
}

// AccessAll 返回全部无障碍节点。
func (t *Tester) AccessAll() []ui.AccessInfo { return t.t.AccessAll() }

// Remakes 返回自挂载以来元素重建记录(细粒度守卫:每键
// 输入不应整树重建)。
func (t *Tester) Remakes() []ui.Remake { return t.t.Remakes() }

// Focused 报告某名节点是否聚焦。
func (t *Tester) Focused(s string) bool { return t.t.Focused(s) }

// Focus 聚焦某名节点。
func (t *Tester) Focus(s string) error { return t.t.Focus(s) }

// Checked 报告某名开关/单选是否选中。
func (t *Tester) Checked(s string) bool { return t.t.Checked(s) }

// Image 返回当前帧像素。
func (t *Tester) Image() *image.RGBA { return t.t.Image() }

// Clipboard 读测试剪贴板。
func (t *Tester) Clipboard() string { return t.t.Clipboard() }

// SetClipboard 写测试剪贴板。
func (t *Tester) SetClipboard(s string) { t.t.SetClipboard(s) }

// SetClipboardData 写测试剪贴板数据。
func (t *Tester) SetClipboardData(d transfer.Data) { t.t.SetClipboardData(d) }

// Resize 改测试窗口尺寸。
func (t *Tester) Resize(w, h int) {
	t.w, t.h = float32(w), float32(h)
	t.t.Resize(float32(w), float32(h))
}

// Menu 返回打开的原生菜单项。
func (t *Tester) Menu() []string { return t.t.Menu() }

// ChooseMenuItem 选择原生菜单项。
func (t *Tester) ChooseMenuItem(path ...string) error { return t.t.ChooseMenuItem(path...) }

// Close 关闭测试窗口。
func (t *Tester) Close() { t.t.Close() }
