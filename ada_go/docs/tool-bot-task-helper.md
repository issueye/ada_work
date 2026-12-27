# bot-task-helper — 机器人编排与任务派单

> 契约来源：[seam-host.md](seam-host.md) 的宿主反向能力、`ada_chat` 的 RPC 客户端。
> 实现：**TS**（`plugins/tool/bot-task-helper/plugin.ts`），通过 `ada:host.invoke`
> 调用宿主 `bot.task.*`（扩展名 `bot.task`）。

## 1. 模型

编排不再是独立的「项目组」实体，而是挂在 leader 机器人身上的一份配置：
成员名单（botId + 角色）、任务基准工作区、隔离模式（`copy` 默认 / `shared`）、
副本排除与共享插件设置。成员常驻进程用自己的工作区，
任务才取编排基准工作区；同一成员可同时被多个 leader 引用。

- `copy` 任务各有副本与独立进程，可并行（含多 leader 同成员）；
- `shared` 任务在独立进程里直接改基准目录，同成员串行（不分 leader），
  并与成员自身会话互斥；
- 共享记忆不在本工具：用 memory-helper 的 leader 作用域
  （`memory_write(scope="leader")` / `scope="leader:<leaderId>"`）；
- 需求/问题登记簿已删除，任务说明直接写进 `bot_task_assign` 的 brief。

三层分工：`subagent` 是临时子代理（只回摘要）；`bot_send` 是无任务板、
无副本隔离、无验收的直发消息；`bot_task_*` 是正式编排派单。

## 2. 工具

| 工具 | 作用 | 宿主方法 |
|---|---|---|
| `bot_task_create` | 给自己建编排并自任 leader（已存在则更新基准/隔离；无名字/描述） | `bot.task.create` |
| `bot_task_info` | 编排快照：leader、名单、基准工作区、隔离、共享记忆条数、任务统计、可复用会话 | `bot.task.info` |
| `bot_task_assign` | 把任务指派给自己名单里的成员（`to` 只接受数字 botId；可选 `reuseSessionId` / `branchFromSessionId` / `briefRefs` 关联 leader 任务契约条目 id，落盘进任务并在成员 prompt 与任务列表呈现，形态不对报错不静默丢弃） | `bot.task.assign` |
| `bot_task_list` | 列出自己派的任务，可按状态/成员过滤 | `bot.task.list` |
| `bot_task_progress` | 看运行中任务的最新正文、工具与空闲时长（只读） | `bot.task.progress` |
| `bot_task_steer` | leader 向运行中任务注入提示/警告 | `bot.task.steer` |
| `bot_task_result` | 读取任务结果（可分段） | `bot.task.result` |
| `bot_task_cancel` | 取消任务（leader 或执行者） | `bot.task.cancel` |
| `bot_task_resolve` | 逐文件裁决副本冲突/写集外文件（copy/source/skip） | `bot.task.resolve` |
| `bot_task_stop_session` | leader 停止成员正在生成的会话 | `bot.task.stopSession` |

旧项目组工具不留别名。

## 3. 身份与权限

- leader 身份由 RPC 会话绑定推导，模型不能指定/伪造；`sessionId` 由
  `ada:host.invoke` 自动补。
- 派单目标必须在调用方自己的名单里且不是自己；结果/进度/纠偏/裁决
  只有派单 leader 能操作，取消可由 leader 或执行者发起。
- 编排目录在 leader 家目录：`<家目录>/bots/<leader id>/orchestration/`
  （`skills/`、`mcp.json`、`plugins/`、`tasks/<taskId>/`、
  `copies/task-<taskId>/`）。
- 技能作用域对应 `ADA_SKILL_LEADER` / `${LEADER_PATH}`（见
  [tool-skill-helper.md](tool-skill-helper.md)）。

## 4. 不兼容升级

旧项目组数据不迁移：启动探测到旧 `teams`/`teamItems`/旧任务时，
原 `state.json` 备份为 `state.json.bak-legacy-team-<时间>` 并明示丢弃计数；
旧 `team:` 记忆作用域清除并报条数；旧家目录 `teams/` 不删除、明示路径。
