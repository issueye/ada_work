# tool-subagent-helper — 子代理委派工具

> 设计：[subagent.md](subagent.md)；执行边界：[ADR 0021](adr/0021-subagent-execution.md)。
> 插件 id `subagent-helper`，TS 实现（委派走 `ada:subagent`），`inject: tools + subagent`。

## 1. 它解决什么

父 agent 可以把一段独立工作交给子代理：子代理有自己的 session、系统提示、工具范围、
模型与超时；父只拿到摘要，`details` 里另带只读 transcript 给宿主抽屉查看（不进模型上下文）。

它不是「第二个 agent-loop」：执行由 `provider/subagent-local` 用 `core/agent-loop.RunScoped`
跑一轮；工具范围在 `seam/tools` 的逐轮 Scope 内强制，caps/workspace/sandbox/approval 照旧。

## 2. 工具

| 工具 | 参数 | 返回 |
|---|---|---|
| `subagent` | `description`（必填，一句话任务名）、`prompt`（必填，子代理看不到父对话）、`agent`（档案名，缺省 defaultAgent）、`context`（可选补充数据）、`childSessionId`（可选，续派既有子会话带上下文继续）、`async`（可选，异步派发，见下） | 状态 + 摘要 + `details.subagent`（childSessionId/agent/model/steps/toolCalls/usage/truncated/**transcript**） |

- `Status`：`ok` / `denied` / `timeout` / `error` / `stopped`（单独停止/取消，批3）；失败仍回给模型。
- **异步派发（批3）**：`async=true` 时宿主登记活跃运行后立即返回 `status=running` + 句柄
  （`details.subagent.async/handle`，句柄以工具调用 id 为基底唯一化——调用 id 跨步/跨轮可重复，宿主 steer/stop 认 details.handle 不认卡片 id），子代理后台运行、父轮可收尾释放会话；
  进度快照与完成回送（`final=true` 的最终 details，含结论/用量/transcript）经同一进度事件
  送达，父轮已结束也送。未显式给 `async` 时机器人模式（`ada:session.current().execMode=robot`）
  默认异步、AGENT/读不到模式保守同步；强依赖当轮结果时显式 `async=false`。异步用量不计入
  派发轮，完成时归子代理卡片/收件箱。并行写同一工作区无锁保护：已有后台子代理时句柄
  结果明示写冲突提醒，写集不重叠才并行。
- **运行中通道（批3）**：同步/异步运行都登记进 `seam/subagent` 活跃注册表（进程内，
  重启即空、不冒充运行中）。控制层 `subagent.steer`（handleId/childSessionId + text →
  `delivered` 已写入子会话下一步读到 / `queued` 排队期排入待子会话建好后写入；已结束
  明示拒绝）、`subagent.stop`（单独停一条，不连带父轮）、`subagent.list`（活跃清单）。
  排队期 steer 先于任务文本落子会话，以「【用户补充/纠正】」标记区分。
- 超时/失败且没有最终正文时，摘要从回放的最后一条助手正文（或最后一次工具结果）回退，并标注「运行未完成」；此时 `details.subagent.transcript` 仍会保留，父代理可基于已完成部分继续。
- 结果文本按 `resultMaxChars`（默认 8192 runes）截断，超出提示子会话 id。
- `transcript` 是只读回放（≤256 条/128K runes、单条 ≤8K），只给桌面抽屉查看，不进模型上下文；超出时保留最近记录并在开头标出省略，桌面点「查看子会话」打开右侧抽屉，底部输入框可继续发消息给该 subagent 续聊（按落盘档案范围续跑）。
- 运行中 `subagent-helper` 经 `tools.Registry.ReportProgress` 发 `status=running` 的实时快照（≤64 条/48K runes）：开始事件、每一步、流式发言、工具调用与结果。RPC 客户端据此在工具卡片上实时展开，不必等结果。
  快照是**滑动窗口**：首条任务说明固定保留且不计入字符预算，其余记录超预算时从最早的一条开始丢，最新一步永远进得来；单条正文 ≤8K runes、参数 ≤2K runes。窗口不能写成「放不下就不收」——那样早期几条大工具结果会吃满预算，抽屉停在最初几步，看起来就是「子代理没有实时更新」。
- 工具自身超时默认 1860 秒（`maxTimeoutSeconds` 可调，上限 31 分钟）；子代理默认超时 1800 秒、步数上限 120，只作防失控兜底，分析类长任务不强限（档案 `maxSteps` 负数不限）。步数/超时到限回阶段结论,父轮结果附收敛提示。阶段结论走结构化字段（批 4）：`seam/subagent` Result 的 `stageConclusion`/`limited` 透传进工具 `details.subagent`，宿主汇报优先读它；`【阶段结论】` 文本标记只为模型可读保留、旧记录兜底，是退役口径。
- 使用说明（`injectPrompt`，默认开启）注册成 `prompts` 引擎的一个 section（`ada:prompt.section`，Order 30），而不是 `llm/request` waterfall：子代理运行期间同一 JS 运行时正忙，waterfall 会撞上监听上限。

## 3. 配置（preset 数据）

```json
{
  "subagent-helper": {
    "defaultAgent": "explore",
    "resultMaxChars": 8192,
    "backend": "",
    "injectPrompt": true,
    "prompt": "",
    "agents": {
      "explore": {
        "description": "只读探索",
        "prompt": "你是只读探索子代理……",
        "model": "fast",
        "timeoutSeconds": 600,
        "tools": {"allow": ["read_file", "search_files", "list_dir"]}
      }
    }
  }
}
```

- `injectPrompt`（缺省 `true`）：把「什么时候用、怎么用 subagent、可用档案」注册成
  `prompts` 的 `subagent` section（Order 30），随插件启停自动卸载；`false` 关闭。
- `prompt` 为空时按档案自动生成默认说明（含 `description`、默认档案、prompt 要自包含等）；
  非空时用它整体覆盖默认正文。
- `tools.allow` 为空表示父可见集合；`deny` 优先；父集合之外的永远不可见。
- 档案里未知的 allow 工具名在调用时返回 `StatusError`（fail-closed，不静默忽略）。
- `model` 为空 = preset 默认模型（通常与父一致）；步数上限默认 120（防失控兜底），档案 `maxSteps` 可配、负数不限。
- 子代理默认不能再开子代理：`subagent` 永远进入子范围 `Deny`；`maxDepth` 由后端兜底。

## 4. 失败语义

| 情况 | 结果 |
|---|---|
| 没有父会话 ctx | `StatusDenied`，不创建子会话 |
| 未知档案 / prompt 为空 / 参数非法 | `StatusError`，不执行 |
| 档案 allow 引用父不可见工具 | `StatusError`，不执行 |
| 子代理深度超上限 | `StatusDenied`（后端） |
| 子超时/取消 | `StatusTimeout`，返回已生成的部分摘要；没有最终正文时从回放取最后一条助手正文/工具结果，`details.transcript` 仍保留 |
| 子模型/工具报错 | `StatusError`，摘要带简短原因（技术错误留在 details），子会话 id 与回放仍返回 |

## 5. 验证

```powershell
go test ./platform/bridge -run TestJSSubagent -v
go test ./plugins/provider/subagent-local
go test ./plugins/core/agent-control ./plugins/provider/control-rpc
go run ./cmd/ada agent --preset examples/subagent/subagent.preset.json -message "查 foo"
```

实现是 TS（[plugin.ts](../plugins/tool/subagent-helper/plugin.ts)）：档案选择、提示词与
结果格式化在脚本里；父会话/轮次、工具范围求交、运行期进度与 `subagent.Result`
由宿主 `ada:subagent.run` 完成。运行期链路：
`subagent-local` 订阅子会话事件与 `agent/delta` → `Request.OnUpdate`
→ 宿主聚合快照 → `tools/progress` → `agent-control` 的
`control.Update{Kind:tool/progress}` → 自研 RPC 的 `ev:"update"` → 桌面工具卡片。
子会话续聊已落地（父续派 `childSessionId` + 桌面抽屉直发）；后台/嵌套边界见 [subagent.md](subagent.md) §14。
