# team-helper — 项目组信息、需求/问题登记与共享记忆

> 契约来源：[seam-host.md](seam-host.md) 的宿主反向能力、`ada_chat` 的 RPC 客户端。
> 实现：**TS**（`plugins/tool/team-helper/plugin.ts`），通过 `ada:host.invoke` 调用宿主 `team/*`。
> 当前任务默认在团队工作区的项目副本里执行，结果按基线应用；冲突会保留副本并报告。

## 1. 它解决什么

项目组由宿主 `ada_chat` 管理：共享基准工作区、leader、成员和团队记忆都在宿主侧。
`team-helper` 让组内机器人能：

- 看清自己所在的项目组、成员、leader、基准工作区和任务统计；
- 在需求/问题登记簿里登记、查询并更新项目组工作项，再按 `itemId` 指派任务；
- 读写**团队共享记忆**（所有成员可见），同时保留自己的 `memory-*` 个人记忆。

| 工具 | 作用 | 宿主方法 |
|---|---|---|
| `team_create` | 创建一个项目组并**自任 leader**（名字必填；工作区绝对路径，省略则沿用自己的工作区；`createWorkspace` 可先把目录建出来；`isolation` 选 `copy`（默认，项目副本）或 `shared`（共享工作区）） | `team.create` |
| `team_info` | 项目组快照：成员、leader、工作区、隔离模式、共享插件、记忆/任务/需求问题统计，以及其他成员最近的可复用会话 | `team.info` |
| `team_item_add` | 登记一条需求（`requirement`）或问题（`issue`）：标题、说明、优先级 | `team.item.add` |
| `team_item_list` | 查看登记簿；可按 kind/status/关键词过滤 | `team.item.list` |
| `team_item_update` | 更新登记项的状态（待处理→处理中→完成→关闭）、优先级、标题或说明 | `team.item.update` |
| `team_assign` | 按已登记的 `itemId` 把任务指派给成员；`to` 只接受成员数字 `botId`（不接受名字）；可选 `reuseSessionId` 接续旧会话或 `branchFromSessionId` 从旧会话分支。默认立即返回，完成后结果回到 leader 会话 | `team.assign` |
| `team_tasks` | 列出任务，可按状态/成员过滤 | `team.tasks` |
| `team_progress` | 看运行中任务的最新正文片段、最近工具、耗时与空闲时长（只读） | `team.progress` |
| `team_result` | 读取任务结果（可分段） | `team.result` |
| `team_cancel` | 取消任务（leader 或执行者） | `team.cancel` |
| `team_resolve` | 逐文件裁决任务副本的冲突/写集外文件（decisions：路径 -> copy 取副本/source 取源/skip 跳过；整批先校验，.ada 与硬排除永不回写） | `team.resolve` |
| `team_steer` | leader 向正在执行的任务注入提示（`hint`）或正式警告（`warning`） | `team.steer` |
| `team_stop_session` | leader 立即停止成员正在生成的会话当前回合（关联运行中任务同时取消收尾） | `team.stopSession` |
| `team_memory_add` | 写一条团队记忆；支持 `tags` / `pinned` / 幂等 `key` | `team.memory.add` |
| `team_memory_search` | 搜索团队记忆（正文/标签子串） | `team.memory.search` |
| `team_memory_list` | 列出团队记忆（固定/最近优先） | `team.memory.list` |
| `team_memory_forget` | 删除一条团队记忆（作者或 leader） | `team.memory.forget` |

## 2. 身份与权限

- 机器人身份由控制连接绑定决定，模型不能指定/伪造；`sessionId` 由 `ada:host.invoke` 自动补。
- **建组**：`team_create` 的 leader 就是发起会话的机器人（不能替别人建组）。
  一个机器人只能在一个项目组里；已在组里时返回「先退出再加入」。
  工作区必须是绝对路径且存在（或显式 `createWorkspace=true` 让宿主建出来）——
  相对路径会随进程 cwd 漂移，而项目组要长期记住它。
- 不在项目组里的机器人调用返回明确错误（“当前机器人不在项目组里”）。
- **隔离模式**只有 `copy` 和 `shared` 两种：`team_create` 的枚举里没有 `worktree`，传了会被工具的
  参数校验挡下，不会发请求到宿主。存量数据里的 worktree 组还没实现，`team_info` 会标
  「尚未实现，任务不会派发」，并提示让用户在项目组设置里改成 copy 或 shared。
- 团队记忆存在宿主统一记忆服务的 `team:<id>` 作用域，写由宿主串行；作者可删自己的记录，
  leader 可删任意记录。
- 需求/问题的 `team_item_add` / `team_item_update` 由组内成员调用（界面用户也可更新状态）；
  登记项和任务都带 `TeamID`，宿主只允许本组成员读写/关联本组的项。
