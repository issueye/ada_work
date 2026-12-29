package app

// 统一信箱批 1 验收：信封去重/coalesce/优先级/背压，
// 以及崩溃注入（入队后/claim 后/ack 前模拟崩溃重启，
// 不丢不重报）、run 日志合成补发、已删会话标 dead。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mailboxTestApp 造一个信箱已激活的夹具：机器人 1 + 主会话
// 10，状态文件指向临时目录（家目录随之隔离）。
func mailboxTestApp(t *testing.T) (*App, *time.Time) {
	t.Helper()
	t.Cleanup(SetStatePath(filepath.Join(t.TempDir(), "state.json")))
	now := time.Date(2026, 12, 29, 15, 0, 0, 0, time.Local)
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "机器人", Workspace: t.TempDir()}},
		Sessions: []*Session{
			{ID: 10, BotID: 1, Title: "主会话", Kind: SessionKindMain,
				ExecMode: ExecModeRobot, Updated: now},
		},
		ActiveID:    10,
		nextID:      100,
		mailboxLive: true,
		mailboxBoot: "boot-1",
	}
	a.nowFn = func() time.Time { return now }
	return a, &now
}

// crashRestart 模拟崩溃重启：新 App（新 boot）、投影按
// mutate 给定（缺失/陈旧），信箱日志与家目录不变。
func crashRestart(a *App, mutate func(*App)) *App {
	b := &App{
		Bots:        a.Bots,
		Sessions:    []*Session{{ID: 10, BotID: 1, Title: "主会话", Kind: SessionKindMain, ExecMode: ExecModeRobot}},
		ActiveID:    10,
		nextID:      1000,
		mailboxLive: true,
		mailboxBoot: "boot-2",
		nowFn:       a.nowFn,
	}
	if mutate != nil {
		mutate(b)
	}
	return b
}

// activateMailbox 给夹具 App 激活信箱并隔离家目录（批 3
// PendingContext 整删后，待消费 note 只在信箱里，断言走
// mainNoteTexts）。HomeRoot 按 App 隔离，多 App 并存不串。
func activateMailbox(t *testing.T, a *App) *App {
	t.Helper()
	a.Prefs.HomeRoot = t.TempDir()
	a.mailboxLive = true
	if a.mailboxBoot == "" {
		a.mailboxBoot = "boot-test"
	}
	return a
}

// mainNoteTexts 返回去向某会话的待消费主队列 note 文本
// （pending+claimed，未 ack/dead），按入队序。
func mainNoteTexts(a *App, s *Session) []string {
	var out []string
	for _, env := range a.mailboxEnvelopes(s.BotID) {
		if isMainNoteEnv(env) && env.To.SessionID == s.ID &&
			(env.State == MailboxPending || env.State == MailboxClaimed) {
			out = append(out, env.Payload.Text)
		}
	}
	return out
}

// pendingMainNoteTexts 只返回 pending（未 claim）note 文本。
func pendingMainNoteTexts(a *App, s *Session) []string {
	var out []string
	for _, env := range a.pendingMainNotes(s) {
		out = append(out, env.Payload.Text)
	}
	return out
}

