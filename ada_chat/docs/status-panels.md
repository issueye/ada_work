# 检查器运行页签状态卡：回顾

> 状态：已实现（2026-12-16）。
> 相关：[retrospect.md](../../ada_go/docs/retrospect.md)。

## 1. 形态

状态卡通过**桌面插件**挂在 `chat.overlay.top_right` 槽位（常量名保留历史叫法），
在检查器「运行」页签状态卡段内纵向排列（信息架构批2 起不再浮在消息区右上角，
批3 起与计划段分开：计划段只放任务面板且步骤只由卡呈现、宿主不重复画）；
宿主按槽位 `order` 叠放。检查器关时卡不出现（桌面宠物独立窗口不受影响）。

| 插件 id | 组件 | 槽位 order | 能力 |
|---|---|---|---|
| `review-panel` | `ReviewCard` | 20 | `host.review.get` |

清单与 `.tsx` 源码在 `ada_go/plugins/ui/review-panel/`，
由 `ada_chat/internal/plugins/builtin.go` 的 `builtinIDs` 装载。宿主只提供只读快照，
文案、显隐与展开状态都在插件组件里。

卡默认收起为一行状态条，点标题行展开详情；展开状态由插件按会话记住。
当前会话没有机器人时整卡不渲染。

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

## 3. 宿主数据通道

- 服务：`host.review.get` → `ReviewStatusInfo`。
- 事件：`review`（快照变化时广播完整状态）。
- 快照在 `Host.Publish` 的 UI 线程上生成；插件只能读快照，不直接碰 `App`。
- 变化键：`ReviewKey` 覆盖会话、开关、结果等字段；初次快照也会广播一次，
  保证插件装载晚于首帧时能同步。

## 4. 验证

- `plugins.TestReviewStatusSnapshot`：已开启/未启用/等待连接，取最近一条结果，换键。
- `ui.TestReviewPanel*`：真实内置插件装载与渲染，已开启带最近结果、未启用、等待连接、
  无机器人时隐藏。
- `ui.TestStatusPanelsCoexistWithTodo`：任务/回顾两张浮窗同时在右上角按序叠放且不重叠。
- `ui.TestBotSidebarShowsBotTaskSession`：任务会话挂在执行成员名下并可点开，打开后
  仍显示「托管任务会话」只读提示。
