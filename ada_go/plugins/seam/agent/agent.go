// Package agent 是 agent-loop 对控制层的稳定契约。
//
// 它只暴露「创建会话 + 跑一轮」两个动作,避免控制层直接依赖 core/agent-loop
// 的具体类型,也让 Go 与 TS 的控制实现能围绕同一个接口测试。
package agent

import (
	"context"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// EventDelta 是模型增量观察事件(emit,不是门禁)。
//
// agent-loop 在每次 stream 回调里发出,带 session/turn/step 归属,
// 控制层据此把 token 级增量投影成 control/update;它不是模型可见状态,
// 也不会写进 session。
const EventDelta = "agent/delta"

// EventTurnEnd 是一轮结束后的事件(emit,不是门禁):回顾、记忆、统计类插件
// 从这里起步,不需要知道 agent-loop 的内部结构。
//
// 载荷是 TurnEndEvent,文本字段由 agent-loop 截断:事件跨 JSON 边界,
// 不能把整段会话抄进去;需要全文的插件用 ada:session.history 自己分页读。
const EventTurnEnd = "agent/turn-end"

// EventTurnFinalize 是回合正常收尾文本的 waterfall(不是门禁):
// agent-loop 在 finish 中、写 turn/end 会话事件与广播 EventTurnEnd 之前调用,
// 载荷为 *Result(session 可经 session.FromContext(ctx) 获取)。
// 供 policy/completion-audit 等策略插件向 Text 追加完成核对小结。
//
// 约束(契约见 docs/seam-api.md §1.7):
//   - agent-loop 只采纳返回 *Result 的 Text 字段,记账字段(Usage/Steps 等)不采纳外部覆盖;
//   - Text 只许在循环原文后纯追加(返回值必须以原文为前缀):剥【未完成】
//     前缀、替换/截断/前置改写原文一律整段回退原文并记 warn,插件不能借
//     本点把失败轮次改报成功或伪造完成核对;
//   - waterfall 报错/超时或返回非 *Result 时只记 warn 日志并保留原 Text 继续 finish,
//     监听者不得借它取消、重跑或否决已完成的轮次;
//   - 不改写已发出的流式 delta,只影响 TurnResult.Text 与 EventTurnEnd 的 AssistantText;
//   - abort 路径不触发(走 EventTurnAbort);空正文 【未完成】 兜底在循环内先于本点写入(供 subagent-local 判失败)。
const EventTurnFinalize = "agent/turn-finalize"

// EventTurnAbort 是回合 abort/到限收尾文本的 waterfall(不是
// 门禁,下沉批B):agent-loop 在 abort 中、写 turn/end 会话事件与
// 广播 EventTurnEnd 之前调用,载荷为 *AbortEvent(session 可经
// session.FromContext(ctx) 获取)。供 policy/completion-audit
// 等策略插件向 Result.Text 追加续跑快照等小结。
//
// 约束与 EventTurnFinalize 同口径:
//   - 只采纳 Result.Text 的纯追加(返回值必须以原文为前缀),
//     改写/截断/前置整段回退;记账字段不采纳;
//   - waterfall 报错/超时时采纳监听者已原地追加的纯追加文本,
//     其余保留原文;监听者不得借它否决 abort 结局;
//   - ctx 已去掉取消(WithoutCancel):取消轮监听者不一出生就
//     Done;监听者仍受 waterfall 超时约束。
const EventTurnAbort = "agent/turn-abort"

// AbortReason 区分 abort 类别:到限与其它中断的追加口径不同
// (到限总带续跑快照,普通 abort 只在空正文时带)。
const (
	AbortReasonLimit = "limit" // 步数到限(ELIMIT)
	AbortReasonAbort = "abort" // 取消/报错等其它中断
)

// AbortEvent 是 EventTurnAbort 的载荷。
type AbortEvent struct {
	Result *Result `json:"result"`
	Reason string  `json:"reason"`
}

// EventCompacted 是自动压缩完成后的事件(emit,不是门禁):agent-loop
// 在 compaction 服务推进 compact/summary 边界后广播,控制层转成
// control/update 的 compaction/done 上报宿主。宿主据此清记忆注入
// 哈希——早期注入的常驻记忆块已被折叠,下一轮必须整块重注入,
// 不能因为内容未变就跳过。压缩没推进边界(无事可压)不发。
const EventCompacted = "agent/compacted"

// CompactedEvent 是 EventCompacted 的载荷:UpTo 是新的压缩边界 seq。
type CompactedEvent struct {
	SessionID string `json:"sessionId"`
	UpTo      uint64 `json:"upTo,omitempty"`
}

// EventUsage 是模型调用后的用量快照(emit,不是门禁):每完成一次模型调用广播一次。
//
// 控制层把它转成 RPC 的 `_ada/usage` 更新,宿主的「缓存命中/上下文占比」在生成
// 过程中就能动起来,不必等整轮结束;一轮的最终结果仍以 Result.Usage 为准。
const EventUsage = "agent/usage"

// UsageEvent 是 EventUsage 的载荷:Usage 是本轮累计,ContextUsed 取最近一次请求;
// LastInputTokens/LastCacheRead 是最近一次调用的单次用量(用来区分“本轮累计”与
// “最近一次调用命中”)。旧实现不填时为零值,界面应把最近一次命中显示为未知。
type UsageEvent struct {
	SessionID       string    `json:"sessionId"`
	TurnID          string    `json:"turnId,omitempty"`
	Step            int       `json:"step,omitempty"`
	Usage           llm.Usage `json:"usage,omitempty"`
	LastInputTokens int       `json:"lastInputTokens,omitempty"`
	LastCacheRead   int       `json:"lastCacheRead,omitempty"`
	ContextUsed     int       `json:"contextUsed,omitempty"`
	ContextWindow   int       `json:"contextWindow,omitempty"`
	Model           string    `json:"model,omitempty"`
}

// TurnEndEvent 是 EventTurnEnd 的载荷。
type TurnEndEvent struct {
	SessionID string `json:"sessionId"`
	TurnID    string `json:"turnId"`
	// State 是 done 或 aborted;aborted 表示这一轮以错误或取消收场,
	// 回顾类插件通常应当跳过它。
	State         string    `json:"state"`
	Model         string    `json:"model,omitempty"`
	UserText      string    `json:"userText,omitempty"`
	AssistantText string    `json:"assistantText,omitempty"`
	Steps         int       `json:"steps,omitempty"`
	ToolCalls     int       `json:"toolCalls,omitempty"`
	Usage         llm.Usage `json:"usage,omitempty"`
}

// DeltaEvent 是 EventDelta 的载荷。
type DeltaEvent struct {
	SessionID string `json:"sessionId"`
	TurnID    string `json:"turnId,omitempty"`
	StepID    string `json:"stepId,omitempty"`
	Kind      string `json:"kind"`           // text / reasoning / tool_args
	Text      string `json:"text,omitempty"` // 只有 text 类增量带内容
}

// Result 是一轮执行的最终结果;流式片段由控制层事件负责。
type Result struct {
	TurnID    string `json:"turnId,omitempty"`
	Text      string `json:"text,omitempty"`
	Steps     int    `json:"steps,omitempty"`
	ToolCalls int    `json:"toolCalls,omitempty"`
	// Usage 是本轮所有模型调用累加;ContextUsed 取最后一次请求的 prompt+completion,
	// 代表下一轮请求大致占用的上下文;Model/ContextWindow 供宿主显示上下文占比。
	Usage llm.Usage `json:"usage,omitempty"`
	// LastInputTokens/LastCacheRead 是最后一次模型调用的单次用量；和整轮累计的
	// Usage 分开，宿主明细里才有“最近一次调用命中”。
	LastInputTokens int    `json:"lastInputTokens,omitempty"`
	LastCacheRead   int    `json:"lastCacheRead,omitempty"`
	Model           string `json:"model,omitempty"`
	ContextWindow   int    `json:"contextWindow,omitempty"`
	ContextUsed     int    `json:"contextUsed,omitempty"`
}

// Image 是一张随用户消息发送的图片(Data 为 base64,不含 data: 前缀)。
type Image struct {
	MimeType string
	Data     string
}

// Runner 是 agent 执行能力;由 core/agent-loop 提供。
type Runner interface {
	Open(ctx context.Context, meta session.Meta) (session.Session, error)
	Run(ctx context.Context, sess session.Session, userText string) (Result, error)
}

// ImageRunner 是 Runner 的可选扩展:一轮输入带图片。
//
// 控制层用类型断言取它;不实现时带图请求返回 EUNIMPLEMENTED,
// 调用方不得把图片静默降级成文字。
type ImageRunner interface {
	RunImages(ctx context.Context, sess session.Session, userText string, images []Image) (Result, error)
}

// RunOptions 是同一次运行的临时参数;只影响这一次 Run,不改全局注册。
type RunOptions struct {
	// Model 非空时覆盖 preset 的默认模型(按 llm.Models 解析)。
	Model string
	// PromptSuffix 追加到系统提示末尾(仍受 prompts 预算裁剪)。
	PromptSuffix string
	// Tools 是本次运行的可见工具范围;空 Allow 表示父可见集合,
	// Deny 永远优先。由 tools.WithScope 放进 ctx,Registry 内强制。
	Tools tools.Scope
	// MaxSteps 是本次运行的步数硬上限(批 W 子代理限额):0 不限,
	// 正数到限 abort ELIMIT 并带阶段小结。父会话默认不限,子代理
	// 后端按档案传值,防子代理无限探索烧父轮时长。
	MaxSteps int
}

// ScopedRunner 是 Runner 的可选扩展:用一次性的范围/模型跑同一会话。
//
// 控制层与子代理后端通过类型断言取它;不实现时返回 EUNIMPLEMENTED,
// 调用方不得静默降级成“没有范围”。
type ScopedRunner interface {
	RunScoped(ctx context.Context, sess session.Session, userText string, opts RunOptions) (Result, error)
}

// Resumer 是 Runner 的可选扩展:按 id 恢复既有会话。
//
// 控制层的 session.load 在内存表里找不到会话时尝试它;不实现就保持
// 「会话不存在」,不做静默降级。
type Resumer interface {
	Resume(ctx context.Context, id string) (session.Session, error)
}