func TestMailboxEnqueueDedupeCoalescePriority(t *testing.T) {
	a, _ := mailboxTestApp(t)
	enq := func(kind, dedupe, coalesce string) *MailboxEnvelope {
		env, deduped, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: kind, Queue: MailboxQueueMain,
			To:          MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
			DedupeKey:   dedupe,
			CoalesceKey: coalesce,
			Payload:     MailboxPayload{Text: kind},
		})
		if err != nil {
			t.Fatalf("入队 %s 失败: %v", kind, err)
		}
		if deduped {
			t.Fatalf("入队 %s 不应去重命中", kind)
		}
		return env
	}
	plan := enq(MailboxSubagentPlan, "plan-1", "plan:10:t1:main")
	done := enq(MailboxSubagentDone, "done-1", "")
	user := enq(MailboxUserMessage, "user-1", "")
	decision := enq(MailboxDecisionRequest, "decision-1", "")

	// 入队 fsync 才受理：返回时日志文件已含该行，且落位在
	// 家目录 bots/<id>/mailbox.jsonl。
	path := a.MailboxPath(1)
	if !strings.HasSuffix(path, filepath.Join("bots", "1", "mailbox.jsonl")) {
		t.Fatalf("信箱落位不对: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), decision.ID) {
		t.Fatalf("入队返回后日志应已落盘: err=%v", err)
	}
	linesBefore := strings.Split(strings.TrimSpace(string(data)), "\n")

	// dedupeKey 入队去重：同键只受理一次。
	again, deduped, err := a.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxSubagentDone, Queue: MailboxQueueMain,
		DedupeKey: "done-1", Payload: MailboxPayload{Text: "重复完成"},
	})
	if err != nil || !deduped || again.ID != done.ID {
		t.Fatalf("去重应返回已有信封: %+v deduped=%v err=%v", again, deduped, err)
	}

	// coalesce：同键新计划只留最新，旧计划标 dead 计数。
	plan2 := enq(MailboxSubagentPlan, "plan-2", "plan:10:t1:main")
	if st := a.MailboxStats(1); st.DroppedProgress != 1 {
		t.Fatalf("coalesce 应丢旧计划计数 1: %+v", st)
	}
	_ = plan

	// 优先级道：用户/需拍板（道内 FIFO）> 完成 > 计划。
	want := []string{user.ID, decision.ID, done.ID, plan2.ID}
	for i, id := range want {
		got, ok := a.MailboxClaimNext(1, MailboxQueueMain)
		if !ok || got.ID != id {
			t.Fatalf("claim 顺序第 %d 应为 %s，实际 %+v ok=%v", i, id, got, ok)
		}
		if got.Attempts != 1 || got.State != MailboxClaimed {
			t.Fatalf("claim 后应 claimed/attempts=1: %+v", got)
		}
		if !a.MailboxAck(1, got.ID, "已消费") {
			t.Fatalf("ack %s 应成功", got.ID)
		}
	}
	if _, ok := a.MailboxClaimNext(1, MailboxQueueMain); ok {
		t.Fatal("全部 ack 后不应再 claim 到")
	}

	// 状态迁移 append-only：旧行不改写。
	data2, _ := os.ReadFile(path)
	linesAfter := strings.Split(strings.TrimSpace(string(data2)), "\n")
	if len(linesAfter) <= len(linesBefore) {
		t.Fatal("状态迁移应 append 新行")
	}
	for i, line := range linesBefore {
		if linesAfter[i] != line {
			t.Fatalf("旧行被改写（第 %d 行）", i)
		}
	}
}

func TestMailboxBackpressureNeverDropsImportant(t *testing.T) {
	oldCap := mailboxProgressCap
	mailboxProgressCap = 10
	t.Cleanup(func() { mailboxProgressCap = oldCap })
	a, _ := mailboxTestApp(t)
	enq := func(kind, dedupe string) {
		if _, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: kind, Queue: MailboxQueueUser,
			DedupeKey: dedupe, Payload: MailboxPayload{Text: dedupe},
		}); err != nil {
			t.Fatalf("入队失败: %v", err)
		}
	}
	enq(MailboxUserMessage, "user-keep")
	enq(MailboxSubagentDone, "done-keep")
	enq(MailboxDecisionRequest, "decision-keep")
	for i := 0; i < mailboxProgressCap+5; i++ {
		enq(MailboxSubagentPlan, "plan-"+strings.Repeat("x", 1)+time.Duration(i).String())
	}
	st := a.MailboxStats(1)
	if st.DroppedProgress != 5 {
		t.Fatalf("进度超限应丢最旧 5 条计数: %+v", st)
	}
	pending := a.MailboxPending(1, MailboxQueueUser)
	kept := map[string]bool{}
	progress := 0
	for _, env := range pending {
		kept[env.DedupeKey] = true
		if mailboxIsProgress(&env) {
			progress++
		}
	}
	if progress != mailboxProgressCap {
		t.Fatalf("pending 进度应压回上限 %d，实际 %d", mailboxProgressCap, progress)
	}
	for _, key := range []string{"user-keep", "done-keep", "decision-keep"} {
		if !kept[key] {
			t.Fatalf("重要消息 %s 不应被背压丢弃", key)
		}
	}
}

