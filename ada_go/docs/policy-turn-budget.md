# `policy/turn-budget`：单轮 token 预算分档软反馈

> 契约性质：本文件是 `policy/turn-budget` 的行为契约。改行为先改本文，再改代码与测试。

## 1. 定位与边界

`turn-budget` 是 `ada_go` 的 Go `policy/*` **软策略**插件（下沉批B）：
原桌面宿主 `cost.go` 的单轮预算 80%/100%/200% 分档注入与退避重试
迁到 agent 层，桌面、移动端网关、直连 RPC 同口径；宿主删约 200 行
注入逻辑，只留里程碑落盘去重与汇报成本聚合。

- **是什么**：`agent/usage` 计量本轮累计（输入+输出），跨档后随
  下一次 `llm/request` 尾部注入收敛软提示，并经 `context/injected`
  （来源「预算」）上报宿主过程行；配了预算时每步请求尾部带预算
  口径段（原宿主 preamble 段的等价形态）。
- **不是什么**：不是门禁，不停轮、不拒绝工具、不改权限/审批；
  不写 session、不记账聚合——里程碑/收件箱去重、汇报成本行预算
  占比仍由宿主落盘计算（状态与记账真相留宿主）。

## 2. 预算配置投影（Meta/env 加法）

预算真相在宿主机器人配置 `TurnTokenBudget`，三路投影进来，
生效折算 **Meta 正数 > env 正数 > preset 配置正数**：

| 路径 | 形状 | 说明 |
| --- | --- | --- |
| 会话 Meta | `session.Meta.TurnTokenBudget`，经 `session.create` 的 `turnTokenBudget` 落 Meta、`session.prompt` 的 `turnTokenBudget`（指针：未声明保留已有、显式 0 清掉）逐轮刷新 | 宿主逐轮声明，改预算下一轮即生效；负数明示拒绝 |
| env | `ADA_BOT_TURN_TOKEN_BUDGET`（`seam/control` 词表，bridge 白名单随 `BotEnvNames` 放行） | 宿主按机器人注入进程，实例键含预算、换预算换进程；插件 apply 时读一次作进程级默认；非法值装配明示报错，不静默当不限 |
| preset 配置 | `turnTokenBudget` / `inject`（见 `config.schema.json`） | headless 默认；负数显式关闭（压 env 默认、不压 Meta 声明），`inject:false` 整插件不注入 |

全为 0/未声明即不限：不注入任何文本，headless 默认行为不变。
子代理会话不适用（预算是宿主一轮总量口径，子代理用量经工具
用量汇入父轮累计，子会话再分档会重复催收敛）。

## 3. 分档、注入与退避

- 分档与文案与原宿主逐字一致：80% 软提醒规划收尾、100% 收敛、
  200% 强收敛；每档每轮至多首次注入一次，用量一跳跨多档只报
  最高档一条；已注入档后续每步请求尾部常带（原注入进历史后
  每步可见的等价形态），不重复上报。
- 预算口径段与原宿主 preamble 逐字一致，上一轮用量达 80% 以上
  时明示占比（上一轮用量由 `agent/turn-end` 记，插件重启后首轮
  无记录则不提上一轮）。
- 退避重试原样迁入：`llm/request` 下游组装失败时该档不算已
  注入，后续请求按 5s/15s/45s 退避重试、封顶 4 次，退避窗口内
  跳过该档不计数。进程内尾注入本身不会失败，退避只兜下游
  waterfall 报错后同轮再组装的路径。
- 末步跨档（用量事件后本轮直接收尾、无下一次请求）不再注入已
  结束的轮：里程碑照记，下一轮口径段明示上一轮占比。
- 注册优先级 `140`（`seam/llm` 登记表 `PriorityTurnBudget`）：
  高于 memory 召回免召回 query 被预算样板污染，收敛提示在派发
  纪律之后更靠尾，后台完成事实（150）仍在最末。post-next 追加。

## 4. 宿主里程碑三态

宿主 `checkTurnBudget` 只记里程碑：跨新档一条、去重键
`budget:<会话>:<轮>:<档>:<预算值>`（旧无档键按 100% 认），
Detail 明示注入归属三态——插件在场「将在下一次模型请求注入」、
缺失「未装载/已停用，未注入模型（降级已明示）」、未知「装载状态
未知，无法确认」，不断言不存在的注入。

## 5. preset 分档与降级登记

- 只进 rpc 线（`presets.ps1` 的 `$rpcAllow` 与 `examples/rpc`）：
  预算配置来自桌面机器人 Meta/env，headless 此前无此口径不扩大；
  手动 enable + preset `turnTokenBudget` 配置仍可启用。
- **降级登记**：清单 `degradation` 段自声明（`group:"robot-mode"`、
  `loss:"单轮预算分档软反馈与预算口径注入(80%/100%/200%)"`、
  `order:50`），宿主种子兜底同值；缺失/停用/旧 preset 时插件
  列表、preamble 与预算里程碑三处明示，任务继续执行不中断。
