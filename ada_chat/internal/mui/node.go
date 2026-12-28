package mui

import (
	"fmt"
	"reflect"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// vnode 是一帧描述里的一个节点:页面链式调用往它身上写属性,
// Children 往它下面挂子节点。帧末整棵树与 retained 状态对账。
type vnode struct {
	key   string
	kind  string // column/row/box/text/icon/image/button/scroll/list/input/textarea/checkbox/switch/radio/custom/overlay...
	text  string
	svg   *SVG
	src   ImageSource
	spans []Span

	attrs    []style.Attr
	label    string
	role     Role
	roleSet  bool
	disabled bool
	tooltip  string
	expanded *bool
	selected *bool
	checked  *bool

	children []*vnode

	// 输入类
	input       *string
	placeholder string
	password    bool
	multiline   bool
	submit      bool

	// 开关/单选
	boolVal  *bool
	radioVal any
	radioEq  func() bool
	radioSet func()
	// radioChecked 是 reconcile 时求值的 radioEq 结果:闭包不可比,
	// 折算成值才能参与 props 等值判定。
	radioChecked bool
	// *Snap 是 reconcile 时对绑定指针的取值快照:expanded/boolVal
	// 可能直指页面状态变量,两帧同指针解引用恒等,比快照才
	// 能发现外部改值(开关被程序拨动)。
	boolSnap, expandedSnap, selectedSnap, checkedSnap *bool

	// 列表
	list *ListState

	// 自定义 retained 构建(ada_tsx 插件槽、markdown、mermaid 等):
	// 首次挂载时调用一次,内部状态由构建方自己的 signal 维护。
	custom func()
	// customKey 变化时重建 custom 子树。
	customKey string

	// 事件回调(帧内注册,beta 回调时执行并 bump)
	onClick     func()
	onChange    func()
	onSubmit    func()
	onKey       func(TextKey) bool
	onPaste     func(string) bool
	menu        func(m *Menu)
	contextMenu func(m *Menu)

	passThrough  bool
	focusable    bool
	autoFocus    bool
	modal        bool
	dragWindow   bool
	maximizeBtn  bool
	selectable   bool
	unselectable bool
	followEnd    bool
	scrollState  *ui.ScrollState

	// 浮层
	overlay bool
	// popover:原生 ui.PopoverBase 的锚点身份/开合/定位/关闭回报。
	popAnchor  string
	popOpen    bool
	popPlace   ui.Placement
	popOnClose func()
}

// nodeState 是 retained 侧状态:beta 元素由 For 按 key 复用,
// props signal 驱动样式/文本/标签等绑定更新。
type nodeState struct {
	key  string
	kind string
	// props 只在渲染相关字段变化时下发(等值跳过,批 C):样式/
	// 标签/禁用/Effect 绑定读它,不变就不重跑。
	props *ui.Signal[*vnode]
	// latest 是最近一帧的描述,事件回调读它:闭包每帧新建,
	// 等值跳过 props 时回调仍须是本帧的(捕获值可能已变)。
	latest *vnode
	kids   *ui.Signal[[]*nodeState]
	el     ui.Element
	// 文本/图标信号(内容变化不重建元素)
	textSig *ui.Signal[string]
	svgSig  *ui.Signal[*SVG]
	// autoFocused:本次挂载已透传过 AutoFocus。props 每帧换新指针,
	// finish 的 Effect 每帧重跑,不守卫会每帧 el.AutoFocus() 抢焦点。
	autoFocused bool
}

func (c *Context) stateFor(key, kind string) *nodeState {
	if st, ok := c.states[key]; ok && st.kind == kind {
		return st
	}
	st := &nodeState{
		key:     key,
		kind:    kind,
		props:   ui.NewSignalFunc[*vnode](nil, func(a, b *vnode) bool { return a == b }),
		kids:    ui.NewSignalFunc[[]*nodeState](nil, func(a, b []*nodeState) bool { return sameStates(a, b) }),
		textSig: ui.NewSignal(""),
		svgSig:  ui.NewSignalFunc[*SVG](nil, func(a, b *SVG) bool { return a == b }),
	}
	c.states[key] = st
	return st
}

func sameStates(a, b []*nodeState) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// add 把新节点挂到当前栈顶(或根),分配身份 key。
func (c *Context) add(n *vnode) Element {
	parent := c.root
	if len(c.stack) > 0 {
		parent = c.stack[len(c.stack)-1]
	}
	idx := len(parent.children)
	if c.keySet {
		n.key = parent.key + "/" + n.kind + ":" + keyString(c.nextKey)
		c.keySet, c.nextKey = false, nil
	} else {
		n.key = fmt.Sprintf("%s/%s#%d", parent.key, n.kind, idx)
	}
	parent.children = append(parent.children, n)
	return Element{c: c, n: n}
}

// runFrame 跑一帧描述并对账。
func (c *Context) runFrame() {
	hadEvents := len(c.clicked)+len(c.changed)+len(c.submitted)+
		len(c.rightClicked)+len(c.doubleClicked)+len(c.dismissed)+
		len(c.shortcuts) > 0
	c.frameCount++
	c.pruneToasts()
	c.spinnerActive = false
	c.now = c.Now()
	c.seen = map[string]bool{}
	c.overlays = nil
	c.popSeq = nil
	root := &vnode{key: "root", kind: "column"}
	c.root = root
	c.stack = nil
	c.inFrame = true
	c.view(c)
	// 浮层挂在根末尾(盖住主内容)。
	for _, ov := range c.overlays {
		root.children = append(root.children, ov)
	}
	c.inFrame = false
	// retained 子树(Custom)内的焦点不进 c.focused:子树本帧消失
	// 且焦点在它里面时,对账前先记下,对账后同样把焦点还给根,
	// 否则焦点悬在已卸载元素上,后续 Focus() 请求会被焦点恢复
	// 顶掉(批 E 能力栏关抽屉后 Ctrl+K 聚焦搜索失效实证)。
	// c.seen 在 reconcile 里才填充,这里按描述树现收集本帧 key。
	described := map[string]bool{}
	var walk func(n *vnode)
	walk = func(n *vnode) {
		described[n.key] = true
		for _, ch := range n.children {
			walk(ch)
		}
	}
	walk(root)
	customLostFocus := false
	for k, st := range c.states {
		if k != "root" && !described[k] && st.kind == "custom" &&
			st.el.Valid() && st.el.FocusWithin() {
			customLostFocus = true
			break
		}
	}
	c.reconcile(c.stateFor("root", "column"), root)
	// 回收本帧未出现的节点状态(输入影子一并)。
	lostFocus := customLostFocus
	for k, st := range c.states {
		if k != "root" && !c.seen[k] {
			if c.focused[k] {
				lostFocus = true
				if st.kind == "input" || st.kind == "textarea" {
					// 聚焦的输入框被卸载时 OnFocus(false) 不会再来,
					// inputFocused 不清会让根 OnKey 永久吞掉快捷键。
					c.inputFocused = false
				}
			}
			delete(c.states, k)
			delete(c.inputs, k)
			delete(c.focusReq, k)
			delete(c.hovered, k)
			delete(c.pressed, k)
			delete(c.focused, k)
			delete(c.hoverQueried, k)
			delete(c.pressQueried, k)
		}
	}
	// 待聚焦目标迟迟不出现(请求后又被页面撤下):过期作废,
	// 免得它日后同 key 重新挂载时被陈旧请求抢走焦点。
	if c.pendingFocus != "" && !c.seen[c.pendingFocus] && c.frameCount > c.pendingFocusFrame {
		c.pendingFocus = ""
	}
	// 聚焦元素没了且没有新的聚焦目标:焦点还给根容器,否则
	// Esc/Ctrl+K 等全局快捷键无处投递(关能力抽屉、点菜单项
	// 进设置后都曾如此)。retained 子树内部重建(设置页切分类
	// 重建导航行)同样会让焦点悬空,故不只看 mui 节点回收:
	// 根内无焦点、不在原生浮层(弹窗/菜单/Popover)里、且无
	// mui 节点持焦时回收。已有元素接管焦点时不抢。
	if c.pendingFocus == "" && c.rootEl.Valid() && !c.rootEl.FocusWithin() &&
		(c.beta == nil || !c.beta.FocusInOverlay()) {
		anyFocused := false
		for k, in := range c.focused {
			// focused 表可能留着已卸载浮层项的陈旧 true(用户
			// 菜单点进设置即如此),以元素真实焦点为准。
			if in {
				if st, ok := c.states[k]; ok && st.el.Valid() && st.el.Focused() {
					anyFocused = true
					break
				}
			}
		}
		if !anyFocused && (lostFocus || c.frameCount > 1) {
			c.rootEl.Focus()
		}
	}
	// 事件回报只活一帧。
	clear(c.clicked)
	clear(c.rightClicked)
	clear(c.doubleClicked)
	clear(c.changed)
	clear(c.submitted)
	clear(c.dismissed)
	clear(c.shortcuts)
	c.keys = nil
	if hadEvents {
		// 事件在描述中途改了状态(如点「下一步」切页):本帧前半
		// 仍是旧状态描述,再跑一帧让整棵树与新状态一致。
		c.bump()
	}
}

// reconcile 把描述节点同步进 retained 状态(递归)。
// inheritLabel 把容器上的 Label 转给首个无标签的交互子控件:
// field.Input/TextArea 返回描边容器,页面在容器上 .Label(...),
// 点击应落在里面的输入框/开关上而不是被它盖住的容器。
func inheritLabel(n *vnode) {
	if n.label == "" && n.placeholder == "" && n.onPaste == nil &&
		n.onKey == nil && n.onChange == nil && n.onSubmit == nil {
		return
	}
	switch n.kind {
	case "row", "column", "box":
	default:
		return
	}
	var find func(*vnode) *vnode
	find = func(x *vnode) *vnode {
		for _, ch := range x.children {
			switch ch.kind {
			case "input", "textarea", "switch", "checkbox", "radio":
				if ch.label == "" {
					return ch
				}
				continue
			}
			// 子树根自带标签时不越过它抢里面的控件
			// (弹窗标题不能继承给名称输入框)。
			if ch.label != "" {
				continue
			}
			if got := find(ch); got != nil {
				return got
			}
		}
		return nil
	}
	if t := find(n); t != nil {
		if n.label != "" {
			t.label = n.label
			n.label = ""
		}
		if n.placeholder != "" && t.placeholder == "" {
			t.placeholder = n.placeholder
		}
		// 容器上的输入回调转给里面的输入框
		// (kit.TextArea 容器上挂 OnPaste/OnTextKey)。
		if t.onPaste == nil {
			t.onPaste = n.onPaste
		}
		if t.onKey == nil {
			t.onKey = n.onKey
		}
		if t.onChange == nil {
			t.onChange = n.onChange
		}
		if t.onSubmit == nil {
			t.onSubmit = n.onSubmit
		}
	}
}

// vnodeRenderEqual 判两帧描述的渲染相关字段是否等值(批 C):
// 等值则不下发 props,retained 侧样式/标签/禁用/角色 Effect
// 不重跑。回调闭包不参与比较(经 nodeState.latest 读本帧的),
// 只比存在性——PassThrough/菜单挂载看它。拿不准的字段
// (指针身份、图片源、列表状态)一律判不等,保守下发。
func vnodeRenderEqual(a, b *vnode) bool {
	if a.kind != b.kind || a.text != b.text || a.svg != b.svg ||
		a.label != b.label || a.role != b.role || a.roleSet != b.roleSet ||
		a.disabled != b.disabled || a.tooltip != b.tooltip ||
		a.placeholder != b.placeholder || a.password != b.password ||
		a.multiline != b.multiline || a.submit != b.submit ||
		a.customKey != b.customKey || a.radioChecked != b.radioChecked ||
		a.passThrough != b.passThrough || a.focusable != b.focusable ||
		a.autoFocus != b.autoFocus || a.modal != b.modal ||
		a.dragWindow != b.dragWindow || a.maximizeBtn != b.maximizeBtn ||
		a.selectable != b.selectable || a.unselectable != b.unselectable ||
		a.followEnd != b.followEnd || a.overlay != b.overlay ||
		a.popAnchor != b.popAnchor || a.popOpen != b.popOpen ||
		a.popPlace != b.popPlace {
		return false
	}
	if !boolPtrEqual(a.expandedSnap, b.expandedSnap) || !boolPtrEqual(a.selectedSnap, b.selectedSnap) ||
		!boolPtrEqual(a.checkedSnap, b.checkedSnap) || !boolPtrEqual(a.boolSnap, b.boolSnap) {
		return false
	}
	// 绑定指针身份变了要下发:bindBool 的 Effect 按指针读写,
	// 只比值会让它继续写旧变量。
	if a.input != b.input || a.boolVal != b.boolVal || a.list != b.list ||
		a.scrollState != b.scrollState || a.src != b.src {
		return false
	}
	if (a.onClick == nil) != (b.onClick == nil) ||
		(a.onChange == nil) != (b.onChange == nil) ||
		(a.onSubmit == nil) != (b.onSubmit == nil) ||
		(a.onKey == nil) != (b.onKey == nil) ||
		(a.onPaste == nil) != (b.onPaste == nil) ||
		(a.menu == nil) != (b.menu == nil) ||
		(a.contextMenu == nil) != (b.contextMenu == nil) ||
		(a.custom == nil) != (b.custom == nil) ||
		(a.radioEq == nil) != (b.radioEq == nil) {
		return false
	}
	if len(a.spans) != len(b.spans) || len(a.attrs) != len(b.attrs) {
		return false
	}
	for i := range a.spans {
		if a.spans[i] != b.spans[i] {
			return false
		}
	}
	for i := range a.attrs {
		// 普通属性是值编码,== 即等值;束/状态属性持有新分配
		// 指针,== 不等时 DeepEqual 兜底,仍不等就保守下发。
		if a.attrs[i] != b.attrs[i] && !reflect.DeepEqual(a.attrs[i], b.attrs[i]) {
			return false
		}
	}
	return true
}

func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (c *Context) reconcile(st *nodeState, n *vnode) {
	c.seen[st.key] = true
	inheritLabel(n)
	if n.radioEq != nil {
		n.radioChecked = n.radioEq()
	}
	snap := func(p *bool) *bool {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	n.boolSnap, n.expandedSnap = snap(n.boolVal), snap(n.expanded)
	n.selectedSnap, n.checkedSnap = snap(n.selected), snap(n.checked)
	c.stats.nodes++
	st.latest = n
	if old := st.props.Peek(); old != nil && vnodeRenderEqual(old, n) {
		// 等值跳过:retained 绑定(样式/标签/Effect)不重跑;
		// 回调经 latest 仍读本帧闭包,子节点照常递归对账。
		c.stats.propsSkip++
	} else {
		c.stats.propsSet++
		st.props.Set(n)
	}
	if st.textSig.Peek() != n.text {
		st.textSig.Set(n.text)
	}
	if st.svgSig.Peek() != n.svg {
		st.svgSig.Set(n.svg)
	}
	// 输入同步:外部 *string 被程序改写时同步进信号(用户编辑走 OnChange)。
	if n.input != nil {
		if in := c.inputFor(st.key, n); in != nil {
			in.syncFrom(n)
		}
	}
	kids := make([]*nodeState, 0, len(n.children))
	for _, ch := range n.children {
		cst := c.stateFor(ch.key, ch.kind)
		kids = append(kids, cst)
		c.reconcile(cst, ch)
	}
	if !sameStates(st.kids.Peek(), kids) {
		st.kids.Set(kids)
	}
}

// renderKids 在容器元素内挂 For(按 key+kind 复用)。
func (c *Context) renderKids(st *nodeState) {
	ui.For(st.kids, func(k *nodeState) string { return k.key + "|" + k.kind }, func(k *nodeState) {
		c.renderNode(k)
	})
}

// renderNode 建 retained 元素(只在 key 首次出现时跑)。
func (c *Context) renderNode(st *nodeState) {
	n := st.latest
	if n == nil {
		n = &vnode{kind: st.kind}
	}
	var el ui.Element
	switch st.kind {
	case "text":
		el = ui.Text(st.textSig)
	case "richtext":
		el = ui.Spans(func() []ui.Span {
			p := st.props.Get()
			if p == nil {
				return nil
			}
			out := make([]ui.Span, len(p.spans))
			for i, sp := range p.spans {
				attrs := []style.Attr{style.TextColor(sp.Color)}
				if sp.Weight > 0 {
					attrs = append(attrs, style.FontWeight(style.Weight(sp.Weight)))
				}
				if sp.Background.IsSet() {
					attrs = append(attrs, style.Background(sp.Background))
				}
				if sp.Radius > 0 {
					attrs = append(attrs, style.Radius(sp.Radius))
				}
				out[i] = ui.Span{Text: sp.Text, Style: style.Of(attrs...)}
			}
			return out
		})
	case "icon":
		el = ui.Icon(st.svgSig)
	case "image":
		el = c.renderImage(st, n)
	case "button":
		// beta ButtonBase 无外观,带横排居中+NoShrink 默认(与旧 mygo
		// 同义);页面 Style 合并其上,显式 .Column() 仍可覆盖方向。
		// 裸 Box 默认纵向会让图标+文字按钮上下堆叠溢出。
		el = ui.ButtonBase()
		el.Children(func() { c.renderKids(st) })
	case "scroll", "list":
		el = ui.ScrollView()
		if n.list != nil {
			el = el.TrackScroll(n.list.scrollState())
			if n.list.FollowEnd {
				el = el.FollowEnd()
			}
		}
		if n.scrollState != nil {
			el = el.TrackScroll(n.scrollState)
		}
		if n.followEnd {
			el = el.FollowEnd()
		}
		el.Children(func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() { c.renderKids(st) })
		})
	case "input", "textarea":
		el = c.renderInput(st, n)
	case "checkbox":
		sig := ui.NewSignal(false)
		el = ui.Checkbox(sig, "")
		c.bindBool(st, sig, func(p *vnode) *bool { return p.boolVal })
		el.Children(func() { c.renderKids(st) })
	case "switch":
		sig := ui.NewSignal(false)
		el = ui.Switch(sig, "")
		c.bindBool(st, sig, func(p *vnode) *bool { return p.boolVal })
		el.Children(func() { c.renderKids(st) })
	case "radio":
		sig := ui.NewSignal(false)
		// 视觉由页面自绘:子节点必须挂上 retained 树(皮肤格/色点勾/
		// 图标选择器都靠它),尺寸由页面 attrs 定,不写死 18x18 裁掉内容。
		el = ui.CheckboxBase(sig).Style(style.MinWidth(style.Px(18)), style.MinHeight(style.Px(18)))
		c.bindRadio(st, sig)
		el.Children(func() { c.renderKids(st) })
	case "custom":
		el = ui.Box()
		el.Children(func() {
			ui.DynamicOn(func() string {
				p := st.props.Get()
				if p == nil {
					return ""
				}
				return p.customKey
			}, func(string) {
				p := st.latest
				if p != nil && p.custom != nil {
					p.custom()
				}
			})
		})
	case "popover":
		// 占位零尺寸元素:真面板由原生 layer 呈现,不占布局。
		el = ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0),
			style.Width(style.Px(0)), style.Height(style.Px(0)))
		c.mountPopover(st)
	case "overlay":
		el = ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
		el.Children(func() { c.renderKids(st) })
	case "row":
		el = ui.Row()
		el.Children(func() { c.renderKids(st) })
	case "spacer":
		el = ui.Spacer()
	default: // column/box
		el = ui.Column()
		el.Children(func() { c.renderKids(st) })
	}
	st.el = el
	c.finish(st, el)
}

