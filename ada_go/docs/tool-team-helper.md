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
| `team_info` | 项目组快照：成员、leader、工作区、隔离模式、共享插件、记忆/任务/需求问题统计 | `team.info` |
| `team_item_add` | 登记一条需求（`requirement`）或问题（`issue`）：标题、说明、优先级 | `team.item.add` |
| `team_item_list` | 查看登记簿；可按 kind/status/关键词过滤 | `team.item.list` |
| `team_item_update` | 更新登记项的状态（待处理→处理中→完成→关闭）、优先级、标题或说明 | `team.item.update` |
| `team_assign` | 按已登记的 `itemId` 把任务指派给成员；默认立即返回，完成后结果回到 leader 会话 | `team.assign` |
| `team_tasks` | 列出任务，可按状态/成员过滤 | `team.tasks` |
| `team_result` | 读取任务结果（可分段） | `team.result` |
| `team_cancel` | 取消任务（leader 或执行者） | `team.cancel` |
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

## 3. 需求/问题登记与指派

- **先登记，后指派**：leader 完成分析后先用 `team_item_add` 登记要做的需求与发现的问题
  （一项一条，说明写背景、范围、验收标准；问题写现象、复现、期望与实际）。
- `team_assign` 的 schema 把 `itemId` 列为必填；未登记就先调用 `team_item_update` 打开
  旧项或重新登记。宿主还会校验 `itemId` 属于本组且未完成/关闭。
- `team_item_update` 可把登记项设为 `open` / `in_progress` / `done` / `closed`；用 `team_item_list`
  随时查登记簿（返回 `taskIds`，可以看到哪些任务在跟这项）。
- 指派成功后新任务带 `itemId` 回指登记项，登记项记录 `taskIds`；`open` 的登记项会自动变成
  `in_progress`。验收后由 leader 用 `team_item_update` 标记 `done` / `closed`，不会因为
  单个任务结束就自动算完成。

- `team_assign` 由 leader 调用；目标必须是同一项目组的其他成员；
- 默认 `wait:false`：立即返回任务 id，完成后宿主把结果作为新消息送回 leader 会话；
- `wait:true` 会阻塞当前 TS 工具轮（同一轮的 `bot_send` 等工具会被饿住），只在确实需要同步结果时用；
- 一次模型步骤发多个 `team_assign` 就是并行；拿一个再发下一个就是串行；
- 任务会话不显示在成员普通会话列表里，避免干扰；结果写入任务记录，也落 `.ada/team/tasks/<id>/result.md`；
- 任务在 `.ada/team/copies/task-<id>` 副本里执行；完成时按基线做文件级三方应用，源文件也被改则记冲突并保留副本；
- 每个成员同时只跑一个任务，超出排队；同一成员排队上限 4，全工作台运行上限 8。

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

测试覆盖：扩展缺失拒绝、`team_info` 文案（含登记统计）、需求/问题 add/list/update 与字段校验、
`team_assign` 必须带 `itemId` 且参数透传、`team_tasks`/`team_result`/`team_cancel` 参数透传、
记忆 add/search/list/forget、空参数错误、宿主方法调用次数。
