// Package jsrt 是脚本执行层:每个实例一个 moejs Runtime、一个专属 goroutine。
//
// 边界写死:
//   - Runtime 只能在其专属 goroutine 上使用;只有 Interrupt/ClearInterrupt 可跨协程;
//   - 跨边界只传 JSON,不传函数、Promise、生成器;
//   - 字节码不落盘、不缓存,装配失败只能重新编译加载。
package jsrt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/engine"
	"github.com/MoeForge/moejs/eventloop"
	mojsnode "github.com/MoeForge/moejs/node"
	"github.com/MoeForge/moejs/webapi"

	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/jsrt/nodemods"
)

// interruptGrace 是取消后等待 worker 收尾的上限。
// 超过它说明 JS 没有响应中断(例如卡在宿主函数里),运行时视为损坏。
const interruptGrace = 2 * time.Second

var (
	// ErrClosed 表示运行时已关闭或尚未就绪。
	ErrClosed = errors.New("jsrt: 运行时已关闭")
	// ErrBroken 表示运行时在中断后未能收尾,不应再被复用。
	ErrBroken = errors.New("jsrt: 运行时已损坏")
	// ErrStartupTimeout 表示入口（含顶层 await）在启动上限内没有完成。
	ErrStartupTimeout = errors.New("jsrt: 启动超时")
	// ErrCPUBudgetExceeded 表示单次调用(或启动/后台回调)的忙碌时间超过
	// Limits.CPUBudget,看门狗已中断 JS 并把运行时标记为损坏。
	// 它与墙钟超时(context.DeadlineExceeded)可区分:等待不计入忙碌。
	ErrCPUBudgetExceeded = errors.New("jsrt: CPU 预算超限")
)

// markBroken 把运行时标记为损坏,并在首次损坏时通知宿主(OnBroken)。
// 回调在锁外执行;实现必须非阻塞(宿主通常只把重建任务投递到后台)。
func (r *Runtime) markBroken() {
	r.mu.Lock()
	was := r.broken
	r.broken = true
	cb := r.opts.OnBroken
	r.mu.Unlock()
	if was || cb == nil {
		return
	}
	func() {
		defer func() { _ = recover() }()
		cb(fmt.Errorf("%w: 运行时在中断后未能收尾", ErrBroken))
	}()
}

// ExitError 是 ExitPolicy=ExitRequest 时 process.exit 的结果。
type ExitError struct{ Code int }

func (e *ExitError) Error() string {
	if e == nil {
		return "jsrt: 进程退出"
	}
	return fmt.Sprintf("jsrt: 进程退出(code=%d)", e.Code)
}

// Service 是 JS 侧 ctx.provide 的产物,也是 Go 侧拿到的服务值。
//
// 对象上的函数成员变成方法(调用转发到 JS worker),其余成员按 JSON 转成 Data;
// 非对象值(标量/数组)放在 Value 里。方法调用与普通调用共用中断/超时语义。
type Service struct {
	rt      *Runtime
	name    string
	methods []string
	data    map[string]any
	value   any
	ids     map[string]uint64
}

// Name 返回服务名。
func (s *Service) Name() string { return s.name }

// Methods 返回方法名(排序后的副本)。
func (s *Service) Methods() []string {
	out := make([]string, len(s.methods))
	copy(out, s.methods)
	return out
}

// Data 返回非函数成员。返回值只读,调用方不得修改。
func (s *Service) Data() map[string]any { return s.data }

// Value 返回非对象服务的原始值;对象服务返回 nil。
func (s *Service) Value() any { return s.value }

// Call 调用服务方法。参数与返回值只走 JSON,与宿主调用 JS 的其他入口一致。
func (s *Service) Call(ctx context.Context, method string, args ...any) (any, error) {
	id, ok := s.ids[method]
	if !ok {
		return nil, fmt.Errorf("jsrt: 服务 %q 没有方法 %q", s.name, method)
	}
	payload := make([][]byte, len(args))
	for i, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			return nil, fmt.Errorf("jsrt: 方法 %q 的参数 %d 无法序列化: %w", method, i, err)
		}
		payload[i] = b
	}
	return s.rt.invokeMethod(ctx, id, payload)
}

// handlerEntry 是登记在 worker 上的一次 JS 函数调用:函数本身与 this。
type handlerEntry struct {
	fn   moejs.Value
	this moejs.Value
}

// WaterfallOptions 是 ctx.waterfall(event, handler, options) 的注册选项。
//
// Mode 的语义由宿主实现:
//   - "mandatory"(缺省):插件 worker 正忙时不得跳过监听器,必须排队等待或明确失败;
//   - "best-effort":宿主可以在 worker 正忙时跳过本次调用(提示词注入等增强类改写)。
//
// jsrt 只负责解析并原样传给 Host,是否跳过由宿主决定。
type WaterfallOptions struct {
	Priority int
	Timeout  time.Duration
	Mode     string
}

// Host 是 JS 侧 ctx 对象能调到的宿主能力。
//
// 回调在 JS 的 worker goroutine 上执行,所以实现方必须自己保证线程安全,
// 并且**不得**直接操作宿主状态——桥接层负责把请求暂存,回到宿主协程再提交。
// 回调返回 error 会变成 JS 异常;nil 表示该能力未启用。
type Host struct {
	Provide func(name string, svc *Service) error
	Emit    func(event string, payload any) error
	// On 注册「宿主 → JS」的回调。invoke 可以在任意 goroutine 上调用:
	// 它会把请求投递到 worker 并在 ctx 取消时中断 JS。
	On func(event string, invoke func(ctx context.Context, payload any) (any, error)) error
	// OnBackground 注册「后台监听」:事件到达时宿主只做一次 JSON 拷贝就返回,
	// 真正的处理在独立调用里跑(timeout 是该次调用的预算)。用于会被内核
	// 监听器上限(默认 200ms)截断的长任务;不支持时返回错误而不是静默降级。
	// 空实现表示宿主没有后台调度能力。
	OnBackground func(event string, invoke func(ctx context.Context, payload any) (any, error), timeout time.Duration) error
	// Effect 登记一个 JS 清理函数;桥接层负责在卸载时按逆序调用 dispose。
	Effect func(label string, dispose func(ctx context.Context) error) error
	// Waterfall 注册一个可改写/否决的中间件。invoke 接收宿主的 next,
	// JS 侧通过同步调用 next 继续下游并拿到结果。
	Waterfall func(event string, invoke func(ctx context.Context, input any, next func(any) (any, error)) (any, error)) error
	// WaterfallPriority 是 Waterfall 的可选带优先级版本:JS 侧
	// ctx.waterfall(event, handler, priority) 走这里;nil 时忽略第三个参数。
	WaterfallPriority func(event string, priority int, invoke func(ctx context.Context, input any, next func(any) (any, error)) (any, error)) error
	// WaterfallWithOptions 是 ctx.waterfall(event, handler, options) 的宿主实现。
	// 一旦提供,nativeWaterfall 优先走这里(包括只传数字优先级的旧写法)。
	WaterfallWithOptions func(event string, opts WaterfallOptions, invoke func(ctx context.Context, input any, next func(any) (any, error)) (any, error)) error
	// Dispatch 是宿主模块的同步分发口:注入模块 shim 经
	// __adaHost.dispatch(namespace, method, payloadJSON) 回到宿主,
	// 返回 JSON 文本。它只承载机制——命名空间、方法与 payload 形状
	// 由模块贡献者定义(见 pluginhost),引擎不认识业务;白名单门禁
	// 由宿主在 dispatch 实现里执行。nil 时 __adaHost.dispatch 不存在。
	Dispatch func(ctx context.Context, namespace, method, payloadJSON string) (string, error)
	// Shell 是 JS 侧 ctx.shell / 注入模块的宿主实现。
	Shell func(ctx context.Context, program string, args []string, dir string) (string, error)
	// ShellExec 是 ada:shell.exec 的宿主实现:options 是 JSON 字符串,
	// 返回值也是 JSON 字符串(stdout/stderr/exitCode/truncated/durationMs 等)。
	// 与 Shell 分开是为了不破坏已有脚本插件的字符串返回契约。
	ShellExec func(ctx context.Context, program string, args []string, dir string, options string) (string, error)
	// ShellSession 是 ada:shell.open 的宿主实现:op 为 open/write/read/close/kill/wait/stderr,
	// payloadJSON 与返回值均为 JSON 文本;读写数据用 base64 跨 JSON 边界。
	ShellSession func(ctx context.Context, op, payloadJSON string) (string, error)
	// EnvExpand 按 ${VAR}/$VAR 展开宿主环境变量(ada:env.expand),供可信配置占位符使用。
	EnvExpand func(ctx context.Context, text string) (string, error)
	// Tool 是 JS 侧 ctx.tool(spec, handler) 的宿主实现;invoke 在工具被调用时执行 JS handler。
	// timeout 来自 spec.timeoutMs,0 表示使用 tools seam 的默认超时。
	Tool func(name, summary string, input map[string]any, readOnly bool, timeout time.Duration, invoke func(ctx context.Context, args any) (any, error)) error
	// FSRead/FSWrite 是注入模块 ada:fs 的宿主实现。
	FSRead   func(ctx context.Context, path string) (string, error)
	FSWrite  func(ctx context.Context, path, content string, createDirs bool) error
	FSEdit   func(ctx context.Context, path, old, new string, all bool) (int, error)
	FSSearch func(ctx context.Context, path, query string, limit int) (string, error)
	FSList   func(ctx context.Context, path string, recursive bool, limit int) (string, error)
	// PlanGet/PlanSet/PlanUpdate 是注入模块 ada:plan 的宿主实现。
	// 计划属于会话:实现从调用 ctx 取会话,没有会话时返回错误。
	PlanGet    func(ctx context.Context) (string, error)
	PlanSet    func(ctx context.Context, planJSON string) (string, error)
	PlanUpdate func(ctx context.Context, index int, status string) (string, error)
	// SessionCurrent/SessionAppend 是注入模块 ada:session 的宿主实现。
	// Current 返回会话 JSON 或 "null";Append 只能写插件自有事件(kind 由宿主加前缀)。
	SessionCurrent func(ctx context.Context) (string, error)
	SessionAppend  func(ctx context.Context, kind, dataJSON string) (uint64, error)
	// SessionHistory/SessionRecent 是 ada:session 的只读事件接口:
	// 返回事件数组 JSON;读取范围与大小上限由宿主决定。
	SessionHistory func(ctx context.Context, from uint64, limit int) (string, error)
	SessionRecent  func(ctx context.Context, limit int) (string, error)
	// LLMComplete 执行一次独立的、非流式的模型调用:messagesJSON 是 llm.Message 数组,
	// optionsJSON 是 {model, maxTokens, temperature};返回值是结果的 JSON。
	// 用哪个 provider、是否受策略约束由宿主决定,jsrt 只负责转发。
	LLMComplete func(ctx context.Context, messagesJSON, optionsJSON string) (string, error)
	// StoreGet/StoreSet/StoreDelete/StoreList 是 ctx.store / ada:store 的宿主实现。
	// 值是 JSON 字符串;Get 在键不存在时返回 "null"。
	StoreGet    func(ctx context.Context, key string) (string, error)
	StoreSet    func(ctx context.Context, key, valueJSON string) error
	StoreDelete func(ctx context.Context, key string) error
	StoreList   func(ctx context.Context, prefix string) (string, error)
	// SessionStore* 是 ctx.sessionStore 的宿主实现:按当前会话作用域存取。
	//
	// 与 Store* 分开是为了让「会话级派生状态」有明确归属:模型可见的事实按会话隔离,
	// 不应因为插件共享一个进程而串到别的会话。宿主在没有会话上下文时必须返回错误,
	// **不能**静默落到全局 store(那会让跨会话泄漏变成静默行为)。
	SessionStoreGet    func(ctx context.Context, key string) (string, error)
	SessionStoreSet    func(ctx context.Context, key, valueJSON string) error
	SessionStoreDelete func(ctx context.Context, key string) error
	SessionStoreList   func(ctx context.Context, prefix string) (string, error)
	// HTTPDo 执行一次 HTTP(S) 请求;spec 与返回值都是 JSON 字符串。
	// 是否受网络策略约束由宿主决定,jsrt 只负责转发。
	HTTPDo func(ctx context.Context, spec string) (string, error)
	// DNSLookup 解析域名;op 决定记录类型,返回值是 JSON 字符串。
	DNSLookup func(ctx context.Context, op, host, rrtype string) (string, error)
	// NetDial 建立一条 TCP 连接;连接句柄由运行时登记,Close 时统一关闭。
	NetDial func(ctx context.Context, network, address string, timeout time.Duration) (NetConn, error)
	// TLSDial 建立一条 TLS 连接;ServerName/Insecure/ALPN 来自 node:tls 的 options。
	// opts.Timeout 是连接加握手的合计上限(脚本 timeout 或 NetPermission.DialTimeout),
	// 零值表示未指定;实现必须尊重它,否则策略里的超时在这条路上形同虚设。
	// 未实现时 node:tls 模块不可用。
	TLSDial func(ctx context.Context, network, address string, opts TLSOptions) (NetConn, error)
	// NetListen 监听一个 TCP 地址;未实现时 net.createServer 不可用。
	NetListen func(ctx context.Context, network, address string) (NetListener, error)
	// TLSListen 监听一个 TLS 地址;未实现时 tls.createServer/https 服务端不可用。
	TLSListen func(ctx context.Context, network, address string, opts TLSOptions) (NetListener, error)
	// Secrets 按名读取宿主的 secret。实现由宿主接到自己的 secret 服务,
	// 授权与审计由 policy 装饰器负责;没有 secrets 服务时返回错误而不是空串,
	// 让调用方知道「不能读」与「读到了空值」是两件事。
	Secrets func(ctx context.Context, name string) (string, error)
	// WorkspaceInfo/WorkspaceList 是 ada:workspace 的宿主实现:只读查询
	// 当前工作区、会话绑定与已配置列表(JSON)。工作区根属于宿主选择,
	// 脚本没有切换能力。
	WorkspaceInfo func(ctx context.Context) (string, error)
	WorkspaceList func(ctx context.Context) (string, error)
	// ToolsList/ToolsInvoke 是 ada:tools 的宿主实现:只读枚举与按名调用。
	// invoke 的会话/轮次/步骤与 Origin 由宿主按当前工具调用补全;内层工具
	// 仍走完整的 guard、审批、超时与作用域链。
	ToolsList   func(ctx context.Context) (string, error)
	ToolsInvoke func(ctx context.Context, name string, argsJSON string, timeoutMs int64) (string, error)
	// SchedNext 计算 5 段 cron 的下一次触发(本地时间,格式 "2006-01-02 15:04");
	// from 为空表示现在。解析失败返回错误,5 年内无解返回空串。
	SchedNext func(ctx context.Context, cron, from string) (string, error)
	// SubagentRun 执行一次子代理委派(specJSON: agent/description/prompt/
	// model/promptSuffix/tools/timeoutMs);运行期进度由宿主上报,
	// 返回 subagent.Result 的 JSON。
	SubagentRun func(ctx context.Context, specJSON string) (string, error)
	// JobsRun/JobsGet/JobsList/JobsWait/JobsCancel/JobsTakeCompleted 是 ada:jobs
	// 的宿主实现:后台命令经 shell seam(与前台命令同一条策略链);job 状态在
	// agent 进程内存里,进程重启即丢。
	JobsRun           func(ctx context.Context, specJSON string) (string, error)
	JobsGet           func(ctx context.Context, id string) (string, error)
	JobsList          func(ctx context.Context, includeDone bool) (string, error)
	JobsWait          func(ctx context.Context, id string, timeoutMs int64) (string, error)
	JobsCancel        func(ctx context.Context, id string) (string, error)
	JobsTakeCompleted func(ctx context.Context) (string, error)
	// RPCRead/RPCWrite/RPCRun/RPCCaps/RPCInvoke 是 ada:host 的宿主实现(宿主反向能力,seam/host);
	// 会话 id 取自当前工具调用,客户端能力在宿主侧再校验一次。
	RPCRead   func(ctx context.Context, path string, line, limit int) (string, error)
	RPCWrite  func(ctx context.Context, path, content string) (string, error)
	RPCRun    func(ctx context.Context, specJSON string) (string, error)
	RPCCaps   func(ctx context.Context) (string, error)
	RPCInvoke func(ctx context.Context, method, paramsJSON, progress string) (string, error)
	// PromptSection 注册一条系统提示 section(Title/Body/Key/Order),由 prompts 引擎
	// 合并进请求;比 llm/request waterfall 更适合「稳定说明」——它不占 JS 调用,
	// 子代理运行期间也不会因为同一运行时忙而超时。key 为空表示由宿主按插件 id 补全。
	PromptSection func(ctx context.Context, title, body, key string, order int) error
	// Ask/Notify 是 ada:ask 的宿主实现(问答/通知)。
	Ask    func(ctx context.Context, specJSON string) (string, error)
	Notify func(ctx context.Context, specJSON string) (string, error)
	// StdinRead 读一段标准输入(最多 maxBytes 字节),返回已解码的 UTF-8 文本。
	//
	// 契约:空串表示 EOF(输入结束),不是错误;error 只表示「读失败」。
	// 未实现时进程没有 `process.stdin`(插件宿主如此,mmnode 的 serve 模式亦然:
	// 那里的 stdin 归 IPC 帧)。实现必须是**异步**的:同步读会把 worker 按住,
	// 而 stdin 可能永远没有数据。
	StdinRead func(ctx context.Context, maxBytes int) (string, error)
}

// ErrReentrant 表示同一运行时在自己的回调链里被再次调用。
// 此时 worker 正阻塞等待宿主响应 next,再投递任务必然死锁,所以直接失败。
var ErrReentrant = errors.New("jsrt: 同一运行时的嵌套调用会死锁")

// NodeOptions 控制 Node 内置模块的安装。
//
// node:path / node:os / node:buffer 始终可用;node:fs / node:fs/promises
// 只有给出 FS 根时才可读写。Root 是宿主真实目录,Mount 是脚本看到的虚拟根。
type NodeOptions struct {
	FS     *NodeFSOptions
	Buffer bool
}

// NodeFSOptions 是 node:fs 的根与写权限。
type NodeFSOptions struct {
	Root    string
	Mount   string
	Cwd     string
	Write   bool
	Workers int
}

