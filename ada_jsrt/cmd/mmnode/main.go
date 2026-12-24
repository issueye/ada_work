// 命令 mmnode:只跑 TS 的迷你运行时。
//
//	mmnode run   <script.ts> [flags] [-- args...]   把脚本当程序跑
//	mmnode check <script.ts> [flags]                只编译 + 规范体检
//	mmnode build <script.ts> -o app.json [flags]    产出可当插件 artifact 的产物
//	mmnode version                                  版本
//
// 它只做参数解析与输出:装载/编译/运行都在 mmnode 包,权限默认值也由那边决定,
// 这样 CLI 与嵌入宿主不会有两套行为。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/issueye/ada_jsrt/jsrt"
	"github.com/issueye/ada_jsrt/mmnode"
)

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(mmnode.ExitUsage)
	}
	code := run(os.Args[1], os.Args[2:], os.Stdout, os.Stderr)
	os.Exit(code)
}

// run 分发子命令并返回退出码;CLI 不直接 os.Exit,便于测试整条路径。
func run(cmd string, argv []string, stdout, stderr io.Writer) int {
	var err error
	switch cmd {
	case "run":
		return cmdRun(argv, stdout, stderr)
	case "check":
		return cmdCheck(argv, stdout, stderr)
	case "serve":
		return cmdServe(argv, stderr)
	case "build":
		return cmdBuild(argv, stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, "mmnode 0.1.0")
	case "help", "-h", "--help":
		usage(stdout)
	default:
		fmt.Fprintf(stderr, "未知命令 %q\n", cmd)
		usage(stderr)
		return mmnode.ExitUsage
	}
	if err == nil {
		return mmnode.ExitOK
	}
	var ue usageErr
	if errors.As(err, &ue) {
		fmt.Fprintln(stderr, err)
		usage(stderr)
		return mmnode.ExitUsage
	}
	reportError(stderr, err)
	return mmnode.ExitFailed
}

// usageErr 标记用法错误:退出码 2,与编译/运行错误(1)区分。
type usageErr struct{ msg string }

func (e usageErr) Error() string { return e.msg }

func usageErrorf(format string, args ...any) error {
	return usageErr{fmt.Sprintf(format, args...)}
}

// prelude 是三个子命令共用的参数。
type prelude struct {
	script       string
	args         []string
	root         string
	mount        string
	cwd          string
	readOnly     bool
	deny         []string
	env          string
	allowRun     string
	allowHost    string
	noNet        bool
	allowNet     string
	maxMem       string
	startup      string
	timeout      string
	cpuBudget    string
	config       string
	keep         bool
	cache        bool
	watch        bool
	watchInt     string
	listTools    bool
	listServices bool
	verbose      bool
}

// registerPrelude 把共用 flag 注册到 fs 上。
//
// 之所以不每个子命令各写一份:权限 flag 只该有一处定义,漏一个就会出现
// 「check 能过、run 报错」这种解释不清的差异。
func registerPrelude(p *prelude, fs *flag.FlagSet) {
	fs.StringVar(&p.root, "root", "", "文件根 = FS.Root(默认进程 cwd)")
	fs.StringVar(&p.mount, "mount", "", "脚本看到的挂载点(默认 /workspace)")
	fs.StringVar(&p.cwd, "cwd", "", "相对路径基准(默认挂载点)")
	fs.BoolVar(&p.readOnly, "read-only", false, "只读工作区")
	fs.Func("deny", "额外拒绝的路径 glob(可重复)", func(v string) error {
		p.deny = append(p.deny, v)
		return nil
	})
	fs.StringVar(&p.env, "env", "", "收窄 process.env 白名单(逗号分隔)")
	fs.StringVar(&p.allowRun, "allow-run", "", "允许执行的程序(逗号分隔)")
	fs.StringVar(&p.allowHost, "allow-host", "", "显式开放的 ada:* 宿主命名空间(逗号分隔,当前只有 env;默认一个都不给)")
	fs.BoolVar(&p.noNet, "deny-net", false, "禁止出站网络")
	fs.StringVar(&p.allowNet, "allow-net", "", "出站目标白名单(逗号分隔)")
	fs.StringVar(&p.maxMem, "max-memory", "", "JS 堆上限(如 256MiB)")
	fs.StringVar(&p.startup, "startup-timeout", "", "启动(含顶层 await)上限")
	fs.StringVar(&p.timeout, "timeout", "", "单次调用上限(墙钟),0 表示不限")
	fs.StringVar(&p.cpuBudget, "cpu-budget", "", "单次调用 CPU 忙碌预算(默认 30s,0 表示不限;等待不计)")
	fs.StringVar(&p.config, "config", "", "apply(ctx, config) 的配置(JSON 文本或 @文件)")
	fs.BoolVar(&p.keep, "keep-alive", false, "main 结算后继续运行,直到 process.exit 或信号")
	fs.BoolVar(&p.cache, "cache", false, "复用 .mmnode/cache 里的编译产物(同一输入 → 同一产物)")
	fs.BoolVar(&p.watch, "watch", false, "文件变化重跑(ADR 0029:按 mtime 采样,默认 200ms)")
	fs.StringVar(&p.watchInt, "watch-interval", "", "采样间隔(50ms–5s,默认 200ms)")
	fs.BoolVar(&p.listTools, "list-tools", false, "只装配并打印 ctx.tool 注册的工具名,不执行 main/apply")
	fs.BoolVar(&p.listServices, "list-services", false, "只装配并打印 ctx.provide 注册的服务名,不执行 main/apply")
	fs.BoolVar(&p.verbose, "v", false, "打印装载与产物信息到 stderr")
}

