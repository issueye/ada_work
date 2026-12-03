# retrospect:会话结束后的回顾与记忆

> 目录:`plugins/core/retrospect`(TS,决策与记忆)+ `plugins/core/retrospect-driver`(Go,触发与调度)。
> 相关:`agent/turn-end`([seam-api.md](seam-api.md))、`ada:llm`([plugin-authoring.md](plugin-authoring.md))、长期记忆 [tool-memory-helper.md](tool-memory-helper.md)。

## 1. 一句话

一轮对话正常结束后,把「用户说了什么、助手答了什么」交给模型判一次:要不要留一条长期记忆。
值得留时,模型从 **归纳 / 汇总 / 反思 / 总结** 里选类型,浓缩成一句话,写进会话回顾记忆文件;
下次请求里,与当前问题有词面重叠的记忆会被注入系统提示。

## 2. 为什么是两段式

| 段 | 归属 | 职责 |
|---|---|---|
| `retrospect-driver`(Go) | 机制 | 监听 `agent/turn-end`;只做一次拷贝,在 goroutine 里调回顾服务 |
| `retrospect`(TS) | 决策 | 判定规则、提示词、解析 JSON、写记忆、召回注入 |

**模型调用不能放在事件监听器里**:内核给单个监听器的上限是 200ms
(`platform/kernel/event.go` 的 `maxListenerTimeout`),一次模型调用远超它。
所以 Go 驱动负责「叫醒 + 后台执行 + 超时/日志」,TS 负责「想什么、记什么」。

反过来,TS 也不适合自己监听事件做长任务:执行层的事件循环按调用边界驱动,
未 await 的工作在调用结束时会被清掉([event-loop.md](event-loop.md))。

## 3. 数据流

```text
agent-loop 一轮结束
  └─ append turn/end(session 事件,事实来源)
  └─ emit agent/turn-end(总线观察事件,文本已截断)
       └─ retrospect-driver:监听器返回 → goroutine
            └─ retrospect.review(payload)  [TS 服务]
                 ├─ 跳过?state!=done / 太短 / 没内容
                 ├─ ada:llm.complete(system+transcript)  ← seam/llm
                 ├─ 解析 JSON 决策
                 └─ ada:fs.read/write /workspace/.ada/retrospect.json
llm/request(下一轮)
  └─ retrospect 的 waterfall(优先级 90)
       └─ 词面重叠够 → 插一段「【会话回顾】…」系统消息
```

记忆文件格式(单文档 JSON,和工作区其它文件一样受 fs 策略约束):

```json
{
  "version": 1,
  "updatedAt": "2026-12-04T00:10:00Z",
  "records": [
    {
      "id": "fnv1a-1a2b3c4d-1764800000000",
      "text": "用户要求始终用中文回答,代码注释也用中文。",
      "tags": ["preference", "中文"],
      "importance": 4,
      "kinds": ["总结"],
      "sessionId": "s1",
      "turnId": "turn-3",
      "createdAt": "2026-12-04T00:10:00Z",
      "fingerprint": "fnv1a-1a2b3c4d"
    }
  ]
}
```

## 4. 配置

preset 的 `patch` 分别作用于两个插件:

| 插件 | 字段 | 默认 | 说明 |
|---|---|---|---|
| `retrospect` | `enabled` | `true` | 关掉后只保留召回,不再触发回顾 |
| | `path` | `/workspace/.ada/retrospect.json` | 记忆文件虚拟路径 |
| | `minChars` | 200 | 一轮的问答总字数低于它就不问模型 |
| | `maxTranscriptChars` | 6000 | 每段送进提示的字数上限 |
| | `model` | 空 | 空表示用 provider 声明的第一个模型 |
| | `maxTokens` | 320 | 判定与记忆都是短结构化输出 |
| | `maxMemories` | 3 | 一次回顾最多写几条 |
| | `maxMemoryChars` | 800 | 单条记忆字数 |
| | `maxRecords` | 200 | 文件里保留的记录上限(超出按「重要度低→旧」淘汰) |
| | `recall` | `true` | 是否在请求里注入召回 |
| | `recallLimit` | 4 | 每次最多注入几条 |
| | `recallMaxChars` | 1200 | 注入段的总字数 |
| | `recallMinScore` | 0.15 | 词面重叠的最低分 |
| `retrospect-driver` | `timeoutMs` | 120000 | 一次回顾的总预算(模型 + 写文件) |

## 5. 事件与错误

- 监听 `agent/turn-end`(总线,emit)。载荷 `TurnEndEvent`:`sessionId`、`turnId`、
  `state`(done / aborted)、`model`、`userText`、`assistantText`、`steps`、`toolCalls`、`usage`。
  **文本由 agent-loop 截断到每段 4000 字**:事件跨 JSON 边界,不能抄整段会话;
  需要全文的插件用 `ada:session.history` 自己分页读。
