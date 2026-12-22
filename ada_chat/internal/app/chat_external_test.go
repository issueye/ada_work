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
	if len(eng.sends) != 1 || eng.sends[0] != "你好呀" {
		t.Fatalf("应把去掉首尾空白的文本交给引擎: %v", eng.sends)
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
	if !res.Queued || len(s.Queue) != 1 || s.Queue[0] != "排队消息" {
		t.Fatalf("忙时应进队列: res=%+v queue=%v", res, s.Queue)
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
