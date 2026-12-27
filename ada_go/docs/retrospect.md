# retrospect:会话结束后的回顾与记忆

> 目录:`plugins/core/retrospect`(TS,触发、判定与写入,单插件)。
> 相关:`agent/turn-end`([seam-api.md](seam-api.md))、`ada:llm`([plugin-authoring.md](plugin-authoring.md))、
> 后台监听 [ts-background.md](ts-background.md)、统一记忆 [single-service.md](../../ada_chat/docs/single-service.md)、
> 模型入口 [tool-memory-helper.md](tool-memory-helper.md)。

## 1. 一句话

一轮对话正常结束后,把「用户说了什么、助手答了什么」交给模型判一次:要不要留一条长期记忆、
要不要把可复用的做法写成技能。
值得留时,模型从 **归纳 / 汇总 / 反思 / 总结** 里选类型,浓缩成一句话,**按块写进宿主常驻记忆**
(user 偏好约束 / project 项目稳定事实 / task 未完成跟进,批 D;分类缺失时宿主走统一记忆旧路)。
临时过程(本轮做了什么、进度、一次性错误)不进长期记忆,进任务工作台文件;回顾只沉淀稳定事实与可复用做法。
形成了排障步骤/检查清单/固定流程时,同时生成一个机器人私有技能(`host.skill.write`)。
(`host.memory.write`,bot 作用域);下一轮由 `memory-helper` 的自动召回统一带进请求,
不需要回顾插件自己再实现一套召回。

## 2. 为什么用后台监听

**模型调用不能放在同步监听器里**:内核给单个监听器的上限是 2s
(`platform/kernel/event.go` 的 `maxListenerTimeout`),一次模型调用远超它。
TS 也不适合自己留定时器:执行层按调用边界驱动,未 await 的工作在调用结束时会被清掉
([event-loop.md](event-loop.md))。

所以回顾注册成**后台监听**:

```ts
ctx.on("agent/turn-end", (payload) => review(ctx, s, payload), {
  background: true,
  timeoutMs: s.timeoutMs,
})
```

事件到达时 bridge 只做一次 JSON 拷贝就返回,回顾在插件自己的运行时里按 `timeoutMs`
(默认 120s、上限 120s)执行;超时或插件卸载会中断该次调用。这套能力见
[ts-background.md](ts-background.md)。

> 历史:`retrospect` 曾经拆成「TS 决策 + Go 驱动(`retrospect-driver`)」两段。
> 后台监听落地后 Go 驱动已删除——它只是在补一个通用能力的缺口。

## 3. 数据流

```text
agent-loop 一轮结束
  └─ append turn/end(session 事件,事实来源)
  └─ emit agent/turn-end(总线观察事件,文本已截断,携带会话上下文)
       └─ retrospect 的后台监听(bridge 拷贝载荷后立即返回)
            └─ review(payload)  [同一运行时,任务预算内]
                 ├─ 跳过?state!=done / 太短 / 没内容
                 ├─ ada:llm.complete(system+transcript)  ← seam/llm
                 ├─ 解析 JSON 决策
                 ├─ ada:host.invoke("memory.write", {text, tags, importance, block, origin:"retrospect"})
                 │    └─ 宿主:会话 → 机器人,强制 bot 作用域,写统一记忆
                 ├─ ada:host.invoke("skill.write", {name,id,description,body})
                 │    └─ 宿主:会话 → 机器人,写私有技能目录(不覆盖同名)
                 └─ ctx.emit("control/update", kind="retrospect/result")
                      └─ 桌面:该轮助手消息下的 message.renderer 实例
                           └─ 内置 UI 插件 review-row 画「记住 N 条 / 未记录(原因)」
```

**没有第二份存储**:回顾不再写 `.ada/retrospect.json`,也不再带召回用的 waterfall。
记忆只有一份,由宿主 `memory.Store` 持有;检索、注入位、去重都在那一层。

**上下文里的会话**:`agent/turn-end` 由 agent-loop 用 `session.WithSession` 的 ctx 广播,
后台任务保留该 ctx,所以 `ada:host` 能拿到当前会话;宿主据此解析出机器人并拒绝跨机器人写入。
事件载荷里的 `sessionId` 只用于日志/关联,不作为写入身份的来源。

## 4. 配置

preset 的 `patch` 作用于 `retrospect`:

