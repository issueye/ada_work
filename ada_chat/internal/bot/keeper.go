// keeper.go 是机器人进程的保活策略:按 InstanceKey 维护「应当运行」的目标,
// 进程意外退出后按退避重试,反复失败则熔断;用户主动停止或成员被删光就撤掉目标。
//
// 它只做策略与定时器,不负责启动进程本身(由 Supervisor.start 负责),
// startFn 让测试可以替换启动动作。
package bot

import (
	"errors"
	"fmt"
	"log"
	"math/rand"
	"time"

	"ada_chat/internal/app"
)

const (
	defaultRestartBase   = time.Second
	defaultRestartMax    = 60 * time.Second
	defaultRestartLimit  = 5
	defaultRestartWindow = 10 * time.Minute
	defaultStableAfter   = 60 * time.Second
)

// keepTarget 是「这个实例应当运行」的期望状态。
type keepTarget struct {
	key     string
	members map[int]struct{}
	// attempts 是连续失败次数;stableTimer 到点后清零。
	attempts int
	// fails 是最近一段时间内的失败时间点,配合 restartWindow 做窗口预算。
	fails []time.Time
	// nextAt 是计划中的下一次重启;timer 到点执行 runRestart。
	nextAt time.Time
	timer  *time.Timer
	// stableTimer 在实例稳定运行一段时间后清零 attempts。
	stableTimer *time.Timer
	// gen 是代际号:定时器回调与手动启动竞争时,只有代际一致的回调才执行。
	gen uint64
	// lastExit 记最近一次退出原因,用于界面展示。
	lastExit string
	// exhausted 表示已熔断:不再自动重启,等用户手动启动。
	exhausted bool
}

// configError 标记「重试也不会成功」的启动错误(路径缺失、目录不存在等)。
type configError struct{ msg string }

func (e *configError) Error() string { return e.msg }

func configErrorf(format string, args ...any) error {
	return &configError{msg: fmt.Sprintf(format, args...)}
}

func copyMembers(m map[int]struct{}) map[int]struct{} {
	out := make(map[int]struct{}, len(m))
	for id := range m {
		out[id] = struct{}{}
	}
	return out
}

// noteMember 把一个机器人记进实例的保活成员集合。
func (s *Supervisor) noteMember(key string, id int) {
	s.mu.Lock()
	t := s.desired[key]
	if t == nil {
		t = &keepTarget{key: key, members: map[int]struct{}{}}
		s.desired[key] = t
	}
	t.members[id] = struct{}{}
	s.mu.Unlock()
}

// resetForManualStart 清零重试预算并取消待执行的重启。
// 手动启动(点机器人、发消息、agent 调 bot_send)可以救回熔断的实例。
func (s *Supervisor) resetForManualStart(key string) {
	s.mu.Lock()
	t := s.desired[key]
	if t == nil {
		s.mu.Unlock()
		return
	}
	members := copyMembers(t.members)
	t.attempts = 0
	t.fails = nil
	t.exhausted = false
	t.nextAt = time.Time{}
	t.lastExit = ""
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	if t.stableTimer != nil {
		t.stableTimer.Stop()
		t.stableTimer = nil
	}
	// 代际前进:已经排队但还没执行的重启回调会因代际不符而放弃。
	t.gen++
	s.mu.Unlock()
	s.setRetry(members, 0, time.Time{}, "")
}

// dropMember 从所有保活目标里摘掉一个机器人;目标成员被删空时取消它的定时器。
// dropTarget 按 InstanceKey 撤掉期望运行目标；任务实例结束用，不能按 bot id
// 掉成员（会误伤同机器人自己的常驻实例）。
func (s *Supervisor) dropTarget(key string) {
	s.mu.Lock()
	t := s.desired[key]
	if t != nil {
		if t.timer != nil {
			t.timer.Stop()
		}
		if t.stableTimer != nil {
			t.stableTimer.Stop()
		}
		delete(s.desired, key)
	}
	s.mu.Unlock()
}

// dropMember 把一个机器人从所有期望运行目标里摘掉；目标空了就删。
func (s *Supervisor) dropMember(id int) {
	s.mu.Lock()
	for key, t := range s.desired {
		if _, ok := t.members[id]; !ok {
			continue
		}
		delete(t.members, id)
		if len(t.members) == 0 {
			if t.timer != nil {
				t.timer.Stop()
			}
			if t.stableTimer != nil {
				t.stableTimer.Stop()
			}
			delete(s.desired, key)
		}
	}
	s.mu.Unlock()
}

