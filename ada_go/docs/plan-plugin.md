# core/plan — 会话级计划

> 契约：[seam/plan](../plugins/seam/plan/plan.go)；实现：[plugins/core/plan/plugin.ts](../plugins/core/plan/plugin.ts)（TS）；
> 控制层与桌面映射见 [rpc-control-layers.md](rpc-control-layers.md)。

## 1. 它是什么

`core/plan` 给每个会话一份可演进的计划：步骤、状态（`pending` / `in_progress` / `completed`）、
优先级（`high` / `medium` / `low`）。模型通过工具创建与更新，下一轮请求里会自动看到
最新计划；桌面宿主通过 `control/update` 的 `plugin:plan/updated` 收到同一份内容。

**计划不是内存状态**：每次变更都写成一条 session 事件：

```text
type: plugin:plan/updated
data: {"title":"...","steps":[{"content":"...","status":"pending","priority":"high"}]}
ignorable: true
```

因此它随 session 一起持久化、随 fork 复制、随 `session/load` 回放，不依赖任何进程内 map。

## 2. 工具

| 工具 | 参数 | 说明 |
|---|---|---|
| `plan_set` | `title?`、`steps[{id?,content,status?,priority?,acceptance?,evidence?,briefRefs?}]` | 创建或整体替换计划;`briefRefs` 关联任务契约条目 id(如 `A1`/`D1`),带 `briefRefs` 时 `acceptance` 可省略(验收以契约条目为准);步 `id` 可省略,宿主按内容继承上一版同一步 id 或补稳定 id(`s1`/`s2`…),新步不复用已删步 id |
| `plan_update` | `id?` 或 `index`（1 开始）、`status`、`evidence?` | 更新某一步,给了 `id` 按稳定 id 定位(重排后仍准);完成时带证据 |
| `plan_show` | 无 | 查看当前计划 |
| `brief_amend` | `section`（deliverable/acceptance）、`text`、`supersedes?`、`reason` | 修订本轮任务契约（append-only）：只能新增条目或以新条目 supersede 同段现行条目，不能删改已有验收；返回新条目 id 供 plan `briefRefs` 改关联，汇报明示修订；无契约（AGENT）报错。实现经 `ada:brief.amendBrief`（独立命名空间，清单 host 须声明 `brief` 并经同意面）写 `plugin:brief/amended` 事件，宿主复核落契约真相 |

约束：最多 50 步、每步内容 ≤ 200 字符、标题 ≤ 100 字符、`briefRefs` 每步最多 8 个且须为 `D/A+数字` 形态(大写去重,形态不对报错);步 `id` 须为 1-32 位字母/数字/`-`/`_` 且唯一(重复报错不静默覆盖);空状态补 `pending`，
空优先级补 `medium`；`plan_update` 的越界 index、不存在的 id 与非法 status 都返回工具错误。旧计划事件无步 id 照常解码,下一次 `plan_set`/`plan_update` 时按位置隐含 id 继承补号,不改落盘格式。

工具只能由 agent-loop 调用：`ada:plan` 从调用 ctx 取会话（`session.FromContext`），
没有会话上下文时直接拒绝，不猜会话。TS 实现不再检查 `CallInfo.SessionID`
（脚本拿不到调用元数据）：会话始终来自工具调用的 ctx，agent-loop 不会给出不一致的组合。

## 3. 模型如何看到计划

plan 插件经 `llm/request` waterfall（优先级登记 125，见 seam/llm
登记表）把**最新**计划作为一条 user 消息**追加到请求末尾**
（下沉批C：原 `agent-loop.render` 尾段迁入，循环不再认 plan 事件；
文案/位置/角色与迁移前逐字等价）：

```text
# 当前计划: 发布
1. [x] 写代码 (high) | id: s1
2. [~] 跑测试 | id: s2
```

这样每轮请求都带着当前计划，但不会因为历史里多次 `plan_set` 而重复刷屏。
放在末尾还保住了前缀缓存：计划会被 `plan_update` 改写，而「最后一条 user」每轮都换人——
插在它前面等于每轮开始都把上一轮整段对话重算；放末尾后，计划变化只废掉它自己这一小块，
前面的 system、工具索引与整段历史继续命中。
计划不受 compaction 边界影响：注入经 `ada:plan.get()` 读事件流最新计划
（waterfall ctx 带会话，已实测可用），即使计划早于压缩边界仍注入，
否则压缩后模型会忘记仍在执行的计划。槽位 125 高于 memory 召回（120）：
计划段是 user 角色，排在召回内层会被召回 query 当成用户原话
（迁移前 render 段在 waterfall 之前确实如此）；低于 dispatch/budget/
background/bus，易变提醒段仍更贴请求尾。Source 校验不随迁：
`seam/plan` 共享 helper（`IsEvent`/`DecodeEvent`/`Latest`）是唯一判定，
`ada:plan` 宿主实现、completion-audit、subagent-local 三处读取合一，
伪造来源事件不进注入。plan 插件缺失/停用时工具与尾注入一并失去，
宿主降级登记（order 60）明示，未知不断言。