| 插件 | 字段 | 默认 | 说明 |
|---|---|---|---|
| `retrospect` | `enabled` | `true` | 关掉后完全不触发(连模型都不调用) |
| | `timeoutMs` | 120000 | 一次回顾的总预算(模型 + 写记忆),即后台监听的任务上限 |
| | `minChars` | 200 | 一轮的问答总字数低于它就不问模型 |
| | `maxTranscriptChars` | 4000 | 每段送进提示的字数上限(与 agent-loop 事件每段截断 4000 对齐,配更大也拿不到更多) |
| | `model` | 空 | 空表示用 provider 声明的第一个模型 |
| | `maxTokens` | 4096 | 判定与记忆都是短结构化输出；预算要留足推理模型的思考 token |
| | `maxMemories` | 3 | 一次回顾最多写几条 |
| | `maxMemoryChars` | 300 | 单条记忆字数(与宿主记忆块条目上限 300 对齐,超了宿主拒写;提示词明示该上限) |
| | `maxSkills` | 1 | 一次回顾最多生成几个技能(0 关闭) |
| | `maxSkillChars` | 1200 | 单个技能正文上限(下限 120,与宿主 skill.write 对齐;提示词明示) |

## 5. 技能生成(host.skill.write)

- 触发条件:这一轮形成了「以后同类问题可以复用的做法」——排障步骤、检查清单、固定流程、
  可复用的命令组合。一次性操作、只对当前文件有效的改动、需求/产品结论不生成技能。
- 模型输出 `skills:[{name,id,description,body}]`;`id` 只能是小写字母/数字/连字符,
  正文是 Markdown(`## 步骤` 等),能独立看懂,不引用本会话临时文件名或密钥。
- 宿主校验名称/描述/正文长度后调用 `App.CreateSkill(scope=bot, body=...)`,
  写入当前会话绑定的机器人私有技能目录,并写 `.ada-skill.json` 来源边车
  (`origin=retrospect`/内容指纹);同名目录已存在返回 `existing`,**不覆盖**用户内容。
- 宿主没有 `skill` 扩展(纯 CLI)时跳过技能、只写记忆;技能写入失败只写日志,
  不影响这一轮的回复。
- 生成侧门禁(记忆批 C):判定前经 `skill.list` 注入已有技能清单(id/名称/描述),
  同主题不重复生成;超限条目整条丢弃不截断(记忆/name/description/body);
  宿主落盘前再校验——记忆过密钥/PII 扫描与跨块/块↔Store 近重复拒绝,
  技能过结构(≥2 条步骤)/密钥/同主题近重复拒绝并点名已有 id;
  重要度默认 3、偏好 4、5 只给用户明确钉死且块内有上限(超限降 4 明示)。
  门禁只拦落盘,不停轮;用户手写不受限。
- 回报:结果里区分 `written`(记忆条数)与 `skillsWritten`(技能个数);
  两者都为 0 才是「未记录」。

## 6. 事件与错误

- 监听 `agent/turn-end`(总线,emit)。载荷 `TurnEndEvent`:`sessionId`、`turnId`、
  `state`(done / aborted)、`model`、`userText`、`assistantText`、`steps`、`toolCalls`、`usage`。
  **文本由 agent-loop 截断到每段 4000 字**:事件跨 JSON 边界,不能抄整段会话;
  需要全文的插件用 `ada:session.history` 自己分页读。
- `state=aborted` 的一轮不回顾:错误不适合当教训记下来。
- 回顾失败(模型超时、JSON 解析失败/输出被截断、写记忆失败)只写日志并返回 `action=skip`,
  **不影响对话结果**;它属于增强能力,不是事实来源。
- 每一轮都留一行结果日志(`回顾:写入 N 条 …` 或 `回顾:跳过(原因)`):
  没有它,日志里分不清「模型判定不值得记」与「监听根本没触发」。
- 全部条目都被宿主去重(`deduped=true`)时返回 `action=skip`、`reason=duplicated`:
  同一句话再记一次只会更新重要度,不该装作写了新记忆。
- 判定结果经 `control/update`(`kind=retrospect/result`)上报,桌面在对应助手消息下发
  「回顾 · 记住 N 条(类型)」或「回顾 · 未记录 · 原因」。这一行由内置 UI 插件
  `review-row` 渲染(槽位 `message.renderer`),换掉它不影响判定与记忆。
  **跳过也要上报**:只写日志的话,用户看到的是「什么都没发生」,与没启用无法区分。
- 回顾是后台任务:进程退出或插件卸载会中断这次回顾;同一插件的后台任务是串行的。
- 技能生成依赖宿主的 `skill` 扩展(桌面会声明);纯 CLI 只写记忆,技能判定被跳过。
  技能正文按 Markdown 存盘,同名目录不覆盖,避免冲掉用户手改的 SKILL.md。

## 7. `ada:llm.complete`

脚本侧的模型调用入口,由 bridge 的宿主函数实现:

```ts
import { complete } from "ada:llm"

const res = complete(
  [{ role: "system", content: [{ kind: "text", text: "…" }] },
   { role: "user", content: [{ kind: "text", text: "…" }] }],
  { model: "", maxTokens: 4096 },
)
// => { text, model, usage: { inputTokens, outputTokens }, finish }
```

边界:

