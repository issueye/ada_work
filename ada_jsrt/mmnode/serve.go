// 本文件是 mmnode 作为「父子进程通道」的两侧:
//   - 子侧(serve):脚本常驻、等帧、按 handler 派发;stdin/stdout 是帧,日志全部进 stderr。
//   - 父侧(Worker):spawn 或用进程内直连,握手 → 调 handler → 关闭。
//
// 同一份协议、同一组断言:stdio 与 inproc 只是传输不同(设计 §4.11 D13)。
// 线格式在 ada_jsrt/ipc;这里的「协议知识」只有方法名与握手字段。
package mmnode

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/issueye/ada_jsrt/ipc"
	"github.com/issueye/ada_jsrt/jsrt"
)

// 协议常量。方法名里的 mmnode/ 前缀是保留的:脚本的 handler 名不许用它。
const (
	ipcProtocolVersion = 1

	methodInitialize = "mmnode/initialize"
	methodShutdown   = "mmnode/shutdown"
	methodCancel     = "mmnode/cancel"
	methodReady      = "mmnode/ready"
	methodLog        = "mmnode/log"

	// hostMethodPrefix 是子→父的能力调用前缀;父侧按去掉前缀后的名字过白名单。
	hostMethodPrefix = "host/"

	// version 出现在握手响应里,便于父侧在日志里认出对方版本。
	version = "0.1.0"
)

// 默认值:与设计 §4.11 的「取消、背压与限额」一致。
const (
	defaultIPCTimeout   = 30 * time.Second
	defaultMaxInflight  = 8
	defaultQueueLimit   = 32
	defaultCloseTimeout = 5 * time.Second
	shutdownGrace       = 200 * time.Millisecond
	maxStderrTail       = 4 << 10
)

// ServeOptions 是 serve/嵌入模式的配置:两侧共用一份,字段按「哪一侧用」分组。
//
// 子侧(stdio 下由 CLI 翻译成 flag,进程内直连时直接生效)决定脚本能做什么;
// 父侧决定「子能调父哪些方法」「父怎么处理 host/*」。
type ServeOptions struct {
	// —— 子侧:脚本运行环境(与 Options 同一套语义) ——
	Root        string
	Mount       string
	Cwd         string
	Permissions jsrt.Permissions
	// Limits 与 Options 同义:零值取默认(内存 256MiB/启动 30s/CPU 忙碌 30s),
	// CPUBudget 负值表示不限。Spawn 时经 CLI flag 传给子进程,不静默丢弃。
	Limits    jsrt.Limits
	SourceMap bool
	// Logf 收运行时诊断;nil 时写 Stderr(serve 模式 stdout 是帧,不能混日志)。
	Logf func(format string, args ...any)
	// Stderr 是 console 与日志的落点;nil 时用 os.Stderr。
	Stderr io.Writer
	// Timeout 是单请求预算;零值 30s。两侧同义:父侧超时发 cancel,子侧超时回 -32002。
	Timeout time.Duration
	// MaxInflight 是子侧同时在跑的 handler 上限(零值 8)。
	MaxInflight int
	// QueueLimit 是排队上限,溢出回 -32006(零值 32)。
	QueueLimit int
	// HostModules 与 Options.HostModules 同义:显式开放的 ada:*
	// 命名空间(nil = 一个都不给)。Spawn 时经 --allow-host 传给子进程。
	HostModules []string

	// —— 父侧 ——
	// HostMethods 是允许子进程回调父侧的方法名(空 = 子不能调父)。
	HostMethods []string
	// Router 是父侧处理 host/<method> 的实现;nil 表示父侧没有能力。
	// 返回 error 时:是 *ipc.Error 就原样透传,否则收敛成 -32603。
	Router func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error)
	// OnLog 收子进程的结构化日志(mmnode/log)。
	OnLog func(level, text string, fields map[string]any)
	// Handlers 是父侧允许调用的 handler 名单;空表示接受子侧 ready 声明的全部。
	Handlers []string
	// Bin 是 Spawn 用的二进制;空表示 os.Executable()。
	Bin string
	// CloseTimeout 是 shutdown 后等子进程退出的上限(零值 5s)。
	CloseTimeout time.Duration
}

// ExitError 是子进程非零退出(或不通的退出)的错误。
type ExitError struct {
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("mmnode: 子进程退出码 %d", e.Code)
	}
	return fmt.Sprintf("mmnode: 子进程退出码 %d;stderr 尾部:\n%s", e.Code, e.Stderr)
}

// RunServer 以 stdio 方式跑一个常驻脚本:stdin/stdout 只走帧,日志全部进 stderr。
//
// 它是 CLI `mmnode serve` 的实现;返回进程应使用的退出码。它不碰 os.Exit,
// 便于测试整条路径(与 Run 同一约定)。
func RunServer(ctx context.Context, script string, opts ServeOptions) (int, error) {
	return runServer(ctx, script, opts, stdioRWC{})
}

// RunServerOn 在给定的字节流上跑 serve:CLI 用 stdin/stdout,嵌入方(例如测试或宿主)
// 可以给任意 io.ReadWriteCloser,协议行为与 stdio 完全一致。
func RunServerOn(ctx context.Context, script string, opts ServeOptions, rwc io.ReadWriteCloser) (int, error) {
	return runServer(ctx, script, opts, rwc)
}

