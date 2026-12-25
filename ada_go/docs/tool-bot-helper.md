# bot-helper — 桌面宿主的机器人操作

> 契约来源：[seam-host.md](seam-host.md) 的宿主反向能力、`ada_chat` 的 RPC 客户端。
> 本页记录已实现的 `bot_list` / `bot_send` / `bot_read` / `bot_add` / `bot_update` / `bot_wake`、身份归属与安全边界。
>
> **迁移提示**：P2 起 `bus-helper` 提供 `bus_send`（底层复用已总线化的 `bot.send`），
> 新会话优先用它；`bot_send` 保留兼容，未移除。
>
> 实现：**TS**（`plugins/tool/bot-helper/plugin.ts`），通过 `ada:host.invoke` 调用宿主的 `bot/*`；
> 不再有 Go 实现。工具文案、参数校验与结果格式化都在 TS，宿主只做身份/权限/落盘。

## 1. 它解决什么

`ada` 进程（agent）默认只认识自己的工作区；它不知道桌面宿主里还有哪些机器人，
也不能给别的机器人发消息。`bot-helper` 通过宿主反向能力（`ada:host.invoke` → 自研 RPC）
把这几件事暴露给模型：

| 工具 | 作用 | 宿主方法 |
|---|---|---|
| `bot_list` | 列出机器人：id、名字、描述、工作目录、权限、模型、思考等级、运行状态、当前标记 | `bot.list` |
| `bot_send` | 以**当前会话所属机器人**的身份给目标机器人发一条消息 | `bot.send` |
| `bot_read` | 读取目标机器人最近一条会话的末尾消息，用于查看回复 | `bot.read` |
| `context_find` | 在会话历史里跨机器人检索关键词 | `bot.search` |
| `bot_add` | 新建一个机器人并启动它 | `bot.add` |
| `bot_update` | 修改一个机器人的名称、介绍、提示词、工作目录、权限、模型或思考等级 | `bot.update` |
| `bot_wake` | 主动唤醒另一个机器人:把消息送进它的会话并开始一轮 | `bot.wake` |

`bot_send` 不等待回复：目标机器人如果空闲就立刻开始一轮；如果正在生成，消息会作为
「上下文注入」直接插入目标当前回合（不弹窗、不排队），由 agent 在下一步读取。
只有目标没有运行中的可注入回合、或 agent 不支持 `session/inject` 时才退回待发送队列。
`bot_read` 让发送方可以再次调用、查看对方的回复；消息只读，不会改变目标会话状态。

## 2. 身份与目标
- **发送方不能由模型指定**：`bot.send` 的 `sessionId` 由控制连接绑定，宿主据此找到
  发起这一轮的机器人；模型只能选 `to`（目标 id 或唯一名字），不能冒充别的机器人。
- `to` 先按整数 id 解析，再按名字（忽略大小写、要求唯一）解析；重名时要求改用 id。
- 不允许发给自己；正文上限 8000 字符；空白消息直接拒绝。
- 目标会话默认复用最近一条未归档会话；`newSession: true` 时强制新建，适合把跨机器人
  协作与目标机器人自己的对话分开。没有会话时自动新建。
- 消息正文带 `【来自 X】` 前缀，让目标机器人看到来源，也让界面能区分普通用户消息。
- `bot_read` 默认读目标最近一条会话的 10 条（最多 50 条）；传入 `targetSessionId`
  可读取 `bot_send` 返回的那条会话，避免目标机器人之后又开了新会话。会话必须属于
  目标机器人；没有会话时返回空列表。它读取的是目标机器人的会话内容，只应在同一
  桌面用户的机器人之间使用。

## 2.1 新建机器人（`bot_add`）

输入只包含资料：`name`（必填）、`workspace`、`permission`、`model`、`thinking`、`instruction`、
`description`、`template`（角色模板 key，可选，先用 `bot_template_list` 查）、
`orchestration` / `role`（可选，见下表）。id 由宿主分配，**环境变量不能经工具写入**（里面可能是
API key，只由用户在界面里填）。宿主按下面的规则收口：

