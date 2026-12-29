# 子代理设计（subagent）

> 状态：**P0 已实现**（2026-11-30；P1/P2 见 §10）。
>
> 执行边界见 [ADR 0021](adr/0021-subagent-execution.md)（已接受）。P0 的代码位置与
> 测试见 §14；未实现的部分明确列在那里。
> 关联：[seam-api.md](seam-api.md)、[m4.5-agent-core.md](m4.5-agent-core.md)、
> [plugin-kernel-design.md](plugin-kernel-design.md) §12.6、[seam-session.md](seam-session.md)。
> 本文定的是「一个 agent 如何把一段工作交给另一个 agent，并拿回结果」；
> 团队/工作流（多个子代理协作、DAG、共享黑板）不在本文范围，见 §11。
>
> 执行边界已记入 [ADR 0021](adr/0021-subagent-execution.md)（已接受）。P0 的代码位置与
> 测试见 §14；未实现的部分明确列在那里。

## 0. 结论先行

1. 子代理**不是第二个产品**，是 `core/agent-loop` 的又一次运行：独立 session、独立系统提示、独立工具范围、独立用量。
2. 父会话只拿到**摘要 + 结构化 details**，默认拿不到子会话的完整 transcript；子会话自己落盘，可用于审计与后续恢复。
3. 进程内执行，不做进程隔离；安全边界仍是 caps / workspace / sandbox / approval 那一套，子代理**只能收窄、不能放宽**。
4. 「fork 父会话」不是委托：默认**新建空上下文**；需要延续时显式调用 `session.Fork`（后续 `fork` 模式）。
5. 递归默认关闭：`maxDepth` 默认 1（子代理不能再开子代理），需要嵌套时由 preset 显式放开。

## 1. 目标与非目标

### 1.1 目标

| 场景 | 形态 |
|---|---|
| 只读探索（搜代码、读文件、总结） | `explore` 档案：便宜模型 + 只读工具，不污染父上下文 |
| 独立审查（review/安全/测试补漏） | `review` 档案：只读或只写测试，减少「自己审自己」的偏差 |
| 并行拆分（多目录调研、多个假设验证） | 父一步里并行多个 `subagent` 工具调用，各自独立 session |
| 上下文隔离（长任务/大量日志） | 子会话吸收噪声，父只留结论 |
| 模型分层 | 子代理可用更便宜/更快的模型；父模型不变 |

### 1.2 非目标

- **不做进程隔离**：子代理与父同进程、同 kernel；隔离靠 session + 工具范围 + caps，不是 OS 沙箱。
- **不做多代理协作协议**：子代理之间不直接通信，由父 agent 汇总；team/workflow 后续另立设计。
- **不做异步后台任务**：P0 是同步工具调用；`run_in_background` 需要 jobs/sched 与状态查询，见 §11。
- **不把子会话当成独立聊天**：桌面端不会为每个子代理建会话/侧栏聊天；子会话只通过父工具卡片的 details 引用。
- **不做自动模型路由**：档案里的模型是配置数据，不在代码里按任务猜模型。

## 2. 归属与包布局

| 层 | 包 | 职责 |
|---|---|---|
| seam | `plugins/seam/subagent` | 契约：`Request`/`Result`/`Backend`/`Registry`，**无实现** |
| provider | `plugins/provider/subagent-local` | 进程内后端：用 `agent.ScopedRunner` 在子 session 里跑一轮；并发/深度限制 |
| tool | `plugins/tool/subagent-helper` | 模型工具 `subagent`；档案（agent profile）是 preset 数据；结果裁剪 |
| core（P1 可选） | `plugins/core/subagent` | 档案注册表 + 归因规则；当 team/workflow 要复用档案时再从 tool 配置抽出来 |

选择理由：

- **seam/provider/tool 三段式**：后端可换（本地进程内、未来远端 RPC 执行、测试桩），工具与档案不必跟着换。
- **档案放 tool 配置是第一刀的取舍**：档案是 preset 数据，不需要新服务就能跑通；等 team/workflow 需要共享时再抽 `core/subagent`（那时是数据迁移，不是重写）。
- **不新增 `core/agent` 包**：`core/agent-loop` 已经是「agent 是什么」的实现；子代理只是它的第二次运行。

依赖图：

```
session ─┐
prompts ─┼─▶ agent-loop ──ScopedRunner──▶ provider/subagent-local ──▶ child session
llm ─────┤                                      ▲
tools ───┘                                      │
                          tool/subagent-helper ──┘（经 seam/subagent）
```

## 3. 契约

### 3.1 已有、可直接复用的字段

先别加新概念，这几处已经为子代理留好了位置：

