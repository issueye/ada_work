# TS 插件的后台任务（background listeners）

> 目录：`ada_jsrt/jsrt`（`ctx.on` 选项、宿主接口）+ `platform/bridge`（调度、并发、超时、卸载取消）。
> 相关：[plugin-authoring.md](plugin-authoring.md) §4、[event-loop.md](event-loop.md) §5、[retrospect.md](retrospect.md) §2。

## 1. 为什么需要

两处硬约束把「事件触发的长任务」逼出了 Go：

1. 内核给单个事件监听器的默认上限是 **200ms**（`platform/kernel/event.go`，硬上限 2s）。
   一次模型调用、一次大文件扫描都超过它，监听器不能在里面等。
2. 执行层是「一次调用一次 `loop.Run`」，调用结束时遗留的定时器会被清掉
   （[event-loop.md](event-loop.md)）。TS 自己没法把工作留到调用之后。

`core/retrospect` 曾经因此被拆成两段：TS 做判定，Go 的 `retrospect-driver` 负责
「监听 → 拷贝 → 开 goroutine → 回调 TS」。每多一个这类功能，就多一个 Go 驱动。
本能力落地后 `retrospect` 已合并回单个 TS 插件（driver 删除），这是它的第一个真实用户。

本能力把这一步收进 bridge：**事件到达只做一次 JSON 拷贝，真正的工作作为后台任务
回到插件自己的 JS 运行时执行**，插件作者只写 TS。

## 2. 作者接口

```ts
export function apply(ctx) {
  ctx.on("agent/turn-end", async (payload) => {
    // 这里可以 await：模型调用、文件读写、fetch……
    // 超时/插件卸载会中断这次 JS 调用（awaited 的宿主调用会先失败）。
  }, { background: true, timeoutMs: 30_000 })
}
```

- `background`（缺省 `false`）：`true` 时事件到达不等待处理结果，监听器在后台执行。
- `timeoutMs`（缺省 30s，上限 120s）：单次任务预算；超时会中断该任务的 JS 调用并记日志。
- 取消语义：任务被取消时执行层向 JS 发中断，**不会**额外传 `AbortSignal`；宿主调用（模型/文件/网络）按调用 ctx 取消，应尽早收尾。
- 非 `background` 的 `ctx.on` 语义不变（同步等待、200ms 上限）。

## 3. 语义与边界

| 项 | 约定 |
|---|---|
| 触发 | 事件到达时把参数按 JSON 编码一次；编码失败**不派发**并记日志（监听器不影响事件链） |
| 排队 | 每个插件一条队列：默认并发 1、待处理上限 16；队列满时丢弃并记日志（不阻塞事件） |
| 执行 | 任务回到**插件自己的运行时**执行（`runCall`），与工具调用共用同一个 JS 工作协程 |
| 超时 | 任务 ctx 到期 → `Interrupt`；宿主调用（模型/文件）已按 ctx 取消，通常毫秒级收尾 |
| 失败 | 只记日志（`ctx.log` 同通道）并计数，不改变事件结果、不重试 |
| 卸载 | 插件 dispose 时取消基线 ctx：新任务不再入队，在跑的任务被中断；随后关闭运行时 |
| 顺序 | 不保证任务之间的执行顺序（并发 1 时按入队顺序） |
| 载荷 | 参数必须可 JSON 序列化；不支持传函数、channel、大 `[]byte`（沿用执行层边界） |

**已知限制（必须写清楚）**：后台任务与工具调用共用同一个 JS 工作协程，一个跑满 30s
的模型调用会把它所在插件的工具调用一起排队。因此：

- 单任务预算默认 30s、上限 120s，不要用后台任务做分钟级工作；
- 分钟级/周期性工作仍归 `sched`（Go，cron 驱动）；跨进程长任务归 `jobs`；
- 需要隔离时再引入「每个插件第二个运行时」，本期不做（见 §6）。

## 4. 与其它机制的关系

| 机制 | 触发 | 归属 | 适用 |
|---|---|---|---|
| `ctx.on(..., {background:true})` | 总线事件 | bridge | 事件触发的短后台工作（回顾、索引、通知） |
| `sched` | 定时（cron） | Go 插件 | 周期性任务、每日汇总 |
| `jobs` | 显式提交/查询 | Go 插件 | 跨进程、可恢复的长任务 |
| `ctx.tool` | 模型调用 | bridge | 同步工具（受工具超时约束） |

## 5. 实现落点

- `ada_jsrt/jsrt/runtime.go`：`Host.OnBackground`；`ctx.on(event, fn, options)` 解析
  `background`/`timeoutMs`，`background` 时转交 `OnBackground`，否则仍走 `Host.On`。
- `platform/bridge/plugin.go`：`stager.onBackground` 暂存；apply 返回后注册内核监听器
  （只做拷贝 + 入队）；`taskRunner` 负责并发、队列、超时、取消与日志；dispose 先
  `tasks.close()` 再 `rt.Close()`。
- 文档：本节 + `plugin-authoring.md` §4 + `event-loop.md` §5。
- 测试：jsrt 的选项解析与缺省回退；bridge 的「立即返回 + 后台完成 + 超时取消 + 卸载取消」。

## 6. 后续（不在本期）

1. `ctx.task(name, fn, opts)` + `ctx.dispatch(name, payload)`：给工具/服务主动安排后台任务，
   而不只由事件触发。
2. 独立运行时：后台任务在插件的第二个 `jsrt.Runtime` 里跑，避免与工具调用互相排队
   （代价是模块级状态不共享，必须走 `ctx.store`）。
3. 可观测：`plugin/task` 观察事件（开始/结束/超时/丢弃计数），供 `ada inspect` 与审计。
4. 有界重试与退避（只对显式声明 `retry` 的任务）。
