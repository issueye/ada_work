// Package mmnode 是「只跑 TS 的迷你运行时」的宿主实现。
//
// 它不引入新引擎、不引入 Node:脚本仍由 compile 降级、由 jsrt 在进程内执行。
// 本包补的是**程序语义**——入口形状、argv/cwd、console、退出码、从磁盘装载源码、
// 以及一个不进 agent 内核的本地宿主(机制来自 pluginhost 的
// Bus/pluginhost.Session/Exec,mmnode 只做适配层,见 host.go)。
//
// 边界(见 docs/mmnode-design.md):
//   - 默认只给 node:*,一个 ada:* 都不注册(文件走 node:fs);
//     ada:* 只有经 Options.HostModules / --allow-host 显式 opt-in
//     才开放(当前只有纯机制模块 env);
//   - 默认 Mode=LoopResident + ExitPolicy=ExitRequest,否则 process.exit 不成立;
//   - 不做沙箱:默认值按「跑自己的代码」给,收紧靠 CLI flag。
package mmnode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// 退出码约定(与 ada CLI 的 0/1/2 对齐并扩展)。
const (
	// ExitOK 是 main 结算且没有失败标记时的退出码。
	ExitOK = 0
	// ExitFailed 是编译失败、运行时异常或未处理拒绝的退出码。
	ExitFailed = 1
	// ExitUsage 是用法错误。
	ExitUsage = 2
	// ExitTimeout 是 --timeout 打断调用(墙钟,等待也计入)。
	ExitTimeout = 124
	// ExitCPUBudget 是 CPU 忙碌预算超限被看门狗终止(等待不计入)。
	// 与 124 分开:shell/CI 要能区分「等太久」与「烧太多 CPU」。
	ExitCPUBudget = 125
	// ExitInterrupted 是 SIGINT。
	ExitInterrupted = 130
	// ExitTerminated 是 SIGTERM。
	ExitTerminated = 143
)

// 默认配额。与 node-runtime-design.md 的示例一致,可按 flag 覆盖。
const (
	DefaultMemoryBytes    = 256 << 20
	DefaultStartupTimeout = 30 * time.Second
	// DefaultCPUBudget 是单次调用(及启动/后台回调)的忙碌时间预算。
	// 与 IPC 单请求墙钟预算同量级(30s);等待型长任务不受影响,
	// 长计算脚本用 --cpu-budget 调大或关掉(0 表示不限)。
	DefaultCPUBudget = 30 * time.Second
)