// Options 描述一次运行时装配。
type Options struct {
	Artifact *compile.Artifact
	// MemoryLimit 是 JS 堆上限(字节),0 表示不限。
	// Limits.MemoryBytes 是同义的新配置;两者都为零表示不限。
	MemoryLimit int64
	// Mode 选择事件循环模式；零值保持现有的调用边界模型。
	Mode LoopMode
	// Permissions 是文件/网络/子进程/环境变量的静态白名单；零值全部拒绝。
	Permissions Permissions
	// Limits 是资源限制；零值表示不额外限制(CPUBudget 零值=不限,
	// 默认值由宿主给,见 Limits 的语义说明)。
	Limits Limits
	// ExitPolicy 控制 process.exit；零值是 ExitDeny。
	ExitPolicy ExitPolicy
	// DisableDynamicCode 关闭 eval 与 Function 构造器。
	DisableDynamicCode bool
	// Logf 接收 JS 侧 ctx.log / __adaLog 的日志;nil 表示丢弃。
	Logf func(format string, args ...any)
	// Print 接收 console 的结构化输出:stream 是 "out" 或 "err",text 是已格式化的一行。
	//
	// 为什么与 Logf 分开:console 要能按流分流(stdout/stderr)并逐参数格式化,
	// 而 Logf 的契约是「一个格式化串 + 参数」,拿不到流也拿不到原始参数表。
	// nil 时回落到 Logf(插件宿主的行为不变)。
	Print func(stream, text string)
	// OnEvent 接收权限、异常、退出等可观测事件;nil 表示丢弃。
	// 多数事件在 worker goroutine 上产生,但 fetch 的权限判定发生在请求 goroutine,
	// 所以实现必须线程安全(只碰共享状态时自己加锁)。
	OnEvent func(Event)
	// OnBroken 在运行时第一次被标记为损坏(ErrBroken)时调用一次。
	// 回调可能在 worker goroutine 上发生,实现必须线程安全且不能阻塞(通常只投递到后台)。
	// 之后的调用立即返回 ErrBroken,宿主可据此重建运行时(例如重载插件)。
	OnBroken func(err error)
	// Host 提供 ctx.provide / ctx.emit 的落地实现。
	Host Host
	// Modules 是宿主注入的 moejs 模块(如 "ada:shell");Link 时优先于相对路径。
	Modules map[string]*moejs.Module
	// Importer 解析 import() 与 import.meta 的模块;nil 时 import() reject(TypeError)。
	Importer *moejs.Importer
	// ModuleSources 是按名注入的模块源码(宿主给自己的 JS 模块):Link 时现场编译。
	//
	// 与 Modules 同语义、Modules 优先。它存在的理由:宿主不该为了注入一个模块
	// 就构造 moejs.Module——那会把执行层的引擎类型拖进宿主的依赖面
	// (mmnode 的 "mmnode:ipc" 走这条路,见 mmnode 设计 §4.11)。
	ModuleSources map[string]string
	// Invoke 是宿主给**注入模块**用的通用调用口:模块侧 __adaHost.invoke(method, argsJSON)
	// 拿到一个 Promise,宿主的本函数在 goroutine 里跑,完成后结算。
	//
	// 为什么是异步:IPC 这类调用要等对端,同步返回会把 JS worker 按住,
	// 同一条通道上的其它帧就再也没人处理(死锁);错误会 reject Promise,
	// 文本原样带到 JS。它不承载任何 agent 语义,没接线时 __adaHost.invoke 不存在。
	Invoke func(ctx context.Context, method, argsJSON string) (string, error)
	// Globals 是加载前注入的全局变量(宿主能力对象)。
	Globals map[string]any
	// Node 配置 Node 内置模块;nil 表示只装默认的 path/os/buffer。
	// Deprecated: 文件权限请使用 Permissions.FS；该字段保留用于兼容旧调用。
	Node *NodeOptions
}

// Runtime 是一个插件实例的 JS 世界。
type Runtime struct {
	art  *compile.Artifact
	opts Options

	// 权限与限制（编译后的策略不可变，可并发使用）。
	mode      LoopMode
	perms     Permissions
	fsPerm    FSPermission
	fsPolicy  *fsPolicy
	fsEnforce bool
	netPolicy *netPolicy
	limits    Limits
	// cpu 是 CPU 硬限额看门狗;Limits.CPUBudget 为零时为 nil(不限)。
	cpu         *cpuWatch
	exitPolicy  ExitPolicy
	exitCode    int
	exitErr     error
	exited      bool
	onEvent     func(Event)
	memoryLimit int64

	jobs    chan func()
	quit    chan struct{}
	stopped chan struct{}
	quitOne sync.Once
	done    chan struct{}
	doneOne sync.Once

	// resident 表示事件循环已 Start；callMu 让常驻模式下的 Call 串行执行，
	// 保持现有 callCtx/handlers 的单调用假设。
	resident bool
	loopHold func(func(*moejs.Runtime))
	callMu   sync.Mutex

	mu      sync.Mutex
	raw     *moejs.Runtime
	nodeAPI *mojsnode.API
	// webAPI 是 moejs webapi 的安装句柄(见 webapi.go):fetch/URL/Streams/
	// AbortController 由它提供,Close 时必须一起停掉在途请求。
	webAPI *webapi.API
	// webAPITransport 是 fetch 用的连接池,随运行时收回 idle 连接。
	webAPITransport *http.Transport
	hooks           map[string]moejs.Hook
	host            moejs.Value // 传给 apply 的 ctx 对象;只在 worker goroutine 上使用
	// loop 是这个运行时的事件循环(见 loop.go)。它在 worker goroutine 上以
	// 「一次调用一次 Run」的方式驱动,不后台常驻。
	loop   *eventloop.Loop
	broken bool
	closed bool

	// nodeRoot 是 node:fs 的工作区根(补齐层也用它);nodeMount/nodeWrite 是根对应的
	// 虚拟挂载点与写权限。三者只在 node:fs 安装成功时非零(见 nodefsx.go)。
	nodeRoot     *os.Root
	nodeHostRoot string // Root 的绝对路径,用于 fsx 的符号链接解析
	nodeMount    string
	nodeWrite    bool

	// clockStart 是运行时启动时刻,给 __adaHost.monoMs(单调时钟)做基准。
	clockStart time.Time

	// fds 是 node:fs 的文件描述符表(见 nodefsfd.go);用 fdMu 保护,
	// 因为异步读写在 goroutine 里执行。
	fdMu  sync.Mutex
	fdSeq uint64
	fds   map[uint64]*fdEntry

	// handlers 是 ctx.on 与 JS 服务方法共用的函数表。只在 worker goroutine 上读写:
	// 注册与调用都发生在 worker 上。
	handlers map[uint64]handlerEntry
	nextID   uint64
	// wfOwners / hostOwners 记录「哪些 goroutine 正在等待本运行时的
	// waterfall，或正处在宿主回调里」。用 goroutine 身份而不是全局计数:
	// 两个子代理可以并发发起 llm/request，它们是独立调用，应当排队而不是
	// 被误判成「自己回调自己」的嵌套；只有同一条调用链才必须快速失败，
	// 否则 worker 会死锁。
	wfOwners   map[uint64]int
	hostOwners map[uint64]int
	// callCtx 是当前 worker 任务对应的调用 ctx。只在 worker goroutine 上读写:
	// 原生 shell/fs 回调必须沿用它,才能拿到调用级 workspace 绑定与取消信号。
	callCtx context.Context

	// netMu 保护 node:net 的连接句柄表。句柄由 worker 分配,
	// 但 Close 可能在任意协程上关闭全部连接,所以必须加锁。
	netMu        sync.Mutex
	netSeq       uint64
	netConns     map[uint64]NetConn
	listenerSeq  uint64
	netListeners map[uint64]NetListener
	// netPending 是已预留但尚未登记/失败的连接数，用于 MaxConnections 并发限流。
	netPending int

	// zlibStreams 是 node:zlib 的流式句柄（见 nodezlib.go）。
	zlibMu      sync.Mutex
	zlibSeq     uint64
	zlibStreams map[uint64]*zlibStream
}

// goroutineID 返回当前 goroutine 的数字 id。
//
// Go 没有公开的 goroutine 身份 API;这里只从单条 stack header
// ("goroutine 123 [running]:")里取 id。它只用于区分「同一条调用链」
// 与「另一个并发调用」,不参与业务判断;解析失败时返回 0(按同链处理,
// 宁可快速失败也不冒死锁风险)。
func goroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	const prefix = "goroutine "
	if n <= len(prefix) || string(buf[:len(prefix)]) != prefix {
		return 0
	}
	end := len(prefix)
	for end < n && buf[end] >= '0' && buf[end] <= '9' {
		end++
	}
	id, err := strconv.ParseUint(string(buf[len(prefix):end]), 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// enterHost/leaveHost 标记「当前 goroutine 正在进入宿主回调」。
func (r *Runtime) enterHost() {
	gid := goroutineID()
	r.mu.Lock()
	if r.hostOwners == nil {
		r.hostOwners = make(map[uint64]int)
	}
	r.hostOwners[gid]++
	r.mu.Unlock()
}

func (r *Runtime) leaveHost() {
	gid := goroutineID()
	r.mu.Lock()
	if n := r.hostOwners[gid]; n > 1 {
		r.hostOwners[gid] = n - 1
	} else {
		delete(r.hostOwners, gid)
	}
	r.mu.Unlock()
}

// reentrant 报告「当前 goroutine 是否正处在本运行时的回调链里」。
// 其它 goroutine 的并发调用不算嵌套:它们会排进 worker 队列。
func (r *Runtime) reentrant() bool {
	r.mu.Lock()
	if len(r.wfOwners) == 0 && len(r.hostOwners) == 0 {
		r.mu.Unlock()
		return false
	}
	r.mu.Unlock()
	gid := goroutineID()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.wfOwners[gid] > 0 || r.hostOwners[gid] > 0
}

// New 装配并加载 Artifact,返回可调用的运行时。
//
// ctx 只约束装配本身;调用期的取消请用 Call 的 ctx。
func New(ctx context.Context, opts Options) (*Runtime, error) {
	if opts.Artifact == nil {
		return nil, fmt.Errorf("jsrt: Artifact 不能为 nil")
	}
	if err := opts.Artifact.Verify(); err != nil {
		return nil, err
	}
	if err := opts.validate(); err != nil {
		return nil, err
	}
	fsPerm, err := opts.fsPermission()
	if err != nil {
		return nil, err
	}
	fsPolicy, err := newFSPolicy(fsPerm)
	if err != nil {
		return nil, err
	}
	netPolicy, err := newNetPolicy(opts.Permissions.Net)
	if err != nil {
		return nil, err
	}
	memoryLimit := opts.MemoryLimit
	if memoryLimit == 0 {
		memoryLimit = opts.Limits.MemoryBytes
	}
	r := &Runtime{
		art:          opts.Artifact,
		opts:         opts,
		mode:         opts.Mode,
		perms:        opts.Permissions,
		fsPerm:       fsPerm,
		fsPolicy:     fsPolicy,
		fsEnforce:    opts.Permissions.FS.Enabled,
		netPolicy:    netPolicy,
		limits:       opts.Limits,
		exitPolicy:   opts.ExitPolicy,
		onEvent:      opts.OnEvent,
		memoryLimit:  memoryLimit,
		jobs:         make(chan func()),
		quit:         make(chan struct{}),
		stopped:      make(chan struct{}),
		done:         make(chan struct{}),
		handlers:     make(map[uint64]handlerEntry),
		netConns:     make(map[uint64]NetConn),
		netListeners: make(map[uint64]NetListener),
		zlibStreams:  make(map[uint64]*zlibStream),
		fds:          make(map[uint64]*fdEntry),
		clockStart:   time.Now(),
	}
	// CPU 看门狗先于装载启动:模块顶层的死循环也要被截断,
	// 不能等运行时就绪了才开始计量。
	r.cpu = newCPUWatch(r, opts.Limits.CPUBudget)
	go r.worker()

	ready := make(chan error, 1)
	if err := r.enqueue(ctx, func() { ready <- r.load(ctx) }); err != nil {
		r.shutdown()
		return nil, err
	}
	select {
	case err := <-ready:
		if err != nil {
			r.shutdown()
			return nil, err
		}
		return r, nil
	case <-ctx.Done():
		r.shutdown()
		return nil, fmt.Errorf("jsrt: 装配被取消: %w", ctx.Err())
	}
}

// worker 是唯一接触 moejs.Runtime 的 goroutine。
func (r *Runtime) worker() {
	defer close(r.stopped)
	for {
		select {
		case job := <-r.jobs:
			job()
		case <-r.quit:
			return
		}
	}
}

func (r *Runtime) enqueue(ctx context.Context, job func()) error {
	r.mu.Lock()
	closed := r.closed
	broken := r.broken
	r.mu.Unlock()
	if closed {
		return ErrClosed
	}
	// 损坏之后 worker 可能还卡在不可中断的宿主调用里(中断只能停 JS,
	// 停不了正在跑的 Go 代码)。这时再排一个任务只会让调用方等到自己的
	// 超时,直接拒绝,让调用方立刻拿到明确原因。
	if broken {
		return ErrBroken
	}
	// 在 worker 执行任务期间保存调用 ctx;原生 shell/fs 回调据此继承
	// workspace 绑定、取消与超时,而不是退回 context.Background。
	wrapped := func() {
		// Scoped 模式的任务在 worker 上跑，callCtx 在这里设置/清理；
		// Resident 的调用在 loop 上跑，由 callResident / load 自己设置。
		if r.mode != LoopResident {
			r.callCtx = ctx
			defer func() { r.callCtx = nil }()
		}
		job()
	}
	select {
	case r.jobs <- wrapped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-r.stopped:
		return ErrClosed
	}
}

// currentContext 返回当前 JS 任务对应的 ctx;只在 worker goroutine 上调用。
func (r *Runtime) currentContext() context.Context {
	if r.callCtx != nil {
		return r.callCtx
	}
	return context.Background()
}

// startupTimeout 是启动（含顶层 await）的上限；未配置时用 30s 兜底。
func (r *Runtime) startupTimeout() time.Duration {
	if r.limits.StartupTimeout > 0 {
		return r.limits.StartupTimeout
	}
	return 30 * time.Second
}

// postToLoop 把任务投递到常驻循环；只在 LoopResident 且循环可用时成功。
func (r *Runtime) postToLoop(fn func(*moejs.Runtime)) bool {
	r.mu.Lock()
	loop, resident, broken, closed := r.loop, r.resident, r.broken, r.closed
	r.mu.Unlock()
	if loop == nil || !resident || broken || closed {
		return false
	}
	return loop.RunOnLoop(fn)
}

// finish 关闭 Wait 的等待信号；可重复调用。
func (r *Runtime) finish() {
	r.doneOne.Do(func() { close(r.done) })
}

// Wait 等待常驻运行时关闭。当前没有 beforeExit，只有 Close 或退出请求会唤醒它。
func (r *Runtime) Wait(ctx context.Context) error {
	if r.mode != LoopResident {
		return errors.New("jsrt: Wait 只适用于 LoopResident")
	}
	select {
	case <-r.done:
		r.mu.Lock()
		err := r.exitErr
		r.mu.Unlock()
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runtime) closeTimeout() time.Duration {
	if r.limits.CloseTimeout > 0 {
		return r.limits.CloseTimeout
	}
	return 5 * time.Second
}

// requestExit 响应 process.exit(ExitRequest)：设置退出码并异步走 Close。
func (r *Runtime) requestExit(code int) {
	r.mu.Lock()
	if r.exited {
		r.mu.Unlock()
		return
	}
	r.exited = true
	r.exitCode = code
	r.exitErr = &ExitError{Code: code}
	r.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), r.closeTimeout())
		defer cancel()
		_ = r.Close(ctx)
	}()
}

