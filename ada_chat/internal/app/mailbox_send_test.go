package app

// 统一信箱批 2 验收：用户发送入队先行（气泡入队瞬间可
// 见、路由判定移消费者）、routeNote 已排入→已送达→已读
// 与气泡去向同步、队列条分类计数/撤回/dead 重试改道、
// 发送侧崩溃注入（入队后/claim 后/ack 前不丢不重报）。

import (
	"errors"
	"strings"
	"testing"
)

// bubbleAtDeliveryEngine 在 steer 投递瞬间核对气泡已投影
// （入队先行：消费者投递时用户气泡已经可见）。
type bubbleAtDeliveryEngine struct {
	fakeSteerEngine
	app      *App
	sawRoute string
}

func (e *bubbleAtDeliveryEngine) SteerSubagent(b *Bot, handle, child, text string) (string, error) {
	if s := e.app.SessionByID(10); s != nil && len(s.UserSent) > 0 {
		e.sawRoute = s.UserSent[len(s.UserSent)-1].Route
	}
	return e.fakeSteerEngine.SteerSubagent(b, handle, child, text)
}

func TestMailboxSendEnqueueFirstBubbleAndRouteNote(t *testing.T) {
	a, _ := mailboxTestApp(t)
	a.Bots[0].State = BotRunning
	eng := &bubbleAtDeliveryEngine{app: a}
	a.Engine = eng
	main := a.Sessions[0]
	main.Messages = []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{asyncCard("t1", "前端分析")}},
		{ID: 3, Role: RoleAssistant, Streaming: true},
	}
	// 弹窗 steer：入队→气泡（已排入）→消费者投递→ack 已送达。
	if _, err := a.SteerSubagent(10, 2, "t1", "重点看移动端"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(eng.sawRoute, "已排入") {
		t.Fatalf("投递瞬间气泡应已投影且已排入: %q", eng.sawRoute)
	}
	if len(main.UserSent) != 1 || !strings.Contains(main.UserSent[0].Route, "已送达") {
		t.Fatalf("送达后气泡去向应已送达: %+v", main.UserSent)
	}
	env := a.mailboxEnvelopeByID(1, main.UserSent[0].MailboxID)
	if env == nil || env.State != MailboxAcked || !strings.Contains(env.RouteNote, "已送达") {
		t.Fatalf("信封应 acked 且 routeNote 已送达: %+v", env)
	}
	// 锚轮收尾标已读：routeNote 与气泡同步。
	main.UserSent[0].AnchorTurnID = 3
	a.markUserSentReadForTurn(main, 3)
	env = a.mailboxEnvelopeByID(1, main.UserSent[0].MailboxID)
	if !strings.Contains(env.RouteNote, "已读") ||
		!strings.Contains(main.UserSent[0].Route, "已读") {
		t.Fatalf("已读迁移应同步信封与气泡: note=%q route=%q", env.RouteNote, main.UserSent[0].Route)
	}

	// 主输入直发：入队→消费者开新一轮→真气泡替代投影，
	// 信封 ack 已送达不占队列条。
	main.Messages[1].Streaming = false
	main.Messages[0].Tools[0].State = ToolDone
	a.Draft = "新的问题"
	a.Send()
	if a.Draft != "" {
		t.Fatalf("受理后草稿应清: %q", a.Draft)
	}
	foundUser := false
	for _, m := range main.Messages {
		if m.Role == RoleUser && m.Text == "新的问题" {
			foundUser = true
		}
	}
	if !foundUser {
		t.Fatal("直发应落真用户气泡")
	}
	if view := a.MailboxQueueViewOf(10); view.Queued != 0 || view.Dead != 0 {
		t.Fatalf("直发送达后不应排队/dead: %+v", view)
	}
}

