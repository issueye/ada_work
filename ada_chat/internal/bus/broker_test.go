package bus

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestTopicValidate 守住主题/过滤器的语法边界。
func TestTopicValidate(t *testing.T) {
	cases := []struct {
		name   string
		topic  string
		filter bool
		ok     bool
	}{
		{"plain", "sys/bot/3/turn-end", false, true},
		{"depth", "a/b/c/d/e/f/g/h", false, true},
		{"too-deep", "a/b/c/d/e/f/g/h/i", false, false},
		{"empty-segment", "a//b", false, false},
		{"bad-char", "a/b c", false, false},
		{"alias-not-canonical", "bot/@me/outbox", false, false},
		{"wildcard-in-topic", "bot/+/outbox", false, false},
		{"filter-plus", "bot/+/outbox", true, true},
		{"filter-hash", "sys/bot/#", true, true},
		{"hash-not-last", "sys/#/bot", true, false},
		{"hash-alone-segment", "sys/##/bot", true, false},
		{"uppercase-not-normalized", "Sys/Bot", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var err error
			if c.filter {
				err = ValidateFilter(c.topic)
			} else {
				err = ValidateTopic(c.topic)
			}
			if c.ok && err != nil {
				t.Fatalf("%q 应合法: %v", c.topic, err)
			}
			if !c.ok && err == nil {
				t.Fatalf("%q 应非法", c.topic)
			}
		})
	}
	if err := ValidateTopic(Normalize("Sys/Bot")); err != nil {
		t.Fatalf("归一化后应合法: %v", err)
	}
}

// TestTopicMatch 守住 MQTT 风格的 +/# 语义。
func TestTopicMatch(t *testing.T) {
	cases := []struct {
		filter string
		topic  string
		ok     bool
	}{
		{"bot/12/inbox", "bot/12/inbox", true},
		{"bot/12/inbox", "bot/13/inbox", false},
		{"bot/+/inbox", "bot/13/inbox", true},
		{"bot/+/outbox", "bot/13/inbox", false},
		{"sys/bot/#", "sys/bot/3/turn-end", true},
		{"sys/bot/#", "sys/bot", true},
		{"a/+/c", "a/b/c", true},
		{"a/+/c", "a/c", false},
		{"#", "any/thing", true},
		{"a/b", "a/b/c", false},
		{"a/b/c", "a/b", false},
	}
	for _, c := range cases {
		if got := Match(c.filter, c.topic); got != c.ok {
			t.Fatalf("Match(%q,%q)=%v，期望 %v", c.filter, c.topic, got, c.ok)
		}
	}
}

// TestExpandAliases 守住 @me/@team 只指自己、@session 未实现。
func TestExpandAliases(t *testing.T) {
	if got, err := ExpandAliases("bot/@me/outbox", 7, 3); err != nil || got != "bot/7/outbox" {
		t.Fatalf("展开失败: %q %v", got, err)
	}
	if got, err := ExpandAliases("team/@team/chat", 7, 3); err != nil || got != "team/3/chat" {
		t.Fatalf("展开失败: %q %v", got, err)
	}
	if _, err := ExpandAliases("bot/@me/inbox", 0, 3); CodeOf(err) != CodeDenied {
		t.Fatalf("缺机器人身份应拒绝: %v", err)
	}
	if _, err := ExpandAliases("team/@team/chat", 7, 0); CodeOf(err) != CodeDenied {
		t.Fatalf("缺组身份应拒绝: %v", err)
	}
	if _, err := ExpandAliases("sys/session/@session/x", 7, 3); CodeOf(err) != CodeUnimplemented {
		t.Fatalf("@session 应未实现: %v", err)
	}
	if _, err := ExpandAliases("bot/@me2/x", 7, 3); CodeOf(err) != CodeInvalid {
		t.Fatalf("未知别名应非法: %v", err)
	}
}

