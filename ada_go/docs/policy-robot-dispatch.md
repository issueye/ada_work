# `policy/robot-dispatch`：机器人主轮快速派发纪律与转后台软闸

> 契约性质：本文件是 `policy/robot-dispatch` 的行为契约。改行为先改本文，再改代码与测试。

## 1. 定位与边界

`robot-dispatch` 是 `ada_go` 的 Go `policy/*` **软策略**插件，负责「机器人模式主轮只
管任务管理与派发、长任务异步派子代理并释放会话」这一执行纪律在 agent 回合内的落地：

- **是什么**：按会话模式投影识别机器人模式主轮，向模型请求尾部注入快速派发纪律；
  主轮非子代理工具调用过多或运行过久仍未释放会话时，注入「转后台」软提醒并上报
  `control/update`（`context/injected`）供宿主展示。
- **不是什么**：
  - 不是门禁，不拒绝任何工具、不硬停轮次、不取消回合（遵守 `AGENTS.md` 红线 3）；
  - 不做权限/审批/沙箱边界（安全边界仍在 `policy/*` 装饰器与 guard）；
  - 不承担契约（`TaskBrief`）生成、汇报拼装、记忆块、收件箱、断点恢复与崩溃对账
    ——这些依赖宿主持久化与跨会话协调，继续留在桌面宿主；
  - 不把运行中的主轮整体迁移到引擎后台（引擎没有该 API），效果取决于模型读到
    软提醒后是否照做。

下沉到 agent 层的收益：桌面发送、移动端经聚合网关 `session.prompt`、CLI/RPC 直连
等所有经 `agent-loop` 的机器人主轮路径自动获得同一份派发纪律与软闸，不再因桌面
`sendToBot` 独有的拼尾与定时器导致网关轮次分叉。

## 2. 生效条件（模式判定）

模式判定先看会话 `Meta`（与 `policy/robot-tool-face` 的 `narrowedMeta`
同口径），`Meta` 未声明时才在 `control` 服务在场时（`TryService("control")`
动态解析 `control.Invoker`）调用只读 `session.list` 获取会话的
`execMode`/`kind`（与 `agent-control` 的 `infoLocked` 同源）：

- 生效：`ExecMode` 归一为 `robot`（`control.NormalizeExecMode`）且 `Kind != task`。
  覆盖机器人模式的主会话与旁聊（与 `policy/robot-tool-face` 的模式判定同口径）。
- 不生效：
  - `AGENT` 模式（`execMode=agent` 或未声明模式）：不猜模式、不注入；
  - 编排托管任务会话（`kind=task`）：执行面，由 leader 派单驱动；
  - 子代理会话：`Meta` 带档案名/父会话/深度>0 即否决（`SessionInfo` 没有
    子代理字段，只查 `session.list` 时被列进表且模式继承 `robot` 的子代理
    会被误判成主轮）；子会话通常也不在 `agent-control` 会话表内，双重保证；
  - `control` 服务不在场、`session.list` 失败或会话不在表内：判定为**未知**
    而非非机器人——本步不注入、不影响本轮正常执行，每轮 warn 一次明示，
    且**不缓存**未知结果，下一次请求/工具结果重试（首次查询失败不把整轮
    纪律与软闸静默判死）。
- **豁免轮**：宿主开的信箱消费轮（prompt 头「【信箱消费轮」，明说不要为汇报
  开新任务）与到限收尾轮（prompt 头「【收尾轮】上一轮已达单轮时长上限」，
  明说不要调 `subagent`）不注入纪律、不计步、不发转后台提醒——旧宿主纪律
  只挂 `sendToBot`、这两类轮不带派发纪律，无差别注入会与轮次自身指令
  正面冲突。识别只认末条 user 消息里的宿主标记。

**缓存口径**：模式投影在 `session.prompt` 开始时按轮刷新，同一 agent `turnId` 内
固定。插件按 `(sessionId, agentTurnId)` 缓存模式判定结果，每轮至多查询一次
`session.list`，避免每步请求都全量列会话；轮次结束（`agent/turn-end`）清理缓存。

## 3. 注入位置与可见性

### 3.1 模型可见文本

在 `llm/request` waterfall 中向 `req.Messages` **尾部**追加 `user` 角色文本。
注册优先级 `130`、**post-next 追加**（先调 `next` 让下游处理、返回后再挂尾部）：
`memory-helper` 以优先级 `120`、post-next 语义取最后一条 user 消息作自动召回
query，本插件若在它内层先追加纪律，召回 query 会变成纪律样板文而非用户原话；
`130` 高于 `120` 且低于 `background-helper` 的 `150` 与 `robot-tool-face`/
`context-inject` 的 `200`，纪律仍是
最终请求最后一条消息，下游注入者读到的最后一条 user 仍是用户原话。

- **不写 session**：不落 `session.Event`，不污染会话历史与压缩上下文，也不因主轮
  重建而丢失（每次 `llm/request` 重新计算并追加）。
- **前缀缓存友好**：只追加在消息尾部、不动 `system` 头部与 `tools` 列表；后续步骤
  新产生的工具消息仍在已注入文本之前，不会引起整段前缀失效。
