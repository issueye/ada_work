// 本文件是 jsrt.Host 的本地实现:一个不进 agent 内核的事件总线与配套能力。
//
// 为什么自己实现而不是复用 ada_go 的 bridge:bridge 是「插件 + kernel + 工具注册表」
// 的装配体,而 mmnode 连 kernel 都没有。这里只需要语义等价的最小件:
// 服务表、事件总线、清理栈、waterfall 中间件链、工具注册表、私有 KV。
//
// 所有回调都在 jsrt 的 worker goroutine 上执行(见 jsrt.Host 的约定),
// 但 emit 可以跨 goroutine 触发,所以内部状态一律加锁。
package mmnode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/nodehost"
)

// 本地总线与工具的限额:它们是「误用保护」,不是业务流程。
const (
	// defaultListenerTimeout 是单个同步监听器的预算。
	defaultListenerTimeout = 30 * time.Second
	// defaultMaxListeners 限制单事件的监听器数,防止监听器炸弹。
	defaultMaxListeners = 256
	// defaultMaxTools 限制 ctx.tool 注册数。
	defaultMaxTools = 256
	// bgQueue 是后台任务队列上限;满了丢弃并记日志,不阻塞事件。
	bgQueue = 16
	// maxLogLines 是失败回显保留的诊断行数。
	maxLogLines = 256
)

// listener 是一条已注册的「宿主 → JS」回调。
type listener struct {
	invoke  func(ctx context.Context, payload any) (any, error)
	timeout time.Duration
	// background 表示它是后台监听:事件到达只排队,处理在独立调用里跑。
	background bool
}

// wfEntry 是一条 waterfall 中间件;priority 越大越先执行(与 bridge 同语义)。
type wfEntry struct {
	priority int
	invoke   func(ctx context.Context, input any, next func(any) (any, error)) (any, error)
}

// toolEntry 是一个已注册的工具定义;v1 只登记,不提供调用入口。
type toolEntry struct {
	name     string
	summary  string
	readOnly bool
	invoke   func(ctx context.Context, args any) (any, error)
}

// localHost 是 mmnode 的宿主能力集合。
type localHost struct {
	opts Options

	mu         sync.Mutex
	services   map[string]*jsrt.Service
	listeners  map[string][]listener
	waterfall  map[string][]wfEntry
	tools      map[string]toolEntry
	store      map[string]string
	sinks      []func(stream, text string)
	logs       []string
	background int

	stdinMu sync.Mutex

	effects closeOnce
}

// newHost 构造本地宿主;effects 交给 Run 在关闭前逆序执行。
func newHost(opts Options) (*localHost, *closeOnce) {
	h := &localHost{
		opts:      opts,
		services:  map[string]*jsrt.Service{},
		listeners: map[string][]listener{},
		waterfall: map[string][]wfEntry{},
		tools:     map[string]toolEntry{},
		store:     map[string]string{},
	}
	return h, &h.effects
}

// host 返回交给 jsrt 的能力集合。nil 字段表示「本宿主不启用该能力」。
//
// Shell / ShellExec / FS* / HTTPDo / DNSLookup / NetDial / TLSDial / Secrets
// 全部留 nil:文件走 node:fs(由 Permissions.FS 决定),网络走 node:* 的直连实现,
// 子进程要 --allow-run 由 CLI 单独注入(见 cmd/mmnode)。
func (h *localHost) host() jsrt.Host {
	hst := jsrt.Host{
		Provide:           h.provide,
		Emit:              h.emit,
		On:                h.on,
		OnBackground:      h.onBackground,
		Effect:            h.effect,
		Waterfall:         h.waterfall0,
		WaterfallPriority: h.waterfallPriority,
		Tool:              h.tool,
		StoreGet:          h.storeGet,
		StoreSet:          h.storeSet,
		StoreDelete:       h.storeDelete,
		StoreList:         h.storeList,
	}
	// stdin 只在调用方给了来源时才接(serve 模式的 stdin 归 IPC,见 Options.Stdin)。
	if h.opts.Stdin != nil {
		host := h
		hst.StdinRead = func(ctx context.Context, maxBytes int) (string, error) {
			return host.stdinRead(ctx, maxBytes)
		}
	}
	// 网络能力与插件侧同一份实现(ADR 0028):HTTPDo/DNSLookup/NetDial/TLSDial 都交给 nodehost。
	// 是否真的能出网仍由 Permissions.Net 决定(`--deny-net` 时 jsrt 在调用点拒绝),
	// 宿主只负责「实现成一个直连」,不做策略。
	return nodehost.Bind(hst)
}

