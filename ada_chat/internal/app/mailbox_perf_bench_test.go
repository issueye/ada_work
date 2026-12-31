package app

// 卡顿修复批 3（信箱）基准：大信箱场景——每机器人数千
// acked/dead 历史 + 少量 pending 时的帧成本（Wake/侧栏
// 等待名/队列视图缓存判定/HasQueued/Stats）、入队成本与
// 启动重放成本。改前改后同口径对比。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// benchMailboxApp 造 bots 个机器人、每机器人 terminal 条
// 已终态历史（acked 主队列 note/dead 计划/acked 用户发送
// 混合）+ 少量 pending（排队用户消息 + bot.wait）的夹具。
// 内存信箱播种后翻 mailboxLive（box 已加载不读盘），帧
// 路径与生产一致；Engine 为记录型假引擎。
func benchMailboxApp(b *testing.B, bots, terminal int) *App {
	b.Helper()
	a := &App{nextID: 100000, Engine: &recordingBotEngine{},
		mailboxBoot: "boot-bench"}
	a.Prefs.HomeRoot = b.TempDir()
	a.Prefs.InboxNotifyOff = true
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	a.nowFn = func() time.Time { return now }
	text := strings.Repeat("子代理结论首句与核对材料摘要。", 12)
	for bot := 1; bot <= bots; bot++ {
		a.Bots = append(a.Bots, &Bot{ID: bot, Name: fmt.Sprintf("机器人%d", bot)})
		sessID := bot * 10
		a.Sessions = append(a.Sessions, &Session{
			ID: sessID, BotID: bot, Title: "主会话",
			Kind: SessionKindMain, ExecMode: ExecModeRobot, Updated: now,
		})
		for i := 0; i < terminal; i++ {
			kind, proj, queue := MailboxSubagentDone, "main", MailboxQueueMain
			switch i % 3 {
			case 1:
				kind, proj = MailboxSubagentPlan, "main"
			case 2:
				kind, proj, queue = MailboxUserMessage, "usersent", MailboxQueueMain
			}
			env, _, err := a.MailboxEnqueue(MailboxEnvelope{
				BotID: bot, Kind: kind, Queue: queue,
				From:      MailboxParty{Kind: "subagent", BotID: bot, SessionID: sessID, Turn: i, ToolID: fmt.Sprintf("t%d", i)},
				To:        MailboxParty{Kind: "main", BotID: bot, SessionID: sessID},
				Coords:    MailboxCoords{SessionID: sessID, Turn: i, ToolID: fmt.Sprintf("t%d", i)},
				DedupeKey: fmt.Sprintf("bench:%d:%d", bot, i),
				Payload:   MailboxPayload{Text: text, Proj: proj},
			})
			if err != nil {
				b.Fatal(err)
			}
			if i%3 == 1 {
				a.MailboxDead(bot, env.ID, "coalesced:进度只留最新")
			} else {
				a.MailboxAck(bot, env.ID, "已送达")
			}
		}
		// 少量 pending：一条排队用户消息 + 一条 bot.wait。
		if _, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: bot, Kind: MailboxUserMessage, Queue: MailboxQueueMain,
			From:    MailboxParty{Kind: "user", BotID: bot, SessionID: sessID},
			To:      MailboxParty{Kind: "main", BotID: bot, SessionID: sessID},
			Coords:  MailboxCoords{SessionID: sessID},
			Payload: MailboxPayload{Text: "排队中的消息", Proj: "usersent", Queued: true},
		}); err != nil {
			b.Fatal(err)
		}
		if _, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: bot, Kind: MailboxBotWait, Queue: MailboxQueueMain,
			From:    MailboxParty{Kind: "main", BotID: bot, SessionID: sessID},
			To:      MailboxParty{Kind: "main", BotID: bot%bots + 1, SessionID: (bot%bots + 1) * 10, Turn: 1},
			Payload: MailboxPayload{Text: "等结果", ExpiresAt: now.Add(time.Hour)},
		}); err != nil {
			b.Fatal(err)
		}
	}
	a.ActiveID = 10
	a.mailboxLive = true
	return a
}

// BenchmarkMailboxFrameWake 每帧 WakeMailboxConsumers：无
// 唤醒类 pending，只有历史 + 排队/等待 pending。
func BenchmarkMailboxFrameWake(b *testing.B) {
	a := benchMailboxApp(b, 3, 3000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.WakeMailboxConsumers()
	}
}

// BenchmarkMailboxSidebarWaits 侧栏每机器人行 WaitingNames
// （一帧全部机器人）。
func BenchmarkMailboxSidebarWaits(b *testing.B) {
	a := benchMailboxApp(b, 3, 3000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, bot := range a.Bots {
			_ = a.WaitingNames(bot.ID)
		}
	}
}

// BenchmarkMailboxQueueViewCacheHit 队列视图缓存命中帧
// （侧栏计数 + 队列弹窗同帧调用）。
func BenchmarkMailboxQueueViewCacheHit(b *testing.B) {
	a := benchMailboxApp(b, 1, 3000)
	_ = a.MailboxQueueViewOf(10) // 预热缓存
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = a.MailboxQueueViewOf(10)
	}
}