// Serve 是进程内直连:不开子进程,JS 的 ipc 调用直接回到同一个 Router。
//
// 同一个 Worker 接口、同一组断言 —— 传输差异只在这里(设计 §4.11 D13)。
func Serve(ctx context.Context, script string, opts ServeOptions) (*Worker, error) {
	parentEnd, childEnd := net.Pipe()
	childCtx, childCancel := context.WithCancel(ctx)
	exit := make(chan int, 1)
	go func() {
		code, err := runServer(childCtx, script, opts, childEnd)
		_ = childEnd.Close()
		if err != nil && opts.Logf != nil {
			opts.Logf("serve: %v", err)
		}
		childCancel()
		exit <- code
	}()
	w := newWorker(ctx, parentEnd, opts, script)
	w.exitCh = exit
	if err := w.handshake(ctx); err != nil {
		_ = w.Close(ctx)
		return nil, err
	}
	return w, nil
}

// Spawn 起一个 `mmnode serve` 子进程并完成握手。
//
// 子进程的运行配置(权限/根/超时)通过 CLI flag 传:同一套 flag 也是人手动起
// `mmnode serve` 时用的,宿主不必再维护第二份翻译表。
func Spawn(ctx context.Context, script string, opts ServeOptions) (*Worker, error) {
	bin := strings.TrimSpace(opts.Bin)
	if bin == "" {
		self, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("mmnode: 找不到自身可执行文件: %w", err)
		}
		bin = self
	}
	cmd := exec.Command(bin, SpawnArgs(script, opts)...)
	stderr := &tailBuffer{max: maxStderrTail}
	cmd.Stderr = stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mmnode: 建 stdin 管道失败: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("mmnode: 建 stdout 管道失败: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("mmnode: 启动 %s 失败: %w", bin, err)
	}

	w := newWorker(ctx, &streamRWC{r: stdout, w: stdin}, opts, script)
	w.cmd = cmd
	w.stderr = stderr
	waitDone := make(chan int, 1)
	go func() {
		waitErr := cmd.Wait()
		code := 0
		var exited *exec.ExitError
		if errors.As(waitErr, &exited) {
			code = exited.ExitCode()
		} else if waitErr != nil {
			code = -1
		}
		waitDone <- code
	}()
	w.exitCh = waitDone

	if err := w.handshake(ctx); err != nil {
		_ = w.Close(ctx)
		return nil, err
	}
	return w, nil
}

// Worker 是父侧拿到的一个 worker。
type Worker struct {
	conn   *ipc.Conn
	opts   ServeOptions
	script string

	cmd    *exec.Cmd
	stderr *tailBuffer
	exitCh chan int

	mu       sync.RWMutex
	version  string
	handlers map[string]struct{}
	// caps 是子侧在握手里自报的能力(stream/1、binary/1)。
	// 旧子侧不报 = 空集,CallStream 据此退回普通 Call,不发流式帧。
	caps map[string]struct{}

	readyCh   chan struct{}
	readyOnce sync.Once

	closeOnce sync.Once
	closeErr  error

	seq   uint64
	seqMu sync.Mutex
}

// newWorker 建父侧:注册通知观察(ready / log)与 host/* 白名单方法。
func newWorker(ctx context.Context, rwc io.ReadWriteCloser, opts ServeOptions, script string) *Worker {
	w := &Worker{
		opts: opts, script: script,
		handlers: map[string]struct{}{},
		readyCh:  make(chan struct{}),
	}
	w.conn = ipc.New(ctx, rwc, ipc.WithNotificationHandler(w.onNotice))
	for _, m := range opts.HostMethods {
		method := m
		w.conn.Handle(hostMethodPrefix+method, func(ctx context.Context, req ipc.Request) (any, error) {
			if w.opts.Router == nil {
				return nil, ipc.NewError(ipc.CodeUnauthorized, "父侧没有 Router")
			}
			out, err := w.opts.Router(ctx, method, req.Params)
			if err != nil {
				var rerr *ipc.Error
				if errors.As(err, &rerr) {
					return nil, rerr
				}
				return nil, ipc.NewError(ipc.CodeInternalError, "Router 失败: "+err.Error())
			}
			if out == nil {
				return nil, nil
			}
			return out, nil
		})
	}
	return w
}

// onNotice 是父侧唯一的通知观察入口:ready 与结构化日志都在这里落地。
func (w *Worker) onNotice(msg ipc.Message) {
	switch msg.Method {
	case methodReady:
		var in struct {
			Handlers []string `json:"handlers"`
		}
		_ = json.Unmarshal(msg.Params, &in)
		w.mu.Lock()
		for _, h := range in.Handlers {
			w.handlers[h] = struct{}{}
		}
		w.mu.Unlock()
		w.readyOnce.Do(func() { close(w.readyCh) })
	case methodLog:
		if w.opts.OnLog == nil {
			return
		}
		var in struct {
			Level  string         `json:"level"`
			Text   string         `json:"text"`
			Fields map[string]any `json:"fields"`
		}
		if err := json.Unmarshal(msg.Params, &in); err != nil {
			return
		}
		w.opts.OnLog(in.Level, in.Text, in.Fields)
	}
}