// TestInboxTopic 守住主题生成不拼名字。
func TestInboxTopic(t *testing.T) {
	if InboxTopic(12) != "bot/12/inbox" || OutboxTopic(12) != "bot/12/outbox" || TeamChatTopic(3) != "team/3/chat" {
		t.Fatal("主题生成不符合契约")
	}
}

func newTestBroker(t *testing.T, limits Limits, clock func() time.Time) *Broker {
	t.Helper()
	return New(Options{Boot: "test", Clock: clock, Limits: limits})
}

// TestPublishIdentity 守住 from 与保留 attrs 由 broker 覆盖。
func TestPublishIdentity(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	if sub := b.AddInbox(2); sub == nil || sub.ID != "inbox-2" || !sub.HostOwned {
		t.Fatalf("inbox 创建失败: %+v", sub)
	}
	if sub := b.AddInbox(2); sub.ID != "inbox-2" {
		t.Fatalf("inbox 应幂等: %+v", sub)
	}
	id := Identity{Kind: KindAgent, BotID: 1, Name: "A", SessionID: 5}
	res, err := b.Publish(id, PublishRequest{
		Topic: "bot/2/inbox",
		Text:  "hi",
		Attrs: map[string]string{"botId": "999", "sessionId": "999", "k": "v"},
	})
	if err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if res.Envelope.From.BotID != 1 || res.Envelope.From.Name != "A" || res.Envelope.From.Kind != KindAgent {
		t.Fatalf("from 没有按身份填写: %+v", res.Envelope.From)
	}
	if res.Envelope.Attrs["botId"] != "1" || res.Envelope.Attrs["sessionId"] != "5" {
		t.Fatalf("保留 attrs 应被覆盖: %+v", res.Envelope.Attrs)
	}
	if res.Envelope.Attrs["k"] != "v" {
		t.Fatalf("普通 attrs 应保留: %+v", res.Envelope.Attrs)
	}
	if len(res.Matches) != 1 || res.Matches[0].ID != "inbox-2" {
		t.Fatalf("inbox 匹配失败: %+v", res.Matches)
	}
}

// TestUISubscribe 守住 UI 插件订阅：只读 pull、归属校验、不落盘、卸载回收。
func TestUISubscribe(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	sub, err := b.SubscribeUI("bus-panel", "topic/#", nil, 0)
	if err != nil || sub.Target != TargetUI || sub.Mode != ModePull || sub.PluginID != "bus-panel" {
		t.Fatalf("插件订阅失败: %+v err=%v", sub, err)
	}
	if _, err := b.SubscribeUI("bus-panel", "topic/#", nil, 0); CodeOf(err) != CodeInvalid {
		t.Fatalf("重复订阅应拒绝: %v", err)
	}
	if _, err := b.SubscribeUI("", "topic/x", nil, 0); CodeOf(err) != CodeInvalid {
		t.Fatalf("缺插件 id 应拒绝: %v", err)
	}
	if _, err := b.SubscribeUI("p", "topic/x", map[string]string{"": "v"}, 0); CodeOf(err) != CodeInvalid {
		t.Fatalf("空 where 键应拒绝: %v", err)
	}
	sub2, err := b.SubscribeUI("bus-panel", "topic/x", map[string]string{"k": "v"}, time.Hour)
	if err != nil {
		t.Fatalf("带 where 的订阅失败: %v", err)
	}

	res, err := b.Publish(Identity{Kind: KindHost}, PublishRequest{
		Topic: "topic/x", Text: "事件", Attrs: map[string]string{"k": "v"},
	})
	if err != nil || len(res.Matches) != 2 {
		t.Fatalf("两条插件订阅都应命中: %+v err=%v", res.Matches, err)
	}
	for _, m := range res.Matches {
		if !b.Enqueue(m, res.Envelope) {
			t.Fatalf("入队失败: %s", m.ID)
		}
	}

	one, err := b.DrainUI("bus-panel", sub.ID, 0)
	if err != nil || len(one.Messages) != 1 || one.Messages[0].Topic != "topic/x" {
		t.Fatalf("按订阅取走失败: %+v err=%v", one, err)
	}
	all, err := b.DrainUI("bus-panel", "", 0)
	if err != nil || len(all.Messages) != 1 || all.Messages[0].ID != res.Envelope.ID {
		t.Fatalf("合并取走应只剩 sub2: %+v err=%v", all, err)
	}
	if _, err := b.DrainUI("other", sub.ID, 0); CodeOf(err) != CodeDenied {
		t.Fatalf("别人的订阅应拒绝: %v", err)
	}
	if _, err := b.UnsubscribeUI("other", sub.ID); CodeOf(err) != CodeDenied {
		t.Fatalf("别人取消应拒绝: %v", err)
	}
	if ok, err := b.UnsubscribeUI("bus-panel", sub.ID); err != nil || !ok {
		t.Fatalf("本人取消应成功: %v %v", ok, err)
	}
	// agent 的取消入口不能碰插件订阅。
	if _, err := b.Unsubscribe(1, 10, sub2.ID); CodeOf(err) != CodeDenied {
		t.Fatalf("agent 不应能取消插件订阅: %v", err)
	}
	if n := len(b.States()); n != 0 {
		t.Fatalf("插件订阅不应落盘: %d", n)
	}
	if n := b.RemoveForPlugin("bus-panel"); n != 1 {
		t.Fatalf("卸载应回收 1 条订阅: %d", n)
	}
	if n := b.RemoveAllPlugins(); n != 0 {
		t.Fatalf("已回收的订阅不应再计数: %d", n)
	}
}