- **快速派发纪律**（默认开启，`injectGuidance` 可关）：内容口径与原桌面
  `robotDispatchDiscipline` 一致——先一两句回复确认、简单问答/短任务直做、长任务
  `subagent async=true` 派发、派发前最多 2 个只读工具、要求子代理先给计划和方向、
  派发后说明已派发即结束本轮不等计划、派发失败不下场补位、默认工具面说明与
  `declare_short_task` 展开方式，并明示当前配置的步数/时长软闸阈值（关闭对应闸时
  不写对应阈值）。工具面尾段按 `robot-tool-face` 是否在场投影（批2）：以请求
  `Tools` 是否含 `declare_short_task` 判定（face 以登记表更高优先级在本插件外层
  组装工具面）；只停用 face 时纪律与转后台提醒明示「工具面未收窄、没有
  `declare_short_task`、不要调用不存在的工具」，短任务直做改走正文说明，
  不宣称不存在的收窄面。
- **模型分工提示**（下沉批A1）：机器人配了规划/审查或执行分工模型时，
  尾部文本在纪律之后带【模型分工】段（规划/审查带 `role="planner"`、
  批量执行带 `agent="execute" role="executor"`，文案与原宿主
  `modelRolesPreamble` 逐字一致）。输入零新契约：分工模型本就经
  `ADA_BOT_PLANNER_MODEL`/`ADA_BOT_EXECUTOR_MODEL` env 注入 agent
  进程（实例键含分工、换分工换进程），插件 apply 时读一次；未配置
  不注入、单模型行为不变。独立于 `injectGuidance`（关纪律不连带关
  分工）；豁免轮（消费/收尾）不注入，与原宿主只挂接活轮 preamble
  同口径。宿主保留分工配置校验、role 归一、按 role 选模型与按模型
  用量汇总；插件缺失/停用时降级明示失去模型分工提示（role 选模型
  本身不受影响）。
- **轮内软注入三件**（下沉批A2）：触发信号是本进程 `tools/result`，
  文本随下一次 `llm/request` 尾部带上（后续步仍读到）、首次实际注入
  时经 `context/injected` 上报宿主展示，文案与来源标签与原宿主注入
  逐字一致：①异步派发登记（`subagent` 成功且 `details.async` 非终态
  `running`）→【已派发·释放主轮】（来源「已派发」，每轮一次，并行
  派发不刷屏）；②派发失败（`subagent` 结果非 `ok`）→【派发失败·
  不要下场】（来源「派发失败」，每卡 `callId+stepId` 去重一次）；
  ③后台验证启动（`background_run` 成功、命令是 `platform/validation`
  严格口径已知验证命令、结果带 job id）→【验证已后台·释放主轮】
  （来源「验证后台」，每卡一次；掩盖退出码形态严格口径漏注时宿主
  汇报「验证未回」标记与完成收件箱兜底）。豁免轮不触发。跨轮回送
  仍留宿主兜底：计划/完成/异步终态失败 note（失败 note 附同口径
  不下场句）、后台验证完成收件箱、汇报未回标记——依赖宿主持久化
  与信箱，不下沉。
- **转后台软提醒**：本轮已触发的提醒按触发顺序随尾部文本一并带上，保证后续步仍能
  读到；提醒文本点名当前已跑非子代理工具数与已用秒数，不留「剩余只是收尾/验证就
  直接收尾」台阶，要求立即派发（`subagent async=true`）或先调 `declare_short_task`
  声明短任务直做。

### 3.2 界面上报（`context/injected`）

- 新触发一档软提醒、或轮内软注入首次实际进请求时发出 `control/update`（软注入 `source` 为「已派发」/「派发失败」/「验证后台」，与原宿主注入同标签同合并口径）：

  ```text
  kind = "context/injected"
  data = {"source":"转后台","text":<该档提醒正文>}
  ```

- `source` 恒为 `"转后台"`：宿主 `NoteAgentContext` 按「同一轮同一来源」合并，因此
  桌面只显示一条折叠的「上下文注入 · 转后台」行，内容更新为最新一档提醒；网关轮次
  经同一 `applyControlUpdateToApp` 映射同样展示。
- 快速派发纪律本身不上报 `context/injected`（与旧桌面一致：它不是过程里的额外
  注入行），只让模型看到。
- 上报失败或宿主不订阅 `control/update` 不影响模型注入与本轮执行。

## 4. 计量与触发规则

### 4.1 步数统计

- 监听 `tools/result` 事件（载荷 `map[string]any{"call": tools.CallInfo, ...}`），
  只统计本 agent `turnId` 内、名字不为 `subagent` 且不为 `declare_short_task`
  （大小写不敏感）的工具调用——派发与声明展开是主轮的期望动作，不计入步数闸。
- 去重键为 `callId+stepId`：`tool_exec` 内层调用与外层共用 `callId` 与
  `stepId`（前端只有外层卡片），同键只计一步；模型在后续步复用同一
  `callId` 是真实新调用，`stepId` 不同照常计（`callId` 为空时不去重）。
