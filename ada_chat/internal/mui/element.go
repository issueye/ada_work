package mui

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Element 是描述树节点的句柄:链式方法写属性,Clicked/Hovered 等
// 查询本帧事件回报。零值是缺席元素,方法均为 no-op。
type Element struct {
	c *Context
	n *vnode
}

func (e Element) Valid() bool { return e.n != nil }

func (e Element) attr(a ...style.Attr) Element {
	if e.n != nil {
		e.n.attrs = append(e.n.attrs, a...)
	}
	return e
}

// Children 在本元素内描述子节点。
func (e Element) Children(fn func()) Element {
	if e.n == nil || fn == nil {
		return e
	}
	e.c.stack = append(e.c.stack, e.n)
	fn()
	e.c.stack = e.c.stack[:len(e.c.stack)-1]
	return e
}

// --- 构造器 ---

func Column(c *Context) Element { return c.add(&vnode{kind: "column"}) }
func Row(c *Context) Element    { return c.add(&vnode{kind: "row"}) }
func Box(c *Context) Element    { return c.add(&vnode{kind: "box"}) }
func Spacer(c *Context) Element { return c.add(&vnode{kind: "spacer"}) }
func Scroll(c *Context) Element { return c.add(&vnode{kind: "scroll"}) }

func Text(c *Context, s string) Element { return c.add(&vnode{kind: "text", text: s}) }

func RichText(c *Context, spans ...Span) Element {
	return c.add(&vnode{kind: "richtext", spans: spans})
}

func Icon(c *Context, s *SVG) Element {
	e := c.add(&vnode{kind: "icon", svg: s})
	return e.attr(style.Width(16), style.Height(16))
}

func Image(c *Context, src ImageSource) Element {
	return c.add(&vnode{kind: "image", src: src})
}

// ImageSize 返回图片源的固有尺寸。
func ImageSize(src ImageSource) (float32, float32) { return ui.ImageSize(src) }

// ButtonBase 是无样式按钮(内容由 Children 描述)。
func ButtonBase(c *Context) Element {
	e := c.add(&vnode{kind: "button"})
	e.n.role, e.n.roleSet = RoleButton, true
	return e
}

// TextInputBase/TextAreaBase 是绑定 *string 的原生输入框。
func TextInputBase(c *Context, value *string) Element {
	e := c.add(&vnode{kind: "input", input: value})
	c.applyPendingText(e.n.key, value)
	return e
}
func TextAreaBase(c *Context, value *string) Element {
	e := c.add(&vnode{kind: "textarea", input: value, multiline: true})
	c.applyPendingText(e.n.key, value)
	return e
}
func TextInput(c *Context, value *string) Element { return TextInputBase(c, value) }
func TextArea(c *Context, value *string) Element  { return TextAreaBase(c, value) }

// CheckboxBase/SwitchBase 是绑定 *bool 的开关。
func CheckboxBase(c *Context, on *bool) Element {
	e := c.add(&vnode{kind: "checkbox", boolVal: on})
	c.applyPendingBool(e.n.key, on)
	e.n.role, e.n.roleSet = RoleCheckBox, true
	return e
}
func SwitchBase(c *Context, on *bool) Element {
	e := c.add(&vnode{kind: "switch", boolVal: on})
	c.applyPendingBool(e.n.key, on)
	e.n.role, e.n.roleSet = RoleSwitch, true
	return e
}

// RadioBase 是绑定值等于 value 时选中的单选钮(视觉由页面自绘时
// 也可只用它占无障碍/命中)。
func RadioBase[T comparable](c *Context, selected *T, value T) Element {
	e := c.add(&vnode{kind: "radio"})
	e.n.role, e.n.roleSet = RoleRadio, true
	e.n.radioEq = func() bool { return selected != nil && *selected == value }
	e.n.radioSet = func() {
		if selected != nil {
			*selected = value
		}
	}
	return e
}

// RadioGroup 把子节点归为单选组(布局透明)。
func RadioGroup(c *Context, fn func()) Element {
	e := c.add(&vnode{kind: "box"})
	e.Children(fn)
	return e
}

// CollapsibleParts 是可折叠区的触发头与内容区。
type CollapsibleParts struct {
	Header  Element
	Trigger Element
	Content Element
	c       *Context
	open    *bool
}