// 崩溃注入 1：入队后、投影落盘前崩溃——投影缺失重启对账
// 按信箱重放，主队列 note 本身就是待消费批不丢；二次对账
// 不重复。消费轮 ack 后崩溃重放已汇报不重报。
func TestMailboxCrashAfterEnqueueReplayProjections(t *testing.T) {
	a, _ := mailboxTestApp(t)
	a.recordInbox(InboxEntry{
		Key: "subagent:10:31:t1", Kind: InboxDone, BotID: 1,
		SessionID: 10, Turn: 31, ToolID: "t1", ChildSessionID: "child-1",
		Title: "子任务「查仓库」完成", Detail: "结论首句", NoMainNote: true,
	})
	a.enqueueMainNote(a.Sessions[0], MailboxEnvelope{
		Kind:      MailboxSubagentDone,
		DedupeKey: "subagent-note:10:31:t1",
		Payload:   MailboxPayload{Conclusion: "结论首句", ReportRef: "child-1"},
	}, "【后台子代理完成汇报】结论全文 note")
	a.enqueueUser(a.Sessions[0], "排队的问题", "", "")

	// 崩溃：投影全缺失（state 没来得及落盘）。
	b := crashRestart(a, nil)
	rep := &ReconcileReport{}
	b.reconcileMailbox(rep, nil, 100)
	if len(b.Inbox) != 1 || b.Inbox[0].Reported {
		t.Fatalf("收件箱投影应重放为待汇报一条: %+v", b.Inbox)
	}
	main := b.Sessions[0]
	if notes := pendingMainNoteTexts(b, main); len(notes) != 1 ||
		!strings.Contains(notes[0], "结论全文") {
		t.Fatalf("主队列待消费 note 应保留: %v", notes)
	}
	if len(b.queuedTexts(main)) != 1 || b.queuedTexts(main)[0] != "排队的问题" || len(main.UserSent) != 1 {
		t.Fatalf("排队用户消息投影应重放回队列+气泡: queue=%v sent=%+v", b.queuedTexts(main), main.UserSent)
	}
	// 二次对账不重复重放。
	b.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if len(b.Inbox) != 1 || len(pendingMainNoteTexts(b, main)) != 1 || len(b.queuedTexts(main)) != 1 {
		t.Fatalf("二次对账不应重复: inbox=%d notes=%v queue=%d",
			len(b.Inbox), pendingMainNoteTexts(b, main), len(b.queuedTexts(main)))
	}

	// idle 唤醒消费轮真汇报 ack 后崩溃、投影缺失：重放为
	// 已汇报，不重报。先清重放队列（忙碌时本就攒着）。
	b.clearQueued(main)
	b.Engine = &fakeSteerEngine{}
	if n := b.WakeMailboxConsumers(); n != 1 {
		t.Fatalf("空闲应开一轮消费轮，实际 %d", n)
	}
	if b.Inbox[0].Reported {
		t.Fatal("消费轮未收尾前不应标记已汇报（ack 时机）")
	}
	turn := main.Messages[len(main.Messages)-1]
	if pre := b.TakePreamble(main.ID); !strings.Contains(pre, "结论全文") {
		t.Fatalf("消费轮 preamble 应 claim 待消费批: %q", pre)
	}
	b.BotTurnDone(1, turn.ID, "已核对汇报：查仓库完成。")
	if !b.Inbox[0].Reported || len(mainNoteTexts(b, main)) != 0 {
		t.Fatalf("消费轮收尾应 ack 并标记已汇报: %+v notes=%v",
			b.Inbox[0], mainNoteTexts(b, main))
	}
	c := crashRestart(b, nil)
	c.Engine = &fakeSteerEngine{}
	c.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if len(c.Inbox) != 1 || !c.Inbox[0].Reported {
		t.Fatalf("acked 投影缺失应重放为已汇报: %+v", c.Inbox)
	}
	if n := c.WakeMailboxConsumers(); n != 0 {
		t.Fatalf("已 ack 不应重复开消费轮，实际 %d 轮", n)
	}
}

