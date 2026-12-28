# 控制层架构（自研 RPC）

> **状态（2026-12-11）**：旧的协议已按 [ADR 0026](adr/0026-rpc-host-protocol.md) 删除，
> 自研 RPC 是**唯一**宿主协议。分层仍是五层：控制层 `seam/control`；协议适配
> `provider/control-rpc`（含 `wire` 子包）；宿主入口 `platform/host/rpc`；
> 桌面/移动客户端共用 `provider/control-rpc/client`。
> 旧的协议适配 `provider/rpcmap` / `provider/jsonrpc2` 与 `plugins/seam/rpc` 已不存在；
> 旧通讯栈的移除记录见 [seam-rpc.md](seam-rpc.md)。
>
> 关联：[seam-host.md](seam-host.md)（宿主反向能力）、[context-inject.md](context-inject.md)
> 与 [plugin-authoring.md](plugin-authoring.md) §4.1（上下文注入上报）、
> [AGENTS §2/§3](../AGENTS.md)。

## 0. 结论

分层不变，换掉的只是「信封」，不是「控制面」：

```text
ada_go 能力（agent-loop / session / tools / fs / shell）
        ↑
控制层（seam/control：hello / session.* / 权限 / control/update）
        ↑
协议适配层（provider/control-rpc）
        ↑
消息通道/编码（provider/control-rpc/wire）
        ↑
传输（stdio；宿主入口 platform/host/rpc）
```

方向是「能力 ← 控制 ← 协议 ← 编码 ← 传输」。控制层不认帧、stdio 与 JSON-RPC；
协议适配器不直接调 `agent-loop` 或具体 `fs`/`shell` provider。

**收益**（已在代码里兑现）：`seamerr` 错误码原样过线、`control.Update` 零映射直达宿主、
`session.cancel` 返回 `{cancelled}`、`session.load` 一次带回历史、`terminal/*` 按 ADR 删除。

## 1. 各层职责

| 层 | 职责 | 不负责 |
|---|---|---|
| 能力层 | `Agent.Run`、`seam/session`、`seam/tools`、`seam/fs`、`seam/shell` | 协议、连接、鉴权 |
| 控制层 | `hello`、会话创建/加载/列表、prompt、注入、取消、权限、流式更新 | 帧、握手、stdio、JSON 字段名 |
| 协议适配层 | 把线方法分发给控制层，把 `control/update` 写成事件帧，审批作为反向请求 | agent 逻辑、词表转换 |
| 消息通道/编码 | `{"v":1,...}` 帧、id 配对、取消、事件、行上限 | 会话语义 |
| 传输层 | stdio（宿主入口 `platform/host/rpc`） | 消息格式 |

## 2. 控制层契约（`seam/control`）

### 2.1 服务值与两种实现

控制层的 kernel 服务值是语言中立的 **`control.Invoker`**，不是只能由 Go 实现的强类型接口：

```go
type Invoker interface {
    Invoke(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error)
}
```

- **Go 实现**：`plugins/core/agent-control`，通过 `ctx.Provide("control", impl)` 注册；
- **TS 实现**：插件在 `apply` 里 `ctx.provide("control", { invoke(method, params) {...} })`，
  `platform/bridge` 检测到服务名 `control` 后包装成 `Invoker`；
- **同一组方法**：两种实现必须实现同一张方法表，`seam/control` 附带的契约测试是共同门禁。

### 2.2 方法集