- messages 最多 64 条、文本合计 48000 字、`maxTokens ≤ 4096`;
- 模型为空时用 provider 声明的第一个模型,不猜;
- provider 的装饰器(重试、计量)生效;
- **不走 `llm/request` 的 waterfall**:那条链上的监听器多由其它 TS 插件注册,
  而一次回顾就在 JS 调用里,再进 JS 会让同一个运行时等自己(2s 闸门先超时)。
  按模型改写请求的策略(截断、注入、切模型)仍只作用于主循环。

## 8. 与 memory-helper 的关系

两者写的是**同一份统一记忆**(`host.memory.*`),区别只在「谁决定记、记什么」:

| | retrospect | memory-helper |
|---|---|---|
| 写入时机 | 一轮结束后自动 | 模型显式调 `memory_write` |
| 内容 | 归纳 / 汇总 / 反思 / 总结 | 用户事实、偏好、项目约定 |
| 标识 | 类型并进标签(如 `反思`) | 模型给的标签 |
| 召回 | 由 memory-helper 的 autoRecall 统一召回 | 同一条 `llm/request` waterfall |

**不要**把同一件事两边都写:宿主按「作用域 + 正文」去重,重复只会更新重要度,
但提示里仍然只有一份——重复调用只是浪费一次模型调用。

## 9. 已知边界

- 一次回顾一次模型调用:高频短对话会多花 token,用 `minChars` 与 `enabled` 收口;
- 事件里的文本已截断,长回答的尾部不参与判定;
- **记忆是宿主能力**:没有 `memory` 扩展的宿主(纯 CLI `ada agent`)在第一次触发时跳过
  (原因 `no-host-memory`)并记一行日志,不会白调一次模型,也不会退回写工作区文件;
  检测放在触发时而不是装配期——装配发生在 `hello` 之前,那时宿主的反向能力还没声明;
- 写入只允许 bot 作用域(global/team 由宿主或用户维护),回顾不会越权写共享记忆;
- 回顾在后台任务里跑,进程退出或插件卸载时这次回顾会丢:一次性宿主(`ada agent`)只完成回合就退出;
  要看到结果用常驻宿主(RPC、桌面);
- 后台任务串行执行(每插件并发 1),同一时刻只有一次回顾。
- **推理模型会消耗输出预算**：`reasoning_content`/思考 token 与最终 JSON 共享
  `maxTokens`。早期 320 的预算会被较长对话的思考吃光，表现为空 `content` 或
  被截断的 JSON，界面却只显示「模型没有给出可解析的判定」。默认预算已提高到 4096；
  若仍达到上限，结果会明确报「模型输出被截断」并记录 `finish`/`outputTokens`/`maxTokens`。

## 10. 验证

```powershell
go test ./platform/bridge/ -run "Retrospect" -v   # turn-end → 判定 → memory.write;短对话跳过;没有宿主记忆时禁用
go test ./platform/bridge/ -run "CachePrefix"     # 易变注入(记忆召回)仍在历史之后,前缀不被问法打散
go run ./cmd/ada plan --preset examples/retrospect/preset.json
```

端到端要用**常驻宿主**(自研 RPC):回顾在事件之后异步跑,一次性命令退出会把它掐掉。
用 [examples/retrospect/](../examples/retrospect/) 的回放 provider,按 RPC 顺序
`hello → session.create → session.prompt` 发一轮,在宿主日志里能看到:

```text
  [js] 回顾已装配:写入宿主统一记忆(bot 作用域)
  [js] 回顾:写入 1 条 总结 — 用户明确了语言偏好
```

桌面宿主(`ada_chat`)里对应的是「记忆」页:那条记录的作用域是 `bot:<id>`,
正文就是模型浓缩的那句话,标签里有 `总结` / `反思`。

## 11. 发布 preset 里怎么启用

「内置」指插件随包发布、Go 侧已注册(`builtins`);默认是否启用在 preset 里决定:

| preset | 默认 | 为什么 |
|---|---|---|
| `agent-release` / `workspace-release`(无宿主) | 关闭 | 没有 `host.memory.*`,开了也只会被装配期关掉 |
| `rpc-release`(回放演示 / 桌面默认) | 关闭(桌面对真实供应商时用 `ADA_RPC_ENABLE_PLUGINS` 打开) | 回放 provider 按顺序取定长响应;回顾会多要一次模型调用,把演示脚本打乱 |
| `agent-real-release`(真实 provider) | 开启(`minChars=200`) | 真实模型没有顺序约束;默认带上会话回顾 |
| `examples/retrospect` | 开启 | 示例自带两条回放:一条回合、一条回顾判定(要在 RPC 宿主里才看得到写入) |

桌面宿主(`ada_chat`)按机器人进程注入开关:

```text
ADA_RPC_ENABLE_PLUGINS=retrospect     # 供应商不是 replay 时注入
```

`ada rpc` 在装配前先应用 enable、再应用 `ADA_RPC_DISABLE_PLUGINS`,
所以用户在插件列表里停用 `retrospect` 仍然优先。想在某台机器上永久关掉它,
也可以直接改 preset:

```json
{
  "disable": ["retrospect"]
}
```