func TestMailboxQueueBarCountsWithdrawDeadRetryReroute(t *testing.T) {
	a, _ := mailboxTestApp(t)
	a.Bots[0].State = BotRunning
	eng := &fakeSteerEngine{steerErr: errors.New("RPC 请求失败: context deadline exceeded")}
	a.Engine = eng
	main := a.Sessions[0]
	main.Messages = []*Message{
		{ID: 2, Role: RoleAssistant, Tools: []*ToolCall{asyncCard("t1", "前端分析")}},
	}
	// 分类计数：排队用户 1 + 完成待汇报 1 + 完成待消费 1。
	a.enqueueUser(main, "排队的问题", "", "")
	a.recordInbox(InboxEntry{Key: "subagent:10:2:t1", Kind: InboxDone, BotID: 1,
		SessionID: 10, Turn: 2, ToolID: "t1", Title: "子任务「前端分析」完成", NoMainNote: true})
	a.enqueueMainNote(main, MailboxEnvelope{
		Kind: MailboxSubagentDone, DedupeKey: "subagent-note:10:2:t1",
	}, "【完成汇报】note")
	view := a.MailboxQueueViewOf(10)
	if view.Pending != 3 || view.User != 1 || view.Done != 2 || view.Queued != 1 {
		t.Fatalf("队列条分类计数不符: %+v", view)
	}
	// 撤回未消费用户消息：信封 dead、队列与气泡移除。
	var queuedID string
	for _, e := range view.Entries {
		if e.CanWithdraw {
			queuedID = e.ID
		}
	}
	if queuedID == "" || !a.MailboxWithdraw(10, queuedID) {
		t.Fatalf("未消费用户消息应可撤回: %+v", view.Entries)
	}
	if len(a.queuedTexts(main)) != 0 {
		t.Fatalf("撤回后队列应空: %v", a.queuedTexts(main))
	}
	if a.MailboxWithdraw(10, queuedID) {
		t.Fatal("已撤回不可重复撤回")
	}

	// steer 送达不明 dead（批 4 明确未送达转续聊，不明才 dead）：
	// 气泡明示、队列条可重试；修好引擎重试
	// 新信封送达，旧 dead 不复活，气泡不双份。
	if _, err := a.SteerSubagent(10, 2, "t1", "纠正一下"); !errors.Is(err, ErrUserSendDead) {
		t.Fatalf("steer 失败应带 ErrUserSendDead: %v", err)
	}
	view = a.MailboxQueueViewOf(10)
	if view.Dead != 1 {
		t.Fatalf("队列条应明示 dead 1: %+v", view)
	}
	var deadID string
	for _, e := range view.Entries {
		if e.CanRetry {
			deadID = e.ID
		}
	}
	eng.steerErr = nil
	if err := a.MailboxRetryDead(10, deadID); err != nil {
		t.Fatal(err)
	}
	if old := a.mailboxEnvelopeByID(1, deadID); old.State != MailboxDead {
		t.Fatalf("重试后旧 dead 不应复活: %+v", old)
	}
	if view = a.MailboxQueueViewOf(10); view.Dead != 0 {
		t.Fatalf("重试送达后 dead 应清: %+v", view)
	}
	sent := 0
	for _, rec := range main.UserSent {
		if rec.Text == "纠正一下" {
			sent++
			if !strings.Contains(rec.Route, "已送达") {
				t.Fatalf("重试后气泡应已送达: %+v", rec)
			}
		}
	}
	if sent != 1 {
		t.Fatalf("重试气泡不应双份: %d", sent)
	}

	// dead 改道主会话：空闲开新一轮真气泡，投影记录移除。
	eng.steerErr = errors.New("RPC 请求失败: context deadline exceeded")
	if _, err := a.SteerSubagent(10, 2, "t1", "改道这条"); err == nil {
		t.Fatal("steer 应失败标 dead")
	}
	view = a.MailboxQueueViewOf(10)
	deadID = ""
	for _, e := range view.Entries {
		if e.CanRetry {
			deadID = e.ID
		}
	}
	// 目标已终态后改道主会话不再被路由定回子代理。
	main.Messages[0].Tools[0].State = ToolDone
	main.Messages[0].Tools[0].LiveSubagent = false
	if err := a.MailboxRerouteDead(10, deadID, "main"); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range main.Messages {
		if m.Role == RoleUser && m.Text == "改道这条" {
			found = true
		}
	}
	if !found {
		t.Fatal("改道主会话应开新一轮真气泡")
	}
	for _, rec := range main.UserSent {
		if rec.Text == "改道这条" {
			t.Fatalf("改道直发后投影记录应移除防双份: %+v", rec)
		}
	}
}

