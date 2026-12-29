// Package control 是五层架构中的控制层契约。
//
// 它只描述「对 agent 会话的控制操作」,不包含线协议、分帧、stdio 或传输细节。
// 为了让 Go 实现与 TS 插件实现共用同一份契约,控制层的 kernel 服务值是
// Invoker(JSON 方法调用),而不是只能由 Go 实现的强类型接口:
//
//   - Go 实现:实现 Invoker,直接提供 "control" 服务;
//   - TS 实现:插件 ctx.provide("control", { invoke(method, params) {...} }),
//     bridge 会把它包装成 Invoker 后再注册,插件系统本身不变。
//
// 协议适配层(provider/control-rpc)只依赖 Invoker,不关心底层是 Go 还是 TS;
// 宿主侧 typed 客户端在 provider/control-rpc/client(桌面/移动共用)。
package control

import (
	"context"
	"encoding/json"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// ServiceName 是控制层在 kernel 中注册的服务名。
const ServiceName = "control"

// 控制方法名。Go 与 TS 实现必须实现同一组方法。
const (
	// MethodHello 是握手:交换版本、扩展与能力,取代 旧协议的 initialize(不建立会话)。
	MethodHello = "hello"
	// MethodClientBotsList 是聚合客户端网关的方法:列出这个出口下可用的机器人。
	MethodClientBotsList = "client.bots.list"

	MethodSessionCreate     = "session.create"
	MethodSessionLoad       = "session.load"
	MethodSessionList       = "session.list"
	MethodSessionPrompt     = "session.prompt"
	MethodSessionInject     = "session.inject"
	MethodSessionHistory    = "session.history"
	MethodSessionCancel     = "session.cancel"
	MethodSessionPermission = "session.permission"
	MethodSessionClose      = "session.close"
	// MethodSubagentSteer 给运行中/排队子代理发消息(批3):
	// 按句柄(handleId,派发工具调用 id)或子会话 id 寻址,
	// 回送达状态 delivered/queued;已结束明示拒绝,不假成功。
	MethodSubagentSteer = "subagent.steer"
	// MethodSubagentStop 单独停止一条运行中子代理(批3),
	// 不连带父轮;回是否真找到并取消。
	MethodSubagentStop = "subagent.stop"
	// MethodSubagentList 列活跃子代理注册表(批3),宿主
	// 面板/头部与卡片投影对账;进程重启后为空。
	MethodSubagentList = "subagent.list"
	// MethodPluginHealth 是插件健康快照:宿主问 agent 进程里每个插件的
	// 运行状态(内核 Inspect 的线形状)。它不是会话操作,不带 sessionId;
	// 聚合网关靠 PluginHealthRequest.BotID 路由到某个机器人的子 agent,
	// 直连 agent 时 BotID 忽略。实现方是协议适配层(control-rpc 拦截,
	// 数据源由宿主入口注入 Inspect),控制层实现(agent-control/TS)
	// 不需要认识它——它们没有装配快照。
	MethodPluginHealth = "plugin.health"
)

// EventUpdate 是控制层流式更新事件;TS 实现通过 ctx.emit 发送,
// Go 实现通过 kernel 事件发送,协议适配器订阅后以 {"v":1,"ev":"update"} 原样转发。
const EventUpdate = "control/update"

// 控制层流式更新的 kind(Update.Kind);data 都是 {"text":...}。
const (
	// UpdateAssistantDelta 是 assistant 文本增量。
	UpdateAssistantDelta = "assistant/delta"
	// UpdateAssistantReasoning 是推理/思考增量,与正文分开,便于客户端折叠显示。
	UpdateAssistantReasoning = "assistant/reasoning"
	// UpdateToolProgress 是工具执行中的进度(rawOutput 由工具定义);协议层
	// 零映射转发,宿主把它落成状态仍是 in_progress 的工具卡片进度。
	UpdateToolProgress = "tool/progress"
	// UpdateUsage 是一轮进行中的用量快照:Data 是 control.TurnUsage 的 JSON。
	// 协议层零映射转发,宿主在生成过程中就能刷新用量行。
	UpdateUsage = "usage"
	// UpdateContext 是「agent 侧已把这段上下文并入请求」的上报:
	// Data 是 {"source": 来源标签, "text": 注入正文}。协议层以
	// {"v":1,"ev":"update"} 原样转发,宿主只记录展示,不再二次 session/inject
	// (正文已在请求里)。当前由 memory-helper、
	// background-helper、tool-helper、retrospect 等注入策略使用。
	UpdateContext = "context/injected"
	// UpdateReview 是一轮结束后的「会话回顾」结果上报:Data 是
	// {"action":"remember"|"skip","written":N,"reason":"…","kinds":["反思"]}。
	// 宿主把它落成该轮助手消息下的一行,让「回顾决定不记」也看得见——
	// 只写日志的话,用户会以为功能没生效。
	UpdateReview = "retrospect/result"
	// UpdateCompacted 是 agent 侧自动压缩完成的上报:Data 是
	// {"upTo":N}(新的 compact/summary 边界)。宿主收到后清该会话
	// 记忆注入哈希,下一轮重注入常驻记忆三块——早期记忆块已被
	// 折叠消失,内容未变也不能跳过重注入。
	UpdateCompacted = "compaction/done"
	// UpdateSessionCreated 是聚合客户端网关的会话目录变更通知:桌面端新建
	// 会话时经 control/update 推给已连接的移动端,Data 是 SessionInfo 的 JSON
	// (id 为聚合会话键)。移动端据此把新会话插入目录,不必手动刷新;
	// 它不是会话事件,不进历史、不回放。
	UpdateSessionCreated = "session/created"
)

// Invoker 是控制层的语言中立服务值。
//
// params/result 都是 JSON;禁止在这里出现具体协议的帧或 stdio 对象。
type Invoker interface {
	Invoke(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error)
}

// SessionInfo 是会话的只读元数据。
type SessionInfo struct {
	ID        string    `json:"id"`
	Title     string    `json:"title,omitempty"`
	Cwd       string    `json:"cwd,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
	// BotID 仅聚合客户端网关填写:这条会话属于客户端下的哪个机器人(本机单 agent 为空)。
	BotID int `json:"botId,omitempty"`
	// Kind/ExecMode 仅聚合网关填写:main 主会话/side 旁聊,robot 机器人/agent AGENT(旧 detail/quiet 兼容)
	// 执行模式;移动端据此分组标识,旧客户端忽略未知字段。
	Kind     string `json:"kind,omitempty"`
	ExecMode string `json:"execMode,omitempty"`
}

// HelloRequest 是宿主发起的握手请求。
type HelloRequest struct {
	ClientName string `json:"clientName,omitempty"`
	// Token 是网络监听（ada rpc -listen）配置的访问令牌。本机 stdio 不需要；
	// 非空时宿主入口只接受 Token 匹配的 hello，其它方法在认证前一律拒绝。
	Token      string          `json:"token,omitempty"`
	Extensions []string        `json:"extensions,omitempty"`
	Features   map[string]bool `json:"features,omitempty"`
}

// CapTool 是 hello 里附带的可视化明细(名称、说明、输入 schema 等)。
// Tools 名称列表仍保留给旧宿主/模型清单使用；新宿主优先读取明细。
type CapTool struct {
	Name      string         `json:"name"`
	Summary   string         `json:"summary,omitempty"`
	ReadOnly  bool           `json:"readOnly,omitempty"`
	TimeoutMs int64          `json:"timeoutMs,omitempty"`
	Source    string         `json:"source,omitempty"`
	Tags      []string       `json:"tags,omitempty"`
	Input     map[string]any `json:"input,omitempty"`
}

// CapPlugin 是 hello 里附带的已装配插件明细。ID 与 Plugins 名称列表一致;
// 其余字段来自插件清单，缺失时界面只展示已知的 id。
type CapPlugin struct {
	ID          string   `json:"id"`
	Name        string   `json:"name,omitempty"`
	Version     string   `json:"version,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Description string   `json:"description,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	Trust       string   `json:"trust,omitempty"`
	Caps        []string `json:"caps,omitempty"`
	Provide     []string `json:"provide,omitempty"`
	Requires    []string `json:"requires,omitempty"`
	Optional    []string `json:"optional,omitempty"`
	// Tools 是这个插件注册的工具名（registry 的 source 与插件 id 相同）。
	Tools []string `json:"tools,omitempty"`
	// Skills 是插件清单声明的自带技能。
	Skills []CapPluginSkill `json:"skills,omitempty"`
	// Readme 是插件目录 README.md 的正文；没有该文件时为空。
	Readme string `json:"readme,omitempty"`
	// Degradation 是清单 degradation 自声明的透传(下沉批0):
	// 插件缺失时宿主据此明示失去什么;旧 agent 不报,宿主按
	// 内置种子登记兜底三件已知 policy,行为与旧版等价。
	Degradation *CapPluginDegradation `json:"degradation,omitempty"`
}

// CapPluginDegradation 是 degradation 声明的线形状(与清单
// ada_plugin.Degradation 同字段,宿主只认线形状不 import 清单包)。
type CapPluginDegradation struct {
	Group string `json:"group"`
	Name  string `json:"name,omitempty"`
	Loss  string `json:"loss"`
	Order int    `json:"order,omitempty"`
}

// CapPluginSkill 是插件自带技能的展示说明（不暴露宿主文件路径）。
type CapPluginSkill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ServerCaps 是 agent 在 hello 里报告的能力;空列表表示「未枚举」,不是「不支持」。
type ServerCaps struct {
	Tools         []string    `json:"tools,omitempty"`
	Plugins       []string    `json:"plugins,omitempty"`
	ToolDetails   []CapTool   `json:"toolDetails,omitempty"`
	PluginDetails []CapPlugin `json:"pluginDetails,omitempty"`
}

// HelloReply 是 hello 的结果。
type HelloReply struct {
	Server  string `json:"server"`
	Version string `json:"version,omitempty"`
	// Commit 是 agent 运行时(ada.exe)的构建提交短哈希,编译时注入;
	// 旧运行时不报(空)。桌面拿它与自身提交核对:不一致说明机器人
	// 还在跑旧运行时,Go 内置插件的修复不会生效,必须明示不能静默。
	Commit     string     `json:"commit,omitempty"`
	Caps       ServerCaps `json:"caps,omitempty"`
	Extensions []string   `json:"extensions,omitempty"`
}

// ClientBotInfo 是聚合客户端网关 `client.bots.list` 返回的一个机器人。
//
// 它只包含选择会话所需的元数据；会话、权限与模型设置仍由机器人自己的
// mapping 路由到对应的 agent。
type ClientBotInfo struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Model       string `json:"model,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
}

// CreateRequest 创建一个新会话。
type CreateRequest struct {
	Title string         `json:"title,omitempty"`
	Cwd   string         `json:"cwd,omitempty"`
	Meta  map[string]any `json:"meta,omitempty"`
	// ExecMode/Kind 是宿主声明的模式感知只读投影(批 1):对话模式
	// robot/agent、会话类型 main/side/task,落会话 Meta 供
	// ada:session.current() 只读;缺省=未声明,不伪造。旧 agent
	// 忽略未知字段,旧宿主不带时投影为空。
	ExecMode string `json:"execMode,omitempty"`
	Kind     string `json:"kind,omitempty"`
	// TurnTokenBudget 是单轮 token 预算投影(下沉批B):正数落
	// 会话 Meta 供 policy/turn-budget 分档软反馈,0/缺省=不限
	// (或由 env ADA_BOT_TURN_TOKEN_BUDGET 给进程级默认)。
	// 旧 agent 忽略未知字段,旧宿主不带时为 0 不伪造。
	TurnTokenBudget int `json:"turnTokenBudget,omitempty"`
}

// BriefInfo 是任务契约的只读投影(批 1):形状与限长口径与
// seam/session、ada_chat app 的同名投影一致,改一处须同步。
// AGENT 模式/无契约时宿主不带 Brief(缺省),不伪造空契约。
type BriefInfo struct {
	Goal         string      `json:"goal"`
	Kind         string      `json:"kind,omitempty"`
	Deliverables []BriefItem `json:"deliverables,omitempty"`
	Acceptance   []BriefItem `json:"acceptance,omitempty"`
	Boundaries   []string    `json:"boundaries,omitempty"`
	Decisions    []string    `json:"decisions,omitempty"`
	// Amendments 是契约修订留痕(批 G),形状同 seam/session。
	Amendments []BriefAmendment `json:"amendments,omitempty"`
}

// BriefAmendment 是一条契约修订记录(批 G,append-only),形状与
// seam/session、ada_chat app 一致,改一处须同步。
type BriefAmendment struct {
	ID         string `json:"id,omitempty"`
	Section    string `json:"section"`
	Text       string `json:"text"`
	Supersedes string `json:"supersedes,omitempty"`
	Reason     string `json:"reason"`
	RunID      int    `json:"runId,omitempty"`
	Rejected   string `json:"rejected,omitempty"`
}

// BriefItem 是契约投影里可核对的一条:ID 稳定(D1…/A1…)。
// Kind 是结构化类别(change/validation/conclusion/disclosure/
// custom,批 4),宿主汇报核对认它不认文案;旧宿主不带时为空。
type BriefItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Kind string `json:"kind,omitempty"`
	// SupersededBy 非空表示已被修订取代(批 G),核对以新条目为准。
	SupersededBy string `json:"supersededBy,omitempty"`
}

// PromptImage 是随一次用户输入发送的图片(Data 为 base64,不含 data: 前缀)。
//
// 它与 Text 并列而不是把 base64 塞进文本:agent 侧才能把它交给模型的
// image 内容块,而不是让模型把一串 base64 当文字读。
type PromptImage struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

// PromptLeading 是本轮开始前要写进会话的一段开场上下文。
type PromptLeading struct {
	// Text 是开场上下文正文;空或全空白项会被跳过。
	Text string `json:"text"`
	// Source 是审计用的来源标签(工具/插件/产品名);落进事件的 Source 前缀。
	Source string `json:"source,omitempty"`
}

// PromptRequest 是一次用户输入。
type PromptRequest struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
	// Images 是图片输入;为空表示纯文字。带图时 Text 可以为空。
	Images []PromptImage `json:"images,omitempty"`
	// Leading 是问题之前要写入会话的开场上下文,按数组顺序各写一条 user 事件。
	//
	// 它与 Text 是两条独立的 user 消息(先 Leading、后问题),所以模型看到的是
	// [历史][user(上下文)][user(问题)]。它是**会话事实**:进历史、可回放;
	// 每轮都要重算的派生提醒仍应走 llm/request 注入,不要走这里。
	Leading []PromptLeading `json:"leading,omitempty"`
	// ExecMode/Kind/Brief 是本轮模式感知只读投影(批 1):控制层逐轮
	// 刷新会话 Meta,ada:session.current() 在工具调用里读到本轮
	// 模式与契约;旧会话恢复后首轮起齐全。三字段全缺省=本轮未声明
	// 投影,保留会话已有值;声明了任一字段即整份投影以本轮为准
	// (Brief 缺省表示本轮无契约,清掉上一轮契约不串轮)。
	ExecMode string     `json:"execMode,omitempty"`
	Kind     string     `json:"kind,omitempty"`
	Brief    *BriefInfo `json:"brief,omitempty"`
	// TurnTokenBudget 是本轮单轮 token 预算投影(下沉批B):指针
	// 区分未声明(nil,保留会话已有 Meta 值)与显式不限(指向
	// 0,清掉旧预算不串轮);正数逐轮刷新 Meta。负数明示拒绝。
	TurnTokenBudget *int `json:"turnTokenBudget,omitempty"`
	// TurnID 是宿主侧本轮标识（赵云复核残余批3）：agent 侧记
	// 为当前轮身份，带 TurnID 的 session.inject 必须与它相等
	// 才落盘——注入核对与落盘之间本轮结束、下一轮开始时，
	// 迟到注入被拒不串轮。空表示旧宿主未声明，inject 不核对。
	TurnID string `json:"turnId,omitempty"`
}

// TurnUsage 是一轮的模型用量,协议适配器据此算出缓存命中率与上下文占比。
//
// 它是控制层自己的类型(不引用 seam/llm),因为控制层是语言中立的契约:
// TS 实现只要按字段名填这几个数,不需要认识 Go 的 llm.Usage。
type TurnUsage struct {
	// InputTokens/OutputTokens 是本轮所有模型调用累加的 token。
	InputTokens  int `json:"inputTokens,omitempty"`
	OutputTokens int `json:"outputTokens,omitempty"`
	// ReasoningTokens 是本轮输出里思考占的 token(⊆ OutputTokens,批 S);
	// 0 表示供应商没单独报,界面不显示思考占比而不是显示 0%。
	ReasoningTokens int `json:"reasoningTokens,omitempty"`
	// CacheRead 是命中的 prompt 缓存 token(⊆ InputTokens);0 表示供应商没报缓存。
	CacheRead int `json:"cacheRead,omitempty"`
	// LastInputTokens/LastCacheRead 是最近一次模型调用的单次用量；用来在明细里
	// 区分“本轮累计命中”和“最近一次调用命中”。旧实现不报时为零值。
	LastInputTokens int `json:"lastInputTokens,omitempty"`
	LastCacheRead   int `json:"lastCacheRead,omitempty"`
	// ContextUsed 取最后一次请求的 prompt+completion,代表下一轮大致占用的上下文。
	ContextUsed int `json:"contextUsed,omitempty"`
	// ContextWindow 是模型上下文上限;0 表示未知。
	ContextWindow int    `json:"contextWindow,omitempty"`
	Model         string `json:"model,omitempty"`
}

// TurnResult 是一轮 prompt 的最终结果。流式片段通过 EventUpdate 发送。
type TurnResult struct {
	ID         string     `json:"id,omitempty"`
	StopReason string     `json:"stopReason,omitempty"`
	Text       string     `json:"text,omitempty"`
	Usage      *TurnUsage `json:"usage,omitempty"`
}

// PluginHealthRequest 是 plugin.health 的参数。BotID 只给聚合网关路由用:
// 0 表示「当前连接的这个 agent」(直连口径)。
type PluginHealthRequest struct {
	BotID int `json:"botId,omitempty"`
}

// PluginHealth 是一个插件在 agent 进程里的运行健康(同名多实例已聚合)。
//
// State 取内核 fiber 状态词表(pending/loading/active/failed/unloading/
// disposed);聚合时取最差的一个(failed > pending > loading > unloading >
// disposed > active),免得一个失败实例被同名正常实例盖住。Error 是最近
// 一次装配/重载失败的错误文本,成功后仍保留到下一次失败为止(「最近
// 错误」不是「当前错误」);从未失败为空。Reloads 是进程启动以来该插件
// 全部实例的累计重载次数(首次装配不算)。
type PluginHealth struct {
	ID       string   `json:"id"`
	State    string   `json:"state"`
	Error    string   `json:"error,omitempty"`
	Reloads  int      `json:"reloads"`
	Fibers   int      `json:"fibers"`
	Services []string `json:"services,omitempty"`
	Effects  int      `json:"effects"`
}

// PluginHealthReply 是 plugin.health 的结果。Plugins 恒非 nil(空数组
// 表示进程里没有任何插件实例,不是「没查到」),按 ID 升序。
type PluginHealthReply struct {
	Plugins []PluginHealth `json:"plugins"`
}

// CancelReply 是 session.cancel 的结果:cancelled 表示确实中断了一轮在跑的 prompt。
type CancelReply struct {
	Cancelled bool `json:"cancelled"`
}

// LoadRequest 是 session.load 的参数。History=true 时结果里带 Updates(一次往返拿会话 + 历史)。
type LoadRequest struct {
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd,omitempty"`
	History   bool   `json:"history,omitempty"`
}

