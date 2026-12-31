package app

// 卡顿修复批 4(帧节奏)语义回归:流式攒批不丢字/顺序、
// state 快照隔离与后台落盘、fsync 批量计数。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// streamFixture 造一个真窗口口径(dispatch 同步执行并计数)
// 的流式轮次。
func streamFixture(t *testing.T) (*App, *Session, *Message, *int) {
	t.Helper()
	// persist 合并定时器别跨测试泄漏到后台写盘(与其它
	// 用例的 SetStatePath 恢复竞态);本组用例不测 debounce。
	oldDebounce := persistDebounce
	persistDebounce = time.Hour
	t.Cleanup(func() { persistDebounce = oldDebounce })
	now := time.Now()
	msg := &Message{ID: 3, Role: RoleAssistant, At: now, Streaming: true,
		ExecMode: ExecModeRobot}
	sess := &Session{ID: 1, BotID: 1, Kind: SessionKindMain,
		ExecMode: ExecModeRobot, Updated: now,
		Messages: []*Message{
			{ID: 2, Role: RoleUser, Text: "做事", At: now}, msg,
		}}
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "机器人", Workspace: t.TempDir()}},
		Sessions: []*Session{sess}, ActiveID: 1, nextID: 10,
	}
	a.Prefs.HomeRoot = t.TempDir()
	applies := 0
	a.dispatch = func(fn func()) { applies++; fn() }
	return a, sess, msg, &applies
}

// 攒批:chunk 不逐个 apply,窗口 flush 一次落账;正文/思考
// 交替分段顺序与逐 chunk 一致,全文不丢。
func TestStreamBatchMergesChunksInOrder(t *testing.T) {
	a, _, msg, applies := streamFixture(t)
	a.BotReasoning(1, 3, "先想")
	a.BotReasoning(1, 3, "一下")
	a.BotDelta(1, 3, "收到，")
	a.BotDelta(1, 3, "开始推进。")
	a.BotReasoning(1, 3, "再想想")
	a.BotDelta(1, 3, "结论如下。")
	if *applies != 0 || msg.Text != "" {
		t.Fatalf("窗口内不应逐 chunk 落账 applies=%d text=%q", *applies, msg.Text)
	}
	a.flushStreamBatch()
	if *applies != 1 {
		t.Fatalf("flush 应只 apply 一次,实际 %d", *applies)
	}
	if msg.Text != "收到，开始推进。结论如下。" {
		t.Fatalf("正文不完整: %q", msg.Text)
	}
	want := []struct {
		kind PartKind
		text string
	}{
		{PartReasoning, "先想一下"},
		{PartText, "收到，开始推进。"},
		{PartReasoning, "再想想"},
		{PartText, "结论如下。"},
	}
	if len(msg.Parts) != len(want) {
		t.Fatalf("Parts 段数 %d want %d: %+v", len(msg.Parts), len(want), msg.Parts)
	}
	for i, w := range want {
		if msg.Parts[i].Kind != w.kind || msg.Parts[i].Text != w.text {
			t.Fatalf("Parts[%d]=%+v want %v %q", i, msg.Parts[i], w.kind, w.text)
		}
	}
}

// 工具事件前先 flush:文字→工具顺序与 ack 捕获不被窗口打乱。
func TestStreamBatchFlushBeforeTool(t *testing.T) {
	a, _, msg, _ := streamFixture(t)
	a.BotDelta(1, 3, "收到，后台推进。")
	a.BotTool(1, 3, ToolEvent{ID: "t1", Name: "read_file", Status: "running"})
	if msg.Text != "收到，后台推进。" {
		t.Fatalf("工具前文本应已落账: %q", msg.Text)
	}
	if msg.Ack != "收到，后台推进。" || msg.AckFallback {
		t.Fatalf("ack 应在工具前捕获: %q fallback=%v", msg.Ack, msg.AckFallback)
	}
	if len(msg.Parts) != 2 || msg.Parts[0].Kind != PartText ||
		msg.Parts[1].Kind != PartTool {
		t.Fatalf("Parts 顺序应为文字→工具: %+v", msg.Parts)
	}
	a.BotDelta(1, 3, "工具后结论。")
	a.flushStreamBatch()
	if len(msg.Parts) != 3 || msg.Parts[2].Kind != PartText ||
		msg.Parts[2].Text != "工具后结论。" {
		t.Fatalf("工具后文本应开新段: %+v", msg.Parts)
	}
}

