// Package bridge 把编译产物接成 kernel 插件:M2 的第一段桥。
//
// 核心约束:JS 跑在自己的 goroutine 上,而内核的生命周期操作是**单写者**
// (M1 §1 的并发假设)。因此 JS 侧不能直接调用 Provide/Emit/Plugin——
// 那会同时触碰服务表、事件总线与 fiber 表。这里的做法是:
//
//	JS ctx.provide / ctx.emit ──暂存──▶ stager ──apply 返回后──▶ 内核协程提交
//
// 暂存是按调用顺序的确定性队列;提交发生在 apply 返回之后、仍在调用 Apply 的
// 那个内核协程上,所以不引入跨协程写。
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/ask"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	seamfs "github.com/issueye/ada_go_v2/plugins/seam/fs"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	seamsecrets "github.com/issueye/ada_go_v2/plugins/seam/secrets"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/shell"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
	seamworkspace "github.com/issueye/ada_go_v2/plugins/seam/workspace"
	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/nodehost"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// applyTimeout 是装配预算。除编译 + 加载 + 一次 apply 外,工具类插件(MCP 等)
// 可能在 apply 里做外部握手(默认 startupTimeoutMs 20s,多个 server 串行);
// 60s 兜底防止永久挂起,具体调用超时仍由插件自己的 startup/call 超时约束。
const applyTimeout = 60 * time.Second

// 运行时损坏后的自动重载策略:单次只跑一个重载;同一分钟最多 3 次,
// 超过后只记录不再重试(等下一次显式 Reload),避免坏插件把内核拖进热循环。
const (
	maxAutoReloadsPerMinute = 3
	autoReloadWindow        = time.Minute
	autoReloadDelay         = 200 * time.Millisecond
)

// Options 描述一个 JS 插件。
type Options struct {
	Name     string
	Artifact *compile.Artifact
	// Logf 接收宿主判定的日志(JS 侧的 ctx.log);nil 表示丢弃。
	Logf func(format string, args ...any)
	// Inject 是清单声明的依赖;TS 插件可注入 tools/shell 以使用脚本工具能力。
	Inject kernel.Inject
	// ConfigSchema 来自插件目录的 config.schema.json;nil 表示不校验配置。
	// kernel 在挂载时先 s.Apply(默认值+校验),JS 的 apply 拿到的是补全后的配置。
	ConfigSchema *schema.Schema
	// HostAllow 来自清单的 host 字段:允许的宿主命名空间白名单。
	// nil 表示未声明(全部开放,兼容旧插件);显式给出(含空)则只开放列出的命名空间。
	HostAllow []string
	// Pool 是 worker 槽位数(来自清单 runtime.pool):0/1 为单 Runtime(默认)。
	// >1 仅允许清单声明 stateless:true 的 TS 插件:每个 slot 是独立 jsrt.Runtime,
	// 工具调用与 waterfall 按轮询派到各 slot;事件监听、服务方法仍只用 slot 0。
	Pool int
	// CPUBudget 是单次调用(apply/工具/监听器/waterfall)的 CPU 忙碌预算:
	// 零值取默认 30s,负值表示不限。它是宿主策略,不进插件清单——
	// 插件不能自己声明放宽(与内存限额同理)。等待不计入,超限运行时
	// 作废并经 OnBroken 自动重载,错误为 jsrt.ErrCPUBudgetExceeded。
	CPUBudget time.Duration
}

// DefaultCPUBudget 是 TS 插件单次调用的默认 CPU 忙碌预算。
// 与后台监听的默认墙钟预算(30s)同量级:等待型工作不受影响,
// 纯计算死循环在 30s 内被截断而不是永久占住 worker。
const DefaultCPUBudget = 30 * time.Second

// cpuBudget 返回生效的 CPU 预算:零值取默认,负值翻译成 jsrt 的不限(零值)。
func (o Options) cpuBudget() time.Duration {
	switch {
	case o.CPUBudget < 0:
		return 0
	case o.CPUBudget == 0:
		return DefaultCPUBudget
	default:
		return o.CPUBudget
	}
}

type provideReq struct {
	name  string
	value *jsrt.Service
}

type emitReq struct {
	event   string
	payload any
}

type toolReq struct {
	def tools.ToolDef
}

type onReq struct {
	event  string
	invoke func(ctx context.Context, payload any) (any, error)
}

type effectReq struct {
	label   string
	dispose func(ctx context.Context) error
}

type wfReq struct {
	event    string
	priority int
	timeout  time.Duration
	// bestEffort=true 时,worker 正忙可以跳过本次调用(提示词增强类改写);
	// 缺省 false=mandatory:策略/门禁类监听器绝不静默放行下游。
	bestEffort bool
	invoke     wfInvoke
}

// wfInvoke 在一个 Runtime 上执行已登记的 JS waterfall 处理器。
type wfInvoke func(ctx context.Context, input any, next func(any) (any, error)) (any, error)

// spreadWaterfall 把同一处理器按轮询分给各槽位的 Runtime。池化插件必须无状态,
// 每次调用只依赖输入与配置,因此由哪个槽位执行不影响语义。
func spreadWaterfall(peers []wfInvoke) wfInvoke {
	var rr atomic.Uint64
	return func(ctx context.Context, input any, next func(any) (any, error)) (any, error) {
		return peers[int(rr.Add(1)-1)%len(peers)](ctx, input, next)
	}
}

// stager 收集 JS 侧 ctx.provide / ctx.emit 的请求,等回到内核协程再提交。
//
// 为什么必须暂存而不是「加锁直接写」:加锁只能消除数据竞争,消除不了语义竞争——
// 内核的 recompute 依赖「单协程推进」,第二个协程插进来会造成半新半旧的依赖图。
type stager struct {
	mu          sync.Mutex
	closed      bool
	ons         []onReq
	backgrounds []bgReq
	promptSecs  []promptReq
	tools       []toolReq
	waterfalls  []wfReq
	effects     []effectReq
	provides    []provideReq
	emits       []emitReq
}

// bgReq 是 ctx.on(..., {background:true}) 的暂存项。
type bgReq struct {
	event   string
	timeout time.Duration
	invoke  func(ctx context.Context, payload any) (any, error)
}

func (s *stager) on(event string, invoke func(ctx context.Context, payload any) (any, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("ctx.on 只能在 apply 期间调用")
	}
	s.ons = append(s.ons, onReq{event: event, invoke: invoke})
	return nil
}

// onBackground 暂存后台监听;真正注册在内核协程上,执行交给 taskRunner。
// promptReq 是 ctx.prompt.section(标题/正文/顺序/可选 key)的暂存项:注册必须回到内核协程。
type promptReq struct {
	title string
	body  string
	order int
	// key 是可选的 section 显式键。缺省时使用 "<插件 id>/<title>"。
	// 需要沿用既有契约键的插件(例如 system-prompt 的 identity/rules/tools)才传。
	key string
}

// promptSection 暂存一条系统提示 section。
func (s *stager) promptSection(_ context.Context, title, body, key string, order int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("prompt.section 只能在 apply 期间调用")
	}
	s.promptSecs = append(s.promptSecs, promptReq{title: title, body: body, order: order, key: key})
	return nil
}

func (s *stager) onBackground(event string, invoke func(ctx context.Context, payload any) (any, error), timeout time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("ctx.on 只能在 apply 期间调用")
	}
	s.backgrounds = append(s.backgrounds, bgReq{event: event, invoke: invoke, timeout: timeout})
	return nil
}

func (s *stager) waterfall(event string, invoke func(ctx context.Context, input any, next func(any) (any, error)) (any, error)) error {
	return s.waterfallPriority(event, 0, invoke)
}

// waterfallPriority 是 ctx.waterfall(event, handler, priority) 的落点:
// 优先级数值越大越先执行,同级按注册顺序;0 与不传一致。
func (s *stager) waterfallPriority(event string, priority int, invoke func(ctx context.Context, input any, next func(any) (any, error)) (any, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("ctx.waterfall 只能在 apply 期间调用")
	}
	s.waterfalls = append(s.waterfalls, wfReq{event: event, priority: priority, invoke: invoke})
	return nil
}

// waterfallWithOptions 是 ctx.waterfall(event, handler, options) 的落点。
func (s *stager) waterfallWithOptions(event string, opts jsrt.WaterfallOptions, invoke func(ctx context.Context, input any, next func(any) (any, error)) (any, error)) error {
	if opts.Timeout < 0 {
		return fmt.Errorf("ctx.waterfall 的 timeoutMs 不能为负")
	}
	if opts.Timeout > kernel.MaxListenerTimeout {
		return fmt.Errorf("ctx.waterfall 的 timeoutMs 不能超过 %d(内核监听器上限)", kernel.MaxListenerTimeout.Milliseconds())
	}
	if opts.Mode != "" && opts.Mode != "mandatory" && opts.Mode != "best-effort" {
		return fmt.Errorf("ctx.waterfall 的 mode 只能是 mandatory 或 best-effort")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("ctx.waterfall 只能在 apply 期间调用")
	}
	s.waterfalls = append(s.waterfalls, wfReq{
		event: event, priority: opts.Priority, timeout: opts.Timeout,
		bestEffort: opts.Mode == "best-effort", invoke: invoke,
	})
	return nil
}

func (s *stager) effect(label string, dispose func(ctx context.Context) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("ctx.effect 只能在 apply 期间调用")
	}
	s.effects = append(s.effects, effectReq{label: label, dispose: dispose})
	return nil
}

