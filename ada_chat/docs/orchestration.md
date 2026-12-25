# 机器人编排（orchestration）

编排是挂在 **leader 机器人**身上的一份配置，不再是独立的项目组实体：没有组 id、
组名和组家目录。leader 负责需求/问题分析、分配、监控、纠偏与验收汇总，成员在
任务基准工作区（或其副本）里执行。本文是编排的现行口径；工具参数细节见
[tool-bot-task-helper.md](../../ada_go/docs/tool-bot-task-helper.md)，家目录布局见
[bot-home.md](bot-home.md)，角色模板见 [role-templates.md](role-templates.md)。

## 1. 模型

一份编排（`Orchestration`，`internal/app/orchestration.go`）包含：

| 字段 | 语义 |
|---|---|
| 名单 `Members` | `botId` + 角色；leader 本人在名单内且恒在首位，角色恒为 `leader`，其余成员角色是自由文本（空按 `member` 理解，上限 24 字） |
| 基准工作区 `Workspace` | 任务的工作目录，必须是已存在的目录；派单时快照进任务，之后改基准不影响已派任务 |
| 隔离 `Isolation` | `copy`（默认，任务副本）或 `shared`（直接在基准目录跑）；`worktree` 未实现，设置时拒绝、存量值派单时明确报错 |
| 副本排除 `CopyExclude` | 自定义排除规则，上限 64 条；`CopyUseGitignore` 控制是否按 `.gitignore` 排除未跟踪文件（默认开） |
| 共享插件 `SharePlugins` | 创建时默认开；关着就不把编排共享插件目录交给任务/leader 进程 |
| 监听覆盖 `Watch` | 本编排的 leader 监听开关与阈值覆盖；未设的项跟随全局偏好/环境变量 |

约束与推论：

- 名单上限 8 人（含 leader）。成员可以同时出现在多个 leader 的名单里，
  侧栏仍只平铺一行；多个 leader 也可以编排同一个基准工作区。
- 成员的**常驻进程用它自己的工作区**，编排不改写；只有任务进程取任务基准
  （copy 时是副本目录）。新成员的常驻工作区默认取编排基准，之后可单独改。
- leader 身份就是拥有编排的那个机器人，模型不能指定或伪造；派单目标必须是
  自己名单里的成员，且不能是 leader 自己。
- 编排目录落在 leader 家目录：`bots/<leader id>/orchestration/`
  （`skills/`、`mcp.json`、`plugins/`、`tasks/<任务 id>/`、
  `copies/task-<任务 id>/`），随数据目录走，不随基准工作区走。

## 2. 入口与界面

- 机器人右键菜单「协作」、leader 会话头部「协作 / 任务 N」打开协作页
  （主区整页，不弹窗）：**名单**与**任务板**两个页签。
- 没有编排的机器人在名单页内直接「开启协作」填表单；已有编排在同一页编辑
  名单与角色、隔离模式、基准工作区、副本排除与共享插件，删除协作也在页内
  （单层确认）。名单页的「leader 监听」开关即时生效，只改本编排覆盖；
  全局关闭时页内明示。
- 名单页「创建成员」直接新建机器人并加入名单（可点角色卡，见
  [role-templates.md](role-templates.md)）；添加机器人表单里也可以选加入某个
  leader 的名单。移出有在途任务的成员会先单层确认。
- 任务板列出全部任务卡（运行中 / 待处理 / 已完成），点卡打开执行成员名下的
  托管任务会话回看过程（只读）；副本冲突与写集外文件的裁决在任务板内联处理。
- 改编排时若 leader 有轮次在跑，进程级输入（共享技能/插件目录）的切换等
  本轮结束再换进程；成员常驻进程不受名单变化影响、不重启。

## 3. 三层分工

不要混用三种委派方式（编排前置说明每轮都会注入这段）：

| 方式 | 适合 | 边界 |
|---|---|---|
| `subagent` | 自己会话内的临时分析/检索，可并行 | 只回摘要，不占名单、不进任务板 |
| `bot_send` | 问答、通知、串联等待 | 无任务板、无副本隔离、无验收跟踪 |
| `bot_task_*` | 正式派单 | 有名单、基准工作区与隔离、进度/纠偏/验收，结果由宿主送回 leader |

