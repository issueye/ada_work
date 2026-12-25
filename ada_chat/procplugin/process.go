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
	"sync/atomic"
	"time"

	wire "github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
)

// helloTimeout 是单次启动里等 hello 应答的上限；超时按启动失败处理，
// 下一次请求可重试。等待者自己的 ctx 只约束等待，不缩短这次启动。
const helloTimeout = 30 * time.Second

// 健壮性默认值（ProcessOptions 对应字段为 0 时取这里）。
const (
	defaultShutdownTimeout = 5 * time.Second  // proc.shutdown ack 上限，超时 Kill 兜底
	defaultPingInterval    = 10 * time.Second // 心跳周期
	defaultPingTimeout     = 5 * time.Second  // 单次 proc.ping 应答上限
	defaultEventQueueSize  = 256              // 事件有界队列容量
	defaultBackoffBase     = 1 * time.Second  // 退避基数（指数翻倍）
	defaultBackoffMax      = 30 * time.Second // 退避封顶
	defaultStableAfter     = 30 * time.Second // 存活超过此时长视为稳定，连续崩溃计数清零
	// backoffThreshold 是熔断门槛：连续失败达到此数才进退避。第一次
	// 崩溃/启动失败仍允许下一次请求立即重试（换好 sidecar、偶发崩溃
	// 都不该被罚等），连续崩才快速失败、不再每次付启动代价。
	backoffThreshold = 2
	// exitGrace 是 shutdown ack 后等进程自行退出的上限，超时 Kill。
	exitGrace = 2 * time.Second
)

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
	// RequestTimeout 是单次 Invoke 的默认超时上限，0 表示不设（只受
	// 调用方 ctx 约束）。与调用方 ctx 取更早者。超时经 cancel 帧
	// 传播到 handler。各 client 的超时一律声明在这里，不在调用处写死。
	RequestTimeout time.Duration
	// MethodTimeouts 按方法名覆盖 RequestTimeout（如 index.status
	// 比 index.search 短）；未登记的方法用 RequestTimeout。
	MethodTimeouts map[string]time.Duration
	// ShutdownTimeout 是 Close 优雅停机等 proc.shutdown ack 的上限，
	// 0 取默认 5s；ack 超时或 ack 后进程不退，Kill 兜底。落盘重的
	// sidecar（ada_index 压实）应声明更大的值。
	ShutdownTimeout time.Duration
	// PingInterval / PingTimeout 是心跳看门狗周期与单次应答上限，
	// 0 取默认 10s/5s；PingInterval 为负表示禁用看门狗。ping 无应答
	// 判定挂死：杀进程并走崩溃退避路径，下一次请求按退避规则重启。
	// ping 只证明进程与读循环活着，业务 handler 挂靠请求超时。
	PingInterval time.Duration
	PingTimeout  time.Duration
	// EventQueueSize 是事件有界队列容量，0 取默认 256。队列满时
	// 丢最旧一条（drop-oldest）并计入 Status.DroppedEvents：事件是
	// 状态广播，最新状态比旧状态有价值；慢消费者永不堵读循环，
	// 响应帧分发不受事件洪泛影响。
	EventQueueSize int
	// BackoffBase / BackoffMax 是崩溃退避基数与封顶，0 取默认
	// 1s/30s；BackoffBase 为负表示禁用退避（只计数、不熔断）。
	// 连续失败 >=2 次后，后续请求在退避期内快速失败并明示原因与
	// 可重试时刻，不再每次付 spawn+hello 代价；退避期满自动恢复。
	BackoffBase time.Duration
	BackoffMax  time.Duration
	// StableAfter 是「稳定运行」门槛，0 取默认 30s：进程存活超过
	// 它再退出，连续崩溃计数清零后重新计（偶发崩溃不累积惩罚）。
	StableAfter time.Duration
	// OnEvent 在事件分发 goroutine 上异步串行执行（有界队列 +
	// drop-oldest，见 EventQueueSize）；不要在里面长时间阻塞，
	// 阻塞只会让队列丢旧事件，不会堵响应帧。回调里可以调用
	// Status/PID/Close。
	OnEvent func(event string, payload json.RawMessage)
	// OnExit 在进程意外退出（崩溃、挂死被看门狗杀、启动即崩）后
	// 调用，restartCount 是本轮连续崩溃次数（退避据此计算）；
	// 优雅停机与 Close 主动终止不触发。回调在退出回收 goroutine
	// 上执行、状态已更新（Status 可查最近退出错误/退避），不要
	// 长时间阻塞；回调里调用 Close 会清掉退避（视为人工干预）。
	OnExit func(err error, restartCount int)
	// OnLog 收到子进程 stderr 行；nil 时写宿主 log。
	OnLog func(line string)
}

