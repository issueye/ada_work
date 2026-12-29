// Package app 持有聊天应用的状态与行为：会话、消息、偏好和回复流程。视图只读它。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ada_chat/internal/bus"
	"ada_chat/internal/memory"
)

// Role 区分对话里的两种身份。
type Role int

const (
	RoleUser Role = iota
	RoleAssistant
)

// ImageAttachment 是用户随消息发送的一张图片。
//
// 图片在添加时复制到本机聊天目录(state.json 同级 images/),Path 指向这份副本;
// 发送时再读出字节、转成 base64 交给 RPC/模型,state.json 里只存路径。
type ImageAttachment struct {
	Path string `json:"path"`
	Mime string `json:"mime"`
	Name string `json:"name,omitempty"`
	// Bytes 是图片文件大小;发送前做总量校验,不用每次 stat。
	Bytes int `json:"bytes,omitempty"`
}

// Message 是一轮消息，可以带着先跑完的工具调用。
// Message 是对话里的一条消息。Parts 记录一轮回答的真实顺序。
type Message struct {
	ID        int         `json:"id"`
	Role      Role        `json:"role"`
	Text      string      `json:"text"`
	At        time.Time   `json:"at"`
	Streaming bool        `json:"streaming,omitempty"`
	Tools     []*ToolCall `json:"tools,omitempty"`
	// Images 是用户消息附带的图片;助手消息不从模型读图,保持为空。
	Images []ImageAttachment `json:"images,omitempty"`
	// Parts 保留一轮回答的真实顺序：模型先写的文字、工具调用、工具之后的文字。
	// 历史/非流式消息可能只有 Text 而没有 Parts。
	Parts []Part `json:"parts,omitempty"`
	// Retry 是这一轮正在自动重试的状态(RPC 请求失败/超时)。它只覆盖「上一次失败之后、
	// 重发的那一轮还没有任何事件」这段窗口:一旦又收到增量(文本/思考/工具/审批/提问)
	// 就说明 agent 已经接着干活,状态清空;再失败时由 Supervisor 重新标记。
	// 它是瞬时状态,不落盘:重启后这一轮本来就会按「中断」收尾。
	Retry *RetryState `json:"-"`
	// Elapsed 是一轮从开始到结束的耗时;结束后界面把过程折成一行时显示它。
	Elapsed time.Duration `json:"elapsed,omitempty"`
	// ReasoningElapsed 是这一轮思考增量流入的累计时长(批 S):按相邻
	// 思考 chunk 的间隔累加,工具/正文间隔不计。它是下界估计——
	// 首个 chunk 前的服务端思考测不到——界面文案带「约」。
	ReasoningElapsed time.Duration `json:"reasoningElapsed,omitempty"`
	// lastReasoningAt 是上一个思考 chunk 的到达时刻,只为累加
	// ReasoningElapsed,不落盘。
	lastReasoningAt time.Time `json:"-"`
	// Failed 标记这一轮以失败收场(连接中断/超时);折起的过程行据此显示「已中断」。
	Failed bool `json:"failed,omitempty"`
	// Review 是这一轮的会话回顾结果(control.Update kind=retrospect/result)。
	// nil 表示没触发或还没回来;它落盘,重开聊天记录仍然能看到「回顾」这一行。
	Review *ReviewInfo `json:"review,omitempty"`
	// ExecMode 是这一轮发送时的对话模式快照(robot/agent);界面据此决定
	// 机器人模式(先回复/状态行/汇报)还是 AGENT 全展开,中途切换会话模式
	// 时正在跑的一轮跟随会话当前模式,已结束的轮次按快照回看。
	ExecMode string `json:"execMode,omitempty"`
	// Ack 是机器人模式的先回复:优先 AI 首段文本(理解+打算),模型直奔
	// 工具未产出时宿主模板兜底(AckFallback=true)。
	Ack string `json:"ack,omitempty"`
	// AckFallback 标记 Ack 仍是宿主模板兜底,AI 首段文本到达后被替换。
	AckFallback bool `json:"ackFallback,omitempty"`
	// Brief 是机器人模式接活时生成的任务契约(目标/交付物/验收/边界/
	// 需拍板项);先回复/plan/子任务/汇报都引用它的条目 id。AGENT 模式
	// 与旧会话为空。
	Brief *TaskBrief `json:"brief,omitempty"`
	// Report 是机器人模式的完成汇报(契约核对/改动/产物/验证/未完成/
	// 风险),回合收尾时由宿主拼装落盘。
	Report *ExecReport `json:"report,omitempty"`
	// Recovery 是本轮被中断（杀进程/重启/连接断）时的断点恢复提示
	// 快照（批 B）：真相在机器人家目录 runs/ 事件日志，重启时按
	// 日志重算挂回；可一键恢复或明示不可恢复原因。
	Recovery *RunRecovery `json:"recovery,omitempty"`
	// ContinueConsumed 标记本轮统一继续入口已被成功执行消费
	// （评审高 6）：消费后入口永不复活，防旧轮次目标与最新
	// Brief/preamble 矛盾时重复派发；后续轮次存在时入口另按
	// superseded 失效（见 ContinuePlanFor），两道都留。
	ContinueConsumed bool `json:"continueConsumed,omitempty"`
	// ContinueWarning 是用户点「知道了/不恢复」摘掉断点提示后
	// 仍保留的降级警告原因（赵云复核残余批3）：提示可关，但
	// 警告不可绕——之后无论点统一继续还是手动发下一轮，文本/
	// preamble 都必须带「不按断点跳过已完成写入、先核对现状」，
	// 直到一轮真发出并完成才清。落盘，重启不丢。
	ContinueWarning string `json:"continueWarning,omitempty"`
	// Compact 非空表示这是「摘要（压缩当前会话）」的摘要消息：
	// 生成中/已压缩/失败状态与撤销原文快照都在里面（见 commands.go）。
	Compact *CompactInfo `json:"compact,omitempty"`
	// Usage 是本轮用量快照（agent-loop 本轮累计，含子任务用量）：
	// 汇报成本/按模型汇总/后台弹窗只认它，不读会话最近一轮用量，
	// 旧轮次回看不会串上下一轮的数字。旧消息为空，成本段不编造。
	Usage *Usage `json:"usage,omitempty"`
	// PlanSteps 是本轮收尾时 plan 步快照(本轮更新过的步):
	// 汇报重建认它,不读会话当前 plan——后续轮改步/删步不串
	// 进旧轮汇报(评审低 12)。旧消息为空,退回时间窗判定。
	PlanSteps []TodoStep `json:"planSteps,omitempty"`
}

// ReviewInfo 是一轮结束后的会话回顾结果:模型判定记住几条,或者为什么没记。
// 没有它,「回顾没生效」和「模型判定不值得记」在界面上分不清。
type ReviewInfo struct {
	Action  string `json:"action"`            // remember | skip
	Written int    `json:"written,omitempty"` // 实际新增的记忆条数(去重后)
	// SkillsWritten 是实际新增的机器人私有技能数:回顾也能生成技能,只显示
	// 「记住 N 条」会让「只生成了技能」看起来像什么都没发生。
	SkillsWritten int      `json:"skillsWritten,omitempty"`
	Reason        string   `json:"reason,omitempty"` // 模型给的理由,或跳过/失败的原因
	Kinds         []string `json:"kinds,omitempty"`  // 归纳 / 汇总 / 反思 / 总结
}

// RetryState 描述一次自动重试:第几次、总共几次、上一次失败的原因。
type RetryState struct {
	Attempt int    `json:"attempt"`
	Max     int    `json:"max"`
	Reason  string `json:"reason,omitempty"`
}

// clearRetry 是「这一轮又活过来了」的唯一出口。
//
// 重发的一轮只要还有事件进来(文本、思考、工具、审批、提问),就说明 agent 已经在
// 接着执行原任务:继续显示「正在重试」会让用户以为还卡在重试里,实际工作早就恢复了。
// 清掉不会漏掉真正的重试——下一次尝试再失败时 Supervisor 会重新标记。
func (m *Message) clearRetry() {
	if m != nil {
		m.Retry = nil
	}
}

// Session 是一条对话。BotID 非零时，回答来自那个机器人的进程实例。
// Session 是一条对话：机器人、标题、预览和消息。
type Session struct {
	ID      int       `json:"id"`
	Title   string    `json:"title"`
	Preview string    `json:"preview,omitempty"`
	Updated time.Time `json:"updated"`
	Unread  int       `json:"unread,omitempty"`
	Pinned  bool      `json:"pinned,omitempty"`
	// Archived 归档的对话从「今天/更早」移到「归档」;消息与 id 都保留。
	Archived bool `json:"archived,omitempty"`
	// Queue 是生成中排队的用户消息;当前这一轮结束时按顺序自动发出。
	Queue []string `json:"queue,omitempty"`
	// QueueTags 与 Queue 逐项对齐:>0 表示这条排队消息是某个「等待唤醒」的触发点
	// (值是 BotWait.ID)。等待本身不跨重启,所以它也不落盘。
	QueueTags []int `json:"-"`
	// QueueTaskIDs 与 Queue 逐项对齐(批3 路由):非空表示这条
	// 排队消息依赖该子任务(taskId 或卡片 id)完成才发送,
	// 子代理终态时触发 drainQueue。落盘,重启后绑定仍在
	// (子代理已中断则按终态解除,不永久卡队列)。
	QueueTaskIDs []string `json:"queueTaskIds,omitempty"`
	// QueueSentIDs 与 Queue 逐项对齐:非零表示这条排队消息
	// 是用户发送、对应 UserSent 记录 id(排空/撤回删记录
	// 防双气泡);0 是系统排队(bus/定时等),无用户气泡。
	// 落盘,重启后排队气泡与队列仍对齐。旧数据缺失补 0。
	QueueSentIDs []int `json:"queueSentIds,omitempty"`
	// UserSent 是用户发送记录:插话/steer/续聊/排队等不落
	// RoleUser 消息的去向靠它在主对话区投影用户气泡+去向
	// 标记(见 user_sent.go)。落盘,旧数据无此字段为空。
	UserSent []UserSentRecord `json:"userSent,omitempty"`
	BotID    int              `json:"botId"`
	// Kind 是会话类型:main 主会话(每机器人一条,主线/plan/记忆)/
	// side 旁聊(支线,不污染主上下文);空是旧数据或任务会话,
	// 恢复时归一(见 session_modes.go)。
	Kind string `json:"kind,omitempty"`
	// ExecMode 是本会话的对话模式:robot 机器人 / agent AGENT;空表示
	// 继承机器人默认(DefaultExecMode),再空按会话类型默认。
	ExecMode string `json:"execMode,omitempty"`
	// PendingContext 是待注入的上下文(旁聊结论带回等):下一轮发送前
	// 拼进模型上下文,发送成功才算注入(见 confirmInjection);落盘,
	// 重启不丢。
	PendingContext []string `json:"pendingContext,omitempty"`
	// PendingContextTaken 是已随本轮 preamble 取走、等发送结局的
	// 待注入上下文:本轮成功才丢弃,失败放回 PendingContext 下一轮
	// 重注入,不静默丢。落盘,重启恢复时放回队列(见
	// normalizeSessionKinds)。
	PendingContextTaken []string `json:"pendingContextTaken,omitempty"`
	// preambleTaken 记本轮 preamble 是否已被发送路径取走:取走前
	// 失败/停止不算注入,记忆哈希不落标记。瞬时状态不落盘。
	preambleTaken bool `json:"-"`
	// TaskID 非零时是托管任务会话（默认只读）；属于哪个 leader 查任务的 LeaderID。
	TaskID int `json:"taskId,omitempty"`
	// BranchFromSessionID 是分支来源会话 id；0 表示不是分支。分支复制来源消息，
	// 是独立会话，不会修改来源。首次发送时宿主的 HistoryPrompt 会把复制来的
	// 历史压成上下文 preamble 交给新 agent 会话。
	BranchFromSessionID int        `json:"branchFromSessionId,omitempty"`
	Messages            []*Message `json:"messages,omitempty"`
	// Todo 是 agent 当前的任务计划;随会话持久化,重启后仍可查看。
	Todo *Todo `json:"todo,omitempty"`
	// PlanNextStepSeq 是 plan 步 id 序号高水位+1,plan 清空后
	// 也不回退,新步不复用已删步 id(评审低 12)。
	PlanNextStepSeq int `json:"planNextStepSeq,omitempty"`
	// Usage 是最近一轮的模型用量;输入框下方显示缓存命中率与上下文占比。
	Usage *Usage `json:"usage,omitempty"`
	// RPCSessionID 是 agent 侧的会话 id;进程重建时用它 session/load 恢复历史。
	RPCSessionID string `json:"rpcSessionId,omitempty"`
	// PendingHistory 是本轮发送前在 UI 线程算好的历史 preamble;只在
	// 新建 agent 会话时被 bot 取走,不随 state.json 持久化。
	PendingHistory string `json:"-"`
	// PendingPreamble 是编排名单/角色/工作区说明;每轮发送前计算,不落盘。
	PendingPreamble string `json:"-"`
	// PreserveTodoOnRebuild 表示下一次 agent 会话重建是宿主主动的
	// 上下文替换（摘要压缩/撤销压缩），不是进程丢失：ClearAgentDerived
	// 据此保住 plan，只清用量。落盘，重启后首轮重建仍生效。
	PreserveTodoOnRebuild bool `json:"preserveTodoOnRebuild,omitempty"`
}

