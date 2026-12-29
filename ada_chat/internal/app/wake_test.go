package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// wakeApp 造一份两个机器人、两条会话的最小工作台:
// 小张(#1) 的会话 #10 等着小李(#2) 的会话 #11 完成。
func wakeApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a := &App{nextID: 20, Engine: &recordingBotEngine{}}
	a.Bots = []*Bot{
		{ID: 1, Name: "小张", Workspace: dir, State: BotRunning, Permission: PermissionWorkspace},
		{ID: 2, Name: "小李", Workspace: dir, State: BotRunning, Permission: PermissionWorkspace},
	}
	a.Sessions = []*Session{
		{ID: 10, Title: "小张的会话", BotID: 1},
		{ID: 11, Title: "小李的会话", BotID: 2, Messages: []*Message{{ID: 50, Role: RoleAssistant, Streaming: true}}},
	}
	a.ActiveID = 10
	return a
}

// TestWaiterRejectsBadInput 守住登记的边界:不能等自己、不能重复、不能互相等待。
func TestWaiterRejectsBadInput(t *testing.T) {
	a := wakeApp(t)
	if _, err := a.AddWaiter(1, 10, 1, 0, 50, ""); err == nil {
		t.Fatal("等待自己应拒绝")
	}
	if _, err := a.AddWaiter(1, 11, 2, 0, 50, ""); err == nil {
		t.Fatal("发起会话不属于该机器人应拒绝")
	}
	if _, err := a.AddWaiter(1, 99, 2, 0, 50, ""); err == nil {
		t.Fatal("不存在的发起会话应拒绝")
	}
	if _, err := a.AddWaiter(1, 10, 2, 10, 50, ""); err == nil {
		t.Fatal("目标会话属于别的机器人应拒绝")
	}
	if _, err := a.AddWaiter(1, 10, 2, 11, 50, ""); err != nil {
		t.Fatalf("合法等待应成功: %v", err)
	}
	if _, err := a.AddWaiter(1, 10, 2, 11, 50, ""); err == nil {
		t.Fatal("重复等待应拒绝")
	}
	if _, err := a.AddWaiter(2, 11, 1, 10, 50, ""); err == nil ||
		!strings.Contains(err.Error(), "互相等待") {
		t.Fatalf("互相等待应拒绝,实际 %v", err)
	}
}

// TestBotTurnDoneWakesWaiter 守住「B 完成自动唤醒 A」:结果写回发起会话并开始一轮。
func TestBotTurnDoneWakesWaiter(t *testing.T) {
	a := wakeApp(t)
	if _, err := a.AddWaiter(1, 10, 2, 11, 50, "等构建结果"); err != nil {
		t.Fatalf("登记失败: %v", err)
	}
	if names := a.WaitingNames(1); len(names) != 1 || names[0] != "小李" {
		t.Fatalf("等待状态应可见: %v", names)
	}

	a.BotTurnDone(2, 50, "构建通过")
	if len(a.allWaits()) != 0 {
		t.Fatalf("唤醒后应清掉登记: %+v", a.allWaits())
	}
	if names := a.WaitingNames(1); len(names) != 0 {
		t.Fatalf("唤醒后不应再显示等待: %v", names)
	}
	msgs := a.SessionByID(10).Messages
	if len(msgs) != 2 || !strings.Contains(msgs[0].Text, "【小李 已完成】") ||
		!strings.Contains(msgs[0].Text, "构建通过") {
		t.Fatalf("唤醒消息不符: %+v", msgs)
	}
	if msgs[1].Role != RoleAssistant || !msgs[1].Streaming {
		t.Fatalf("唤醒应开始新的一轮: %+v", msgs[1])
	}
	if got := a.Engine.(*recordingBotEngine).sent; len(got) != 1 || !strings.Contains(got[0], "构建通过") {
		t.Fatalf("唤醒没有交给发起方机器人: %v", got)
	}
}

// TestBotTurnFailedWakesWaiter 守住失败也唤醒:发起方要知道「没完成」而不是一直等。
func TestBotTurnFailedWakesWaiter(t *testing.T) {
	a := wakeApp(t)
	if _, err := a.AddWaiter(1, 10, 2, 11, 50, ""); err != nil {
		t.Fatalf("登记失败: %v", err)
	}
	a.BotTurnFailed(2, 50, "构建失败")
	if len(a.allWaits()) != 0 {
		t.Fatalf("失败后也应清掉登记: %+v", a.allWaits())
	}
	msgs := a.SessionByID(10).Messages
	if len(msgs) != 2 || !strings.Contains(msgs[0].Text, "没有完成") ||
		!strings.Contains(msgs[0].Text, "构建失败") {
		t.Fatalf("失败唤醒消息不符: %+v", msgs)
	}
}

// TestWakeBotActive 守住主动唤醒:消息进目标会话、开始一轮;目标忙时排队。
func TestWakeBotActive(t *testing.T) {
	a := wakeApp(t)
	res, err := a.WakeBot(2, "小张", 10, "继续处理")
	if err != nil {
		t.Fatalf("主动唤醒失败: %v", err)
	}
	if res.SessionID != 10 || res.Queued {
		t.Fatalf("唤醒结果不符: %+v", res)
	}
	msgs := a.SessionByID(10).Messages
	if len(msgs) < 2 || !strings.Contains(msgs[0].Text, "【小李 唤醒】继续处理") {
		t.Fatalf("唤醒消息不符: %+v", msgs)
	}
	if _, err := a.WakeBot(1, "小张", 10, ""); err == nil {
		t.Fatal("不能唤醒自己")
	}

	// 目标正在生成时,唤醒进队列,不打断当前一轮。
	a.SessionByID(10).Messages = append(a.SessionByID(10).Messages,
		&Message{ID: 51, Role: RoleAssistant, Streaming: true})
	res, err = a.WakeBot(2, "小张", 10, "再提醒一次")
	if err != nil {
		t.Fatalf("忙时唤醒失败: %v", err)
	}
	if !res.Queued {
		t.Fatalf("目标忙时应排队: %+v", res)
	}
	if q := a.queuedTexts(a.SessionByID(10)); len(q) != 1 || !strings.Contains(q[0], "再提醒一次") {
		t.Fatalf("队列内容不符: %v", q)
	}
}