// Options 描述一次 mmnode 运行。
//
// 零值仍是可用的:Root 取进程 cwd、Permissions 走 defaultPermissions。
// 调用方(CLI 或嵌入宿主)只需要关心自己要改的字段。
type Options struct {
	// Root 是 FS 权限的宿主真实根,同时也是模块解析的 AbsWorkingDir。
	// 空表示进程当前目录(「像 node」)。脚本看到的是 Permissions.FS.Mount。
	Root string
	// Entry 是入口文件,相对 Root 解析(也接受绝对路径)。必填。
	Entry string
	// Mount 是脚本看到的虚拟根,空表示 /workspace。
	Mount string
	// Cwd 是相对路径基准,空表示挂载点。
	Cwd string

	// Args 是脚本参数,等价 process.argv[2:]。argv[0]/argv[1] 由本包补齐。
	Args []string
	// Config 是 apply(ctx, config) 的配置;只有插件兼容模式会用到。
	Config map[string]any

	// Permissions 是文件/网络/子进程/环境变量的能力白名单。
	// 零值时用 DefaultPermissions():可写、env 全开、child 关闭、网络直连。
	Permissions jsrt.Permissions
	// Limits 是资源限制;MemoryBytes/StartupTimeout/CPUBudget 为零时用
	// 默认值(256MiB/30s/30s)。CPUBudget 为负表示不限(CLI 的
	// --cpu-budget 0 翻译成负值,免得与「未设置」混淆)。
	Limits jsrt.Limits
	// SourceMap 控制是否生成 sourcemap(默认 true:堆栈要能映射回 .ts)。
	SourceMap bool
	// TsconfigRaw 透传给 esbuild 的 tsconfig 片段(装饰器、useDefineForClassFields)。
	TsconfigRaw string
	// Stdin 是 process.stdin 的来源;nil 表示**不提供** stdin(设计 §4.4 的 P2 项)。
	//
	// 为什么不直接读 os.Stdin:serve 模式下 stdin 是 IPC 帧的通道,绝不能当成脚本文本输入;
	// 由调用方(CLI)决定要不要给,mmnode 只负责把它包装成异步读。
	Stdin io.Reader
	// ListOnly 装配完就返回,不执行 main/apply(供 `--list-tools`/`--list-services`)。
	// 它不影响脚本顶层,也不改变权限:列清单不是另一种运行模式。
	ListOnly bool
	// Watch 打开 `--watch`:每次跑完等依赖图变化再跑,直到 ctx 结束(ADR 0029)。
	// 默认关闭:它只服务本地开发,批处理与 serve 不该继承这个行为。
	Watch bool
	// WatchInterval 是 mtime 采样间隔;零值 200ms,范围被收进 [50ms, 5s](ADR 0029)。
	WatchInterval time.Duration
	// OnRerun 在每次「检测到变更、准备重跑」时调用一次(CLI 用它打印提示)。
	OnRerun func()
	// Cache 打开产物缓存(设计 §4.6):命中时跳过逐文件编译,直接读 `compile.ParseArtifact`;
	// 有第三方依赖时仍要先 bundle 才能算 key(依赖 digest 进 key),缓存省的是编译与落盘往返。
	// 默认关闭:缓存是开发体验项,不该在「同一份脚本、不同权限」的调用里悄悄生效——
	// 调用方显式打开它,才说明它接受「同一份源码 + 同一组选项 → 同一份产物」。
	Cache bool

	// Logf 接收 ctx.log 与运行时诊断;nil 表示丢弃。
	Logf func(format string, args ...any)
	// Print 接收 console 的结构化输出:stream 是 "out" 或 "err"。
	// nil 时 console 退到 Logf(不丢输出,但不分流)。
	Print func(stream, text string)
	// OnEvent 接收权限拒绝、未处理拒绝等事件;可从任意 goroutine 调用。
	OnEvent func(jsrt.Event)
	// KeepAlive 让 main 结算后不退出,转去等 process.exit 或调用方取消。
	// 这是「脚本里起服务」的开关;零值(默认)表示 main 结算即结束。
	KeepAlive bool
	// ForPlugin 剥掉程序专用表面,让产物能直接当插件 artifact(见设计 §4.12)。
	//
	// 它只影响生成的合成入口,不影响用户源码:同一份 TS 先 `mmnode run` 本地跑、
	// 再 `--for-plugin` 打进插件,两处行为一致。
	ForPlugin bool

	// Modules 是额外注入给脚本的模块源码(模块名 → JS 源码);`mmnode serve` 用它挂
	// `mmnode:ipc`。程序模式为空,所以脚本在 run 下 import "mmnode:ipc" 会链接失败
	// (设计 §4.11:去掉 IPC 帧的语义,程序模式不该假装自己是服务)。
	Modules map[string]string
	// Invoke 是这些注入模块的宿主调用口(方法名 + JSON → JSON 文本)。
	// serve 模式把它接到父子通道;程序模式为 nil(此时 __adaHost.invoke 不存在)。
	Invoke func(ctx context.Context, method, argsJSON string) (string, error)
	// OnService 在脚本注册服务时回调一次(serve 模式据此把 mmnode:ipc 的
	// handle(name, fn) 接成可派发的帧处理函数)。返回 error 会让注册失败。
	OnService func(name string, svc *jsrt.Service) error
	// HostModules 是显式开放的 ada:* 宿主命名空间(opt-in):
	// nil/空表示一个都不给(默认行为);列出的命名空间才注入 shim
	// 并过 dispatch 门禁。mmnode 注册表里只有纯机制模块(env),
	// 未知命名空间装配期报错;"*" 表示开放全部已注册命名空间。
	// CLI 对应 --allow-host <ns,...>。
	HostModules []string
}