| 已有 | 位置 | 子代理怎么用 |
|---|---|---|
| `session.Meta.Parent` | `plugins/seam/session/session.go` | 子会话记父会话 id（现在已经存在，未使用） |
| `tools.Result.Usage` | `plugins/seam/tools/tools.go` | 子代理用量回传给父循环累加（字段已存在，agent-loop 尚未累加） |
| `tools.CallInfo.Origin` | 同上 | 子代理发起的工具调用标 `subagent:<agent>`，审计/审批据此归因 |
| `approval.Request.Details` | `plugins/seam/approval/approval.go` | 已有 `sessionId` 约定；子代理审批用父会话 id + agent 标签 |
| `session.Subscribe` | `plugins/seam/session/session.go` | 子会话可被观察（P0 的实时查看：`subagent-local` 订阅子会话事件，转成 `subagent.Update`） |

### 3.2 新 seam：`plugins/seam/subagent`

```go
package subagent

// ServiceName 是 seam 插件提供的服务名。
const ServiceName = "subagent"

// Request 是一次子代理运行；所有字段都由父侧解析/校验后传入，
// 模型不能直接改工具范围、模型、超时上限。
type Request struct {
	ParentSessionID  string
	ParentTurnID     string
	ParentStepID     string
	ParentToolCallID string
	Agent            string        // 档案名（explore / review / general …）
	Description      string        // 给 UI/日志的一句话
	Prompt           string        // 子代理的任务说明（它看不到父对话）
	Workspace        string        // 继承父会话的 workspace id
	Model            string        // 空 = preset 默认模型(通常与父一致)
	PromptSuffix     string        // 追加到系统提示的子代理角色说明
	Tools            tools.Scope   // 子代理可见工具（与父可见集合取交集）
	Timeout          time.Duration // 0 = 后端默认
	Depth            int           // 父 Depth + 1
	// OnUpdate 是运行期的实时回调(start/step/user/assistant/assistant_delta/
	// tool/plan/info/done);只给宿主 UI,不进模型上下文。回调可能来自多个 goroutine。
	OnUpdate func(Update)
}

// Update 是子代理运行期间的实时记录,不是 Result 的一部分。
type Update struct {
	Kind           string // start | step | user | assistant | assistant_delta | tool | plan | info | done
	PlanSteps      []PlanStep // Kind=plan 时:子会话最新计划全量投影(id/content/status)
	ChildSessionID string
	Model          string
	Name           string
	Text           string
	Args           string
	Status         string
	Step           int
}

// Result 是一次子代理运行的结果。
type Result struct {
	ChildSessionID string
	Status         tools.Status // ok | denied | error | timeout
	Summary        string       // 回给父模型的文本（已裁剪）
	Model          string
	Steps          int
	ToolCalls      int
	Usage          llm.Usage
	Truncated      bool
	Transcript     []TranscriptEntry // 只读回放(UI 用,不进模型)
}

// Backend 是执行后端；provider/subagent-local 实现它。
type Backend interface {
	Name() string
	Run(ctx context.Context, req Request) (Result, error)
}

// Registry 是 seam 服务值：选择规则与 session 相同（名字排序后的第一个）。
type Registry struct{ /* providers map[string]Backend */ }
```

错误一律走 `seamerr`：无后端 `EUNIMPLEMENTED`、超深/超并发 `EDENIED`、超时 `ETIMEOUT`、子循环 `ECONTEXT`/`ELIMIT`。

### 3.3 扩展现有 seam（均为**可选/增量**）

#### `plugins/seam/agent`

```go
// RunOptions 是同一个 agent-loop 的「这一次运行」参数。
type RunOptions struct {
	Model        string
	PromptSuffix string
	Tools        tools.Scope
}

// ScopedRunner 是 Runner 的可选扩展；控制层/子代理后端用类型断言取它。
// 不实现时返回 EUNIMPLEMENTED，调用方不得静默降级成无限工具。
type ScopedRunner interface {
	RunScoped(ctx context.Context, sess session.Session, userText string, opts RunOptions) (Result, error)
}
```

`core/agent-loop` 的实现语义：

1. **工具范围**：`RunScoped` 在运行时把 `opts.Tools` 放进 ctx（`tools.WithScope`）；`Registry.List/Invoke` 都按它过滤，`Deny` 优先。越权返回 `StatusDenied`，**不执行 handler**。范围只作用于这次运行，不改全局 `Restrict`。
2. **系统提示**：`PromptSuffix` 作为 `prompts.AssembleInput.Extra` 里的一条 section（Order 1000+），仍受 `promptBudget` 裁剪。
3. **失败提示与压缩**：不设调用次数或单轮累计 Token 上限；上下文达到所选模型的自动压缩阈值时先压缩。
   同一工具连续同类失败只在错误结果里附换策略提示,不熔断、不停轮;子代理步数/超时防失控上限不变。