正式交付走任务板；不用私聊或共享记忆代替派单与验收。

## 4. 工具面（10 个）

实现是 TS 插件 `bot-task-helper`，经 `ada:host.invoke` 调宿主 `bot.task.*`
（扩展名 `bot.task`）；`sessionId` 由适配器填入，leader 身份由会话绑定推导。

| 工具 | 作用 | 宿主方法 |
|---|---|---|
| `bot_task_create` | 给自己建编排并自任 leader；已有则更新基准/隔离（无名字/描述） | `bot.task.create` |
| `bot_task_info` | 编排快照：leader、名单（数字 botId 与角色）、基准、隔离、共享记忆条数、任务统计、可复用会话 | `bot.task.info` |
| `bot_task_assign` | 派单给名单成员；`to` 只接受数字 `botId` | `bot.task.assign` |
| `bot_task_list` | 列出自己派的任务，可按状态/成员过滤 | `bot.task.list` |
| `bot_task_progress` | 看运行中任务的最新正文、最近工具、耗时与空闲（只读） | `bot.task.progress` |
| `bot_task_steer` | 向运行中任务注入 `hint`/`warning` | `bot.task.steer` |
| `bot_task_result` | 读任务结果与改动/冲突信息（可分段） | `bot.task.result` |
| `bot_task_cancel` | 取消任务（leader 或执行者可发起） | `bot.task.cancel` |
| `bot_task_resolve` | 逐文件裁决副本冲突/写集外文件 | `bot.task.resolve` |
| `bot_task_stop_session` | leader 停止成员正在生成的会话 | `bot.task.stopSession` |

成员侧建人走 `bot_add(orchestration=true, role=...)`：调用方必须已有编排，
新机器人直接进自己的名单。旧项目组工具（`team_*`）不留别名。

## 5. 派单与任务生命周期

- 标题必填（≤80 字），brief 必填（≤8000 字）：写清目标、输入、范围、
  禁止触碰的边界/写集、验收标准与要提交的证据，让没看过当前对话的成员
  也能独立执行。需求/问题登记簿已删除，分析结论直接写进 brief。
- `to` 必须是 `bot_task_info` 里的**数字 botId**，名字、数字字符串、0 和
  负数都拒绝——同名或改名时不猜。
- 可选 `key` 做幂等：同一 leader 下同 `key` 重复派单返回原任务。
  可选 `readOnly` 与 `writeSet`（相对路径清单）声明写集；copy 模式未声明
  写集表示应用全部改动，声明后写集外改动单独列出待裁决。
- 会话选择三选一：省略则新开托管任务会话；`reuseSessionId` 接续成员一条
  已有会话（须属该成员、未归档、当前空闲、未被未结束任务占用，否则明确
  报错）；`branchFromSessionId` 把已有会话深拷贝为独立分支再执行，原会话
  不动、可重复分支。两者不能同时填。同一会话同时只允许一个未结束任务，
  同一成员可用不同会话并行多个任务。
- 任务状态：`queued → running → done / failed / canceled / timeout`。
  单个 leader 同时运行上限 8 个，单个成员排队上限 4 个；运行上限 30 分钟，
  超时显式收尾（迟到完成以 `Late` 标记）。结果正文上限 32000 字。
- `bot_task_assign` 默认立即返回；任务结束后宿主把结果送回 leader 的发起
  会话形成新一轮（`wait:true` 只在确实需要同步结果时用）。leader 用
  `bot_task_result` 对照原验收核对证据，不能只看「已完成」。
- 成员视角：任务说明就是成员这一轮的输入，回答即任务结果。成员严格按
  brief、验收与写集执行，收到 leader 提示/警告立即纠正；范围变化先停下
  告知 leader，不擅自扩大。成员自己的常驻会话仍用自己的工作区，与任务
  现场互不影响（shared 互斥除外，见 §6）。
