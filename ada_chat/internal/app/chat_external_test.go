package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// chatEngine 只记录发出去的文本，不真正启动进程。
type chatEngine struct {
	sends []string
}

func (f *chatEngine) Start(*Bot) error { return nil }
func (f *chatEngine) Stop(int) error   { return nil }
func (f *chatEngine) Send(_ *Bot, _ int, text string, _ int) error {
	f.sends = append(f.sends, text)
	return nil
}
func (f *chatEngine) Cancel(int, int) error                   { return nil }
func (f *chatEngine) Approve(int, string, bool, string) error { return nil }
func (f *chatEngine) Close() error                            { return nil }

// TestSendChatMessageCreatesSessionAndReadsReply 守住外部入口（宠物插件）的发送/读取链路：
// 没有会话时新建普通会话，发送后能读到用户消息与助手流式回答，结束后读到最后回复。
func TestSendChatMessageCreatesSessionAndReadsReply(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	eng := &chatEngine{}
	a := &App{Engine: eng}
	a.Bots = []*Bot{{ID: 7, Name: "小橘", State: BotRunning}}

	res, err := a.SendChatMessage(7, "  你好呀  ")
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if res.SessionID == 0 || res.BotName != "小橘" || res.Queued {
		t.Fatalf("发送结果不符: %+v", res)
	}
	// 机器人主会话发送文本 = 去首尾空白的原话 + 快速派发纪律。
	if len(eng.sends) != 1 || !strings.HasPrefix(eng.sends[0], "你好呀\n\n【主会话快速派发纪律】") {
		t.Fatalf("应把去掉首尾空白的文本(带派发纪律)交给引擎: %v", eng.sends)
	}
	s := a.SessionByID(res.SessionID)
	if s == nil || s.BotID != 7 || len(s.Messages) != 2 {
		t.Fatalf("应新建会话并写入用户消息与助手占位: %+v", s)
	}
	if s.Messages[0].Role != RoleUser || s.Messages[1].Role != RoleAssistant || !s.Messages[1].Streaming {
		t.Fatalf("消息角色/流式状态不符: %+v %+v", s.Messages[0], s.Messages[1])
	}

	turn := s.Messages[1].ID
	a.BotDelta(7, turn, "喵～我在")
	a.BotTurnDone(7, turn, "喵～我在")

	read, err := a.ReadChat(7, res.SessionID, 6)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if read.SessionID != res.SessionID || read.Running || len(read.Messages) != 2 {
		t.Fatalf("读取结果不符: %+v", read)
	}
	if read.Messages[1].Role != "assistant" || read.Messages[1].Text != "喵～我在" {
		t.Fatalf("助手回复不符: %+v", read.Messages[1])
	}
}

// TestSendChatMessageQueuesWhileBusy 守住机器人生成中时进入队列，不并发发第二轮。
func TestSendChatMessageQueuesWhileBusy(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	eng := &chatEngine{}
	a := &App{ActiveID: 1, nextID: 100, Engine: eng}
	a.Bots = []*Bot{{ID: 1, Name: "小助手", State: BotRunning}}
	s := &Session{ID: 1, BotID: 1, Title: "忙碌中", Updated: time.Now(),
		Messages: []*Message{{ID: 100, Role: RoleAssistant, Streaming: true}}}
	a.Sessions = []*Session{s}

	res, err := a.SendChatMessage(1, "排队消息")
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if !res.Queued || len(a.queuedTexts(s)) != 1 || a.queuedTexts(s)[0] != "排队消息" {
		t.Fatalf("忙时应进队列: res=%+v queue=%v", res, a.queuedTexts(s))
	}
	if len(eng.sends) != 0 {
		t.Fatalf("忙时不应立刻交给引擎: %v", eng.sends)
	}
}

func TestReadChatPreservesMarkdownNewlines(t *testing.T) {
	src := "## 结果\n\n- **列表项**\n- 行内 `code`\n\n```go\nfmt.Println(\"hi\")\n```"
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "小蓝"}},
		Sessions: []*Session{{ID: 1, BotID: 1, Messages: []*Message{{ID: 1, Role: RoleAssistant, Text: src}}}},
	}
	got, err := a.ReadChat(1, 0, 20)
	if err != nil || len(got.Messages) != 1 || got.Messages[0].Text != src {
		t.Fatalf("ReadChat 应原样保留 Markdown 空白供插件渲染: %+v err=%v", got, err)
	}
	if clipped := clipMarkdown(src, 10); clipped != string([]rune(src)[:10])+"…" {
		t.Fatalf("长 Markdown 仍应按字符裁剪: %q", clipped)
	}
}

