# tool-schedule-helper：定时任务工具

> 对应插件：`plugins/tool/schedule-helper`（TS，经 `ada:sched`）。cron 语义仍由
> `platform/sched` 提供（宿主函数），与桌面宿主 `ada_chat` 的调度循环共用同一份实现。
> 共享清单的字段是与桌面端的**跨仓库契约**，改字段要同时改 `ada_chat/internal/app/schedules.go`。

## 1. 它做什么 / 不做什么

做：让模型管理一份**定时任务清单**——创建、查看、停用、删除。

不做：到点执行。agent 进程不自己跑定时回合；

- 清单落在**机器人家目录**的 `data/schedules.json`（每个机器人一份），桌面宿主 `ada_chat` 每 20 秒逐个机器人检查一次，
  到点后把任务的 `prompt` 作为用户消息发进该机器人的「定时·标题」会话，跑完整 agent 回合；
- 没有桌面宿主在运行时任务**不会触发**（工具返回值里如实说明这一点）；
- **双通道读写**：
  - 桌面宿主声明 `schedule` 扩展时，工具经 `host.invoke` 调 `schedule.list/create/delete/toggle` 反向方法，
    由桌面按会话绑定解析当前机器人并读写它自己的清单（避免同工作区多机器人共享进程时
    共用首个机器人的 `ADA_RPC_SCHEDULES_FILE` 导致串号）；
  - 纯 CLI 等没有 `schedule` 扩展的环境回退用 fs seam 直接读写 `ADA_RPC_SCHEDULES_FILE`
    （未注入时默认 `/workspace/.ada/schedules.json`）；
- 清单文件是原子整文件写，不做跨进程锁（见 §5）。

## 2. 工具

| 工具 | 入参 | 返回 |
|---|---|---|
| `schedule_create` | `cron`(必填)、`prompt`(必填)、`title`、`enabled` | `{id,title,cron,enabled,next,count,rev}` |
| `schedule_list` | `limit`（缺省 50） | `{count,tasks:[{id,title,cron,prompt(enabled 时长),next,lastRunAt,lastStatus,lastError}]}` |
| `schedule_delete` | `id` | `{deleted,count}`；不存在时报错 |
| `schedule_toggle` | `id`、`enabled`(可省略=取反) | `{id,enabled,next?}` |

- `cron` 是 5 段（分 时 日 月 周），语义与 `platform/sched.ParseCron` 完全一致：
  `*`/`*/step`/`a`/`a-b`/`a-b/step`/逗号列表/月份与星期英文缩写；`@daily` 这类快捷语法不支持；
  日与周都受限时「任一满足」。
- `next` 用 agent 的本地时区算出来，只用于展示；桌面端以自己算的为准（同一台机器上一致）。
- 上限：任务 200 条、title 120 字符、prompt 4000 字符（schema 先拒绝，处理器再兜底）。
- 工具失败一律返回 `StatusError` + 可读文本（非法 cron、坏清单、找不到 id），不静默成功。

## 3. 共享清单格式

路径：`<家目录>/bots/<botID>/data/schedules.json`（绝对路径，由宿主注入）；没有注入时缺省是 `/workspace/.ada/schedules.json`（单独跑 agent 的场景）。

```json
{
  "version": 1,
  "tasks": [
    {
      "id": "sch-1a2b3c4d",
      "title": "每日趋势",
      "cron": "0 9 * * *",
      "prompt": "总结今天的 GitHub 趋势",
      "enabled": true,
      "botId": 1,
      "sessionId": 7,
      "createdAt": "2026-11-28T18:30:00+08:00",
      "lastRunAt": "2026-11-29T09:00:03+08:00",
      "lastStatus": "ok",
      "lastError": ""
    }
  ]
}
```

- `botId`/`sessionId`/`last*` 由桌面宿主填写与更新；agent 创建任务时留空，只读展示。
  `sessionId` 是「定时·标题」会话的 id，首次触发时由桌面端创建并回写。
- `lastStatus` 为 `ok`/`error`；`error` 时 `lastError` 给出原因（cron 非法、机器人不存在等）。
- 文件不存在 = 空清单（不是错误）；坏 JSON 报错且不改写文件。

## 4. 接入

```json
{ "enable": ["schedule-helper", "seam-fs", "fs-local", ...] }
```

`inject.required` 是 `tools` 与 `fs`（不强制要求 `seam-host`，保证纯 CLI preset 也能装配）；
`host` 声明了 `["fs", "sched", "host"]`，`hostMethods` 声明 `schedule.list/create/delete/toggle`
四个反向方法（仅桌面 hello 声明 `schedule` 扩展；纯 CLI 下文件回退）。

发布 preset（`scripts/package.ps1` 的 `$agentBase`）与 `examples/agent/agent.preset.json`
已启用它；`rpc-release` 同样包含（桌面端 `ada_chat` 用的就是这份）。

## 5. 已知边界

| 边界 | 说明 |
|---|---|
| 没有桌面宿主就不执行 | agent 只管理清单；执行在 `ada_chat` 的调度循环里（窗口关闭即停） |
| catch-up 只补一次 | 桌面端启动时若有错过的触发点，只补跑最近一次，之后按 cron 正常 |
| 并发写 | 两边不做跨进程锁；同时改同一条会以后写者为准（整文件原子写，不会写坏文件） |
| 时区 | cron 按运行机器本地时区解释；跨时区主机不一致是已知限制 |
| 无时区/秒级调度 | 只支持 5 段；秒级用 `every` 语义不在本工具范围 |

## 6. 测试

实现是 TS：[plugin.ts](../plugins/tool/schedule-helper/plugin.ts)；回归用例在
`platform/bridge/schedule_tools_test.go`（`TestJSScheduleHelper`、
`TestJSScheduleHelperViaDesktopHost`），桌面侧测试在
`ada_chat/internal/app/schedules_test.go`（含同工作区多机器人隔离与失败状态记录）与
`ada_chat/internal/bot/schedule_host_test.go`（含共享进程会话绑定隔离）。

| 用例 | 覆盖 |
|---|---|
| 创建落盘 | 校验 cron、生成 `sch-<hex>` id、写入 `version/tasks` 并与桌面契约一致 |
| 列表带 next | 启用任务返回「下次触发」(`YYYY-MM-DD HH:MM`)，停用任务不带 |
| 启停/删除 | 显式 `enabled` 优先于取反；删除后清单为空；删不存在的 id 报错 |
| 坏输入 | 非法 cron（`cron 非法: ...`）、空 prompt 拒绝且不落盘 |
| 空清单/坏文件 | 文件不存在按空清单；空文件按空清单 |

`ada:sched.next` 的 cron 解析与 `Next` 计算由宿主调用 `platform/sched`，脚本不重写
cron 语义；桌面端对应测试仍在 `ada_chat/internal/app/schedules_test.go`。