// 收尾/停止前 flush:窗口内尾巴不丢,收尾正文完整。
func TestStreamBatchFlushBeforeFinalizeAndStop(t *testing.T) {
	a, _, msg, _ := streamFixture(t)
	a.BotDelta(1, 3, "完整")
	a.BotDelta(1, 3, "正文。")
	a.BotTurnDone(1, 3, "")
	if msg.Streaming || msg.Text != "完整正文。" {
		t.Fatalf("收尾应含攒批尾巴: streaming=%v text=%q", msg.Streaming, msg.Text)
	}

	a2, sess2, msg2, _ := streamFixture(t)
	a2.BotDelta(1, 3, "停前已生成")
	if !a2.stopTurn(sess2) {
		t.Fatal("stopTurn 应成功")
	}
	if !strings.Contains(msg2.Text, "停前已生成") ||
		!strings.Contains(msg2.Text, "已停止生成") {
		t.Fatalf("停止应保留已生成文本: %q", msg2.Text)
	}
}

// 窗口到期自动 flush(不等 tick/收尾)。
func TestStreamBatchTimerFlush(t *testing.T) {
	old := streamFlushInterval
	streamFlushInterval = 10 * time.Millisecond
	defer func() { streamFlushInterval = old }()
	a, _, msg, _ := streamFixture(t)
	// dispatch 模拟真窗口:闭包排队回 UI 线程(此处测试
	// 线程)执行,不在定时器 goroutine 上直接改状态。
	queue := make(chan func(), 4)
	a.dispatch = func(fn func()) { queue <- fn }
	a.BotDelta(1, 3, "定时落账")
	select {
	case fn := <-queue:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("到期应自动 flush 排一帧")
	}
	if msg.Text != "定时落账" {
		t.Fatalf("到期 flush 正文不对: %q", msg.Text)
	}
	if len(queue) != 0 {
		t.Fatalf("到期应只排一帧,队列还有 %d", len(queue))
	}
}

// flush 的 apply 还在 dispatch 队列时用户停止:收尾认领
// pending 段落内联落账,队列 apply 随后空转不重复。
func TestStreamBatchPendingClaimedByStop(t *testing.T) {
	a, sess, msg, _ := streamFixture(t)
	queue := make(chan func(), 4)
	a.dispatch = func(fn func()) { queue <- fn }
	a.BotDelta(1, 3, "已生成尾巴")
	a.flushStreamBatch() // apply 入队未执行
	if msg.Text != "" {
		t.Fatalf("apply 未执行文本不应落账: %q", msg.Text)
	}
	if !a.stopTurn(sess) {
		t.Fatal("stopTurn 应成功")
	}
	if !strings.Contains(msg.Text, "已生成尾巴") {
		t.Fatalf("停止应认领 pending 文本: %q", msg.Text)
	}
	for len(queue) > 0 {
		(<-queue)()
	}
	if strings.Count(msg.Text, "已生成尾巴") != 1 {
		t.Fatalf("队列 apply 不应重复落账: %q", msg.Text)
	}
}