// TestReadChatAllMergesEverySession 守住宠物跨会话读取：同一机器人下不论新旧、
// 归档还是任务会话，结果都按时间合并进来；其它机器人的会话不混入。消息带来源。
func TestReadChatAllMergesEverySession(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	now := time.Now()
	a := &App{
		Bots: []*Bot{{ID: 1, Name: "小蓝"}, {ID: 2, Name: "小橘"}},
		Sessions: []*Session{
			{ID: 1, BotID: 1, Title: "旧聊天", Updated: now.Add(-30 * time.Minute), Messages: []*Message{
				{ID: 1, Role: RoleAssistant, Text: "旧聊天答复", At: now.Add(-30 * time.Minute)},
			}},
			{ID: 2, BotID: 1, Title: "新聊天", Updated: now.Add(-10 * time.Minute), Messages: []*Message{
				{ID: 2, Role: RoleUser, Text: "新问题", At: now.Add(-20 * time.Minute)},
				{ID: 3, Role: RoleAssistant, Text: "新聊天答复", At: now.Add(-10 * time.Minute)},
			}},
			{ID: 3, BotID: 1, Title: "归档聊天", Archived: true, Updated: now.Add(-40 * time.Minute), Messages: []*Message{
				{ID: 4, Role: RoleAssistant, Text: "归档答复", At: now.Add(-40 * time.Minute)},
			}},
			{ID: 4, BotID: 1, Title: "任务 · 检查", TaskID: 8, Updated: now.Add(-5 * time.Minute), Messages: []*Message{
				{ID: 5, Role: RoleAssistant, Text: "任务答复", At: now.Add(-5 * time.Minute)},
			}},
			{ID: 5, BotID: 2, Title: "别的机器人", Updated: now, Messages: []*Message{
				{ID: 6, Role: RoleAssistant, Text: "不该混入", At: now},
			}},
		},
	}
	got, err := a.ReadChatAll(1, 3)
	if err != nil {
		t.Fatalf("跨会话读取失败: %v", err)
	}
	if got.SessionCount != 4 {
		t.Fatalf("应汇总该机器人全部 4 个会话: %+v", got)
	}
	if len(got.Messages) != 3 {
		t.Fatalf("应只取最近 3 条: %+v", got.Messages)
	}
	wantIDs := []int{2, 3, 5}
	for i, m := range got.Messages {
		if m.ID != wantIDs[i] {
			t.Fatalf("合并顺序应为按时间升序的最后 3 条 (%v): %+v", wantIDs, got.Messages)
		}
		if m.SessionID == 0 || m.SessionTitle == "" {
			t.Fatalf("跨会话消息应带来源会话: %+v", m)
		}
	}
	if got.Messages[1].Text != "新聊天答复" || got.Messages[1].SessionTitle != "新聊天" {
		t.Fatalf("新聊天结果/来源不符: %+v", got.Messages[1])
	}
	if got.Messages[2].Text != "任务答复" || got.Messages[2].SessionTitle != "任务 · 检查" {
		t.Fatalf("任务会话也应纳入所有会话: %+v", got.Messages[2])
	}
	if got.Messages[0].Role != "user" || got.Messages[0].Text != "新问题" {
		t.Fatalf("用户消息应原样纳入: %+v", got.Messages[0])
	}
	if _, err := a.ReadChatAll(99, 3); err == nil {
		t.Fatal("不存在的机器人应报错")
	}
	// 旧接口语义不变：ReadChat(…,0) 仍取最近更新的普通会话（跳过归档/任务）。
	old, err := a.ReadChat(1, 0, 20)
	if err != nil || old.SessionID != 2 {
		t.Fatalf("ReadChat(0) 兼容语义应保留: %+v err=%v", old, err)
	}
}