// parsePrelude 解析共用参数:脚本路径是第一个位置参数,`--` 之后全部交给脚本。
func parsePrelude(fs *flag.FlagSet, argv []string, p *prelude) error {
	host, scriptArgs := splitArgs(argv)
	p.args = scriptArgs
	if err := fs.Parse(reorderFlags(host, fs)); err != nil {
		return usageErrorf("%v", err)
	}
	if p.args == nil {
		p.args = []string{}
	}
	if fs.NArg() == 0 {
		return usageErrorf("缺少脚本路径")
	}
	p.script = fs.Arg(0)
	if fs.NArg() > 1 {
		return usageErrorf("多余的参数 %q(脚本参数请放在 -- 之后)", fs.Args()[1:])
	}
	return nil
}

// splitArgs 把 argv 切成「宿主 flag」与「脚本参数」。
//
// `--` 之后的全部属于脚本:脚本不该看到宿主的 flag。
func splitArgs(argv []string) (host, script []string) {
	for i, a := range argv {
		if a == "--" {
			return argv[:i], argv[i+1:]
		}
	}
	return argv, nil
}

// reorderFlags 把「位置参数 + flag」混排重排成 flag 在前。
//
// flag 包遇到首个非 flag 参数就停止解析,而脚本路径与 flag 是允许混排的;
// 布尔 flag 不能吞后面的位置参数,否则 `run -v script.ts` 会把路径当成值。
func reorderFlags(args []string, fs *flag.FlagSet) []string {
	var flags, rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" || a == "--" {
			rest = append(rest, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			name = name[:eq]
		}
		if f := fs.Lookup(name); f != nil && isBoolFlag(f) {
			flags = append(flags, a)
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			flags = append(flags, a, args[i+1])
			i++
			continue
		}
		flags = append(flags, a)
	}
	return append(flags, rest...)
}

// isBoolFlag 报告该 flag 是否不需要取值。
func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// options 把命令行翻译成 mmnode.Options。
func (p prelude) options() (mmnode.Options, error) {
	opts := mmnode.Options{
		Root:      p.root,
		Entry:     p.script,
		Mount:     p.mount,
		Cwd:       p.cwd,
		Args:      p.args,
		KeepAlive: p.keep,
		Cache:     p.cache,
		Watch:     p.watch,
		ListOnly:  p.listTools || p.listServices,
	}
	if p.allowHost != "" {
		opts.HostModules = splitList(p.allowHost)
	}
	if p.timeout != "" {
		d, err := parseDuration(p.timeout)
		if err != nil {
			return opts, usageErrorf("--timeout: %v", err)
		}
		opts.Limits.CallTimeout = d
	}
	if p.cpuBudget != "" {
		d, err := parseDuration(p.cpuBudget)
		if err != nil {
			return opts, usageErrorf("--cpu-budget: %v", err)
		}
		if d < 0 {
			return opts, usageErrorf("--cpu-budget 不能为负(0 表示不限)")
		}
		if d == 0 {
			// 0 是「显式不限」:翻译成负值哨兵,免得被 limitsOf 当未设置填默认。
			d = -1
		}
		opts.Limits.CPUBudget = d
	}
	if p.startup != "" {
		d, err := parseDuration(p.startup)
		if err != nil {
			return opts, usageErrorf("--startup-timeout: %v", err)
		}
		opts.Limits.StartupTimeout = d
	}
	if p.maxMem != "" {
		n, err := parseBytes(p.maxMem)
		if err != nil {
			return opts, usageErrorf("--max-memory: %v", err)
		}
		opts.Limits.MemoryBytes = n
	}
	if p.watchInt != "" {
		d, err := parseDuration(p.watchInt)
		if err != nil {
			return opts, usageErrorf("--watch-interval: %v", err)
		}
		opts.WatchInterval = d
	}
	if p.config != "" {
		cfg, err := loadConfig(p.config)
		if err != nil {
			return opts, err
		}
		opts.Config = cfg
	}
	opts.Permissions = p.permissions()
	return opts, nil
}