4. **归因**：若 `sess.Meta().Agent != ""`，`CallInfo.Origin = "subagent:" + Agent`，否则 `model`；`session.事件.Source` 仍为 `core/agent-loop`（子会话自己就是事实来源）。
5. **审批**：若 `sess.Meta().Parent != ""`，子代理的工具调用把「UI 会话」设为父会话 id，详见 §8.3。

#### `plugins/seam/tools`

```go
// Scope 是一次运行的可见性范围；空 Allow 表示“父可见集合里的全部”，
// Deny 永远优先。只影响这一次运行，不改全局 Restrict（否则并行子代理会互相污染）。
type Scope struct {
	Allow []string
	Deny  []string
}

// WithScope 把范围放进 ctx；Registry.List/Invoke 都按它过滤。
// 嵌套调用（例如 tool_exec 再调别的工具）继承同一范围，不能借 meta 工具越权。
// 多次 WithScope 取交集，不能放宽。
func WithScope(ctx context.Context, s Scope) context.Context

// ScopeFrom 读取当前调用范围；没有范围时为“父可见集合”。
func ScopeFrom(ctx context.Context) (Scope, bool)
```

**作用域必须在 `tools.Registry` 内强制**，不能只靠 agent-loop 在调用前过滤：`tool_exec`/`tool_find` 这类 meta 工具会用同一个 registry 再调工具，只在 loop 过滤会让被 deny 的工具从后门重新出现。`Registry.Invoke` 在执行 handler 前用 ctx 里的 Scope 再查一次；越权返回 `StatusDenied`，handler 不执行。

`core/agent-loop` 的 `RunScoped` 在进入本轮时 `ctx = tools.WithScope(ctx, opts.Tools)`；子代理工具处理器继续用同一个 ctx，天然继承。

#### `plugins/seam/tools` 的进度事件

```go
const EventProgress = "tools/progress"

// Progress 只给宿主/UI,不进模型上下文,也不改变工具结果。
type Progress struct {
	Call    CallInfo
	Text    string
	Details json.RawMessage
}

// ReportProgress 由长任务在 handler 内调用;没有事件总线时静默忽略。
func (r *Registry) ReportProgress(ctx context.Context, call CallInfo, text string, details json.RawMessage)
```

`agent-control` 订阅它,把属于「正在跑的那一轮」的进度翻译成控制层更新
`control.Update{Kind: tool/progress}`；`provider/control-rpc` 以 `ev:"update"` 零映射转发，
宿主（`ada_chat`）把它落成工具卡片的 `in_progress` 进度（`details` 为工具自定义内容）。
它和 `tools/result` 一样是观察点，不是门禁。

#### `plugins/seam/prompts`

```go
type AssembleInput struct {
	// …已有字段…
	// Extra 是本次运行临时追加的 section；不注册到全局引擎，
	// 排序用 Order，仍经过同一份预算裁剪。
	Extra []Section
}
```

#### `plugins/seam/session`

```go
type Meta struct {
	Title     string
	Workspace string
	Model     string
	Parent    string // 已有：父会话 id
	Agent     string // 新增：子代理档案；父会话为空
	Depth     int    // 新增：父 Depth+1；父会话为 0
}
```

JSON 增量字段，旧 jsonl 读取不受影响；`session-jsonl`/`session-memory` 的 Meta 需要落盘。

#### `core/agent-loop`

- 累加 `tools.Result.Usage` 到 `TurnResult.Usage`（缓存命中率/上下文占用按整轮算，子代理算进父轮）。
- `ToolResult` 仍按调用顺序写；子代理的执行发生在 `tool/call` 之后、`tool/result` 之前。
- 子代理不再独立于预算之外：继承 `agent-loop` 默认保护，避免父代理给一个坏 shell 的子任务
  无限重试；需要更长/更短的子任务按档案在 `RunOptions` 设置。

### 3.4 工具 `subagent`（`plugins/tool/subagent-helper`）

```json
{
  "name": "subagent",
  "description": "委派一个子代理完成独立任务；子代理有独立会话、系统提示与工具范围，只返回摘要。",
  "input": {
    "type": "object",
    "required": ["description", "prompt"],
    "properties": {
      "description": {"type": "string", "description": "一句话任务名，用于 UI 与日志"},
      "agent": {"type": "string", "description": "档案名；不填用默认档案"},
      "prompt": {"type": "string", "description": "完整任务说明；子代理看不到父对话"},
      "context": {"type": "string", "description": "可选补充数据（文件片段、约束、验收标准）"}
    }
  }
}
```

工具行为：