func (s *stager) provide(name string, value *jsrt.Service) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("ctx.provide 只能在 apply 期间调用")
	}
	s.provides = append(s.provides, provideReq{name: name, value: value})
	return nil
}

func (s *stager) tool(def tools.ToolDef) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("ctx.tool 只能在 apply 期间调用")
	}
	s.tools = append(s.tools, toolReq{def: def})
	return nil
}

func (s *stager) emit(event string, payload any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("ctx.emit 只能在 apply 期间调用")
	}
	s.emits = append(s.emits, emitReq{event: event, payload: payload})
	return nil
}

// drain 关闭入口并取出暂存请求。之后 JS 再调用会被拒绝:
// 没有提交点的调用必须报错,而不是静默丢失。
func (s *stager) drain() ([]wfReq, []onReq, []bgReq, []promptReq, []effectReq, []provideReq, []emitReq, []toolReq) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return s.waterfalls, s.ons, s.backgrounds, s.promptSecs, s.effects, s.provides, s.emits, s.tools
}

func (s *stager) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

// pendingEffects 复制已登记的清理函数,用于装配失败时的兜底回收。
func (s *stager) pendingEffects() []effectReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]effectReq, len(s.effects))
	copy(out, s.effects)
	return out
}

// runEffects 按逆序执行 JS 登记的清理函数(与内核 effect 栈同语义:
// 后创建的资源可能依赖先创建的,必须先回收)。
func runEffects(plugin string, effects []effectReq, ctx context.Context) []error {
	var errs []error
	for i := len(effects) - 1; i >= 0; i-- {
		if err := effects[i].dispose(ctx); err != nil {
			errs = append(errs, fmt.Errorf("bridge: 插件 %s 的 effect %q 清理失败: %w", plugin, effects[i].label, err))
		}
	}
	return errs
}

// Plugin 是 kernel.Plugin 的 JS 实现。
type Plugin struct {
	opts Options

	mu   sync.Mutex
	logs []string
	// rts 是全部 worker slot 的运行时(slot 0 是主运行时)。
	rts  []*jsrt.Runtime
	kctx *kernel.Context // 运行期 emit 用;卸载时清空

	// busy 表示 JS worker 正在执行一次工具调用;llm/request 的 JS waterfall
	// 在这期间不能调用脚本(会撞监听上限),只能跳过本次改写。
	busy atomic.Int32
	// 轻量运行计数:给 ada inspect / 诊断日志看;不参与控制流。
	stats tsCounters
	// reloading 保证同一时刻只有一个自动重载;reload* 是重载频率预算。
	reloading    atomic.Bool
	reloadMu     sync.Mutex
	reloads      int
	reloadWindow time.Time
}

// tsCounters 是 bridge.Plugin 的原子计数集合(只增不减,进程内)。
type tsCounters struct {
	toolCalls          atomic.Int64
	waterfallCalls     atomic.Int64
	waterfallErrors    atomic.Int64
	waterfallTimeouts  atomic.Int64
	waterfallSkipped   atomic.Int64
	runtimeBroken      atomic.Int64
	autoReloads        atomic.Int64
	autoReloadFailures atomic.Int64
}

// TSStats 是 ada inspect 展示的 TS 运行时快照。
type TSStats struct {
	ToolCalls          int64 `json:"toolCalls"`
	WaterfallCalls     int64 `json:"waterfallCalls"`
	WaterfallErrors    int64 `json:"waterfallErrors,omitempty"`
	WaterfallTimeouts  int64 `json:"waterfallTimeouts,omitempty"`
	WaterfallSkipped   int64 `json:"waterfallSkipped,omitempty"`
	RuntimeBroken      int64 `json:"runtimeBroken,omitempty"`
	AutoReloads        int64 `json:"autoReloads,omitempty"`
	AutoReloadFailures int64 `json:"autoReloadFailures,omitempty"`
	Busy               int32 `json:"busy,omitempty"`
}

// TSStats 返回当前运行计数快照;implemented by *Plugin,供宿主诊断接口做可选断言。
func (p *Plugin) TSStats() TSStats {
	return TSStats{
		ToolCalls:          p.stats.toolCalls.Load(),
		WaterfallCalls:     p.stats.waterfallCalls.Load(),
		WaterfallErrors:    p.stats.waterfallErrors.Load(),
		WaterfallTimeouts:  p.stats.waterfallTimeouts.Load(),
		WaterfallSkipped:   p.stats.waterfallSkipped.Load(),
		RuntimeBroken:      p.stats.runtimeBroken.Load(),
		AutoReloads:        p.stats.autoReloads.Load(),
		AutoReloadFailures: p.stats.autoReloadFailures.Load(),
		Busy:               p.busy.Load(),
	}
}

// callStack 是当前工具调用的栈:嵌套调用(如果将来开放)只需补全最内层。
type callStack struct {
	mu    sync.Mutex
	items []tools.CallInfo
}

func (s *callStack) push(call tools.CallInfo) {
	s.mu.Lock()
	s.items = append(s.items, call)
	s.mu.Unlock()
}

func (s *callStack) pop() {
	s.mu.Lock()
	if n := len(s.items); n > 0 {
		s.items = s.items[:n-1]
	}
	s.mu.Unlock()
}

func (s *callStack) current() (tools.CallInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) == 0 {
		return tools.CallInfo{}, false
	}
	return s.items[len(s.items)-1], true
}

// New 构造 JS 插件。它不装配运行时——装配发生在 Apply,失败时内核会把 fiber 置为 failed。
func New(opts Options) (*Plugin, error) {
	if opts.Name == "" {
		return nil, fmt.Errorf("bridge: 插件名不能为空")
	}
	if opts.Artifact == nil {
		return nil, fmt.Errorf("bridge: Artifact 不能为 nil")
	}
	return &Plugin{opts: opts}, nil
}

// Name 返回插件名。
func (p *Plugin) Name() string { return p.opts.Name }

// Inject 声明无依赖:M2 第一段桥不做 JS 侧的服务注入。
func (p *Plugin) Inject() kernel.Inject { return p.opts.Inject }

// Provide 声明不提供服务:实际提供什么由 JS 在 apply 期间通过 ctx.provide 决定,
// 装配期的预检(M3)会在加载 Artifact 后根据运行结果补上。
func (p *Plugin) Provide() []string { return nil }

// Config 返回加载器从插件目录 config.schema.json 读到的配置 schema(可空)。
func (p *Plugin) Config() *schema.Schema { return p.opts.ConfigSchema }

// nodeOptions 只保留 Node 模块的白名单开关；文件系统根与权限走新的 Permissions.FS。
func nodeOptions() *jsrt.NodeOptions {
	return &jsrt.NodeOptions{Buffer: true}
}

// nodePermissions 把 fs/workspace 的现有策略翻译成 jsrt 的 FS 权限。
//
// 规则与旧的 nodeOptions 保持一致：
//   - fs/workspace 链上有策略时，node:fs 不开放（必须走 ada:fs，避免绕过策略）；
//   - 没有策略时，以 fs 链的根为 /workspace，读开放，写按 workspace 当前根决定；
//   - 路径白名单固定为 /workspace/**，不额外放宽。
func nodePermissions(ctx *kernel.Context, fsChain *seamfs.Chain) jsrt.Permissions {
	if ctx == nil || fsChain == nil || len(fsChain.Applied()) > 0 {
		return jsrt.Permissions{}
	}
	write := true
	if v, ok := ctx.TryService(seamworkspace.ServiceName); ok {
		if ch, ok := v.(*seamworkspace.Chain); ok {
			if len(ch.Applied()) > 0 {
				return jsrt.Permissions{}
			}
			if svc, err := ch.Get(); err == nil {
				if info, ierr := svc.Current(ctx.Context()); ierr != nil || info.ReadOnly {
					write = false
				}
			} else {
				write = false
			}
		}
	}
	root, err := fsChain.Root(ctx.Context())
	if err != nil || root == "" {
		return jsrt.Permissions{}
	}
	access := jsrt.FSReadOnly
	if write {
		access = jsrt.FSReadWrite
	}
	return jsrt.Permissions{FS: jsrt.FSPermission{
		Enabled: true,
		Root:    root,
		Mount:   "/workspace",
		Cwd:     "/workspace",
		Access:  access,
		Allow:   []string{"/workspace/**"},
	}}
}

// bridgeEnvAllow 是允许 TS 插件读取的环境变量白名单:只有机器人身份相关的这几个,
// 由 ada_chat 按机器人注入。密钥(ADA_LLM_API_KEY)、RPC/插件路径等一律不暴露;
// 机器人 instruction 本来就会出现在系统提示里,给插件读不算扩大可见面。
var bridgeEnvAllow = []string{
	"ADA_BOT_NAME", "ADA_BOT_MODEL", "ADA_BOT_INSTRUCTION",
	"ADA_BOT_WORKSPACE", "ADA_BOT_PERMISSION",
}

// bridgePermissions 在 nodePermissions(FS 策略)之上补上只读的身份环境变量:
// FS 策略存在时 nodePermissions 返回空权限,但 env 白名单对每个插件都生效。
func bridgePermissions(ctx *kernel.Context, fsChain *seamfs.Chain) jsrt.Permissions {
	perms := nodePermissions(ctx, fsChain)
	perms.Env = jsrt.EnvPermission{Allow: append([]string(nil), bridgeEnvAllow...)}
	return perms
}

