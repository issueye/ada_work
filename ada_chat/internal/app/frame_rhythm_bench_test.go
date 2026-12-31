package app

// 卡顿修复批 4(帧节奏)基准:流式长回复攒批、state
// 快照(UI 成本)/后台 marshal、工具与信箱 fsync 批量。
// 改前同口径(临时基准实测):流式 2000 chunk/150KB
// 107.8ms/314MB/2000 applies;10.19MB marshal UI 线程
// 17.6ms;工具完成(2 fsync)17.8ms;ack+retire(2 fsync)
// 19.9ms。本机 fsync 约 9ms/次,绝对值随盘而变,看次数。

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// BenchmarkStreamDeltaLongReplyBatched 量攒批后长回复
// 落账总成本:2000 chunk 按 75ms 窗口模拟(约 19 chunk/
// 窗,150KB 约 8 秒流完),每窗一次 flush apply。
func BenchmarkStreamDeltaLongReplyBatched(b *testing.B) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "b"}}}
	now := time.Now()
	id := 0
	for s := 0; s < 20; s++ {
		sess := &Session{ID: s + 1, BotID: 1, Updated: now}
		for i := 0; i < 100; i++ {
			id++
			sess.Messages = append(sess.Messages, &Message{ID: id, Role: RoleAssistant, At: now, Text: "历史回复内容,已完成。"})
		}
		a.Sessions = append(a.Sessions, sess)
	}
	id++
	turn := id
	msg := &Message{ID: turn, Role: RoleAssistant, At: now, Streaming: true}
	a.Sessions[19].Messages = append(a.Sessions[19].Messages, msg)
	applies := 0
	a.dispatch = func(fn func()) { applies++; fn() }
	chunk := strings.Repeat("流式增量文本片段,", 3) // 75B
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		b.StopTimer()
		msg.Text, msg.Parts, msg.Streaming = "", nil, true
		applies = 0
		b.StartTimer()
		for i := 0; i < 2000; i++ {
			a.BotDelta(1, turn, chunk)
			if i%19 == 18 {
				a.flushStreamBatch()
			}
		}
		a.flushStreamBatch()
		b.StopTimer()
		if len(msg.Text) != 2000*len(chunk) {
			b.Fatalf("text len %d", len(msg.Text))
		}
		b.ReportMetric(float64(applies), "applies/op")
		b.StartTimer()
	}
}

func benchStateApp(b *testing.B) *App {
	b.Helper()
	a := &App{Bots: []*Bot{{ID: 1, Name: "b"}}}
	now := time.Now()
	text := strings.Repeat("会话正文内容用于撑大状态文件体积。", 24) // ~1KB
	id := 0
	for s := 0; s < 40; s++ {
		sess := &Session{ID: s + 1, BotID: 1, Updated: now}
		for i := 0; i < 100; i++ {
			id++
			sess.Messages = append(sess.Messages, &Message{ID: id, Role: RoleAssistant, At: now, Text: text,
				Parts: []Part{{Kind: PartText, Text: text}}})
		}
		a.Sessions = append(a.Sessions, sess)
	}
	return a
}

// BenchmarkStateSnapshot10MB 量 UI 线程深拷贝快照成本
// (批4 后 UI 只付这一份,marshal 在后台)。
func BenchmarkStateSnapshot10MB(b *testing.B) {
	a := benchStateApp(b)
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		_ = a.snapshotState()
	}
}

// BenchmarkStateMarshal10MB 量整份 marshal(批4 后在
// 后台 goroutine,不打帧;与改前 UI 线程同口径对比)。
func BenchmarkStateMarshal10MB(b *testing.B) {
	a := benchStateApp(b)
	snap := a.snapshotState()
	data, err := marshalSavedState(snap)
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("state bytes=%d", len(data))
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if _, err := marshalSavedState(snap); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRunToolDone 量工具完成落 run 日志(批4 后
// event+checkpoint 一次 fsync)。
func BenchmarkRunToolDone(b *testing.B) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "b"}}}
	a.Prefs.HomeRoot = b.TempDir()
	sess := &Session{ID: 10, BotID: 1}
	msg := &Message{ID: 100, Role: RoleAssistant, Streaming: true}
	sess.Messages = append(sess.Messages, msg)
	a.Sessions = append(a.Sessions, sess)
	a.recordRunStart(sess, msg, "做事", 0)
	before := fsyncCount.Load()
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		call := &ToolCall{ID: fmt.Sprintf("call-%d", n), Name: "write_file", State: ToolDone, Args: `{"path":"x.go"}`}
		a.recordRunTool(sess, msg, call)
	}
	b.StopTimer()
	b.ReportMetric(float64(fsyncCount.Load()-before)/float64(b.N), "syncs/op")
}

// BenchmarkMailboxAckRetire 量信箱 ack+retire(批4 后
// 同批一次 fsync)。
func BenchmarkMailboxAckRetire(b *testing.B) {
	a := &App{Bots: []*Bot{{ID: 1, Name: "b"}}, mailboxBoot: "boot-bench"}
	a.Prefs.HomeRoot = b.TempDir()
	a.Sessions = append(a.Sessions, &Session{ID: 10, BotID: 1, Kind: SessionKindMain})
	a.mailboxLive = true
	ids := make([]string, 0, b.N)
	for n := 0; n < b.N; n++ {
		env, _, err := a.MailboxEnqueue(MailboxEnvelope{
			BotID: 1, Kind: MailboxUserMessage, Queue: MailboxQueueMain,
			DedupeKey: fmt.Sprintf("bench-ack-%d", n),
			To:        MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
			Payload:   MailboxPayload{Text: "消息", Proj: "usersent"},
		})
		if err != nil {
			b.Fatal(err)
		}
		ids = append(ids, env.ID)
	}
	before := fsyncCount.Load()
	b.ReportAllocs()
	b.ResetTimer()
	for _, id := range ids {
		a.mailboxAckRetire(1, id, "已送达", "变真气泡")
	}
	b.StopTimer()
	b.ReportMetric(float64(fsyncCount.Load()-before)/float64(b.N), "syncs/op")
}
