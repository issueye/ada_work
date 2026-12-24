// 本文件是 CPU 硬限额的看门狗:给单次调用(与启动、后台回调)设忙碌时间预算,
// 超限中断 JS 并把运行时标记为损坏,错误以 ErrCPUBudgetExceeded 明示。
//
// 为什么用探针采样而不是线程 CPU 时间:moejs 没有 fuel/指令计数 API,JS 又跑在
// 事件循环 goroutine 上(Resident 下由 eventloop 自己起,宿主拿不到它的 OS 线程),
// 跨平台读线程 CPU 时间要钉线程 + 三套系统调用。探针的判据与要防的危害同形:
// 事件循环在采样间隔内连一个空任务都跑不到,说明它正被同步 JS(或同步宿主回调)
// 占住——这正是死循环卡死 worker 的形态。等待定时器/IO/宿主异步时循环能响应
// 探针,不计入预算,所以墙钟再长的等待型任务也不会被误杀。
//
// 计量是采样近似:粒度为采样间隔(预算/20,收进 [2ms, 50ms]),让出循环的短片段
// 按采样计入,误差不超过一个间隔。语义细节见 Limits.CPUBudget 的注释与
// docs/mmnode-design.md 的限额一节。
package jsrt

import (
	"fmt"
	"sync"
	"time"

	"github.com/MoeForge/moejs"
)

// cpuWatch 是单个运行时的 CPU 看门狗。budget 为零时不创建(不限)。
type cpuWatch struct {
	rt       *Runtime
	budget   time.Duration
	interval time.Duration

	mu        sync.Mutex
	inflight  map[uint64]*cpuCall
	nextID    uint64
	streak    time.Duration // 无在途调用时后台回调的连续忙碌累计
	probeSeq  uint64        // 已投递的探针序号
	probeDone uint64        // 已执行的探针序号
	killed    bool
	killErr   error
	killCh    chan struct{}
	stopCh    chan struct{}
	stopOnce  sync.Once
}

// cpuCall 是一次在途调用的忙碌累计。同一运行时并发在途的调用共享计量:
// 循环忙碌时每个在途调用都计入(无法归因到具体哪一个,见 Limits.CPUBudget)。
type cpuCall struct {
	label string
	busy  time.Duration
}

// newCPUWatch 按预算创建看门狗并起采样协程;预算为零返回 nil(不限)。
func newCPUWatch(rt *Runtime, budget time.Duration) *cpuWatch {
	if budget <= 0 {
		return nil
	}
	interval := budget / 20
	if interval < 2*time.Millisecond {
		interval = 2 * time.Millisecond
	}
	if interval > 50*time.Millisecond {
		interval = 50 * time.Millisecond
	}
	w := &cpuWatch{
		rt:       rt,
		budget:   budget,
		interval: interval,
		inflight: make(map[uint64]*cpuCall),
		killCh:   make(chan struct{}),
		stopCh:   make(chan struct{}),
	}
	go w.run()
	return w
}

// stop 停采样协程;Close/shutdown 时调用,可重复。
func (w *cpuWatch) stop() {
	if w == nil {
		return
	}
	w.stopOnce.Do(func() { close(w.stopCh) })
}

// register 登记一次在途调用,返回注销函数。无看门狗时是空操作。
func (r *Runtime) cpuRegister(label string) func() {
	w := r.cpu
	if w == nil {
		return func() {}
	}
	w.mu.Lock()
	w.nextID++
	id := w.nextID
	w.inflight[id] = &cpuCall{label: label}
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		delete(w.inflight, id)
		w.mu.Unlock()
	}
}

// cpuKillCh 在 CPU 超限终止时关闭;无看门狗时返回 nil(在 select 里永不就绪)。
func (r *Runtime) cpuKillCh() <-chan struct{} {
	if r.cpu == nil {
		return nil
	}
	return r.cpu.killCh
}

// cpuKillErr 返回已发生的 CPU 超限错误;未超限返回 nil。
func (r *Runtime) cpuKillErr() error {
	w := r.cpu
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.killed {
		return w.killErr
	}
	return nil
}

// cpuErrOr 在已发生 CPU 超限时用超限错误替换 err:常驻调用的结算回调只带
// 文本,会把 ErrCPUBudgetExceeded 的身份丢掉,这里补回可 errors.Is 的原始错误。
func (r *Runtime) cpuErrOr(err error) error {
	if err != nil {
		if killErr := r.cpuKillErr(); killErr != nil {
			return killErr
		}
	}
	return err
}

