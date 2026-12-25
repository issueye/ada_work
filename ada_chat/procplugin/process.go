package procplugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	wire "github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
)

// helloTimeout 是单次启动里等 hello 应答的上限；超时按启动失败处理，
// 下一次请求可重试。等待者自己的 ctx 只约束等待，不缩短这次启动。
const helloTimeout = 30 * time.Second

// ProcessOptions 描述一个 stdio 独立进程 RPC 客户端。
type ProcessOptions struct {
	Executable string
	Args       []string
	// ExpectProtocol 是期望的 hello.protocol，精确匹配；0 表示现行
	// procplugin.Protocol。不符即启动失败并要求重新构建 sidecar，
	// 不做双协议兜底。
	ExpectProtocol int
	// MinVersion 是期望的最低 hello.version（点分数字，如 "0.2.0"）；
	// 空表示不校验。实际更旧或无法解析时启动失败并要求重新构建。
	MinVersion string
	// OnEvent 在连接读循环上同步执行；不要在里面阻塞。
	OnEvent func(event string, payload json.RawMessage)
	// OnLog 收到子进程 stderr 行；nil 时写宿主 log。
	OnLog func(line string)
}

// Process 是可重用的 RPC 子进程客户端：按需启动、hello 握手、读循环、
// 方法调用、事件回调、断后下次请求自动重启。它不含 PTY/SSH 等业务。
//
// 启动是状态机而非一把大锁：idle → starting → ready，starting 失败回到
// idle（等待者共享同一次启动结果，下一次请求重试）。锁只护状态字段，
// spawn/hello 在锁外进行，所以 Methods/PID/Close 不会被 hello 阻塞；
// Close 能终止正在启动的进程并让等待者收到错误。
type Process struct {
	opts ProcessOptions

	mu       sync.Mutex
	cur      *running   // ready 的进程；nil 表示未启动或已退出
	starting *startCall // 进行中的一次启动；等待者共享其结果
	hello    HelloInfo  // 最近一次成功握手的 hello，进程退出后保留供查询
	hasHello bool
}

// startCall 是一次启动的共享结果。done 关闭后 r/err 才可读（channel
// 关闭提供 happens-before）；其余字段由 Process.mu 护。
type startCall struct {
	done    chan struct{}
	r       *running // spawn 后即登记（PID 可见），成功时即 ready 进程
	err     error
	kill    func() // spawn 后登记的终止闭包，Close 在 starting 期间调用
	aborted bool   // Close 已终止本次启动：结果作废，不得发布为 ready
}

type running struct {
	cmd     *exec.Cmd
	conn    *wire.Conn
	stdin   io.WriteCloser
	done    chan struct{} // 读循环结束且进程已回收
	methods []MethodInfo
}

func NewProcess(opts ProcessOptions) *Process { return &Process{opts: opts} }

// alive 报告进程是否还可用：读循环或进程回收任一结束即视为已死。
func (r *running) alive() bool {
	select {
	case <-r.done:
		return false
	default:
	}
	select {
	case <-r.conn.Done():
		return false
	default:
		return true
	}
}

// start 返回 ready 进程：已 ready 直接用，starting 则共享同一次启动，
// idle 则发起新启动。ctx 只约束本次等待——某个等待者取消不拖累其他
// 等待者，也不杀正在启动的进程。
func (p *Process) start(ctx context.Context) (*running, error) {
	p.mu.Lock()
	if p.cur != nil {
		if p.cur.alive() {
			r := p.cur
			p.mu.Unlock()
			return r, nil
		}
		p.cur = nil // 已崩溃/退出：落回 idle，下面重新启动
	}
	call := p.starting
	if call == nil {
		call = &startCall{done: make(chan struct{})}
		p.starting = call
		go p.doStart(call)
	}
	p.mu.Unlock()

	select {
	case <-call.done:
		return call.r, call.err
	case <-ctx.Done():
		return nil, fmt.Errorf("等待独立进程 %s 启动被取消: %w", p.opts.Executable, ctx.Err())
	}
}