- 失败语义：派单校验失败（目标不在名单、标题/brief 为空或超长、写集路径
  非法、会话不可复用、上限已满）直接报错、不建任务；执行失败、取消、
  超时都显式收尾并通知 leader，copy 超时不应用副本、保留现场供查看。
  宿主重启时未结束任务标记中断（「宿主已重启,任务中断」），不自动重跑；
  编排与任务记录随 `state.json` 恢复，坏成员在恢复归一化时丢弃，
  基准工作区为空的编排整份丢弃。
- 任务会话默认只读：`bot_send`、消息总线、`bot_wake` 都不把消息投进任务
  会话，唯一例外是 leader 的 `bot_task_steer` 上下文注入（会话里显示
  「上下文注入 · leader 提示/警告」）。

## 6. 隔离：copy 与 shared

### copy（默认）

- 每任务一份基准工作区副本（`orchestration/copies/task-<id>/`）与独立任务
  进程，同成员多任务、多 leader 同成员都可并行。
- 副本排除分层，优先级从高到低：

  | 层 | 规则 |
  |---|---|
  | 硬排除 | 任意深度的 `.git` / `node_modules` / `.venv` / `__pycache__` / `.ada_tmp`（含旧 `.ada-tmp`）；取反也救不回来。`.ada` 整体排除后单独注入 `.ada/skills` 与 `.ada/plugins` |
  | `CopyExclude` | 用户显式规则（≤64 条），后写优先，`!` 取反可覆盖下面两层；绝对路径模式在校验阶段拒绝 |
  | `.gitignore` | 仅当基准是 git 仓库、开关开且能拿到已跟踪集合时生效；已跟踪文件与 `.env` / `.env.*` 永不被这一层排除；git 不可用时整层失效，宁可不排除 |
  | 根层默认 | 仅项目根的 `dist` / `build` / `bin` / `target`；子目录同名目录是源码，正常进副本 |

  模式语义：无斜杠按名匹配任意层级，含斜杠相对锚点（`CopyExclude` 是
  项目根，`.gitignore` 是它所在目录），`**` 跨段，尾随 `/` 仅目录，
  `!` 取反。不读 `.git/info/exclude` 与全局 gitignore，副本范围只由
  项目内可见规则决定。排除路径上的生成文件不应用、不计越界，只报个数。
- 结束后按派单基线把改动应用回基准目录：stat 预筛 + 哈希确认，识别重命名，
  产出 `diff.patch` 与逐文件统计。源文件在任务期间被改过（冲突）或改动落在
  写集外时**不覆盖源文件**，冲突与副本都保留，任务带冲突字段收尾。
- 裁决用 `bot_task_resolve(taskId, decisions={路径: copy|source|skip})`：
  `copy` 取副本写回，`source` 取源丢弃副本改动，`skip` 本次不处理；
  裁决记录落盘，重新应用时尊重已裁决项。先看 diff 再逐文件裁决，
  不要整批盲目取副本。任务板里可内联做同一裁决。
- 只读任务跳过应用审计；副本里的临时文件在副本自己的 `.ada_tmp/`。

### shared

- 任务进程直接在基准目录执行，不做副本；结束后按基线清单报告
  `ChangedFiles` 与外部改动，不做应用/合并。
- 同一成员的 shared 任务串行（不分 leader），并与成员自身会话互斥：
  成员自己正在生成时 shared 任务排队，反之亦然。写集重叠的任务靠串行
  调度避开，不做三方合并。

`worktree` 只有常量与归一化、没有实现：选它会被拒绝，存量数据派单时
明确报错，不会悄悄按 shared 跑。

## 7. 监控、纠偏与停止

- leader 用 `bot_task_list` 看状态/耗时，`bot_task_progress(taskId)` 看最新
  正文片段、最近工具（running/done/failed + 参数摘要）、空闲秒数与纠偏/
  监听计数。发完就等、只凭状态验收都不行。
- 发现偏离范围、遗漏验收、触碰禁止边界、长期无进展或工具连续失败，立即
  `bot_task_steer(taskId, level=hint|warning, message=...)`：写清偏离事实、
  必须恢复的边界、下一步与回报时限。只能 leader、只能对 running 任务；
  steer 是纠偏，不是给成员加新需求。提醒后仍不纠正，再次 `warning`，
  或 `bot_task_cancel` 后重派。