- `state=aborted` 的一轮不回顾:错误不适合当教训记下来。
- 回顾失败(模型超时、JSON 解析失败、写文件失败)只写日志并返回 `action=skip`,
  **不影响对话结果**;它属于增强能力,不是事实来源。
- 回顾在 goroutine 里跑:进程退出或插件卸载时这次回顾会丢。

## 6. `ada:llm.complete`

脚本侧的模型调用入口,由 bridge 的宿主函数实现:

```ts
import { complete } from "ada:llm"

const res = complete(
  [{ role: "system", content: [{ kind: "text", text: "…" }] },
   { role: "user", content: [{ kind: "text", text: "…" }] }],
  { model: "", maxTokens: 320 },
)
// => { text, model, usage: { inputTokens, outputTokens }, finish }
```

边界:

- messages 最多 64 条、文本合计 48000 字、`maxTokens ≤ 1024`;
- 模型为空时用 provider 声明的第一个模型,不猜;
- provider 的装饰器(重试、计量)生效;
- **不走 `llm/request` 的 waterfall**:那条链上的监听器多由其它 TS 插件注册,
  而一次回顾就在 JS 调用里,再进 JS 会让同一个运行时等自己(200ms 闸门先超时)。
  按模型改写请求的策略(截断、注入、切模型)仍只作用于主循环。

## 7. 与 memory-helper 的关系

| | retrospect | memory-helper |
|---|---|---|
| 写入时机 | 一轮结束后自动 | 模型显式调 `memory_write` |
| 内容 | 归纳/汇总/反思/总结 | 用户事实、偏好、项目约定 |
| 文件 | `.ada/retrospect.json` | `.ada/memory.json` |
| 召回 | `llm/request` 上按词面重叠注入 | 同一条 waterfall,按 BM25 召回 |

两个通道互不覆盖:回顾记住的是「这几轮发生了什么、以后怎么做」,
memory-helper 记住的是「用户说过的稳定事实」。**不要**把同一件事两边都写,
否则提示里会出现两份近似文本。

## 8. 已知边界

- 一次回顾一次模型调用:高频短对话会多花 token,用 `minChars` 与 `enabled` 收口;
- 事件里的文本已截断,长回答的尾部不参与判定;
- 记忆是词面召回,同义改写的问法可能命中不到;
- 记忆文件是工作区普通文件,只读工作区/沙箱/caps 策略下会写入失败(失败只记日志);
- 回顾在 goroutine 里跑,进程退出或插件卸载时这次回顾会丢:一次性宿主(`ada agent`)只完成回合就退出,
  看不到记忆;要看到就用常驻宿主(ACP、桌面);
- 回顾驱动串行执行,同一时刻只有一次回顾,避免读改写丢更新。

## 9. 验证

```powershell
go test ./plugins/core/retrospect-driver/...                # 触发、aborted 跳过
go test ./platform/bridge/ -run TestJSSessionRetrospect -v  # 判定→写文件→召回
go run ./cmd/ada plan --preset examples/retrospect/preset.json
```

端到端要用**常驻宿主**(ACP):回顾在事件之后异步跑,一次性命令退出会把它掐掉。
用 [examples/retrospect/](../examples/retrospect/) 的回放 provider,按 ACP 顺序
`initialize → session/new → session/prompt` 发一轮,约 2 秒后记忆文件出现:

```text
  [js] 回顾已装配:/workspace/.ada/retrospect.json
  [js] 回顾:写入 1 条 总结 — 用户明确了语言偏好
```

写入位置是 `/workspace/.ada/retrospect.json`。没有挂 workspace provider 时,
`/workspace` 落到宿主进程的工作目录(在 `ada_go` 下运行就是 `ada_go/.ada/retrospect.json`);
产品宿主绑定了真实工作区时,它落在那个工作区里。`ada agent` 这类一次性命令只完成回合、
不等回顾,所以看不到文件——这是 §8 记录的同一条边界。

## 10. 发布 preset 里怎么启用

「内置」指插件随包发布、Go 侧已注册(`builtins`)；默认是否启用在 preset 里决定:

| preset | 默认 | 为什么 |
|---|---|---|
| `agent-release` / `acp-release`(回放演示) | 关闭 | 回放 provider 按顺序取定长响应;回顾会多要一次模型调用,把演示脚本打乱 |
| `agent-real-release`(真实 provider) | 开启(`minChars=200`) | 真实模型没有顺序约束;默认带上会话回顾 |
| `examples/retrospect` | 开启 | 示例自带两条回放:一条回合、一条回顾判定 |

桌面宿主(`ada_chat`)的 agent preset 由 `AgentPreset` 指定:用真实 provider 时把它指到
`presets/agent-real-release.preset.json`,或在自定义 preset 里加:

```json
{
  "enable": ["retrospect", "retrospect-driver"],
  "patch": { "retrospect": { "minChars": 200 }, "retrospect-driver": { "timeoutMs": 60000 } }
}
```