// 崩溃注入 2：claim 后、ack 前崩溃——claimed 回收回
// pending 重投，确认注入 ack 后重启不重注入。
func TestMailboxCrashAfterClaimRecovers(t *testing.T) {
	a, now := mailboxTestApp(t)
	main := a.Sessions[0]
	a.enqueueMainNote(main, MailboxEnvelope{
		Kind: MailboxSubagentDone, DedupeKey: "subagent-note:10:31:t1",
	}, "【完成汇报】note")
	// ①轮次边界 claim 待消费批拼 preamble。
	if pre := a.claimMainBatchText(main); !strings.Contains(pre, "完成汇报") {
		t.Fatalf("轮次边界应 claim 待消费批: %q", pre)
	}
	if st := a.MailboxStats(1); st.Claimed != 1 {
		t.Fatalf("claim 待消费批应 claimed: %+v", st)
	}

	// 崩溃：claim 后 ack 前，发送结局未知。
	b := crashRestart(a, nil)
	b.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if st := b.MailboxStats(1); st.Pending != 1 || st.Claimed != 0 {
		t.Fatalf("上一 boot claimed 应回收回 pending: %+v", st)
	}
	if notes := pendingMainNoteTexts(b, b.Sessions[0]); len(notes) != 1 {
		t.Fatalf("回收后 note 应回 pending 重投不丢不重: %v", notes)
	}
	// 重启后真消费并确认：ack 落定。
	b.Sessions[0].PendingPreamble = b.claimMainBatchText(b.Sessions[0])
	b.TakePreamble(10)
	b.confirmInjection(b.Sessions[0])
	if st := b.MailboxStats(1); st.Acked != 1 {
		t.Fatalf("确认注入应 ack: %+v", st)
	}
	// 再崩溃重启：acked 不重消费。
	c := crashRestart(b, nil)
	c.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if notes := mainNoteTexts(c, c.Sessions[0]); len(notes) != 0 {
		t.Fatalf("acked note 不应重投: %v", notes)
	}

	// 同 boot claim 超时回收。
	env, _, err := a.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxSystemNotice, Queue: MailboxQueueMain,
		To: MailboxParty{Kind: "main", BotID: 1, SessionID: 10}, DedupeKey: "notice-timeout",
	})
	if err != nil {
		t.Fatal(err)
	}
	// 先把 earlier pending 清掉（a 的信封已被 b/c ack，a 内存
	// 状态陈旧，这里只验 timeout 路径：直接 claim 本条）。
	a.mailboxMu.Lock()
	box := a.ensureMailboxLoadedLocked(1)
	_ = a.appendMailboxEventLocked(1, box, mailboxEvent{
		Type: "claim", ID: env.ID, Owner: a.mailboxBootID()})
	a.mailboxMu.Unlock()
	*now = now.Add(mailboxClaimTimeout + time.Minute)
	a.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if got := a.mailboxByDedupe(1, "notice-timeout"); got == nil || got.State != MailboxPending {
		t.Fatalf("claim 超时应回收回 pending: %+v", got)
	}
}

// 崩溃注入 3：run 日志有 subagent done、信箱无对应消息
// （完成回送丢失）——合成补发收件箱+主队列 note，只补一次；
// 卡片已终态的历史轮次不补。
func TestMailboxRunLogDoneSynthesize(t *testing.T) {
	a, _ := mailboxTestApp(t)
	main := a.Sessions[0]
	main.Messages = []*Message{{
		ID: 31, Role: RoleAssistant, Streaming: true,
		Tools: []*ToolCall{
			{ID: "t1", Name: "subagent", State: ToolRunning},
			{ID: "t2", Name: "subagent", State: ToolDone, Result: "旧结论"},
		},
	}}
	a.appendRunEvent(RunEvent{Type: RunEventSubDone, SessionID: 10, BotID: 1,
		RunID: 31, ToolID: "t1", Tool: "subagent", Status: "done", Label: "查仓库"})
	a.appendRunEvent(RunEvent{Type: RunEventSubDone, SessionID: 10, BotID: 1,
		RunID: 31, ToolID: "t2", Tool: "subagent", Status: "done", Label: "旧任务"})

	b := crashRestart(a, func(b *App) {
		b.Sessions[0].Messages = main.Messages
	})
	rep := &ReconcileReport{}
	b.reconcileMailbox(rep, b.scanRunLogs(), 100)
	if len(b.Inbox) != 1 || b.Inbox[0].Key != "subagent:10:31:t1" {
		t.Fatalf("应只合成补发丢失的 t1（t2 卡片已终态不补）: %+v", b.Inbox)
	}
	if notes := pendingMainNoteTexts(b, b.Sessions[0]); len(notes) != 1 ||
		!strings.Contains(notes[0], "对账补发") {
		t.Fatalf("应合成补发主队列 note: %v", notes)
	}
	// 二次对账 dedupe，不重复合成。
	b.reconcileMailbox(&ReconcileReport{}, b.scanRunLogs(), 100)
	if len(b.Inbox) != 1 || len(pendingMainNoteTexts(b, b.Sessions[0])) != 1 {
		t.Fatalf("合成补发不应重复: inbox=%d notes=%v",
			len(b.Inbox), pendingMainNoteTexts(b, b.Sessions[0]))
	}
}