// stdinRead 读一段标准输入。空串表示 EOF(jsrt 的约定),读取本身在调用方的 goroutine 上。
//
// 读串行化:os.Stdin 的并发读没有意义,也不该让两个读者各抢一半字节。
func (h *localHost) stdinRead(_ context.Context, maxBytes int) (string, error) {
	if maxBytes <= 0 {
		maxBytes = 64 << 10
	}
	h.stdinMu.Lock()
	defer h.stdinMu.Unlock()
	buf := make([]byte, maxBytes)
	n, err := h.opts.Stdin.Read(buf)
	if n > 0 {
		return string(buf[:n]), nil
	}
	if err == io.EOF {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return "", nil
}

// onEvent 是 jsrt 的可观测事件出口:权限拒绝与未处理拒绝都要在 stderr 可见。
func (h *localHost) onEvent(ev jsrt.Event) {
	var text string
	switch ev.Kind {
	case "permission":
		text = fmt.Sprintf("权限拒绝: scope=%s op=%s resource=%s code=%s",
			ev.Scope, ev.Op, ev.Resource, permissionCode(ev.Err))
	default:
		if ev.Err != nil {
			text = ev.Err.Error()
		}
	}
	if strings.TrimSpace(text) != "" {
		h.write("err", text)
	}
	if h.opts.OnEvent != nil {
		h.opts.OnEvent(ev)
	}
}

// permissionCode 取权限错误的错误码;不是权限错误时留空,不猜 EACCES。
func permissionCode(err error) string {
	var pe *jsrt.PermissionError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// write 把一行诊断交给已登记的落点与 Logf。
func (h *localHost) write(stream, text string) {
	h.mu.Lock()
	h.logs = append(h.logs, text)
	if len(h.logs) > maxLogLines {
		h.logs = h.logs[len(h.logs)-maxLogLines:]
	}
	sinks := append([]func(stream, text string){}, h.sinks...)
	h.mu.Unlock()

	for _, sink := range sinks {
		sink(stream, text)
	}
	if h.opts.Logf != nil {
		h.opts.Logf("%s", text)
	}
}

// print 是 jsrt.Print 的落点:console 的 "out"/"err" 分流。
//
// 优先用调用方给的 Print(CLI 把它接到 stdout/stderr);给了 Logf 但没给 Print 时
// 退到 Logf,保证「console 的输出不会静默消失」;两者都没有就只留诊断行。
func (h *localHost) print(stream, text string) {
	if h.opts.Print != nil {
		h.opts.Print(stream, text)
		h.remember(stream, text)
		return
	}
	h.write(stream, text)
}

// remember 只记诊断行,不重复投递到落点(Print 已经送出去了)。
func (h *localHost) remember(stream, text string) {
	h.mu.Lock()
	h.logs = append(h.logs, text)
	if len(h.logs) > maxLogLines {
		h.logs = h.logs[len(h.logs)-maxLogLines:]
	}
	h.mu.Unlock()
	_ = stream
}

// addSink 登记一个输出落点(CLI 用它挂 stdout/stderr)。
//
//lint:ignore U1000 预留给 mmnode serve 的多 sink CLI,目前无调用点
func (h *localHost) addSink(fn func(stream, text string)) {
	if fn == nil {
		return
	}
	h.mu.Lock()
	h.sinks = append(h.sinks, fn)
	h.mu.Unlock()
}

// logLines 返回最近的诊断行(副本),供失败回显。
//
//lint:ignore U1000 预留给 CLI 失败回显,目前无调用点
func (h *localHost) logLines() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.logs...)
}