// handshake 走 initialize + 等 ready,再按父侧名单收紧 handler 白名单。
func (w *Worker) handshake(ctx context.Context) error {
	timeout := w.opts.Timeout
	if timeout <= 0 {
		timeout = defaultIPCTimeout
	}
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var res struct {
		Protocol     int      `json:"protocol"`
		Version      string   `json:"version"`
		Pid          int      `json:"pid"`
		Capabilities []string `json:"capabilities"`
	}
	// 能力协商而非协议版本升级:protocol 仍是 1,旧子侧忽略 capabilities
	// 字段、响应里也不带它,父侧据此知道对端不懂流式(见 CallStream)。
	if err := w.conn.Call(hctx, methodInitialize, map[string]any{
		"protocol":     ipcProtocolVersion,
		"script":       w.script,
		"hostMethods":  w.opts.HostMethods,
		"capabilities": []string{ipc.CapStream, ipc.CapBinary},
	}, &res); err != nil {
		return fmt.Errorf("mmnode: 握手失败: %w", err)
	}
	if res.Protocol != ipcProtocolVersion {
		return ipc.NewError(ipc.CodeVersionMismatch,
			fmt.Sprintf("协议版本必须是 %d,对端给了 %d", ipcProtocolVersion, res.Protocol))
	}
	w.mu.Lock()
	w.version = res.Version
	w.caps = map[string]struct{}{}
	for _, c := range res.Capabilities {
		w.caps[c] = struct{}{}
	}
	w.mu.Unlock()

	select {
	case <-w.readyCh:
	case <-hctx.Done():
		return fmt.Errorf("mmnode: 等 ready 失败: %w", hctx.Err())
	}
	if want := w.opts.Handlers; len(want) > 0 {
		w.mu.Lock()
		allowed := map[string]struct{}{}
		for _, h := range want {
			if _, ok := w.handlers[h]; ok {
				allowed[h] = struct{}{}
			}
		}
		w.handlers = allowed
		w.mu.Unlock()
	}
	return nil
}

// Version 返回子侧自报的版本。
func (w *Worker) Version() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.version
}

// Capabilities 返回子侧在握手里自报的能力(排序);旧子侧为空。
func (w *Worker) Capabilities() []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := make([]string, 0, len(w.caps))
	for c := range w.caps {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

// SupportsStream 报告子侧是否协商了流式 IPC(stream/1)。
func (w *Worker) SupportsStream() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	_, ok := w.caps[ipc.CapStream]
	return ok
}

// Handlers 返回允许调用的 handler 名单(排序)。
func (w *Worker) Handlers() []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := make([]string, 0, len(w.handlers))
	for h := range w.handlers {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

// Call 调一个 handler;handler 不在白名单里直接 -32001。
//
// 超时先发 mmnode/cancel 再回 -32002:取消是协作式的,父侧不因此杀进程。
// 纯 CPU 死循环由子侧 CPU 看门狗截断并回 -32005(worker 作废,应重启),
// 不再需要父侧 kill 才能脱困(设计 §4.11)。
func (w *Worker) Call(ctx context.Context, handler string, params, out any) error {
	if !w.allowsHandler(handler) {
		return ipc.NewError(ipc.CodeUnauthorized, "父侧未允许调用该 handler: "+handler)
	}
	timeout := w.opts.Timeout
	if timeout <= 0 {
		timeout = defaultIPCTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := w.nextID()
	err := w.conn.CallID(cctx, id, handler, params, out)
	if err == nil {
		return nil
	}
	if cctx.Err() != nil {
		w.cancelRemote(id)
		if errors.Is(ctx.Err(), context.Canceled) {
			return ipc.NewError(ipc.CodeCanceled, "调用方已取消")
		}
		return ipc.NewError(ipc.CodeTimeout, "请求超时")
	}
	return err
}

// CallStream 调一个 handler 并按序消费它 emit 的增量块(进度/token/
// 二进制),最终结果解码进 out。onChunk 同步执行:它慢,子侧就被信用
// 窗口按住(背压),不会无限缓冲。ctx 取消或超时会同时发 $/stream/cancel
// 与 mmnode/cancel,脚本侧 signal 随之 abort;返回码与 Call 同规矩
// (-32003 已取消 / -32002 超时)。Timeout 是含流式全程的总预算。
//
// 旧子侧(握手没报 stream/1)自动退回普通 Call:onChunk 永不被调用,
// 只拿最终结果——所以 handler 的最终结果必须自包含完整结论。
func (w *Worker) CallStream(ctx context.Context, handler string, params any,
	onChunk func(ipc.Chunk) error, out any, opts ...ipc.StreamOption) error {
	if !w.allowsHandler(handler) {
		return ipc.NewError(ipc.CodeUnauthorized, "父侧未允许调用该 handler: "+handler)
	}
	if !w.SupportsStream() {
		return w.Call(ctx, handler, params, out)
	}
	timeout := w.opts.Timeout
	if timeout <= 0 {
		timeout = defaultIPCTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := w.nextID()
	err := w.conn.CallStreamID(cctx, id, handler, params, onChunk, out, opts...)
	if err == nil {
		return nil
	}
	if cctx.Err() != nil {
		w.cancelRemote(id)
		if errors.Is(ctx.Err(), context.Canceled) {
			return ipc.NewError(ipc.CodeCanceled, "调用方已取消")
		}
		return ipc.NewError(ipc.CodeTimeout, "请求超时")
	}
	return err
}

// Notify 发一条单向通知(不存在响应的等待);handler 仍要过白名单。
func (w *Worker) Notify(ctx context.Context, handler string, params any) error {
	if !w.allowsHandler(handler) {
		return ipc.NewError(ipc.CodeUnauthorized, "父侧未允许调用该 handler: "+handler)
	}
	return w.conn.Notify(ctx, handler, params)
}

// Close 先尽力让子侧主动收尾(shutdown 帧),再关通道(EOF),最后按 CloseTimeout 等待。
//
// 为什么以 EOF 为真正的退出信号:shutdown 的响应是尽力而为的(子侧收尾的时机由它自己定),
// 而「父侧关 stdin」是子侧一定能看到的确定事件(设计 §4.11 的 stdin EOF 条款)。
func (w *Worker) Close(ctx context.Context) error {
	w.closeOnce.Do(func() {
		grace := w.opts.CloseTimeout
		if grace <= 0 {
			grace = defaultCloseTimeout
		}
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
		_ = w.conn.Call(shutdownCtx, methodShutdown, map[string]any{}, nil)
		cancel()
		_ = w.conn.Close()

		var code int
		waitCtx, waitCancel := context.WithTimeout(context.WithoutCancel(ctx), grace)
		defer waitCancel()
		select {
		case code = <-w.exitCh:
		case <-waitCtx.Done():
			// 子侧不肯走:父侧 kill,再收一次退出码(短超时,避免卡死)。
			if w.cmd != nil && w.cmd.Process != nil {
				_ = w.cmd.Process.Kill()
			}
			select {
			case code = <-w.exitCh:
			case <-time.After(time.Second):
				code = -1
			}
		}
		w.closeErr = w.exitResult(code)
	})
	return w.closeErr
}

// Done 在通道关闭(子侧退出/父侧 Close)后关闭。
func (w *Worker) Done() <-chan struct{} { return w.conn.Done() }

func (w *Worker) exitResult(code int) error {
	if code == 0 {
		return nil
	}
	tail := ""
	if w.stderr != nil {
		tail = w.stderr.String()
	}
	return &ExitError{Code: code, Stderr: tail}
}

func (w *Worker) allowsHandler(handler string) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	_, ok := w.handlers[handler]
	return ok
}

func (w *Worker) nextID() string {
	w.seqMu.Lock()
	defer w.seqMu.Unlock()
	w.seq++
	return "q-" + strconv.FormatUint(w.seq, 10)
}

// cancelRemote 通知子侧放弃该请求:协作式,子侧可能已经跑完(那就静默)。
func (w *Worker) cancelRemote(id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.conn.Context()), 200*time.Millisecond)
	defer cancel()
	_ = w.conn.Notify(ctx, methodCancel, map[string]any{"id": id})
}