// doStart 在独立 goroutine 里完成 spawn + hello，结果经 finish 发布给
// 全部等待者。hello 用自有超时而非任一等待者的 ctx。
func (p *Process) doStart(call *startCall) {
	if p.opts.Executable == "" {
		p.finish(call, nil, errors.New("没有配置独立 RPC 进程可执行文件"))
		return
	}
	// 子进程生命周期不能绑在单次调用 ctx 上，否则第一个请求返回取消
	// （defer cancel）就把常驻进程杀了；故 exec.Command 不带 ctx。
	cmd := exec.Command(p.opts.Executable, p.opts.Args...)
	hideProcessWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		p.finish(call, nil, fmt.Errorf("接入进程 stdin 失败: %w", err))
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		p.finish(call, nil, fmt.Errorf("接入进程 stdout 失败: %w", err))
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		p.finish(call, nil, fmt.Errorf("接入进程 stderr 失败: %w", err))
		return
	}
	if err := cmd.Start(); err != nil {
		p.finish(call, nil, fmt.Errorf("启动 %s 失败: %w", p.opts.Executable, err))
		return
	}
	conn := wire.NewConn(context.Background(), stdout, stdin)
	r := &running{cmd: cmd, conn: conn, stdin: stdin, done: make(chan struct{})}
	conn.SetEventHandler(func(event string, payload json.RawMessage) {
		if p.opts.OnEvent != nil {
			p.opts.OnEvent(event, payload)
		}
	})
	go func() {
		err := conn.Serve()
		_ = cmd.Wait()
		close(r.done)
		p.mu.Lock()
		if p.cur == r {
			p.cur = nil
		}
		p.mu.Unlock()
		if err != nil {
			log.Printf("[procplugin] %s RPC 已结束: %v", p.opts.Executable, err)
		}
	}()
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			if p.opts.OnLog != nil {
				p.opts.OnLog(sc.Text())
			} else {
				log.Printf("[procplugin] %s", sc.Text())
			}
		}
	}()

	// 登记 kill 闭包供 starting 期间的 Close 使用；若 Close 已先行
	// 标记 aborted，立即自杀并报错，不进 hello。
	p.mu.Lock()
	call.r = r
	call.kill = func() { killRunning(r) }
	aborted := call.aborted
	p.mu.Unlock()
	if aborted {
		killRunning(r)
		p.finish(call, nil, p.abortedErr())
		return
	}

	helloCtx, cancel := context.WithTimeout(context.Background(), helloTimeout)
	raw, err := conn.Request(helloCtx, "hello", nil)
	cancel()
	if err != nil {
		killRunning(r)
		p.finish(call, nil, fmt.Errorf("RPC hello 失败: %w", err))
		return
	}
	var hello HelloInfo
	if err := json.Unmarshal(raw, &hello); err != nil {
		killRunning(r)
		p.finish(call, nil, fmt.Errorf("RPC hello 应答非法: %w", err))
		return
	}
	if err := p.checkHello(hello); err != nil {
		killRunning(r)
		p.finish(call, nil, err)
		return
	}
	r.methods = hello.Methods

	p.mu.Lock()
	if call.aborted {
		// hello 期间被 Close 终止：结果作废，杀进程，等待者收错误。
		p.mu.Unlock()
		killRunning(r)
		p.finish(call, nil, p.abortedErr())
		return
	}
	p.cur = r
	p.hello = hello
	p.hasHello = true
	p.mu.Unlock()
	p.finish(call, r, nil)
}

// finish 发布一次启动结果并把状态机落回 idle/ready：失败不留残状态，
// 下一次请求重新发起启动。
func (p *Process) finish(call *startCall, r *running, err error) {
	p.mu.Lock()
	if p.starting == call {
		p.starting = nil
	}
	p.mu.Unlock()
	call.r = r
	call.err = err
	close(call.done)
}

func (p *Process) abortedErr() error {
	return fmt.Errorf("独立进程 %s 启动已被 Close 终止", p.opts.Executable)
}

// killRunning 终止一个进程：先关连接/stdin 再杀进程兜底。全部非阻塞，
// 可在 starting 期间由 Close 调用以打断卡住的 hello。
func killRunning(r *running) {
	_ = r.conn.Close()
	_ = r.stdin.Close()
	if r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
	}
}

