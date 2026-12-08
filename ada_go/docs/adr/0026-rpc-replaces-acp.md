# ADR 0026:用自研 RPC 取代 ACP 作为唯一宿主协议

- 状态:**已接受**(2026-12-08；S0–S5 已落地:ACP 三件套与 seam/acp 已删除,桌面与 CLI 唯一走自研 RPC)
- 日期:2026-12-08
- 复议日期:2027-03-31
- 相关:AGENTS §5.1/§5.3、[ADR 0017](0017-control-acp-budget.md)、
  [ADR 0018](0018-remove-rpc-stack.md)、[ADR 0025](0025-ipc-jsonrpc-consolidation.md)、
  [rpc-control-layers.md](../rpc-control-layers.md)、
  [`docs/protocol-and-plugin-unification.md`](../../../docs/protocol-and-plugin-unification.md) §1

## 1. 背景

宿主(`ada_chat` 桌面、`ada acp` CLI)与 agent 之间今天走 ACP 信封:(1) 控制层契约
`plugins/seam/control`(291 行)与 (2) 协议适配层 `provider/control-acp`(1063 行)+
`provider/acpmap`(279 行)+ 线格式 `provider/jsonrpc2`(366 行)。

用户决策(2026-12-08):**不再考虑三方 ACP agent**,ACP 只作为"唯一宿主协议"存在。
架构上不需要重写控制面:`seam/control` 的方法集本来就不是 ACP 的
(`session.history`/`session.permission`/`session.close` 在 ACP 没有对应物),
`control.Update` 的 kind(`assistant/delta`、`tool/progress`、`usage`、`context/injected`)
也不是 ACP 的 `sessionUpdate` 取值。真正该换的是**信封**,不是控制面。

ACP 形状带来的实际代价(逐条都可在代码里指出):

| ACP 强加的东西 | 实际代价 |
|---|---|
| `prompt` 内容块模型 | `renderPrompt` 50 行类型分发,还拒绝未实现的两种(`control_acp.go:287-346`) |
| `initialize` 能力树 | 两边各一套 struct,实际只用 `fs/terminal` 两个 bool + `_meta` |
| `session/update` 嵌套信封 | `acpmap` 291 行拍平再包起来,宿主再拆一层(`supervisor.go:884-923`) |
| `plan`/`tool_call.kind|status` 三段枚举 | `acpmap.go:139-248` 词表转换,宿主再转回 `app.ToolEvent` |
| `session/load` 回放 = 一串无主 `session/update` | 回放期没有 binding,更新全丢;另写 `history.go` 兜底 |
| `session/cancel` 必须是 notification | 取消拿不到错误/确认 |
| 5 个 JSON-RPC 错误码 → `seamerr` | `rpcError` 只映射 `EINVALID→-32602`、其余 `→-32603`,**错误码跨进程被抹平** |

最后一条尤其实在:agent 侧任何非 `EINVALID` 的错误到桌面都变成"-32603 内部错误",
`ELIMIT`(配额)、`ECONTEXT`(上下文过长)、`EAUTH`(密钥错)全部不可区分。

## 2. 决策

### 2.1 线格式(取代 ACP 信封)

```
帧:一行一条 JSON(沿用换行分帧),单行上限 8 MiB(沿用)
request   {"v":1,"id":"c-1","m":"session.prompt","p":{…}}
response  {"v":1,"id":"c-1","r":{…}}   或   {"v":1,"id":"c-1","e":{"code":"ELIMIT","msg":"…"}}
event     {"v":1,"ev":"update","p":{…}}          ← 单向,无 id
```

三个决策点:

1. `e.code` 用 `seamerr` 字符串码(`EINVALID`/`EDENIED`/`EAUTH`/`ECONTEXT`/`ELIMIT`…),
   不用数字;跨进程原样传递,不再有 `-32603` 抹平。