// SpawnArgs 把子进程运行配置翻译成 CLI flag(导出以便宿主与测试对齐同一套参数)。
//
// 只翻译能在 flag 上表达的项:同一个 `mmnode serve` 命令手动起时用的是同一套 flag;
// 需要更细的能力面时,调用方应当直接传 flag 或改用进程内 Serve。
func SpawnArgs(script string, opts ServeOptions) []string {
	args := []string{"serve", script}
	if opts.Root != "" {
		args = append(args, "--root", opts.Root)
	}
	if opts.Mount != "" {
		args = append(args, "--mount", opts.Mount)
	}
	if opts.Cwd != "" {
		args = append(args, "--cwd", opts.Cwd)
	}
	if opts.Permissions.FS.Enabled && opts.Permissions.FS.Access == jsrt.FSReadOnly {
		args = append(args, "--read-only")
	}
	for _, d := range opts.Permissions.FS.Deny {
		args = append(args, "--deny", d)
	}
	if env := opts.Permissions.Env.Allow; len(env) > 0 {
		args = append(args, "--env", strings.Join(env, ","))
	}
	if child := opts.Permissions.Child; child.Enabled {
		args = append(args, "--allow-run", strings.Join(child.Allow, ","))
	}
	if len(opts.HostModules) > 0 {
		args = append(args, "--allow-host", strings.Join(opts.HostModules, ","))
	}
	if netPerm := opts.Permissions.Net; netPerm.Enabled {
		if !netPerm.Outbound {
			args = append(args, "--deny-net")
		} else if len(netPerm.Allow) > 0 {
			args = append(args, "--allow-net", strings.Join(netPerm.Allow, ","))
		}
	}
	if opts.Timeout > 0 {
		args = append(args, "--ipc-timeout", opts.Timeout.String())
	}
	// 资源限额必须传到子进程:父侧设了却不生效是静默失效。
	// CPUBudget 负值(不限)传 0,与 CLI 的 --cpu-budget 0 同义。
	if opts.Limits.CPUBudget != 0 {
		d := opts.Limits.CPUBudget
		if d < 0 {
			d = 0
		}
		args = append(args, "--cpu-budget", d.String())
	}
	if opts.Limits.MemoryBytes > 0 {
		args = append(args, "--max-memory", strconv.FormatInt(opts.Limits.MemoryBytes, 10))
	}
	if opts.Limits.StartupTimeout > 0 {
		args = append(args, "--startup-timeout", opts.Limits.StartupTimeout.String())
	}
	if opts.MaxInflight > 0 {
		args = append(args, "--ipc-max-inflight", strconv.Itoa(opts.MaxInflight))
	}
	for _, m := range opts.HostMethods {
		args = append(args, "--host-method", m)
	}
	return args
}