| 规则 | 原因 |
|---|---|
| 权限档位不能高于发起方（仅可查看 < 工作区修改 < 完全权限） | 模型不能借「新建机器人」绕过自己的沙箱档位 |
| 工作目录为空时用发起方的工作目录 | 新机器人通常和发起方同目录，可直接共享进程 |
| 名字不能与已有机器人重名（忽略大小写） | `bot_send`/`bot_read` 用名字寻址，重名会让目标不唯一 |
| 机器人总数上限 20（只约束 agent 新建） | 防止一个循环里的 agent 无限拉起子进程 |
| 工作目录必须是已存在的绝对路径，否则拒绝 | 相对路径会按宿主自己的 cwd 解析，与机器人工作目录无关 |
| `orchestration: true` 时新机器人直接加进**调用方自己的编排名单**，`role` 是它在名单里的角色；调用方必须已有编排（先 `bot_task_create`），常驻工作目录默认取编排基准、可另指定 `workspace` | 名单归 leader 管，不能替别的 leader 扩编；编排口径见 `ada_chat/docs/orchestration.md` |

新机器人会立刻启动：与发起方同工作目录且同模型、同思考等级、同权限、同环境时，`InstanceKey` 相同，
宿主把新机器人加进已有进程实例；否则另起一个 `ada` 进程。权限默认工作区修改；`thinking` 为空时
跟随该模型在供应商设置里的思考等级。

## 2.2 修改机器人（`bot_update`）

`to` 是目标 id 或唯一名字，其余字段都是可选的：**只改传了的字段**，没传的保持原值；
显式空串表示清空（介绍、提示词、模型、思考等级可以清空；名字、工作目录、权限不能清空）。
宿主按下面的规则收口：

| 规则 | 原因 |
|---|---|
| 权限档位不能高于发起方 | 与 `bot_add` 同一条门禁，不能借修改别人提权 |
| 不能改自己的**工作目录/权限/模型/思考等级** | 这些是进程级配置，改它要重启承载当前这一轮的进程，回答会当场中断；改自己的名字/介绍/提示词可以 |
| 名字不能与其它机器人重名 | `bot_send`/`bot_read` 用名字寻址，重名会让目标不唯一 |
| 工作目录必须是已存在的绝对路径 | 相对路径会按宿主自己的 cwd 解析，与机器人工作目录无关 |
| 至少要给一个字段 | 空请求不该白白触发一次落盘 |
| 工作目录/权限/模型/思考等级真的变了才重启 | 目标正在运行时，`UpdateBot` 先停进程再按新配置启动；名称与介绍立即生效，系统提示词等进程级配置在下一次启动生效 |

`bot_update` 返回更新后的机器人快照（与 `bot_list` 同构），模型可以据此确认结果。

## 2.3 等待唤醒与主动唤醒（`bot_wake`）

跨机器人协作有两种「叫醒对方」的方式，它们不是同一件事：

| 模式 | 发起 | 触发 | 语义 |
|---|---|---|---|
| 等待唤醒 | `bot_send { await: true, note? }` | 目标这一轮完成/失败/被停止时由宿主投递 | A 交任务给 B 后可以先结束这一轮;B 完成后结果摘要送回 A 的会话并开始一轮 |
| 主动唤醒 | `bot_wake { to, text?, targetSessionId? }` | 发起方随时调用 | B 直接把消息送进 A 的会话并开始一轮;A 忙则排队 |

宿主强制:

- 一条「发起会话 → 目标会话」只允许一条等待;重复登记、直接互相等待都拒绝。
- 每个机器人最多 5 条等待,整个工作台最多 50 条。
- 等待 30 分钟超时:宿主给发起方投一条「等待唤醒超时」,不会永远显示等待。
- 发起方会话被删除/归档、任一机器人被删除时,相关等待作废。
- 唤醒消息前缀是 `【A 唤醒】` / `【B 已完成】`,在会话里可见,不做隐式旁路。
- `bot_wake` 不能唤醒自己;目标会话必须属于目标机器人且不能已归档。

`bot_list` 会带 `waitingFor`(正在等哪些机器人),列表文本显示「等待唤醒:…」。

## 2.4 跨会话检索（`context_find`）

`bot_read` 只看「目标机器人最近一条会话的末尾几条」;要在整个工作台里找「之前谁提过这件事」用
`context_find`。

| 参数 | 作用 |
|---|---|
| `query` | 大小写不敏感的子串；最多 200 字符。与 `role` 至少给一个；只给 `role` 时列出该角色下的全部内容 |
| `to` | 只搜这个机器人（id 或唯一名字）；不传搜全部机器人 |
| `targetSessionId` | 只搜这一条会话；不传搜该机器人所有会话 |
| `role` | `user`（用户发送的全部内容）/ `assistant`（助手正文）/ `reasoning`（思考）/ `tool`（工具调用与结果）/ `context`（上下文注入）/ `all`；不传=全部 |
| `limit` | 命中上限，默认 20、最多 50 |
| `includeArchived` | 连归档会话一起搜，默认 `false` |

