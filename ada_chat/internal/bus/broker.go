package bus

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Mode 是订阅的交付模式。
type Mode string

const (
	// ModeAuto：目标运行中注入，空闲开一轮；受频率限额约束。
	ModeAuto Mode = "auto"
	// ModePull：入订阅队列，由 bus-helper 在下一次模型请求时取走。
	ModePull Mode = "pull"
	// ModeDigest 是 P1；v1 收到按 EUNIMPLEMENTED 拒绝，避免静默改变语义。
	ModeDigest Mode = "digest"
)

// Target 是订阅的投递目标：agent 订阅永远是自己的会话；隐式 inbox 是机器人。
type Target string

const (
	TargetSession Target = "session"
	TargetBot     Target = "bot"
	// TargetUI 是 UI 插件订阅：没有会话身份，消息留在队列里由 host.bus.poll 取走。
	TargetUI Target = "ui"
)

// queuedMessage 是 pull/degraded 队列里的一条消息，带自己的 TTL。
type queuedMessage struct {
	env     Envelope
	bytes   int
	expires time.Time
}

// Subscription 是 broker 里的订阅状态。导出字段只读；App 通过方法操作。
type Subscription struct {
	ID             string
	OwnerBotID     int
	OwnerSessionID int
	Topic          string
	Mode           Mode
	Target         Target
	// BotID 只在 TargetBot（隐式 inbox）时使用。
	BotID int
	// PluginID 只在 TargetUI（插件订阅）时使用；插件订阅不落盘、不参与 auto 开轮。
	PluginID string
	// HostOwned 标记宿主自己建的隐式 inbox：不占 agent 订阅配额、不落盘、agent 不能取消。
	HostOwned bool
	CreatedAt time.Time
	ExpiresAt time.Time
	Where     map[string]string
	AllowSelf bool

	queue        []queuedMessage
	queueBytes   int
	dropped      int
	droppedSince int
	lastDrop     string
	lastQueueAt  time.Time
	autoAt       []time.Time
}

// QueueLen 返回当前排队条数。
func (s *Subscription) QueueLen() int { return len(s.queue) }

// Dropped 返回累计丢弃条数。
func (s *Subscription) Dropped() int { return s.dropped }

// LastDrop 返回最近一次丢弃原因，诊断用。
func (s *Subscription) LastDrop() string { return s.lastDrop }

// Expired 判断订阅是否过期；零值表示不限期。
func (s *Subscription) Expired(now time.Time) bool {
	return !s.ExpiresAt.IsZero() && !now.Before(s.ExpiresAt)
}

type bucket struct {
	tokens float64
	last   time.Time
}

// Broker 是宿主内的订阅发布中心。它只在 UI 线程使用，因此没有锁。
type Broker struct {
	limits Limits
	now    func() time.Time
	boot   string

	subs    []*Subscription
	nextSub int
	seq     int64

	recent []Recent

	// dropAgg 聚合自上次 TakeDrops 以来的丢弃：宿主每 20 秒把它发成 sys/bus/drop，
	// 此处只计数不落盘，避免队列满/过期时每条都发一个事件。
	dropAgg map[string]DropRecord

	pubBuckets map[int]*bucket
	autoBot    map[int][]time.Time
	autoHost   []time.Time

	queueBytes int
}

// Options 是 Broker 的构造参数；零值字段用默认值。
type Options struct {
	Clock  func() time.Time
	Boot   string
	Limits Limits
}

// New 创建 broker。Boot 只用于消息 id 前缀，测试可固定。
func New(opts Options) *Broker {
	limits := opts.Limits
	if limits == (Limits{}) {
		limits = DefaultLimits()
	}
	clock := opts.Clock
	if clock == nil {
		clock = time.Now
	}
	boot := opts.Boot
	if boot == "" {
		boot = randomBoot()
	}
	return &Broker{
		limits:     limits,
		now:        clock,
		boot:       boot,
		pubBuckets: map[int]*bucket{},
		autoBot:    map[int][]time.Time{},
		dropAgg:    map[string]DropRecord{},
	}
}

func randomBoot() string {
	var raw [3]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return hex.EncodeToString(raw[:])
	}
	return strconv.FormatInt(time.Now().UnixNano()&0xffff, 16)
}

// Limits 返回 broker 的限额（只读）。
func (b *Broker) Limits() Limits { return b.limits }

// Now 返回 broker 使用的时钟，供 App 在同一个时间点上做判定。
func (b *Broker) Now() time.Time { return b.now() }

// AddInbox 为机器人建一条隐式 inbox 订阅（幂等）。它由宿主自动维护：
// agent 不能取消，也不占 agent 的订阅配额。
func (b *Broker) AddInbox(botID int) *Subscription {
	if botID <= 0 {
		return nil
	}
	for _, sub := range b.subs {
		if sub.HostOwned && sub.BotID == botID && sub.Topic == InboxTopic(botID) {
			return sub
		}
	}
	sub := &Subscription{
		ID:         "inbox-" + strconv.Itoa(botID),
		OwnerBotID: botID,
		Topic:      InboxTopic(botID),
		Mode:       ModeAuto,
		Target:     TargetBot,
		BotID:      botID,
		HostOwned:  true,
		CreatedAt:  b.now(),
	}
	b.subs = append(b.subs, sub)
	return sub
}