// ProcessStatus 是宿主侧可查的结构化进程状态，供健康面与进程管理
// Detail 展示：运行/退避、最近退出错误、连续崩溃次数、丢事件数。
type ProcessStatus struct {
	// State: idle（未启动）/ starting / running / backoff（退避中）。
	State string
	PID   int
	// Running 表示当前有活进程（starting 已 spawn 也算）。
	Running bool
	// StartedAt 是当前进程的 spawn 时刻，未运行时为零值。
	StartedAt time.Time
	// RestartCount 是累计意外退出 + 启动失败次数。
	RestartCount int
	// ConsecutiveCrashes 是本轮连续失败次数（稳定运行后清零）。
	ConsecutiveCrashes int
	// LastExitError / LastExitAt 是最近一次意外退出/启动失败。
	LastExitError string
	LastExitAt    time.Time
	// InBackoff / BackoffUntil：退避中时后续请求快速失败，
	// BackoffUntil 是可重试时刻。
	InBackoff    bool
	BackoffUntil time.Time
	// DroppedEvents 是事件队列 drop-oldest 累计丢弃数。
	DroppedEvents int64
}

// Process 是可重用的 RPC 子进程客户端：按需启动、hello 握手、读循环、
// 方法调用、事件回调、断后下次请求自动重启。它不含 PTY/SSH 等业务。
//
// 启动是状态机而非一把大锁：idle → starting → ready，starting 失败回到
// idle（等待者共享同一次启动结果，下一次请求重试）。锁只护状态字段，
// spawn/hello 在锁外进行，所以 Methods/PID/Close 不会被 hello 阻塞；
// Close 能终止正在启动的进程并让等待者收到错误。连续崩溃进指数退避
// 熔断（见 ProcessOptions.BackoffBase），心跳看门狗杀挂死进程，
// Close 走 proc.shutdown 优雅停机、超时 Kill 兜底。
type Process struct {
	opts ProcessOptions

	mu       sync.Mutex
	cur      *running   // ready 的进程；nil 表示未启动或已退出
	starting *startCall // 进行中的一次启动；等待者共享其结果
	hello    HelloInfo  // 最近一次成功握手的 hello，进程退出后保留供查询
	hasHello bool

	// 崩溃退避账本（mu 护）：连续失败计数、退避截止、最近退出。
	consecutive  int
	restartTotal int
	lastExitErr  string
	lastExitAt   time.Time
	backoffUntil time.Time

	droppedEvents atomic.Int64
	eventCh       chan eventItem // OnEvent 非 nil 时才建，drop-oldest 有界队列
}

type eventItem struct {
	event   string
	payload json.RawMessage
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
	cmd       *exec.Cmd
	conn      *wire.Conn
	stdin     io.WriteCloser
	done      chan struct{} // 退出回收完成（状态已记账）后关闭
	methods   []MethodInfo
	startedAt time.Time
	// expected 表示宿主主动终止（优雅停机/Close/hello 失败回收），
	// 退出不算崩溃、不触发 OnExit、不进退避账本。
	expected atomic.Bool
	// counted / exitReason 由 Process.mu 护：watcher 已记账标记与
	// 看门狗给出的挂死原因（优先于信号退出错误展示）。
	counted    bool
	exitReason string
}

