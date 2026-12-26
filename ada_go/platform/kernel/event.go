package kernel

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
)

// applyOnOption 把契约选项落到内部监听器上。原 WithOnce 全仓零引用,
// 冻结前连同 once 机制一并删除,不进契约面。
func applyOnOption(l *listener, o contract.OnOption) {
	if o.PrioritySet {
		l.priority = o.Priority
	}
	if o.Timeout > 0 {
		l.timeout = o.Timeout
	}
}

type listener struct {
	id       uint64
	name     string
	priority int
	timeout  time.Duration
	h        contract.Handler
	w        contract.WaterfallHandler
	owner    string
}

// listenerResult 是监听器的返回值。它经带缓冲 channel 回传:
// 超时后监听器 goroutine 仍会写一次结果,缓冲保证它不会永久阻塞在发送上。
type listenerResult struct {
	value any
	err   error
}

// eventHub 保存全部监听器。它只做分发,不认识任何事件语义。
type eventHub struct {
	mu         sync.Mutex
	ls         map[string][]*listener
	seq        atomic.Uint64
	defTimeout time.Duration
	sealed     bool // App.Stop 之后封口:不再派发任何事件
}

func newEventHub(defTimeout time.Duration) *eventHub {
	if defTimeout <= 0 {
		defTimeout = 2 * time.Second
	}
	if defTimeout > contract.MaxListenerTimeout {
		defTimeout = contract.MaxListenerTimeout
	}
	return &eventHub{ls: make(map[string][]*listener), defTimeout: defTimeout}
}

func (h *eventHub) add(name string, l *listener) contract.Dispose {
	h.mu.Lock()
	l.id = h.seq.Add(1)
	l.name = name
	if l.timeout <= 0 {
		l.timeout = h.defTimeout
	}
	if l.timeout > contract.MaxListenerTimeout {
		l.timeout = contract.MaxListenerTimeout
	}
	h.ls[name] = append(h.ls[name], l)
	h.mu.Unlock()
	return func(context.Context) error {
		h.remove(name, l.id)
		return nil
	}
}

// seal 封口:停止之后不再派发。没有这一步,「已停止」只是几个字段,
// 插件仍能在 Stop 之后收到回调并产生副作用。
func (h *eventHub) seal() {
	h.mu.Lock()
	h.sealed = true
	h.mu.Unlock()
}

// active 返回当前是否仍允许派发。
func (h *eventHub) active() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.sealed
}

func (h *eventHub) remove(name string, id uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := h.ls[name]
	for i, l := range list {
		if l.id == id {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(h.ls, name)
		return
	}
	h.ls[name] = list
}

func (h *eventHub) snapshot(name string) []*listener {
	h.mu.Lock()
	defer h.mu.Unlock()
	src := h.ls[name]
	out := make([]*listener, len(src))
	copy(out, src)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].priority != out[j].priority {
			return out[i].priority > out[j].priority
		}
		return out[i].id < out[j].id
	})
	return out
}

func (h *eventHub) names() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.ls))
	for n := range h.ls {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (h *eventHub) invoke(ctx context.Context, c *Context, l *listener, args []any) (any, error) {
	sub, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()

	done := make(chan listenerResult, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				done <- listenerResult{err: contract.Fail(contract.CodePanic, "监听器 panic: %v", rec)}
			}
		}()
		v, err := l.h(sub, c, args)
		done <- listenerResult{value: v, err: err}
	}()

	select {
	case r := <-done:
		return r.value, r.err
	case <-sub.Done():
		// 父 ctx 已取消不是监听器超时:子 ctx 一出生就 Done 时 select 会与
		// 监听器 goroutine 竞态,误报 ETIMEOUT 只会刷屏。原样回取消原因,
		// emit 侧据此降噪;真正的预算耗尽才报超时。
		if ctx.Err() != nil {
			// 监听器可能刚好已完成:优先取真实结果。
			select {
			case r := <-done:
				return r.value, r.err
			default:
			}
			return nil, ctx.Err()
		}
		return nil, contract.Fail(contract.CodeTimeout, "监听器 %q 超时(%s)", l.name, l.timeout)
	}
}

func (h *eventHub) emit(ctx context.Context, c *Context, name string, args []any) {
	if !h.active() {
		return
	}
	for _, l := range h.snapshot(name) {
		if _, err := h.invoke(ctx, c, l, args); err != nil {
			// 父 ctx 取消导致的收尾不是监听器故障,不刷 WARN。
			if ctx.Err() != nil && (err == ctx.Err() || err == context.Canceled || err == context.DeadlineExceeded) {
				continue
			}
			// emit 是广播:单个监听器失败不能影响其余监听器,记录即可。
			// 带 owner:只报事件名时无从知道是哪个监听器慢/失败。
			c.app.log.Warn("事件监听失败", "event", name, "owner", l.owner, "err", err)
		}
	}
}

func (h *eventHub) waterfall(ctx context.Context, c *Context, name string, input any, args []any) (any, error) {
	if !h.active() {
		return input, nil
	}
	ls := h.snapshot(name)
	var run func(i int, in any) (any, error)
	run = func(i int, in any) (any, error) {
		if i >= len(ls) {
			return in, nil
		}
		l := ls[i]
		sub, cancel := context.WithTimeout(ctx, l.timeout)
		defer cancel()

		// 超时闸门:本次派发一旦超时,Next 一律被拒绝。
		//
		// 为什么不能只「不等了」:waterfall 是策略/拦截的唯一原语(design §7.2),
		// 一个超时的审批/沙箱闸门如果还能把请求放进下游,就是 fail-open,
		// 直接违反 AGENTS P7「门禁必须确定」。这条约束与监听器是否遵守 ctx 无关。
		var (
			mu       sync.Mutex
			timedOut bool
			called   bool
		)
		next := func(v any) (any, error) {
			mu.Lock()
			if timedOut {
				mu.Unlock()
				return nil, contract.Fail(contract.CodeTimeout, "waterfall 监听器 %q 已超时(%s),拒绝继续下游", l.name, l.timeout)
			}
			if called {
				mu.Unlock()
				return nil, contract.Fail(contract.CodeInvalid, "waterfall 监听器 %q 重复调用 contract.Next", l.name)
			}
			// 双保险:以子上下文的截止时间为准,避免「超时与调用 Next」的竞态窗口里
			// 放行下游。截止时间之前调用属于正常放行(此时下游已在执行中)。
			if err := sub.Err(); err != nil {
				timedOut = true
				mu.Unlock()
				return nil, contract.Fail(contract.CodeTimeout, "waterfall 监听器 %q 已超时(%s),拒绝继续下游", l.name, l.timeout)
			}
			called = true
			mu.Unlock()
			return run(i+1, v)
		}

		done := make(chan listenerResult, 1)
		go func() {
			defer func() {
				if rec := recover(); rec != nil {
					done <- listenerResult{err: contract.Fail(contract.CodePanic, "waterfall 监听器 panic: %v", rec)}
				}
			}()
			v, err := l.w(sub, c, in, next)
			done <- listenerResult{value: v, err: err}
		}()

		select {
		case r := <-done:
			return r.value, r.err
		case <-sub.Done():
			mu.Lock()
			timedOut = true
			mu.Unlock()
			return nil, contract.Fail(contract.CodeTimeout, "waterfall 监听器 %q 超时(%s)", l.name, l.timeout)
		}
	}
	return run(0, input)
}

// 诊断用:当前监听器数量(重载测试据此判断有没有泄漏)。
func (h *eventHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, list := range h.ls {
		n += len(list)
	}
	return n
}