// Subscribe 建一条 agent 订阅。调用方必须已经展开别名并校验过 ACL。
// where 是 attrs 的相等过滤（最多 4 项）；allowSelf 才允许同会话自发自收。
func (b *Broker) Subscribe(ownerBotID, ownerSessionID int, topic string, mode Mode, expiresIn time.Duration, where map[string]string, allowSelf bool) (*Subscription, error) {
	if ownerBotID <= 0 || ownerSessionID <= 0 {
		return nil, Invalid("订阅需要机器人与会话身份")
	}
	topic = Normalize(topic)
	if err := ValidateFilter(topic); err != nil {
		return nil, err
	}
	if err := ValidateWhere(where, b.limits); err != nil {
		return nil, err
	}
	// ModeDigest 是 P1 的队列合并模式：与 pull 共用队列和注入路径，多条消息
	// 在 renderDrain 时合并成一段；真正的窗口/回合结束 flush 留到 P2。
	switch mode {
	case "":
		mode = ModePull
	case ModeAuto, ModePull, ModeDigest:
	default:
		return nil, Invalid("未知交付模式 %q", mode)
	}
	if expiresIn > b.limits.SubMaxTTL {
		return nil, Invalid("订阅有效期不能超过 %s", b.limits.SubMaxTTL)
	}
	// 同一条会话对同一个主题只保留一条：两种模式同时存在会让同一条消息被投两次。
	for _, sub := range b.subs {
		if sub.OwnerBotID == ownerBotID && sub.OwnerSessionID == ownerSessionID && sub.Topic == topic {
			return nil, Invalid("已经订阅了该主题")
		}
	}
	if b.countAgentSubs(ownerBotID, ownerSessionID) >= b.limits.MaxSubsPerBot {
		return nil, Limit("每个会话最多 %d 条订阅", b.limits.MaxSubsPerBot)
	}
	if len(b.subs) >= b.limits.MaxSubsTotal {
		return nil, Limit("宿主最多 %d 条订阅", b.limits.MaxSubsTotal)
	}
	now := b.now()
	sub := &Subscription{
		ID:             b.newSubID(),
		OwnerBotID:     ownerBotID,
		OwnerSessionID: ownerSessionID,
		Topic:          topic,
		Mode:           mode,
		Target:         TargetSession,
		CreatedAt:      now,
		Where:          cloneWhere(where),
		AllowSelf:      allowSelf,
	}
	if expiresIn > 0 {
		sub.ExpiresAt = now.Add(expiresIn)
	}
	b.subs = append(b.subs, sub)
	return sub, nil
}

// newSubID 分配订阅 id；重启后从 sub-<n> 的最大值继续。
func (b *Broker) newSubID() string {
	b.nextSub++
	return "sub-" + strconv.Itoa(b.nextSub)
}

// countAgentSubs 数某个会话的 agent 订阅；配额按会话而不是按机器人：
// 团队任务每次都在新会话里跑，按机器人计会让旧会话的订阅把新会话锁死
// （bus_list 只看当前会话，用户既看不到也删不掉）。
func (b *Broker) countAgentSubs(botID, sessionID int) int {
	n := 0
	for _, sub := range b.subs {
		if !sub.HostOwned && sub.Target == TargetSession && sub.OwnerBotID == botID && sub.OwnerSessionID == sessionID {
			n++
		}
	}
	return n
}

// countPluginSubs 数某个插件的 UI 订阅。
func (b *Broker) countPluginSubs(pluginID string) int {
	n := 0
	for _, sub := range b.subs {
		if sub.Target == TargetUI && sub.PluginID == pluginID {
			n++
		}
	}
	return n
}

// SubscribeUI 建一条 UI 插件订阅。插件订阅只走 pull 语义：消息进队列，
// 由 host.bus.poll 取走；不落盘、不参与 auto 开轮，插件卸载时由 RemoveForPlugin 回收。
// 调用方必须已经校验过插件可订阅的主题空间（ACL 在 app 层）。
func (b *Broker) SubscribeUI(pluginID, topic string, where map[string]string, expiresIn time.Duration) (*Subscription, error) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return nil, Invalid("插件 id 不能为空")
	}
	topic = Normalize(strings.TrimSpace(topic))
	if err := ValidateFilter(topic); err != nil {
		return nil, err
	}
	if err := ValidateWhere(where, b.limits); err != nil {
		return nil, err
	}
	if expiresIn > b.limits.SubMaxTTL {
		return nil, Invalid("订阅有效期不能超过 %s", b.limits.SubMaxTTL)
	}
	// 同一个插件对同一主题只保留一条：面板重复点「订阅」应该是幂等的错误，而不是两条队列。
	for _, sub := range b.subs {
		if sub.Target == TargetUI && sub.PluginID == pluginID && sub.Topic == topic {
			return nil, Invalid("已经订阅了该主题")
		}
	}
	if b.countPluginSubs(pluginID) >= b.limits.MaxSubsPerPlugin {
		return nil, Limit("每个插件最多 %d 条订阅", b.limits.MaxSubsPerPlugin)
	}
	if len(b.subs) >= b.limits.MaxSubsTotal {
		return nil, Limit("宿主最多 %d 条订阅", b.limits.MaxSubsTotal)
	}
	now := b.now()
	sub := &Subscription{
		ID:        b.newSubID(),
		Topic:     topic,
		Mode:      ModePull,
		Target:    TargetUI,
		PluginID:  pluginID,
		CreatedAt: now,
		Where:     cloneWhere(where),
	}
	if expiresIn > 0 {
		sub.ExpiresAt = now.Add(expiresIn)
	}
	b.subs = append(b.subs, sub)
	return sub, nil
}