2. **不加 `"jsonrpc":"2.0"`**,也不复活 `rpc-json` 的帧格式(ADR 0018 §6 允许"另立 ADR
   设计新通讯 seam",本 ADR 即那一条;旧帧保持删除)。
3. 事件走独立的 `ev` 字段,不复用 `m`:现协议里 `session/cancel` 既是方法又是通知,
   靠有无 `id` 区分,是宿主侧一堆 `if hasID` 的来源。

### 2.2 方法集(直接映射 `seam/control`)

| 线方法 | 参数 | 返回 | 对应 |
|---|---|---|---|
| `hello` | `{clientName, extensions[], features{}}` | `{server, version, caps{tools[],plugins[]}, extensions[]}` | 取代 `initialize` |
| `session.create` | `{title, cwd, meta}` | `SessionInfo` | `MethodSessionCreate` |
| `session.load` | `{sessionId, cwd?}` | `{session, updates[]}` | `MethodSessionLoad` + `History` **合并** |
| `session.list` | `{}` | `[SessionInfo]` | `MethodSessionList` |
| `session.prompt` | `{sessionId, text, images[]}` | `TurnResult` | `MethodSessionPrompt` |
| `session.inject` | `{sessionId, text}` | `{}` | `MethodSessionInject` |
| `session.cancel` | `{sessionId}` | `{cancelled: bool}` | `MethodSessionCancel`(**升为请求**) |
| `session.close` | `{sessionId}` | `{}` | `MethodSessionClose`(**新暴露**) |

`session.load` 把 `Load`+`History` 合成一次请求,消灭"回放更新无主"的问题。
`seam/control` 的 `session.history` 方法保留给进程内调用方,但**不上线**。

### 2.3 事件:直接是 `control.Update`

```json
{"v":1,"ev":"update","p":{"sessionId":"s1","turnId":"t1","kind":"assistant/delta","data":{"text":"…"}}}
```

`kind` 就是 `control.Update*` 常量。收益:`acpmap` 的 `controlPlaneKinds` 黑名单
(`turn/start`/`turn/end`/`step/*`/`error`/`compact/summary` 被丢弃)**不再需要**;
`turn/end` 可以精确驱动"本轮结束",不再靠 prompt 响应推断。

### 2.4 反向能力(agent → 宿主)

`plugins/seam/acp` 改名为 `seam/host`,语义不变(宿主在 `hello` 里声明、调用前必须查):

| 线方法 | 保留 | 说明 |
|---|---|---|
| `fs.read` / `fs.write` | ✅ | 现在 `ada_chat` 声明 `false`、从未启用 |
| `terminal.*`(5 个) | ❌ **删除** | 无消费者,且是绕过 shell-guard 的第二条执行路径(`seam-acp.md:70-72`) |
| `session.permission` | ✅ | 审批往返,简化 `permission.go` |
| `ask.request` / `notify` | ✅ | 去掉 `_ada/` 前缀:自研协议里所有方法都是自己的 |
| `bot.*`(7)、`team.*`(9) | ✅ | 原样保留 |

`Endpoint.Invoke` 里"命名空间必须在 `_meta.ada_chat.extensions` 声明、参数不许带 `sessionId`"
的约 40 行门禁**整体删除**:自研协议里 `bot.list` 就是普通方法,`sessionId` 就是普通参数。

### 2.5 删除与保留

- 删除:`provider/control-acp`(1063)、`provider/acpmap`(279)、`provider/jsonrpc2`(366,
  约 1708 行);ADR 0017 的 `control-acp` 预算例外随之作废。
- 新增:线格式/端点/宿主客户端约 700–900 行,净减约 800–1000 行。
- 保留:`seam/control`、`platform/host/acp` 的 serve 部分改为新帧(命名改 `host/rpc`)。
- **官方卖点删除**:README 与 `product-analysis.md` 里"可接任意 ACP agent"必须删掉,
  不能留一句已失效的承诺。
- ADR 0025 收窄为"mmnode 内部通道":`ada_jsrt/ipc` 不为本协议写编解码,`ada_go` 不再引用它。

## 3. 替代方案

| 方案 | 做法 | 否决理由 |
|---|---|---|
| A. 保留 ACP,只做插件收拢 | 不动协议,只做清单/信任统一 | 错误码抹平、回放无主更新、内容块模型都是**协议形状**问题,收拢解决不了 |
| B. ACP + 自研长期并行 | 双协议按开关切换 | ADR 0018 的教训就是"两套控制面并行"带来的评审噪声;两套边界测试长期维护 |
| C. 复活 `rpc-json` 帧格式 | 复用旧帧 | ADR 0018 §6 明确禁止;旧帧的形状正是被否决的那一版 |
| D. 用 JSON-RPC 2.0 只换方法名 | 保留 `"jsonrpc":"2.0"` | 半途而废:错误码仍要映射成数字、通知仍无 id、内容块模型还在 |

## 4. 影响面

- `ada_go`:删三个 provider 目录;`platform/host/acp` 的 serve 改帧(改名 `host/rpc`);
  `seam/host` 收窄;`control_acp_test.go`(938 行)由 S3 的双跑等价性测试取代。
- `ada_chat`:ACP 客户端(`internal/acp`、`supervisor.go` 的映射段)改为新协议客户端;
  事件不再经过 `acpmap`,`control.Update` 直达 `app.ToolEvent` 转换。
- **模块边界**:线格式与连接放在 `provider/control-rpc/wire` 子包(纯编解码 + 连接,
  依赖只有 `seamerr`/`kernel` 的错误类型),桌面 `ada_chat` **只允许 import 这个子包
  与 `seam/control`、`seamerr`**,不得 import 任何 agent 实现(kernel 插件、control-rpc
  端点、approval)。这样两端共用同一份编解码,S3 的双跑是在比同一件事。
- `ada acp` CLI:继续存在,输出帧格式换成新协议(命令名保留,避免破坏脚本);
  协议由 `ADA_CONTROL_PROTOCOL` 选(acp 默认,rpc 走自研)。
- 文档:`rpc-control-layers.md`、`seam-acp.md`、`seam-ask.md`、`host-cli.md`、README、
  `product-analysis.md`;AGENTS §5.1 的 `ada_jsrt/ipc` 允许项随之删除。
- 门禁:沿用现有 `go test -race ./...` 与 `guard.ps1`;新增"golden 报文"回归
  (请求/响应/事件的规范化 JSON)。

## 5. 迁移路径(可回退,一次一层)

```
S0 (0.5d)  冻结 ACP:不再新增 ACP 方法;记录 control-acp 预算余量(1063/1150)
S1 (1d)    seam/control 补齐:hello / cancel 返回结果 / load 带 history(纯契约,两边仍走 ACP)
S2 (2d)    新 provider/control-rpc + host/rpc;ada_chat 换客户端;ACP 保留为第二 adapter
S3 (1d)    双跑:同一套契约测试同时跑 ACP adapter 与 RPC adapter(等价性证明)
S4 (0.5d)  删 control-acp / acpmap / jsonrpc2、seam/acp 收窄为 seam/host
S5 (0.5d)  更新 ADR 0018(新通讯 seam 的落地记录)、0017 作废、文档与卖点
```

可回退点:S2 结束时 ACP 与 RPC 并存,`ada_chat` 用环境变量选;S4 之前任何一步可 `git revert`。

## 6. 回滚方式

- 删除新协议实现,恢复三个 provider 目录与 `seam/acp`;`seam/control` 的 hello/cancel 返回
  是**向后兼容**的契约增量(ACP 适配器忽略新字段),不需要回滚。
- 无数据迁移:会话存储、签名、清单都不受影响。

## 7. 复议条件

- 若 2027-03-31 前出现真实的三方 ACP agent 需求,必须重新评估 A 方案(保留 ACP),
  并说明"错误码抹平"的接受理由;
- 若新协议需要二进制帧/msgpack(大对象跨进程),另立 ADR 设计 `Transport` 抽象,
  不在本 ADR 里提前留口子。