// LoadReply 是带历史的加载结果:Session 与 Updates 同回,Updates 按 seq 升序。
// Reports 只由聚合网关填写（批 F 汇报投影，见 report_projection.go），
// 直连 agent 不带；旧客户端忽略。
type LoadReply struct {
	Session SessionInfo        `json:"session"`
	Updates []Update           `json:"updates,omitempty"`
	Reports []ReportProjection `json:"reports,omitempty"`
}

// ContextInjected 是 UpdateContext 的载荷:agent 侧注入策略已经把 Text 并入请求,
// 这里只是把它报给宿主展示(宿主不会再 session/inject 一次)。
type ContextInjected struct {
	// Source 是宿主显示「上下文注入 · source」用的来源标签。
	Source string `json:"source"`
	// Text 是注入的正文;宿主截断后展示,避免把整段 system prompt 塞进 UI。
	Text string `json:"text,omitempty"`
}

// Update 是控制层的流式更新;Kind 由控制层定义,协议适配器零映射转发。
type Update struct {
	SessionID string `json:"sessionId"`
	TurnID    string `json:"turnId,omitempty"`
	Kind      string `json:"kind"`
	// Source 是会话事件的来源(session.Event.Source),只由
	// 控制层从会话事件投影时填。宿主消费宿主事件(契约修订
	// plugin:brief/amended、计划 plugin:plan/updated)时必须
	// 验它:只认 Kind 时,外部插件 append/emit 伪造的同名
	// 更新会被误认(赵云复核残余批 1)。TS 经 ctx.emit 发的
	// 普通对象不带可信 Source(CoerceUpdate 不解析该键),
	// 伪造不出 bridge/brief 之类的宿主来源。
	Source string          `json:"source,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
}

// CoerceUpdate 归一 control/update 的载荷:Go 实现发 Update,TS 实现/策略插件经
// ctx.emit 发普通对象(JS 没有 Go 类型)。协议适配层共用这份逻辑,保证同一个 TS
// 控制在事件总线上得到一致的事件。
func CoerceUpdate(v any) (Update, bool) {
	switch u := v.(type) {
	case Update:
		return u, true
	case map[string]any:
		// 不解析 u["source"]:Source 是可信来源标记,只能由
		// 控制层从会话事件投影填;TS 插件自报的 source 一律
		// 丢弃,否则 emit 伪造 plugin:brief/amended 时顺手
		// 写 source:"bridge/brief" 就能冒充宿主修订事件。
		out := Update{
			SessionID: stringOf(u["sessionId"]),
			TurnID:    stringOf(u["turnId"]),
			Kind:      stringOf(u["kind"]),
		}
		if out.Kind == "" {
			return Update{}, false
		}
		// data 可能是已编码的 JSON 字符串,也可能是对象:两种都归一成 RawMessage。
		switch d := u["data"].(type) {
		case nil:
		case string:
			if json.Valid([]byte(d)) {
				out.Data = json.RawMessage(d)
			}
		default:
			if b, err := json.Marshal(d); err == nil {
				out.Data = b
			}
		}
		return out, true
	default:
		return Update{}, false
	}
}

func stringOf(v any) string {
	s, _ := v.(string)
	return s
}

// 权限选项的语义类别;协议适配器据此判断「允许 / 拒绝」,不靠文案猜。
const (
	OptionAllowOnce    = "allow_once"
	OptionAllowAlways  = "allow_always"
	OptionRejectOnce   = "reject_once"
	OptionRejectAlways = "reject_always"
)

// PermissionOption 是权限请求中的一个选项。Kind 取上面的常量;
// 为空时适配器回退到 ID,仍无法判断时按拒绝处理(fail-closed)。
type PermissionOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind,omitempty"`
}