// TestAwaitWakesWhenSendFailsImmediately 守住「发送当场就失败」:等待绑定后要立刻
// 唤醒发起方,不能让它等到 TTL 超时。
func TestAwaitWakesWhenSendFailsImmediately(t *testing.T) {
	a := wakeApp(t)
	a.Engine = nil // 目标进程没有接上,sendToBot 会立刻把这一轮记成失败
	// 目标会话先清空在途消息,否则消息会走排队路径而不是当场发送。
	a.SessionByID(11).Messages = nil
	if _, err := a.SendBotMessage(1, 10, 2, "任务", false, true, ""); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if len(a.allWaits()) != 0 {
		t.Fatalf("发送当场失败也应清掉等待: %+v", a.allWaits())
	}
	msgs := a.SessionByID(10).Messages
	if len(msgs) != 2 || !strings.Contains(msgs[0].Text, "机器人进程还没有接上") {
		t.Fatalf("应立刻唤醒发起方并说明失败: %+v", msgs)
	}
}

// TestQueuedAwaitWakesAfterOwnTurn 守住排队等待:目标忙时消息排队,不能因为
// 它当前这一轮结束就提前唤醒;等排队消息真正跑完才唤醒。
func TestQueuedAwaitWakesAfterOwnTurn(t *testing.T) {
	a := wakeApp(t)
	res, err := a.SendBotMessage(1, 10, 2, "跑构建", false, true, "等结果")
	if err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if !res.Queued || !res.Waiting {
		t.Fatalf("目标忙时应排队并登记等待: %+v", res)
	}
	if len(a.allWaits()) != 1 || a.allWaits()[0].ToTurn != 0 {
		t.Fatalf("等待应先保持未绑定: %+v", a.allWaits())
	}

	// 旧的这一轮结束:它与等待无关,不应唤醒发起方。
	a.BotTurnDone(2, 50, "旧轮结果")
	if len(a.allWaits()) != 1 {
		t.Fatalf("旧轮结束不应清掉等待: %+v", a.allWaits())
	}
	if len(a.SessionByID(10).Messages) != 0 {
		t.Fatalf("旧轮结束不应唤醒发起方: %+v", a.SessionByID(10).Messages)
	}
	// 队列排空后,等待应绑定到真正开始的那一轮。
	bound := a.allWaits()[0].ToTurn
	if bound == 0 || bound == 50 {
		t.Fatalf("排队消息出队后应绑定新的轮次: %+v", a.allWaits()[0])
	}

	// 这一轮完成才唤醒,摘要来自排队消息的结果。
	a.BotTurnDone(2, bound, "构建通过")
	if len(a.allWaits()) != 0 {
		t.Fatalf("完成应清掉等待: %+v", a.allWaits())
	}
	msgs := a.SessionByID(10).Messages
	if len(msgs) != 2 || !strings.Contains(msgs[0].Text, "构建通过") {
		t.Fatalf("唤醒应带排队任务的结果: %+v", msgs)
	}
}

// TestSweepWaitersTimesOut 守住超时:等待过期后唤醒发起方说明超时,而不是永远显示等待。
func TestSweepWaitersTimesOut(t *testing.T) {
	a := wakeApp(t)
	if _, err := a.AddWaiter(1, 10, 2, 11, 50, ""); err != nil {
		t.Fatalf("登记失败: %v", err)
	}
	// 把等待信封期限改到过去（信封是真相，投影改了没用）。
	for _, env := range a.mailboxEnvelopes(1) {
		if env.Kind == MailboxBotWait {
			a.mailboxMu.Lock()
			a.mailbox[1].byID[env.ID].Payload.ExpiresAt = time.Now().Add(-time.Second)
			a.mailboxMu.Unlock()
		}
	}
	a.sweepWaiters(time.Now())
	if len(a.allWaits()) != 0 {
		t.Fatalf("超时应清掉登记: %+v", a.allWaits())
	}
	msgs := a.SessionByID(10).Messages
	if len(msgs) != 2 || !strings.Contains(msgs[0].Text, "等待唤醒超时") {
		t.Fatalf("超时唤醒消息不符: %+v", msgs)
	}
}

// TestWaitersDropWithSessions 守住清理:会话删除/归档后,相关等待要一起作废。
func TestWaitersDropWithSessions(t *testing.T) {
	a := wakeApp(t)
	if _, err := a.AddWaiter(1, 10, 2, 11, 50, ""); err != nil {
		t.Fatalf("登记失败: %v", err)
	}
	a.DeleteSession(10)
	if len(a.allWaits()) != 0 {
		t.Fatalf("删除发起会话后等待应清空: %+v", a.allWaits())
	}

	// 删除后重新开一条会话再登记,验证目标会话归档时也会作废。
	s, err := a.NewBotSession(1)
	if err != nil {
		t.Fatalf("新建会话失败: %v", err)
	}
	if _, err := a.AddWaiter(1, s.ID, 2, 11, 50, ""); err != nil {
		t.Fatalf("登记失败: %v", err)
	}
	_ = a.ArchiveSession(11, true)
	if len(a.allWaits()) != 0 {
		t.Fatalf("归档目标会话后等待应清空: %+v", a.allWaits())
	}
}
