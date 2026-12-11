# 方案设计：自研 RPC 取代 ACP + 插件体系统一

> **实施状态（2026-12-11）**：本文两条命题均已落地，见 §6 实施进度与 §7 结论。
> 命题一的自研 RPC（`provider/control-rpc` + `platform/host/rpc`）已是**唯一**宿主协议；
> ACP 三件套（`control-acp`/`acpmap`/`jsonrpc2`）、`platform/host/acp` 与 `seam/acp` 已按
> ADR 0026 删除。下文 §1–§5 保留 2026-12-08 的方案论证与当时的 ACP 形状，**不要**据此恢复
> ACP；现行控制协议与上下文注入链路见
> [../ada_go/docs/rpc-control-layers.md](../ada_go/docs/rpc-control-layers.md) 与
> [../ada_go/docs/seam-host.md](../ada_go/docs/seam-host.md)。
>
> 前置：[ada-merge-feasibility.md](ada-merge-feasibility.md)（已证明"合并进程"不可行，本方案不重复论证）。
> 时间基线：2026-12-08（HEAD `af8e9ac`）。
> **§1–§5 是设计与决策请求，不是实现记录。**
>
> **行数口径**：本文所有行数用 `Get-Content | Measure-Object -Line`（**非空行**），
> 与 `scripts/guard.ps1` 的预算门禁同一口径。物理行数会略高于此，不复用。

---

## 0. 决策摘要

用户提出两条。我的判断是：**第一条要修正目标（不必推翻既有分层），第二条可以现在做（而且比想象中便宜）。**

| # | 用户诉求 | 我的判断 | 理由（一句话） |
|---|---|---|---|
| **1** | ACP → 自研 RPC，不再考虑三方 ACP agent | **同意，但"自研"要落在传输层，不是控制层** | 分层早就分好了：`seam/control`(291 行) 已经是自研契约、`control-acp`(1063 行) 只是翻译。真正该换的是 `jsonrpc2`(366 行) 这层线格式 |
| **2** | 插件的统一 | **可以做，成本比预期低得多** | 阻塞点只有 **3 行代码**；四个模块的"不一致"是 **5 个字段**；ADA 已有的唯一真实冲突（两个插件写同一文件）是**策略问题不是格式问题** |

**两个必须知道的既有约束**（不是我的偏好，是已接受的 ADR）：

1. **ADR 0018（2026-11-27，已接受）整体删除了自研 RPC 栈**，§6 规定：2027-06-30 前若出现具体需求，「应写新 ADR 设计该通讯 seam，**不得直接复活 `rpc-json` 的帧格式**」。本方案遵守这条：不复活旧帧，另立新协议。
2. **ADR 0025（2026-12-08，提案中）** 正在把 JSON-RPC 2.0 编解码下沉到 `ada_jsrt/ipc`。**本方案与它在同一文件路径上冲突**——必须先定谁先落。见 §1.4。

---

## 1. 命题一：ACP → 自研 RPC

### 1.1 先纠正一个误解：现在的架构不是"ACP 绑定"

```
                    ┌─────────────────────────────────────┐
应用层               │ ada_chat (桌面)   ada acp (CLI)      │
                    └──────────────┬──────────────────────┘
                                   │  线格式: JSON-RPC 2.0 + ACP 信封
                    ┌──────────────▼──────────────────────┐
协议适配层           │ control-acp (1063 行) acpmap (279) │  ← 纯翻译
                    └──────────────┬──────────────────────┘
                                   │ ★ 自研契约(语言中立,JSON in/out)
                    ┌──────────────▼──────────────────────┐
控制层契约           │ seam/control (291 行)                │  ← 已经是自研的
                    │  session.create/load/list/prompt/    │
                    │  inject/history/cancel/permission/   │
                    │  close + EventUpdate("control/update")│
                    └──────────────┬──────────────────────┘
                                   │ kernel 事件 + 服务
                    ┌──────────────▼──────────────────────┐
实现层               │ core/agent-control                   │
                    └─────────────────────────────────────┘
```

`seam/control/control.go:26-36` 的方法集**本来就不是 ACP**：`session.create` / `session.history` / `session.permission` / `session.close` 在 ACP 里没有对应物。`control.Update.Kind`（`assistant/delta`、`tool/progress`、`usage`、`context/injected`）也不是 ACP 的 `sessionUpdate` 取值。

**所以"迁移协议"的真实工作量不是重写控制面，而是：换掉最下面那层信封 + 把 `control.Update` 直接上线。** 这正是分层本来要买到的东西。