// 快照隔离:深拷贝后改原对象全部可变字段,快照 marshal
// 不变(后台 marshal 与 UI 并发安全的前提)。
func TestStateSnapshotDeepCopyIsolation(t *testing.T) {
	ro := true
	msg := &Message{
		ID: 3, Role: RoleAssistant, Text: "正文", Streaming: true,
		Tools: []*ToolCall{{ID: "t1", Name: "write_file", Args: "{}",
			Tags: []string{"write"}, ReadOnly: &ro,
			Images: []ImageAttachment{{Path: "a.png"}}}},
		Images: []ImageAttachment{{Path: "b.png"}},
		Parts:  []Part{{Kind: PartText, Text: "正文"}},
		Review: &ReviewInfo{Action: "remember", Kinds: []string{"结论"}},
		Brief: &TaskBrief{Goal: "目标",
			Deliverables: []BriefItem{{ID: "D1", Text: "交付"}},
			Boundaries:   []string{"边界"},
			Amendments:   []BriefAmendment{{ID: "D2", Text: "修订"}}},
		Report: &ExecReport{Conclusion: "结论", Changes: []string{"x.go"},
			Checks: []BriefCheck{{ID: "D1", Text: "交付", Done: true}},
			Extra:  []ReportSection{{PluginID: "p", Lines: []string{"行"}}}},
		Recovery:  &RunRecovery{State: "recoverable", LastStep: "步"},
		Usage:     &Usage{InputTokens: 10},
		PlanSteps: []TodoStep{{ID: "s1", Content: "步", BriefRefs: []string{"D1"}}},
		Compact: &CompactInfo{State: CompactDone, OlderIDs: []int{1},
			Original: []*Message{{ID: 1, Role: RoleUser, Text: "原文",
				Parts: []Part{{Kind: PartText, Text: "原文"}}}}},
	}
	sess := &Session{ID: 1, BotID: 1, Title: "会话",
		Messages: []*Message{msg},
		UserSent: []UserSentRecord{{ID: 9, Text: "发送", Route: "已送达"}},
		Todo: &Todo{Title: "计划", Steps: []TodoStep{
			{ID: "s1", Content: "步", BriefRefs: []string{"D1"}}}},
		Usage: &Usage{InputTokens: 5},
	}
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "机器人",
			Env:             map[string]string{"K": "V"},
			PluginOverrides: map[string]bool{"p": true}}},
		Sessions: []*Session{sess}, ActiveID: 1, nextID: 10,
		Inbox: []*InboxEntry{{ID: 7, Key: "k", Title: "里程碑"}},
	}
	snap := a.snapshotState()
	before, err := marshalSavedState(snap)
	if err != nil {
		t.Fatal(err)
	}
	// 全面改原对象。
	a.Bots[0].Name = "改名"
	a.Bots[0].Env["K"] = "改"
	a.Bots[0].PluginOverrides["p"] = false
	sess.Title = "改题"
	sess.UserSent[0].Route = "改道"
	sess.Todo.Steps[0].Content = "改步"
	sess.Todo.Steps[0].BriefRefs[0] = "改"
	sess.Usage.InputTokens = 99
	msg.Text = "改文"
	msg.Tools[0].Args = "改"
	msg.Tools[0].Tags[0] = "改"
	*msg.Tools[0].ReadOnly = false
	msg.Tools[0].Images[0].Path = "改.png"
	msg.Images[0].Path = "改.png"
	msg.Parts[0].Text = "改"
	msg.Review.Kinds[0] = "改"
	msg.Brief.Deliverables[0].Text = "改"
	msg.Brief.Boundaries[0] = "改"
	msg.Brief.Amendments[0].Text = "改"
	msg.Report.Changes[0] = "改"
	msg.Report.Checks[0].Done = false
	msg.Report.Extra[0].Lines[0] = "改"
	msg.Recovery.LastStep = "改"
	msg.Usage.InputTokens = 99
	msg.PlanSteps[0].BriefRefs[0] = "改"
	msg.Compact.OlderIDs[0] = 99
	msg.Compact.Original[0].Text = "改原文"
	msg.Compact.Original[0].Parts[0].Text = "改"
	a.Inbox[0].Title = "改"
	after, err := marshalSavedState(snap)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("快照被原对象改动污染:\nbefore=%s\nafter=%s", before, after)
	}
}

// 后台落盘:flushPersistAsync 后 state 文件最终出现且内容
// 为快照时刻状态;.bak 节流口径。
func TestPersistAsyncBackgroundAndBakThrottle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	defer SetStatePath(path)()
	a, sess, _, _ := streamFixture(t)
	sess.Title = "后台落盘"
	a.persistMu.Lock()
	a.persistDirty = true
	a.persistMu.Unlock()
	a.flushPersistAsync()
	deadline := time.Now().Add(5 * time.Second)
	var data []byte
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			data = b
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(string(data), "后台落盘") {
		t.Fatalf("后台落盘内容不对: %s", data)
	}

	// .bak 节流:强制备份后窗口内异步写不刷新 .bak,
	// 强制写才刷新(独立路径,与上面异步落盘隔离)。
	path = filepath.Join(dir, "state2.json")
	defer SetStatePath(path)()
	b := &App{}
	write := func(gen int64, body string, force bool) {
		t.Helper()
		if err := b.writeStateBytes(gen, []byte(body), force); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) string {
		raw, _ := os.ReadFile(p)
		return string(raw)
	}
	write(1, "A", true)  // 无旧文件:.bak 不生成,节流计时开始
	write(2, "B", false) // 窗口内:.bak 仍不生成
	if got := read(path + ".bak"); got != "" {
		t.Fatalf("节流窗口内不应写 .bak,实际 %q", got)
	}
	write(3, "C", true) // 强制:.bak=B
	if got := read(path + ".bak"); got != "B" {
		t.Fatalf("强制备份 .bak 应为 B,实际 %q", got)
	}
	write(4, "D", false) // 窗口内:.bak 保持 B
	if got := read(path + ".bak"); got != "B" || read(path) != "D" {
		t.Fatalf("节流口径不对 bak=%q main=%q", got, read(path))
	}
}