// provide 实现 ctx.provide(name, value)。
//
// OnService 是 serve 模式的接缝:脚本注册 mmnode:ipc 的 handler 时,宿主要拿到
// 这个可调用的 Service 才能把帧派发进去。它在锁外调用(回调里可能再去碰宿主状态)。
func (h *localHost) provide(name string, svc *jsrt.Service) error {
	if svc == nil {
		return fmt.Errorf("ctx.provide: 服务 %q 为 nil", name)
	}
	h.mu.Lock()
	if _, exists := h.services[name]; exists {
		h.mu.Unlock()
		return fmt.Errorf("ctx.provide: 服务 %q 已存在", name)
	}
	h.services[name] = svc
	h.mu.Unlock()
	if h.opts.OnService != nil {
		if err := h.opts.OnService(name, svc); err != nil {
			h.mu.Lock()
			delete(h.services, name)
			h.mu.Unlock()
			return err
		}
	}
	return nil
}

// serviceNames 返回已提供服务的名字(排序),供 CLI 的 --list-services。
//
//lint:ignore U1000 预留给 mmnode CLI 的 --list-services,目前无调用点
func (h *localHost) serviceNames() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.services))
	for name := range h.services {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// emit 实现 ctx.emit(event, payload):同步广播给已注册的监听器。
//
// 监听器抛错只记日志,不影响 emit 本身 —— 与 bridge 的约定一致:
// 一个后台刷新失败不该毁掉触发它的那次调用。
func (h *localHost) emit(event string, payload any) error {
	if event == "" {
		return fmt.Errorf("ctx.emit: 事件名不能为空")
	}
	h.mu.Lock()
	items := append([]listener{}, h.listeners[event]...)
	h.mu.Unlock()

	for _, l := range items {
		if l.background {
			// 事件已经到达:只把载荷排队,真正的处理在独立调用里跑。
			h.enqueue(event, l, payload)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), l.timeout)
		_, err := l.invoke(ctx, payload)
		cancel()
		if err != nil {
			h.write("err", fmt.Sprintf("监听器处理 %q 失败: %v", event, err))
		}
	}
	return nil
}

// enqueue 投递一次后台处理;队列满时丢弃并记日志(不阻塞事件)。
func (h *localHost) enqueue(event string, l listener, payload any) {
	h.mu.Lock()
	if h.background >= bgQueue {
		h.mu.Unlock()
		h.write("err", fmt.Sprintf("后台监听队列已满,丢弃 %q 的一次事件", event))
		return
	}
	h.background++
	h.mu.Unlock()

	go func() {
		defer func() {
			h.mu.Lock()
			h.background--
			h.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), l.timeout)
		defer cancel()
		if _, err := l.invoke(ctx, payload); err != nil {
			h.write("err", fmt.Sprintf("后台监听处理 %q 失败: %v", event, err))
		}
	}()
}

// on 实现 ctx.on(event, handler):同步监听。
func (h *localHost) on(event string, invoke func(ctx context.Context, payload any) (any, error)) error {
	return h.addListener(event, listener{invoke: invoke, timeout: defaultListenerTimeout})
}

// onBackground 实现 ctx.on(..., {background:true, timeoutMs})。
//
// mmnode 只运行一个 JS worker,所以「后台」的语义只能是「不阻塞 emit 的返回」:
// 处理仍然回到同一个运行时执行,与工具调用串行。这个限制与 ada_go 的
// ts-background.md §5 是同一条,必须写进文档。
func (h *localHost) onBackground(event string, invoke func(ctx context.Context, payload any) (any, error), timeout time.Duration) error {
	if timeout <= 0 {
		timeout = defaultListenerTimeout
	}
	return h.addListener(event, listener{invoke: invoke, timeout: timeout, background: true})
}

// addListener 是两条注册路径共用的限额与落表逻辑。
func (h *localHost) addListener(event string, l listener) error {
	if event == "" {
		return fmt.Errorf("ctx.on: 事件名不能为空")
	}
	if l.invoke == nil {
		return fmt.Errorf("ctx.on: handler 不能为空")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.listeners[event]) >= defaultMaxListeners {
		return fmt.Errorf("ctx.on: 事件 %q 的监听器超过上限 %d", event, defaultMaxListeners)
	}
	h.listeners[event] = append(h.listeners[event], l)
	return nil
}