// CollapsibleBase 建可折叠区:Header 点击切换 *open,Content 在展开时描述。
func CollapsibleBase(c *Context, open *bool) CollapsibleParts {
	head := c.add(&vnode{kind: "box"})
	head.n.role, head.n.roleSet = RoleButton, true
	head.n.expanded = open
	if head.Clicked() && open != nil {
		*open = !*open
	}
	return CollapsibleParts{Header: head, Trigger: head, c: c, open: open}
}

// Panel 描述折叠内容(展开时才建)。
func (p CollapsibleParts) Panel(fn func()) { p.Body(fn) }

// Body 描述折叠内容(展开时才建)。
func (p CollapsibleParts) Body(fn func()) {
	if p.open != nil && *p.open && fn != nil {
		fn()
	}
}

// Overlay 把子节点画到覆盖层(盖住主内容,不占布局)。
func Overlay(c *Context, fn func()) {
	ov := &vnode{kind: "overlay", overlay: true}
	ov.key = "root/overlay"
	// 多个 overlay 按出现顺序编号。
	ov.key = ov.key + "#" + itoa(len(c.overlays))
	c.overlays = append(c.overlays, ov)
	c.stack = append(c.stack, ov)
	fn()
	c.stack = c.stack[:len(c.stack)-1]
}

// Popover 在锚点旁弹出浮层(*open 控制开合,Esc/点外关闭)。
func Popover(c *Context, anchor Element, open *bool, fn func()) Element {
	if open == nil || !*open {
		return Element{c: c, n: &vnode{kind: "box", key: "popover-closed"}}
	}
	Overlay(c, func() {
		scrim := Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0)
		if scrim.Clicked() {
			*open = false
			c.Invalidate()
		}
		// 面板贴锚点上方:锚点上一帧盒子定左缘与底边(overlay 根是全窗)。
		// 首帧锚点未挂载时回落左下角,下一帧自会校正。
		left, bottom := float32(12), float32(64)
		if b := anchor.Bounds(); b.W > 0 && b.H > 0 {
			_, h := c.Size()
			left = b.X
			bottom = h - b.Y + 6
			if bottom < 6 {
				bottom = 6
			}
		}
		panel := Box(c).Absolute().Left(left).Bottom(bottom).ZIndex(10)
		panel.n.role, panel.n.roleSet = RolePopup, true
		panel.Children(fn)
		if c.Shortcut(0, KeyEscape) {
			*open = false
			c.Invalidate()
		}
	})
	return Element{c: c, n: &vnode{kind: "box", key: "popover-open"}}
}

