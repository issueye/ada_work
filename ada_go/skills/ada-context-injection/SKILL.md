---
name: ada-context-injection
description: 给会话补上下文前先读：派生提醒走 llm/request（稳定插头部、易变追加末尾），会话事实走 session 注入，位置决定前缀缓存命中，附模板与自检
version: 1.0.0
---

# 上下文注入：加什么、加在哪、怎么让人看见

“上下文注入”在 ada 里有**四条通道**，先分清要哪一种。选错不是风格问题——会破坏缓存、
重复内容，或者把派生数据写成会话事实。

| 你要做的事 | 走哪条 | 写不写 session |
|---|---|---|
| 每轮给模型补派生信息（记忆召回、工具/技能索引、工作区说明） | `llm/request` waterfall 改写请求 | **不写** |
| 把用户/宿主临时补的一段信息并入正在跑的回合 | 会话注入（`session.inject` / UI 的 `host.context.insert`） | **写**（追加一条 user 事件） |
| 新一轮开始前要让模型先知道的「会话事实」（例如会话初始化上下文） | `session.prompt` 的 `leading`：先写 user 事件、再写问题 | **写**（问题之前多一条 user 事件） |
| 只让用户看到“模型收到了什么” | `control/update` 上报 `context/injected` | 不写 |

判断口诀：**能重算的派生数据走请求期注入；属于会话事实的走 session；展示只上报。**

## 一、派生信息：走 llm/request，位置按稳定性选

`ada:prompt` 只有两个函数，选哪个看一件事——**这段内容在整段会话里会不会变**：

| 内容 | 函数 | 落点 |
|---|---|---|
| 技能清单、工具索引、工作区上下文（改文件/改配置才变） | `insertSystemSection(messages, marker, text)` | 首条 system 之后（缓存前缀里）；**按会话冻结**，中途变化只在尾部短提示 |
| 记忆召回、后台结果、会话回顾（每轮/每次调用都可能变） | `appendSystemSection(messages, marker, text)` | 请求最末尾、**user 角色**（变化只废掉它自己之后） |

尾部段用 user 角色不是 system：不少网关会把所有 system 消息合并提到头部，
尾部 system 段被提起后每次变化都废掉整段历史缓存（实测 plan 尾部段更新后
下一步 97% 命中骤降）。`appendSystemSection` 已按此实现，自己拼消息时别改回
system。头部注入也不要 best-effort 跳过——忽有忽无同样废缓存。

为什么：提示词缓存是**前缀缓存**，命中长度 = 第 0 个 token 到第一个不同 token。易变内容
插在历史之前，等于每次变化都让整段历史重算；放在末尾，前面的 system、工具索引与整段历史
继续命中。**不要把“最后一条 user 消息之前”当稳定位置**——那个位置每轮都会换人
（`plan` 曾插在那里，现已改为渲染结果末尾）。

### 模板（TS policy 插件）

```ts
import { appendSystemSection, insertSystemSection } from "ada:prompt"

const MARKER = "## 我的提醒"

export function apply(ctx, config) {
  const volatile = config?.volatile !== false
  ctx.waterfall("llm/request", (req, next) => {
    const out = next(req)                          // 后序:先让内层改完
    const base = out !== null && typeof out === "object" ? out : req
    if (base === null || typeof base !== "object" || !Array.isArray(base.messages)) return out
    const body = MARKER + "\n" + buildText(...)     // 内容每次调用重新算
    if (volatile) appendSystemSection(base.messages, MARKER, body)
    else insertSystemSection(base.messages, MARKER, body)
    report(ctx, base, "我的提醒", body)
    return out
  }, 50)
}
```

规则：

- `priority` 越大越先执行；**先 `next` 再改写**（后序）才会落在内层之后。想当“整条请求
  的最后一块”，必须同时满足“优先级最大 + 后序”（`llm/request` 的注入都用这个办法排尾）。
- 去重不靠调用方：`appendSystemSection` 同名段**原位替换**，`insertSystemSection` 发现
  已有同名段就跳过——两者都不会叠段。marker 用固定标题行，不要用时间/计数这类可变值。
- 注入段单独 `try/catch`：**注入是增强，失败只记日志、原样放行**，不能让整轮失败。
- 每条注入都要有上限（条数/字数/字节），预算写进配置（preset 的 `patch`，不是代码常量）。

## 二、上报：让用户看见，但别再注入一次

请求期注入默认是隐形的。注入完应当上报，聊天里会出现一条
`上下文注入 · <source>` 过程行（默认收起，点开看到正文）：

```ts
function report(ctx, req, source, text) {
  if (typeof req.sessionId !== "string" || req.sessionId === "") return
  try {
    ctx.emit("control/update", {
      sessionId: req.sessionId,
      turnId: req.turnId ?? "",
      kind: "context/injected",
      data: { source, text },
    })
  } catch (_err) { /* 上报是展示层能力,失败不影响注入 */ }
}
```

