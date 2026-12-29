package app

// 统一信箱批 4 验收：steer/continue/stop 指令入队、
// per-child 串行消费者、消费时寻址处置表、stop 优先清队
// 顺序语义、并发续聊串行、重启恢复自动投递、崩溃注入
// （入队后/claim 后/ack 前不丢不重报）。

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// failContinueSteerEngine 是 steer 与续聊都明确失败的引擎
// （通用路由改道 fallback 覆盖用）。
type failContinueSteerEngine struct{ fakeSteerEngine }

func (e *failContinueSteerEngine) ContinueSubagent(*Bot, string, string, func(string, error)) error {
	return errors.New("进程还没有运行，消息未送达")
}

// silentContinueSteerEngine 续聊永不回调（真运行占位），
// steer 行为由内嵌 fake 控制；done 手动触发收尾。
type silentContinueSteerEngine struct {
	fakeSteerEngine
	done    func(string, error)
	started []string
}

func (e *silentContinueSteerEngine) ContinueSubagent(_ *Bot, _, text string, done func(string, error)) error {
	e.started = append(e.started, text)
	e.done = done
	return nil
}

func childTestApp(t *testing.T, eng BotEngine, card *ToolCall) (*App, *Session) {
	t.Helper()
	a, _ := mailboxTestApp(t)
	a.Bots[0].State = BotRunning
	a.Engine = eng
	main := a.Sessions[0]
	main.Messages = []*Message{{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{card}}}
	return a, main
}

