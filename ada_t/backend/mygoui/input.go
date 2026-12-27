package mygoui

// 输入绑定(a-model 双向同步),retained 版:后端按绑定键持有 signal,
// 控件直接绑 signal;用户编辑经控件 OnChange 回报,JS 值经对账
// (reconcile)同步进 signal(不回报)。shadow 是上次已知值(用户编辑
// 或 JS 下发),用来区分「JS 回声」与「JS 改值」:JS 值与 shadow 相同
// 不动 signal,保住光标/选区;不同才 Set。
//
// Popover/Modal 的 open 是例外:开合由原生弹层改 signal,JS 的 open
// 只是初始/外部控制值,只有 JS 值相对上一棵树发生变化时才覆盖,
// 否则用户刚关掉的弹层会被还没回传的旧值重新打开。

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

// binding 是一个 a-model 绑定:signal + shadow。
type binding[T comparable] struct {
	sig    *ui.Signal[T]
	shadow T
	// lastJS/hasJS 只给 popover 式绑定用:上棵树 JS 下发的值。
	lastJS T
	hasJS  bool
}

// winInput 是一个窗口/槽位的全部绑定状态。只在主线程访问
// (reconcile 经 Post、控件回调在主线程),mu 只防图片缓存的并发解码。
type winInput struct {
	texts  map[string]*binding[string]
	nums   map[string]*binding[float64]
	bools  map[string]*binding[bool]
	idxs   map[string]*binding[int]
	f32s   map[string]*binding[float32]
	pops   map[string]*binding[bool]
	images map[string]*cachedImage
	imgMu  sync.Mutex
	imgSeq int64
}

func newWinInput() *winInput {
	return &winInput{
		texts:  map[string]*binding[string]{},
		nums:   map[string]*binding[float64]{},
		bools:  map[string]*binding[bool]{},
		idxs:   map[string]*binding[int]{},
		f32s:   map[string]*binding[float32]{},
		pops:   map[string]*binding[bool]{},
		images: map[string]*cachedImage{},
	}
}

func bind[T comparable](m map[string]*binding[T], key string, jsVal T) *binding[T] {
	b, ok := m[key]
	if !ok {
		b = &binding[T]{sig: ui.NewSignal(jsVal), shadow: jsVal}
		m[key] = b
	}
	return b
}

// jsSync 把 JS 下发值同步进绑定:与 shadow 不同才 Set(不回报事件)。
func (b *binding[T]) jsSync(jsVal T) {
	if jsVal != b.shadow {
		b.shadow = jsVal
		b.sig.Set(jsVal)
	}
}

// userEdit 在控件 OnChange 时调用:值变了就更新 shadow 并回报。
// 返回是否回报(调用方据此 fire 事件)。
func (b *binding[T]) userEdit() (T, bool) {
	v := b.sig.Peek()
	if v == b.shadow {
		return v, false
	}
	b.shadow = v
	return v, true
}

// popSync 是 Popover/Modal open 的 JS 同步:只有 JS 值相对上棵树
// 变化(或首次带值)才覆盖本地开合状态。
func popSync(b *binding[bool], jsVal bool, has bool) {
	if !has {
		return
	}
	if !b.hasJS || b.lastJS != jsVal {
		b.hasJS = true
		b.lastJS = jsVal
		b.shadow = jsVal
		b.sig.Set(jsVal)
	}
}

// popUser 在原生弹层改了 open 后调用:与 shadow 不同才回报。
func popUser(b *binding[bool]) (bool, bool) {
	v := b.sig.Peek()
	if v == b.shadow {
		return v, false
	}
	b.shadow = v
	return v, true
}
