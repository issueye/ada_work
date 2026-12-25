package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/bus"
)

// busAppEngine 记录发出的消息，并可模拟 session.inject 是否可用。
type busAppEngine struct {
	sends     []string
	injected  []string
	canInject func(sessionID int) bool
}

func (e *busAppEngine) Start(*Bot) error { return nil }
func (e *busAppEngine) Stop(int) error   { return nil }
func (e *busAppEngine) Send(_ *Bot, _ int, text string, _ int) error {
	e.sends = append(e.sends, text)
	return nil
}
func (e *busAppEngine) Cancel(int, int) error                   { return nil }
func (e *busAppEngine) Approve(int, string, bool, string) error { return nil }
func (e *busAppEngine) Close() error                            { return nil }
func (e *busAppEngine) InjectContext(sessionID int, text string) error {
	if e.canInject == nil || !e.canInject(sessionID) {
		return fmt.Errorf("没有运行中的回合")
	}
	e.injected = append(e.injected, text)
	return nil
}

func newBusApp(bots []*Bot, sessions []*Session) *App {
	a := &App{Bots: bots, Sessions: sessions, Engine: &busAppEngine{}, nextID: 1000}
	a.Bus = bus.New(bus.Options{Boot: "t", Clock: func() time.Time { return time.Unix(1000, 0) }})
	return a
}

// TestBusPublishToInbox 守住最小的直投链路：发布 → 隐式 inbox → 目标会话。
func TestBusPublishToInbox(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "小张", State: BotRunning}, {ID: 2, Name: "小李", State: BotRunning, Workspace: t.TempDir()}},
		[]*Session{{ID: 1, BotID: 2, Title: "旧会话", Updated: time.Now()}},
	)
	res, err := a.BusPublish(1, 5, bus.PublishRequest{Topic: "bot/2/inbox", Text: "你好"})
	if err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if res.Matched != 1 || res.Topic != "bot/2/inbox" {
		t.Fatalf("结果不符: %+v", res)
	}
	s := a.SessionByID(1)
	if s == nil || len(s.Messages) != 2 || !strings.HasPrefix(s.Messages[0].Text, "【来自 小张】你好") {
		t.Fatalf("消息没有落到目标会话: %+v", s)
	}
	if got := a.Engine.(*busAppEngine).sends; len(got) != 1 || !strings.HasPrefix(got[0], "【来自 小张】") {
		t.Fatalf("没有交给目标引擎: %+v", got)
	}
}

