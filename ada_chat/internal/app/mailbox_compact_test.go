package app

// 卡顿修复批 3（信箱）验收：pending 索引/增量计数与全量
// 扫描对拍、帧 wake 脏标记与延后退避、压实保留窗与崩溃
// 恢复（.bak/.tmp）、内存淘汰、队列视图缓存命中零复制。

import (
	"errors"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"
)

// TestMailboxIndexConsistency 随机迁移序列后增量计数/
// pending 索引/coalesce 索引/queued 计数与全量扫描对拍。
func TestMailboxIndexConsistency(t *testing.T) {
	a, _ := mailboxTestApp(t)
	a.mailboxLive = false // 内存信箱：只验索引语义
	rng := rand.New(rand.NewSource(42))
	kinds := []string{MailboxUserMessage, MailboxSubagentPlan,
		MailboxSubagentDone, MailboxSteer, MailboxBotWait,
		MailboxSystemNotice, MailboxBusInbox}
	var ids []string
	for i := 0; i < 600; i++ {
		switch rng.Intn(5) {
		case 0, 1: // 入队
			kind := kinds[rng.Intn(len(kinds))]
			env := MailboxEnvelope{
				BotID: 1, Kind: kind, Queue: MailboxQueueMain,
				To:     MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
				Coords: MailboxCoords{SessionID: 10},
				Payload: MailboxPayload{
					Text: "x", Proj: "main",
					Queued: rng.Intn(4) == 0,
				},
			}
			if kind == MailboxSteer {
				env.Queue = MailboxQueueSubagent
				env.Payload.Proj = "usersent"
				env.Payload.Queued = false
			}
			if kind == MailboxSystemNotice {
				env.Payload.Proj = ""
				env.Payload.LegacyKind = "context"
			}
			if rng.Intn(3) == 0 {
				env.CoalesceKey = "plan:10:t1:main"
			}
			got, _, err := a.MailboxEnqueue(env)
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, got.ID)
		default: // 随机迁移
			if len(ids) == 0 {
				continue
			}
			id := ids[rng.Intn(len(ids))]
			switch rng.Intn(5) {
			case 0:
				a.mailboxClaimByID(1, id)
			case 1:
				a.MailboxAck(1, id, "已送达")
			case 2:
				a.MailboxRelease(1, id, "重试")
			case 3:
				a.MailboxDead(1, id, "coalesced:进度只留最新")
			case 4:
				a.mailboxMarkQueued(1, id, "", "排队中")
			}
		}
	}
	// 对拍：计数 vs 全量扫描。
	envs := a.mailboxEnvelopes(1)
	var want MailboxStats
	wantQueued := 0
	var wantPending []string
	for _, env := range envs {
		switch env.State {
		case MailboxPending:
			want.Pending++
			wantPending = append(wantPending, env.ID)
		case MailboxClaimed:
			want.Claimed++
		case MailboxAcked:
			want.Acked++
		case MailboxDead:
			want.Dead++
			if strings.HasPrefix(env.DeadReason, "coalesced") {
				want.DroppedProgress++
			}
		}
		if isQueuedEnv(env) && env.To.SessionID == 10 {
			wantQueued++
		}
	}
	if got := a.MailboxStats(1); got != want {
		t.Fatalf("增量计数与全量扫描不一致: got %+v want %+v", got, want)
	}
	if got := a.queuedCount(a.Sessions[0]); got != wantQueued {
		t.Fatalf("queued 计数不一致: got %d want %d", got, wantQueued)
	}
	// pending 索引 seq 序与日志序过滤一致（含 release 回队）。
	gotPending := a.mailboxPendingScan(1, nil)
	if len(gotPending) != len(wantPending) {
		t.Fatalf("pending 索引条数不一致: got %d want %d", len(gotPending), len(wantPending))
	}
	for i := range wantPending {
		if gotPending[i].ID != wantPending[i] {
			t.Fatalf("pending 索引序不一致 at %d: got %s want %s", i, gotPending[i].ID, wantPending[i])
		}
	}
	// wake 脏计数与分类扫描对拍。
	counts := a.mailboxWakeCounts(1)
	var child, sys, wake, wait int
	for _, env := range envs {
		if env.State != MailboxPending {
			continue
		}
		c := classifyMailboxEnv(&env)
		if c.child {
			child++
		}
		if c.sessionSys {
			sys++
		}
		if c.wakeNote {
			wake++
		}
		if c.wait {
			wait++
		}
	}
	if counts.child != child || counts.sessionSys != sys ||
		counts.wakeNote != wake || counts.wait != wait {
		t.Fatalf("wake 脏计数不一致: got %+v want child=%d sys=%d wake=%d wait=%d",
			counts, child, sys, wake, wait)
	}
}