// runServer 是子侧主流程:建连接 → 编译 → 装配运行时 → setup → ready → 等结束。
func runServer(ctx context.Context, script string, opts ServeOptions, rwc io.ReadWriteCloser) (int, error) {
	conn := ipc.New(ctx, rwc)
	defer conn.Close()

	bridge := newIPCBridge(conn, opts)
	registerProtocol(conn, bridge)

	runOpts := bridge.runOptions(script)
	art, entry, err := BuildArtifact(runOpts)
	if err != nil {
		bridge.fail(ExitFailed, err)
		return ExitFailed, err
	}
	rt, host, effects, err := assemble(ctx, runOpts, art, entry)
	if err != nil {
		bridge.fail(exitCodeOf(err), err)
		return exitCodeOf(err), err
	}
	bridge.setRuntime(rt)
	bridge.setHost(host)

	// serve 模式不调 main:顶层与 setup 才是服务;main 是程序模式的入口。
	if hasExport(rt.Exports(), "setup") {
		if _, err := rt.CallWithHost(ctx, "setup"); err != nil {
			bridge.fail(exitCodeOf(err), err)
			effects.Close(ctx)
			_ = rt.Close(context.Background())
			return exitCodeOf(err), err
		}
	}
	if err := bridge.sendReady(); err != nil {
		bridge.fail(ExitFailed, err)
		effects.Close(ctx)
		_ = rt.Close(context.Background())
		return ExitFailed, err
	}

	// 等待结束:父侧关通道(EOF/shutdown)、脚本 process.exit、或调用方取消。
	waitDone := make(chan error, 1)
	go func() { waitDone <- rt.Wait(context.Background()) }()
	code := ExitOK
	var runErr error
	select {
	case <-ctx.Done():
		code = ExitInterrupted
	case <-bridge.stopCh:
		// 父侧发了 shutdown:主动停止,退出码 0。
	case <-conn.Done():
		// 父侧直接关了通道(EOF):与 shutdown 同义;崩溃退出会走 process.exit/Wait 那条。
	case werr := <-waitDone:
		code = pickExitCode(0, werr, nil)
		if errors.Is(werr, jsrt.ErrCPUBudgetExceeded) {
			// CPU 超限:先等在途 handler 的 -32005 响应写完再收尾,
			// 否则父侧只看到 EOF;随后以 125 退出明示,重启归父侧。
			runErr = werr
			conn.Drain(2 * time.Second)
		}
	}
	effects.Close(context.Background())
	_ = rt.Close(context.Background())
	return code, runErr
}

// 子侧协议方法:握手、取消、关闭。它们不经过脚本,直接改 bridge 状态。
func registerProtocol(conn *ipc.Conn, b *ipcBridge) {
	conn.Handle(methodInitialize, func(_ context.Context, req ipc.Request) (any, error) {
		var in struct {
			Protocol     int      `json:"protocol"`
			Script       string   `json:"script"`
			HostMethods  []string `json:"hostMethods"`
			Capabilities []string `json:"capabilities"`
		}
		if err := json.Unmarshal(req.Params, &in); err != nil {
			return nil, ipc.NewError(ipc.CodeInvalidParams, "initialize 参数不是合法 JSON")
		}
		if in.Protocol != ipcProtocolVersion {
			return nil, ipc.NewError(ipc.CodeVersionMismatch,
				fmt.Sprintf("协议版本必须是 %d,收到 %d", ipcProtocolVersion, in.Protocol))
		}
		b.setHostMethods(in.HostMethods)
		// 父侧能力只作记录:真正决定发不发增量块的是每个请求自己的
		// stream opt-in(ipc 层),旧父侧不带 opt-in 就只收最终结果。
		b.setPeerCapabilities(in.Capabilities)
		return map[string]any{
			"protocol": ipcProtocolVersion, "version": version, "pid": os.Getpid(),
			"capabilities": []string{ipc.CapStream, ipc.CapBinary},
		}, nil
	})
	conn.Handle(methodCancel, func(_ context.Context, req ipc.Request) (any, error) {
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(req.Params, &in); err != nil {
			return nil, ipc.NewError(ipc.CodeInvalidParams, "cancel 参数不是合法 JSON")
		}
		b.cancel(in.ID)
		return nil, nil
	})
	conn.Handle(methodShutdown, func(_ context.Context, _ ipc.Request) (any, error) {
		// 响应是尽力而为:真正的退出信号是父侧随后关掉 stdin(EOF)。
		b.requestShutdown()
		return nil, nil
	})
}

// ipcBridge 是子侧的协议状态:白名单、在途请求、handler 服务、限流。
type ipcBridge struct {
	conn *ipc.Conn
	opts ServeOptions

	mu          sync.RWMutex
	hostMethods map[string]struct{}
	peerCaps    map[string]struct{}
	services    map[string]*jsrt.Service
	readySent   bool
	reqs        map[string]*inflight

	slots chan struct{}

	queueMu sync.Mutex
	queued  int

	rt   *jsrt.Runtime
	host *localHost

	// cpuDead 标记运行时已因 CPU 超限作废:排空期间的并发请求直接回 -32005 明示
	// 「请重启 worker」,而不是让每个 handler 各自撞一次 ErrBroken。
	cpuDead atomic.Bool

	stopOnce sync.Once
	stopCh   chan struct{}
}

// inflight 是在途请求:取消它要能同时停掉 ctx 与 JS 侧的 signal。
type inflight struct {
	handler string
	svc     *jsrt.Service
	cancel  context.CancelFunc
	// sender 是本次请求的增量发送端:脚本 emit 经 invoke 按 id 找到它。
	sender *ipc.StreamSender
}