1. 从 `session.FromContext(ctx)` 取父会话；缺失 → `StatusDenied`（子代理不凭空运行）。
2. 校验档案名、深度、并发、prompt 长度；参数非法 → `StatusError`，不进入执行。
3. 组装 `subagent.Request`：`parent/turn/step/toolCall` 坐标、`profile → Model/PromptSuffix/Tools/Timeout`、`Workspace = 父 Meta.Workspace`、`Depth = 父 Meta.Depth + 1`。子会话标题固定为 `子代理 · <agent> · <description 截断 40 字>`，便于在日志/落盘里认领。
4. 调 `subagent` 服务的默认后端；把结果裁剪到 `resultMaxChars`（默认 8192 runes），超出加 `…(已截断，子会话: <id>)`。
5. 回 `tools.Result`：
   - `Status` 映射：`ok→ok`、`denied→denied`、`timeout→timeout`、`error→error`；
   - `Content`：`[完成] <agent> · <steps> 步 / <toolCalls> 次工具\n<summary>`；
   - `Usage`: 子代理用量（父 loop 会累加）；
   - `Details`: `{"subagent":{"childSessionId":…,"agent":…,"model":…,"steps":…,"toolCalls":…,"usage":{…},"truncated":…,"transcript":[…],"planSteps":[…],"startedAt":…,"endedAt":…}}`（只给 UI/审计，不进模型）。
6. 运行中通过 `tools.Registry.ReportProgress` 上报实时快照：`status=running`、当前步数/工具数、逐步增长的 `transcript`（任务/流式发言/工具调用与结果）；`agent-control` 把它映射成 `control.Update{Kind:tool/progress}`，桌面抽屉不必等结束再打开。快照另带 `planSteps`(子会话最新计划投影,源自子会话 plan 事件且验 Source;没建计划为空,宿主明示无计划)。实时快照是滑动窗口：任务说明固定保留且不计入预算，其余按 64 条 / 48K runes 从最早的过程记录开始丢（单条正文 ≤8K、参数 ≤2K），最新一步总能进窗口；最终 `Result` 是 256 条 / 128K runes 的回放（超出同样保留最近记录）。
7. 工具自身 `Timeout` 取配置上限（默认 900s，profile 只能更小）；`policy/tool-timeout` 仍可收紧。

档案配置（preset patch，数据不是代码）：

```json
{
  "subagent-helper": {
    "defaultAgent": "explore",
    "resultMaxChars": 8192,
    "agents": {
      "explore": {
        "description": "只读探索：搜索代码、读文件、总结；不修改任何文件",
        "prompt": "你是只读探索子代理。只回报发现、位置与不确定点；不要修改文件，不要执行破坏性命令。",
        "model": "fast",
        "timeoutSeconds": 300,
        "tools": {"allow": ["read_text", "search_text", "list_dir"]}
      },
      "review": {
        "description": "独立审查：只读代码与测试，找漏洞/回归/缺失测试",
        "prompt": "你是独立审查子代理。给出按严重性排序的问题、证据位置与最小修复建议。",
        "timeoutSeconds": 600,
        "tools": {"allow": ["read_text", "search_text", "list_dir"], "deny": ["write_text", "run_shell"]}
      },
      "general": {
        "description": "通用子代理：可读写当前工作区，适合拆分实现任务",
        "prompt": "你是通用子代理。完成分配的子任务，遵守权限/工作区限制，完成后给出改动与验证摘要。",
        "timeoutSeconds": 900,
        "tools": {}
      }
    }
  }
}
```

约束：

- `tools.allow` 为空表示「父可见集合」；`deny` 优先；无论怎么配，父集合之外的永远不可见。
- 档案里的模型、超时、工具范围**只能由 preset 配置**，模型参数里没有这些字段。
- 未知工具名：运行前校验，未知 allow 项报 `EINVALID`（在启动/首次运行都可见），不静默忽略。

## 4. 一次调用的时序

```text
父 session                        子 session（Meta.Parent=父, Agent=explore, Depth=1）
─────────                         ─────────────────────────────────────────────
assistant/message(tool_calls=[subagent])
tool/call {id, name:"subagent", args}
                                  turn/start
                                  user/message(prompt)
                                  step/start … assistant/message … tool/call …
                                  （子代理自己的工具/结果，全部写子 session）
                                  turn/end
tool/result {status, summary, usage, details.childSessionId}
```

要点：

- 父 `tool/call` 先写，子会话随后开始；父 `tool/result` 在子 `turn/end` 之后写。
- 子会话事件**不会**出现在父会话里；父只看得到摘要（模型）与 details（UI）。
- 运行期：`subagent-local` 订阅子会话事件与 `agent/delta`，用 `Request.OnUpdate` 把
  `start/step/user/assistant/assistant_delta/tool/plan/info` 交给宿主 `ada:subagent`；
  宿主经 `tools/progress` 持续上报 `status=running` 的快照，控制层以 `ev:"update"` 转发。这条链路只用于观察，不改变子会话事件日志。
- 并行子代理：父一步里多个 `subagent` 调用 → 多个子 session 并行；父按调用顺序写 `tool/result`。子会话之间没有顺序约束。
- 子代理内部再调 `subagent`：仅当档案显式允许 `subagent` 且 `Depth < maxDepth`；否则工具不可见/`StatusDenied`。
- 子会话的 turn 事件、用量、turn-stats 投影照常工作；`session-jsonl` 按子会话独立落盘。