// load 在 worker 上执行:编译 Artifact 的每个模块 → Link → Load。
func (r *Runtime) load(ctx context.Context) error {
	// 启动本身是一次「调用」:顶层同步烧 CPU 计入同一份预算,
	// 顶层 await 的等待不计(与 StartupTimeout 的墙钟语义区分)。
	defer r.cpuRegister("启动")()
	raw := moejs.NewRuntime(moejs.Options{
		MemoryLimit:        r.memoryLimit,
		DisableDynamicCode: r.opts.DisableDynamicCode,
		Importer:           r.opts.Importer,
	})
	// 未处理的 Promise 拒绝至少要被宿主看见（Node 的 unhandledRejection）。
	// process 事件面在后续阶段接入；这里先统一走 OnEvent，避免静默丢失。
	raw.SetPromiseRejectionTracker(func(p moejs.Value, op moejs.PromiseRejectionOperation) {
		if op != moejs.PromiseRejectionReject {
			return
		}
		_, reason, _ := moejs.PromiseResult(p)
		r.emitEvent(Event{Kind: "unhandled_rejection", Err: r.rejectionError(reason)})
		r.emitProcess("unhandledRejection", reason)
	})
	// node:fs 的异步回调会从 worker 池回到这个 runtime;先登记 raw。
	r.mu.Lock()
	r.raw = raw
	r.mu.Unlock()
	// 事件循环必须先于 node 安装:异步 fs 的 Hold/Post 都挂在它上面。
	loop, err := r.newLoop(raw)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.loop = loop
	r.mu.Unlock()
	// Web API 先于 Node 模块与插件模块求值存在:AbortController 由它提供,
	// prelude 只补 queueMicrotask 这类引擎缺少的边角。
	if err := r.installWebAPI(ctx, loop); err != nil {
		return err
	}
	if err := r.installNode(raw, loop); err != nil {
		return err
	}
	// 宿主能力必须在 Load 之前注入:模块顶层就可能调用它们。
	// 裸 Runtime 没有 console(C4),所以日志必须显式给。
	//
	// 这里直接写 Realm 的 SetProp 而不是 SetGlobal:SetGlobal 会走 FromGo,
	// 而 FromGo 不认 engine.Value(函数值),结果会把它变成空对象。
	realm := raw.Realm()
	ctxObj := realm.NewObject()
	setFn := func(name string, fn moejs.NativeFunc) error {
		return ctxObj.SetProp(realm, realm.KeyFromGoString(name), raw.Function(name, 2, fn))
	}
	if err := setFn("log", r.nativeLog(raw)); err != nil {
		return fmt.Errorf("jsrt: 注入 ctx.log 失败: %w", err)
	}
	if err := setFn("provide", r.nativeProvide(raw)); err != nil {
		return fmt.Errorf("jsrt: 注入 ctx.provide 失败: %w", err)
	}
	if err := setFn("emit", r.nativeEmit(raw)); err != nil {
		return fmt.Errorf("jsrt: 注入 ctx.emit 失败: %w", err)
	}
	if err := setFn("on", r.nativeOn(raw)); err != nil {
		return fmt.Errorf("jsrt: 注入 ctx.on 失败: %w", err)
	}
	if err := setFn("effect", r.nativeEffect(raw)); err != nil {
		return fmt.Errorf("jsrt: 注入 ctx.effect 失败: %w", err)
	}
	if err := setFn("waterfall", r.nativeWaterfall(raw)); err != nil {
		return fmt.Errorf("jsrt: 注入 ctx.waterfall 失败: %w", err)
	}
	if err := setFn("tool", r.nativeTool(raw)); err != nil {
		return fmt.Errorf("jsrt: 注入 ctx.tool 失败: %w", err)
	}
	if r.opts.Host.StoreGet != nil || r.opts.Host.StoreSet != nil || r.opts.Host.StoreDelete != nil || r.opts.Host.StoreList != nil {
		if err := r.injectStoreObject(raw, realm, engine.ObjectValue(ctxObj), "store", storeOps{
			label: "ctx.store",
			get:   r.opts.Host.StoreGet,
			set:   r.opts.Host.StoreSet,
			del:   r.opts.Host.StoreDelete,
			list:  r.opts.Host.StoreList,
		}); err != nil {
			return err
		}
	}
	// 会话级 store:同一套 get/set/delete/list 形状,但作用域是当前会话。
	if r.opts.Host.SessionStoreGet != nil || r.opts.Host.SessionStoreSet != nil ||
		r.opts.Host.SessionStoreDelete != nil || r.opts.Host.SessionStoreList != nil {
		if err := r.injectStoreObject(raw, realm, engine.ObjectValue(ctxObj), "sessionStore", storeOps{
			label: "ctx.sessionStore",
			get:   r.opts.Host.SessionStoreGet,
			set:   r.opts.Host.SessionStoreSet,
			del:   r.opts.Host.SessionStoreDelete,
			list:  r.opts.Host.SessionStoreList,
		}); err != nil {
			return err
		}
	}
	for name, val := range r.opts.Globals {
		if err := raw.SetGlobal(name, val); err != nil {
			return fmt.Errorf("jsrt: 注入全局 %s 失败: %w", name, err)
		}
	}
	host := engine.ObjectValue(ctxObj)
	// __adaHost 是注入 moejs 模块可用的宿主能力对象。
	hostObj := realm.NewObject()
	// 注入模块(Options.Modules/ModuleSources)拿不到 apply(ctx) 的参数,所以把 ctx 的
	// 「注册类」方法同等暴露在 __adaHost 上:provide/emit/on/effect。
	//
	// 只给这四个:log/tool/store 属于插件表面,宿主已有专用入口(Print/Logf、Tool、Store*);
	// waterfall 的 next 语义只对 ctx 的调用链成立,注入模块用它会绕过链序。
	hostCtxFns := []struct {
		name string
		fn   moejs.NativeFunc
	}{
		{"provide", r.nativeProvide(raw)},
		{"emit", r.nativeEmit(raw)},
		{"on", r.nativeOn(raw)},
		{"effect", r.nativeEffect(raw)},
	}
	for _, item := range hostCtxFns {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString(item.name), raw.Function(item.name, 2, item.fn)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.%s 失败: %w", item.name, err)
		}
	}
	// 宿主模块分发口:shim 用同步 dispatch 回到贡献者实现(pluginhost)。
	if r.opts.Host.Dispatch != nil {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("dispatch"), raw.Function("dispatch", 3, r.nativeDispatch(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.dispatch 失败: %w", err)
		}
	}
	// 宿主调用口:模块用异步 invoke 回调宿主(mmnode:ipc 就是这条路)。
	if r.opts.Invoke != nil {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("invoke"), raw.Function("invoke", 2, r.nativeInvoke(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.invoke 失败: %w", err)
		}
	}
	if r.opts.Host.Shell != nil {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("shell"), raw.Function("shell", 3, r.nativeShell(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.shell 失败: %w", err)
		}
	}
	if r.opts.Host.ShellExec != nil {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("shellExec"), raw.Function("shellExec", 4, r.nativeShellExec(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.shellExec 失败: %w", err)
		}
	}
	if r.opts.Host.ShellSession != nil {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("shellSession"), raw.Function("shellSession", 2, r.nativeShellSession(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.shellSession 失败: %w", err)
		}
	}
	if r.opts.Host.EnvExpand != nil {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("envExpand"), raw.Function("envExpand", 1, r.nativeEnvExpand(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.envExpand 失败: %w", err)
		}
	}
	if r.opts.Host.FSRead != nil || r.opts.Host.FSWrite != nil || r.opts.Host.FSEdit != nil || r.opts.Host.FSSearch != nil || r.opts.Host.FSList != nil {
		fsObj := realm.NewObject()
		if r.opts.Host.FSRead != nil {
			if err := fsObj.SetProp(realm, realm.KeyFromGoString("read"), raw.Function("read", 1, r.nativeFSRead(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.fs.read 失败: %w", err)
			}
		}
		if r.opts.Host.FSWrite != nil {
			if err := fsObj.SetProp(realm, realm.KeyFromGoString("write"), raw.Function("write", 3, r.nativeFSWrite(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.fs.write 失败: %w", err)
			}
		}
		if r.opts.Host.FSEdit != nil {
			if err := fsObj.SetProp(realm, realm.KeyFromGoString("edit"), raw.Function("edit", 4, r.nativeFSEdit(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.fs.edit 失败: %w", err)
			}
		}
		if r.opts.Host.FSSearch != nil {
			if err := fsObj.SetProp(realm, realm.KeyFromGoString("search"), raw.Function("search", 3, r.nativeFSSearch(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.fs.search 失败: %w", err)
			}
		}
		if r.opts.Host.FSList != nil {
			if err := fsObj.SetProp(realm, realm.KeyFromGoString("list"), raw.Function("list", 3, r.nativeFSList(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.fs.list 失败: %w", err)
			}
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("fs"), engine.ObjectValue(fsObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.fs 失败: %w", err)
		}
	}
	if r.opts.Host.PlanGet != nil || r.opts.Host.PlanSet != nil || r.opts.Host.PlanUpdate != nil {
		planObj := realm.NewObject()
		if r.opts.Host.PlanGet != nil {
			if err := planObj.SetProp(realm, realm.KeyFromGoString("get"), raw.Function("get", 0, r.nativePlanGet(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.plan.get 失败: %w", err)
			}
		}
		if r.opts.Host.PlanSet != nil {
			if err := planObj.SetProp(realm, realm.KeyFromGoString("set"), raw.Function("set", 1, r.nativePlanSet(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.plan.set 失败: %w", err)
			}
		}
		if r.opts.Host.PlanUpdate != nil {
			if err := planObj.SetProp(realm, realm.KeyFromGoString("update"), raw.Function("update", 2, r.nativePlanUpdate(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.plan.update 失败: %w", err)
			}
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("plan"), engine.ObjectValue(planObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.plan 失败: %w", err)
		}
	}
	if r.opts.Host.SessionCurrent != nil || r.opts.Host.SessionAppend != nil {
		sessionObj := realm.NewObject()
		if r.opts.Host.SessionCurrent != nil {
			if err := sessionObj.SetProp(realm, realm.KeyFromGoString("current"), raw.Function("current", 0, r.nativeSessionCurrent(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.session.current 失败: %w", err)
			}
		}
		if r.opts.Host.SessionAppend != nil {
			if err := sessionObj.SetProp(realm, realm.KeyFromGoString("append"), raw.Function("append", 2, r.nativeSessionAppend(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.session.append 失败: %w", err)
			}
		}
		if r.opts.Host.SessionHistory != nil {
			if err := sessionObj.SetProp(realm, realm.KeyFromGoString("history"), raw.Function("history", 2, r.nativeSessionHistory(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.session.history 失败: %w", err)
			}
		}
		if r.opts.Host.SessionRecent != nil {
			if err := sessionObj.SetProp(realm, realm.KeyFromGoString("recent"), raw.Function("recent", 1, r.nativeSessionRecent(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.session.recent 失败: %w", err)
			}
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("session"), engine.ObjectValue(sessionObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.session 失败: %w", err)
		}
	}
	if r.opts.Host.LLMComplete != nil {
		llmObj := realm.NewObject()
		if err := llmObj.SetProp(realm, realm.KeyFromGoString("complete"), raw.Function("complete", 2, r.nativeLLMComplete(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.llm.complete 失败: %w", err)
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("llm"), engine.ObjectValue(llmObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.llm 失败: %w", err)
		}
	}
	if r.opts.Host.StoreGet != nil || r.opts.Host.StoreSet != nil || r.opts.Host.StoreDelete != nil || r.opts.Host.StoreList != nil {
		if err := r.injectStoreObject(raw, realm, engine.ObjectValue(hostObj), "store", storeOps{
			label: "__adaHost.store",
			get:   r.opts.Host.StoreGet,
			set:   r.opts.Host.StoreSet,
			del:   r.opts.Host.StoreDelete,
			list:  r.opts.Host.StoreList,
		}); err != nil {
			return err
		}
	}
	if r.opts.Host.SessionStoreGet != nil || r.opts.Host.SessionStoreSet != nil ||
		r.opts.Host.SessionStoreDelete != nil || r.opts.Host.SessionStoreList != nil {
		if err := r.injectStoreObject(raw, realm, engine.ObjectValue(hostObj), "sessionStore", storeOps{
			label: "__adaHost.sessionStore",
			get:   r.opts.Host.SessionStoreGet,
			set:   r.opts.Host.SessionStoreSet,
			del:   r.opts.Host.SessionStoreDelete,
			list:  r.opts.Host.SessionStoreList,
		}); err != nil {
			return err
		}
	}
	// 网络能力不做策略限制,但仍然是宿主注入:
	// 脚本拿到的只是 JSON 进出的函数,没有直接 syscall 的路径。
	if r.opts.Host.HTTPDo != nil {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("httpDo"), raw.Function("httpDo", 1, r.nativeHTTPDo(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.httpDo 失败: %w", err)
		}
	}
	if r.opts.Host.DNSLookup != nil {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("dnsLookup"), raw.Function("dnsLookup", 3, r.nativeDNSLookup(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.dnsLookup 失败: %w", err)
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("dnsLookupAsync"), raw.Function("dnsLookupAsync", 3, r.nativeDNSLookupAsync(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.dnsLookupAsync 失败: %w", err)
		}
	}
	if r.opts.Host.NetDial != nil || r.opts.Host.TLSDial != nil || r.opts.Host.NetListen != nil || r.opts.Host.TLSListen != nil {
		netObj := realm.NewObject()
		setNetFn := func(name string, length int, fn moejs.NativeFunc) error {
			return netObj.SetProp(realm, realm.KeyFromGoString(name), raw.Function(name, length, fn))
		}
		if err := setNetFn("dial", 2, r.nativeNetDial(raw)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.netDial 失败: %w", err)
		}
		if err := setNetFn("dialAsync", 2, r.nativeNetDialAsync(raw)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.netDialAsync 失败: %w", err)
		}
		if err := setNetFn("read", 2, r.nativeNetRead(raw)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.netRead 失败: %w", err)
		}
		if err := setNetFn("readAsync", 2, r.nativeNetReadAsync(raw)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.netReadAsync 失败: %w", err)
		}
		if err := setNetFn("write", 2, r.nativeNetWrite(raw)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.netWrite 失败: %w", err)
		}
		if err := setNetFn("close", 1, r.nativeNetClose(raw)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.netClose 失败: %w", err)
		}
		if err := setNetFn("addr", 1, r.nativeNetAddr(raw)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.netAddr 失败: %w", err)
		}
		if err := setNetFn("tlsDialAsync", 3, r.nativeTLSDialAsync(raw)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.net.tlsDialAsync 失败: %w", err)
		}
		if r.opts.Host.NetListen != nil {
			if err := setNetFn("listenAsync", 1, r.nativeNetListenAsync(raw)); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.net.listenAsync 失败: %w", err)
			}
		}
		if r.opts.Host.NetListen != nil || r.opts.Host.TLSListen != nil {
			if err := setNetFn("acceptAsync", 1, r.nativeNetAcceptAsync(raw)); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.net.acceptAsync 失败: %w", err)
			}
			if err := setNetFn("closeListener", 1, r.nativeNetListenerClose(raw)); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.net.closeListener 失败: %w", err)
			}
			if err := setNetFn("listenerAddr", 1, r.nativeNetListenerAddr(raw)); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.net.listenerAddr 失败: %w", err)
			}
		}
		if r.opts.Host.TLSListen != nil {
			if err := setNetFn("tlsListenAsync", 2, r.nativeTLSListenAsync(raw)); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.net.tlsListenAsync 失败: %w", err)
			}
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("net"), engine.ObjectValue(netObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.net 失败: %w", err)
		}
	}
	// 哈希/HMAC/PBKDF2/随机数与策略无关(不读写文件、不发请求),与 node:path 同级默认安装。
	// node:crypto 模块只把这些能力包成 Node 形状,跨边界仍然是 base64 字符串。
	cryptoObj := realm.NewObject()
	cryptoNatives := []struct {
		name  string
		arity int
		fn    moejs.NativeFunc
	}{
		{"hash", 2, r.nativeCryptoHash(raw)},
		{"hmac", 3, r.nativeCryptoHMAC(raw)},
		{"pbkdf2", 5, r.nativeCryptoPBKDF2(raw)},
		{"pbkdf2Async", 5, r.nativeCryptoPBKDF2Async(raw)},
		{"randomBytes", 1, r.nativeCryptoRandomBytes(raw)},
		{"timingSafeEqual", 2, r.nativeCryptoTimingSafeEqual(raw)},
	}
	for _, item := range cryptoNatives {
		if err := cryptoObj.SetProp(realm, realm.KeyFromGoString(item.name), raw.Function(item.name, item.arity, item.fn)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.crypto.%s 失败: %w", item.name, err)
		}
	}
	if err := hostObj.SetProp(realm, realm.KeyFromGoString("crypto"), engine.ObjectValue(cryptoObj)); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaHost.crypto 失败: %w", err)
	}
	// 压缩与解压同样与策略无关:它不碰文件、不发请求,只是把字节换一种表示。
	// 解压的输出上限在 nativeZlib 里,避免 zip bomb 在 JS heap 里展开。
	if err := hostObj.SetProp(realm, realm.KeyFromGoString("zlib"), raw.Function("zlib", 2, r.nativeZlib(raw))); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaHost.zlib 失败: %w", err)
	}
	if err := hostObj.SetProp(realm, realm.KeyFromGoString("zlibStreamNew"), raw.Function("zlibStreamNew", 1, r.nativeZlibStreamNew(raw))); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaHost.zlibStreamNew 失败: %w", err)
	}
	if err := hostObj.SetProp(realm, realm.KeyFromGoString("zlibStreamWrite"), raw.Function("zlibStreamWrite", 2, r.nativeZlibStreamWrite(raw))); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaHost.zlibStreamWrite 失败: %w", err)
	}
	if err := hostObj.SetProp(realm, realm.KeyFromGoString("zlibStreamEnd"), raw.Function("zlibStreamEnd", 1, r.nativeZlibStreamEnd(raw))); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaHost.zlibStreamEnd 失败: %w", err)
	}
	if err := hostObj.SetProp(realm, realm.KeyFromGoString("zlibStreamClose"), raw.Function("zlibStreamClose", 1, r.nativeZlibStreamClose(raw))); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaHost.zlibStreamClose 失败: %w", err)
	}
	// 单调时钟:node:perf_hooks 的 now() 用它,而不是会跳变的 Date.now()。
	if err := hostObj.SetProp(realm, realm.KeyFromGoString("monoMs"), raw.Function("monoMs", 0, r.nativeMonoMs(raw))); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaHost.monoMs 失败: %w", err)
	}
	// secrets 只按名读取;来源、白名单与授权都在 seam/secrets 的 provider 与 policy。
	if r.opts.Host.Secrets != nil {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("secretsGet"), raw.Function("secretsGet", 1, r.nativeSecretsGet(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.secretsGet 失败: %w", err)
		}
	}
	// 工作区只读查询:ada:workspace.info/list。工作区根与切换属于宿主,不暴露给脚本。
	if r.opts.Host.WorkspaceInfo != nil || r.opts.Host.WorkspaceList != nil {
		wsObj := realm.NewObject()
		if r.opts.Host.WorkspaceInfo != nil {
			if err := wsObj.SetProp(realm, realm.KeyFromGoString("info"), raw.Function("info", 0, r.nativeWorkspaceInfo(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.workspace.info 失败: %w", err)
			}
		}
		if r.opts.Host.WorkspaceList != nil {
			if err := wsObj.SetProp(realm, realm.KeyFromGoString("list"), raw.Function("list", 0, r.nativeWorkspaceList(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.workspace.list 失败: %w", err)
			}
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("workspace"), engine.ObjectValue(wsObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.workspace 失败: %w", err)
		}
	}
	// 工具枚举与按名调用:ada:tools.list/invoke。只暴露宿主决定的可见集合,
	// 内层调用仍会经过 tools 注册表的 scope/guard/approval/超时。
	if r.opts.Host.ToolsList != nil || r.opts.Host.ToolsInvoke != nil {
		toolsObj := realm.NewObject()
		if r.opts.Host.ToolsList != nil {
			if err := toolsObj.SetProp(realm, realm.KeyFromGoString("list"), raw.Function("list", 0, r.nativeToolsList(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.tools.list 失败: %w", err)
			}
		}
		if r.opts.Host.ToolsInvoke != nil {
			if err := toolsObj.SetProp(realm, realm.KeyFromGoString("invoke"), raw.Function("invoke", 3, r.nativeToolsInvoke(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.tools.invoke 失败: %w", err)
			}
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("tools"), engine.ObjectValue(toolsObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.tools 失败: %w", err)
		}
	}
	// cron 计算:ada:sched.next。语义与宿主 platform/sched 完全一致(5 段、本地时间),
	// 脚本不自己实现 cron,避免与桌面宿主的触发判断漂移。
	if r.opts.Host.SchedNext != nil {
		schedObj := realm.NewObject()
		if err := schedObj.SetProp(realm, realm.KeyFromGoString("next"), raw.Function("next", 2, r.nativeSchedNext(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.sched.next 失败: %w", err)
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("sched"), engine.ObjectValue(schedObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.sched 失败: %w", err)
		}
	}
	if r.opts.Host.Ask != nil {
		askObj := realm.NewObject()
		if err := askObj.SetProp(realm, realm.KeyFromGoString("ask"), raw.Function("ask", 1, r.nativeAsk(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.ask.ask 失败: %w", err)
		}
		if err := askObj.SetProp(realm, realm.KeyFromGoString("notify"), raw.Function("notify", 1, r.nativeNotify(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.ask.notify 失败: %w", err)
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("ask"), engine.ObjectValue(askObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.ask 失败: %w", err)
		}
	}
	// 标准输入:__adaHost.stdinReadAsync(maxBytes) → Promise<string>。
	// 只有宿主实现了 StdinRead 才注入 —— 没有 stdin 的宿主不该让脚本看到一个永远读不到东西的流。
	if r.opts.Host.StdinRead != nil {
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("stdinReadAsync"), raw.Function("stdinReadAsync", 1, r.nativeStdinReadAsync(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.stdinReadAsync 失败: %w", err)
		}
	}
	// 系统提示 section:ada:prompt.section。由 prompts 引擎合并,不占 JS 调用。
	if r.opts.Host.PromptSection != nil {
		promptObj := realm.NewObject()
		if err := promptObj.SetProp(realm, realm.KeyFromGoString("section"), raw.Function("section", 4, r.nativePromptSection(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.prompt.section 失败: %w", err)
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("prompt"), engine.ObjectValue(promptObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.prompt 失败: %w", err)
		}
	}
	// 宿主反向能力:ada:host.read/write/run/caps（run 已随 ADR 0026 移除，仅保留历史回调位）。
	if r.opts.Host.RPCRead != nil || r.opts.Host.RPCInvoke != nil {
		rpcObj := realm.NewObject()
		if err := rpcObj.SetProp(realm, realm.KeyFromGoString("read"), raw.Function("read", 3, r.nativeRPCRead(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.rpc.read 失败: %w", err)
		}
		if err := rpcObj.SetProp(realm, realm.KeyFromGoString("write"), raw.Function("write", 2, r.nativeRPCWrite(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.rpc.write 失败: %w", err)
		}
		if err := rpcObj.SetProp(realm, realm.KeyFromGoString("run"), raw.Function("run", 1, r.nativeRPCRun(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.rpc.run 失败: %w", err)
		}
		if err := rpcObj.SetProp(realm, realm.KeyFromGoString("caps"), raw.Function("caps", 0, r.nativeRPCCaps(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.rpc.caps 失败: %w", err)
		}
		if r.opts.Host.RPCInvoke != nil {
			if err := rpcObj.SetProp(realm, realm.KeyFromGoString("invoke"), raw.Function("invoke", 3, r.nativeRPCInvoke(raw))); err != nil {
				return fmt.Errorf("jsrt: 注入 __adaHost.rpc.invoke 失败: %w", err)
			}
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("rpc"), engine.ObjectValue(rpcObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.rpc 失败: %w", err)
		}
	} // 后台命令:ada:jobs.run/get/list/wait/cancel/takeCompleted。
	if r.opts.Host.JobsRun != nil {
		jobsObj := realm.NewObject()
		if err := jobsObj.SetProp(realm, realm.KeyFromGoString("run"), raw.Function("run", 1, r.nativeJobsRun(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.jobs.run 失败: %w", err)
		}
		if err := jobsObj.SetProp(realm, realm.KeyFromGoString("get"), raw.Function("get", 1, r.nativeJobsGet(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.jobs.get 失败: %w", err)
		}
		if err := jobsObj.SetProp(realm, realm.KeyFromGoString("list"), raw.Function("list", 1, r.nativeJobsList(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.jobs.list 失败: %w", err)
		}
		if err := jobsObj.SetProp(realm, realm.KeyFromGoString("wait"), raw.Function("wait", 2, r.nativeJobsWait(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.jobs.wait 失败: %w", err)
		}
		if err := jobsObj.SetProp(realm, realm.KeyFromGoString("cancel"), raw.Function("cancel", 1, r.nativeJobsCancel(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.jobs.cancel 失败: %w", err)
		}
		if err := jobsObj.SetProp(realm, realm.KeyFromGoString("takeCompleted"), raw.Function("takeCompleted", 0, r.nativeJobsTakeCompleted(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.jobs.takeCompleted 失败: %w", err)
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("jobs"), engine.ObjectValue(jobsObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.jobs 失败: %w", err)
		}
	} // 子代理委派:ada:subagent.run。父会话/工具范围/实时进度都由宿主负责。
	if r.opts.Host.SubagentRun != nil {
		subObj := realm.NewObject()
		if err := subObj.SetProp(realm, realm.KeyFromGoString("run"), raw.Function("run", 1, r.nativeSubagentRun(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.subagent.run 失败: %w", err)
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("subagent"), engine.ObjectValue(subObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.subagent 失败: %w", err)
		}
	}
	// node:fs 的补齐层(mkdtemp/symlink/link/chmod/chown/truncate/utimes):
	// 只有装了 node:fs(有工作区根)时才注入,否则这几个名字在 JS 侧也不会被求值。
	if r.nodeRootOf() != nil {
		fsxObj := realm.NewObject()
		if err := fsxObj.SetProp(realm, realm.KeyFromGoString("call"), raw.Function("call", 2, r.nativeFSXCall(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.fsx.call 失败: %w", err)
		}
		if err := fsxObj.SetProp(realm, realm.KeyFromGoString("callAsync"), raw.Function("callAsync", 2, r.nativeFSXCallAsync(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.fsx.callAsync 失败: %w", err)
		}
		if err := fsxObj.SetProp(realm, realm.KeyFromGoString("watchCheck"), raw.Function("watchCheck", 1, r.nativeFSXWatchCheck(raw))); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.fsx.watchCheck 失败: %w", err)
		}
		if err := hostObj.SetProp(realm, realm.KeyFromGoString("fsx"), engine.ObjectValue(fsxObj)); err != nil {
			return fmt.Errorf("jsrt: 注入 __adaHost.fsx 失败: %w", err)
		}
	}
	if err := realm.Global.SetProp(realm, realm.KeyFromGoString("__adaHost"), engine.ObjectValue(hostObj)); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaHost 失败: %w", err)
	}
	// __adaCtx 只是调试入口;插件作者应该用 apply(ctx, config) 的第一个参数。
	if err := realm.Global.SetProp(realm, realm.KeyFromGoString("__adaCtx"), host); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaCtx 失败: %w", err)
	}
	if err := realm.Global.SetProp(realm, realm.KeyFromGoString("__adaLog"), raw.Function("__adaLog", 2, r.nativeLog(raw))); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaLog 失败: %w", err)
	}
	r.host = host

	mods := make(map[string]*moejs.Module, len(r.art.Files))
	for name, code := range r.art.Files {
		m, err := moejs.Compile(name, code)
		if err != nil {
			return fmt.Errorf("jsrt: 编译 %s 失败: %w", name, err)
		}
		mods[name] = m
	}
	entry, ok := mods[r.art.Entry]
	if !ok {
		return fmt.Errorf("jsrt: 入口 %q 不存在", r.art.Entry)
	}
	// 引导模块提供两个能力:await 入口的返回值、结算时清掉遗留定时器。
	// 它成为 Link 的根,入口模块经 ada:entry 被它引用(见 loop.go)。
	boot, bootTimers, fsxMod, nodeFSMod, nodeFSAsyncMod, err := compileBoot()
	if err != nil {
		return err
	}
	linked, err := moejs.Link(boot, func(ref moejs.Referrer, spec string) (*moejs.Module, error) {
		// 虚拟说明符只在这里解析:它们不进 Artifact,也不占用插件的导入空间。
		switch spec {
		case entrySpecifier:
			return entry, nil
		case timersSpecifier:
			return bootTimers, nil
		case fsxSpecifier:
			return fsxMod, nil
		// node:fs 走我们的包装:在 moejs 的实现之上补齐缺失的元数据类 API
		// (见 nodefsx.go)。包装模块内部用下面两个别名取回上游能力。
		case "node:fs", "fs":
			return nodeFSMod, nil
		case "node:fs/promises", "fs/promises":
			return nodeFSAsyncMod, nil
		case baseFSSpecifier:
			return mojsnode.Resolver(nil)(ref, "node:fs")
		case basePromisesSpecifier:
			return mojsnode.Resolver(nil)(ref, "node:fs/promises")
		}
		if m, ok := r.opts.Modules[spec]; ok {
			return m, nil
		}
		// 宿主给的模块源码:现场编译,一个运行时一份(模块状态因此不跨运行时)。
		if src, ok := r.opts.ModuleSources[spec]; ok {
			m, cerr := moejs.Compile(spec, src)
			if cerr != nil {
				return nil, fmt.Errorf("jsrt: 注入模块 %q 编译失败: %w", spec, cerr)
			}
			return m, nil
		}
		// Node 内置模块优先:node:path / node:os 是宿主源码,node:fs / node:buffer
		// 由 moejs 的 node 包提供;未知 node:* 交给它给出明确的链接期错误。
		if src, ok := nodemods.Source(spec); ok {
			return compileNodeModule(spec, src)
		}
		if strings.HasPrefix(spec, "node:") || isNodeAlias(spec) {
			return mojsnode.Resolver(nil)(ref, spec)
		}
		name, ok := r.art.Resolve(ref.Name(), spec)
		if !ok {
			return nil, fmt.Errorf("jsrt: 无法解析 %q(来自 %s);只允许相对导入或宿主注入模块", spec, ref.Name())
		}
		m, ok := mods[name]
		if !ok {
			return nil, fmt.Errorf("jsrt: 解析到不存在的模块 %q", name)
		}
		return m, nil
	})
	if err != nil {
		return fmt.Errorf("jsrt: 链接失败: %w", err)
	}
	// 常驻模式不清调用边界遗留的定时器；boot.js 依据这个标记决定。
	if err := raw.SetGlobal("__adaResident", r.mode == LoopResident); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaResident 失败: %w", err)
	}
	// 加载在循环里跑:模块顶层若调用 setTimeout(以及在支持的形态下 await),
	// 必须在有循环的前提下求值,否则会出现「模块看到的是半装好的运行时」。
	preludeBytes, readErr := bootFS.ReadFile("prelude.js")
	if readErr != nil {
		return fmt.Errorf("jsrt: 读取 prelude 失败: %w", readErr)
	}
	preludeScript, compileErr := moejs.CompileScript("ada:prelude", string(preludeBytes))
	if compileErr != nil {
		return fmt.Errorf("jsrt: 编译 prelude 失败: %w", compileErr)
	}
	readyCh := make(chan struct{})
	var readyOnce sync.Once
	readyRealm := raw.Realm()
	// FS 配额供 JS 包装层（核心 readFile/writeFile/readdir）使用。
	if err := raw.SetGlobal("__adaFSLimits", map[string]any{
		"maxFileBytes":  r.fsPerm.MaxFileBytes,
		"maxDirEntries": r.fsPerm.MaxDirEntries,
		"maxOpenFiles":  r.fsPerm.MaxOpenFiles,
	}); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaFSLimits 失败: %w", err)
	}
	// Env 只暴露白名单键；写权限由 __adaEnvSet 控制（Proxy 在 process.js 里）。
	envMap := make(map[string]string)
	for _, kv := range os.Environ() {
		name, value, ok := strings.Cut(kv, "=")
		if ok && r.perms.Env.check(name) {
			envMap[name] = value
		}
	}
	if err := raw.SetGlobal("__adaEnv", envMap); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaEnv 失败: %w", err)
	}
	if err := raw.SetGlobal("__adaEnvSet", r.perms.Env.Set); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaEnvSet 失败: %w", err)
	}
	maxReq, maxResp := int64(0), int64(0)
	if r.netPolicy != nil {
		maxReq = r.netPolicy.perm.MaxRequestBytes
		maxResp = r.netPolicy.perm.MaxResponseBytes
	}
	if err := raw.SetGlobal("__adaHTTPLimits", map[string]any{
		"maxRequestBytes":  maxReq,
		"maxResponseBytes": maxResp,
	}); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaHTTPLimits 失败: %w", err)
	}
	exitVal := raw.Function("__adaExit", 1, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		code := 0
		if len(args) > 0 {
			if v, err := raw.ToGo(args[0]); err == nil {
				switch n := v.(type) {
				case int64:
					code = int(n)
				case float64:
					code = int(n)
				case int:
					code = n
				}
			}
		}
		if r.exitPolicy != ExitRequest {
			return engine.Undefined(), fmt.Errorf("process.exit 被禁用")
		}
		if r.mode != LoopResident {
			return engine.Undefined(), fmt.Errorf("process.exit 需要 LoopResident")
		}
		r.requestExit(code)
		return engine.Undefined(), nil
	})
	if err := readyRealm.Global.SetProp(readyRealm, readyRealm.KeyFromGoString("__adaExit"), exitVal); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaExit 失败: %w", err)
	}
	readyVal := raw.Function("__adaReady", 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		readyOnce.Do(func() { close(readyCh) })
		return engine.Undefined(), nil
	})
	if err := readyRealm.Global.SetProp(readyRealm, readyRealm.KeyFromGoString("__adaReady"), readyVal); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaReady 失败: %w", err)
	}
	loadOnLoop := func(rt *moejs.Runtime) error {
		if _, err := rt.RunScript(preludeScript); err != nil {
			return fmt.Errorf("jsrt: 执行 prelude 失败: %w", err)
		}
		err := rt.Load(linked)
		if errors.Is(err, moejs.ErrModulePending) {
			// 顶层 await：求值继续，boot 模块体会在依赖结算后调用 __adaReady。
			return nil
		}
		return err
	}

	if r.mode == LoopResident {
		// 常驻循环需要一个持续 hold：否则 Start 在启动任务跑完、暂无定时器时
		// 就会自然退出，后续 RunOnLoop 投递的任务不会被执行。
		hold := loop.Hold()
		r.mu.Lock()
		r.loopHold = hold
		r.resident = true
		r.mu.Unlock()
		if err := loop.Start(); err != nil {
			return fmt.Errorf("jsrt: 启动事件循环失败: %w", err)
		}
		done := make(chan error, 1)
		if !r.postToLoop(func(rt *moejs.Runtime) {
			r.callCtx = ctx
			defer func() { r.callCtx = nil }()
			done <- loadOnLoop(rt)
		}) {
			return ErrClosed
		}
		select {
		case err := <-done:
			if err != nil {
				return fmt.Errorf("jsrt: 加载失败: %w", r.cpuErrOr(err))
			}
		case <-r.cpuKillCh():
			return r.cpuKillErr()
		case <-ctx.Done():
			return fmt.Errorf("jsrt: 装配被取消: %w", ctx.Err())
		}
		timeout := r.startupTimeout()
		select {
		case <-readyCh:
		case <-r.cpuKillCh():
			return r.cpuKillErr()
		case <-time.After(timeout):
			return fmt.Errorf("%w: 入口在 %s 内未完成", ErrStartupTimeout, timeout)
		case <-ctx.Done():
			return fmt.Errorf("jsrt: 装配被取消: %w", ctx.Err())
		}
	} else {
		releaseHold := loop.Hold()
		var releaseOnce sync.Once
		release := func() {
			releaseOnce.Do(func() { releaseHold(nil) })
		}
		loadDone := make(chan struct{})
		stopWatch := make(chan struct{})
		go func() {
			select {
			case <-readyCh:
				release()
			case <-loadDone:
			}
		}()
		go func() {
			select {
			case <-readyCh:
			case <-time.After(r.startupTimeout()):
				loop.Interrupt(ErrStartupTimeout)
			case <-ctx.Done():
				loop.Interrupt(ctx.Err())
			case <-stopWatch:
			}
		}()
		runErr := loop.Run(func(rt *moejs.Runtime) error {
			if err := loadOnLoop(rt); err != nil {
				release()
				return err
			}
			return nil
		})
		close(stopWatch)
		close(loadDone)
		if runErr != nil {
			release()
			return fmt.Errorf("jsrt: 加载失败: %w", r.cpuErrOr(runErr))
		}
		select {
		case <-readyCh:
		default:
			release()
			if ctx.Err() != nil {
				return fmt.Errorf("jsrt: 装配被取消: %w", ctx.Err())
			}
			return fmt.Errorf("%w: 入口在 %s 内未完成", ErrStartupTimeout, r.startupTimeout())
		}
		release()
	}

	hooks := make(map[string]moejs.Hook, 8)
	for _, name := range linked.Exports() {
		if h, err := linked.Hook(name); err == nil {
			hooks[name] = h
		}
	}
	r.mu.Lock()
	r.raw = raw
	r.hooks = hooks
	r.mu.Unlock()
	return nil
}

// nodeModuleCache 缓存宿主自建 Node 模块;node:path 与 path 必须解析到同一实例。
var nodeModuleCache sync.Map // string → *moejs.Module

func compileNodeModule(spec, src string) (*moejs.Module, error) {
	key := strings.TrimPrefix(spec, "node:")
	if v, ok := nodeModuleCache.Load(key); ok {
		return v.(*moejs.Module), nil
	}
	m, err := moejs.Compile("node:"+key, src)
	if err != nil {
		return nil, err
	}
	nodeModuleCache.Store(key, m)
	return m, nil
}

// isNodeAlias 是 moejs node 包支持的裸模块名。
func isNodeAlias(spec string) bool {
	switch spec {
	case "fs", "fs/promises", "buffer":
		return true
	}
	return false
}

// nodePlatform / nodeOSType / nodeArch 把 Go 的 GOOS/GOARCH 换成 Node 的写法。
// 脚本按 Node 的取值分支(os.platform() === "win32"、os.arch() === "x64");
// 直接给它们 windows / amd64 会让这类判断在 Windows 与 x86-64 上全部落空。
func nodePlatform(goos string) string {
	if goos == "windows" {
		return "win32"
	}
	return goos
}

func nodeOSType(goos string) string {
	switch goos {
	case "windows":
		return "Windows_NT"
	case "darwin":
		return "Darwin"
	case "linux":
		return "Linux"
	}
	return goos
}

func nodeArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	case "mipsle":
		return "mipsel"
	}
	return goarch
}

// installNode 安装 Node 内置模块。
//
// node:path / node:os / node:buffer 始终可用;node:fs 只有给出 FS 根时才会安装。
// 写权限由调用方(桥接层)按策略决定,jsrt 不自行放宽。
//
// 用 InstallLoop 而不是 Install:node:fs 的 promise/回调形状需要一个真实的循环
// 来做 Hold/Post,否则「异步」只是形状,结算时间无法保证。
func (r *Runtime) installNode(raw *moejs.Runtime, loop *eventloop.Loop) error {
	info := map[string]any{
		"platform": nodePlatform(runtime.GOOS),
		"arch":     nodeArch(runtime.GOARCH),
		"type":     nodeOSType(runtime.GOOS),
		"release":  "",
		"version":  "",
		"cpus":     runtime.NumCPU(),
		"totalmem": 0,
		"freemem":  0,
		"eol":      "\n",
	}
	if runtime.GOOS == "windows" {
		info["eol"] = "\r\n"
	}
	if err := raw.SetGlobal("__adaOSInfo", info); err != nil {
		return fmt.Errorf("jsrt: 注入 __adaOSInfo 失败: %w", err)
	}

	opts := mojsnode.Options{Buffer: true}
	if n := r.opts.Node; n != nil {
		opts.Buffer = n.Buffer
	}
	if r.fsPerm.Enabled {
		mount := r.fsPerm.Mount
		if mount == "" {
			mount = "/workspace"
		}
		cwd := r.fsPerm.Cwd
		if cwd == "" {
			cwd = mount
		}
		workers := 0
		if n := r.opts.Node; n != nil && n.FS != nil {
			workers = n.FS.Workers
		}
		if r.limits.FSWorkers > 0 {
			workers = r.limits.FSWorkers
		}
		fsOpts := &mojsnode.FSOptions{
			Root: r.fsPerm.Root, Mount: mount, Cwd: cwd,
			Write: r.fsPerm.Access == FSReadWrite, Workers: workers,
		}
		// 只有新的 Permissions.FS 才启用路径级 Allow；旧 Node.FS 保持原有行为。
		if r.fsEnforce {
			fsOpts.Allow = r.nodeFSAllow
		}
		opts.FS = fsOpts
		// os.tmpdir() 返回 /workspace/.ada_tmp；让它在 node:fs 根内真实存在。
		_ = os.MkdirAll(filepath.Join(r.fsPerm.Root, ".ada_tmp"), 0o755)
	}
	api, err := mojsnode.InstallLoop(loop, opts)
	if err != nil {
		return fmt.Errorf("jsrt: 安装 Node 内置模块失败: %w", err)
	}
	r.mu.Lock()
	r.nodeAPI = api
	r.mu.Unlock()
	// 补齐层(node:fs 的 mkdtemp/symlink/chmod/...)需要一个根句柄;
	// 没有工作区根时也不会有 node:fs,所以这里返回 nil 即可。
	return r.openNodeRoot()
}

// nodeFSAllow 是 moejs FSOptions.Allow 的实现：把路径级权限接到核心 fs。
//
// moejs 传入的 path 是已解析符号链接的虚拟绝对路径，op 是 "read"/"write"。
// 返回值会被 moejs 映射成 Node errno：EROFS 表示只读，其余拒绝是 EACCES。
func (r *Runtime) nodeFSAllow(op, p string) error {
	if r.fsPolicy == nil {
		return nil
	}
	err := r.fsPolicy.check(op, p)
	if err == nil {
		return nil
	}
	var pe *PermissionError
	if errors.As(err, &pe) {
		r.emitEvent(Event{
			Kind: "permission", Err: err, Scope: "fs", Op: op,
			Resource: p, Allowed: false,
		})
		if pe.Code == "EROFS" {
			return syscall.EROFS
		}
		return syscall.EACCES
	}
	return err
}

// nativeMonoMs 实现 __adaHost.monoMs():相对运行时启动的单调毫秒数。
//
// 用单调时钟而不是墙钟:性能统计不能被系统时间调整打断;精度到微秒,
// 对插件里的耗时测量足够,也不暴露宿主的绝对时间。
func (r *Runtime) nativeMonoMs(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		ms := float64(time.Since(r.clockStart).Microseconds()) / 1000
		return raw.FromGo(ms)
	}
}

// nativeLog 把 JS 的 ctx.log(...args) 转成宿主日志。
//
// 约定:第一个参数是流("out"/"err")时走 Print(结构化、逐参数格式化),
// 否则保持历史行为(Logf 收到 "%v" + 值)。mmnode 的 console 用前者,
// 插件宿主的 ctx.log 用后者 —— 现有宿主不受影响。
func (r *Runtime) nativeLog(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if len(args) == 0 {
			return engine.Undefined(), nil
		}
		parts := make([]any, 0, len(args))
		for _, a := range args {
			v, err := raw.ToGo(a)
			if err != nil {
				v = "<无法转换>"
			}
			parts = append(parts, v)
		}
		if stream, text, ok := splitConsole(parts); ok {
			if r.opts.Print != nil {
				r.opts.Print(stream, text)
				return engine.Undefined(), nil
			}
			// 没有 Print 的宿主:把流前缀保留在文本里,至少不丢信息。
			parts = []any{stream + ": " + text}
		}
		if r.opts.Logf == nil {
			return engine.Undefined(), nil
		}
		if len(parts) == 1 {
			r.opts.Logf("%v", parts[0])
		} else {
			r.opts.Logf("%v", parts)
		}
		return engine.Undefined(), nil
	}
}

// splitConsole 识别 console 的输出形态:第一个参数是流标记,第二个是参数数组。
//
// 判定要严格:只有恰好两段、第一段是 "out"/"err"、第二段是数组时才认,
// 免得把脚本自己 `ctx.log("out", x)` 的调用误判成 console。
func splitConsole(parts []any) (stream, text string, ok bool) {
	if len(parts) != 2 {
		return "", "", false
	}
	stream, isStream := parts[0].(string)
	if !isStream || (stream != "out" && stream != "err") {
		return "", "", false
	}
	values, isList := parts[1].([]any)
	if !isList {
		return "", "", false
	}
	return stream, formatConsole(values), true
}

// formatConsole 按 console 的语义格式化参数:首参是格式串时走 %v 展开,
// 否则空格拼接(与 node 的 util.format 主路径一致)。
func formatConsole(values []any) string {
	if len(values) == 0 {
		return ""
	}
	if format, ok := values[0].(string); ok && looksLikeFormat(format) && len(values) > 1 {
		return fmt.Sprintf(format, values[1:]...)
	}
	texts := make([]string, 0, len(values))
	for _, v := range values {
		texts = append(texts, consoleText(v))
	}
	return strings.Join(texts, " ")
}

// looksLikeFormat 判断首参是否真的是格式串。
//
// 只看是否含 `%`:含就按格式串处理(与 console.log 的惯例一致);
// 不含则空格拼接,避免把普通文本里的 % 当成动词。
func looksLikeFormat(s string) bool { return strings.ContainsRune(s, '%') }

// consoleText 把一个参数渲染成文本;字符串原样,其余用 %v。
func consoleText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

// nativeProvide 实现 ctx.provide(name, value):值经 JSON 转成 Go 值后交给桥接层。
func (r *Runtime) nativeProvide(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.Provide == nil {
			return engine.Undefined(), fmt.Errorf("ctx.provide 未启用")
		}
		if len(args) < 2 {
			return engine.Undefined(), fmt.Errorf("ctx.provide(name, value) 需要两个参数")
		}
		rawName, err := raw.ToGo(args[0])
		if err != nil {
			return engine.Undefined(), fmt.Errorf("ctx.provide 的服务名无法转换: %w", err)
		}
		name, ok := rawName.(string)
		if !ok || name == "" {
			return engine.Undefined(), fmt.Errorf("ctx.provide 的服务名必须是非空字符串")
		}
		svc, err := r.describeService(raw, name, args[1])
		if err != nil {
			return engine.Undefined(), err
		}
		if err := r.opts.Host.Provide(name, svc); err != nil {
			return engine.Undefined(), err
		}
		return engine.Undefined(), nil
	}
}

// nativeDispatch 实现 __adaHost.dispatch(namespace, method, payloadJSON):
// 同步分发到宿主模块贡献者,返回 JSON 文本;错误原样变成 JS 异常。
func (r *Runtime) nativeDispatch(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.Dispatch == nil {
			return engine.Undefined(), fmt.Errorf("dispatch 未启用")
		}
		if len(args) < 2 {
			return engine.Undefined(), fmt.Errorf("dispatch(namespace, method, payloadJSON) 需要命名空间与方法")
		}
		namespace, err := toString(raw, args[0])
		if err != nil || namespace == "" {
			return engine.Undefined(), fmt.Errorf("dispatch namespace 必须是非空字符串")
		}
		method, err := toString(raw, args[1])
		if err != nil || method == "" {
			return engine.Undefined(), fmt.Errorf("dispatch method 必须是非空字符串")
		}
		payload := "{}"
		if len(args) > 2 {
			if s, cerr := toString(raw, args[2]); cerr == nil && s != "" {
				payload = s
			}
		}
		out, err := r.opts.Host.Dispatch(r.currentContext(), namespace, method, payload)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeInvoke 实现 __adaHost.invoke(method, argsJSON):把调用交给宿主,返回 Promise。
//
// 参数与返回值只走字符串(JSON 文本):跨边界不传引用,宿主也就不必认识 engine.Value。
// 失败通过 settle 的 error 变成 Promise reject —— 错的文案就是宿主给的文案,
// 调用方(脚本)据此区分「对端拒绝」与「对端没回」。
func (r *Runtime) nativeInvoke(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("invoke(method, argsJSON) 需要 method")
		}
		method, err := toString(raw, args[0])
		if err != nil || method == "" {
			return engine.Undefined(), fmt.Errorf("invoke method 必须是非空字符串")
		}
		argsJSON := "{}"
		if len(args) > 1 {
			if s, cerr := toString(raw, args[1]); cerr == nil && s != "" {
				argsJSON = s
			}
		}
		invoke := r.opts.Invoke
		if invoke == nil {
			return engine.Undefined(), fmt.Errorf("宿主没有接 invoke")
		}
		r.mu.Lock()
		loop := r.loop
		r.mu.Unlock()
		if loop == nil {
			return engine.Undefined(), fmt.Errorf("invoke: 事件循环不可用")
		}
		// ctx 是当前 JS 任务的作用域:调用方超时/取消时,宿主的等待也随之结束,
		// 而不是挂到进程退出(见 Host 的约定:不得退化成 context.Background)。
		ctx := r.currentContext()
		p, settle := loop.NewPromise()
		go func() {
			out, callErr := invoke(ctx, method, argsJSON)
			settle(func(rt *moejs.Runtime) (engine.Value, error) {
				if callErr != nil {
					return engine.Undefined(), callErr
				}
				return rt.FromGo(out)
			})
		}()
		return p, nil
	}
}

// stdin 的读取分块:默认一次 64 KiB,上限 1 MiB(再大就分多次读,避免一次占住内存)。
const (
	defaultStdinChunk = 64 << 10
	maxStdinChunk     = 1 << 20
)

// nativeStdinReadAsync 实现 __adaHost.stdinReadAsync(maxBytes):Promise<string>。
//
// 为什么必须异步:stdin 可能永远没有数据(管道没人写、终端没人敲),同步读会把
// 整个 worker 按住;这里在 goroutine 里读,完成后回循环结算 —— 与 node:fs 的
// 异步形状同一套机制。
func (r *Runtime) nativeStdinReadAsync(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		read := r.opts.Host.StdinRead
		if read == nil {
			return engine.Undefined(), fmt.Errorf("stdin 未启用")
		}
		maxBytes := defaultStdinChunk
		if len(args) > 0 {
			if n, err := intArg(raw, args, 0, "maxBytes"); err == nil && n > 0 {
				maxBytes = int(n)
				if maxBytes > maxStdinChunk {
					maxBytes = maxStdinChunk
				}
			}
		}
		r.mu.Lock()
		loop := r.loop
		r.mu.Unlock()
		if loop == nil {
			return engine.Undefined(), fmt.Errorf("stdin: 事件循环不可用")
		}
		ctx := r.currentContext()
		p, settle := loop.NewPromise()
		go func() {
			chunk, readErr := read(ctx, maxBytes)
			settle(func(rt *moejs.Runtime) (engine.Value, error) {
				if readErr != nil {
					return engine.Undefined(), readErr
				}
				return rt.FromGo(chunk)
			})
		}()
		return p, nil
	}
}

// nativeShell 实现宿主注入模块用的 __adaHost.shell(program, args, dir)。
//
// 返回值是 stdout 字符串;非零退出与 stderr 由宿主实现合并后返回。
func (r *Runtime) nativeShell(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.Shell == nil {
			return engine.Undefined(), fmt.Errorf("shell 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("shell(program, args, dir) 至少需要 program")
		}
		program, err := toString(raw, args[0])
		if err != nil || program == "" {
			return engine.Undefined(), fmt.Errorf("shell program 必须是非空字符串")
		}
		if r.opts.Permissions.Child.Enabled {
			if cerr := r.opts.Permissions.Child.check(program); cerr != nil {
				r.emitPermission("child", "exec", program, cerr)
				return engine.Undefined(), cerr
			}
		}
		var argv []string
		if len(args) > 1 {
			v, convErr := raw.ToGo(args[1])
			if convErr != nil {
				return engine.Undefined(), fmt.Errorf("shell args 无法转换: %w", convErr)
			}
			list, ok := v.([]any)
			if !ok {
				return engine.Undefined(), fmt.Errorf("shell args 必须是数组")
			}
			for _, item := range list {
				s, ok := item.(string)
				if !ok {
					return engine.Undefined(), fmt.Errorf("shell args 只能包含字符串")
				}
				argv = append(argv, s)
			}
		}
		dir := "/workspace"
		if len(args) > 2 {
			if s, convErr := toString(raw, args[2]); convErr == nil && s != "" {
				dir = s
			}
		}
		// 用当前 worker 任务的 ctx:工具调用链路的取消、超时与 workspace 绑定都随它传播。
		out, err := r.opts.Host.Shell(r.currentContext(), program, argv, dir)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeShellExec 实现 __adaHost.shellExec(program, args, dir, options)。
//
// 它只做参数解码与转发;结构化结果由宿主构造,避免 jsrt 依赖 seam/shell 类型。
func (r *Runtime) nativeShellExec(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.ShellExec == nil {
			return engine.Undefined(), fmt.Errorf("shell.exec 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("shell.exec(program, args, dir, options) 至少需要 program")
		}
		program, err := toString(raw, args[0])
		if err != nil || program == "" {
			return engine.Undefined(), fmt.Errorf("shell.exec program 必须是非空字符串")
		}
		if r.opts.Permissions.Child.Enabled {
			if cerr := r.opts.Permissions.Child.check(program); cerr != nil {
				r.emitPermission("child", "exec", program, cerr)
				return engine.Undefined(), cerr
			}
		}
		var argv []string
		if len(args) > 1 {
			v, convErr := raw.ToGo(args[1])
			if convErr != nil {
				return engine.Undefined(), fmt.Errorf("shell.exec args 无法转换: %w", convErr)
			}
			list, ok := v.([]any)
			if !ok {
				return engine.Undefined(), fmt.Errorf("shell.exec args 必须是数组")
			}
			for _, item := range list {
				s, ok := item.(string)
				if !ok {
					return engine.Undefined(), fmt.Errorf("shell.exec args 只能包含字符串")
				}
				argv = append(argv, s)
			}
		}
		dir := "/workspace"
		if len(args) > 2 {
			if s, convErr := toString(raw, args[2]); convErr == nil && s != "" {
				dir = s
			}
		}
		options := "{}"
		if len(args) > 3 {
			if s, convErr := toString(raw, args[3]); convErr == nil && s != "" {
				options = s
			}
		}
		out, err := r.opts.Host.ShellExec(r.currentContext(), program, argv, dir, options)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeShellSession 实现 __adaHost.shellSession(op, payloadJSON):Promise<string>。
// 异步是因为 open/read/wait 都可能等待子进程,不能把 worker 按住。
func (r *Runtime) nativeShellSession(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		session := r.opts.Host.ShellSession
		if session == nil {
			return engine.Undefined(), fmt.Errorf("shellSession 未启用")
		}
		op, err := toString(raw, argAt(args, 0))
		if err != nil || strings.TrimSpace(op) == "" {
			return engine.Undefined(), fmt.Errorf("shellSession 的 op 必须是非空字符串")
		}
		payload := "{}"
		if len(args) > 1 {
			if s, cerr := toString(raw, args[1]); cerr == nil && strings.TrimSpace(s) != "" {
				payload = s
			}
		}
		r.mu.Lock()
		loop := r.loop
		r.mu.Unlock()
		if loop == nil {
			return engine.Undefined(), fmt.Errorf("shellSession: 事件循环不可用")
		}
		ctx := r.currentContext()
		p, settle := loop.NewPromise()
		go func() {
			out, callErr := session(ctx, op, payload)
			settle(func(rt *moejs.Runtime) (engine.Value, error) {
				if callErr != nil {
					return engine.Undefined(), callErr
				}
				return rt.FromGo(out)
			})
		}()
		return p, nil
	}
}

// nativeEnvExpand 实现 __adaHost.envExpand(text)。
func (r *Runtime) nativeEnvExpand(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.EnvExpand == nil {
			return engine.Undefined(), fmt.Errorf("envExpand 未启用")
		}
		text, err := toString(raw, argAt(args, 0))
		if err != nil {
			return engine.Undefined(), fmt.Errorf("env.expand 的 text 必须是字符串")
		}
		out, err := r.opts.Host.EnvExpand(r.currentContext(), text)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeFSRead 实现 __adaHost.fs.read(path)。
func (r *Runtime) nativeFSRead(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.FSRead == nil {
			return engine.Undefined(), fmt.Errorf("fs.read 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("fs.read(path) 需要路径")
		}
		p, err := toString(raw, args[0])
		if err != nil || p == "" {
			return engine.Undefined(), fmt.Errorf("fs.read 路径必须是非空字符串")
		}
		out, err := r.opts.Host.FSRead(r.currentContext(), p)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeFSWrite 实现 __adaHost.fs.write(path, content, createDirs)。
func (r *Runtime) nativeFSWrite(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.FSWrite == nil {
			return engine.Undefined(), fmt.Errorf("fs.write 未启用")
		}
		if len(args) < 2 {
			return engine.Undefined(), fmt.Errorf("fs.write(path, content, createDirs) 需要路径与内容")
		}
		p, err := toString(raw, args[0])
		if err != nil || p == "" {
			return engine.Undefined(), fmt.Errorf("fs.write 路径必须是非空字符串")
		}
		content, err := toString(raw, args[1])
		if err != nil {
			return engine.Undefined(), fmt.Errorf("fs.write 内容必须是字符串")
		}
		createDirs := true
		if len(args) > 2 {
			if v, convErr := raw.ToGo(args[2]); convErr == nil {
				if b, ok := v.(bool); ok {
					createDirs = b
				}
			}
		}
		if err := r.opts.Host.FSWrite(r.currentContext(), p, content, createDirs); err != nil {
			return engine.Undefined(), err
		}
		return engine.Undefined(), nil
	}
}

// nativeFSEdit 实现 __adaHost.fs.edit(path, old, new, all)。
func (r *Runtime) nativeFSEdit(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.FSEdit == nil {
			return engine.Undefined(), fmt.Errorf("fs.edit 未启用")
		}
		if len(args) < 3 {
			return engine.Undefined(), fmt.Errorf("fs.edit(path, old, new, all) 至少需要三个参数")
		}
		p, err := toString(raw, args[0])
		if err != nil || p == "" {
			return engine.Undefined(), fmt.Errorf("fs.edit 路径非法")
		}
		old, err := toString(raw, args[1])
		if err != nil || old == "" {
			return engine.Undefined(), fmt.Errorf("fs.edit old 不能为空")
		}
		newText, err := toString(raw, args[2])
		if err != nil {
			return engine.Undefined(), fmt.Errorf("fs.edit new 必须是字符串")
		}
		all := false
		if len(args) > 3 {
			if v, convErr := raw.ToGo(args[3]); convErr == nil {
				if b, ok := v.(bool); ok {
					all = b
				}
			}
		}
		n, err := r.opts.Host.FSEdit(r.currentContext(), p, old, newText, all)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(n)
	}
}

// nativeFSSearch 实现 __adaHost.fs.search(path, query, limit):返回 JSON 字符串。
func (r *Runtime) nativeFSSearch(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.FSSearch == nil {
			return engine.Undefined(), fmt.Errorf("fs.search 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("fs.search(query) 需要 query")
		}
		query, err := toString(raw, args[0])
		if err != nil || query == "" {
			return engine.Undefined(), fmt.Errorf("fs.search query 不能为空")
		}
		dir := "/workspace"
		if len(args) > 1 {
			if s, convErr := toString(raw, args[1]); convErr == nil && s != "" {
				dir = s
			}
		}
		limit := 0
		if len(args) > 2 {
			if v, convErr := raw.ToGo(args[2]); convErr == nil {
				if n, ok := toInt64(v); ok {
					limit = int(n)
				}
			}
		}
		out, err := r.opts.Host.FSSearch(r.currentContext(), dir, query, limit)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeFSList 实现 __adaHost.fs.list(path, recursive, limit):返回 JSON 字符串。
func (r *Runtime) nativeFSList(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.FSList == nil {
			return engine.Undefined(), fmt.Errorf("fs.list 未启用")
		}
		dir := "/workspace"
		if len(args) > 0 {
			if s, convErr := toString(raw, args[0]); convErr == nil && s != "" {
				dir = s
			}
		}
		recursive := false
		if len(args) > 1 {
			if v, convErr := raw.ToGo(args[1]); convErr == nil {
				if b, ok := v.(bool); ok {
					recursive = b
				}
			}
		}
		limit := 0
		if len(args) > 2 {
			if v, convErr := raw.ToGo(args[2]); convErr == nil {
				if n, ok := toInt64(v); ok {
					limit = int(n)
				}
			}
		}
		out, err := r.opts.Host.FSList(r.currentContext(), dir, recursive, limit)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

func toInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case float64:
		return int64(n), true
	case int:
		return int64(n), true
	}
	return 0, false
}

// numberToFloat 把 raw.ToGo 得到的数字统一成 float64(选项对象解析用)。
func numberToFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// nativeTool 实现 ctx.tool(spec, handler):handler 是 JS 函数,工具调用时回调。
// nativePlanGet 实现 __adaHost.plan.get():返回计划 JSON,"null" 表示没有计划。
func (r *Runtime) nativePlanGet(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if r.opts.Host.PlanGet == nil {
			return engine.Undefined(), fmt.Errorf("plan.get 未启用")
		}
		out, err := r.opts.Host.PlanGet(r.currentContext())
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativePlanSet 实现 __adaHost.plan.set(planJSON)。
func (r *Runtime) nativePlanSet(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.PlanSet == nil {
			return engine.Undefined(), fmt.Errorf("plan.set 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("plan.set(planJSON) 需要参数")
		}
		body, err := toString(raw, args[0])
		if err != nil || body == "" {
			return engine.Undefined(), fmt.Errorf("plan.set 参数必须是非空 JSON 字符串")
		}
		out, err := r.opts.Host.PlanSet(r.currentContext(), body)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativePlanUpdate 实现 __adaHost.plan.update(index, status)。
func (r *Runtime) nativePlanUpdate(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.PlanUpdate == nil {
			return engine.Undefined(), fmt.Errorf("plan.update 未启用")
		}
		if len(args) < 2 {
			return engine.Undefined(), fmt.Errorf("plan.update(index, status) 需要两个参数")
		}
		got, err := raw.ToGo(args[0])
		if err != nil {
			return engine.Undefined(), fmt.Errorf("plan.update 的 index 无法转换: %w", err)
		}
		index, ok := toInt64(got)
		if !ok || index < 1 {
			return engine.Undefined(), fmt.Errorf("plan.update 的 index 必须是从 1 开始的整数")
		}
		status, err := toString(raw, args[1])
		if err != nil || status == "" {
			return engine.Undefined(), fmt.Errorf("plan.update 的 status 必须是非空字符串")
		}
		out, err := r.opts.Host.PlanUpdate(r.currentContext(), int(index), status)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeSessionCurrent 实现 __adaHost.session.current():返回会话 JSON 或 "null"。
func (r *Runtime) nativeSessionCurrent(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if r.opts.Host.SessionCurrent == nil {
			return engine.Undefined(), fmt.Errorf("session.current 未启用")
		}
		out, err := r.opts.Host.SessionCurrent(r.currentContext())
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeSessionAppend 实现 __adaHost.session.append(kind, dataJSON)。
func (r *Runtime) nativeSessionAppend(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.SessionAppend == nil {
			return engine.Undefined(), fmt.Errorf("session.append 未启用")
		}
		if len(args) < 2 {
			return engine.Undefined(), fmt.Errorf("session.append(kind, data) 需要两个参数")
		}
		kind, err := toString(raw, args[0])
		if err != nil || kind == "" {
			return engine.Undefined(), fmt.Errorf("session.append 的 kind 必须是非空字符串")
		}
		data, err := toString(raw, args[1])
		if err != nil {
			return engine.Undefined(), fmt.Errorf("session.append 的 data 必须是 JSON 字符串")
		}
		seq, err := r.opts.Host.SessionAppend(r.currentContext(), kind, data)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(int64(seq))
	}
}

// nativeSessionHistory 实现 __adaHost.session.history(from, limit)。
func (r *Runtime) nativeSessionHistory(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.SessionHistory == nil {
			return engine.Undefined(), fmt.Errorf("session.history 未启用")
		}
		var from int64
		if len(args) > 0 {
			got, err := raw.ToGo(args[0])
			if err != nil {
				return engine.Undefined(), fmt.Errorf("session.history 的 from 无法转换: %w", err)
			}
			n, ok := toInt64(got)
			if !ok || n < 0 {
				return engine.Undefined(), fmt.Errorf("session.history 的 from 必须是非负整数")
			}
			from = n
		}
		limit := 0
		if len(args) > 1 {
			got, err := raw.ToGo(args[1])
			if err != nil {
				return engine.Undefined(), fmt.Errorf("session.history 的 limit 无法转换: %w", err)
			}
			n, ok := toInt64(got)
			if !ok || n < 0 {
				return engine.Undefined(), fmt.Errorf("session.history 的 limit 必须是非负整数")
			}
			limit = int(n)
		}
		out, err := r.opts.Host.SessionHistory(r.currentContext(), uint64(from), limit)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeSessionRecent 实现 __adaHost.session.recent(limit)。
func (r *Runtime) nativeSessionRecent(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.SessionRecent == nil {
			return engine.Undefined(), fmt.Errorf("session.recent 未启用")
		}
		limit := 0
		if len(args) > 0 {
			got, err := raw.ToGo(args[0])
			if err != nil {
				return engine.Undefined(), fmt.Errorf("session.recent 的 limit 无法转换: %w", err)
			}
			n, ok := toInt64(got)
			if !ok || n < 0 {
				return engine.Undefined(), fmt.Errorf("session.recent 的 limit 必须是非负整数")
			}
			limit = int(n)
		}
		out, err := r.opts.Host.SessionRecent(r.currentContext(), limit)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeLLMComplete 实现 __adaHost.llm.complete(messagesJSON, optionsJSON)。
func (r *Runtime) nativeLLMComplete(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.LLMComplete == nil {
			return engine.Undefined(), fmt.Errorf("llm.complete 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("llm.complete(messagesJSON, optionsJSON) 需要参数")
		}
		messages, err := toString(raw, args[0])
		if err != nil || messages == "" {
			return engine.Undefined(), fmt.Errorf("llm.complete 的 messages 必须是非空 JSON 字符串")
		}
		options := ""
		if len(args) > 1 {
			options, err = toString(raw, args[1])
			if err != nil {
				return engine.Undefined(), fmt.Errorf("llm.complete 的 options 无法转换: %w", err)
			}
		}
		out, err := r.opts.Host.LLMComplete(r.currentContext(), messages, options)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeWorkspaceInfo 实现 __adaHost.workspace.info():返回 JSON 字符串。
func (r *Runtime) nativeWorkspaceInfo(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if r.opts.Host.WorkspaceInfo == nil {
			return engine.Undefined(), fmt.Errorf("workspace.info 未启用")
		}
		out, err := r.opts.Host.WorkspaceInfo(r.currentContext())
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeWorkspaceList 实现 __adaHost.workspace.list():返回 JSON 数组字符串。
func (r *Runtime) nativeWorkspaceList(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if r.opts.Host.WorkspaceList == nil {
			return engine.Undefined(), fmt.Errorf("workspace.list 未启用")
		}
		out, err := r.opts.Host.WorkspaceList(r.currentContext())
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeToolsList 实现 __adaHost.tools.list():返回可见工具信息(JSON 数组)。
func (r *Runtime) nativeToolsList(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if r.opts.Host.ToolsList == nil {
			return engine.Undefined(), fmt.Errorf("tools.list 未启用")
		}
		out, err := r.opts.Host.ToolsList(r.currentContext())
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeToolsInvoke 实现 __adaHost.tools.invoke(name, argsJSON, timeoutMs)。
func (r *Runtime) nativeToolsInvoke(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.ToolsInvoke == nil {
			return engine.Undefined(), fmt.Errorf("tools.invoke 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("tools.invoke(name, argsJSON, timeoutMs) 需要 name")
		}
		name, err := toString(raw, args[0])
		if err != nil || name == "" {
			return engine.Undefined(), fmt.Errorf("tools.invoke 的 name 必须是非空字符串")
		}
		argsJSON := "{}"
		if len(args) > 1 {
			if s, convErr := toString(raw, args[1]); convErr == nil && s != "" {
				argsJSON = s
			}
		}
		var timeoutMs int64
		if len(args) > 2 {
			if v, convErr := raw.ToGo(args[2]); convErr == nil {
				if n, ok := toInt64(v); ok {
					timeoutMs = n
				}
			}
		}
		out, err := r.opts.Host.ToolsInvoke(r.currentContext(), name, argsJSON, timeoutMs)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeSchedNext 实现 __adaHost.sched.next(cron, from):返回 "YYYY-MM-DD HH:MM"。
func (r *Runtime) nativeSchedNext(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.SchedNext == nil {
			return engine.Undefined(), fmt.Errorf("sched.next 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("sched.next(cron, from) 需要 cron")
		}
		cron, err := toString(raw, args[0])
		if err != nil || cron == "" {
			return engine.Undefined(), fmt.Errorf("sched.next 的 cron 必须是非空字符串")
		}
		from := ""
		if len(args) > 1 {
			if s, convErr := toString(raw, args[1]); convErr == nil {
				from = s
			}
		}
		out, err := r.opts.Host.SchedNext(r.currentContext(), cron, from)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeSubagentRun 实现 __adaHost.subagent.run(specJSON)。
func (r *Runtime) nativeSubagentRun(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.SubagentRun == nil {
			return engine.Undefined(), fmt.Errorf("subagent.run 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("subagent.run(specJSON) 需要参数")
		}
		spec, err := toString(raw, args[0])
		if err != nil || strings.TrimSpace(spec) == "" {
			return engine.Undefined(), fmt.Errorf("subagent.run 的 spec 必须是非空 JSON 字符串")
		}
		out, err := r.opts.Host.SubagentRun(r.currentContext(), spec)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeAsk 实现 __adaHost.ask.ask(specJSON)。
func (r *Runtime) nativeAsk(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.Ask == nil {
			return engine.Undefined(), fmt.Errorf("ask 未启用")
		}
		spec, err := toString(raw, argAt(args, 0))
		if err != nil || strings.TrimSpace(spec) == "" {
			return engine.Undefined(), fmt.Errorf("ask(specJSON) 需要参数")
		}
		out, err := r.opts.Host.Ask(r.currentContext(), spec)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeNotify 实现 __adaHost.ask.notify(specJSON)。
func (r *Runtime) nativeNotify(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.Notify == nil {
			return engine.Undefined(), fmt.Errorf("ask.notify 未启用")
		}
		spec, err := toString(raw, argAt(args, 0))
		if err != nil || strings.TrimSpace(spec) == "" {
			return engine.Undefined(), fmt.Errorf("ask.notify(specJSON) 需要参数")
		}
		out, err := r.opts.Host.Notify(r.currentContext(), spec)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativePromptSection 实现 __adaHost.prompt.section(title, body, order, key)。
func (r *Runtime) nativePromptSection(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.PromptSection == nil {
			return engine.Undefined(), fmt.Errorf("prompt.section 未启用")
		}
		if len(args) < 2 {
			return engine.Undefined(), fmt.Errorf("prompt.section(title, body, order, key) 需要 title 与 body")
		}
		title, err := toString(raw, args[0])
		if err != nil || strings.TrimSpace(title) == "" {
			return engine.Undefined(), fmt.Errorf("prompt.section 的 title 必须是非空字符串")
		}
		body, err := toString(raw, args[1])
		if err != nil || strings.TrimSpace(body) == "" {
			return engine.Undefined(), fmt.Errorf("prompt.section 的 body 必须是非空字符串")
		}
		order := 0
		if len(args) > 2 {
			if v, convErr := raw.ToGo(args[2]); convErr == nil {
				if n, ok := toInt64(v); ok {
					order = int(n)
				}
			}
		}
		key := ""
		if len(args) > 3 {
			k, kerr := toString(raw, args[3])
			if kerr != nil {
				return engine.Undefined(), fmt.Errorf("prompt.section 的 key 必须是字符串")
			}
			key = k
		}
		if err := r.opts.Host.PromptSection(r.currentContext(), title, body, key, order); err != nil {
			return engine.Undefined(), err
		}
		return engine.Undefined(), nil
	}
}

// nativeJobsRun 实现 __adaHost.jobs.run(specJSON)。
func (r *Runtime) nativeJobsRun(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.JobsRun == nil {
			return engine.Undefined(), fmt.Errorf("jobs.run 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("jobs.run(specJSON) 需要参数")
		}
		spec, err := toString(raw, args[0])
		if err != nil || strings.TrimSpace(spec) == "" {
			return engine.Undefined(), fmt.Errorf("jobs.run 的 spec 必须是非空 JSON 字符串")
		}
		out, err := r.opts.Host.JobsRun(r.currentContext(), spec)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeJobsGet 实现 __adaHost.jobs.get(id)。
func (r *Runtime) nativeJobsGet(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.JobsGet == nil {
			return engine.Undefined(), fmt.Errorf("jobs.get 未启用")
		}
		id, err := toString(raw, argAt(args, 0))
		if err != nil || id == "" {
			return engine.Undefined(), fmt.Errorf("jobs.get 需要 id")
		}
		out, err := r.opts.Host.JobsGet(r.currentContext(), id)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeJobsList 实现 __adaHost.jobs.list(includeDone)。
func (r *Runtime) nativeJobsList(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.JobsList == nil {
			return engine.Undefined(), fmt.Errorf("jobs.list 未启用")
		}
		include := false
		if v, convErr := raw.ToGo(argAt(args, 0)); convErr == nil {
			if b, ok := v.(bool); ok {
				include = b
			}
		}
		out, err := r.opts.Host.JobsList(r.currentContext(), include)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeJobsWait 实现 __adaHost.jobs.wait(id, timeoutMs)。
func (r *Runtime) nativeJobsWait(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.JobsWait == nil {
			return engine.Undefined(), fmt.Errorf("jobs.wait 未启用")
		}
		id, err := toString(raw, argAt(args, 0))
		if err != nil || id == "" {
			return engine.Undefined(), fmt.Errorf("jobs.wait 需要 id")
		}
		var timeoutMs int64
		if v, convErr := raw.ToGo(argAt(args, 1)); convErr == nil {
			if n, ok := toInt64(v); ok {
				timeoutMs = n
			}
		}
		out, err := r.opts.Host.JobsWait(r.currentContext(), id, timeoutMs)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeJobsCancel 实现 __adaHost.jobs.cancel(id)。
func (r *Runtime) nativeJobsCancel(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.JobsCancel == nil {
			return engine.Undefined(), fmt.Errorf("jobs.cancel 未启用")
		}
		id, err := toString(raw, argAt(args, 0))
		if err != nil || id == "" {
			return engine.Undefined(), fmt.Errorf("jobs.cancel 需要 id")
		}
		out, err := r.opts.Host.JobsCancel(r.currentContext(), id)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeJobsTakeCompleted 实现 __adaHost.jobs.takeCompleted()。
func (r *Runtime) nativeJobsTakeCompleted(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if r.opts.Host.JobsTakeCompleted == nil {
			return engine.Undefined(), fmt.Errorf("jobs.takeCompleted 未启用")
		}
		out, err := r.opts.Host.JobsTakeCompleted(r.currentContext())
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// argAt 返回第 i 个参数;越界时返回 undefined,便于统一走 toString/ToGo。
func argAt(args []engine.Value, i int) engine.Value {
	if i < len(args) {
		return args[i]
	}
	return engine.Undefined()
}

// nativeRPCRead 实现 __adaHost.rpc.read(path, line, limit)。
func (r *Runtime) nativeRPCRead(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.RPCRead == nil {
			return engine.Undefined(), fmt.Errorf("rpc.read 未启用")
		}
		path, err := toString(raw, argAt(args, 0))
		if err != nil || strings.TrimSpace(path) == "" {
			return engine.Undefined(), fmt.Errorf("rpc.read 需要非空 path")
		}
		line, limit := 0, 0
		if v, convErr := raw.ToGo(argAt(args, 1)); convErr == nil {
			if n, ok := toInt64(v); ok {
				line = int(n)
			}
		}
		if v, convErr := raw.ToGo(argAt(args, 2)); convErr == nil {
			if n, ok := toInt64(v); ok {
				limit = int(n)
			}
		}
		out, err := r.opts.Host.RPCRead(r.currentContext(), path, line, limit)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeRPCWrite 实现 __adaHost.rpc.write(path, content)。
func (r *Runtime) nativeRPCWrite(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.RPCWrite == nil {
			return engine.Undefined(), fmt.Errorf("rpc.write 未启用")
		}
		path, err := toString(raw, argAt(args, 0))
		if err != nil || strings.TrimSpace(path) == "" {
			return engine.Undefined(), fmt.Errorf("rpc.write 需要非空 path")
		}
		content, _ := toString(raw, argAt(args, 1))
		out, err := r.opts.Host.RPCWrite(r.currentContext(), path, content)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeRPCRun 实现 __adaHost.rpc.run(specJSON)。
func (r *Runtime) nativeRPCRun(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.RPCRun == nil {
			return engine.Undefined(), fmt.Errorf("rpc.run 未启用")
		}
		spec, err := toString(raw, argAt(args, 0))
		if err != nil || strings.TrimSpace(spec) == "" {
			return engine.Undefined(), fmt.Errorf("rpc.run 的 spec 必须是非空 JSON 字符串")
		}
		out, err := r.opts.Host.RPCRun(r.currentContext(), spec)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeRPCCaps 实现 __adaHost.rpc.caps()。
func (r *Runtime) nativeRPCCaps(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		if r.opts.Host.RPCCaps == nil {
			return engine.Undefined(), fmt.Errorf("rpc.caps 未启用")
		}
		out, err := r.opts.Host.RPCCaps(r.currentContext())
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// nativeRPCInvoke 实现 __adaHost.rpc.invoke(method, paramsJSON, progress)。
//
// 它只承载 RPC client 的扩展命名空间;方法名与命名空间是否允许由宿主侧
// HostInvoker 再校验,jsrt 不替它做白名单。
func (r *Runtime) nativeRPCInvoke(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.RPCInvoke == nil {
			return engine.Undefined(), fmt.Errorf("rpc.invoke 未启用")
		}
		method, err := toString(raw, argAt(args, 0))
		if err != nil || strings.TrimSpace(method) == "" {
			return engine.Undefined(), fmt.Errorf("rpc.invoke 的 method 必须是非空字符串")
		}
		params := "{}"
		if len(args) > 1 {
			if v, convErr := toString(raw, args[1]); convErr == nil && strings.TrimSpace(v) != "" {
				params = v
			}
		}
		progress := ""
		if len(args) > 2 {
			if v, convErr := toString(raw, args[2]); convErr == nil {
				progress = strings.TrimSpace(v)
			}
		}
		out, err := r.opts.Host.RPCInvoke(r.currentContext(), strings.TrimSpace(method), params, progress)
		if err != nil {
			return engine.Undefined(), err
		}
		return raw.FromGo(out)
	}
}

// storeOps 是一组 store 形状的宿主函数:全局 ctx.store 与会话 ctx.sessionStore 共用同一套包装。
type storeOps struct {
	label string
	get   func(ctx context.Context, key string) (string, error)
	set   func(ctx context.Context, key, valueJSON string) error
	del   func(ctx context.Context, key string) error
	list  func(ctx context.Context, prefix string) (string, error)
}

// injectStoreObject 把 ops 包成 { get, set, delete, list } 并挂到 parent 的 name 属性上。
//
// 为什么共用一份实现:两种 store 的 JS 语义完全一致(值走 JSON,缺键返回 null);
// 区别只在宿主侧的作用域。合起来写才不会出现「一个改了、另一个忘了改」。
// 错误信息带 label,让脚本能区分是全局 store 还是会话 store 报错。
func (r *Runtime) injectStoreObject(raw *moejs.Runtime, realm *engine.Realm, parent engine.Value, name string, ops storeOps) error {
	obj := realm.NewObject()
	add := func(fnName string, arity int, fn moejs.NativeFunc) error {
		return obj.SetProp(realm, realm.KeyFromGoString(fnName), raw.Function(fnName, arity, fn))
	}
	if ops.get != nil {
		getter := ops.get
		if err := add("get", 1, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			if len(args) < 1 {
				return engine.Undefined(), fmt.Errorf("%s.get(key) 需要键", ops.label)
			}
			key, err := toString(raw, args[0])
			if err != nil || key == "" {
				return engine.Undefined(), fmt.Errorf("%s.get 的 key 必须是非空字符串", ops.label)
			}
			body, err := getter(r.currentContext(), key)
			if err != nil {
				return engine.Undefined(), err
			}
			var v any
			if err := json.Unmarshal([]byte(body), &v); err != nil {
				return engine.Undefined(), fmt.Errorf("%s.get 的返回值不是 JSON: %w", ops.label, err)
			}
			return raw.FromGo(v)
		}); err != nil {
			return fmt.Errorf("jsrt: 注入 %s.get 失败: %w", ops.label, err)
		}
	}
	if ops.set != nil {
		setter := ops.set
		if err := add("set", 2, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			if len(args) < 2 {
				return engine.Undefined(), fmt.Errorf("%s.set(key, value) 需要两个参数", ops.label)
			}
			key, err := toString(raw, args[0])
			if err != nil || key == "" {
				return engine.Undefined(), fmt.Errorf("%s.set 的 key 必须是非空字符串", ops.label)
			}
			value, err := raw.ToGo(args[1])
			if err != nil {
				return engine.Undefined(), fmt.Errorf("%s.set 的 value 无法转换: %w", ops.label, err)
			}
			body, err := json.Marshal(value)
			if err != nil {
				return engine.Undefined(), fmt.Errorf("%s.set 的 value 无法编码: %w", ops.label, err)
			}
			if err := setter(r.currentContext(), key, string(body)); err != nil {
				return engine.Undefined(), err
			}
			return engine.Undefined(), nil
		}); err != nil {
			return fmt.Errorf("jsrt: 注入 %s.set 失败: %w", ops.label, err)
		}
	}
	if ops.del != nil {
		remover := ops.del
		if err := add("delete", 1, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			if len(args) < 1 {
				return engine.Undefined(), fmt.Errorf("%s.delete(key) 需要键", ops.label)
			}
			key, err := toString(raw, args[0])
			if err != nil || key == "" {
				return engine.Undefined(), fmt.Errorf("%s.delete 的 key 必须是非空字符串", ops.label)
			}
			if err := remover(r.currentContext(), key); err != nil {
				return engine.Undefined(), err
			}
			return engine.Undefined(), nil
		}); err != nil {
			return fmt.Errorf("jsrt: 注入 %s.delete 失败: %w", ops.label, err)
		}
	}
	if ops.list != nil {
		lister := ops.list
		if err := add("list", 1, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			prefix := ""
			if len(args) > 0 {
				if p, err := toString(raw, args[0]); err == nil {
					prefix = p
				}
			}
			body, err := lister(r.currentContext(), prefix)
			if err != nil {
				return engine.Undefined(), err
			}
			var keys []string
			if err := json.Unmarshal([]byte(body), &keys); err != nil {
				return engine.Undefined(), fmt.Errorf("%s.list 的返回值不是 JSON 数组: %w", ops.label, err)
			}
			return raw.FromGo(keys)
		}); err != nil {
			return fmt.Errorf("jsrt: 注入 %s.list 失败: %w", ops.label, err)
		}
	}
	if err := parent.AsObject().SetProp(realm, realm.KeyFromGoString(name), engine.ObjectValue(obj)); err != nil {
		return fmt.Errorf("jsrt: 注入 %s 失败: %w", ops.label, err)
	}
	return nil
}

func (r *Runtime) nativeTool(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.Tool == nil {
			return engine.Undefined(), fmt.Errorf("ctx.tool 未启用")
		}
		if len(args) < 2 {
			return engine.Undefined(), fmt.Errorf("ctx.tool(spec, handler) 需要两个参数")
		}
		if !engine.IsCallable(args[1]) {
			return engine.Undefined(), fmt.Errorf("ctx.tool 的第二个参数必须是函数")
		}
		spec, err := raw.ToGo(args[0])
		if err != nil {
			return engine.Undefined(), fmt.Errorf("ctx.tool 的 spec 无法转换: %w", err)
		}
		obj, ok := spec.(map[string]any)
		if !ok {
			return engine.Undefined(), fmt.Errorf("ctx.tool 的 spec 必须是对象")
		}
		name, _ := obj["name"].(string)
		summary, _ := obj["summary"].(string)
		input, _ := obj["input"].(map[string]any)
		readOnly, _ := obj["readOnly"].(bool)
		if name == "" {
			return engine.Undefined(), fmt.Errorf("ctx.tool 需要非空 name")
		}
		var timeout time.Duration
		if v, ok := obj["timeoutMs"]; ok {
			if n, ok := toInt64(v); ok && n > 0 {
				timeout = time.Duration(n) * time.Millisecond
			}
		}
		r.nextID++
		id := r.nextID
		r.handlers[id] = handlerEntry{fn: args[1], this: engine.Undefined()}
		invoke := func(ctx context.Context, a any) (any, error) {
			return r.invokeHandler(ctx, id, a)
		}
		if err := r.opts.Host.Tool(name, summary, input, readOnly, timeout, invoke); err != nil {
			delete(r.handlers, id)
			return engine.Undefined(), err
		}
		return engine.Undefined(), nil
	}
}

func toString(raw *moejs.Runtime, v engine.Value) (string, error) {
	got, err := raw.ToGo(v)
	if err != nil {
		return "", err
	}
	s, ok := got.(string)
	if !ok {
		return "", fmt.Errorf("不是字符串")
	}
	return s, nil
}

// nativeEmit 实现 ctx.emit(event, payload):桥接层负责把它排到宿主协程上派发。
func (r *Runtime) nativeEmit(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.Emit == nil {
			return engine.Undefined(), fmt.Errorf("ctx.emit 未启用")
		}
		if len(args) < 1 {
			return engine.Undefined(), fmt.Errorf("ctx.emit(event, payload) 至少需要一个参数")
		}
		rawEvent, err := raw.ToGo(args[0])
		if err != nil {
			return engine.Undefined(), fmt.Errorf("ctx.emit 的事件名无法转换: %w", err)
		}
		event, ok := rawEvent.(string)
		if !ok || event == "" {
			return engine.Undefined(), fmt.Errorf("ctx.emit 的事件名必须是非空字符串")
		}
		var payload any
		if len(args) > 1 {
			v, err := raw.ToGo(args[1])
			if err != nil {
				return engine.Undefined(), fmt.Errorf("ctx.emit 的载荷无法转换: %w", err)
			}
			payload = v
		}
		// 宿主可能同步派发事件;若同一条调用链又调回本运行时,靠 owner 记录
		// 快速失败而不是死锁;其它 goroutine 的并发调用会照常排队。
		r.enterHost()
		err = r.opts.Host.Emit(event, payload)
		r.leaveHost()
		if err != nil {
			return engine.Undefined(), err
		}
		return engine.Undefined(), nil
	}
}

// CallResult 是 Call 的返回值容器,避免与调用方共享变量。
type callResult struct {
	value any
	err   error
}

// Call 调用入口模块导出的函数。args 逐个经 JSON 编解码,跨边界不传引用。
//
// ctx 取消时会 Interrupt 正在运行的 JS;若 JS 在 interruptGrace 内仍未收尾,
// 运行时被标记为损坏,后续调用直接失败——把可能半执行的运行时继续复用更危险。
func (r *Runtime) Call(ctx context.Context, export string, args ...any) (any, error) {
	return r.call(ctx, export, false, args...)
}

// CallWithHost 在参数最前面插入 ctx 对象。
// 插件入口约定写成 apply(ctx, config)。
func (r *Runtime) CallWithHost(ctx context.Context, export string, args ...any) (any, error) {
	return r.call(ctx, export, true, args...)
}

func (r *Runtime) call(ctx context.Context, export string, withHost bool, args ...any) (any, error) {
	payload := make([][]byte, len(args))
	for i, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			return nil, fmt.Errorf("jsrt: 参数 %d 无法序列化: %w", i, err)
		}
		payload[i] = b
	}
	if r.mode == LoopResident {
		return r.callResident(ctx, export, payload, withHost)
	}

	res := make(chan callResult, 1)
	job := func() { res <- r.callOnWorker(export, payload, withHost) }
	if err := r.enqueue(ctx, job); err != nil {
		return nil, err
	}

	select {
	case got := <-res:
		return got.value, r.cpuErrOr(got.err)
	case <-r.cpuKillCh():
		return nil, r.cpuKillErr()
	case <-ctx.Done():
		r.interrupt(ctx.Err())
		select {
		case got := <-res:
			// 拿到被中断调用的结局后清掉中断标志,保证运行时还能继续用。
			r.clearInterrupt()
			if got.err != nil {
				return nil, got.err
			}
			return got.value, fmt.Errorf("jsrt: 调用 %q 已取消: %w", export, ctx.Err())
		case <-time.After(interruptGrace):
			r.markBroken()
			return nil, fmt.Errorf("%w: 调用 %q 在 %s 内未响应取消", ErrBroken, export, interruptGrace)
		}
	}
}

// callOnWorker 只在 worker goroutine 上执行。
func (r *Runtime) callOnWorker(export string, payload [][]byte, withHost bool) callResult {
	r.mu.Lock()
	raw, hooks, broken := r.raw, r.hooks, r.broken
	r.mu.Unlock()
	switch {
	case broken:
		return callResult{err: ErrBroken}
	case raw == nil:
		return callResult{err: ErrClosed}
	}
	// 导出名只用来校验存在性:实际调用经 boot 的 __adaInvoke,才能 await 返回值。
	if _, ok := hooks[export]; !ok {
		return callResult{err: fmt.Errorf("jsrt: 模块未导出 %q", export)}
	}
	invoke, ok := hooks[invokeExport]
	if !ok {
		return callResult{err: fmt.Errorf("jsrt: 运行时引导模块缺少 %s", invokeExport)}
	}
	nameVal, err := raw.FromGo(export)
	if err != nil {
		return callResult{err: fmt.Errorf("jsrt: 导出名无法转换: %w", err)}
	}
	argsVal, err := raw.FromGo(joinPayload(payload))
	if err != nil {
		return callResult{err: fmt.Errorf("jsrt: 参数无法转换: %w", err)}
	}
	host := engine.Undefined()
	if withHost {
		host = r.host
	}
	v, err := r.runCall(func(rt *moejs.Runtime, ok, fail moejs.Value) error {
		_, callErr := rt.Call(invoke, nameVal, host, argsVal, ok, fail)
		return callErr
	})
	if err != nil {
		return callResult{err: err}
	}
	return callResult{value: v}
}

// callResident 在常驻循环上发起一次调用。
//
// 与 Scoped 的差别：任务只负责「把调用挂上去」，结果由 boot 的 onOK/onFail
// 回调结算；调用方在循环之外等待。Call 之间用 callMu 串行，保持现有
// callCtx / handlers 的单调用假设。
func (r *Runtime) callResident(ctx context.Context, export string, payload [][]byte, withHost bool) (any, error) {
	if r.reentrant() {
		return nil, ErrReentrant
	}
	r.callMu.Lock()
	defer r.callMu.Unlock()

	r.mu.Lock()
	raw, hooks, broken, resident := r.raw, r.hooks, r.broken, r.resident
	r.mu.Unlock()
	switch {
	case !resident || raw == nil:
		return nil, ErrClosed
	case broken:
		return nil, ErrBroken
	}
	if _, ok := hooks[export]; !ok {
		return nil, fmt.Errorf("jsrt: 模块未导出 %q", export)
	}
	invoke, ok := hooks[invokeExport]
	if !ok {
		return nil, fmt.Errorf("jsrt: 运行时引导模块缺少 %s", invokeExport)
	}

	defer r.cpuRegister("调用 " + export)()
	c := &loopCall{res: make(chan callResult, 1)}
	posted := r.postToLoop(func(rt *moejs.Runtime) {
		r.callCtx = ctx
		clearCtx := func() { r.callCtx = nil }
		okFn := rt.Function("__adaOK", 1, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			clearCtx()
			var v any
			if len(args) > 0 {
				got, err := rt.ToGo(args[0])
				if err != nil {
					c.settle(nil, &returnConvError{err: err})
					return engine.Undefined(), nil
				}
				v = got
			}
			c.settle(v, nil)
			return engine.Undefined(), nil
		})
		failFn := rt.Function("__adaFail", 1, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			clearCtx()
			msg := "未知错误"
			if len(args) > 0 {
				if s, err := rt.ToGo(args[0]); err == nil {
					msg = fmt.Sprint(s)
				}
			}
			c.settle(nil, fmt.Errorf("jsrt: JS 异常: %s", msg))
			return engine.Undefined(), nil
		})
		nameVal, err := rt.FromGo(export)
		if err != nil {
			clearCtx()
			c.settle(nil, fmt.Errorf("jsrt: 导出名无法转换: %w", err))
			return
		}
		argsVal, err := rt.FromGo(joinPayload(payload))
		if err != nil {
			clearCtx()
			c.settle(nil, fmt.Errorf("jsrt: 参数无法转换: %w", err))
			return
		}
		host := engine.Undefined()
		if withHost {
			host = r.host
		}
		if _, err := rt.Call(invoke, nameVal, host, argsVal, okFn, failFn); err != nil {
			clearCtx()
			c.settle(nil, err)
		}
	})
	if !posted {
		return nil, ErrClosed
	}

	select {
	case got := <-c.res:
		return got.value, r.cpuErrOr(got.err)
	case <-r.cpuKillCh():
		return nil, r.cpuKillErr()
	case <-ctx.Done():
		r.interrupt(ctx.Err())
		select {
		case <-c.res:
		case <-time.After(interruptGrace):
		}
		r.markBroken()
		return nil, fmt.Errorf("%w: 常驻调用 %q 已取消(%v)", ErrBroken, export, ctx.Err())
	}
}

// wrap 把 moejs 的错误翻译成带堆栈的宿主错误。
func (r *Runtime) wrap(raw *moejs.Runtime, err error) error {
	var interrupted *moejs.InterruptedError
	if errors.As(err, &interrupted) {
		return fmt.Errorf("jsrt: JS 执行被中断: %w", err)
	}
	var exc *moejs.Exception
	if errors.As(err, &exc) {
		return fmt.Errorf("jsrt: JS 异常: %s", r.mapStack(raw.StackTrace(exc)))
	}
	return fmt.Errorf("jsrt: JS 调用失败: %w", err)
}

var stackFrameRe = regexp.MustCompile(`([A-Za-z0-9_./\\-]+\.(?:[cm]?[jt]sx?)):(\d+):(\d+)`)

// mapStack 用 Artifact.SourceMap 把生成代码的行列映射回源文件。
// 解析失败或找不到映射时保留原栈，不影响错误本身。
func (r *Runtime) mapStack(stack string) string {
	if r.art == nil || len(r.art.SourceMap) == 0 {
		return stack
	}
	cache := make(map[string]*compile.SourceMap)
	return stackFrameRe.ReplaceAllStringFunc(stack, func(frame string) string {
		parts := stackFrameRe.FindStringSubmatch(frame)
		if len(parts) != 4 {
			return frame
		}
		file, lineText, colText := parts[1], parts[2], parts[3]
		data, ok := r.art.SourceMap[file]
		if !ok {
			return frame
		}
		sm := cache[file]
		if sm == nil {
			parsed, err := compile.ParseSourceMap([]byte(data))
			if err != nil {
				return frame
			}
			cache[file] = parsed
			sm = parsed
		}
		line, err := strconv.Atoi(lineText)
		if err != nil {
			return frame
		}
		col, err := strconv.Atoi(colText)
		if err != nil {
			return frame
		}
		source, origLine, origCol, ok := sm.Lookup(line, col)
		if !ok {
			return frame
		}
		return source + ":" + strconv.Itoa(origLine) + ":" + strconv.Itoa(origCol)
	})
}

func (r *Runtime) interrupt(reason error) {
	r.mu.Lock()
	loop, raw := r.loop, r.raw
	r.mu.Unlock()
	// 有循环时用 Loop.Interrupt:只有它能唤醒正在睡眠等定时器/任务的循环,
	// 否则一次「取消」要等到下一个 timer 到期才生效。
	if loop != nil {
		loop.Interrupt(reason)
		return
	}
	if raw != nil {
		raw.Interrupt(reason)
	}
}

func (r *Runtime) clearInterrupt() {
	r.mu.Lock()
	raw := r.raw
	r.mu.Unlock()
	if raw != nil {
		raw.ClearInterrupt()
	}
}

// nativeOn 实现 ctx.on(event, handler):把 JS 函数登记进 handlers,
// 并把「如何调用它」交给桥接层。登记发生在 worker 上,所以 handlers 无需加锁。
func (r *Runtime) nativeOn(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.On == nil {
			return engine.Undefined(), fmt.Errorf("ctx.on 未启用")
		}
		if len(args) < 2 {
			return engine.Undefined(), fmt.Errorf("ctx.on(event, handler) 需要两个参数")
		}
		rawEvent, err := raw.ToGo(args[0])
		if err != nil {
			return engine.Undefined(), fmt.Errorf("ctx.on 的事件名无法转换: %w", err)
		}
		event, ok := rawEvent.(string)
		if !ok || event == "" {
			return engine.Undefined(), fmt.Errorf("ctx.on 的事件名必须是非空字符串")
		}
		if !engine.IsCallable(args[1]) {
			return engine.Undefined(), fmt.Errorf("ctx.on 的第二个参数必须是函数")
		}
		// 第三个参数是选项:{ background?: boolean, timeoutMs?: number }。
		// 后台监听交给宿主调度:内核给单个监听器的上限(默认 200ms)装不下
		// 一次模型调用/大文件扫描,不能在 worker 上直接 await。
		background := false
		var timeout time.Duration
		if len(args) >= 3 && args[2].Type() != engine.TypeUndefined && args[2].Type() != engine.TypeNull {
			opts, err := raw.ToGo(args[2])
			if err != nil {
				return engine.Undefined(), fmt.Errorf("ctx.on 的选项无法转换: %w", err)
			}
			obj, ok := opts.(map[string]any)
			if !ok {
				return engine.Undefined(), fmt.Errorf("ctx.on 的选项必须是对象")
			}
			if v, ok := obj["background"]; ok {
				b, isBool := v.(bool)
				if !isBool {
					return engine.Undefined(), fmt.Errorf("ctx.on 的 background 必须是布尔值")
				}
				background = b
			}
			if v, ok := obj["timeoutMs"]; ok {
				n, isNum := toInt64(v)
				if !isNum || n < 0 {
					return engine.Undefined(), fmt.Errorf("ctx.on 的 timeoutMs 必须是非负数字")
				}
				timeout = time.Duration(n) * time.Millisecond
			}
		}
		if background && r.opts.Host.OnBackground == nil {
			return engine.Undefined(), fmt.Errorf("ctx.on 不支持 background: 宿主没有后台调度能力")
		}
		r.nextID++
		id := r.nextID
		r.handlers[id] = handlerEntry{fn: args[1], this: engine.Undefined()}
		invoke := func(ctx context.Context, payload any) (any, error) {
			return r.invokeHandler(ctx, id, payload)
		}
		var onErr error
		if background {
			onErr = r.opts.Host.OnBackground(event, invoke, timeout)
		} else {
			onErr = r.opts.Host.On(event, invoke)
		}
		if onErr != nil {
			delete(r.handlers, id)
			return engine.Undefined(), onErr
		}
		return engine.Undefined(), nil
	}
}

// nativeEffect 实现 ctx.effect(label, cleanup):登记清理函数,卸载时按逆序调用。
func (r *Runtime) nativeEffect(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.Effect == nil {
			return engine.Undefined(), fmt.Errorf("ctx.effect 未启用")
		}
		if len(args) < 2 {
			return engine.Undefined(), fmt.Errorf("ctx.effect(label, cleanup) 需要两个参数")
		}
		rawLabel, err := raw.ToGo(args[0])
		if err != nil {
			return engine.Undefined(), fmt.Errorf("ctx.effect 的标签无法转换: %w", err)
		}
		label, ok := rawLabel.(string)
		if !ok || label == "" {
			return engine.Undefined(), fmt.Errorf("ctx.effect 的标签必须是非空字符串")
		}
		if !engine.IsCallable(args[1]) {
			return engine.Undefined(), fmt.Errorf("ctx.effect 的第二个参数必须是函数")
		}
		r.nextID++
		id := r.nextID
		r.handlers[id] = handlerEntry{fn: args[1], this: engine.Undefined()}
		if err := r.opts.Host.Effect(label, func(ctx context.Context) error {
			_, err := r.invokeCallback(ctx, id, nil)
			return err
		}); err != nil {
			delete(r.handlers, id)
			return engine.Undefined(), err
		}
		return engine.Undefined(), nil
	}
}

// invokeHandler 调用一个 ctx.on 注册的 JS 函数;可从任意 goroutine 调用。
func (r *Runtime) invokeHandler(ctx context.Context, id uint64, payload any) (any, error) {
	if r.reentrant() {
		return nil, ErrReentrant
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("jsrt: 事件载荷无法序列化: %w", err)
	}
	return r.invokeCallback(ctx, id, [][]byte{b})
}

// invokeCallback 在 worker 上调用一个已登记的函数;payload 为逐个 JSON 编码的参数。
//
// 两种模式分开走:Scoped 用 worker 队列(一次调用一次循环),Resident 必须投递到
// **已经在跑的那条循环**上——此时 worker goroutine 是空闲的,而 raw 归循环所有,
// 从 worker 上碰它会同时踩「非所有者 goroutine」和「loop 已在运行」两个错误。
func (r *Runtime) invokeCallback(ctx context.Context, id uint64, payload [][]byte) (any, error) {
	if r.reentrant() {
		return nil, ErrReentrant
	}
	if r.mode == LoopResident {
		return r.runOnResident(ctx, r.callbackBuild(id, payload))
	}
	res := make(chan callResult, 1)
	if err := r.enqueue(ctx, func() { res <- r.invokeOnWorker(id, payload) }); err != nil {
		return nil, err
	}
	select {
	case got := <-res:
		return got.value, r.cpuErrOr(got.err)
	case <-r.cpuKillCh():
		return nil, r.cpuKillErr()
	case <-ctx.Done():
		r.interrupt(ctx.Err())
		select {
		case <-res:
			r.clearInterrupt()
			return nil, ctx.Err()
		case <-time.After(interruptGrace):
			r.markBroken()
			return nil, fmt.Errorf("%w: 回调 %d 在 %s 内未响应取消", ErrBroken, id, interruptGrace)
		}
	}
}

// callbackBuild 把「调用一个已登记函数」包成 runCall / runOnResident 需要的形状。
func (r *Runtime) callbackBuild(id uint64, payload [][]byte) func(rt *moejs.Runtime, ok, fail moejs.Value) error {
	return func(rt *moejs.Runtime, ok, fail moejs.Value) error {
		entry, found := r.handlers[id]
		if !found {
			return fmt.Errorf("jsrt: 回调 %d 不存在", id)
		}
		invokeFn, found := r.hooks[invokeFnExport]
		if !found {
			return fmt.Errorf("jsrt: 运行时引导模块缺少 %s", invokeFnExport)
		}
		argsVal, err := rt.FromGo(joinPayload(payload))
		if err != nil {
			return fmt.Errorf("jsrt: 回调参数无法转换: %w", err)
		}
		_, err = rt.Call(invokeFn, entry.fn, engine.Undefined(), argsVal, ok, fail)
		return err
	}
}

func (r *Runtime) invokeOnWorker(id uint64, payload [][]byte) callResult {
	r.mu.Lock()
	raw, hooks, broken := r.raw, r.hooks, r.broken
	r.mu.Unlock()
	switch {
	case broken:
		return callResult{err: ErrBroken}
	case raw == nil:
		return callResult{err: ErrClosed}
	}
	entry, ok := r.handlers[id]
	if !ok {
		return callResult{err: fmt.Errorf("jsrt: 回调 %d 不存在", id)}
	}
	invokeFn, ok := hooks[invokeFnExport]
	if !ok {
		return callResult{err: fmt.Errorf("jsrt: 运行时引导模块缺少 %s", invokeFnExport)}
	}
	argsVal, err := raw.FromGo(joinPayload(payload))
	if err != nil {
		return callResult{err: fmt.Errorf("jsrt: 回调参数无法转换: %w", err)}
	}
	// Scoped 下只有这条路径;Resident 在 invokeCallback 里已经改走 runOnResident。
	v, err := r.runCall(func(rt *moejs.Runtime, ok, fail moejs.Value) error {
		_, callErr := rt.Call(invokeFn, entry.fn, engine.Undefined(), argsVal, ok, fail)
		return callErr
	})
	if err != nil {
		// 回调的返回值对宿主没有意义(emit / 清理语义),转换失败不应让调用失败。
		var conv *returnConvError
		if errors.As(err, &conv) {
			return callResult{value: nil}
		}
		return callResult{err: err}
	}
	return callResult{value: v}
}

// describeService 把 JS 侧给 ctx.provide 的值转成 Go 侧可用的 Service。
//
// 只认对象自身的属性:函数成为方法,其余按 JSON 成为数据。
// 深层嵌套里的函数不会变成方法——「跨边界不传递函数」是 C3 的硬约束。
func (r *Runtime) describeService(raw *moejs.Runtime, name string, v moejs.Value) (*Service, error) {
	svc := &Service{rt: r, name: name, ids: map[string]uint64{}}
	if !v.IsObject() {
		data, err := raw.ToGo(v)
		if err != nil {
			return nil, fmt.Errorf("jsrt: 服务 %q 的值无法转换: %w", name, err)
		}
		svc.value = data
		return svc, nil
	}
	realm := raw.Realm()
	obj := v.AsObject()
	svc.data = map[string]any{}
	for _, key := range obj.OwnPropertyKeys() {
		if key.IsSymbol() || key.IsPrivate() {
			continue
		}
		keyName := key.GoString()
		val, err := obj.GetProp(realm, key)
		if err != nil {
			return nil, fmt.Errorf("jsrt: 服务 %q 的属性 %q 读取失败: %w", name, keyName, err)
		}
		if engine.IsCallable(val) {
			r.nextID++
			id := r.nextID
			// this 绑定到服务对象本身:方法里的 this.x 才能读到兄弟成员。
			r.handlers[id] = handlerEntry{fn: val, this: v}
			svc.ids[keyName] = id
			svc.methods = append(svc.methods, keyName)
			continue
		}
		data, err := raw.ToGo(val)
		if err != nil {
			return nil, fmt.Errorf("jsrt: 服务 %q 的属性 %q 无法转换(深层函数不能跨边界): %w", name, keyName, err)
		}
		svc.data[keyName] = data
	}
	sort.Strings(svc.methods)
	return svc, nil
}

// invokeMethod 调用 JS 服务方法;可从任意 goroutine 调用。
//
// 与 invokeCallback 同理:Resident 下必须投递到常驻循环,不能走 worker 队列。
func (r *Runtime) invokeMethod(ctx context.Context, id uint64, payload [][]byte) (any, error) {
	if r.reentrant() {
		return nil, ErrReentrant
	}
	if r.mode == LoopResident {
		return r.runOnResident(ctx, r.methodBuild(id, payload))
	}
	res := make(chan callResult, 1)
	if err := r.enqueue(ctx, func() { res <- r.invokeMethodOnWorker(id, payload) }); err != nil {
		return nil, err
	}
	select {
	case got := <-res:
		return got.value, r.cpuErrOr(got.err)
	case <-r.cpuKillCh():
		return nil, r.cpuKillErr()
	case <-ctx.Done():
		r.interrupt(ctx.Err())
		select {
		case <-res:
			r.clearInterrupt()
			return nil, ctx.Err()
		case <-time.After(interruptGrace):
			r.markBroken()
			return nil, fmt.Errorf("%w: 方法调用 %d 在 %s 内未响应取消", ErrBroken, id, interruptGrace)
		}
	}
}

// methodBuild 把「调用一个服务方法」包成 runCall / runOnResident 需要的形状。
func (r *Runtime) methodBuild(id uint64, payload [][]byte) func(rt *moejs.Runtime, ok, fail moejs.Value) error {
	return func(rt *moejs.Runtime, ok, fail moejs.Value) error {
		entry, found := r.handlers[id]
		if !found {
			return fmt.Errorf("jsrt: 服务方法 %d 不存在", id)
		}
		invokeFn, found := r.hooks[invokeFnExport]
		if !found {
			return fmt.Errorf("jsrt: 运行时引导模块缺少 %s", invokeFnExport)
		}
		argsVal, err := rt.FromGo(joinPayload(payload))
		if err != nil {
			return fmt.Errorf("jsrt: 方法参数无法转换: %w", err)
		}
		// this 绑定到服务对象本身:方法里的 this.x 才能读到兄弟成员。
		_, err = rt.Call(invokeFn, entry.fn, entry.this, argsVal, ok, fail)
		return err
	}
}

// invokeMethodOnWorker 是被 enqueue 到 worker 上的同步版;只在 Scoped 下使用
// (Resident 走 runOnResident,不会到这里)。
func (r *Runtime) invokeMethodOnWorker(id uint64, payload [][]byte) callResult {
	r.mu.Lock()
	raw, hooks, broken := r.raw, r.hooks, r.broken
	r.mu.Unlock()
	switch {
	case broken:
		return callResult{err: ErrBroken}
	case raw == nil:
		return callResult{err: ErrClosed}
	}
	entry, ok := r.handlers[id]
	if !ok {
		return callResult{err: fmt.Errorf("jsrt: 服务方法 %d 不存在", id)}
	}
	invokeFn, ok := hooks[invokeFnExport]
	if !ok {
		return callResult{err: fmt.Errorf("jsrt: 运行时引导模块缺少 %s", invokeFnExport)}
	}
	argsVal, err := raw.FromGo(joinPayload(payload))
	if err != nil {
		return callResult{err: fmt.Errorf("jsrt: 方法参数无法转换: %w", err)}
	}
	// this 绑定到服务对象本身:方法里的 this.x 才能读到兄弟成员。
	v, err := r.runCall(func(rt *moejs.Runtime, ok, fail moejs.Value) error {
		_, callErr := rt.Call(invokeFn, entry.fn, entry.this, argsVal, ok, fail)
		return callErr
	})
	if err != nil {
		return callResult{err: err}
	}
	return callResult{value: v}
}

// nativeWaterfall 实现 ctx.waterfall(event, handler, priorityOrOptions):登记为宿主 waterfall 监听器。
func (r *Runtime) nativeWaterfall(raw *moejs.Runtime) moejs.NativeFunc {
	return func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if r.opts.Host.Waterfall == nil && r.opts.Host.WaterfallWithOptions == nil {
			return engine.Undefined(), fmt.Errorf("ctx.waterfall 未启用")
		}
		if len(args) < 2 {
			return engine.Undefined(), fmt.Errorf("ctx.waterfall(event, handler) 需要两个参数")
		}
		rawEvent, err := raw.ToGo(args[0])
		if err != nil {
			return engine.Undefined(), fmt.Errorf("ctx.waterfall 的事件名无法转换: %w", err)
		}
		event, ok := rawEvent.(string)
		if !ok || event == "" {
			return engine.Undefined(), fmt.Errorf("ctx.waterfall 的事件名必须是非空字符串")
		}
		if !engine.IsCallable(args[1]) {
			return engine.Undefined(), fmt.Errorf("ctx.waterfall 的第二个参数必须是函数")
		}
		priority := 0
		timeout := time.Duration(0)
		mode := ""
		hasThird := len(args) >= 3 && !args[2].IsUndefined() && !args[2].IsNull()
		if hasThird {
			rawThird, err := raw.ToGo(args[2])
			if err != nil {
				return engine.Undefined(), fmt.Errorf("ctx.waterfall 的第三个参数无法转换: %w", err)
			}
			switch v := rawThird.(type) {
			case int:
				priority = v
			case int64:
				priority = int(v)
			case float64:
				if v != float64(int(v)) {
					return engine.Undefined(), fmt.Errorf("ctx.waterfall 的优先级必须是整数")
				}
				priority = int(v)
			case map[string]any:
				if p, ok := v["priority"]; ok && p != nil {
					f, ok := numberToFloat(p)
					if !ok || f != float64(int(f)) {
						return engine.Undefined(), fmt.Errorf("ctx.waterfall 的 priority 必须是整数")
					}
					priority = int(f)
				}
				if t, ok := v["timeoutMs"]; ok && t != nil {
					f, ok := numberToFloat(t)
					if !ok || f != float64(int64(f)) || f < 0 {
						return engine.Undefined(), fmt.Errorf("ctx.waterfall 的 timeoutMs 必须是非负整数")
					}
					timeout = time.Duration(int64(f)) * time.Millisecond
				}
				if m, ok := v["mode"]; ok && m != nil {
					s, ok := m.(string)
					if !ok || (s != "" && s != "mandatory" && s != "best-effort") {
						return engine.Undefined(), fmt.Errorf("ctx.waterfall 的 mode 只能是 mandatory 或 best-effort")
					}
					mode = s
				}
			default:
				return engine.Undefined(), fmt.Errorf("ctx.waterfall 的优先级必须是整数")
			}
		}
		r.nextID++
		id := r.nextID
		r.handlers[id] = handlerEntry{fn: args[1], this: engine.Undefined()}
		invoke := func(ctx context.Context, input any, next func(any) (any, error)) (any, error) {
			return r.invokeWaterfall(ctx, id, input, next)
		}
		register := func() error {
			if r.opts.Host.WaterfallWithOptions != nil {
				return r.opts.Host.WaterfallWithOptions(event, WaterfallOptions{
					Priority: priority, Timeout: timeout, Mode: mode,
				}, invoke)
			}
			// 旧宿主没有选项入口:只能表达优先级,带 timeout/mode 的选项必须报错,
			// 不能静默丢弃(调用方会以为超时/模式已生效)。
			if timeout != 0 || mode != "" {
				return fmt.Errorf("当前宿主不支持 ctx.waterfall 的 timeoutMs/mode 选项")
			}
			if hasThird && r.opts.Host.WaterfallPriority != nil {
				return r.opts.Host.WaterfallPriority(event, priority, invoke)
			}
			return r.opts.Host.Waterfall(event, invoke)
		}
		if err := register(); err != nil {
			delete(r.handlers, id)
			return engine.Undefined(), err
		}
		return engine.Undefined(), nil
	}
}

// wfValue 是 waterfall 处理器与宿主之间的一次往返结果。
type wfValue struct {
	value any
	err   error
}

// invokeWaterfall 在 worker 上执行 JS 中间件;JS 调 next 时在这里回落到宿主。
//
// 环的规避:同一运行时不允许嵌套(ErrReentrant)。跨运行时的链是安全的——
// 每个运行时有自己的 worker,宿主负责把 next 调用串起来。
func (r *Runtime) invokeWaterfall(ctx context.Context, id uint64, input any, next func(any) (any, error)) (any, error) {
	gid := goroutineID()
	r.mu.Lock()
	if r.wfOwners[gid] > 0 || r.hostOwners[gid] > 0 {
		r.mu.Unlock()
		return nil, ErrReentrant
	}
	if r.wfOwners == nil {
		r.wfOwners = make(map[uint64]int)
	}
	r.wfOwners[gid]++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		if n := r.wfOwners[gid]; n > 1 {
			r.wfOwners[gid] = n - 1
		} else {
			delete(r.wfOwners, gid)
		}
		r.mu.Unlock()
	}()

	b, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("jsrt: waterfall 输入无法序列化: %w", err)
	}
	res := make(chan callResult, 1)
	nextReq := make(chan wfValue, 1)
	nextResp := make(chan wfValue, 1)
	if err := r.enqueue(ctx, func() { res <- r.invokeWaterfallOnWorker(id, b, nextReq, nextResp) }); err != nil {
		return nil, err
	}
	for {
		select {
		case got := <-res:
			if got.err != nil {
				return got.value, got.err
			}
			// JS 只能返回 JSON;还原成输入类型后,宿主的 `v.(*T)` 才能看到改写。
			return coerceWaterfall(input, got.value), nil
		case <-r.cpuKillCh():
			// 与 ctx 取消同理:worker 可能阻塞在 next 上等结果,
			// 不放它出来就会泄漏协程;中断已由看门狗发出。
			select {
			case nextResp <- wfValue{err: r.cpuKillErr()}:
			default:
			}
			return nil, r.cpuKillErr()
		case req := <-nextReq:
			// 在监听器所在的 goroutine 上继续下游,与宿主 waterfall 语义一致。
			// 下游如果是 Go 处理器,它期望的是类型化输入,因此 next 参数也先还原。
			v, nextErr := next(coerceWaterfall(input, req.value))
			nextResp <- wfValue{value: v, err: nextErr}
		case <-ctx.Done():
			r.interrupt(ctx.Err())
			// 若 worker 正阻塞在 next 上,用一条错误结果把它放出来,避免 goroutine 泄漏。
			select {
			case nextResp <- wfValue{err: ctx.Err()}:
			default:
			}
			select {
			case <-res:
				r.clearInterrupt()
				return nil, ctx.Err()
			case <-time.After(interruptGrace):
				r.markBroken()
				return nil, fmt.Errorf("%w: waterfall 处理器 %d 在 %s 内未响应取消", ErrBroken, id, interruptGrace)
			}
		}
	}
}

func (r *Runtime) invokeWaterfallOnWorker(id uint64, payload []byte, nextReq, nextResp chan wfValue) callResult {
	r.mu.Lock()
	raw, broken := r.raw, r.broken
	r.mu.Unlock()
	switch {
	case broken:
		return callResult{err: ErrBroken}
	case raw == nil:
		return callResult{err: ErrClosed}
	}
	entry, ok := r.handlers[id]
	if !ok {
		return callResult{err: fmt.Errorf("jsrt: waterfall 处理器 %d 不存在", id)}
	}
	input, err := raw.ParseJSON(payload)
	if err != nil {
		return callResult{err: fmt.Errorf("jsrt: waterfall 输入不是合法 JSON: %w", err)}
	}
	var called bool
	nextFn := raw.Function("next", 1, func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		if called {
			return engine.Undefined(), fmt.Errorf("waterfall 处理器重复调用 next")
		}
		called = true
		var v any
		if len(args) > 0 {
			converted, convErr := raw.ToGo(args[0])
			if convErr != nil {
				return engine.Undefined(), fmt.Errorf("next 的参数无法转换: %w", convErr)
			}
			v = converted
		}
		nextReq <- wfValue{value: v}
		got := <-nextResp
		if got.err != nil {
			return engine.Undefined(), got.err
		}
		out, fromErr := raw.FromGo(got.value)
		if fromErr != nil {
			return engine.Undefined(), fmt.Errorf("next 的结果无法转换: %w", fromErr)
		}
		return out, nil
	})
	// waterfall 中间件必须是同步的:它要在返回前给出值,next 链才能续下去。
	// 因此这里只把调用放进循环(让定时器与微任务可用),不 await 返回值。
	var out moejs.Value
	var callErr error
	if err := r.runOnLoop(func(rt *moejs.Runtime) error {
		out, callErr = rt.CallFunction(entry.fn, entry.this, input, nextFn)
		return nil
	}); err != nil {
		return callResult{err: err}
	}
	if callErr != nil {
		return callResult{err: r.wrap(raw, callErr)}
	}
	v, convErr := raw.ToGo(out)
	if convErr != nil {
		return callResult{value: nil}
	}
	return callResult{value: v}
}

// Exports 返回入口模块的导出名(排序),用于诊断与装配报告。
func (r *Runtime) Exports() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.hooks))
	for name := range r.hooks {
		// 引导模块自己的两个入口(await/回调)不是插件的表面,诊断里不该出现。
		if strings.HasPrefix(name, internalPrefix) {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// rejectionError 把 Promise 拒绝原因转成可读错误（优先 Error.message）。
func (r *Runtime) rejectionError(reason moejs.Value) error {
	if reason.IsObject() {
		r.mu.Lock()
		raw := r.raw
		r.mu.Unlock()
		if raw != nil {
			realm := raw.Realm()
			if msg, err := reason.AsObject().GetProp(realm, realm.KeyFromGoString("message")); err == nil {
				if s := msg.String(); s != "" {
					return fmt.Errorf("jsrt: 未处理的 Promise 拒绝: %s", s)
				}
			}
		}
	}
	return fmt.Errorf("jsrt: 未处理的 Promise 拒绝: %s", reason.String())
}

// releaseLoopHold 释放常驻循环的持续 hold；可重复调用。
func (r *Runtime) releaseLoopHold() {
	r.mu.Lock()
	hold := r.loopHold
	r.loopHold = nil
	r.mu.Unlock()
	if hold != nil {
		hold(nil)
	}
}

// Close 停止运行时。可重复调用。
func (r *Runtime) Close(ctx context.Context) error {
	// 先停看门狗:关闭路径自己会中断 JS,不该再被 CPU 超限抢先报成另一种死法。
	r.cpu.stop()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	r.finish()
	api := r.nodeAPI
	r.nodeAPI = nil
	r.mu.Unlock()

	r.closeListeners()
	r.closeZlibStreams()
	r.closeConns()
	if api != nil {
		_ = api.Close()
	}
	// fetch 在途请求与连接池都要在循环停掉之前收:webapi 的 Close 会取消请求上下文,
	// 让它们的 promise 在循环还能跑的时候结算成 TypeError。
	r.closeWebAPI()
	r.closeAllFDs()
	r.closeNodeRoot()
	r.releaseLoopHold()
	// 先收事件循环:它的 Terminate 会中断正在跑的 JS、丢弃未到期的定时器与
	// 未结算的 promise,并等循环收尾。之后再停 worker。
	r.terminateLoop()
	r.interrupt(ErrClosed)
	r.stop()
	select {
	case <-r.stopped:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("jsrt: 关闭超时: %w", ctx.Err())
	}
}

// shutdown 是 New 失败路径的清理:停 worker 但不要求优雅(还没有可用的 Runtime)。
func (r *Runtime) shutdown() {
	r.cpu.stop()
	r.mu.Lock()
	r.closed = true
	r.finish()
	api := r.nodeAPI
	r.nodeAPI = nil
	r.mu.Unlock()
	r.closeListeners()
	r.closeZlibStreams()
	r.closeConns()
	if api != nil {
		_ = api.Close()
	}
	r.closeWebAPI()
	r.closeAllFDs()
	r.closeNodeRoot()
	r.releaseLoopHold()
	r.terminateLoop()
	r.stop()
	<-r.stopped
}

func (r *Runtime) stop() { r.quitOne.Do(func() { close(r.quit) }) }