// Apply 装配 JS 运行时,调用入口模块的 apply(ctx, cfg),再提交暂存的 provide/emit。
func (p *Plugin) Apply(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
	// kernel.Apply 的签名没有 context(M1 冻结),这里用一个有界预算兜底。
	actx, cancel := context.WithTimeout(context.Background(), applyTimeout)
	defer cancel()

	var toolsReg *tools.Registry
	if v, ok := ctx.TryService("tools"); ok {
		toolsReg, _ = v.(*tools.Registry)
	}
	// subagent 是可选能力:没有它时 ada:subagent 不注册(依赖它的插件按缺失处理)。
	var askReg *ask.Registry
	if v, ok := ctx.TryService(ask.ServiceName); ok {
		askReg, _ = v.(*ask.Registry)
	}
	var subagents *subagent.Registry
	if v, ok := ctx.TryService(subagent.ServiceName); ok {
		subagents, _ = v.(*subagent.Registry)
	}
	// session 是投影注册的目标:TS 插件的 session.projection 会注册进 ProjectionRegistry。
	var sessions *session.Registry
	if v, ok := ctx.TryService("session"); ok {
		sessions, _ = v.(*session.Registry)
	}
	// host 是可选能力:没有控制连接时 ada:host(历史模块名)不注册。
	var rpcReg *seamhost.Registry
	if v, ok := ctx.TryService(seamhost.ServiceName); ok {
		rpcReg, _ = v.(*seamhost.Registry)
	}
	// llm 是可选能力:没有装 seam/llm 时 ada:llm 仍然可导入,
	// 调用 complete 会得到「llm 服务不可用」的明确错误。
	var llms *llm.Registry
	if v, ok := ctx.TryService("llm"); ok {
		llms, _ = v.(*llm.Registry)
	}
	var shellChain *shell.Chain
	if v, ok := ctx.TryService("shell"); ok {
		shellChain, _ = v.(*shell.Chain)
	}
	// 后台命令:job 状态挂在插件实例上,卸载时取消在跑的任务。
	jobs := newJobManager(shellChain, ctx.Log().With("plugin", p.opts.Name))
	// 交互式 shell 会话(ada:shell.open):随插件卸载终止全部子进程。
	shellSessions := newShellSessionManager(shellChain)
	applyOK := false
	defer func() {
		if !applyOK {
			shellSessions.closeAll()
		}
	}()
	var fsChain *seamfs.Chain
	if v, ok := ctx.TryService("fs"); ok {
		fsChain, _ = v.(*seamfs.Chain)
	}
	// workspace 是可选能力:没有它时 ada:workspace 不注册(依赖它的插件按缺失处理)。
	var workspaceChain *seamworkspace.Chain
	if v, ok := ctx.TryService(seamworkspace.ServiceName); ok {
		workspaceChain, _ = v.(*seamworkspace.Chain)
	}
	// secrets 是可选能力:没有装 seam/secrets 时不提供,模块本身仍然可导入,
	// 调用 get 会得到「宿主未安装 secrets」的明确错误(而不是链接期失败)。
	var secretsChain *seamsecrets.Chain
	if v, ok := ctx.TryService("secrets"); ok {
		secretsChain, _ = v.(*seamsecrets.Chain)
	}
	// 插件私有 KV:进程内,随 fiber 卸载丢弃;持久化需要 storage seam。
	store := newPluginStore()
	// 宿主模块反转注册:ada:env / ada:sched 由贡献者注册进 host.modules
	// 注册表,bridge 只按白名单裁剪 shim 并把 dispatch 接到会话上,
	// 不认识命名空间背后的业务。服务缺席时用默认注册表兜底,
	// 既有 preset 不迁移、行为不变;服务在场时以服务为准。
	hostRegistry := hostmod.DefaultRegistry()
	if v, ok := ctx.TryService(hostmod.ServiceName); ok {
		if reg, ok := v.(*pluginhost.Registry); ok && reg != nil {
			hostRegistry = reg
		}
	}
	hostSession := hostRegistry.Open(pluginhost.Consumer{PluginID: p.opts.Name}, p.opts.HostAllow)
	defer func() {
		if !applyOK {
			_ = hostSession.Close(context.Background())
		}
	}()
	modules := map[string]*moejs.Module{}
	// ada:shell 始终可导入:没有 shell 服务时调用返回明确错误;run 保留旧契约,
	// exec 返回结构化结果,open 返回交互式会话(写/读/关闭)。
	shellMod, cerr := moejs.Compile("ada:shell", `const host = globalThis.__adaHost;
export function run(program, args, dir) { return host.shell(program, args, dir); }
export function exec(program, args, dir, options) {
  return JSON.parse(host.shellExec(program, args, dir, JSON.stringify(options || {})));
}
export function platform() { return globalThis.__adaOS; }
export function open(program, args, options) {
  var opts = options || {};
  var env = {};
  if (opts.env && typeof opts.env === "object") {
    for (var k in opts.env) {
      if (Object.prototype.hasOwnProperty.call(opts.env, k)) env[k] = String(opts.env[k]);
    }
  }
  var spec = {
    program: String(program === undefined || program === null ? "" : program),
    args: Array.isArray(args) ? args.map(String) : [],
    dir: opts.dir ? String(opts.dir) : "",
    env: env,
    timeoutMs: Number(opts.timeoutMs) || 0,
    noIdleTimeout: !!opts.noIdleTimeout,
  };
  return host.shellSession("open", JSON.stringify(spec)).then(function (raw) {
    var id = JSON.parse(raw).id;
    return {
      id: id,
      write: function (data) {
        return host.shellSession("write", JSON.stringify({ id: id, data: String(data === undefined || data === null ? "" : data) })).then(function (out) {
          return JSON.parse(out).written;
        });
      },
      read: function (options) {
        var ro = options || {};
        return host.shellSession("read", JSON.stringify({
          id: id, maxBytes: Number(ro.maxBytes) || 0, timeoutMs: Number(ro.timeoutMs) || 0,
        })).then(function (out) {
          var r = JSON.parse(out);
          return { data: Buffer.from(r.data || "", "base64"), eof: !!r.eof };
        });
      },
      stderr: function () {
        return host.shellSession("stderr", JSON.stringify({ id: id })).then(function (out) {
          return JSON.parse(out).text || "";
        });
      },
      kill: function () { return host.shellSession("kill", JSON.stringify({ id: id })).then(function () {}); },
      close: function () { return host.shellSession("close", JSON.stringify({ id: id })).then(function () {}); },
      wait: function (options) {
        var wo = options || {};
        return host.shellSession("wait", JSON.stringify({ id: id, timeoutMs: Number(wo.timeoutMs) || 0 })).then(function (out) {
          return JSON.parse(out);
        });
      },
    };
  });
}
`)
	if cerr != nil {
		return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
	}
	modules["ada:shell"] = shellMod
	if fsChain != nil {
		m, cerr := moejs.Compile("ada:fs", "const host = globalThis.__adaHost;\nexport function read(path) { return host.fs.read(path); }\nexport function write(path, content, createDirs) { return host.fs.write(path, content, createDirs); }\nexport function edit(path, old, newText, all) { return host.fs.edit(path, old, newText, all); }\nexport function search(query, path, limit) { return JSON.parse(host.fs.search(query, path || \"/workspace\", limit || 0)); }\nexport function list(path, recursive, limit) { return JSON.parse(host.fs.list(path || \"/workspace\", recursive, limit || 0)); }\n")
		if cerr != nil {
			return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
		}
		modules["ada:fs"] = m
	}
	// ada:secrets 始终可导入:get(name) 走 seam/secrets 链(带调用级 ctx,
	// secrets-guard 据此取 principal);has(name) 只回答「能不能读到」,不返回值。
	// 这样脚本可以按「有没有配 key」切换 provider,而不必把 secret 暴露给模型。
	sm, cerr := moejs.Compile("ada:secrets", `const host = globalThis.__adaHost;
export function get(name) { return host.secretsGet(String(name)); }
export function has(name) { try { get(name); return true } catch (_err) { return false } }
`)
	if cerr != nil {
		return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
	}
	modules["ada:secrets"] = sm
	// ada:plan 始终可导入:计划属于会话,宿主函数从调用 ctx 取会话;
	// 没有会话上下文时 get/set/update 返回明确错误,而不是写到某个猜出来的会话。
	pm, cerr := moejs.Compile("ada:plan", `const host = globalThis.__adaHost;
export function get() { return JSON.parse(host.plan.get()); }
export function set(plan) { return JSON.parse(host.plan.set(JSON.stringify(plan))); }
export function update(index, status) { return JSON.parse(host.plan.update(index, status)); }
`)
	if cerr != nil {
		return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
	}
	modules["ada:plan"] = pm
	// ada:session 提供会话身份与「插件自有事件」追加;写事件时由宿主加
	// plugin:<id>/ 前缀并强制 Ignorable,脚本不能伪造模型可见事件。
	sessionMod, cerr := moejs.Compile("ada:session", `const host = globalThis.__adaHost;
export function current() { const v = host.session.current(); return v === null ? null : JSON.parse(v); }
export function append(kind, data) { return host.session.append(String(kind), JSON.stringify(data === undefined ? null : data)); }
export function history(from, limit) { return JSON.parse(host.session.history(Number(from) || 0, Number(limit) || 0)); }
export function recent(limit) { return JSON.parse(host.session.recent(Number(limit) || 0)); }
`)
	if cerr != nil {
		return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
	}
	modules["ada:session"] = sessionMod
	// ada:workspace 只做只读查询:当前工作区、会话绑定与已配置列表。
	// 工作区根的切换属于宿主/用户,不暴露成脚本能力。
	if workspaceChain != nil {
		wsMod, cerr := moejs.Compile("ada:workspace", `const host = globalThis.__adaHost;
export function info() { return JSON.parse(host.workspace.info()); }
export function list() { return JSON.parse(host.workspace.list()); }
`)
		if cerr != nil {
			return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
		}
		modules["ada:workspace"] = wsMod
	}
	// ada:tools:枚举可见工具与按名调用(内层仍走 scope/guard/approval/超时)。
	if toolsReg != nil {
		toolsMod, cerr := moejs.Compile("ada:tools", `const host = globalThis.__adaHost;
export function list() { return JSON.parse(host.tools.list()); }
export function invoke(name, args, options) {
  const payload = JSON.stringify(args === undefined ? {} : args);
  const timeoutMs = Number(options && options.timeoutMs) || 0;
  return JSON.parse(host.tools.invoke(String(name), payload, timeoutMs));
}
`)
		if cerr != nil {
			return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
		}
		modules["ada:tools"] = toolsMod
	}
	// ada:subagent:一次委派(档案与任务由脚本给,父会话与范围由宿主补全)。
	if subagents != nil {
		subMod, cerr := moejs.Compile("ada:subagent", `const host = globalThis.__adaHost;
export function run(spec) { return JSON.parse(host.subagent.run(JSON.stringify(spec === undefined ? {} : spec))); }
`)
		if cerr != nil {
			return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
		}
		modules["ada:subagent"] = subMod
	}
	// ada:host:宿主反向能力(读文件/写文件/扩展调用)。模块名沿用 ada:host,
	// 背后服务是 seam/host(ADR 0026)。terminal/run 已删除。
	if rpcReg != nil {
		rpcMod, cerr := moejs.Compile("ada:host", `const host = globalThis.__adaHost;
export function read(path, line, limit) { return host.rpc.read(String(path), Number(line) || 0, Number(limit) || 0); }
export function write(path, content) { return host.rpc.write(String(path), String(content)); }
export function caps() { return JSON.parse(host.rpc.caps()); }
export function invoke(method, params, options) { return JSON.parse(host.rpc.invoke(String(method), JSON.stringify(params === undefined ? {} : params), options && options.progress ? String(options.progress) : "")); }
`)
		if cerr != nil {
			return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
		}
		modules["ada:host"] = rpcMod
	}
	// ada:ask:向用户提问/通知(seam/ask)。
	if askReg != nil {
		askMod, cerr := moejs.Compile("ada:ask", `const host = globalThis.__adaHost;
export function ask(spec) { return JSON.parse(host.ask.ask(JSON.stringify(spec === undefined ? {} : spec))); }
export function notify(spec) { return JSON.parse(host.ask.notify(JSON.stringify(spec === undefined ? {} : spec))); }
`)
		if cerr != nil {
			return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
		}
		modules["ada:ask"] = askMod
	}
	// ada:jobs:后台命令(经 shell seam),按会话隔离。
	if shellChain != nil {
		jobsMod, cerr := moejs.Compile("ada:jobs", `const host = globalThis.__adaHost;
export function run(spec) { return JSON.parse(host.jobs.run(JSON.stringify(spec === undefined ? {} : spec))); }
export function get(id) { return JSON.parse(host.jobs.get(String(id))); }
export function list(includeDone) { return JSON.parse(host.jobs.list(includeDone === true)); }
export function wait(id, timeoutMs) { return JSON.parse(host.jobs.wait(String(id), Number(timeoutMs) || 0)); }
export function cancel(id) { return JSON.parse(host.jobs.cancel(String(id))); }
export function takeCompleted() { return JSON.parse(host.jobs.takeCompleted()); }
`)
		if cerr != nil {
			return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
		}
		modules["ada:jobs"] = jobsMod
	}
	// ada:prompt 只做「往 messages 里插一条系统段」的纯函数:
	// 多个 llm/request 注入者共用同一套去重/定位逻辑,避免各自手写 splice。
	//
	// 两个位置:
	//   - insertSystemSection:插在第一条 system 之后(稳定内容,靠前=缓存前缀里)
	//   - appendSystemSection:追加到最末尾(每轮易变的内容,靠后=只废掉它自己之后)
	// 提示词缓存是前缀缓存,位置决定命中长度,所以这两件事必须是显式选择而不是随手 splice。
	promptMod, cerr := moejs.Compile("ada:prompt", `const host = globalThis.__adaHost;
const norm = (s) => s.replace(/^\s+/, "");
const injected = (m, marker) => {
  if (!m || m.role !== "system") return false;
  const blocks = Array.isArray(m.content) ? m.content : [];
  for (const b of blocks) if (b && typeof b.text === "string" && norm(b.text).indexOf(marker) === 0) return true;
  return false;
};
const blockAt = (m, marker) => {
  if (!m || m.role !== "system") return -1;
  const blocks = Array.isArray(m.content) ? m.content : [];
  for (let i = 0; i < blocks.length; i++) {
    const b = blocks[i];
    if (b && typeof b.text === "string" && norm(b.text).indexOf(marker) === 0) return i;
  }
  return -1;
};
export function hasSystemSection(messages, marker) {
  if (!Array.isArray(messages) || typeof marker !== "string" || marker === "") return false;
  for (const m of messages) if (injected(m, marker)) return true;
  return false;
}
export function section(title, body, order, key) { host.prompt.section(String(title), String(body), Number(order) || 0, key === undefined || key === null ? "" : String(key)); }

export function insertSystemSection(messages, marker, text) {
  if (!Array.isArray(messages) || typeof marker !== "string" || marker === "" ||
      typeof text !== "string" || text === "") return messages;
  if (hasSystemSection(messages, marker)) return messages;
  const at = messages.length > 0 && messages[0] && messages[0].role === "system" ? 1 : 0;
  messages.splice(at, 0, { role: "system", content: [{ kind: "text", text: text }] });
  return messages;
}

// appendSystemSection 把一段系统内容放到**请求最末尾**,已有同名段时原位替换。
//
// 用在「每轮都可能变」的注入上(记忆召回、后台结果、会话回顾):它们排在所有稳定内容和
// 历史对话之后,变动只让自身之后的一小段重算,前面整段仍命中前缀缓存。
export function appendSystemSection(messages, marker, text) {
  if (!Array.isArray(messages) || typeof marker !== "string" || marker === "" ||
      typeof text !== "string" || text === "") return messages;
  for (let i = 0; i < messages.length; i++) {
    const at = blockAt(messages[i], marker);
    if (at < 0) continue;
    const kept = messages[i].content.slice();
    kept[at] = { kind: "text", text: text };
    messages[i] = { role: "system", content: kept };
    return messages;
  }
  messages.push({ role: "system", content: [{ kind: "text", text: text }] });
  return messages;
}
`)
	if cerr != nil {
		return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
	}
	modules["ada:prompt"] = promptMod
	// ada:store 是 ctx.store 的模块形式:插件私有、进程内 KV;重启不保留。
	storeMod, cerr := moejs.Compile("ada:store", `const host = globalThis.__adaHost;
export function get(key) { return host.store.get(String(key)); }
export function set(key, value) { host.store.set(String(key), value); }
export function remove(key) { host.store.delete(String(key)); }
export function list(prefix) { return host.store.list(String(prefix || "")); }
`)
	if cerr != nil {
		return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
	}
	modules["ada:store"] = storeMod
	// ada:llm 让脚本发起一次独立的模型调用;模型与上限由宿主定,
	// 并且和 agent-loop 一样先走 llm/request 的改写链。
	llmMod, cerr := moejs.Compile("ada:llm", `const host = globalThis.__adaHost;
export function complete(messages, options) {
  return JSON.parse(host.llm.complete(JSON.stringify(messages || []), JSON.stringify(options || {})));
}
`)
	if cerr != nil {
		return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块编译失败", p.opts.Name)
	}
	modules["ada:llm"] = llmMod
	gateHostModules(modules, p.opts.HostAllow)
	// 反转注册的宿主模块(ada:env / ada:sched):shim 由贡献者自带,
	// 会话已按白名单裁剪,这里只编译进模块表。
	for name, shim := range hostSession.Modules() {
		m, cerr := moejs.Compile(name, shim)
		if cerr != nil {
			return nil, kernel.Wrap(kernel.CodeInvalid, cerr, "JS 插件 %s 注入模块 %s 编译失败", p.opts.Name, name)
		}
		modules[name] = m
	}

	// slotRegs 是一次 JS apply 暂存的全部注册;只有 slot 0(primary)的会被提交。
	type slotRegs struct {
		waterfalls  []wfReq
		ons         []onReq
		backgrounds []bgReq
		promptSecs  []promptReq
		effects     []effectReq
		provides    []provideReq
		emits       []emitReq
		toolDefs    []toolReq
		res         any
	}
	// startSlot 为一个 worker slot 创建独立 jsrt.Runtime(独立全局与堆)并跑 apply。
	// 每个 slot 有自己的 callStack,Host 回调里引用的是该 slot 的 stage 与 slotCalls。
	startSlot := func(stage *stager, slotCalls *callStack) (*jsrt.Runtime, slotRegs, error) {
		slotSession := func(jctx context.Context) string {
			if call, ok := slotCalls.current(); ok && call.SessionID != "" {
				return call.SessionID
			}
			return sessionIDFrom(jctx)
		}
		rt, err := jsrt.New(actx, jsrt.Options{
			Artifact:    p.opts.Artifact,
			Limits:      jsrt.Limits{CPUBudget: p.opts.cpuBudget()},
			Logf:        p.record,
			Modules:     modules,
			Node:        nodeOptions(),
			Permissions: bridgePermissions(ctx, fsChain),
			// 运行时损坏后不留在原地:异步重载整个插件(重建 runtime / 服务 / 监听器)。
			OnBroken: p.scheduleReload,
			// 注入宿主 OS,供 ada:shell 选择默认 shell(powershell.exe / /bin/sh)。
			Globals: map[string]any{"__adaOS": runtime.GOOS},
			Host: gateHost(jsrt.Host{
				Provide:              stage.provide,
				Emit:                 func(event string, payload any) error { return p.emitTo(stage, event, payload) },
				On:                   stage.on,
				OnBackground:         stage.onBackground,
				Effect:               stage.effect,
				Waterfall:            stage.waterfall,
				WaterfallPriority:    stage.waterfallPriority,
				WaterfallWithOptions: stage.waterfallWithOptions,
				// 网络能力直连标准库(ADR 0011/0012):约束只针对文件与写入,仓库已无 net seam/policy。
				// 实现已下沉 `ada_jsrt/nodehost`(ADR 0028):bridge 只做装配,mmnode 用同一份。
				HTTPDo:    nodehost.HTTPDo,
				DNSLookup: nodehost.DNSLookup,
				NetDial:   nodehost.NetDial,
				TLSDial:   nodehost.TLSDial,
				// secret 按名读,走 seam/secrets 链:provider 决定来源,policy 决定授权,
				// 桥接层不缓存、不写日志,避免 secret 出现在事件或审计里。
				Secrets: func(sctx context.Context, name string) (string, error) {
					if secretsChain == nil {
						return "", fmt.Errorf("secrets 服务不可用:请挂载 seam-secrets 与 secrets-env")
					}
					getter, gerr := secretsChain.Get()
					if gerr != nil {
						return "", gerr
					}
					return getter.Get(sctx, name)
				},
				// 工作区只读查询:ada:workspace 的宿主实现(不含 Host 根)。
				WorkspaceInfo: func(wctx context.Context) (string, error) {
					return hostWorkspaceInfo(workspaceChain, wctx)
				},
				WorkspaceList: func(wctx context.Context) (string, error) {
					return hostWorkspaceList(workspaceChain, wctx)
				},
				// 工具枚举与按名调用:ada:tools 的宿主实现。
				ToolsList: func(tctx context.Context) (string, error) {
					return hostToolsList(toolsReg, tctx)
				},
				ToolsInvoke: func(tctx context.Context, name, argsJSON string, timeoutMs int64) (string, error) {
					call, ok := slotCalls.current()
					return hostToolsInvoke(toolsReg, tctx, call, ok, name, argsJSON, timeoutMs)
				},
				// 宿主模块分发:ada:env / ada:sched 经注册表会话调用贡献者,
				// 白名单门禁在会话内执行,直调 dispatch 也不能绕过。
				Dispatch: func(dctx context.Context, namespace, method, payload string) (string, error) {
					out, err := hostSession.Dispatch(dctx, pluginhost.CallInfo{
						PluginID: p.opts.Name, SessionID: slotSession(dctx), Principal: ctx.Principal(),
					}, namespace, method, []byte(payload))
					return string(out), err
				},
				// 系统提示 section:由 prompts 引擎合并,不占 JS 调用。
				PromptSection: stage.promptSection,
				// 问答/通知:会话取自当前工具调用。
				Ask: func(actx context.Context, specJSON string) (string, error) {
					return hostAsk(actx, askReg, slotSession(actx), specJSON)
				},
				Notify: func(actx context.Context, specJSON string) (string, error) {
					return hostNotify(actx, askReg, slotSession(actx), specJSON)
				},
				// 子代理委派:父会话/工具范围/实时进度由宿主补全。
				SubagentRun: func(sctx context.Context, specJSON string) (string, error) {
					call, ok := slotCalls.current()
					return hostSubagentRun(sctx, specJSON, subagents, toolsReg, call, ok)
				},
				// 后台命令:经同一个 shell 链执行,按会话隔离。
				JobsRun: func(jctx context.Context, specJSON string) (string, error) {
					return jobs.run(jctx, specJSON, slotSession(jctx))
				},
				JobsGet: func(jctx context.Context, id string) (string, error) {
					return jobs.get(id, slotSession(jctx))
				},
				JobsList: func(jctx context.Context, includeDone bool) (string, error) {
					return jobs.list(includeDone, slotSession(jctx))
				},
				JobsWait: func(jctx context.Context, id string, timeoutMs int64) (string, error) {
					return jobs.wait(jctx, id, slotSession(jctx), timeoutMs)
				},
				JobsCancel: func(jctx context.Context, id string) (string, error) {
					return jobs.cancel(id, slotSession(jctx))
				},
				JobsTakeCompleted: func(jctx context.Context) (string, error) {
					return jobs.takeCompleted(slotSession(jctx))
				},
				// 宿主反向能力:会话取自当前工具调用;waterfall/事件里取 ctx 上的会话。
				RPCRead: func(actx context.Context, path string, line, limit int) (string, error) {
					return hostRPCRead(actx, rpcReg, slotSession(actx), path, line, limit)
				},
				RPCWrite: func(actx context.Context, path, content string) (string, error) {
					return hostRPCWrite(actx, rpcReg, slotSession(actx), path, content)
				},
				RPCCaps: func(_ context.Context) (string, error) {
					return hostRPCCaps(rpcReg)
				},
				RPCInvoke: func(actx context.Context, method, paramsJSON, progress string) (string, error) {
					call, ok := slotCalls.current()
					return hostRPCInvoke(actx, rpcReg, toolsReg, call, ok, slotSession(actx), method, paramsJSON, progress)
				},
				Shell: func(sctx context.Context, program string, args []string, dir string) (string, error) {
					if shellChain == nil {
						return "", fmt.Errorf("shell 服务不可用")
					}
					sh, err := shellChain.Get()
					if err != nil {
						return "", err
					}
					res, err := sh.Run(sctx, shell.Command{Program: program, Args: args, Dir: shell.Path(dir), Timeout: 30 * time.Second})
					if err != nil {
						return "", err
					}
					text := strings.TrimSpace(string(res.Stdout))
					if stderr := strings.TrimSpace(string(res.Stderr)); stderr != "" {
						if text != "" {
							text += "\\n"
						}
						text += stderr
					}
					if res.ExitCode != 0 {
						return "", fmt.Errorf("命令退出码 %d: %s", res.ExitCode, text)
					}
					return text, nil
				},
				ShellExec: func(sctx context.Context, program string, args []string, dir string, options string) (string, error) {
					if shellChain == nil {
						return "", fmt.Errorf("shell 服务不可用")
					}
					var opts struct {
						TimeoutMs int64 `json:"timeoutMs"`
					}
					if strings.TrimSpace(options) != "" {
						if err := json.Unmarshal([]byte(options), &opts); err != nil {
							return "", fmt.Errorf("shell.exec 的 options 非法: %w", err)
						}
					}
					sh, err := shellChain.Get()
					if err != nil {
						return "", err
					}
					res, err := sh.Run(sctx, shell.Command{
						Program: program, Args: args, Dir: shell.Path(dir),
						Timeout: time.Duration(opts.TimeoutMs) * time.Millisecond,
					})
					if err != nil {
						return "", err
					}
					// 跨 JSON 边界前再收一刀:shell-local 可能返回 4 MiB,
					// 但 AGENTS §5.6 不允许把大对象塞进 JSON。
					stdout, stderr := res.Stdout, res.Stderr
					truncated := res.Truncated
					half := maxShellExecBytes / 2
					if len(stdout) > half {
						stdout, truncated = stdout[:half], true
					}
					if len(stderr) > half {
						stderr, truncated = stderr[:half], true
					}
					payload, err := json.Marshal(shellExecResult{
						Stdout: string(stdout), Stderr: string(stderr),
						ExitCode: res.ExitCode, Truncated: truncated,
						DurationMs: res.Duration.Milliseconds(),
						Enforced:   res.Facts.Enforced, Backend: res.Facts.Backend, Mode: string(res.Facts.Mode),
					})
					if err != nil {
						return "", err
					}
					return string(payload), nil
				},
				ShellSession: shellSessions.handle,
				FSRead: func(fctx context.Context, path string) (string, error) {
					if fsChain == nil {
						return "", fmt.Errorf("fs 服务不可用")
					}
					impl, err := fsChain.Get()
					if err != nil {
						return "", err
					}
					res, err := impl.Read(fctx, seamfs.ReadRequest{Path: seamfs.Path(path)})
					if err != nil {
						return "", err
					}
					return res.Content, nil
				},
				FSWrite: func(fctx context.Context, path, content string, createDirs bool) error {
					if fsChain == nil {
						return fmt.Errorf("fs 服务不可用")
					}
					impl, err := fsChain.Get()
					if err != nil {
						return err
					}
					_, err = impl.Write(fctx, seamfs.WriteRequest{
						Path: seamfs.Path(path), Content: []byte(content), CreateDirs: createDirs,
					})
					return err
				},
				FSEdit: func(fctx context.Context, path, old, newText string, all bool) (int, error) {
					if fsChain == nil {
						return 0, fmt.Errorf("fs 服务不可用")
					}
					impl, err := fsChain.Get()
					if err != nil {
						return 0, err
					}
					read, err := impl.Read(fctx, seamfs.ReadRequest{Path: seamfs.Path(path)})
					if err != nil {
						return 0, err
					}
					res, err := impl.Edit(fctx, seamfs.EditRequest{
						Path: seamfs.Path(path), IfVersion: read.Version, Old: old, New: newText, All: all,
					})
					if err != nil {
						return 0, err
					}
					return res.Replacements, nil
				},
				FSSearch: func(fctx context.Context, path, query string, limit int) (string, error) {
					if fsChain == nil {
						return "", fmt.Errorf("fs 服务不可用")
					}
					if !hostPathAbsolute(path) {
						path = "/workspace/" + path
					}
					impl, err := fsChain.Get()
					if err != nil {
						return "", err
					}
					res, err := impl.Search(fctx, seamfs.SearchRequest{Path: seamfs.Path(path), Query: query, Limit: limit})
					if err != nil {
						return "", err
					}
					// 空结果必须是 [] 而不是 null:TS 侧直接读 matches.length,
					// JSON null 会变成 null 并抛 TypeError(用户侧表现为「工具没有跑完」)。
					matches := res.Matches
					if matches == nil {
						matches = []seamfs.SearchMatch{}
					}
					b, err := json.Marshal(matches)
					if err != nil {
						return "", err
					}
					return string(b), nil
				},
				FSList: func(fctx context.Context, path string, recursive bool, limit int) (string, error) {
					if fsChain == nil {
						return "", fmt.Errorf("fs 服务不可用")
					}
					if !hostPathAbsolute(path) {
						path = "/workspace/" + path
					}
					impl, err := fsChain.Get()
					if err != nil {
						return "", err
					}
					entries, err := impl.List(fctx, seamfs.ListRequest{Path: seamfs.Path(path), Recursive: recursive, Limit: limit})
					if err != nil {
						return "", err
					}
					// 空目录同理:给 TS 一个 [] 而不是 null。
					if entries == nil {
						entries = []seamfs.DirEntry{}
					}
					b, err := json.Marshal(entries)
					if err != nil {
						return "", err
					}
					return string(b), nil
				},
				// ada:plan 的宿主实现:从调用 ctx 取会话,写 plugin:plan/updated 事件。
				PlanGet:    planGet,
				PlanSet:    planSet,
				PlanUpdate: planUpdate,
				// ada:session:身份读取 + 插件自有事件追加(kind 由宿主加前缀)。
				SessionCurrent: sessionCurrent,
				SessionAppend: func(sctx context.Context, kind, dataJSON string) (uint64, error) {
					return sessionAppend(p.opts.Name, sctx, kind, dataJSON)
				},
				// ada:session 的只读事件接口:history 分页,recent 取最近 N 条。
				SessionHistory: sessionHistory,
				SessionRecent:  sessionRecent,
				// ctx.store / ada:store:插件私有、进程内 KV。
				StoreGet:    store.get,
				StoreSet:    store.set,
				StoreDelete: store.del,
				StoreList:   store.list,
				// ctx.sessionStore:同一套形状,但作用域是当前会话;
				// 没有会话上下文时明确报错,不静默落到全局 store。
				SessionStoreGet: func(sctx context.Context, key string) (string, error) {
					id, err := sessionScope(sctx)
					if err != nil {
						return "", err
					}
					return store.getScoped(sctx, id, key)
				},
				SessionStoreSet: func(sctx context.Context, key, valueJSON string) error {
					id, err := sessionScope(sctx)
					if err != nil {
						return err
					}
					return store.setScoped(sctx, id, key, valueJSON)
				},
				SessionStoreDelete: func(sctx context.Context, key string) error {
					id, err := sessionScope(sctx)
					if err != nil {
						return err
					}
					return store.delScoped(sctx, id, key)
				},
				SessionStoreList: func(sctx context.Context, prefix string) (string, error) {
					id, err := sessionScope(sctx)
					if err != nil {
						return "", err
					}
					return store.listScoped(sctx, id, prefix)
				},
				// ada:llm 的宿主实现:一次独立的模型调用,受 llm/request 策略链约束。
				LLMComplete: func(lctx context.Context, messagesJSON, optionsJSON string) (string, error) {
					return hostLLMComplete(llms, p.opts.Name, lctx, messagesJSON, optionsJSON)
				},
				Tool: func(name, summary string, input map[string]any, readOnly bool, timeout time.Duration, invoke func(ctx context.Context, args any) (any, error)) error {
					if toolsReg == nil {
						return fmt.Errorf("tools 服务不可用")
					}
					if timeout <= 0 {
						timeout = 30 * time.Second
					}
					def := tools.ToolDef{
						Name: name, Summary: summary, ReadOnly: readOnly,
						Timeout: timeout, Source: p.opts.Name,
						Input: schema.FromMap(input),
						Handler: func(tctx context.Context, call tools.CallInfo) (tools.Result, error) {
							var args any
							if len(call.Args) > 0 {
								if err := json.Unmarshal(call.Args, &args); err != nil {
									return tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: "参数解析失败: " + err.Error()}}}, nil
								}
							}
							// 记录当前工具调用:ada:tools.invoke 用它补全内层调用的
							// SessionID/TurnID/StepID/Origin(审批与审计归因)。
							slotCalls.push(call)
							defer slotCalls.pop()
							p.busy.Add(1)
							defer p.busy.Add(-1)
							p.stats.toolCalls.Add(1)
							out, err := invoke(tctx, args)
							if err != nil {
								return tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: err.Error()}}}, nil
							}
							// 显式返回 {status, content, details, terminate} 的脚本工具按结构化结果处理;
							// 其余返回值保持旧契约:字符串原样,对象转 JSON。
							if res, ok := toolResultFromJS(out); ok {
								return res, nil
							}
							text, ok := out.(string)
							if !ok {
								b, _ := json.Marshal(out)
								text = string(b)
							}
							return tools.Result{Status: tools.StatusOK, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}, nil
						},
					}
					return stage.tool(def)
				},
			}, p.opts.HostAllow),
		})
		if err != nil {
			return nil, slotRegs{}, kernel.Wrap(kernel.CodeInvalid, err, "JS 插件 %s 装配失败", p.opts.Name)
		}

		// AGENTS §6.2 的入口约定:apply(ctx, config)。
		res, err := rt.CallWithHost(actx, "apply", cfg.Raw())
		if err != nil {
			stage.close()
			// apply 失败前登记的 effect 也要清理:它们可能已经建了外部资源。
			runEffects(p.opts.Name, stage.pendingEffects(), context.Background())
			_ = rt.Close(context.Background())
			return nil, slotRegs{}, kernel.Wrap(kernel.CodeInvalid, err, "JS 插件 %s 的 apply 失败", p.opts.Name)
		}
		wf, on, bg, ps, ef, pr, em, td := stage.drain()
		return rt, slotRegs{waterfalls: wf, ons: on, backgrounds: bg, promptSecs: ps,
			effects: ef, provides: pr, emits: em, toolDefs: td, res: res}, nil
	}

	slots := p.opts.Pool
	if slots < 1 {
		slots = 1
	}
	rt, primary, err := startSlot(&stager{}, &callStack{})
	if err != nil {
		return nil, err
	}
	waterfalls, ons, backgrounds, promptSecs, effects, provides, emits, toolDefs :=
		primary.waterfalls, primary.ons, primary.backgrounds, primary.promptSecs,
		primary.effects, primary.provides, primary.emits, primary.toolDefs
	res := primary.res

	var extraRuntimes []*jsrt.Runtime
	var extraRegs []slotRegs
	for i := 1; i < slots; i++ {
		exRT, exRegs, exErr := startSlot(&stager{}, &callStack{})
		if exErr != nil {
			for _, r := range extraRuntimes {
				_ = r.Close(context.Background())
			}
			_ = rt.Close(context.Background())
			runEffects(p.opts.Name, effects, context.Background())
			return nil, exErr
		}
		extraRuntimes = append(extraRuntimes, exRT)
		extraRegs = append(extraRegs, exRegs)
	}
	closeRuntimes := func() {
		for _, r := range extraRuntimes {
			_ = r.Close(context.Background())
		}
		_ = rt.Close(context.Background())
	}
	// pool: 各 slot 的工具集合必须与 slot 0 完全同名;对外只注册一份 ToolDef,
	// handler 按轮询分派到某个 slot 自己的同名 handler。
	var poolHandlers []map[string]tools.Handler
	var poolRR atomic.Uint64
	if slots > 1 {
		names := make(map[string]bool, len(toolDefs))
		for _, req := range toolDefs {
			names[req.def.Name] = true
		}
		all := make([][]toolReq, 0, slots)
		all = append(all, toolDefs)
		for _, ex := range extraRegs {
			all = append(all, ex.toolDefs)
		}
		poolHandlers = make([]map[string]tools.Handler, 0, slots)
		for si, defs := range all {
			m := make(map[string]tools.Handler, len(defs))
			for _, r := range defs {
				if !names[r.def.Name] {
					closeRuntimes()
					runEffects(p.opts.Name, effects, context.Background())
					return nil, kernel.Wrap(kernel.CodeInvalid,
						fmt.Errorf("pool 槽位 %d 注册了主槽位没有的工具 %q", si, r.def.Name),
						"JS 插件 %s 的 pool 工具集不一致", p.opts.Name)
				}
				m[r.def.Name] = r.def.Handler
			}
			if len(m) != len(names) {
				closeRuntimes()
				runEffects(p.opts.Name, effects, context.Background())
				return nil, kernel.Wrap(kernel.CodeInvalid,
					fmt.Errorf("pool 槽位 %d 缺少主槽位的工具", si),
					"JS 插件 %s 的 pool 工具集不一致", p.opts.Name)
			}
			poolHandlers = append(poolHandlers, m)
		}
		// waterfall 也分给各槽位:池化的策略插件(例如 tool-result-cap)在并发
		// 工具收尾时不能全部排在一个 worker 后面,否则会超过监听器预算误报超时。
		// 各槽位由同一份无状态脚本装配,登记的处理器顺序、事件与选项必须一致。
		for i := range waterfalls {
			peers := make([]wfInvoke, 0, slots)
			peers = append(peers, waterfalls[i].invoke)
			for si, ex := range extraRegs {
				if len(ex.waterfalls) != len(waterfalls) {
					closeRuntimes()
					runEffects(p.opts.Name, effects, context.Background())
					return nil, kernel.Wrap(kernel.CodeInvalid,
						fmt.Errorf("pool 槽位 %d 的 waterfall 数量 %d 与主槽位 %d 不一致", si+1, len(ex.waterfalls), len(waterfalls)),
						"JS 插件 %s 的 pool waterfall 不一致", p.opts.Name)
				}
				peer := ex.waterfalls[i]
				want := waterfalls[i]
				if peer.event != want.event || peer.priority != want.priority ||
					peer.timeout != want.timeout || peer.bestEffort != want.bestEffort {
					closeRuntimes()
					runEffects(p.opts.Name, effects, context.Background())
					return nil, kernel.Wrap(kernel.CodeInvalid,
						fmt.Errorf("pool 槽位 %d 的 waterfall %q 与主槽位登记不一致", si+1, peer.event),
						"JS 插件 %s 的 pool waterfall 不一致", p.opts.Name)
				}
				peers = append(peers, peer.invoke)
			}
			waterfalls[i].invoke = spreadWaterfall(peers)
		}
	}

	// waterfall 先于普通监听器注册:中间件通常要包住整条链的其余部分。
	for _, req := range waterfalls {
		req := req
		onOpts := []kernel.OnOption{kernel.WithPriority(req.priority)}
		if req.timeout > 0 {
			onOpts = append(onOpts, kernel.WithTimeout(req.timeout))
		}
		ctx.OnWaterfall(req.event, func(lctx context.Context, _ *kernel.Context, input any, next kernel.Next) (any, error) {
			p.stats.waterfallCalls.Add(1)
			// 只有显式声明 best-effort 的提示词改写类监听器才允许在 worker 正忙时跳过;
			// 策略/门禁类(缺省 mandatory)绝不静默放行下游,忙时排队或按超时失败。
			if req.bestEffort && p.busy.Load() > 0 {
				p.stats.waterfallSkipped.Add(1)
				return next(input)
			}
			out, err := req.invoke(lctx, input, next)
			if err != nil {
				p.stats.waterfallErrors.Add(1)
				if kernel.IsCode(err, kernel.CodeTimeout) || errors.Is(err, context.DeadlineExceeded) {
					p.stats.waterfallTimeouts.Add(1)
				}
			}
			return out, err
		}, onOpts...)
	}

	// 提交顺序 = JS 调用顺序语义:先挂监听器,再注册服务,最后派发事件。
	// 反过来会让 JS 在 apply 里 emit 的事件打不到自己刚注册的处理器。
	for _, req := range ons {
		req := req
		ctx.On(req.event, func(lctx context.Context, _ *kernel.Context, args []any) (any, error) {
			var payload any
			switch len(args) {
			case 0:
			case 1:
				payload = args[0]
			default:
				payload = args
			}
			if _, err := req.invoke(lctx, payload); err != nil {
				return nil, err
			}
			return nil, nil
		})
	}
	// 后台监听:监听器只拷贝一次载荷就返回(内核默认 2s 上限装不下模型调用这种长任务),
	// 真正的处理由 taskRunner 在插件自己的运行时上执行(docs/ts-background.md)。
	// 只有真的注册了后台监听的插件才起调度协程,普通插件不付这份开销。
	var tasks *taskRunner
	if len(backgrounds) > 0 {
		tasks = newTaskRunner(ctx.Log().With("plugin", p.opts.Name))
	}
	for _, req := range backgrounds {
		req := req
		ctx.On(req.event, func(lctx context.Context, _ *kernel.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			payload, merr := json.Marshal(listenerPayload(args))
			if merr != nil {
				ctx.Log().Warn("JS 插件后台监听载荷无法序列化,已跳过",
					"plugin", p.opts.Name, "event", req.event, "err", merr)
				return nil, nil
			}
			tasks.submit(lctx, req.event, req.timeout, payload, func(tctx context.Context, pl any) (any, error) {
				// 后台任务同样占住 worker:best-effort 监听器在这期间应跳过。
				p.busy.Add(1)
				defer p.busy.Add(-1)
				return req.invoke(tctx, pl)
			})
			return nil, nil
		})
	}
	// 系统提示 section:注册进 prompts 引擎,随插件 fiber 卸载自动撤销。
	// 比 llm/request waterfall 更适合稳定说明——不占 JS 调用,子代理运行期间
	// 也不会因为同一运行时忙而超时。
	var promptsEngine *prompts.Engine
	if v, ok := ctx.TryService("prompts"); ok {
		promptsEngine, _ = v.(*prompts.Engine)
	}
	for _, req := range promptSecs {
		if promptsEngine == nil {
			runEffects(p.opts.Name, effects, context.Background())
			closeRuntimes()
			return nil, kernel.Wrap(kernel.CodeInvalid,
				fmt.Errorf("prompts 服务不可用:请挂载 seam-prompts"), "JS 插件 %s 注册提示 section 失败", p.opts.Name)
		}
		key := req.key
		if key == "" {
			key = p.opts.Name + "/" + req.title
		}
		sec := prompts.Section{
			Key: key, Title: req.title, Body: req.body,
			Order: req.order, Scope: prompts.ScopeSession,
		}
		if _, err := ctx.Effect("prompt/"+sec.Key, func() (kernel.Dispose, error) {
			return promptsEngine.Section(sec)
		}); err != nil {
			runEffects(p.opts.Name, effects, context.Background())
			closeRuntimes()
			return nil, kernel.Wrap(kernel.CodeInvalid, err, "JS 插件 %s 注册提示 section 失败", p.opts.Name)
		}
	}
	for _, req := range provides {
		value := any(req.value)
		if req.name == control.ServiceName {
			wrapped, werr := wrapControlService(req.value)
			if werr != nil {
				runEffects(p.opts.Name, effects, context.Background())
				closeRuntimes()
				return nil, kernel.Wrap(kernel.CodeInvalid, werr, "JS 插件 %s 提供 control 服务失败", p.opts.Name)
			}
			value = wrapped
		}
		if req.name == compactionServiceName {
			wrapped, werr := wrapCompactionService(req.value, p.opts.Name)
			if werr != nil {
				runEffects(p.opts.Name, effects, context.Background())
				closeRuntimes()
				return nil, kernel.Wrap(kernel.CodeInvalid, werr, "JS 插件 %s 提供 compaction 服务失败", p.opts.Name)
			}
			value = wrapped
		}
		if req.name == projectionServiceName {
			proj, werr := wrapProjectionService(req.value)
			if werr != nil {
				runEffects(p.opts.Name, effects, context.Background())
				closeRuntimes()
				return nil, kernel.Wrap(kernel.CodeInvalid, werr, "JS 插件 %s 提供投影服务失败", p.opts.Name)
			}
			if sessions == nil {
				runEffects(p.opts.Name, effects, context.Background())
				closeRuntimes()
				return nil, kernel.Wrap(kernel.CodeInvalid, fmt.Errorf("session 服务不可用:请挂载 seam-session"),
					"JS 插件 %s 注册投影失败", p.opts.Name)
			}
			disposeProj, rerr := sessions.Projections().Register(proj)
			if rerr != nil {
				runEffects(p.opts.Name, effects, context.Background())
				closeRuntimes()
				return nil, kernel.Wrap(kernel.CodeInvalid, rerr, "JS 插件 %s 注册投影 %q 失败", p.opts.Name, proj.Name())
			}
			// 投影随插件 fiber 卸载注销。
			if _, eerr := ctx.Effect("projection/"+proj.Name(), func() (kernel.Dispose, error) {
				return disposeProj, nil
			}); eerr != nil {
				_ = disposeProj(context.Background())
				runEffects(p.opts.Name, effects, context.Background())
				closeRuntimes()
				return nil, kernel.Wrap(kernel.CodeInvalid, eerr, "JS 插件 %s 注册投影失败", p.opts.Name)
			}
			continue
		}
		if _, perr := ctx.Provide(req.name, value); perr != nil {
			runEffects(p.opts.Name, effects, context.Background())
			closeRuntimes()
			return nil, kernel.Wrap(kernel.CodeInvalid, perr, "JS 插件 %s 提供服务 %q 失败", p.opts.Name, req.name)
		}
	}
	var toolDisposers []kernel.Dispose
	for _, req := range toolDefs {
		def := req.def
		if slots > 1 {
			name := def.Name
			def.Handler = func(tctx context.Context, call tools.CallInfo) (tools.Result, error) {
				h := poolHandlers[int(poolRR.Add(1)-1)%len(poolHandlers)][name]
				if h == nil {
					return tools.Result{Status: tools.StatusError,
						Content: []llm.Block{{Kind: llm.BlockText, Text: "pool: 没有槽位提供工具 " + name}}}, nil
				}
				return h(tctx, call)
			}
		}
		d, terr := toolsReg.Register(def)
		if terr != nil {
			for _, td := range toolDisposers {
				_ = td(context.Background())
			}
			runEffects(p.opts.Name, effects, context.Background())
			closeRuntimes()
			return nil, kernel.Wrap(kernel.CodeInvalid, terr, "JS 插件 %s 注册工具 %q 失败", p.opts.Name, req.def.Name)
		}
		toolDisposers = append(toolDisposers, d)
	}
	for _, req := range emits {
		ctx.EmitContext(actx, req.event, req.payload)
	}

	p.mu.Lock()
	p.rts = append([]*jsrt.Runtime{rt}, extraRuntimes...)
	p.kctx = ctx
	p.mu.Unlock()
	applyOK = true

	ctx.Log().Info("JS 插件已装配",
		"exports", rt.Exports(), "ons", len(ons), "backgrounds", len(backgrounds),
		"waterfalls", len(waterfalls), "effects", len(effects),
		"provides", len(provides), "emits", len(emits), "tools", len(toolDefs), "pool", slots, "result", res)
	return func(dctx context.Context) error {
		p.mu.Lock()
		r := p.rts
		p.rts = nil
		p.kctx = nil
		p.mu.Unlock()
		if len(r) == 0 {
			return nil
		}
		// 先取消后台任务(它会中断在跑的 JS 调用),再注销工具、跑清理、关运行时。
		if tasks != nil {
			tasks.close()
		}
		// 后台命令随插件卸载取消(与任务队列同寿命)。
		jobs.close()
		// 工具先注销,再跑 JS 清理,最后关闭运行时。
		var errs []error
		for i := len(toolDisposers) - 1; i >= 0; i-- {
			if err := toolDisposers[i](dctx); err != nil {
				errs = append(errs, err)
			}
		}
		errs = append(errs, runEffects(p.opts.Name, effects, dctx)...)
		for _, ex := range extraRegs {
			errs = append(errs, runEffects(p.opts.Name, ex.effects, dctx)...)
		}
		// 交互式子进程随插件卸载终止(包括还在运行的工具调用持有的会话)。
		shellSessions.closeAll()
		// 宿主模块实例随消费插件卸载释放。
		if cerr := hostSession.Close(dctx); cerr != nil {
			errs = append(errs, cerr)
		}
		for _, x := range r {
			if cerr := x.Close(dctx); cerr != nil {
				errs = append(errs, cerr)
			}
		}
		return errors.Join(errs...)
	}, nil
}