## 5. 限制与预算

| 限制 | 默认 | 位置 | 超出时 |
|---|---|---|---|
| `maxDepth` | 1（子代理不能再开） | `subagent-local` 配置 | `StatusDenied`，不发请求 |
| `maxConcurrent` | 2（默认；发布 preset 为 4） | `subagent-local` 配置 | `ctx` 等待信号量；父取消即退出 |
| `timeoutSeconds` | 档案 300–900；工具上限 900 | `subagent.Request.Timeout` | kill 子 ctx，父 `StatusTimeout` |
| 子结果长度 | 8192 runes | `subagent-helper` 配置 | 截断 + `truncated=true` |
| 子会话数/父轮 | 不额外限制（并发受 maxConcurrent） | — | 由父步内工具数决定 |
| 子代理用量 | 计入父 `TurnResult.Usage` | agent-loop 累加 | 只记账，不阻断；配额策略后续接 |

**步数受本轮预算保护**：子代理的循环和父一致，默认上限 64 步 / 累计 4,000,000 Token /
同工具连续 3 次同类失败；超限以 `ELIMIT` 中止并由父端保留进展，仍可由 ctx 取消/超时提前结束；


**上下文**：

- 子会话是**空上下文**：只有 `PromptSuffix`（子代理角色）+ `Prompt`（任务）+ 工作区上下文注入（如果 context-inject 在 preset 里，它会把 AGENTS.md 之类注入子会话——这是有意的，子代理也需要规则）。
- 父对话默认不进入子提示；需要时由父模型把关键片段放进 `context` 参数（模型自己负责裁剪）。
- 子结果默认只回摘要；完整 transcript 在子会话里，父要更多信息用 `context`/再次委派（P2 的 `subagent_resume` 才能追问同一个子会话）。

## 6. 取消、失败与并发语义

| 情况 | 行为 |
|---|---|
| 父轮取消（用户 stop / ctx cancel） | 子 ctx 随父工具 ctx 取消；子 turn 以 aborted 结束；父工具 `StatusTimeout`/`ECANCELED` |
| 子模型报错 | 子 turn aborted；父 `StatusError`，`Content` 带错误文本 + 子会话 id |
| 子工具失败 | 子循环继续（与父循环一致：失败结果回到子模型）；最终摘要里体现；父不因单个子工具失败而失败 |
| 子超时 | 子 ctx 取消；后端等待清理后返回 `StatusTimeout`；父可见已生成的部分文本（截断） |
| 后端不可用/无后端 | `StatusDenied`，文案指明 `subagent` 服务不可用；不回退成直接跑子任务 |
| 并发信号量满 | 在 ctx 上等待；父取消/超时立即退出，不“漏跑” |
| 两个子代理同时触发 JS 插件中间件 | 各自 goroutine 在 JS runtime 队列中串行执行，不返回 `ErrReentrant`；只有同一条调用链的嵌套才快速失败 |
| panic | tools 层已捕获并转 `StatusError`；子 goroutine 不得留下半开 session |

`subagent-local` 必须保证：**一次 Run 只写一个子会话的 turn**，且无论成功/失败/取消都写 `turn/end`（aborted），不留 running 状态。

## 7. 安全与授权

### 7.1 能力只收窄

- 子工具集合 = 父当前可见工具 ∩ 档案 Allow/Deny ∩ `caps`（调用点仍走 `caps-gate`）。
- **不能**通过子代理获得父没有的工具、更大的工作区、更宽的 shell 权限；档案写错不会提权，只会失败。
- 工作区继承 `Meta.Workspace`，`workspace-guard`/`fs-sandbox`/`shell-guard` 在子会话内照旧生效。
- **meta 工具不能越权**：`tool_exec`/`tool_find` 等会再进 registry 的工具受 ctx 里的 `tools.Scope` 约束（§3.3）；子代理档案默认 deny `tool_exec`，除非显式需要且测试覆盖。
- **递归工具自动收起**：`Depth >= maxDepth` 时，`subagent` 工具本身从子代理范围里移除（即使档案误配了 allow），模型看不到它，避免“先给工具再拒绝”的浪费。


### 7.2 审批：归因到父会话

子工具需要审批时：

1. `agent-loop` 发现 `sess.Meta().Parent != ""`，在工具 ctx 上放「UI 会话 = 父会话 id」与 `origin = subagent:<agent>`。
2. `approval.Ask` 把这两个值写进 `Request.Details`（`sessionId`、`agent`）；`control-rpc` 的 approver 优先读 `Details.sessionId`，因此反向 `session.permission` 仍落在父会话。
3. 桌面/CLI 的审批卡片显示「子代理 `<agent>` · `<tool>` · 父会话」，不会因为子会话 id 未知而丢请求。