- 成员会话卡死或必须立刻停止时，`bot_task_stop_session(botId,
  targetSessionId?, reason?)` 终止其当前回合；省略目标停该成员最近更新的
  正在生成会话；不能停自己。关联的运行中任务同时按取消收尾。
- `bot_task_progress` 的字段：状态、已运行/空闲秒数、最新助手正文片段、
  最近 5 个工具（running/done/failed + 参数摘要）、`steerCount` /
  `watchCount` 与最近纠偏/监听时间。长工具 `running` 不等于卡住，
  工具连续 `failed` 才更像停滞；先核验再下结论。
- **后台监听（watch）**：宿主常驻循环默认每 10 秒扫描运行中任务，空闲
  3 分钟、长任务 20 分钟、纠偏后仍无活动、工具连续失败时把提醒推进
  leader 会话（正文标注宿主自动推送、不是用户消息）；同一任务冷却
  10 分钟、每小时上限 6 条（按任务独立计数）。监听只提供证据，不自动
  取消/重派；可选自动纠偏 `ADA_BOT_TASK_WATCH_STEER=hint|warning`
  （默认关，上限 2 次后回退提醒）。阈值由全局偏好/环境变量
  `ADA_BOT_TASK_WATCH*` 配置，本编排覆盖优先；开关在协作页名单页，
  没有设置页与浮窗。leader 收到提醒先用 `bot_task_progress` 核验真实
  状态再决定继续/纠偏/取消——提醒是启发式信号，不是判决。

## 8. 共享面：记忆、技能、MCP、插件

- **共享记忆**走宿主统一记忆的 `leader:<leaderId>` 作用域（个人记忆是
  `bot:<id>`）：leader 用 `memory_write(scope="leader")`，成员在任务里用
  `scope="leader:<leaderId>"`；只记长期决定与约定，不写密钥，任务状态看
  任务板不看记忆。每轮编排前置说明带共享记忆摘要（重要度优先，最多 6 条）。
  细节见 [tool-memory-helper.md](../../ada_go/docs/tool-memory-helper.md)。
- **共享技能**在 `orchestration/skills/`，作用域 `leader`
  （`ADA_SKILL_LEADER` / `${LEADER_PATH}`）：任务进程与 leader 常驻进程
  看得见，普通成员常驻进程不带（它可能在多个名单里，常驻时不替它选）。
  `skill_scaffold(scope="leader")` 写这里。细节见
  [tool-skill-helper.md](../../ada_go/docs/tool-skill-helper.md)。
- **共享 MCP** 是 `orchestration/mcp.json`：任务进程与 leader 常驻进程读
  这份，其余机器人读自己家目录那份。
- **共享插件**在 `orchestration/plugins/`，`SharePlugins` 开着才交给进程。
  它是插件等级模型里的「编排共享」级：目录按全局、编排共享、项目、
  机器人四级带等级前缀注入，同 id 冲突先比信任再比优先级（项目层
  不能影子编排共享），细节见 [plugin-levels.md](plugin-levels.md)。
- **前置说明**：每轮发送前按会话身份注入（leader 视角/成员视角/任务会话
  视角），不落对话记录；没有名单就不注入。leader 视角要求先遵守内置
  `leader-orchestration` 技能（职责边界、派单、监听提醒处理与交付验收
  合并为一份；任意机器人成为 leader 时自动补装，已有同名技能不覆盖）。

## 9. 事件与消息总线

任务状态变化经消息总线发到 `sys/bot/<leaderId>/task`，只有 leader 与名单
成员可订阅精确主题；能命中任务事件的通配形态一律拒绝。移出成员、删除
编排时同步回收其订阅；任务结束回收该任务会话的全部总线订阅。没有组聊天
主题与组别名。细节见 [message-bus.md](message-bus.md)。

## 10. 名单变更与删除

- 整体更新名单时被移出的成员：它名下本 leader 的未结束任务先取消，
  结果不再应用回基准；别的 leader 的任务不受影响。单独移出同口径；
  leader 本人不能移出（解散用删除编排）。
- 删除编排：取消并清掉名下任务与任务会话、副本与任务产物目录、
  `leader:<leaderId>` 共享记忆作用域和相关总线订阅；机器人与成员本身
  不动，编排目录里的技能/MCP/插件文件保留在 leader 家目录。
