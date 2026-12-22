// Package mygoui 把 widget 树重放为 mygo 原生控件(GPU 绘制,无 webview)。
//
// 线程模型:
//   - rt 渲染桥在 loop goroutine 上 Apply 最新树(本包存引用 + Invalidate);
//   - mygo 主线程每帧调用 view:把当前树同步重放为 ui.* 调用(immediate mode);
//   - Clicked()/输入变化在本帧检测,经 Dispatch 回传 rt(跨 goroutine 投递)。
//
// 输入绑定(a-model):后端持有每绑定键的 *string/*bool/*float64(跨帧稳定);
// 每帧先检测用户编辑(回传事件),再同步 JS 值(无未上报编辑时)。
package mygoui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/oneo-me/onevra/source/components"

	"github.com/issueye/ada_t/backend"
	"github.com/issueye/ada_t/internal/colorval"
	"github.com/issueye/ada_t/lobe"
	"github.com/issueye/ada_t/widget"
)

// Backend 是 mygo 原生渲染后端。
type Backend struct {
	mu          sync.Mutex
	trees       map[string]*widget.Node
	dispatch    backend.DispatchFunc
	toastSource func(winID string) []string // 每帧取走待显示 toast(nil 忽略)
	lobeOn      bool                        // 每帧应用 lobe-mygo 原生主题
	lobeTheme   *lobe.Theme                 // nil 用 lobe.Default()
}

// Option 配置 Backend(保持 New() 无参调用不变)。
type Option func(*Backend)

// WithLobeTheme 指定 lobe-mygo 主题(默认开启 lobe 原生主题,这里换自定义配置)。
func WithLobeTheme(t *lobe.Theme) Option {
	return func(b *Backend) { b.lobeOn = true; b.lobeTheme = t }
}

// WithoutLobeTheme 关闭 lobe-mygo 原生主题,交回 mygo 默认主题或宿主自行 SetTheme。
func WithoutLobeTheme() Option {
	return func(b *Backend) { b.lobeOn = false }
}

// New 创建 mygo 后端。
//
// 默认开启 lobe-mygo 视觉(每帧应用 Lobe UI 原生主题,明/暗跟随系统);
// 用 mygoui.WithoutLobeTheme() 关闭,或 mygoui.WithLobeTheme(...) 换自定义主题。
func New(opts ...Option) *Backend {
	b := &Backend{trees: map[string]*widget.Node{}, lobeOn: true}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	return b
}

// SetToastSource 注入 toast 来源:重放帧时按窗口取走待显示的提示文案
// (App 会把它接到 rt 的 toast 队列上)。
func (b *Backend) SetToastSource(fn func(winID string) []string) {
	b.mu.Lock()
	b.toastSource = fn
	b.mu.Unlock()
}

// SetDispatch 注入事件回传(backend.Dispatcher)。
func (b *Backend) SetDispatch(fn backend.DispatchFunc) {
	b.mu.Lock()
	b.dispatch = fn
	b.mu.Unlock()
}

// windowReg 保存已创建的原生窗口,供 Apply 请求重绘。
var (
	regMu     sync.Mutex
	windowReg = map[string]*mygo.Window{}
)

// Apply 保存窗口最新树并请求重绘(Invalidate 协程安全)。
// tree == nil 表示窗口已移除:删除树与注册,并关闭原生窗口
// (契约见 backend.Backend.Apply;rt.UnmountWindow 会发 nil 树)。
func (b *Backend) Apply(winID string, tree *widget.Node) {
	b.mu.Lock()
	if tree == nil {
		delete(b.trees, winID)
	} else {
		b.trees[winID] = tree
	}
	b.mu.Unlock()
	regMu.Lock()
	w := windowReg[winID]
	if tree == nil {
		delete(windowReg, winID)
	}
	regMu.Unlock()
	if w == nil {
		return
	}
	if tree == nil {
		w.Close()
		return
	}
	w.Invalidate()
}

// Run 启动 mygo 应用并阻塞(占主线程)。
func (b *Backend) Run(wins []backend.WindowSpec) error {
	inputs := map[string]*winInput{}
	for _, w := range wins {
		inputs[w.ID] = newWinInput()
	}

	fire := func(winID, hid string, payload any) {
		b.mu.Lock()
		fn := b.dispatch
		b.mu.Unlock()
		if fn != nil {
			fn(winID, hid, payload)
		}
	}

	mygo.App.WhenReady(func() {
		for _, w := range wins {
			in := inputs[w.ID]
			id := w.ID
			view := func(c *ui.Context) {
				b.mu.Lock()
				tree := b.trees[id]
				src := b.toastSource
				lobeOn := b.lobeOn
				lobeTheme := b.lobeTheme
				b.mu.Unlock()
				if lobeOn {
					// lobe-mygo 原生主题:帧起始应用,明/暗跟随系统外观。
					if lobeTheme == nil {
						lobeTheme = lobe.Default()
					}
					lobeTheme.ApplyNative(c)
				}
				if tree == nil {
					ui.Text(c, "…").Center()
					return
				}
				replay(c, tree, id, in, fire)
				// 组件 ctx.toast 入队的提示:帧末下发(几秒自动消失)
				if src != nil {
					for _, msg := range src(id) {
						c.Toast(msg)
					}
				}
			}
			win := mygo.NewWindow(mygo.WindowOptions{
				Title:           w.Title,
				Width:           w.Width,
				Height:          w.Height,
				BackgroundColor: w.BackgroundColor,
				Content:         ui.View(view),
			})
			regMu.Lock()
			windowReg[w.ID] = win
			regMu.Unlock()
		}
	})
	return mygo.App.Run()
}

// Stop 请求退出 mygo 主循环。
func (b *Backend) Stop() error {
	mygo.App.Quit()
	return nil
}

// —— 输入绑定状态(a-model 双向同步) ——

type winInput struct {
	mu      sync.Mutex
	texts   map[string]*string
	nums    map[string]*float64
	bools   map[string]*bool
	idxs    map[string]*int
	f32s    map[string]*float32
	lists   map[string]*ui.ListState
	scrolls map[string]*ui.ScrollState
	pops    map[string]*bool
	sText   map[string]string
	sNum    map[string]float64
	sBool   map[string]bool
	sIdx    map[string]int
	sF32    map[string]float32
	sPop    map[string]bool
	// images 缓存已解码的 <Image> 位图：同节点同 src 不重复解码，替换/淘汰时释放旧像素。
	images   map[string]*cachedImage
	imageSeq int64
}