P0 的 `explore` 档案只读，通常不触发审批；`general` 档案（可写/可跑 shell）必须等 §7.2 的链路落测后才允许进发布 preset。

### 7.3 审计与可观测

- `tool/call`/`tool/result` 的 `Origin` 标明子是子代理；`policy/audit-log` 不需要新字段即可区分。
- 运行期的 `tools/progress`（kind=`tool/progress`）是观察事件，带父会话/toolCallId；
  它不会写进父会话日志，也不会回灌模型。P0 已用它在宿主侧推送工具卡片的实时进度。
- 子会话本身是完整事实来源：审计/复盘可读子 session 的 jsonl。

### 7.4 数据边界

- 子代理看不到父对话（除非父模型显式放进 `context`）；不要把 secret 放进 `prompt`（会进子会话/日志）。
- 子结果进父上下文前按 `resultMaxChars` 截断；`details.transcript` 只给 UI 回放（运行期快照 ≤64 条/48K runes，最终回放 ≤256 条/128K runes，单条 ≤8K），不自动回灌模型。

## 8. 控制层与桌面（自研 RPC / A哒）

### 8.1 控制层映射

- 父工具卡片：沿用现有 `tool/call` / `tool/result`；`title` 为 `subagent`（P1 可从 `args.description` 取标题，属于映射层通用规则，不按工具名硬编码）。
- 运行中：`tools/progress` 经 `agent-control` 变成 `control.Update{Kind:tool/progress}`，`provider/control-rpc` 以 `ev:"update"` 零映射转发，宿主把它落成状态 `in_progress` 的工具卡片更新；`details` 放实时内容，`text` 放「子代理运行中 · N 步 / M 次工具」摘要。
- 结束时：`tool/result` 用 `completed/failed` 覆盖同一 `toolCallId`，`details` 换成最终 details（含 usage/transcript）。
- `details` 含 `childSessionId`、`agent`、usage 与只读 `transcript`，客户端可展开查看。
- **不**为子会话建独立聊天/发独立控制更新：宿主只看到父会话，避免侧栏突然多出子聊天。
- 审批：仍走父 `sessionId`（§7.2）；审批标题带子代理标签。

### 8.2 A哒

- 父会话的工具卡片显示 `subagent`、参数（description/prompt 摘要）、结果摘要；展开可见子会话 id。
- 运行中工具卡片就提供「查看运行中的子会话」：右侧只读抽屉按 `details.transcript` 实时渲染任务/子代理发言/工具参数与结果（包括模型经 `tool_exec` 按名调用 `subagent` 的路径：内层运行期进度沿用外层调用 id 与坐标，快照落在 `tool_exec` 卡片上），
  自动跟随末尾；结束后的入口改为「查看子会话」。抽屉从右侧滑出、不铺遮罩，主对话仍留在左侧可见；
  **没有输入框、没有发送按钮**，也不会把子会话放进普通聊天列表。
- `tool-helper` 与 `subagent-helper` 均声明 `stateless: true`、`runtime.pool = 8`：多个 `tool_exec → subagent` 并发时各自进入独立槽位运行并上报进度，第二路不会排在首路的单 worker 队列里等到 30s 超时仍无快照；各槽位的调用归因栈互不串，进度各自归属外层卡片。
- 抽屉不复用一套「简化 transcript 样式」，而是把主对话的标题栏与消息行抽成公共组件
  （`internal/ui/conversation.go` 的 `conversationHeader` / `messageRow`），子代理只是传
  `ReadOnly=true`：任务用同样的用户气泡，子代理发言用同样的头像/正文，工具用同样的可展开卡片；
  复制/重新生成与嵌套「查看子会话」在只读模式下隐藏。
- 抽屉每帧从 App 读最新 details（不是打开时的一份快照），所以工具的进度更新到达后不需要重开抽屉。
- 运行期 details 是滑动窗口（宿主 `ada:subagent` 的 `subLiveChars`/`subLiveEntries`）：任务说明固定保留，超预算时丢最早的过程记录，单条正文/参数另有上限；这样多步、大文件读取的子代理跑到后面，最新一步仍在抽屉里可见。
- 参数用可折行的代码块渲染，长 JSON 不会只显示前半截。

### 8.3 控制层

- `control` 不需要新增方法：子代理是父轮内部行为。
- `agent-control` 只管理顶层会话（它订阅 `m.sess` 与 `tools/progress`），子会话不进入 `Load`/`History`/`List`；这是有意的隔离。
- `tool/progress` 只转发给「该会话正在跑一轮」的客户端；已结束的轮次或后台调用不会凭空冒出工具更新。
- 子代理用量通过父工具结果进入 `TurnResult.Usage`；宿主的 usage 展示仍是一条父轮用量。