// UnsubscribeUI 取消一条 UI 插件订阅；不存在返回 false，不属于该插件返回 EDENIED。
func (b *Broker) UnsubscribeUI(pluginID, id string) (bool, error) {
	pluginID = strings.TrimSpace(pluginID)
	for i, sub := range b.subs {
		if sub.ID != id {
			continue
		}
		if sub.Target != TargetUI || sub.PluginID != pluginID {
			return false, Denied("不能取消不属于自己的订阅")
		}
		b.removeAt(i)
		return true, nil
	}
	return false, nil
}

// Unsubscribe 取消一条 agent 订阅；不存在返回 false，不属于调用方返回 EDENIED。
func (b *Broker) Unsubscribe(ownerBotID, ownerSessionID int, id string) (bool, error) {
	for i, sub := range b.subs {
		if sub.ID != id {
			continue
		}
		if sub.HostOwned || sub.Target == TargetUI || sub.OwnerBotID != ownerBotID || sub.OwnerSessionID != ownerSessionID {
			return false, Denied("不能取消不属于自己的订阅")
		}
		b.removeAt(i)
		return true, nil
	}
	return false, nil
}

// RemoveForBotTopics 移除某机器人在指定主题前缀下的订阅（项目组变更时用）。
func (b *Broker) RemoveForBotTopics(botID int, prefixes ...string) int {
	kept := b.subs[:0]
	removed := 0
	for _, sub := range b.subs {
		if !sub.HostOwned && sub.OwnerBotID == botID && hasAnyPrefix(sub.Topic, prefixes) {
			b.queueBytes -= sub.queueBytes
			removed++
			continue
		}
		kept = append(kept, sub)
	}
	b.subs = kept
	if b.queueBytes < 0 {
		b.queueBytes = 0
	}
	return removed
}

