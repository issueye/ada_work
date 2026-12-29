// Package subagent 是 `seam/subagent` 的契约层:子代理请求、结果与后端注册表。
//
// 它只描述「父 agent 把一段工作交给一个独立子会话并拿回摘要」;具体执行器
// 在 provider/*(进程内本地执行、未来的远端后端)。子代理不共享父会话的
// transcript,也不把子会话暴露成控制层会话。
package subagent

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"sort"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// ServiceName 是 seam 插件提供的服务名。
const ServiceName = "subagent"

const pluginID = "seam-subagent"

// Request 是一次子代理运行;所有字段由父侧解析/校验后传入,模型不能
// 直接改工具范围、模型、步数上限或深度。
type Request struct {
	ParentSessionID  string `json:"parentSessionId"`
	ParentTurnID     string `json:"parentTurnId,omitempty"`
	ParentStepID     string `json:"parentStepId,omitempty"`
	ParentToolCallID string `json:"parentToolCallId,omitempty"`
	Agent            string `json:"agent"`
	// ChildSessionID 非空时续派既有子会话(带上下文继续),不新建;
	// 后端须校验该子会话的父会话与 ParentSessionID 一致,工具范围
	// 仍按本次 Request.Tools 施加,不因续派放宽。
	ChildSessionID string        `json:"childSessionId,omitempty"`
	Description    string        `json:"description,omitempty"`
	Prompt         string        `json:"prompt"`
	Workspace      string        `json:"workspace,omitempty"`
	Model          string        `json:"model,omitempty"`
	PromptSuffix   string        `json:"promptSuffix,omitempty"`
	Tools          tools.Scope   `json:"tools,omitempty"`
	Timeout        time.Duration `json:"timeout,omitempty"`
	// MaxSteps 是子代理步数上限:0 用后端默认,正数到限回阶段
	// 结论,负数不限。只作防失控兜底,模型不能改,档案/preset 决定。
	MaxSteps int `json:"maxSteps,omitempty"`
	Depth    int `json:"depth,omitempty"`
	// HandleID 是本次运行的句柄(批3):宿主以工具调用 id 为
	// 基底经 Registry.UniqueHandle 唯一化(模型给的调用 id
	// 跨步/跨轮可重复,不能直接当句柄),运行期在 Registry
	// 登记活跃运行,steer/stop 按它寻址;空表示不登记
	// (直连 API 且不需要运行中通道)。
	HandleID string `json:"handleId,omitempty"`
	// Async 表示异步派发(批3):宿主立即返回句柄、后台运行,
	// 完成经进度事件回送;后端本身仍同步执行,异步是宿主
	// (hostmod)的调度口径,Request 只携带标记供登记/展示。
	Async bool `json:"async,omitempty"`
	// OnUpdate 是运行期的实时回调(开始/步骤/消息/工具/增量),给宿主
	// 在子代理尚未结束时展示过程。它不进模型上下文,不是 Result 的一部分;
	// 回调可能来自多个 goroutine,实现方必须自行串行化。
	OnUpdate func(Update) `json:"-"`
}

// ScopeEventType 是子会话档案范围事件:后端创建/续派子会话时落盘,
// 桌面直发续聊时控制层据此按原档案范围续跑,不因续聊放宽工具面。
// Ignorable,旧读取器跳过,不进模型上下文。
const ScopeEventType = "plugin:subagent-local/scope"

// ScopeRecord 是 ScopeEventType 的载荷。
type ScopeRecord struct {
	Agent        string      `json:"agent"`
	Model        string      `json:"model,omitempty"`
	PromptSuffix string      `json:"promptSuffix,omitempty"`
	Tools        tools.Scope `json:"tools,omitempty"`
	MaxSteps     int         `json:"maxSteps,omitempty"`
}

// TranscriptEntry 是子会话的只读回放条目,给宿主弹窗查看;不进模型上下文。
//
// Kind: user(任务) / assistant(子代理发言) / tool(工具调用与结果) / info(截断提示)。
type TranscriptEntry struct {
	Kind   string `json:"kind"`
	Name   string `json:"name,omitempty"`
	Text   string `json:"text,omitempty"`
	Args   string `json:"args,omitempty"`
	Status string `json:"status,omitempty"`
}

// PlanStep 是子会话计划一步的宿主投影(检查器批6):来自
// 子会话 plan 事件(ada:plan 落盘的最新计划),只带展示要
// 的 id/内容/状态,不带验收/证据等模型侧字段。Status 取值
// 与 seam/plan 对齐:pending/in_progress/completed/blocked。
type PlanStep struct {
	ID      string `json:"id,omitempty"`
	Content string `json:"content"`
	Status  string `json:"status,omitempty"`
}

// Update 是子代理运行期间的实时记录,只给宿主 UI,不进父模型上下文。
//
// Kind 的约定:
//   - start:子会话已创建,ChildSessionID/Model 可用;
//   - step:进入第 Step 步;
//   - user:任务文本;
//   - assistant:一步完成后的完整发言;
//   - assistant_delta:正在流入的发言增量(Text 是新增片段);
//   - tool:工具调用或结果,Status 为 running/ok/denied/error/timeout;
//   - plan:子会话计划变更,PlanSteps 是最新计划全量投影;
//   - info:压缩/截断等提示;
//   - done:本轮即将返回,之后不应再有更新。
type Update struct {
	Kind           string `json:"kind"`
	ChildSessionID string `json:"childSessionId,omitempty"`
	Model          string `json:"model,omitempty"`
	Name           string `json:"name,omitempty"`
	Text           string `json:"text,omitempty"`
	Args           string `json:"args,omitempty"`
	Status         string `json:"status,omitempty"`
	Step           int    `json:"step,omitempty"`
	// PlanSteps 只在 Kind=plan 时有值:子会话最新计划全量。
	PlanSteps []PlanStep `json:"planSteps,omitempty"`
}

