// bus.go 是宿主侧的通用事件总线机制:服务表、事件监听(含后台队列)、
// waterfall 优先级链、工具登记、私有 KV 与清理栈。
//
// 它原先住在 mmnode 的 host.go 里自研一份;下沉到这里后,任何宿主
// (mmnode、将来的嵌入方)都接同一份机制,只在适配层把回调接到
// 自己的运行时与日志出口。本文件只认机制词汇:服务值是 any,
// 监听器错误经回调上报,业务含义一概不进本包。
//
// 所有回调通常在宿主的 worker goroutine 上执行,但 Emit 可以跨
// goroutine 触发,所以内部状态一律加锁;钩子(OnProvide/OnError)
// 一律在锁外调用,回调里再碰总线不会死锁。
package pluginhost

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// 总线限额的默认值:它们是「误用保护」,不是业务流程。
const (
	// DefaultListenerTimeout 是单个同步监听器的预算。
	DefaultListenerTimeout = 30 * time.Second
	// DefaultMaxListeners 限制单事件的监听器数,防止监听器炸弹。
	DefaultMaxListeners = 256
	// DefaultMaxTools 限制工具登记数。
	DefaultMaxTools = 256
	// DefaultBackgroundQueue 是后台任务队列上限;满了丢弃并上报,不阻塞事件。
	DefaultBackgroundQueue = 16
)

// ListenerFunc 是一条已注册的「宿主 → 脚本」回调。
// 用类型别名而非新类型:宿主适配层能把 Bus 方法直接塞进
// 运行时回调字段,不必逐个写转发闭包。
type ListenerFunc = func(ctx context.Context, payload any) (any, error)

// WaterfallFunc 是一条中间件:可改写输入,也可不调 next 直接否决。
type WaterfallFunc = func(ctx context.Context, input any, next func(any) (any, error)) (any, error)

// ToolFunc 是已登记工具的调用口;登记方决定有没有调用入口。
type ToolFunc = func(ctx context.Context, args any) (any, error)

// BusOptions 是总线的钩子与限额;零值用默认限额、钩子为空。
type BusOptions struct {
	// OnProvide 在服务落表后、锁外调用;返回 error 会撤销这次登记
	// 并把错误原样返回给 Provide 的调用方。服务值是 any,宿主在
	// 适配层做类型断言(例如 mmnode 需要具体的服务句柄类型)。
	OnProvide func(name string, value any) error
	// OnError 接收监听器失败与后台队列满丢弃的诊断文本;
	// nil 表示丢弃(与「监听器抛错不影响 Emit」的约定一致)。
	OnError func(text string)
	// ListenerTimeout 是单个监听器的默认预算;零值用 DefaultListenerTimeout。
	ListenerTimeout time.Duration
	// MaxListeners 是单事件监听器上限;零值用 DefaultMaxListeners。
	MaxListeners int
	// MaxTools 是工具登记上限;零值用 DefaultMaxTools。
	MaxTools int
	// BackgroundQueue 是后台队列上限;零值用 DefaultBackgroundQueue。
	BackgroundQueue int
}

// listener 是一条已注册的监听;字段含义见 On/OnBackground。
type listener struct {
	invoke  ListenerFunc
	timeout time.Duration
	// background 表示它是后台监听:事件到达只排队,处理在独立调用里跑。
	background bool
}

// wfEntry 是一条 waterfall 中间件;priority 越大越先执行。
type wfEntry struct {
	priority int
	invoke   WaterfallFunc
}

// toolEntry 是一个已登记的工具定义;总线只登记,不提供调用入口。
type toolEntry struct {
	name     string
	summary  string
	input    map[string]any
	readOnly bool
	timeout  time.Duration
	tags     []string
	invoke   ToolFunc
}

// Bus 是通用事件总线:服务表 + 监听器 + waterfall + 工具登记 +
// 私有 KV + effects 清理栈。零值不可用,用 NewBus 构造。
type Bus struct {
	opts BusOptions

	mu         sync.Mutex
	services   map[string]any
	listeners  map[string][]listener
	waterfall  map[string][]wfEntry
	tools      map[string]toolEntry
	store      map[string]string
	background int

	// cleanups 是 effects 清理栈:Close 时逆序执行,只执行一次。
	cleanups []func(context.Context) error
	closed   bool
}

// NewBus 构造总线;限额零值取默认值。
func NewBus(opts BusOptions) *Bus {
	if opts.ListenerTimeout <= 0 {
		opts.ListenerTimeout = DefaultListenerTimeout
	}
	if opts.MaxListeners <= 0 {
		opts.MaxListeners = DefaultMaxListeners
	}
	if opts.MaxTools <= 0 {
		opts.MaxTools = DefaultMaxTools
	}
	if opts.BackgroundQueue <= 0 {
		opts.BackgroundQueue = DefaultBackgroundQueue
	}
	return &Bus{
		opts:      opts,
		services:  map[string]any{},
		listeners: map[string][]listener{},
		waterfall: map[string][]wfEntry{},
		tools:     map[string]toolEntry{},
		store:     map[string]string{},
	}
}