- 个人记忆由桌面宿主的统一记忆服务保存（scope=`bot:<id>`），不再有每机器人记忆文件；`memory-helper` 只做客户端。原先的
  `.ada/team/memory/private-<botID>.json`，避免多人共写同一个 JSON。

## 3. 需求/问题登记、指派与执行监控

leader 的职责边界只有：需求/问题分析 → 登记 → 分配 → 监控执行 → 纠偏 → 验收汇总。
leader 不亲自改代码、代跑测试或替成员完成任务；`team_prompt`、项目经理 instruction 与
project-delivery 技能都写明了这条边界（详见
[team-leader.md](../../ada_chat/docs/team-leader.md)）。

- **先登记，后指派**：leader 完成分析后先用 `team_item_add` 登记要做的需求与发现的问题
  （一项一条，说明写背景、范围、验收标准；问题写现象、复现、期望与实际）。
- **只按数字 botId 指派**：`team_assign.to` 的 schema 是 `integer`（`minimum: 1`），
  从 `team_info` 成员列表的行首 `botId` 取值；处理函数也拒绝名字、数字字符串、0 与负数。
  宿主 RPC 的 `to` 必须是 JSON 数字，后端 `TeamTaskAssign*` 只按数字 id 查成员。
- `team_assign` 的 schema 把 `itemId` 列为必填；未登记就先调用 `team_item_update` 打开
  旧项或重新登记。宿主还会校验 `itemId` 属于本组且未完成/关闭。
- `team_item_update` 可把登记项设为 `open` / `in_progress` / `done` / `closed`；用 `team_item_list`
  随时查登记簿（返回 `taskIds`，可以看到哪些任务在跟这项）。
- 指派成功后新任务带 `itemId` 回指登记项，登记项记录 `taskIds`；`open` 的登记项会自动变成
  `in_progress`。验收后由 leader 用 `team_item_update` 标记 `done` / `closed`，不会因为
  单个任务结束就自动算完成。
- `team_info` 会给其他成员列出最近 6 条可复用会话（`sessions[]`：`id/title/preview/taskId/taskStatus`）。
  有连续上下文的跟进任务可将其中 id 传给 `team_assign` 的可选 `reuseSessionId`；不传或传 0
  就新建任务会话，独立任务应新开。同一会话有排队/运行中的任务时、或会话正在生成时不能复用。
- 需要让同一个成员的多个任务共用「以前已经分析过的上下文」时，传 `branchFromSessionId`：
  宿主把来源会话的消息深拷贝成一条新的分支会话（标题「原标题（分支）」，记
  `BranchFromSessionID`），再把任务接到这条新会话上；来源会话不被修改，可对同一来源反复
  分支出多个并行任务。`branchFromSessionId` 与 `reuseSessionId` 互斥。来源必须属于目标成员、
  未归档、不是正在生成，否则拒绝（先 `team_stop_session` 或等结束）。

### 3.1 监控与纠偏

- `team_progress(taskId)` 只读当前执行快照：状态、耗时、距最近活动的秒数、最新一条助手
  正文（可能仍在生成，不代表完成）、最近 5 个工具调用及 running/done/failed 状态、已纠偏
  次数。长空闲（≥60 秒）会输出提醒。完成后仍用 `team_result` 读最终结果。
- 发现任务偏离原任务说明、验收标准、禁止边界/写集，或缺约束、长期无进展时，leader
  立即调用 `team_steer(taskId, level="hint"|"warning", message=...)`。`level` 缺省是
  `hint`；`warning` 是要求立即停止偏离并纠正的正式警告。
- `team.steer` 走现有的 `session/inject` 上下文通道，不新开任务、不改 brief；只有当
  `team_tasks` 显示任务 `running` 时才能注入（排队/已结束会被拒绝）。成功后任务会话的
  过程行会出现「上下文注入 · leader 提示」或「leader 警告」，`TeamTask.SteerCount` /
  `LastSteerAt` 记录次数与最近时间。
- 只有本组 leader 能 `team_steer`；非 leader 报错。注入失败（没有运行中的回合/引擎
  不支持）不会增加 `SteerCount`，leader 可用 `team_progress` 确认状态后重试或取消重派。
- 提醒后用 `team_progress` 确认是否纠正；仍不纠正再次 `warning`，必要时
  `team_cancel` 后重派，并 `team_item_add(kind="issue")` 登记偏离问题。不要等结束后才提出。
- `team_stop_session(botId, targetSessionId?, reason?)` 是 leader 的强制停止入口：只允许
  本组 leader 停止其他成员的会话（不能停自己或跨组）。`botId` 必须是 `team_info` 里的数字
  成员 id；`targetSessionId` 省略时选该成员最近更新的、正在生成的会话。停止会把当前回合的
  消息标为「已停止生成」、清空排队消息并通知引擎 cancel；若这条会话正在执行 running 团队
  任务，则任务按 canceled 收尾（原因写入 `TeamTask.Error`，停任务进程、回收订阅、通知 leader，
  并继续派发该成员的下一个排队任务），不会留下永远 running 的幽灵任务。