// BenchmarkMailboxQueueViewRebuild 队列视图缓存失效重建
// （信箱序号变化后一帧：入队一条再折算）。
func BenchmarkMailboxQueueViewRebuild(b *testing.B) {
	a := benchMailboxApp(b, 1, 3000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: MailboxSystemNotice, Queue: MailboxQueueMain,
			To:      MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
			Coords:  MailboxCoords{SessionID: 10},
			Payload: MailboxPayload{Text: "通知", Proj: "main"},
		})
		if err != nil {
			b.Fatal(err)
		}
		a.MailboxAck(1, env.ID, "已送达")
		_ = a.MailboxQueueViewOf(10)
	}
}

// BenchmarkMailboxHasQueued 输入框浮层留位判定（每帧）。
func BenchmarkMailboxHasQueued(b *testing.B) {
	a := benchMailboxApp(b, 1, 3000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = a.HasQueued(10)
	}
}

// BenchmarkMailboxStats 信箱计数（诊断/背压明示）。
func BenchmarkMailboxStats(b *testing.B) {
	a := benchMailboxApp(b, 1, 3000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = a.MailboxStats(1)
	}
}

// BenchmarkMailboxEnqueueCoalesce 带 coalesceKey 的进度入
// 队+ack（历史在场时入队全扫统计成本；内存信箱不含
// fsync，fsync 批量化属批 4）。
func BenchmarkMailboxEnqueueCoalesce(b *testing.B) {
	a := benchMailboxApp(b, 1, 3000)
	a.mailboxLive = false
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: MailboxSubagentPlan, Queue: MailboxQueueMain,
			To:          MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
			Coords:      MailboxCoords{SessionID: 10},
			CoalesceKey: "plan:10:t1:main",
			Payload:     MailboxPayload{Text: "计划更新", Proj: "main"},
		})
		if err != nil {
			b.Fatal(err)
		}
		a.MailboxAck(1, env.ID, "已注入")
	}
}

// benchMailboxLog 造一份 mailbox.jsonl 原始字节：envs 封
// 信封 × (enqueue+claim+ack)，时间戳为 at（压实保留窗
// 判定用）。
func benchMailboxLog(b *testing.B, envs int, at time.Time) []byte {
	b.Helper()
	var buf strings.Builder
	seq := int64(0)
	text := strings.Repeat("子代理结论首句与核对材料摘要。", 12)
	for i := 0; i < envs; i++ {
		seq++
		env := MailboxEnvelope{
			ID: fmt.Sprintf("mb1-%d", seq), Seq: seq, BotID: 1,
			Kind: MailboxSubagentDone, Queue: MailboxQueueMain,
			From:      MailboxParty{Kind: "subagent", BotID: 1, SessionID: 10, Turn: i, ToolID: fmt.Sprintf("t%d", i)},
			To:        MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
			Coords:    MailboxCoords{SessionID: 10, Turn: i, ToolID: fmt.Sprintf("t%d", i)},
			DedupeKey: fmt.Sprintf("bench:%d", i),
			Payload:   MailboxPayload{Text: text, Proj: "main"},
			State:     MailboxPending, CreatedAt: at, UpdatedAt: at,
		}
		for _, ev := range []mailboxEvent{
			{Seq: seq, TS: at, Type: "enqueue", ID: env.ID, Env: &env},
			{Seq: seq + 1, TS: at, Type: "claim", ID: env.ID, Owner: "boot-old"},
			{Seq: seq + 2, TS: at, Type: "ack", ID: env.ID, Note: "已送达"},
		} {
			data, err := json.Marshal(ev)
			if err != nil {
				b.Fatal(err)
			}
			buf.Write(data)
			buf.WriteByte('\n')
		}
		seq += 2
	}
	return []byte(buf.String())
}

// BenchmarkMailboxReplay 启动重放：8000 封已 ack 历史
// （24000 行）。每轮恢复原始日志再冷加载；批 3 后首轮
// 含阈值压实，后续启动走压实后小日志（见
// BenchmarkMailboxReplayCompacted）。
func BenchmarkMailboxReplay(b *testing.B) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	raw := benchMailboxLog(b, 8000, now.Add(-30*24*time.Hour))
	home := b.TempDir()
	dir := filepath.Join(home, "bots", "1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(dir, "mailbox.jsonl")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			b.Fatal(err)
		}
		_ = os.Remove(path + ".bak")
		a := &App{Bots: []*Bot{{ID: 1, Name: "机器人"}},
			mailboxLive: true, mailboxBoot: "boot-bench"}
		a.Prefs.HomeRoot = home
		a.nowFn = func() time.Time { return now }
		b.StartTimer()
		_ = a.MailboxStats(1)
	}
}

// BenchmarkMailboxReplayCompacted 压实后日志的启动重放：
// 只剩近窗墓碑 + pending 量级（100 封）。
func BenchmarkMailboxReplayCompacted(b *testing.B) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	raw := benchMailboxLog(b, 100, now.Add(-time.Hour))
	home := b.TempDir()
	dir := filepath.Join(home, "bots", "1")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(dir, "mailbox.jsonl")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			b.Fatal(err)
		}
		a := &App{Bots: []*Bot{{ID: 1, Name: "机器人"}},
			mailboxLive: true, mailboxBoot: "boot-bench"}
		a.Prefs.HomeRoot = home
		a.nowFn = func() time.Time { return now }
		b.StartTimer()
		_ = a.MailboxStats(1)
	}
}