## 9. 测试矩阵

| 层 | 用例 | 断言 |
|---|---|---|
| `seam/subagent` | `subagent_test.go`：注册/选择/无后端/重复注册 | 选择与注册顺序无关；无后端 `EUNIMPLEMENTED` |
| `provider/subagent-local` | 单子会话、并发 2、深度超限、取消、超时、子工具失败继续、用量 | 子 `Meta.Parent/Agent/Depth` 正确；`turn/end` 一定写；无 goroutine 泄漏；取消后不写 success |
| `core/agent-loop` | `RunScoped` 工具范围（allow/deny/未知）、父子交集、越权 Invoke、PromptSuffix 预算、Origin | 越权返回 `StatusDenied` 且 handler 未调用；父工具不受影响；Usage 累加 |
| `seam/tools` | `Scope` 过滤（不修改全局 Restrict）、并行两个不同 scope、meta 工具（`tool_exec`）再调被 deny 的工具 | 两个子代理并发时互不污染；`tool_exec` 越权返回 `StatusDenied` 且 handler 未执行 |
| `seam/prompts` | `Extra` 排序/预算裁剪 | 超预算时 Extra 被裁剪，不挤掉核心 section |
| `tool/subagent-helper` | schema 档案 enum、参数校验、结果截断、details、status 映射、运行期快照 | 子会话 id 在 details；超长裁剪；未知档案 `EINVALID`；运行中 progress 带 `status=running` 与逐步增长的 transcript |
| 控制层/桌面 | 父 `tool/call`/`tool/result`、`tools/progress → control.Update(tool/progress) → ev:"update"`、审批归因到父会话、details | 客户端只看到父会话；进度 `in_progress` 且 details 是实时内容；审批 `sessionId=父`；子会话不出现 |
| A哒 UI | 工具卡片显示 `subagent` 与摘要；子会话 id 可读；运行中可打开只读抽屉并随 details 更新 | 不新增侧栏聊天；抽屉无输入；主对话保留可见；更新到达后无需重开 |
| golden | 单子代理事件序列、并行两子代理 | 父 `tool/call→tool/result` 顺序；子会话事件不串入父 |
| 性能 | 100 次冷启动/并发 4 子代理 | 无锁竞争/无 session 泄漏；预算内 |

## 10. 分阶段落地

| 阶段 | 内容 | 产物 |
|---|---|---|
| **P0 基础闭环** | `seam/subagent` + 最小契约测试；`tools.Scope` + agent-loop `RunScoped`；`prompts.Extra`；session Meta Agent/Depth；`provider/subagent-local`；`tool/subagent-helper`；`explore` 档案；运行期实时快照（`tools/progress` → `control.Update(tool/progress)` → RPC `ev:"update"` → 桌面只读抽屉）；回放测试 + golden | 父模型能委派只读探索子代理，父只收到摘要；子代理运行中可在抽屉里实时查看；深度/并发/超时/取消可用 |
| **P1 生产可用** | 审批归因（§7.2）+ usage 累加；`review`/`general` 档案；并发队列与错误文案；桌面工具卡片标题/details；桌面审批标签 | 可写子代理在桌面可用；用量与审计正确 |
| **P2 体验与扩展** | `subagent_resume`（追问同一子会话）、后台子代理（jobs）、`fork` 模式、远端后端（RPC/进程）、子代理树 | 更接近“团队”体验；仍不引入 team 协议 |

P0 不改 preset 默认启用：`subagent-helper` 默认在发布 preset 里**禁用**，由产品 preset 显式开启（与 `agent-release` 的 allowlist 口径一致）。

## 11. 备选方案与否决理由

| 方案 | 做法 | 否决理由 |
|---|---|---|
| A. 独立进程/`ada rpc` 子进程 | 每个子代理起一个 agent 进程，经 RPC 调用 | P0 成本高：进程管理、session 映射、审批回传、用量归并全要另做；先证明单进程语义 |
| B. `session.Fork` 父会话 | 子代理继承父 transcript | 共享上下文=污染与膨胀；fork 是「分支」不是「委托」，保留给显式 fork 模式 |
| C. 全局 `tools.Restrict` 临时收窄 | 子代理运行前 restrict，结束撤销 | 并发子代理 scope 互相污染；restrict 是产品级隐藏，不是逐轮作用域 |
| D. 每个档案组装一套 kernel app | 子代理=独立 preset | 启动成本与双份服务；插件预算与装配复杂度不可控 |
| E. 子代理直接复用父 session | 同 session 跑第二轮 | 无法隔离 transcript/用量/取消；fork/resume 语义混在一起 |

## 12. 开放问题（实现前要定）