// TestUISubscribeLimit 守住每个插件的订阅条数上限。
func TestUISubscribeLimit(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxSubsPerPlugin = 1
	b := newTestBroker(t, limits, func() time.Time { return time.Unix(1000, 0) })
	if _, err := b.SubscribeUI("bus-panel", "topic/a", nil, 0); err != nil {
		t.Fatalf("第 1 条应成功: %v", err)
	}
	if _, err := b.SubscribeUI("bus-panel", "topic/b", nil, 0); CodeOf(err) != CodeLimit {
		t.Fatalf("第 2 条应超限: %v", err)
	}
	// 配额按插件计：另一个插件不受影响。
	if _, err := b.SubscribeUI("other-panel", "topic/a", nil, 0); err != nil {
		t.Fatalf("另一个插件应可订阅: %v", err)
	}
}

// TestDropAggregation 守住 sys/bus/drop 的窗口聚合：同类合并、取走后清空。
func TestDropAggregation(t *testing.T) {
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return time.Unix(1000, 0) })
	sub, err := b.Subscribe(1, 10, "topic/x", ModePull, 0, nil, false)
	if err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	for i := 0; i < 3; i++ {
		b.Drop(sub, "queue-full")
	}
	b.Drop(sub, "expired")

	recs := b.TakeDrops()
	if len(recs) != 2 {
		t.Fatalf("应聚合成 2 条丢弃记录: %+v", recs)
	}
	if recs[0].Count != 3 || recs[0].Reason != "queue-full" || recs[0].SubscriptionID != sub.ID || recs[0].Topic != "topic/x" {
		t.Fatalf("条数最多的原因应排第一: %+v", recs[0])
	}
	if recs[1].Reason != "expired" || recs[1].Count != 1 {
		t.Fatalf("各原因应独立计数: %+v", recs[1])
	}
	if again := b.TakeDrops(); len(again) != 0 {
		t.Fatalf("取走后应清空: %+v", again)
	}
}

