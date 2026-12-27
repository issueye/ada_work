package mygoui

// Renderer 把 widget 树渲染进宿主自己的 mygo 窗口(retained):
// 宿主在 view 里调一次 View(slotID),之后 ApplyTree 从任意 goroutine
// 投递新树,Renderer 对账到已有元素上——同 ID 同 tag 的节点复用元素,
// 只更新变化的 props/子节点,焦点、光标、滚动位置不丢。
//
// 线程:View 只在宿主主线程(view 回调)调用;ApplyTree 任意 goroutine,
// 内部经 ui.Context.Post 回主线程对账。View 挂载前的树先存着,挂载时应用。

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/issueye/ada_t/backend"
	"github.com/issueye/ada_t/lobe"
	"github.com/issueye/ada_t/widget"
)

// Renderer 是「渲染进现有窗口」的 retained 渲染器,按 slot 独立保存
// 节点状态与输入绑定。
type Renderer struct {
	mu        sync.Mutex
	slots     map[string]*slotState
	dispatch  backend.DispatchFunc
	lobeOn    bool        // View 挂载时应用 lobe 原生主题(默认关闭:宿主自管主题)
	lobeTheme *lobe.Theme // nil 用 lobe.Default()
}

// NewRenderer 创建渲染器。
func NewRenderer() *Renderer {
	return &Renderer{slots: map[string]*slotState{}}
}

// SetDispatch 注入事件回传(槽位 id 会作为 winID 传给回调;通常再转 rt.Fire)。
func (r *Renderer) SetDispatch(fn backend.DispatchFunc) {
	r.mu.Lock()
	r.dispatch = fn
	r.mu.Unlock()
}

// SetLobeTheme 开启 lobe 原生主题:View 挂载时应用到宿主窗口
// (明/暗跟随系统);t 为 nil 时用 lobe.Default()。关闭见 DisableLobeTheme。
// 注意这会改整个宿主窗口的主题,与旧版每帧 SetTheme 语义一致。
func (r *Renderer) SetLobeTheme(t *lobe.Theme) {
	r.mu.Lock()
	r.lobeOn = true
	r.lobeTheme = t
	r.mu.Unlock()
}

// DisableLobeTheme 关闭 lobe 原生主题(默认即关闭)。
func (r *Renderer) DisableLobeTheme() {
	r.mu.Lock()
	r.lobeOn = false
	r.mu.Unlock()
}

func (r *Renderer) slot(id string) *slotState {
	r.mu.Lock()
	defer r.mu.Unlock()
	sl, ok := r.slots[id]
	if !ok {
		sl = &slotState{
			id:      id,
			r:       r,
			root:    ui.NewSignalFunc[[]kidRef](nil, slices.Equal),
			nodes:   map[string]*nodeState{},
			input:   newWinInput(),
			scrolls: map[string]*ui.ScrollState{},
		}
		r.slots[id] = sl
	}
	return sl
}

// View 在宿主 view 里挂载一个槽位(retained:只调一次,之后靠 ApplyTree
// 更新)。同一槽位只应挂载一处;树未到时画占位文本。
func (r *Renderer) View(slotID string) {
	sl := r.slot(slotID)
	ctx := ui.Current()
	r.mu.Lock()
	lobeOn, lobeTheme := r.lobeOn, r.lobeTheme
	r.mu.Unlock()
	if lobeOn {
		if lobeTheme == nil {
			lobeTheme = lobe.Default()
		}
		lobeTheme.ApplyNative(ctx)
	}
	sl.mu.Lock()
	sl.ctx = ctx
	// 重挂载(窗口重开/换窗)时重放最新树:上一棵树的对账可能还
	// Post 在旧 ctx 的队列里,旧窗不再帧就永远不落地,新窗会停在
	// 旧状态(如宠物已展开却仍画收起态)。reconcile 幂等,旧队列
	// 之后再跑一遍无害。
	latest, hasLatest := sl.latest, sl.hasLatest
	sl.mu.Unlock()
	if hasLatest {
		sl.reconcile(latest)
	}
	ui.Show(func() bool { return len(sl.root.Get()) == 0 }, func() {
		ui.Text("…")
	})
	ui.For(sl.root, func(ref kidRef) string { return ref.key }, func(ref kidRef) {
		sl.renderNode(ref, false)
	})
}

