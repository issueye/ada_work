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
// 协议适配层(provider/control-rpc)只依赖 Client,不关心底层是 Go 还是 TS。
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
	Server     string     `json:"server"`
	Version    string     `json:"version,omitempty"`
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
}

// TurnUsage 是一轮的模型用量,协议适配器据此算出缓存命中率与上下文占比。
//
// 它是控制层自己的类型(不引用 seam/llm),因为控制层是语言中立的契约:
// TS 实现只要按字段名填这几个数,不需要认识 Go 的 llm.Usage。
type TurnUsage struct {
	// InputTokens/OutputTokens 是本轮所有模型调用累加的 token。
	InputTokens  int `json:"inputTokens,omitempty"`
	OutputTokens int `json:"outputTokens,omitempty"`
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
type LoadReply struct {
	Session SessionInfo `json:"session"`
	Updates []Update    `json:"updates,omitempty"`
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
	SessionID string          `json:"sessionId"`
	TurnID    string          `json:"turnId,omitempty"`
	Kind      string          `json:"kind"`
	Data      json.RawMessage `json:"data,omitempty"`
}

// CoerceUpdate 归一 control/update 的载荷:Go 实现发 Update,TS 实现/策略插件经
// ctx.emit 发普通对象(JS 没有 Go 类型)。协议适配层共用这份逻辑,保证同一个 TS
// 控制在事件总线上得到一致的事件。
func CoerceUpdate(v any) (Update, bool) {
	switch u := v.(type) {
	case Update:
		return u, true
	case map[string]any:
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

// PermissionDecision 是 client 对权限请求的回答。
type PermissionDecision struct {
	OptionID  string `json:"optionId,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
}

// Client 是控制层的类型化门面;协议适配器与 core 插件都通过它调用控制层。
type Client struct {
	inv Invoker
}

// New 包装一个 Invoker;inv 为 nil 时调用返回 EUNIMPLEMENTED。
func New(inv Invoker) *Client { return &Client{inv: inv} }

// Invoker 返回底层接口(诊断用)。
func (c *Client) Invoker() Invoker {
	if c == nil {
		return nil
	}
	return c.inv
}

func (c *Client) invoke(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if c == nil || c.inv == nil {
		return nil, Unimplemented("没有安装控制层实现")
	}
	b, err := json.Marshal(params)
	if err != nil {
		return nil, Invalid("控制层参数编码失败: " + err.Error())
	}
	return c.inv.Invoke(ctx, method, b)
}

// Hello 交换版本、扩展与能力。它不建立会话,可以重复调用。
func (c *Client) Hello(ctx context.Context, req HelloRequest) (HelloReply, error) {
	out, err := c.invoke(ctx, MethodHello, req)
	if err != nil {
		return HelloReply{}, err
	}
	var rep HelloReply
	if err := json.Unmarshal(out, &rep); err != nil {
		return HelloReply{}, Invalid("hello 结果非法: " + err.Error())
	}
	return rep, nil
}

func (c *Client) Create(ctx context.Context, req CreateRequest) (SessionInfo, error) {
	out, err := c.invoke(ctx, MethodSessionCreate, req)
	if err != nil {
		return SessionInfo{}, err
	}
	var info SessionInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return SessionInfo{}, Invalid("session.create 结果非法: " + err.Error())
	}
	return info, nil
}

// Load 按 id 恢复会话。cwd 可选:需要重新绑定工作区时传入,
// 由控制层重新解析;不传则保持会话已有的 meta。
func (c *Client) Load(ctx context.Context, id string, cwd ...string) (SessionInfo, error) {
	params := map[string]string{"sessionId": id}
	if len(cwd) > 0 && cwd[0] != "" {
		params["cwd"] = cwd[0]
	}
	out, err := c.invoke(ctx, MethodSessionLoad, params)
	if err != nil {
		return SessionInfo{}, err
	}
	var info SessionInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return SessionInfo{}, Invalid("session.load 结果非法: " + err.Error())
	}
	return info, nil
}

// LoadWithHistory 是 session.load 的新语义:一次请求同时拿到会话与历史更新。
//
// 与 Load 的差别只是参数里的 history 标记;引入它是为了让「回放」不再依赖
// 一串无主更新(旧协议一次只回会话、历史另发通知时会丢失)。
func (c *Client) LoadWithHistory(ctx context.Context, req LoadRequest) (LoadReply, error) {
	req.History = true
	out, err := c.invoke(ctx, MethodSessionLoad, req)
	if err != nil {
		return LoadReply{}, err
	}
	var rep LoadReply
	if err := json.Unmarshal(out, &rep); err != nil {
		return LoadReply{}, Invalid("session.load 结果非法: " + err.Error())
	}
	return rep, nil
}

func (c *Client) List(ctx context.Context) ([]SessionInfo, error) {
	out, err := c.invoke(ctx, MethodSessionList, map[string]any{})
	if err != nil {
		return nil, err
	}
	var list []SessionInfo
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, Invalid("session.list 结果非法: " + err.Error())
	}
	return list, nil
}

func (c *Client) Prompt(ctx context.Context, req PromptRequest) (TurnResult, error) {
	out, err := c.invoke(ctx, MethodSessionPrompt, req)
	if err != nil {
		return TurnResult{}, err
	}
	var result TurnResult
	if err := json.Unmarshal(out, &result); err != nil {
		return TurnResult{}, Invalid("session.prompt 结果非法: " + err.Error())
	}
	return result, nil
}

// InjectRequest 把一段用户上下文插入正在运行的会话。
//
// 它不是新一轮 prompt:agent 在下一步组上下文时读取这条 user 事件。
type InjectRequest struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
}

// Inject 在会话进行中追加一条用户上下文。
func (c *Client) Inject(ctx context.Context, req InjectRequest) error {
	if _, err := c.invoke(ctx, MethodSessionInject, req); err != nil {
		return err
	}
	return nil
}

// History 返回会话历史更新(按 seq 升序),供 session.load(history=true) 等场景回放。
//
// 返回的是控制层更新而不是具体协议消息;适配器负责再映射。
func (c *Client) History(ctx context.Context, sessionID string) ([]Update, error) {
	out, err := c.invoke(ctx, MethodSessionHistory, map[string]string{"sessionId": sessionID})
	if err != nil {
		return nil, err
	}
	var list []Update
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, Invalid("session.history 结果非法: " + err.Error())
	}
	return list, nil
}

// Cancel 中断会话当前的 prompt,返回是否真的有一轮在跑(取消成功)。
func (c *Client) Cancel(ctx context.Context, sessionID string) (bool, error) {
	out, err := c.invoke(ctx, MethodSessionCancel, map[string]string{"sessionId": sessionID})
	if err != nil {
		return false, err
	}
	var rep CancelReply
	if err := json.Unmarshal(out, &rep); err != nil {
		return false, Invalid("session.cancel 结果非法: " + err.Error())
	}
	return rep.Cancelled, nil
}

func (c *Client) RequestPermission(ctx context.Context, req PermissionRequest) (PermissionDecision, error) {
	out, err := c.invoke(ctx, MethodSessionPermission, req)
	if err != nil {
		return PermissionDecision{}, err
	}
	var decision PermissionDecision
	if err := json.Unmarshal(out, &decision); err != nil {
		return PermissionDecision{}, Invalid("session.permission 结果非法: " + err.Error())
	}
	return decision, nil
}

// Close 关闭一个会话;会话 id 必填,关闭的是会话而不是控制层本身。
func (c *Client) Close(ctx context.Context, sessionID string) error {
	_, err := c.invoke(ctx, MethodSessionClose, map[string]string{"sessionId": sessionID})
	return err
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