func newIPCBridge(conn *ipc.Conn, opts ServeOptions) *ipcBridge {
	limit := opts.MaxInflight
	if limit <= 0 {
		limit = defaultMaxInflight
	}
	return &ipcBridge{
		conn:        conn,
		opts:        opts,
		hostMethods: map[string]struct{}{},
		services:    map[string]*jsrt.Service{},
		reqs:        map[string]*inflight{},
		slots:       make(chan struct{}, limit),
		stopCh:      make(chan struct{}),
	}
}

// runOptions 把 Server 配置翻译成一次运行:注入 mmnode:ipc,日志兜底到 Stderr。
func (b *ipcBridge) runOptions(script string) Options {
	stderr := b.opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	logf := b.opts.Logf
	if logf == nil {
		logf = func(format string, args ...any) {
			fmt.Fprintf(stderr, format+"\n", args...)
		}
	}
	return Options{
		Root:        b.opts.Root,
		Entry:       script,
		Mount:       b.opts.Mount,
		Cwd:         b.opts.Cwd,
		Permissions: b.opts.Permissions,
		Limits:      b.opts.Limits,
		SourceMap:   b.opts.SourceMap,
		Logf:        logf,
		// serve 模式下 console 一律进 stderr:stdout 是帧,混一行日志就会让对端解析出事故。
		Print: func(_, text string) {
			fmt.Fprintln(stderr, text)
		},
		Modules:     map[string]string{ipcSpecifier: ipcModuleSource},
		Invoke:      b.invoke,
		OnService:   b.addHandler,
		HostModules: b.opts.HostModules,
	}
}

// setHostMethods 记录握手下发的父侧能力白名单。
func (b *ipcBridge) setHostMethods(methods []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, m := range methods {
		if m != "" {
			b.hostMethods[m] = struct{}{}
		}
	}
}

// setPeerCapabilities 记录父侧握手自报的能力(诊断与未来门控用;
// 当前发块与否由每请求的 stream opt-in 决定,见 ipc.StreamSender)。
func (b *ipcBridge) setPeerCapabilities(caps []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.peerCaps = map[string]struct{}{}
	for _, c := range caps {
		b.peerCaps[c] = struct{}{}
	}
}

func (b *ipcBridge) allowedHost(method string) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	_, ok := b.hostMethods[method]
	return ok
}

// addHandler 把 mmnode:ipc.handle(name, fn) 注册的服务接成可派发的帧处理函数。
func (b *ipcBridge) addHandler(service string, svc *jsrt.Service) error {
	name, ok := handlerNameOf(service)
	if !ok {
		return nil
	}
	b.mu.Lock()
	if _, dup := b.services[name]; dup {
		b.mu.Unlock()
		return fmt.Errorf("mmnode: handler %q 已注册", name)
	}
	b.services[name] = svc
	b.mu.Unlock()
	b.conn.HandleStream(name, func(ctx context.Context, req ipc.Request, sender *ipc.StreamSender) (any, error) {
		return b.dispatch(ctx, name, svc, req, sender)
	})
	return nil
}

// requestIDKey 把帧 id 归一成字符串坐标:字符串 id 去掉 JSON 引号,
// 这样父侧 mmnode/cancel{id:"q-1"}、脚本 emit 的 id、取消事件的 id
// 三处用的是同一个键。(此前 reqs 以带引号的原始 JSON 为键,
// mmnode/cancel 永远查不到在途请求,取消只能靠子侧超时兜底。)
func requestIDKey(raw json.RawMessage) string {
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return str
	}
	return string(raw)
}

// dispatch 执行一次 handler 调用:限流 → 超时 → 交给 JS → 回结果。
func (b *ipcBridge) dispatch(parent context.Context, name string, svc *jsrt.Service, req ipc.Request, sender *ipc.StreamSender) (any, error) {
	if b.cpuDead.Load() {
		return nil, ipc.NewError(ipc.CodeCPUBudget, "worker 已因 CPU 预算超限作废,请重启")
	}
	if err := b.acquire(); err != nil {
		return nil, err
	}
	defer b.release()

	timeout := b.opts.Timeout
	if timeout <= 0 {
		timeout = defaultIPCTimeout
	}
	reqCtx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	id := requestIDKey(req.ID)
	b.mu.Lock()
	b.reqs[id] = &inflight{handler: name, svc: svc, cancel: cancel, sender: sender}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.reqs, id)
		b.mu.Unlock()
	}()

	type outcome struct {
		value any
		err   error
	}
	done := make(chan outcome, 1)
	// 调 JS 时**不**套 reqCtx:jsrt 在 Resident 下取消调用会 interrupt 并标记 broken,
	// 那等于杀掉 worker(设计 §4.11 明确不该这么做)。reqCtx 只用来决定「什么时候回
	// -32002/-32003」,JS 那边是协作式取消(AbortSignal)。
	go func() {
		// parent 是每请求 ctx(取消/超时都会取消它),更不能传给 JS:
		// 理由同上,中断会作废整个 worker。JS 只认连接 ctx 与 signal。
		value, err := svc.Call(b.conn.Context(), "invoke", req.Params, id)
		done <- outcome{value: value, err: err}
	}()
	select {
	case out := <-done:
		if out.err != nil {
			if errors.Is(out.err, jsrt.ErrCPUBudgetExceeded) {
				// 运行时已作废:标记后后续请求直接 -32005,不假活。
				// 随后子侧排空响应并以 125 退出(见 runServer),重启归父侧。
				b.cpuDead.Store(true)
				if b.opts.Logf != nil {
					b.opts.Logf("CPU 预算超限,worker 作废: %v", out.err)
				}
			}
			return nil, handlerError(out.err)
		}
		return out.value, nil
	case <-reqCtx.Done():
		// 超时/取消:先让脚本侧 abort(协作式),再把 -32002/-32003 回给父侧。
		// 不中断 jsrt:Resident 下中断会把整个 worker 标成 broken(设计 §4.11)。
		b.emitCancel(id)
		if errors.Is(reqCtx.Err(), context.Canceled) {
			return nil, ipc.NewError(ipc.CodeCanceled, "请求已取消")
		}
		return nil, ipc.NewError(ipc.CodeTimeout, "请求超时")
	}
}

