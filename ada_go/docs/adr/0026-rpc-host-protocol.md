# ADR 0026：自研 RPC 是唯一宿主协议

- 状态：**已接受**（2026-12-08；S0–S5 已落地）
- 日期：2026-12-08
- 复议日期：2027-03-31
- 相关：AGENTS §5.1/§5.3、[ADR 0018](0018-remove-rpc-stack.md)、
  [ADR 0025](0025-ipc-jsonrpc-consolidation.md)、
  [rpc-control-layers.md](../rpc-control-layers.md)

## 1. 背景

宿主（`ada_chat` 桌面、`ada rpc` CLI）与 agent 之间只需要一条控制通道：
宿主要求 agent 建会话、发 prompt、注入上下文、取消、审批；agent 要回传流式更新、
工具进度、用量，以及反向请求宿主能力（bot/team/ask/fs）。

控制面已经在 `plugins/seam/control` 里定义清楚：方法集是 `hello`、`session.*`、
`control.Update` 的 kind 是 `assistant/delta`、`tool/progress`、`usage`、
`context/injected`。旧通讯栈（`seam/rpc` + `rpc-*`）已被 ADR 0018 移除，项目曾经短暂
依赖过另一套宿主协议，但它的信封与控制面并不匹配：

| 旧协议强加的东西 | 实际代价 |
|---|---|
| prompt 内容块模型 | 类型分发 + 拒绝未实现块 |
| initialize 能力树 | 两边各一套 struct |
| 嵌套 session/update 信封 | 映射层拍平再包起来 |
| plan/tool_call 三段枚举 | 词表转换，宿主再转回 `app.ToolEvent` |
| session/load 回放 = 一串无主 update | 回放期没有 binding，更新全丢 |
| session/cancel 只能是通知 | 取消拿不到错误/确认 |
| 数字错误码 | `seamerr` 错误码跨进程被抹平 |

结论：真正该换的是**信封**，不是控制面。

## 2. 决策

### 2.1 线格式

```text
帧：一行一条 JSON（换行分帧），单行上限 8 MiB
request   {"v":1,"id":"c-1","m":"session.prompt","p":{…}}
response  {"v":1,"id":"c-1","r":{…}}   或   {"v":1,"id":"c-1","e":{"code":"ELIMIT","msg":"…"}}
event     {"v":1,"ev":"update","p":{…}}          ← 单向，无 id
```

三个决策点：

1. `e.code` 用 `seamerr` 字符串码（`EINVALID`/`EDENIED`/`EAUTH`/`ECONTEXT`/`ELIMIT`…），
   不用数字；跨进程原样传递，不做数字码映射。
2. 不加 `"jsonrpc":"2.0"`，也不复活已删除的 `rpc-json` 帧格式（ADR 0018 §6 允许
   「另立 ADR 设计新通讯 seam」，本 ADR 即那一条）。
3. 事件走独立的 `ev` 字段，不复用 `m`：取消是普通请求，靠有无 `id` 区分方法/通知的写法不再出现。

### 2.2 方法集（直接映射 `seam/control`）

| 线方法 | 参数 | 返回 | 对应 |
|---|---|---|---|
| `hello` | `{clientName, extensions[], features{}}` | `{server, version, caps{tools[],plugins[]}, extensions[]}` | 取代 initialize |
| `session.create` | `{title, cwd, meta}` | `SessionInfo` | `MethodSessionCreate` |
| `session.load` | `{sessionId, cwd?}` | `{session, updates[]}` | `MethodSessionLoad` + `History` 合并 |
| `session.list` | `{}` | `[SessionInfo]` | `MethodSessionList` |
| `session.prompt` | `{sessionId, text, images[]}` | `TurnResult` | `MethodSessionPrompt` |
| `session.inject` | `{sessionId, text}` | `{}` | `MethodSessionInject` |
| `session.cancel` | `{sessionId}` | `{cancelled: bool}` | `MethodSessionCancel`（请求） |
| `session.close` | `{sessionId}` | `{}` | `MethodSessionClose` |

`session.load` 把 `Load`+`History` 合成一次请求，回放更新有 binding。
`seam/control` 的 `session.history` 保留给进程内调用方，不上线。

### 2.3 事件：直接是 `control.Update`

