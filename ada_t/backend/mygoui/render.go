package mygoui

// widget 节点 → mygo retained 元素的逐 tag 渲染。元素建一次,
// props 经 s.Dynamic 样式层与绑定函数跟随节点 signal;事件回调
// 读节点当前 events 表(handler id 随树变化不用重建元素)。
// onevra/lobe 组件全部换 mygo beta 原生控件(Button/TextInput/
// Switch/Checkbox/Slider/Stepper/Rating/Segmented/Tabs/Popover/
// Dialog/AlertDialog/Table/Split/ProgressBar/Icon/Image)。

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// renderNode 渲染一个节点引用(For 的行)。forceClick 给 Popover
// 锚点用:锚点本身可能没绑 click,但要能点开弹层。
func (sl *slotState) renderNode(ref kidRef, forceClick bool) ui.Element {
	st := sl.nodes[ref.key]
	if st == nil {
		return ui.Text("[missing]")
	}
	if animSpecKey(st.node.Peek().Props) != "" {
		// keyframes/timeline 规格或 run 变化时重建元素重播动画;
		// 规格须在挂载时声明(后加的规格不生效,与旧版每帧重放不同)。
		var el ui.Element
		ui.DynamicOn(func() string {
			return animSpecKey(st.node.Get().Props)
		}, func(spec string) {
			var anim func() s.Attr
			if spec != "" {
				anim = animValues(st.node.Peek().Props)
			}
			el = sl.renderInner(st, anim, forceClick)
		})
		return el
	}
	return sl.renderInner(st, nil, forceClick)
}