| 方法 | 方向 | 入参 | 返回 | 说明 |
|---|---|---|---|---|
| `hello` | 宿主 → agent | `HelloRequest{clientName, extensions[], features{}}` | `HelloReply{server, version, commit, caps{tools,plugins,toolDetails,pluginDetails}, extensions}` | 取代 `initialize`；不建会话，可重复调用。version/commit 是运行时构建版本与提交（旧运行时为空），桌面 footer/能力抽屉据此核对同批 |
| `session.create` | 宿主 → agent | `CreateRequest{title, cwd?, meta?, execMode?, kind?}` | `SessionInfo` | `cwd` 经 `workspace.Locator` 映射为工作区 ID；`execMode`/`kind` 是宿主声明的模式投影（robot/agent、main/side/task），落会话 `Meta` 供 `ada:session.current()` 只读，缺省即未声明不伪造 |
| `session.load` | 宿主 → agent | `LoadRequest{sessionId, cwd?, history?}` | `SessionInfo`；`history=true` 时 `LoadReply{session, updates}` | 按 id 恢复会话；`cwd` 可重新绑定工作区 |
| `session.list` | 宿主 → agent | `{}` | `SessionInfo[]` | 按 session id 升序 |
| `session.prompt` | 宿主 → agent | `PromptRequest{sessionId, text, images?, leading?, execMode?, kind?, brief?, turnId?}` | `TurnResult{id, stopReason, text, usage?}` | 阻塞到一轮结束；流式片段走 `control/update`；模式投影加法字段逐轮刷新会话 `Meta`（`brief` 为本轮契约只读投影、限长，AGENT/无契约缺省），旧会话恢复后首轮起齐全 |
| `session.inject` | 宿主 → agent | `{sessionId, text, turnId?, idempotencyKey?}` | `{injected:true, turnId}`（同键重复为 `{injected:true, duplicate:true}`） | 向**运行中**的一轮追加 user 事件，不另起 turn；带 `turnId` 时必须等于当前 prompt 声明的宿主轮标识才落盘（落盘前复核，防迟到注入串到下一轮），带 `idempotencyKey` 时同会话同键只落一条（歧义失败重试不重复注入） |
| `session.history` | 宿主 → agent | `{sessionId}` | `Update[]` | 按 seq 升序，供回放/导出 |
| `session.cancel` | 宿主 → agent | `{sessionId}` | `CancelReply{cancelled}` | 请求语义：能区分「确实中断」与「本来没跑」 |
| `session.permission` | **agent → 宿主** | `PermissionRequest` | `PermissionDecision` | 反向请求；由 `control-rpc` 的审批人发出 |
| `session.close` | 宿主 → agent | `{sessionId}` | `{}` | 取消在跑的轮次并从控制层遗忘该会话 |
| `plugin.health` | 宿主 → agent | `PluginHealthRequest{botId?}` | `PluginHealthReply{plugins[]}` | 插件运行健康（状态/最近错误/重载次数）；hello 成功前拒绝，网关按 botId 路由 |

聚合客户端网关（如桌面 `rpc-link` 的一个出口）在以上方法上增加一层按机器人路由的约定，
普通单 agent 的 control 服务不需要实现：

| 方法/字段 | 方向 | 说明 |
|---|---|---|
| `client.bots.list` | 宿主 → 聚合网关 | 返回 `ClientBotInfo{id,name,description?,model?,workspace?}[]`；网关下所有可用的机器人 |
| `SessionInfo.BotID` | 聚合网关 → 宿主 | 非零时表示这条会话属于网关下的哪个机器人 |
| `SessionInfo.ID` | 聚合网关 ↔ 宿主 | 网关用 `control.JoinClientSessionID(botID, 自己的会话id)` 生成不透明键，会话方法传回时由 `SplitClientSessionID` 还原机器人路由；`rpc-link` 的会话id取桌面 `App.Sessions` 的数字 id，其 `RPCSessionID` 用来恢复 agent JSONL 历史 |
| `session.create` 的 `botId` | 宿主 → 聚合网关 | 新建会话要指定机器人；后续 `load/prompt/inject/cancel/close` 由聚合会话 id 路由，`control/update` 与 `session.permission` / `ask.request` 的 `sessionId` 也会同步改写 |
| `client.overview`（批 F） | 宿主 → 聚合网关 | `OverviewRequest{botId}` → `OverviewReply{botId,botName,note,inbox[],inboxUnread,inboxPending,recovery[],memory[]}` 只读总览:收件箱里程碑（最新 50 条,来源会话聚合键可点开）、断点恢复状态（state/reason/计划与写入计数/action 明示桌面恢复）、四块常驻记忆（不带桌面路径,persona 截断）。严格只读:不标记已读、不改记忆、不发起恢复（恢复涉及写入幂等与跨端一致,明示桌面一键恢复防重复续跑）;botId 缺失/机器人不在出口范围明示拒绝。网关白名单共 10 方法（`client.bots.list`、`client.overview`、`session.list/create/load/prompt/inject/cancel/close`、`plugin.health`;`hello` 为握手）,直连 agent 不实现本方法 |
| `session.create` 的 `execMode`（批 F） | 宿主 → 聚合网关 | 移动端创建前选定的对话模式 `robot`/`agent`，网关创建即定性固定（回包 `SessionInfo.execMode/kind` 确认）；空缺省按机器人默认/会话类型定性（旧客户端不变）；非法值明示拒绝且不建会话。选模式只加字段不加方法，白名单外方法一律 `EUNIMPLEMENTED` |

