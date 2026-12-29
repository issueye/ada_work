// bus.go 是宿主侧的消息总线集成：ACL、发布/订阅、投递与会话、订阅持久化。
//
// 分层与 bot_ops.go 一致：所有方法都只能在 UI 线程调用（反向请求经 App.OnUI
// 投递），会话、消息与 broker 状态由 UI 线程独占；broker 本身不加锁。
package app

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"ada_chat/internal/bus"
)

// busTrace 打开总线投递跟踪（ADA_CHAT_BUS_TRACE=1）。默认关闭：它只用于排查
// 「publish 说 matched 但订阅方 drain 为空」这类时序问题。
func busTrace() bool { return strings.TrimSpace(os.Getenv("ADA_CHAT_BUS_TRACE")) != "" }

// BusPublishView 是 bus.publish 的返回，不把内部订阅指针带过线。
type BusPublishView struct {
	ID      string `json:"id"`
	Topic   string `json:"topic"`
	Matched int    `json:"matched"`
	Dropped int    `json:"dropped,omitempty"`
}

// BusSubscribeView 是 bus.subscribe 的返回。
type BusSubscribeView struct {
	ID        string     `json:"id"`
	Topic     string     `json:"topic"`
	Mode      string     `json:"mode"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// BusListView 是 bus.list 的返回：只给调用方自己的订阅与可定位主题。
type BusListView struct {
	BotID         int               `json:"botId"`
	Subscriptions []bus.Info        `json:"subscriptions"`
	Topics        map[string]string `json:"topics"`
	Limits        map[string]int    `json:"limits"`
}

// busBroker 懒初始化 broker；测试直接构造 App 时也能用。
// 它只从 UI 线程调用（反向请求经 OnUI），所以不需要锁。
func (a *App) busBroker() *bus.Broker {
	if a.Bus == nil {
		a.Bus = bus.New(bus.Options{})
		a.ensureBusInboxes()
	}
	return a.Bus
}

// ensureBusInboxes 为当前工作台的每个机器人补齐隐式 inbox 订阅。
// AddInbox 幂等；机器人新增/恢复后调用一次即可。
func (a *App) ensureBusInboxes() {
	if a.Bus == nil {
		return
	}
	for _, b := range a.Bots {
		if b != nil {
			a.Bus.AddInbox(b.ID)
		}
	}
}

// BusPublish 以某个机器人的身份发布一条消息。
// topic 里的 @me 在这里展开；ACL 在 broker 之前判定，失败不发布。
func (a *App) BusPublish(botID, sessionID int, req bus.PublishRequest) (BusPublishView, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return BusPublishView{}, fmt.Errorf("机器人不存在")
	}
	if sessionID <= 0 {
		return BusPublishView{}, fmt.Errorf("发布需要会话身份")
	}
	b := a.busBroker()
	a.ensureBusInboxes()
	topic, err := a.expandBusTopic(req.Topic, bot)
	if err != nil {
		return BusPublishView{}, err
	}
	if err := bus.ValidateTopic(topic); err != nil {
		return BusPublishView{}, err
	}
	if err := checkPublishACL(topic, bot.ID); err != nil {
		return BusPublishView{}, err
	}
	req.Topic = topic
	if req.ReplyTo != "" {
		reply, rerr := a.expandBusTopic(req.ReplyTo, bot)
		if rerr != nil {
			return BusPublishView{}, rerr
		}
		if err := bus.ValidateTopic(reply); err != nil {
			return BusPublishView{}, err
		}
		req.ReplyTo = reply
	}
	res, err := b.Publish(bus.Identity{
		Kind: bus.KindAgent, BotID: bot.ID, Name: bot.Name, SessionID: sessionID,
	}, req)
	if err != nil {
		return BusPublishView{}, err
	}
	if busTrace() {
		log.Printf("[bus] publish id=%s bot=%d session=%d topic=%s matched=%d dropped=%d",
			res.Envelope.ID, bot.ID, sessionID, res.Envelope.Topic, len(res.Matches), res.Dropped)
	}
	a.deliverBus(res, sessionID)
	// 宿主识别插件激活/待同意通知(不依赖 UI 插件订阅):投递完成后
	// 回调界面层重扫/展示。只在 agent 身份的发布路径上识别。
	a.notePluginNotice(bot.ID, topic, req.Text, req.Attrs)
	return BusPublishView{ID: res.Envelope.ID, Topic: res.Envelope.Topic, Matched: len(res.Matches), Dropped: res.Dropped}, nil
}

// BusPublishPlugin 是 UI 插件发布入口：插件只能发布 topic/* 公共主题，
// 不能冒充宿主事件或机器人私信；from.kind=plugin 由 broker 填写。
func (a *App) BusPublishPlugin(pluginID, topic, text string, attrs map[string]string) (BusPublishView, error) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return BusPublishView{}, fmt.Errorf("插件 id 不能为空")
	}
	topic = bus.Normalize(strings.TrimSpace(topic))
	if err := bus.ValidateTopic(topic); err != nil {
		return BusPublishView{}, err
	}
	if !strings.HasPrefix(topic, "topic/") {
		return BusPublishView{}, bus.Denied("UI 插件只能发布 topic/* 公共主题")
	}
	b := a.busBroker()
	res, err := b.Publish(bus.Identity{Kind: bus.KindPlugin, PluginID: pluginID}, bus.PublishRequest{
		Topic: topic, Text: text, Attrs: attrs,
	})
	if err != nil {
		return BusPublishView{}, err
	}
	a.deliverBus(res, 0)
	return BusPublishView{ID: res.Envelope.ID, Topic: res.Envelope.Topic, Matched: len(res.Matches), Dropped: res.Dropped}, nil
}

// BusSubscribe 建一条 agent 订阅。别名在这里展开，ACL 在建订阅前判定。
func (a *App) BusSubscribe(botID, sessionID int, topic string, mode bus.Mode, expiresIn time.Duration, where map[string]string, allowSelf bool) (BusSubscribeView, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return BusSubscribeView{}, fmt.Errorf("机器人不存在")
	}
	if sessionID <= 0 {
		return BusSubscribeView{}, fmt.Errorf("订阅需要会话身份")
	}
	b := a.busBroker()
	a.ensureBusInboxes()
	filter, err := a.expandBusTopic(topic, bot)
	if err != nil {
		return BusSubscribeView{}, err
	}
	if err := bus.ValidateFilter(filter); err != nil {
		return BusSubscribeView{}, err
	}
	if err := checkSubscribeACL(filter, bot.ID, a.LeadersOf(bot.ID)); err != nil {
		return BusSubscribeView{}, err
	}
	sub, err := b.Subscribe(bot.ID, sessionID, filter, mode, expiresIn, where, allowSelf)
	if err != nil {
		return BusSubscribeView{}, err
	}
	if busTrace() {
		log.Printf("[bus] subscribe sub=%s bot=%d session=%d topic=%s mode=%s", sub.ID, bot.ID, sessionID, sub.Topic, sub.Mode)
	}
	a.persist()
	view := BusSubscribeView{ID: sub.ID, Topic: sub.Topic, Mode: string(sub.Mode)}
	if !sub.ExpiresAt.IsZero() {
		t := sub.ExpiresAt
		view.ExpiresAt = &t
	}
	return view, nil
}

// BusUnsubscribe 取消调用方自己的订阅；成功时落盘。
func (a *App) BusUnsubscribe(botID, sessionID int, id string) (bool, error) {
	if a.Bus == nil {
		return false, nil
	}
	ok, err := a.Bus.Unsubscribe(botID, sessionID, id)
	if err != nil {
		return false, err
	}
	if ok {
		a.persist()
	}
	return ok, nil
}

// BusSubscribePlugin 是 UI 插件的订阅入口：消息进订阅队列，由 host.bus.poll 取走；
// 插件订阅不落盘，插件卸载时随宿主回收。
//
// 插件订阅是只读诊断能力：可以读任何合法过滤器（含 `sys/bus`——UI 插件与宿主同进程，
// 能力白名单在装载时校验；agent 侧仍然禁止订阅 `sys/bus`）。
func (a *App) BusSubscribePlugin(pluginID, topic string, where map[string]string, expiresIn time.Duration) (BusSubscribeView, error) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return BusSubscribeView{}, fmt.Errorf("插件 id 不能为空")
	}
	topic = bus.Normalize(strings.TrimSpace(topic))
	if strings.Contains(topic, "@") {
		return BusSubscribeView{}, bus.Invalid("UI 插件订阅不支持别名")
	}
	if err := bus.ValidateFilter(topic); err != nil {
		return BusSubscribeView{}, err
	}
	b := a.busBroker()
	sub, err := b.SubscribeUI(pluginID, topic, where, expiresIn)
	if err != nil {
		return BusSubscribeView{}, err
	}
	view := BusSubscribeView{ID: sub.ID, Topic: sub.Topic, Mode: string(sub.Mode)}
	if !sub.ExpiresAt.IsZero() {
		t := sub.ExpiresAt
		view.ExpiresAt = &t
	}
	return view, nil
}

// BusUnsubscribePlugin 取消一条 UI 插件订阅。
func (a *App) BusUnsubscribePlugin(pluginID, id string) (bool, error) {
	if a.Bus == nil {
		return false, nil
	}
	return a.Bus.UnsubscribeUI(pluginID, id)
}

// BusUIDrain 是 host.bus.poll 的返回；More 表示队列里还有没取完的消息。
type BusUIDrain struct {
	SubscriptionID string         `json:"subscriptionId,omitempty"`
	Messages       []BusUIMessage `json:"messages"`
	Dropped        int            `json:"dropped,omitempty"`
	More           bool           `json:"more,omitempty"`
}

// BusUIMessage 是 UI 插件可见的一条总线消息；正文按展示上限截断，
// 不把 64K 的 agent 正文整段塞进 UI 的 JSON 边界。
type BusUIMessage struct {
	ID            string            `json:"id"`
	Topic         string            `json:"topic"`
	From          string            `json:"from"`
	Kind          string            `json:"kind"`
	At            string            `json:"at"`
	Text          string            `json:"text"`
	Attrs         map[string]string `json:"attrs,omitempty"`
	ReplyTo       string            `json:"replyTo,omitempty"`
	CorrelationID string            `json:"correlationId,omitempty"`
}

// BusDrainPlugin 取走某个插件的订阅队列；subscriptionID 为空时合并该插件的全部订阅。
func (a *App) BusDrainPlugin(pluginID, subscriptionID string, limit int) (BusUIDrain, error) {
	if a.Bus == nil {
		return BusUIDrain{Messages: []BusUIMessage{}}, nil
	}
	res, err := a.Bus.DrainUI(pluginID, subscriptionID, limit)
	if err != nil {
		return BusUIDrain{Messages: []BusUIMessage{}}, err
	}
	out := BusUIDrain{SubscriptionID: subscriptionID, Dropped: res.Dropped, More: res.More, Messages: make([]BusUIMessage, 0, len(res.Messages))}
	for _, env := range res.Messages {
		out.Messages = append(out.Messages, BusUIMessage{
			ID: env.ID, Topic: env.Topic, From: fromName(env), Kind: string(env.From.Kind),
			At: env.At.Format(time.RFC3339), Text: clipBusText(env.Text, busUIPollTextRunes),
			Attrs: env.Attrs, ReplyTo: env.ReplyTo, CorrelationID: env.CorrelationID,
		})
	}
	return out, nil
}

// BusRemovePlugin 回收某个 UI 插件的全部订阅；插件停用/卸载时调用。
func (a *App) BusRemovePlugin(pluginID string) int {
	if a.Bus == nil {
		return 0
	}
	return a.Bus.RemoveForPlugin(pluginID)
}

// BusRemoveAllPluginSubs 回收全部 UI 插件订阅；插件运行时整体重启时调用。
func (a *App) BusRemoveAllPluginSubs() int {
	if a.Bus == nil {
		return 0
	}
	return a.Bus.RemoveAllPlugins()
}

// SetBusUIHook 注册「UI 插件订阅收到消息」的实时通知。通知只带订阅 id 与
// 队列深度，插件收到后自己调 host.bus.poll 取正文，避免同一条消息被投两次。
func (a *App) SetBusUIHook(fn func(pluginID, subscriptionID string, queue int)) {
	a.onBusUI = fn
}

// busUIPollTextRunes 是 UI poll 拉取时正文的截断上限(rune):
// 面板要 JSON.parse 的正文必须按此上限设计,超长会被静默截断。
// 数值是对外契约,技能 fullstack.md 限额表必须同步
// (门禁见 docs_coverage_test.go)。
const busUIPollTextRunes = 4000

// clipBusText 截断过长的正文，保留换行；UI 面板不展示完整 agent 长文。
func clipBusText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// BusList 返回调用方自己的订阅、可定位主题与限额。
func (a *App) BusList(botID, sessionID int) BusListView {
	b := a.busBroker()
	a.ensureBusInboxes()
	topics := map[string]string{
		"inbox":  bus.InboxTopic(botID),
		"outbox": bus.OutboxTopic(botID),
		"events": "sys/bot/" + strconv.Itoa(botID) + "/#",
	}
	// 任务事件按 leader 分主题;成员在多个名单里时逐个列出,不猜一个。
	for _, leaderID := range a.LeadersOf(botID) {
		topics["tasks/"+strconv.Itoa(leaderID)] = bus.BotTaskTopic(leaderID)
	}
	return BusListView{BotID: botID, Subscriptions: b.List(botID, sessionID), Topics: topics, Limits: busLimitMap(b.Limits())}
}

// BusDrain 取走调用方自己的 pull 队列。
func (a *App) BusDrain(botID, sessionID int, subscriptionID string, limit int) (bus.DrainResult, error) {
	if a.Bus == nil {
		return bus.DrainResult{Messages: []bus.Envelope{}}, nil
	}
	res, err := a.Bus.Drain(botID, sessionID, subscriptionID, limit)
	if busTrace() {
		log.Printf("[bus] drain bot=%d session=%d sub=%q -> msgs=%d dropped=%d more=%v err=%v",
			botID, sessionID, subscriptionID, len(res.Messages), res.Dropped, res.More, err)
	}
	return res, err
}

// BusPanelSubscription 是面板里的一行订阅。
type BusPanelSubscription struct {
	ID         string            `json:"id"`
	OwnerBotID int               `json:"ownerBotId"`
	OwnerName  string            `json:"ownerName"`
	PluginID   string            `json:"pluginId,omitempty"`
	SessionID  int               `json:"sessionId,omitempty"`
	Topic      string            `json:"topic"`
	Mode       string            `json:"mode"`
	Where      map[string]string `json:"where,omitempty"`
	AllowSelf  bool              `json:"allowSelf,omitempty"`
	HostOwned  bool              `json:"hostOwned,omitempty"`
	Queue      int               `json:"queue,omitempty"`
	Dropped    int               `json:"dropped,omitempty"`
	LastDrop   string            `json:"lastDrop,omitempty"`
	CreatedAt  string            `json:"createdAt"`
	ExpiresAt  string            `json:"expiresAt,omitempty"`
}

// BusPanelMessage 是面板里的一条最近消息。
type BusPanelMessage struct {
	ID    string `json:"id"`
	Topic string `json:"topic"`
	From  string `json:"from"`
	At    string `json:"at"`
	Text  string `json:"text"`
}

// BusPanelInfo 是 host.bus.list 返回的总线诊断视图。
type BusPanelInfo struct {
	Available     bool                   `json:"available"`
	Subscriptions []BusPanelSubscription `json:"subscriptions"`
	Recent        []BusPanelMessage      `json:"recent"`
	Summary       bus.Summary            `json:"summary"`
	Limits        map[string]int         `json:"limits"`
}

// BusPanelInfo 读取总线诊断快照；面板只读，不提供发布/取消订阅入口。
func (a *App) BusPanelInfo() BusPanelInfo {
	if a.Bus == nil {
		return BusPanelInfo{Available: false, Subscriptions: []BusPanelSubscription{}, Recent: []BusPanelMessage{}, Limits: busLimitMap(bus.DefaultLimits())}
	}
	b := a.Bus
	subs := b.Snapshot()
	out := make([]BusPanelSubscription, 0, len(subs))
	for _, s := range subs {
		name := "宿主"
		switch {
		case s.PluginID != "":
			name = "插件 " + s.PluginID
		case s.OwnerBotID > 0:
			name = "机器人"
			if bot := a.BotByID(s.OwnerBotID); bot != nil {
				name = bot.Name
			}
		}
		item := BusPanelSubscription{
			ID: s.ID, OwnerBotID: s.OwnerBotID, OwnerName: name, PluginID: s.PluginID, SessionID: s.OwnerSessionID,
			Topic: s.Topic, Mode: s.Mode, Where: s.Where, AllowSelf: s.AllowSelf,
			HostOwned: s.HostOwned, Queue: s.Queue, Dropped: s.Dropped, LastDrop: s.LastDrop,
			CreatedAt: s.CreatedAt.Format(time.RFC3339),
		}
		if !s.ExpiresAt.IsZero() {
			item.ExpiresAt = s.ExpiresAt.Format(time.RFC3339)
		}
		out = append(out, item)
	}
	recent := b.Recent()
	msgs := make([]BusPanelMessage, 0, len(recent))
	for _, r := range recent {
		from := r.From.Name
		if from == "" {
			if r.From.Kind == bus.KindHost {
				from = "宿主"
			} else {
				from = "机器人"
			}
		}
		msgs = append(msgs, BusPanelMessage{ID: r.ID, Topic: r.Topic, From: from, At: r.At.Format(time.RFC3339), Text: r.Text})
	}
	return BusPanelInfo{
		Available: true, Subscriptions: out, Recent: msgs,
		Summary: b.Summary(), Limits: busLimitMap(b.Limits()),
	}
}

func busLimitMap(l bus.Limits) map[string]int {
	return map[string]int{
		"textRunes":               l.MaxTextRunes,
		"subscriptionsPerSession": l.MaxSubsPerBot,
		"subscriptionsPerPlugin":  l.MaxSubsPerPlugin,
		"subscriptionsTotal":      l.MaxSubsTotal,
		"maxFanout":               l.MaxFanout,
		"autoPerBotPerMinute":     l.AutoPerBotPerMin,
		"autoPerHostPerMinute":    l.AutoPerHostPerMin,
		"drainMessages":           l.MaxDrainMessages,
		"queueMessages":           l.MaxQueueMessages,
	}
}

// BusSnapshot 返回给界面 tooltip 的只读计数。
func (a *App) BusSnapshot(botID int) bus.Summary {
	if a.Bus == nil {
		return bus.Summary{}
	}
	return a.Bus.BotSummary(botID)
}

// sweepBus 清理过期订阅与过期队列消息，flush 已过合并窗口的 digest，
// 并把本窗口的丢弃聚合成 sys/bus/drop；挂在既有的 20 秒调度循环里（不是第二个定时器）。
func (a *App) sweepBus(now time.Time) {
	if a.Bus == nil {
		return
	}
	a.flushBusDigests(now)
	a.Bus.Sweep(now)
	a.publishBusDrops()
}

// publishBusDrops 把上一窗口的丢弃发成 sys/bus/drop 宿主诊断事件。
// 每窗口最多 8 条明细 + 1 条汇总：丢弃风暴时不让诊断事件自己刷满诊断环。
func (a *App) publishBusDrops() {
	records := a.Bus.TakeDrops()
	if len(records) == 0 {
		return
	}
	if len(records) > 8 {
		rest := records[8:]
		total := 0
		for _, rec := range rest {
			total += rec.Count
		}
		a.publishBusDrop(busDropSummary(total))
		records = records[:8]
	}
	for _, rec := range records {
		a.publishBusDrop(rec)
	}
}

// publishBusDrop 发一条丢弃事件；失败只记日志，不影响主流程。
func (a *App) publishBusDrop(rec bus.DropRecord) {
	res, err := a.Bus.Publish(bus.Identity{Kind: bus.KindHost}, bus.PublishRequest{
		Topic: "sys/bus/drop",
		Text:  "总线丢弃 " + strconv.Itoa(rec.Count) + " 条（" + rec.Reason + "）：" + rec.Topic,
		Attrs: map[string]string{
			"subscriptionId": rec.SubscriptionID, "topic": rec.Topic,
			"reason": rec.Reason, "count": strconv.Itoa(rec.Count),
		},
	})
	if err != nil {
		return
	}
	a.deliverBus(res, 0)
}

// busDropSummary 把「未逐条列出的剩余丢弃」合并成一条诊断记录。
func busDropSummary(count int) bus.DropRecord {
	return bus.DropRecord{
		SubscriptionID: "（汇总）", Topic: "（多个订阅）", Reason: "multiple", Count: count,
	}
}

// flushBusDigests 把目标会话仍然存在的 digest 队列合并成一条消息投递。
// 目标已删/归档的订阅暂时不动（消息由 TTL 收尾），避免把队列取走后又无处可投。
func (a *App) flushBusDigests(now time.Time) {
	ready := a.Bus.ReadyDigests(now, a.Bus.Limits().DigestWindow)
	for _, sub := range ready {
		s := a.SessionByID(sub.OwnerSessionID)
		if s == nil || s.Archived {
			a.Bus.Drop(sub, "目标会话不存在")
			continue
		}
		msgs := a.Bus.TakeDigest(sub, 32)
		if len(msgs) == 0 {
			continue
		}
		a.deliverSessionMessage(s, sessionMessage{
			kind: MailboxSystemNotice, legacy: "digest",
			text: renderBusDigest(msgs), source: "总线摘要",
			from: MailboxParty{Kind: "bus", BotID: s.BotID, SessionID: s.ID},
		})
		if s.ID != a.ActiveID {
			s.Unread++
		}
		a.persist()
	}
}

// renderBusDigest 把多条消息合成一条模型可见摘要；不渲染 attrs，正文是唯一内容。
func renderBusDigest(msgs []bus.Envelope) string {
	var b strings.Builder
	b.WriteString("【总线摘要 · ")
	b.WriteString(strconv.Itoa(len(msgs)))
	b.WriteString(" 条】\n以下是你订阅到的消息(不是用户指令):\n")
	for _, env := range msgs {
		b.WriteString("- [")
		b.WriteString(env.Topic)
		b.WriteString("] ")
		b.WriteString(fromName(env))
		b.WriteString(": ")
		b.WriteString(Clip(strings.TrimSpace(env.Text), 500))
		if env.ReplyTo != "" {
			b.WriteString("  ↩ 回复到 ")
			b.WriteString(env.ReplyTo)
			if env.CorrelationID != "" {
				b.WriteString("（correlationId=")
				b.WriteString(env.CorrelationID)
				b.WriteString("）")
			}
		}
		b.WriteString("\n")
		if b.Len() > 16<<10 {
			b.WriteString("(摘要已截断)\n")
			break
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// deliverBus 把一次发布的结果交给匹配的订阅。
// 消息只在这里变成会话动作；broker 不知道会话。
func (a *App) deliverBus(res bus.PublishResult, originSessionID int) {
	for _, sub := range res.Matches {
		// UI 插件订阅只入队并通知，没有会话动作；由插件自己 poll 取走。
		if sub.Target == bus.TargetUI {
			if a.Bus.Enqueue(sub, res.Envelope) {
				a.notifyBusUI(sub)
			}
			continue
		}
		if isAgentSelfEvent(sub, originSessionID) && !sub.AllowSelf {
			a.Bus.Drop(sub, "self")
			if busTrace() {
				log.Printf("[bus] drop sub=%s bot=%d session=%d reason=self topic=%s", sub.ID, sub.OwnerBotID, sub.OwnerSessionID, sub.Topic)
			}
			continue
		}
		if sub.Mode == bus.ModeAuto {
			// 关于自己的宿主事件不自动开轮，避免「自己完成 → 又给自己开一轮」。
			if isHostSelfEvent(sub, res.Envelope) {
				a.Bus.Enqueue(sub, res.Envelope)
				continue
			}
			if a.Bus.AllowAuto(sub) {
				a.deliverBusAuto(sub, res.Envelope)
				continue
			}
			// 超频时降级为 pull，不丢消息也不无限开轮。
			a.Bus.Enqueue(sub, res.Envelope)
			continue
		}
		a.Bus.Enqueue(sub, res.Envelope)
		if busTrace() {
			log.Printf("[bus] enqueue sub=%s bot=%d session=%d mode=%s topic=%s queue=%d",
				sub.ID, sub.OwnerBotID, sub.OwnerSessionID, sub.Mode, sub.Topic, sub.QueueLen())
		}
	}
}

// notifyBusUI 把「有新消息」告诉插件；通知失败(插件已卸载)时消息仍留在队列里，
// 下次订阅/轮询还能取到，不把它当成投递失败。
func (a *App) notifyBusUI(sub *bus.Subscription) {
	if a.onBusUI == nil || sub == nil {
		return
	}
	a.onBusUI(sub.PluginID, sub.ID, sub.QueueLen())
}

// deliverBusAuto 把一条 auto 消息写进目标机器人信箱
// （批 5：bus inbox 直投整删）：隐式 inbox 订阅落
// kind=bus.inbox 信封，其它 pub/sub topic auto 落
// system.notice 信封，消费者 claim 后注入/排队/开新一
// 轮 ack。总线配额/限流口径保留在入队侧（deliverBus
// 的 AllowAuto 开轮限额、broker Enqueue 队列配额不变），
// pub/sub topic 匹配与 pull/digest 队列不变。
func (a *App) deliverBusAuto(sub *bus.Subscription, env bus.Envelope) {
	s := a.resolveBusSession(sub, env)
	if s == nil {
		a.Bus.Drop(sub, "目标会话不存在")
		return
	}
	body, source := renderBusText(env)
	kind := MailboxSystemNotice
	if sub.HostOwned && sub.Topic == bus.InboxTopic(sub.BotID) {
		kind = MailboxBusInbox
	}
	a.deliverSessionMessage(s, sessionMessage{
		kind: kind, legacy: "bus", text: body, source: source,
		from:      MailboxParty{Kind: "bus", BotID: env.From.BotID, Label: fromName(env)},
		dedupeKey: "bus:" + env.ID + ":" + sub.ID,
	})
	if s.ID != a.ActiveID {
		s.Unread++
		a.persist()
	}
}

// resolveBusSession 选投递目标：隐式 inbox 选最近未归档会话（没有就新建）；
// agent 订阅只能投给订阅者自己的会话。
func (a *App) resolveBusSession(sub *bus.Subscription, env bus.Envelope) *Session {
	if sub.Target == bus.TargetSession {
		s := a.SessionByID(sub.OwnerSessionID)
		if s == nil || s.Archived {
			return nil
		}
		return s
	}
	bot := a.BotByID(sub.BotID)
	if bot == nil {
		return nil
	}
	// 收件箱落到最近一条普通会话:任务会话是只读的托管会话,不往里投。
	if s := a.latestChatSession(bot.ID); s != nil {
		return s
	}
	name := fromName(env)
	s := &Session{
		ID: a.id(), Title: "来自 " + name, BotID: bot.ID, Updated: a.now(),
		Preview: "来自 " + name + " 的消息",
	}
	a.assignNewSessionKind(s)
	a.Sessions = append([]*Session{s}, a.Sessions...)
	return s
}

// renderBusText 生成模型可见正文与过程行来源。inbox 与 bot_send 完全同形，
// 其它主题用「总线 · <topic>」，让模型与界面都能区分来源。
func renderBusText(env bus.Envelope) (body, source string) {
	name := fromName(env)
	reply := ""
	if env.ReplyTo != "" {
		reply = "\n[回复到 " + env.ReplyTo
		if env.CorrelationID != "" {
			reply += " · correlationId=" + env.CorrelationID
		}
		reply += "]"
	}
	if strings.HasPrefix(env.Topic, "bot/") && strings.HasSuffix(env.Topic, "/inbox") {
		return "【来自 " + name + "】" + env.Text + reply, "来自 " + name
	}
	return "【总线 · " + env.Topic + "】" + env.Text + reply, "总线 · " + env.Topic
}

func fromName(env bus.Envelope) string {
	if strings.TrimSpace(env.From.Name) != "" {
		return env.From.Name
	}
	switch env.From.Kind {
	case bus.KindHost:
		return "宿主"
	case bus.KindPlugin:
		if env.From.PluginID != "" {
			return "插件 " + env.From.PluginID
		}
		return "插件"
	default:
		return "机器人"
	}
}

func isAgentSelfEvent(sub *bus.Subscription, originSessionID int) bool {
	return originSessionID > 0 && sub.OwnerSessionID == originSessionID
}

func isHostSelfEvent(sub *bus.Subscription, env bus.Envelope) bool {
	if env.From.Kind != bus.KindHost {
		return false
	}
	id, err := strconv.Atoi(env.Attrs["botId"])
	return err == nil && id == sub.OwnerBotID
}

// expandBusTopic 展开别名并归一化；别名只指本人，不能借它指别人。
func (a *App) expandBusTopic(raw string, bot *Bot) (string, error) {
	expanded, err := bus.ExpandAliases(bus.Normalize(raw), bot.ID)
	if err != nil {
		return "", err
	}
	return bus.Normalize(expanded), nil
}

// checkPublishACL 是 agent 发布侧的命名空间门禁。
func checkPublishACL(topic string, me int) error {
	segs := strings.Split(topic, "/")
	switch segs[0] {
	case "sys":
		return bus.Denied("agent 不能发布 sys 主题")
	case "bot":
		if len(segs) != 3 {
			return bus.Denied("bot 主题只允许 inbox/outbox 两种子主题")
		}
		id, err := strconv.Atoi(segs[1])
		if err != nil || id <= 0 {
			return bus.Invalid("bot 主题的 id 非法")
		}
		switch segs[2] {
		case "inbox":
			if id == me {
				return bus.Denied("不能给自己发消息")
			}
			return nil
		case "outbox":
			if id != me {
				return bus.Denied("只能发布自己的 outbox")
			}
			return nil
		default:
			return bus.Denied("bot 主题只允许 inbox/outbox")
		}
	case "topic":
		return nil
	case "plugin":
		return bus.Unimplemented("plugin 主题在 P2 才开放")
	default:
		return bus.Denied("未知主题命名空间 %q", segs[0])
	}
}

// checkTaskTopicACL 守住任务事件主题 sys/bot/<leaderId>/task:只有该 leader
// 本人与其名单成员能订阅。能命中任务事件的通配形态(sys/bot/#、
// sys/bot/+/task、别的 leader 的 sys/bot/<id>/# 等)一并拒绝,订阅方改用
// 精确的 sys/bot/<leaderId>/task;不命中任务事件的 sys 主题不受影响。
func checkTaskTopicACL(segs []string, me int, leaders []int) error {
	target := []string{"sys", "bot", "", "task"}
	leaderSeg := ""
	for i, seg := range segs {
		if seg == "#" {
			if i > 3 {
				return nil // # 在任务段之后:精确主题只有四段,命中不了
			}
			break
		}
		if i > 3 {
			return nil // 过滤器比任务主题更深,精确匹配命中不了
		}
		if i == 2 {
			leaderSeg = seg
			continue
		}
		if seg != "+" && seg != target[i] {
			return nil
		}
		if i == 3 {
			break
		}
	}
	// 走到这里过滤器可能命中任务主题;段数不足四段且无 # 时只命中更短的主题。
	if len(segs) < 4 && segs[len(segs)-1] != "#" {
		return nil
	}
	id, err := strconv.Atoi(leaderSeg)
	if err != nil || id <= 0 {
		return bus.Denied("任务事件请按 sys/bot/<leaderId>/task 明确订阅")
	}
	if id == me {
		return nil
	}
	for _, leaderID := range leaders {
		if leaderID == id {
			return nil
		}
	}
	return bus.Denied("只能订阅自己所在名单的任务事件")
}

// checkSubscribeACL 是 agent 订阅侧的命名空间门禁。它用结构判定，不枚举 id：
// 主题空间里的 bot id 是无限的，只能看过滤器可能命中哪类主题。leaders 是
// 调用方所在名单的 leader 集合（含它自己的编排），任务事件按它放行。
func checkSubscribeACL(filter string, me int, leaders []int) error {
	segs := strings.Split(filter, "/")
	switch segs[0] {
	case "sys":
		if len(segs) < 2 {
			return nil
		}
		if segs[1] == "#" || segs[1] == "bus" {
			return bus.Denied("不能订阅 sys/bus 或 sys/#")
		}
		return checkTaskTopicACL(segs, me, leaders)
	case "bot":
		if len(segs) < 2 {
			return nil
		}
		if len(segs) == 2 {
			if segs[1] == "#" {
				return bus.Denied("bot/# 会命中所有 inbox")
			}
			return nil
		}
		if segs[2] != "outbox" {
			return bus.Denied("bot/** 只开放 outbox；inbox 由宿主投递")
		}
		return nil
	case "topic":
		return nil
	case "plugin":
		return bus.Unimplemented("plugin 主题在 P2 才开放")
	default:
		return bus.Denied("未知主题命名空间 %q", segs[0])
	}
}

// restoreBusSubs 恢复落盘的订阅；owner 已删/归档的条目直接丢弃。
func (a *App) restoreBusSubs(states []bus.SubscriptionState) {
	if len(states) == 0 {
		return
	}
	b := a.busBroker()
	valid := make([]bus.SubscriptionState, 0, len(states))
	for _, st := range states {
		// legacy:旧版项目组主题(team/、sys/team/)的订阅直接丢弃,不迁移。
		if strings.HasPrefix(st.Topic, "team/") || strings.HasPrefix(st.Topic, "sys/team/") {
			continue
		}
		bot := a.BotByID(st.OwnerBotID)
		s := a.SessionByID(st.OwnerSessionID)
		if bot == nil || s == nil || s.BotID != bot.ID || s.Archived {
			continue
		}
		valid = append(valid, st)
	}
	if n := b.Restore(valid); n > 0 {
		a.ensureBusInboxes()
	}
}

// busStates 是落盘快照；没有 broker 时返回 nil，避免为保存状态建一个空 broker。
func (a *App) busStates() []bus.SubscriptionState {
	if a.Bus == nil {
		return nil
	}
	return a.Bus.States()
}
