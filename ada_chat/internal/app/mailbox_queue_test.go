package app

// 统一信箱批 5（收尾）验收：旧队列平行数组/BotWait 内存
// 登记/bus inbox 直投整删后的行为——排队信封 claim/ack/
// dead、等待信封重启不失、bus inbox 落信箱、存量旧队列
// 字段迁移去重、五批全链崩溃注入（入队后/claim 后/ack
// 前不丢不重报）。

import (
	"encoding/json"

	"ada_chat/internal/bus"
	"strings"
	"testing"
)

// seedQueued 给夹具会话种一条待发送排队信封（旧
// s.Queue=[]string{...} 直构的替代），返回信封 id。
func seedQueued(a *App, s *Session, text string) string {
	return seedQueuedBound(a, s, text, "")
}

func seedQueuedBound(a *App, s *Session, text, taskKey string) string {
	env, _ := a.mailboxEnqueueQuiet(MailboxEnvelope{
		BotID: s.BotID, Kind: MailboxSystemNotice, Queue: MailboxQueueMain,
		From:   MailboxParty{Kind: "system", BotID: s.BotID, SessionID: s.ID},
		To:     MailboxParty{Kind: "main", BotID: s.BotID, SessionID: s.ID},
		Coords: MailboxCoords{SessionID: s.ID},
		Payload: MailboxPayload{Text: text, Queued: true, TaskKey: taskKey,
			LegacyKind: "test-seed"},
		RouteNote: "排队中·本轮结束后发送",
	})
	if env == nil {
		return ""
	}
	return env.ID
}

// TestLegacyQueueMigratesToMailbox 存量 state 旧 queue 平
// 行数组兼容读入迁入信箱：用户条目认气泡回填 MailboxID、
// 系统条目入 Queued 信封、已有信封去重不双份、新 state
// 不写旧字段。
func TestLegacyQueueMigratesToMailbox(t *testing.T) {
	a, _ := mailboxTestApp(t)
	raw := []byte(`{"id":10,"botId":1,"title":"主会话","kind":"main",
		"queue":["系统排队","用户排队","已入信箱"],
		"queueTaskIds":["","T1",""],
		"queueSentIds":[0,77,78],
		"userSent":[{"id":77,"text":"用户排队","route":"排队中"},
		            {"id":78,"text":"已入信箱","route":"排队中","mailboxId":"mb1-1"}],
		"updated":"2026-12-29T15:00:00+08:00"}`)
	var s Session
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	a.Sessions = []*Session{&s}
	a.migrateLegacyQueue(&s)
	got := a.queuedTexts(&s)
	if len(got) != 2 || got[0] != "系统排队" || got[1] != "用户排队" {
		t.Fatalf("旧队列应迁入信箱两条（已入信箱去重）: %v", got)
	}
	envs := a.queuedEnvelopes(&s)
	if envs[1].Payload.TaskKey != "T1" || envs[1].Payload.Proj != "usersent" {
		t.Fatalf("用户排队信封应带依赖绑定与投影: %+v", envs[1].Payload)
	}
	if s.UserSent[0].MailboxID != envs[1].ID {
		t.Fatalf("气泡应回填 MailboxID: %+v", s.UserSent[0])
	}
	out, _ := json.Marshal(&s)
	for _, field := range []string{`"queue"`, "queueTaskIds", "queueSentIds"} {
		if strings.Contains(string(out), field) {
			t.Fatalf("新 state 不应写旧字段 %s: %s", field, out)
		}
	}
	// 重复迁移不双份（legacy 已清空）。
	a.migrateLegacyQueue(&s)
	if len(a.queuedTexts(&s)) != 2 {
		t.Fatalf("重复迁移不应双份: %v", a.queuedTexts(&s))
	}
}

// TestBotWaitSurvivesRestart 等待信封重启不失：登记后模
// 拟崩溃重启（新 App 同家目录），目标轮次完成仍唤醒发
// 起方，等待信封 ack 不重报。
func TestBotWaitSurvivesRestart(t *testing.T) {
	a := wakeApp(t)
	activateMailbox(t, a)
	wait, err := a.AddWaiter(1, 10, 2, 11, 50, "等构建")
	if err != nil {
		t.Fatal(err)
	}
	if wait.EnvID == "" {
		t.Fatal("等待应落 bot.wait 信封")
	}
	// 崩溃重启：新 App、新 boot，投影同、信箱日志同。
	b := &App{nextID: 100, Engine: &recordingBotEngine{},
		Bots: a.Bots, Sessions: a.Sessions, ActiveID: 10,
		mailboxLive: true, mailboxBoot: "boot-2"}
	b.Prefs.HomeRoot = a.Prefs.HomeRoot
	if got := b.WaitersFor(1); len(got) != 1 || got[0].ToTurn != 50 {
		t.Fatalf("重启后等待应仍在: %+v", got)
	}
	b.notifyWaiters(2, 11, 50, "构建完成")
	if len(b.allWaits()) != 0 {
		t.Fatalf("唤醒后等待信封应 ack: %+v", b.allWaits())
	}
	s := b.SessionByID(10)
	found := false
	for _, m := range s.Messages {
		if strings.Contains(m.Text, "构建完成") {
			found = true
		}
	}
	if !found {
		t.Fatalf("发起方应收到唤醒消息: %+v", s.Messages)
	}
	// 重复 notify 不重报。
	before := len(s.Messages)
	b.notifyWaiters(2, 11, 50, "构建完成")
	if len(s.Messages) != before {
		t.Fatal("重复 notify 不应重报唤醒")
	}
}