func newWinInput() *winInput {
	return &winInput{
		texts: map[string]*string{}, nums: map[string]*float64{}, bools: map[string]*bool{},
		idxs: map[string]*int{}, f32s: map[string]*float32{}, lists: map[string]*ui.ListState{},
		scrolls: map[string]*ui.ScrollState{},
		pops:    map[string]*bool{},
		sText:   map[string]string{}, sNum: map[string]float64{}, sBool: map[string]bool{},
		sIdx: map[string]int{}, sF32: map[string]float32{}, sPop: map[string]bool{},
		images: map[string]*cachedImage{},
	}
}

// scrollState 按 scroll-key 跨帧保留滚动偏移，供 follow-end 自动跟到末尾。
func (w *winInput) scrollState(key string) *ui.ScrollState {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.scrolls[key]
	if s == nil {
		s = &ui.ScrollState{}
		w.scrolls[key] = s
	}
	return s
}

// syncText 取文本绑定指针;先回报用户编辑,再同步 JS 值。
func (w *winInput) syncText(key, jsVal string, report func(any)) *string {
	w.mu.Lock()
	defer w.mu.Unlock()
	ptr, ok := w.texts[key]
	if !ok {
		s := jsVal
		w.texts[key] = &s
		w.sText[key] = jsVal
		return &s
	}
	cur := *ptr
	shadow := w.sText[key]
	if cur != shadow {
		w.sText[key] = cur
		if report != nil {
			report(map[string]any{"value": cur})
		}
		return ptr
	}
	if jsVal != shadow {
		*ptr = jsVal
		w.sText[key] = jsVal
	}
	return ptr
}

func (w *winInput) syncNum(key string, jsVal float64, report func(any)) *float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	ptr, ok := w.nums[key]
	if !ok {
		s := jsVal
		w.nums[key] = &s
		w.sNum[key] = jsVal
		return &s
	}
	cur := *ptr
	shadow := w.sNum[key]
	if cur != shadow {
		w.sNum[key] = cur
		if report != nil {
			report(map[string]any{"value": cur})
		}
		return ptr
	}
	if jsVal != shadow {
		*ptr = jsVal
		w.sNum[key] = jsVal
	}
	return ptr
}

func (w *winInput) syncBool(key string, jsVal bool, report func(any)) *bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	ptr, ok := w.bools[key]
	if !ok {
		s := jsVal
		w.bools[key] = &s
		w.sBool[key] = jsVal
		return &s
	}
	cur := *ptr
	shadow := w.sBool[key]
	if cur != shadow {
		w.sBool[key] = cur
		if report != nil {
			report(map[string]any{"value": cur})
		}
		return ptr
	}
	if jsVal != shadow {
		*ptr = jsVal
		w.sBool[key] = jsVal
	}
	return ptr
}

// syncPopover 取 Popover 的开关指针。它和 a-model 布尔不同:开合由原生
// 弹层改变(点锚点、点外部、Esc),JS 侧的 open 只是初始/外部控制值;
// 因此只有 JS 值相对上一帧发生变化时才覆盖本地指针,否则用户刚打开
// 的弹层会被一帧后到达的旧值关掉。
func (w *winInput) syncPopover(key string, jsVal bool, has bool) *bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	ptr, ok := w.pops[key]
	if !ok {
		s := jsVal
		w.pops[key] = &s
		if has {
			w.sPop[key] = jsVal
		}
		return &s
	}
	if has {
		if old, seen := w.sPop[key]; !seen || old != jsVal {
			*ptr = jsVal
			w.sPop[key] = jsVal
		}
	}
	return ptr
}

// syncIdx 是 Segmented 的整数选择绑定(镜像 syncBool 的双向语义)。
func (w *winInput) syncIdx(key string, jsVal int, report func(any)) *int {
	w.mu.Lock()
	defer w.mu.Unlock()
	ptr, ok := w.idxs[key]
	if !ok {
		s := jsVal
		w.idxs[key] = &s
		w.sIdx[key] = jsVal
		return &s
	}
	cur := *ptr
	shadow := w.sIdx[key]
	if cur != shadow {
		w.sIdx[key] = cur
		if report != nil {
			report(map[string]any{"value": cur})
		}
		return ptr
	}
	if jsVal != shadow {
		*ptr = jsVal
		w.sIdx[key] = jsVal
	}
	return ptr
}

// —— 重放 ——

// replay 重放一个节点为新帧的原生控件;新增实例标记(siv)滚入视野。
func replay(c *ui.Context, n *widget.Node, winID string, in *winInput, fire backend.DispatchFunc) {
	el := replayEl(c, n, winID, in, fire)
	if n.ScrollIntoView {
		el = el.ScrollIntoView()
	}
	_ = el
}

