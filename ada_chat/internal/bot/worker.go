// worker.go 是桌面宿主对 mmnode worker 的进程管理(设计 §4.11「谁负责重启」、P3)。
//
// 分工不变:mmnode 只保证「干净退出 + 可观测」,重启/退避/熔断属于桌面管理器的策略 ——
// 与机器人进程的 keeper 用同一套常数与同一套判定语义(窗口预算、连续失败熔断、
// 主动停止不重启),只是管理的对象从「agent 进程」换成「mmnode worker」。
//
// 为什么单独一个管理器而不是塞进 keeper:keeper 的目标是「实例 + 成员机器人」,
// worker 没有成员、也没有 UI 成员广播;两者共享的是**策略**,不是状态表。
package bot

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"time"

	"github.com/issueye/ada_jsrt/mmnode"
)

// WorkerPolicy 是 worker 的重启策略;零值等价 keeper 的默认值(1s 起、60s 封顶、5 次熔断、10m 窗口)。
type WorkerPolicy struct {
	Base   time.Duration
	Max    time.Duration
	Limit  int
	Window time.Duration
}

// WorkerSpec 描述一个受管的 mmnode worker。
type WorkerSpec struct {
	// Script 是入口脚本,相对 Options.Root。
	Script string
	// Options 是给 mmnode 的配置(Root/Permissions/Router/HostMethods/Timeout...)。
	Options mmnode.ServeOptions
	// Inproc 为真时用 mmnode.Serve(进程内直连),否则 mmnode.Spawn 子进程。
	// 桌面默认走 Spawn(崩溃隔离);测试与嵌入式场景用 Inproc(快、无外部二进制)。
	Inproc bool
	// Policy 是重启策略。
	Policy WorkerPolicy
}

// WorkerState 是对外可观察的状态(UI 与测试都据此断言)。
type WorkerState struct {
	// Running 表示当前有一份 worker 活着。
	Running bool
	// Attempts 是连续失败次数(稳定运行后退避会清零,由调用方 ResetStable 触发)。
	Attempts int
	// Exhausted 表示已熔断:不再自动重启,等人工介入。
	Exhausted bool
	// LastExit 是最近一次退出的原因(人可读)。
	LastExit string
	// NextAt 是计划中的下一次重启时刻;零值表示没有排期。
	NextAt time.Time
}

// WorkerManager 管一条 worker 的生命周期:启动、调用、崩溃后按退避重启、主动停止不重启。
type WorkerManager struct {
	mu   sync.Mutex
	spec WorkerSpec
	w    *mmnode.Worker

	attempts  int
	fails     []time.Time
	nextAt    time.Time
	timer     *time.Timer
	stopped   bool
	exhausted bool
	lastExit  string
	running   bool
	started   bool
}

// NewWorkerManager 构造管理器;它不会自己启动,调用 Start 才开始。
func NewWorkerManager(spec WorkerSpec) *WorkerManager {
	return &WorkerManager{spec: spec}
}

// Start 启动第一份 worker;失败也进退避流程(与机器人进程一致:启动失败也算失败)。
func (m *WorkerManager) Start(ctx context.Context) error {
	m.mu.Lock()
	m.stopped = false
	m.started = true
	m.mu.Unlock()
	return m.start(ctx)
}

// Call 调一个 handler;worker 不在时返回错误(调用方决定要不要等重启)。
func (m *WorkerManager) Call(ctx context.Context, handler string, params, out any) error {
	m.mu.Lock()
	w := m.w
	m.mu.Unlock()
	if w == nil {
		return fmt.Errorf("worker 未运行(等待重启或已熔断)")
	}
	return w.Call(ctx, handler, params, out)
}

// Stop 主动停止:关掉 worker 并撤掉重启排期。**崩溃与主动停止必须可区分** ——
// 只有前者会重启(设计决策 6)。
func (m *WorkerManager) Stop(ctx context.Context) error {
	m.mu.Lock()
	m.stopped = true
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.nextAt = time.Time{}
	w := m.w
	m.w = nil
	m.running = false
	m.mu.Unlock()
	if w == nil {
		return nil
	}
	return w.Close(ctx)
}