// Result 是一次运行的结果。
type Result struct {
	// ExitCode 是进程应当使用的退出码。
	ExitCode int
	// Entry 是入口文件的虚拟路径(/workspace/...)。
	Entry string
	// Exports 是入口模块的导出名(排序),用于诊断。
	Exports []string
	// Artifact 是这次运行实际装配的产物,可用于 `build` 与缓存。
	Artifact *compile.Artifact
	// Services 是装配期已提供的服务名(排序),供 `--list-services`。
	Services []string
	// Tools 是装配期已注册的工具名(排序),供 `--list-tools`。
	Tools []string
	// Err 是导致非零退出码的错误(退出请求时为 nil)。
	Err error
}

// Run 编译并执行一个 TS 脚本,返回退出码。
//
// 它自己不动进程:调用方(CLI)拿 ExitCode 去 os.Exit。ctx 取消会中断脚本,
// 但**不会**让运行时复活——Resident 下中断即损坏,这正是设计里接受的代价。
func Run(ctx context.Context, opts Options) (Result, error) {
	art, entry, err := BuildArtifact(opts)
	if err != nil {
		return Result{ExitCode: ExitFailed, Err: err}, err
	}
	return runArtifact(ctx, opts, art, entry)
}

// runArtifact 是 Run 的后半段:装配运行时、分派入口、收退出码。
func runArtifact(ctx context.Context, opts Options, art *compile.Artifact, entry string) (Result, error) {
	res := Result{Entry: entry, Artifact: art, ExitCode: ExitOK}

	rt, host, effects, err := assemble(ctx, opts, art, entry)
	if err != nil {
		// 装配期失败也可能是顶层烧 CPU 超限:退出码要能区分(125)。
		res.ExitCode, res.Err = exitCodeOf(err), err
		return res, err
	}
	res.Exports = rt.Exports()
	if opts.ListOnly {
		// 列清单不是另一种运行模式:清单来自 apply(注册在这一步),但 main 不执行 ——
		// 「看一眼有什么工具」不该顺带把程序跑起来。
		if hasExport(res.Exports, "apply") {
			cfg := opts.Config
			if cfg == nil {
				cfg = map[string]any{}
			}
			if _, applyErr := rt.CallWithHost(ctx, "apply", cfg); applyErr != nil {
				_ = effects.Close(ctx)
				_ = rt.Close(context.Background())
				res.ExitCode, res.Err = exitCodeOf(applyErr), applyErr
				return res, res.Err
			}
			res.Services = host.serviceNames()
			res.Tools = host.toolNames()
		}
		effectErrs := effects.Close(ctx)
		closeErr := rt.Close(context.Background())
		res.Err = firstErr(closeErr, joinErrs(effectErrs))
		if res.Err != nil {
			res.ExitCode = ExitFailed
		}
		return res, res.Err
	}

	code, callErr := dispatch(ctx, rt, opts, res.Exports)
	// 清单在入口执行之后再读:注册发生在 apply 里(诊断与 --list-* 都依赖这一点)。
	res.Services = host.serviceNames()
	res.Tools = host.toolNames()
	// 先跑清理(逆序),再关运行时:清理里可能还要用 node:fs 与 ctx.emit。
	effectErrs := effects.Close(ctx)
	closeErr := rt.Close(context.Background())
	// 关掉之后再读一次 Wait:process.exit 的退出码存在运行的 exitErr 里,
	// 只有 Close 唤醒了 done 才读得到(Writer 也是「谁先关谁说了算」)。
	waitErr := rt.Wait(context.Background())

	res.Err = firstErr(callErr, closeErr, joinErrs(effectErrs))
	res.ExitCode = pickExitCode(code, waitErr, res.Err)
	return res, res.Err
}