// renderInner 按 tag 建元素并接好样式层/事件/子节点。
func (sl *slotState) renderInner(st *nodeState, anim func() s.Attr, forceClick bool) ui.Element {
	n := st.node.Peek()
	var el ui.Element
	switch st.tag {
	case "Column", "Row":
		if st.tag == "Column" {
			el = ui.Column()
		} else {
			el = ui.Row()
		}
		el = sl.finish(el, st, anim, forceClick)
		el = applyA11y(el, st)
		ui.Effect(func() {
			if propBool(st.node.Get().Props, "drag-window") {
				el.DragWindow()
			}
		})
		el.Children(func() { sl.renderKids(st) })
		return el
	case "Scroll":
		el = ui.ScrollView()
		el = sl.finish(el, st, anim, forceClick)
		if key, ok := n.Props["scroll-key"].(string); ok && key != "" {
			// scroll-key 跨重挂载保留滚动位置(retained 元素本身也保留,
			// 这里给同 key 的新元素接回旧状态)。
			sstate := sl.scrolls[key]
			if sstate == nil {
				sstate = ui.NewScrollState()
				sl.scrolls[key] = sstate
			}
			el = el.TrackScroll(sstate)
		}
		ui.Effect(func() {
			if propBool(st.node.Get().Props, "follow-end") {
				el.FollowEnd()
			}
		})
		el.Children(func() { sl.renderKids(st) })
		return el
	case "Text":
		el = ui.Text(func() string { return nodeText(st.node.Get()) })
		return sl.finish(el, st, anim, forceClick)
	case "Markdown":
		size := float32(0)
		if v, ok := propFloat(n.Props, "font-size"); ok {
			size = float32(v)
		}
		el = renderMarkdown(func() string {
			src, _ := st.node.Get().Props["text"].(string)
			return src
		}, size)
		return sl.finish(el, st, anim, forceClick)
	case "Icon":
		// 图标名变化重建(未知名字画空文本,与旧版一致)。
		ui.DynamicOn(func() string {
			return stringOf(st.node.Get().Props["name"])
		}, func(name string) {
			if svg := iconByName(name); svg != nil {
				el = ui.Icon(svg)
			} else {
				el = ui.Text("")
			}
			el = sl.finish(el, st, anim, forceClick)
		})
		return el
	case "Image":
		// src 变化重建(位图走缓存,预览流每帧换 src 不重复解码同帧)。
		ui.DynamicOn(func() string {
			p := st.node.Get().Props
			return stringOf(p["src"]) + "\x00" + stringOf(p["fit"]) + "\x00" + stringOf(p["label"])
		}, func(string) {
			el = sl.renderImage(st, anim, forceClick)
		})
		return el
	case "Button", "PrimaryButton":
		label := func() string { return nodeText(st.node.Get()) }
		if st.tag == "PrimaryButton" {
			el = ui.PrimaryButton(label)
		} else {
			el = ui.Button(label)
		}
		return sl.finish(el, st, anim, forceClick)
	case "TextInput":
		b := bind(sl.input.texts, modelKeyOr(n, "text:"), strProp(n.Props, "value"))
		input := ui.TextInput(b.sig).
			Placeholder(func() string { return stringOf(st.node.Get().Props["placeholder"]) }).
			OnSubmit(func() {
				sl.fireEvent(st, "submit", map[string]any{"value": b.sig.Peek()})
			})
		input.OnChange(func() {
			if v, ok := b.userEdit(); ok {
				sl.fireEvent(st, "input", map[string]any{"value": v})
			}
		})
		// password 掩码档:静态 password 或 a-bind:password={...} 动态切换
		// (令牌/密码字段的「显示/隐藏」),值随 props 实时读取。
		input.Password(func() bool { return propBool(st.node.Get().Props, "password") })
		return sl.finish(input.Element, st, anim, forceClick)
	case "NumberInput", "Stepper", "Slider":
		// min/max/step 是构造参数:变了重建控件,绑定 signal 不变。
		ui.DynamicOn(func() string {
			p := st.node.Get().Props
			return sprintAny(p["min"]) + "/" + sprintAny(p["max"]) + "/" + sprintAny(p["step"])
		}, func(string) {
			el = sl.renderNumber(st, anim, forceClick)
		})
		return el
	case "Switch":
		b := bind(sl.input.bools, modelKeyOr(n, "bool:"), propBool(n.Props, "checked"))
		el = ui.Switch(b.sig, "")
		el.OnChange(func() {
			if v, ok := b.userEdit(); ok {
				sl.fireEvent(st, "change", map[string]any{"value": v})
				sl.fireEvent(st, "click", nil)
			}
		})
		return sl.finish(el, st, anim, forceClick)
	case "Checkbox":
		b := bind(sl.input.bools, modelKeyOr(n, "bool:"), propBool(n.Props, "checked"))
		ui.DynamicOn(func() string { return nodeText(st.node.Get()) }, func(label string) {
			el = ui.Checkbox(b.sig, label)
			el.OnChange(func() {
				if v, ok := b.userEdit(); ok {
					sl.fireEvent(st, "change", map[string]any{"value": v})
					sl.fireEvent(st, "click", nil)
				}
			})
			el = sl.finish(el, st, anim, forceClick)
		})
		return el
	case "Progress":
		el = ui.ProgressBar(func() float64 { return numProp(st.node.Get().Props, "value") })
		return sl.finish(el, st, anim, forceClick)
	case "Segmented", "Tabs":
		// options 是构造参数:变了重建,选中绑定不变。
		ui.DynamicOn(func() string {
			return stringOf(st.node.Get().Props["options"])
		}, func(string) {
			el = sl.renderChoice(st, anim, forceClick)
		})
		return el
	case "Split":
		// 两个面板的结构变了重建 Split;面板内部仍按节点对账。
		ui.DynamicOn(func() string {
			kids := st.kids.Get()
			vertical := propBool(st.node.Get().Props, "vertical")
			keys := make([]string, len(kids))
			for i, k := range kids {
				keys[i] = k.rowKey()
			}
			return strings.Join(keys, ",") + "/" + strconv.FormatBool(vertical)
		}, func(string) {
			el = sl.renderSplit(st, anim, forceClick)
		})
		return el
	case "Table":
		ui.DynamicOn(func() string {
			p := st.node.Get().Props
			return stringOf(p["columns"]) + "\x00" + stringOf(p["fields"])
		}, func(string) {
			el = sl.renderTable(st, anim, forceClick)
		})
		return el
	case "Rating":
		ui.DynamicOn(func() string {
			return sprintAny(st.node.Get().Props["max"])
		}, func(string) {
			el = sl.renderRating(st, anim, forceClick)
		})
		return el
	case "Spacer":
		return sl.finish(ui.Spacer(), st, anim, forceClick)
	case "Divider":
		return sl.finish(ui.Divider(), st, anim, forceClick)
	case "Popover":
		return sl.renderPopover(st, anim)
	case "Modal":
		return sl.renderModal(st, anim)
	case "AlertDialog":
		return sl.renderAlert(st, anim)
	default:
		// 未知标签:占位文本,不崩溃
		return ui.Text("[" + st.tag + "]")
	}
}