语义要点：

- **同一会话同一时刻只允许一轮 prompt**：第二个并发 `session.prompt` 返回 `EINVALID`，
  避免事件、取消与历史互相踩踏。
- `session.load` 的 `history=false` 保持旧形状（只返回会话）；`history=true` 一次往返拿
  `{session, updates}`，消灭「回放期无主更新」。
- `session.prompt` / `session.inject` / `session.history` 与 `session.load` 一样:
  会话不在本进程内存表时先按 id 从落盘恢复再执行。桌面进程创建的会话被聚合
  网关的另一个子进程继续时不能误报「会话不存在」。网关在移动端发送前还会
  关闭并重新 load 该会话取最新落盘状态,发送后失效桌面子进程的同会话快照,
  避免两个进程各写一份 seq。
- `session.load` 带 `cwd` 时控制层重新解析工作区并覆盖本进程内会话的 `Meta.Workspace`；
  会话正在跑 prompt 时拒绝切换，避免运行中的工具与工作区不一致。
- `session.inject` 只在 `m.cancel != nil`（有运行中的 prompt）时可用，否则返回 `EINVALID`；
  agent 在下一步 `render(sess)` 时读到这条 user 事件。带 `turnId` 的注入另核对它与当前
  prompt 的 `PromptRequest.turnId` 相等（首检+落盘前复核，核对与落盘同锁），不等返回
  `EINVALID` 不落到下一轮；带 `idempotencyKey` 的注入同会话同键只落一条，重复请求
  返回 `duplicate:true` 不重复 append（键集有界淘汰最旧）。两字段都缺省为旧口径。
- `session.prompt` 的 `leading` 在**写问题之前**落成 user 事件（`source` 以 `control.leading`
  起头），所以请求顺序是 `[历史][user(上下文)][user(问题)]`；它进会话历史、可回放，属于
  「会话事实」。每轮都要重算的派生提醒不要走这里（会随轮数堆叠），仍用 `llm/request` 注入、
  `context/injected` 只上报展示。`leading` 为空或全空白项时行为与旧请求完全一致；
  写失败整轮失败（顺序已破坏，不能静默降级）。
- `session.close` 会取消该会话正在跑的轮次并从控制层遗忘该会话；宿主在会话结束/连接回收时
  显式调用它（当前 `platform/host/rpc` 关闭连接时**不会**自动逐个 close，登记表随进程退出回收）。

### 2.3 流式更新与 `control/update`

流式片段不进 `session.prompt` 的返回值，而是发 kernel 事件 **`control/update`**：

```go
type Update struct {
    SessionID string          `json:"sessionId"`
    TurnID    string          `json:"turnId,omitempty"`
    Kind      string          `json:"kind"`
    Data      json.RawMessage `json:"data,omitempty"`
}
```

`Kind` 分两类，协议层都**零映射**转发：