- 未知工具猜名调用也计步：注册表对未知工具以 error 结果广播
  `tools/result`（与 restrict/scope 拒绝同口径），猜名探索不再不可见。

### 4.2 时长统计

- 计时起点为本插件首次观察到该 `(sessionId, agentTurnId)` 的时刻（通常为首步
  `llm/request`，距 `agent-loop` 写 `turn/start` 仅毫秒级）。不依赖跨进程时钟或
  宿主消息时间戳。

### 4.3 触发档位与上限

- 在每次 `llm/request` 前评估第 `n = 已提醒次数 + 1` 档是否触发：
  - 步数闸开启且 `非子代理工具数 >= stepThreshold * n`；或
  - 时长闸开启且 `已用时长 >= timeThreshold * n`。
- 每次请求最多触发至 `maxReminders` 档上限（默认 2 档，硬上限 5 档，超过拒绝配置或
  收敛到上限）。一次请求若跨过两档（例如长工具一次跑了很久），循环补齐所有已达
  阈值档位并只发一条最新提醒的 `context/injected` 上报。
- 轮次结束（`agent/turn-end`，含 abort）清理该轮全部内存状态；另设活跃轮状态表
  容量兜底（超上限淘汰最旧项，不整表清空连带在飞轮），不常驻后台定时器、
  不起轮询 goroutine：**软闸只在下一次 `llm/request` 组装时评估**，长工具
  执行期间不注入（模型本来也读不到），工具返回组装下一步请求时提醒才到。

## 5. 配置（preset `patch["robot-dispatch"]`）

| 字段 | 类型 | 默认 | 说明 |
| --- | --- | --- | --- |
| `stepThreshold` | int | `3` | 步数软闸基础步数；`0` 取默认，`负数`关闭步数闸 |
| `timeThresholdSeconds` | int | `20` | 时长软闸基础秒数；`0` 取默认，`负数`关闭时长闸 |
| `maxReminders` | int | `2` | 每轮最多软提醒档数；`0` 取默认，`负数`完全关闭软提醒，硬上限 `5` |
| `injectGuidance` | bool | `true` | 是否每轮注入快速派发纪律文本；软闸独立于该开关工作 |

## 6. 与宿主（`ada_chat`）的分工

- **移出宿主**：`robotDispatchDiscipline` 常量及其在 `sendToBot` 的拼尾、模型分工 preamble 段（`modelRolesPreamble`，下沉批A1）、轮内软注入三件的工具回调注入与去重表（`noteAsyncDispatchRelease`/`noteSubagentDispatchFailure`/`noteBackgroundValidationRelease`、`dispatchFailNoted`、`subagentPlanState`，下沉批A2；宿主工具回调只落卡片状态真相）、
  `robotTurnBackgroundAfter`/`robotTurnBackgroundSteps`、定时器
  `armRobotTurnBackground*`、`maybeBackgroundRobotTurn*`、`nonSubagentToolCount`、
  `robotTurnElapsed` 与 `BotTool` 内的步数软闸调用。
- **留在宿主**：`robotPreamble` 与 `briefPreamble`（契约形态与汇报组织要求，经
  注册式 preamble 通道在发送时拼入，桌面与网关已共用；工具面段按三插件实际
  装载投影，见下）；`TurnBrief`/`ExecReport`
  生成与核对；run 日志与恢复；`ExpandedDirectOf` 对 `declare_short_task` 工具卡片
  的展示投影。
- **降级明示（批2）**：宿主核对三插件（`robot-dispatch`/`robot-tool-face`/
  `completion-audit`）实际装载——运行中进程以 initialize 报告的装配清单为准，
  未启动时按 preset（enable 白名单/disable/插件目录清单）与停用意图预测。
  缺失/停用时插件列表恒补行并逐项点名失去什么、列表横幅与 footer 警告、
  preamble 按实际装载投影（未收窄明示、未知条件式），工具纪律由 `policy/tool-discipline` 按模式分流注入（下沉批A3）且与本插件纪律去重；不自动改 preset、不替用户启用、不拒绝发送。
- **preset**：发布 `rpc-release`（`scripts/presets.ps1` 的 `$rpcAllow`）默认启用
  本插件并在 `$rpcPatch` 显式写出默认阈值——机器人模式 `execMode` 由 `ada rpc`
  控制层（`agent-control`）声明；`examples/rpc/rpc.preset.json` 同步启用。
  `agent-release` / `agent-real-release` 不含 `agent-control` 服务，不默认装载；
  其它 host 若自行通过 `agent-control` 声明 `execMode`，可在 preset 中显式启用。

- **降级登记（下沉批0）**：本插件在清单 `degradation` 段自声明（`group:"robot-mode"`、`loss:"快速派发纪律注入、转后台软提醒、轮内软注入与模型分工提示"`、`order:10`），宿主登记表由 preset 清单声明 + Caps 声明合并现算，不再写死三件；旧 preset/旧 plugins/旧 agent 无声明时宿主种子兜底，缺失/停用/旧 preset 明示行为与批2 等价。新 policy 插件只需清单登记 + preset 分档启用即可进明示。