// Prefs 是用户在设置里保存的偏好。它同时写进本机配置文件。
type Prefs struct {
	Name        string `json:"name,omitempty"`
	EnterToSend bool   `json:"enterToSend"`
	// Theme 是外观:"light" / "dark";空字符串表示跟随系统。
	Theme string `json:"theme,omitempty"`
	// Accent 是强调色:"indigo"(默认靛蓝)/"terracotta"/"blue"/"violet"/"teal"/"green"/"amber"/"rose"。
	// 旧版本保存的 "ink" 在读取时归一到 indigo;已保存的 terracotta 等预设保留不迁移。
	// 只影响模式标识/未读/运行状态等小信号与插件 accent 令牌;明暗模式仍由 Theme 决定。
	Accent string `json:"accent,omitempty"`
	// Skin 是界面皮肤包 ID（原生默认="onevra"，持久 ID 不变；其它值来自嵌入或
	// 用户安装的 Bowel 格式声明式皮肤）。皮肤保留作者完整配色、字体气质与圆角；
	// Accent 仅在默认原生外观下生效。空/未知值归一为 onevra。
	Skin string `json:"skin,omitempty"`
	// RuntimePath 是 RPC agent 可执行文件(ada 或任意 RPC agent)路径。
	RuntimePath string `json:"runtimePath,omitempty"`
	// AgentPreset 是传给 agent 的 RPC preset 文件路径。
	AgentPreset string `json:"agentPreset,omitempty"`
	// DisabledPlugins 是插件启停的**全局层默认**:用户在插件列表里停用的
	// 插件 id(桌面与机器人两侧共用一份)。每个机器人可用
	// Bot.PluginOverrides 显式覆盖(开/关),缺席才跟随这份默认;
	// 等级模型见 docs/plugin-levels.md。
	//
	// 两侧的停用机制不同,所以这里只存「意图」,由各自的宿主实现:
	//   - 桌面插件:跳过装载 / 运行期 Unload(只看全局层,不看机器人覆盖);
	//   - 机器人插件:按机器人折算有效停用集注入新起的进程。
	// 都只对新进程或下一次装载生效(机器人插件必须重启进程才能改装配)。
	DisabledPlugins []string `json:"disabledPlugins,omitempty"`
	// DisabledPluginSlots 是用户停用的「桌面插件槽位」（只隐藏该插件的一个
	// 槽位贡献，不卸载整个插件）。空表示所有槽位都启用。
	DisabledPluginSlots []DisabledPluginSlot `json:"disabledPluginSlots,omitempty"`
	// PetStyle 是宠物伙伴选择的形象 id(cat/dog/rabbit/bird/fish/turtle)；
	// 空或未知值按默认 cat 处理，由 pet-buddy 插件通过宿主服务读写。
	PetStyle string `json:"petStyle,omitempty"`
	// PetWindowX/Y 是用户拖动桌面宠物窗口后记住的左上角位置（屏幕 DIP）。
	// PetWindowMoved 为 false 时使用主显示器工作区右下角默认位置。
	PetWindowX     int  `json:"petWindowX,omitempty"`
	PetWindowY     int  `json:"petWindowY,omitempty"`
	PetWindowMoved bool `json:"petWindowMoved,omitempty"`
	// BotRoot 是新建机器人时默认的工作区根目录:在它下面按名字新建项目目录。
	// 留空表示回落到配置目录旁的 bots/(与 state.json 同级)。
	BotRoot string `json:"botRoot,omitempty"`
	// HomeRoot 是机器人/编排私有目录的根(技能、记忆、MCP、任务、定时任务)。
	// 留空表示 state.json 旁边的 home/;把它指到别的盘不影响工作区。
	HomeRoot string `json:"homeRoot,omitempty"`
	// EnvPaths 是常用命令的绝对路径（PowerShell、Node、Python 等）。
	// 保存后这些可执行文件所在目录会优先加入机器人进程的 PATH；留空表示不干预，
	// 仍按系统 PATH 查找。空行与重复命令在保存前由 ValidateEnvPaths 清掉。
	EnvPaths []EnvPath `json:"envPaths,omitempty"`
	// Onboarded 记录首次引导是否已走过(完成或跳过都算),之后不再自动弹出。
	Onboarded bool `json:"onboarded,omitempty"`
	// TurnIdleMinutes 是「多久没有新进展就中止这一轮」的分钟数;0 表示用默认(10 分钟)。
	// 工具多的长任务(构建、安装、遍历大目录)可能几分钟都没有事件,别设太小。
	TurnIdleMinutes int `json:"turnIdleMinutes,omitempty"`
	// Provider 是模型供应商覆盖："openai"/"replay"；空表示跟随 preset。
	Provider string `json:"provider,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	Model    string `json:"model,omitempty"`
	APIKey   string `json:"apiKey,omitempty"`
	// Providers 是用户维护的供应商列表;为空时把上面的单供应商字段迁过来。
	Providers []Provider `json:"providers,omitempty"`
	// ActiveProvider 是当前机器人进程使用的供应商 ID。
	ActiveProvider string `json:"activeProvider,omitempty"`
	// ThinkingTags 是思考级别标签集合;模型编辑器里可以移除或新增。
	ThinkingTags []string `json:"thinkingTags,omitempty"`
	// SkillAuditOff 关闭技能定期自检(默认开启)。
	SkillAuditOff bool `json:"skillAuditOff,omitempty"`
	// SkillAuditIntervalHours 是自检周期(小时);0 表示用默认 168。
	SkillAuditIntervalHours int `json:"skillAuditIntervalHours,omitempty"`
	// SkillAuditDryRun 只写报告、不自动合并/归档。
	SkillAuditDryRun bool `json:"skillAuditDryRun,omitempty"`
	// SkillAuditPolishOff 关闭合并后的模型润色(默认开启;没有可用供应商时自动跳过)。
	SkillAuditPolishOff bool `json:"skillAuditPolishOff,omitempty"`
	// WatchIdleMinutes 是任务会话多久没有新活动就提醒 leader;0 表示用默认 3 分钟。
	WatchIdleMinutes int `json:"watchIdleMinutes,omitempty"`
	// WatchCooldownMinutes 是同一任务两次提醒的最小间隔;0 表示用默认 10 分钟。
	WatchCooldownMinutes int `json:"watchCooldownMinutes,omitempty"`
	// ContextHintTokens 是上下文行内提示阈值(token,批 S):最近一轮
	// 上下文占用达到它时,输入框上方行内建议新任务新开会话;0 用
	// 默认 150000,负数关闭。只提示不阻断发送。
	ContextHintTokens int `json:"contextHintTokens,omitempty"`
	// InboxNotifyOff 关闭后台任务收件箱的主动通知（批 C）：关闭后
	// 里程碑仍记录进收件箱，只是不自动合并汇报、不弹 toast。
	InboxNotifyOff bool `json:"inboxNotifyOff,omitempty"`
	// InboxMergeMinutes 是两次合并汇报的最小间隔（分钟）；窗口内的
	// 新结果攒到窗口结束再合并成一条。0 表示不额外延迟，只靠主
	// 会话忙碌合并。
	InboxMergeMinutes int `json:"inboxMergeMinutes,omitempty"`
	// InboxQuiet 是静默时段，形如 "22-8"（22:00 到次日 08:00）；
	// 时段内不自动汇报，条目攒着结束后合并成一条。空表示未设置。
	InboxQuiet string `json:"inboxQuiet,omitempty"`
	// CreateExecMode 是侧栏新建 switch 记住的待创建模式(robot/agent):
	// 空按机器人模式。只决定下一次新建的定性,不改已有会话。
	CreateExecMode string `json:"createExecMode,omitempty"`
	// SemanticIndexModel 开启语义索引模型(potion-code-16M-v2):默认关,
	// 显式开启才经 assets 机制下载到数据目录 assets-cache/ 并硬链接
	// 落 models/(见 index_model.go);关着时 ada_index 不传
	// --model-dir,纯 BM25 可用。
	SemanticIndexModel bool `json:"semanticIndexModel,omitempty"`
	// TaskCardCollapsed/ReviewCardExpanded 是对话区任务/回顾
	// 浮卡宿主兜底形态的收缩状态(插件卡在槽时由插件按会话
	// 记住):两者默认都收缩为一条(UI v2 批2 设计稿
	// floatstrip),展开选择记住。TaskCardCollapsed 用指针
	// 区分未设置(nil=默认收缩)与显式展开(false);旧存档
	// 的显式收缩(true)保持,旧默认展开无标记故升级后先
	// 收缩一次,之后按用户选择。
	TaskCardCollapsed  *bool `json:"taskCardCollapsed,omitempty"`
	ReviewCardExpanded bool  `json:"reviewCardExpanded,omitempty"`
}

// ModelSpec 是供应商下的一个模型及其运行参数。
type ModelSpec struct {
	ID string `json:"id"`
	// ContextWindow 是上下文长度(token);0 表示未知。
	ContextWindow int `json:"contextWindow,omitempty"`
	// MaxOutput 是单次最大输出(token)。
	MaxOutput int `json:"maxOutput,omitempty"`
	// SummaryThreshold 是触发摘要的上下文占比(%);0 表示用默认。
	SummaryThreshold int `json:"summaryThreshold,omitempty"`
	// Thinking 是思考级别标签:默认 low/medium/high,也允许自定义。
	Thinking string `json:"thinking,omitempty"`
	// 单价(USD/百万 token,可选):配了才估算费用,未配只报 token。
	PriceInputPerM     float64 `json:"priceInputPerM,omitempty"`
	PriceOutputPerM    float64 `json:"priceOutputPerM,omitempty"`
	PriceCacheReadPerM float64 `json:"priceCacheReadPerM,omitempty"`
}

// Provider 是一个模型供应商:OpenAI 兼容端点或 replay;模型列表各自独立。
type Provider struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind,omitempty"` // openai | replay | 空(跟随 preset)
	Endpoint string `json:"endpoint,omitempty"`
	APIKey   string `json:"apiKey,omitempty"`
	// Providers 是用户维护的供应商列表;为空时把上面的单供应商字段迁过来。
	Providers []Provider `json:"providers,omitempty"`
	// ActiveProvider 是当前机器人进程使用的供应商 ID。
	ActiveProvider string `json:"activeProvider,omitempty"`
	// ThinkingTags 是思考级别标签集合;模型编辑器里可以移除或新增。
	ThinkingTags []string `json:"thinkingTags,omitempty"`
	// Model 是该供应商当前选中的模型 ID。
	Model  string      `json:"model,omitempty"`
	Models []ModelSpec `json:"models,omitempty"`
}

// EnsureProviders 把旧的单供应商字段迁成列表,并保证 ActiveProvider 与各供应商的 Model 指向有效项。
func (p *Prefs) EnsureProviders() {
	if p.ThinkingTags == nil {
		p.ThinkingTags = []string{"low", "medium", "high"}
	}
	if len(p.Providers) == 0 {
		if p.Provider == "" && p.Endpoint == "" && p.Model == "" && p.APIKey == "" {
			p.SyncLegacy()
			return
		}
		name := "默认供应商"
		switch p.Provider {
		case "openai":
			name = "OpenAI 兼容"
		case "replay":
			name = "Replay"
		}
		prov := Provider{ID: "default", Name: name, Kind: p.Provider, Endpoint: p.Endpoint, APIKey: p.APIKey, Model: p.Model}
		if p.Model != "" {
			prov.Models = []ModelSpec{{ID: p.Model}}
		}
		p.Providers = []Provider{prov}
	}
	for i := range p.Providers {
		prov := &p.Providers[i]
		if prov.ID == "" {
			prov.ID = "provider-" + strconv.Itoa(i+1)
		}
		if prov.Name == "" {
			prov.Name = prov.ID
		}
		if len(prov.Models) == 0 && prov.Model != "" {
			prov.Models = []ModelSpec{{ID: prov.Model}}
		}
		if prov.Model == "" && len(prov.Models) > 0 {
			prov.Model = prov.Models[0].ID
		}
	}
	if p.ActiveProvider == "" || !p.HasProvider(p.ActiveProvider) {
		p.ActiveProvider = p.Providers[0].ID
	}
	p.SyncLegacy()
}

// HasProvider 判断供应商 ID 是否存在。
func (p *Prefs) HasProvider(id string) bool {
	_, ok := p.ProviderByID(id)
	return ok
}

// ProviderByID 按 ID 取供应商。
func (p *Prefs) ProviderByID(id string) (Provider, bool) {
	for i := range p.Providers {
		if p.Providers[i].ID == id {
			return p.Providers[i], true
		}
	}
	return Provider{}, false
}

// ActiveProviderSpec 返回当前供应商;没有时 ok=false。
func (p *Prefs) ActiveProviderSpec() (Provider, bool) {
	return p.ProviderByID(p.ActiveProvider)
}

// SyncLegacy 把当前供应商快照写回旧的单供应商字段:
// supervisor 与插件宿主仍只认这套字段,列表是它的编辑面。
func (p *Prefs) SyncLegacy() {
	p.Provider, p.Endpoint, p.Model, p.APIKey = "", "", "", ""
	prov, ok := p.ActiveProviderSpec()
	if !ok {
		return
	}
	p.Provider = prov.Kind
	p.Endpoint = prov.Endpoint
	p.APIKey = prov.APIKey
	p.Model = prov.Model
	if p.Model == "" && len(prov.Models) > 0 {
		p.Model = prov.Models[0].ID
	}
}

// BotState 是一个机器人进程实例的连接状态。
type BotState int

const (
	BotStopped BotState = iota
	BotStarting
	BotRunning
	BotError
)

// 机器人权限档位。值直接采用 ada_go 的 sandbox 模式名，宿主把它注入
// ADA_BOT_PERMISSION，agent 侧映射成 sandbox-none 的模式，决定文件写入与命令的门槛。
const (
	// PermissionReadOnly 仅可查看：能读文件与搜索，不能写文件；命令由只读白名单拒绝。
	PermissionReadOnly = "read-only"
	// PermissionWorkspace 工作区修改：文件写入只允许工作目录与 /tmp（映射到工作目录的
	// .ada_tmp）；命令沿用 preset 的判定（当前用户权限），这是创建机器人的默认档位。
	PermissionWorkspace = "workspace-write"
	// PermissionFull 完全权限：文件、命令与网络全开；插件目录仍受保护。
	PermissionFull = "danger-full-access"
)

// ValidPermission 判断权限档位是否合法。
func ValidPermission(p string) bool {
	switch p {
	case PermissionReadOnly, PermissionWorkspace, PermissionFull:
		return true
	}
	return false
}

// EffectivePermission 返回机器人实际生效的档位。空值与未知值按工作区修改处理：
// 它是创建表单的默认值，也让旧状态文件里的机器人保持当前行为。
func EffectivePermission(p string) string {
	if ValidPermission(p) {
		return p
	}
	return PermissionWorkspace
}

// Bot 是一个机器人。它对应一个进程实例：Workspace 是这个进程的工作目录。
type Bot struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Instruction string `json:"instruction,omitempty"`
	// Soul 只在创建时用:新建机器人把这份灵魂写进家目录 SOUL.md(空则用
	// 角色模板带的,再空用默认模板)。灵魂的正本是那个文件,不进 state.json。
	Soul string `json:"-"`
	// Permission 是这个机器人进程的权限档位：read-only / workspace-write /
	// danger-full-access。空值按工作区修改处理；它注入 ADA_BOT_PERMISSION，进程级生效。
	Permission string `json:"permission,omitempty"`
	// Model 是这个机器人自己选的模型 ID；空表示跟随当前供应商的默认模型。
	// 它只对这个机器人的进程生效（通过 ADA_LLM_MODEL 注入），不改变全局设置。
	Model string `json:"model,omitempty"`
	// PlannerModel/ExecutorModel 是模型分工(可选):规划/审查子任务与
	// 批量执行子任务各用一个模型,经 ADA_BOT_PLANNER_MODEL /
	// ADA_BOT_EXECUTOR_MODEL 注入,subagent 工具按 role 选。空表示
	// 跟随 Model,未配置时单模型行为不变。
	PlannerModel  string `json:"plannerModel,omitempty"`
	ExecutorModel string `json:"executorModel,omitempty"`
	// TurnTokenBudget 是单轮 token 预算阈值(0=不限):80/100/
	// 200% 分档软提醒+注入收敛提示+里程碑汇报,不硬停轮、
	// 不拒绝工具(批 E,见 cost.go)。
	TurnTokenBudget int `json:"turnTokenBudget,omitempty"`
	// Thinking 是这个机器人自己选的思考等级（low/medium/high 或供应商里配置的自定义标签）；
	// 空表示跟随模型的设置。它通过 ADA_LLM_THINKING 注入，最终映射成请求的 reasoning_effort。
	Thinking string `json:"thinking,omitempty"`
	// DefaultExecMode 是机器人默认对话模式(robot/agent);空为按会话类型默认。
	// 会话自己的 ExecMode 优先。
	DefaultExecMode string   `json:"defaultExecMode,omitempty"`
	Workspace       string   `json:"workspace"`
	State           BotState `json:"-"` // 进程状态是瞬时的，重启后一律变成 BotStopped
	// Orchestration 是这个机器人作为 leader 的编排(名单+任务基准工作区);
	// nil 表示没有编排。成员身份不在自己身上记,查各 leader 的名单。
	Orchestration *Orchestration `json:"orchestration,omitempty"`
	// Template 是创建时使用的模板 key(空表示没有用模板)。它只记来源，
	// 内置角色模板还据此在新机器人创建时安装配套技能。
	Template string `json:"template,omitempty"`
	// TaskID/TaskWorkspace/LeaderID 只在任务进程克隆上临时设置;不进 state.json。
	// LeaderID 指明这份任务属于哪个 leader 的编排(技能/插件/MCP 按它取)。
	TaskID        int    `json:"-"`
	TaskWorkspace string `json:"-"`
	LeaderID      int    `json:"-"`
	PID           int    `json:"-"`
	Err           string `json:"-"`
	// Caps 是 agent 进程在 RPC initialize 里报告的工具/插件清单；进程级运行时数据，
	// 不落盘。nil 表示还没握到手（或对端不报告能力）。
	Caps *Capabilities `json:"-"`
	// Icon 是 ui 侧图标表里的键，Color 是 #rrggbb。
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
	// Env 是这个机器人进程的额外环境变量：key 必须是合法变量名，value 非空。
	// 它注入到 ada-rpc-agent 的环境里（优先级高于全局供应商设置，低于宿主保留变量），
	// 适合放每个机器人自己的 ADA_LLM_API_KEY / ADA_SECRET_* / endpoint 等。
	Env map[string]string `json:"env,omitempty"`
	// PluginOverrides 是这个机器人对插件启停的显式覆盖:pluginId -> 开/关,
	// 缺席表示跟随全局默认(Prefs.DisabledPlugins)。显式开覆盖全局关,
	// 显式关优先于全局开;固定停用(数据一致性硬约束)不在此表可覆盖范围。
	// 读写与有效状态计算见 plugin_toggle.go,等级模型见 docs/plugin-levels.md。
	PluginOverrides map[string]bool `json:"pluginOverrides,omitempty"`

	// 保活状态是瞬时的，不落盘：Retries 是连续失败次数，-1 表示自动重启已暂停；
	// NextRetry 是计划中的下一次自动重启；LastExit 是最近一次退出原因。
	Retries   int       `json:"-"`
	NextRetry time.Time `json:"-"`
	LastExit  string    `json:"-"`
	// restartPending 表示进程级配置变了、但还有一轮在跑:等这一轮结束再换进程
	// (见 restartWhenIdle)。瞬时状态,不落盘。
	restartPending bool
}

// BotEngine 管理机器人进程与 RPC 连接。它把状态回调到 App 的 Bot 方法。
type BotEngine interface {
	Start(b *Bot) error
	Stop(id int) error
	Send(b *Bot, turn int, text string, sessionID int) error
	// Cancel 终止该轮正在进行的 RPC 调用；已结束的轮次返回错误。
	Cancel(botID, turn int) error
	// Approve 回答一次升级审批请求；runtime 等不到答复时按拒绝处理。
	Approve(botID int, id string, allow bool, reason string) error
	Close() error
}

// BotImageEngine 是 BotEngine 的可选扩展:带图片的一轮输入。
// 不实现时 App 明确报「当前 agent 不支持图片输入」,不把图片静默丢掉。
type BotImageEngine interface {
	SendImages(b *Bot, turn int, text string, images []ImageAttachment, sessionID int) error
}

// BotTaskEngine 是 copy 任务级进程的可选扩展:任务 cwd 与成员常驻实例不同,
// 必须按 task 维度单独起停进程。
type BotTaskEngine interface {
	StartTask(b *Bot, taskID int) error
	StopTask(b *Bot, taskID int) error
}

// BotContextEngine 是运行中会话的上下文插入能力；RPC agent 在下一步读取。
type BotContextEngine interface {
	InjectContext(sessionID int, text string) error
}