// TestBusAutoInjectsIntoRunningTurn 守住运行中优先注入。
func TestBusAutoInjectsIntoRunningTurn(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning}, {ID: 2, Name: "B", State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1, Messages: []*Message{{ID: 100, Role: RoleAssistant, Streaming: true}}}},
	)
	if _, err := a.BusSubscribe(1, 5, "topic/x", bus.ModeAuto, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	eng := a.Engine.(*busAppEngine)
	eng.canInject = func(id int) bool { return id == 5 }

	if _, err := a.BusPublish(2, 6, bus.PublishRequest{Topic: "topic/x", Text: "事件"}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if len(eng.sends) != 0 {
		t.Fatalf("运行中不应开新一轮: %+v", eng.sends)
	}
	if len(eng.injected) != 1 || !strings.Contains(eng.injected[0], "事件") {
		t.Fatalf("应注入当前回合: %+v", eng.injected)
	}
	m := a.SessionByID(5).Messages[0]
	if len(m.Parts) != 1 || m.Parts[0].Kind != PartContext || m.Parts[0].Text != "总线 · topic/x" {
		t.Fatalf("应留下上下文注入行: %+v", m.Parts)
	}
}

// TestBusAutoStartsTurnWhenIdle 守住空闲时开一轮。
func TestBusAutoStartsTurnWhenIdle(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning}, {ID: 2, Name: "B", State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1, Updated: time.Now()}},
	)
	if _, err := a.BusSubscribe(1, 5, "topic/x", bus.ModeAuto, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	a.Engine.(*busAppEngine).canInject = func(int) bool { return false }
	if _, err := a.BusPublish(2, 6, bus.PublishRequest{Topic: "topic/x", Text: "事件"}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	eng := a.Engine.(*busAppEngine)
	if len(eng.sends) != 1 || !strings.HasPrefix(eng.sends[0], "【总线 · topic/x】事件") {
		t.Fatalf("空闲应开一轮: %+v", eng.sends)
	}
	if !a.SessionByID(5).Running() {
		t.Fatal("开轮后应是生成中")
	}
}

// TestBusSelfDeliveryBlocked 守住同会话自发自收被丢弃。
func TestBusSelfDeliveryBlocked(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1}},
	)
	if _, err := a.BusSubscribe(1, 5, "topic/x", bus.ModeAuto, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if _, err := a.BusPublish(1, 5, bus.PublishRequest{Topic: "topic/x", Text: "self"}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	eng := a.Engine.(*busAppEngine)
	if len(eng.sends) != 0 || len(eng.injected) != 0 {
		t.Fatalf("自发自收不应投递: sends=%+v injected=%+v", eng.sends, eng.injected)
	}
	info := a.Bus.List(1, 5)
	if len(info) != 1 || info[0].Dropped != 1 {
		t.Fatalf("应记一次 self 丢弃: %+v", info)
	}
}

// TestBusHostSelfEventGoesToPull 守住「关于自己的宿主事件不自动开轮，但 pull 可取」。
func TestBusHostSelfEventGoesToPull(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotStopped}},
		[]*Session{{ID: 5, BotID: 1}},
	)
	if _, err := a.BusSubscribe(1, 5, "sys/bot/+/state", bus.ModeAuto, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	a.SetBotState(1, BotRunning, 10, "")
	if len(a.Engine.(*busAppEngine).sends) != 0 {
		t.Fatal("自己的状态事件不应自动开轮")
	}
	res, err := a.BusDrain(1, 5, "", 0)
	if err != nil {
		t.Fatalf("取走失败: %v", err)
	}
	if len(res.Messages) != 1 || !strings.HasPrefix(res.Messages[0].Topic, "sys/bot/1/") {
		t.Fatalf("pull 应取到自己的事件: %+v", res)
	}
}

// TestBusTurnEndEvent 守住完成事件先落进队列，且带 botId/status。
func TestBusTurnEndEvent(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1, Messages: []*Message{{ID: 100, Role: RoleAssistant, Streaming: true}}}},
	)
	if _, err := a.BusSubscribe(1, 5, "sys/bot/1/turn-end", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	a.BotTurnDone(1, 100, "完成")
	res, err := a.BusDrain(1, 5, "", 0)
	if err != nil {
		t.Fatalf("取走失败: %v", err)
	}
	if len(res.Messages) != 1 {
		t.Fatalf("应收到一条 turn-end: %+v", res)
	}
	msg := res.Messages[0]
	if msg.Attrs["botId"] != "1" || msg.Attrs["status"] != "done" || !strings.Contains(msg.Text, "完成") {
		t.Fatalf("事件字段不符: %+v", msg)
	}
}