### 1.2 换成自研之后，真正省掉的是什么

ACP 是「编辑器 ↔ agent」协议，它的形状为**对话客户端**设计。ada 的宿主是**多机器人桌面壳**，两者的语义错配是实打实的成本：

| ACP 强加的东西 | 在 ada 里造成的实际代价 | 自研后可去掉 |
|---|---|---|
| `prompt` 内容块模型（`text`/`resource_link`/`image`/`audio`/`resource`） | `renderPrompt` 50 行做类型分发 + 拒绝未实现的两种（`control_acp.go:287-346`） | 直接 `{text, images[]}`，即 `control.PromptRequest` |
| `initialize` 的 `clientCapabilities`/`agentCapabilities` 树 | 两边各一套 struct；实际只用到 `fs/terminal` 两个 bool + `_meta` | 一次 `hello{features,extensions,caps}` |
| `session/update` 嵌套信封 `{sessionId, update:{sessionUpdate,...}}` | `acpmap` 291 行把 `control.Update` 拍平再包起来；宿主再拆一层（`supervisor.go:884-923`） | `control.Update` 原样上线，删掉整个 acpmap |
| `plan` / `tool_call.kind` / `tool_call.status` 三段枚举 | `acpmap.go:139-248` 做词表转换，宿主再转回 `app.ToolEvent` | 直接用 ada 自己的枚举 |
| `session/load` 回放 = 发一串 `session/update` 再返回 `null` | 宿主必须先有 binding 才能认更新，回放期间没有 binding → 全丢（`supervisor.go:919-923`），要另写 `history.go` 兜底 12K preamble | 回放是**一条请求的返回值**，不需要"无主更新"这种别扭状态 |
| `session/cancel` 必须是 notification（无 id） | 取消无法拿到错误/确认 | 普通请求，可返回是否真的取消了 |
| `protocolVersion` 协商 | 只支持 1，却要写拒绝分支（`control_acp.go:168-173`） | 版本号放进 `hello`，一个字段 |
| 5 个标准 JSON-RPC 错误码 → 再映射到 `seamerr` | `rpcError` 只做 `EINVALID→-32602`、其余 `→-32603`，**错误码信息在跨进程时被抹平** | `seamerr` 的码原样过线（`EINVALID`/`EDENIED`/`EAUTH`/`ECONTEXT`…） |

最后一条值得单独说：现在 agent 侧任何非 `EINVALID` 的错误到了桌面都变成 `-32603 内部错误`，`ELIMIT`（配额）、`ECONTEXT`（上下文超长）、`EAUTH`（密钥错）全部不可区分。**这是当前 ACP 适配的真实信息损失，自研可直接修掉。**

### 1.3 自研协议设计

#### 线格式（新，取代 ACP 信封）

```
帧：一行一条 JSON（沿用换行分帧），上限 8 MiB（沿用）
信封：
  request   {"v":1,"id":"c-1","m":"session.prompt","p":{…}}
  response  {"v":1,"id":"c-1","r":{…}}  或  {"v":1,"id":"c-1","e":{"code":"ELIMIT","msg":"…"}}
  event     {"v":1,"ev":"turn/update","p":{…}}        ← 单向，无 id
```

三个决策点：

1. **`e.code` 用 `seamerr` 字符串码，不用数字。** 数字错误码是 JSON-RPC 的历史包袱；ada 全仓已经统一用 `EINVALID`/`EDENIED`/…（`plugins/seam/seamerr/seamerr.go:18-30`）。跨进程原样传递，不再做 `-32603` 抹平。
2. **不加 `"jsonrpc":"2.0"`。** 那 14 字节对自研协议无意义，且会诱导"我们实现了 JSON-RPC"的错误预期。
3. **事件走独立的 `ev` 字段，不复用 `m`。** 现在 ACP 里 `session/cancel` 既是"方法"又是"通知"，靠有没有 `id` 区分——这是宿主侧一堆 `if hasID` 的来源（`ada_chat/internal/acp/client.go:60-62`、`jsonrpc2.go:56-68`）。

#### 方法集（直接映射 `seam/control`，不新增概念）