// BotTurnContextEngine 是带轮次的上下文插入(可选扩展):引擎
// 只把 text 注入 turn 这一轮,turn 已结束/不是会话当前轮时
// 报错,不落到下一轮。预算/收敛这类绑定具体轮次的宿主提示
// 走它,防迟到注入串轮。key 是幂等键（赵云复核残余批3）：
// 注入结果歧义（agent 已写入但响应丢失/超时）时重试同 key
// 不得重复写入。不实现本扩展的引擎一律拒绝带轮注入——退回
// session 级注入没有 turn 标识,TOCTOU 下会串到下一轮。
type BotTurnContextEngine interface {
	InjectContextForTurn(sessionID, turn int, text, key string) error
}

// BotSessionResetEngine 是作废 agent 侧会话的能力（摘要压缩/撤销后）：
// 引擎丢掉进程内绑定并关闭旧 agent 会话，下一轮新建并经
// HistoryPrompt 续接宿主记录。不实现时只清落盘 RPC id，进程内
// 绑定还留着旧上下文——压缩只对界面生效，故 Supervisor 必须实现。
type BotSessionResetEngine interface {
	ForgetSession(sessionID int)
}

// App 是窗口显示的唯一一份状态。事件处理改它，视图每帧读它。
type App struct {
	Sessions []*Session
	ActiveID int
	Draft    string
	// DraftImages 是输入框里还没发出、已复制到本机缓存的图片;
	// 发送或清空草稿时一起清掉,不写进 state.json。
	DraftImages []ImageAttachment
	Prefs       Prefs
	Bots        []*Bot
	// Tasks 是编排任务(按 LeaderID 归属);和 Bots 一样由 UI 线程独占,整体落盘。
	Tasks []*BotTask
	// Workspace 是最近一个机器人使用的目录，添加下一个机器人时作为默认值。
	Workspace string
	Engine    BotEngine

	// dispatch 把改状态并重绘的闭包送到 UI 线程；为空时在当前帧同步执行，测试因此是确定的。
	dispatch func(func())
	nextID   int
	// stateHealthy 表示当前 state.json 可解析;只有健康时才把旧文件写进 .bak,
	// 避免「主文件损坏 → 下次保存把损坏内容覆盖到唯一备份」。
	stateHealthy bool
	// 落盘合并异步写(主轮阻塞审计,见 state.go persist):
	// persistMu 护 dirty/timer/gen;persistWriteMu 串行化
	// 实际写盘(异步写者与 SaveState 同步刷盘互斥,代际
	// 防旧快照覆盖新快照)。workbenchMu 串行化工作台
	// deliverable/plan 异步文件写。
	persistMu      sync.Mutex
	persistDirty   bool
	persistTimer   *time.Timer
	persistGen     int64
	persistWritten int64
	persistWriteMu sync.Mutex
	workbenchMu    sync.Mutex
	// workbenchPlanGen/Written 是 plan.md 快照代际(键
	// 工作台目录):异步写者只写不比已写旧的快照,迟到
	// 的旧快照不覆盖新 plan。
	workbenchPlanGen     map[string]int64
	workbenchPlanWritten map[string]int64
	// restartBatch/restartBatched 把一次操作里连着登记的换进程压成每个机器人一次
	// (见 BatchRestarts)。只在内存里。
	restartBatch   int
	restartBatched map[int]bool
	// Approvals 是等待用户决定的升级审批，界面按队列显示；超时由 runtime 自己拒绝。
	Approvals []Approval
	// Questions 是等待用户回答的提问；一次只展示队首，回答/超时后移除。
	Questions     []Question
	questionMu    sync.Mutex
	questionOwner map[string]Question
	questionSeq   int
	// Notices 是待展示的单向通知（toast）；展示后由界面丢弃。
	Notices []Notice
	// Inbox 是后台任务收件箱（批 C，见 task_inbox.go）：里程碑条目
	// 持久化进 state.json，按 Key 去重，空闲时合并汇报到主会话。
	Inbox []*InboxEntry
	// subagentSteerNotes 是 steer/stop 送达状态明示(批3,
	// 瞬时不落盘):键 会话id/卡片id,面板/抽屉据此展示
	// 已送达/已排入/失败,不假成功。
	subagentSteerNotes map[string]string
	// subagentSteerUnreachable 记 steer 已明确未送达的卡片
	// (键 会话id/轮次/卡片id,瞬时):注册表里找不到该运行
	// (已结束/句柄撞号旧账/进程重启)时路由条不再把去向定
	// 给它,自动改道其它活跃子代理或新一轮,不反复撞 EINVAL。
	subagentSteerUnreachable map[string]bool
	// subagentPlanState 是子代理计划回送状态(瞬时不落盘):
	// 键 会话id/轮次/卡片id(释放指令键卡片段为空,每轮
	// 一次),值 1 已注入释放指令/2 计划已异步回送。进程
	// 重启后旧卡不冒充运行中,计划回送不重放(见
	// subagent_async.go 计划回送)。
	subagentPlanState map[string]int
	// dispatchFailNoted 记派发失败不下场指令已注入的卡片
	// (键 会话id/轮次/卡片id,瞬时):失败事件重复到达
	// 不重复注入。
	dispatchFailNoted map[string]bool
	// routeOverride 是用户在路由 chip 上改道的选择(批3,
	// 瞬时):只对当前会话+当前草稿有效,发送/改草稿后失效。
	routeOverride *RouteDecision
	// nowFn 是测试注入的时钟；nil 时用真实时间。
	nowFn     func() time.Time
	noticeSeq int
	// homeNotice 是「旧布局数据已搬进家目录」的一次性提示,由界面取走并弹一次 toast。
	homeNotice string
	// legacyNotice 是启动期旧项目组数据丢弃/清除的明示,界面取走弹一次。
	legacyNotice string
	// savedNextID 是恢复时读到的 state.json id 高水位（重构 2）:
	// nextID 永不回退到它以下,否则删掉最高 id 的消息后重启会复用 id,
	// 与 run 日志里的旧轮次撞号;对账也靠它区分崩溃孤儿（runID 高于
	// 高水位=投影没来得及落盘）与用户已删（runID 不高于高水位）。
	savedNextID int
	// reconcileNotice/lastReconcile 是启动跨存储对账的结果（重构 2）:
	// 修复了什么、孤儿轮次在哪,界面取走弹一次,不静默修复。
	reconcileNotice string
	lastReconcile   *ReconcileReport
	// memory 是统一记忆服务(宿主唯一写者);memoryOnce 保证首次使用时才加载。
	// 类型是接口:换成 SQLite/向量/远程实现时不动调用方。
	memoryOnce sync.Once
	memory     memory.Store
	// Waiters 是「等待唤醒」登记（见 wake.go）；只在内存里，宿主重启后清空。
	Waiters    []BotWait
	nextWaitID int
	// Bus 是消息总线的 broker（见 docs/message-bus.md）。它和 Waiters 一样由
	// UI 线程独占；测试直接构造 App 时懒初始化，不需要每个夹具都建 broker。
	Bus *bus.Broker
	// onBusUI 是「UI 插件订阅收到消息」的实时通知；由插件宿主注册。
	// 通知只带订阅与队列深度，消息本身留在队列里等 host.bus.poll 取走。
	onBusUI func(pluginID, subscriptionID string, queue int)
	// onPluginNotice 是插件动态激活/待同意通知的宿主钩子;由界面层
	// 注册,BusPublish 识别 topic/plugin/* 后在 UI 线程回调。
	onPluginNotice func(PluginNotice)
	// onChatResult 在任一会话一轮结束时收到最终结果（成功/失败/停止），
	// 由插件宿主注册后转发给宠物；不按「当前会话」筛选。
	onChatResult func(ChatResultInfo)
	// onSessionCreated 在桌面端新建会话时收到通知;Supervisor 注册后转发给
	// 聚合网关,已连接的移动端据此自动把新会话加进目录,不必手动刷新。
	onSessionCreated func(SessionCreatedInfo)
	// copyApplyMu 串行化副本自动应用与逐文件裁决：两者都会写基准工作区，
	// 不能交叉执行。任务状态归 UI 线程所有，这把锁只管写回动作本身。
	copyApplyMu sync.Mutex
	// approvalOwner 是审批 id → 请求 的同步副本：窗口运行时 a.apply 是异步投递，
	// DecideApproval 不能只靠界面队列来判断请求属于哪个机器人。
	approvalMu    sync.Mutex
	approvalOwner map[string]Approval

	// skillsMu/skillsCache 缓存按工作区扫描到的技能清单(面板每帧读它)。
	skillsMu    sync.Mutex
	skillsCache map[string]skillsEntry

	// schedMu/schedCache 缓存按工作区读到的定时任务清单(面板每帧读它)。
	schedMu    sync.Mutex
	schedCache map[string]schedEntry

	// skillAuditLoop 是当前常驻自检循环;设置保存后可整体重启换周期。
	skillAuditMu   sync.Mutex
	skillAuditLoop *skillAuditLoop
	// skillAuditRunMu 串行化同一进程内的自检执行:后台循环与「立即自检」不能
	// 同时读写同一批技能目录(合并/归档是读-改-写,并发会重复归档或丢更新)。
	skillAuditRunMu sync.Mutex
	// skillPolisher 是合并文案的可替换实现;nil 时按当前供应商自动构造,
	// 测试可注入假实现,避免真实网络。
	skillPolisherMu sync.Mutex
	skillPolisher   SkillPolisher
	// indexModelMgr 是语义索引模型下载状态机(懒建,见 index_model.go);
	// indexModelListeners 是状态变化监听(界面重绘/宿主刷新进程参数)。
	indexModelMu        sync.Mutex
	indexModelMgr       *indexModelManager
	indexModelListeners []func()
	// Run 事件日志重放状态（批 B，见 run_log.go）：按会话懒加载，
	// append 时增量折入。runMu 串行化日志写入与重放读取。
	runMu sync.Mutex
	// memInjected 记每会话已注入的记忆块+任务摘要哈希（批 D）：内容未变
	// 不重复注入；只在内存，宿主重启后为空，首轮自动重新注入恢复状态。
	// memStaged 是本轮已拼进 preamble、等发送结局才落标记的哈希:
	// 发送失败清掉暂存,下一轮重新注入,不静默丢记忆恢复。
	memInjectMu sync.Mutex
	memInjected map[int]string
	memStaged   map[int]string
	// budgetInjectAttempts 记预算分档提示注入尝试(批 E,
	// key=会话:轮:档:预算):注入失败不永久放弃该档,后续用量
	// 更新时按退避重试(赵云复核残余批3:无退避时频繁用量
	// 更新会在通道恢复前烧完封顶次数),次数封顶防通道已死
	// 时每步都撞一次注入。注入成功认过程行标记落盘。只在内存。
	budgetInjectAttempts map[string]*budgetInjectAttempt
	// pendingContinue 记统一继续/断点恢复已派发、等真进展确认
	// 的入口(赵云复核残余批3,key=新轮 turn):派发返回成功只
	// 代表 goroutine 已启动,BotStarting 异步初始化仍可能失败
	// ——入口先摘提示防重复点击,但确认(首个增量/工具/用量或
	// done)前保留恢复快照,无进展失败/停止时回滚失败轮并
	// 恢复入口,不报假成功、不丢 checkpoint。只在内存。
	pendingContinue map[int]*pendingContinueRestore
	// contribMu 串行化插件贡献登记(批 3,见 plugin_contrib.go):
	// pendingReport 是按轮归集未收尾的插件汇报段,preambleSections
	// 是已注册的插件 preamble 段声明+预提交文本。只在内存。
	contribMu        sync.Mutex
	pendingReport    map[reportTurnKey][]ReportSection
	preambleSections map[string]*pluginPreambleEntry
	// inboxPluginRate 是插件 inbox.record 的每插件速率窗口
	// (pluginId → 窗口内调用时刻,见 task_inbox.go 限流口径);
	// 与贡献登记共用 contribMu,只在内存,重启清零。
	inboxPluginRate map[string][]time.Time
	runLoaded       map[int]bool
	runStates       map[int]map[int]*RunState
	runSeq          map[int]int64
	// 统一持久信箱（批 1，见 mailbox.go）：mailboxLive 随
	// restore() 激活，未恢复的 App 不写信箱；mailbox 是按
	// 机器人懒加载的日志重放状态，mailboxMu 串行化入队/
	// 迁移/claim；mailboxBoot 是本进程 claim 所有权标识；
	// mailboxTaken 记每会话已随 preamble claim 的信封 id，
	// 发送成功 ack、失败 release（见 turn_lifecycle.go）。
	mailboxMu    sync.Mutex
	mailboxLive  bool
	mailboxBoot  string
	mailbox      map[int]*mailboxBox
	mailboxTaken map[int][]string
}

// New 建出一个工作台：偏好从本机配置文件读取，机器人/对话从上一次的状态文件恢复。
// 没有保存过时，Agent 设置回落到环境变量，工作台为空。
func New() *App {
	p := Prefs{
		EnterToSend: true,
		RuntimePath: strings.TrimSpace(os.Getenv("ADA_BOT_RUNTIME")),
		AgentPreset: strings.TrimSpace(os.Getenv("ADA_GO_AGENT_PRESET")),
		Provider:    strings.TrimSpace(os.Getenv("ADA_LLM_PROVIDER")),
		Endpoint:    strings.TrimSpace(os.Getenv("ADA_LLM_ENDPOINT")),
		Model:       strings.TrimSpace(os.Getenv("ADA_LLM_MODEL")),
	}
	if path, err := configFile(); err == nil {
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &p)
		}
	}
	// 环境变量只填充没有保存过的项；保存过的设置优先。
	if p.RuntimePath == "" {
		p.RuntimePath = strings.TrimSpace(os.Getenv("ADA_BOT_RUNTIME"))
	}
	if p.AgentPreset == "" {
		p.AgentPreset = strings.TrimSpace(os.Getenv("ADA_GO_AGENT_PRESET"))
	}
	if p.Provider == "" {
		p.Provider = strings.TrimSpace(os.Getenv("ADA_LLM_PROVIDER"))
	}
	if p.Endpoint == "" {
		p.Endpoint = strings.TrimSpace(os.Getenv("ADA_LLM_ENDPOINT"))
	}
	if p.Model == "" {
		p.Model = strings.TrimSpace(os.Getenv("ADA_LLM_MODEL"))
	}
	p.EnsureProviders()
	// 发布包换版本/删旧包后,配置里的 agent 路径与 preset 可能指向已删除目录;
	// 先按可执行文件旁的布局自愈,找不到再保留原值让错误可见。
	changed := false
	if exe, err := os.Executable(); err == nil {
		if next := resolveRuntimePath(p.RuntimePath, filepath.Dir(exe)); next != p.RuntimePath {
			p.RuntimePath, changed = next, true
		}
		if next := resolveAgentPreset(p.AgentPreset, filepath.Dir(exe)); next != p.AgentPreset {
			p.AgentPreset, changed = next, true
		}
		// 旧版把自动发现的运行时绝对路径写进了偏好；换发布包后那条旧路径仍在，
		// 会继续启动旧 agent。环境变量显式覆盖时不替用户做决定。
		if strings.TrimSpace(os.Getenv("ADA_BOT_RUNTIME")) == "" &&
			strings.TrimSpace(os.Getenv("ADA_GO_AGENT_PRESET")) == "" &&
			upgradeBundledRuntimePath(&p, filepath.Dir(exe)) {
			changed = true
		}
	}
	a := &App{Prefs: p}
	a.restore()
	if changed {
		_ = a.SavePrefs()
	}
	return a
}

// ConfigFile 返回偏好文件的位置；目录不存在时也能返回路径。
func ConfigFile() (string, error) { return configFile() }

// SkinsDir 是用户安装的声明式皮肤包目录（<配置目录>/skins/<id>/skin.json）。
// 内置皮肤已嵌入程序;这个目录只承载用户自己放入/未来皮肤库安装的包。
func SkinsDir() (string, error) {
	path, err := configFile()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "skins"), nil
}

var configPath = defaultConfigPath

// defaultConfigPath 是偏好文件的默认位置。测试进程同样不用真实位置(见 defaultStatePath)。
func defaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "ada_chat", "config.json")
	if inTestBinary() {
		return "", fmt.Errorf("测试进程不能使用真实偏好文件 %s:请在 TestMain 里调用 app.Sandbox()", path)
	}
	return path, nil
}

func configFile() (string, error) { return configPath() }

// SetConfigPath 覆盖偏好文件位置,返回恢复函数。只给宿主集成测试/工具用;生产代码不要调用。
func SetConfigPath(path string) (restore func()) {
	old := configPath
	configPath = func() (string, error) { return path, nil }
	return func() { configPath = old }
}

