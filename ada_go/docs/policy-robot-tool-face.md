# `policy/robot-tool-face`：机器人主轮工具面收窄与短任务展开

> 契约性质：本文件是 `policy/robot-tool-face` 的行为契约。改行为先改本文，再改代码与测试。
> 本插件由原先硬编码在 `core/agent-loop` 内的 `robot_tool_face.go` 抽离而来：agent-loop 只
> 保留通用循环与 compact 工具暴露裁剪，不再认识「机器人模式收窄 / `declare_short_task`
> 合成展开」等业务概念；机器人产品形态是否收窄由 preset 是否启用本插件决定。

## 1. 定位与边界

- **是什么**：`policy/*` 策略插件。对机器人模式主轮（主会话与 robot 旁聊）在模型请求
  `llm/request` 阶段把 `Tools` schema 列表收窄到默认面，并提供 `declare_short_task`
  工具供模型声明「本轮短任务直做」以展开本轮全集。
- **收窄只发生在 schema 面（与 compact 裁剪同口径）**：
  - 不注册执行拒绝规则、不加 `Guard`、不改 `tools.Scope`、不调用 `Restrict`。
  - 模型若凭历史猜中面外工具名直接调用，`tools.Registry.Invoke` 照常执行（仍受
    scope/guard/审批/超时/caps 约束）。收窄是减少默认 schema 噪声与引导派发的上下文
    手段，**不是权限边界**。
  - `declare_short_task` 本身注册为一个真实工具（只读、`Tags` 为空、
    `Source=robot-tool-face`，工具卡片来源不再显示「未声明」），走标准
    `Registry.Invoke` 管线，因此 `tool/call`、`tool/result` 会话事件与 `tools/result`
    总线事件照常产生，桌面工具卡片与 `ExpandedDirectOf` 投影照常工作。
- **不改变模型可见 schema 形状与顺序**：插件产出的默认面、展开面、非收窄面与抽离前
  agent-loop 逐字一致（保证前缀缓存特性不变）。

## 2. 生效条件（模式判定）

在 `llm/request` waterfall 中通过 `session.FromContext(ctx)` 读取当前会话 `Meta`（与
抽离前 `agent-loop` 同源，不依赖 `control` 服务），满足以下**全部**条件时收窄：

- `control.NormalizeExecMode(meta.ExecMode) == control.ExecModeRobot`（`quiet` 兼容迁移）；
- `meta.Kind != control.SessionKindTask`（编排托管任务会话是执行面，不收窄）；
- 非子代理：`meta.Agent == ""`、`meta.Parent == ""`、`meta.Depth <= 0`；
- `session.FromContext(ctx)` 存在（直连 `agent-loop.Run` 正常路径恒存在）。

不满足时不收窄，且确保 `req.Tools` 里**不含** `declare_short_task`（即便该工具因注册表
全集出现，也对 AGENT / 子代理 / 任务会话隐藏 schema）。

## 3. 默认面归类（`robotToolClass`）

输入为 `tools.Registry.List` 的 `ToolInfo`（按工具名建索引映射到 `req.Tools` 项）：

1. 明示只进展开面的工具名：`tool_exec`、`background_wait` → 不进默认面；
2. 声明副作用 tag（`write`、`validation`、`confirm`、`approval` 任一）→ 不进默认面
   （即便同时声明 `readOnly:true` 或派发语义 tag，矛盾声明取保守）；
3. 内置语义名表：
   - 派发类（`dispatch`）：`subagent`、`bot_send`、`bot_wake`、`bot_task_create`、
     `bot_task_assign`、`bot_task_steer`、`bot_task_cancel`、`bot_task_resolve`、
     `bot_task_stop_session`、`bus_send`、`bus_publish`；
   - 计划类（`plan`）：`plan_set`、`plan_update`、`plan_show`、`brief_amend`；
   - 问答类（`ask`）：`ask_user`、`confirm`、`notify_user`；
4. 插件语义 tag：`dispatch`、`plan`、`ask`、`report` → 进默认面（声明担责）；
5. `ReadOnly == true` → 进默认面（只读速查）；
6. 其余（无只读声明的工具，如写/shell/未知插件工具）→ 不进默认面。

## 4. 工具列表组装规则

- **未展开（默认面）**：`declare_short_task` 恒在索引 0，其后为 `req.Tools` 中满足
  `robotToolClass` 的项（保持 `agent-loop` compact 列表的相对顺序，即按名排序）。
  `tool_exec` 不在默认面 → `tool-helper` 的索引注入检测到
  `declare_short_task` 在场且 `tool_exec` 缺席时自动不注入。
- **已声明展开（展开面）**：`declare_short_task` 恒在索引 0（重复声明幂等更新理由），
  其后为 `agent-loop` 按 `compactTools` 产出的完整 `req.Tools`（去除重复
  `declare_short_task`），含写/shell/`tool_exec`。