| 线方法 | 参数 | 返回 | 对应 `control` |
|---|---|---|---|
| `hello` | `{clientName, extensions[], features{}}` | `{server, version, caps{tools[],plugins[]}, extensions[]}` | 取代 `initialize` |
| `session.create` | `{title, cwd, meta}` | `SessionInfo` | `MethodSessionCreate` |
| `session.load` | `{sessionId, cwd?}` | `{session: SessionInfo, updates: [Update]}` | `MethodSessionLoad` + `History` **合并** |
| `session.list` | `{}` | `[SessionInfo]` | `MethodSessionList` |
| `session.prompt` | `{sessionId, text, images[]}` | `TurnResult{id, stopReason, text, usage}` | `MethodSessionPrompt` |
| `session.inject` | `{sessionId, text}` | `{}` | `MethodSessionInject` |
| `session.cancel` | `{sessionId}` | `{cancelled: bool}` | `MethodSessionCancel`（**升为请求**） |
| `session.close` | `{sessionId}` | `{}` | `MethodSessionClose`（**新暴露，现在 ACP 没有**） |

`session.load` 把 `Load` + `History` 合成一次请求，直接消灭 §1.2 里"回放更新无主"的问题。

#### 事件（直接是 `control.Update`，零映射）

```json
{"v":1,"ev":"update","p":{"sessionId":"s1","turnId":"t1","kind":"assistant/delta","data":{"text":"…"}}}
```

`kind` 取值就是 `control.Update*` 常量（`assistant/delta`、`assistant/reasoning`、`tool/call`、`tool/result`、`tool/progress`、`plan`、`usage`、`context/injected`、`turn/start`、`turn/end`、`step/*`、`error`…）。

**关键收益**：`acpmap` 的 `controlPlaneKinds` 黑名单（`acpmap.go:23-28`，把 `turn/start`/`turn/end`/`step/*`/`error`/`compact/summary` 全部丢弃）**不再需要**。这些事件现在在 ACP 路径上被扔掉，而宿主其实能用它们（`turn/end` 可以精确驱动"本轮结束"，不必靠 prompt 响应推断）。自研后它们原样到达。

#### 反向能力（agent → 宿主）

`seam/acp` 这个名字要改（`seam/host`），但**语义不变**：仍是「宿主在 `hello` 里声明的可选能力，调用前必须查」。

| 线方法 | 保留? | 说明 |
|---|---|---|
| `fs.read` / `fs.write` | ✅ 保留 | 现在 ada_chat 声明 `false`，从未启用（`client.go:144-146`） |
| `terminal.*`（5 个） | ⚠️ **建议删除** | 现在还声明 `false`，且 `seam/acp.md:70-72` 已论证它不是 `seam/shell` 的替代，是"第二条不受 shell-guard 控制的执行路径"。**没有消费者，留着是负债** |
| `session.permission` | ✅ 保留 | 审批往返，`permission.go` 190 行可整体简化 |
| `ask.request` / `notify` | ✅ 保留 | `_ada/ask`、`_ada/notify` 改名，去掉 `_ada` 前缀（自研协议不需要"扩展命名空间"这个概念——所有方法都是自己的） |
| `bot.*`（7 个） | ✅ 保留 | `bot/list|send|read|search|add|update|wake` |
| `team.*`（9 个） | ✅ 保留 | `team/info|memory/*|assign|tasks|result|cancel` |

**`bot.*`/`team.*` 的命名空间门禁可以删掉。** 现在 `Endpoint.Invoke`（`acp_client.go:164-190`）要求命名空间在 `_meta.ada_chat.extensions` 里声明过、禁止参数自带 `sessionId`——这套复杂度的来源是"ACP 是标准协议，我们要在标准协议上开洞"。自研协议里 `bot.list` 就是一个普通方法，`sessionId` 就是普通参数。**这一段约 40 行的门禁可以整体删除。**

### 1.4 与 ADR 0025 的冲突（必须先解决）

ADR 0025 计划「JSON-RPC 2.0 编解码下沉 `ada_jsrt/ipc`」，`ada_jsrt/ipc` **今天还不存在**（已核实 `Test-Path ada_jsrt/ipc` = False）。

如果我们同时做自研协议，`ada_jsrt/ipc` 就会变成**为即将删除的协议写的编解码**。三种收法：

| 收法 | 做法 | 评价 |
|---|---|---|
| **X. 先落 0025，再换协议** | 先做 JSON-RPC 下沉（~400 行 + 3 处 import），再做本方案删掉它 | ❌ 白做一遍 |
| **Y. 直接做自研，`ada_jsrt/ipc` 只为 mmnode 服务** | 把 0025 的目标收窄为「mmnode 的内部通道」；`ada_go` 不再引用它 | ✅ **推荐**。mmnode 的父子通道与 ada 的宿主控制面是两个需求，不该共用一个信封 |
| Z. 自研线格式就叫 JSON-RPC | 保留 `jsonrpc:"2.0"` 只换方法名 | ❌ 半途而废：错误码抹平、无 id 通知、内容块模型都还在 |

