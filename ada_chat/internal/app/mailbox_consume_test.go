package app

// 统一信箱批 3 验收：三档获取 ack 时机、计划 coalesce、
// idle 唤醒合并/防自激、消费轮崩溃不丢不重报、存量
// PendingContext 迁移。入队后/claim 后/ack 后崩溃主矩阵在
// mailbox_test.go，这里补消费轮专属路径。

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// ①轮次边界：claim 拼 preamble 后，未取走 confirm 应
// release；取走后 confirm 才 ack 并标记关联条目已汇报；
// rollback release 回 pending。
func TestMailboxConsumeTier1AckTiming(t *testing.T) {
	a, _ := mailboxTestApp(t)
	main := a.Sessions[0]
	a.recordInbox(InboxEntry{Key: "done:1", Kind: InboxDone, BotID: 1, Title: "子任务完成", Detail: "结论首句"})
	if pre := a.claimMainBatchText(main); !strings.Contains(pre, "子任务完成") {
		t.Fatalf("轮次边界应 claim 待消费批: %q", pre)
	}
	// preamble 未被发送路径取走：confirm 不 ack，release。
	a.confirmInjection(main)
	if len(pendingMainNoteTexts(a, main)) != 1 || a.Inbox[0].Reported {
		t.Fatalf("未取走应 release 且不标记已汇报: notes=%v inbox=%+v", pendingMainNoteTexts(a, main), a.Inbox[0])
	}
	// 取走后 confirm：ack + 已汇报。
	main.PendingPreamble = a.claimMainBatchText(main)
	if pre := a.TakePreamble(main.ID); !strings.Contains(pre, "子任务完成") {
		t.Fatalf("TakePreamble 应带待消费批: %q", pre)
	}
	a.confirmInjection(main)
	if len(mainNoteTexts(a, main)) != 0 || !a.Inbox[0].Reported {
		t.Fatalf("取走并确认应 ack 并标记已汇报: notes=%v inbox=%+v", mainNoteTexts(a, main), a.Inbox[0])
	}
	// rollback：claim 后发送失败 release 回 pending。
	a.enqueueMainNote(main, MailboxEnvelope{Kind: MailboxSystemNotice, DedupeKey: "notice:rollback"}, "待消费通知")
	_ = a.claimMainBatchText(main)
	a.rollbackInjection(main)
	if notes := pendingMainNoteTexts(a, main); len(notes) != 1 || notes[0] != "待消费通知" {
		t.Fatalf("rollback 应 release 回 pending: %v", notes)
	}
}

// ②步边界：计划注入成功 ack+已汇报；注入失败 release
// 留待轮次边界；plan coalesce 只留最新且不误杀 done。
func TestMailboxConsumeTier2PlanInjectAndCoalesce(t *testing.T) {
	a, _ := mailboxTestApp(t)
	eng := &fakeSteerEngine{}
	a.Engine = eng
	main := a.Sessions[0]
	main.Messages = []*Message{{ID: 31, Role: RoleAssistant, Streaming: true}}
	a.recordInbox(InboxEntry{Key: "subagent-plan:10:31:t1", Kind: InboxPlan, BotID: 1, Title: "计划确认", NoMainNote: true})
	env, _ := a.enqueueMainNote(main, MailboxEnvelope{
		Kind: MailboxSubagentPlan, DedupeKey: "main-note:subagent-plan:10:31:t1:aaa",
		CoalesceKey: "plan:10:t1:main",
	}, "计划:先盘点")
	// 注入失败：release，条目保持待汇报。
	eng.injectErr = errors.New("engine busy")
	if a.injectPlanNoteStep(main, env, "计划:先盘点") {
		t.Fatal("注入失败不应报已消费")
	}
	if len(pendingMainNoteTexts(a, main)) != 1 || a.Inbox[0].Reported {
		t.Fatalf("注入失败应 release 且不标记已汇报: notes=%v inbox=%+v", pendingMainNoteTexts(a, main), a.Inbox[0])
	}
	// 计划更新 coalesce：旧 pending dead，只留最新；done 不受影响。
	a.enqueueMainNote(main, MailboxEnvelope{Kind: MailboxSubagentDone, DedupeKey: "done:keep"}, "完成结论")
	env2, _ := a.enqueueMainNote(main, MailboxEnvelope{
		Kind: MailboxSubagentPlan, DedupeKey: "main-note:subagent-plan:10:31:t1:bbb",
		CoalesceKey: "plan:10:t1:main",
	}, "计划:改走新路线")
	notes := strings.Join(pendingMainNoteTexts(a, main), "\n")
	if strings.Contains(notes, "先盘点") || !strings.Contains(notes, "改走新路线") || !strings.Contains(notes, "完成结论") {
		t.Fatalf("plan coalesce 应只留最新且不误杀 done: %q", notes)
	}
	// 注入成功：ack 随注入确认，关联条目已汇报。
	eng.injectErr = nil
	if !a.injectPlanNoteStep(main, env2, "计划:改走新路线") {
		t.Fatal("运行中计划应步边界注入成功")
	}
	if len(eng.injected) != 1 || !strings.Contains(eng.injected[0], "改走新路线") || !a.Inbox[0].Reported {
		t.Fatalf("注入成功应 ack 并标记已汇报: injected=%v inbox=%+v", eng.injected, a.Inbox[0])
	}
}