// 消费时寻址处置表：运行中注入、已结束转续聊、续聊运行
// 中转注入、目标不存在 dead 可重试/改道、无 child dead、
// stop 已结束 ack 无需停止、会话已删 dead。
func TestChildCommandAddressingTable(t *testing.T) {
	// 运行中 steer 注入 + routeNote 已排入→已送达。
	eng := &fakeSteerEngine{}
	a, main := childTestApp(t, eng, asyncCard("t1", "前端分析"))
	delivery, err := a.SteerSubagent(10, 2, "t1", "重点看移动端")
	if err != nil || delivery != "delivered" || eng.steerText != "重点看移动端" {
		t.Fatalf("运行中应注入: delivery=%q err=%v", delivery, err)
	}
	env := a.mailboxEnvelopeByID(1, main.UserSent[0].MailboxID)
	if env.State != MailboxAcked || !strings.Contains(env.RouteNote, "已送达") {
		t.Fatalf("routeNote 应已送达 ack: %+v", env)
	}

	// 已结束 steer 自动转续聊，气泡明示，回复到达标已读。
	card := asyncCard("t1", "前端分析")
	card.State, card.LiveSubagent = ToolDone, false
	a2, main2 := childTestApp(t, &fakeSteerEngine{}, card)
	delivery, err = a2.SteerSubagent(10, 2, "t1", "迟到的纠正")
	if err != nil || delivery != "continued" {
		t.Fatalf("已结束应转续聊: delivery=%q err=%v", delivery, err)
	}
	if !strings.Contains(main2.UserSent[0].Route, "自动转续聊") ||
		!strings.Contains(main2.UserSent[0].Route, "已读") {
		t.Fatalf("气泡应明示转续聊+已读: %+v", main2.UserSent[0])
	}

	// 目标不存在：dead 气泡/队列条明示可重试/改道，改道主会话送达。
	a3, main3 := childTestApp(t, &fakeSteerEngine{}, asyncCard("t1", "前端分析"))
	if _, err := a3.SteerSubagent(10, 2, "missing", "发给不存在的"); !errors.Is(err, ErrUserSendDead) {
		t.Fatalf("目标不存在应 dead: %v", err)
	}
	view := a3.MailboxQueueViewOf(10)
	if view.Dead != 1 || !view.Entries[0].CanRetry {
		t.Fatalf("队列条应明示 dead 可重试: %+v", view)
	}
	if !strings.Contains(main3.UserSent[0].Route, "未送达") {
		t.Fatalf("气泡应明示未送达: %+v", main3.UserSent[0])
	}
	if err := a3.MailboxRerouteDead(10, view.Entries[0].ID, "main"); err != nil {
		t.Fatalf("dead 改道主会话应送达: %v", err)
	}

	// 无 childSessionId 已结束：dead 明示不能续聊。
	noChild := &ToolCall{ID: "t9", Name: "subagent", State: ToolDone,
		Args: `{"description":"无子会话"}`, Details: `{"subagent":{"status":"ok"}}`}
	a4, _ := childTestApp(t, &fakeSteerEngine{}, noChild)
	if err := a4.ContinueSubagent(10, 2, "t9", "继续"); !errors.Is(err, ErrUserSendDead) {
		t.Fatalf("无 child 续聊应 dead: %v", err)
	}

	// stop 已结束 ack 无需停止，不 dead 不重试。
	card5 := asyncCard("t1", "前端分析")
	card5.State, card5.LiveSubagent = ToolDone, false
	a5, main5 := childTestApp(t, &fakeSteerEngine{}, card5)
	stopped, err := a5.StopSubagent(10, 2, "t1")
	if err != nil || stopped {
		t.Fatalf("已结束 stop 应 ack 无需停止: stopped=%v err=%v", stopped, err)
	}
	env5 := a5.mailboxEnvelopeByID(1, main5.UserSent[0].MailboxID)
	if env5.State != MailboxAcked || !strings.Contains(env5.RouteNote, "无需停止") {
		t.Fatalf("stop 信封应 ack 无需停止: %+v", env5)
	}
	if view := a5.MailboxQueueViewOf(10); view.Dead != 0 {
		t.Fatalf("无需停止不应进 dead: %+v", view)
	}

	// 会话已删：pending 指令 wake 消费 dead 明示，不复活会话。
	a6, _ := childTestApp(t, &fakeSteerEngine{}, asyncCard("t1", "前端分析"))
	env6, _, err := a6.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxSteer, Queue: MailboxQueueSubagent,
		To:      MailboxParty{Kind: "subagent", BotID: 1, SessionID: 10, Turn: 2, ToolID: "t1", ChildSessionID: "child-1"},
		Coords:  MailboxCoords{SessionID: 10, Turn: 2, ToolID: "t1", ChildSessionID: "child-1"},
		Payload: MailboxPayload{Text: "会话删了还发", Proj: "usersent", LegacyKind: "steer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a6.Sessions = nil
	a6.wakeSubagentMailbox()
	if got := a6.mailboxEnvelopeByID(1, env6.ID); got.State != MailboxDead ||
		!strings.Contains(got.DeadReason, "session-deleted") {
		t.Fatalf("会话已删应 dead 明示: %+v", got)
	}
}

// 并发续聊串行：第一条续聊真运行占位，第二条消费时转
// steer 注入；注入明确不可达时延后 pending，本轮结束
// wake 后自动续派，不并发直写、不丢。
func TestChildConcurrentContinueSerial(t *testing.T) {
	card := asyncCard("t1", "前端分析")
	card.State, card.LiveSubagent = ToolDone, false
	eng := &silentContinueSteerEngine{}
	a, main := childTestApp(t, eng, card)
	if err := a.ContinueSubagent(10, 2, "t1", "第一条续聊"); err != nil {
		t.Fatal(err)
	}
	if !card.LiveSubagent || len(eng.started) != 1 {
		t.Fatalf("第一条续聊应真运行: live=%v started=%v", card.LiveSubagent, eng.started)
	}
	// 第二条：运行中转 steer 注入，顺序在第一条之后。
	if err := a.ContinueSubagent(10, 2, "t1", "第二条续聊"); err != nil {
		t.Fatal(err)
	}
	if eng.steerText != "第二条续聊" || len(eng.started) != 1 {
		t.Fatalf("第二条应转注入不并发续派: steer=%q started=%v", eng.steerText, eng.started)
	}

	// 注入明确不可达：延后 pending 明示已排入，结束 wake 续派。
	card2 := asyncCard("t1", "前端分析")
	card2.State, card2.LiveSubagent = ToolDone, false
	eng2 := &silentContinueSteerEngine{fakeSteerEngine: fakeSteerEngine{
		steerErr: errors.New("EINVAL: subagent: 该子代理不在运行中，消息未送达")}}
	a2, main2 := childTestApp(t, eng2, card2)
	if err := a2.ContinueSubagent(10, 2, "t1", "第一条"); err != nil {
		t.Fatal(err)
	}
	if err := a2.ContinueSubagent(10, 2, "t1", "第二条"); err != nil {
		t.Fatalf("延后应受理不报错: %v", err)
	}
	var second *UserSentRecord
	for i := range main2.UserSent {
		if main2.UserSent[i].Text == "第二条" {
			second = &main2.UserSent[i]
		}
	}
	if second == nil || !strings.Contains(second.Route, "已排入") {
		t.Fatalf("延后气泡应明示已排入: %+v", main2.UserSent)
	}
	if env := a2.mailboxEnvelopeByID(1, second.MailboxID); env.State != MailboxPending {
		t.Fatalf("延后信封应 pending: %+v", env)
	}
	// 第一轮回复到达：onRead/wake 自动投递第二条续派。
	eng2.done("第一条结论", nil)
	if len(eng2.started) != 2 || eng2.started[1] != "第二条" {
		t.Fatalf("结束 wake 应自动续派第二条: started=%v", eng2.started)
	}
	if env := a2.mailboxEnvelopeByID(1, second.MailboxID); env.State != MailboxAcked {
		t.Fatalf("第二条送达应 ack: %+v", env)
	}
	_ = main
}

// stop 顺序语义：stop 优先跳过待消费队列，此前排队的
// steer/continue dead 明示被停止取代；stop 之后新发的按
// 序消费（已结束转续聊显式复活）。
func TestChildStopPriorityAndOrder(t *testing.T) {
	card := asyncCard("t1", "前端分析")
	card.State, card.LiveSubagent = ToolDone, false
	eng := &silentContinueSteerEngine{fakeSteerEngine: fakeSteerEngine{
		steerErr: errors.New("EINVAL: subagent: 该子代理不在运行中，消息未送达")}}
	a, main := childTestApp(t, eng, card)
	// 第一条续聊真运行占位，第二条延后 pending。
	if err := a.ContinueSubagent(10, 2, "t1", "运行中的续聊"); err != nil {
		t.Fatal(err)
	}
	if err := a.ContinueSubagent(10, 2, "t1", "排队的续聊"); err != nil {
		t.Fatal(err)
	}
	// stop 跳过排队续聊先消费：发出停止请求。
	stopped, err := a.StopSubagent(10, 2, "t1")
	if err != nil || !stopped || !eng.stopped {
		t.Fatalf("stop 应优先发出: stopped=%v err=%v", stopped, err)
	}
	// 此前排队的续聊 dead 明示被停止取代，可重试。
	var queued *UserSentRecord
	for i := range main.UserSent {
		if main.UserSent[i].Text == "排队的续聊" {
			queued = &main.UserSent[i]
		}
	}
	env := a.mailboxEnvelopeByID(1, queued.MailboxID)
	if env.State != MailboxDead || !strings.Contains(env.DeadReason, "停止指令取代") {
		t.Fatalf("stop 前排队应 dead 明示取代: %+v", env)
	}
	if view := a.MailboxQueueViewOf(10); view.Dead != 1 {
		t.Fatalf("队列条应明示 dead 可重试: %+v", view)
	}
	// 续聊轮收尾后新发指令按序消费：已结束转续聊复活。
	eng.done("", errors.New("已停止"))
	if err := a.ContinueSubagent(10, 2, "t1", "停止后新发"); err != nil {
		t.Fatal(err)
	}
	if len(eng.started) != 2 || eng.started[1] != "停止后新发" {
		t.Fatalf("stop 后新发应按序续派: started=%v", eng.started)
	}
}

// blockingSteerEngine steer 投递阻塞等放行（串行/并行判定）。
type blockingSteerEngine struct {
	fakeSteerEngine
	mu      sync.Mutex
	entered []string
	release chan struct{}
}

func (e *blockingSteerEngine) SteerSubagent(_ *Bot, _, _, text string) (string, error) {
	e.mu.Lock()
	e.entered = append(e.entered, text)
	e.mu.Unlock()
	<-e.release
	return "delivered", nil
}

func (e *blockingSteerEngine) enteredCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.entered)
}