**建议：请 0025 的决策改为 Y。** 它是"提案"状态、尚未实施，现在改成本为零。

### 1.5 迁移路径（可回退，一次一层）

```
S0 (0.5d)  冻结 ACP：不再加 ACP 方法；记录 control-acp 的预算余量(1063/1150)
S1 (1d)    seam/control 补齐：加 hello/cancel-返回/load-带 history 的语义（纯契约，两边仍走 ACP）
S2 (2d)    新 provider/control-rpc + host/rpc；ada_chat 换客户端；ACP 保留为第二个 adapter
S3 (1d)    双跑：同一套契约测试同时跑 ACP adapter 与 RPC adapter（等价性证明）
S4 (0.5d)  删 control-acp / acpmap / jsonrpc2（~1708 行）、seam/acp 收窄为 seam/host
S5 (0.5d)  更新 ADR 0018(新增通讯 seam 的新 ADR)、0017(预算例外作废)、文档
```

**净效果**：删除约 **1,708 行**（`control-acp` 1063 + `acpmap` 279 + `jsonrpc2` 366），新增约 **700-900 行**（协议 + 端点 + 宿主客户端）。**净减约 800-1,000 行**，且错误码、事件覆盖面、取消语义都变好。

**可回退点**：S2 结束时 ACP 与 RPC 并存，`ada_chat` 用运行时开关选；S4 之前任何一步都能 `git revert`。

### 1.6 风险

| 风险 | 缓解 |
|---|---|
| **失去"可接任意 ACP agent"** | 这是用户明确放弃的（要求原文："不再考虑三方ACP AGENT"）。但要在 README 与 `product-analysis.md` 里**显式删掉这个卖点**，不能留一句已失效的承诺 |
| 自研协议无生态、无第三方实现检验 | ada 只有两个消费者（`ada_chat` + CLI），本就不需要生态。但要补**协议版本协商 + golden 报文测试**（现在 `control_acp_test.go` 938 行是主回归） |
| `ada_t` 的 `.aui` 插件若将来要连 agent（S6 `host.tools.*`） | 自研协议反而更好做：加一条 `host.tools.list/run` 即可，不必再开 ACP 扩展命名空间 |

---

## 2. 命题二：插件统一

### 2.1 现状：所谓"三套插件体系"其实是四个层面

| 层 | 是什么 | 是否该统一 |
|---|---|---|
| **契约层** `ada_plugin`（488 行） | `ui` 段 / 产物摘要 / 签名信封 | ✅ 已统一 |
| **清单层** `platform/plugin` vs `ada_t/plugin` | 同一个 `plugin.json`，两份 struct + 两份 Validate | ✅ **该统一** |
| **装配层** `assemble`+`loader`+`builtins` vs `ada_t` 的 `LoadPlugin` | 后端服务依赖图 vs UI 槽位挂载 | ❌ **不该统一**：语义不同（服务依赖 ≠ 界面槽位） |
| **信任/安装** `install.VerifyDir` vs `PluginTrust.verify` | 验签+索引+rank vs 验签 | ✅ **该统一**（见 2.4） |

**结论：要统一的是「清单」和「信任」，不是「装配」。** 装配层统一会导致"fiber 里长出槽位"的腐蚀（AGENTS §4-3），必须拒绝。

### 2.2 阻塞点比预想的小得多（这是本节最重要的发现）

之前认为"互斥严格模式"是硬冲突。**实测：冲突只有 5 个字段。**

| 字段 | ada_go | ada_t | 后果 |
|---|---|---|---|
| `activation` | ✅ | ❌ | ada_t 解析失败 |
| `engines` | ✅ | ❌ | ada_t 解析失败 |
| `description` / `publisher` | ❌ | ✅ | ada_go 解析失败 |
| `deps`（legacy） | ❌ | ✅ | ada_go 解析失败 |
| 顶层 `capabilities`/`slots`/`sha256`/`signature`（legacy） | ❌ | ✅ | ada_go 解析失败 |

其余字段（`id`/`name`/`version`/`kind`/`entry`/`artifact`/`inject`/`provide`/`caps`/`trust`/`config`/`disabled`/`digest`/`ui`）**两边已完全一致**。