// TestChatResultHookPushesResultsFromAllSessions 守住「任一会话返回结果都推送」：
// 成功/失败轮结束都触发同一 hook，带机器人、会话、轮次和文本；重复收尾不重推。
func TestChatResultHookPushesResultsFromAllSessions(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := &App{Engine: &chatEngine{}}
	a.Bots = []*Bot{{ID: 1, Name: "小蓝"}}
	a.Sessions = []*Session{
		{ID: 11, BotID: 1, Title: "会话甲", Messages: []*Message{
			{ID: 101, Role: RoleAssistant, Streaming: true},
		}},
		{ID: 12, BotID: 1, Title: "会话乙", Messages: []*Message{
			{ID: 201, Role: RoleAssistant, Streaming: true},
		}},
		{ID: 13, BotID: 1, Title: "会话丙", Messages: []*Message{
			{ID: 301, Role: RoleAssistant, Streaming: true},
		}},
	}
	var got []ChatResultInfo
	a.SetChatResultHook(func(info ChatResultInfo) { got = append(got, info) })

	a.BotDelta(1, 101, "甲的答复")
	a.BotTurnDone(1, 101, "甲的答复")
	a.BotDelta(1, 201, "乙的答复")
	a.BotTurnDone(1, 201, "乙的答复")
	a.BotTurnFailed(1, 301, "连接断开")

	if len(got) != 3 {
		t.Fatalf("三个会话各有一次结果，应推送 3 次: %+v", got)
	}
	if got[0].SessionID != 11 || got[0].SessionTitle != "会话甲" || got[0].Text != "甲的答复" || got[0].Status != "done" {
		t.Fatalf("会话甲推送不符: %+v", got[0])
	}
	if got[1].SessionID != 12 || got[1].SessionTitle != "会话乙" || got[1].Text != "乙的答复" {
		t.Fatalf("会话乙推送不符: %+v", got[1])
	}
	if got[2].SessionID != 13 || got[2].Status != "failed" || !strings.Contains(got[2].Text, "连接断开") {
		t.Fatalf("失败会话也应推送最终结果: %+v", got[2])
	}
	if got[0].BotName != "小蓝" || got[0].TurnID != 101 {
		t.Fatalf("推送应带机器人名与轮次: %+v", got[0])
	}
	// 同一轮重复收尾（幂等）不得再次推送。
	a.BotTurnDone(1, 101, "甲的答复")
	if len(got) != 3 {
		t.Fatalf("同一轮重复 BotTurnDone 不应重推: %d", len(got))
	}
}

// TestReadChatPicksLatestNormalSession 守住默认读取“最近更新的普通会话”：
// 跳过归档与任务会话；指定不属于该机器人的会话要报错。
func TestReadChatPicksLatestNormalSession(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := &App{}
	a.Bots = []*Bot{{ID: 1, Name: "A"}, {ID: 2, Name: "B"}}
	now := time.Now()
	a.Sessions = []*Session{
		{ID: 1, BotID: 1, Updated: now.Add(-2 * time.Hour), Messages: []*Message{{ID: 1, Role: RoleUser, Text: "旧会话"}}},
		{ID: 2, BotID: 1, Updated: now.Add(-1 * time.Hour), Archived: true, Messages: []*Message{{ID: 2, Role: RoleUser, Text: "归档"}}},
		{ID: 3, BotID: 1, Updated: now, TaskID: 9, Messages: []*Message{{ID: 3, Role: RoleUser, Text: "任务"}}},
		{ID: 4, BotID: 1, Updated: now.Add(-time.Minute), Messages: []*Message{
			{ID: 4, Role: RoleUser, Text: "新会话"},
			{ID: 5, Role: RoleAssistant, Text: strings.Repeat("长", chatReadTextLimit+10)},
		}},
	}
	read, err := a.ReadChat(1, 0, 1)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if read.SessionID != 4 || len(read.Messages) != 1 {
		t.Fatalf("应取最新普通会话且只回最后 1 条: %+v", read)
	}
	if !strings.HasSuffix(read.Messages[0].Text, "…") {
		t.Fatalf("长文本应被裁剪: %q", read.Messages[0].Text)
	}

	if _, err := a.ReadChat(2, 1, 0); err == nil {
		t.Fatal("指定会话不属于该机器人时应报错")
	}
	if _, err := a.ReadChat(99, 0, 0); err == nil {
		t.Fatal("机器人不存在应报错")
	}
	if _, err := a.SendChatMessage(1, "   "); err == nil {
		t.Fatal("空消息应报错")
	}
	if _, err := a.SendChatMessage(99, "你好"); err == nil {
		t.Fatal("机器人不存在应报错")
	}
}