// TestFanoutDropAggregation 守住「扇出超限」也计入丢弃窗口：没有具体订阅可归属时
// 用合成 id 聚合成一条 fanout 记录。
func TestFanoutDropAggregation(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxFanout = 1
	b := newTestBroker(t, limits, func() time.Time { return time.Unix(1000, 0) })
	if _, err := b.Subscribe(1, 10, "topic/x", ModePull, 0, nil, false); err != nil {
		t.Fatalf("第 1 条订阅失败: %v", err)
	}
	if _, err := b.Subscribe(2, 20, "topic/x", ModePull, 0, nil, false); err != nil {
		t.Fatalf("第 2 条订阅失败: %v", err)
	}
	res, err := b.Publish(Identity{Kind: KindHost}, PublishRequest{Topic: "topic/x", Text: "事件"})
	if err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if len(res.Matches) != 1 || res.Dropped != 1 {
		t.Fatalf("扇出上限应只投 1 个: %+v", res)
	}
	recs := b.TakeDrops()
	if len(recs) != 1 || recs[0].Reason != "fanout" || recs[0].Count != 1 ||
		recs[0].SubscriptionID != "(fanout)" || recs[0].Topic != "topic/x" {
		t.Fatalf("扇出丢弃记录不符: %+v", recs)
	}
}