func replayEl(c *ui.Context, n *widget.Node, winID string, in *winInput, fire backend.DispatchFunc) ui.Element {
	switch n.Tag {
	case "Popover":
		// 两个子节点:第一个是锚点,第二个是弹层面板。开合由 mygo 原生
		// PopoverBase 管理(点锚点/点外部/Esc);JS 的 open 只做初始值和
		// 外部控制,变化通过 change 事件回传。
		if len(n.Children) != 2 {
			return applyLayout(ui.Column(c), n.Props)
		}
		anchor := replayEl(c, n.Children[0], winID, in, fire)
		openProp, hasOpen := n.Props["open"].(bool)
		ptr := in.syncPopover(n.ID, openProp, hasOpen)
		wasOpen := *ptr
		// Onevra Popover 由应用负责触发开合:点击锚点后翻转本地状态,
		// 同一帧就能看到面板;点外部/Esc 由 Onevra 自己把 *ptr 置回 false。
		if anchor.Clicked() {
			*ptr = !*ptr
		}
		panel := components.Popover(c, anchor, ptr, func(panel ui.Element) {
			replay(c, n.Children[1], winID, in, fire)
		})
		if wasOpen != *ptr {
			fireEvent(n, winID, "change", map[string]any{"open": *ptr}, fire)
		}
		return panel
	case "Column", "Row":
		var el ui.Element
		if n.Tag == "Column" {
			el = ui.Column(c)
		} else {
			el = ui.Row(c)
		}
		el = applyLayout(el, n.Props)
		el = applyA11y(el, n.Props)
		if propBool(n.Props, "drag-window") {
			el = el.DragWindow()
		}
		stagger, _ := propFloat(n.Props, "stagger")
		reverse := strings.EqualFold(stringOf(n.Props["stagger-from"]), "end")
		el.Children(func() {
			for i, ch := range n.Children {
				replay(c, withStagger(ch, i, len(n.Children), stagger, reverse), winID, in, fire)
			}
		})
		// 只有显式绑定 click 的容器才注册可点击命中。若无条件调用 Clicked(),
		// 每个布局容器都会成为最内层命中目标,吞掉外层容器的点击
		// (如 Sidebar 的会话行:Row[click] > Column > Text)。
		if n.Events["click"] != "" && el.Clicked() {
			fireClick(n, winID, fire)
		}
		return el
	case "Text":
		// 所有 ada_t TSX 组件的文本、图标与按钮走 Onevra 对应组件;宿主/插件主题里的
		// 颜色、字号、字重与点击事件语义仍通过 Element 上的覆盖保持。
		el := components.Text(c, n.Text()).Element
		if v, ok := propFloat(n.Props, "font-size"); ok {
			el = el.FontSize(float32(v))
		}
		if propBool(n.Props, "bold") {
			el = el.Bold()
		}
		if v, ok := propFloat(n.Props, "font-weight"); ok {
			el = el.FontWeight(int(v))
		}
		if propBool(n.Props, "italic") {
			el = el.Italic()
		}
		if propBool(n.Props, "underline") {
			el = el.Underline()
		}
		if v, ok := n.Props["color"].(string); ok {
			c := parseColor(v)
			if a, ok := animFor(n.Props, true); ok {
				c = el.AnimateColor("color", c, a)
			}
			el = el.TextColor(c)
		}
		if v, ok := n.Props["hover-color"].(string); ok && el.Hovered() {
			c := parseColor(v)
			if a, ok := animFor(n.Props, true); ok {
				c = el.AnimateColor("color", c, a)
			}
			el = el.TextColor(c)
		}
		// align 对 Text 是行内文本对齐(TextAlign);applyLayout 的 AlignItems
		// 是子项对齐,对没有子节点的 Text 无效。
		if v, ok := n.Props["align"].(string); ok {
			el = el.TextAlign(parseAlign(v))
		}
		if propBool(n.Props, "single-line") {
			el = el.SingleLine()
		}
		if v, ok := propFloat(n.Props, "max-lines"); ok && v > 0 {
			el = el.MaxLines(int(v))
		}
		if v, ok := propFloat(n.Props, "line-height"); ok {
			el = el.LineHeight(float32(v))
		}
		return applyLayout(el, n.Props)
	case "Markdown":
		src, _ := n.Props["text"].(string)
		size := float32(0)
		if v, ok := propFloat(n.Props, "font-size"); ok {
			size = float32(v)
		}
		return applyLayout(renderTSXMarkdown(c, src, size), n.Props)
	case "Icon":
		svg := iconByName(n.Props["name"])
		if svg == nil {
			return applyLayout(ui.Text(c, ""), n.Props)
		}
		el := components.Icon(c, svg)
		if v, ok := propFloat(n.Props, "size"); ok {
			el = el.FontSize(float32(v))
		} else if v, ok := propFloat(n.Props, "font-size"); ok {
			el = el.FontSize(float32(v))
		}
		if v, ok := n.Props["color"].(string); ok {
			c := parseColor(v)
			if a, ok := animFor(n.Props, true); ok {
				c = el.AnimateColor("color", c, a)
			}
			el = el.TextColor(c)
		}
		if v, ok := n.Props["hover-color"].(string); ok && el.Hovered() {
			c := parseColor(v)
			if a, ok := animFor(n.Props, true); ok {
				c = el.AnimateColor("color", c, a)
			}
			el = el.TextColor(c)
		}
		return applyLayout(el, n.Props)
	case "Image":
		src, _ := n.Props["src"].(string)
		if strings.TrimSpace(src) == "" {
			return applyLayout(ui.Text(c, "[无预览画面]").FontSize(12), n.Props)
		}
		bmp, err := in.imageBitmap(n.ID, src)
		if err != nil {
			el := ui.Text(c, "[图片无法显示]").FontSize(12).TextColor(ui.RGB(180, 68, 76))
			return applyLayout(el, n.Props)
		}
		el := components.Image(c, bmp)
		if label, _ := n.Props["label"].(string); label != "" {
			el = el.Label(label)
		}
		switch strings.ToLower(strings.TrimSpace(strProp(n.Props, "fit"))) {
		case "cover":
			el = el.Fit(ui.Cover)
		case "fill", "fill-box":
			el = el.Fit(ui.FillBox)
		default:
			el = el.Fit(ui.Contain)
		}
		return applyLayout(el, n.Props)
	case "Button":
		el := applyLayout(components.Button(c, n.Text(), components.ButtonOutline), n.Props)
		if el.Clicked() {
			fireClick(n, winID, fire)
		}
		return el
	case "PrimaryButton":
		el := applyLayout(components.Button(c, n.Text(), components.ButtonPrimary), n.Props)
		if el.Clicked() {
			fireClick(n, winID, fire)
		}
		return el
	case "TextInput":
		key := modelKeyOr(n, "text:")
		jsVal := strProp(n.Props, "value")
		ptr := in.syncText(key, jsVal, func(p any) { fireEvent(n, winID, "input", p, fire) })
		el := components.TextBox(c, ptr, components.TextBoxOptions{})
		if v, ok := n.Props["placeholder"].(string); ok {
			el = el.Placeholder(v)
		}
		el = applyLayout(el, n.Props)
		// 回车提交(a-on:submit):Submitted 是本帧内的查询
		if el.Submitted() {
			fireEvent(n, winID, "submit", map[string]any{"value": *ptr}, fire)
		}
		return el
	case "NumberInput":
		key := modelKeyOr(n, "num:")
		lo, hi, step := 0.0, 100.0, 1.0
		if v, ok := propFloat(n.Props, "min"); ok {
			lo = v
		}
		if v, ok := propFloat(n.Props, "max"); ok {
			hi = v
		}
		if v, ok := propFloat(n.Props, "step"); ok {
			step = v
		}
		ptr := in.syncNum(key, numProp(n.Props, "value"), func(p any) { fireEvent(n, winID, "input", p, fire) })
		// ada_t 的 NumberInput 与 Stepper 都是数值编辑器:Onevra 用
		// NumberInput(可拖动、可步进)替代 MyGo 的两种旧控件。
		return applyLayout(components.NumberInput(c, ptr, lo, hi, step).Element, n.Props)
	case "Switch":
		key := modelKeyOr(n, "bool:")
		ptr := in.syncBool(key, propBool(n.Props, "checked"), func(p any) { fireEvent(n, winID, "change", p, fire) })
		return components.Switch(c, ptr, n.Text(), components.SwitchOptions{HideLabel: true})
	case "Checkbox":
		key := modelKeyOr(n, "bool:")
		ptr := in.syncBool(key, propBool(n.Props, "checked"), func(p any) { fireEvent(n, winID, "change", p, fire) })
		return components.Checkbox(c, ptr, n.Text())
	case "Progress":
		return applyLayout(components.Progress(c, numProp(n.Props, "value")), n.Props)
	case "Slider":
		// 数值滑杆:拖动经 Changed 帧查询回传 input 事件
		key := modelKeyOr(n, "num:")
		lo, hi := 0.0, 100.0
		if v, ok := propFloat(n.Props, "min"); ok {
			lo = v
		}
		if v, ok := propFloat(n.Props, "max"); ok {
			hi = v
		}
		ptr := in.syncNum(key, numProp(n.Props, "value"), nil)
		sl := components.Slider(c, ptr, lo, hi)
		el := applyLayout(sl.Element, n.Props)
		if sl.Changed() {
			fireEvent(n, winID, "input", map[string]any{"value": *ptr}, fire)
		}
		return el
	case "Stepper":
		// 步进器:箭头点按/按住连续步进
		key := modelKeyOr(n, "num:")
		lo, hi, step := 0.0, 100.0, 1.0
		if v, ok := propFloat(n.Props, "min"); ok {
			lo = v
		}
		if v, ok := propFloat(n.Props, "max"); ok {
			hi = v
		}
		if v, ok := propFloat(n.Props, "step"); ok {
			step = v
		}
		ptr := in.syncNum(key, numProp(n.Props, "value"), nil)
		ctrl := components.NumberInput(c, ptr, lo, hi, step)
		el := applyLayout(ctrl.Element, n.Props)
		if ctrl.Changed() {
			fireEvent(n, winID, "input", map[string]any{"value": *ptr}, fire)
		}
		return el
	case "Segmented", "Tabs":
		// 分段/页签:options 逗号分隔;model 值 = 选中项文本(choice,change 事件回传)
		var labels []string
		if opts, ok := n.Props["options"].(string); ok && opts != "" {
			labels = strings.Split(opts, ",")
		}
		if len(labels) == 0 {
			return ui.Spacer(c)
		}
		key := modelKeyOr(n, "choice:")
		jsVal := strProp(n.Props, "value")
		idx := 0
		for i, l := range labels {
			if l == jsVal {
				idx = i
				break
			}
		}
		// 用户选择 → change 事件带选中文本
		fireChoice := func(i int) {
			if i >= 0 && i < len(labels) {
				fireEvent(n, winID, "change", map[string]any{"value": labels[i]}, fire)
			}
		}
		// 用户选择由 el.Changed() 统一上报(syncIdx 不再重复回报)。
		ptr := in.syncIdx(key, idx, nil)
		// 页签与分段控件统一使用 Onevra Tabs:模板里的 <Tabs> 是下划线页签,
		// <Segmented> 是分段胶囊样式。绑定仍是同一个 *int,布局属性作用在
		// Tabs 列表上;Changed 由 Onevra/MyGo 的 TabsBase 上报。
		variant := components.TabsUnderline
		if n.Tag == "Segmented" {
			variant = components.TabsSegmented
		}
		tabs := components.Tabs(c, ptr, variant, labels...)
		el := applyLayout(tabs.List, n.Props)
		if el.Changed() {
			fireChoice(*ptr)
		}
		return el
	case "Split":
		// 可拖拽分栏:size = 第一面板宽度(DIP,a-model 双向);
		// vertical 属性变上下分栏;必须恰好两个容器子节点
		key := modelKeyOr(n, "split:")
		def := numProp(n.Props, "size")
		if v, ok := propFloat(n.Props, "value"); ok {
			def = v // a-model 的值优先
		}
		ptr := in.syncNum32(key, def, nil)
		if len(n.Children) != 2 {
			return ui.Text(c, "[Split 需要两个子节点]")
		}
		first, second := n.Children[0], n.Children[1]
		var el ui.Element
		if propBool(n.Props, "vertical") {
			el = ui.SplitVertical(c, ptr,
				func() { replay(c, first, winID, in, fire) },
				func() { replay(c, second, winID, in, fire) })
		} else {
			el = ui.Split(c, ptr,
				func() { replay(c, first, winID, in, fire) },
				func() { replay(c, second, winID, in, fire) })
		}
		el = applyLayout(el, n.Props)
		if el.Changed() {
			fireEvent(n, winID, "input", map[string]any{"value": *ptr}, fire)
		}
		return el
	case "Scroll":
		// 垂直滚动容器;内容多时滚动,配合 grow 填满剩余空间。
		el := applyLayout(ui.Scroll(c), n.Props)
		if key, ok := n.Props["scroll-key"].(string); ok && key != "" {
			s := in.scrollState(key)
			// follow-end: 之前停在末尾（或第一次渲染）就继续跟到最新内容；
			// 用户手动上滚后 Y < MaxY，不再强制拉回，保留阅读位置。
			if propBool(n.Props, "follow-end") && (s.MaxY == 0 || s.Y >= s.MaxY-0.5) {
				s.Y = math.MaxFloat32
			}
			el = el.TrackScroll(s)
		}
		el.Children(func() {
			for _, ch := range n.Children {
				replay(c, ch, winID, in, fire)
			}
		})
		return el
	case "Table":
		// 虚拟化表格:rows(对象数组)× columns(标题)× fields(行字段);
		// a-model = 选中行下标(双向);follow-end 使新行自动滚入视野。
		// ListState 按绑定键保留(每表一个,跨帧持有选中与滚动位置)。
		var rows []any
		if rv, ok := n.Props["rows"].([]any); ok {
			rows = rv
		}
		var cols []ui.TableColumn
		var fields []string
		if cs, ok := n.Props["columns"].(string); ok && cs != "" {
			fs := ""
			if f, ok2 := n.Props["fields"].(string); ok2 {
				fs = f
			}
			titles := strings.Split(cs, ",")
			fields = strings.Split(fs, ",")
			for i, t := range titles {
				col := ui.TableColumn{Title: strings.TrimSpace(t)}
				if i < len(fields) {
					fields[i] = strings.TrimSpace(fields[i])
				} else {
					fields = append(fields, "")
				}
				cols = append(cols, col)
			}
		}
		if len(cols) == 0 {
			return ui.Spacer(c)
		}
		key := modelKeyOr(n, "table:")
		s, ok := in.lists[key]
		if !ok {
			s = &ui.ListState{}
			in.lists[key] = s
		}
		s.FollowEnd = propBool(n.Props, "follow-end")
		selPtr := in.syncIdx(key+"", int(numProp(n.Props, "selected")), nil)
		s.Selected = selPtr
		el := applyLayout(ui.Table(c, s, cols, len(rows), func(row int, col int) {
			if row < 0 || row >= len(rows) || col < 0 || col >= len(fields) {
				return
			}
			var text string
			if obj, ok2 := rows[row].(map[string]any); ok2 {
				text = fmt.Sprint(obj[fields[col]])
			} else {
				text = fmt.Sprint(rows[row])
			}
			ui.Text(c, text)
		}), n.Props)
		if el.Changed() {
			fireEvent(n, winID, "change", map[string]any{"value": *selPtr}, fire)
		}
		return el
	case "Rating":
		// 星级评分:a-model = 星数(int,双向);max 属性为星级上限
		key := modelKeyOr(n, "idx:")
		maxStars := 5.0
		if v, ok := propFloat(n.Props, "max"); ok {
			maxStars = v
		}
		ptr := in.syncIdx(key, int(numProp(n.Props, "selected")), nil)
		ctrl := components.Rating(c, ptr, int(maxStars))
		el := applyLayout(ctrl.Element, n.Props)
		if ctrl.Changed() {
			fireEvent(n, winID, "change", map[string]any{"value": *ptr}, fire)
		}
		return el
	case "Spacer":
		return applyLayout(ui.Spacer(c), n.Props)
	case "Divider":
		el := ui.Divider(c)
		if v, ok := n.Props["color"].(string); ok {
			el = el.Background(parseColor(v))
		}
		if v, ok := propFloat(n.Props, "height"); ok {
			el = el.Height(float32(v))
		}
		return el
	case "AlertDialog":
		// 模态确认框:open 双向绑定(a-model),按钮点击/Escape 经事件回传
		key := modelKeyOr(n, "open:")
		title, _ := n.Props["title"].(string)
		message, _ := n.Props["message"].(string)
		var labels []string
		if bs, ok := n.Props["buttons"].(string); ok && bs != "" {
			labels = strings.Split(bs, ",")
		}
		ptr := in.syncBool(key, propBool(n.Props, "open"), func(p any) { fireEvent(n, winID, "change", p, fire) })
		if *ptr {
			idx := -1
			label := title
			if label == "" {
				label = "提示"
			}
			components.Dialog(c, ptr, components.DialogOptions{Label: label}, func(panel ui.Element) {
				panel.Role(ui.RoleAlertDialog).Gap(12).Padding(20)
				if title != "" {
					components.Text(c, title).Bold().FontSize(16)
				}
				if message != "" {
					components.Text(c, message).FontSize(14).TextColor(c.Theme().TextMuted)
				}
				ui.Row(c).FillWidth().Wrap().Justify(ui.End).Gap(8).Children(func() {
					for i, label := range labels {
						variant := components.ButtonSecondary
						if i == len(labels)-1 {
							variant = components.ButtonPrimary
						}
						if components.Button(c, label, variant).Clicked() {
							idx = i
							*ptr = false
						}
					}
				})
			})
			switch {
			case idx >= 0 && idx < len(labels):
				fireEvent(n, winID, "action", map[string]any{"index": float64(idx), "label": labels[idx]}, fire)
			case !*ptr:
				fireEvent(n, winID, "dismiss", nil, fire)
			}
		}
		return ui.Box(c) // 弹层本体由 mygo 管理;占位用零尺寸 Box(Spacer 会抢走父容器的剩余高度)
	case "Modal":
		// 模态弹窗:内容由组件自己画(标题、表单都归插件),mygo 只提供
		// 居中面板、遮罩、Esc/点遮罩关闭。
		// 开关语义与 Popover 相同:用户关掉的本地状态不会被「还没回传的
		// 旧 open=true」在下一帧重新打开;变化再经 change 回给组件。
		key := modelKeyOr(n, "open:")
		ptr := in.syncPopover(key, propBool(n.Props, "open"), true)
		wasOpen := *ptr
		label, _ := n.Props["title"].(string)
		if label == "" {
			label = "对话框"
		}
		// Onevra Dialog 每帧都要调用(open=false 时保留空 Overlay 根,下次打开
		// 才能播入场/退场动画);首次打开前它不会画可见层。
		panel := components.Dialog(c, ptr, components.DialogOptions{Label: label}, func(panel ui.Element) {
			panel.Children(func() {
				for _, ch := range n.Children {
					replay(c, ch, winID, in, fire)
				}
			})
		})
		// 面板默认是 Onevra 的暖色玻璃 Dialog;组件仍可用
		// background/radius/padding/gap 等布局属性覆盖外观。
		// Element 是指向节点的句柄,applyLayout 原地改写节点。
		if panel.Valid() {
			applyLayout(panel, absoluteDialogSize(c, n.Props))
		}
		if wasOpen != *ptr {
			fireEvent(n, winID, "change", map[string]any{"value": *ptr}, fire)
		}
		return ui.Box(c) // 弹层在窗口 overlay 层;占位用零尺寸 Box(Spacer 会抢走父容器的剩余高度)
	default:
		// 未知标签:占位文本,不崩溃
		return ui.Text(c, "["+n.Tag+"]")
	}
}

