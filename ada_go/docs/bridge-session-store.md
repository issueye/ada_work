# bridge：`ada:session` 与 `ctx.store`

> 实现：`ada:session` 贡献者住 `plugins/seam/session/hostmod`（反转注册第二批）；`ctx.store`/`ada:store` 私有 KV 仍在 `platform/bridge/session_store.go`；相关：[plan-plugin.md](plan-plugin.md)、[seam-session.md](seam-session.md)、[m2-execution.md](m2-execution.md)。

## 1. `ada:session`

```ts
import { current, append } from "ada:session"
import { amendBrief } from "ada:brief" // 契约修订独立命名空间，清单 host 须声明 "brief"
```

| 方法 | 行为 |
|---|---|
| `current()` | 返回 `{id, title, workspace, execMode?, kind?, brief?}`；没有会话上下文时返回 `null` |
| `append(kind, data)` | 追加一条插件自有 session 事件，返回 `seq` |
| `history(from?, limit?)` | 返回 `seq >= from` 的事件，默认 `from=0`、`limit=50` |
| `recent(limit?)` | 返回最近 N 条事件，默认 20 |
| `amendBrief({section, text, supersedes?, reason})`（`ada:brief`） | 契约修订（append-only）：只能新增交付/验收条目或 supersede 同段现行条目，返回修订记录（含新条目 id，与宿主复核分配一致，不一致宿主拒绝留痕不改号）；写 `plugin:brief/amended` 事件，宿主复核落契约并在汇报明示；无契约/删改式修订报错且被拒尝试写留痕事件进汇报风险。独立命名空间使契约写能力进权限面：只声明 `session` 的插件拿不到，声明 `brief` 扩大权限面走 consent |

事件形状：`{seq, type, ts, turnId?, stepId?, source, ignorable?, data?}`，
`data` 保持原始 JSON。
读取限制：`limit` 最大 200、结果 JSON 最大 256 KiB；超限报错，按 `from`
分页而不是静默截断。没有会话上下文时 `history/recent` 都会报错。

`append` 的约束：

- 事件类型由宿主生成：`plugin:<插件 id>/<kind>`，并强制 `Ignorable=true`；
  TS **不能**伪造 `user/message`、`assistant/message`、`tool/*` 这些模型可见事件；
- `kind`：≤64 字节，只允许 `[a-z0-9._/-]`；
- `data`：合法 JSON，≤64 KiB（默认 `null`）；
- 只在有会话上下文的工具调用里可用；没有会话时报错。

用途：按会话键控的外部存储、记录插件自己的观察结果、给 `session.load`
留下可回放的插件事件。模型可见的对话消息仍由 `core/agent-loop` 写。

模式感知只读投影（批 1）：`current()` 的 `execMode`
（`robot`/`agent`）、`kind`（`main`/`side`/`task`）、`brief`
（本轮任务契约 `{goal,kind,deliverables,acceptance,boundaries,decisions}`，
限长口径见技能 `references/ui-plugin.md` §3.1）来自会话 `Meta`，由宿主
经 control 层 `session.create`/`session.prompt` 的加法字段声明；宿主未
声明的会话（直连 agent、子代理会话）三字段缺省，AGENT 模式/无契约时
`brief` 缺省——缺省即未知，不伪造。插件按模式分流只读这些字段，不再
解析 preamble 文案嗅探。投影不进 kernel contract v1，只落 seam
（`session.Meta`）与 hostMethods 加法字段。

安全提示：事件里可能包含模型对话、工具参数与结果；脚本不得把 secret
写进事件、日志或 store。

## 2. `ctx.store` / `ada:store`

apply 期间可以用 `ctx.store`，工具里可以：

```ts
import { get, set, remove, list } from "ada:store"
```

两者是**同一个实例**（同一个 bridge 插件实例内）。

| API | 说明 |
|---|---|
| `get(key)` | 缺失返回 `null` |
| `set(key, value)` | 值是任意可 JSON 序列化的 JS 值 |
| `remove(key)` | 删除键 |
| `list(prefix?)` | 排序后的键数组 |

限制：key ≤128 字节、value ≤64 KiB、最多 1000 个键；超限报错，不截断。

生命周期：**进程内、随插件 fiber 卸载丢弃**。重启或重载后为空——
它不是持久存储；需要持久化时要等 storage seam，不要把 store 当数据库。

## 3. `ctx.sessionStore`（会话级 KV）

`ctx.store` 的作用域是**插件实例**：同一进程里所有会话共用一个 map。
需要「按会话隔离的派生状态」（例如某个会话读到了哪些文件、哪些注入已经做过）时，
用 `ctx.sessionStore`：

```ts
ctx.sessionStore.get("lastRead")
ctx.sessionStore.set("lastRead", path)
ctx.sessionStore.list("inject:")
ctx.sessionStore.delete("lastRead")
```

| API | 说明 |
|---|---|
| `get(key)` | 缺失返回 `null`；**读不创建作用域** |
| `set(key, value)` | 写当前会话的作用域 |
| `delete(key)` | 删除键；键不存在也成功 |
| `list(prefix?)` | 当前会话的键数组（排序） |

边界：

- **没有会话上下文时报错**，不回落到全局 store（回落会让 A 会话的状态出现在 B 会话里，
  而这种串味在界面上看不出来）；
- 作用域按**会话 id** 划分，最多保留 64 个作用域，超出按 LRU 淘汰最久未用的；
  单作用域最多 256 个键；key ≤128 字节、value ≤64 KiB；
- 与 `ctx.store` 一样是**进程内、随插件 fiber 卸载丢弃**，不是持久存储。

## 4. 失败语义

- 没有会话：`current()` 返回 `null`，`append()` / `ctx.sessionStore.*` 抛错；
- store 超限：抛错；
- 值里有函数/循环引用：序列化失败并抛错。

## 5. 示例

```ts
import { current, append } from "ada:session"
import { get, set } from "ada:store"

export function apply(ctx: any) {
  ctx.store.set("boot", Date.now())
  ctx.tool({ name: "demo", input: { type: "object" } }, () => {
    const sess = current()
    const n = Number(get("n") || 0) + 1
    set("n", n)
    if (sess) append("note", { sessionId: sess.id, n })
    return JSON.stringify({ sess, n })
  })
}
```

## 6. 测试

```powershell
go test ./platform/bridge -run 'TestJSSessionAndStore|TestJSSessionHistory|TestJSPlanModule'
go test ./platform/bridge -run 'TestSessionStore'
go test ../ada_jsrt/jsrt -run TestHostPlanCallbacks
```

`TestJSSessionAndStore` 覆盖：会话身份、插件事件前缀与 `Ignorable`、
store 跨调用保留、`ctx.store` 与 `ada:store` 共享实例、无会话时 `current()=null`。
`TestJSSessionHistory` 覆盖：`history`/`recent` 的范围、原始 `data` JSON、
超限报错与无会话报错。
`TestSessionStore*` 覆盖：会话间隔离、全局 store 仍跨会话共享、无会话报错、
超过上限时 LRU 淘汰最久未用的作用域。

## 7. 边界

- 事件读取是只读且有界的（默认 50、最大 200 条、256 KiB）；
- 没有持久化 store（跨重启/跨进程）；
- store 只对同一插件实例可见，不是全局 KV；
- `ctx.sessionStore` 的淘汰是 LRU 且不落盘：被淘汰会话的状态会丢失（派生状态应可重建）；
- 插件事件不会进入模型上下文（`ModelVisible` 不包含 `plugin:*`）。