// permissions 把权限 flag 翻译成 jsrt.Permissions。
//
// 只有用户显式给了相关 flag 时才构造:否则留零值,由 mmnode 的 DefaultPermissions
// 决定(默认值只在 defaults.go 维护一份)。
func (p prelude) permissions() jsrt.Permissions {
	perms := jsrt.Permissions{}
	if p.readOnly || len(p.deny) > 0 {
		access := jsrt.FSReadWrite
		if p.readOnly {
			access = jsrt.FSReadOnly
		}
		perms.FS = jsrt.FSPermission{
			Enabled: true,
			Root:    p.root,
			Mount:   p.mount,
			Cwd:     p.cwd,
			Access:  access,
			Deny:    append([]string{}, p.deny...),
		}
	}
	if p.env != "" {
		perms.Env = jsrt.EnvPermission{Allow: splitList(p.env), Set: true}
	}
	if p.allowRun != "" {
		perms.Child = jsrt.ChildPermission{Enabled: true, Allow: splitList(p.allowRun)}
	}
	if p.noNet {
		// 「显式启用但白名单为空」= 全部拒绝(NetPermission 的既有语义)。
		perms.Net = jsrt.NetPermission{Enabled: true}
	} else if p.allowNet != "" {
		perms.Net = jsrt.NetPermission{Enabled: true, Outbound: true, Allow: splitList(p.allowNet)}
	}
	return perms
}

// splitList 拆分逗号分隔的清单,去掉空项。
func splitList(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// cmdRun 跑一个脚本:接受信号、日志走 stderr、按脚本的退出码结束。
func cmdRun(argv []string, stdout, stderr io.Writer) int {
	var p prelude
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerPrelude(&p, fs)
	if err := parsePrelude(fs, argv, &p); err != nil {
		return reportUsage(err, stderr)
	}
	opts, err := p.options()
	if err != nil {
		return reportUsage(err, stderr)
	}

	// 日志一律走 stderr:stdout 留给脚本自己的输出(便于管道与重定向)。
	opts.Logf = func(format string, args ...any) {
		fmt.Fprintf(stderr, format+"\n", args...)
	}
	// run 模式:stdin 是脚本的输入源(process.stdin / node:readline)。
	// serve 模式不设(那里 stdin 是 IPC 帧通道,见 ServeOptions.runOptions)。
	opts.Stdin = os.Stdin
	// console 按流分流:log/info/debug → stdout,warn/error/trace → stderr。
	// 这是「mini node」与插件的关键差别(插件没有 console,日志走 ctx.log)。
	opts.Print = func(stream, text string) {
		if stream == "out" {
			fmt.Fprintln(stdout, text)
			return
		}
		fmt.Fprintln(stderr, text)
	}
	if !p.verbose {
		opts.Logf = nil
	}

	// 信号 → ctx 取消:让 jsrt 中断 JS,再走 Close(与 Node 的 Ctrl-C 一致)。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if p.watch {
		opts.OnRerun = func() {
			fmt.Fprintln(stderr, "文件变化,重跑")
		}
	}
	res, runErr := mmnode.WatchRun(ctx, opts)
	if runErr != nil && res.ExitCode != mmnode.ExitOK {
		reportError(stderr, runErr)
	}
	if p.listTools {
		for _, name := range res.Tools {
			fmt.Fprintln(stdout, name)
		}
	}
	if p.listServices {
		for _, name := range res.Services {
			fmt.Fprintln(stdout, name)
		}
	}
	if p.verbose {
		fmt.Fprintf(stdout, "entry=%s exports=%v exit=%d\n", res.Entry, res.Exports, res.ExitCode)
	}
	if res.ExitCode == mmnode.ExitOK {
		return mmnode.ExitOK
	}
	return res.ExitCode
}