// renderKids 在容器元素内挂子节点 For(按 key 复用行)。
func (sl *slotState) renderKids(st *nodeState) {
	ui.For(st.kids, func(ref kidRef) string { return ref.rowKey() }, func(ref kidRef) {
		sl.renderNode(ref, false)
	})
}

// finish 给元素挂样式层、click 与 siv。click 只在绑了 click 事件时
// 才成为命中目标(PassThrough 绑定):无 handler 的内层容器不能吞掉
// 外层容器的点击;hover-background 需要 hover,同样不穿透。
func (sl *slotState) finish(el ui.Element, st *nodeState, anim func() s.Attr, forceClick bool) ui.Element {
	el = el.Style(s.Dynamic(func() s.Attr {
		a := styleFor(st.tag, st.node.Get().Props)
		if anim != nil {
			return s.Of(a, anim())
		}
		return a
	}))
	// Checkbox/Switch 的切换处理占着元素 OnClick 槽,覆盖会让它点不动;
	// 这两类的 click 事件改由 OnChange 补发(见 renderInner)。
	if st.tag != "Checkbox" && st.tag != "Switch" {
		el = el.OnClick(func() { sl.fireEvent(st, "click", nil) })
	}
	el = el.PassThrough(func() bool {
		if forceClick {
			return false
		}
		n := st.node.Get()
		if n.Events["click"] != "" {
			return false
		}
		if _, ok := n.Props["hover-background"]; ok {
			return false
		}
		// 输入类控件本身要吃指针,不能穿透。
		return !isInteractive(st.tag)
	})
	// ScrollIntoView:新挂载实例标记(siv)滚入视野,只在 false→true 时触发。
	wasSiv := false
	ui.Effect(func() {
		siv := st.node.Get().ScrollIntoView
		if siv && !wasSiv {
			el.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
		wasSiv = siv
	})
	return el
}

func isInteractive(tag string) bool {
	switch tag {
	case "Button", "PrimaryButton", "TextInput", "NumberInput", "Stepper",
		"Switch", "Checkbox", "Slider", "Segmented", "Tabs", "Split",
		"Table", "Rating", "Scroll":
		return true
	}
	return false
}

func (sl *slotState) renderImage(st *nodeState, anim func() s.Attr, forceClick bool) ui.Element {
	n := st.node.Peek()
	src, _ := n.Props["src"].(string)
	if strings.TrimSpace(src) == "" {
		return sl.finish(ui.Text("[无预览画面]").Style(s.FontSize(12)), st, anim, forceClick)
	}
	bmp, err := sl.input.imageBitmap(st.key, src)
	if err != nil {
		el := ui.Text("[图片无法显示]").Style(s.FontSize(12), s.TextColor(s.RGB(180, 68, 76)))
		return sl.finish(el, st, anim, forceClick)
	}
	img := ui.Image(bmp)
	if label, _ := n.Props["label"].(string); label != "" {
		img.Element.Label(label)
	}
	switch strings.ToLower(strings.TrimSpace(strProp(n.Props, "fit"))) {
	case "cover":
		img = img.Fit(ui.Cover)
	case "fill", "fill-box":
		img = img.Fit(ui.FillBox)
	default:
		img = img.Fit(ui.Contain)
	}
	return sl.finish(img.Element, st, anim, forceClick)
}

func (sl *slotState) renderNumber(st *nodeState, anim func() s.Attr, forceClick bool) ui.Element {
	n := st.node.Peek()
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
	b := bind(sl.input.nums, modelKeyOr(n, "num:"), numProp(n.Props, "value"))
	var el ui.Element
	switch st.tag {
	case "Slider":
		el = ui.Slider(b.sig, lo, hi)
	case "Stepper":
		el = ui.Stepper(b.sig, lo, hi, step)
	default: // NumberInput
		el = ui.NumberInput(b.sig, lo, hi, step).Element
	}
	el.OnChange(func() {
		if v, ok := b.userEdit(); ok {
			sl.fireEvent(st, "input", map[string]any{"value": v})
		}
	})
	return sl.finish(el, st, anim, forceClick)
}

func (sl *slotState) renderChoice(st *nodeState, anim func() s.Attr, forceClick bool) ui.Element {
	n := st.node.Peek()
	labels := choiceLabels(n)
	if len(labels) == 0 {
		return ui.Spacer()
	}
	b := bind(sl.input.idxs, modelKeyOr(n, "choice:"), choiceIndex(n))
	var el ui.Element
	if st.tag == "Segmented" {
		el = ui.Segmented(b.sig, labels...).Element
	} else {
		el = ui.Tabs(b.sig, labels...).Element
	}
	el.OnChange(func() {
		if v, ok := b.userEdit(); ok && v >= 0 && v < len(labels) {
			sl.fireEvent(st, "change", map[string]any{"value": labels[v]})
		}
	})
	return sl.finish(el, st, anim, forceClick)
}

func (sl *slotState) renderSplit(st *nodeState, anim func() s.Attr, forceClick bool) ui.Element {
	n := st.node.Peek()
	kids := st.kids.Peek()
	if len(kids) != 2 {
		return ui.Text("[Split 需要两个子节点]")
	}
	def := numProp(n.Props, "size")
	if v, ok := propFloat(n.Props, "value"); ok {
		def = v
	}
	b := bind(sl.input.f32s, modelKeyOr(n, "split:"), float32(def))
	first, second := kids[0], kids[1]
	var split *ui.SplitElement
	if propBool(n.Props, "vertical") {
		split = ui.SplitVertical(b.sig,
			func() { sl.renderNode(first, false) },
			func() { sl.renderNode(second, false) })
	} else {
		split = ui.Split(b.sig,
			func() { sl.renderNode(first, false) },
			func() { sl.renderNode(second, false) })
	}
	split.OnChange(func() {
		if v, ok := b.userEdit(); ok {
			sl.fireEvent(st, "input", map[string]any{"value": v})
		}
	})
	return sl.finish(split.Element, st, anim, forceClick)
}

// tableRow 是一行表格数据(下标 + 单元格文本)。
type tableRow struct {
	idx   int
	cells []string
}

func (sl *slotState) renderTable(st *nodeState, anim func() s.Attr, forceClick bool) ui.Element {
	n := st.node.Peek()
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
			if i < len(fields) {
				fields[i] = strings.TrimSpace(fields[i])
			} else {
				fields = append(fields, "")
			}
			cols = append(cols, ui.TableColumn{Title: strings.TrimSpace(t)})
		}
	}
	if len(cols) == 0 {
		return ui.Spacer()
	}
	rows := func() []tableRow {
		raw, _ := st.node.Get().Props["rows"].([]any)
		out := make([]tableRow, len(raw))
		for i, rv := range raw {
			cells := make([]string, len(fields))
			for j, f := range fields {
				if obj, ok := rv.(map[string]any); ok {
					cells[j] = sprintAny(obj[f])
				} else {
					cells[j] = sprintAny(rv)
				}
			}
			out[i] = tableRow{idx: i, cells: cells}
		}
		return out
	}
	b := bind(sl.input.idxs, modelKeyOr(n, "table:"), int(numProp(n.Props, "selected")))
	tbl := ui.Table(rows, func(r tableRow) int { return r.idx }, cols,
		func(r tableRow, col int) {
			text := ""
			if col >= 0 && col < len(r.cells) {
				text = r.cells[col]
			}
			ui.Text(text)
		}).Select(b.sig)
	tbl.OnChange(func() {
		if v, ok := b.userEdit(); ok {
			sl.fireEvent(st, "change", map[string]any{"value": v})
		}
	})
	el := sl.finish(tbl.Element, st, anim, forceClick)
	ui.Effect(func() {
		if propBool(st.node.Get().Props, "follow-end") {
			el.FollowEnd()
		}
	})
	return el
}