// TestMailboxCompactionRetention 压实保留窗：pending/
// claimed 全留、近窗墓碑留、过期终态丢、dead 可重试用户
// 发送不论年龄留；重启恢复一致、seq 不复用、dedupe 窗口。
func TestMailboxCompactionRetention(t *testing.T) {
	a, now := mailboxTestApp(t)
	enq := func(kind, proj, dedupe string) *MailboxEnvelope {
		env, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: kind, Queue: MailboxQueueMain,
			To:        MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
			Coords:    MailboxCoords{SessionID: 10},
			DedupeKey: dedupe,
			Payload:   MailboxPayload{Text: kind + dedupe, Proj: proj},
		})
		if err != nil {
			t.Fatal(err)
		}
		return env
	}
	// 旧（30 天前）：acked/dead 过期应丢；pending/claimed 留；
	// dead 可重试 usersent 留；dead withdrawn usersent 丢。
	oldAcked := enq(MailboxSubagentDone, "main", "old-acked")
	a.MailboxAck(1, oldAcked.ID, "已送达")
	oldDead := enq(MailboxSubagentPlan, "main", "old-dead")
	a.MailboxDead(1, oldDead.ID, "coalesced:进度只留最新")
	oldPending := enq(MailboxSubagentDone, "main", "old-pending")
	oldClaimed := enq(MailboxSubagentDone, "main", "old-claimed")
	if !a.mailboxClaimByID(1, oldClaimed.ID) {
		t.Fatal("claim 应成功")
	}
	oldRetry := enq(MailboxSteer, "usersent", "old-retry")
	a.MailboxDead(1, oldRetry.ID, "目标不存在，未送达")
	oldWithdrawn := enq(MailboxUserMessage, "usersent", "old-withdrawn")
	a.MailboxDead(1, oldWithdrawn.ID, "withdrawn:用户撤回未消费消息")

	*now = now.Add(30 * 24 * time.Hour)
	recentAcked := enq(MailboxSubagentDone, "main", "recent-acked")
	a.MailboxAck(1, recentAcked.ID, "已送达")

	a.mailboxMu.Lock()
	box := a.ensureMailboxLoadedLocked(1)
	done, err := a.compactMailboxLocked(1, box, false)
	a.mailboxMu.Unlock()
	if err != nil || !done {
		t.Fatalf("压实应执行: done=%v err=%v", done, err)
	}
	if !fileExists(a.MailboxPath(1) + ".bak") {
		t.Fatal("旧日志应留 .bak 一份")
	}
	for id, want := range map[string]bool{
		oldAcked.ID: false, oldDead.ID: false, oldWithdrawn.ID: false,
		oldPending.ID: true, oldClaimed.ID: true, oldRetry.ID: true,
		recentAcked.ID: true,
	} {
		if got := a.mailboxEnvelopeByID(1, id) != nil; got != want {
			t.Fatalf("压实保留判定 wrong id=%s got=%v want=%v", id, got, want)
		}
	}
	// 重启恢复：保留集一致，claimed 原样（对账回收不在此验）。
	b := crashRestart(a, nil)
	b.Prefs.HomeRoot = a.Prefs.HomeRoot
	b.nowFn = a.nowFn
	st := b.MailboxStats(1)
	if st.Pending != 1 || st.Claimed != 1 || st.Acked != 1 || st.Dead != 1 {
		t.Fatalf("压实后重启计数 wrong: %+v", st)
	}
	if env := b.mailboxEnvelopeByID(1, oldClaimed.ID); env == nil ||
		env.State != MailboxClaimed || env.Attempts != 1 {
		t.Fatalf("claimed 应原样保留: %+v", env)
	}
	// seq 不复用：新入队 id 不撞历史。
	fresh, deduped, err := b.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxSubagentDone, Queue: MailboxQueueMain,
		To:        MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
		DedupeKey: "old-acked", // 窗外 dedupe 已丢，按新消息受理
		Payload:   MailboxPayload{Text: "重投", Proj: "main"},
	})
	if err != nil || deduped {
		t.Fatalf("窗外 dedupe 应按新受理: deduped=%v err=%v", deduped, err)
	}
	if fresh.ID == oldAcked.ID || fresh.Seq <= recentAcked.Seq {
		t.Fatalf("seq/id 不应复用: fresh=%+v", fresh)
	}
	// 窗内 dedupe 仍去重。
	if _, deduped, err := b.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxSubagentDone, Queue: MailboxQueueMain,
		To:        MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
		DedupeKey: "recent-acked",
		Payload:   MailboxPayload{Text: "重投", Proj: "main"},
	}); err != nil || !deduped {
		t.Fatalf("窗内 dedupe 应命中: deduped=%v err=%v", deduped, err)
	}
}

