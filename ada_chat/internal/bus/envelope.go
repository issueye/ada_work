package bus

import "time"

// Kind 是信封的来源类别：宿主事件、agent 发布、UI 插件（P2）。
type Kind string

const (
	KindHost   Kind = "host"
	KindAgent  Kind = "agent"
	KindPlugin Kind = "plugin"
)

// From 是信封里展示与寻址的来源。SessionID 故意不在信封里：
// 它只用于宿主判断「是否把消息投回发布者自己的会话」，不需要让别的 agent 看到。
type From struct {
	Kind     Kind   `json:"kind"`
	BotID    int    `json:"botId,omitempty"`
	Name     string `json:"name,omitempty"`
	PluginID string `json:"pluginId,omitempty"`
}

// Identity 是 broker 在发布时使用的调用方身份；SessionID 是宿主内部的，
// 不进信封、不跨进程。
type Identity struct {
	Kind      Kind
	BotID     int
	Name      string
	PluginID  string
	SessionID int
}

// Envelope 是总线消息的稳定契约（docs/message-bus.md §6）。
type Envelope struct {
	ID    string    `json:"id"`
	Seq   int64     `json:"seq"`
	Topic string    `json:"topic"`
	At    time.Time `json:"at"`
	From  From      `json:"from"`
	Text  string    `json:"text"`
	// Attrs 只用于 where 过滤、UI 展示与审计；不拼进模型正文（§6.2）。
	Attrs map[string]string `json:"attrs,omitempty"`
	// ReplyTo/CorrelationID 是 P2 请求-响应的预留字段；v1 发布时非空即拒绝。
	ReplyTo       string `json:"replyTo,omitempty"`
	CorrelationID string `json:"correlationId,omitempty"`
}

// PublishRequest 是 agent/宿主发布一条消息的入参。
type PublishRequest struct {
	Topic         string
	Text          string
	Attrs         map[string]string
	ReplyTo       string
	CorrelationID string
}

// PublishResult 是一次发布的只读结果。
type PublishResult struct {
	Envelope Envelope
	Matches  []*Subscription
	// Dropped 是因扇出上限被跳过的订阅数；不是投递失败数。
	Dropped int
}

// SubscriptionState 是可落盘的订阅快照（只含 agent 订阅，不含隐式 inbox）。
type SubscriptionState struct {
	ID             string            `json:"id"`
	OwnerBotID     int               `json:"ownerBotId"`
	OwnerSessionID int               `json:"ownerSessionId"`
	Topic          string            `json:"topic"`
	Mode           string            `json:"mode"`
	Where          map[string]string `json:"where,omitempty"`
	AllowSelf      bool              `json:"allowSelf,omitempty"`
	CreatedAt      time.Time         `json:"createdAt"`
	ExpiresAt      time.Time         `json:"expiresAt,omitempty"`
}

// Info 是 bus.list 返回的订阅只读视图。
type Info struct {
	ID        string            `json:"id"`
	Topic     string            `json:"topic"`
	Mode      string            `json:"mode"`
	Where     map[string]string `json:"where,omitempty"`
	AllowSelf bool              `json:"allowSelf,omitempty"`
	Queue     int               `json:"queue,omitempty"`
	Dropped   int               `json:"dropped,omitempty"`
	// LastDrop 是最近一次丢弃原因（self/queue-full/expired/...）：只给诊断，
	// 让「已丢弃 N」不再是不可解释的数字。
	LastDrop  string     `json:"lastDrop,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// SubscriptionView 是诊断面板用的完整订阅快照（含宿主隐式 inbox 与 UI 插件订阅）。
type SubscriptionView struct {
	ID             string            `json:"id"`
	OwnerBotID     int               `json:"ownerBotId"`
	OwnerSessionID int               `json:"ownerSessionId"`
	PluginID       string            `json:"pluginId,omitempty"`
	Topic          string            `json:"topic"`
	Mode           string            `json:"mode"`
	Where          map[string]string `json:"where,omitempty"`
	AllowSelf      bool              `json:"allowSelf,omitempty"`
	HostOwned      bool              `json:"hostOwned,omitempty"`
	Queue          int               `json:"queue,omitempty"`
	Dropped        int               `json:"dropped,omitempty"`
	LastDrop       string            `json:"lastDrop,omitempty"`
	CreatedAt      time.Time         `json:"createdAt"`
	ExpiresAt      time.Time         `json:"expiresAt,omitempty"`
}

// Recent 是诊断环里的一条摘要：只留足够排障的字段，正文截断，不落盘。
type Recent struct {
	ID    string    `json:"id"`
	Topic string    `json:"topic"`
	From  From      `json:"from"`
	At    time.Time `json:"at"`
	Bytes int       `json:"bytes"`
	Text  string    `json:"text,omitempty"`
}

// Summary 是给界面 tooltip 的只读计数。
type Summary struct {
	Subscriptions int `json:"subscriptions"`
	Queue         int `json:"queue"`
	Dropped       int `json:"dropped"`
}