// per-child 串行、不同 child 并行：同 child 第二条等第一
// 条投递完成才 claim，另一 child 不被挡。
func TestChildSerialPerChildParallelAcross(t *testing.T) {
	eng := &blockingSteerEngine{release: make(chan struct{})}
	a, _ := mailboxTestApp(t)
	a.Bots[0].State = BotRunning
	a.Engine = eng
	main := a.Sessions[0]
	cardB := asyncCard("t2", "后端分析")
	cardB.Details = strings.Replace(cardB.Details, "child-1", "child-2", 1)
	main.Messages = []*Message{{ID: 2, Role: RoleAssistant,
		Tools: []*ToolCall{asyncCard("t1", "前端分析"), cardB}}}

	done := make(chan struct{}, 3)
	go func() { _, _ = a.SteerSubagent(10, 2, "t1", "甲一"); done <- struct{}{} }()
	go func() { _, _ = a.SteerSubagent(10, 2, "t2", "乙一"); done <- struct{}{} }()
	deadline := time.Now().Add(5 * time.Second)
	for eng.enteredCount() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if eng.enteredCount() != 2 {
		t.Fatalf("不同 child 应并行投递: entered=%v", eng.entered)
	}
	// 同 child 第二条串行等待，不进投递。
	go func() { _, _ = a.SteerSubagent(10, 2, "t1", "甲二"); done <- struct{}{} }()
	time.Sleep(100 * time.Millisecond)
	if eng.enteredCount() != 2 {
		t.Fatalf("同 child 第二条应串行等待: entered=%v", eng.entered)
	}
	close(eng.release)
	for i := 0; i < 3; i++ {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("放行后应全部送达")
		}
	}
	eng.mu.Lock()
	order := append([]string{}, eng.entered...)
	eng.mu.Unlock()
	// 甲一必在甲二之前（同 child FIFO）。
	ia1, ia2 := -1, -1
	for i, s := range order {
		if s == "甲一" {
			ia1 = i
		}
		if s == "甲二" {
			ia2 = i
		}
	}
	if ia1 < 0 || ia2 < 0 || ia1 > ia2 {
		t.Fatalf("同 child 应 FIFO: order=%v", order)
	}
}