func modelKeyOr(n *widget.Node, prefix string) string {
	if n.Model != "" {
		return n.Model
	}
	return prefix + n.ID
}

// absoluteDialogSize 把 ada_t Modal 的百分比宽高换算成窗口尺寸对应的 DIP。
// Onevra Dialog 自带 20 DIP 视口边距,其面板位于内缩后的容器里;若直接把
// "70%" 交给布局,会按容器(窗口减边距)再取 70%,比约定的窗口 70% 小。
func absoluteDialogSize(c *ui.Context, props map[string]any) map[string]any {
	w, h := c.Size()
	out, copied := props, false
	for _, axis := range []struct {
		key   string
		total float32
	}{{"width", w}, {"height", h}} {
		raw, ok := props[axis.key].(string)
		if !ok || !strings.HasSuffix(strings.TrimSpace(raw), "%") {
			continue
		}
		pct, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(raw), "%"), 64)
		if err != nil {
			continue
		}
		if !copied {
			out = make(map[string]any, len(props))
			for k, v := range props {
				out[k] = v
			}
			copied = true
		}
		out[axis.key] = fmt.Sprintf("%.0f", float64(axis.total)*pct/100)
	}
	return out
}

func fireClick(n *widget.Node, winID string, fire backend.DispatchFunc) {
	if hid, ok := n.Events["click"]; ok && hid != "" {
		fire(winID, hid, nil)
	}
}