// ApplyTree 提交槽位最新树(nil 表示卸载);任意 goroutine 可调。
func (r *Renderer) ApplyTree(slotID string, tree *widget.Node) {
	sl := r.slot(slotID)
	sl.mu.Lock()
	sl.latest, sl.hasLatest = tree, true
	ctx := sl.ctx
	sl.mu.Unlock()
	if ctx == nil {
		return
	}
	ctx.Post(func() { sl.reconcile(tree) })
}

// Forget 释放一个槽位的全部状态(插件卸载时调用)。已挂载的 View
// 仍绑在旧状态上(显示为空),宿主应同时把 View 从界面结构里移除;
// 之后再 View 同名槽位会建全新状态。
func (r *Renderer) Forget(slotID string) {
	r.mu.Lock()
	delete(r.slots, slotID)
	r.mu.Unlock()
}

// kidRef 是子节点引用:对账键 + tag。For 按 key 复用行,tag 变了
// key 里带 tag 后缀,行重建(元素类型不同不能复用)。
type kidRef struct {
	key string
	tag string
}

func (ref kidRef) rowKey() string { return ref.key + "\x00" + ref.tag }

// nodeState 是一个 widget 节点的 retained 状态:当前节点(props/events)
// 与子节点引用,都是 signal,元素绑定它们。
type nodeState struct {
	key  string
	tag  string
	node *ui.Signal[*widget.Node]
	kids *ui.Signal[[]kidRef]
	// 上次对账的 props/events 快照:调用方原地改树再 Apply 时
	// 同指针比较会漏检,快照浅拷贝保证变化被发现。
	prevProps  map[string]any
	prevEvents map[string]string
	prevModel  string
	prevSiv    bool
}

// slotState 是一个窗口/槽位的渲染状态。nodes/input/scrolls 只在
// 主线程访问(reconcile 与控件回调);mu 只护 ctx/latest 的跨线程交接。
type slotState struct {
	id string
	r  *Renderer

	mu        sync.Mutex
	ctx       *ui.Context
	latest    *widget.Node
	hasLatest bool

	root    *ui.Signal[[]kidRef]
	nodes   map[string]*nodeState
	input   *winInput
	scrolls map[string]*ui.ScrollState
}

func (sl *slotState) fire(hid string, payload any) {
	sl.r.mu.Lock()
	fn := sl.r.dispatch
	sl.r.mu.Unlock()
	if fn != nil && hid != "" {
		fn(sl.id, hid, payload)
	}
}

// fireEvent 按节点当前 events 表派发事件(handler id 可能随树变化)。
func (sl *slotState) fireEvent(st *nodeState, ev string, payload any) {
	if hid := st.node.Peek().Events[ev]; hid != "" {
		sl.fire(hid, payload)
	}
}

// reconcile 把新树对账到已有节点状态上(主线程)。同 key 同 tag 复用,
// props/events 变了才 Set 节点 signal(绑定只在真变时重跑);
// 子节点引用变了才 Set kids(For 只增删移动变化的行)。
func (sl *slotState) reconcile(tree *widget.Node) {
	seen := map[string]bool{}
	var refs []kidRef
	if tree != nil {
		refs = []kidRef{sl.walk(tree, "", 0, seen)}
	}
	if !slices.Equal(sl.root.Peek(), refs) {
		sl.root.Set(refs)
	}
	for key := range sl.nodes {
		if !seen[key] {
			delete(sl.nodes, key)
		}
	}
}

// walk 对账一个节点并递归子节点,返回它的引用。stagger 由父容器
// 在调用前注入子节点 props(见 walkChildren)。
func (sl *slotState) walk(n *widget.Node, parentKey string, index int, seen map[string]bool) kidRef {
	key := n.ID
	if key == "" {
		// 无 ID 节点(根/测试树)用路径键;重排会重建,语义与无 key 一致。
		key = parentKey + "/" + strconv.Itoa(index)
	}
	seen[key] = true
	st, ok := sl.nodes[key]
	if !ok || st.tag != n.Tag {
		st = &nodeState{
			key: key,
			tag: n.Tag,
			// 永不相等:调用方可能原地改树再 Apply,同指针 Set 也要通知
			// (是否真变由 snapshot 比较把关,只在变化时 Set)。
			node: ui.NewSignalFunc(n, func(a, b *widget.Node) bool { return false }),
			kids: ui.NewSignalFunc[[]kidRef](nil, slices.Equal),
		}
		st.snapshot(n)
		sl.nodes[key] = st
	} else if !st.sameAs(n) {
		st.snapshot(n)
		st.node.Set(n)
	}
	sl.syncModel(n)

	stagger, _ := propFloat(n.Props, "stagger")
	reverse := strings.EqualFold(stringOf(n.Props["stagger-from"]), "end")
	refs := make([]kidRef, 0, len(n.Children))
	for i, ch := range n.Children {
		eff := withStagger(ch, i, len(n.Children), stagger, reverse)
		refs = append(refs, sl.walk(eff, key, i, seen))
	}
	if !slices.Equal(st.kids.Peek(), refs) {
		st.kids.Set(refs)
	}
	return kidRef{key: key, tag: n.Tag}
}

