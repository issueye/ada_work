# 对话区浮卡：任务卡与回顾卡

> 状态：已实现（检查器移除批更新落点）。
> 相关：[retrospect.md](../../ada_go/docs/retrospect.md)。

## 1. 形态

任务卡与回顾卡通过**桌面插件**挂在 `chat.overlay.top_right` 槽位
（常量名保留历史叫法），在对话区右上浮窗列呈现（窄窗左上、在
呈现），不再占 header——header 只剩
「对话|看板 · 任务(活跃徽标) · ···」。卡不在槽（停用）时宿主
计划步骤/回顾行以同形态浮卡兜底，收缩状态落 Prefs 记住
（`taskCardCollapsed` / `reviewCardExpanded`）；插件卡在槽时
收缩状态由插件按会话记住。两卡各自独立收缩/展开，有新内容
只更新计数/摘要，不自动弹开。

- 任务卡：标题「任务」+ done/total + 步骤清单 + 收缩；收缩为
  整宽一条标题+计数+展开箭头。没有计划时整卡不渲染，不占浮窗。
- 回顾卡：标题「回顾」+ 摘要（记住 N 条 · 生成 M 个技能）+
  展开；展开看启用状态与最近一次详情。当前会话没有机器人时
  整卡不渲染。

| 插件 id | 组件 | 槽位 order | 能力 |
|---|---|---|---|
| `todo-panel` | `TodoCard` | 10 | `host.todo.get` |
| `review-panel` | `ReviewCard` | 20 | `host.review.get` |

清单与 `.tsx` 源码在 `ada_go/plugins/ui/todo-panel/` 与
`ada_go/plugins/ui/review-panel/`，由
`ada_chat/internal/plugins/builtin.go` 的 `builtinIDs` 装载。
宿主只提供只读快照，文案、显隐与展开状态都在插件组件里；
宿主浮卡定位与兜底形态在 `ada_chat/internal/ui/status_cards.go`。

检查器抽屉已整删，功能由任务体系与单层弹窗承接：子代理
归任务列表/任务弹窗（header「任务」入口），运行详情归轮次
详情弹窗（状态条/执行行/对话菜单进入，第一级即当前轮次
详情：标题+执行中徽标+轮次步进器切历史轮次，其下四格/
先回复/任务契约/契约核对/验证/改动/风险/全量过程时间线
+筛选一级纵向滚动，其后状态卡/协作入口/插件动作段），
产出归产出弹窗（产出清单+任务工作台），能力归能力弹窗
（技能/工具/插件+记忆块入口+panel.right 槽）。三弹窗走
modal coordinator 单开排队、与任务弹窗互斥，深度 ≤1。

## 2. 回顾浮卡

收缩条摘要与展开详情共同回答「这个机器人到底有没有在回顾」：

| 状态 | 条件 | 收缩条摘要 |
|---|---|---|
| 已开启 | 机器人 `Caps.Plugins` 含 `retrospect` | 有最近结果时报记住/生成摘要，否则「已开启」 |
| 未启用 | 已收到能力清单，但没有 `retrospect` | `未启用` |
| 等待连接 | 机器人尚未握手/还没报告能力（`Caps == nil`） | `等待连接` |

宿主用运行中 agent 的**实际能力清单**判断是否加载了回顾插件，不按供应商名称猜。
「等待连接」不能显示成「未启用」，否则会把还没知道的进程误报成关闭。

数据来自 `ReviewStatusInfo`：

- `sessionId` / `botId` / `botName` 定位当前会话；
- `known` 表示能力清单已经报告；`available` 表示其中含 `retrospect`；
- `latest` 是当前会话最近一条带 `Message.Review` 的助手消息，包含消息 id、时间、
  `action`、`written`、`skillsWritten`、`kinds` 与 `reason`。

消息下方的回顾行（`review-row`）记录「某一轮」；这张浮卡回答「这个机器人有没有在
回顾，以及最近一次是什么」。两者数据同源，但更新路径不同：回顾结果后到时由
`NoteReview` 写消息，下一帧快照换键并广播 `review` 事件，浮卡随即可见。

## 3. 宿主数据通道

- 服务：`host.review.get` → `ReviewStatusInfo`；`host.todo.get` → 计划快照。
- 事件：`review` / `todo`（快照变化时广播完整状态）。
- 快照在 `Host.Publish` 的 UI 线程上生成；插件只能读快照，不直接碰 `App`。
- 变化键：`ReviewKey` 覆盖会话、开关、结果等字段；初次快照也会广播一次，
  保证插件装载晚于首帧时能同步。

## 4. 验证

- `plugins.TestReviewStatusSnapshot`：已开启/未启用/等待连接，取最近一条结果，换键。
- `ui.TestReviewPanel*`：真实内置插件装载与渲染，收缩条摘要、展开详情、
  新结果只更新摘要不自动弹开，未启用/等待连接，无机器人时隐藏。
- `ui.TestStatusPanelsCoexistWithTodo`：任务/回顾两张浮卡同框独立收缩，
  步骤只一份，打开抽屉不重复。
- `ui.TestInspectorDrawer2Shots`：宽/窄无头截图核对设计稿
  （`inspector-drawer2-wide.png` / `inspector-drawer2-narrow.png`）。
- `ui.TestInspectorDrawerCollapseClose`：抽屉左缘拖拽调宽钳制
  320-720 并落 Prefs。