| `kind` | `data` | 含义 |
|---|---|---|
| `assistant/delta` | `{text}` | assistant 正文增量（token 级） |
| `assistant/reasoning` | `{text}` | 推理/思考增量，与正文分开 |
| `tool/progress` | `{callId,text,details}` | 工具执行中的进度，状态仍是 `in_progress` |
| `usage` | `TurnUsage` | 一轮进行中的用量快照 |
| `context/injected` | `{source,text}` | agent 侧已把这段上下文并入请求（见 §5） |
| `retrospect/result` | `{action,written,reason,kinds}` | 一轮结束后的会话回顾判定；桌面落成该轮助手消息下的「回顾」行，跳过也要上报（否则界面与没启用无法区分） |
| `session/created` | `SessionInfo` | 聚合网关的会话目录变更:桌面端新建会话时推给已连接移动端(id 为聚合键),移动端插入目录不必手动刷新;不是会话事件,不进历史 |
| `report/projection`（批 F） | `ReportProjection` | 聚合网关下发的汇报投影:桌面宿主判定好的定性/待办/契约核对与验证折叠行/用量一行,移动端只读渲染不重算。移动端自己发起的轮次收尾后实时补一条;历史回放经 `LoadReply.reports[]` 一次带回（`turn` 为轮次序号,只数带模式快照的轮次消息）,桌面发起轮次移动端 turn/end 后重拉历史到达。机器人轮次完整投影,AGENT 只在轻核对异常时一条核对行、正常静默。不是会话事件,不进 agent 历史;旧客户端忽略 |
| 会话事件类型 | 原 session 事件 `data` | `assistant/message`、`tool/call`、`tool/result`、`turn/start`、`turn/end`、`step/start`、`step/end`、`compact/summary`、`error`、`plugin:plan/updated` 等 |

`control.Update.Kind` 不再有旧协议时代的 `rpcmap.controlPlaneKinds` 黑名单：
`turn/end`、`step/*`、`error` 等也原样到达宿主。宿主不认识某个 kind 时**忽略**即可，
协议层不做过滤，避免「新事件默认被丢弃」。

## 3. 协议适配层（`provider/control-rpc`）

### 3.1 线格式

一行一条 JSON，三种帧：

```text
请求   {"v":1,"id":"1","m":"session.prompt","p":{"sessionId":"s1","text":"hi"}}
响应   {"v":1,"id":"1","r":{"id":"t1","text":"..."}}
错误   {"v":1,"id":"1","e":{"code":"EINVALID","msg":"..."}}
事件   {"v":1,"ev":"update","p":{"sessionId":"s1","kind":"assistant/delta","data":{"text":"..."}}}
```

- **没有** `"jsonrpc":"2.0"`：错误码是 `seamerr` 字符串码，不是 JSON-RPC 数字码；
- `m` 必须匹配 `^[a-z][a-z0-9.]*$`；事件走独立 `ev` 字段，不复用方法名；
- 单行上限 8 MiB（`wire.MaxLine`），超限计入失败但不终止后续事件流；
- 请求 id 由发起方分配并配对；连接关闭会取消未完成请求；
- 传输错误映射成 `seamerr`（`ELIMIT` / `ECANCELED` / `EUNAVAILABLE`）。

`wire` 子包只做帧的编码、解码与校验，不做调度、不认具体方法。桌面/移动
（`provider/control-rpc/client`）与 agent 端共用同一份编解码，避免两边各写一份。

### 3.2 端点

`provider/control-rpc` 的 `Server`：

- **请求**：线方法名就是 `seam/control` 的方法常量，原样交给 `Invoker`；
- **事件**：`BindUpdates` 订阅 `control/update`，载荷就是 `control.Update`，**零映射**；
- **审批**：`BindApproval` 把该端点注册成 `approval.Approver`（名字 `control-rpc`），
  审批请求以反向 `session.permission` 发回宿主；断连、取消、未知选项一律按
  **拒绝**处理（fail-closed）。

与旧协议的三个差别：

1. **错误码不抹平**：`seamerr` 的 `EDENIED` / `ECONTEXT` / `ELIMIT` 原样过线；
2. **事件零映射**：不再有 `rpcmap` 的词表转换，宿主直接消费 `control.Update`；
3. **取消是请求**：`session.cancel` 返回 `{cancelled}`，宿主能区分「确实中断」与「本来没跑」。