// TestBusACL 守住发布/订阅两侧的命名空间门禁。
func TestBusACL(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning}, {ID: 2, Name: "B", State: BotRunning}},
		nil,
	)
	cases := []struct {
		name string
		err  error
	}{
		{"sys publish", errOf(a.BusPublish(1, 5, bus.PublishRequest{Topic: "sys/bot/1/state", Text: "x"}))},
		{"self inbox", errOf(a.BusPublish(1, 5, bus.PublishRequest{Topic: "bot/1/inbox", Text: "x"}))},
		{"other outbox", errOf(a.BusPublish(1, 5, bus.PublishRequest{Topic: "bot/2/outbox", Text: "x"}))},
		{"legacy group publish", errOf(a.BusPublish(1, 5, bus.PublishRequest{Topic: "group/9/chat", Text: "x"}))},
		{"inbox subscribe", errOf(a.BusSubscribe(1, 5, "bot/2/inbox", bus.ModePull, 0, nil, false))},
		{"bot hash", errOf(a.BusSubscribe(1, 5, "bot/#", bus.ModePull, 0, nil, false))},
		{"sys hash", errOf(a.BusSubscribe(1, 5, "sys/#", bus.ModePull, 0, nil, false))},
		{"other leader task", errOf(a.BusSubscribe(1, 5, "sys/bot/9/task", bus.ModePull, 0, nil, false))},
		{"wildcard task", errOf(a.BusSubscribe(1, 5, "sys/bot/+/task", bus.ModePull, 0, nil, false))},
		{"sys bot hash", errOf(a.BusSubscribe(1, 5, "sys/bot/#", bus.ModePull, 0, nil, false))},
	}
	for _, c := range cases {
		if bus.CodeOf(c.err) != bus.CodeDenied {
			t.Fatalf("%s 应拒绝: %v", c.name, c.err)
		}
	}
	if _, err := a.BusSubscribe(1, 5, "bot/2/outbox", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("公开 outbox 应允许: %v", err)
	}
	if _, err := a.BusSubscribe(1, 5, "topic/#", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("topic/# 应允许: %v", err)
	}
	if _, err := a.BusSubscribe(1, 5, "sys/bot/+/turn-end", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("sys/bot/+/turn-end 应允许: %v", err)
	}
	if _, err := a.BusSubscribe(1, 5, "sys/bot/1/task", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("自己的任务事件应允许: %v", err)
	}
}

// TestBusTaskEventTopic 守住任务事件走 sys/bot/<leaderId>/task:名单成员能
// 订阅并收到,名单外机器人订阅被拒,BusList 逐 leader 列出主题。
func TestBusTaskEventTopic(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	leader := &Bot{ID: 1, Name: "A", State: BotRunning}
	leader.Orchestration = &Orchestration{Workspace: t.TempDir(), Members: []OrchMember{
		{BotID: 1, Role: OrchRoleLeader}, {BotID: 2, Role: OrchRoleMember},
	}}
	a := newBusApp([]*Bot{leader, {ID: 2, Name: "B", State: BotRunning}, {ID: 3, Name: "C", State: BotRunning}}, nil)
	if _, err := a.BusSubscribe(2, 6, "sys/bot/1/task", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("成员订阅任务事件应允许: %v", err)
	}
	if _, err := a.BusSubscribe(3, 7, "sys/bot/1/task", bus.ModePull, 0, nil, false); bus.CodeOf(err) != bus.CodeDenied {
		t.Fatalf("名单外订阅任务事件应拒绝: %v", err)
	}
	a.publishBotTask(1, 9, 2, BotTaskDone, "修复登录页")
	res, err := a.BusDrain(2, 6, "", 0)
	if err != nil || len(res.Messages) != 1 || res.Messages[0].Topic != "sys/bot/1/task" {
		t.Fatalf("成员应收到任务事件: %+v err=%v", res, err)
	}
	if got := a.BusList(2, 6).Topics["tasks/1"]; got != "sys/bot/1/task" {
		t.Fatalf("BusList 应列出任务主题: %q", got)
	}
}

func errOf(_ any, err error) error { return err }

// TestBusPublishPluginACL 守住 UI 插件只能发布 topic/* 公共主题。
func TestBusPublishPluginACL(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp([]*Bot{{ID: 1, Name: "A", Workspace: t.TempDir()}}, nil)
	if _, err := a.BusPublishPlugin("bus-panel", "topic/ui", "来自面板", nil); err != nil {
		t.Fatalf("topic/ui 应允许: %v", err)
	}
	if _, err := a.BusPublishPlugin("bus-panel", "bot/1/inbox", "x", nil); bus.CodeOf(err) != bus.CodeDenied {
		t.Fatalf("插件不能发 inbox: %v", err)
	}
	if _, err := a.BusPublishPlugin("bus-panel", "sys/bot/1/state", "x", nil); bus.CodeOf(err) != bus.CodeDenied {
		t.Fatalf("插件不能发 sys: %v", err)
	}
}