// TestDrainResultWireFields 守住 bus.drain 的线上字段名：agent 侧读 `messages`，
// 缺 JSON tag 会变成 `Messages`，订阅方永远看到空队列（ISSUE-1 的根因）。
func TestDrainResultWireFields(t *testing.T) {
	raw, err := json.Marshal(DrainResult{
		Messages: []Envelope{{ID: "b-1", Topic: "topic/x", Text: "hi"}},
		Dropped:  1,
		More:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{`"messages"`, `"dropped"`, `"more"`, `"topic"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("bus.drain 线上字段缺少 %s: %s", want, text)
		}
	}
	if strings.Contains(text, `"Messages"`) || strings.Contains(text, `"Dropped"`) {
		t.Fatalf("bus.drain 字段不应是 Go 默认大写名: %s", text)
	}
}

// TestSubscriptionOwnership 守住订阅只能由本人取消。
func TestSubscriptionOwnership(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	sub, err := b.Subscribe(1, 10, "sys/bot/#", ModePull, 0, nil, false)
	if err != nil || sub.Mode != ModePull {
		t.Fatalf("订阅失败: %v", err)
	}
	if _, err := b.Unsubscribe(2, 10, sub.ID); CodeOf(err) != CodeDenied {
		t.Fatalf("别人取消应拒绝: %v", err)
	}
	if ok, err := b.Unsubscribe(1, 10, sub.ID); err != nil || !ok {
		t.Fatalf("本人取消应成功: %v %v", ok, err)
	}
	if ok, err := b.Unsubscribe(1, 10, sub.ID); err != nil || ok {
		t.Fatalf("重复取消应返回 false: %v %v", ok, err)
	}
	if _, err := b.Subscribe(1, 10, "sys/bus/#", ModePull, 0, nil, false); err != nil {
		t.Fatalf("这里只测所有权，ACL 在 app 层: %v", err)
	}
}

// TestSubscribeLimits 守住每机器人 8 条上限与默认模式。
func TestSubscribeLimits(t *testing.T) {
	now := time.Unix(1000, 0)
	limits := DefaultLimits()
	limits.MaxSubsPerBot = 2
	b := newTestBroker(t, limits, func() time.Time { return now })
	if _, err := b.Subscribe(1, 10, "topic/a", "", 0, nil, false); err != nil {
		t.Fatalf("第 1 条应成功: %v", err)
	}
	if _, err := b.Subscribe(1, 10, "topic/b", ModeAuto, 0, nil, false); err != nil {
		t.Fatalf("第 2 条应成功: %v", err)
	}
	if _, err := b.Subscribe(1, 10, "topic/a", ModeAuto, 0, nil, false); CodeOf(err) != CodeInvalid {
		t.Fatalf("同主题不同模式也应拒绝重复: %v", err)
	}
	if _, err := b.Subscribe(1, 10, "topic/c", ModePull, 0, nil, false); CodeOf(err) != CodeLimit {
		t.Fatalf("第 3 个主题应超限: %v", err)
	}
	// 配额按会话计：同一机器人的另一个会话不受影响（团队任务每次都是新会话）。
	if _, err := b.Subscribe(1, 11, "topic/c", ModePull, 0, nil, false); err != nil {
		t.Fatalf("另一个会话应可订阅: %v", err)
	}
}

// TestDigestAccepted 守住 digest 作为队列合并模式可用（v1 与 pull 同队列）。
func TestDigestAccepted(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	sub, err := b.Subscribe(1, 10, "sys/bot/+/state", ModeDigest, 0, nil, false)
	if err != nil || sub.Mode != ModeDigest {
		t.Fatalf("digest 应可订阅: %+v err=%v", sub, err)
	}
}

// TestDigestWindow 守住 digest 的窗口 flush 条件与取走语义。
func TestDigestWindow(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	sub, err := b.Subscribe(1, 10, "topic/x", ModeDigest, 0, nil, false)
	if err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	b.Enqueue(sub, Envelope{ID: "m1", Seq: 1, Topic: "topic/x", Text: "事件"})
	if ready := b.ReadyDigests(now.Add(4*time.Second), 5*time.Second); len(ready) != 0 {
		t.Fatalf("窗口内不应就绪: %+v", ready)
	}
	now = now.Add(5 * time.Second)
	if ready := b.ReadyDigests(now, 5*time.Second); len(ready) != 1 || ready[0].ID != sub.ID {
		t.Fatalf("窗口到应就绪: %+v", ready)
	}
	msgs := b.TakeDigest(sub, 32)
	if len(msgs) != 1 || msgs[0].ID != "m1" || len(sub.queue) != 0 {
		t.Fatalf("取走不符: %+v queue=%d", msgs, len(sub.queue))
	}
}

// TestWhereFilter 守住 attrs 相等过滤；缺键不等于空值。
func TestWhereFilter(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	if _, err := b.Subscribe(1, 10, "topic/x", ModePull, 0, map[string]string{"k": "v"}, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	hit, err := b.Publish(Identity{Kind: KindHost, Name: "宿主"}, PublishRequest{
		Topic: "topic/x", Text: "hit", Attrs: map[string]string{"k": "v"},
	})
	if err != nil || len(hit.Matches) != 1 {
		t.Fatalf("命中不符: %+v err=%v", hit, err)
	}
	miss, err := b.Publish(Identity{Kind: KindHost, Name: "宿主"}, PublishRequest{
		Topic: "topic/x", Text: "miss", Attrs: map[string]string{"k": "other"},
	})
	if err != nil || len(miss.Matches) != 0 {
		t.Fatalf("不命中却匹配了: %+v err=%v", miss, err)
	}
	// 缺键不等于空值：空字符串过滤也必须要求 attrs 里真的有这个键。
	empty, err := b.Publish(Identity{Kind: KindHost, Name: "宿主"}, PublishRequest{
		Topic: "topic/x", Text: "empty", Attrs: map[string]string{"other": ""},
	})
	if err != nil || len(empty.Matches) != 0 {
		t.Fatalf("缺键不应匹配空值过滤: %+v err=%v", empty, err)
	}
}

// TestWhereLimit 守住 where 项数上限。
func TestWhereLimit(t *testing.T) {
	now := time.Unix(1000, 0)
	limits := DefaultLimits()
	limits.MaxWhere = 1
	b := newTestBroker(t, limits, func() time.Time { return now })
	if _, err := b.Subscribe(1, 10, "topic/x", ModePull, 0, map[string]string{"a": "1", "b": "2"}, false); CodeOf(err) != CodeLimit {
		t.Fatalf("where 超项应 ELIMIT: %v", err)
	}
}

// TestQueueDrain 守住 pull 队列的 FIFO、跨订阅合并与 more。
func TestQueueDrain(t *testing.T) {
	now := time.Unix(1000, 0)
	limits := DefaultLimits()
	limits.MaxDrainMessages = 2
	limits.MaxDrainRunes = 100
	b := newTestBroker(t, limits, func() time.Time { return now })
	sa, _ := b.Subscribe(1, 10, "topic/a", ModePull, 0, nil, false)
	sb, _ := b.Subscribe(1, 10, "topic/b", ModePull, 0, nil, false)
	if !b.Enqueue(sa, Envelope{ID: "m1", Seq: 1, Topic: "topic/a", Text: "a"}) ||
		!b.Enqueue(sb, Envelope{ID: "m2", Seq: 2, Topic: "topic/b", Text: "b"}) ||
		!b.Enqueue(sa, Envelope{ID: "m3", Seq: 3, Topic: "topic/a", Text: "c"}) {
		t.Fatal("入队失败")
	}
	res, err := b.Drain(1, 10, "", 0)
	if err != nil {
		t.Fatalf("取走失败: %v", err)
	}
	if len(res.Messages) != 2 || res.Messages[0].ID != "m1" || res.Messages[1].ID != "m2" || !res.More {
		t.Fatalf("跨订阅应按 seq 合并并返回 more: %+v", res)
	}
	if res.Dropped != 0 {
		t.Fatalf("不应有丢弃: %+v", res)
	}
	res, err = b.Drain(1, 10, "", 0)
	if err != nil || len(res.Messages) != 1 || res.Messages[0].ID != "m3" || res.More {
		t.Fatalf("第二次应取到 m3: %+v %v", res, err)
	}
	res, err = b.Drain(2, 10, "", 0)
	if err != nil || len(res.Messages) != 0 {
		t.Fatalf("没有订阅的身份应返回空队列: %+v %v", res, err)
	}
	if _, err := b.Drain(1, 10, sa.ID, 0); err != nil {
		t.Fatalf("指定订阅取走应成功: %v", err)
	}
}

// TestQueueDropAndTTL 守住队列上限、host 上限与过期清理。
func TestQueueDropAndTTL(t *testing.T) {
	now := time.Unix(1000, 0)
	limits := DefaultLimits()
	limits.MaxQueueMessages = 2
	limits.MaxQueueBytes = 1024
	limits.MaxHostBytes = 2048
	limits.MessageTTL = time.Second
	b := newTestBroker(t, limits, func() time.Time { return now })
	sub, _ := b.Subscribe(1, 10, "topic/a", ModePull, 0, nil, false)
	for i := 1; i <= 3; i++ {
		b.Enqueue(sub, Envelope{ID: "m", Seq: int64(i), Topic: "topic/a", Text: "x"})
	}
	if sub.dropped != 1 || sub.lastDrop != "queue-full" {
		t.Fatalf("超上限应丢最旧: %+v", sub)
	}
	now = now.Add(2 * time.Second)
	res, err := b.Drain(1, 10, "", 0)
	if err != nil {
		t.Fatalf("取走失败: %v", err)
	}
	if len(res.Messages) != 0 || res.Dropped != 3 {
		// 队列里 2 条过期 + 之前丢的 1 条；Drain 返回 droppedSince=3（丢最旧 1 + 过期 2）。
		t.Fatalf("过期消息应被清掉: %+v", res)
	}
}

// TestAutoRate 守住三档开轮频率；隐式 inbox 不受限。
func TestAutoRate(t *testing.T) {
	now := time.Unix(1000, 0)
	limits := DefaultLimits()
	b := newTestBroker(t, limits, func() time.Time { return now })
	sub, _ := b.Subscribe(1, 10, "sys/bot/+/state", ModeAuto, 0, nil, false)
	for i := 0; i < 3; i++ {
		if !b.AllowAuto(sub) {
			t.Fatalf("第 %d 次应允许", i+1)
		}
		now = now.Add(time.Second)
	}
	if b.AllowAuto(sub) {
		t.Fatal("第 4 次应超每订阅上限")
	}
	// 隐式 inbox 是 bot_send 的落点，不参与 auto 限额。
	inbox := b.AddInbox(2)
	for i := 0; i < 10; i++ {
		if !b.AllowAuto(inbox) {
			t.Fatalf("inbox 第 %d 次不应被限", i+1)
		}
	}
}

// TestAutoRateHostCap 守住宿主级 20 次/分钟。
func TestAutoRateHostCap(t *testing.T) {
	now := time.Unix(1000, 0)
	limits := DefaultLimits()
	limits.AutoPerHostPerMin = 1
	limits.AutoPerSubPerMin = 10
	limits.AutoPerBotPerMin = 10
	b := newTestBroker(t, limits, func() time.Time { return now })
	s1, _ := b.Subscribe(1, 10, "topic/a", ModeAuto, 0, nil, false)
	s2, _ := b.Subscribe(2, 20, "topic/a", ModeAuto, 0, nil, false)
	if !b.AllowAuto(s1) {
		t.Fatal("第一次应允许")
	}
	if b.AllowAuto(s2) {
		t.Fatal("宿主上限应拦住第二个机器人")
	}
}

// TestPublishQuota 守住发布令牌桶。
func TestPublishQuota(t *testing.T) {
	now := time.Unix(1000, 0)
	limits := DefaultLimits()
	limits.PublishPerMin = 60
	limits.PublishBurst = 3
	b := newTestBroker(t, limits, func() time.Time { return now })
	id := Identity{Kind: KindAgent, BotID: 1, SessionID: 10}
	for i := 0; i < 3; i++ {
		if _, err := b.Publish(id, PublishRequest{Topic: "topic/a", Text: "x"}); err != nil {
			t.Fatalf("第 %d 次应允许: %v", i+1, err)
		}
	}
	if _, err := b.Publish(id, PublishRequest{Topic: "topic/a", Text: "x"}); CodeOf(err) != CodeRateLimit {
		t.Fatalf("突发用尽应限流: %v", err)
	}
	// 宿主发布不受限。
	for i := 0; i < 5; i++ {
		if _, err := b.Publish(Identity{Kind: KindHost, Name: "宿主"}, PublishRequest{Topic: "sys/test", Text: "x"}); err != nil {
			t.Fatalf("宿主发布不应限流: %v", err)
		}
	}
}

// TestPublishLimits 守住正文/attrs/字段上限。
func TestPublishLimits(t *testing.T) {
	now := time.Unix(1000, 0)
	limits := DefaultLimits()
	limits.MaxTextRunes = 2
	limits.MaxAttrs = 1
	limits.MaxAttrValue = 2
	b := newTestBroker(t, limits, func() time.Time { return now })
	id := Identity{Kind: KindAgent, BotID: 1, SessionID: 10}
	if _, err := b.Publish(id, PublishRequest{Topic: "topic/a", Text: "abc"}); CodeOf(err) != CodeLimit {
		t.Fatalf("正文超长应拒绝: %v", err)
	}
	if _, err := b.Publish(id, PublishRequest{Topic: "topic/a", Text: "a", Attrs: map[string]string{"a": "b", "c": "d"}}); CodeOf(err) != CodeLimit {
		t.Fatalf("attrs 超数量应拒绝: %v", err)
	}
	if _, err := b.Publish(id, PublishRequest{Topic: "topic/a", Text: "a", Attrs: map[string]string{"a": "abc"}}); CodeOf(err) != CodeLimit {
		t.Fatalf("attrs 值超长应拒绝: %v", err)
	}
	if _, err := b.Publish(id, PublishRequest{Topic: "topic/a", Text: "a", ReplyTo: "a b"}); CodeOf(err) != CodeInvalid {
		t.Fatalf("非法 replyTo 应拒绝: %v", err)
	}
}

// TestPluginPublish 守住 UI 插件作为 plugin 来源的身份。
func TestPluginPublish(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	res, err := b.Publish(Identity{Kind: KindPlugin, PluginID: "bus-panel"}, PublishRequest{
		Topic: "topic/ui", Text: "来自面板",
	})
	if err != nil {
		t.Fatalf("插件发布失败: %v", err)
	}
	if res.Envelope.From.Kind != KindPlugin || res.Envelope.From.PluginID != "bus-panel" {
		t.Fatalf("插件身份不符: %+v", res.Envelope.From)
	}
	if _, err := b.Publish(Identity{Kind: KindPlugin}, PublishRequest{Topic: "topic/ui", Text: "x"}); CodeOf(err) != CodeInvalid {
		t.Fatalf("缺 pluginId 应拒绝: %v", err)
	}
}

// TestReplyMetadata 守住 replyTo/correlationId 原样进信封。
func TestReplyMetadata(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	res, err := b.Publish(Identity{Kind: KindHost, Name: "宿主"}, PublishRequest{
		Topic: "topic/x", Text: "请求", ReplyTo: "bot/2/outbox", CorrelationID: "c-1",
	})
	if err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if res.Envelope.ReplyTo != "bot/2/outbox" || res.Envelope.CorrelationID != "c-1" {
		t.Fatalf("reply 元数据不符: %+v", res.Envelope)
	}
	long := strings.Repeat("x", 65)
	if _, err := b.Publish(Identity{Kind: KindHost, Name: "宿主"}, PublishRequest{
		Topic: "topic/x", Text: "请求", CorrelationID: long,
	}); CodeOf(err) != CodeLimit {
		t.Fatalf("correlationId 应限长: %v", err)
	}
}

// TestPublishFanout 守住扇出上限与 dropped 计数。
func TestPublishFanout(t *testing.T) {
	now := time.Unix(1000, 0)
	limits := DefaultLimits()
	limits.MaxFanout = 2
	b := newTestBroker(t, limits, func() time.Time { return now })
	for i := 0; i < 3; i++ {
		if _, err := b.Subscribe(i+1, 10+i, "topic/x", ModePull, 0, nil, false); err != nil {
			t.Fatalf("订阅失败: %v", err)
		}
	}
	res, err := b.Publish(Identity{Kind: KindHost, Name: "宿主"}, PublishRequest{Topic: "topic/x", Text: "hi"})
	if err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if len(res.Matches) != 2 || res.Dropped != 1 {
		t.Fatalf("扇出上限不符: %+v", res)
	}
}

// TestRestoreAndStates 守住订阅落盘/恢复与 id 递增。
func TestRestoreAndStates(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	sub, _ := b.Subscribe(1, 10, "topic/a", ModePull, time.Hour, nil, false)
	states := b.States()
	if len(states) != 1 || states[0].ID != sub.ID || states[0].Topic != "topic/a" {
		t.Fatalf("States 不符: %+v", states)
	}
	b2 := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	if n := b2.Restore(states); n != 1 {
		t.Fatalf("恢复失败: %d", n)
	}
	if list := b2.List(1, 10); len(list) != 1 || list[0].ID != sub.ID {
		t.Fatalf("恢复后 List 不符: %+v", list)
	}
	next, _ := b2.Subscribe(1, 10, "topic/b", ModePull, 0, nil, false)
	if next.ID != "sub-2" {
		t.Fatalf("恢复后 id 应继续递增: %s", next.ID)
	}
}

// TestSweepRemovesExpired 守住过期订阅清理。
func TestSweepRemovesExpired(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newTestBroker(t, DefaultLimits(), func() time.Time { return now })
	if _, err := b.Subscribe(1, 10, "topic/a", ModePull, time.Second, nil, false); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	now = now.Add(2 * time.Second)
	if n := b.Sweep(now); n != 1 {
		t.Fatalf("过期订阅应被清理: %d", n)
	}
	if list := b.List(1, 10); len(list) != 0 {
		t.Fatalf("清理后仍有订阅: %+v", list)
	}
}