## 4. 反向能力（`seam/host`，agent → 宿主）

契约在 `plugins/seam/host`（服务名 `host`，插件 id `seam-host`），实现是
`provider/control-rpc` 的 `HostAdapter` / `Asker`，接线在 `platform/host/rpc`。

| 方法 | 说明 |
|---|---|
| `fs.read` | `{sessionId,path,line,limit}` → `{text}` |
| `fs.write` | `{sessionId,path,content}` |
| `ask.request` | `ask.Request` → `ask.Answer`（`seam/ask` 的通道实现） |
| `notify` | `ask.Notification`，单向 |
| `session.permission` | 审批请求/应答（`BindApproval`） |
| `bot.*` / `bot.task.*` / `bus.*` | 普通扩展方法；`sessionId` 由适配器填入，调用方不能伪造归属（`bus` 见 `ada_chat/docs/message-bus.md`，编排见 `ada_chat/docs/orchestration.md`） |

- **能力在 `hello` 里声明**：宿主未声明的文件能力默认 `false`，调用返回
  `EUNIMPLEMENTED`（fail-closed），不静默回退；
- **扩展不再是命名空间门禁**：方法名就是普通 RPC 方法名，没有 `_ada/*` 前缀与
  `_meta.ada_chat.extensions` 白名单；
- **`terminal/*` 不存在**：ADR 0026 判定它是绕过 `shell-guard` 的第二条执行路径，
  且没有消费者；
- 路径是宿主视角的绝对路径，不接入 `seam/fs` 链；需要工作区策略的文件操作仍走 `seam/fs`。

## 5. 上下文注入：从 `llm/request` 到界面

这一节是上下文注入的现行版本。**注入与上报是两件事**：

### 5.1 注入发生在 agent 侧

注入类插件监听 `llm/request` waterfall，把内容并入请求，不写 session：

- **稳定内容**（技能清单、工具索引、工作区上下文）插在首条 `system` 之后；
- **易变内容**（记忆召回、后台结果、会话回顾、当前计划）追加到请求**末尾**。

位置按稳定性选，是因为提示词缓存是**前缀缓存**：易变段插在历史之前，每次变化都会让
整段历史重算。详见 [plugin-authoring.md](plugin-authoring.md) §4.1。

### 5.2 上报走 `control/update`，不经过 RPC 映射

注入完成后，插件用同一条控制层通道上报「模型看到了什么」：

```ts
ctx.emit("control/update", {
  sessionId: req.sessionId,
  turnId: req.turnId ?? "",
  kind: "context/injected",
  data: { source: title, text: body },
})
```

链路：

```text
注入插件（TS/Go）
  └─ ctx.emit("control/update", kind="context/injected", data={source,text})
       └─ kernel 事件 control/update
            └─ provider/control-rpc.BindUpdates（零映射）
                 └─ 线事件 {"v":1,"ev":"update","p":{...}}
                      └─ ada_chat/internal/bot/update_map.go: case control.UpdateContext
                           └─ app.NoteAgentContext → 「上下文注入 · <source>」过程行
```

关键约定：

- **只上报、不二次注入**：正文已经在这次请求里，宿主不再 `session.inject`，否则模型会
  看到两份；
- **只记录展示**：`App.NoteAgentContext` 在聊天过程区追加一行 `上下文注入 · <source>`，
  默认收起，点开看到正文；同一轮同一 `source` 重复上报时**就地更新**，不新增行；
- **没有进行中的回合就丢弃**：回放期或空闲时上报不会凭空产生过程行；
- **正文上限只是防护**：宿主侧 `maxContextReportRunes` / `MaxInjectedContextRunes` 为
  128 KiB，挡住「整文件灌进一条 Part」的失控情况；正常长度的注入正文应完整可回看，
  限高由 UI 的滚动区域负责，不靠截断数据。

**谁在上报**：