// 已删会话：主队列信封标 dead 不复活，用户队列孤儿通知保留。
func TestMailboxDeletedSessionDeadOrphanKept(t *testing.T) {
	a, _ := mailboxTestApp(t)
	a.enqueueMainNote(a.Sessions[0], MailboxEnvelope{
		Kind: MailboxSubagentDone, DedupeKey: "subagent-note:10:31:t1",
	}, "【完成汇报】note")
	a.recordInbox(InboxEntry{
		Key: "subagent-orphan:1:31:t1", Kind: InboxDone, BotID: 1,
		Turn: 31, ToolID: "t1", Title: "子任务「查仓库」完成(原会话已删)",
	})
	// 会话被删（投影移除），重启对账。
	b := crashRestart(a, func(b *App) { b.Sessions = nil })
	b.Inbox = a.Inbox
	b.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if got := b.mailboxByDedupe(1, "subagent-note:10:31:t1"); got == nil || got.State != MailboxDead {
		t.Fatalf("已删会话主队列信封应 dead: %+v", got)
	}
	if len(b.Inbox) != 1 {
		t.Fatalf("用户队列孤儿通知应保留: %+v", b.Inbox)
	}
	if got := b.mailboxByDedupe(1, "inbox:subagent-orphan:1:31:t1"); got == nil || got.State == MailboxDead {
		t.Fatalf("孤儿通知信封不应 dead: %+v", got)
	}
	// dead 不复活：同 dedupe 再回送去重命中 dead，不重投。
	s := &Session{ID: 10, BotID: 1}
	b.Sessions = []*Session{s}
	env, deduped := b.enqueueMainNote(s, MailboxEnvelope{
		Kind: MailboxSubagentDone, DedupeKey: "subagent-note:10:31:t1",
	}, "【完成汇报】note")
	if !deduped || env == nil || env.State != MailboxDead ||
		len(mainNoteTexts(b, s)) != 0 {
		t.Fatalf("dead 信封不应复活重投: env=%+v deduped=%v notes=%v",
			env, deduped, mainNoteTexts(b, s))
	}
}

// UserSent 投影生命周期：排队 pending、撤回 dead、排空
// ack、steer 入队先行消费者投递后 ack。
func TestMailboxUserSentLifecycle(t *testing.T) {
	a, _ := mailboxTestApp(t)
	main := a.Sessions[0]
	a.enqueueUser(main, "排队一", "", "")
	if len(main.UserSent) != 1 || main.UserSent[0].MailboxID == "" {
		t.Fatalf("排队记录应带信封 id: %+v", main.UserSent)
	}
	if st := a.MailboxStats(1); st.Pending != 1 {
		t.Fatalf("排队信封应 pending: %+v", st)
	}
	if !a.MailboxWithdraw(main.ID, main.UserSent[0].MailboxID) {
		t.Fatal("撤回排队应成功")
	}
	if st := a.MailboxStats(1); st.Dead != 1 || len(main.UserSent) != 0 {
		t.Fatalf("撤回后信封 dead、记录删除: %+v sent=%v", st, main.UserSent)
	}

	a.enqueueUser(main, "排队二", "", "")
	a.drainQueue(main, &queueEngine{})
	if st := a.MailboxStats(1); st.Acked != 1 {
		t.Fatalf("排空后信封 ack: %+v", st)
	}

	a.Engine = &fakeSteerEngine{}
	main.Messages = []*Message{{ID: 31, Role: RoleAssistant,
		Tools: []*ToolCall{asyncCard("t1", "x")}}}
	if _, err := a.SteerSubagent(10, 31, "t1", "纠正一下"); err != nil {
		t.Fatal(err)
	}
	pending := a.MailboxPending(1, MailboxQueueSubagent)
	if len(pending) != 0 {
		t.Fatalf("steer 已送达不应 pending: %+v", pending)
	}
	if st := a.MailboxStats(1); st.Acked != 2 {
		t.Fatalf("steer 信封应消费送达 ack: %+v", st)
	}
}

// 信箱未激活（未 restore 的夹具）不写信箱，收件箱投影照常。
func TestMailboxInactiveFixtureDoesNotWrite(t *testing.T) {
	t.Cleanup(SetStatePath(filepath.Join(t.TempDir(), "state.json")))
	a := &App{nextID: 10}
	if !a.recordInbox(InboxEntry{Key: "k1", Kind: InboxDone, BotID: 777001, Title: "完成"}) {
		t.Fatal("未激活时收件箱记录应照常")
	}
	if _, err := os.Stat(a.MailboxPath(777001)); !os.IsNotExist(err) {
		t.Fatalf("未激活不应写信箱文件: %v", err)
	}
}
