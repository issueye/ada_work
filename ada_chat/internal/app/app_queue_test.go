package app

import (
	"path/filepath"
	"testing"
	"time"
)

// queueEngine 只记录被发出的消息,不真的起进程。
type queueEngine struct {
	sends []string
}

func (f *queueEngine) Start(*Bot) error { return nil }
func (f *queueEngine) Stop(int) error   { return nil }
func (f *queueEngine) Send(_ *Bot, _ int, text string, _ int) error {
	f.sends = append(f.sends, text)
	return nil
}
func (f *queueEngine) Cancel(int, int) error                   { return nil }
func (f *queueEngine) Approve(int, string, bool, string) error { return nil }
func (f *queueEngine) Close() error                            { return nil }

func busySession(id, botID int) *App {
	a := &App{ActiveID: id, nextID: 200, Engine: &queueEngine{}}
	a.Bots = []*Bot{{ID: botID, Name: "小助手", State: BotRunning}}
	s := &Session{ID: id, BotID: botID, Title: "队列测试", Updated: time.Now()}
	s.Messages = []*Message{{ID: 100, Role: RoleAssistant, Streaming: true}}
	a.Sessions = []*Session{s}
	return a
}

// TestSendQueuesWhileBusy 守住「生成中可以继续发送」:默认插话
// steer 注入当前轮;引擎不支持注入时明示通知后排队兜底,不丢。
func TestSendQueuesWhileBusy(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := busySession(1, 1)
	a.Draft = "排队的第一条"
	a.Send()

	if len(a.queuedTexts(a.Sessions[0])) != 1 || a.queuedTexts(a.Sessions[0])[0] != "排队的第一条" {
		t.Fatalf("忙时发送应进队列,实际 %+v", a.queuedTexts(a.Sessions[0]))
	}
	if a.Draft != "" {
		t.Fatalf("入队后草稿应清空")
	}
	if got := a.Engine.(*queueEngine).sends; len(got) != 0 {
		t.Fatalf("忙时不应立刻发出去: %v", got)
	}
	found := false
	for _, n := range a.Notices {
		if n.Title == "插话未送达当前轮" {
			found = true
		}
	}
	if !found {
		t.Fatalf("注入不支持降级排队应通知明示: %+v", a.Notices)
	}
}

// TestTurnDoneDrainsQueue 守住队列排空:这一轮结束,下一条自动发出。
func TestTurnDoneDrainsQueue(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := busySession(1, 1)
	a.Draft = "排队的第一条"
	a.Send()
	a.Draft = "排队的第二条"
	a.Send()

	a.BotTurnDone(1, 100, "第一轮完成")

	s := a.Sessions[0]
	if len(a.queuedTexts(s)) != 1 || a.queuedTexts(s)[0] != "排队的第二条" {
		t.Fatalf("应只剩第二条排队,实际 %+v", a.queuedTexts(s))
	}
	if got := a.Engine.(*queueEngine).sends; len(got) != 1 || got[0] != "排队的第一条" {
		t.Fatalf("第一轮结束应发出第一条: %v", got)
	}
	if !s.Running() {
		t.Fatalf("发出排队消息后应有新一轮在生成")
	}
	last := s.Messages[len(s.Messages)-1]
	if last.Role != RoleAssistant || !last.Streaming {
		t.Fatalf("队列排空应新增一条流式助手消息: %+v", last)
	}
}

// TestStopTurnClearsQueue 停止生成时排队消息一并丢弃,不会停下来又自动发。
func TestStopTurnClearsQueue(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := busySession(1, 1)
	a.Draft = "排队"
	a.Send()
	if !a.StopTurn() {
		t.Fatalf("应能停止当前生成")
	}
	if len(a.queuedTexts(a.Sessions[0])) != 0 {
		t.Fatalf("停止后队列应清空,实际 %+v", a.queuedTexts(a.Sessions[0]))
	}
}

// TestDropQueued 撤回指定的排队消息（信封 dead）。
func TestDropQueued(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := busySession(1, 1)
	a.Draft = "一"
	a.Send()
	a.Draft = "二"
	a.Send()
	if !a.MailboxWithdraw(a.Sessions[0].ID, a.Sessions[0].UserSent[0].MailboxID) {
		t.Fatalf("移除第一条应成功")
	}
	if len(a.queuedTexts(a.Sessions[0])) != 1 || a.queuedTexts(a.Sessions[0])[0] != "二" {
		t.Fatalf("移除后应只剩第二条: %+v", a.queuedTexts(a.Sessions[0]))
	}
}

// OnUI 超时即取消:排队闭包迟到执行时不跑 fn(防串轮/迟到副作用),
// 正常派发仍执行并返回 true。
func TestOnUIWithinTimeoutCancelsQueuedFn(t *testing.T) {
	var queued func()
	a := &App{}
	a.SetDispatch(func(fn func()) { queued = fn })
	ran := false
	if a.OnUIWithin(func() { ran = true }, 10*time.Millisecond) {
		t.Fatal("UI 未执行应超时返回 false")
	}
	if queued == nil {
		t.Fatal("闭包应已排队")
	}
	queued() // UI 线程迟到轮到它
	if ran {
		t.Fatal("超时取消后排队闭包不应再执行 fn")
	}
	// 正常路径:派发即执行。
	a.SetDispatch(func(fn func()) { fn() })
	if !a.OnUIWithin(func() { ran = true }, time.Second) || !ran {
		t.Fatal("正常派发应执行并返回 true")
	}
}