```json
{"v":1,"ev":"update","p":{"sessionId":"s1","turnId":"t1","kind":"assistant/delta","data":{"text":"…"}}}
```

`kind` 就是 `control.Update*` 常量。收益：不再需要映射层的 kind 黑名单，
`turn/end` 可以精确驱动「本轮结束」，不再靠 prompt 响应推断。

### 2.4 反向能力（agent → 宿主）

`seam/host` 是宿主反向能力契约：宿主在 `hello` 里声明，agent 调用前必须查。

| 线方法 | 保留 | 说明 |
|---|---|---|
| `fs.read` / `fs.write` | ✅ | 桌面宿主当前按需启用 |
| `terminal.*` | ❌ 删除 | 无消费者，且会绕过 shell-guard |
| `session.permission` | ✅ | 审批往返 |
| `ask.request` / `notify` | ✅ | 不带 `_ada/` 前缀：自研协议里所有方法都是自己的 |
| `bot.*`、`team.*` | ✅ | 桌面能力扩展 |

### 2.5 删除与保留

- 删除旧通讯栈（`seam/rpc` + `rpc-*`）与旧协议适配 provider；相应预算例外作废。
- 保留 `seam/control`、`platform/host/rpc` 的 serve，帧改为本协议。
- 产品文案不承诺「接任意第三方 agent 协议」；只承诺自研 RPC。
- ADR 0025 收窄为「mmnode 内部通道」：`ada_jsrt/ipc` 不为本协议写编解码。

## 3. 替代方案

| 方案 | 做法 | 否决理由 |
|---|---|---|
| A. 保留旧协议，只做插件收拢 | 不动协议，只做清单/信任统一 | 错误码抹平、回放无主更新、内容块模型都是协议形状问题 |
| B. 新旧协议长期并行 | 双协议按开关切换 | 两套控制面并行带来评审噪声与双份边界测试 |
| C. 复活 `rpc-json` 帧格式 | 复用旧帧 | ADR 0018 §6 明确禁止；旧帧形状正是被否决的那一版 |
| D. 用 JSON-RPC 2.0 只换方法名 | 保留 `"jsonrpc":"2.0"` | 错误码仍要数字映射、通知仍无 id、内容块模型还在 |

## 4. 影响面

- `ada_go`：删除旧通讯栈与协议适配 provider；`platform/host/rpc` 的 serve 改帧；
  `seam/host` 收窄；旧协议适配测试由契约测试取代。
- `ada_chat`：RPC 客户端（`internal/rpcclient`、`supervisor.go` 的映射段）按本协议；
  `control.Update` 直达 `app.ToolEvent` 转换。
- **模块边界**：线格式与连接放在 `provider/control-rpc`（含 `wire` 子包），依赖只有
  `seamerr`/`kernel` 的错误类型；桌面的 `internal/rpcclient` 与 agent 共用同一份编解码。
- `ada rpc` CLI 是 agent 侧入口；输出帧为本协议，日志走 stderr。
- 文档：`rpc-control-layers.md`、`seam-host.md`、`host-cli.md`、README、`product-analysis.md`。
- 门禁：沿用 `go test -race ./...` 与 `guard.ps1`；新增 golden 报文回归。

## 5. 迁移路径（已完成，可回退）

```text
S0  冻结旧协议：不再新增旧方法
S1  seam/control 补齐：hello / cancel 返回结果 / load 带 history
S2  provider/control-rpc + host/rpc；ada_chat 换客户端
S3  双跑契约测试，证明控制面等价
S4  删除旧通讯栈与协议适配 provider；seam/rpc 收窄为 seam/host
S5  文档、presets、卖点与 ADR 收尾
```

可回退点：S2 结束时新旧并存，`ada_chat` 可用环境变量选；S4 之前任何一步可 `git revert`。

## 6. 回滚方式

- 删除新协议实现，恢复旧通讯栈与 `seam/rpc`；`seam/control` 的 hello/cancel 返回
  是向后兼容的契约增量，不需要回滚。
- 无数据迁移：会话存储、签名、清单都不受影响。

## 7. 复议条件

- 若 2027-03-31 前出现真实的第三方 agent 协议需求，重新评估方案 A，
  并说明「错误码抹平」的接受理由；
- 若新协议需要二进制帧/msgpack（大对象跨进程），另立 ADR 设计 `Transport` 抽象，
  不在本 ADR 里提前留口子。