// TestBusInboxLandsInMailbox bus inbox 投递写目标机器人
// 信箱（kind=bus.inbox）而非直投：忙时 Queued 排队、轮
// 次结束 drain 送达 ack；pub/sub topic auto 同走信封。
func TestBusInboxLandsInMailbox(t *testing.T) {
	a := wakeApp(t)
	activateMailbox(t, a)
	// 目标会话 11 正在生成（streaming），inbox 应排队。
	if _, err := a.BusPublish(1, 10, bus.PublishRequest{Topic: "bot/2/inbox", Text: "收件箱消息"}); err != nil {
		t.Fatal(err)
	}
	s := a.SessionByID(11)
	var inbox *MailboxEnvelope
	for _, env := range a.mailboxEnvelopes(2) {
		if env.Kind == MailboxBusInbox {
			cp := env
			inbox = &cp
		}
	}
	if inbox == nil {
		t.Fatal("bus inbox 应落 kind=bus.inbox 信封")
	}
	if !inbox.Payload.Queued || inbox.State != MailboxPending {
		t.Fatalf("忙时 inbox 信封应 Queued pending: %+v", inbox)
	}
	if got := a.queuedTexts(s); len(got) != 1 || !strings.Contains(got[0], "收件箱消息") {
		t.Fatalf("inbox 应进待发送队列: %v", got)
	}
	// 轮次结束 drain 送达 ack。
	a.BotTurnDone(2, 50, "上一轮完成")
	env := a.mailboxEnvelopeByID(2, inbox.ID)
	if env.State != MailboxAcked {
		t.Fatalf("drain 后 inbox 信封应 ack: %+v", env)
	}
	if len(a.queuedTexts(s)) != 0 {
		t.Fatalf("drain 后队列应空: %v", a.queuedTexts(s))
	}
}

// TestMailboxFullChainCrashInjection 五批全链崩溃注入收
// 尾：用户排队发送入队后、系统信封 claim 后、等待信封
// 绑定后分别模拟崩溃重启，对账回收不丢、真气泡/已 ack
// 不重报，idle 消费与 steer 指令链由批 3/4 测试覆盖
// （见汇报清单），这里补排队排空与系统信封重投。
func TestMailboxFullChainCrashInjection(t *testing.T) {
	a, _ := mailboxTestApp(t)
	main := a.Sessions[0]
	eng := &queueEngine{}
	a.Engine = eng
	// 用户排队发送（忙时）入队后崩溃：重启对账气泡+队列在。
	main.Messages = []*Message{{ID: 50, Role: RoleAssistant, Streaming: true}}
	a.Draft = "排队的问题"
	a.Send()
	if len(a.queuedTexts(main)) != 1 {
		t.Fatalf("忙时发送应排队: %v", a.queuedTexts(main))
	}
	// 系统信封 claim 后 ack 前崩溃：claimed 回收重投。
	sysEnv, _ := a.mailboxEnqueueQuiet(MailboxEnvelope{
		BotID: 1, Kind: MailboxBusInbox, Queue: MailboxQueueMain,
		From:   MailboxParty{Kind: "bus", BotID: 2, Label: "小李"},
		To:     MailboxParty{Kind: "main", BotID: 1, SessionID: 10},
		Coords: MailboxCoords{SessionID: 10},
		Payload: MailboxPayload{Text: "【来自 小李】系统消息", LegacyKind: "bus",
			Source: "来自 小李"},
	})
	if !a.mailboxClaimByID(1, sysEnv.ID) {
		t.Fatal("claim 系统信封应成功")
	}
	// 崩溃重启：投影保留会话与气泡，信箱日志不变。
	b := crashRestart(a, func(b *App) {
		b.Sessions[0].Messages = main.Messages
		b.Sessions[0].UserSent = main.UserSent
		b.Engine = &queueEngine{}
	})
	rep := &ReconcileReport{}
	b.reconcileMailboxBot(rep, 1)
	bmain := b.Sessions[0]
	if got := b.queuedTexts(bmain); len(got) != 1 || got[0] != "排队的问题" {
		t.Fatalf("重启后排队用户消息不应丢: %v", got)
	}
	if env := b.mailboxEnvelopeByID(1, sysEnv.ID); env.State != MailboxPending {
		t.Fatalf("claimed 系统信封应对账回收 pending: %+v", env)
	}
	// 帧上 wake 重投系统信封：忙时转 Queued 排在用户条目后。
	b.wakeSessionMailbox(false)
	if got := b.queuedTexts(bmain); len(got) != 2 {
		t.Fatalf("系统信封重投后应排队两条: %v", got)
	}
	// 轮次结束逐条 drain：不丢不重报，信封全 ack。
	b.BotTurnDone(1, 50, "第一轮完成")
	b.BotTurnDone(1, lastTurnID(bmain), "第二轮完成")
	if got := b.queuedTexts(bmain); len(got) != 0 {
		t.Fatalf("排空后队列应空: %v", got)
	}
	sends := b.Engine.(*queueEngine).sends
	joined := strings.Join(sends, "|")
	if !strings.Contains(joined, "排队的问题") || !strings.Contains(joined, "系统消息") {
		t.Fatalf("两条都应送达: %v", sends)
	}
	if strings.Count(joined, "排队的问题") != 1 || strings.Count(joined, "系统消息") != 1 {
		t.Fatalf("不应重报: %v", sends)
	}
}