// Custom 挂一个 retained 自定义子树(ada_t 插件槽/markdown/mermaid):
// build 首次挂载时调用一次,key 变化时重建。
func Custom(c *Context, key string, build func()) Element {
	return c.add(&vnode{kind: "custom", custom: build, customKey: key})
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

// --- 事件查询 ---

func (e Element) Clicked() bool {
	if e.n == nil || e.c == nil {
		return false
	}
	e.c.clickable[e.n.key] = true
	return e.c.clicked[e.n.key] > 0
}
func (e Element) Clicks() int {
	if e.n == nil || e.c == nil {
		return 0
	}
	return e.c.clicked[e.n.key]
}
func (e Element) RightClicked() bool {
	return e.n != nil && e.c != nil && e.c.rightClicked[e.n.key]
}
func (e Element) DoubleClicked() bool {
	return e.n != nil && e.c != nil && e.c.doubleClicked[e.n.key]
}
func (e Element) Hovered() bool {
	if e.n != nil && e.c != nil {
		e.c.clickable[e.n.key] = true
		return e.c.hovered[e.n.key]
	}
	return false
}
func (e Element) Pressed() bool {
	return e.n != nil && e.c != nil && e.c.pressed[e.n.key]
}

// Focused/Changed/Submitted 查自身或后代:kit.Input 返回描边容器,
// 焦点/变化发生在里面的输入框上。
func (e Element) anyDescendant(m map[string]bool) bool {
	if e.n == nil || e.c == nil {
		return false
	}
	var walk func(*vnode) bool
	walk = func(x *vnode) bool {
		if m[x.key] {
			return true
		}
		for _, ch := range x.children {
			if walk(ch) {
				return true
			}
		}
		return false
	}
	return walk(e.n)
}
func (e Element) Focused() bool {
	return e.c != nil && e.anyDescendant(e.c.focused)
}
func (e Element) Changed() bool {
	return e.c != nil && e.anyDescendant(e.c.changed)
}
func (e Element) Submitted() bool {
	return e.c != nil && e.anyDescendant(e.c.submitted)
}
func (e Element) Dismissed() bool {
	return e.n != nil && e.c != nil && e.c.dismissed[e.n.key]
}
func (e Element) IsDisabled() bool { return e.n != nil && e.n.disabled }

// Shortcut 报告本元素聚焦时本帧按了 mods+key(简化:窗口级)。
func (e Element) Shortcut(mods Modifiers, key Key) bool {
	return e.c != nil && e.c.Shortcut(mods, key)
}
func (e Element) OverlayShortcut(mods Modifiers, key Key) bool {
	return e.Shortcut(mods, key)
}

// Bounds 返回 retained 元素的当前边界(未挂载为零)。
func (e Element) Bounds() Rect {
	if e.n == nil || e.c == nil {
		return Rect{}
	}
	if st, ok := e.c.states[e.n.key]; ok && st.el.Valid() {
		return st.el.Bounds()
	}
	return Rect{}
}

// Focus 请求键盘焦点。容器上调用时转给首个交互子控件
// (kit.Input 返回描边容器,焦点应落在里面的输入框)。
func (e Element) Focus() Element {
	if e.n == nil {
		return e
	}
	e.n.autoFocus = true
	target := e.n
	var find func(*vnode) *vnode
	find = func(x *vnode) *vnode {
		for _, ch := range x.children {
			switch ch.kind {
			case "input", "textarea", "switch", "checkbox", "radio", "button":
				return ch
			}
			if got := find(ch); got != nil {
				return got
			}
		}
		return nil
	}
	if t := find(e.n); t != nil {
		target = t
	}
	target.autoFocus = true
	if st, ok := e.c.states[target.key]; ok && st.el.Valid() {
		st.el.Focus()
		e.c.pendingFocus = ""
	} else {
		// 目标本帧才挂载(或还没对账出 retained 元素):记下请求,
		// finish 建好元素时经 AutoFocus 在布局前兑现。
		e.c.pendingFocus = target.key
		e.c.pendingFocusFrame = e.c.frameCount
	}
	return e
}

// --- 事件注册 ---

func (e Element) OnClick(fn func()) Element {
	if e.n != nil {
		e.n.onClick = fn
	}
	return e
}
func (e Element) OnChange(fn func()) Element {
	if e.n != nil {
		e.n.onChange = fn
	}
	return e
}
func (e Element) OnSubmit(fn func()) Element {
	if e.n != nil {
		e.n.onSubmit = fn
	}
	return e
}
func (e Element) OnTextKey(fn func(TextKey) bool) Element {
	if e.n != nil {
		e.n.onKey = fn
	}
	return e
}
func (e Element) OnPaste(fn func(string) bool) Element {
	if e.n != nil {
		e.n.onPaste = fn
	}
	return e
}
func (e Element) OnShortcut(mods Modifiers, key Key, fn func()) Element {
	if e.c != nil && e.c.Shortcut(mods, key) && fn != nil {
		fn()
	}
	return e
}
func (e Element) Menu(build func(m *Menu)) Element {
	if e.n != nil {
		e.n.menu = build
	}
	return e
}
func (e Element) ContextMenu(build func(m *Menu)) Element {
	if e.n != nil {
		e.n.contextMenu = build
	}
	return e
}

// --- 标识/无障碍 ---

func (e Element) Key(key any) Element {
	if e.n != nil {
		e.n.key = e.n.key + ":" + keyString(key)
	}
	return e
}
func (e Element) Label(s string) Element {
	if e.n != nil {
		e.n.label = s
	}
	return e
}
func (e Element) Role(r Role) Element {
	if e.n != nil {
		e.n.role, e.n.roleSet = r, true
	}
	return e
}
func (e Element) Tooltip(s string) Element {
	if e.n != nil {
		e.n.tooltip = s
	}
	return e
}
func (e Element) Disabled(d bool) Element {
	if e.n != nil {
		e.n.disabled = d
	}
	return e
}
func (e Element) Expanded(open bool) Element {
	if e.n != nil {
		e.n.expanded = &open
	}
	return e
}
func (e Element) Selected(on bool) Element {
	if e.n != nil {
		e.n.selected = &on
	}
	return e
}
func (e Element) AccessSelected(on bool) Element { return e.Selected(on) }
func (e Element) Checked(on bool) Element {
	if e.n != nil {
		e.n.checked = &on
	}
	return e
}
func (e Element) Focusable() Element {
	if e.n != nil {
		e.n.focusable = true
	}
	return e
}
func (e Element) AutoFocus() Element {
	if e.n != nil {
		e.n.autoFocus = true
		// 与 Focus 同理:元素还没挂载时记下待聚焦请求;已挂载
		// 则不抢焦点(beta AutoFocus 只管首次出现那帧)。
		if st, ok := e.c.states[e.n.key]; !ok || !st.el.Valid() {
			e.c.pendingFocus = e.n.key
			e.c.pendingFocusFrame = e.c.frameCount
		}
	}
	return e
}
func (e Element) Modal() Element {
	if e.n != nil {
		e.n.modal = true
	}
	return e
}
func (e Element) DragWindow() Element {
	if e.n != nil {
		e.n.dragWindow = true
	}
	return e
}
func (e Element) MaximizeButton() Element {
	if e.n != nil {
		e.n.maximizeBtn = true
	}
	return e
}
func (e Element) Selectable() Element {
	if e.n != nil {
		e.n.selectable = true
	}
	return e
}
func (e Element) Unselectable() Element {
	if e.n != nil {
		e.n.unselectable = true
	}
	return e
}
func (e Element) PassThrough() Element {
	if e.n != nil {
		e.n.passThrough = true
	}
	return e
}
func (e Element) Placeholder(s string) Element {
	if e.n != nil {
		e.n.placeholder = s
	}
	return e
}
func (e Element) Password() Element {
	if e.n != nil {
		e.n.password = true
	}
	return e
}
func (e Element) FollowEnd() Element {
	if e.n != nil {
		e.n.followEnd = true
	}
	return e
}

// --- 布局/样式(映射 style 属性) ---

// Row/Column 只改方向,不改 kind:RadioBase().Column() 若把 kind
// 改成 column,单选语义(checked/点击)就丢了;ButtonBase().Row() 同理。
func (e Element) Row() Element {
	return e.attr(style.Direction(style.Horizontal))
}
func (e Element) Column() Element {
	return e.attr(style.Direction(style.Vertical))
}
func (e Element) Center() Element {
	return e.attr(style.Align(style.Center), style.Justify(style.Center))
}

// Fill 铺满父容器:beta 的 Width/Height Fill 是百分比,父高不定
// 时塌成 0(侧栏滚动区);flex Grow+Basis0+Stretch 才是旧语义。
func (e Element) Fill() Element {
	return e.attr(style.Width(style.Fill), style.Height(style.Fill))
}
func (e Element) FillWidth() Element {
	return e.attr(style.Width(style.Fill), style.AlignSelf(style.Stretch))
}
func (e Element) FillHeight() Element {
	return e.attr(style.Height(style.Fill), style.AlignSelf(style.Stretch))
}
func (e Element) Width(v float32) Element {
	return e.attr(style.Width(style.Px(v)))
}
func (e Element) Height(v float32) Element {
	return e.attr(style.Height(style.Px(v)))
}
func (e Element) Size(w, h float32) Element {
	return e.attr(style.Width(style.Px(w)), style.Height(style.Px(h)))
}
func (e Element) MinWidth(v float32) Element  { return e.attr(style.MinWidth(style.Px(v))) }
func (e Element) MinHeight(v float32) Element { return e.attr(style.MinHeight(style.Px(v))) }
func (e Element) MaxWidth(v float32) Element  { return e.attr(style.MaxWidth(style.Px(v))) }
func (e Element) MaxHeight(v float32) Element { return e.attr(style.MaxHeight(style.Px(v))) }
func (e Element) WidthPercent(p float32) Element {
	return e.attr(style.Width(style.Percent(p)))
}
func (e Element) HeightPercent(p float32) Element {
	return e.attr(style.Height(style.Percent(p)))
}
func (e Element) MaxWidthPercent(p float32) Element {
	return e.attr(style.MaxWidth(style.Percent(p)))
}
func (e Element) MaxHeightPercent(p float32) Element {
	return e.attr(style.MaxHeight(style.Percent(p)))
}
func (e Element) Grow(f float32) Element   { return e.attr(style.Grow(f)) }
func (e Element) Shrink(f float32) Element { return e.attr(style.Shrink(f)) }
func (e Element) Basis(v float32) Element  { return e.attr(style.Basis(style.Px(v))) }
func (e Element) Gap(v float32) Element    { return e.attr(style.Gap(v)) }
func (e Element) Padding(v ...float32) Element {
	return e.attr(style.Padding(style.Pad(v...)))
}
func (e Element) PaddingX(v float32) Element { return e.attr(style.PaddingX(v)) }
func (e Element) PaddingY(v float32) Element { return e.attr(style.PaddingY(v)) }
func (e Element) PaddingStart(v float32) Element {
	return e.attr(style.PaddingStart(v))
}
func (e Element) PaddingEnd(v float32) Element { return e.attr(style.PaddingEnd(v)) }
func (e Element) Margin(v ...float32) Element {
	return e.attr(style.Margin(style.Pad(v...)))
}
func (e Element) MarginX(v float32) Element  { return e.attr(style.MarginX(v)) }
func (e Element) MarginY(v float32) Element  { return e.attr(style.MarginY(v)) }
func (e Element) AlignItems(a Align) Element { return e.attr(style.Align(a)) }
func (e Element) AlignSelf(a Align) Element  { return e.attr(style.AlignSelf(a)) }
func (e Element) AlignContent(a Align) Element {
	return e.attr(style.AlignContent(a))
}
func (e Element) Justify(a Align) Element { return e.attr(style.Justify(a)) }
func (e Element) TextAlign(a Align) Element {
	return e.attr(style.TextAlign(a))
}
func (e Element) Background(c Color) Element { return e.attr(style.Background(c)) }
func (e Element) TextColor(c Color) Element  { return e.attr(style.TextColor(c)) }
func (e Element) FontSize(v float32) Element {
	if e.n.kind == "icon" {
		// beta Icon 按 Width/Height 定尺寸,FontSize 不生效。
		return e.attr(style.Width(v), style.Height(v), style.FontSize(v))
	}
	return e.attr(style.FontSize(v))
}
func (e Element) FontWeight(w int) Element {
	return e.attr(style.FontWeight(style.Weight(w)))
}
func (e Element) Bold() Element              { return e.attr(style.FontWeight(style.Bold)) }
func (e Element) Font(family string) Element { return e.attr(style.Font(family)) }
func (e Element) LineHeight(m float32) Element {
	return e.attr(style.LineHeight(m))
}
func (e Element) LetterSpacing(v float32) Element {
	return e.attr(style.LetterSpacing(v))
}
func (e Element) Radius(r ...float32) Element {
	if len(r) == 0 {
		return e
	}
	return e.attr(style.Radius(r[0], r[1:]...))
}
func (e Element) Border(width float32, c Color) Element {
	return e.attr(style.BorderWidth(style.Pad(width)), style.BorderColor(c), style.BorderStyle(style.Solid))
}
func (e Element) BorderColor(c Color) Element {
	return e.attr(style.BorderColor(c))
}
func (e Element) BorderWidth(v ...float32) Element {
	return e.attr(style.BorderWidth(style.Pad(v...)), style.BorderStyle(style.Solid))
}
func (e Element) Cursor(cur Cursor) Element { return e.attr(style.Cursor(cur)) }
func (e Element) Opacity(o float32) Element { return e.attr(style.Opacity(o)) }
func (e Element) Clip() Element {
	return e.attr(style.Overflow(style.Clip))
}
func (e Element) ZIndex(z int) Element { return e.attr(style.ZIndex(z)) }
func (e Element) Absolute() Element {
	return e.attr(style.Position(style.Absolute))
}
func (e Element) Left(v float32) Element   { return e.attr(style.Left(style.Px(v))) }
func (e Element) Right(v float32) Element  { return e.attr(style.Right(style.Px(v))) }
func (e Element) Top(v float32) Element    { return e.attr(style.Top(style.Px(v))) }
func (e Element) Bottom(v float32) Element { return e.attr(style.Bottom(style.Px(v))) }
func (e Element) Start(v float32) Element  { return e.attr(style.Left(style.Px(v))) }
func (e Element) End(v float32) Element    { return e.attr(style.Right(style.Px(v))) }
func (e Element) SingleLine() Element      { return e.attr(style.SingleLine(true)) }
func (e Element) Wrap() Element            { return e.attr(style.Wrap(true)) }
func (e Element) NoWrap() Element          { return e.attr(style.NoWrap(true)) }
func (e Element) Ellipsis(s string) Element {
	return e.attr(style.Ellipsis(s))
}
func (e Element) MaxLines(n int) Element { return e.attr(style.MaxLines(n)) }
func (e Element) Underline() Element     { return e.attr(style.Underline(true)) }
func (e Element) Italic() Element        { return e.attr(style.Italic(true)) }
func (e Element) Strikethrough() Element {
	return e.attr(style.Strikethrough(true))
}
func (e Element) Shadow(x, y, blur, spread float32, c Color) Element {
	return e.attr(style.Shadow(style.BoxShadow{X: x, Y: y, Blur: blur, Spread: spread, Color: c}))
}
func (e Element) NoShadow() Element { return e }
func (e Element) FocusRing(show bool) Element {
	if e.n != nil {
		e.n.focusable = true
	}
	return e
}
func (e Element) FocusRingColor(c Color) Element { return e }
func (e Element) Hidden(hide bool) Element {
	if hide {
		return e.attr(style.Invisible(true))
	}
	return e
}
func (e Element) Transition(t ElementTransition) Element { return e }
func (e Element) Animate(key any, target float32, d time.Duration) float32 {
	return target
}
func (e Element) ScrollIntoView() Element {
	if e.n != nil && e.c != nil {
		if st, ok := e.c.states[e.n.key]; ok && st.el.Valid() {
			st.el.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	}
	return e
}
func (e Element) StyleAttr(a ...style.Attr) Element { return e.attr(a...) }

// KeyID 返回节点身份 key(替代件存帧外状态用)。
func (e Element) KeyID() string {
	if e.n == nil {
		return ""
	}
	return e.n.key
}

// Spinner 挂 beta 原生加载指示。
func Spinner(c *Context, size float32) Element {
	c.spinnerActive = true
	e := c.add(&vnode{kind: "custom", customKey: "spinner", custom: func() {
		ui.Spinner().Style(style.Width(style.Px(size)), style.Height(style.Px(size)))
	}})
	return e.Size(size, size)
}

// Lines 设置多行输入的最小/最大行高。
func (e Element) Lines(min, max int) Element {
	return e.MinHeight(float32(min) * 20)
}

// Attach 把元素锚定到父容器锚点(退出布局)。
func (e Element) Attach(at, self Anchor) Element {
	return e.attr(style.Position(style.Absolute), style.Attach(at, self))
}

// LayoutBounds 返回 retained 元素布局边界。
func (e Element) LayoutBounds() Rect { return e.Bounds() }

// Local 返回元素身份绑定的帧外状态(首次调用以 init 建)。
func Local[T any](e Element, name string, init func() T) *T {
	if e.c.locals == nil {
		e.c.locals = map[string]any{}
	}
	key := e.KeyID() + "|" + name
	if v, ok := e.c.locals[key]; ok {
		if p, ok := v.(*T); ok {
			return p
		}
	}
	v := init()
	e.c.locals[key] = &v
	return &v
}

// Jump 把动画值直接跳到 value(无动画口径)。
func (e Element) Jump(key any, value float32) float32 { return value }

// AnimateTo 返回目标值(替代件不做插值,抽屉直接到位;
// 关闭时 shown=0 立即回收,语义不变)。
func (e Element) AnimateTo(key any, target float32, a Animation) float32 {
	return target
}

// TranslatePercent 按百分比平移。
func (e Element) TranslatePercent(x, y float32) Element {
	return e.attr(style.TranslatePercent(x, y))
}
