# bus-helper — 桌面宿主的消息总线

> 契约来源：`ada_chat` 的自研 RPC 扩展 `bus.*`（[message-bus.md](../../ada_chat/docs/message-bus.md)）；
> 实现是 **TS**（`plugins/tool/bus-helper/plugin.ts`），经 `ada:host.invoke` 调用宿主；
> 工具文案、参数校验、`llm/request` 拉取与渲染都在 TS。

## 1. 它解决什么

`bot_send` 只能点对点发消息；它不能表达「以后有 X 事件时告诉我」，也不能广播。
`bus-helper` 把宿主里的订阅发布中心暴露给模型；`bus_send` 是 `bot_send` 的迁移入口
（底层仍走已总线化的 `bot.send`，`bot_send` 继续保留兼容）：

| 工具 | 作用 | 宿主方法 |
|---|---|---|
| `bus_guide` | 主题、模式、注意事项；发布/订阅前先读 | 无（本地文案） |
| `bus_send` | 给另一个机器人发消息；复用已总线化的 `bot.send`，保留 `newSession`/`await` | `bot.send` |
| `bus_publish` | 发布一条消息到主题 | `bus.publish` |
| `bus_subscribe` | 订阅一个主题过滤器（可带 `where` 相等过滤与 `allowSelf`） | `bus.subscribe` |
| `bus_unsubscribe` | 取消订阅 | `bus.unsubscribe` |
| `bus_list` | 我的订阅、队列、常用主题与限额 | `bus.list` |
| `bus_drain` | 手动取走 pull 队列（正常自动注入） | `bus.drain` |

## 2. 主题与模式

- 主题：`a/b/c`，`+` 单层、`#` 末尾多层；`sys/` 宿主专属，`bot/<id>/inbox` 私有，
  `bot/<id>/outbox` 公告，`topic/*` 公共。任务事件在 `sys/bot/<leaderId>/task`，
  只有 leader 与名单成员可订阅精确主题。
- `@me` 只指调用方自己；`@session` 暂未开放。
- 交付模式：
  - `pull`（默认）：消息进订阅队列，在**下一次模型请求**末尾以 `【消息总线】` 段注入，
    不额外开一轮；可能在同一轮的下一步出现（工具循环会再发一次模型请求）。
  - `auto`：目标空闲时开一轮，忙时注入/排队；有频率上限（每订阅 3 次/分钟、
    每机器人 6 次/分钟、宿主 20 次/分钟）。事件流默认不要用。
  - `digest`：与 `pull` 共用队列；宿主每 20 秒检查一次，队列过 5 秒窗口就合并成
    一条「总线摘要」投递（目标空闲开一轮）；中途有模型请求时也可能先被 drain 取走。
- `where`：订阅时可给最多 4 对 attrs 相等过滤（如 `{status:"done"}`），缺键即不匹配；
  宿主事件里的 `botId`/`sessionId` 也能用来过滤。
- `allowSelf`：默认 false；只有显式打开才允许同会话自发自收（一般只在调试/回环时用）。
- 订阅按**会话**计配额（8 条/会话，宿主合计 64 条）：编排任务默认在新会话里跑（也可用
  `reuseSessionId` 复用旧会话），旧任务不会占掉新任务的配额；任务结束时宿主会回收该任务会话的订阅。
- `bus_list` 的「已丢弃 N」会带最近原因（`self`/`queue-full`/`expired`/`host-queue-full`），
  用于区分「自发自收被过滤」与「队列真的满了」。
- **请求-响应是手动的**：`bus_publish` 可带 `replyTo`（合法主题）与 `correlationId`（≤64）；
  收到消息的机器人把回复 publish 到 `replyTo` 并带回同一 `correlationId`。宿主只传递元数据，
  不做自动 ack、配对或重传；拉取渲染里会显示 `↩ 回复到 <topic>`。
- 宿主事件：`sys/bot/<id>/{state,retry,turn-start,turn-end,schedule}` 与任务事件
  `sys/bot/<leaderId>/task`。订阅 `sys/bot/@me/turn-end` 可以观察自己的完成摘要。

## 3. 拉取与上报

`bus-helper` 在 `llm/request` 注册一个 waterfall：

1. 先 `next(input)`，让技能/记忆等内层先改写请求；
2. 用当前请求的会话调用 `bus.drain`；空则原样返回；
3. 非空时把 `【消息总线】` 段追加到请求末尾（`ada:prompt.appendSystemSection`），
   并经 `control/update` 上报 `context/injected`，桌面显示「上下文注入 · 消息总线」；
4. 优先级 260 大于记忆召回(120)等内层注入，且注入发生在 `next` 之后，所以它是整条请求的最后一块。

```text
agent 的 llm/request
  └─ bus-helper waterfall(priority 260)
       ├─ next(input) … 内层改写（技能/记忆）
       ├─ invoke("bus.drain", {}) → 空则返回
       └─ 非空：appendSystemSection("【消息总线】") + ctx.emit(context/injected)
```

`drain` 失败（宿主忙、没有会话上下文、扩展未声明）只记日志并放行，不能因为总线
让模型请求失败。注意：`ada:host.invoke` 在 waterfall 里没有工具调用，
`platform/bridge` 的 `hostRPCInvoke` 会改用 `session.WithSession` 挂上来的 ctx 会话；
脚本仍然不能自带 `sessionId`。

## 4. 失败与边界

| 情况 | 行为 |
|---|---|
| 宿主没有声明 `bus` 扩展 | 工具 `StatusDenied`，不发请求；waterfall 仍会尝试 drain，失败后放过 |
| 宿主返回 `EINVALID`/`ELIMIT`/`ERATELIMIT`/`EDENIED` | 工具映射成 `error`/`denied`，正文带原因 |
| `bus.drain` 超时（宿主 UI 线程 500ms 未响应） | 本次不注入，队列保留，下一次请求再取 |
| 队列为空 | 不注入、不上报，界面不会出现空的过程行 |
| 同主题重复订阅 | 宿主拒绝（两种模式同时存在会让同一条消息投两次） |
| 订阅数量/正文/频率超限 | 宿主拒绝；模型需要先 `bus_list` 看队列与限额 |

## 5. 启用与验证

`examples/rpc/rpc.preset.json` 与发布包 `rpc-release.preset.json` 启用它；
`agent-release` 不启用（没有桌面宿主，调用会 `EUNIMPLEMENTED`）。

```powershell
go test ./platform/bridge -run 'TestTSBusHelper'
go test ./platform/bridge -run 'TestHostRPCInvoke'
go run ./cmd/ada plan --preset examples/rpc/rpc.preset.json
```

桌面侧契约与已知边界见 [../../ada_chat/docs/message-bus.md](../../ada_chat/docs/message-bus.md)。