// snapshot 记录节点自身状态(不含子节点,子节点走 kids 引用)。
func (st *nodeState) snapshot(n *widget.Node) {
	st.prevProps = copyMap(n.Props)
	st.prevEvents = copyMap(n.Events)
	st.prevModel = n.Model
	st.prevSiv = n.ScrollIntoView
}

// sameAs 比较新节点与快照是否一致。
func (st *nodeState) sameAs(n *widget.Node) bool {
	return st.prevModel == n.Model && st.prevSiv == n.ScrollIntoView &&
		reflect.DeepEqual(st.prevProps, n.Props) &&
		reflect.DeepEqual(st.prevEvents, n.Events)
}

func copyMap[K comparable, V any](m map[K]V) map[K]V {
	if m == nil {
		return nil
	}
	out := make(map[K]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// syncModel 把 JS 下发值同步进 a-model 绑定(主线程;不回报事件,
// 用户编辑由控件 OnChange 回报)。绑定在此创建,保证元素挂载时
// signal 已是 JS 当前值。
func (sl *slotState) syncModel(n *widget.Node) {
	in := sl.input
	switch n.Tag {
	case "TextInput":
		bind(in.texts, modelKeyOr(n, "text:"), strProp(n.Props, "value")).jsSync(strProp(n.Props, "value"))
	case "NumberInput", "Stepper", "Slider":
		bind(in.nums, modelKeyOr(n, "num:"), numProp(n.Props, "value")).jsSync(numProp(n.Props, "value"))
	case "Switch", "Checkbox":
		bind(in.bools, modelKeyOr(n, "bool:"), propBool(n.Props, "checked")).jsSync(propBool(n.Props, "checked"))
	case "Segmented", "Tabs":
		idx := choiceIndex(n)
		bind(in.idxs, modelKeyOr(n, "choice:"), idx).jsSync(idx)
	case "Split":
		def := numProp(n.Props, "size")
		if v, ok := propFloat(n.Props, "value"); ok {
			def = v
		}
		bind(in.f32s, modelKeyOr(n, "split:"), float32(def)).jsSync(float32(def))
	case "Table":
		idx := int(numProp(n.Props, "selected"))
		bind(in.idxs, modelKeyOr(n, "table:"), idx).jsSync(idx)
	case "Rating":
		idx := int(numProp(n.Props, "selected"))
		bind(in.idxs, modelKeyOr(n, "idx:"), idx).jsSync(idx)
	case "AlertDialog":
		// JS 的 open 是权威值(旧 syncBool 语义):下发即覆盖,用户关闭回报。
		bind(in.bools, modelKeyOr(n, "open:"), propBool(n.Props, "open")).jsSync(propBool(n.Props, "open"))
	case "Modal":
		popSync(bind(in.pops, modelKeyOr(n, "open:"), propBool(n.Props, "open")), propBool(n.Props, "open"), true)
	case "Popover":
		openProp, hasOpen := n.Props["open"].(bool)
		popSync(bind(in.pops, modelKeyOr(n, "open:"), openProp), openProp, hasOpen)
	}
}

func modelKeyOr(n *widget.Node, prefix string) string {
	if n.Model != "" {
		return n.Model
	}
	return prefix + n.ID
}

// choiceLabels 解析 Segmented/Tabs 的 options(逗号分隔)。
func choiceLabels(n *widget.Node) []string {
	if opts, ok := n.Props["options"].(string); ok && opts != "" {
		return strings.Split(opts, ",")
	}
	return nil
}

func choiceIndex(n *widget.Node) int {
	labels := choiceLabels(n)
	jsVal := strProp(n.Props, "value")
	for i, l := range labels {
		if l == jsVal {
			return i
		}
	}
	return 0
}

func sprintAny(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