// TestBusReplyMetadataRendered 守住 auto 投递也能看到 replyTo/correlationId。
func TestBusReplyMetadataRendered(t *testing.T) {
	env := bus.Envelope{
		Topic: "topic/x", Text: "请求", ReplyTo: "bot/2/outbox", CorrelationID: "c-1",
		From: bus.From{Kind: bus.KindAgent, BotID: 1, Name: "A"},
	}
	body, _ := renderBusText(env)
	if !strings.Contains(body, "回复到 bot/2/outbox") || !strings.Contains(body, "correlationId=c-1") {
		t.Fatalf("回复元数据没有渲染: %q", body)
	}
}

// TestBusDigestFlush 守住窗口到点后把 digest 队列合并成一条消息并投递。
func TestBusDigestFlush(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	now := time.Unix(1000, 0)
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning}, {ID: 2, Name: "B", State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1}},
	)
	a.Bus = bus.New(bus.Options{Boot: "t", Clock: func() time.Time { return now }})
	a.Engine.(*busAppEngine).canInject = func(int) bool { return false }
	if _, err := a.BusSubscribe(1, 5, "topic/x", bus.ModeDigest, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if _, err := a.BusPublish(2, 6, bus.PublishRequest{Topic: "topic/x", Text: "事件"}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	now = now.Add(6 * time.Second)
	a.sweepBus(now)
	eng := a.Engine.(*busAppEngine)
	if len(eng.sends) != 1 || !strings.HasPrefix(eng.sends[0], "【总线摘要 · 1 条】") {
		t.Fatalf("窗口到点应合并投递: %+v", eng.sends)
	}
	if res, err := a.BusDrain(1, 5, "", 0); err != nil || len(res.Messages) != 0 {
		t.Fatalf("flush 后队列应为空: %+v err=%v", res, err)
	}
}

// TestBusDigestQueuesWithoutTurn 守住 digest v1 与 pull 同队列、不主动开轮。
func TestBusDigestQueuesWithoutTurn(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning}, {ID: 2, Name: "B", State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1}},
	)
	a.Engine.(*busAppEngine).canInject = func(int) bool { return false }
	if _, err := a.BusSubscribe(1, 5, "topic/x", bus.ModeDigest, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if _, err := a.BusPublish(2, 6, bus.PublishRequest{Topic: "topic/x", Text: "事件"}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if len(a.Engine.(*busAppEngine).sends) != 0 {
		t.Fatal("digest 不应主动开轮")
	}
	res, err := a.BusDrain(1, 5, "", 0)
	if err != nil || len(res.Messages) != 1 {
		t.Fatalf("digest 应进队列并可取走: %+v err=%v", res, err)
	}
}

// TestBusAllowSelfDelivers 守住 allowSelf 显式打开后自发自收可投递。
func TestBusAllowSelfDelivers(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1}},
	)
	if _, err := a.BusSubscribe(1, 5, "topic/x", bus.ModePull, 0, nil, true); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if _, err := a.BusPublish(1, 5, bus.PublishRequest{Topic: "topic/x", Text: "self"}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	res, err := a.BusDrain(1, 5, "", 0)
	if err != nil || len(res.Messages) != 1 {
		t.Fatalf("allowSelf 应投递: %+v err=%v", res, err)
	}
}

