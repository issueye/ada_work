package app

import "time"

// 工具调用是助手在回答过程中调用的本地能力。卡片长什么样属于界面，这里只放状态和数据。

type ToolState int

const (
	ToolRunning ToolState = iota
	ToolDone
	ToolFailed
)

// ToolCall 是一次调用：参数、结果、状态和耗时。ID 是模型给的 tool_call id，
// 同一轮里唯一；Open 是它在对话里是否展开。
type ToolCall struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Args    string        `json:"args,omitempty"`
	Details string        `json:"details,omitempty"`
	Result  string        `json:"result,omitempty"`
	State   ToolState     `json:"state"`
	Took    time.Duration `json:"took,omitempty"`
	Open    bool          `json:"open,omitempty"`
	// Images 是工具结果里带回的图片(如 image_read 的图片块):和用户附件一样
	// 复制到聊天目录 images/,state.json 只存路径,重开聊天仍能显示。
	Images []ImageAttachment `json:"images,omitempty"`
	// Tags 是调用时工具声明的语义 tag 快照(批 4,write/validation):
	// 汇报改动/验证段据此判定;旧记录为空,按内置默认名单兜底。
	// validation 只是插件自报:汇报标来源,不单独判契约完成。
	Tags []string `json:"tags,omitempty"`
	// ReadOnly 是调用时工具只读声明快照:指针区分已声明 false
	// 与旧记录未知(nil);声明非 write 但非只读时保守按有副
	// 作用记 run 日志。
	ReadOnly *bool `json:"readOnly,omitempty"`
	// Source 是工具所属插件 id 快照:自报验证标来源;空=未声明。
	Source string `json:"source,omitempty"`
	// LiveSubagent 标记这张 subagent 卡正由弹窗续聊真运行
	// (赵云复核残余批3):瞬时状态不落盘——重启后落盘的
	// running 卡没有它,即永久 running 残留,按中断处理,
	// 不挡继续、不误判真运行。真运行期间为 true,收尾清掉。
	LiveSubagent bool `json:"-"`
}

// ToolImage 是工具结果里携带的一张图片的原始字节;宿主落盘后再写进 ToolCall.Images。
type ToolImage struct {
	Name string
	Data []byte
}

// ToolEvent 是机器人进程发来的一个工具状态；Status 取 running/ok/denied/error/timeout。
type ToolEvent struct {
	ID       string
	Name     string
	Args     string
	Tags     []string
	ReadOnly *bool
	Source   string
	Details  string
	Status   string
	Text     string
	Duration time.Duration
	Images   []ToolImage
}

// Approval 是一次升级审批请求：工具或沙箱要越权时，runtime 经 RPC 让宿主决定；
// 宿主超时未答复时 runtime 按拒绝处理（fail-closed）。
type Approval struct {
	BotID   int
	Turn    int
	ID      string
	Source  string
	Op      string
	Target  string
	Reason  string
	Timeout time.Duration
	// ArrivedAt 是宿主收到审批的时刻,界面据此折算剩余
	// 倒计时(排队期间也流逝,不是弹窗打开才开始)。
	ArrivedAt time.Time
}

// Usage 是最近一轮的模型用量快照,输入框下方用它显示缓存命中率与上下文占比。
//
// CacheRead/InputTokens 为 0 表示供应商没报缓存或这一轮没有命中,UI 显示 0%。
// ContextUsed 是最后一次请求的 prompt+completion,ContextWindow 是模型上限(agent
// 没拿到元数据时会报保守默认值,UI 优先用供应商设置里的上下文长度)。
type Usage struct {
	InputTokens  int `json:"inputTokens,omitempty"`
	OutputTokens int `json:"outputTokens,omitempty"`
	// ReasoningTokens 是本轮输出里思考占的 token(⊆ OutputTokens,批 S);
	// 0 表示供应商没单独报,界面不显示思考占比而不是显示 0%。
	ReasoningTokens int `json:"reasoningTokens,omitempty"`
	CacheRead       int `json:"cacheRead,omitempty"`
	// LastInputTokens/LastCacheRead 是最近一次模型调用的单次用量；旧 agent 不报时
	// 为 0，不能把它当成“最近一次 0%”，界面要用 LastInputTokens>0 判断是否有值。
	LastInputTokens int       `json:"lastInputTokens,omitempty"`
	LastCacheRead   int       `json:"lastCacheRead,omitempty"`
	ContextUsed     int       `json:"contextUsed,omitempty"`
	ContextWindow   int       `json:"contextWindow,omitempty"`
	Model           string    `json:"model,omitempty"`
	At              time.Time `json:"at,omitempty"`
}

// PartKind 是一轮回答里的内容块类型。
type PartKind int

const (
	PartText PartKind = iota
	PartReasoning
	PartTool
	// PartContext 是运行中插入的用户上下文；它只用于展示，文本已通过
	// RPC session/inject 写进 agent 会话。
	PartContext
)

// InjectedContext 是 agent 侧注入策略上报的一段上下文(control.Update kind=context/injected)。
//
// 它和 PartContext 的区别只有一个:正文已经在 agent 的那次请求里了,
// 宿主不再 session/inject,只按同一套「上下文注入」行展示。
type InjectedContext struct {
	// Source 是来源标签(如「工作区上下文」「工具索引」)。
	Source string
	// Text 是注入的正文;宿主持久化前会截断。
	Text string
}

// Part 记录一轮回答里思考、文本与工具调用的先后顺序：模型可能先思考再调用工具，
// 也可能在工具结果之后继续写。Text 在 PartText / PartReasoning 上有值，
// ToolID 只在 PartTool 上有值；Open 只用于思考块与上下文注入行的展开状态。
//
// PartContext 的 Text 是来源标签（如「来自 小B」），Detail 才是插进这一轮的正文：
// 正文已经通过 RPC session/inject 交给 agent，这里留一份是为了让用户回看。
type Part struct {
	Kind   PartKind `json:"kind"`
	Text   string   `json:"text,omitempty"`
	Detail string   `json:"detail,omitempty"`
	ToolID string   `json:"toolId,omitempty"`
	Open   bool     `json:"open,omitempty"`
}
