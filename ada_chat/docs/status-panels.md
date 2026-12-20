# 对话页状态浮窗：回顾与 leader 监听

> 状态：已实现（2026-12-16）。
> 相关：[retrospect.md](../../ada_go/docs/retrospect.md)、[team-leader-watch.md](team-leader-watch.md)。

## 1. 形态

两张状态浮窗都通过**桌面插件**挂在 `chat.overlay.top_right` 槽位，与任务面板一起浮在
对话消息区右上角；它们 `Attach` 离开布局，不挤动消息、输入框或能力抽屉。宿主按槽位
`order` 纵向叠放，卡与卡之间留 8 DIP。

| 插件 id | 组件 | 槽位 order | 能力 |
|---|---|---|---|
| `review-panel` | `ReviewCard` | 20 | `host.review.get` |
| `team-watch-panel` | `TeamWatchCard` | 30 | `host.watch.get` |

清单与 `.tsx` 源码分别在 `ada_go/plugins/ui/review-panel/`、`ada_go/plugins/ui/team-watch-panel/`，
由 `ada_chat/internal/plugins/builtin.go` 的 `builtinIDs` 装载。宿主只提供只读快照，
文案、显隐与展开状态都在插件组件里。

两张卡默认收起为一行状态条，点标题行展开详情；展开状态由插件按会话记住。
当前会话没有对应语境时整卡不渲染：没有机器人时不显示回顾卡；会话不属于任何
有 leader 的项目组时不显示监听卡。

## 2. 回顾浮窗

头部永远回答「这个机器人到底有没有在回顾」：

| 状态 | 条件 | 头部 |
|---|---|---|
| 已开启 | 机器人 `Caps.Plugins` 含 `retrospect` | `已开启`，有最近结果时附摘要 |
| 未启用 | 已收到能力清单，但没有 `retrospect` | `未启用` |
| 等待连接 | 机器人尚未握手/还没报告能力（`Caps == nil`） | `等待连接` |

宿主用运行中 agent 的**实际能力清单**判断是否加载了回顾插件，不按供应商名称猜。
「等待连接」不能显示成「未启用」，否则会把还没知道的进程误报成关闭。

数据来自 `ReviewStatusInfo`：

- `sessionId` / `botId` / `botName` 定位当前会话；
- `known` 表示能力清单已经报告；`available` 表示其中含 `retrospect`；
- `latest` 是当前会话最近一条带 `Message.Review` 的助手消息，包含消息 id、时间、
  `action`、`written`、`skillsWritten`、`kinds` 与 `reason`。

消息下方的回顾行（`review-row`）记录「某一轮」；这张浮窗回答「这个机器人有没有在
回顾，以及最近一次是什么」。两者数据同源，但更新路径不同：回顾结果后到时由
`NoteReview` 写消息，下一帧快照换键并广播 `review` 事件，浮窗随即可见。

## 3. leader 监听浮窗

当前会话属于有 leader 的项目组时显示。归属以 `Session.TeamID` 为准；旧会话没写
`TeamID` 但机器人已入组时回退到 `TeamOfBot`。普通（非项目组）会话不显示。

头部状态：

| 状态 | 条件 | 头部 |
|---|---|---|
| 已关闭 | `TeamWatchConfig.Enabled == false` | `已关闭` |
| 运行中 | 开启且有 running 任务 | `运行中 · 监听 N 个任务` |
| 待命 | 开启但当前没有 running 任务 | `运行中 · 待命` |

展开区显示接收提醒的 leader、每多少秒扫描、每任务每小时配额、累计已投递提醒次数与
自动纠偏策略。数据来自 `WatchStatusInfo`：

- `teamId` / `teamName` / `leaderName` / `currentIsLeader`；
- `enabled` 是监听循环的配置开关（`StartTeamWatchLoop` 即使关闭也会留下归一化配置，
  因此「关闭」可见）；
- `runningTasks` 是该组 `TeamTaskRunning` 数，`reminders` 是该组所有任务
  `WatchCount` 的累计值（不是本小时已用配额）；
- `intervalSeconds` / `maxPerHour` / `autoSteer` / `steerLevel` 是监听策略快照；
  `maxPerHour` 是**单个任务**每小时的提醒上限，各任务独立计数。
- `idleSeconds` / `longSeconds` / `cooldownSeconds` 是当前生效的无活动、长任务和冷却阈值；
  设置页保存后立即重载并通过 `watch` 事件刷新浮窗上的阈值。

「运行中」表示宿主后台扫描循环已开启，不表示模型正在执行任务；任务为空时显示
「待命」。提醒投递或任务结束会改变快照键并广播 `watch` 事件，浮窗无需等用户手动刷新。

## 4. 宿主数据通道

- 服务：`host.review.get` → `ReviewStatusInfo`；`host.watch.get` → `WatchStatusInfo`。
- 事件：`review`（快照变化时广播完整状态）；`watch`（同上）。
- 快照在 `Host.Publish` 的 UI 线程上生成；插件只能读快照，不直接碰 `App`。
- 变化键：`ReviewKey` 与 `WatchKey` 分别覆盖会话、开关、结果/任务计数等字段；
  初次快照也会广播一次，保证插件装载晚于首帧时能同步。

## 5. 验证

- `plugins.TestReviewStatusSnapshot`：已开启/未启用/等待连接，取最近一条结果，换键。
- `plugins.TestWatchStatusSnapshot`、`TestWatchStatusDisabled`：开关、任务数、提醒数、
  关闭仍可见。
- `ui.TestReviewPanel*`：真实内置插件装载与渲染，已开启带最近结果、未启用、等待连接、
  无机器人时隐藏。
- `ui.TestTeamWatchPanel*`：运行中/待命/已关闭的头部与展开详情、非项目组隐藏。
- `ui.TestSettingsTeamWatch*`：设置页保存后立即重载循环、环境变量覆盖，以及非法输入校验。
- `ui.TestStatusPanelsCoexistWithTodo`：任务/回顾/监听三张浮窗同时在右上角按序叠放且不重叠。
- `ui.TestBotSidebarShowsTeamTaskSession`：任务会话挂在执行成员名下并可点开，打开后
  仍显示「托管任务会话」只读提示。