// 发送侧崩溃注入：入队后投影前 / claim 后 ack 前（steer
// 已投递、排队已排空）/ ack 后投影前 / dead 后投影前，
// 重启对账不丢不重报。
func TestMailboxSendCrashInjection(t *testing.T) {
	// 入队后、投影落盘前：pending steer 只重放气泡待送达，
	// 队列条可见可撤回，不进主队列误发。
	a, _ := mailboxTestApp(t)
	env, _, err := a.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxSteer, Queue: MailboxQueueSubagent,
		From:   MailboxParty{Kind: "user", BotID: 1, SessionID: 10},
		To:     MailboxParty{Kind: "subagent", BotID: 1, SessionID: 10, Turn: 2, ToolID: "t1"},
		Coords: MailboxCoords{SessionID: 10, Turn: 2, ToolID: "t1", AnchorTurnID: 2},
		Payload: MailboxPayload{Text: "崩溃前的纠正", Proj: "usersent",
			Route: "已排入·待送达子代理", LegacyKind: "steer"},
		RouteNote: "已排入·待送达子代理",
	})
	if err != nil {
		t.Fatal(err)
	}
	b := crashRestart(a, nil)
	b.reconcileMailbox(&ReconcileReport{}, nil, 100)
	main := b.Sessions[0]
	if len(main.UserSent) != 1 || len(a.queuedTexts(main)) != 0 {
		t.Fatalf("pending steer 应只重放气泡不进主队列: sent=%+v queue=%v", main.UserSent, a.queuedTexts(main))
	}
	if view := b.MailboxQueueViewOf(10); view.Pending != 1 || view.User != 1 {
		t.Fatalf("队列条应明示待消费用户 1: %+v", view)
	}
	if !b.MailboxWithdraw(10, env.ID) {
		t.Fatal("重放的待送达应可撤回")
	}

	// claim 后、ack 前且已投递（卡片 transcript 有原文）：
	// 对账 ack 不重投递。
	a2, _ := mailboxTestApp(t)
	a2.Engine = &fakeSteerEngine{}
	a2.Sessions[0].Messages = []*Message{{ID: 2, Role: RoleAssistant,
		Tools: []*ToolCall{asyncCard("t1", "前端分析")}}}
	if _, err := a2.SteerSubagent(10, 2, "t1", "已投递的纠正"); err != nil {
		t.Fatal(err)
	}
	// 模拟 ack 事件丢失：新信封 claim+卡片标记、投影缺失。
	env2, _, err := a2.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxSteer, Queue: MailboxQueueSubagent,
		To:     MailboxParty{Kind: "subagent", BotID: 1, SessionID: 10, Turn: 2, ToolID: "t1"},
		Coords: MailboxCoords{SessionID: 10, Turn: 2, ToolID: "t1", AnchorTurnID: 2},
		Payload: MailboxPayload{Text: "已投递的纠正", Proj: "usersent",
			Route: "已排入·待送达子代理", LegacyKind: "steer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !a2.mailboxClaimByID(1, env2.ID) {
		t.Fatal("claim 应成功")
	}
	card := a2.Sessions[0].Messages[0].Tools[0]
	b2 := crashRestart(a2, func(b *App) {
		b.Sessions[0].Messages = []*Message{{ID: 2, Role: RoleAssistant,
			Tools: []*ToolCall{card}}}
	})
	b2.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if got := b2.mailboxEnvelopeByID(1, env2.ID); got.State != MailboxAcked {
		t.Fatalf("claim 后已投递应对账 ack 不重投: %+v", got)
	}

	// ack 后、投影落盘前：已送达气泡重放，二次对账不双份。
	b4 := crashRestart(a2, nil)
	b4.reconcileMailbox(&ReconcileReport{}, nil, 100)
	count := 0
	for _, r := range b4.Sessions[0].UserSent {
		if r.Text == "已投递的纠正" {
			count++
		}
	}
	if count == 0 {
		t.Fatalf("acked 气泡应重放: sent=%+v", b4.Sessions[0].UserSent)
	}
	b4.reconcileMailbox(&ReconcileReport{}, nil, 100)
	again := 0
	for _, r := range b4.Sessions[0].UserSent {
		if r.Text == "已投递的纠正" {
			again++
		}
	}
	if again != count {
		t.Fatalf("二次对账不应重复重放 acked 气泡: %d -> %d", count, again)
	}

	// 排队 claim 后已排空变真气泡、ack 前崩溃：对账 ack
	// 清队列残留，不重发。
	a3, _ := mailboxTestApp(t)
	a3.enqueueUser(a3.Sessions[0], "排空的问题", "", "")
	rec := a3.Sessions[0].UserSent[0]
	if !a3.mailboxClaimByID(1, rec.MailboxID) {
		t.Fatal("排空 claim 应成功")
	}
	b3 := crashRestart(a3, func(b *App) {
		s := b.Sessions[0]
		s.Messages = []*Message{{ID: 50, Role: RoleUser, Text: "排空的问题", At: rec.At}}
		s.UserSent = []UserSentRecord{rec}
	})
	b3.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if got := b3.mailboxEnvelopeByID(1, rec.MailboxID); got.State != MailboxAcked {
		t.Fatalf("已排空应对账 ack: %+v", got)
	}
	if len(b3.queuedTexts(b3.Sessions[0])) != 0 || len(b3.Sessions[0].UserSent) != 0 {
		t.Fatalf("对账应清队列与排队气泡残留: queue=%v sent=%+v",
			b3.queuedTexts(b3.Sessions[0]), b3.Sessions[0].UserSent)
	}

	// dead 后、投影落盘前：未送达气泡重放供重试。
	a5, _ := mailboxTestApp(t)
	a5.Engine = &fakeSteerEngine{steerErr: errors.New("RPC 请求失败: context deadline exceeded")}
	a5.Sessions[0].Messages = []*Message{{ID: 2, Role: RoleAssistant,
		Tools: []*ToolCall{asyncCard("t1", "前端分析")}}}
	if _, err := a5.SteerSubagent(10, 2, "t1", "未送达的纠正"); err == nil {
		t.Fatal("steer 应失败")
	}
	b5 := crashRestart(a5, func(b *App) {
		b.Sessions[0].Messages = a5.Sessions[0].Messages
	})
	b5.Engine = &fakeSteerEngine{}
	b5.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if len(b5.Sessions[0].UserSent) != 1 ||
		!strings.Contains(b5.Sessions[0].UserSent[0].Route, "未送达") {
		t.Fatalf("dead 气泡应重放明示未送达: %+v", b5.Sessions[0].UserSent)
	}
	deadID := b5.Sessions[0].UserSent[0].MailboxID
	if err := b5.MailboxRetryDead(10, deadID); err != nil {
		t.Fatalf("重放 dead 应可重试送达: %v", err)
	}
}

