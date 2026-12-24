// 本文件是 jsrt.Host 的 mmnode 适配层:机制全部来自 pluginhost,
// 这里只做翻译——把 Bus/pluginhost.Session/Exec 接到 jsrt 的回调形状上,
// 并保留 mmnode 自己的 stdin/print/诊断落点。
//
// 设计边界不变:默认只给 node:*,一个 ada:* 都不注册。注册表里
// 只放纯机制模块(EnvModule),且只有 Options.HostModules 显式
// 列出的命名空间才进模块表、才过 dispatch 门禁——能力显式
// opt-in,不默认开放。子进程出口同理:--allow-run
// (Permissions.Child.Enabled)才接 pluginhost.Exec。
package mmnode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/nodehost"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// maxLogLines 是失败回显保留的诊断行数。
const maxLogLines = 256

// localHost 是 mmnode 的宿主适配层:持有 pluginhost 的总线与会话,
// 自己只管输出落点与 stdin。
type localHost struct {
	opts    Options
	bus     *pluginhost.Bus
	session *pluginhost.Session

	mu    sync.Mutex
	sinks []func(stream, text string)
	logs  []string

	stdinMu sync.Mutex
}

// newHost 构造适配层:注册表只注册机制模块,会话按 HostModules
// 裁剪(nil = 零命名空间);清理栈归 Bus 所有,Run/serve 在关闭前
// 调 bus.Close 逆序执行。未知命名空间直接报错——显式 opt-in
// 写错了名字,静默忽略只会让脚本在 import 处报一句看不懂的错。
func newHost(opts Options) (*localHost, error) {
	reg := pluginhost.NewRegistry()
	if err := reg.Register(pluginhost.EnvModule()); err != nil {
		return nil, err
	}
	allow := normalizeHostModules(opts.HostModules)
	for _, ns := range allow {
		if ns == "*" {
			continue
		}
		known := false
		for _, name := range reg.Namespaces() {
			if name == ns {
				known = true
				break
			}
		}
		if !known {
			return nil, fmt.Errorf("mmnode: --allow-host 命名空间 %q 未注册(mmnode 当前只有 env 可显式开放;其余 ada:* 是 agent 能力,不提供)", ns)
		}
	}

	h := &localHost{opts: opts}
	h.session = reg.Open(pluginhost.Consumer{PluginID: "mmnode"}, allow)
	h.bus = pluginhost.NewBus(pluginhost.BusOptions{
		// OnService 是 serve 模式的接缝:脚本注册 mmnode:ipc 的 handler 时,
		// 宿主要拿到这个可调用的 Service 才能把帧派发进去。Bus 的服务值
		// 是 any,类型断言在适配层做;断言失败说明登记的不是 jsrt 服务。
		OnProvide: func(name string, value any) error {
			if opts.OnService == nil {
				return nil
			}
			svc, ok := value.(*jsrt.Service)
			if !ok {
				return fmt.Errorf("ctx.provide: 服务 %q 不是 jsrt 服务", name)
			}
			return opts.OnService(name, svc)
		},
		// 监听器错误经总线回调上报,落到与从前相同的诊断出口。
		OnError: func(text string) { h.write("err", text) },
	})
	// 会话释放最先登记、最后执行:JS 的 effect 清理跑完之后再
	// Dispose 宿主模块实例,顺序与「先脚本、后宿主」一致。
	h.bus.AddCleanup(h.session.Close)
	return h, nil
}

// normalizeHostModules 归一化 HostModules:去空白、去空项;
// nil 保持 nil(零命名空间,与「显式空列表」同义但保留原形)。
func normalizeHostModules(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, ns := range in {
		if ns = strings.TrimSpace(ns); ns != "" {
			out = append(out, ns)
		}
	}
	return out
}

// hostModuleAllowed 报告某 ada:* 命名空间是否被显式开放
// (loader 据此决定 external 还是报迁移提示)。
func hostModuleAllowed(opts Options, namespace string) bool {
	for _, ns := range normalizeHostModules(opts.HostModules) {
		if ns == "*" || ns == namespace {
			return true
		}
	}
	return false
}