// TestBusWhereFilters 守住订阅按 attrs 过滤，不相关的宿主事件不进队列。
func TestBusWhereFilters(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotStopped}, {ID: 2, Name: "B", State: BotStopped}},
		[]*Session{{ID: 5, BotID: 1}},
	)
	if _, err := a.BusSubscribe(1, 5, "sys/bot/+/state", bus.ModePull, 0, map[string]string{"botId": "2"}, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	a.SetBotState(1, BotRunning, 10, "")
	a.SetBotState(2, BotRunning, 20, "")
	res, err := a.BusDrain(1, 5, "", 0)
	if err != nil {
		t.Fatalf("取走失败: %v", err)
	}
	if len(res.Messages) != 1 || res.Messages[0].Attrs["botId"] != "2" {
		t.Fatalf("where 过滤后应只剩 bot2 的事件: %+v", res)
	}
}

// TestBusCleanupOnDeleteSession 守住会话删除时清订阅。
func TestBusCleanupOnDeleteSession(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1}},
	)
	if _, err := a.BusSubscribe(1, 5, "topic/x", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if _, ok := a.DeleteSession(5); !ok {
		t.Fatal("删除会话失败")
	}
	if list := a.Bus.List(1, 5); len(list) != 0 {
		t.Fatalf("删除会话后仍有订阅: %+v", list)
	}
}

// TestBusSendParityWithBotSend 守住 P1：bot_send 与总线 inbox 走同一投递原语，
// 模型可见正文与目标引擎收到的内容一致。
func TestBusSendParityWithBotSend(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	bots := []*Bot{
		{ID: 1, Name: "小张", State: BotRunning},
		{ID: 2, Name: "小李", State: BotRunning, Workspace: t.TempDir()},
	}
	makeSessions := func() []*Session {
		return []*Session{{ID: 1, BotID: 2, Title: "旧会话", Updated: time.Now()}}
	}

	botApp := newBusApp(bots, makeSessions())
	if _, err := botApp.SendBotMessage(1, 5, 2, "hi", false, false, ""); err != nil {
		t.Fatalf("bot_send 失败: %v", err)
	}
	busApp := newBusApp(bots, makeSessions())
	if _, err := busApp.BusPublish(1, 5, bus.PublishRequest{Topic: "bot/2/inbox", Text: "hi"}); err != nil {
		t.Fatalf("bus 发布失败: %v", err)
	}

	botSess, busSess := botApp.SessionByID(1), busApp.SessionByID(1)
	if botSess == nil || busSess == nil || len(botSess.Messages) == 0 || len(busSess.Messages) == 0 {
		t.Fatal("两边都应落进目标会话")
	}
	if botSess.Messages[0].Text != busSess.Messages[0].Text ||
		botSess.Messages[0].Text != "【来自 小张】hi" {
		t.Fatalf("正文不一致: bot=%q bus=%q", botSess.Messages[0].Text, busSess.Messages[0].Text)
	}
	botSends := botApp.Engine.(*busAppEngine).sends
	busSends := busApp.Engine.(*busAppEngine).sends
	if len(botSends) != 1 || len(busSends) != 1 || botSends[0] != busSends[0] {
		t.Fatalf("引擎收到不一致: bot=%+v bus=%+v", botSends, busSends)
	}
}

// TestBusListTopics 守住 myTopics 与限额视图。
func TestBusListTopics(t *testing.T) {
	a := newBusApp([]*Bot{{ID: 7, Name: "A", State: BotRunning}}, nil)
	view := a.BusList(7, 5)
	if view.Topics["inbox"] != "bot/7/inbox" || view.Topics["outbox"] != "bot/7/outbox" {
		t.Fatalf("主题视图不符: %+v", view.Topics)
	}
	if view.Limits["subscriptionsPerSession"] <= 0 {
		t.Fatalf("限额视图不符: %+v", view.Limits)
	}
}