// RemoveForTeam 移除某个项目组命名空间下的全部订阅；团队删除/解散时用。
func (b *Broker) RemoveForTeam(teamID int) int {
	prefixes := []string{
		"team/" + strconv.Itoa(teamID) + "/",
		"sys/team/" + strconv.Itoa(teamID) + "/",
	}
	kept := b.subs[:0]
	removed := 0
	for _, sub := range b.subs {
		if hasAnyPrefix(sub.Topic, prefixes) {
			b.queueBytes -= sub.queueBytes
			removed++
			continue
		}
		kept = append(kept, sub)
	}
	b.subs = kept
	if b.queueBytes < 0 {
		b.queueBytes = 0
	}
	return removed
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// removeAt 移除并归还队列占用的字节。
func (b *Broker) removeAt(i int) {
	sub := b.subs[i]
	b.queueBytes -= sub.queueBytes
	if b.queueBytes < 0 {
		b.queueBytes = 0
	}
	b.subs = append(b.subs[:i], b.subs[i+1:]...)
}

// RemoveForSession 移除某个会话的 agent 订阅，返回移除条数。
func (b *Broker) RemoveForSession(botID, sessionID int) int {
	kept := b.subs[:0]
	removed := 0
	for _, sub := range b.subs {
		if !sub.HostOwned && sub.OwnerBotID == botID && sub.OwnerSessionID == sessionID {
			b.queueBytes -= sub.queueBytes
			removed++
			continue
		}
		kept = append(kept, sub)
	}
	b.subs = kept
	if b.queueBytes < 0 {
		b.queueBytes = 0
	}
	return removed
}

// RemoveForBot 移除某个机器人的全部订阅（含隐式 inbox），返回移除条数。
func (b *Broker) RemoveForBot(botID int) int {
	kept := b.subs[:0]
	removed := 0
	for _, sub := range b.subs {
		if sub.OwnerBotID == botID {
			b.queueBytes -= sub.queueBytes
			removed++
			continue
		}
		kept = append(kept, sub)
	}
	b.subs = kept
	if b.queueBytes < 0 {
		b.queueBytes = 0
	}
	return removed
}

// RemoveForPlugin 移除某个 UI 插件的全部订阅（插件卸载时用），返回移除条数。
func (b *Broker) RemoveForPlugin(pluginID string) int {
	pluginID = strings.TrimSpace(pluginID)
	kept := b.subs[:0]
	removed := 0
	for _, sub := range b.subs {
		if sub.Target == TargetUI && sub.PluginID == pluginID {
			b.queueBytes -= sub.queueBytes
			removed++
			continue
		}
		kept = append(kept, sub)
	}
	b.subs = kept
	if b.queueBytes < 0 {
		b.queueBytes = 0
	}
	return removed
}

// RemoveAllPlugins 移除全部 UI 插件订阅；插件运行时整体重启时用。
func (b *Broker) RemoveAllPlugins() int {
	kept := b.subs[:0]
	removed := 0
	for _, sub := range b.subs {
		if sub.Target == TargetUI {
			b.queueBytes -= sub.queueBytes
			removed++
			continue
		}
		kept = append(kept, sub)
	}
	b.subs = kept
	if b.queueBytes < 0 {
		b.queueBytes = 0
	}
	return removed
}

// List 返回调用方自己的 agent 订阅。
func (b *Broker) List(ownerBotID, ownerSessionID int) []Info {
	out := make([]Info, 0, 4)
	for _, sub := range b.subs {
		if sub.HostOwned || sub.OwnerBotID != ownerBotID || sub.OwnerSessionID != ownerSessionID {
			continue
		}
		info := Info{ID: sub.ID, Topic: sub.Topic, Mode: string(sub.Mode), Where: cloneWhere(sub.Where), AllowSelf: sub.AllowSelf, Queue: len(sub.queue), Dropped: sub.dropped, LastDrop: sub.lastDrop}
		if !sub.ExpiresAt.IsZero() {
			t := sub.ExpiresAt
			info.ExpiresAt = &t
		}
		out = append(out, info)
	}
	return out
}

// Publish 发布一条消息并返回匹配的订阅。身份由调用方传入，broker 覆盖 from 与保留 attrs。
func (b *Broker) Publish(id Identity, req PublishRequest) (PublishResult, error) {
	switch id.Kind {
	case KindAgent:
		if id.BotID <= 0 || id.SessionID <= 0 {
			return PublishResult{}, Invalid("agent 发布需要机器人与会话身份")
		}
	case KindHost:
	case KindPlugin:
		if strings.TrimSpace(id.PluginID) == "" {
			return PublishResult{}, Invalid("plugin 发布需要 pluginId")
		}
	default:
		return PublishResult{}, Invalid("未知来源类别 %q", id.Kind)
	}
	topic := Normalize(req.Topic)
	if err := ValidateTopic(topic); err != nil {
		return PublishResult{}, err
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return PublishResult{}, Invalid("消息正文不能为空")
	}
	if utf8.RuneCountInString(text) > b.limits.MaxTextRunes {
		return PublishResult{}, Limit("消息正文超过 %d 字符", b.limits.MaxTextRunes)
	}
	if req.ReplyTo != "" {
		req.ReplyTo = Normalize(req.ReplyTo)
		if err := ValidateTopic(req.ReplyTo); err != nil {
			return PublishResult{}, Invalid("replyTo 主题非法: %v", err)
		}
	}
	if utf8.RuneCountInString(req.CorrelationID) > 64 {
		return PublishResult{}, Limit("correlationId 超过 64 字符")
	}
	attrs, err := b.copyAttrs(req.Attrs, id)
	if err != nil {
		return PublishResult{}, err
	}
	now := b.now()
	if id.Kind == KindAgent && !b.allowPublish(id.BotID, now) {
		return PublishResult{}, RateLimit("发布过于频繁，请稍后再试")
	}
	b.seq++
	env := Envelope{
		ID:    fmt.Sprintf("b-%s-%06d", b.boot, b.seq),
		Seq:   b.seq,
		Topic: topic,
		At:    now,
		From: From{
			Kind: id.Kind, BotID: id.BotID, Name: id.Name, PluginID: id.PluginID,
		},
		Text:          text,
		Attrs:         attrs,
		ReplyTo:       req.ReplyTo,
		CorrelationID: req.CorrelationID,
	}
	matches := make([]*Subscription, 0, 4)
	for _, sub := range b.subs {
		if sub.Expired(now) {
			continue
		}
		if !Match(sub.Topic, topic) {
			continue
		}
		if !whereMatch(sub.Where, attrs) {
			continue
		}
		matches = append(matches, sub)
	}
	dropped := 0
	if len(matches) > b.limits.MaxFanout {
		dropped = len(matches) - b.limits.MaxFanout
		matches = matches[:b.limits.MaxFanout]
		// 扇出被跳过的订阅没有具体归属，用合成 id 聚合进 sys/bus/drop。
		b.recordFanoutDrop(topic, dropped)
	}
	b.record(env)
	return PublishResult{Envelope: env, Matches: matches, Dropped: dropped}, nil
}

// ValidateWhere 校验 attrs 相等过滤：最多 MaxWhere 项，键值长度与 attrs 同口径。
func ValidateWhere(where map[string]string, limits Limits) error {
	if len(where) > limits.MaxWhere {
		return Limit("where 最多 %d 项", limits.MaxWhere)
	}
	for k, v := range where {
		if strings.TrimSpace(k) == "" {
			return Invalid("where 的键不能为空")
		}
		if utf8.RuneCountInString(k) > limits.MaxAttrKey {
			return Limit("where 键超过 %d 字符", limits.MaxAttrKey)
		}
		if utf8.RuneCountInString(v) > limits.MaxAttrValue {
			return Limit("where 值超过 %d 字符", limits.MaxAttrValue)
		}
	}
	return nil
}

func cloneWhere(where map[string]string) map[string]string {
	if len(where) == 0 {
		return nil
	}
	out := make(map[string]string, len(where))
	for k, v := range where {
		out[k] = v
	}
	return out
}

// whereMatch 是严格相等：缺键即不匹配。attrs 已由 broker 填好保留键，
// 所以 agent 不能靠自报 botId/sessionId 绕过过滤。
func whereMatch(where, attrs map[string]string) bool {
	for k, v := range where {
		got, ok := attrs[k]
		if !ok || got != v {
			return false
		}
	}
	return true
}

// copyAttrs 校验并复制 attrs；agent 的 botId/sessionId 由 broker 覆盖。
func (b *Broker) copyAttrs(in map[string]string, id Identity) (map[string]string, error) {
	if len(in) > b.limits.MaxAttrs {
		return nil, Limit("attrs 最多 %d 项", b.limits.MaxAttrs)
	}
	out := make(map[string]string, len(in)+2)
	total := 0
	for k, v := range in {
		if k == "" {
			return nil, Invalid("attrs 的键不能为空")
		}
		if utf8.RuneCountInString(k) > b.limits.MaxAttrKey {
			return nil, Limit("attrs 键超过 %d 字符", b.limits.MaxAttrKey)
		}
		if utf8.RuneCountInString(v) > b.limits.MaxAttrValue {
			return nil, Limit("attrs 值超过 %d 字符", b.limits.MaxAttrValue)
		}
		total += len(k) + len(v)
		out[k] = v
	}
	if id.Kind == KindAgent {
		out["botId"] = strconv.Itoa(id.BotID)
		out["sessionId"] = strconv.Itoa(id.SessionID)
		total += len(out["botId"]) + len(out["sessionId"])
	}
	if total > b.limits.MaxAttrsBytes {
		return nil, Limit("attrs 合计超过 %d 字节", b.limits.MaxAttrsBytes)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// allowPublish 是每机器人的发布令牌桶：每分钟 60 条、突发 20。
func (b *Broker) allowPublish(botID int, now time.Time) bool {
	if b.limits.PublishPerMin <= 0 || b.limits.PublishBurst <= 0 {
		return true
	}
	bk := b.pubBuckets[botID]
	if bk == nil {
		bk = &bucket{tokens: float64(b.limits.PublishBurst), last: now}
		b.pubBuckets[botID] = bk
	}
	elapsed := now.Sub(bk.last).Seconds()
	if elapsed > 0 {
		bk.tokens += elapsed * float64(b.limits.PublishPerMin) / 60.0
		if bk.tokens > float64(b.limits.PublishBurst) {
			bk.tokens = float64(b.limits.PublishBurst)
		}
		bk.last = now
	}
	if bk.tokens < 1 {
		return false
	}
	bk.tokens--
	return true
}

// AllowAuto 检查 auto 模式的三档开轮频率（订阅/机器人/宿主）。
// 隐式 inbox 不参与：它是 bot_send 的直投落点，不能改变既有的发送语义。
func (b *Broker) AllowAuto(sub *Subscription) bool {
	if sub == nil || sub.HostOwned {
		return true
	}
	now := b.now()
	sub.autoAt = pruneTimes(sub.autoAt, now)
	if len(sub.autoAt) >= b.limits.AutoPerSubPerMin {
		return false
	}
	botTimes := pruneTimes(b.autoBot[sub.OwnerBotID], now)
	if len(botTimes) >= b.limits.AutoPerBotPerMin {
		b.autoBot[sub.OwnerBotID] = botTimes
		return false
	}
	b.autoHost = pruneTimes(b.autoHost, now)
	if len(b.autoHost) >= b.limits.AutoPerHostPerMin {
		return false
	}
	sub.autoAt = append(sub.autoAt, now)
	b.autoBot[sub.OwnerBotID] = append(botTimes, now)
	b.autoHost = append(b.autoHost, now)
	return true
}

func pruneTimes(in []time.Time, now time.Time) []time.Time {
	cut := now.Add(-time.Minute)
	kept := in[:0]
	for _, t := range in {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	return kept
}

// Enqueue 把一条消息放进订阅队列；超限丢最旧并计数。返回是否入队。
func (b *Broker) Enqueue(sub *Subscription, env Envelope) bool {
	if sub == nil {
		return false
	}
	now := b.now()
	b.pruneQueue(sub, now)
	nbytes := len(env.Text) + len(env.Topic)
	for len(sub.queue) > 0 && (len(sub.queue) >= b.limits.MaxQueueMessages ||
		sub.queueBytes+nbytes > b.limits.MaxQueueBytes) {
		b.dropOldest(sub, "queue-full")
	}
	if b.queueBytes+nbytes > b.limits.MaxHostBytes {
		b.drop(sub, "host-queue-full")
		return false
	}
	sub.queue = append(sub.queue, queuedMessage{env: env, bytes: nbytes, expires: now.Add(b.limits.MessageTTL)})
	sub.queueBytes += nbytes
	sub.lastQueueAt = now
	b.queueBytes += nbytes
	return true
}

// dropOldest 丢掉队首并计数。
func (b *Broker) dropOldest(sub *Subscription, reason string) {
	if len(sub.queue) == 0 {
		return
	}
	msg := sub.queue[0]
	sub.queue = sub.queue[1:]
	sub.queueBytes -= msg.bytes
	b.queueBytes -= msg.bytes
	if sub.queueBytes < 0 {
		sub.queueBytes = 0
	}
	if b.queueBytes < 0 {
		b.queueBytes = 0
	}
	b.drop(sub, reason)
}

// drop 只记计数，不改变队列；同时按 (订阅, 原因) 聚合一条诊断记录。
func (b *Broker) drop(sub *Subscription, reason string) {
	sub.dropped++
	sub.droppedSince++
	sub.lastDrop = reason
	b.recordDrop(sub, reason)
}

// DropRecord 是一条丢弃摘要：宿主用它发布 sys/bus/drop 诊断事件。
// 计数是「自上次 TakeDrops 以来」的窗口计数，不是累计值。
type DropRecord struct {
	SubscriptionID string `json:"subscriptionId"`
	Topic          string `json:"topic"`
	Reason         string `json:"reason"`
	Count          int    `json:"count"`
}

// recordDrop 把丢弃合并到窗口聚合表；同一个 (订阅, 原因) 只留一条计数。
func (b *Broker) recordDrop(sub *Subscription, reason string) {
	if sub == nil {
		return
	}
	key := sub.ID + "\x00" + reason
	rec := b.dropAgg[key]
	rec.SubscriptionID = sub.ID
	rec.Topic = sub.Topic
	rec.Reason = reason
	rec.Count++
	b.dropAgg[key] = rec
}

// recordFanoutDrop 记录被扇出上限跳过的订阅数；没有具体订阅可归属，用合成 id。
func (b *Broker) recordFanoutDrop(topic string, count int) {
	if count <= 0 {
		return
	}
	key := "\x00fanout\x00" + topic
	rec := b.dropAgg[key]
	rec.SubscriptionID = "(fanout)"
	rec.Topic = topic
	rec.Reason = "fanout"
	rec.Count += count
	b.dropAgg[key] = rec
}

// TakeDrops 取走自上次调用以来的丢弃聚合；按条数降序、订阅 id 升序返回，
// 同一窗口的同类丢弃不会重复成多条事件。
func (b *Broker) TakeDrops() []DropRecord {
	if len(b.dropAgg) == 0 {
		return nil
	}
	out := make([]DropRecord, 0, len(b.dropAgg))
	for _, rec := range b.dropAgg {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].SubscriptionID != out[j].SubscriptionID {
			return out[i].SubscriptionID < out[j].SubscriptionID
		}
		return out[i].Reason < out[j].Reason
	})
	b.dropAgg = map[string]DropRecord{}
	return out
}

// pruneQueue 丢掉过期的队首消息。
func (b *Broker) pruneQueue(sub *Subscription, now time.Time) {
	for len(sub.queue) > 0 && !now.Before(sub.queue[0].expires) {
		msg := sub.queue[0]
		sub.queue = sub.queue[1:]
		sub.queueBytes -= msg.bytes
		b.queueBytes -= msg.bytes
		b.drop(sub, "expired")
	}
	if sub.queueBytes < 0 {
		sub.queueBytes = 0
	}
	if b.queueBytes < 0 {
		b.queueBytes = 0
	}
}

// Drop 由 App 在「目标会话不存在 / 自激 / 定向失败」时调用，用于计数与诊断。
func (b *Broker) Drop(sub *Subscription, reason string) {
	if sub != nil {
		b.drop(sub, reason)
	}
}

// DrainResult 是一次 pull 取走的结果。
// 字段必须带小写 JSON tag：它直接经 bus.drain 上线，agent 侧按 `messages` 读取；
// 少了 tag 会序列化成 Go 默认的 `Messages`，agent 看到的永远是空队列。
type DrainResult struct {
	Messages []Envelope `json:"messages"`
	Dropped  int        `json:"dropped,omitempty"`
	More     bool       `json:"more,omitempty"`
}

// Drain 取走调用方自己的订阅队列。subID 为空时合并所有队列，按 seq 升序。
func (b *Broker) Drain(ownerBotID, ownerSessionID int, subID string, limit int) (DrainResult, error) {
	cands := make([]*Subscription, 0, 4)
	if subID != "" {
		var found *Subscription
		for _, sub := range b.subs {
			if sub.ID == subID {
				found = sub
				break
			}
		}
		if found == nil || found.HostOwned || found.Target != TargetSession || found.OwnerBotID != ownerBotID || found.OwnerSessionID != ownerSessionID {
			return DrainResult{}, Denied("不能读取不属于自己的订阅")
		}
		cands = append(cands, found)
	} else {
		for _, sub := range b.subs {
			if !sub.HostOwned && sub.Target == TargetSession && sub.OwnerBotID == ownerBotID && sub.OwnerSessionID == ownerSessionID {
				cands = append(cands, sub)
			}
		}
	}
	return b.drainQueues(cands, limit), nil
}

// DrainUI 取走某个插件的 UI 订阅队列；subID 为空时合并该插件的全部订阅。
func (b *Broker) DrainUI(pluginID, subID string, limit int) (DrainResult, error) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return DrainResult{}, Invalid("插件 id 不能为空")
	}
	cands := make([]*Subscription, 0, 4)
	if subID != "" {
		var found *Subscription
		for _, sub := range b.subs {
			if sub.ID == subID {
				found = sub
				break
			}
		}
		if found == nil || found.Target != TargetUI || found.PluginID != pluginID {
			return DrainResult{}, Denied("不能读取不属于自己的订阅")
		}
		cands = append(cands, found)
	} else {
		for _, sub := range b.subs {
			if sub.Target == TargetUI && sub.PluginID == pluginID {
				cands = append(cands, sub)
			}
		}
	}
	return b.drainQueues(cands, limit), nil
}