- **非收窄会话**：直接移除 `declare_short_task` 后的 `req.Tools`，其余不动。
  注册表 `List` 仍含该工具，`tool-helper` 的工具索引与 `tool_find` 不得把它
  列为隐藏工具指引 `tool_exec` 调用（非机器人会话调了只会报错），
  `tool_exec(declare_short_task)` 明示直调口径（批3）。
- **waterfall 优先级**：本插件以 `priority = 200` 注册 `llm/request` waterfall，先于
  `memory-helper`（120）、`skill-helper`（100）、`tool-helper`（90）执行。修改
  `req.Tools` 后调用 `next(input)`，确保下游 `tool-helper` 看到的是收窄后的工具面
  （否则它会据未收窄面把 `tool_exec` 等隐藏工具索引注进来，抵消收窄）。

## 5. `declare_short_task` 工具契约

- **名称**：`declare_short_task`。
- **模型可见 schema**（由插件在 `llm/request` 组装时置入）：参数
  `reason`（string，必填说明，`minLength:1`）、可选 `remainingSteps`（integer ≥ 1）；
  说明文案与抽离前 `declareShortTaskSchema()` 逐字一致。
- **执行口径（不审批、不拒绝展开）**：
  - 注册在 `tools.Registry` 的 `ToolDef.Input` 使用宽松 schema（`{"type":"object"}`，
    不设 `required`/`minLength`/`minimum`、连字段类型都不约束），使空理由 `{}`、
    `{"reason":""}`、`remainingSteps` 为 0/负数/字符串、`reason` 非字符串都照常
    进入 handler 展开（参数形状不对只影响理由展示，不否决展开）；非法非 JSON
    参数由 tools 注册表按统一非法参数规则返回错误（与所有真实工具一致）。
    宿主状态条 `ExpandedDirectOf` 只认 `ToolDone` 的声明卡片，失败/运行中
    不假报「本轮已展开直做」。
  - 非机器人主轮会话若凭猜测调用该工具：返回 `StatusError` 明示「仅机器人模式主轮可用」，
    不改变收窄状态。
  - 机器人主轮调用后把 `(sessionID, agentTurnID)` 记为已展开并记录 `reason`，返回原文案：
    「已展开本轮工具面(短任务直做):下一步起写文件/shell/tool_exec 等全部工具可用;…」
    （理由为空时附「声明理由未填…」）。**同一步内模型已并发发出的其它调用照常执行**，
    展开效果从**下一步** `llm/request` 的 `Tools` 开始生效。
- **作用域只限本轮**：展开状态键为 agent `turnId`；下一轮 `Run` 产生新 `turnId`，
  自动回到默认面。进程内内存表按 `sessionID` 存最新轮条目（每会话仅一条，容量
  兜底淘汰最旧登记、不整表清空连带在飞展开轮被重新收窄），并监听
  `agent/turn-end` 清理已结束轮，不落盘、不跨轮串。

## 6. 缓存与工具索引

- `Tools` 数组顺序在默认面跨轮稳定（首位 `declare_short_task` + 已排序默认项），
  前缀缓存特性与抽离前完全一致；声明展开那一步 `Tools` 变长是显式代价。
- 本插件在请求组装早期裁剪 `Tools`（优先级见 `seam/llm` 登记表 `PriorityRobotToolFace`），因此 `tool-helper` 无需感知模式，
  原有「`declare_short_task` 在面且 `tool_exec` 不在面 → 不注入索引」规则原样生效。

## 7. 配置与 preset

- 无必填配置项（保留空配置即可）。依赖 `tools` 服务（`WithInject("tools")`）。
- 随发布 `rpc-release`（`scripts/presets.ps1` 的 `$rpcAllow`）与
  `examples/rpc/rpc.preset.json` 默认启用。
- 其它 preset 若启用机器人模式（宿主声明 `execMode=robot`），需同时 `enable`
  `robot-tool-face` 与 `robot-dispatch` 才具备完整的「收窄 + 纪律 + 软闸」；仅启用
  `robot-dispatch` 时只有纪律与软提醒，不裁剪 `Tools`。
- 未装载/停用本插件不再静默降级（批2）：桌面宿主核对三插件实际装载，
  插件列表补行+横幅、footer 警告逐项明示失去收窄与 `declare_short_task`；
  宿主 preamble、角色纪律与 `robot-dispatch` 纪律/提醒均按实际装载投影，
  不向模型宣称不存在的收窄面（未知时条件式表述）。

- **降级登记（下沉批0）**：本插件在清单 `degradation` 段自声明（`group:"robot-mode"`、`loss:"主轮工具面收窄与 declare_short_task 展开"`、`order:20`），宿主登记表数据驱动合并声明；旧组合无声明时种子兜底，缺失/停用/旧 preset 明示与批2 等价。
