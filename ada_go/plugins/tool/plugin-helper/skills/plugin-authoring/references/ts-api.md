# TS 插件 API(agent 侧)

## 1. 代码形状

```ts
export function apply(ctx, config) {
  ctx.log("装配完成")
  ctx.tool({ name: "my_tool", summary: "一句话", input: { type: "object" } }, (args) => {
    return { status: "ok", content: "结果" }
  })
}
```

- **ESM only**;`apply` 必须可重入、**无模块级状态**(状态放 `ctx.store`);
- 允许 `async`:`apply`、工具处理器、事件监听器都可以 `await`(执行层事件循环驱动它);
- **不要靠遗留定时器做后台工作**——未 await 的定时器会在调用结束时被清掉;周期性工作用 `sched`;
- 导出即可,不需要注册表;编译是装配时用内置 esbuild 做的(没有 Node 环境)。

## 2. ctx 能力

| 能力 | 说明 |
|---|---|
| `ctx.log(msg)` | 写宿主日志(没有 `console`) |
| `ctx.tool(spec, handler)` | 注册一个给模型用的工具 |
| `ctx.provide(name)` | 对外提供服务名 |
| `ctx.inject(name)` | 取一个已装配的服务 |
| `ctx.emit(event, payload)` | 广播事件 |
| `ctx.on(event, handler, opts?)` | 监听事件;`{ background: true, timeoutMs }` 注册**后台监听** |
| `ctx.waterfall(event, handler, priority)` | 请求改写类,`priority` 越大越先执行(0 与省略等价) |
| `ctx.effect(fn)` | 注册副作用,卸载时回收 |
| `ctx.store` | 插件私有 KV(会话/插件作用域),不写模块级变量 |

后台监听(`background: true`):事件到达时宿主只做一次 JSON 拷贝就返回,处理在插件自己的运行时里
按任务预算执行(默认 30s,上限 120s)。适合回顾、索引这类「由事件触发、但超过监听器 2s 上限」的工作。

`waterfall` 的优先级参考值:`context-inject` 200、后台结果 150、记忆 120、技能 100。
需要确定顺序的插件应显式给值——事件顺序默认不可靠。

## 3. 工具定义

```ts
ctx.tool(
  {
    name: "read_many",              // 必须全局唯一,kebab/snake 均可,建议 snake_case
    summary: "一句话说明(模型会读)",   // 必填
    readOnly: true,                 // 参与审批与并行判定
    timeoutMs: 15000,               // 可选,缺省由策略决定
    input: {                        // JSON Schema
      type: "object",
      required: ["paths"],
      properties: { paths: { type: "array", items: { type: "string" } } },
    },
  },
  (args) => {
    return { status: "ok", content: "…", details: { n: 2 } }
  },
)
```

- 返回值可以是**字符串**,或 `{status, content, details}`;`status` 取 `ok|denied|error|timeout`;
- `content` 是模型看到的东西,`details` 给界面(折叠区、结构化展示);
- `readOnly: true` 的工具才可能被并行执行;
- 抛异常 = 工具失败(模型看到错误文本),错误信息要可读、不要抛 JS 栈。

## 4. 可用模块

| 模块 | 能力 |
|---|---|
| `ada:fs` | `read` / `write` / `edit` / `search` / `list`(走 fs seam 的装饰器链) |
| `ada:shell` | `run` / `exec`(走 shell seam:沙箱、workspace、审批照常生效) |
| `ada:secrets` | `get`(按名取密钥) |
| `ada:plan` | `get` / `set` / `update` |
| `ada:session` | `current` / `append` / `history` |
| `ada:store` | 插件私有 KV |
| `ada:prompt` | `section` 注册系统提示段;`hasSystemSection` / `insertSystemSection`(按 marker 去重) |
| `ada:workspace` | `info` / `list`(只读,不含宿主路径) |
| `ada:tools` | `list` / `invoke`(可见工具枚举与按名调用,内层仍走 scope/审批/超时) |
| `ada:sched` | `next`(5 段 cron 的下一次触发) |
| `ada:subagent` | `run`(一次委派,父会话/工具范围/实时进度由宿主补全) |
| `ada:jobs` | `run` / `get` / `list` / `wait` / `cancel` / `takeCompleted`(后台命令) |
| `ada:host` | `read` / `write` / `caps` / `invoke`(宿主反向能力与扩展方法调用;`run` 与 terminal 已按 ADR 0026 删除)。`invoke(method, params)` 的方法必须在清单 `hostMethods` 声明,且 `host` 含 `"host"`、`inject.required` 含 `host`,否则 `EDENIED`/装配失败;全栈 bus 通道见 `references/fullstack.md` |
| `ada:env` | `expand`(展开配置里的 `${VAR}` 占位符;拒绝密钥类变量;需 `host:["env"]`) |
| `ada:tool` | `errText`/`ok`/`fail`/`denied`/`clip` 等纯函数助手(核心模块,不占 host 白名单) |
| `ada:ask` | `ask` / `notify`(向用户提问或发通知) |
| `ada:llm` | `complete`(一次独立的模型调用) |
| `node:*` | 宿主内置的 Node 兼容模块(`node:fs` / `node:path` / `node:http` / `node:crypto` …) |