// PermissionRequest 是 agent 向 client 发起的权限请求。
type PermissionRequest struct {
	SessionID  string `json:"sessionId"`
	Tool       string `json:"tool,omitempty"`
	ToolCallID string `json:"toolCallId,omitempty"`
	// Backend 指定审批人;空表示由 approval 取默认审批人。
	// 协议适配层应显式传自己的审批人名(如 control-rpc),避免与宿主审批人混淆。
	Backend string             `json:"backend,omitempty"`
	Title   string             `json:"title"`
	Detail  string             `json:"detail,omitempty"`
	Options []PermissionOption `json:"options,omitempty"`
}

// InjectRequest 把一段用户上下文插入正在运行的会话。
//
// 它不是新一轮 prompt:agent 在下一步组上下文时读取这条 user 事件。
type InjectRequest struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
	// TurnID 是注入目标轮的宿主标识（批3）：非空时必须等于
	// 当前 prompt 的 PromptRequest.TurnID，否则拒绝——防
	// TOCTOU 串到下一轮。空为旧口径，只认有运行中 prompt。
	TurnID string `json:"turnId,omitempty"`
	// IdempotencyKey 是注入幂等键（批3）：同会话同 key 只落
	// 一条，重复请求返回已注入不重复 append——注入结果歧义
	// （已写入但响应丢失）时宿主重试同 key 不产生双份。
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
}