// report 把一条诊断交给 OnError 钩子(锁外调用)。
func (b *Bus) report(text string) {
	if b.opts.OnError != nil {
		b.opts.OnError(text)
	}
}

// Provide 登记一个服务(ctx.provide 的机制面)。
//
// OnProvide 在锁外调用(回调里可能再去碰宿主状态);它返回 error
// 时撤销登记——「注册失败」不能留下一个半成品服务在表里。
func (b *Bus) Provide(name string, value any) error {
	if value == nil {
		return fmt.Errorf("ctx.provide: 服务 %q 为 nil", name)
	}
	b.mu.Lock()
	if _, exists := b.services[name]; exists {
		b.mu.Unlock()
		return fmt.Errorf("ctx.provide: 服务 %q 已存在", name)
	}
	b.services[name] = value
	b.mu.Unlock()
	if b.opts.OnProvide != nil {
		if err := b.opts.OnProvide(name, value); err != nil {
			b.mu.Lock()
			delete(b.services, name)
			b.mu.Unlock()
			return err
		}
	}
	return nil
}

// Service 按名查已登记的服务;不存在返回 (nil, false)。
func (b *Bus) Service(name string) (any, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.services[name]
	return v, ok
}

// ServiceNames 返回已提供服务的名字(排序),供诊断与清单打印。
func (b *Bus) ServiceNames() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, 0, len(b.services))
	for name := range b.services {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Emit 同步广播给已注册的监听器(ctx.emit 的机制面)。
//
// 监听器抛错只经 OnError 上报,不影响 Emit 本身:一个后台刷新
// 失败不该毁掉触发它的那次调用。
func (b *Bus) Emit(event string, payload any) error {
	if event == "" {
		return fmt.Errorf("ctx.emit: 事件名不能为空")
	}
	b.mu.Lock()
	items := append([]listener{}, b.listeners[event]...)
	b.mu.Unlock()

	for _, l := range items {
		if l.background {
			// 事件已经到达:只把载荷排队,真正的处理在独立调用里跑。
			b.enqueue(event, l, payload)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), l.timeout)
		_, err := l.invoke(ctx, payload)
		cancel()
		if err != nil {
			b.report(fmt.Sprintf("监听器处理 %q 失败: %v", event, err))
		}
	}
	return nil
}

// enqueue 投递一次后台处理;队列满时丢弃并上报(不阻塞事件)。
func (b *Bus) enqueue(event string, l listener, payload any) {
	b.mu.Lock()
	if b.background >= b.opts.BackgroundQueue {
		b.mu.Unlock()
		b.report(fmt.Sprintf("后台监听队列已满,丢弃 %q 的一次事件", event))
		return
	}
	b.background++
	b.mu.Unlock()

	go func() {
		defer func() {
			b.mu.Lock()
			b.background--
			b.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), l.timeout)
		defer cancel()
		if _, err := l.invoke(ctx, payload); err != nil {
			b.report(fmt.Sprintf("后台监听处理 %q 失败: %v", event, err))
		}
	}()
}

// On 注册同步监听(ctx.on 的机制面)。
func (b *Bus) On(event string, invoke ListenerFunc) error {
	return b.addListener(event, listener{invoke: invoke, timeout: b.opts.ListenerTimeout})
}

// OnBackground 注册后台监听:事件到达只排队,处理在独立调用里跑,
// timeout 是该次调用的预算(零值用默认监听预算)。
func (b *Bus) OnBackground(event string, invoke ListenerFunc, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = b.opts.ListenerTimeout
	}
	return b.addListener(event, listener{invoke: invoke, timeout: timeout, background: true})
}

// addListener 是两条注册路径共用的限额与落表逻辑。
func (b *Bus) addListener(event string, l listener) error {
	if event == "" {
		return fmt.Errorf("ctx.on: 事件名不能为空")
	}
	if l.invoke == nil {
		return fmt.Errorf("ctx.on: handler 不能为空")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.listeners[event]) >= b.opts.MaxListeners {
		return fmt.Errorf("ctx.on: 事件 %q 的监听器超过上限 %d", event, b.opts.MaxListeners)
	}
	b.listeners[event] = append(b.listeners[event], l)
	return nil
}

// Effect 登记一个清理函数(ctx.effect 的机制面):Close 时逆序执行。
func (b *Bus) Effect(label string, dispose func(ctx context.Context) error) error {
	if dispose == nil {
		return fmt.Errorf("ctx.effect: cleanup 不能为空")
	}
	b.AddCleanup(func(ctx context.Context) error {
		if err := dispose(ctx); err != nil {
			return fmt.Errorf("effect %q 清理失败: %w", label, err)
		}
		return nil
	})
	return nil
}