// State 返回当前状态快照。
func (m *WorkerManager) State() WorkerState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return WorkerState{
		Running: m.running, Attempts: m.attempts, Exhausted: m.exhausted,
		LastExit: m.lastExit, NextAt: m.nextAt,
	}
}

// start 起一份 worker 并挂上崩溃监听。
func (m *WorkerManager) start(ctx context.Context) error {
	m.mu.Lock()
	if m.stopped || m.exhausted {
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()

	w, err := m.spawn(ctx)
	if err != nil {
		m.onFailure(ctx, "启动失败: "+err.Error())
		return err
	}

	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		_ = w.Close(ctx)
		return nil
	}
	m.w = w
	m.running = true
	m.mu.Unlock()

	go m.watch(ctx, w)
	return nil
}

// spawn 按 Inproc 决定走进程内直连还是子进程。
func (m *WorkerManager) spawn(ctx context.Context) (*mmnode.Worker, error) {
	if m.spec.Inproc {
		return mmnode.Serve(ctx, m.spec.Script, m.spec.Options)
	}
	return mmnode.Spawn(ctx, m.spec.Script, m.spec.Options)
}

// watch 等一份 worker 结束;主动停止时不重启,否则按退避排期。
func (m *WorkerManager) watch(ctx context.Context, w *mmnode.Worker) {
	<-w.Done()

	// 回收退出码/错误:Worker.Close 会把非 0 退出包装成 *mmnode.ExitError。
	err := w.Close(context.WithoutCancel(ctx))
	reason := "正常退出"
	if err != nil {
		reason = err.Error()
	}

	m.mu.Lock()
	current := m.w == w
	if current {
		m.w = nil
		m.running = false
	}
	stopped := m.stopped
	m.mu.Unlock()
	if !current || stopped {
		// 已被替换或主动停止:这次退出不参与重启决策。
		return
	}
	m.onFailure(ctx, reason)
}

// onFailure 记一次失败并按退避排期;熔断后不再重启。
func (m *WorkerManager) onFailure(ctx context.Context, reason string) {
	now := time.Now()
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	m.attempts++
	m.fails = append(m.fails, now)
	m.lastExit = reason
	window := durationOr(m.spec.Policy.Window, defaultRestartWindow)
	kept := m.fails[:0]
	for _, at := range m.fails {
		if now.Sub(at) <= window {
			kept = append(kept, at)
		}
	}
	m.fails = kept
	limit := intOr(m.spec.Policy.Limit, defaultRestartLimit)
	if m.attempts >= limit || len(m.fails) >= limit {
		m.exhausted = true
		m.nextAt = time.Time{}
		m.mu.Unlock()
		return
	}
	delay := workerBackoff(m.spec.Policy, m.attempts)
	m.nextAt = now.Add(delay)
	if m.timer != nil {
		m.timer.Stop()
	}
	gen := m.attempts
	m.timer = time.AfterFunc(delay, func() {
		m.mu.Lock()
		stale := m.stopped || m.exhausted || m.attempts != gen
		m.mu.Unlock()
		if stale {
			return
		}
		_ = m.start(ctx)
	})
	m.mu.Unlock()
}

// workerBackoff 与机器人 keeper 的 backoff 同一公式:base 起指数增长、封顶 max、±20% 抖动。
//
// 抖动是为了让同时崩溃的多个 worker 不要同一时刻抢资源;下限 1ms 避免定时器退化成忙等。
func workerBackoff(p WorkerPolicy, attempt int) time.Duration {
	base := durationOr(p.Base, defaultRestartBase)
	max := durationOr(p.Max, defaultRestartMax)
	d := base
	for i := 1; i < attempt; i++ {
		d *= 2
		if d >= max {
			d = max
			break
		}
	}
	jittered := time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
	if jittered < time.Millisecond {
		jittered = time.Millisecond
	}
	if jittered > max {
		jittered = max
	}
	return jittered
}

// durationOr 返回 v,零值时回落 fallback。
func durationOr(v, fallback time.Duration) time.Duration {
	if v <= 0 {
		return fallback
	}
	return v
}

// intOr 返回 v,零值时回落 fallback。
func intOr(v, fallback int) int {
	if v <= 0 {
		return fallback
	}
	return v
}