func fireEvent(n *widget.Node, winID, ev string, payload any, fire backend.DispatchFunc) {
	if hid, ok := n.Events[ev]; ok && hid != "" {
		fire(winID, hid, payload)
	}
}

// ApplyLayout 导出布局属性应用(供外部渲染后端在 mygo 元素上复用 mygoui 的布局映射)。
func ApplyLayout(el ui.Element, props map[string]any) ui.Element { return applyLayout(el, props) }

// ParseColor 导出颜色解析(命名色 / #rrggbb / #rrggbbaa)。
func ParseColor(s string) ui.Color { return parseColor(s) }

// ParseAlign 导出对齐解析。
func ParseAlign(s string) ui.Align { return parseAlign(s) }

// —— 属性映射 ——

func applyLayout(el ui.Element, props map[string]any) ui.Element {
	if propBool(props, "fill") {
		el = el.Fill()
	}
	if propBool(props, "fill-x") {
		el = el.FillWidth()
	}
	if propBool(props, "fill-y") {
		el = el.FillHeight()
	}
	if propBool(props, "center") {
		el = el.Center()
	}
	if v, ok := propFloat(props, "gap"); ok {
		el = el.Gap(float32(v))
	}
	if v, ok := propFloat(props, "gap-x"); ok {
		el = el.GapX(float32(v))
	}
	if v, ok := propFloat(props, "gap-y"); ok {
		el = el.GapY(float32(v))
	}
	if v, ok := props["padding"]; ok {
		el = applyPadding(el, v)
	}
	if v, ok := propFloat(props, "grow"); ok {
		el = el.Grow(float32(v))
	}
	if v, ok := props["align"].(string); ok {
		el = el.AlignItems(parseAlign(v))
	}
	if v, ok := props["justify"].(string); ok {
		el = el.Justify(parseAlign(v))
	}
	if v, ok := props["cursor"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "pointer":
			el = el.Cursor(ui.CursorPointer)
		case "text":
			el = el.Cursor(ui.CursorText)
		case "default":
			el = el.Cursor(ui.CursorDefault)
		}
	}
	if v, ok := props["background"].(string); ok {
		c := parseColor(v)
		if a, ok := animFor(props, true); ok {
			c = el.AnimateColor("background", c, a)
		}
		el = el.Background(c)
	}
	if v, ok := props["hover-background"].(string); ok && el.Hovered() {
		c := parseColor(v)
		if a, ok := animFor(props, true); ok {
			c = el.AnimateColor("background", c, a)
		}
		el = el.Background(c)
	}
	if v, ok := propFloat(props, "radius"); ok {
		el = el.Radius(float32(v))
	}
	if w, ok := propFloat(props, "border"); ok && w > 0 {
		edge := ui.RGB(200, 200, 200)
		if s, ok := props["border-color"].(string); ok {
			edge = parseColor(s)
		}
		if a, ok := animFor(props, true); ok {
			edge = el.AnimateColor("border-color", edge, a)
		}
		el = el.Border(float32(w), edge)
	}
	if propBool(props, "clip") {
		el = el.Clip()
	}
	if v, ok := propFloat(props, "opacity"); ok {
		o := float32(v)
		if a, ok := animFor(props, true); ok {
			o = el.AnimateTo("opacity", o, a)
		}
		el = el.Opacity(o)
	}
	if v, ok := propFloat(props, "z-index"); ok {
		el = el.ZIndex(int(v))
	}
	el = applyShadow(el, props, "shadow", "shadow-y", "shadow-color", 1, ui.RGBA(0, 0, 0, 0.04))
	el = applyShadow(el, props, "shadow2", "shadow2-y", "shadow2-color", 12, ui.RGBA(0, 0, 0, 0.08))
	el = applySize(el, props)
	el = applyTransition(el, props)
	el = applyTransform(el, props)
	if _, ok := props["keyframes"]; ok {
		el = applyKeyframes(el, props)
	}
	if _, ok := props["timeline"]; ok {
		el = applyTimeline(el, props)
	}
	return el
}