// SubagentSteerRequest 给运行中/排队子代理发一条消息(批3)。
// HandleID 与 ChildSessionID 至少给一个,句柄优先。
type SubagentSteerRequest struct {
	HandleID       string `json:"handleId,omitempty"`
	ChildSessionID string `json:"childSessionId,omitempty"`
	Text           string `json:"text"`
}

// SubagentSteerReply 是 steer 送达状态:delivered 已写入子
// 会话(下一步读到),queued 已排入待子会话建好后写入。
type SubagentSteerReply struct {
	Delivery string `json:"delivery"`
}

// SubagentStopRequest 单独停止一条运行中子代理(批3)。
type SubagentStopRequest struct {
	HandleID       string `json:"handleId,omitempty"`
	ChildSessionID string `json:"childSessionId,omitempty"`
}

// SubagentStopReply 报告是否真找到并取消;最终状态由运行
// 本身收尾上报(stopped),这里只确认取消已发出。
type SubagentStopReply struct {
	Stopped bool `json:"stopped"`
}

// SubagentListRequest 列活跃子代理;ParentSessionID 非空时
// 只列该父会话的。
type SubagentListRequest struct {
	ParentSessionID string `json:"parentSessionId,omitempty"`
}

// SubagentRunInfo 是一条活跃子代理运行的线形状(批3)。
type SubagentRunInfo struct {
	HandleID        string    `json:"handleId"`
	ParentSessionID string    `json:"parentSessionId"`
	ChildSessionID  string    `json:"childSessionId,omitempty"`
	Agent           string    `json:"agent,omitempty"`
	Description     string    `json:"description,omitempty"`
	Async           bool      `json:"async,omitempty"`
	State           string    `json:"state"`
	StartedAt       time.Time `json:"startedAt"`
}

// SubagentListReply 是活跃子代理清单。
type SubagentListReply struct {
	Runs []SubagentRunInfo `json:"runs"`
}

// PermissionDecision 是 client 对权限请求的回答。
type PermissionDecision struct {
	OptionID  string `json:"optionId,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
}

// 错误构造:与其它 seam 一致,带码、可跨边界。
func Invalid(msg string) error {
	return seamerr.New(seamerr.ErrInvalid, "control", msg, false)
}

func Denied(msg string) error {
	return seamerr.New(seamerr.ErrDenied, "control", msg, false)
}

func Unavailable(msg string) error {
	return seamerr.New(seamerr.ErrUnavailable, "control", msg, true)
}

func Unimplemented(msg string) error {
	return seamerr.Unimplemented("control", msg)
}