// Logs 返回 JS 侧 ctx.log 的输出(测试与诊断用)。
func (p *Plugin) Logs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, len(p.logs))
	copy(out, p.logs)
	return out
}

// scheduleReload 在 JS 运行时第一次损坏(ErrBroken)后,异步重载整个 bridge 插件。
// 每次重载都会重建 runtime、重跑 apply 并重新注册服务/监听器/工具。
// 重载带 200ms 延迟与每分钟 3 次的预算:坏插件不会把内核拖进热循环。
func (p *Plugin) scheduleReload(err error) {
	p.stats.runtimeBroken.Add(1)
	if !p.reloading.CompareAndSwap(false, true) {
		return
	}
	p.mu.Lock()
	kctx := p.kctx
	p.mu.Unlock()
	if kctx == nil || kctx.Fiber() == nil {
		p.stats.autoReloadFailures.Add(1)
		p.reloading.Store(false)
		return
	}
	now := time.Now()
	p.reloadMu.Lock()
	if p.reloadWindow.IsZero() || now.Sub(p.reloadWindow) > autoReloadWindow {
		p.reloadWindow = now
		p.reloads = 0
	}
	if p.reloads >= maxAutoReloadsPerMinute {
		p.reloadMu.Unlock()
		p.reloading.Store(false)
		p.stats.autoReloadFailures.Add(1)
		p.record("JS 插件运行时损坏,自动重载已达上限(每分钟 %d 次),停止重试: %v", maxAutoReloadsPerMinute, err)
		return
	}
	p.reloads++
	p.reloadMu.Unlock()
	p.record("JS 插件运行时损坏,稍后自动重载: %v", err)
	go func() {
		defer p.reloading.Store(false)
		timer := time.NewTimer(autoReloadDelay)
		defer timer.Stop()
		<-timer.C
		rctx, cancel := context.WithTimeout(context.Background(), applyTimeout)
		defer cancel()
		if rerr := kctx.Fiber().Reload(rctx); rerr != nil {
			p.stats.autoReloadFailures.Add(1)
			p.record("JS 插件自动重载失败: %v", rerr)
			return
		}
		p.stats.autoReloads.Add(1)
		p.record("JS 插件已自动重载")
	}()
}