// drainQueues 是 pull/poll 共用的取走语义：按 seq 合并、受条数与字节上限约束。
func (b *Broker) drainQueues(cands []*Subscription, limit int) DrainResult {
	if limit <= 0 || limit > b.limits.MaxDrainMessages {
		limit = b.limits.MaxDrainMessages
	}
	now := b.now()
	for _, sub := range cands {
		b.pruneQueue(sub, now)
	}
	var (
		out     []Envelope
		runes   int
		dropped int
		more    bool
	)
	for len(cands) > 0 && len(out) < limit {
		// 选 seq 最小的队首：跨订阅合并仍保持发布顺序。
		best := -1
		for i, sub := range cands {
			if len(sub.queue) == 0 {
				continue
			}
			if best < 0 || sub.queue[0].env.Seq < cands[best].queue[0].env.Seq {
				best = i
			}
		}
		if best < 0 {
			break
		}
		sub := cands[best]
		msg := sub.queue[0]
		n := utf8.RuneCountInString(msg.env.Text)
		if len(out) > 0 && runes+n > b.limits.MaxDrainRunes {
			break
		}
		sub.queue = sub.queue[1:]
		sub.queueBytes -= msg.bytes
		b.queueBytes -= msg.bytes
		if sub.queueBytes < 0 {
			sub.queueBytes = 0
		}
		if b.queueBytes < 0 {
			b.queueBytes = 0
		}
		out = append(out, msg.env)
		runes += n
	}
	for _, sub := range cands {
		dropped += sub.droppedSince
		sub.droppedSince = 0
		if len(sub.queue) > 0 {
			more = true
		}
	}
	if out == nil {
		out = []Envelope{}
	}
	return DrainResult{Messages: out, Dropped: dropped, More: more}
}