func applySize(el ui.Element, props map[string]any) ui.Element {
	if p, ok := propPercent(props, "width"); ok {
		el = el.WidthPercent(p)
	} else if v, ok := propFloat(props, "width"); ok {
		w := float32(v)
		if a, ok := animFor(props, false); ok {
			w = el.AnimateTo("width", w, a)
		}
		el = el.Width(w)
	}
	if p, ok := propPercent(props, "height"); ok {
		el = el.HeightPercent(p)
	} else if v, ok := propFloat(props, "height"); ok {
		h := float32(v)
		if a, ok := animFor(props, false); ok {
			h = el.AnimateTo("height", h, a)
		}
		el = el.Height(h)
	}
	if v, ok := propFloat(props, "min-width"); ok {
		el = el.MinWidth(float32(v))
	}
	if v, ok := propFloat(props, "max-width"); ok {
		el = el.MaxWidth(float32(v))
	}
	if v, ok := propFloat(props, "min-height"); ok {
		el = el.MinHeight(float32(v))
	}
	if v, ok := propFloat(props, "max-height"); ok {
		el = el.MaxHeight(float32(v))
	}
	if v, ok := propFloat(props, "basis"); ok {
		el = el.Basis(float32(v))
	}
	return el
}

// applyA11y 把 TSX 容器的可访问性属性映射到 MyGo。Row/Column 本身没有语义:
// 只绑 a-on:click 时读屏只看到一块静态文本,键盘也到不了;插件可显式声明
// role/label 让它成为可聚焦按钮,并用 selected/expanded 暴露选择与展开状态。
// selected 用 AccessSelected(只告诉读屏),不改变插件自己的强调色配色。
func applyA11y(el ui.Element, props map[string]any) ui.Element {
	if s, ok := props["role"].(string); ok && strings.TrimSpace(s) != "" {
		el = el.Role(parseA11yRole(s))
	}
	if s, ok := props["label"].(string); ok && s != "" {
		el = el.Label(s)
	}
	if s, ok := props["description"].(string); ok && s != "" {
		el = el.Description(s)
	}
	if propBool(props, "focusable") {
		el = el.Focusable()
	}
	if _, ok := props["selected"]; ok {
		el = el.AccessSelected(propBool(props, "selected"))
	}
	if _, ok := props["expanded"]; ok {
		el = el.Expanded(propBool(props, "expanded"))
	}
	return el
}