**真正的阻塞只有三行代码**：

```go
// ada_t/plugin/plugin.go:191-193 —— 无条件要求 ui 段
if m.UI == nil {
    return fmt.Errorf("plugin %s: 缺少 ui 段(旧清单需有 entry/slots)", m.ID)
}

// ada_t/plugin/plugin.go:197-201 —— 非 legacy 必须在 caps 里声明 ui
if !m.Legacy {
    if !hasCapability(m.Caps, "ui") { /* 失败 */ }
}
```

这两段让**任何真实的后端插件清单都无法被 ada_t 解析**。72 个 ada_go 清单里有 0 个带 `ui` 段（已核实）。这就是 `ada_chat/internal/plugins/host.go:319-336` 为什么要用 `map[string]json.RawMessage` **第三次解析**同一份文件（注释自己承认了）。

### 2.3 统一后的清单模型

**原则：一份 struct（并集），各自的校验器，都保留 `DisallowUnknownFields`。**

```go
// ada_plugin/spec.go 新增（488 → 约 660，超过 AGENTS §5.3 的 550 上限，需提预算或新 module）
type Manifest struct {
    // 通用
    ID, Name, Version, Kind string
    Entry, Artifact          string
    Inject                   Inject
    Provide, Caps            []string
    Trust, Description, Publisher string
    Engines                  map[string]string
    Config                   map[string]any
    Disabled                 bool
    Digest                   string
    Activation               string
    UI                       *Spec

    // legacy（仅 ada_t 读，ada_go 拒绝出现）
    Deps, Capabilities []string
    Slots              []Slot   // 注意：与 UI.Slots 不同层
    SHA256, Signature  string
}

// 各自校验，不合并语义
func (m *Manifest) ValidateAgent() error  // ada_go：kind must be go|ts|ui; ui⇒caps有ui; activation; engines
func (m *Manifest) ValidateUI() error     // ada_t：kind==ui 或 UI!=nil；组件/槽位/能力
```

**为什么不用"两份生成自一份 schema"**：那会引入代码生成步骤与第二套真相源。并集 struct + 两个校验器更直白，且**每个校验器都能继续拒绝「不该出现的字段」**——例如 `ValidateAgent` 在 `Deps != nil` 时直接报错（legacy 字段不许出现在 agent 清单里），严格性没有下降。

**关键收益**：
- 删除 `ada_t/plugin/plugin.go` 的 legacy `Normalize` 分支（`plugin.go:98-116`）中"没有 kind 就猜"的部分——现在是猜测，会误判。
- 删除 `host.go:319-336` 的第三次解析（120 行 → 0）。
- `id`/`version` 正则从两份变一份（`ada_chat` 若需要也能引用）。

### 2.4 信任统一

现在的分裂（见 `ada-merge-feasibility.md` §3.2-④）：**同一个包，`ada install` 装完是 `official`，`ada_chat` 看来只是"签名 OK"**，因为 `PluginTrust.Keys` 只有公钥、没有 rank（`ada_t/plugin_host.go:38-40`），而 ada_go 的 rank 来自签名密钥并持久化在 `index.json`。

**方案：让桌面读 `index.json` 而不是自己扫目录。**

`ada_chat` 的安装根已经默认指向包内 `data/plugins`（`cmd/ada_chat/main.go:113-117`），而 `install.VerifyDir` 本来就在那里写 `index.json`（`install.go:31-32`）。只需要：

1. `ada_chat` 启动时读 `<installRoot>/index.json`；
2. 条目里的 `Trust` 与 `Signed` 直接用（不再自己从 keyring 推）；
3. 没有 `index.json` 时退化为当前行为（开发模式），并**打一条显式日志**说明"未经验签索引"。

这消掉了 `pluginTrust()` 的 40 行 keyring 解析（`host.go:221-258`），且让 rank 语义跨进程成立。

**`LoadBuiltinPlugin` 的绕过要写成规则**：5 个内置 UI 插件（`todo`/`usage`/`mcp`/`task`/`ask`）今天跳过了全部校验（`ada_t/plugin_host.go:191-193`）。这不是 bug——它们编译进二进制。但应该改成：**内置插件的清单也从 Go 里去掉，改为仓库存放 `plugin.json`，用 `go:embed` 打进二进制。** 这样：
- 5 份内联 `plugin.Manifest{...}` 字面量（每个 10-20 行）变成 5 份 `plugin.json`（可用 `adat plugin build` 产出 `ui.manifest.json`）；
- 走同一条解析路径，`checkCapabilities` 仍生效，但**信任是"内置"而不是"无校验"**；
- 5 个 `.aui` 可以走 `ui/` 目录约定，不再需要 `CompileSource` 特例。