func (sl *slotState) renderRating(st *nodeState, anim func() s.Attr, forceClick bool) ui.Element {
	n := st.node.Peek()
	maxStars := 5.0
	if v, ok := propFloat(n.Props, "max"); ok {
		maxStars = v
	}
	b := bind(sl.input.idxs, modelKeyOr(n, "idx:"), int(numProp(n.Props, "selected")))
	el := ui.Rating(b.sig, int(maxStars))
	el.OnChange(func() {
		if v, ok := b.userEdit(); ok {
			sl.fireEvent(st, "change", map[string]any{"value": v})
		}
	})
	return sl.finish(el, st, anim, forceClick)
}

// renderPopover:两个子节点,第一个锚点、第二个面板。点锚点翻转开合,
// 点外部/Esc 由原生 Popover 关;开合变化经 change {open} 回传。
func (sl *slotState) renderPopover(st *nodeState, anim func() s.Attr) ui.Element {
	n := st.node.Peek()
	openProp, _ := n.Props["open"].(bool)
	b := bind(sl.input.pops, modelKeyOr(n, "open:"), openProp)
	// 用户开合(锚点/外部/Esc)→ change;JS 下发 popSync 已更新 shadow,不回报。
	ui.Watch(b.sig.Get, func(v, prev bool) {
		if v == prev {
			return
		}
		if _, ok := popUser(b); ok {
			sl.fireEvent(st, "change", map[string]any{"open": v})
		}
	})
	var el ui.Element
	ui.DynamicOn(func() string {
		kids := st.kids.Get()
		keys := make([]string, len(kids))
		for i, k := range kids {
			keys[i] = k.rowKey()
		}
		return strings.Join(keys, ",")
	}, func(string) {
		kids := st.kids.Peek()
		if len(kids) != 2 {
			el = ui.Column()
			el = sl.finish(el, st, anim, false)
			el.Children(func() { sl.renderKids(st) })
			return
		}
		anchor := sl.renderNode(kids[0], true)
		// 锚点点击翻转开合;锚点自己绑的 click 一并派发
		// (renderNode 里的 OnClick 被这里覆盖,故手动补发)。
		anchorState := sl.nodes[kids[0].key]
		anchor = anchor.OnClick(func() {
			b.sig.Set(!b.sig.Peek())
			if anchorState != nil {
				sl.fireEvent(anchorState, "click", nil)
			}
		})
		panelRef := kids[1]
		placement := popoverPlacement(st.node.Peek().Props)
		ui.Popover(anchor, b.sig, func(panel ui.Element) {
			panel.Style(s.Dynamic(func() s.Attr {
				return styleFor("Popover", st.node.Get().Props)
			}))
			sl.renderNode(panelRef, false)
		}, placement)
		el = anchor
	})
	return el
}