// emitTo 处理 ctx.emit:apply 期间进暂存队列;运行期直接派发。
//
// 为什么运行期可以直接派发:事件是广播,总线自带锁、每个监听器有独立超时;
// 而 provide/on/effect/waterfall 会改服务表与监听器表,仍只允许在 apply 期间提交。
func (p *Plugin) emitTo(stage *stager, event string, payload any) error {
	if err := stage.emit(event, payload); err == nil {
		return nil
	}
	p.mu.Lock()
	ctx := p.kctx
	p.mu.Unlock()
	if ctx == nil {
		return fmt.Errorf("ctx.emit: 插件已卸载,事件未派发")
	}
	ctx.EmitContext(context.Background(), event, payload)
	return nil
}

// maxShellExecBytes 是单次 shell.exec 跨 JSON 边界的输出上限(stdout+stderr)。
const maxShellExecBytes = 256 << 10

// shellExecResult 是 ada:shell.exec 的结构化返回值。
//
// 字段名与 shell-helper 的 Details 保持接近;Mode/Backend 为空时表示
// 当前 shell 实现没有从 sandbox 回填 Facts(已知边界)。
type shellExecResult struct {
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exitCode"`
	Truncated  bool   `json:"truncated"`
	DurationMs int64  `json:"durationMs"`
	Enforced   bool   `json:"enforced"`
	Backend    string `json:"backend,omitempty"`
	Mode       string `json:"mode,omitempty"`
}

