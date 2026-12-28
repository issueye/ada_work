package mui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// inputState 是输入框的 retained 信号与外部 *string 的影子:
// 用户编辑经 OnChange 写回 *string 并回报 Changed;程序改写
// *string 时 syncFrom 同步进信号(不回报,不抢光标)。
type inputState struct {
	sig    *ui.Signal[string]
	shadow string
	target *string
}

func (c *Context) inputFor(key string, n *vnode) *inputState {
	if n.input == nil {
		return nil
	}
	in, ok := c.inputs[key]
	if !ok {
		in = &inputState{sig: ui.NewSignal(*n.input), shadow: *n.input, target: n.input}
		c.inputs[key] = in
	}
	in.target = n.input
	return in
}

func (in *inputState) syncFrom(n *vnode) {
	if n.input == nil {
		return
	}
	if *n.input != in.shadow {
		in.shadow = *n.input
		if in.sig.Peek() != *n.input {
			in.sig.Set(*n.input)
		}
	}
}

// renderInput 建 beta 原生输入框(TextInputBase/TextAreaBase 无样式,
// 外观由页面/kit 的样式属性决定)。
func (c *Context) renderInput(st *nodeState, n *vnode) ui.Element {
	in := c.inputFor(st.key, n)
	if in == nil {
		in = &inputState{sig: ui.NewSignal("")}
		c.inputs[st.key] = in
	}
	key := st.key
	onChange := func() {
		v := in.sig.Peek()
		if in.target != nil {
			*in.target = v
		}
		in.shadow = v
		c.pendingText[key] = v
		c.changed[key] = true
		if p := st.latest; p != nil && p.onChange != nil {
			p.onChange()
		}
		c.bump()
	}
	if st.kind == "textarea" {
		ta := ui.TextAreaBase(in.sig)
		ta.OnChange(onChange)
		ta.OnTextKey(func(k TextKey) bool {
			// 输入框聚焦时按键不冒泡到根,在这里收集全局快捷键。
			c.shortcuts[shortcutKey{k.Mods, k.Key}] = true
			p := st.latest
			if p != nil && p.onKey != nil {
				handled := p.onKey(k)
				// OnTextKey 可能改写文本(SetText):同步影子。
				if in.target != nil {
					*in.target = in.sig.Peek()
					in.shadow = in.sig.Peek()
				}
				c.bump()
				return handled
			}
			c.bump()
			return false
		})
		ta.OnPaste(func(text string) bool {
			p := st.latest
			if p != nil && p.onPaste != nil {
				handled := p.onPaste(text)
				c.bump()
				return handled
			}
			return false
		})
		ta.Placeholder(func() string {
			p := st.props.Get()
			if p == nil {
				return ""
			}
			return p.placeholder
		})
		return ta.Element
	}
	ti := ui.TextInputBase(in.sig)
	ti.OnChange(onChange)
	ti.OnSubmit(func() {
		c.submitted[key] = true
		if p := st.latest; p != nil && p.onSubmit != nil {
			p.onSubmit()
		}
		c.bump()
	})
	ti.OnTextKey(func(k TextKey) bool {
		c.shortcuts[shortcutKey{k.Mods, k.Key}] = true
		p := st.latest
		if p != nil && p.onKey != nil {
			handled := p.onKey(k)
			c.bump()
			return handled
		}
		c.bump()
		return false
	})
	ti.OnPaste(func(text string) bool {
		p := st.latest
		if p != nil && p.onPaste != nil {
			handled := p.onPaste(text)
			c.bump()
			return handled
		}
		return false
	})
	ti.Placeholder(func() string {
		p := st.props.Get()
		if p == nil {
			return ""
		}
		return p.placeholder
	})
	ti.Password(func() bool {
		p := st.props.Get()
		return p != nil && p.password
	})
	return ti.Element
}

// renderImage 建 beta Image(源变化时经 DynamicOn 重建)。
func (c *Context) renderImage(st *nodeState, n *vnode) ui.Element {
	el := ui.Box()
	el.Children(func() {
		ui.DynamicOn(func() string {
			p := st.props.Get()
			if p == nil || p.src == nil {
				return ""
			}
			w, h := ui.ImageSize(p.src)
			return p.key + "/" + ftoa(w) + "x" + ftoa(h)
		}, func(string) {
			p := st.latest
			if p == nil || p.src == nil {
				return
			}
			switch src := p.src.(type) {
			case *ui.Bitmap:
				ui.Image(src).Style(style.Width(style.Fill), style.Height(style.Fill))
			case *ui.SVG:
				ui.Image(src).Style(style.Width(style.Fill), style.Height(style.Fill))
			}
		})
	})
	return el
}

func ftoa(f float32) string {
	return itoa(int(f))
}

// bindBool 把 *bool 与 beta 开关信号双向同步(Checkbox/Switch:
// 切换占 OnClick 槽,click 由 OnChange 补发,同 ada_t 批 2 口径)。
func (c *Context) bindBool(st *nodeState, sig *ui.Signal[bool], get func(*vnode) *bool) {
	key := st.key
	shadow := false
	if p := st.latest; p != nil {
		if v := get(p); v != nil {
			shadow = *v
			sig.Set(shadow)
		}
	}
	ui.Effect(func() {
		p := st.props.Get()
		if p == nil {
			return
		}
		if v := get(p); v != nil && *v != shadow {
			shadow = *v
			sig.Set(shadow)
		}
	})
	// OnChange 在元素建好后挂:经 Effect 读元素句柄不便,直接用
	// signal 订阅模拟:值变化且与影子不同 = 用户切换。
	ui.Effect(func() {
		v := sig.Get()
		if v == shadow {
			return
		}
		shadow = v
		c.pendingBool[key] = v
		if p := st.latest; p != nil {
			if target := get(p); target != nil {
				*target = v
			}
			if p.onChange != nil {
				p.onChange()
			}
		}
		c.changed[key] = true
		c.clicked[key]++
		c.bump()
	})
}

