package bridge

// TS 插件的后台监听调度:内核监听器只做一次 JSON 拷贝并立即返回,
// 真正的处理回到插件自己的 JS 运行时上按队列执行。
//
// 存在的理由:内核给单个监听器的默认上限是 200ms,而一次模型调用/大文件
// 扫描远超它;执行层又是「一次调用一次 loop.Run」,调用结束留不下定时器。
// 没有这一层,每个「事件触发的长任务」都得配一个 Go 驱动(见 docs/ts-background.md)。

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// defaultTaskTimeout 是后台监听单次执行的默认预算。
	// 与工具超时同量级:任务跑太久会把插件的 JS 工作协程占住。
	defaultTaskTimeout = 30 * time.Second
	// maxTaskTimeout 是 JS 侧 timeoutMs 的上限。
	maxTaskTimeout = 120 * time.Second
	// taskQueueSize 是每个插件的待处理后台上限。满时丢弃并计数,绝不阻塞事件。
	taskQueueSize = 16
)

// bgTask 是一次待执行的后台监听。
type bgTask struct {
	event   string
	base    context.Context // 事件上下文,已去掉取消(保留 session/workspace/principal)
	payload json.RawMessage
	invoke  func(ctx context.Context, payload any) (any, error)
	timeout time.Duration
}

// taskRunner 串行执行一个插件的后台监听;life 随插件卸载取消。
type taskRunner struct {
	log     *slog.Logger
	life    context.Context
	cancel  context.CancelFunc
	queue   chan bgTask
	once    sync.Once
	dropped atomic.Uint64
	failed  atomic.Uint64
}

// newTaskRunner 创建一个插件级后台队列。log 应带插件名。
func newTaskRunner(log *slog.Logger) *taskRunner {
	life, cancel := context.WithCancel(context.Background())
	r := &taskRunner{
		log: log, life: life, cancel: cancel,
		queue: make(chan bgTask, taskQueueSize),
	}
	go r.loop()
	return r
}

// normalizeTaskTimeout 把 JS 给的 timeoutMs 收敛到 [default, max]。
func normalizeTaskTimeout(d time.Duration) time.Duration {
	if d <= 0 {
		return defaultTaskTimeout
	}
	if d > maxTaskTimeout {
		return maxTaskTimeout
	}
	return d
}

// listenerPayload 与同步监听保持同一形状:一个参数就是该参数,多个参数是数组。
func listenerPayload(args []any) any {
	switch len(args) {
	case 0:
		return nil
	case 1:
		return args[0]
	default:
		return args
	}
}

// submit 入队一次后台执行。调用方是内核监听器,必须立刻返回:
// 队列满或插件已卸载时只记日志/计数,不阻塞事件链。
func (r *taskRunner) submit(base context.Context, event string, timeout time.Duration, payload json.RawMessage,
	invoke func(ctx context.Context, payload any) (any, error)) {
	if r.life.Err() != nil {
		return
	}
	if base == nil {
		base = context.Background()
	}
	task := bgTask{
		event: event, base: context.WithoutCancel(base), payload: payload,
		invoke: invoke, timeout: normalizeTaskTimeout(timeout),
	}
	select {
	case r.queue <- task:
	default:
		n := r.dropped.Add(1)
		r.log.Warn("TS 后台任务队列已满,丢弃", "event", event, "dropped", n)
	}
}

// loop 串行执行队列。任务 ctx 由「事件上下文(去取消) + 预算」组成,
// 插件卸载时 life 取消会一并中断在跑的任务(jsrt 的取消语义)。
func (r *taskRunner) loop() {
	for {
		select {
		case <-r.life.Done():
			return
		case task := <-r.queue:
			ctx, cancel := context.WithTimeout(task.base, task.timeout)
			stop := context.AfterFunc(r.life, cancel)
			_, err := task.invoke(ctx, task.payload)
			stop()
			cancel()
			if err != nil && r.life.Err() == nil {
				n := r.failed.Add(1)
				r.log.Warn("TS 后台任务失败", "event", task.event, "err", err, "failed", n)
			}
		}
	}
}

// close 取消在跑/待跑的任务并停掉调度协程;可重复调用。
func (r *taskRunner) close() { r.once.Do(r.cancel) }