// toolResultFromJS 识别脚本工具返回的结构化结果:
// {status, content, details, terminate}。没有 status 的对象仍按旧契约转 JSON 文本。

// hostPathAbsolute 判断路径是不是「本来就是绝对路径」。
//
// ada:fs 的虚拟路径一律以 / 开头;Windows 盘符路径(C:\... 或 C:/...)不以 / 开头,
// 但它已经是绝对路径。若再补一次 /workspace,provider 会拿到 /workspace/C:\...
// 这种非法串(表现为 EINVALID「路径不能包含反斜杠」),技能作用域的只读白名单
// (宿主绝对路径)就会整条失效。
func hostPathAbsolute(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	return filepath.IsAbs(filepath.FromSlash(p))
}

// toolResultFromJS 把 JS 返回的结果转换成工具结果。
func toolResultFromJS(out any) (tools.Result, bool) {
	m, ok := out.(map[string]any)
	if !ok {
		return tools.Result{}, false
	}
	status, ok := m["status"].(string)
	if !ok || status == "" {
		return tools.Result{}, false
	}
	res := tools.Result{Status: tools.Status(status), Content: blocksFromJS(m["content"])}
	if d, ok := m["details"]; ok && d != nil {
		if b, err := json.Marshal(d); err == nil {
			res.Details = b
		}
	}
	if t, ok := m["terminate"].(bool); ok {
		res.Terminate = t
	}
	// 工具可以带用量(子代理、MCP 等);计入本轮总量与缓存命中率。
	if raw, ok := m["usage"]; ok && raw != nil {
		if body, err := json.Marshal(raw); err == nil {
			var usage llm.Usage
			if err := json.Unmarshal(body, &usage); err == nil &&
				(usage.InputTokens != 0 || usage.OutputTokens != 0 || usage.CacheRead != 0) {
				res.Usage = &usage
			}
		}
	}
	return res, true
}