// bindRadio 同步单选选中态。
func (c *Context) bindRadio(st *nodeState, sig *ui.Signal[bool]) {
	key := st.key
	shadow := false
	ui.Effect(func() {
		p := st.props.Get()
		if p == nil || p.radioEq == nil {
			return
		}
		// radioChecked 在 reconcile 求值:闭包不可比,折算成值
		// 才能参与 props 等值判定(批 C)。
		if v := p.radioChecked; v != shadow {
			shadow = v
			sig.Set(v)
		}
	})
	ui.Effect(func() {
		v := sig.Get()
		if !v || shadow {
			return
		}
		shadow = true
		if p := st.latest; p != nil && p.radioSet != nil {
			p.radioSet()
		}
		c.changed[key] = true
		c.clicked[key]++
		c.bump()
	})
}

// listWindowPage 是长列表上限分页的窗口/页大小(行,批 C)。
const listWindowPage = 300

// ListState 是消息列表的滚动状态(FollowEnd/Key/Label)。
type ListState struct {
	Key             func(row int) any
	Label           func(row int) string
	FollowEnd       bool
	FollowAnimation *Animation
	KeepOffset      bool

	scroll *ui.ScrollState
	// shown 是上限分页当前展开的行数(0=默认窗口)。
	shown int
}

// expandWindow 展开一页更早的行(上限分页的「显示更早」)。
func (s *ListState) expandWindow() {
	if s.shown < listWindowPage {
		s.shown = listWindowPage
	}
	s.shown += listWindowPage
}

func (s *ListState) scrollState() *ui.ScrollState {
	if s.scroll == nil {
		s.scroll = ui.NewScrollState()
	}
	return s.scroll
}

// AtEnd 报告列表是否滚在末尾。
func (s *ListState) AtEnd() bool {
	if s.scroll == nil {
		return true
	}
	return s.scroll.Y() >= s.scroll.MaxY()-4
}

// ScrollTo 滚到第 row 行(align Start/Center/End 近似为顶/中/底)。
func (s *ListState) ScrollTo(row int, align Align) {
	if s.scroll == nil {
		return
	}
	switch align {
	case End:
		s.scroll.ScrollTo(0, s.scroll.MaxY())
	case Center:
		s.scroll.ScrollTo(0, s.scroll.MaxY()/2)
	default:
		s.scroll.ScrollTo(0, 0)
	}
}

// ScrollToEnd 滚到末尾。
func (s *ListState) ScrollToEnd() {
	if s.scroll != nil {
		s.scroll.ScrollTo(0, s.scroll.MaxY())
	}
}

// List 描述 n 行(row(i) 建第 i 行),retained 侧为 ScrollView+列;
// 行身份由 ListState.Key 决定(无 Key 时按下标)。
//
// 长列表上限分页(批 C,选分页不选虚拟化):行是变高 markdown,
// 虚拟化要估高+滚动锚定,会打 FollowEnd/文本选择/消息级插件
// 槽位;分页只描述尾部窗口(默认 300 行),更早的行经顶部
// 「显示更早的消息」逐页展开,尾行恒在场,FollowEnd 不受影响。
// s 为 nil 时无处存展开量,全量描述(调用方自担)。
func List(c *Context, s *ListState, n int, row ...func(int)) Element {
	e := c.add(&vnode{kind: "list", list: s})
	if len(row) == 0 {
		return e
	}
	start := 0
	if s != nil {
		window := listWindowPage
		if s.shown > window {
			window = s.shown
		}
		if n > window {
			start = n - window
		}
	}
	e.Children(func() {
		if start > 0 {
			c.Key("mui-list-expand")
			btn := ButtonBase(c).Label("显示更早的消息").Row().Height(36).AlignItems(Center).Justify(Center).Cursor(CursorPointer)
			btn.Children(func() {
				Text(c, "显示更早的消息（还有 "+itoa(start)+" 条）")
			})
			if btn.Clicked() {
				s.expandWindow()
			}
		}
		for i := start; i < n; i++ {
			if s != nil && s.Key != nil {
				c.Key(s.Key(i))
			}
			// 每行一个透明容器承载身份与无障碍标签。
			r := Box(c)
			if s != nil && s.Label != nil {
				r.Label(s.Label(i))
			}
			r.Children(func() { row[0](i) })
		}
	})
	return e
}

// TabsParts 是页签条的部件句柄(kit/tabs 用)。
type TabsParts struct {
	Bar  Element
	List Element
}

// applyPendingBool 把用户切换的待定值回填到本帧绑定变量(只回填一次)。
func (c *Context) applyPendingBool(key string, on *bool) {
	if on == nil {
		return
	}
	if v, ok := c.pendingBool[key]; ok {
		*on = v
		delete(c.pendingBool, key)
	}
}

// applyPendingText 把用户编辑的待定文本回填到本帧绑定变量(只回填一次)。
func (c *Context) applyPendingText(key string, value *string) {
	if value == nil {
		return
	}
	if v, ok := c.pendingText[key]; ok {
		*value = v
		delete(c.pendingText, key)
	}
}
