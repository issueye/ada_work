// Package chain 是各 seam 共用的装饰器链机制:provider 安装底座,
// policy 注册装饰器,consumer 取组装后的实现。
//
// 为什么单独成包:fs/shell/workspace/secrets 四份 Chain 与 llm
// Registry 的装饰器部分是同一套同构实现(排序、disposer、诊断),
// 各存一份时修一个排序 bug 要改五处。与 seamerr 同理,这是跨 seam
// 的公共机制,不是插件(无 plugin.json,不进注册表);各 seam 包以
// 嵌入方式保留自己的 Chain 类型身份与方法签名,错误文案仍由各
// seam 经 Options 注入,契约面不变。
//
// 为什么用装饰器而不是事件:安全闸必须确定性、可排序、同步可拒;
// 事件监听器可能 panic、可能不调 next,不适合做安全边界(AGENTS §1.4)。
package chain

import (
	"context"
	"sort"
	"sync"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
)

// Options 是各 seam 注入的错误构造与历史语义开关。错误工厂缺失
// 是编程错误,构造期直接 panic,避免运行期才发现文案为空。
type Options struct {
	// NilBase 在 Install(nil) 时构造错误。
	NilBase func() error
	// DuplicateBase 在重复 Install 时构造错误。
	DuplicateBase func() error
	// NilDecorator 在 Decorate(nil) 时构造错误。
	NilDecorator func() error
	// NoBase 在未安装底座就 Get 时构造错误。
	NoBase func() error
	// ResetOnBaseDispose 复刻 secrets 的历史语义:底座 disposer
	// 无条件清空底座与全部装饰器且可重复调用。其余 seam 是
	// once + 身份校验,只摘自己的底座、保留装饰器。
	ResetOnBaseDispose bool
}

type decoration[T any] struct {
	id       uint64
	fn       func(T) T
	priority int
}

// core 是装饰器集合的共享实现:Chain 与 Decorators 都嵌入它,
// Decorate/Applied/AppliedIDs 因此只有一份。
type core[T any] struct {
	mu           sync.Mutex
	items        []decoration[T]
	seq          uint64
	nilDecorator func() error
}

// Decorate 注册装饰器;priority 高者在外层(先判),同级后注册者在外层。
// 返回的 disposer 摘掉该装饰器,重复调用无副作用。
func (c *core[T]) Decorate(fn func(T) T, priority int) (contract.Dispose, error) {
	if fn == nil {
		return nil, c.nilDecorator()
	}
	c.mu.Lock()
	c.seq++
	d := decoration[T]{id: c.seq, fn: fn, priority: priority}
	c.items = append(c.items, d)
	c.mu.Unlock()

	return func(context.Context) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i := range c.items {
			if c.items[i].id == d.id {
				c.items = append(c.items[:i], c.items[i+1:]...)
				break
			}
		}
		return nil
	}, nil
}

// sorted 返回装饰器副本:优先级升序(低在内层),同级注册序升序
// (后注册更靠外)。调用方须持有 c.mu。
func (c *core[T]) sorted() []decoration[T] {
	items := make([]decoration[T], len(c.items))
	copy(items, c.items)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].priority != items[j].priority {
			return items[i].priority < items[j].priority
		}
		return items[i].id < items[j].id
	})
	return items
}

// apply 把装饰器依次包到 base 上。调用方须持有 c.mu——与合并前
// 各 seam 一致,组装期间装饰器集合不变;装饰器工厂不得回调本链。
func (c *core[T]) apply(base T) T {
	cur := base
	for _, d := range c.sorted() {
		cur = d.fn(cur)
	}
	return cur
}

// Applied 返回装饰器的优先级序列(外层到内层,诊断用)。
func (c *core[T]) Applied() []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	items := c.sorted()
	out := make([]int, 0, len(items))
	for i := len(items) - 1; i >= 0; i-- {
		out = append(out, items[i].priority)
	}
	return out
}

// AppliedIDs 返回当前装饰器 id(升序,诊断用)。secrets 的
// Applied 历史上返回 id 而非优先级,经此保留。
func (c *core[T]) AppliedIDs() []uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]uint64, 0, len(c.items))
	for _, it := range c.items {
		out = append(out, it.id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Decorators 是只有装饰器、没有单一底座的形态(llm Registry 按名
// 选 provider,装饰器叠在选中的 provider 上)。
type Decorators[T any] struct {
	core[T]
}

// NewDecorators 构造空装饰器集;nilDecorator 构造 Decorate(nil) 的错误。
func NewDecorators[T any](nilDecorator func() error) *Decorators[T] {
	if nilDecorator == nil {
		panic("chain: NilDecorator 错误工厂不能为 nil")
	}
	return &Decorators[T]{core: core[T]{nilDecorator: nilDecorator}}
}

// Apply 把全部装饰器包到 base 上(顺序同 Chain.Get)。
func (d *Decorators[T]) Apply(base T) T {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.apply(base)
}

// Chain 是单底座装饰器链:T 是 seam 接口(fs.FS/shell.Shell 等)。
// 各 seam 以嵌入保留自己的 Chain 类型:
//
//	type Chain struct { *chain.Chain[FS] }
type Chain[T comparable] struct {
	core[T]
	base    T
	hasBase bool
	opts    Options
}

// New 构造空链。Options 的四个错误工厂必须齐全。
func New[T comparable](opts Options) *Chain[T] {
	if opts.NilBase == nil || opts.DuplicateBase == nil || opts.NilDecorator == nil || opts.NoBase == nil {
		panic("chain: Options 错误工厂必须齐全")
	}
	return &Chain[T]{core: core[T]{nilDecorator: opts.NilDecorator}, opts: opts}
}

// Install 安装底座实现;重复安装报错(一个 seam 只能有一个实现)。
// disposer 摘掉底座:默认 once + 身份校验(不误摘后来者);
// ResetOnBaseDispose 时无条件清空底座与装饰器(secrets 历史语义)。
func (c *Chain[T]) Install(base T) (contract.Dispose, error) {
	var zero T
	if base == zero {
		return nil, c.opts.NilBase()
	}
	c.mu.Lock()
	if c.hasBase {
		c.mu.Unlock()
		return nil, c.opts.DuplicateBase()
	}
	c.base = base
	c.hasBase = true
	c.mu.Unlock()

	if c.opts.ResetOnBaseDispose {
		return func(context.Context) error {
			c.mu.Lock()
			c.base = zero
			c.hasBase = false
			c.items = nil
			c.mu.Unlock()
			return nil
		}, nil
	}
	var once bool
	return func(context.Context) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !once && c.hasBase && c.base == base {
			c.base = zero
			c.hasBase = false
			once = true
		}
		return nil
	}, nil
}

// Get 组装当前链:未安装底座返回 Options.NoBase 的错误。
func (c *Chain[T]) Get() (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasBase {
		var zero T
		return zero, c.opts.NoBase()
	}
	return c.apply(c.base), nil
}

// Base 返回未装饰的底座(宿主适配层诊断用,如 fs Chain.Root)。
func (c *Chain[T]) Base() (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.base, c.hasBase
}