宿主行为：

- 只读会话快照，不改任何状态；身份仍由 `sessionId` 的控制连接绑定确定；
- 命中按**时间倒序**返回（先排序再截断，最近的不会因为截断丢掉）；
- 返回机器人、会话（含标题）、消息 id、角色、时间与**命中片段**（前后各 80 字符，空白折叠，最长 400）；
- 扫描上限 20000 条消息；超出时 `truncated=true`，提示调用方用 `to` / `targetSessionId` / `role` / `limit` 收窄。

典型用法：

```text
context_find { "query": "SQLite", "role": "assistant", "limit": 10 }
context_find { "role": "user", "limit": 20 }              # 所有用户发送内容
context_find { "query": "docs/tech", "role": "tool" }     # 只在工具结果里找
context_find { "query": "骨架", "to": "高级编码助手", "includeArchived": true }
```

## 3. 能力与失败语义

```text
没有宿主控制连接         → StatusDenied(控制连接不可用)
宿主没声明 bot 扩展      → StatusDenied(宿主没有声明 bot 扩展)
宿主返回 EUNIMPLEMENTED  → StatusDenied
参数/目标/正文错误        → StatusError
```

工具只有在 preset 里启用 `bot-helper` 且宿主是 `ada_chat` 时才有意义。其他宿主
（无 `bot/*` 方法的客户端）调用会得到 `EUNIMPLEMENTED`，不会回退到文件或 shell。

## 4. 宿主扩展协议（自研 RPC）

宿主在 `hello` 的 `extensions` 里声明 `bot`（`platform/host/rpc` 把它回填到反向能力适配器）；
方法名就是普通 RPC 方法，`sessionId` 由适配器统一填入，调用方不能自带：

```text
bot.list  {}                                  → { "bots": [ {id,name,description,workspace,permission,model,state,self,waitingFor?} ] }
bot.send  {to,text,newSession?,await?,note?}   → { "to": {id,name,...}, "sessionId": 9, "queued": false, "waiting": true }
bot.read  {to,targetSessionId?,limit?}         → { "to": {...}, "sessionId": 9, "messages": [ {role,text,streaming} ] }
bot.search {query,to?,targetSessionId?,role?,limit?,includeArchived?}
                                                → { "query": "...", "total": 3, "scanned": 40, "truncated": false,
                                                    "hits": [ {botId,botName,sessionId,sessionTitle?,messageId,role,at?,snippet,leaderId?,taskId?} ] }
bot.add   {name,workspace?,permission?,model?,thinking?,instruction?,description?,orchestration?,role?,template?} → { "bot": {id,name,workspace,permission,state} }
bot.update {to,name?,description?,instruction?,workspace?,permission?,model?} → { "bot": {id,name,workspace,permission,state} }
bot.wake  {to,text?,targetSessionId?}          → { "to": {...}, "sessionId": 9, "queued": false }
```

`bot.add` / `bot.update` 的错误（重名、越权、目录不存在、相对路径、改自己的进程级配置、
超过上限、空字段）以 RPC 错误帧 `{"v":1,"id":"1","e":{"code":"EINVALID","msg":"..."}}` 返回，工具层映射成
`StatusError`；它不会被静默忽略，也不会退化成「先建一个再改名」之类的旁路。

`seam/host` 的 `HostInvoker.Invoke` 把 `sessionId` 由适配器填入，调用方不能伪造归属；
扩展方法名就是普通 RPC 方法（`bot.*` / `bot.task.*`），没有旧协议时代的命名空间白名单。
标准能力（fs/ask）仍走各自的强类型方法与能力位，不经过这条通道。

## 5. 启用与验证

`examples/rpc/rpc.preset.json` 与发布包的 `rpc-release.preset.json` 已启用它；
`agent-release` 不启用（非桌面场景没有 bot 扩展）。

```powershell
go test ./platform/bridge -run 'TestTSBotHelper'
go test ./plugins/provider/control-rpc ./plugins/seam/host
go run ./cmd/ada plan --preset examples/rpc/rpc.preset.json
```

`context_find` 是只读的 `bot.search`，不需要额外能力位；宿主侧实现在
`ada_chat/internal/app/bot_context.go`，测试在 `bot_context_test.go` 与
`internal/bot/bot_search_test.go`。

> `bot-helper` 是 TS 插件，测试在 `platform/bridge`（从清单编译 `plugin.ts`），不再有
> `plugins/tool/bot-helper/*_test.go`。
