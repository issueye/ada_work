package bot

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"ada_chat/internal/app"
)

// keeperScene 把 App、Supervisor 与它们的互斥量放在一起。
// App 的 dispatch 在测试里同步执行,所以用一把锁把「状态改写」与「读断言」串起来,
// 否则后台重启定时器会与测试的读取并发(-race 会报)。
type keeperScene struct {
	app     *app.App
	mu      sync.Mutex
	started chan int
	s       *Supervisor
}

func newKeeperScene(t *testing.T, ids ...int) *keeperScene {
	t.Helper()
	a := &app.App{}
	for _, id := range ids {
		a.Bots = append(a.Bots, &app.Bot{ID: id, Name: "bot" + strings.Repeat("x", id), State: app.BotError})
	}
	sc := &keeperScene{app: a, started: make(chan int, 16)}
	a.SetDispatch(func(fn func()) {
		sc.mu.Lock()
		defer sc.mu.Unlock()
		fn()
	})
	sc.s = &Supervisor{
		app:           a,
		desired:       map[string]*keepTarget{},
		instances:     map[string]*instance{},
		cancels:       map[int]context.CancelFunc{},
		canceled:      map[int]bool{},
		restartBase:   time.Millisecond,
		restartMax:    8 * time.Millisecond,
		restartLimit:  3,
		restartWindow: time.Minute,
		stableAfter:   time.Hour,
		startFn: func(b *app.Bot, _ bool) error {
			sc.started <- b.ID
			return nil
		},
	}
	return sc
}

// retry 返回某个机器人当前的保活展示状态;读也在锁内,与定时器写入互斥。
func (sc *keeperScene) retry(id int) (int, time.Time) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	b := sc.app.BotByID(id)
	if b == nil {
		return 0, time.Time{}
	}
	return b.Retries, b.NextRetry
}

func (sc *keeperScene) waitStart(t *testing.T) int {
	t.Helper()
	select {
	case id := <-sc.started:
		return id
	case <-time.After(2 * time.Second):
		t.Fatal("等待自动重启超时")
		return 0
	}
}

// TestBackoffSchedule 守住退避曲线:base 起指数增长、封顶、带 ±20% 抖动。
func TestBackoffSchedule(t *testing.T) {
	s := &Supervisor{restartBase: 100 * time.Millisecond, restartMax: time.Second}
	for attempt, want := range map[int]time.Duration{
		1: 100 * time.Millisecond,
		2: 200 * time.Millisecond,
		3: 400 * time.Millisecond,
		5: time.Second,
	} {
		got := s.backoff(attempt)
		lo, hi := time.Duration(float64(want)*0.8), time.Duration(float64(want)*1.2)
		if got < lo || got > hi {
			t.Fatalf("backoff(%d)=%v, 期望在 [%v,%v]", attempt, got, lo, hi)
		}
	}
}

// TestKeeperRestartsAndFansOut 守住主路径:失败后按退避重启,重试状态广播给全部成员。
func TestKeeperRestartsAndFansOut(t *testing.T) {
	sc := newKeeperScene(t, 1, 2)
	members := map[int]struct{}{1: {}, 2: {}}
	sc.s.scheduleRestart("k", members, "进程退出: exit status 1", false)

	if retries, next := sc.retry(1); retries != 1 || next.IsZero() {
		t.Fatalf("第一次失败应显示重试计划: retries=%d next=%v", retries, next)
	}
	if retries, _ := sc.retry(2); retries != 1 {
		t.Fatalf("成员应共享重试状态: retries=%d", retries)
	}
	if got := sc.waitStart(t); got != 1 && got != 2 {
		t.Fatalf("自动重启的机器人 id 意外: %d", got)
	}
}

// TestKeeperCircuitBreaks 守住熔断:连续失败达到上限后停止重启,Retries=-1。
func TestKeeperCircuitBreaks(t *testing.T) {
	sc := newKeeperScene(t, 1)
	members := map[int]struct{}{1: {}}
	for i := 0; i < sc.s.restartLimit; i++ {
		sc.s.scheduleRestart("k", members, "进程退出", false)
	}
	retries, next := sc.retry(1)
	if retries != -1 || !next.IsZero() {
		t.Fatalf("达到上限应熔断: retries=%d next=%v", retries, next)
	}
	select {
	case id := <-sc.started:
		t.Fatalf("熔断后不应再自动重启,却启动了 %d", id)
	case <-time.After(120 * time.Millisecond):
	}
}