// ReadyDigests 返回已过合并窗口、仍在队列里的 digest 订阅。
// 由 App 的 20 秒调度循环调用；窗口内到达的新消息继续累积。
func (b *Broker) ReadyDigests(now time.Time, window time.Duration) []*Subscription {
	if window < 0 {
		window = 0
	}
	out := make([]*Subscription, 0, 4)
	for _, sub := range b.subs {
		if sub.HostOwned || sub.Mode != ModeDigest || len(sub.queue) == 0 || sub.lastQueueAt.IsZero() {
			continue
		}
		if now.Sub(sub.lastQueueAt) >= window {
			b.pruneQueue(sub, now)
			if len(sub.queue) > 0 {
				out = append(out, sub)
			}
		}
	}
	return out
}

// TakeDigest 取走一条 digest 订阅队列里的消息（最多 limit 条），消费即删除。
func (b *Broker) TakeDigest(sub *Subscription, limit int) []Envelope {
	if sub == nil || sub.HostOwned || sub.Mode != ModeDigest {
		return nil
	}
	if limit <= 0 || limit > b.limits.MaxDrainMessages {
		limit = b.limits.MaxDrainMessages
	}
	now := b.now()
	b.pruneQueue(sub, now)
	n := len(sub.queue)
	if n > limit {
		n = limit
	}
	out := make([]Envelope, 0, n)
	for i := 0; i < n; i++ {
		msg := sub.queue[0]
		sub.queue = sub.queue[1:]
		sub.queueBytes -= msg.bytes
		b.queueBytes -= msg.bytes
		out = append(out, msg.env)
	}
	if sub.queueBytes < 0 {
		sub.queueBytes = 0
	}
	if b.queueBytes < 0 {
		b.queueBytes = 0
	}
	if len(sub.queue) == 0 {
		sub.lastQueueAt = time.Time{}
	} else {
		sub.lastQueueAt = now
	}
	return out
}