// cmdServe 把脚本跑成常驻服务:stdin/stdout 只走 IPC 帧,日志全部进 stderr。
//
// 它不调 main(那是程序模式的入口):顶层求值 + setup() 才是服务。
// 退出码:0 正常关闭(父侧 shutdown/EOF);非 0 表示启动失败或脚本 process.exit。
func cmdServe(argv []string, stderr io.Writer) int {
	var p prelude
	var (
		ipcTimeout  string
		maxInflight int
		hostMethods []string
	)
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerPrelude(&p, fs)
	fs.StringVar(&ipcTimeout, "ipc-timeout", "", "单请求预算(默认 30s)")
	fs.IntVar(&maxInflight, "ipc-max-inflight", 0, "同时在跑的 handler 上限(默认 8)")
	fs.Func("host-method", "允许回调父侧的方法名(可重复)", func(v string) error {
		if v = strings.TrimSpace(v); v != "" {
			hostMethods = append(hostMethods, v)
		}
		return nil
	})
	if err := parsePrelude(fs, argv, &p); err != nil {
		return reportUsage(err, stderr)
	}
	opts, err := p.options()
	if err != nil {
		return reportUsage(err, stderr)
	}

	serve := mmnode.ServeOptions{
		Root:        opts.Root,
		Mount:       opts.Mount,
		Cwd:         opts.Cwd,
		Permissions: opts.Permissions,
		Limits:      opts.Limits,
		SourceMap:   opts.SourceMap,
		HostModules: opts.HostModules,
		Stderr:      stderr,
		MaxInflight: maxInflight,
		HostMethods: hostMethods,
	}
	if p.verbose {
		serve.Logf = func(format string, args ...any) {
			fmt.Fprintf(stderr, format+"\n", args...)
		}
	}
	if ipcTimeout != "" {
		d, perr := parseDuration(ipcTimeout)
		if perr != nil {
			return reportUsage(usageErrorf("--ipc-timeout: %v", perr), stderr)
		}
		serve.Timeout = d
	}

	// 信号 → ctx 取消:子侧收尾后按 130/143 退出(与 run 一致)。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	code, runErr := mmnode.RunServer(ctx, p.script, serve)
	if runErr != nil {
		reportError(stderr, runErr)
	}
	return code
}

// cmdCheck 只编译并报告规范问题,不执行脚本。
//
// 两类问题一次打完:规范体检结论(CheckResult.Problems)与编译错误(err)。
// 有任一规范问题也按失败退出(1):它们是「能跑但违反规范」,不该让 CI 静默放行。
func cmdCheck(argv []string, stdout, stderr io.Writer) int {
	var p prelude
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerPrelude(&p, fs)
	if err := parsePrelude(fs, argv, &p); err != nil {
		return reportUsage(err, stderr)
	}
	opts, err := p.options()
	if err != nil {
		return reportUsage(err, stderr)
	}
	res, err := mmnode.Check(opts)
	if err != nil {
		reportError(stderr, err)
		// 编译失败时规范结论可能已经有了(依赖图读成功、语法错),照样打出来。
		printProblems(stdout, res.Problems)
		return mmnode.ExitFailed
	}
	fmt.Fprintf(stdout, "ok %s:%d 个模块,entry=%s\n", res.Entry, len(res.Artifact.Files), res.Artifact.Entry)
	names := make([]string, 0, len(res.Artifact.Files))
	for name := range res.Artifact.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(stdout, "  %s\n", name)
	}
	if len(res.Problems) > 0 {
		fmt.Fprintf(stdout, "规范体检:%d 条问题\n", len(res.Problems))
		printProblems(stdout, res.Problems)
		return mmnode.ExitFailed
	}
	return mmnode.ExitOK
}