// AddCleanup 是宿主侧往清理栈登记的入口(如会话释放);
// 先登记者后执行。已 Close 时立刻执行它(避免泄漏),错误丢弃。
func (b *Bus) AddCleanup(fn func(ctx context.Context) error) {
	if fn == nil {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = fn(context.Background())
		return
	}
	b.cleanups = append(b.cleanups, fn)
	b.mu.Unlock()
}

// Close 逆序执行全部清理,返回错误列表;可重复调用,只执行一次。
func (b *Bus) Close(ctx context.Context) []error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	fns := b.cleanups
	b.cleanups = nil
	b.mu.Unlock()

	var errs []error
	for i := len(fns) - 1; i >= 0; i-- {
		if err := fns[i](ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// Waterfall 登记一条不带优先级的中间件(等价优先级 0)。
func (b *Bus) Waterfall(event string, invoke WaterfallFunc) error {
	return b.WaterfallPriority(event, 0, invoke)
}

// WaterfallPriority 登记一条中间件:priority 越大越先执行,同级按注册顺序。
func (b *Bus) WaterfallPriority(event string, priority int, invoke WaterfallFunc) error {
	if event == "" {
		return fmt.Errorf("ctx.waterfall: 事件名不能为空")
	}
	if invoke == nil {
		return fmt.Errorf("ctx.waterfall: handler 不能为空")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.waterfall[event] = append(b.waterfall[event], wfEntry{priority: priority, invoke: invoke})
	return nil
}

// RunWaterfall 让宿主侧跑一遍中间件链。
//
// 顺序在调用时排序:注册顺序不影响结果,高优先级在外层。
// 链尾的 next 直接返回入参(恒等),中间件不调 next 即否决下游。
func (b *Bus) RunWaterfall(ctx context.Context, event string, input any) (any, error) {
	b.mu.Lock()
	entries := append([]wfEntry{}, b.waterfall[event]...)
	b.mu.Unlock()
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].priority > entries[j].priority
	})
	var call func(i int, value any) (any, error)
	call = func(i int, value any) (any, error) {
		if i >= len(entries) {
			return value, nil
		}
		return entries[i].invoke(ctx, value, func(next any) (any, error) {
			return call(i+1, next)
		})
	}
	return call(0, input)
}

// Tool 登记一个工具(ctx.tool 的机制面):总线只登记,不提供调用入口。
//
// 保留登记面是为了让「同一份脚本在不同宿主都能跑」:拒绝登记会让
// apply 期注册工具的常见写法在没有调用入口的宿主上直接失败。
func (b *Bus) Tool(name, summary string, input map[string]any, readOnly bool, timeout time.Duration, tags []string, invoke ToolFunc) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("ctx.tool: name 不能为空")
	}
	if invoke == nil {
		return fmt.Errorf("ctx.tool: handler 不能为空")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.tools) >= b.opts.MaxTools {
		return fmt.Errorf("ctx.tool: 工具数超过上限 %d", b.opts.MaxTools)
	}
	if _, exists := b.tools[name]; exists {
		return fmt.Errorf("ctx.tool: 工具 %q 重复注册", name)
	}
	b.tools[name] = toolEntry{name: name, summary: summary, input: input, readOnly: readOnly, timeout: timeout, tags: append([]string(nil), tags...), invoke: invoke}
	return nil
}

// ToolNames 返回已登记的工具名(排序),供诊断与清单打印。
func (b *Bus) ToolNames() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, 0, len(b.tools))
	for name := range b.tools {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// StoreGet 实现私有 KV 的读:键不存在返回 "null"。
func (b *Bus) StoreGet(_ context.Context, key string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if v, ok := b.store[key]; ok {
		return v, nil
	}
	return "null", nil
}

// StoreSet 实现私有 KV 的写;值是 JSON 文本,原样保存。
func (b *Bus) StoreSet(_ context.Context, key, valueJSON string) error {
	if key == "" {
		return fmt.Errorf("ctx.store.set: key 不能为空")
	}
	b.mu.Lock()
	b.store[key] = valueJSON
	b.mu.Unlock()
	return nil
}

// StoreDelete 实现私有 KV 的删;删不存在的键不算错误。
func (b *Bus) StoreDelete(_ context.Context, key string) error {
	b.mu.Lock()
	delete(b.store, key)
	b.mu.Unlock()
	return nil
}

// StoreList 返回带前缀的键名数组 JSON(排序)。
func (b *Bus) StoreList(_ context.Context, prefix string) (string, error) {
	b.mu.Lock()
	keys := make([]string, 0, len(b.store))
	for k := range b.store {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	b.mu.Unlock()
	sort.Strings(keys)
	out, err := json.Marshal(keys)
	if err != nil {
		return "", err
	}
	return string(out), nil
}