// assemble 把「程序语义」翻译成一次 jsrt 装配:主机、注入模块、权限、配额。
// run 与 serve 两个入口共用它,两处的能力面因此不会漂移。
func assemble(ctx context.Context, opts Options, art *compile.Artifact, entry string) (*jsrt.Runtime, *localHost, *pluginhost.Bus, error) {
	host, err := newHost(opts)
	if err != nil {
		return nil, nil, nil, err
	}
	effects := host.bus
	// ada:* shim 只注入 HostModules 显式开放的命名空间(session 已裁剪);
	// 与调用方 Modules 同名冲突时报错,不静默覆盖——谁的模块生效
	// 不能取决于合并顺序。
	modules := make(map[string]string, len(opts.Modules))
	for name, src := range opts.Modules {
		modules[name] = src
	}
	for name, src := range host.session.Modules() {
		if _, exists := modules[name]; exists {
			effects.Close(context.Background())
			return nil, nil, nil, fmt.Errorf("mmnode: 模块 %q 与 --allow-host 注入的宿主模块冲突,请去掉其一", name)
		}
		modules[name] = src
	}
	rt, err := jsrt.New(ctx, jsrt.Options{
		Artifact:           art,
		Mode:               jsrt.LoopResident,
		ExitPolicy:         jsrt.ExitRequest,
		Permissions:        permissionsOf(opts),
		Limits:             limitsOf(opts),
		DisableDynamicCode: true,
		Logf:               opts.Logf,
		Print:              host.print,
		OnEvent:            host.onEvent,
		Host:               host.host(),
		ModuleSources:      modules,
		Invoke:             opts.Invoke,
		// import() 从 Artifact 解析(设计 §4.6 的 P2 项):动态导入不绕过装载规则,
		// 仍然只有 Artifact 里的相对路径;说明符在产物之外时 reject 并给出来源。
		Importer: jsrt.NewArtifactImporter(art),
		// __adaProcess 是「程序语义」的注入点:process.js 缺省值与插件宿主完全一致。
		Globals: map[string]any{"__adaProcess": processInfo(opts, entry)},
	})
	if err != nil {
		effects.Close(context.Background())
		return nil, nil, nil, err
	}
	return rt, host, effects, nil
}

// dispatch 调用入口并返回脚本自己给出的退出码。
//
// 顺序很重要:先看 main(程序语义),再看 apply(插件兼容),都没有就认为顶层已经是全部。
//
// 退出码优先级与 Node 一致:process.exit(n) 最高(走 ExitRequest),
// 其次 main 的返回值,最后 0。
//
// KeepAlive 时 main 结算**不**代表进程结束:转去等 process.exit 或调用方取消,
// 这是「脚本里起服务」的开关。不 KeepAlive 时 main 结算即结束 —— 这是设计里
// 明确接受的取舍(见 docs/mmnode-design.md §3 G5:常驻循环没有空闲退出)。
func dispatch(ctx context.Context, rt *jsrt.Runtime, opts Options, exports []string) (int, error) {
	callCtx, cancel := callContext(ctx, opts)
	defer cancel()

	var (
		out any
		err error
	)
	switch {
	case hasExport(exports, "main"):
		out, err = rt.CallWithHost(callCtx, "main", opts.Args)
	case hasExport(exports, "apply"):
		cfg := opts.Config
		if cfg == nil {
			cfg = map[string]any{}
		}
		out, err = rt.CallWithHost(callCtx, "apply", cfg)
	}
	if err != nil {
		// 入口没跑完:不该再等常驻循环(它只会等到超时)。
		//
		// 错误文本来自 jsrt,但「超时还是被取消」只能从调用 ctx 读:Resident 的取消路径
		// 把 ctx 错误包成了 ErrBroken(见 jsrt.callResident),信号与 --timeout 在那层
		// 已经分辨不出来。这里补回原始原因,退出码才分得清 124/130。
		if errors.Is(err, jsrt.ErrCPUBudgetExceeded) {
			// CPU 超限与墙钟超时是两种死法:不套 ctx 的原因,免得退出码变 124。
			return 0, err
		}
		if ctxErr := callCtx.Err(); ctxErr != nil {
			return 0, fmt.Errorf("%w: %w", ctxErr, err)
		}
		return 0, err
	}
	if opts.KeepAlive {
		// main 结算只是「初始化完成」。process.exit 的 requestExit 会 Close,
		// 从而唤醒 Wait;没有 exit 就一直等到 --timeout 或信号。
		if waitErr := rt.Wait(ctx); waitErr != nil {
			return 0, waitErr
		}
	}
	return asExitCode(out), nil
}