// emitCancel 在脚本侧 abort 该请求的 AbortSignal。
//
// 为什么走事件而不是再调一次服务方法:jsrt 的 Call 之间由 callMu 串行,而在途 handler
// 正卡在同一个运行时里 —— 再调一次服务方法会一直等到它结束(等于永远不生效)。
// 事件走 invokeCallback → runOnResident,它是为「其它 goroutine 触发 JS」设计的路径,
// 所以能在 handler 挂起时立刻把 abort 送到脚本。
func (b *ipcBridge) emitCancel(id string) {
	b.mu.RLock()
	h := b.host
	b.mu.RUnlock()
	if h == nil {
		return
	}
	go b.emitCancelAsync(id)
}

// emitCancelAsync 把取消送到脚本侧(见 emitCancel 的说明);失败只影响 abort 的时延。
func (b *ipcBridge) emitCancelAsync(id string) {
	b.mu.RLock()
	h := b.host
	b.mu.RUnlock()
	if h == nil {
		return
	}
	if err := h.bus.Emit(cancelEvent, map[string]any{"id": id}); err != nil && b.opts.Logf != nil {
		b.opts.Logf("取消事件派发失败(%s): %v", id, err)
	}
}

// cancel 处理父侧的 mmnode/cancel:取消 ctx 并 abort 脚本侧的 signal。
func (b *ipcBridge) cancel(id string) {
	b.mu.Lock()
	req := b.reqs[id]
	b.mu.Unlock()
	if req == nil {
		return
	}
	req.cancel()
	b.emitCancel(id)
}

// acquire 拿一个并发槽;满了按队列上限排队,再满就 -32006。
func (b *ipcBridge) acquire() error {
	limit := b.opts.QueueLimit
	if limit <= 0 {
		limit = defaultQueueLimit
	}
	select {
	case b.slots <- struct{}{}:
		return nil
	default:
	}
	b.queueMu.Lock()
	if b.queued >= limit {
		b.queueMu.Unlock()
		return ipc.NewError(ipc.CodeFrameLimit, "并发与队列都已满")
	}
	b.queued++
	b.queueMu.Unlock()
	defer func() {
		b.queueMu.Lock()
		b.queued--
		b.queueMu.Unlock()
	}()
	select {
	case b.slots <- struct{}{}:
		return nil
	case <-b.conn.Context().Done():
		return ipc.NewError(ipc.CodeCanceled, "连接已关闭")
	}
}

func (b *ipcBridge) release() { <-b.slots }