// SavePrefs 把当前偏好原子写入配置文件。
func (a *App) SavePrefs() error {
	path, err := configFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(a.Prefs, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SetDispatch 让应用在运行中的窗口里异步写回状态；不设时一切同步执行。
func (a *App) SetDispatch(fn func(func())) { a.dispatch = fn }

// OnUI 把 fn 送到 UI 线程并等待完成,返回 false 表示超时未执行。
// 机器人进程的 RPC 反向请求运行在独立 goroutine,读取/修改会话必须回到 UI 线程。
func (a *App) OnUI(fn func()) bool {
	return a.OnUIWithin(fn, 5*time.Second)
}

// OnUIWithin 是带自定义超时的 OnUI。bus.drain 站在模型请求的关键路径上，
// 不能用 5 秒把一次 llm/request 拖住；超时后调用方跳过本次注入。
//
// 超时即取消:排队闭包迟到被 UI 线程执行时先查取消标记,不再
// 执行 fn——否则调用方已报「未执行/跳过」,副作用却迟到落地
// (串轮、竞态写捕获变量)。竞态口径:fn 已开始执行时超时返回
// false,fn 仍跑完(打不断 UI 线程),调用方不得假设副作用绝对
// 没发生;fn 未开始就绝不开始。
func (a *App) OnUIWithin(fn func(), timeout time.Duration) bool {
	if a.dispatch == nil {
		fn()
		return true
	}
	var canceled atomic.Bool
	done := make(chan struct{}, 1)
	a.dispatch(func() {
		if canceled.Load() {
			return
		}
		fn()
		done <- struct{}{}
	})
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		canceled.Store(true)
		return false
	}
}

// UserName 是显示用户自己的名字；未设置时用「我」。
func (a *App) UserName() string {
	if name := strings.TrimSpace(a.Prefs.Name); name != "" {
		return name
	}
	return "我"
}

func (a *App) apply(fn func()) {
	if a.dispatch != nil {
		a.dispatch(fn)
		return
	}
	fn()
}

func (a *App) id() int {
	a.nextID++
	return a.nextID
}

func (a *App) now() time.Time {
	if a != nil && a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

// 一轮回答的时长策略:真正判死的是「多久没有新进展」,不是总时长。
// 默认 10 分钟(工具多的长任务可能几分钟都没有事件);总时长 60 分钟兜底。
const (
	defaultTurnIdleTimeout = 10 * time.Minute
	turnMaxTimeout         = 60 * time.Minute
)

// NeedsOnboarding 报告是否该显示首次引导:还没走过引导,且一个机器人都没有。
// 有机器人或有会话的老用户不再打扰——那说明配置已经能用。
func (a *App) NeedsOnboarding() bool {
	return a != nil && !a.Prefs.Onboarded && len(a.Bots) == 0 && len(a.Sessions) == 0
}

// TurnIdleTimeout 返回「没有新进展就中止」的阈值:设置里填了分钟数就用它。
func (a *App) TurnIdleTimeout() time.Duration {
	if a != nil && a.Prefs.TurnIdleMinutes > 0 {
		return time.Duration(a.Prefs.TurnIdleMinutes) * time.Minute
	}
	return defaultTurnIdleTimeout
}

// TurnMaxTimeout 是单轮的总时长上限(看门狗之外的最后一道闸)。
func (a *App) TurnMaxTimeout() time.Duration { return turnMaxTimeout }

// Current 返回窗口当前显示的会话。窗口总会有会话可显示。
func (a *App) Current() *Session {
	for _, s := range a.Sessions {
		if s.ID == a.ActiveID {
			return s
		}
	}
	if len(a.Sessions) > 0 {
		a.ActiveID = a.Sessions[0].ID
		return a.Sessions[0]
	}
	return nil
}

// SelectSession 打开一条对话，并清掉它的未读标记。已是
// 当前会话也清:用户可能在其它整页上点回这个会话,那一刻
// 才真看到,未读/已汇报徽标此时才该清。
func (a *App) SelectSession(id int) {
	a.ActiveID = id
	for _, s := range a.Sessions {
		if s.ID == id {
			s.Unread = 0
			if s.IsMainSession() {
				// 合并汇报就在眼前：已汇报条目清未读;待汇报的
				// 还没收敛进主会话,徽标保留到汇报真出现。
				for _, e := range a.Inbox {
					if e != nil && e.BotID == s.BotID && e.Reported {
						e.Read = true
					}
				}
			}
		}
	}
}

// DeleteSession 移除一条对话，返回它原来的位置；位置留给撤销用。
func (a *App) DeleteSession(id int) (int, bool) {
	for i, s := range a.Sessions {
		if s.ID != id {
			continue
		}
		// 正在生成的那一轮随对话一起没了去处,收尾回调再回来也找不到消息:
		// 这个机器人若正等着换进程(见 applyPendingRestart),得在这里换。
		abandoned, botID := s.Running(), s.BotID
		// 孤儿子代理(批3):删会话先逐个停其活跃子代理,
		// 不让后台子代理在无父会话时继续跑;完成回送到达
		// 时按孤儿记收件箱明示。撤销恢复不复活已停子代理。
		a.stopSessionSubagents(s)
		// 墓碑先行（重构 2）:run 日志保留不删,对账靠墓碑区分用户已删
		// 与崩溃孤儿,不复活已删会话。撤销删除时会话在投影里,墓碑不生效。
		a.tombstoneSessionRuns(s, "session")
		a.clearTaskBlockPointer(s.BotID, id)
		a.dropWaitersForSession(id)
		if a.Bus != nil {
			a.Bus.RemoveForSession(s.BotID, id)
		}
		a.Sessions = append(a.Sessions[:i], a.Sessions[i+1:]...)
		if a.ActiveID == id {
			if len(a.Sessions) == 0 {
				a.ActiveID = 0
			} else {
				a.ActiveID = a.Sessions[min(i, len(a.Sessions)-1)].ID
			}
		}
		a.persist()
		if abandoned {
			a.applyPendingRestart(botID)
		}
		return i, true
	}
	return 0, false
}

// RestoreSession 把撤销回来的对话放回原位。
func (a *App) RestoreSession(s *Session, at int) {
	if at < 0 || at > len(a.Sessions) {
		at = 0
	}
	a.Sessions = append(a.Sessions, &Session{})
	copy(a.Sessions[at+1:], a.Sessions[at:])
	a.Sessions[at] = s
	a.ActiveID = s.ID
	a.persist()
}

// SessionByID 返回指定对话；不存在返回 nil。
func (a *App) SessionByID(id int) *Session {
	for _, s := range a.Sessions {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// ArchiveSession 归档或取消归档一条对话。归档当前对话时切到一条未归档的，
// 避免界面停在一个刚从主列表移走的位置。
func (a *App) ArchiveSession(id int, archived bool) bool {
	for _, s := range a.Sessions {
		if s.ID != id {
			continue
		}
		s.Archived = archived
		if archived {
			// 归档的会话不会再被唤醒:它相关等待直接作废,避免目标完成时往归档会话里塞消息。
			a.dropWaitersForSession(id)
			// 订阅跟着会话走：归档后不再投递，取消归档也不会自动恢复（需要重新订阅）。
			if a.Bus != nil {
				a.Bus.RemoveForSession(s.BotID, id)
			}
		}
		if archived && a.ActiveID == id {
			a.ActiveID = 0
			for _, other := range a.Sessions {
				if !other.Archived {
					a.ActiveID = other.ID
					break
				}
			}
		}
		a.persist()
		return true
	}
	return false
}

// Send 把草稿送进对话，并交给它绑定的机器人。上一轮还在生成时不再接受新消息。
// Send 把草稿送进对话,并交给它绑定的机器人。
// 上一轮还在生成时改为排队:草稿进会话的 Queue,等这一轮结束自动发出,
// 这样用户可以在等待时继续输入,而不是被输入框挡住。
func (a *App) Send() {
	text := strings.TrimSpace(a.Draft)
	images := append([]ImageAttachment(nil), a.DraftImages...)
	if text == "" && len(images) == 0 {
		return
	}
	s := a.Current()
	if s == nil || s.BotID == 0 {
		return
	}
	if s.TaskID != 0 {
		// 托管任务会话由宿主写入；用户输入必须先「接管」，当前版本不支持。
		return
	}
	// 压缩轮不插话:摘要生成中再发只排队(压缩完成自动
	// 发出),注入摘要轮会污染摘要且仍要等它结束;chip
	// 同口径明示排队(见 RouteFor)。
	if len(images) == 0 && compactRunning(s) {
		a.Enqueue(text)
		a.ClearRouteOverride()
		return
	}
	// 批3 路由:生成中/后台子代理运行时按 chip 判定去向。
	// 去阻塞默认 steer:插话注入当前轮/发给运行中子代理,
	// 不确定也 steer(chip 明示可改道);只有明说等结果或
	// 改道选排队才排队。子代理 steer/续聊明确未送达时
	// 自动回退排队/新一轮+toast 明示,不明失败保留草稿;
	// 插话注入失败明示通知后排队兜底,不丢消息、
	// 不冒充已送达当前轮。
	if len(images) == 0 {
		if route, show := a.RouteFor(); show {
			switch route.Kind {
			case RouteSteerMain:
				if err := a.InsertContext(s.ID, steerMainText(text), "插话"); err != nil {
					a.BotNotice(s.BotID, "插话未送达当前轮",
						"注入失败("+err.Error()+"),已改为排队,本轮结束后发送。", "warning")
					a.Enqueue(text)
					a.ClearRouteOverride()
					if !s.Running() && a.Engine != nil {
						a.drainQueue(s, a.Engine) // 本轮刚结束的竞态立即发
					}
					return
				}
				// 插话只进 PartContext 过程行,极简对话区不展示:
				// 落发送记录投影用户气泡+去向标记,不静默吞。
				anchor := route.Turn
				if anchor == 0 {
					anchor = userSentAnchor(s)
				}
				a.recordUserSent(s, text, anchor, "已插话当前轮")
				a.Draft = ""
				a.ClearRouteOverride()
				a.persist()
				return
			case RouteSteer:
				if _, err := a.SteerSubagent(s.ID, route.Turn, route.ToolID, text); err != nil {
					// 明确未送达自动回退排队/新一轮+toast 明示,
					// 不明失败保留草稿;绝不静默吞消息。
					a.fallbackRouteSend(s, route, text, err, "子代理发送")
					return
				}
				a.Draft = ""
				a.ClearRouteOverride()
				a.persist()
				return
			case RouteContinue:
				if !a.Busy() {
					if err := a.ContinueSubagent(s.ID, route.Turn, route.ToolID, text); err != nil {
						a.setSteerNote(s.ID, route.ToolID, "续聊发送失败:"+steerFailureReason(err))
						a.fallbackRouteSend(s, route, text, err, "续聊发送")
						return
					}
					a.Draft = ""
					a.ClearRouteOverride()
					a.persist()
					return
				}
				// 主轮运行中不能直发子会话(可能正续派同一
				// 子会话,并发写互斥):插话注入当前轮请其续派
				// 同一子会话,不排队等主轮结束;注入失败才明示
				// 降级排队+待注入说明,不静默丢。
				steer := "【用户插话 · 续聊子代理】用户想续聊已结束子代理「" + route.Title +
					"」(子会话 " + route.ChildSessionID + "):" + text +
					"\n请续派同一子会话处理(优先 async=true 异步派发后释放本轮),不要并发直写子会话,也不要等本轮结束才处理。"
				if err := a.InsertContext(s.ID, steer, "插话"); err != nil {
					a.BotNotice(s.BotID, "插话未送达当前轮",
						"注入失败("+err.Error()+"),续聊消息已改为排队。", "warning")
					a.appendPendingContext(s, MailboxEnvelope{
						Kind:   MailboxContinue,
						Coords: MailboxCoords{Turn: route.Turn, ToolID: route.ToolID, ChildSessionID: route.ChildSessionID},
					}, "【用户想续聊已结束子代理「"+route.Title+"」(子会话 "+route.ChildSessionID+"),主轮运行中已排队】下一轮请续派同一子会话处理排队消息。")
					a.Enqueue(text)
				} else {
					a.recordUserSent(s, text, userSentAnchor(s),
						"已插话当前轮·续聊子代理「"+route.Title+"」")
					a.Draft = ""
					a.persist()
				}
				a.ClearRouteOverride()
				return
			case RouteQueueWait:
				note := "排队中"
				if route.Title != "" {
					note = "排队中·等「" + route.Title + "」完成后发送"
				}
				a.enqueueUser(s, text, route.TaskKey, note)
				a.Draft = ""
				a.ClearRouteOverride()
				a.persist()
				if !a.Busy() && a.Engine != nil {
					a.drainQueue(s, a.Engine) // 绑定已终态的竞态立即发
				}
				return
			case RouteDirect:
				a.appendPendingContext(s, MailboxEnvelope{Kind: MailboxSystemNotice},
					"【路由:简单问答】用户下一条是简单问答,直接回答,不要派子代理。")
			}
		}
	}
	a.ClearRouteOverride()
	if a.Busy() || a.sharedTaskRunningFor(s.BotID) {
		// shared 任务与成员自身会话互斥:任务跑着时自身会话的输入先排队,
		// 任务结束时由 dispatchAfterTaskReleased 排空。
		// 图片不进文本队列:排队的是纯文字。生成中带图发送时保留草稿,
		// 由界面提示「等这一轮结束再发」。
		if len(images) > 0 {
			return
		}
		a.Enqueue(text)
		return
	}
	a.Draft = ""
	a.DraftImages = nil
	a.sendText(s, text, images)
}

// steerMainText 是插话注入当前轮的文案:明示这是用户生成中
// 插话、与本轮关系由当前轮判断——相关并入调整,不相关的新
// 任务异步派发后台,不许排队占会话等整轮结束。
func steerMainText(text string) string {
	return "【用户插话】" + text +
		"\n(用户在生成中插话,不是新一轮:与本轮相关就并入调整当前工作;" +
		"是简单问答/短任务就下一步直接答;是无关新任务就用 subagent async=true 异步派发后台" +
		"(派发 prompt 要求子代理先给出计划和方向再执行),派发后不要等计划,计划异步回送," +
		"据此一句话向用户同步方向再继续/收尾本轮," +
		"不要让它排队等本轮结束,也不要自己执行长任务。已处理/已派发在正文里一句话明示。)"
}

// robotTurnBackgroundAfter 是机器人模式主轮自动转后台阈值:
// 主轮自己跑超过它还没释放会话,就注入转后台指令(见
// maybeBackgroundRobotTurn)。20 秒即纠正:主轮每轮先探索
// 6-13 个工具才派发时,60 秒提醒到得太晚。变量供测试缩短。
var robotTurnBackgroundAfter = 20 * time.Second

// robotTurnBackgroundSteps 是步数软闸:机器人主轮非子代理工具
// 调用达此数还没释放会话,注入转派发提醒(与时长闸共用两次
// 上限)。3 步即纠正,与派发前最多 2 个只读工具的过程上限
// 对齐(第 3 个非子代理工具就是越界信号)。软闸只注入提醒,
// 不硬停轮、不拒绝工具。变量供测试调。
var robotTurnBackgroundSteps = 3

// robotDispatchDiscipline 是机器人模式每轮随发送文本带给
// 模型的快速派发纪律(Jessica 口径:主轮只管任务管理与派
// 发,不自己执行长任务;派发后子代理先给出计划和方向,主
// 轮据此回复用户)。挂在 sendToBot:桌面/排队排空/重新
// 生成同口径,不进 preamble 注册表(三路径 preamble 逐字
// 一致口径不动),也不占待注入上下文的确认/回滚语义;
// 网关(移动端)轮次不经 sendToBot,是已知边界。计划异步
// 回送机制(释放指令/收件箱计划更新)见 subagent_async.go。
const robotDispatchDiscipline = "【主会话快速派发纪律】机器人模式主轮只做任务管理与派发,不自己执行长任务:" +
	"先一两句回复确认;只有简单问答、或一两步能完的短任务才在主轮直接答/做;" +
	"长任务/多步执行一律用 subagent async=true 派发,不要在主轮长跑探索/执行占着会话。" +
	"派发前最多 2 个只读工具摸现状,超过即派发;摸不清就把未知写进派发 prompt 让子代理摸," +
	"探索本身就是子代理的活,不要在主轮把现状摸透了才派发。" +
	"派发 prompt 自带目标、范围、现状与验收,并要求子代理第一步先给出计划和方向" +
	"(目标理解、步骤、方向与风险;多步任务先 plan_set)再执行。" +
	"派发后不要等计划:用一两句向用户说明已派发(任务与预期产出)就结束本轮释放会话," +
	"不编造计划;计划到达后宿主异步回送(收件箱计划更新+下一轮上下文),完成结论经收件箱/下一轮上下文回送。" +
	"派发失败不要自己下场补位执行长任务:修正参数重试派发、换档案重派,或明示派发失败与原因后结束本轮。" +
	"主轮默认工具面只有派发/计划/问答汇报/只读速查,写文件/shell/tool_exec 不在默认面;" +
	"确属一两步能完的短任务要直做,先调 declare_short_task 声明展开本轮工具面(reason 写清为什么短、还剩几步)再做," +
	"展开只限本轮、下一轮恢复默认面,界面会明示「本轮已展开直做」与理由;不要借展开在主轮长跑,发现其实是长任务就改派发。" +
	"主轮非子代理工具达 3 步或运行时长达 20 秒,宿主会注入转派发软提醒(不硬停)。"

// armRobotTurnBackground 在机器人模式一轮派出后挂转后台
// 定时器:到时该轮仍在生成则注入转后台指令;已结束空操作。
// 定时器只挂一次/轮(注入成功后由 maybeBackgroundRobotTurn
// 按上限再挂一次强提醒),不常驻轮询。
func (a *App) armRobotTurnBackground(s *Session, m *Message) {
	a.armRobotTurnBackgroundAfter(s, m, robotTurnBackgroundAfter)
}

// armRobotTurnBackgroundAfter 阈值在挂定时器时捕获:定时器
// goroutine 与再挂都不再读包级变量(测试改阈值无竞态)。
func (a *App) armRobotTurnBackgroundAfter(s *Session, m *Message, after time.Duration) {
	if s == nil || m == nil || s.TaskID != 0 ||
		NormalizeExecMode(m.ExecMode) != ExecModeRobot {
		return
	}
	if _, ok := a.Engine.(BotTurnContextEngine); !ok {
		return // 引擎不支持带轮注入时挂了也送不到,不假装会转后台
	}
	sessionID, turn := s.ID, m.ID
	time.AfterFunc(after, func() {
		a.apply(func() { a.maybeBackgroundRobotTurnAfter(sessionID, turn, after) })
	})
}

// maybeBackgroundRobotTurn 是主轮超阈值自动转后台的落点。
//
// 机制边界(明示,不假成功):宿主没有把运行中的主轮整体迁
// 到后台的引擎 API——主轮就是 agent 会话的一轮,Cancel 只会
// 掐死它,异步子代理派发也只有模型调 subagent async=true
// 一条路,宿主不能代派新子代理。最接近的真实现是超阈值后
// 向当前轮注入转后台指令:剩余工作异步派发、简短说明后结
// 束本轮释放会话,完成结论经既有收件箱/PendingContext 回
// 送。释放取决于模型下一步照做;正在跑的单个长工具调用要
// 等它返回、下一步组上下文时才读到注入。注入失败(引擎不
// 支持带轮注入等)发通知明示本轮仍在前台,不冒充已转后台。
// 同一轮最多注入两次(第二次强提醒),过程行「转后台」计数
// 即去重标记,落盘可回看。
func (a *App) maybeBackgroundRobotTurn(sessionID, turn int) bool {
	return a.maybeBackgroundRobotTurnAfter(sessionID, turn, robotTurnBackgroundAfter)
}

func (a *App) maybeBackgroundRobotTurnAfter(sessionID, turn int, after time.Duration) bool {
	s := a.SessionByID(sessionID)
	if s == nil || s.TaskID != 0 || currentTurnID(s) != turn {
		return false
	}
	var m *Message
	for _, msg := range s.Messages {
		if msg != nil && msg.ID == turn {
			m = msg
		}
	}
	if m == nil || NormalizeExecMode(m.ExecMode) != ExecModeRobot {
		return false
	}
	sent := 0
	for _, part := range m.Parts {
		if part.Kind == PartContext && part.Text == "转后台" {
			sent++
		}
	}
	if sent >= 2 {
		return false
	}
	// 点名已跑工具数与已用时长,不给「剩余只是收尾/验证就
	// 直接收尾」的台阶:要么立即派发,要么明示这是短任务
	// 直做并说清还剩几步。软注入提醒,不拒绝工具、不停轮。
	facts := fmt.Sprintf("本轮已跑 %d 个非子代理工具、已用时约 %d 秒",
		nonSubagentToolCount(m), int(robotTurnElapsed(a, m, after).Round(time.Second)/time.Second))
	text := "【转后台】" + facts + ",仍未释放会话" +
		"(步数闸 3 步/时长闸 20 秒):主轮只管任务管理与派发、不自己执行长任务," +
		"下一步立即把剩余工作用 subagent async=true 异步派发(已派发的不要重复派发)," +
		"派发 prompt 须自带目标、范围、现状与验收(子代理看不到本轮未落盘上下文)," +
		"并要求子代理先给出计划和方向再执行;派发后不要等计划,说明已派发就结束本轮释放会话," +
		"计划异步回送不编造,不要继续在主轮探索/执行。" +
		"只有确属一两步能完的短任务才可不派发,但必须先调 declare_short_task 声明「短任务直做」展开本轮工具面并说清还剩几步," +
		"不得以收尾/验证为由继续在主轮跑工具。完成结论会经收件箱/下一轮上下文回送。"
	if sent == 1 {
		text = "【转后台 · 再次提醒】" + facts + ",仍未释放会话:不要再调用探索/执行工具," +
			"立即把剩余工作 subagent async=true 异步派发(已派发勿重复)并结束本轮;" +
			"确属短任务直做的先调 declare_short_task 声明展开并说清剩余步数;实在无法派发就在正文里明示阻塞原因后结束本轮," +
			"不要继续占着会话长跑。"
	}
	key := fmt.Sprintf("background:%d:%d:%d", sessionID, turn, sent+1)
	if err := a.InsertContextForTurn(sessionID, turn, text, "转后台", key); err != nil {
		a.BotNotice(s.BotID, "自动转后台未送达",
			"本轮超阈值但注入失败("+err.Error()+"),仍在前台运行;可插话调整或停止本轮。", "warning")
		return false
	}
	// 模型没照做仍占会话时再提醒一次(上限两次,见上)。
	a.armRobotTurnBackgroundAfter(s, m, after)
	return true
}

// nonSubagentToolCount 数本轮非子代理工具调用:派发本身是
// 期望动作不计数,步数闸与转后台提醒点名共用同一口径。
func nonSubagentToolCount(m *Message) int {
	n := 0
	if m == nil {
		return 0
	}
	for _, c := range m.Tools {
		// 派发与声明展开都是期望动作,不计步数闸。
		if c != nil && !strings.EqualFold(c.Name, "subagent") &&
			!strings.EqualFold(c.Name, DeclareShortTaskTool) {
			n++
		}
	}
	return n
}

// robotTurnElapsed 是本轮已用时长:按消息起始时刻现算;旧
// 记录/夹具没有起始时刻时退回阈值 after(至少已跑满阈值),
// 不编造更精确的数字。
func robotTurnElapsed(a *App, m *Message, after time.Duration) time.Duration {
	if m != nil && !m.At.IsZero() {
		if d := a.now().Sub(m.At); d > 0 {
			return d
		}
		return 0
	}
	return after
}

// maybeBackgroundRobotTurnBySteps 是步数软闸落点:机器人主轮
// 非子代理工具调用数达阈值(第二次提醒达两倍)仍未释放会话,
// 注入转派发提醒。子代理派发本身不计数——派发正是期望动作。
// 只提醒不硬停:不取消轮次、不拒绝后续工具。
func (a *App) maybeBackgroundRobotTurnBySteps(s *Session, m *Message) bool {
	if s == nil || m == nil || !m.Streaming ||
		NormalizeExecMode(m.ExecMode) != ExecModeRobot {
		return false
	}
	if _, ok := a.Engine.(BotTurnContextEngine); !ok {
		return false
	}
	steps, sent := nonSubagentToolCount(m), 0
	for _, part := range m.Parts {
		if part.Kind == PartContext && part.Text == "转后台" {
			sent++
		}
	}
	if steps < robotTurnBackgroundSteps*(sent+1) {
		return false
	}
	return a.maybeBackgroundRobotTurn(s.ID, m.ID)
}

// Enqueue 把一条用户消息排进当前会话的待发送队列(不立刻
// 交给机器人),并落「排队中」发送记录:主对话区立即有
// 气泡,不只输入框上方队列条。系统排队不走这里(s.enqueue
// 直调,无气泡)。发送失败回退排队也走这里,气泡带排队
// 标记,不冒充已送达原目标。
func (a *App) Enqueue(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	s := a.Current()
	if s == nil || s.BotID == 0 || s.TaskID != 0 {
		return false
	}
	a.enqueueUser(s, text, "", "")
	a.Draft = ""
	a.persist()
	return true
}

// InsertContext 是宿主唯一的「插入上下文」入口：把 text 插进 sessionID 这一轮，
// 并在过程里留一条「上下文注入 · source」记录（source 是那行显示的来源标签）。
//
// 任何调用方都走这里——对话框、排队消息、机器人互发、插件（host.context.insert）
// 以及后续新增的入口；这样聊天里统一显示成上下文注入行，Detail 也能展开回看。
//
// 会话必须有正在生成的回合；没有时返回错误，由调用方决定退回排队还是提示用户。
// 必须在 UI 线程调用（插件侧先经 Host.onUI，机器人侧经 App.OnUI）。
func (a *App) InsertContext(sessionID int, text, source string) error {
	s := a.SessionByID(sessionID)
	if s == nil {
		return fmt.Errorf("对话不存在")
	}
	source = Clip(strings.ReplaceAll(strings.TrimSpace(source), "\n", " "), 40)
	if source == "" {
		source = "外部上下文"
	}
	return a.injectContext(s, text, source)
}

// InsertContextForTurn 把 text 注入 sessionID 的 turn 这一轮:
// 目标消息必须仍在生成、且是会话里最新一条 assistant 消息
// (其后已有新轮次则本轮注入一律拒绝,不串到下一轮)。key 是
// 幂等键:同一 key 重试不重复注入(歧义失败防双份)。引擎必须
// 实现 BotTurnContextEngine 按 turn+key 在 agent 侧核对去重;
// 不实现时明示拒绝,不退回无 turn 标识的 session 级注入
// (核对与落盘之间本轮可能已结束、下一轮已开始,会串轮)。
// 过程行挂到 turn 消息本身,不挂最新 streaming 消息。
func (a *App) InsertContextForTurn(sessionID, turn int, text, source, key string) error {
	s := a.SessionByID(sessionID)
	if s == nil {
		return fmt.Errorf("对话不存在")
	}
	var target *Message
	latestAssistant := 0
	for _, m := range s.Messages {
		if m == nil {
			continue
		}
		if m.Role == RoleAssistant {
			latestAssistant = m.ID
		}
		if m.ID == turn {
			target = m
		}
	}
	if target == nil || !target.Streaming || latestAssistant != turn {
		return fmt.Errorf("目标轮次已结束，不注入到其它轮次")
	}
	source = Clip(strings.ReplaceAll(strings.TrimSpace(source), "\n", " "), 40)
	if source == "" {
		source = "外部上下文"
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("上下文不能为空")
	}
	eng, ok := a.Engine.(BotTurnContextEngine)
	if !ok {
		return fmt.Errorf("当前 agent 不支持带轮次插入上下文（无 turn 标识会串轮，已拒绝）")
	}
	if err := eng.InjectContextForTurn(sessionID, turn, text, key); err != nil {
		return err
	}
	target.Parts = append(target.Parts, Part{Kind: PartContext, Text: source, Detail: text})
	s.Updated = a.now()
	a.persist()
	return nil
}

// NoteAgentContext 记录一条 agent 侧注入策略上报的上下文(control.Update kind=context/injected)。
//
// 与 InsertContext 的区别:正文已经在 agent 的那次请求里,宿主不再 session/inject,
// 只把「上下文注入 · 来源」行补到这一轮的过程里。同一轮同一来源重复上报时只保留
// 最新一条(多步工具循环每步都会报一次,叠起来会把过程撑满)。
func (a *App) NoteAgentContext(botID, turn int, in InjectedContext) {
	source := Clip(strings.ReplaceAll(strings.TrimSpace(in.Source), "\n", " "), 40)
	if source == "" {
		return
	}
	text := strings.TrimSpace(in.Text)
	if len([]rune(text)) > MaxInjectedContextRunes {
		text = string([]rune(text)[:MaxInjectedContextRunes]) + "\n(已截断)"
	}
	a.apply(func() {
		m, _ := a.botTurn(botID, turn)
		if m == nil || !m.Streaming {
			return
		}
		for i := range m.Parts {
			if m.Parts[i].Kind == PartContext && m.Parts[i].Text == source {
				// 同一来源:就地更新正文,不新增行(时间每步只该有一行)。
				m.Parts[i].Detail = text
				return
			}
		}
		// 默认收起:和工具/思考行一致,过程行只占一行,点开才看注入的内容。
		m.Parts = append(m.Parts, Part{Kind: PartContext, Text: source, Detail: text})
	})
}

// MaxInjectedContextRunes 是留存的上报正文兜底上限。
//
// 与 agent 侧 update_map.maxContextReportRunes 同一口径、同一理由:
// 这是防护(挡住失控的整文件灌入),不是产品截断。正常长度的注入正文
// 必须完整可回看——限高靠 UI 的 Scroll,不靠丢数据。
const MaxInjectedContextRunes = 128 << 10

// NoteReview 记录 agent 侧会话回顾的判定结果(control.Update kind=retrospect/result)。
//
// 它与 NoteAgentContext 的差别是时机:回顾在回合**结束之后**才回来,消息已经不是
// Streaming,不能走「更新过程行」的路径;这里挂到这一轮的助手消息上,随聊天记录落盘。
// 同一轮重复上报时以后到的为准(重试/补发)。
func (a *App) NoteReview(botID, turn int, in ReviewInfo) {
	action := strings.TrimSpace(in.Action)
	if action == "" {
		return
	}
	in.Action = action
	in.Reason = Clip(strings.ReplaceAll(strings.TrimSpace(in.Reason), "\n", " "), 300)
	a.apply(func() {
		m, _ := a.botTurn(botID, turn)
		if m == nil {
			return
		}
		cp := in
		m.Review = &cp
		// 回顾是这一轮的最后一次写:回合结束时的保存里还没有它,
		// 这里补一次,重开聊天记录仍然能看到「回顾」这一行。
		a.persist()
	})
}

// deliverContext 把一段「当前回合正在等的」外部信息送进会话。
//
// 顺序:能注入就注入,否则忙则排队、闲则开新一轮。
//
// 为什么不能先看 s.Running():Running 只认「最后一条消息是 streaming 的
// assistant」,而回合常常处在「刚唤醒、等模型第一步」(最后一条还是 user)
// 或「工具执行中」——那时回合是活的、可以注入,单看消息形态却会判成 false,
// 于是消息进了待发送区,用户还得手动点「插入」,而模型这一轮**永远等不到**
// 它要的结果。
//
// 只用于「信息」:机器人完成通知、团队任务结果、跨机器人消息。
// 定时任务与用户输入不走这里——那是**新一轮的输入**,注入进当前回合会把
// 两件事混成一件。
func (a *App) deliverContext(s *Session, text, source string) bool {
	if s == nil || strings.TrimSpace(text) == "" {
		return false
	}
	if err := a.InsertContext(s.ID, text, source); err == nil {
		return true
	}
	if s.Running() || (s.TaskID == 0 && a.sharedTaskRunningFor(s.BotID)) {
		// shared 任务与成员自身会话互斥:自身会话没在跑也不能开新一轮,先排队。
		s.enqueue(text, 0)
		s.Updated = a.now()
		a.persist()
		return true
	}
	a.sendText(s, text, nil)
	return true
}

// InjectContextText 把用户输入的一段上下文插入当前运行中的回合。
func (a *App) InjectContextText(text string) error {
	s := a.Current()
	if s == nil {
		return fmt.Errorf("当前没有对话")
	}
	label := Clip(strings.ReplaceAll(strings.TrimSpace(text), "\n", " "), 24)
	return a.InsertContext(s.ID, text, label)
}

func (a *App) injectContext(s *Session, text, label string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("上下文不能为空")
	}
	engine, ok := a.Engine.(BotContextEngine)
	if !ok {
		return fmt.Errorf("当前 agent 不支持插入上下文")
	}
	// 判据交给引擎:`Session.Running()` 只认「最后一条消息是 streaming 的
	// assistant」,而回合刚发出去(最后一条还是 user)、或工具执行中都仍可注入——
	// 那正是「并进下一次组装」的语义。用消息形态当闸门会让这些时刻的回复
	// 被误判成「本轮已结束」,转而开新一轮或排进待发送(用户要手动点「插入」)。
	//
	// 注入目标:优先落到正在生成的那条 assistant(过程行挂在它上面);
	// assistant 还没建出来时落到最近一条消息,界面照样能看到「上下文注入 · 来源」。
	if err := engine.InjectContext(s.ID, text); err != nil {
		return err
	}
	var target *Message
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i].Role == RoleAssistant && s.Messages[i].Streaming {
			target = s.Messages[i]
			break
		}
	}
	if target == nil && len(s.Messages) > 0 {
		target = s.Messages[len(s.Messages)-1]
	}
	if target == nil {
		// 引擎接受了注入但没有可挂的消息:不该发生(空会话引擎会拒绝),
		// 但真出现时宁可少一行展示,也不要把注入算失败——正文已经进去了。
		s.Updated = a.now()
		a.persist()
		return nil
	}
	// Detail 留住插入的正文，界面才能展开回看，而不只是看到一个「来自谁」的标签。
	// 默认收起:与工具/思考行一致,过程区只多一行,想看内容再点开。
	target.Parts = append(target.Parts, Part{Kind: PartContext, Text: label, Detail: text})
	s.Updated = a.now()
	a.persist()
	return nil
}

// InjectQueued 把一条排队消息插入当前正在生成的回合，而不是等本轮结束。
// 它通过 RPC session/inject 追加用户上下文，agent 在下一步组上下文时读取。
func (a *App) InjectQueued(index int) error {
	s := a.Current()
	if s == nil || index < 0 || index >= len(s.Queue) {
		return fmt.Errorf("排队消息不存在")
	}
	if err := a.InsertContext(s.ID, s.Queue[index], "排队消息"); err != nil {
		return err
	}
	// 改道成功:气泡保留,去向从「排队中」更新为已注入
	// 当前轮,锚点跟到当前轮;系统排队无记录空操作。
	_, _, sentID := s.dequeueAt(index)
	a.updateUserSentRouteAck(s, sentID, userSentAnchor(s), "已注入当前轮")
	a.persist()
	return nil
}

// DropQueued 移除队列里的一条(按索引),用于输入框上方的
// 待发送列表;用户撤回排队消息时「排队中」气泡一并删。
func (a *App) DropQueued(s *Session, index int) bool {
	if s == nil || index < 0 || index >= len(s.Queue) {
		return false
	}
	_, _, sentID := s.dequeueAt(index)
	a.removeUserSentAs(s, sentID, "dead", "withdrawn:用户撤回排队消息")
	a.persist()
	return true
}

// sendText 是真正落一条用户消息并交给机器人的路径;Send 与队列排空都走这里。
func (a *App) sendText(s *Session, text string, images []ImageAttachment) error {
	return a.sendTextWith(s, text, images, turnStartOptions{Source: TurnSourceDesktop})
}

// sendTextWith 是 sendText 的显式参数版:续跑恢复经它传
// Source/RecoverFrom,其余口径(preamble 注册表、契约、收尾)
// 与桌面发送完全一致,见 turn_lifecycle.go。
func (a *App) sendTextWith(s *Session, text string, images []ImageAttachment, opts turnStartOptions) error {
	title, preview := text, text
	if title == "" {
		title = "图片消息"
		preview = "[图片]"
	}
	if len(s.Messages) == 0 {
		s.Title = Clip(title, 48)
	}
	s.Messages = append(s.Messages, &Message{
		ID: a.id(), Role: RoleUser, Text: text, Images: images, At: a.now(),
	})
	if preview == "" {
		preview = "[图片]"
	}
	s.Preview = Clip(preview, 88)
	s.Updated = a.now()
	s.Unread = 0
	return a.sendToBot(s, text, images, opts)
}

// drainQueue 在当前一轮结束后按顺序发出队列里的下一条;只在没有在途回答时前进。
func (a *App) drainQueue(s *Session, engine BotEngine) {
	if s == nil || engine == nil || s.Running() || len(s.Queue) == 0 {
		return
	}
	if s.TaskID == 0 && a.sharedTaskRunningFor(s.BotID) {
		return // shared 任务还没结束,自身会话队列继续等
	}
	// 批3 依赖绑定:只发第一条可发送的(无绑定或绑定子任务
	// 已终态),依赖未完成的继续等,不阻塞其后独立消息。
	index := s.queueSendableIndex()
	if index < 0 {
		return
	}
	text, tag, sentID := s.dequeueAt(index)
	// 排空变真 RoleUser 气泡:删「排队中」记录防双份,信封 ack。
	a.removeUserSentAs(s, sentID, "ack", "已排空发送")
	a.sendText(s, text, nil)
	if tag != 0 {
		// 这条排队消息属于某个「等待唤醒」:它真正开始一轮了,把等待绑定到这一轮。
		turn := lastTurnID(s)
		a.bindWaitTurn(tag, turn)
		// 出队即失败(没有引擎/进程没起来)时,绑定之后补一次唤醒。
		a.wakeIfTurnFinished(s.BotID, s, turn)
	}
}

// AppendExternal 向当前会话追加一条消息（插件/外部服务用，不触发机器人）。
// 返回 false 表示当前没有会话或文本为空。
func (a *App) AppendExternal(text string, role Role) bool {
	s := a.Current()
	if s == nil {
		return false
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	a.apply(func() {
		s.Messages = append(s.Messages, &Message{ID: a.id(), Role: role, Text: text, At: a.now()})
		if len(s.Messages) == 1 {
			s.Title = Clip(text, 48)
		}
		s.Preview = Clip(text, 88)
		s.Updated = a.now()
	})
	return true
}

// Running 报告这条会话是否还有一轮回答在生成（包括工具执行）。
// 侧栏据此在行尾显示 loading 动画，而不是把「刚刚」这类静态时间当作运行态。
func (s *Session) Running() bool {
	if s == nil || len(s.Messages) == 0 {
		return false
	}
	last := s.Messages[len(s.Messages)-1]
	return last.Role == RoleAssistant && last.Streaming
}

// Busy 报告当前会话是否还有一轮回答在生成（包括工具执行）；发送按钮据此显示运行态。
func (a *App) Busy() bool {
	return a.Current().Running()
}

// StopTurn 终止当前会话正在生成的一轮回答；消息保留，并标注已停止。
// StopTurn 停掉当前会话正在生成的一轮。
//
// 停止也算这一轮结束了:推迟到「这一轮结束」的换进程(见 applyPendingRestart)要在这里
// 接着做。消息已经在 stopTurn 里标成结束,进程稍后的收尾回调看到它已结束就直接返回,
// 不会再走到换进程那一步。
func (a *App) StopTurn() bool {
	// 界面停止要释放:收尾后换推迟的进程、派等互斥的 shared 任务
	// (TurnFinalizer 的 Release 参数;删机器人等路径不释放)。
	return a.stopTurnWith(a.Current(), true, true)
}

// elapsedSince 返回从这一轮开始到现在的耗时;旧数据没有 At 时返回 0,
// 界面据此决定过程行里是否显示「用时 …」。
func (a *App) elapsedSince(at time.Time) time.Duration {
	if at.IsZero() {
		return 0
	}
	d := a.now().Sub(at)
	if d < 0 {
		return 0
	}
	return d
}

// stopTurn 收尾一条会话上正在生成的一轮回答；没有正在生成的一轮时返回 false。
//
// 删除会话/机器人前也走这条路径:先让 agent 停手、把消息标成已停止,撤销回来的
// 会话才不会永远停在「生成中」。它只改给定会话,与当前选中哪条无关。
// 不释放(不换进程/不派 shared 任务):调用方决定后续。
func (a *App) stopTurn(s *Session) bool { return a.stopTurnWith(s, true, false) }

// stopTurnWith 是 stopTurn 的内部实现；cancelEngine 为 false 表示调用方已经从
// 另一条路径（如取消团队任务）通知过引擎，不再重复发送 cancel。
// 收尾清单本身在 TurnFinalizer 单点定义,这里只做 cancel + 传结局。
func (a *App) stopTurnWith(s *Session, cancelEngine, release bool) bool {
	if s == nil || len(s.Messages) == 0 {
		return false
	}
	last := s.Messages[len(s.Messages)-1]
	if last.Role != RoleAssistant || !last.Streaming {
		return false
	}
	if cancelEngine && a.Engine != nil {
		_ = a.Engine.Cancel(s.BotID, last.ID)
	}
	return a.TurnFinalizer(s, last, turnFinalizeOptions{Outcome: TurnStopped, Release: release})
}

// sendToBot 把一轮问题交给机器人进程；回答由 RPC 事件流式写回。
// 启动与发送都走 turn_lifecycle.go 的统一生命周期,路径差异只在
// opts(桌面/重新生成/续跑恢复)。
func (a *App) sendToBot(s *Session, text string, images []ImageAttachment, opts turnStartOptions) error {
	ctx := a.beginTurn(s, text, opts)
	if NormalizeExecMode(ctx.Message.ExecMode) == ExecModeRobot {
		// 快速派发纪律只进模型看到的发送文本,不改用户消息
		// 记录与契约目标(beginTurn 已按原话建契约)。
		ctx.Text = text + "\n\n" + robotDispatchDiscipline
	}
	if err := a.dispatchTurn(ctx, images); err != nil {
		return err
	}
	// 机器人模式主轮超阈值自动转后台(注入派发指令释放会话,
	// 边界见 maybeBackgroundRobotTurn);派出成功才挂定时器。
	a.armRobotTurnBackground(s, ctx.Message)
	return nil
}

// Regenerate 丢掉最后一条回复，按同一个问题再问一次机器人。
// 不新增用户消息是它与桌面发送的唯一差异,其余(preamble 注册表/
// 契约/收尾)同口径。
func (a *App) Regenerate(s *Session) {
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i].Role != RoleUser {
			continue
		}
		prompt := s.Messages[i].Text
		images := s.Messages[i].Images
		// 被截掉的旧轮次落墓碑:对账不把重新生成丢弃的回答复活回来。
		for _, old := range s.Messages[i+1:] {
			if old != nil && old.Role == RoleAssistant {
				a.recordRunTombstone(s.BotID, s.ID, old.ID, "regenerate")
			}
		}
		s.Messages = s.Messages[:i+1]
		a.sendToBot(s, prompt, images, turnStartOptions{Source: TurnSourceRegenerate})
		return
	}
}