// TestMailboxCompactionCrashRecovery 压实 rename 各崩溃点：
// 主日志缺失认 .bak 并重写主日志；.tmp 残留不读清掉；
// 只剩 .tmp 时认 .tmp。
func TestMailboxCompactionCrashRecovery(t *testing.T) {
	a, _ := mailboxTestApp(t)
	env, _, err := a.MailboxEnqueue(MailboxEnvelope{
		BotID: 1, Kind: MailboxSubagentDone, Queue: MailboxQueueMain,
		To:      MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
		Payload: MailboxPayload{Text: "待消费", Proj: "main"},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := a.MailboxPath(1)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	restart := func() *App {
		b := crashRestart(a, nil)
		b.Prefs.HomeRoot = a.Prefs.HomeRoot
		b.nowFn = a.nowFn
		return b
	}
	// 崩溃点 1：主日志已改名 .bak、tmp 未改名（主缺失）。
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".tmp", []byte("半截"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := restart()
	if got := b.mailboxEnvelopeByID(1, env.ID); got == nil || got.State != MailboxPending {
		t.Fatalf(".bak 恢复 pending 应在: %+v", got)
	}
	if !fileExists(path) {
		t.Fatal("恢复后主日志应重写落回")
	}
	// 崩溃点 2：主日志在、.tmp 是未完成压实残留。
	if err := os.WriteFile(path+".tmp", []byte("垃圾"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := restart()
	if got := c.mailboxEnvelopeByID(1, env.ID); got == nil {
		t.Fatal("主日志在时应认主日志")
	}
	if fileExists(path + ".tmp") {
		t.Fatal(".tmp 残留应清掉")
	}
	// 崩溃点 3：只剩 .tmp（完整保留集）。
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path + ".bak")
	if err := os.WriteFile(path+".tmp", raw, 0o600); err != nil {
		t.Fatal(err)
	}
	d := restart()
	if got := d.mailboxEnvelopeByID(1, env.ID); got == nil || got.State != MailboxPending {
		t.Fatalf(".tmp 恢复 pending 应在: %+v", got)
	}
	if !fileExists(path) {
		t.Fatal(".tmp 恢复后主日志应重写落回")
	}
}

// TestMailboxStartupCompactionThreshold 启动超阈值自动
// 压实：旧日志大、重放后只剩保留窗，.bak 留旧日志。
func TestMailboxStartupCompactionThreshold(t *testing.T) {
	oldLines := mailboxCompactLines
	mailboxCompactLines = 10
	t.Cleanup(func() { mailboxCompactLines = oldLines })

	a, now := mailboxTestApp(t)
	for i := 0; i < 20; i++ {
		env, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: MailboxSubagentDone, Queue: MailboxQueueMain,
			To:      MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
			Payload: MailboxPayload{Text: "旧完成", Proj: "main"},
		})
		if err != nil {
			t.Fatal(err)
		}
		a.MailboxAck(1, env.ID, "已送达")
	}
	*now = now.Add(30 * 24 * time.Hour)
	b := crashRestart(a, nil)
	b.Prefs.HomeRoot = a.Prefs.HomeRoot
	b.nowFn = a.nowFn
	if st := b.MailboxStats(1); st.Acked != 0 {
		t.Fatalf("启动压实后过期 acked 应清: %+v", st)
	}
	if !fileExists(b.MailboxPath(1) + ".bak") {
		t.Fatal("启动压实应留 .bak")
	}
	data, err := os.ReadFile(b.MailboxPath(1))
	if err != nil || !strings.Contains(string(data), `"compact"`) {
		t.Fatalf("新日志应带 compact meta 行: err=%v data=%s", err, data)
	}
}

// TestMailboxMemoryPrune 运行期内存淘汰：过期终态裁剪、
// pending 不裁、计数同步。
func TestMailboxMemoryPrune(t *testing.T) {
	oldPrune := mailboxPruneTerminal
	mailboxPruneTerminal = 10
	t.Cleanup(func() { mailboxPruneTerminal = oldPrune })

	a, now := mailboxTestApp(t)
	a.mailboxLive = false
	var pendingID string
	for i := 0; i < 50; i++ {
		env, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: MailboxSubagentDone, Queue: MailboxQueueMain,
			To:      MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
			Payload: MailboxPayload{Text: "完成", Proj: "main"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			pendingID = env.ID
			continue
		}
		a.MailboxAck(1, env.ID, "已送达")
	}
	if st := a.MailboxStats(1); st.Acked != 49 {
		t.Fatalf("保留窗内不应淘汰: %+v", st)
	}
	*now = now.Add(30 * 24 * time.Hour)
	// 新增终态触发淘汰检查：过期 acked 全裁，pending 留。
	for i := 0; i < 15; i++ {
		env, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: MailboxSubagentDone, Queue: MailboxQueueMain,
			To:      MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
			Payload: MailboxPayload{Text: "新完成", Proj: "main"},
		})
		if err != nil {
			t.Fatal(err)
		}
		a.MailboxAck(1, env.ID, "已送达")
	}
	st := a.MailboxStats(1)
	if st.Acked != 15 || st.Pending != 1 {
		t.Fatalf("淘汰后计数 wrong: %+v", st)
	}
	if a.mailboxEnvelopeByID(1, pendingID) == nil {
		t.Fatal("pending 不应被淘汰")
	}
}