// run 是采样循环:每间隔投递或检查一个探针。
func (w *cpuWatch) run() {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	last := time.Now()
	for {
		select {
		case <-w.stopCh:
			return
		case now := <-ticker.C:
			elapsed := now.Sub(last)
			last = now
			if w.tick(elapsed) {
				return
			}
		}
	}
}

// tick 做一次采样,返回 true 表示看门狗已终止(超限或运行时已关)。
func (w *cpuWatch) tick(elapsed time.Duration) bool {
	w.mu.Lock()
	if w.killed {
		w.mu.Unlock()
		return true
	}
	w.mu.Unlock()

	// 只在「可能有 JS 在跑」时采样:有在途调用,或 Resident 循环常驻
	// (后台定时器回调随时可能烧 CPU)。Scoped 空闲期不投探针,免得探针
	// 任务把本该退出的 loop.Run 吊住、或在下一次调用里冒充响应。
	w.rt.mu.Lock()
	loop, resident, closed, broken := w.rt.loop, w.rt.resident, w.rt.closed, w.rt.broken
	w.rt.mu.Unlock()
	w.mu.Lock()
	active := loop != nil && !closed && !broken && (resident || len(w.inflight) > 0)
	if !active {
		// 作废未执行的探针:它可能还排在循环队列里,下次执行时序号已过期,
		// 不能被当成「循环刚响应过」。
		w.probeDone = w.probeSeq
		w.streak = 0
		w.mu.Unlock()
		return closed
	}
	if w.probeSeq > w.probeDone {
		// 探针在一个间隔内没被执行:循环被同步执行占住,计入忙碌。
		// 采样协程自己被系统延迟时 elapsed 会偏大,封顶在 1.5 个间隔,
		// 免得整机卡顿被算成脚本烧 CPU。
		charge := elapsed
		if max := w.interval * 3 / 2; charge > max {
			charge = max
		}
		label, over := w.chargeLocked(charge)
		w.mu.Unlock()
		if over {
			w.kill(label)
			return true
		}
		return false
	}
	// 探针已被执行:循环响应过,后台连续忙碌清零;在途调用的累计保留
	// (预算是单次调用的总忙碌,不是连续忙碌)。
	w.streak = 0
	w.probeSeq++
	seq := w.probeSeq
	w.mu.Unlock()
	if !loop.RunOnLoop(func(*moejs.Runtime) { w.probeRan(seq) }) {
		// 循环已终止:探针不会执行,作废它,免得下一 tick 误判忙碌。
		w.mu.Lock()
		if w.probeDone < seq {
			w.probeDone = seq
		}
		w.mu.Unlock()
	}
	return false
}

// probeRan 是探针任务本体:只记序号,不碰 JS 世界。
func (w *cpuWatch) probeRan(seq uint64) {
	w.mu.Lock()
	if w.probeDone < seq {
		w.probeDone = seq
	}
	w.mu.Unlock()
}

// chargeLocked 把一段忙碌时间计入在途调用(或后台连续累计),
// 返回超限的标签;未超限返回空。调用方持有 w.mu。
func (w *cpuWatch) chargeLocked(charge time.Duration) (string, bool) {
	if len(w.inflight) == 0 {
		w.streak += charge
		if w.streak >= w.budget {
			return "后台回调", true
		}
		return "", false
	}
	var over string
	for _, c := range w.inflight {
		c.busy += charge
		if c.busy >= w.budget && over == "" {
			over = c.label
		}
	}
	return over, over != ""
}

// kill 执行超限终止:中断 JS、标记损坏、发事件、唤醒等待者。
// 顺序有讲究:先中断再关 killCh,等待者醒来时 JS 已经在收尾;
// 运行时作废是明示的代价(与取消同级),宿主靠 OnBroken/事件重建,
// 不允许把半执行的运行时继续复用。
func (w *cpuWatch) kill(label string) {
	err := fmt.Errorf("%w: %s 的忙碌时间超过预算 %s(采样近似,等待不计),运行时已作废",
		ErrCPUBudgetExceeded, label, w.budget)
	w.mu.Lock()
	if w.killed {
		w.mu.Unlock()
		return
	}
	w.killed = true
	w.killErr = err
	w.mu.Unlock()

	w.rt.interrupt(err)
	w.rt.markBroken()
	w.rt.emitEvent(Event{Kind: "cpu_budget_exceeded", Err: err})
	// Resident 下让 Wait 也醒来:keep-alive/serve 的主流程在等它,
	// 不唤醒的话进程会假活(循环已停、没人再结算)。
	w.rt.mu.Lock()
	if !w.rt.exited && w.rt.exitErr == nil {
		w.rt.exitErr = err
	}
	w.rt.mu.Unlock()
	w.rt.finish()
	close(w.killCh)
}