// DeleteMessage 移除一条消息。
func (a *App) DeleteMessage(s *Session, id int) {
	for i, m := range s.Messages {
		if m.ID != id {
			continue
		}
		if m.Role == RoleAssistant {
			a.recordRunTombstone(s.BotID, s.ID, m.ID, "message")
		}
		s.Messages = append(s.Messages[:i], s.Messages[i+1:]...)
		a.persist()
		return
	}
}

// Rename 给一条对话换名字。
func (a *App) Rename(id int, title string) {
	title = strings.TrimSpace(title)
	if title == "" {
		return
	}
	for _, s := range a.Sessions {
		if s.ID == id {
			s.Title = Clip(title, 60)
			a.persist()
			return
		}
	}
}

// SetEngine 接上管理机器人进程的实现；nil 时机器人只停留在状态里。
func (a *App) SetEngine(e BotEngine) { a.Engine = e }

// BotByID 返回一个机器人。
func (a *App) BotByID(id int) *Bot {
	for _, b := range a.Bots {
		if b.ID == id {
			return b
		}
	}
	return nil
}

// BotIDsInWorkspace 返回与 b 共享同一个进程实例的全部机器人:同目录且同环境。
// 进程实例的键见 InstanceKey——环境不同(比如每个机器人自己的 key)就不共享。
func (a *App) BotIDsInWorkspace(b *Bot) []int {
	key := InstanceKey(b)
	out := make([]int, 0, len(a.Bots))
	for _, other := range a.Bots {
		if InstanceKey(other) == key {
			out = append(out, other.ID)
		}
	}
	return out
}