// Sweep 清理过期订阅与过期队列消息；由 App 的 20 秒循环调用。
func (b *Broker) Sweep(now time.Time) int {
	kept := b.subs[:0]
	removed := 0
	queueBytes := 0
	for _, sub := range b.subs {
		if !sub.HostOwned && sub.Expired(now) {
			removed++
			continue
		}
		b.pruneQueue(sub, now)
		queueBytes += sub.queueBytes
		kept = append(kept, sub)
	}
	b.subs = kept
	b.queueBytes = queueBytes
	b.autoBot = pruneAutoMap(b.autoBot, now)
	b.autoHost = pruneTimes(b.autoHost, now)
	return removed
}

func pruneAutoMap(in map[int][]time.Time, now time.Time) map[int][]time.Time {
	out := make(map[int][]time.Time, len(in))
	for k, v := range in {
		v = pruneTimes(v, now)
		if len(v) > 0 {
			out[k] = v
		}
	}
	return out
}

// Summary 返回给界面的只读计数。
func (b *Broker) Summary() Summary {
	var sum Summary
	for _, sub := range b.subs {
		if !sub.HostOwned {
			sum.Subscriptions++
		}
		sum.Queue += len(sub.queue)
		sum.Dropped += sub.dropped
	}
	return sum
}

// BotSummary 返回某个机器人自己的订阅计数，供侧栏 tooltip 使用。
func (b *Broker) BotSummary(botID int) Summary {
	var sum Summary
	for _, sub := range b.subs {
		if sub.OwnerBotID != botID || sub.HostOwned {
			continue
		}
		sum.Subscriptions++
		sum.Queue += len(sub.queue)
		sum.Dropped += sub.dropped
	}
	return sum
}