成本：5 个 `plugin.json` + 一个 `embed.FS` 装载函数。收益：内置插件与外部插件走**完全相同的代码路径**，这是"统一"最实在的一步。

### 2.5 不要做的事

| 想做的事 | 为什么不 |
|---|---|
| 把 `ada_t` 的槽位挂载塞进 `assemble` | AGENTS §4-3：host 长出业务；槽位是界面概念，装配是服务依赖，语义不同 |
| 把 `ui.capabilities` 并入 `caps.Parse` | ADR 0019 D2 已定；两者是不同东西（资源授权 vs 宿主服务白名单） |
| 统一 `ada_go` 与 `ada_t` 的 `plugin.json` **语义**（只统一 struct） | `entry` 一个指后端源码、一个指组件名（`ada_t/plugin/plugin.go:73-74` 自己注明）。这是历史包袱，新清单已用 `ui.entry` 分开，**只统一 struct，不改 legacy 语义** |
| 撤销 `DisallowUnknownFields` | 红线级：拼错字段被静默忽略，作者会以为生效 |

### 2.6 迁移路径

```
P0 (1d)   ada_plugin 增加并集 Manifest + 两个校验器 + 一致性 golden（同一 fixture 双向解析）
P1 (1d)   ada_go/platform/plugin 改为包装 ada_plugin.Manifest（保留 Parse/Load 签名）
P2 (1d)   ada_t/plugin 同上；删除无条件 ui 段要求与 caps 必含 ui 要求
P3 (0.5d) 删除 ada_chat host.go 的 hasUI() 第三次解析
P4 (1d)   ada_chat 读 index.json 取 Trust/Signed；pluginTrust() 精简
P5 (1.5d) 5 个内置 UI 插件改为 plugin.json + embed
```

**里程碑验收**：同一份 fixture（一个 `kind:"ts"` + `ui` 段的全栈插件）能被 `ada_go` 与 `ada_t` **同时解析、同时通过各自的校验器**。今天这件事做不到，且没有任何测试覆盖（已核实：`ada_go/testdata/ui-plugin/` 无 Go 测试读取，零跨模块共享 fixture）。

---

## 3. 两件事的耦合与顺序

它们**可以独立推进**，但有一个交汇点：

```
命题二 P0-P2（清单统一）
        │
        ├──> 让 ada_chat 不再需要 hasUI() 三解析
        │
命题一 S2（新 provider）
        │
        └──> 若 `hello` 要报告"插件清单"，它读的就是统一后的 Manifest
```

**建议顺序**：先做命题二 P0-P3（3 天，低风险，无 ADR 争议），再做命题一 S0-S5（5 天）。

理由：命题一 S4 会删掉 `control-acp`，而 `control-acp` 现在余量极小（**1063/1150**，只差 87 行；ADR 0017 §41 记录 2026-12-02 实测 1112）。先做清单统一不会让这个数字变坏；先做协议替换则要同时处理"删掉接近预算上限的插件"与"新增协议"，评审面太大。

---

## 4. 需要的 ADR

| ADR | 主题 | 状态 |
|---|---|---|
| **新 0026** | 用自研 RPC 取代 ACP 作为唯一宿主协议（含：废弃"可接任意 ACP agent"，撤销 ADR 0018 §6 的部分限制、ADR 0017 预算例外作废） | ✅ 2026-12-08 提案落盘 |
| **修订 0025** | 收窄为"mmnode 内部通道"，`ada_go` 不再引用 | ✅ 2026-12-08 |
| **新 0027** | 插件清单单一 struct + 双校验器（说明为什么守住 `DisallowUnknownFields`） | ✅ 已接受（2026-12-08） |
| **修订 0019** | `kind:"ui"` 与 `ui` 段的规则不变，但补充"内置 UI 插件也走 plugin.json" | ✅ 2026-12-08（ADR 0019 §7） |

ADR 0026 必须回答的问题（AGENTS §12 要求至少两个替代方案）：
- 替代 A：保留 ACP，只做插件收拢 → 否决理由：错误码抹平、回放无主更新是协议形状问题，收拢解决不了；
- 替代 B：ACP + 自研并行长期存在 → 否决理由：ADR 0018 的教训就是"两套控制面并行"的评审噪声；
- 替代 C：复活 `rpc-json` 帧格式 → **明确禁止**（ADR 0018 §6）。