// TestBusSubscriptionsPersist 守住订阅落 state.json、重启后恢复。
func TestBusSubscriptionsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	withStatePath(t, path)
	ws := t.TempDir()
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning, Workspace: ws}},
		[]*Session{{ID: 5, BotID: 1, Title: "会话"}},
	)
	if _, err := a.BusSubscribe(1, 5, "topic/x", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if err := a.SaveState(); err != nil {
		t.Fatalf("落盘失败: %v", err)
	}

	b := &App{}
	b.restore()
	if b.Bus == nil {
		t.Fatal("恢复后应重建 broker")
	}
	if list := b.Bus.List(1, 5); len(list) != 1 || list[0].Topic != "topic/x" {
		t.Fatalf("恢复后订阅不符: %+v", list)
	}
}

// TestBusPluginSubscribePoll 守住 UI 插件订阅：ACL、实时通知、poll 取走与归属。
func TestBusPluginSubscribePoll(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(nil, nil)
	var signals []string
	a.SetBusUIHook(func(pluginID, subID string, queue int) {
		signals = append(signals, pluginID+"|"+subID)
	})

	sub, err := a.BusSubscribePlugin("bus-panel", "Topic/#", nil, 0)
	if err != nil {
		t.Fatalf("插件订阅失败: %v", err)
	}
	if sub.Topic != "topic/#" || sub.Mode != string(bus.ModePull) {
		t.Fatalf("订阅归一化/模式不符: %+v", sub)
	}
	// 别名与非法过滤器拒绝；sys/bus 对 UI 插件开放（只读诊断）。
	for _, filter := range []string{"bot/@me/outbox", "sys//x", "topic/##"} {
		if _, err := a.BusSubscribePlugin("bus-panel", filter, nil, 0); err == nil {
			t.Fatalf("%q 应被拒绝", filter)
		}
	}
	if _, err := a.BusSubscribePlugin("bus-panel", "sys/bus/#", nil, 0); err != nil {
		t.Fatalf("sys/bus/# 应可订阅: %v", err)
	}
	if _, err := a.BusSubscribePlugin("bus-panel", "sys/bot/#", nil, 0); err != nil {
		t.Fatalf("sys/bot/# 应可订阅: %v", err)
	}

	// 插件发布命中订阅 → 通知回调 → poll 取到同一条消息。
	if _, err := a.BusPublishPlugin("bus-panel", "topic/ui", "面板事件", map[string]string{"k": "v"}); err != nil {
		t.Fatalf("插件发布失败: %v", err)
	}
	if len(signals) != 1 || signals[0] != "bus-panel|"+sub.ID {
		t.Fatalf("应收到一条订阅通知: %+v", signals)
	}
	drained, err := a.BusDrainPlugin("bus-panel", sub.ID, 0)
	if err != nil || len(drained.Messages) != 1 {
		t.Fatalf("poll 应取到一条: %+v err=%v", drained, err)
	}
	msg := drained.Messages[0]
	if msg.Topic != "topic/ui" || msg.Text != "面板事件" || msg.Kind != string(bus.KindPlugin) ||
		msg.From != "插件 bus-panel" || msg.Attrs["k"] != "v" {
		t.Fatalf("poll 返回内容不符: %+v", msg)
	}
	if again, err := a.BusDrainPlugin("bus-panel", sub.ID, 0); err != nil || len(again.Messages) != 0 {
		t.Fatalf("重复 poll 应为空: %+v err=%v", again, err)
	}

	// 归属：另一个插件不能读/取消。
	if _, err := a.BusDrainPlugin("other-panel", sub.ID, 0); bus.CodeOf(err) != bus.CodeDenied {
		t.Fatalf("别的插件读取应拒绝: %v", err)
	}
	if ok, err := a.BusUnsubscribePlugin("other-panel", sub.ID); err == nil || ok {
		t.Fatalf("别的插件取消应拒绝: %v %v", ok, err)
	}
	if ok, err := a.BusUnsubscribePlugin("bus-panel", sub.ID); err != nil || !ok {
		t.Fatalf("本人取消应成功: %v %v", ok, err)
	}

	// 面板能看到插件订阅并标出来源。
	if _, err := a.BusSubscribePlugin("bus-panel", "topic/panel", nil, 0); err != nil {
		t.Fatalf("重新订阅失败: %v", err)
	}
	info := a.BusPanelInfo()
	found := false
	for _, row := range info.Subscriptions {
		if row.PluginID == "bus-panel" && row.OwnerName == "插件 bus-panel" {
			found = true
		}
	}
	if !found {
		t.Fatalf("面板没有标出插件订阅: %+v", info.Subscriptions)
	}
	if n := a.BusRemovePlugin("bus-panel"); n != 3 {
		t.Fatalf("应回收三条插件订阅(sys/bus/#、sys/bot/#、topic/panel): %d", n)
	}
	if n := a.BusRemoveAllPluginSubs(); n != 0 {
		t.Fatalf("回收后不应再有插件订阅: %d", n)
	}
}