// asExitCode 把入口的返回值翻译成退出码:数字即退出码,其余一律 0。
//
// 为什么不用合成入口导出的 __mmnodeExitCode():多一个导出名就多一份需要维护的
// 表面,而 main 的返回值本来就该承载这件事(与 Node 的 main 约定一致)。
func asExitCode(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		if n == float64(int(n)) {
			return int(n)
		}
	case nil:
		return ExitOK
	}
	return ExitOK
}

// pickExitCode 合并三个来源:process.exit 的退出码 > main 的返回值 > 0。
func pickExitCode(mainCode int, waitErr, runErr error) int {
	var exit *jsrt.ExitError
	if errors.As(waitErr, &exit) {
		return exit.Code
	}
	if runErr != nil {
		return exitCodeOf(runErr)
	}
	if waitErr != nil {
		// Wait 也能带回非退出请求的原因(后台回调 CPU 超限):不能吞成 0。
		return exitCodeOf(waitErr)
	}
	return mainCode
}

// callContext 给入口调用套上 --timeout;零值表示不限(只跟随父 ctx)。
func callContext(ctx context.Context, opts Options) (context.Context, context.CancelFunc) {
	if opts.Limits.CallTimeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, opts.Limits.CallTimeout)
}

// BuildArtifact 装载并编译入口,返回产物与入口的虚拟路径。
//
// 它单独导出是因为 `mmnode build` 与 `mmnode check` 都需要产物而不需要运行。
func BuildArtifact(opts Options) (*compile.Artifact, string, error) {
	root, err := absRoot(opts.Root)
	if err != nil {
		return nil, "", err
	}
	files, err := locateEntry(root, opts.Entry, mountOf(opts))
	if err != nil {
		return nil, "", err
	}
	got, err := collectSources(root, files, opts)
	if err != nil {
		return nil, "", err
	}
	precompiled, deps, err := bundleDeps(root, got.bare, opts)
	if err != nil {
		return nil, "", err
	}
	var cachePath string
	if opts.Cache {
		cachePath = cacheFilePath(root, cacheKey(opts, files.rel, got.sources, deps))
		if art, ok := loadCachedArtifact(cachePath); ok {
			return art, files.vpath, nil
		}
	}
	art, err := compileWith(opts, files.rel, got.sources, precompiled, deps)
	if err != nil {
		return nil, "", err
	}
	if opts.Cache {
		// 缓存写失败不该让脚本跑不起来:它只是开发体验,不是正确性的一环。
		if err := storeCachedArtifact(cachePath, art); err != nil && opts.Logf != nil {
			opts.Logf("缓存写入失败(%s): %v", cachePath, err)
		}
	}
	return art, files.vpath, nil
}

