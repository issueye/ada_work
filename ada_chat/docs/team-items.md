# 项目组需求/问题登记簿

> 状态：已实现。结构化工作项与任务、团队记忆是三种不同的数据，不能互相替代。

## 为什么需要

leader 收到目标后容易直接派任务，过程里发现的缺陷又散落在回复里。登记簿把「要做的
需求」和「已发生的问题」先固化成可追踪条目，再让任务回指条目：

1. leader 先分析范围、验收标准、依赖与已知问题；
2. 用 `team_item_add` 逐条登记：要做的用 `kind=requirement`，发现的问题用 `kind=issue`；
3. 再用 `team_assign` 的 `itemId` 关联登记项指派任务；
4. 任务交付并验收后，用 `team_item_update` 标记状态。

`team_assign` 的 TS 工具 schema 把 `itemId` 列为必填；没有登记不能走新流程。
任务通过 `TeamTask.ItemID` 回指，登记项通过 `TeamItem.TaskIDs` 记录关联任务。

## 数据模型

`TeamItem`（`ada_chat/internal/app/team_item.go`）：

| 字段 | 说明 |
|---|---|
| `id` | 宿主全局 `nextId` 分配的整数，界面显示为 `#12` |
| `teamId` | 所属项目组；跨组读写/关联一律拒绝 |
| `kind` | `requirement`（需求） / `issue`（问题） |
| `title` / `detail` | 标题 ≤120 字；说明必填 ≤8000 字（需求写范围与验收、问题写复现与期望） |
| `status` | `open` 待处理 / `in_progress` 处理中 / `done` 已完成 / `closed` 已关闭 |
| `priority` | `low` / `normal` / `high` / `urgent`，默认 `normal` |
| `createdBy` / `createdByName` | 登记的成员（工具调用时来自会话绑定）或 0/用户（界面更新） |
| `taskIds` | 已关联的任务 id；派单时追加 |
| `createdAt` / `updatedAt` | 宿主时间 |

规则：

- 组内任何成员都可以登记和更新（界面用户也可更新）；非成员被拒绝。
- 尚未完成/关闭的条目被指派时会自动从 `open` 变成 `in_progress`。
- 已 `done` 或 `closed` 的条目不能继续指派；先用 `team_item_update` 重新打开或登记新项。
- `team_item_update` 只改给出的字段；`title`/`detail` 空串表示不改，状态和优先级会校验枚举。
- 一个条目可有多个关联任务；任务完成不会自动把条目置为 `done`，验收归 leader。
- 每团队上限 500 条。

## 工具与 RPC

| TS 工具 | 宿主方法 | 输入要点 |
|---|---|---|
| `team_item_add` | `team.item.add` | `kind`、`title`、`detail`，可选 `priority` |
| `team_item_list` | `team.item.list` | 可选 `kind` / `status` / `query`；返回 items 与需求/问题总数 |
| `team_item_update` | `team.item.update` | `id` + 至少一个 `title/detail/status/priority` |
| `team_assign` | `team.assign` | 新增必填 `itemId`；宿主校验登记项属于本组且未关闭 |

`team.info` 返回的 `TeamOpsInfo.ItemCounts` 新增 `requirement`、`issue` 计数，`team_info`
文案会显示「需求登记：N 条 · 问题登记：M 条」。
所有 RPC 都从 session 绑定取机器人身份，不信任模型自报的 `botId`。

## 持久化

- 存在 `state.json` 的可选 `teamItems` 字段，与 `teams`/`tasks` 同一次原子保存；
  `stateSchema` 仍是 1（只加可选字段，旧文件零值即可）。
- 恢复时过滤掉空/无效条目和没有对应项目组的条目，把合法 id 纳入 `nextId` 计数。
- `DeleteTeam` 同时清理该组的登记项。
- 与 tasks 一样目前不随 `.adateam` 项目组包导出。
- 它不是团队共享记忆：不要把登记项写进 `team_memory_*`，也不要用 memory 当状态字段存储。

## 界面

团队概览的 tabs 变为：概览 / 共享记忆 / 任务 / 需求 / 问题。

- 「需求」「问题」两页用「问题」卡片式列表：`#id`、标题、说明摘要、优先级标签、状态标签、
  登记人/更新时间/关联任务；
- 每张卡片有按钮：待处理可「开始处理」「完成」「关闭」；处理中可「完成」「关闭」；
  已完成/已关闭可「重新打开」；点击后立即写状态并刷新；
- 任务卡片若有 `itemId`，会在执行者信息旁显示「需求 #12」或「问题 #3」；
- 空态提示 leader 先分析、用 `team_item_add` 登记需求/问题，再用带 `itemId` 的
  `team_assign` 指派任务。

## 提示词约束

- `teamPreamble`：leader 段明确「先分析→ `team_item_add` 登记→ `team_assign` 的 itemId
  关联→交付后 `team_item_update`」；成员段要求发现问题先登记 `issue`；并明确团队记忆只记
  长期决定/约定，不是需求/问题登记。
- `项目经理` 角色 instruction 与 `project-delivery` / `project-planning` / `risk-and-change`
  技能同步该流程。

## 测试

- `ada_chat/internal/app/team_item_test.go`：增查改/过滤/权限、任务关联和自动状态、
  `itemId` 校验、state 持久化、删除项目组清理、`team_info` 计数。
- `ada_chat/internal/bot/team_item_rpc_test.go`：登记→列表→更新→带 `itemId` 指派→不存在
  的 itemId 报错。
- `ada_chat/internal/ui/team_ui_internal_test.go`：需求/问题 tab 展示与界面状态推进。
- `ada_go/platform/bridge/team_helper_test.go`：`team_item_*` 参数透传、`team_assign` 缺
  `itemId` 被工具挡下且不发请求。

## 团队共享记忆已并入统一记忆

2026-12-15 起不再有单独的团队记忆存储：`team_memory_*` → `App.TeamMemoryAdd/List/Forget`
读写 `a.Memory()` 的 `team:<id>` 作用域（`<HomeRoot>/memory.json`）。团队页「共享记忆」、
用户菜单「记忆」页的团队筛选、`memory-helper` / `host.memory.*` 现在读的是同一份快照。

- 记录的 `Pinned` 映射为统一记忆的 `importance = 5`，默认 3；`Key`、`BotID`、`BotName`、
  `TaskID` 放入 `memory.Record.Meta`，随快照持久化，不出现在检索索引里。
- 旧 `<teamHome>/memory.json` 和 `MEMORY.md` 不再写入；只在升级时通过
  `importLegacyTeamMemories` 一次性补进 `memory.Store`（用 `team-memory-import-v1.done`
  标记），即使统一 `memory.json` 已存在也会导入一次，保留 pinned/key/作者/时间。
- 删除项目组会清掉它 `team:<id>` 作用域里的记忆，避免留下无主人的记忆。
- `.adateam` 导出仍包含 `files/memory.json` / `files/MEMORY.md`，但它们只是统一记忆
  的序列化快照与人可读视图；导入时 `memory.json` 被读入 `memory.Store`，不会重新写回
  旧的 team home 文件。旧版本导出的 `.adateam` 仍可导入。
- 统一记忆的 `Record` 新增可选 `Meta map[string]string`，`Store.Write` 末尾可选
  `meta ...map[string]string` 合并写入，其他调用方无需改动；`Search/List/Read` 返回
  Meta 的副本。