// effect 实现 ctx.effect(label, cleanup):登记到清理栈,关闭前逆序执行。
func (h *localHost) effect(label string, dispose func(ctx context.Context) error) error {
	if dispose == nil {
		return fmt.Errorf("ctx.effect: cleanup 不能为空")
	}
	h.effects.add(func(ctx context.Context) error {
		if err := dispose(ctx); err != nil {
			return fmt.Errorf("effect %q 清理失败: %w", label, err)
		}
		return nil
	})
	return nil
}

// waterfall0 实现不带优先级的 ctx.waterfall。
func (h *localHost) waterfall0(event string, invoke func(ctx context.Context, input any, next func(any) (any, error)) (any, error)) error {
	return h.waterfallPriority(event, 0, invoke)
}

// waterfallPriority 登记一条中间件:priority 越大越先执行,同级按注册顺序。
func (h *localHost) waterfallPriority(event string, priority int, invoke func(ctx context.Context, input any, next func(any) (any, error)) (any, error)) error {
	if event == "" {
		return fmt.Errorf("ctx.waterfall: 事件名不能为空")
	}
	if invoke == nil {
		return fmt.Errorf("ctx.waterfall: handler 不能为空")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.waterfall[event] = append(h.waterfall[event], wfEntry{priority: priority, invoke: invoke})
	return nil
}

// runWaterfall 让宿主侧(测试与将来的 host 能力)能跑一遍中间件链。
//
// 顺序在调用时排序:注册顺序不影响结果,高优先级在外层(与 bridge 的装饰器链同语义)。
//
//lint:ignore U1000 预留给 serve 模式的宿主侧 waterfall,目前无调用点
func (h *localHost) runWaterfall(ctx context.Context, event string, input any) (any, error) {
	h.mu.Lock()
	entries := append([]wfEntry{}, h.waterfall[event]...)
	h.mu.Unlock()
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

// tool 实现 ctx.tool(spec, handler):v1 只登记(没有调用入口)。
//
// 保留它的理由与插件规范一致:apply 里注册工具是常见写法,拒绝注册会让
// 「同一份脚本两处都能跑」不成立。
func (h *localHost) tool(name, summary string, _ map[string]any, readOnly bool, _ time.Duration, invoke func(ctx context.Context, args any) (any, error)) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("ctx.tool: name 不能为空")
	}
	if invoke == nil {
		return fmt.Errorf("ctx.tool: handler 不能为空")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.tools) >= defaultMaxTools {
		return fmt.Errorf("ctx.tool: 工具数超过上限 %d", defaultMaxTools)
	}
	if _, exists := h.tools[name]; exists {
		return fmt.Errorf("ctx.tool: 工具 %q 重复注册", name)
	}
	h.tools[name] = toolEntry{name: name, summary: summary, readOnly: readOnly, invoke: invoke}
	return nil
}

// toolNames 返回已注册的工具名(排序),供 CLI 的 --list-tools。
//
//lint:ignore U1000 预留给 mmnode CLI 的 --list-tools,目前无调用点
func (h *localHost) toolNames() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.tools))
	for name := range h.tools {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// storeGet 实现 ctx.store.get(key):键不存在返回 "null"。
func (h *localHost) storeGet(_ context.Context, key string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if v, ok := h.store[key]; ok {
		return v, nil
	}
	return "null", nil
}

// storeSet 实现 ctx.store.set(key, valueJSON)。
func (h *localHost) storeSet(_ context.Context, key, valueJSON string) error {
	if key == "" {
		return fmt.Errorf("ctx.store.set: key 不能为空")
	}
	h.mu.Lock()
	h.store[key] = valueJSON
	h.mu.Unlock()
	return nil
}

// storeDelete 实现 ctx.store.delete(key);删不存在的键不算错误。
func (h *localHost) storeDelete(_ context.Context, key string) error {
	h.mu.Lock()
	delete(h.store, key)
	h.mu.Unlock()
	return nil
}

// storeList 实现 ctx.store.list(prefix):返回键名数组 JSON。
func (h *localHost) storeList(_ context.Context, prefix string) (string, error) {
	h.mu.Lock()
	keys := make([]string, 0, len(h.store))
	for k := range h.store {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	h.mu.Unlock()
	sort.Strings(keys)
	b, err := json.Marshal(keys)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