| 插件 | `source` 示例 | 状态 |
|---|---|---|
| `tool/memory-helper` | `记忆召回` | ✅ 已上报 |
| `tool/background-helper` | `后台结果` | ✅ 已上报 |
| `tool/tool-helper` | `工具索引` | ✅ 已上报 |
| `core/retrospect` | `会话回顾` | ✅ 已上报 |
| `policy/context-inject` | `工作区上下文` | ⚠️ 仍只注入、不上报（已知缺口） |

补 `context-inject` 的上报只需要在注入成功后加一次 `ctx.emit`，接口已就绪；
写作规范见 [plugin-authoring.md](plugin-authoring.md) §4.1。

## 6. 宿主入口与 preset

### 6.1 CLI：`ada rpc`

命令名 `rpc` 保留（桌面与旧脚本按它启动），但它**只跑自研 RPC**：

```powershell
ada rpc --preset examples/rpc/rpc.preset.json
```

- `platform/host/cli` 的 `cmdRPC` 装配 preset 后交给 `platform/host/rpc.ServeWithManifests`；
- 协议唯一：自研 RPC，不再有协议开关；
- `hello` 的能力清单（`tools` / `plugins` 名称 + `toolDetails` / `pluginDetails` 明细）由
  `platform/host/hostcaps` 汇总，与装配快照同源；插件明细由 `hostrpc.ServeWithManifests`
  传入的 `cli` 清单补全，工具明细来自 `seam/tools` 注册表；插件明细还带上按工具
  `source` 归属的工具名、清单 `skills` 的技能名/描述，以及插件目录的 `README.md`
  正文（最多 128 KiB）；
- stdout 只写协议帧；日志、警告、装配输出全部走 stderr，避免污染协议流；
- 会话契约（`session.load` 带 `cwd` 重绑工作区、`session.cancel` 返回值等）见 §2。

### 6.2 桌面：`ada_chat`

- 客户端与移动端共用 `provider/control-rpc/client`（typed 方法 + 事件 + 反向请求应答 +
  update/ask 载荷解析），与 agent 端共用 `provider/control-rpc/wire`；
- `internal/bot/update_map.go` 把 `control.Update` 直接映射成消息/思考/工具/计划/用量/
  上下文注入，不再经过 RPC 词表；
- 审批载荷用 `control.PermissionDecision`，反向扩展方法直接是 `bot.*` / `bot.task.*` / `bus.*`；
- 环境变量 `ADA_RPC_*`（插件目录、禁用名单、记忆/MCP 文件等）是历史命名，**不是协议
  开关**；它们只影响装配与路径。

### 6.3 preset

`examples/rpc/rpc.preset.json` 是端到端示例：`llm-replay` + `session-memory` +
`agent-loop` + `agent-control` + `tool-helper`，不依赖网络与磁盘会话；回放里带一次
`tool_find` 调用，`TestRPCServe` 用同一个 preset 跑
hello → session.create → session.cancel → session.list。

它要求 preset 显式启用 `agent-control`——**CLI 不会偷偷加插件**，产品差异仍然只来自 preset。
跨重启恢复依赖 `session-jsonl`；`session-memory` 只能恢复同进程仍打开的会话。

## 7. 验证

```powershell
go test ./plugins/seam/control ./plugins/provider/control-rpc ./plugins/core/agent-control
go test -race ./plugins/seam/control ./plugins/provider/control-rpc ./plugins/core/agent-control
go test -run TestRPCServe -v ./platform/host/cli
go test ./platform/bridge -run "TestToolIndex|TestCachePrefixStableAcrossQuestions" -v
```

- `control_test.go`：方法集、`hello`、`cancel` 返回值、`load` 带历史；
- `provider/control-rpc`：帧 golden、错误码跨线、事件投递、权限往返、反向能力；
- `TestRPCServe`：真实 `ada rpc` 进程上的 stdio 闭环；
- `platform/bridge` 的注入用例：注入位置（末尾）、`context/injected` 上报与桌面展示链路。

改线格式或方法集时，同一个提交里必须同时更新 `seam/control`、`provider/control-rpc/wire`
的 golden 与本文；**不要复活 `rpc-json` 的旧帧格式**（ADR 0018 §6）。