`ada:fs` / `ada:shell` **一定经过策略装饰器链**:沙箱、workspace、caps、审批仍然生效,
插件绕不过去,也不该试图绕。

**模块可用性由清单 `host` 白名单决定**:未声明的命名空间模块被裁掉、
import 直接失败(未声明 `host` = 零命名空间,内置也不例外)。import 了
什么就声明什么,只声明实际用的;`ada check <目录>` 会静态核对
import/invoke 与 `host`/`hostMethods` 声明是否对齐。字段口径见
`references/manifest.md` §3。

## 5. 可用全局

`fetch` / `Headers` / `Request` / `Response` / `URL` / `ReadableStream` / `AbortController`
(执行层安装的 `webapi`)。

- **没有 `console`**:日志用 `ctx.log`;
- `fetch` 与 `node:http` 一样是**直连**(没有逐主机门禁),需要超时/取消时自己用 `AbortSignal`。

## 6. 事件

- 总线事件:`域/动词`,如 `turn/before`、`tools/pre-execute`、`llm/request`、`fs/observe`;
- 会话事件类型:`tool/result`、`assistant/message`(单数);
- 改写用 `waterfall`,阻止用装饰器/guard——**事件不是门禁**。

## 7. 注入上下文(以及怎么让用户看见)

「上下文注入」= 在模型调用前把一段内容并入请求,不是发一条用户消息。它默认**隐形**:
只改请求、不写会话,界面上没痕迹。所以注入类插件应当**上报**(上报只是展示,不阻断本轮)。
位置按稳定性选:稳定内容插在首条 `system` 之后,每轮易变的内容追加到请求末尾(前缀缓存)。

| 插件形态 | 上报方式 | 效果 |
|---|---|---|
| 桌面 UI 插件 | `ctx.api.callAsync('host','context.insert',{sessionId,text,source})`,清单 `ui.capabilities` 声明 `host.context.insert` | 真的插进当前回合,并留一行注入记录 |
| agent 侧插件 | `ctx.emit('control/update',{sessionId,turnId,kind:'context/injected',data:{source,text}})` | 控制层 → 自研 RPC `ev:'update'`(`control.Update` 零映射)→ 宿主只记录展示,不再二次注入 |

```ts
ctx.waterfall("llm/request", (req, next) => {
  if (req && Array.isArray(req.messages)) {
    req.messages = mergeSystem(req.messages, body)          // 真正注入
    if (typeof req.sessionId === "string" && req.sessionId !== "") {
      try {
        ctx.emit("control/update", {
          sessionId: req.sessionId, turnId: req.turnId ?? "",
          kind: "context/injected", data: { source: title, text: body },
        })
      } catch (_err) { /* 上报失败不影响注入 */ }
    }
  }
  return next(req)
}, 50)
```

约定:`source` 为空则整条忽略;`text` 的宿主侧上限只是防护(当前 128 KiB),正常长度
必须完整可回看,限高交给界面滚动区;**同一轮同一 source 只保留一行**
(多步循环重复上报只更新正文);宿主侧上报不会再 `session/inject`。

## 8. 验证

```powershell
go run ./cmd/ada check <插件目录>                                  # 清单 + 声明诊断 + 编译 + 自动最小 preset 计划/能力
go run ./cmd/ada check <插件目录> --smoke <工具名> --args '<JSON>' # 真实装配并驱动一次工具调用(隔离临时工作区)
go run ./cmd/ada plan --preset <preset>   # 整份组合的装配顺序与 pending
go run ./cmd/ada inspect --preset <preset> # 服务/effect/装饰器链
```

单目录 check 不需要先写 preset:它按 `inject`/`host` 自动拼最小 preset。
冒烟没有桌面宿主,反向方法(`bus.publish` 等)会 `EUNIMPLEMENTED`,工具
应降级而不是失败。改完插件调 **plugin_activate** 热重载:保存不自动热载(无文件监听),
显式激活才换版,失败回滚旧版;落等级目录的生成即可装配,不用改 preset。