// ③idle 唤醒：完成类合并一轮消费（计划/插件搭车），
// 收尾后无新结果不自激；计划/插件 alone 不唤醒；频率
// 上限超限只攒不丢。
func TestMailboxConsumeIdleWakeMergeAndAntiSelfExcite(t *testing.T) {
	a, now := mailboxTestApp(t)
	a.Engine = &fakeSteerEngine{}
	main := a.Sessions[0]
	// 计划/插件 alone 不唤醒。
	a.recordInbox(InboxEntry{Key: "plan:1", Kind: InboxPlan, BotID: 1, Title: "计划确认"})
	a.recordInbox(InboxEntry{Key: "plugin:demo:1", Kind: "plugin:demo/done", BotID: 1, Title: "插件里程碑"})
	if n := a.WakeMailboxConsumers(); n != 0 {
		t.Fatalf("计划/插件 alone 不应唤醒消费轮，实际 %d", n)
	}
	// 完成到达：合并全部待汇报开一轮。
	a.recordInbox(InboxEntry{Key: "done:1", Kind: InboxDone, BotID: 1, Title: "子任务完成", Detail: "结论首句"})
	if n := a.WakeMailboxConsumers(); n != 1 || len(consumeMessages(main)) != 1 {
		t.Fatalf("idle 完成应合并开一轮消费轮: n=%d consumes=%d", n, len(consumeMessages(main)))
	}
	if !strings.Contains(consumePromptText(a), "待汇报条目 3 条") ||
		!strings.Contains(consumePromptText(a), "不重复派发") {
		t.Fatalf("消费轮 prompt 应含合并清单与纪律: %q", consumePromptText(a))
	}
	finishConsumeTurn(t, a, main, "三条已核对汇报")
	if a.InboxPending() != 0 {
		t.Fatalf("消费轮收尾后应全部已汇报: %+v", a.Inbox)
	}
	// 无新结果不自激。
	if n := a.WakeMailboxConsumers(); n != 0 || len(consumeMessages(main)) != 1 {
		t.Fatalf("无新结果不应再开消费轮: n=%d consumes=%d", n, len(consumeMessages(main)))
	}
	// 频率上限：每机器人每分钟已满时只攒不丢。
	a.recordInbox(InboxEntry{Key: "done:2", Kind: InboxDone, BotID: 1, Title: "又完成"})
	a.mailboxConsumeAttempts = map[int][]time.Time{1: {*now, *now, *now, *now, *now, *now}}
	if n := a.WakeMailboxConsumers(); n != 0 || a.InboxPending() != 1 {
		t.Fatalf("超频率上限应只攒不丢: n=%d pending=%d", n, a.InboxPending())
	}
}

// 消费轮崩溃注入：claim 后/ack 前崩溃重启回收重开一轮；
// ack 后投影缺失重放已汇报不重报。
func TestMailboxConsumeCrashClaimAndAck(t *testing.T) {
	a, _ := mailboxTestApp(t)
	a.Engine = &fakeSteerEngine{}
	a.recordInbox(InboxEntry{Key: "done:crash", Kind: InboxDone, BotID: 1, Title: "子任务完成", Detail: "结论首句"})
	if n := a.WakeMailboxConsumers(); n != 1 {
		t.Fatalf("idle 应开消费轮，实际 %d", n)
	}
	// 崩溃：消费轮已 claim 条目+note、未 ack，投影保留待汇报。
	b := crashRestart(a, func(b *App) { b.Inbox = a.Inbox })
	b.Engine = &fakeSteerEngine{}
	b.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if len(b.Inbox) != 1 || b.Inbox[0].Reported {
		t.Fatalf("claim 后崩溃条目应保持待汇报: %+v", b.Inbox)
	}
	if n := b.WakeMailboxConsumers(); n != 1 {
		t.Fatalf("重启后应回收重开一轮消费轮，实际 %d", n)
	}
	finishConsumeTurn(t, b, b.Sessions[0], "已核对汇报")
	if !b.Inbox[0].Reported {
		t.Fatalf("重开消费轮收尾应标记已汇报: %+v", b.Inbox[0])
	}
	// ack 后崩溃、投影缺失：重放已汇报，不重报。
	c := crashRestart(b, nil)
	c.Engine = &fakeSteerEngine{}
	c.reconcileMailbox(&ReconcileReport{}, nil, 100)
	if len(c.Inbox) != 1 || !c.Inbox[0].Reported {
		t.Fatalf("acked 投影缺失应重放已汇报: %+v", c.Inbox)
	}
	if n := c.WakeMailboxConsumers(); n != 0 {
		t.Fatalf("已 ack 不应重复开消费轮，实际 %d", n)
	}
}

// 存量迁移：旧 pendingContext/Taken 兼容读入迁入信箱，
// 与已有信封同文本不重复，新 state 不再写旧字段。
func TestMailboxLegacyPendingContextMigration(t *testing.T) {
	a, _ := mailboxTestApp(t)
	main := a.Sessions[0]
	a.enqueueMainNote(main, MailboxEnvelope{Kind: MailboxSystemNotice, DedupeKey: "existing"}, "已有 note")
	var legacy Session
	raw := []byte(`{"id":10,"botId":1,"kind":"main","execMode":"robot","pendingContext":["旧一","已有 note"],"pendingContextTaken":["旧二"]}`)
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	a.Sessions = []*Session{&legacy}
	a.normalizeSessionKinds()
	notes := pendingMainNoteTexts(a, &legacy)
	joined := strings.Join(notes, "\n")
	if len(notes) != 3 || !strings.Contains(joined, "旧一") || !strings.Contains(joined, "旧二") ||
		strings.Count(joined, "已有 note") != 1 {
		t.Fatalf("存量待消费应迁入信箱且不重复已有信封: %v", notes)
	}
	out, err := json.Marshal(&legacy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "pendingContext") {
		t.Fatalf("新 state 不应再写旧字段: %s", out)
	}
	// 二次归一不重复迁移。
	a.normalizeSessionKinds()
	if len(pendingMainNoteTexts(a, &legacy)) != 3 {
		t.Fatalf("二次迁移不应重复: %v", pendingMainNoteTexts(a, &legacy))
	}
}