// Result 是一次子代理运行的结果。
type Result struct {
	ChildSessionID string       `json:"childSessionId,omitempty"`
	Status         tools.Status `json:"status"`
	Summary        string       `json:"summary,omitempty"`
	// StageConclusion 是结构化阶段结论(批 4):超时/步数到限时后端
	// 填写(已确认进展+步数/工具数),宿主汇报优先读它,不再靠
	// 【阶段结论】/ELIMIT 文本标记清洗。Limited 标记本次是到限
	// 收尾而非正常完成。正常完成时两者为空/false,Summary 即结论。
	// Summary 里的文本标记只为模型可读保留,是退役口径。
	StageConclusion string            `json:"stageConclusion,omitempty"`
	Limited         bool              `json:"limited,omitempty"`
	Model           string            `json:"model,omitempty"`
	Steps           int               `json:"steps,omitempty"`
	ToolCalls       int               `json:"toolCalls,omitempty"`
	Usage           llm.Usage         `json:"usage,omitempty"`
	Truncated       bool              `json:"truncated,omitempty"`
	Transcript      []TranscriptEntry `json:"transcript,omitempty"`
	// PlanSteps 是子会话结束时最新计划投影(检查器批6);
	// 子代理没建计划时为空,宿主明示无计划,不编造步骤。
	PlanSteps []PlanStep `json:"planSteps,omitempty"`
	Started   time.Time  `json:"started,omitempty"`
	Ended     time.Time  `json:"ended,omitempty"`
	Error     string     `json:"error,omitempty"`
	// Async/HandleID 是异步派发立即返回的句柄(批3):Status
	// 为 "running" 表示已登记后台运行、尚无结论,完成结果经
	// 宿主进度事件回送,不在本 Result 里。Note 是宿主明示
	// (如并行写冲突提醒),模型可见但不是结论。
	Async    bool   `json:"async,omitempty"`
	HandleID string `json:"handleId,omitempty"`
	Note     string `json:"note,omitempty"`
}

// Backend 是执行后端(例如 provider/subagent-local)。
type Backend interface {
	Name() string
	Run(ctx context.Context, req Request) (Result, error)
}

// Registry 是 seam 服务值:后端注册于此,选择规则与 session 一致
// (名字排序后的第一个),与注册顺序无关。
type Registry struct {
	mu       sync.RWMutex
	backends map[string]Backend
	// active 是运行中子代理注册表(批3,见 running.go):
	// handle -> 活跃运行,steer/stop/活跃清单都认它。
	active map[string]*activeRun
	// handleSeq 是 UniqueHandle 的序号:句柄唯一性只在本
	// 进程注册表内成立,重启后旧句柄不冒充运行中。
	handleSeq int
}

// NewRegistry 构造空注册表。
func NewRegistry() *Registry { return &Registry{backends: make(map[string]Backend)} }

// Register 注册后端;dispose 时注销。
func (r *Registry) Register(b Backend) (contract.Dispose, error) {
	if b == nil || b.Name() == "" {
		return nil, seamerr.New(seamerr.ErrInvalid, "subagent", "后端名不能为空", false)
	}
	name := b.Name()
	r.mu.Lock()
	if _, exists := r.backends[name]; exists {
		r.mu.Unlock()
		return nil, seamerr.New(seamerr.ErrInvalid, name, "同名子代理后端已注册", false)
	}
	r.backends[name] = b
	r.mu.Unlock()
	return func(context.Context) error {
		r.mu.Lock()
		if cur, ok := r.backends[name]; ok && cur == b {
			delete(r.backends, name)
		}
		r.mu.Unlock()
		return nil
	}, nil
}

// Names 返回已注册后端名(排序)。
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.backends))
	for name := range r.backends {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Backend 按名字取后端;name 为空时取默认(名字排序第一个)。
func (r *Registry) Backend(name string) (Backend, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if name == "" {
		names := make([]string, 0, len(r.backends))
		for n := range r.backends {
			names = append(names, n)
		}
		sort.Strings(names)
		if len(names) == 0 {
			return nil, seamerr.Unimplemented("subagent", "没有任何子代理后端")
		}
		name = names[0]
	}
	b, ok := r.backends[name]
	if !ok {
		return nil, seamerr.New(seamerr.ErrUnimplemented, name, "子代理后端未注册", false)
	}
	return b, nil
}

// Run 是 Backend(name).Run 的语法糖;name 为空时用默认后端。
func (r *Registry) Run(ctx context.Context, name string, req Request) (Result, error) {
	b, err := r.Backend(name)
	if err != nil {
		return Result{}, err
	}
	return b.Run(ctx, req)
}

// Plugin 返回 seam/subagent 插件:只提供 Registry 服务,不连接任何后端。
func Plugin() contract.Plugin {
	return contract.Func(pluginID, func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide(ServiceName, NewRegistry(), contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide(ServiceName)
}