func NewProcess(opts ProcessOptions) *Process {
	p := &Process{opts: opts}
	if opts.OnEvent != nil {
		size := opts.EventQueueSize
		if size <= 0 {
			size = defaultEventQueueSize
		}
		p.eventCh = make(chan eventItem, size)
		// 分发 goroutine 与 Process 同寿命：Close 后重启复用同一队列，
		// 旧进程残余事件仍按序投递（状态广播，迟到无害）。
		go p.dispatchEvents()
	}
	return p
}

// dispatchEvents 串行投递事件；消费者慢只让队列丢旧，不堵读循环。
func (p *Process) dispatchEvents() {
	for item := range p.eventCh {
		p.opts.OnEvent(item.event, item.payload)
	}
}

// enqueueEvent 非阻塞入队：满则丢最旧一条并计数（drop-oldest，
// 理由见 ProcessOptions.EventQueueSize）。在读循环上调用，永不阻塞，
// 响应帧分发不被事件洪泛拖住。
func (p *Process) enqueueEvent(event string, payload json.RawMessage) {
	if p.eventCh == nil {
		return
	}
	item := eventItem{event: event, payload: append(json.RawMessage(nil), payload...)}
	select {
	case p.eventCh <- item:
		return
	default:
	}
	// 队列满：挤掉最旧一条再入队；与分发 goroutine 竞争时可能
	// 挤不到（已被取走）或仍满（并发入队），都只计数不阻塞。
	select {
	case <-p.eventCh:
		p.droppedEvents.Add(1)
	default:
	}
	select {
	case p.eventCh <- item:
	default:
		p.droppedEvents.Add(1)
	}
}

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

func (p *Process) shutdownTimeout() time.Duration {
	if p.opts.ShutdownTimeout > 0 {
		return p.opts.ShutdownTimeout
	}
	return defaultShutdownTimeout
}

func (p *Process) stableAfter() time.Duration {
	if p.opts.StableAfter > 0 {
		return p.opts.StableAfter
	}
	return defaultStableAfter
}

// backoffDelay 计算第 consecutive 次连续失败后的退避时长：
// 门槛内为 0，之后 base 翻倍封顶 max。BackoffBase 为负禁用。
func (p *Process) backoffDelay(consecutive int) time.Duration {
	if p.opts.BackoffBase < 0 || consecutive < backoffThreshold {
		return 0
	}
	base := p.opts.BackoffBase
	if base == 0 {
		base = defaultBackoffBase
	}
	maxDelay := p.opts.BackoffMax
	if maxDelay <= 0 {
		maxDelay = defaultBackoffMax
	}
	delay := base
	for i := backoffThreshold; i < consecutive && delay < maxDelay; i++ {
		delay *= 2
	}
	if delay > maxDelay {
		delay = maxDelay
	}
	return delay
}

// recordFailureLocked 记一次意外退出/启动失败并按连续次数排退避。
// 调用方持 p.mu。
func (p *Process) recordFailureLocked(err error) {
	p.consecutive++
	p.restartTotal++
	p.lastExitErr = err.Error()
	p.lastExitAt = time.Now()
	if delay := p.backoffDelay(p.consecutive); delay > 0 {
		p.backoffUntil = p.lastExitAt.Add(delay)
	}
}

