# memory-helper：长期记忆的模型入口（宿主统一记忆）

> 目录：`plugins/tool/memory-helper`（TS 插件）。它**不持有存储**：记忆由桌面宿主
> `ada_chat` 的统一记忆服务管理（`memory.Store` 接口 + 内置文件实现），插件只做
> 工具转发、自动召回与请求尾部注入。契约见
> [seam-host.md](seam-host.md) 与 [single-service.md](../../ada_chat/docs/single-service.md)；
> 编排共享记忆见 [orchestration.md](../../ada_chat/docs/orchestration.md) §8。

## 1. 为什么会变成这样

旧实现是「每个机器人一份 `data/memory.json`」：进程按工作区分组，每个进程各自读一份
文件、各自维护缓存。结果是同一个事实会同时存在于多个机器人、多份进程缓存里，跨会话
共享只能靠人肉复制。统一记忆的前提是**单写者与单一事实来源**，所以存储上移到宿主，
agent 侧只留客户端。

## 2. 数据与作用域

所有记忆存在宿主的一个库里（默认 `<家目录>/memory.json`，由 `memory.Store` 实现决定）。
每条记录带作用域：

| 作用域 | 可见性 | 谁能写 |
|---|---|---|
| `global` | 所有机器人 | 宿主/用户 |
| `bot:<id>` | 只有这个机器人 | 该机器人的 agent（默认） |
| `leader:<leaderId>` | 名单成员读 | 宿主 / 名单成员经 `memory_write(scope="leader")` |
| `session:<id>` | 单次会话 | 宿主（预留） |

读取时宿主按「当前机器人」算出可见集合，再交给服务检索；**agent 不能自己声明 scope**，
写 `global` 会被拒绝；`leader` 作用域只接受自己所在名单。

## 3. 工具

| 工具 | 参数 | 行为 |
|---|---|---|
| `memory_write` | `text`、`tags?`、`importance?`、`scope?`、`block?` | 写自己的 bot 作用域；同作用域正文相同则合并（幂等）。`block=user/project/task` 写常驻记忆块（批 D，有容量上限、超限淘汰低重要度旧条目并在结果明示）；persona 只许用户写。临时过程/进度/一次性错误不写长期记忆，写任务工作台文件 |
| `memory_search` | `query`、`limit?` | 在可见作用域里检索，返回 id/作用域/重要度/正文摘要 |
| `memory_list` | `scope?`、`limit?`、`offset?` | 按更新时间倒序列出可见记录 |
| `memory_read` | `id` | 读一条完整正文（越权/不可见会拒绝） |
| `memory_update` | `id`、`text?`、`tags?`、`importance?` | 只能改自己写的 bot 记忆 |
| `memory_forget` | `id` | 只能删自己写的 bot 记忆 |
| `memory_stats` | — | 可见范围内的条数与占用 |

工具都通过 `host.memory.*` 调用宿主；`sessionId` 由适配器填入，宿主用会话绑定解析机器人。
**没有宿主连接时（`ada agent` 直跑）工具会返回「没有会话身份/宿主未提供记忆服务」**——
记忆是宿主能力，headless 模式不再提供。

## 4. 自动召回

preset 里 `autoRecall: true` 时，插件在 `llm/request` 上注册 waterfall（优先级 120）：

1. 取最后一条用户消息作为查询（工具结果不参与，避免被工具输出带偏）；
2. 调 `host.memory.search`（`recallLimit` 默认 5）；
3. 命中则以「【长期记忆】」段**追加到请求末尾**（`ada:prompt.appendSystemSection`），
   按 `recallMaxChars`（默认 1200）截断；
4. 上报 `control/update {kind:"context/injected", source:"记忆召回"}`，桌面显示为
   可展开的「上下文注入 · 记忆召回」行。

放末尾是为了前缀缓存：召回内容每轮都可能变，放到历史对话之后，前面的 system、技能
清单、工具索引与历史都还能命中。

## 5. 配置

| 键 | 默认 | 说明 |
|---|---|---|
| `autoRecall` | `false` | 是否每轮自动召回（发布 preset 打开） |
| `recallLimit` | 5（1–20） | 召回条数 |
| `recallMaxChars` | 1200（200–8000） | 注入段的最大字符数 |

没有 `path`、`maxRecords`、`dedupeThreshold`、`defaultScope` 这些键了：路径与容量由存储
实现决定，精确去重由服务负责（同作用域同正文合并），作用域由宿主按身份计算。

## 6. 验证

- `ada_chat`：`internal/app` 的记忆作用域/导入/替换实现用例；
  `internal/bot` 的宿主身份与所有权用例。
- `ada_go`：`platform/bridge` 的「易变注入在请求末尾」组合用例改用替身注入器，
  不再依赖 memory-helper 的存储。

## 7. 已知边界

- 只支持桌面宿主；headless 无记忆（有意为之，见 ADR/设计文档）。
- 检索是词面（ASCII 整词 + CJK 二元组 + 重要度），不含向量；换向量实现只需实现
  `memory.Store`。
- 编排共享记忆与个人记忆同在一个 Store（`leader:<leaderId>` / `bot:<id>`）：
  `pinned` 映射 `importance=5`，`key` / 作者 / task 等字段放在 `Record.Meta`；
  成员用 `memory_write(scope="leader")` 写共享记忆（多个名单时写 `leader:<leaderId>`）。
  旧 `team:` 作用域启动时清除并报条数，不迁移。
