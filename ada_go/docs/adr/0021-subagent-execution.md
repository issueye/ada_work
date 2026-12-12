# ADR 0021:子代理执行边界（进程内 + 逐轮作用域）

- 状态:**已接受**(P0 已实现,2026-11-30)
- 日期:2026-11-30
- 复议日期:2027-06-30
- 相关:[subagent.md](../subagent.md)、[seam-api.md](../seam-api.md)、
  [seam-session.md](../seam-session.md)、[seam-approval.md](../seam-approval.md)、
  [m4.5-agent-core.md](../m4.5-agent-core.md)、[plugin-kernel-design.md](../plugin-kernel-design.md) §12.6

## 1. 背景

Agent Core 已经有 `core/agent-loop`：一次 Run = 一个 session、一条模型调用链、一组可见工具。但缺少**把一段工作交给另一个 agent** 的能力：

- 长任务/大量日志会把父上下文撑爆；
- 只读探索、独立审查适合用更便宜的模型与更窄的工具；
- 并行拆分（多目录调研、多个假设）现在只能靠父模型自己串行做；
- 「自己审自己」缺少独立视角。

DSH 把 `dsh-subagent` 作为 core 插件 + 可替换 backend（进程内/进程外）。本仓库目前只到 `session.Meta.Parent` 与 `tools.Result.Usage` 这些预留字段，没有契约、没有实现。

## 2. 决策

1. **子代理是 `core/agent-loop` 的第二次运行**：新建 session（`Meta.Parent` 指向父会话、`Agent`/`Depth` 记录档案与层级），不是第二套循环、不是第二个产品。
2. **执行在进程内**：`seam/subagent` 定义 `Backend`；`provider/subagent-local` 用 `agent.ScopedRunner` 在同一进程里跑子 session。安全边界仍是 caps / workspace / sandbox / approval，子代理只能收窄。
3. **逐轮工具作用域**：新增 `tools.Scope`（Allow/Deny）与 `agent.RunOptions`，由 agent-loop 在**这一次 Run** 内过滤 List/Invoke；**不改全局 `tools.Restrict`**（否则并行子代理互相污染）。
4. **默认空上下文**：子代理不继承父 transcript；父模型显式把需要的片段放进 `context` 参数。`session.Fork` 留给显式的「分支」模式。
5. **父只拿摘要 + details**：子代理完整 transcript 留在子 session（jsonl 可审计）；父 `tool/result` 只带摘要、用量与 `childSessionId`。运行期另发 `tools/progress` 观察事件给 UI，不进模型上下文。
6. **限制默认保守**：`maxDepth=1`（子代理不能再开）、`maxConcurrent=2`、档案级 timeout、结果截断 8192 runes；P0 只开放只读 `explore` 档案。
7. **审批归因到父会话**：子会话的工具审批用父 session id 进 RPC `session/request_permission`，并带 `agent` 标签；不让 RPC client 看到未知子会话 id。
8. **不把子会话暴露成 RPC 会话**：桌面端不新增聊天；只通过父工具卡片 details 引用。运行期用 `tools/progress` 推实时只读快照（`status=in_progress`），结束用最终 details；不创建子会话聊天、不允许向子会话发消息。
9. **档案是 preset 数据**：`tool/subagent-helper` 的配置里定义 `agents`（prompt/model/工具范围/上限）；代码里没有「按任务猜模型」。

## 3. 替代方案

| 方案 | 做法 | 否决理由 |
|---|---|---|
| A. 独立进程/子 `ada rpc` | 每个子代理起进程，经 RPC 通信 | 进程管理、session 映射、审批回传、用量归并成本高；先证明单进程语义；复议日期后可重评 |
| B. Fork 父会话 | 子代理继承父 transcript | 上下文污染/膨胀；fork 是「分支」不是「委托」，保留给显式 fork 模式 |
| C. 全局 `tools.Restrict` 收窄 | 子代理运行前 restrict，结束撤销 | 并行子代理 scope 互相污染；restrict 是产品级隐藏，不是逐轮作用域 |
| D. 每个档案组装独立 kernel app | 子代理 = 独立 preset | 启动成本、双份服务、装配复杂度不可控 |
| E. 同一父 session 跑第二轮 | 子代理复用父 session | 无法隔离 transcript/用量/取消；fork/resume 语义混在一起 |

## 4. 影响面

- **契约（增量，非破坏）**：
  - 新增 `plugins/seam/subagent`（`Request`/`Result`/`Backend`/`Registry`）。
  - `plugins/seam/agent` 增可选 `ScopedRunner.RunScoped` 与 `RunOptions`（`Model`/`PromptSuffix`/`Tools`）。
  - `plugins/seam/tools` 增 `Scope`（逐轮 Allow/Deny）。
  - `plugins/seam/prompts` 的 `AssembleInput` 增 `Extra []Section`（仍走同一预算）。
  - `plugins/seam/session.Meta` 增 `Agent`/`Depth`（`Parent` 已存在）。
  - `core/agent-loop` 累加 `tools.Result.Usage` 到 `TurnResult.Usage`。
- **新增包**：`plugins/provider/subagent-local`、`plugins/tool/subagent-helper`。
- **审批/控制**：`approval.Request.Details` 带父 `sessionId` + `agent`；`control-rpc` 已有 `Details.sessionId` 优先规则，只需补测试与 UI 标签。
- **文档**：`subagent.md`、`seam-api.md`、`m4.5-agent-core.md`、`milestone-status.md`、`AGENTS.md` 文档表。
- **preset**：`subagent-helper` 默认禁用，由产品 preset 显式开启（与 `agent-release` allowlist 口径一致）。
- **代码预算**：`subagent-local` / `subagent-helper` 各 ≤800 行；seam ≤400 行；超预算另写 ADR。

## 5. 回滚方式

- 从 preset 移除/禁用 `subagent-helper`（模型不再看到工具），并卸载 `subagent-local`；父会话行为不变。
- 新增的 seam/Meta 字段是增量的，旧 jsonl 与旧控制层可忽略；回滚不需要数据迁移。
- 已产生的子会话是独立 jsonl，可保留只读或按保留策略清理。

## 6. 复议条件

- 需要后台/异步子代理或真正的并行资源隔离 → 重评方案 A（独立进程/远端 backend）。
- 子代理需要与父会话共享 transcript（分支式任务）→ 引入显式 `fork` 模式，重评默认策略。
- 出现 team/workflow（多代理协作/DAG）→ 把档案从 tool 配置抽到 `core/subagent` 或新 seam，重评包布局。
- 审批归因暴露出跨会话权限问题 → 重评 `approval.Request.Details` 与 RPC `session/request_permission` 的映射。