// printProblems 打规范体检结论;它不碰 stderr(stdout 与 stderr 分工见 CLI 约定)。
func printProblems(w io.Writer, problems []mmnode.Problem) {
	for _, pr := range problems {
		fmt.Fprintf(w, "%s\n", pr.String())
	}
}

// cmdBuild 产出可当插件 artifact 的 JSON,并顺带生成 plugin.json 草稿。
func cmdBuild(argv []string, stdout, stderr io.Writer) int {
	var p prelude
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerPrelude(&p, fs)
	var (
		out      = fs.String("o", "", "产物路径(必填)")
		manifest = fs.String("manifest-out", "", "plugin.json 草稿路径")
		id       = fs.String("id", "", "清单草稿的 id(默认取产物目录名)")
		version  = fs.String("version", "0.0.1", "清单草稿的 version")
	)
	if err := parsePrelude(fs, argv, &p); err != nil {
		return reportUsage(err, stderr)
	}
	if strings.TrimSpace(*out) == "" {
		return reportUsage(usageErrorf("build 需要 -o <产物路径>"), stderr)
	}
	opts, err := p.options()
	if err != nil {
		return reportUsage(err, stderr)
	}
	// 产物要能当插件 artifact:剥掉程序专用的入口导出(见设计 §4.12)。
	opts.ForPlugin = true

	art, entry, err := mmnode.BuildArtifact(opts)
	if err != nil {
		reportError(stderr, err)
		return mmnode.ExitFailed
	}
	if err := mmnode.WriteArtifact(*out, art); err != nil {
		reportError(stderr, err)
		return mmnode.ExitFailed
	}
	fmt.Fprintf(stdout, "产物已写入 %s(%d 个模块,entry=%s,digest=%s)\n", *out, len(art.Files), entry, art.Digest)

	if *manifest == "" {
		return mmnode.ExitOK
	}
	if *id == "" {
		*id = defaultPluginID(*out)
	}
	path, err := mmnode.WriteManifestDraft(*manifest, mmnode.ManifestDraft{
		ID:       *id,
		Name:     *id,
		Version:  *version,
		Artifact: relativeArtifact(*out, *manifest),
	})
	if err != nil {
		reportError(stderr, err)
		return mmnode.ExitFailed
	}
	fmt.Fprintf(stdout, "清单草稿已写入 %s(id=%s)\n", path, *id)
	return mmnode.ExitOK
}

// defaultPluginID 用产物所在目录名做插件 id。
func defaultPluginID(out string) string {
	dir := filepath.Base(filepath.Dir(out))
	if dir == "." || dir == string(filepath.Separator) || dir == "" {
		return "mmnode-plugin"
	}
	// 插件 id 必须是 kebab-case:目录名可能带下划线或大写,这里做保守归一。
	return strings.ReplaceAll(strings.ToLower(dir), "_", "-")
}

// relativeArtifact 返回清单里该写的 artifact 路径:同目录就只留文件名。
func relativeArtifact(out, manifest string) string {
	if filepath.Dir(out) == filepath.Dir(manifest) {
		return filepath.Base(out)
	}
	return out
}

// loadConfig 读 apply(ctx, config) 的配置:JSON 文本或以 @ 开头的文件路径。
func loadConfig(spec string) (map[string]any, error) {
	data := []byte(spec)
	if strings.HasPrefix(spec, "@") {
		b, err := os.ReadFile(spec[1:])
		if err != nil {
			return nil, fmt.Errorf("读取 --config 失败: %w", err)
		}
		data = b
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("--config 不是 JSON 对象: %w", err)
	}
	return cfg, nil
}

// parseDuration 解析 flag 里的时长:纯数字按毫秒,否则交给 time.ParseDuration。
func parseDuration(s string) (time.Duration, error) {
	if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
		return time.Duration(n) * time.Millisecond, nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("非法时长 %q(例:30s、500ms)", s)
	}
	return d, nil
}

// parseBytes 解析 256MiB / 64MB / 1024K / 纯字节数。
func parseBytes(s string) (int64, error) {
	units := []struct {
		suffix string
		scale  int64
	}{
		{"GIB", 1 << 30}, {"GB", 1_000_000_000}, {"G", 1 << 30},
		{"MIB", 1 << 20}, {"MB", 1_000_000}, {"M", 1 << 20},
		{"KIB", 1 << 10}, {"KB", 1000}, {"K", 1 << 10},
		{"B", 1},
	}
	up := strings.ToUpper(strings.TrimSpace(s))
	for _, u := range units {
		if !strings.HasSuffix(up, u.suffix) {
			continue
		}
		head := strings.TrimSpace(strings.TrimSuffix(up, u.suffix))
		n, err := strconv.ParseInt(head, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("非法大小 %q", s)
		}
		return n * u.scale, nil
	}
	n, err := strconv.ParseInt(up, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("非法大小 %q(例:256MiB、64MB)", s)
	}
	return n, nil
}