1. `maxDepth` 默认 1 还是 2？（建议 1；嵌套是显式产品选择）
2. 档案配置放 `tool/subagent-helper`（本文）还是提前抽 `core/subagent`？（team/workflow 出现前不抽）
3. 子会话保留策略：按父会话/按天清理？jsonl 体积上限？
4. 子代理用量计入父轮后，配额（`platform/quota`）按父轮还是子会话扣？
5. 审批「允许一次」是否只对该子代理这一次调用生效（建议是，不写 always）。
6. 是否允许子代理 `run_shell`（需要 shell caps + 审批链路）？P1 前不进发布 preset。
7. UI 是否要「子代理树」？P2 再定，P0 用工具卡片 + details。

## 13. 需要同步修改的文档/契约

- `docs/seam-api.md`：`agent.RunOptions/ScopedRunner`、`tools.Scope`、`prompts.Extra`、`session.Meta.Agent/Depth`。
- `docs/m4.5-agent-core.md`：agent-loop 的 scoped 运行与 usage 累加。
- `docs/m5`/`seam-approval.md`：审批归因字段（`Details.sessionId/agent`）。
- `docs/adr/0021-subagent-execution.md`：进程内 vs 进程、fork vs fresh、逐轮工具作用域、配额与审批取舍。
- `ada_go/AGENTS.md` §5.3：`subagent-local` 预算（建议 ≤800 行，若超写 ADR）。
- `ada_chat/README.md`：工具卡片/审批标签（P1 实现后）。

## 14. P0 实现对照（2026-11-30）

| 层 | 代码 | 测试 |
|---|---|---|
| 契约 | `plugins/seam/subagent`（Request/Result/Backend/Registry） | `subagent_test.go`：注册/选择/无后端 |
| 逐轮工具范围 | `plugins/seam/tools` 的 `Scope`/`WithScope`/`ScopeFrom`，`Registry.List/Invoke` 内强制 | `tools_test.go`：过滤、嵌套交集、`tool_exec` 不能绕过 |
| agent 扩展 | `plugins/seam/agent` 的 `RunOptions/ScopedRunner`；`core/agent-loop` 的 `RunScoped` | `run_scoped_test.go`：模型/提示/范围/归因/用量 |
| 提示追加 | `plugins/seam/prompts.AssembleInput.Extra` | `prompts_test.go`：只作用本次、仍受预算裁剪 |
| 会话血统 | `session.Meta.Agent/Depth`（`Parent` 已有） | `subagent-local` 测试断言子会话 Meta |
| 执行后端 | `plugins/provider/subagent-local`：子会话、深度、超时、并发信号量、只读 transcript 回放 | `subagent_local_test.go`、`e2e_test.go` |
| 模型工具 | `plugins/tool/subagent-helper`（TS，委派走 `ada:subagent`）：档案、工具交集、摘要裁剪、details、使用说明（`injectPrompt`，默认开启） | `bridge.TestJSSubagent*` |
| 桌面查看 | `ada_chat` 工具卡片「查看运行中的子会话/查看子会话」只读抽屉；与主对话共用 `conversationHeader`/`messageRow`，每帧读最新 details，运行中自动跟随；参数用 `code.Highlighter` 折行 | `subagent_ui_test.go`（含 live/close）、`chat_scroll_test.go` |
| 运行期进度 | `subagent.Request.OnUpdate` + `subagent-local` 事件/增量订阅 + 宿主 `ada:subagent` 快照 + `tools.EventProgress` + `agent-control` 的 `control.Update` | `bridge.TestJSSubagent*`、`control_test.go`、`ada_chat` 的 `update_map_test.go` |
| 审批归因 | `seam/approval.WithUISession` + `Ask` 写 `Details.sessionId/agent`；`control-rpc` 的权限标题带 agent | `control-rpc` 的权限往返测试（P1 补桌面标签） |
| 示例 | `examples/subagent/subagent.preset.json` + `replay.jsonl` | `ada agent --preset examples/subagent/...` 可跑通 |

**P0 已知边界（与设计的差距）**：

- 子代理不能再嵌套：`subagent-helper` 固定把 `subagent` 放进子范围 `Deny`；`maxDepth` 仍由后端兜底。
- 子会话不进宿主的会话/聊天列表；桌面只通过父工具 details 的只读回放查看（没有输入框）。
- 运行期进度是快照而不是完整事件流：实时 transcript 上限 64 条 / 48K runes（单条 ≤8K），按滑动窗口丢最早的过程记录、固定保留任务说明，因此最新一步始终在抽屉里；最终 `Result` 是 256 条 / 128K（单条 ≤8K），超出时保留最近记录并在开头标注省略。
- 审批归因已打通到 `sessionId=父`，但桌面审批卡的子代理标签属于 P1。
- 后台/异步子代理、`subagent_resume`、fork 模式、远端后端均未实现（P2）。
- 发布 preset 默认启用只读 `explore`；写/命令档案需产品 preset 显式配置。