// TestKeeperConfigErrorIsFatal 守住配置类失败不重试:直接熔断,避免进程风暴。
func TestKeeperConfigErrorIsFatal(t *testing.T) {
	sc := newKeeperScene(t, 1)
	sc.s.startFn = func(b *app.Bot, _ bool) error {
		sc.started <- b.ID
		return configErrorf("Agent 路径不存在或不是文件: /nope")
	}
	members := map[int]struct{}{1: {}}
	sc.s.scheduleRestart("k", members, "进程退出", false)
	if got := sc.waitStart(t); got != 1 {
		t.Fatalf("应先尝试一次重启,实际 %d", got)
	}
	// 第一次重启失败后按 fatal 直接熔断,不会再排第二次。
	deadline := time.Now().Add(time.Second)
	for {
		retries, _ := sc.retry(1)
		if retries == -1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("配置类失败应熔断: retries=%d", retries)
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case id := <-sc.started:
		t.Fatalf("熔断后不应再重启,却启动了 %d", id)
	case <-time.After(120 * time.Millisecond):
	}
}

// TestKeeperStopCancelsRestart 守住「主动停止 = 不再自动拉起」。
func TestKeeperStopCancelsRestart(t *testing.T) {
	sc := newKeeperScene(t, 1)
	sc.s.restartBase = 100 * time.Millisecond
	members := map[int]struct{}{1: {}}
	sc.s.scheduleRestart("k", members, "进程退出", false)
	if err := sc.s.Stop(1); err != nil {
		t.Fatalf("停止失败: %v", err)
	}
	sc.s.mu.Lock()
	_, exists := sc.s.desired["k"]
	sc.s.mu.Unlock()
	if exists {
		t.Fatalf("停止后不应还保留保活目标")
	}
	if retries, _ := sc.retry(1); retries != 0 {
		t.Fatalf("停止后应清掉重试状态: retries=%d", retries)
	}
	select {
	case id := <-sc.started:
		t.Fatalf("停止后不应自动重启,却启动了 %d", id)
	case <-time.After(150 * time.Millisecond):
	}
}

// TestKeeperManualReset 守住手动启动清零预算并取消失败的重试。
func TestKeeperManualReset(t *testing.T) {
	sc := newKeeperScene(t, 1)
	sc.s.restartBase = 100 * time.Millisecond
	members := map[int]struct{}{1: {}}
	sc.s.scheduleRestart("k", members, "进程退出", false)
	sc.s.resetForManualStart("k")
	if retries, next := sc.retry(1); retries != 0 || !next.IsZero() {
		t.Fatalf("手动启动应清零重试状态: retries=%d next=%v", retries, next)
	}
	select {
	case id := <-sc.started:
		t.Fatalf("手动启动后旧定时器不应再触发,却启动了 %d", id)
	case <-time.After(150 * time.Millisecond):
	}
}

// TestKeeperStableResetsAttempts 守住「稳定运行才清零」:计时到点后预算归零。
func TestKeeperStableResetsAttempts(t *testing.T) {
	sc := newKeeperScene(t, 1)
	members := map[int]struct{}{1: {}}
	sc.s.scheduleRestart("k", members, "进程退出", false)
	sc.s.stableAfter = time.Millisecond
	sc.s.markStable("k")
	deadline := time.Now().Add(2 * time.Second)
	for {
		retries, next := sc.retry(1)
		if retries == 0 && next.IsZero() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("稳定计时到点后应清零重试状态: retries=%d next=%v", retries, next)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestDroppedFinalizesInFlightWork 守住崩溃收尾:在途消息立刻结束、等待方取消、
// 挂起的审批被拒绝,而不是等 30 分钟上限。
func TestDroppedFinalizesInFlightWork(t *testing.T) {
	sc := newKeeperScene(t, 1)
	sc.app.Sessions = []*app.Session{{
		ID: 1, BotID: 1,
		Messages: []*app.Message{{ID: 7, Role: app.RoleAssistant, Streaming: true}},
	}}
	canceled := false
	approvalCh := make(chan bool, 1)
	s := sc.s
	s.cancels = map[int]context.CancelFunc{7: func() { canceled = true }}
	s.restartBase = time.Hour
	r := &instance{
		key: "k", bots: map[int]struct{}{1: {}},
		rpcBindings:  map[string]rpcBinding{"s": {BotID: 1, Turn: 7, SessionID: 1}},
		rpcTurns:     map[int]string{7: "s"},
		rpcApprovals: map[string]chan bool{"ap": approvalCh},
		rpcSessions:  map[int]string{},
	}
	s.instances["k"] = r
	s.dropped(r, "进程退出", false)

	m := sc.app.SessionByID(1).Messages[0]
	if m.Streaming {
		t.Fatalf("在途消息应被收尾: %+v", m)
	}
	if !strings.Contains(m.Text, "机器人进程已退出") {
		t.Fatalf("消息应带上退出原因: %q", m.Text)
	}
	if !canceled {
		t.Fatal("崩溃时应取消本地等待")
	}
	select {
	case allow := <-approvalCh:
		if allow {
			t.Fatal("进程已死,审批不应被允许")
		}
	default:
		t.Fatal("挂起的审批应被拒绝,而不是等超时")
	}
	if retries, _ := sc.retry(1); retries != 1 {
		t.Fatalf("崩溃后应登记一次重试: retries=%d", retries)
	}
}