---

## 5. 一页速查

```
命题一：ACP → 自研 RPC
├── 好消息：seam/control 已经是自研契约，控制面不用重写
├── 要换的只有信封：jsonrpc2(400) 的 JSON-RPC 2.0 → 自研 {v,id,m,p}/{ev}
├── 删：control-acp(1063) + acpmap(279) + jsonrpc2(366) ≈ 1708 行
├── 增：协议+端点+客户端 ≈ 700-900 行          → 净减约 1000 行
├── 白赚：seamerr 错误码不再被抹成 -32603
│         turn/end、step/*、error 事件不再被丢弃
│         cancel 升为请求、load 一次返回历史(消灭"无主更新")
├── 另删：terminal.*（5 个方法，无消费者且绕过 shell-guard）
│         bot/team 命名空间门禁（约 40 行，自研协议不需要）
└── 先决：请 ADR 0025 改为"mmnode 内部通道"，别为将死的协议写编解码

命题二：插件统一
├── 要统一：清单(struct) + 信任(rank)          ❌ 不统一：装配(fiber vs slot)
├── 阻塞已清(P0–P3 已落地,ADR 0027):三行硬要求只剩一份并集 struct,无条件 ui 段要求已删
├── 代价：ada_plugin 488 → 795 行(ADR 0027 把预算从 550 提到 800)
├── 删：host.go hasUI() 三次解析、ada_t 的无条件 ui 段要求
├── 已做：清单并集 struct、安装索引信任(P4)、内置 UI 插件 plugin.json + embed(P5)
├── 待做：命题一 S0–S5（先决：ADR 0025 收窄为「mmnode 内部通道」）
└── golden：ada_plugin/testdata/manifest/ 四份 fixture 由三个模块的测试共用
```

---

## 6. 实施进度

> 按 §3 的顺序推进:先命题二 P0–P3,再命题一。每完成一段在本节追加一行,并指向证据。