// 重启恢复：pending steer/continue/stop 对账重放气泡后
// 消费者自动投递（SetEngine pump），不靠手动重试；
// claimed 未 ack 回收重投，已投递标记 ack 不重报。
func TestChildRestartRecoveryAutoDeliver(t *testing.T) {
	// 入队后崩溃（投影前）：pending continue 重启自动续派。
	a, _ := mailboxTestApp(t)
	env, _, err := a.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxContinue, Queue: MailboxQueueSubagent,
		To:     MailboxParty{Kind: "subagent", BotID: 1, SessionID: 10, Turn: 2, ToolID: "t1", ChildSessionID: "child-1"},
		Coords: MailboxCoords{SessionID: 10, Turn: 2, ToolID: "t1", ChildSessionID: "child-1", AnchorTurnID: 2},
		Payload: MailboxPayload{Text: "崩溃前的续聊", Proj: "usersent",
			Route: "已排入·待续聊子代理", LegacyKind: "continue"},
		RouteNote: "已排入·待续聊子代理",
	})
	if err != nil {
		t.Fatal(err)
	}
	card := asyncCard("t1", "前端分析")
	card.State, card.LiveSubagent = ToolDone, false
	b := crashRestart(a, func(b *App) {
		b.Sessions[0].Messages = []*Message{{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{card}}}
	})
	b.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if len(b.Sessions[0].UserSent) != 1 {
		t.Fatalf("pending 续聊应重放气泡: %+v", b.Sessions[0].UserSent)
	}
	eng := &fakeSteerEngine{}
	b.SetEngine(eng) // 引擎就绪 pump 自动投递
	if eng.child != "child-1" || eng.text != "崩溃前的续聊" {
		t.Fatalf("重启后应自动投递续聊: %+v", eng)
	}
	if got := b.mailboxEnvelopeByID(1, env.ID); got.State != MailboxAcked {
		t.Fatalf("自动投递后应 ack: %+v", got)
	}

	// claim 后、投递前崩溃：回收回 pending 重投不丢。
	a2, main2 := childTestApp(t, &fakeSteerEngine{}, asyncCard("t1", "前端分析"))
	env2, _, err := a2.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxSteer, Queue: MailboxQueueSubagent,
		To:     MailboxParty{Kind: "subagent", BotID: 1, SessionID: 10, Turn: 2, ToolID: "t1", ChildSessionID: "child-1"},
		Coords: MailboxCoords{SessionID: 10, Turn: 2, ToolID: "t1", ChildSessionID: "child-1", AnchorTurnID: 2},
		Payload: MailboxPayload{Text: "claim 后崩溃的纠正", Proj: "usersent",
			Route: "已排入·待送达子代理", LegacyKind: "steer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !a2.mailboxClaimByID(1, env2.ID) {
		t.Fatal("claim 应成功")
	}
	card2 := main2.Messages[0].Tools[0]
	b2 := crashRestart(a2, func(b *App) {
		b.Sessions[0].Messages = []*Message{{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{card2}}}
	})
	b2.reconcileMailbox(&ReconcileReport{}, nil, 100)
	eng2 := &fakeSteerEngine{}
	b2.SetEngine(eng2)
	if eng2.steerText != "claim 后崩溃的纠正" {
		t.Fatalf("claimed 未 ack 应回收重投: steer=%q", eng2.steerText)
	}
	if got := b2.mailboxEnvelopeByID(1, env2.ID); got.State != MailboxAcked || got.Attempts < 2 {
		t.Fatalf("重投后 ack 且 attempts 递增: %+v", got)
	}

	// pending stop 重启自动投递：运行中卡片发出停止。
	a3, _ := mailboxTestApp(t)
	if _, _, err := a3.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxStop, Queue: MailboxQueueSubagent,
		To:     MailboxParty{Kind: "subagent", BotID: 1, SessionID: 10, Turn: 2, ToolID: "t1", ChildSessionID: "child-1"},
		Coords: MailboxCoords{SessionID: 10, Turn: 2, ToolID: "t1", ChildSessionID: "child-1", AnchorTurnID: 2},
		Payload: MailboxPayload{Text: "停止子代理「前端分析」", Proj: "usersent",
			Route: "已排入·待停止子代理", LegacyKind: "stop"},
	}); err != nil {
		t.Fatal(err)
	}
	b3 := crashRestart(a3, func(b *App) {
		b.Sessions[0].Messages = []*Message{{ID: 2, Role: RoleAssistant,
			Tools: []*ToolCall{asyncCard("t1", "前端分析")}}}
	})
	b3.reconcileMailbox(&ReconcileReport{}, nil, 100)
	eng3 := &fakeSteerEngine{}
	b3.SetEngine(eng3)
	if !eng3.stopped {
		t.Fatal("pending stop 重启应自动投递")
	}
	if len(b3.Sessions[0].UserSent) != 1 ||
		!strings.Contains(b3.Sessions[0].UserSent[0].Route, "已请求停止") {
		t.Fatalf("stop 气泡应迁移已送达: %+v", b3.Sessions[0].UserSent)
	}
}