// compileWith 组装合成入口并交给 compile.BuildWithDeps(无依赖时与 Build 等价)。
//
// 合成入口存在两个理由:console 必须先于用户代码定义(否则模块顶层就调不到),
// 以及给程序和插件两种形态一个共同的文件名(Artifact.Entry 必须真实存在于 Files)。
func compileWith(opts Options, userEntry string, sources, precompiled map[string]string, deps []compile.Dependency) (*compile.Artifact, error) {
	if opts.ForPlugin {
		// 插件产物不能依赖 mmnode:*:插件宿主不注册它们(设计 §4.12)。这里提前失败,
		// 而不是让装配期在 Link 阶段报一句「无法解析 mmnode:ipc」。
		for name, src := range sources {
			if strings.Contains(src, "\"mmnode:") {
				return nil, fmt.Errorf("mmnode: %s 引用了 mmnode:* 模块;插件产物里不可用(它们只在 serve/嵌入模式注册)", name)
			}
		}
	}
	sources[globalsFile] = globalsSource()
	sources[entryFile] = entrySource(userEntry, opts.ForPlugin)
	return compile.BuildWithDeps(moduleID(userEntry), entryFile, sources, precompiled, deps, compile.Options{
		SourceMap:   opts.SourceMap,
		TsconfigRaw: opts.TsconfigRaw,
	})
}

// moduleID 用入口名做 Artifact.ID:它不是身份,只是诊断里显示的名字。
func moduleID(userEntry string) string {
	return strings.TrimSuffix(filepath.ToSlash(userEntry), filepath.Ext(userEntry))
}

func hasExport(exports []string, name string) bool {
	for _, e := range exports {
		if e == name {
			return true
		}
	}
	return false
}

// exitCodeOf 把各种结局映射成退出码。
//
// 顺序有讲究:Resident 的取消路径返回来的是 `ErrBroken`(它包装了 ctx 错误,
// 见 jsrt.callResident),所以必须先认「运行时损坏 + 调用被取消」再认一般错误,
// 否则 `--timeout` 会静默退化成 1(shell 与 CI 分不清「超时」与「脚本报错」)。
func exitCodeOf(err error) int {
	if err == nil {
		return ExitOK
	}
	var exit *jsrt.ExitError
	if errors.As(err, &exit) {
		return exit.Code
	}
	if errors.Is(err, jsrt.ErrCPUBudgetExceeded) {
		return ExitCPUBudget
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ExitTimeout
	}
	if errors.Is(err, context.Canceled) {
		return ExitInterrupted
	}
	// 运行时损坏:多半是取消后 JS 没收尾。用超时还是中断,看调用方给的 ctx。
	if errors.Is(err, jsrt.ErrBroken) {
		return ExitFailed
	}
	return ExitFailed
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func joinErrs(errs []error) error {
	switch len(errs) {
	case 0:
		return nil
	case 1:
		return errs[0]
	}
	return errors.Join(errs...)
}

// absRoot 归一化 Root:「像 node」即默认进程当前目录。
func absRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		root = "."
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("mmnode: Root %q 无法解析: %w", root, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("mmnode: Root 不可用: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("mmnode: Root 不是目录: %s", abs)
	}
	return abs, nil
}

// mountOf 返回脚本看到的虚拟挂载点。
func mountOf(opts Options) string {
	if strings.TrimSpace(opts.Mount) == "" {
		return "/workspace"
	}
	return opts.Mount
}

// processInfo 是注入给 process.js 的纯数据。
//
// argv[0] 是虚拟可执行名,argv[1] 是入口的虚拟路径,与 Node 的 argv 形状一致;
// execPath 同样是虚拟值:脚本不需要知道宿主的绝对路径。
func processInfo(opts Options, entryVPath string) map[string]any {
	argv := []any{virtualExecPath, entryVPath}
	for _, a := range opts.Args {
		argv = append(argv, a)
	}
	return map[string]any{
		"argv":     argv,
		"execPath": virtualExecPath,
		"cwd":      cwdOf(opts),
	}
}

// cwdOf 返回 process.cwd() 的取值:在挂载点下,与 node:fs 的 Cwd 同源。
func cwdOf(opts Options) string {
	if c := strings.TrimSpace(opts.Cwd); c != "" {
		return c
	}
	return mountOf(opts)
}