// host 返回交给 jsrt 的能力集合。nil 字段表示「本宿主不启用该能力」。
//
// 总线机制(provide/emit/on/effect/waterfall/tool/store)与
// dispatch 全部接 pluginhost;Exec 只在 Child 启用时接
// (显式 opt-in:--allow-run 才有子进程出口,未启用时
// node:child_process 按不可用报错,语义不变;程序白名单仍由
// jsrt 在调用点先查)。网络出口由 nodehost.Bind 接上。
func (h *localHost) host() jsrt.Host {
	hst := jsrt.Host{
		Provide: func(name string, svc *jsrt.Service) error {
			if svc == nil {
				// typed nil 进 any 就不是 nil 了:显式传 nil 让总线报同样的错。
				return h.bus.Provide(name, nil)
			}
			return h.bus.Provide(name, svc)
		},
		Emit:              h.bus.Emit,
		On:                h.bus.On,
		OnBackground:      h.bus.OnBackground,
		Effect:            h.bus.Effect,
		Waterfall:         h.bus.Waterfall,
		WaterfallPriority: h.bus.WaterfallPriority,
		Tool:              h.bus.Tool,
		StoreGet:          h.bus.StoreGet,
		StoreSet:          h.bus.StoreSet,
		StoreDelete:       h.bus.StoreDelete,
		StoreList:         h.bus.StoreList,
		Dispatch:          h.dispatch,
		DispatchAsync:     h.dispatch,
	}
	if permissionsOf(h.opts).Child.Enabled {
		hst.Exec = h.exec
	}
	// stdin 只在调用方给了来源时才接(serve 模式的 stdin 归 IPC,见 Options.Stdin)。
	if h.opts.Stdin != nil {
		hst.StdinRead = func(ctx context.Context, maxBytes int) (string, error) {
			return h.stdinRead(ctx, maxBytes)
		}
	}
	// 网络能力与插件侧同一份实现(ADR 0028):HTTPDo/DNSLookup/NetDial/TLSDial 都交给 nodehost。
	// 是否真的能出网仍由 Permissions.Net 决定(`--deny-net` 时 jsrt 在调用点拒绝),
	// 宿主只负责「实现成一个直连」,不做策略。
	return nodehost.Bind(hst)
}

// dispatch 把 ada:* shim 的调用交给 pluginhost 会话;
// 白名单门禁在会话内再查一遍,直调 dispatch 也不能绕过
// HostModules。同步与异步共用同一实现(与 bridge 一致)。
func (h *localHost) dispatch(ctx context.Context, namespace, method, payloadJSON string) (string, error) {
	out, err := h.session.Dispatch(ctx, pluginhost.CallInfo{PluginID: "mmnode"}, namespace, method, []byte(payloadJSON))
	return string(out), err
}

// exec 是 node:child_process 的出口:把虚拟 cwd 翻译成真实路径
// 后交给 pluginhost.Exec 直接执行。
//
// JS 侧(child_process.js)传的 dir 恒为虚拟路径:缺省 /workspace,
// 相对 cwd 拼到 /workspace 下,越界在 JS 侧就被拒。jsrt 的
// nativeExec 缺省也是 /workspace。这里按挂载点翻译:dir 在
// Mount 下就映射到 Root 下同名位置;/workspace 在 Mount 不是
// 它时作别名处理(JS 侧写死了这个缺省,自定义 Mount 不该让
// child_process 的缺省 cwd 失效)。翻译不出(越界/未知绝对路径)
// 直接报错,不把虚拟路径原样交给操作系统。
func (h *localHost) exec(ctx context.Context, program string, args []string, dir string, options string) (string, error) {
	realDir, err := h.realDir(dir)
	if err != nil {
		return "", err
	}
	return pluginhost.Exec(ctx, program, args, realDir, options)
}

// realDir 把脚本看到的虚拟目录翻译成宿主真实目录(见 exec 注释)。
func (h *localHost) realDir(dir string) (string, error) {
	perms := permissionsOf(h.opts)
	root := perms.FS.Root
	if strings.TrimSpace(root) == "" {
		root = rootOf(h.opts)
	}
	mount := perms.FS.Mount
	if strings.TrimSpace(mount) == "" {
		mount = mountOf(h.opts)
	}
	mount = path.Clean("/" + strings.TrimPrefix(mount, "/"))

	if strings.TrimSpace(dir) == "" {
		return root, nil
	}
	vdir := strings.ReplaceAll(dir, "\\", "/")
	if !strings.HasPrefix(vdir, "/") {
		vdir = path.Join(mount, vdir)
	}
	vdir = path.Clean(vdir)
	for _, base := range []string{mount, "/workspace"} {
		if vdir == base {
			return root, nil
		}
		if strings.HasPrefix(vdir, base+"/") {
			rel := strings.TrimPrefix(vdir, base+"/")
			return filepath.Join(root, filepath.FromSlash(rel)), nil
		}
	}
	return "", fmt.Errorf("child_process cwd 必须位于 %s 下: %s", mount, dir)
}

// serviceNames 返回已提供服务的名字(排序),供 CLI 的 --list-services。
func (h *localHost) serviceNames() []string { return h.bus.ServiceNames() }

// toolNames 返回已注册的工具名(排序),供 CLI 的 --list-tools。
func (h *localHost) toolNames() []string { return h.bus.ToolNames() }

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