// invoke 是 mmnode:ipc 的宿主实现:脚本 → 宿主。
func (b *ipcBridge) invoke(ctx context.Context, method, argsJSON string) (string, error) {
	switch method {
	case "request":
		var spec struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &spec); err != nil {
			return "", ipc.NewError(ipc.CodeInvalidParams, "request 参数不是合法 JSON")
		}
		if !b.allowedHost(spec.Method) {
			return "", ipc.NewError(ipc.CodeUnauthorized, "父侧未授权: "+spec.Method)
		}
		var out json.RawMessage
		if err := b.conn.Call(ctx, hostMethodPrefix+spec.Method, spec.Params, &out); err != nil {
			return "", err
		}
		if out == nil {
			return "null", nil
		}
		return string(out), nil
	case "notify":
		var spec struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &spec); err != nil {
			return "", ipc.NewError(ipc.CodeInvalidParams, "notify 参数不是合法 JSON")
		}
		if !b.allowedHost(spec.Method) {
			return "", ipc.NewError(ipc.CodeUnauthorized, "父侧未授权: "+spec.Method)
		}
		if err := b.conn.Notify(ctx, hostMethodPrefix+spec.Method, spec.Params); err != nil {
			return "", err
		}
		return "", nil
	case "emit", "emitBytes":
		// 脚本侧 ctx.emit/emitBytes:按请求 id 找到 sender 发增量块。
		// Send 在信用耗尽时阻塞——这个 invoke goroutine 停住,JS 那边
		// await emit 的 Promise 就不结算,背压由此传回脚本生产者。
		// 旧父侧(没 opt-in)时 sender 是丢弃模式,emit 立刻成功。
		var spec struct {
			ID     string          `json:"id"`
			Data   json.RawMessage `json:"data"`
			Base64 string          `json:"base64"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &spec); err != nil {
			return "", ipc.NewError(ipc.CodeInvalidParams, "emit 参数不是合法 JSON")
		}
		b.mu.RLock()
		req := b.reqs[spec.ID]
		b.mu.RUnlock()
		if req == nil || req.sender == nil {
			return "", ipc.NewError(ipc.CodeCanceled, "请求已结束或已取消,不能再 emit")
		}
		if method == "emit" {
			if err := req.sender.SendRaw(spec.Data); err != nil {
				return "", err
			}
			return "", nil
		}
		// JS→Go 这一跳是进程内 JSON,二进制只能 base64;脚本侧已切成
		// 48 KiB 一块,这里再设上限防单次 invoke 塞大对象(AGENTS §5.6)。
		// Go→父侧的线格式是原始字节分帧,没有 base64 膨胀。
		raw, err := base64.StdEncoding.DecodeString(spec.Base64)
		if err != nil {
			return "", ipc.NewError(ipc.CodeInvalidParams, "emitBytes 的 base64 不合法")
		}
		if len(raw) > 256<<10 {
			return "", ipc.NewError(ipc.CodeFrameLimit, "emitBytes 单块超过 256 KiB,请切分")
		}
		if err := req.sender.SendBytes(raw); err != nil {
			return "", err
		}
		return "", nil
	case "log":
		var spec struct {
			Level  string         `json:"level"`
			Text   string         `json:"text"`
			Fields map[string]any `json:"fields"`
		}
		if err := json.Unmarshal([]byte(argsJSON), &spec); err != nil {
			return "", ipc.NewError(ipc.CodeInvalidParams, "log 参数不是合法 JSON")
		}
		if err := b.conn.Notify(ctx, methodLog, spec); err != nil {
			return "", err
		}
		return "", nil
	case "ready":
		if err := b.sendReady(); err != nil {
			return "", err
		}
		return "", nil
	}
	return "", ipc.NewError(ipc.CodeMethodNotFound, "未知的注入模块调用: "+method)
}

// sendReady 发 mmnode/ready(幂等):handler 名单只在第一次下发。
func (b *ipcBridge) sendReady() error {
	b.mu.Lock()
	if b.readySent {
		b.mu.Unlock()
		return nil
	}
	b.readySent = true
	names := make([]string, 0, len(b.services))
	for name := range b.services {
		names = append(names, name)
	}
	b.mu.Unlock()
	sort.Strings(names)
	return b.conn.Notify(context.WithoutCancel(b.conn.Context()), methodReady, map[string]any{
		"handlers": names,
	})
}

func (b *ipcBridge) setRuntime(rt *jsrt.Runtime) {
	b.mu.Lock()
	b.rt = rt
	b.mu.Unlock()
}

// setHost 记下本地总线:取消信号要经它派发到脚本(见 emitCancel)。
func (b *ipcBridge) setHost(h *localHost) {
	b.mu.Lock()
	b.host = h
	b.mu.Unlock()
}

// requestShutdown 让子侧主流程收尾;幂等。
func (b *ipcBridge) requestShutdown() {
	b.stopOnce.Do(func() { close(b.stopCh) })
}

// fail 在启动失败时通知父侧:父侧需要原因,而不是只看一个 EOF。
func (b *ipcBridge) fail(code int, err error) {
	if err == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(b.conn.Context()), shutdownGrace)
	defer cancel()
	_ = b.conn.Notify(ctx, methodLog, map[string]any{
		"level": "error", "text": err.Error(), "fields": map[string]any{"exitCode": code},
	})
	b.requestShutdown()
}

// handlerError 把 JS 抛出的错误收敛成 JSON-RPC 错误:文本保留(同一个工作目录下的对端),
// 截断避免一条巨大堆栈把帧撑爆。
func handlerError(err error) error {
	if errors.Is(err, jsrt.ErrCPUBudgetExceeded) {
		// 与 -32002(墙钟请求超时)区分:这是忙碌预算,worker 已作废。
		return ipc.NewError(ipc.CodeCPUBudget, err.Error())
	}
	text := err.Error()
	if runes := []rune(text); len(runes) > 400 {
		text = string(runes[:400]) + "…"
	}
	return ipc.NewError(ipc.CodeInternalError, text)
}

// stdioRWC 把 os.Stdin / os.Stdout 拼成读写端;Close 不关进程的标准流。
type stdioRWC struct{}

func (stdioRWC) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }
func (stdioRWC) Write(p []byte) (int, error) { return os.Stdout.Write(p) }
func (stdioRWC) Close() error                { return nil }

// streamRWC 把「一个读端 + 一个写端」(子进程的 stdout/stdin)拼成读写端。
type streamRWC struct {
	r io.ReadCloser
	w io.WriteCloser
}

func (s *streamRWC) Read(p []byte) (int, error)  { return s.r.Read(p) }
func (s *streamRWC) Write(p []byte) (int, error) { return s.w.Write(p) }
func (s *streamRWC) Close() error {
	errR := s.r.Close()
	errW := s.w.Close()
	return errors.Join(errR, errW)
}

// tailBuffer 保留最近 max 字节:子进程崩溃时父侧要能读到原因(设计 §4.11)。
type tailBuffer struct {
	mu   sync.Mutex
	data []byte
	max  int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.max <= 0 {
		t.max = maxStderrTail
	}
	t.data = append(t.data, p...)
	if over := len(t.data) - t.max; over > 0 {
		t.data = append([]byte(nil), t.data[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.data))
}