## 4. 控制层映射

计划事件是普通 session 事件，`agent-control` 把它投影成 `control.Update` 时**不改形状**：

```text
plugin:plan/updated 会话事件
  └─ control.Update{SessionID, TurnID, Kind:"plugin:plan/updated", Data:<原 payload>}
       └─ provider/control-rpc：{"v":1,"ev":"update","p":{...}}（零映射）
            └─ ada_chat/internal/bot/update_map.go: case planseam.EventUpdated
                 └─ planTodo → app.BotTodo（任务面板）
```

实时执行与 `session.load(history=true)` 回放走同一份 `control.Update`：回放时
`LoadReply.updates` 里同样带 `plugin:plan/updated`，宿主不需要第二套解析。
不再有 RPC 的 `plan` / `entries` 形状转换（`control-rpc`/`rpcmap` 已按 ADR 0026 删除）。

## 5. 接入方式

- `plan` 已注册为 builtin；
- preset 里显式启用（`plugins/core/plan`，或 preset 的 `enable` 里写上 `plan`）；
- 与桌面/CLI 一起用时不需要额外配置：计划事件经控制层进入 `control/update`，
  宿主按 `plugin:plan/updated` 更新任务面板；
- TS 插件可 `import { get, set, update } from "ada:plan"` 读写当前会话计划，
  但必须在有会话上下文的工具调用里使用（见 §8）：

```ts
import { get, set, update } from "ada:plan"

export function apply(ctx: any) {
  ctx.tool({ name: "plan_demo", input: { type: "object" } }, () => {
    set({ title: "TS", steps: [{ content: "第一步" }, { content: "第二步" }] })
    update(1, "completed")
    return JSON.stringify(get())
  })
}
```

## 6. 会话上下文

`seam/session` 新增：

```go
ctx = session.WithSession(ctx, sess)
sess, ok := session.FromContext(ctx)
```

agent-loop 在 `Run` 开始时注入；作用域是一次 Run，不是跨会话索引。
这是给 Go 工具/策略写控制面事件用的；TS 脚本拿不到原始 session 对象，计划相关的
读写统一走 `ada:plan`（宿主按调用 ctx 解析会话），见 [bridge-session-store.md](bridge-session-store.md)。

## 7. 测试

```powershell
go test ./platform/bridge -run "TestJSPlanTools|TestJSPlanModule" -v
go test ./platform/bridge -run "TestPlanInjectedAtTail|TestPlanSurvivesCompactionBoundary|TestConsecutiveRequestsPrefixByteStable|TestPlanForgedSourceNotInjected|TestPlanMissingPluginDegrades"
go test ./plugins/core/agent-control -run "TestGoControlLoadWithHistory|TestGoControlHistory"
go test ./platform/host/cli -run TestRPCServe
cd ../ada_chat; go test ./internal/bot -run TestRPCUpdateUsageContextPlan
```

- `plan_set/update/show` 与事件落盘、越界/非法参数、缺失会话上下文（TS 实现在 bridge 测试里）；
- 注入位置（user 消息在请求末尾、最后一条用户消息之后）、只注入最新一份、压缩边界存活、前缀字节稳定、伪造 Source 不注入、插件缺失降级不注入；
- `plugin:plan/updated` 经 `control.Update` 与 RPC 事件到桌面任务面板的映射；
- `TestRPCServe` 覆盖真实 `ada rpc` 进程上的 hello / session.create / session.cancel / session.list 闭环。

## 8. 边界

- 只保留最新计划；历史计划事件仍在 session 里，但不会全部注入请求。
- 没有自动推断步骤完成（例如工具成功 ≠ 步骤完成），状态由模型显式更新。
- 计划是会话级，不跨会话共享；需要跨会话保留的事项请写入项目文件或由宿主任务域持久化。
- TS 通过 `ada:plan` 读写计划，通过 `ada:brief.amendBrief` 修订契约
  （独立命名空间，清单 host 声明 `plan`/`brief`，不再声明 `session`；
  会话事件读取见 [bridge-session-store.md](bridge-session-store.md)）。