// start 返回 ready 进程：已 ready 直接用，starting 则共享同一次启动，
// idle 则发起新启动。退避期内快速失败明示，不 spawn。ctx 只约束本次
// 等待——某个等待者取消不拖累其他等待者，也不杀正在启动的进程。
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
		if now := time.Now(); now.Before(p.backoffUntil) {
			err := fmt.Errorf("独立进程 %s 连续崩溃 %d 次，退避中（%s 后可重试），最近退出：%s",
				p.opts.Executable, p.consecutive,
				p.backoffUntil.Sub(now).Round(time.Millisecond), p.lastExitErr)
			p.mu.Unlock()
			return nil, err
		}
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
		err := errors.New("没有配置独立 RPC 进程可执行文件")
		p.recordStartFailure(nil, err)
		p.finish(call, nil, err)
		return
	}
	// 子进程生命周期不能绑在单次调用 ctx 上，否则第一个请求返回取消
	// （defer cancel）就把常驻进程杀了；故 exec.Command 不带 ctx。
	cmd := exec.Command(p.opts.Executable, p.opts.Args...)
	hideProcessWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		err = fmt.Errorf("接入进程 stdin 失败: %w", err)
		p.recordStartFailure(nil, err)
		p.finish(call, nil, err)
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		err = fmt.Errorf("接入进程 stdout 失败: %w", err)
		p.recordStartFailure(nil, err)
		p.finish(call, nil, err)
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		err = fmt.Errorf("接入进程 stderr 失败: %w", err)
		p.recordStartFailure(nil, err)
		p.finish(call, nil, err)
		return
	}
	if err := cmd.Start(); err != nil {
		err = fmt.Errorf("启动 %s 失败: %w", p.opts.Executable, err)
		p.recordStartFailure(nil, err)
		p.finish(call, nil, err)
		return
	}
	conn := wire.NewConn(context.Background(), stdout, stdin)
	r := &running{cmd: cmd, conn: conn, stdin: stdin, done: make(chan struct{}), startedAt: time.Now()}
	conn.SetEventHandler(p.enqueueEvent)
	go p.watchExit(r)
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
	call.kill = func() { r.expected.Store(true); killRunning(r) }
	aborted := call.aborted
	p.mu.Unlock()
	if aborted {
		r.expected.Store(true)
		killRunning(r)
		waitDone(r, exitGrace)
		p.finish(call, nil, p.abortedErr())
		return
	}

	helloCtx, cancel := context.WithTimeout(context.Background(), helloTimeout)
	raw, err := conn.Request(helloCtx, "hello", nil)
	cancel()
	if err != nil {
		err = fmt.Errorf("RPC hello 失败: %w", err)
		p.failStart(call, r, err)
		return
	}
	var hello HelloInfo
	if err := json.Unmarshal(raw, &hello); err != nil {
		err = fmt.Errorf("RPC hello 应答非法: %w", err)
		p.failStart(call, r, err)
		return
	}
	if err := p.checkHello(hello); err != nil {
		p.failStart(call, r, err)
		return
	}
	r.methods = hello.Methods

	p.mu.Lock()
	if call.aborted {
		// hello 期间被 Close 终止：结果作废，杀进程，等待者收错误。
		p.mu.Unlock()
		r.expected.Store(true)
		killRunning(r)
		waitDone(r, exitGrace)
		p.finish(call, nil, p.abortedErr())
		return
	}
	p.cur = r
	p.hello = hello
	p.hasHello = true
	p.mu.Unlock()
	go p.watchdog(r)
	p.finish(call, r, nil)
}

// failStart 收尾一次已 spawn 的启动失败：进程已自行退出（启动即崩）
// 时 watcher 已记账，不重复计；进程还活着（hello 超时/版本不符）
// 则标记主动回收后杀掉，并把失败原因记进退避账本。等回收完成才
// 发布结果，下一次请求不会与退避记账竞态。
func (p *Process) failStart(call *startCall, r *running, err error) {
	select {
	case <-r.done:
		// 已自行退出：watcher 记账完毕。
	case <-r.conn.Done():
		// 连接已断：多半进程已自行崩溃，等 watcher 记账并触发
		// OnExit，不要抢先标记 expected 把崩溃吞掉。等不到回收
		// （关了 stdout 却不退）才按主动回收杀掉记账。
		if !waitDone(r, time.Second) {
			r.expected.Store(true)
			killRunning(r)
			waitDone(r, exitGrace)
			p.recordStartFailure(r, err)
		}
	default:
		// 进程还活着（hello 超时/版本不符）：主动回收并记账。
		r.expected.Store(true)
		killRunning(r)
		waitDone(r, exitGrace)
		p.recordStartFailure(r, err)
	}
	p.finish(call, nil, err)
}