// notRunningStopEngine 停止 RPC 确认无此运行。
type notRunningStopEngine struct{ fakeSteerEngine }

func (e *notRunningStopEngine) StopSubagent(_ *Bot, _, _ string) (bool, error) {
	e.stopped = true
	return false, nil
}

// 停止不被投影门控:卡片 running 但 LiveSubagent 标记丢失
// 时仍发取消 RPC(以 agent 侧为真相);RPC 确认无运行则
// 卡片终态明示,不留假运行中。回归:点停止无效。
func TestChildStopNotGatedByLiveProjection(t *testing.T) {
	card := asyncCard("t1", "前端分析")
	card.LiveSubagent = false // 投影标记丢失,卡片仍 running
	eng := &fakeSteerEngine{}
	a, _ := childTestApp(t, eng, card)
	stopped, err := a.StopSubagent(10, 2, "t1")
	if err != nil || !stopped || !eng.stopped {
		t.Fatalf("标记丢失仍应发取消 RPC: stopped=%v err=%v rpc=%v", stopped, err, eng.stopped)
	}

	card2 := asyncCard("t1", "前端分析")
	card2.LiveSubagent = false
	eng2 := &notRunningStopEngine{}
	a2, _ := childTestApp(t, eng2, card2)
	stopped, err = a2.StopSubagent(10, 2, "t1")
	if err != nil || stopped || !eng2.stopped {
		t.Fatalf("无运行应 ack 无需停止: stopped=%v err=%v", stopped, err)
	}
	if card2.State == ToolRunning || card2.LiveSubagent || card2.Result == "" {
		t.Fatalf("残留 running 卡应终态明示: state=%v live=%v result=%q",
			card2.State, card2.LiveSubagent, card2.Result)
	}
}