// TestBusDropEvent 守住 sys/bus/drop：窗口内的丢弃聚合成宿主诊断事件，
// UI 插件订阅 sys/bus/# 就能实时看到它。
func TestBusDropEvent(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning, Workspace: t.TempDir()}},
		[]*Session{{ID: 1, BotID: 1}},
	)
	var signals []string
	a.SetBusUIHook(func(pluginID, subID string, queue int) {
		signals = append(signals, pluginID+"|"+subID)
	})
	sub, err := a.BusSubscribePlugin("bus-panel", "sys/bus/#", nil, 0)
	if err != nil {
		t.Fatalf("UI 插件应可订阅 sys/bus: %v", err)
	}
	// 同会话 auto 订阅发布到同一主题：deliverBus 按「自发自收」丢弃并计数。
	if _, err := a.BusSubscribe(1, 1, "topic/x", bus.ModeAuto, 0, nil, false); err != nil {
		t.Fatalf("agent 订阅失败: %v", err)
	}
	if _, err := a.BusPublish(1, 1, bus.PublishRequest{Topic: "topic/x", Text: "自发自收"}); err != nil {
		t.Fatalf("发布失败: %v", err)
	}

	a.sweepBus(time.Unix(1000, 0))
	if len(signals) != 1 || signals[0] != "bus-panel|"+sub.ID {
		t.Fatalf("丢弃事件应通知 UI 订阅: %+v", signals)
	}
	out, err := a.BusDrainPlugin("bus-panel", sub.ID, 0)
	if err != nil || len(out.Messages) != 1 {
		t.Fatalf("poll 应取到一条丢弃事件: %+v err=%v", out, err)
	}
	msg := out.Messages[0]
	if msg.Topic != "sys/bus/drop" || msg.Kind != string(bus.KindHost) ||
		!strings.Contains(msg.Text, "self") || !strings.Contains(msg.Text, "topic/x") {
		t.Fatalf("丢弃事件内容不符: %+v", msg)
	}
	if msg.Attrs["reason"] != "self" || msg.Attrs["count"] != "1" {
		t.Fatalf("丢弃事件 attrs 不符: %+v", msg.Attrs)
	}
	recent := a.Bus.Recent()
	if len(recent) == 0 || recent[len(recent)-1].Topic != "sys/bus/drop" {
		t.Fatalf("诊断环应记录丢弃事件: %+v", recent)
	}

	// 没有新丢弃时不再发事件。
	a.sweepBus(time.Unix(1020, 0))
	if got, err := a.BusDrainPlugin("bus-panel", sub.ID, 0); err != nil || len(got.Messages) != 0 {
		t.Fatalf("空窗口不应再发丢弃事件: %+v err=%v", got, err)
	}
}