// checkHello 校验 hello 的 protocol/version 与期望是否相符；不符给
// 报清期望与实际、要求重新构建 sidecar 的可操作错误。
func (p *Process) checkHello(hello HelloInfo) error {
	expect := p.opts.ExpectProtocol
	if expect == 0 {
		expect = Protocol
	}
	if hello.Protocol != expect {
		return fmt.Errorf("独立进程 %s 协议不兼容：期望 protocol=%d，实际 protocol=%d（server=%s version=%s），请重新构建 sidecar 后再试",
			p.opts.Executable, expect, hello.Protocol, hello.Server, hello.Version)
	}
	if p.opts.MinVersion != "" {
		cmp, ok := compareVersion(hello.Version, p.opts.MinVersion)
		if !ok {
			return fmt.Errorf("独立进程 %s 版本无法识别：期望 version>=%s，实际 version=%q（server=%s protocol=%d），请重新构建 sidecar 后再试",
				p.opts.Executable, p.opts.MinVersion, hello.Version, hello.Server, hello.Protocol)
		}
		if cmp < 0 {
			return fmt.Errorf("独立进程 %s 版本过旧：期望 version>=%s，实际 version=%s（server=%s protocol=%d），请重新构建 sidecar 后再试",
				p.opts.Executable, p.opts.MinVersion, hello.Version, hello.Server, hello.Protocol)
		}
	}
	return nil
}

// compareVersion 比较点分数字版本（容忍 v 前缀与 -后缀，缺段按 0）。
// 任一无法解析时 ok=false。
func compareVersion(a, b string) (cmp int, ok bool) {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return 0, false
	}
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x < y {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func parseVersion(s string) ([]int, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return nil, false
	}
	parts := strings.Split(s, ".")
	out := make([]int, len(parts))
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

// Ensure 确保子进程已启动并完成 hello；主要供读取接口清单。
// 并发 Ensure/Invoke 共享同一次启动；ctx 只约束本次等待。
func (p *Process) Ensure(ctx context.Context) error {
	_, err := p.start(ctx)
	return err
}

// Methods 返回 hello.methods；进程尚未 ready 时返回 nil（不阻塞、不触发启动）。
func (p *Process) Methods() []MethodInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur == nil || !p.cur.alive() {
		return nil
	}
	return append([]MethodInfo(nil), p.cur.methods...)
}

// Hello 返回最近一次成功握手的 hello（server/version/protocol/extensions/
// methods）；进程退出或 Close 后仍保留，供诊断与扩展登记查询。第二个
// 返回值报告是否曾成功握手过。
func (p *Process) Hello() (HelloInfo, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	hello := p.hello
	hello.Extensions = append([]string(nil), hello.Extensions...)
	hello.Methods = append([]MethodInfo(nil), hello.Methods...)
	return hello, p.hasHello
}

// Extensions 返回最近一次成功握手公布的扩展名（hello.extensions 副本），
// 供宿主登记单源化使用；从未握手成功时返回 nil。
func (p *Process) Extensions() []string {
	hello, ok := p.Hello()
	if !ok {
		return nil
	}
	return hello.Extensions
}

// Invoke 请求一个方法并返回原始结果 JSON；进程已死时本次可能报错，
// 下一次 Invoke 自动重新启动。ctx 取消会向 sidecar 发 cancel 帧，
// handler 的 ctx 随之取消（是否真停取决于 handler 是否尊重 ctx）。
func (p *Process) Invoke(ctx context.Context, method string, params any) (json.RawMessage, error) {
	r, err := p.start(ctx)
	if err != nil {
		return nil, err
	}
	return r.conn.Request(ctx, method, params)
}

// Call 是 Invoke + JSON 解码的便利封装。
func (p *Process) Call(ctx context.Context, method string, params, out any) error {
	raw, err := p.Invoke(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("RPC %s 响应非法: %w", method, err)
	}
	return nil
}

// Close 终止当前进程（ready 或 starting 均可，不被 hello 阻塞）：
// starting 的等待者收到错误，ready 的在途请求随连接关闭失败。
// Close 后下一次调用重新启动。
func (p *Process) Close() {
	p.mu.Lock()
	r := p.cur
	p.cur = nil
	var kill func()
	if call := p.starting; call != nil {
		call.aborted = true
		kill = call.kill
		// 摘除进行中启动：下一次请求立即发起新启动，不必等旧启动收尾；
		// 旧启动的等待者仍经 call.done 收到错误。
		p.starting = nil
	}
	p.mu.Unlock()
	if kill != nil {
		kill()
	}
	if r != nil {
		killRunning(r)
	}
}

// PID 返回子进程 PID（ready 或 starting 中已 spawn 均可），不触发启动、
// 不被 hello 阻塞。
func (p *Process) PID() (int, bool) {
	p.mu.Lock()
	r := p.cur
	if r == nil && p.starting != nil {
		r = p.starting.r
	}
	p.mu.Unlock()
	if r == nil || !r.alive() || r.cmd.Process == nil {
		return 0, false
	}
	return r.cmd.Process.Pid, true
}