// stop 绕 per-child 串行锁:前序 steer 投递阻塞时点停止
// 立即发出取消,不等前序投递结束。回归:注入后点停止
// 无效、工具跑满超时。
func TestChildStopBypassesSerialQueue(t *testing.T) {
	eng := &blockingSteerEngine{release: make(chan struct{})}
	a, _ := childTestApp(t, eng, asyncCard("t1", "前端分析"))
	steerDone := make(chan struct{})
	go func() { _, _ = a.SteerSubagent(10, 2, "t1", "补充纠正"); close(steerDone) }()
	deadline := time.Now().Add(5 * time.Second)
	for eng.enteredCount() < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if eng.enteredCount() != 1 {
		t.Fatal("前序 steer 应已进入投递阻塞")
	}
	stopDone := make(chan bool, 1)
	go func() {
		stopped, err := a.StopSubagent(10, 2, "t1")
		stopDone <- err == nil && stopped
	}()
	select {
	case ok := <-stopDone:
		if !ok {
			t.Fatal("stop 应立即发出取消")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stop 被 per-child 串行锁挡住,点停止无效")
	}
	close(eng.release)
	select {
	case <-steerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("放行后 steer 应收尾")
	}
}

// 停止看门狗:取消已发出但终态回送迟迟不落卡,卡片按
// 中断终态明示,不永久运行中。
func TestChildStopWatchdogTerminal(t *testing.T) {
	old := subagentStopWatchdog
	subagentStopWatchdog = 50 * time.Millisecond
	defer func() { subagentStopWatchdog = old }()
	card := asyncCard("t1", "前端分析")
	a, _ := childTestApp(t, &fakeSteerEngine{}, card)
	// 看门狗经 apply 回 UI 线程:测试用队列模拟串行执行。
	queue := make(chan func(), 4)
	a.SetDispatch(func(fn func()) { queue <- fn })
	if stopped, err := a.StopSubagent(10, 2, "t1"); err != nil || !stopped {
		t.Fatalf("stop 应发出: stopped=%v err=%v", stopped, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for card.State == ToolRunning && time.Now().Before(deadline) {
		select {
		case fn := <-queue:
			fn()
		case <-time.After(5 * time.Millisecond):
		}
	}
	if card.State == ToolRunning || card.LiveSubagent || !strings.Contains(card.Result, "中断") {
		t.Fatalf("看门狗应终态明示: state=%v live=%v result=%q", card.State, card.LiveSubagent, card.Result)
	}
}