// scheduleRestart 登记一次失败,按预算决定「退避后重试」还是「熔断」。
// members 是失败实例的成员集合;fatal 表示配置类错误,直接熔断。
func (s *Supervisor) scheduleRestart(key string, members map[int]struct{}, reason string, fatal bool) {
	if len(members) == 0 {
		return
	}
	now := time.Now()
	s.mu.Lock()
	t := s.desired[key]
	if t == nil {
		t = &keepTarget{key: key, members: map[int]struct{}{}}
		s.desired[key] = t
	}
	for id := range members {
		t.members[id] = struct{}{}
	}
	if t.stableTimer != nil {
		t.stableTimer.Stop()
		t.stableTimer = nil
	}
	t.attempts++
	t.fails = append(t.fails, now)
	window := s.restartWindow
	if window <= 0 {
		window = defaultRestartWindow
	}
	kept := t.fails[:0]
	for _, at := range t.fails {
		if now.Sub(at) <= window {
			kept = append(kept, at)
		}
	}
	t.fails = kept
	t.lastExit = reason

	limit := s.restartLimit
	if limit <= 0 {
		limit = defaultRestartLimit
	}
	if fatal || t.attempts >= limit || len(t.fails) >= limit {
		t.exhausted = true
		t.nextAt = time.Time{}
		if t.timer != nil {
			t.timer.Stop()
			t.timer = nil
		}
		if t.stableTimer != nil {
			t.stableTimer.Stop()
			t.stableTimer = nil
		}
		membersCopy := copyMembers(t.members)
		s.mu.Unlock()
		// 宿主日志同步记一条:界面上的错误行会被下一次操作覆盖,日志不会。
		log.Printf("[bot] 自动重启暂停(%s): %s", redactKey(key), reason)
		// -1 表示「自动重启已暂停」;UI 据此显示可手动重试。
		s.setRetry(membersCopy, -1, time.Time{}, reason)
		return
	}

	delay := s.backoff(t.attempts)
	log.Printf("[bot] %s 将在 %s 后重启(第 %d 次): %s", redactKey(key), delay.Round(time.Millisecond), t.attempts, reason)
	t.gen++
	gen := t.gen
	t.nextAt = now.Add(delay)
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(delay, func() { s.runRestart(key, gen) })
	attempts := t.attempts
	nextAt := t.nextAt
	membersCopy := copyMembers(t.members)
	s.mu.Unlock()
	s.setRetry(membersCopy, attempts, nextAt, reason)
}

// runRestart 是退避定时器的回调:校验目标仍有效,挑一个成员作为代表重启实例。
func (s *Supervisor) runRestart(key string, gen uint64) {
	if s.closing.Load() {
		return
	}
	s.mu.Lock()
	t := s.desired[key]
	if t == nil || t.gen != gen || t.exhausted {
		s.mu.Unlock()
		return
	}
	members := copyMembers(t.members)
	var target *app.Bot
	for id := range members {
		if b := s.app.BotByID(id); b != nil {
			target = b
			break
		}
	}
	if target == nil {
		// 成员全被删掉了:没有可重启的对象。
		delete(s.desired, key)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	start := s.startFn
	if start == nil {
		start = s.start
	}
	if err := start(target, false); err != nil {
		var cfg *configError
		s.scheduleRestart(key, members, "自动重启失败: "+err.Error(), errors.As(err, &cfg))
	}
}

// markStable 在实例进入 Running 后启动「稳定计时」:连续运行 stableAfter 才清零预算。
// 只跑了几秒又崩的情形不算成功,否则会退化成无限重启。
func (s *Supervisor) markStable(key string) {
	s.mu.Lock()
	t := s.desired[key]
	if t == nil || t.exhausted {
		s.mu.Unlock()
		return
	}
	stable := s.stableAfter
	if stable <= 0 {
		stable = defaultStableAfter
	}
	if t.stableTimer != nil {
		t.stableTimer.Stop()
	}
	gen := t.gen
	t.stableTimer = time.AfterFunc(stable, func() {
		s.mu.Lock()
		t := s.desired[key]
		var members map[int]struct{}
		if t != nil && t.gen == gen && !t.exhausted {
			t.attempts = 0
			t.fails = nil
			t.nextAt = time.Time{}
			t.lastExit = ""
			members = copyMembers(t.members)
		}
		s.mu.Unlock()
		if members != nil {
			s.setRetry(members, 0, time.Time{}, "")
		}
	})
	s.mu.Unlock()
}

// backoff 返回第 attempt 次失败后的等待:base 起指数增长,封顶 restartMax,
// 加 ±20% 抖动避免多个实例同时重启。
func (s *Supervisor) backoff(attempt int) time.Duration {
	base := s.restartBase
	if base <= 0 {
		base = defaultRestartBase
	}
	max := s.restartMax
	if max <= 0 {
		max = defaultRestartMax
	}
	return expBackoff(base, max, attempt)
}

// expBackoff 是 keeper 与 worker 共用的退避公式:base 起指数增长、封顶 max、
// ±20% 抖动让同时崩溃的多个实例不要同一时刻抢资源;下限 1ms 避免忙等。
func expBackoff(base, max time.Duration, attempt int) time.Duration {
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

// setRetry 把重试状态广播给成员机器人;它从不在持锁状态调用(会回到 UI 线程)。
// app 为空只出现在只测进程语义的单元测试里。
func (s *Supervisor) setRetry(members map[int]struct{}, retries int, nextAt time.Time, reason string) {
	if s.app == nil {
		return
	}
	for id := range members {
		s.app.SetBotRetry(id, retries, nextAt, reason)
	}
}