// States 返回可落盘的 agent 订阅快照；隐式 inbox 由机器人自动生成，
// UI 插件订阅随插件卸载回收，两者都不落盘。
func (b *Broker) States() []SubscriptionState {
	out := make([]SubscriptionState, 0, len(b.subs))
	for _, sub := range b.subs {
		if sub.HostOwned || sub.Target != TargetSession {
			continue
		}
		out = append(out, SubscriptionState{
			ID:             sub.ID,
			OwnerBotID:     sub.OwnerBotID,
			OwnerSessionID: sub.OwnerSessionID,
			Topic:          sub.Topic,
			Mode:           string(sub.Mode),
			Where:          cloneWhere(sub.Where),
			AllowSelf:      sub.AllowSelf,
			CreatedAt:      sub.CreatedAt,
			ExpiresAt:      sub.ExpiresAt,
		})
	}
	return out
}

// Restore 恢复一份落盘的订阅。无效项跳过；调用方负责先校验 owner 是否还在。
func (b *Broker) Restore(states []SubscriptionState) int {
	now := b.now()
	restored := 0
	for _, st := range states {
		if st.ID == "" || st.OwnerBotID <= 0 || st.OwnerSessionID <= 0 {
			continue
		}
		topic := Normalize(st.Topic)
		if err := ValidateFilter(topic); err != nil {
			continue
		}
		mode := Mode(st.Mode)
		if mode != ModeAuto && mode != ModePull && mode != ModeDigest {
			continue
		}
		if err := ValidateWhere(st.Where, b.limits); err != nil {
			continue
		}
		if !st.ExpiresAt.IsZero() && !now.Before(st.ExpiresAt) {
			continue
		}
		if b.countAgentSubs(st.OwnerBotID, st.OwnerSessionID) >= b.limits.MaxSubsPerBot || len(b.subs) >= b.limits.MaxSubsTotal {
			continue
		}
		sub := &Subscription{
			ID: st.ID, OwnerBotID: st.OwnerBotID, OwnerSessionID: st.OwnerSessionID,
			Topic: topic, Mode: mode, Target: TargetSession,
			CreatedAt: st.CreatedAt, ExpiresAt: st.ExpiresAt,
			Where: cloneWhere(st.Where), AllowSelf: st.AllowSelf,
		}
		b.subs = append(b.subs, sub)
		if n, err := strconv.Atoi(strings.TrimPrefix(st.ID, "sub-")); err == nil && n > b.nextSub {
			b.nextSub = n
		}
		restored++
	}
	return restored
}

// record 写入诊断环；正文只留前 200 字符。
func (b *Broker) record(env Envelope) {
	if b.limits.MaxRecent <= 0 {
		return
	}
	b.recent = append(b.recent, Recent{
		ID: env.ID, Topic: env.Topic, From: env.From, At: env.At,
		Bytes: len(env.Text), Text: clipRunes(env.Text, 200),
	})
	if len(b.recent) > b.limits.MaxRecent {
		b.recent = b.recent[1:]
	}
}

// Snapshot 返回全部订阅（含宿主隐式 inbox）的只读快照，供诊断面板使用。
func (b *Broker) Snapshot() []SubscriptionView {
	out := make([]SubscriptionView, 0, len(b.subs))
	for _, sub := range b.subs {
		out = append(out, SubscriptionView{
			ID: sub.ID, OwnerBotID: sub.OwnerBotID, OwnerSessionID: sub.OwnerSessionID,
			PluginID: sub.PluginID,
			Topic:    sub.Topic, Mode: string(sub.Mode), Where: cloneWhere(sub.Where),
			AllowSelf: sub.AllowSelf, HostOwned: sub.HostOwned,
			Queue: len(sub.queue), Dropped: sub.dropped, LastDrop: sub.lastDrop,
			CreatedAt: sub.CreatedAt, ExpiresAt: sub.ExpiresAt,
		})
	}
	return out
}

// Recent 返回诊断环的副本。
func (b *Broker) Recent() []Recent {
	return append([]Recent(nil), b.recent...)
}

// FiltersFor 返回某个机器人的全部订阅过滤器（诊断用）。
func (b *Broker) FiltersFor(botID int) []string {
	out := make([]string, 0, 4)
	for _, sub := range b.subs {
		if sub.OwnerBotID == botID || (sub.HostOwned && sub.BotID == botID) {
			out = append(out, sub.Topic)
		}
	}
	sort.Strings(out)
	return out
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