// fsync 批量计数:工具完成/收尾/信箱成对迁移各一次,
// route 延后不立即 fsync、被 ack 覆盖。
func TestFsyncBatchCounts(t *testing.T) {
	a, sess, msg, _ := streamFixture(t)
	a.mailboxLive = true
	count := func(fn func()) int64 {
		before := fsyncCount.Load()
		fn()
		return fsyncCount.Load() - before
	}
	// 预热 run 日志文件(建文件含目录 fsync,不计入)。
	a.recordRunStart(sess, msg, "做事", 0)
	if n := count(func() {
		a.recordRunTool(sess, msg, &ToolCall{ID: "t1", Name: "write_file",
			State: ToolDone, Args: `{"path":"x.go"}`})
	}); n != 1 {
		t.Fatalf("工具完成 event+checkpoint 应 1 次 fsync,实际 %d", n)
	}
	msg.Report = &ExecReport{Artifacts: []string{"a.md", "b.md"}}
	if n := count(func() { a.recordRunEnd(sess, msg, RunDone, "") }); n != 1 {
		t.Fatalf("收尾 report+2 artifact+end 应 1 次 fsync,实际 %d", n)
	}

	enqueue := func(dedupe, coalesce string) *MailboxEnvelope {
		t.Helper()
		env, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: MailboxUserMessage, Queue: MailboxQueueMain,
			DedupeKey: dedupe, CoalesceKey: coalesce,
			To:      MailboxParty{Kind: "main", BotID: 1, SessionID: 1},
			Payload: MailboxPayload{Text: "消息", Proj: "usersent"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return env
	}
	// 入队+coalesce 旧条 dead 同批一次。
	old := enqueue("k1", "prog")
	var fresh *MailboxEnvelope
	if n := count(func() { fresh = enqueue("k2", "prog") }); n != 1 {
		t.Fatalf("入队+coalesce 应 1 次 fsync,实际 %d", n)
	}
	if got := a.mailboxEnvelopeByID(1, old.ID); got == nil ||
		got.State != MailboxDead {
		t.Fatalf("coalesce 旧条应 dead: %+v", got)
	}
	// route 延后:不立即 fsync;ack 同步 fsync 顺带覆盖。
	if n := count(func() {
		a.mailboxSetRoute(1, fresh.ID, "已送达", "已送达")
	}); n != 0 {
		t.Fatalf("route 应延后 fsync,实际立即 %d 次", n)
	}
	if n := count(func() { a.MailboxAck(1, fresh.ID, "已送达") }); n != 1 {
		t.Fatalf("ack 应 1 次 fsync,实际 %d", n)
	}
	// ack+retire 成对一次。
	third := enqueue("k3", "")
	if n := count(func() {
		a.mailboxAckRetire(1, third.ID, "已送达", "变真气泡")
	}); n != 1 {
		t.Fatalf("ack+retire 应 1 次 fsync,实际 %d", n)
	}
	// queue+release 成对一次(先 claim)。
	fourth := enqueue("k4", "")
	if !a.mailboxClaimByID(1, fourth.ID) {
		t.Fatal("claim 应成功")
	}
	if n := count(func() {
		a.mailboxQueueRelease(1, fourth.ID, "", "排队中")
	}); n != 1 {
		t.Fatalf("queue+release 应 1 次 fsync,实际 %d", n)
	}
	if got := a.mailboxEnvelopeByID(1, fourth.ID); got == nil ||
		got.State != MailboxPending || !got.Payload.Queued {
		t.Fatalf("queue+release 后应 pending+Queued: %+v", got)
	}
}