// recordStartFailure 把一次启动失败记进退避账本；r 非 nil 且 watcher
// 已记账（启动即崩）时跳过，避免双计。
func (p *Process) recordStartFailure(r *running, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r != nil && r.counted {
		return
	}
	p.recordFailureLocked(err)
}

// watchExit 回收一个进程的退出：读循环结束 + Wait 后记账（意外退出
// 进退避账本并触发 OnExit，主动终止只摘除 cur），最后关 done——
// alive() 变假即代表记账完成，下一次 start 不与退避竞态。
func (p *Process) watchExit(r *running) {
	serveErr := r.conn.Serve()
	waitErr := r.cmd.Wait()

	p.mu.Lock()
	if p.cur == r {
		p.cur = nil
	}
	unexpected := !r.expected.Load()
	var exitErr error
	restartCount := 0
	if unexpected {
		switch {
		case r.exitReason != "":
			exitErr = errors.New(r.exitReason)
		case waitErr != nil:
			exitErr = fmt.Errorf("独立进程 %s 意外退出: %w", p.opts.Executable, waitErr)
		case serveErr != nil:
			exitErr = fmt.Errorf("独立进程 %s RPC 已结束: %w", p.opts.Executable, serveErr)
		default:
			exitErr = fmt.Errorf("独立进程 %s 意外退出（退出码 0）", p.opts.Executable)
		}
		// 稳定运行过再崩：连续计数清零后重计，偶发崩溃不累积惩罚。
		if time.Since(r.startedAt) >= p.stableAfter() {
			p.consecutive = 0
			p.backoffUntil = time.Time{}
		}
		p.recordFailureLocked(exitErr)
		r.counted = true
		restartCount = p.consecutive
	}
	close(r.done)
	p.mu.Unlock()

	if unexpected {
		log.Printf("[procplugin] %v", exitErr)
		if p.opts.OnExit != nil {
			p.opts.OnExit(exitErr, restartCount)
		}
	}
}

// watchdog 是心跳看门狗：周期 proc.ping，超时/报错且进程还活着即
// 判定挂死——记明原因、杀进程，退出回收走崩溃退避 + OnExit 路径。
// 进程自行崩溃时 ping 也会报错，但 alive 已假，交给 watcher 记真实
// 退出原因，不误报挂死。
func (p *Process) watchdog(r *running) {
	interval := p.opts.PingInterval
	if interval < 0 {
		return
	}
	if interval == 0 {
		interval = defaultPingInterval
	}
	timeout := p.opts.PingTimeout
	if timeout <= 0 {
		timeout = defaultPingTimeout
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-r.done:
			return
		case <-ticker.C:
		}
		if r.expected.Load() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := r.conn.Request(ctx, PingMethod, nil)
		cancel()
		if err == nil {
			continue
		}
		if r.expected.Load() || !r.alive() {
			return
		}
		p.mu.Lock()
		r.exitReason = fmt.Sprintf("独立进程 %s 心跳超时（proc.ping %s 内无应答: %v），判定挂死并重启",
			p.opts.Executable, timeout, err)
		p.mu.Unlock()
		killRunning(r)
		return
	}
}

// finish 发布一次启动结果并把状态机落回 idle/ready：失败不留残状态，
// 下一次请求重新发起启动（退避期内则快速失败）。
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