func popoverPlacement(props map[string]any) ui.Placement {
	switch strings.ToLower(stringOf(props["placement"])) {
	case "top":
		return ui.Placement{Side: ui.SideTop}
	case "left":
		return ui.Placement{Side: ui.SideLeft}
	case "right":
		return ui.Placement{Side: ui.SideRight}
	default:
		return ui.Placement{Side: ui.SideBottom}
	}
}

// renderModal:模态弹窗,内容由组件自己画;遮罩/Esc 关闭经 change
// {value} 回传,JS 旧值不会把用户关掉的弹窗重开(popSync)。
func (sl *slotState) renderModal(st *nodeState, anim func() s.Attr) ui.Element {
	n := st.node.Peek()
	b := bind(sl.input.pops, modelKeyOr(n, "open:"), propBool(n.Props, "open"))
	ui.Watch(b.sig.Get, func(v, prev bool) {
		if v == prev {
			return
		}
		if _, ok := popUser(b); ok {
			sl.fireEvent(st, "change", map[string]any{"value": v})
		}
	})
	ui.Dialog(b.sig, func(panel ui.Element) {
		panel.Label(func() string {
			if title, _ := st.node.Get().Props["title"].(string); title != "" {
				return title
			}
			return "对话框"
		})
		panel.Style(s.Dynamic(func() s.Attr {
			return modalStyleFor(st.node.Get().Props, ui.Current().Size().Get())
		}))
		sl.renderKids(st)
	})
	// 弹层本体由 mygo 管理;占位零尺寸 Box(Spacer 会抢父容器剩余高度)。
	return ui.Box()
}