// reportError 打印一条运行错误。
//
// mmnode 包自己的错误已经带 "mmnode: " 前缀,这里只在缺失时补,
// 免得输出成「mmnode: mmnode: 编译失败」。
func reportError(stderr io.Writer, err error) {
	msg := err.Error()
	if !strings.HasPrefix(msg, "mmnode: ") {
		msg = "mmnode: " + msg
	}
	fmt.Fprintln(stderr, msg)
}
func reportUsage(err error, stderr io.Writer) int {
	fmt.Fprintln(stderr, err)
	usage(stderr)
	return mmnode.ExitUsage
}

// usage 打印命令清单。
func usage(w io.Writer) {
	fmt.Fprint(w, `mmnode — 只跑 TS 的迷你运行时

用法:
  mmnode run   <script.ts> [flags] [-- args...]   把脚本当程序跑
  mmnode serve <script.ts> [flags]                常驻服务(stdin/stdout 是 IPC 帧)
  mmnode check <script.ts> [flags]                只编译 + 规范体检
  mmnode build <script.ts> -o app.json [flags]    产出可当插件 artifact 的产物
  mmnode version

权限(默认按「跑自己的代码」给:可写、网络直连、不起子进程):
  --root <dir>              文件根 = FS.Root(默认进程 cwd)
  --mount <path>            脚本看到的挂载点(默认 /workspace)
  --cwd <path>              相对路径基准(默认挂载点)
  --read-only               只读工作区
  --deny <glob>             额外拒绝的路径(可重复)
  --env <NAME,...>          收窄 process.env(默认全开)
  --allow-run <prog,...>    允许 node:child_process 执行的程序
  --allow-host <ns,...>     显式开放 ada:* 宿主命名空间(当前只有 env;默认一个都不给)
  --deny-net | --allow-net <host[:port],...>
  --max-memory <size>       JS 堆上限(默认 256MiB)
  --startup-timeout <dur>   启动上限(墙钟,默认 30s)
  --timeout <dur>           单次调用上限(墙钟,等待也计入),0 表示不限
  --cpu-budget <dur>        单次调用 CPU 忙碌预算(默认 30s,0 表示不限;等待不计,超限退出码 125)
  --config <json|@file>     apply(ctx, config) 的配置
  --keep-alive              main 结算后继续运行,直到 process.exit 或信号
  --cache                   复用 .mmnode/cache 的编译产物(同一输入 → 同一产物)
  --watch                   文件变化重跑(mtime 采样,默认 200ms;ADR 0029)
  --watch-interval <dur>    采样间隔(50ms–5s;默认 200ms)
  --list-tools              只装配并打印注册的工具名(不执行 main/apply)
  --list-services           只装配并打印注册的服务名(不执行 main/apply)
  -v                        打印装载与产物信息到 stderr

build 专用:
  -o <path>                 产物路径(必填)
  --manifest-out <path>     plugin.json 草稿路径
  --id <plugin-id>          清单草稿的 id(默认取产物目录名)
  --version <semver>        清单草稿的 version(默认 0.0.1)

serve 专用:
  --ipc-timeout <dur>       单请求预算(默认 30s)
  --ipc-max-inflight <n>    同时在跑的 handler 上限(默认 8)
  --host-method <name>      允许回调父侧的方法名(可重复;默认一个都不允许)

脚本规范(与 TS 插件规范同源,参见 docs/mmnode-design.md):
  · ESM only;相对导入、node:* 与 package.json 声明的第三方依赖(构建期打包,运行时无 node_modules;.node 拒绝)
  · 入口三选一:main(ctx, argv) / apply(ctx, config) / 无导出(顶层即全部)
  · 默认没有 ada:*:文件用 node:fs;命令用 node:child_process(需 --allow-run);ada:env 需 --allow-host env 显式开放
`)
}