// waitDone 等退出回收完成，上限 timeout；返回是否已回收。
func waitDone(r *running, timeout time.Duration) bool {
	select {
	case <-r.done:
		return true
	case <-time.After(timeout):
		return false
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
// 退避期内快速失败，不 spawn。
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
// 下一次 Invoke 自动重新启动（退避期内快速失败）。ctx 取消会向
// sidecar 发 cancel 帧，handler 的 ctx 随之取消（是否真停取决于
// handler 是否尊重 ctx）。超时上限取 ProcessOptions 的
// MethodTimeouts/RequestTimeout，与 ctx 取更早者。
func (p *Process) Invoke(ctx context.Context, method string, params any) (json.RawMessage, error) {
	r, err := p.start(ctx)
	if err != nil {
		return nil, err
	}
	if timeout := p.requestTimeout(method); timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	return r.conn.Request(ctx, method, params)
}

func (p *Process) requestTimeout(method string) time.Duration {
	if timeout, ok := p.opts.MethodTimeouts[method]; ok {
		return timeout
	}
	return p.opts.RequestTimeout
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

// Close 优雅停机：ready 进程先发 proc.shutdown 等清理钩子 ack
// （上限 ShutdownTimeout），再关 stdin 等进程自行退出；任一步超时
// Kill 兜底。starting 期间直接终止启动（还没 hello，无从优雅），
// 等待者收到错误。Close 是人工干预：清掉连续崩溃计数与退避，
// 下一次调用立即重新启动。并发/重复 Close 安全；Close 同步阻塞
// 至多 ShutdownTimeout+exitGrace，正常 ack 时远快于此。
func (p *Process) Close() {
	p.mu.Lock()
	r := p.cur
	p.cur = nil
	p.consecutive = 0
	p.backoffUntil = time.Time{}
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
		p.gracefulShutdown(r)
	}
}

// gracefulShutdown 对 ready 进程执行 proc.shutdown → 关 stdin →
// 等退出，超时 Kill。标记 expected 后退出不算崩溃、不触发 OnExit。
func (p *Process) gracefulShutdown(r *running) {
	r.expected.Store(true)
	if !r.alive() {
		killRunning(r)
		waitDone(r, exitGrace)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), p.shutdownTimeout())
	_, err := r.conn.Request(ctx, ShutdownMethod, nil)
	cancel()
	// ack 到手即知清理钩子已跑完；关 stdin 让 Serve 返回、进程
	// 以 0 退出。ack 失败/超时说明钩子挂死或连接已坏，直接 Kill。
	_ = r.stdin.Close()
	_ = r.conn.Close()
	if err != nil {
		killRunning(r)
	}
	if !waitDone(r, exitGrace) {
		killRunning(r)
		waitDone(r, exitGrace)
	}
}

// Status 返回结构化进程状态（不触发启动、不阻塞 hello）：
// 运行/退避、最近退出错误、连续崩溃次数、丢事件数，供健康面与
// 进程管理 Detail 展示。
func (p *Process) Status() ProcessStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := ProcessStatus{
		State:              "idle",
		RestartCount:       p.restartTotal,
		ConsecutiveCrashes: p.consecutive,
		LastExitError:      p.lastExitErr,
		LastExitAt:         p.lastExitAt,
		BackoffUntil:       p.backoffUntil,
		DroppedEvents:      p.droppedEvents.Load(),
	}
	r := p.cur
	if r == nil && p.starting != nil {
		r = p.starting.r
		st.State = "starting"
	}
	if r != nil && r.alive() && r.cmd.Process != nil {
		st.PID = r.cmd.Process.Pid
		st.Running = true
		st.StartedAt = r.startedAt
		if p.cur == r {
			st.State = "running"
			// 稳定运行中：连续崩溃账本清零，健康面不再报旧账。
			if time.Since(r.startedAt) >= p.stableAfter() && p.consecutive > 0 {
				p.consecutive = 0
				p.backoffUntil = time.Time{}
				st.ConsecutiveCrashes = 0
				st.BackoffUntil = time.Time{}
			}
		}
	}
	if st.State == "idle" && time.Now().Before(p.backoffUntil) {
		st.State = "backoff"
		st.InBackoff = true
	}
	return st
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