// InstanceKey 是进程实例的键:规范化工作目录 + 模型 + 思考等级 + 权限档位 + 环境变量指纹。
//
// ada_chat 默认「一个工作目录一个进程」;但每个机器人可以带自己的环境变量
// (API key、endpoint、ADA_SECRET_*)、模型、思考等级与权限档位,它们必须进到子进程的环境里。
// 这些进程级配置不同时强行共享进程会让后加入的机器人用上前一个的 key/模型/权限/思考等级,
// 所以把它们并进键:同目录且同模型同思考等级同权限同环境 → 共享;否则各起一个进程。
func InstanceKey(b *Bot) string {
	if b == nil {
		return ""
	}
	base := workspaceKey(b.Workspace)
	if b.TaskWorkspace != "" {
		base = workspaceKey(b.TaskWorkspace)
	}
	taskPart := ""
	if b.TaskID != 0 {
		// 任务进程按 bot+task 分开:同一基准工作区上多个成员/多个 leader 的
		// shared 任务、以及成员自己的常驻进程都不能共用一个实例,否则
		// ADA_BOT_* 身份与权限会被另一个任务覆盖,cwd 也对不上任务属性。
		taskPart = "|bot:" + strconv.Itoa(b.ID) + "|task:" + strconv.Itoa(b.TaskID)
	}
	model := strings.TrimSpace(b.Model)
	thinking := strings.TrimSpace(b.Thinking)
	perm := EffectivePermission(b.Permission)
	if len(b.Env) == 0 && model == "" && thinking == "" && perm == PermissionWorkspace &&
		strings.TrimSpace(b.PlannerModel) == "" && strings.TrimSpace(b.ExecutorModel) == "" {
		return base + taskPart
	}
	names := make([]string, 0, len(b.Env))
	for name := range b.Env {
		names = append(names, name)
	}
	sort.Strings(names)
	var sb strings.Builder
	sb.WriteString("model=")
	sb.WriteString(model)
	sb.WriteString("\x00")
	sb.WriteString("planner=")
	sb.WriteString(strings.TrimSpace(b.PlannerModel))
	sb.WriteString("\x00")
	sb.WriteString("executor=")
	sb.WriteString(strings.TrimSpace(b.ExecutorModel))
	sb.WriteString("\x00")
	sb.WriteString("thinking=")
	sb.WriteString(thinking)
	sb.WriteString("\x00")
	sb.WriteString("perm=")
	sb.WriteString(perm)
	sb.WriteString("\x00")
	for _, name := range names {
		sb.WriteString(name)
		sb.WriteString("=")
		sb.WriteString(b.Env[name])
		sb.WriteString("\x00")
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return base + taskPart + "|env:" + hex.EncodeToString(sum[:8])
}

// envNameRe 限制环境变量名:与 shell 的变量名一致。
var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// normalizeBotEnv 清洗环境变量:非法名与空值一律丢弃(空值等于没设)。
func normalizeBotEnv(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for name, value := range env {
		name = strings.TrimSpace(name)
		if !envNameRe.MatchString(name) {
			continue
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func workspaceKey(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

// AddBot 记下对话框里填好的机器人，放到侧栏列表的前面，并启动它的进程。
// 工作目录必须是已存在的目录：它是机器人进程的工作目录。
func (a *App) AddBot(b Bot) (*Bot, error) {
	bot, err := a.newBot(b)
	if err != nil {
		return nil, err
	}
	a.StartBot(bot.ID)
	a.persist()
	return bot, nil
}

// newBot 校验并插入机器人记录：只改内存，不启动进程、不落盘。
// 需要「先写好成员身份再启动」的调用方（CreateOrchMember）用它，
// 否则进程会先用非团队的身份起来一次，随即又被成员加入的副作用停掉。
func (a *App) newBot(b Bot) (*Bot, error) {
	b.Name = Clip(strings.TrimSpace(b.Name), 40)
	if b.Name == "" {
		b.Name = "新机器人"
	}
	b.Description = strings.TrimSpace(b.Description)
	b.Instruction = strings.TrimSpace(b.Instruction)
	b.Model = strings.TrimSpace(b.Model)
	b.PlannerModel = strings.TrimSpace(b.PlannerModel)
	b.ExecutorModel = strings.TrimSpace(b.ExecutorModel)
	b.Thinking = strings.TrimSpace(b.Thinking)
	b.Template = strings.TrimSpace(b.Template)
	b.Permission = EffectivePermission(b.Permission)
	if !ValidExecMode(b.DefaultExecMode) {
		return nil, fmt.Errorf("对话模式不合法: %q", b.DefaultExecMode)
	}
	b.DefaultExecMode = NormalizeExecMode(b.DefaultExecMode)
	for _, f := range []struct{ name, model string }{
		{"模型", b.Model}, {"规划/审查模型", b.PlannerModel}, {"执行模型", b.ExecutorModel},
	} {
		if err := a.validateBotModel(f.name, f.model); err != nil {
			return nil, err
		}
	}
	var tpl *BotTemplate
	if b.Template != "" {
		tpl = a.BotTemplateByKey(b.Template)
		if tpl == nil {
			return nil, fmt.Errorf("机器人模板 %q 不存在", b.Template)
		}
	}
	ws := strings.TrimSpace(b.Workspace)
	if ws == "" {
		return nil, fmt.Errorf("请选择机器人进程的工作目录")
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		return nil, fmt.Errorf("工作目录非法: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("工作目录不存在或不是文件夹: %s", abs)
	}
	b.Workspace = abs
	b.Env = normalizeBotEnv(b.Env)
	b.State = BotStopped
	b.Err = ""
	b.ID = a.id()
	// 家目录先建好:技能/记忆/清单的目录必须在插件第一次写之前存在。
	// fs 的绝对路径写入按**目录**白名单放行,目录不存在时会退回虚拟根解析并报错;
	// 这里建一次,memory/task/schedule 三个插件就不必各自处理「第一次写」。
	if dir := a.BotDataDir(b.ID); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建机器人家目录失败: %w", err)
		}
	}
	if err := a.installTemplateSkills(b.ID, tpl); err != nil {
		return nil, err
	}
	// 灵魂文件与家目录一起出生:显式给的 > 角色模板带的 > 默认模板。
	if err := a.ensureBotSoul(&b, tpl); err != nil {
		return nil, err
	}
	b.Soul = "" // 已落进 SOUL.md,记录里不留副本
	a.Workspace = abs
	a.Bots = append([]*Bot{&b}, a.Bots...)
	if a.Bus != nil {
		a.Bus.AddInbox(b.ID)
	}
	return a.Bots[0], nil
}

// UpdateBot 修改机器人的资料。工作目录、模型、思考等级、权限或环境变量改变时，
// 运行中的实例会停掉并按新的进程级配置重启；其余字段立即生效，系统提示词要等
// 该机器人的进程下一次启动才会重新装配。
func (a *App) UpdateBot(id int, patch Bot) (*Bot, error) {
	bot := a.BotByID(id)
	if bot == nil {
		return nil, fmt.Errorf("机器人不存在")
	}
	name := Clip(strings.TrimSpace(patch.Name), 40)
	if name == "" {
		name = "新机器人"
	}
	description := strings.TrimSpace(patch.Description)
	instruction := strings.TrimSpace(patch.Instruction)
	model := strings.TrimSpace(patch.Model)
	thinking := strings.TrimSpace(patch.Thinking)
	permission := EffectivePermission(patch.Permission)
	ws := strings.TrimSpace(patch.Workspace)
	if ws == "" {
		return nil, fmt.Errorf("请选择机器人进程的工作目录")
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		return nil, fmt.Errorf("工作目录非法: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("工作目录不存在或不是文件夹: %s", abs)
	}

	// 环境变量也是进程级配置:环境或工作目录变了,运行中的实例要重建才能生效。
	oldKey := InstanceKey(bot)
	candidate := *bot
	candidate.Workspace = abs
	candidate.Model = model
	candidate.PlannerModel = strings.TrimSpace(patch.PlannerModel)
	candidate.ExecutorModel = strings.TrimSpace(patch.ExecutorModel)
	// 模型名校验只管改动的值:换过供应商后旧模型不在清单里,
	// 编辑其它字段不该被卡死(选择器仍列出旧值供改选);新改的
	// 值不在清单里保存时明示报错,不静默落一个派单必挂的配置。
	for _, f := range []struct{ name, old, next string }{
		{"模型", bot.Model, model},
		{"规划/审查模型", bot.PlannerModel, candidate.PlannerModel},
		{"执行模型", bot.ExecutorModel, candidate.ExecutorModel},
	} {
		if f.next != strings.TrimSpace(f.old) {
			if err := a.validateBotModel(f.name, f.next); err != nil {
				return nil, err
			}
		}
	}
	if !ValidExecMode(patch.DefaultExecMode) {
		return nil, fmt.Errorf("对话模式不合法: %q", patch.DefaultExecMode)
	}
	candidate.Thinking = thinking
	candidate.Permission = permission
	candidate.Env = normalizeBotEnv(patch.Env)
	newKey := InstanceKey(&candidate)
	running := bot.State == BotRunning || bot.State == BotStarting
	if running && newKey != oldKey {
		a.StopBot(id)
	}
	bot.Name = name
	bot.Description = description
	bot.Instruction = instruction
	bot.Model = model
	bot.PlannerModel = strings.TrimSpace(patch.PlannerModel)
	bot.ExecutorModel = strings.TrimSpace(patch.ExecutorModel)
	if patch.TurnTokenBudget >= 0 {
		bot.TurnTokenBudget = patch.TurnTokenBudget
	}
	bot.Thinking = thinking
	bot.Permission = permission
	bot.Workspace = abs
	bot.Env = normalizeBotEnv(patch.Env)
	bot.DefaultExecMode = NormalizeExecMode(patch.DefaultExecMode)
	if strings.TrimSpace(patch.Icon) != "" {
		bot.Icon = patch.Icon
		bot.Color = patch.Color
	}
	a.Workspace = abs
	if running && newKey != oldKey {
		a.StartBot(id)
	}
	a.persist()
	return bot, nil
}

// restartWhenIdle 让机器人在进程级配置变了之后换一个进程:空闲就立刻重启,
// 还有轮次在跑就等它结束(见 applyPendingRestart)。本来就没在跑的机器人不动——
// 不替用户做「启动」的决定。
//
// 以前这里是直接停进程。发起变更的如果是机器人自己(例如 bot_task_create),它正停在
// 这一轮的工具调用里,进程一停这一轮就断了,工具返回的「下一步」也送不到模型;
// 其它成员被停掉之后则一直停在「已停止」,要等用户再点一下才起来。
func (a *App) restartWhenIdle(botID int) {
	if a.restartBatch > 0 {
		// 正在攒:只记下是谁,等 BatchRestarts 收尾时一起做。
		if a.restartBatched == nil {
			a.restartBatched = map[int]bool{}
		}
		a.restartBatched[botID] = true
		return
	}
	b := a.BotByID(botID)
	if b == nil {
		return
	}
	if b.State != BotRunning && b.State != BotStarting {
		return
	}
	if a.botHasLiveTurn(botID) {
		b.restartPending = true
		return
	}
	a.StopBot(botID)
	a.StartBot(botID)
}

// BatchRestarts 把 fn 期间登记的换进程压到它返回之后，每个机器人只做一次。
//
// 协作页一次保存可能连着改编排路径、基准工作区、加人、移人，每一步都会让成员换
// 进程。逐个触发的话，空闲的成员进程会被起了停、停了起好几轮。fn 中途出错返回也
// 照样收尾：出错之前已经改掉的那部分仍然需要换进程。
func (a *App) BatchRestarts(fn func()) {
	a.restartBatch++
	defer func() {
		a.restartBatch--
		if a.restartBatch > 0 {
			return
		}
		deferred := a.restartBatched
		a.restartBatched = nil
		for _, b := range a.Bots {
			if b != nil && deferred[b.ID] {
				a.restartWhenIdle(b.ID)
			}
		}
	}()
	fn()
}

// botHasLiveTurn 报告机器人是否还有一轮没跑完(包括工具执行中)。
// copy 任务跑在自己的任务进程里,不拖住常驻进程;shared 任务就在常驻进程里,要算。
func (a *App) botHasLiveTurn(botID int) bool {
	for _, s := range a.Sessions {
		if s == nil || s.BotID != botID || !s.Running() {
			continue
		}
		if s.TaskID == 0 {
			return true
		}
		if task := a.BotTaskByID(s.TaskID); task == nil || task.CopyPath == "" {
			return true
		}
	}
	return false
}

// botRestartPending 报告机器人是否正等着换进程。
func (a *App) botRestartPending(botID int) bool {
	b := a.BotByID(botID)
	return b != nil && b.restartPending
}

// applyPendingRestart 执行推迟到轮次结束的重启,然后派它名下攒下的任务。
//
// 它必须排在 finishBotTask 之后:任务结束会停任务实例,先把它们停干净,再按机器人
// 停常驻实例。也必须排在 drainQueue 之前:排队的那条消息要在新进程里发出。
// 期间接到的新任务由 startBotTask 挡着不起,换完进程在这里一起派。
func (a *App) applyPendingRestart(botID int) {
	if !a.botRestartPending(botID) {
		return
	}
	// 这个机器人在别的会话上还有一轮没跑完:现在换进程会把那一轮也打断,继续等。
	if a.botHasLiveTurn(botID) {
		return
	}
	a.BotByID(botID).restartPending = false
	a.StopBot(botID)
	a.StartBot(botID)
	a.dispatchBotTasks(botID)
}

// dispatchBotTasks 派某个机器人名下排队着的任务(copy 与 shared 都按成员派:
// shared 的同成员串行/自身会话互斥在 sharedBotTaskCanStart 里判定)。
func (a *App) dispatchBotTasks(botID int) {
	a.dispatchNextBotTask(botID)
}

// StartBot 启动机器人的进程实例；已经在运行时是空操作。
func (a *App) StartBot(id int) {
	bot := a.BotByID(id)
	if bot == nil {
		return
	}
	if bot.State == BotRunning || bot.State == BotStarting {
		return
	}
	bot.State = BotStarting
	bot.Err = ""
	bot.PID = 0
	bot.Caps = nil
	// 手动启动是「再试一次」:清掉保活重试的展示状态;Supervisor 也会清零预算。
	bot.Retries, bot.NextRetry, bot.LastExit = 0, time.Time{}, ""
	if a.Engine == nil {
		bot.State = BotStopped
		return
	}
	if err := a.Engine.Start(bot); err != nil {
		bot.State = BotError
		bot.Err = err.Error()
	}
}

// StopBot 停掉机器人的进程实例。它也是「不要再自动拉起」的表达:
// Supervisor 会把该机器人从保活成员里摘掉。
func (a *App) StopBot(id int) {
	bot := a.BotByID(id)
	if bot == nil {
		return
	}
	if a.Engine != nil {
		_ = a.Engine.Stop(id)
	}
	bot.State = BotStopped
	bot.Err = ""
	bot.PID = 0
	bot.Caps = nil
	bot.Retries, bot.NextRetry, bot.LastExit = 0, time.Time{}, ""
}

// SetBotState 由引擎在进程/RPC 状态变化时调用；它总是回到 UI 线程再改状态。
func (a *App) SetBotState(id int, state BotState, pid int, errText string) {
	a.apply(func() {
		bot := a.BotByID(id)
		if bot == nil {
			return
		}
		changed := bot.State != state || bot.PID != pid || bot.Err != errText
		bot.State = state
		bot.PID = pid
		bot.Err = errText
		// 进程一旦不在运行，能力清单就作废：不能拿上一次的统计冒充当前状态。
		if state != BotRunning {
			bot.Caps = nil
		}
		if changed {
			a.publishBotState(bot, state, pid, errText)
		}
	})
}

// SetBotRetry 记录保活的瞬时状态：连续失败次数、下次自动重启与最近退出原因。
// retries 为 -1 表示自动重启已暂停（熔断），等用户手动启动才恢复。
func (a *App) SetBotRetry(id, retries int, nextAt time.Time, lastExit string) {
	a.apply(func() {
		bot := a.BotByID(id)
		if bot == nil {
			return
		}
		changed := bot.Retries != retries || !bot.NextRetry.Equal(nextAt) || bot.LastExit != lastExit
		bot.Retries = retries
		bot.NextRetry = nextAt
		bot.LastExit = lastExit
		if changed {
			a.publishBotRetry(bot, retries, nextAt, lastExit)
		}
	})
}

// SetBotCaps 记录 agent 在 RPC initialize 里报告的能力清单（工具与插件）。
//
// 只在进程处于运行态时接受:停止/出错之后到达的握手结果属于过期数据,
// 写进去会让面板把旧统计当成当前状态。
func (a *App) SetBotCaps(id int, caps *Capabilities) {
	a.apply(func() {
		bot := a.BotByID(id)
		if bot == nil || bot.State != BotRunning {
			return
		}
		bot.Caps = caps
	})
}

// SetBotInfo 用 bot.info 的结果修正运行时报告的工作目录。
//
// 模型不再由 agent 回写:Bot.Model 是用户选择的持久设置,不能被运行时覆盖。
func (a *App) SetBotInfo(id int, workspace string) {
	a.apply(func() {
		bot := a.BotByID(id)
		if bot == nil {
			return
		}
		if workspace != "" {
			bot.Workspace = workspace
		}
	})
}

// EffectiveModel 是机器人实际会用的模型:自己选的优先,否则跟随当前供应商。
func (a *App) EffectiveModel(b *Bot) string {
	if b != nil {
		if model := strings.TrimSpace(b.Model); model != "" {
			return model
		}
	}
	return strings.TrimSpace(a.Prefs.Model)
}

// ModelThinking 返回机器人当前模型在供应商设置里配的思考等级；空表示模型没配置。
//
// 它是「跟随模型」的落点:机器人没显式选思考等级时,用这个值。
func (a *App) ModelThinking(b *Bot) string {
	model := a.EffectiveModel(b)
	if model == "" {
		return ""
	}
	if prov, ok := a.Prefs.ActiveProviderSpec(); ok {
		for _, m := range prov.Models {
			if strings.TrimSpace(m.ID) == model {
				return strings.TrimSpace(m.Thinking)
			}
		}
	}
	return ""
}

// EffectiveThinking 是机器人实际生效的思考等级:机器人自己的选择优先,
// 否则跟随模型配置;两者都没有时为空(不发送 reasoning_effort)。
func (a *App) EffectiveThinking(b *Bot) string {
	if b != nil {
		if v := strings.TrimSpace(b.Thinking); v != "" {
			return v
		}
	}
	return a.ModelThinking(b)
}

// ThinkingChoices 返回机器人可选的思考等级标签(按设置顺序,去重)。
//
// 候选来自「供应商」页维护的标签集合;一个都没有时退回默认三档,
// 保证旧状态文件里的机器人对话框也有可选项。
func (a *App) ThinkingChoices() []string {
	tags := a.Prefs.ThinkingTags
	if len(tags) == 0 {
		tags = []string{"low", "medium", "high"}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" || seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
	}
	return out
}

// ModelChoices 返回当前供应商可选的模型 ID(按配置顺序,去重)。
//
// 机器人对话框用它生成「模型」下拉;供应商没有模型列表时退回全局模型。
func (a *App) ModelChoices() []string {
	seen := map[string]bool{}
	out := make([]string, 0, 4)
	if prov, ok := a.Prefs.ActiveProviderSpec(); ok {
		for _, m := range prov.Models {
			id := strings.TrimSpace(m.ID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		if id := strings.TrimSpace(a.Prefs.Model); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// NewBotSession 给机器人开一条新对话并切过去。
//
// 每条对话在 agent 侧对应独立的 session（RPC session/new），
// 所以新对话不会带着上一轮对话的模型上下文。
func (a *App) NewBotSession(botID int) (*Session, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return nil, fmt.Errorf("机器人不存在")
	}
	s := &Session{
		ID: a.id(), Title: "新对话", BotID: botID, Updated: a.now(),
		Preview: "新会话",
	}
	a.assignNewSessionKind(s)
	if s.Kind == SessionKindSide {
		s.Title = "旁聊"
		s.Preview = "旁聊 · 不影响主会话"
	}
	a.Sessions = append([]*Session{s}, a.Sessions...)
	a.ActiveID = s.ID
	a.persist()
	a.notifySessionCreated(s)
	return s, nil
}

// NewGatewaySession 给 RPC 客户端聚合出口新建一条桌面可见的会话记录，但不
// 改变桌面当前选中的 ActiveID。移动端连上客户端后要能在机器人下列出并继续
// 对话，所以会话必须落在 App.Sessions 里，而不能只存在于子 agent 的内存表中。
func (a *App) NewGatewaySession(botID int, title string) (*Session, error) {
	return a.NewGatewaySessionMode(botID, title, "")
}

// NewGatewaySessionMode 是移动端选模式建会话的定性入口（批 F）：
// mode 为 robot/agent 时创建即定死（与桌面新建同口径，之后固定、
// 改模式新建会话）；空表示不选，按机器人默认/会话类型定性（旧
// 移动端行为不变）；非法值明示报错，不静默落成默认模式。
func (a *App) NewGatewaySessionMode(botID int, title, mode string) (*Session, error) {
	if !ValidExecMode(mode) {
		return nil, fmt.Errorf("对话模式不合法: %q（可选 robot 机器人模式 / agent AGENT 模式，创建时定性后固定）", mode)
	}
	if a.BotByID(botID) == nil {
		return nil, fmt.Errorf("机器人不存在")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "新对话"
	}
	s := &Session{
		ID: a.id(), Title: Clip(title, 48), BotID: botID, Updated: a.now(), Preview: "新会话",
		ExecMode: NormalizeExecMode(mode),
	}
	a.assignNewSessionKind(s)
	a.Sessions = append([]*Session{s}, a.Sessions...)
	a.persist()
	return s, nil
}

// BeginGatewayTurn 在移动端从聚合客户端发出 prompt 时，先往桌面 App.Session 里
// 放好 user 消息与流式中的 assistant 占位（和桌面输入框发送的 Message 投影保持
// 同一形状），返回本轮 turn id 供子 agent 的 update 回填。不调用桌面 Engine，
// 真正发送仍由网关的子 agent 完成；这样桌面界面会即时看到并持续更新移动端的
// 问题与回答，而不是只看到会话标题变化。
func (a *App) BeginGatewayTurn(sessionID int, text string) int {
	s := a.SessionByID(sessionID)
	if s == nil {
		return 0
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	if len(s.Messages) == 0 {
		s.Title = Clip(text, 48)
	}
	s.Preview = Clip(text, 88)
	s.Updated = a.now()
	s.Unread = 0
	// 用户消息先落、assistant 占位后建,与桌面发送同一形状
	// (重构前网关先建占位再拼消息,id 顺序与桌面相反,属分叉)。
	s.Messages = append(s.Messages, &Message{ID: a.id(), Role: RoleUser, Text: text, At: a.now()})
	// 统一生命周期启动:契约/先回复/preamble 注册表/run/start/
	// turn-start 与桌面同一口径;差异只剩显式参数——History 不动
	// (网关子 agent 按落盘历史恢复会话,不取 PendingHistory),
	// 且不 dispatchTurn,发送由网关完成、收尾走 TurnFinalizer。
	ctx := a.beginTurn(s, text, turnStartOptions{Source: TurnSourceGateway, History: historyKeep})
	a.persist()
	return ctx.Message.ID
}

// OpenBotChat 打开这个机器人最近的一条对话；没有就新建一条，并确保它的进程在运行。
func (a *App) OpenBotChat(id int) bool {
	bot := a.BotByID(id)
	if bot == nil {
		return false
	}
	a.StartBot(id)
	a.persist()
	// 点机器人进主会话(主线),不掉进旁聊或只读任务会话。
	if s := a.MainSession(id); s != nil && !s.Archived {
		a.ActiveID = s.ID
		a.persist()
		return true
	}
	s := &Session{
		ID: a.id(), Title: bot.Name, BotID: id, Kind: SessionKindMain, ExecMode: mainExecMode(bot), Updated: a.now(),
		Preview: "工作目录 " + bot.Workspace,
	}
	if old := a.MainSession(id); old != nil {
		// 主会话被归档是用户明确收起主线:新建主会话,旧的降旁聊保留归档。
		old.Kind = SessionKindSide
	}
	a.Sessions = append([]*Session{s}, a.Sessions...)
	a.ActiveID = s.ID
	a.persist()
	return true
}

// collapseReasoning 收起一段已经结束的思考:思考块只在流入时展开,
// 之后出现文字/工具、或这一轮结束,都把它折回标题行,用户需要再点开。
func collapseReasoning(m *Message) {
	for i := range m.Parts {
		if m.Parts[i].Kind == PartReasoning {
			m.Parts[i].Open = false
		}
	}
}

// collapseTools 收起这一轮的工具卡片。一轮结束后只留报告(正文),
// 过程(思考、命令、参数/结果)折成一行,用户再点开还能看到细节。
func collapseTools(m *Message) {
	for _, call := range m.Tools {
		call.Open = false
	}
}

// BotDelta 追加机器人流式回答的一段文本。
func (a *App) BotDelta(botID, turn int, chunk string) {
	a.apply(func() {
		for _, s := range a.Sessions {
			if s.BotID != botID {
				continue
			}
			for _, m := range s.Messages {
				if m.ID == turn && m.Streaming {
					// 有增量就说明重发的这一轮跑起来了,重试状态到此为止。
					m.clearRetry()
					a.confirmPendingContinue(turn)
					m.Text += chunk
					captureRobotAck(m)
					// 工具调用会把一段文本截断：后续增量要开一个新的文本块，
					// 这样界面按真实顺序显示“文字 → 工具 → 文字”。
					if n := len(m.Parts); n == 0 || m.Parts[n-1].Kind != PartText {
						collapseReasoning(m)
						m.Parts = append(m.Parts, Part{Kind: PartText, Text: chunk})
					} else {
						m.Parts[n-1].Text += chunk
					}
					s.Preview = Clip(m.Text, 88)
					s.Updated = a.now()
					return
				}
			}
		}
	})
}

// BotReasoning 追加模型的一段思考内容；它和正文分开保存，界面显示成可折叠的“思考过程”。
func (a *App) BotReasoning(botID, turn int, chunk string) {
	a.apply(func() {
		for _, s := range a.Sessions {
			if s.BotID != botID {
				continue
			}
			for _, m := range s.Messages {
				if m.ID != turn || !m.Streaming {
					continue
				}
				m.clearRetry()
				a.confirmPendingContinue(turn)
				// 思考耗时按相邻 chunk 间隔累加(批 S):新思考段的
				// 首个 chunk 只打点不累加,免得把工具执行时间算进
				// 思考;间隔异常大(>2 分钟,多半是断流/等待)不计。
				now := a.now()
				if n := len(m.Parts); n == 0 || m.Parts[n-1].Kind != PartReasoning {
					collapseReasoning(m)
					m.Parts = append(m.Parts, Part{Kind: PartReasoning, Text: chunk, Open: true})
				} else {
					m.Parts[n-1].Text += chunk
					if !m.lastReasoningAt.IsZero() {
						if d := now.Sub(m.lastReasoningAt); d > 0 && d <= 2*time.Minute {
							m.ReasoningElapsed += d
						}
					}
				}
				m.lastReasoningAt = now
				s.Updated = now
				return
			}
		}
	})
}

// BotTool 更新一轮回答里某次工具调用的状态；running 先建卡片，结果到达后再补内容。
func (a *App) BotTool(botID, turn int, ev ToolEvent) {
	// 图片在进 UI 线程前落盘:同一张图按内容哈希去重,重复事件/回放不会多占空间。
	images := a.storeToolImages(ev.Images)
	a.apply(func() {
		m, s := a.botTurn(botID, turn)
		if m == nil || ev.ID == "" {
			return
		}
		// 用户已经停止这一轮时，迟到的工具事件不应再改界面。
		if !m.Streaming {
			return
		}
		// 工具事件是「agent 正在干活」最直接的证据:重试状态到此清掉。
		m.clearRetry()
		a.confirmPendingContinue(turn)
		var call *ToolCall
		for _, c := range m.Tools {
			if c.ID == ev.ID {
				call = c
				break
			}
		}
		collapseReasoning(m)
		if call == nil {
			// 工具卡片默认折叠:标题行始终显示状态与耗时,参数和结果等用户点开再看。
			call = &ToolCall{ID: ev.ID}
			m.Tools = append(m.Tools, call)
			m.Parts = append(m.Parts, Part{Kind: PartTool, ToolID: ev.ID})
		} else if !hasToolPart(m.Parts, ev.ID) {
			// 只有结果事件、没有 running 事件：卡片仍要出现在它到达的位置。
			m.Parts = append(m.Parts, Part{Kind: PartTool, ToolID: ev.ID})
		}
		if ev.Name != "" {
			call.Name = ev.Name
		}
		if len(ev.Tags) > 0 {
			call.Tags = append([]string(nil), ev.Tags...)
		}
		if ev.ReadOnly != nil {
			ro := *ev.ReadOnly
			call.ReadOnly = &ro
		}
		if ev.Source != "" {
			call.Source = ev.Source
		}
		if ev.Args != "" {
			call.Args = ev.Args
		}
		if ev.Details != "" {
			call.Details = ev.Details
		}
		switch ev.Status {
		case "running":
			call.State = ToolRunning
		case "", "ok":
			call.State = ToolDone
		default:
			call.State = ToolFailed
		}
		// 异步派发(批3):工具结果 ok 只表示派发成功,details
		// async+running 表示子代理后台运行中——卡片保持运行态
		// 并标 LiveSubagent,父轮结束后进度/完成回送继续落卡。
		if strings.EqualFold(call.Name, "subagent") {
			// 失败事件不进此分支:details 残留 async+running
			// 不能把派发失败盖回运行态(失败要走不下场注入)。
			if d, ok := subagentDetailsOf(call); ok && d.Subagent.Async &&
				!d.Subagent.Final && d.Subagent.Status == "running" &&
				call.State != ToolFailed {
				call.State = ToolRunning
				call.LiveSubagent = true
				// 派发登记即注入释放指令:主轮先回复已派发
				// 就结束本轮,计划异步回送不挂主轮。
				a.noteAsyncDispatchRelease(s, m, call)
			}
		}
		if ev.Text != "" {
			call.Result = ev.Text
		}
		if ev.Duration > 0 {
			call.Took = ev.Duration
		}
		if len(images) > 0 {
			// 工具读回的图片(如 image_read)挂在调用上,界面直接展示缩略图。
			call.Images = images
			if call.Result == "" {
				call.Result = fmt.Sprintf("返回 %d 张图片", len(images))
			}
		}
		if call.State == ToolDone && call.Result == "" {
			call.Result = "(无输出)"
		}
		// Run 日志：工具开始/完成（含写入幂等键）+ 每步 checkpoint。
		a.recordRunTool(s, m, call)
		// 子任务终态进收件箱（批 C）；普通工具不进。主会话空闲时
		// 立即收敛汇报，忙碌时攒着合并。
		a.recordSubagentInbox(s, m, call)
		// 派发失败不下场:机器人主轮 subagent 工具失败时
		// 注入重试/换档案/明示失败指令,不让主轮自己补位。
		if strings.EqualFold(call.Name, "subagent") && call.State == ToolFailed {
			a.noteSubagentDispatchFailure(s, m, call)
		}
		// 后台验证启动释放主轮(阻塞审计):机器人主轮不
		// 在主轮等长验证,注入释放指令先汇报后补报。
		if strings.EqualFold(call.Name, "background_run") {
			a.noteBackgroundValidationRelease(s, m, call)
		}
		// 后台验证完成回写(批5):wait/status 拿到终态记收件箱
		// 补报,不让验证结果只躺在工具卡里;key 去重防重复记。
		if (strings.EqualFold(call.Name, "background_wait") ||
			strings.EqualFold(call.Name, "background_status")) &&
			call.State == ToolDone && !strings.Contains(call.Result, "仍在运行") {
			if jobID := backgroundJobIDRe.FindString(call.Args + " " + call.Result); jobID != "" {
				kind := InboxDone
				if strings.Contains(call.Result, "exit=") &&
					!strings.Contains(call.Result, "exit=0") {
					kind = InboxFailed
				}
				a.recordInbox(InboxEntry{
					Key:   fmt.Sprintf("bg-validation:%d:%s", s.ID, jobID),
					Kind:  kind,
					BotID: botID, SessionID: s.ID, Turn: turn, ToolID: call.ID,
					Title:  "后台任务 " + jobID + " 已完成,验证结果待回写 plan/契约",
					Detail: Clip(call.Result, 300),
				})
			}
		}
		a.FlushInbox()
		// 步数软闸:机器人主轮自己跑太多步还没派发/释放,
		// 注入转派发提醒(不硬停,见 maybeBackgroundRobotTurn)。
		a.maybeBackgroundRobotTurnBySteps(s, m)
		// 接管清理:主轮派发后又自己跑写工具,取消同轮子代理。
		a.maybeCancelTakenOverSubagents(s, m, call)
	})
}

func hasToolPart(parts []Part, id string) bool {
	for _, p := range parts {
		if p.Kind == PartTool && p.ToolID == id {
			return true
		}
	}
	return false
}

// BotApproval 收到一次审批请求；同一 id 只入队一次。
func (a *App) BotApproval(botID, turn int, ap Approval) {
	ap.BotID, ap.Turn = botID, turn
	a.approvalMu.Lock()
	if a.approvalOwner == nil {
		a.approvalOwner = map[string]Approval{}
	}
	if _, ok := a.approvalOwner[ap.ID]; ok {
		a.approvalMu.Unlock()
		return
	}
	a.approvalOwner[ap.ID] = ap
	a.approvalMu.Unlock()

	a.apply(func() {
		// 审批请求说明 agent 已经在执行需要授权的工具,重试状态到此清掉。
		if m, _ := a.botTurn(botID, turn); m != nil {
			m.clearRetry()
		}
		for _, x := range a.Approvals {
			if x.ID == ap.ID {
				return
			}
		}
		a.Approvals = append(a.Approvals, ap)
		a.recordRunDecision(botID, turn, "等待审批："+strings.TrimSpace(ap.Op+" "+ap.Target))
		a.recordDecisionInbox(botID, turn, "decision:approval:"+ap.ID,
			"需拍板：等待审批", strings.TrimSpace(ap.Op+" "+ap.Target))
		a.FlushInbox()
	})
}

// DecideApproval 回答一次审批请求；allow=false 即拒绝。
//
// runtime 等不到答复会按超时拒绝，所以找不到 id 时只当作已经结束，不报错。
func (a *App) DecideApproval(id string, allow bool, reason string) error {
	a.approvalMu.Lock()
	ap, ok := a.approvalOwner[id]
	delete(a.approvalOwner, id)
	a.approvalMu.Unlock()
	if !ok {
		return nil
	}
	a.resolveInboxKey("decision:approval:" + id)
	verdict := "审批拒绝"
	if allow {
		verdict = "审批通过"
	}
	a.mailboxDecisionAnswer(ap.BotID, ap.Turn, "decision:approval:"+id, verdict)
	a.recordRunDecision(ap.BotID, ap.Turn, verdict+"："+strings.TrimSpace(ap.Op+" "+ap.Target))
	a.apply(func() {
		for i := range a.Approvals {
			if a.Approvals[i].ID == id {
				a.Approvals = append(a.Approvals[:i], a.Approvals[i+1:]...)
				return
			}
		}
	})
	if a.Engine == nil {
		return fmt.Errorf("机器人进程还没有接上")
	}
	return a.Engine.Approve(ap.BotID, id, allow, reason)
}

// removeApprovals 丢掉属于某一轮的审批；回合结束/失败/停止后用户不必再回答。
// 它只改内存里的队列与 id 映射，调用方决定是否在 UI 线程执行。
func (a *App) removeApprovals(botID, turn int) {
	a.approvalMu.Lock()
	for id, ap := range a.approvalOwner {
		if ap.BotID == botID && ap.Turn == turn {
			delete(a.approvalOwner, id)
		}
	}
	a.approvalMu.Unlock()

	kept := a.Approvals[:0]
	for _, ap := range a.Approvals {
		if ap.BotID == botID && ap.Turn == turn {
			a.resolveInboxKey("decision:approval:" + ap.ID)
			continue
		}
		kept = append(kept, ap)
	}
	a.Approvals = kept
}

// BotTurnDone 结束一轮机器人回答；已经流式写入的文本保持原样，只在没有增量时用最终结果补齐。
// 收尾清单在 TurnFinalizer 单点定义,这里只传结局。
func (a *App) BotTurnDone(botID, turn int, final string) {
	a.apply(func() {
		if m, s := a.botTurn(botID, turn); m != nil {
			a.TurnFinalizer(s, m, turnFinalizeOptions{Outcome: TurnDone, Final: final})
		}
	})
}

// BotTurnRetrying 标记这一轮正在自动重试。它不算失败:不结束流式消息,
// 也不唤醒等这一轮结果的其它机器人;界面据此显示「正在重试」。
func (a *App) BotTurnRetrying(botID, turn, attempt, max int, reason string) {
	a.apply(func() {
		m, _ := a.botTurn(botID, turn)
		if m == nil || !m.Streaming {
			return
		}
		m.Retry = &RetryState{Attempt: attempt, Max: max, Reason: strings.TrimSpace(reason)}
		m.Streaming = true
	})
}

// BotTurnFailed 结束一轮机器人回答，并显示失败原因。
// 收尾清单在 TurnFinalizer 单点定义,这里只传结局。
func (a *App) BotTurnFailed(botID, turn int, reason string) {
	a.apply(func() {
		if m, s := a.botTurn(botID, turn); m != nil {
			a.TurnFinalizer(s, m, turnFinalizeOptions{Outcome: TurnFailed, Reason: reason})
		}
	})
}

// failureLabel 区分传输故障、保护性熔断与普通执行失败。RPC 错误即使被多层包装也带稳定码，
// 不能把所有带部分输出的失败都写成「连接中断」，否则用户会把主动止损误判成断线。
func failureLabel(reason string) string {
	upper := strings.ToUpper(reason)
	if strings.Contains(reason, "保护机制触发") || strings.Contains(upper, "ELIMIT:") {
		return "本轮已中止"
	}
	if strings.Contains(upper, "EUNAVAILABLE:") || strings.Contains(upper, "ETIMEDOUT") ||
		strings.Contains(strings.ToLower(reason), "connection reset") || strings.Contains(reason, "超时") || strings.Contains(reason, "连接中断") {
		return "连接中断"
	}
	return "执行未完成"
}

func (a *App) botTurn(botID, turn int) (*Message, *Session) {
	for _, s := range a.Sessions {
		if s.BotID != botID {
			continue
		}
		for _, m := range s.Messages {
			if m.ID == turn {
				return m, s
			}
		}
	}
	return nil, nil
}

// ContextWindowFor 按模型 id 在供应商配置里找上下文上限,供 UI 显示上下文占比。
// 设置是用户在 A哒 里维护的模型参数,优先于 agent 上报值:agent 拿不到模型
// 元数据时会回落到保守默认值(8192),不能让它把 1M 上下文的模型显示成 8k。
func (a *App) ContextWindowFor(model string) int {
	model = strings.TrimSpace(model)
	for _, p := range a.Prefs.Providers {
		for _, m := range p.Models {
			if model == "" || m.ID == model {
				if m.ContextWindow > 0 {
					return m.ContextWindow
				}
			}
		}
	}
	return 0
}

// SummaryThresholdFor 返回机器人在用的模型配置的自动摘要阈值（上下文占比 %）。
// 0 表示模型没有显式配置，由运行时使用默认 80%；宿主只负责把显式设置交给 agent。
func (a *App) SummaryThresholdFor(model string) int {
	model = strings.TrimSpace(model)
	if prov, ok := a.Prefs.ActiveProviderSpec(); ok {
		for _, m := range prov.Models {
			if (model == "" || strings.TrimSpace(m.ID) == model) && m.SummaryThreshold > 0 {
				return m.SummaryThreshold
			}
		}
	}
	for _, p := range a.Prefs.Providers {
		for _, m := range p.Models {
			if (model == "" || strings.TrimSpace(m.ID) == model) && m.SummaryThreshold > 0 {
				return m.SummaryThreshold
			}
		}
	}
	return 0
}

// Clip 把文字裁到控件合适的长度：单行，末尾省略号。
func Clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// RelativeTime 是列表行和消息旁显示的短时间。
func RelativeTime(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "分钟"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "小时"
	case d < 7*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + "天"
	}
	return strconv.Itoa(int(t.Month())) + "月" + strconv.Itoa(t.Day()) + "日"
}