- 删除机器人：从所有名单摘除，它自己的编排随之消失，名下任务先取消。

## 11. 不兼容升级（旧项目组数据）

旧项目组数据不迁移：启动探测到旧 `teams`/`teamItems`/旧任务时，原
`state.json` 备份为 `state.json.bak-legacy-team-<时间>` 并明示丢弃计数；
旧 `team:` 记忆作用域清除并报条数；旧家目录 `teams/` 不删除、明示路径，
可自行取回。旧技能目录（`leader-responsibilities` 等三份）不自动删除，
新装的是合并后的 `leader-orchestration`，旧的留给用户自行清理。

## 12. 配置速查

| 配置 | 位置 | 默认 |
|---|---|---|
| 名单/基准/隔离/副本排除/共享插件 | 协作页名单页，或 `bot_task_create` + `bot_add(orchestration=true)` | copy、共享插件开 |
| 本编排监听开关与阈值覆盖 | 协作页名单页开关；阈值覆盖随编排落盘 | 跟随全局 |
| 全局监听开关/阈值 | 偏好（`WatchOff` 等）或环境变量 `ADA_BOT_TASK_WATCH*`，环境变量显式设置时优先 | 开；空闲 3m、长任务 20m、冷却 10m、6 条/小时/任务 |
| 自动纠偏 | `ADA_BOT_TASK_WATCH_STEER=hint\|warning` | 关 |
| 共享记忆 | memory-helper 的 `leader` 作用域 | — |
| 共享技能/MCP/插件 | `orchestration/{skills,mcp.json,plugins}` | 插件共享开 |

上限一览：名单 8 人、单 leader 同时运行 8 个任务、单成员排队 4 个、
任务运行 30 分钟、标题 80 字、brief 8000 字、结果 32000 字、
副本排除规则 64 条、成员角色 24 字。

## 13. 验收清单（leader 收尾前）

- [ ] 每个任务的 `bot_task_result` 已对照原 brief 与验收标准核过，
      不是只看状态与成员自述。
- [ ] 改动文件、验证命令与结果、未验证项与风险都已确认；缺证据的
      已返工重派，没有写成「已完成」。
- [ ] copy 冲突/写集外文件已逐文件裁决（或明确留待用户决定），
      没有整批盲目取副本。
- [ ] 汇总只报有证据的结论：交付物位置、实际验证、未解决问题、
      需要用户决定的事项。

## 14. 代码地图与验证

| 位置 | 内容 |
|---|---|
| `ada_chat/internal/app/orchestration.go` | 编排模型、名单增删、删除、监听开关 |
| `ada_chat/internal/app/bot_task_ops.go` | 派单、调度（copy 并行/shared 串行）、完成收尾、超时 |
| `ada_chat/internal/app/bot_task_copy*.go` | 副本创建/排除/基线应用/diff/裁决 |
| `ada_chat/internal/app/bot_task_watch.go` | 后台监听循环与阈值 |
| `ada_chat/internal/app/bot_task_steer.go`、`bot_task_resolve.go`、`bot_task_session_stop.go` | 纠偏、裁决、停会话 |
| `ada_chat/internal/app/orch_prompt.go` | 每轮编排前置说明与共享记忆摘要 |
| `ada_chat/internal/app/role_templates.go` + `role_skills/` | 角色模板与内置技能（含 `leader-orchestration`） |
| `ada_chat/internal/ui/orch.go`、`task_board.go` | 协作页与任务板 |
| `ada_chat/internal/bot/supervisor_bot_task.go` | `bot.task.*` RPC 宿主实现 |
| `ada_go/plugins/tool/bot-task-helper/` | 10 个模型工具（TS） |

```powershell
cd ada_chat
go test ./internal/app ./internal/bot ./internal/ui -run 'Orch|BotTask|Leader|Role'
cd ../ada_go
go test ./platform/bridge -run 'BotTaskHelper'
```

真实窗口里的协作页交互、真实上游模型派单与多 leader 并发仍需真机实测；
自检全绿不等于真机通过。