// modalStyleFor 把 Modal 的百分比宽高换算成窗口尺寸对应的 DIP:
// Dialog 面板在内缩容器里,直接给百分比会按容器再取一次,比约定的
// 窗口百分比小。其余布局属性与 Column 相同。
func modalStyleFor(props map[string]any, size ui.Size) s.Attr {
	out := props
	copied := false
	for _, axis := range []struct {
		key   string
		total float32
	}{{"width", size.Width}, {"height", size.Height}} {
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
		out[axis.key] = float64(axis.total) * pct / 100
	}
	return styleFor("Modal", out)
}

// renderAlert:模态确认框。按钮点击 → action {index,label} + change;
// Esc 关闭 → dismiss + change。JS 的 open 是权威值。
func (sl *slotState) renderAlert(st *nodeState, anim func() s.Attr) ui.Element {
	n := st.node.Peek()
	b := bind(sl.input.bools, modelKeyOr(n, "open:"), propBool(n.Props, "open"))
	actionFired := false
	ui.Watch(b.sig.Get, func(v, prev bool) {
		if v == prev {
			return
		}
		if v {
			actionFired = false
			return
		}
		if _, ok := b.userEdit(); ok {
			if !actionFired {
				sl.fireEvent(st, "dismiss", nil)
			}
			sl.fireEvent(st, "change", map[string]any{"value": false})
		}
		actionFired = false
	})
	// buttons 是构造参数:变了重建 AlertDialog,open 绑定不变。
	ui.DynamicOn(func() string {
		return stringOf(st.node.Get().Props["buttons"])
	}, func(buttons string) {
		var labels []string
		if buttons != "" {
			labels = strings.Split(buttons, ",")
		}
		alertButtons := make([]ui.AlertButton, len(labels))
		for i, label := range labels {
			i, label := i, label
			alertButtons[i] = ui.AlertButton{
				Label: label,
				OnClick: func() {
					actionFired = true
					sl.fireEvent(st, "action", map[string]any{"index": float64(i), "label": label})
				},
			}
		}
		ui.AlertDialog(b.sig,
			func() string {
				if title, _ := st.node.Get().Props["title"].(string); title != "" {
					return title
				}
				return "提示"
			},
			func() string {
				msg, _ := st.node.Get().Props["message"].(string)
				return msg
			},
			alertButtons...)
	})
	return ui.Box()
}