// finish 挂样式绑定、标签/角色/禁用与事件回调。
func (c *Context) finish(st *nodeState, el ui.Element) {
	if c.pendingFocus == st.key {
		// Focus() 请求时元素还没挂载:现在建好了,布局前聚焦。
		c.pendingFocus = ""
		st.autoFocused = true
		el.AutoFocus()
	}
	el.Style(style.Dynamic(func() style.Attr {
		p := st.props.Get()
		// beta Row 默认交叉轴居中,旧 mygo 是 Stretch:侧栏面板行
		// 不拉伸会让整列塌成内容高并居中。默认 Stretch,页面
		// AlignItems 显式覆盖(后写的 attr 胜)。
		base := []style.Attr{style.Align(style.Stretch), style.Justify(style.Start)}
		if st.kind == "input" || st.kind == "textarea" {
			// beta 裸输入框无固有高,行内居中时塌成 0 点不中。
			base = append(base, style.MinHeight(style.Px(20)))
		}
		if p == nil || len(p.attrs) == 0 {
			return style.Of(base...)
		}
		return style.Of(append(base, p.attrs...)...)
	}))
	el.Label(func() string {
		p := st.props.Get()
		if p == nil {
			return ""
		}
		return p.label
	})
	el.Disabled(func() bool {
		p := st.props.Get()
		return p != nil && p.disabled
	})
	el.Tooltip(func() string {
		p := st.props.Get()
		if p == nil {
			return ""
		}
		return p.tooltip
	})
	// 角色/展开/选中等在挂载时按首帧 props 设置,变化经 Effect 同步。
	ui.Effect(func() {
		p := st.props.Get()
		if p == nil {
			return
		}
		if p.roleSet {
			el.Role(p.role)
		}
		if p.expanded != nil {
			el.Expanded(*p.expanded)
		}
		if p.selected != nil {
			el.Selected(*p.selected)
			el.AccessSelected(*p.selected)
		}
		if p.checked != nil {
			el.Checked(*p.checked)
		}
		if p.modal {
			el.Modal()
		}
		if p.dragWindow {
			el.DragWindow()
		}
		if p.maximizeBtn {
			el.MaximizeButton()
		}
		if p.selectable {
			el.Selectable()
		}
		if p.unselectable {
			el.Unselectable()
		}
		if p.focusable {
			el.Focusable()
		}
		if p.autoFocus && !st.autoFocused {
			// 只透传本次挂载的第一次:Effect 随 props 每帧重跑,
			// beta AutoFocus 每次调用都排队聚焦,透传即每帧抢焦点。
			st.autoFocused = true
			el.AutoFocus()
		}
	})
	key := st.key
	// 开关/单选/输入的 OnClick 槽被 beta 控件自身占用(切换/聚焦),
	// 覆盖会让它点不动;click 由 bindBool/bindRadio 的变化补发。
	// DragWindow 句柄在 beta 里只在 flags 恰为 dragWindow 时才拖窗:
	// 绑了 OnClick/OnPress 会多出 clickable 标记,拖拽永远不触发。
	dragOnly := false
	if n := st.latest; n != nil && n.dragWindow {
		dragOnly = true
	}
	if !dragOnly && st.kind != "checkbox" && st.kind != "switch" && st.kind != "radio" &&
		st.kind != "input" && st.kind != "textarea" {
		el.OnClick(func() {
			p := st.latest
			if p != nil && p.disabled {
				return
			}
			c.clicked[key]++
			if p != nil && p.onClick != nil {
				p.onClick()
			}
			c.bump()
		})
	}
	el.OnHover(func(in bool) {
		if c.hovered[key] != in {
			c.hovered[key] = in
			// 没查过 Hovered 的节点外观不依赖悬停态,不为它
			// 重跑全帧描述(批 C);状态照记,日后查询读得到。
			if c.hoverQueried[key] {
				c.stats.hoverBump++
				c.bump()
			}
		}
	})
	if !dragOnly {
		el.OnPress(func(down bool) {
			if c.pressed[key] != down {
				c.pressed[key] = down
				if c.pressQueried[key] {
					c.stats.pressBump++
					c.bump()
				}
			}
		})
	}
	el.OnFocus(func(in bool) {
		if st.kind == "input" || st.kind == "textarea" {
			c.inputFocused = in
		}
		if c.focused[key] != in {
			c.focused[key] = in
			c.bump()
		}
	})
	el.PassThrough(func() bool {
		p := st.latest
		if p == nil {
			return true
		}
		if p.passThrough {
			return true
		}
		if p.dragWindow {
			return false
		}
		if c.clickable[key] {
			return false
		}
		// 只有显式可点(按钮/角色按钮/注册了 onClick/菜单)的节点吃点击,
		// 普通容器穿透,避免内层布局吞掉外层按钮的点击。
		switch p.kind {
		case "button", "input", "textarea", "checkbox", "switch", "radio", "scroll", "list":
			return false
		}
		if p.onClick != nil || p.menu != nil || p.contextMenu != nil {
			return false
		}
		if p.roleSet && (p.role == RoleButton || p.role == RoleMenuItem || p.role == RoleTab || p.role == RoleCheckBox || p.role == RoleRadio || p.role == RoleSwitch || p.role == RoleLink) {
			return false
		}
		return true
	})
	// 右键/上下文菜单:beta ContextMenu/Menu 占 OnMenuPress 槽,
	// 不能再挂自己的 OnMenuPress 覆盖(菜单打不开)。
	if n := st.latest; n != nil && n.contextMenu != nil {
		el.ContextMenu(func(m *ui.Menu) {
			p := st.latest
			if p != nil && p.contextMenu != nil {
				p.contextMenu(&Menu{m: m, c: c})
			}
		})
	} else if n := st.latest; n != nil && n.menu != nil {
		el.Menu(func(m *ui.Menu) {
			p := st.latest
			if p != nil && p.menu != nil {
				p.menu(&Menu{m: m, c: c})
			}
		})
	} else {
		el.OnMenuPress(func(at ui.Point) {
			c.rightClicked[key] = true
			c.bump()
		})
	}
	// 键盘:聚焦元素上的按键收集为快捷键/文本键回报。输入框的
	// OnKey 槽是 beta 文本编辑占用,覆盖会打不进字;快捷键冒泡到根。
	if st.kind != "input" && st.kind != "textarea" {
		el.OnKey(func(ev ui.KeyEvent) bool {
			if st.kind == "button" && (ev.Key == ui.KeyEnter || ev.Key == ui.KeySpace) {
				p := st.latest
				if p == nil || !p.disabled {
					c.clicked[key]++
					if p != nil && p.onClick != nil {
						p.onClick()
					}
					c.bump()
					return true
				}
			}
			// 快捷键只在根 OnKey 收集:每个祖先都收集会让同一次
			// 按键在多帧里重复回报(Esc 清搜索又退出设置)。
			return false
		})
	}
}

// showMenu 记录右键菜单构建函数;菜单本体已由元素 Menu 挂载呈现,
// 这里只保留记录供测试/诊断。
func (c *Context) showMenu(build func(m *Menu)) { c.pendingMenu = build }

func reflectEqual(a, b any) bool { return reflect.DeepEqual(a, b) }

var _ = fmt.Sprintf