// 同一子代理计划双写（收件箱用户队列信封+主队列 note）
// 队列条只报一条：待消费 1·计划 1，标题不摊计划全文，
// 带任务坐标供点开跳任务弹窗。
func TestMailboxQueueBarPlanDoubleWriteDeduped(t *testing.T) {
	a, _ := mailboxTestApp(t)
	s := a.Sessions[0]
	a.recordInbox(InboxEntry{
		Key: "subagent-plan:10:31:t13", Kind: InboxPlan, BotID: 1,
		SessionID: 10, Turn: 31, ToolID: "t13", ChildSessionID: "child-13",
		Title:  "子代理「T13 前端导入」计划/方向已回送",
		Detail: "1.阅读 web-v3 现状\n2.加导入入口", NoMainNote: true,
	})
	a.enqueueMainNote(s, MailboxEnvelope{
		Kind: MailboxSubagentPlan,
		From: MailboxParty{Kind: "subagent", BotID: 1, SessionID: 10,
			Turn: 31, ToolID: "t13", ChildSessionID: "child-13", Label: "T13 前端导入"},
		Coords:      MailboxCoords{Turn: 31, ToolID: "t13", ChildSessionID: "child-13"},
		DedupeKey:   "main-note:subagent-plan:10:31:t13:aaa",
		CoalesceKey: "plan:10:t13:main",
	}, "【子代理「T13 前端导入」计划/方向】\n1.阅读 web-v3 现状\n2.加导入入口")
	view := a.MailboxQueueViewOf(10)
	if view.Pending != 1 || view.Plan != 1 || len(view.Entries) != 1 {
		t.Fatalf("计划双写队列条应只报一条: %+v", view)
	}
	e := view.Entries[0]
	if strings.Contains(e.Text, "阅读 web-v3") || !strings.Contains(e.Text, "T13") {
		t.Fatalf("计划条目只报标题不摊全文: %q", e.Text)
	}
	if e.TaskSessionID != 10 || e.TaskTurnID != 31 || e.TaskToolID != "t13" {
		t.Fatalf("计划条目应带任务坐标: %+v", e)
	}
}
