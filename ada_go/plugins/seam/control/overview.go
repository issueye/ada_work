package control

import "time"

// 只读总览（批 F）：聚合网关新增的唯一只读方法 client.overview，
// 把某机器人的任务收件箱、断点恢复状态与四块常驻记忆以只读投影
// 下发移动端展示。只读口径明示：不标记收件箱已读、不改记忆、
// 不发起恢复——恢复动作涉及写入幂等与跨端一致（同一断点桌面与
// 手机同时续跑会重复执行），先只读展示并明示在桌面会话内一键
// 恢复（已完成写入按幂等键清单跳过）。网关白名单因此从 9 方法
// 扩到 10 方法，其余方法不变；直连 agent 不实现本方法。

// MethodClientOverview 是聚合网关的只读总览方法（批 F）。
const MethodClientOverview = "client.overview"

// OverviewRequest 指定要看哪个机器人的总览（网关路由用）。
type OverviewRequest struct {
	BotID int `json:"botId"`
}

// OverviewReply 是一台机器人的只读总览。Note 是只读口径明示，
// 移动端原样展示，不让用户误以为能在手机上处置。
type OverviewReply struct {
	BotID        int                `json:"botId"`
	BotName      string             `json:"botName,omitempty"`
	Note         string             `json:"note,omitempty"`
	Inbox        []OverviewInbox    `json:"inbox,omitempty"`
	InboxUnread  int                `json:"inboxUnread,omitempty"`
	InboxPending int                `json:"inboxPending,omitempty"`
	Recovery     []OverviewRecovery `json:"recovery,omitempty"`
	Memory       []OverviewMemory   `json:"memory,omitempty"`
}

// OverviewInbox 是一条收件箱里程碑的只读投影。SessionID 是聚合
// 会话键（可点开来源会话），无来源会话为空。
type OverviewInbox struct {
	ID        int       `json:"id"`
	Kind      string    `json:"kind"`
	KindLabel string    `json:"kindLabel"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail,omitempty"`
	At        time.Time `json:"at"`
	SessionID string    `json:"sessionId,omitempty"`
	Reported  bool      `json:"reported,omitempty"`
	Read      bool      `json:"read,omitempty"`
}

// OverviewRecovery 是一条会话的断点恢复状态只读投影。State 为
// recoverable/unrecoverable；Action 明示处置路径（桌面恢复），
// 移动端不提供恢复按钮。
type OverviewRecovery struct {
	SessionID    string    `json:"sessionId"`
	SessionTitle string    `json:"sessionTitle,omitempty"`
	State        string    `json:"state"`
	Reason       string    `json:"reason,omitempty"`
	LastStep     string    `json:"lastStep,omitempty"`
	PlanDone     int       `json:"planDone,omitempty"`
	PlanTotal    int       `json:"planTotal,omitempty"`
	ToolsDone    int       `json:"toolsDone,omitempty"`
	WritesDone   int       `json:"writesDone,omitempty"`
	UnknownWrite bool      `json:"unknownWrite,omitempty"`
	CheckpointAt time.Time `json:"checkpointAt,omitempty"`
	Action       string    `json:"action"`
}

// OverviewMemory 是一块常驻记忆的只读投影（不带桌面文件路径）。
// Persona 块正文在 Text（已截断），其余块是条目列表。
type OverviewMemory struct {
	Kind    string               `json:"kind"`
	Title   string               `json:"title"`
	Used    int                  `json:"used"`
	Cap     int                  `json:"cap"`
	Evicted int                  `json:"evicted,omitempty"`
	Updated time.Time            `json:"updated,omitempty"`
	Text    string               `json:"text,omitempty"`
	Entries []OverviewMemoryItem `json:"entries,omitempty"`
}

// OverviewMemoryItem 是一条记忆条目（带来源审计）。
type OverviewMemoryItem struct {
	Text       string    `json:"text"`
	Source     string    `json:"source,omitempty"`
	At         time.Time `json:"at,omitempty"`
	Importance int       `json:"importance,omitempty"`
}