// parseA11yRole 解析 TSX role 名到 MyGo 的可访问角色。只支持对自定义可点击
// 容器有意义的常见角色;未知值回退 RoleAuto(由 MyGo 按行为推断)。
func parseA11yRole(s string) ui.Role {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "button":
		return ui.RoleButton
	case "link":
		return ui.RoleLink
	case "listitem":
		return ui.RoleListItem
	case "tab":
		return ui.RoleTab
	case "tablist":
		return ui.RoleTabList
	case "radio":
		return ui.RoleRadio
	case "checkbox":
		return ui.RoleCheckBox
	case "switch":
		return ui.RoleSwitch
	case "heading":
		return ui.RoleHeading
	case "region":
		return ui.RoleRegion
	case "status":
		return ui.RoleStatus
	case "log":
		return ui.RoleLog
	case "group":
		return ui.RoleGroup
	}
	return ui.RoleAuto
}

func parseAlign(s string) ui.Align {
	switch s {
	case "start":
		return ui.Start
	case "center":
		return ui.Center
	case "end":
		return ui.End
	case "stretch":
		return ui.Stretch
	case "space-between":
		return ui.SpaceBetween
	case "space-around":
		return ui.SpaceAround
	case "space-evenly":
		return ui.SpaceEvenly
	case "baseline":
		return ui.Baseline
	}
	return ui.Start
}

// parseColor 支持 #rgb/#rgba/#rrggbb/#rrggbbaa 与有限命名色(令牌化之前的过渡)。
// 非法 #hex 在编译期已拒绝;这里再兜底一次,避免 ui.Hex panic 带走主线程
// (动态 a-bind 的颜色值绕过了编译期校验)。
func parseColor(s string) ui.Color {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "#") {
		if colorval.ValidHex(s) {
			return ui.Hex(s)
		}
		return ui.RGB(130, 130, 130)
	}
	switch strings.ToLower(s) {
	case "white":
		return ui.RGB(255, 255, 255)
	case "black":
		return ui.RGB(10, 10, 10)
	case "red":
		return ui.RGB(220, 60, 60)
	case "green":
		return ui.RGB(60, 170, 90)
	case "blue":
		return ui.RGB(60, 110, 220)
	case "gray", "grey":
		return ui.RGB(130, 130, 130)
	}
	return ui.RGB(0, 0, 0)
}

func strProp(props map[string]any, key string) string {
	if v, ok := props[key]; ok {
		return fmt.Sprint(v)
	}
	return ""
}

func numProp(props map[string]any, key string) float64 {
	if v, ok := propFloat(props, key); ok {
		return v
	}
	return 0
}

// animFor 读取 animate(毫秒)/animate-ease/animate-delay,构造一次过渡。
// nonMotion=true 用于颜色/透明度这类不产生位移的属性(系统降低动效时仍平滑过渡)。
// applyTransition 把 transition(毫秒)与 enter/exit 折成 ElementTransition:
// 属性变化(尺寸/颜色/阴影)平滑过渡;元素出现/消失时可带位移与淡入淡出。
func applyTransition(el ui.Element, props map[string]any) ui.Element {
	t, ok := transitionFor(props)
	if !ok {
		return el
	}
	return el.Transition(t)
}

func transitionFor(props map[string]any) (ui.ElementTransition, bool) {
	ms, ok := propFloat(props, "transition")
	if !ok || ms <= 0 {
		return ui.ElementTransition{}, false
	}
	t := ui.ElementTransition{
		Duration: time.Duration(ms) * time.Millisecond,
		Ease:     ui.EaseOut,
		Size:     true, Colors: true, Shadows: true,
	}
	if s, ok := props["transition-ease"].(string); ok {
		t.Ease = easingOf(s)
	}
	if d, ok := propFloat(props, "transition-delay"); ok && d > 0 {
		t.Animation = &ui.Animation{Duration: t.Duration, Ease: t.Ease, Delay: time.Duration(d) * time.Millisecond}
		t.ExitDelay = time.Duration(d) * time.Millisecond
	}
	if d, ok := propFloat(props, "exit-delay"); ok && d > 0 {
		t.ExitDelay = time.Duration(d) * time.Millisecond
	}
	if propBool(props, "enter") || props["enter"] == "true" {
		t.Enter = motionFor(props, "enter")
	}
	if propBool(props, "exit") || props["exit"] == "true" {
		t.Exit = motionFor(props, "exit")
	}
	return t, true
}

// motionFor 从 enter-*/exit-* 构造出现/离开的起点或终点;默认淡出并上移 4 DIP。
func motionFor(props map[string]any, prefix string) *ui.Motion {
	m := &ui.Motion{Opacity: 0, Y: -4}
	if v, ok := propFloat(props, prefix+"-y"); ok {
		m.Y = float32(v)
	}
	if v, ok := propFloat(props, prefix+"-opacity"); ok {
		m.Opacity = float32(v)
	}
	if v, ok := propFloat(props, prefix+"-scale"); ok {
		m.Scale = float32(v)
	}
	return m
}