- `source` 是给人看的来源标签（“工作区上下文”“工具索引”），为空整条忽略；
- **宿主只记录展示，不会再 `session/inject`**：正文已经在这次请求里，重复注入会让模型看到两份；
- 同一轮同一 `source` 只保留一行（宿主按 `source` 去重），多步工具循环重复上报只更新正文；
- 会话没有正在生成的回合时上报会被丢弃——这是正常的，不要为此补发。

## 三、会话注入：这是“事实”，不是“提醒”

用户按“插入”、机器人完成通知、编排任务结果、跨机器人消息走这条：

```text
App.InsertContext / host.context.insert
  → session.inject(一条 user 事件, append-only)
  → agent 下一步组上下文时自然读到
```

- 只用于**信息**（某个任务完成了、对方机器人回了什么）。**新一轮输入不要塞进当前回合**，
  否则两件事会被混成一件。
- 它会进会话日志、进入后续所有请求，写完不能撤销：**可重算的派生数据不要写进来**。
- 它与请求期注入是两条路：需要“每轮都提醒”的纪律用请求期注入，不要用会话注入反复追加。

**开场上下文（问题之前）**：新一轮要带一段“会话事实”时用 `session.prompt` 的 `leading`，
它先写 user 事件、再写问题，所以请求形态是 `[历史][user(上下文)][user(问题)]`：

```text
session.prompt{sessionId, text:"问题", leading:[{text, source}]}
  → 控制层先 append user 事件(来源 control.leading:<source>)
  → agent 再 append user 问题
```

- 同样进历史、可回放；文件变了旧的那条仍留着 —— 只适合“会话初始化/一次性的已知事实”，
  每轮都会变的内容仍走请求期注入。
- `leading` 为空时行为与旧请求完全一致；写失败整轮失败（顺序已破坏，不静默降级）。

## 四、红线（评审直接拒）

- 把召回并进第一条 system，或插在历史对话之前 → 每轮整段前缀失效；
- 用事件做门禁（不调 `next` 来“拒绝”） → 顺序不可靠、不可审计；
- 把派生数据写进 session → replay/resume 读到过期值；
- 注入没有 `try/catch`，异常冒泡打断整轮；
- 上报之后再 `session/inject` 一次 → 模型看到两份；
- 无上限地整文件灌入 → 撑爆上下文（上限是防护，不是产品截断）。

## 五、自检（缺一不算完成）

- [ ] 位置：稳定内容 `insertSystemSection`、易变内容 `appendSystemSection`；没有头部的易变块；
- [ ] 去重 marker 固定；重复经过 waterfall 不叠段；
- [ ] 注入段有 `try/catch`，失败原样返回；
- [ ] 不写 session；要写 session 的是“会话事实”，用 `session.inject`；
- [ ] 有上限（条数/字数/字节），预算来自 preset；
- [ ] 上报 `control/update` + `context/injected`，`sessionId` 为空时跳过；
- [ ] 补一条位置用例：`go test ./platform/bridge -run "TestCachePrefixStableAcrossQuestions"`，
      新注入者再加一条 `…SitsAtTail` 断言（换问法后头段逐字节相同）；
- [ ] 文档：`docs/<插件>.md` 写清“范围 / 位置 / 不变量”，并同步 `plugin-authoring.md` §4.1。

## 六、常见错误

| 现象 | 原因 | 修法 |
|---|---|---|
| 每轮命中率掉到接近 0 | 易变内容用了 `insertSystemSection`，或插在历史前 | 改 `appendSystemSection` |
| 计划/提醒每轮让上一轮重算 | 插在“最后一条 user 之前”，位置每轮漂移 | 放到请求/渲染结果末尾 |
| 提示里出现两份同样内容 | 上报后宿主又注入；或 marker 不固定 | 宿主只展示；marker 用标题 |
| 注入偶发丢失 | 在 `next` 之前按旧 `req` 判断 | 后序：按 `next` 返回的最终请求判断 |
| 用户看不到注入 | 没上报，或 `sessionId`/`turnId` 为空 | 补 `ctx.emit("control/update", …)` |
| 插件故障导致整轮失败 | 注入段没包 `try/catch` | 注入失败回退原请求，只记日志 |

## 七、细读

- 位置与缓存：`docs/plugin-authoring.md` §4.1、`docs/prompt-cache.md`；
- 稳定注入示例：`docs/context-inject.md`、`docs/tool-tool-helper.md`；
- 召回类易变注入：`docs/tool-memory-helper.md`、`docs/retrospect.md`；
- 会话注入与展示：`docs/seam-session.md`、`ada_chat` 的 `App.InsertContext` / `App.NoteAgentContext`。