- `team_assign` 由 leader 调用；目标必须是同一项目组其他成员的数字 `botId`；
- 默认每个任务新开托管任务会话；`reuseSessionId` 选中目标成员的一条已有会话时，
  在该会话里继续（保留上下文和原标题，不再新建 `Session`，`TeamTask.SessionID` 直接指向它）；
- `branchFromSessionId` 选中来源会话时新建一条独立分支会话（深拷贝消息与工具摘要，
  清空 agent 会话 id），`TeamTask.ReuseSessionID` 指向新分支、`TeamTask.BranchFromSessionID`
  指向来源；原会话和它的任务都保持不动；
- 默认 `wait:false`：立即返回任务 id，完成后宿主把结果作为新消息送回 leader 会话；
- `wait:true` 会阻塞当前 TS 工具轮（同一轮的 `bot_send` 等工具会被饿住），只在确实需要同步结果时用；
- 一次模型步骤发多个 `team_assign` 就是并行；拿一个再发下一个就是串行；
- 默认新开的任务会话挂在执行成员的侧栏会话列表里（只读、标题带「任务 · …」），可从成员名下回看
  过程，也可从任务板按任务打开；结果同时写入任务记录，也落 `.ada/team/tasks/<id>/result.md`；
- 复用会话在任务开始前不改原会话；若被选会话已归档、不属于目标成员、属于别的项目组、
  正在生成或已被未结束任务占用，`team_assign` 会明确拒绝，不会悄悄换成新会话。
- 任务在 `.ada/team/copies/task-<id>` 副本里执行；完成时按基线做文件级三方应用，源文件也被改则记冲突并保留副本；
- 同一机器人可以用不同会话同时跑多个任务（各自任务新会话或分支会话）；只有 shared
  写集冲突、等换进程等调度原因才排队；同一成员排队上限 4，全工作台运行上限 8。

## 4. 存储与注入

- 团队工作区 `.ada/plugins/` 通过 `ADA_RPC_PLUGIN_DIRS` 装配（成员进程与 copy 任务副本都是这一路径）；
- 团队记忆：统一记忆服务（`<HomeRoot>/memory.json`）的 `team:<id>` 作用域，和 bot/global
  记忆是同一份快照；`pinned` 对应 importance 5，`key`/作者等放在 `Record.Meta`。
  旧的 `<teamWorkspace>/.ada/team/memory.json` / `MEMORY.md` 只在升级时一次性导入，不再写；
- 需求/问题登记项存在 `ada_chat` 的 `state.json` 的 `teamItems`（与 `tasks` 一样是整个状态
  快照的字段，随 `nextId` 一起恢复/删除项目组时清理）；它不是团队记忆。
- 每轮项目组前置说明注入最多 6 条/4 KiB 的摘要（固定优先 + 最近）；
- 客户端也要主动 `team_memory_search`：摘要只是提示，不是完整库。

## 5. 能力与失败语义

```text
没有宿主控制连接               → Denied(控制连接不可用)
宿主没声明 team 扩展           → Denied(宿主没有声明 team 扩展)
不在项目组里                   → 宿主错误，工具返回 error/denied
统一记忆存储出错               → 宿主错误，工具返回 error/denied
旧 team home 文件损坏          → 不参与运行，忽略并从统一记忆读
参数/权限错误                  → Error
```

工具只在 preset 里启用 `team-helper`、且宿主声明 `team` 扩展时才有意义。
`ada_chat` 在 `hello` 的 `extensions` 里声明 `team`（经 `platform/host/rpc` 回填到反向能力适配器）。

## 6. 验证

```powershell
go test ./platform/bridge -run 'TestTSTeamHelper'
go test ./platform/bridge -run 'TestTSBotHelper|TestHostRPCInvoke'
go run ./cmd/ada plan --preset examples/rpc/rpc.preset.json
```

测试覆盖：扩展缺失拒绝、`team_info` 文案（含登记统计与数字 botId 提示）、需求/问题 add/list/update 与字段校验、
`team_assign` 的 `to` schema 为 integer 且名字被拒绝、必须带 `itemId`、`reuseSessionId` /
`branchFromSessionId` 可选且参数透传/互斥拒绝、`team_info` 列出可复用会话、
`team_progress` 实时片段/工具展示、
`team_steer` 的 hint/warning 与空参数/非法 level 拒绝、`team_stop_session` 的必填数字 botId /
可选 targetSessionId 与 reason 透传、`team_tasks`/`team_result`/`team_cancel` 参数透传、
记忆 add/search/list/forget、空参数错误、宿主方法调用次数。