func animFor(props map[string]any, nonMotion bool) (ui.Animation, bool) {
	ms, ok := propFloat(props, "animate")
	if !ok || ms <= 0 {
		return ui.Animation{}, false
	}
	a := ui.Animation{
		Duration:  time.Duration(ms) * time.Millisecond,
		Ease:      ui.EaseOut,
		NonMotion: nonMotion,
	}
	if s, ok := props["animate-ease"].(string); ok {
		a.Ease = easingOf(s)
	}
	if d, ok := propFloat(props, "animate-delay"); ok && d > 0 {
		a.Delay = time.Duration(d) * time.Millisecond
	}
	return a, true
}

func easingOf(s string) ui.Easing {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "linear":
		return ui.Linear
	case "in":
		return ui.EaseIn
	case "in-out", "inout":
		return ui.EaseInOut
	case "out", "":
		return ui.EaseOut
	}
	return ui.EaseOut
}

// applyPadding 支持 CSS 风格的一/二/四值:8、8,10、9,10,9,10。
func applyPadding(el ui.Element, v any) ui.Element {
	switch t := v.(type) {
	case float64:
		return el.Padding(float32(t))
	case string:
		vals, ok := paddingValues(t)
		if !ok {
			return el
		}
		return el.Padding(vals...)
	default:
		if f, ok := propFloat(map[string]any{"v": v}, "v"); ok {
			return el.Padding(float32(f))
		}
	}
	return el
}

func paddingValues(s string) ([]float32, bool) {
	parts := strings.Split(s, ",")
	if len(parts) != 1 && len(parts) != 2 && len(parts) != 4 {
		return nil, false
	}
	out := make([]float32, 0, len(parts))
	for _, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return nil, false
		}
		out = append(out, float32(f))
	}
	return out, true
}

// applyShadow 应用一层阴影;shadow2 用来叠加第二层(卡片常见的近/远两层)。
func applyShadow(el ui.Element, props map[string]any, blurKey, yKey, colorKey string,
	defY float32, defColor ui.Color) ui.Element {
	blur, ok := propFloat(props, blurKey)
	if !ok || blur <= 0 {
		return el
	}
	y := defY
	if v, ok := propFloat(props, yKey); ok {
		y = float32(v)
	}
	c := defColor
	if s, ok := props[colorKey].(string); ok {
		c = parseColor(s)
	}
	return el.Shadow(0, y, float32(blur), 0, c)
}

// iconByName 是声明式图标名 → Lucide SVG 的白名单;未知名字渲染为空文本。
func iconByName(name any) *ui.SVG {
	s, _ := name.(string)
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "list-todo":
		return lucide.ListTodo()
	case "chevron-down":
		return lucide.ChevronDown()
	case "chevron-right":
		return lucide.ChevronRight()
	case "check-circle-2":
		return lucide.CheckCircle2()
	case "circle":
		return lucide.Circle()
	case "circle-dot":
		return lucide.CircleDot()
	case "boxes":
		return lucide.Boxes()
	case "wrench":
		return lucide.Wrench()
	case "sparkles":
		return lucide.Sparkles()
	case "eye":
		return lucide.Eye()
	case "puzzle":
		return lucide.Puzzle()
	case "refresh-cw":
		return lucide.RefreshCw()
	case "file-text":
		return lucide.FileText()
	case "folder":
		return lucide.Folder()
	case "search":
		return lucide.Search()
	case "settings":
		return lucide.Settings()
	case "plus":
		return lucide.Plus()
	case "x":
		return lucide.X()
	case "check":
		return lucide.Check()
	case "alert-circle":
		return lucide.AlertCircle()
	case "info":
		return lucide.Info()
	case "arrow-right":
		return lucide.ArrowRight()
	case "user":
		return lucide.User()
	case "calendar":
		return lucide.Calendar()
	case "clock":
		return lucide.Clock()
	case "chevron-left":
		return lucide.ChevronLeft()
	case "chevron-up":
		return lucide.ChevronUp()
	case "cat":
		return lucide.Cat()
	case "dog":
		return lucide.Dog()
	case "rabbit":
		return lucide.Rabbit()
	case "bird":
		return lucide.Bird()
	case "fish":
		return lucide.Fish()
	case "turtle":
		return lucide.Turtle()
	}
	return nil
}

func propFloat(props map[string]any, key string) (float64, bool) {
	switch v := props[key].(type) {
	case float64:
		return v, true
	case bool:
		// 无值属性(grow)coerce 成 true;grow=true 即 1 倍
		if v {
			return 1, true
		}
		return 0, false
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

// propPercent 读取 "70%" 这种百分比尺寸;和 propFloat 分开,避免把百分比
// 误当 DIP。只接受 0–100 的有限值,超出按 100 截断。
func propPercent(props map[string]any, key string) (float32, bool) {
	s, ok := props[key].(string)
	if !ok {
		return 0, false
	}
	s = strings.TrimSpace(s)
	if !strings.HasSuffix(s, "%") {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 32)
	if err != nil || f < 0 {
		return 0, false
	}
	if f > 100 {
		f = 100
	}
	return float32(f), true
}

func propBool(props map[string]any, key string) bool {
	switch v := props[key].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

// syncNum32 是 float32 数值绑定(Split 的面板尺寸;mygo 用 *float32)。
// 镜像 syncBool 的双向语义。
func (w *winInput) syncNum32(key string, jsVal float64, report func(any)) *float32 {
	w.mu.Lock()
	defer w.mu.Unlock()
	ptr, ok := w.f32s[key]
	if !ok {
		s := float32(jsVal)
		w.f32s[key] = &s
		w.sF32[key] = float32(jsVal)
		return &s
	}
	cur := *ptr
	shadow := w.sF32[key]
	if cur != shadow {
		w.sF32[key] = cur
		if report != nil {
			report(map[string]any{"value": cur})
		}
		return ptr
	}
	if float32(jsVal) != shadow {
		*ptr = float32(jsVal)
		w.sF32[key] = float32(jsVal)
	}
	return ptr
}