// TestMailboxDeferredFrameWakeBackoff 延后指令帧 wake 退
// 避：退避内帧 wake 不再 claim/release（seq 不涨），事件
// wake 立即重试。
func TestMailboxDeferredFrameWakeBackoff(t *testing.T) {
	card := asyncCard("t1", "前端分析")
	card.State, card.LiveSubagent = ToolDone, false
	eng := &silentContinueSteerEngine{fakeSteerEngine: fakeSteerEngine{
		steerErr: errors.New("EINVAL: subagent: 该子代理不在运行中，消息未送达")}}
	a, _ := childTestApp(t, eng, card)
	if err := a.ContinueSubagent(10, 2, "t1", "第一条"); err != nil {
		t.Fatal(err)
	}
	if err := a.ContinueSubagent(10, 2, "t1", "第二条"); err != nil {
		t.Fatalf("延后应受理: %v", err)
	}
	seq := a.mailboxSeq(1)
	for i := 0; i < 5; i++ {
		a.WakeMailboxConsumersFrame()
	}
	if got := a.mailboxSeq(1); got != seq {
		t.Fatalf("退避内帧 wake 不应重试 claim/release: seq %d -> %d", seq, got)
	}
	a.WakeMailboxConsumers() // 事件 wake 立即重试（仍延后）
	if got := a.mailboxSeq(1); got <= seq {
		t.Fatalf("事件 wake 应立即重试: seq %d -> %d", seq, got)
	}
	// 目标结束 wake 后自动续派（语义不回归）。
	eng.done("第一条结论", nil)
	if len(eng.started) != 2 || eng.started[1] != "第二条" {
		t.Fatalf("结束 wake 应自动续派: %v", eng.started)
	}
}

// TestMailboxFramePathsNoHistoryCopy 大历史在场时帧路径
// 零/近零分配：Wake 帧版、队列视图缓存命中、HasQueued。
func TestMailboxFramePathsNoHistoryCopy(t *testing.T) {
	a, _ := mailboxTestApp(t)
	a.mailboxLive = false
	a.Engine = &recordingBotEngine{}
	a.Prefs.InboxNotifyOff = true
	for i := 0; i < 2000; i++ {
		env, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: MailboxSubagentDone, Queue: MailboxQueueMain,
			To:      MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
			Coords:  MailboxCoords{SessionID: 10},
			Payload: MailboxPayload{Text: strings.Repeat("结论", 50), Proj: "main"},
		})
		if err != nil {
			t.Fatal(err)
		}
		a.MailboxAck(1, env.ID, "已送达")
	}
	a.mailboxLive = true
	_ = a.MailboxQueueViewOf(10) // 预热缓存
	if n := testing.AllocsPerRun(50, func() { a.WakeMailboxConsumersFrame() }); n > 1 {
		t.Fatalf("帧 wake 应近零分配: %v allocs/run", n)
	}
	if n := testing.AllocsPerRun(50, func() { _ = a.MailboxQueueViewOf(10) }); n > 1 {
		t.Fatalf("队列视图缓存命中应近零分配: %v allocs/run", n)
	}
	if n := testing.AllocsPerRun(50, func() { _ = a.HasQueued(10) }); n > 1 {
		t.Fatalf("HasQueued 应近零分配: %v allocs/run", n)
	}
	if n := testing.AllocsPerRun(50, func() { _ = a.WaitingNames(1) }); n > 1 {
		t.Fatalf("WaitingNames 无等待应近零分配: %v allocs/run", n)
	}
}