| 阶段 | 状态 | 落地内容 | 证据 |
|---|---|---|---|
| **P0** | ✅ 2026-12-08 | `ada_plugin/manifest.go`:并集 `PluginManifest` + `ValidateAgent`/`ValidateUI` + `Normalize`/UI 访问器;ADR 0027 | `ada_plugin/manifest_test.go`、`ada_plugin/testdata/manifest/` 四份 fixture |
| **P1** | ✅ 2026-12-08 | `ada_go/platform/plugin.Manifest` 改为别名;caps/version/trust 语义留在 `platform/plugin.Validate` | `go test ./...`(ada_go) |
| **P2** | ✅ 2026-12-08 | `ada_t/plugin.Manifest` 改为别名;删除「无条件要求 ui 段」;`VerifySignature` 改包级函数 | `ada_t/plugin`、`ada_t/internal/rt` 测试 |
| **P3** | ✅ 2026-12-08 | 删除 `ada_chat` 的 `hasUI()` 三次解析;新增 `adat.CompilePluginManifest`,清单只解析一次 | `ada_chat/internal/plugins` 测试 |
| **P4** | ✅ 2026-12-08 | `ada_chat` 启动时读各搜索根的 `index.json`;`PluginTrust.Index` 采信安装期 `trust`/`signed`(带摘要交叉核对),`PluginInfo` 暴露 `Trust`/`Signed`;无索引时退化为 keyring 开发模式并打日志 | `ada_t/install_index_test.go`、`ada_chat/internal/plugins`(TestPluginTrustFromIndex) |
| **P5** | ✅ 2026-12-08 | 5 个内置 UI 插件改 `internal/plugins/builtin/<id>/plugin.json` + `go:embed`;清单走 `plugin.Parse`(与外部同一路径),组件 .aui 同目录,信任标 `builtin` | `ada_chat/internal/plugins`(builtin.go、TestBuiltinManifests) |
| **S0** | ✅ 2026-12-08 | ACP 冻结:不再新增 ACP 方法;记录 `control-acp` 余量(1063/1150);ADR 0026 提案落盘,ADR 0025 收窄为「mmnode 内部通道」 | `ada_go/docs/rpc-control-layers.md` 冻结横幅、ADR 0026/0025、ADR 0017 状态 |
| **S1** | ✅ 2026-12-08 | `seam/control` 补 `hello`、`session.cancel` 返回 `{cancelled}`、`session.load` 带 `history`/`updates`;`core/agent-control` 实现三条语义;ACP 适配器零改动继续走旧路径 | `plugins/seam/control/control_test.go`、`plugins/core/agent-control/control_test.go`(Hello/LoadWithHistory/Cancel) |
| **S2** | ✅ 2026-12-08 | `provider/control-rpc` 帧/连接/端点;`platform/host/rpc` + `ADA_CONTROL_PROTOCOL` 双协议 CLI;`control-rpc/wire` 子包;桌面 `ada_chat` 的 `engine` 接口同时接 ACP 与 RPC(`internal/rpcclient`、`update_map.go`、反向审批形状转换) | `TestRPCServe`/`TestACPServe`、`ada_chat/internal/rpcclient` 与 `bot` 的映射/权限转换测试 |
| **S3** | ✅ 2026-12-08 | 双跑等价:`TestProtocolEquivalence` 用同一个 replay preset 跑 ACP 与 RPC,断言能力清单、最终文本、工具 call/result 数、计划更新数与 `stopReason` 全部一致 | `platform/host/cli/protocol_equivalence_test.go` |
| **S4a** | ✅ 2026-12-08 | `plugins/seam/host`(由 seam/acp 收窄:去 terminal/命名空间门禁,服务名 `host`、插件 id `seam-host`,已进 builtins 与 `examples/acp` preset);`provider/control-rpc` 补 `HostAdapter`(fs.read/fs.write/Invoke)与 `Asker`(ask.request/notify);`platform/host/rpc` 接线 | `plugins/provider/control-rpc/reverse_test.go`、`platform/catalog`、`TestProtocolEquivalence` |
| **S4b** | ✅ 2026-12-08 | 删除 `control-acp`(1063)/`acpmap`(279)/`jsonrpc2`(366)、`platform/host/acp`、`seam/acp`、`ada_chat/internal/acp`;bridge `ada:acp` 改接 `seam/host`;`acp-helper` 去 `acp_run`、注入 `host`;preset/package/builtins 切 `seam-host`;CLI 与桌面唯一走 RPC(supervisor 直接消费 `control.Update`,审批拒绝/放行用 `control.PermissionDecision`) | `ada_go`/`ada_chat` 全量测试、`TestRPCServe`、bridge 工具测试、bot 反向请求(经 wire)测试 |
| **S5** | ✅ 2026-12-08 | ADR 0018 增补「新通讯 seam 已按 0026 落地」、ADR 0017 作废、ADR 0026 转已接受;README/product-analysis/host-cli/packaging/seam 文档收口;`ada:acp`→`ada:host`、`acp-helper`→`host-helper`(含 `host_read_file`/`host_write_file`)命名统一 | 全仓 `grep` 残留检查、`seam-host.md`/`tool-host-helper.md`、`ada_go`/`ada_chat` 全量测试 |

## 7. 结论

命题一(自研 RPC 取代 ACP)与命题二(插件清单统一)的里程碑均已落地:

- **命题二**:`ada_plugin.PluginManifest` 并集 + `ValidateAgent`/`ValidateUI`,两侧共享同一 fixture;
  安装索引成为桌面信任来源;内置 UI 插件改走 `plugin.json` + embed。
- **命题一**:ACP 三件套与 `seam/acp` 已删除(约 1700 行),自研 RPC(`control-rpc` + `host/rpc` +
  `wire`)是唯一协议;桌面与 CLI 共用同一份编解码,事件零映射(`control.Update`),错误码原样过线;
  反向能力在 `seam/host` 上重建,`terminal/*` 按 ADR 删除。
- 历史 ACP 文档(ADR 0017/0018、`seam-acp.md`)保留为记录,不再作为实现指引。

与文档原方案的两处偏差(均已写进 ADR 0027):

1. **`ValidateAgent` 不含 `caps.Parse`/`version` 约束语义**——这两个词表属于 `ada_go`,
   下推到被它依赖的 `ada_plugin` 会制造第二套实现;改由 `ada_go/platform/plugin.Validate` 叠加。
2. **保留「带 `ui` 段 ⇒ `caps` 含 `ui`」**——ADR 0019 / AGENTS §5.4 明文要求,§2.6 P2 的「连这条一起删」
   与 §4「ADR 0019 规则不变」自相矛盾;冲突时以红线为准。真正的阻塞点是「无条件要求 ui 段」,已删除。