// blocksFromJS 把脚本工具返回的 content 转成模型消息块。
func blocksFromJS(v any) []llm.Block {
	switch x := v.(type) {
	case string:
		if x == "" {
			return nil
		}
		return []llm.Block{{Kind: llm.BlockText, Text: x}}
	case []any:
		out := make([]llm.Block, 0, len(x))
		for _, item := range x {
			switch it := item.(type) {
			case string:
				if it != "" {
					out = append(out, llm.Block{Kind: llm.BlockText, Text: it})
				}
			case map[string]any:
				kind := llm.BlockText
				if k, ok := it["kind"].(string); ok && k != "" {
					kind = llm.BlockKind(k)
				}
				text, _ := it["text"].(string)
				block := llm.Block{Kind: kind, Text: text}
				// 透传资源块与展示元数据:ada:tools.invoke 会把内层工具的结果原样
				// 交回脚本,丢掉这些字段会让图片/附件类工具的返回失真。
				if resource, ok := it["resource"].(string); ok {
					block.Resource = resource
				}
				if mime, ok := it["mimeType"].(string); ok {
					block.MimeType = mime
				}
				if rawMeta, ok := it["meta"].(map[string]any); ok && len(rawMeta) > 0 {
					meta := make(map[string]string, len(rawMeta))
					for k, v := range rawMeta {
						if s, ok := v.(string); ok {
							meta[k] = s
						}
					}
					block.Meta = meta
				}
				out = append(out, block)
			}
		}
		return out
	}
	return nil
}

func (p *Plugin) record(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	p.mu.Lock()
	p.logs = append(p.logs, msg)
	p.mu.Unlock()
	if p.opts.Logf != nil {
		p.opts.Logf("%s", msg)
	}
}