// TestBusReplyIsManual 守住「请求-响应是手动的」：`replyTo`/`correlationId` 只随信封
// 透传，宿主不自动 ack、不自动回复、不重传；即使过一个 sweep 窗口也不会补发。
func TestBusReplyIsManual(t *testing.T) {
	withStatePath(t, filepath.Join(t.TempDir(), "state.json"))
	a := newBusApp(nil, nil)
	sub, err := a.BusSubscribePlugin("bus-panel", "topic/#", nil, 0)
	if err != nil {
		t.Fatalf("插件订阅失败: %v", err)
	}
	res, err := a.Bus.Publish(bus.Identity{Kind: bus.KindHost}, bus.PublishRequest{
		Topic: "topic/req", Text: "请求", ReplyTo: "topic/reply", CorrelationID: "c-1",
	})
	if err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	a.deliverBus(res, 0)

	out, err := a.BusDrainPlugin("bus-panel", sub.ID, 0)
	if err != nil || len(out.Messages) != 1 {
		t.Fatalf("应只收到请求本身: %+v err=%v", out, err)
	}
	msg := out.Messages[0]
	if msg.Topic != "topic/req" || msg.ReplyTo != "topic/reply" || msg.CorrelationID != "c-1" {
		t.Fatalf("replyTo/correlationId 应原样透传: %+v", msg)
	}
	// 诊断环里只有请求一条：没有宿主自动生成的回复/ack。
	if recent := a.Bus.Recent(); len(recent) != 1 || recent[0].Topic != "topic/req" {
		t.Fatalf("不应有自动回复: %+v", recent)
	}
	// 空窗口也不会补发 ack。
	a.sweepBus(time.Unix(1000, 0))
	if got, err := a.BusDrainPlugin("bus-panel", sub.ID, 0); err != nil || len(got.Messages) != 0 {
		t.Fatalf("sweep 不应补发 ack: %+v err=%v", got, err)
	}
}

// TestBusPluginSubsNotPersisted 守住插件订阅不落盘：重启后只剩 agent 订阅。
func TestBusPluginSubsNotPersisted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	withStatePath(t, path)
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning, Workspace: t.TempDir()}},
		[]*Session{{ID: 5, BotID: 1}},
	)
	if _, err := a.BusSubscribe(1, 5, "topic/x", bus.ModePull, 0, nil, false); err != nil {
		t.Fatalf("agent 订阅失败: %v", err)
	}
	if _, err := a.BusSubscribePlugin("bus-panel", "sys/bot/#", nil, 0); err != nil {
		t.Fatalf("插件订阅失败: %v", err)
	}
	if err := a.SaveState(); err != nil {
		t.Fatalf("落盘失败: %v", err)
	}
	b := &App{}
	b.restore()
	if b.Bus == nil {
		t.Fatal("恢复后应重建 broker")
	}
	for _, v := range b.Bus.Snapshot() {
		if v.PluginID != "" {
			t.Fatalf("插件订阅不应恢复: %+v", v)
		}
	}
	if list := b.Bus.List(1, 5); len(list) != 1 {
		t.Fatalf("agent 订阅应恢复: %+v", list)
	}
}

// TestBusRestoreFiltersDeadOwner 守住恢复时丢弃已删会话/机器人的订阅。
func TestBusRestoreFiltersDeadOwner(t *testing.T) {
	a := newBusApp(
		[]*Bot{{ID: 1, Name: "A", State: BotRunning}},
		[]*Session{{ID: 5, BotID: 1}},
	)
	a.restoreBusSubs([]bus.SubscriptionState{
		{ID: "sub-1", OwnerBotID: 1, OwnerSessionID: 5, Topic: "topic/x", Mode: string(bus.ModePull)},
		{ID: "sub-2", OwnerBotID: 1, OwnerSessionID: 9, Topic: "topic/y", Mode: string(bus.ModePull)},
		{ID: "sub-3", OwnerBotID: 2, OwnerSessionID: 5, Topic: "topic/z", Mode: string(bus.ModePull)},
	})
	if list := a.Bus.List(1, 5); len(list) != 1 || list[0].Topic != "topic/x" {
		t.Fatalf("只应恢复活着的订阅: %+v", list)
	}
}
