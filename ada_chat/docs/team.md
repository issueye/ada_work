# 项目组（Team）：leader 调度、任务副本与双记忆

> 状态：**设计稿；P0 已部分落地**（`team_create` / `team_info` / `team_assign` / `team_tasks` /
> `team_result` / `team_cancel` / `team_memory_*`、任务副本与团队/个人记忆）。基线 `65b912e`。
> **协议注（2026-12-11）**：旧的协议已按 ADR 0026 删除；文中旧的 `initialize` /
> `clientCapabilities._meta.ada_chat.extensions` 形状仅为历史设计，现行做法是在 RPC `hello`
> 的 `extensions` 里声明 `team`，工具经 `ada:host.invoke` → 自研 RPC 访问宿主。
> **实现注**：下文的 `internal/rpc`、`inject: rpc`、`rpc.Registry`、`rpcNotification`、
> `session/new` 等命名同样已随旧协议删除；现行对应物是 `internal/rpcclient`、`inject: host`、
> `seam/host`、`control.Update`、`session.create`。设计决策仍有效，实现细节以
> [rpc-control-layers.md](../../ada_go/docs/rpc-control-layers.md) 与
> [tool-team-helper.md](../../ada_go/docs/tool-team-helper.md) 为准。
> **移除注（2026-12-20）**：`task-helper` 已随 agent 插件、桌面任务卡与发布 allowlist 一并退役；
> 下文关于团队成员停用 `task-helper` 或 `.ada/tasks.json` 的段落只保留为旧架构的分析记录，
> 现行任务协作统一使用宿主会话计划与项目组任务域。
> **实现注（2026-12-13）**：首批优化已落地，逐条见 [team-bot-optimization.md](team-bot-optimization.md)：
> 任务实例发出的审批/提问按**请求 id** 路由；副本应用时读不出来、不是普通文件、源被删都记冲突；
> 取消任务、移出成员、删除机器人、删除项目组时停掉任务进程；`bot_send` / 消息总线 / `bot_wake`
> 不再落到任务会话；项目组变更**等当前这一轮结束再重启**成员进程。
> `worktree` 隔离**尚未实现**（建组、改组被拒绝；存量 worktree 组派单报错，§4.7.10 只是设计稿）；
> `bot_add` 的 `team` 参数只有该组 leader 能用。
> **实现注（2026-12-15）**：新增项目组需求/问题登记簿，leader 先 `team_item_add` 再按
> `itemId` 用 `team_assign` 派单，团队概览增加「需求」「问题」两页；细节见
> [team-items.md](team-items.md)。
> **实现注（2026-12-15）**：团队共享记忆已并入宿主统一记忆 `memory.Store` 的
> `team:<id>` 作用域，`team_memory_*` / 团队页 / 记忆页共用同一份快照；下面 §4.3、
> §4.7.5 等关于 team home `memory.json` 的细节是历史设计，旧文件只在升级时导入一次。
> 现状见 [team-items.md](team-items.md) 最后一节。
> **实现注（2026-12-15）**：leader 职责收口为「需求/问题分析 → 登记 → 分配 → 监控 →
> 纠偏 → 验收」；新增 `team_progress`（看运行中任务最新正文/工具/空闲）与
> `team_steer`（仅 leader 对 running 任务注入 hint/warning 上下文，留在任务会话过程行）。
> **实现注（2026-12-17）**：同一个机器人可以用**不同的会话并行多个任务**（不再按 bot 串行；
> shared 仍按写集冲突调度）。`team_assign.branchFromSessionId` 可以从成员的已有会话复制一份
> 独立分支会话保留已分析的上下文，原会话不动、可重复分支；对话菜单/会话右键也有「创建分支」。
> 相关文档：[product-analysis.md](product-analysis.md) §3（项目群组方向）、
> [bot-wake.md](bot-wake.md)（等待唤醒）、[bot-bundle.md](bot-bundle.md)（机器人包）、
> [tool-bot-helper.md](../../ada_go/docs/tool-bot-helper.md)（跨机器人工具）。

## 0. 结论摘要

| 问题 | 结论 |
|---|---|
| 项目组是什么 | 一个**共享工作区** + 一个 **leader 机器人** + 若干 **成员机器人** + 一块**任务板**。 |
| leader 如何指派 | 新工具 `team_assign`：宿主默认把任务写成成员的一条独立会话，**默认立即返回**；同一机器人可同时在**不同会话**跑多个任务。有连续上下文时可用 `reuseSessionId` 接续已有会话，或用 `branchFromSessionId` 从同一会话复制独立分支（保留已分析上下文，原会话不动）。成员完成后宿主把结果作为一条新消息送回 leader 会话，开始下一轮（`wait:true` 才原地等待）。一次模型步骤里可以并发派多个。 |
| 需求/问题登记 | 项目组有独立的结构化登记簿：leader 分析后先 `team_item_add` 登记需求或问题，再用带 `itemId` 的 `team_assign` 指派；团队概览新增「需求」「问题」两页，详见 [team-items.md](team-items.md)。 |
| leader 职责与监控 | leader 只做需求/问题分析、登记、分配、监控执行、纠偏和验收汇总，不亲自改代码/代跑测试；用 `team_progress` 看运行中任务，发现跑偏立刻 `team_steer(level=hint\|warning)` 注入，提醒后仍不改再取消重派并登记 issue。 |
| 共享文件 | 团队工作区是**基准**；默认每个任务在**项目副本**里执行，完成后按基线应用/标记冲突；`shared` 模式才直接在同一个目录里写。 |
| 共享记忆 | **团队记忆 + 个人记忆都在宿主统一 `memory.Store`**：团队在 `team:<id>`、个人在 `bot:<id>`；`team_memory_*` 与 `memory-*` 工具保留，摘要注入不变。旧的 `team home/memory.json` 只用于一次性升级导入。 |
| 共享插件 | 团队工作区的 `.ada/plugins/` 通过宿主注入 `ADA_RPC_PLUGIN_DIRS` 自动装配；创建团队时默认开启；`.ada/mcp.json`、`skills/`、`.ada/skills/` 随工作区共享。 |
| 并发 | 默认**项目副本隔离**：每个任务一份副本，任务间不共享可写文件；leader 决定并行或串行；`shared` 模式退回写集调度；跨进程用团队工作区锁。 |
| 隔离模式 | `copy`（默认，项目副本）/ `shared`（任务直接在成员的常驻进程里跑，写集 + 基线 + 检测）/ `worktree`（git 分支，**尚未实现**：建组、改组被拒绝，存量 worktree 组派单报错）。 |
| 任务隔离 | **默认每个任务一条独立会话**，同机器人可多条会话并行；也可用 `team_assign.reuseSessionId` 复用成员的已有会话并保留其上下文/原标题，或用 `branchFromSessionId` 从已有会话分支新会话。任务会话默认只读，防止用户输入干扰任务（“接管”是 P1）。机器人之间的消息投递也跳过任务会话。 |
| 每机器人进程 | 团队成员**一人一进程**；`copy` 模式按任务起停（cwd = 任务副本），`shared` 按成员常驻（`worktree` 设计为按成员常驻）。 |
| 归属 | 编排与 UI 在 `ada_chat`；agent 侧只加一个 **TS** 工具插件 `team-helper`、一层 宿主扩展调用桥 `ada:host.invoke`（Go 底层），以及宿主环境变量（§8.1）。 |

一句话：**项目组不是“群聊”，而是“leader 带一块共享工作区 + 一张任务板”**。群聊式 @成员、多人远程协作不在本期。

并发上有三条路：**默认 `copy`**（每个任务一份项目副本，任务间不共享可写文件）；**`shared`**（同一目录，写集 + 调度 + 基线 + 检测，适合小项目/串行）；**`worktree`**（git 分支隔离 + 合并，适合 git 仓库的大项目；**尚未实现**，列为 P1）。leader 按任务情况决定并行或串行——并行时默认各自副本，串行时也不必担心互相覆盖。

---

## 1. 目标与非目标

### 1.1 目标（P0）

1. 用户能把已有机器人放进一个项目组，选一个 leader；也可以**先建空组、再在组里创建组员**（第一个组员自动成为 leader）。
2. 用户只和 leader 对话；leader 用工具把任务指派给成员，拿到结果后汇总。
3. 成员共享同一份基准工作区、团队记忆、技能、MCP 配置与 TS 插件；任务在副本/分支里执行，结果可合并。
4. 有任务板可看：谁在做什么、做到哪、结果是什么、失败原因。
5. 失败、超时、停止都有明确状态，leader 能看到原因并决定重试或放弃。
6. **声明过写集的任务**不会互相覆盖；未声明的越界写入与重叠写入会被检测、标记并保留基线，不会静默丢失（§4.7）。
7. 退出项目组后，机器人恢复自己的原工作区，原有数据不丢。

### 1.2 非目标（明确不做）

| 不做 | 原因 |
|---|---|
| 自由群聊、@任意成员、成员之间随意对话 | 本期只做 leader 主导的指派；成员间对话仍可用 `bot_send`，但不进任务板。 |
| 同一工作区里“一个进程多 agent” | 需要 ada_go 的显式 agent registry；本期用“一人一进程 + 公共 cwd”达到同样效果。 |
| 多人/远程共享同一个项目组 | 只做本机单用户。 |
| 把桌面 UI 插件（ada_t）按团队隔离 | UI 插件是宿主级、全局的；团队共享的是 **agent 侧插件**（TS/MCP/技能）。 |
| 自动合并多个成员对同一文件的并发修改 | 默认项目副本隔离（§4.7.9）；`shared` 模式不做内容级自动合并；worktree 模式用 `git merge`，文本冲突仍要 leader/用户决定（§4.7.10） |

---

## 2. 概念

```mermaid
flowchart LR
  U[用户] -->|对话| L[leader 机器人]
  L -->|team_assign| T[任务]
  T --> M1[成员 A]
  T --> M2[成员 B]
  M1 --> W[(团队工作区)]
  M2 --> W
  L --> W
  W --- F[文件/AGENTS.md]
  W --- MEM[.ada/team/memory.json<br/>MEMORY.md]
  W --- P[.ada/plugins · .ada/mcp.json<br/>skills/]
```

| 概念 | 定义 |
|---|---|
| **Team（项目组）** | 一条持久化记录：名字、共享工作区、leader、成员、共享开关、任务列表。 |
| **Leader** | 项目组里唯一的“主导”机器人；只有它能调用 `team_assign`。它也是用户默认对话的对象。 |
| **Member** | 项目组里的执行机器人；有自己的模型、权限、环境变量，但工作目录被团队工作区覆盖。 |
| **Task（任务）** | 一次指派：标题、说明、执行者、独立会话、状态、结果文件。 |
| **Shared workspace** | 团队基准工作区；`shared` 模式下所有成员 cwd 与 fs 根，`copy`/`worktree` 下是副本/分支的同步源与合并目标（§4.7.9、§4.7.10）。 |
| **Team memory** | 宿主维护的团队级记忆库；所有成员可读，写入由宿主串行化。 |
| **Managed session** | `TeamID != 0` 且 `TaskID != 0` 的任务会话；默认只读，防止用户输入干扰任务。 |

关系约束：

- 一个机器人同一时间最多属于 **一个** 项目组；
- leader 必须是成员；**空组（0 个成员）没有 leader**，第一个加入的成员自动成为 leader；
- 一个工作区最多属于一个项目组（避免两个团队抢同一个 `.ada`）；
- 成员数 0–8（含 leader）；任务并发见 §9.4。

---

## 3. 用户旅程

### 3.1 创建项目组

1. 侧栏“项目组”标题右侧 `+`。
2. 填名字、描述，选 **基准工作区**（默认 = 所选 leader 的当前工作区；也可以选别的目录）。
3. 选 leader（单选，可**暂不指定**），再勾成员（多选；已在其它项目组的机器人灰掉）。一个机器人都没有也可以直接建组。
4. 隔离模式在对话框里选：**项目副本**（`copy`，默认）或 **共享工作区**（`shared`），旁边一句话说明各自的含义；“共享插件”默认开，旁边一行风险提示：*团队工作区 `.ada/plugins/` 里的 TS 插件会在成员进程内运行；只加入你信任的目录。*
5. 创建后：写 `.ada/team/` 元数据、打开团队页；有 leader 时同时建 leader 会话。任务开始时才复制项目副本。
6. 空的组在团队页里点 **创建组员**：直接新建一个机器人并入组（组员表单不填工作目录，进程固定跑在基准工作区），第一个组员自动成为 leader；已有组员时同一入口继续加人（上限见 §6.3）。

> 默认用 leader 的工作区作为基准，是为了让 leader 不丢上下文。创建对话框必须显示一行：
> *“成员的任务在项目副本里执行；成员自己工作区里的文件在团队内不可见，退出后恢复。”*

### 3.2 用户和 leader 对话

用户在团队页（或侧栏 leader 会话）输入，消息进 leader 会话。leader 的每一轮都带团队前置说明（§4.5），知道：

- 自己是 leader；
- 成员名单与各自状态；
- 共享工作区路径；
- 共享记忆摘要；
- “可委派的工作用 `team_assign`，不要自己全做”；leader 的完整职责与禁区由内置
  `leader-responsibilities` 技能说明。

### 3.3 leader 指派

leader 在一次回答里可以：

- 调一次 `team_assign`：默认立刻返回任务 id，本轮可以先结束；成员完成时宿主把结果作为一条新消息送回 leader 会话，开始下一轮（复用 `bot_wake` 的等待机制）；
- 调多次 `team_assign`（工具并发执行）：一次发出多个就是并行，结果逐个回来；
- 传 `wait:true` 原地等到成员完成再继续（等待期间桥会发进度心跳，§9.3）。

> 并行还是串行由 leader 决定：**一次发多个就是并行**（默认 copy 各自副本，安全）；**拿一个结果再发下一个就是串行**。不需要额外的 `parallel` 工具。

### 3.4 用户查看与干预

- 团队页右侧任务板：进行中 / 排队 / 已完成 / 失败；
- 点任务打开成员的任务会话（P0 只读；“接管”见 P1）；
- 可以取消任务、复制结果、在文件管理器中打开结果目录；
- 成员向用户提问（`ask.request`）时，任务卡显示“等待回答”，顶部弹出原有提问表单；
- 用户点“停止”停的是 leader 当前轮；成员任务默认继续跑，任务板可单独取消。

### 3.5 移出 / 删除

| 动作 | 行为 |
|---|---|
| 移出成员 | 要移出的成员手上还有排队/进行中的任务时先确认；确认后取消这些任务、停掉任务进程，再移出。原本在运行的机器人等当前这一轮结束再重启，回到自己的原工作区；本来就停着的不会被顺手拉起。 |
| 更换 leader | 允许；leader 会话保留，新 leader 收到“你已成为 leader”的前置说明。 |
| 删除项目组 | 确认后取消进行中任务并停掉任务进程；成员等当前这一轮结束再重启回各自工作区；机器人、会话都保留；**不删除工作区文件**，只删 `.ada/team` 元数据（可选勾选）。 |
| 删除 leader 机器人 | 不要求先转移：删除时 leader 顺延给还在的第一个成员（角色改为 leader、清空缓存的 leader 会话）；组里一个人都不剩就退回空组（组长 0，组保留）。撤销按原角色放回，撤销的是 leader 就夺回 leader 位。 |

> 项目组的任何变更（建组、改基准工作区、改项目组路径、切「共享插件」开关、加/移成员、删组）都**不当场停进程**：
> 成员有轮次在跑时只记下“等这一轮结束再换进程”。这一轮结束（正常结束、失败、用户点「停止」、或那条对话
> 被删掉）后先停旧进程、起新进程，再派排队的任务、发排队的消息。本来就停着的机器人不会被顺手拉起。
> 机器人自己在这一轮里调 `team_create` 也不会被打断。界面上一次保存连着改几样时，每个成员只换一次进程。

---

## 4. 共享资源模型

### 4.1 有效工作区（核心决定）

> 本节默认 **shared** 模式；`copy`/`worktree` 的 cwd 见 §4.7.9 / §4.7.10，三者都通过 `EffectiveWorkspaceFor` 收口。

```go
// EffectiveWorkspaceFor 返回某个会话实际使用的工作区：
//   - 非团队:自己的 Workspace；
//   - copy:任务会话用任务副本，其他会话用团队工作区；
//   - shared:团队工作区；
//   - worktree:非 leader 成员的任务会话用各自 worktree，leader 与普通会话用团队工作区。
func (a *App) EffectiveWorkspaceFor(b *Bot, s *Session) string
```

生效点（全部走同一个函数，避免漏改）：

| 位置 | 现状 | 改为 |
|---|---|---|
| `Supervisor.spawnRPC` | `cmd.Dir = b.Workspace` | `cmd.Dir = a.EffectiveWorkspaceFor(b, s)`（任务启动要带任务会话；无会话时按 bot 的普通实例） |
| `Supervisor.baseEnv` | `ADA_BOT_WORKSPACE=b.Workspace` | 对应会话的有效工作区 |
| `rpcSessionFor` | `r.rpc.NewSession(ctx, b.Workspace)` | 对应会话的有效工作区 |
| `InstanceKey` | 工作区 + 模型 + 权限 + 环境 | 团队成员再拼 `team=<id>,bot=<id>`；`copy` 的任务实例再拼 `task=<id>`（任务级进程） |
| `BotIDsInWorkspace` / keeper 分组 | 按 `b.Workspace` | 团队成员只返回自己；`copy` 的任务实例只服务该任务；非团队保持原逻辑 |
| 机器人详情/编辑 | 显示 `Workspace` | 显示“项目组基准：<path>”或“任务副本/worktree”；工作区字段禁用 |

> `copy`/`worktree` 模式下 `Team.Workspace` 仍是基准/合并目标与共享资源根；成员 cwd 是任务副本或 worktree（§4.7.9 / §4.7.10）。三种模式都通过 `EffectiveWorkspaceFor` 收口。

**为什么覆盖 cwd，而不是给每个成员建软链/共享子目录：**

- `fs-local` 在 RPC 模式下把 `/workspace` 绑定到进程 cwd；cwd 是唯一能让 `fs`、`shell`、`mcp-client`、`session-jsonl`、`context-inject` 同时共享的根。
- 软链/目录联接在 Windows 需要额外权限，且 fs-sandbox 对符号链接的解析不保证；跨盘符更麻烦。
- 覆盖 cwd 对 agent 完全透明，不需要新的虚拟路径或 RPC 方法。

**代价**：成员原工作区在团队内不可见。这是产品选择，必须在创建/加入时明确提示；退出即恢复。

### 4.2 文件

> 共享模式：所有成员看到同一份文件；worktree 模式：源码在各自分支，合并后进入主工作区。

| 资源 | 路径 | 共享方式 |
|---|---|---|
| 工作区文件 | `<teamWorkspace>/**` | 基准；`shared` 直接写，`copy` 在任务副本，`worktree` 在分支 |
| 个人记忆 | `<家目录>/bots/<botID>/data/memory.json` | 每个 bot 一个文件（§4.3） |
| 项目说明 | `AGENTS.md`、`README.md` | 随工作区/副本/分支 |
| 技能（组共享） | `<家目录>/teams/<teamID>/skills/` | `skill-helper` 的 team 作用域；对全体成员生效 |
| 技能（私有） | `<家目录>/bots/<botID>/skills/` | 只对这个机器人生效；宿主注入 `ADA_SKILL_BOT` |
| MCP | `<家目录>/teams/<teamID>/mcp.json` | 宿主注入 `ADA_RPC_MCP_FILE`；与项目目录无关 |
| 任务产物 | `<家目录>/teams/<teamID>/tasks/<id>/brief.md`、`result.md` | 宿主写，成员可读 |
| 团队说明 | `<家目录>/teams/<teamID>/TEAM.md` | 宿主生成，人/agent 可读 |

> 并发写由**写集 + 调度 + 基线 + 完成校验**处理（§4.7）；任务结果仍要求成员列出“改动的文件”，leader 汇总时能看出越界与冲突。

### 4.3 记忆：团队记忆 + 个人记忆

> 2026-12-15 更新：本节下面的「两套文件」存储方案只保留为历史记录。现在只有
> `memory.Store` 一个库，团队记忆是其中的 `team:<id>` 作用域；旧 `memory.json`
> 在升级时导入一次，运行期不再读写。

**问题**：`memory-helper` 是“进程内缓存 + 读改写整个 JSON”。多个成员进程共享同一个 `.ada/memory.json` 时，A 写入后 B 的缓存已过期，B 再写会把 A 的记录覆盖掉。

**方案**：两套记忆并存，互不覆盖。

| 记忆 | 存储 | 谁写 | 工具 |
|---|---|---|---|
| **团队记忆（共享）** | `<家目录>/teams/<teamID>/memory.json` | 宿主单写者（UI 线程 + 团队锁） | `team_memory_add/search/list/forget` |
| **个人记忆（私有）** | `<家目录>/bots/<botID>/data/memory.json` | 每个机器人自己的 `memory-helper`（每个 bot 一个文件） | `memory_write/search/forget`（现有工具） |

- 团队记忆渲染为 `<家目录>/teams/<teamID>/MEMORY.md`，每轮前置说明注入截断摘要（固定优先 + 最近，≤ 4 KiB）。
- 个人记忆仍由 `memory-helper` 读写，保留自动召回；`memory-helper` **不禁用**。
- 个人记忆文件按 bot 隔离，避免两个进程共写同一个 JSON；即使多个成员同时写，也是不同文件。
- 记忆与工作区解绑：记忆由宿主统一服务持有（scope=`bot:<id>`），`shared` / `copy` / `worktree` 都一样；不再有每机器人记忆文件。
- 任务副本里不再物化记忆、也不再读回合并：任务进程直接读写宿主统一记忆（`memory.Store`，有写锁）。同机器人现在也可以并发多个任务，不再靠「一个机器人只跑一个任务」来规避写入冲突。
- 成员离开团队时，可选择“把团队期间的私人记忆合并回自己的原工作区”（按记录 id/updatedAt 合并，不覆盖更新的记录）。

团队记忆记录格式：

```json
{
  "version": 1,
  "records": [
    {
      "id": "m-12",
      "text": "登录页错误码统一用 4xxx；已和后端确认。",
      "tags": ["决策", "api"],
      "pinned": true,
      "botId": 3,
      "botName": "小A",
      "taskId": 7,
      "createdAt": "2026-12-07T10:12:00+08:00",
      "updatedAt": "2026-12-07T10:12:00+08:00"
    }
  ]
}
```

规则（团队记忆）：

- 每条 ≤ 2000 字符；团队 ≤ 500 条；超限拒绝并提示先 `team_memory_forget`。
- `pinned` 记录不会被淘汰；摘要优先包含。
- 作者可删自己的记录；leader 可删任意记录；其他成员只能读。
- `MEMORY.md` 是宿主生成的只读视图；手改会在下一次记忆变更时被覆盖，写入一律走 `team_memory_*`。
- 记忆里**不要放密钥**：团队记忆所有成员可见；个人记忆只属于该机器人，但仍会进它的模型上下文。

前置说明里明确两者：

```text
- 个人记忆用 memory_*（只属于你，自动召回）；团队共享记忆用 team_memory_*。
- 需要全组知道的事实/决策写 team_memory_*；个人偏好/草稿写 memory_*。
```

**为什么不直接用 `memory-helper` 的共享文件**：见上面的缓存覆盖问题。未来若 `memory-helper` 支持跨进程锁 + 写前重读，可以再合并两套；本期不把正确性押在它上面。

### 4.4 共享插件

```mermaid
flowchart LR
  H[ada_chat Supervisor] -->|注入 env| P[ada rpc 进程]
  P -->|loadTarget preset| M[内置插件]
  P -->|ADA_RPC_PLUGIN_DIRS| E[LoadDir 团队 .ada/plugins]
  E --> A[装配 Plan]
  M --> A
  A --> R[RPC Serve]
```

- 团队工作区 `<teamWorkspace>/.ada/plugins/<id>/plugin.json` 是共享插件目录。
- 宿主启动成员进程时加环境变量：
  `ADA_RPC_PLUGIN_DIRS=<teamWorkspace>/.ada/plugins`（多个目录按平台路径分隔符：Windows `;`、Unix `:`）。
- `ada rpc` 在 `loadTarget` 之后、`assemble.Plan` 之前，把每个目录 `plugin.LoadDir` 进来的清单追加到列表；目录不存在就忽略。
- 追加的插件仍受 preset 的 `enable`/`disable` 语义约束：preset 用了 `enable` 白名单时，把团队插件的 id 也追加进 `enable`，否则会被白名单挡掉；`disable` 优先级更高。
- 团队设置里“共享插件”关闭时，不注入这个变量。
- 插件 id 与内置冲突时装配失败，成员进程启动报错；错误直接显示在机器人状态里，不静默跳过。
- **不自动热加载**：改完插件要重启成员进程。团队页提供“重启所有成员”按钮；成员下次启动也会自动带上最新插件。
- MCP 不走这个变量：`.ada/mcp.json` 随 cwd 共享，`mcp-client` 本来就读它。

新增的宿主环境变量：

- `ADA_RPC_DISABLE_PLUGINS=task-helper,schedule-helper`：按 id 把清单标记为 disabled，避免成员共写 `.ada/tasks.json` / `.ada/schedules.json`；
- 记忆走宿主的 `host.memory.*`（单写者、跨会话共享），`memory-helper` 只是客户端（§4.3）。

> 这些变量只由桌面宿主设置，属于 host adapter 的输入；仍然符合“产品差异来自 preset + host”的红线，不把团队逻辑写进内核或 provider。

### 4.5 每轮前置说明（team preamble）

不生成 per-team preset，也不改系统提示词文件；由宿主在发送时拼接一段**不落进对话记录**的前置说明。

```text
【项目组】前端重构组（基准工作区 E:\proj\web，默认任务副本隔离）
成员：小A（leader，你）、小B（成员）、小C（成员）
你是 leader。
- 可委派的工作用 team_assign 指派给成员；不要替成员做本可以并行的工作。
- 指派后等待结果（默认）或先结束本轮，完成时你会被唤醒。
- 汇总时只回报结论、改动文件、验证结果与风险；过程细节折叠在任务会话里。
- 个人记忆用 memory_*（只属于你，自动召回）；团队共享记忆用 team_memory_*；不要把密钥写进去。
- 团队里没有 task_add / schedule_create；跨会话任务用 team_tasks；定时任务暂不支持。
- 文件与插件在团队基准工作区；默认任务在副本里执行，所有成员看到同一份基准；写集只用于提示/应用范围，不传也可以。

【共享记忆摘要】
- [固定] 登录页错误码统一用 4xxx；已和后端确认。
- [决策] 接口层先用 mock，等后端联调再切。
```

- 上限 8 KiB；记忆摘要最多 4 KiB，其余靠 `team_memory_search`。
- 成员收到的是同一段，但第一行改为“你是成员 小B”，并追加“你的回答会作为任务结果交给 leader；不要向用户提问，除非被阻塞”。
- 实现：`Session.PendingPreamble`（与 `PendingHistory` 同模式），由 `sendText` 设置，supervisor 在 `sendRPC` 里取走；重试时不重复拼接。
- 是否注入按**机器人是否属于项目组**判断（`TeamOfBot`），不按 `Session.TeamID`：leader 在加入团队之前创建的旧会话也要能指派。

### 4.6 现有 `Workspace` 调用点审计

改成 `EffectiveWorkspaceFor` 的地方（实现时逐项核对，避免“界面写团队目录、进程跑原目录”）：

| 调用点 | 处理 |
|---|---|
| `Supervisor.spawnRPC` / `baseEnv` / `rpcSessionFor` | 改用有效工作区（进程 cwd、`ADA_BOT_WORKSPACE`、`session/new.cwd`） |
| `app.InstanceKey` / `BotIDsInWorkspace` | 团队成员按 team/bot 强制独占实例（§4.1） |
| `state.go` 恢复时的工作区存在性检查 | 用有效工作区；成员自己的目录暂时不存在不应把机器人标成错误 |
| `ui/bots.go`、`ui/chat.go`、`ui/sidebar.go` 的路径显示 | 显示有效工作区，并加“项目组共享”徽标；编辑对话框的工作区字段禁用 |
| `ui/caps.go` 技能扫描 | 用有效工作区（否则看不到团队 `skills/`） |
| `plugins/mcp.go` 的 `.ada/mcp.json` | 用有效工作区；团队里只允许宿主/UI 写，成员模型不直接改（§4.7.5） |
| `plugins/task.go` 的 `.ada/tasks.json` | 团队成员**禁用 `task-helper`**（多进程读改写会丢任务），任务统一进项目组任务板；非团队保持原逻辑 |
| `app/bot_bundle.go` 导出/导入 | **保持 `b.Workspace`**：机器人包只带自己的原工作区，不导出团队共享内容 |
| `app/schedules.go` 的定时任务文件 | 团队成员**禁用 `schedule-helper`**（共享 `.ada/schedules.json` 会重复触发）；P1 再做宿主级团队定时任务 |
| `app/bot_ops.go` 的 `bot/add` | 带 `team` 时只允许该组的 leader 调用（成员名单归 leader 管；普通成员、组外机器人都会被拒绝）；空组没有 leader，第一名成员由用户在界面里创建。不带 `team` 的普通机器人不受影响 |

> `ui/plugins` 里的 `chat-mcp`、`task` 卡片都读宿主快照；快照里增加 `EffectiveWorkspace`（普通会话）与 `TaskWorkspace`（任务会话）字段，比在 UI 里判断团队关系更稳。

### 4.7 并发与一致性

团队工作区把“并发写”从边缘情况变成了默认情况：两个成员任务同时跑、用户 IDE 也在改、UI 还在写 MCP。默认用**项目副本**把可写文件隔开；`shared` 模式退回写集/基线/检测。这里把风险、保证和实现分层写清楚；**不承诺自动语义合并**，承诺的是“不静默丢、能定位、能恢复”。

#### 4.7.1 故障模型

| 风险 | 典型场景 | 后果 | 本章对策 |
|---|---|---|---|
| 覆盖写 | A、B 同时改 `src/login.tsx` | 后写者覆盖先写者 | 默认项目副本（§4.7.9）；shared 用写集调度（§4.7.2）；冲突保留（§4.7.3） |
| 越界写 | 任务声明只改 `src/a`，却顺手改了 `README.md` | 评审漏看、冲突不可见 | 基线 + 完成校验（§4.7.3） |
| 丢失更新 | 两个进程读改写 `.ada/tasks.json` / `schedules.json` | 记录消失 | 团队成员禁用这类工具（§4.7.6） |
| 半写/损坏 | 进程在写 JSON 时崩溃 | 文件无法解析 | 临时文件 + rename + `.bak` + 隔离坏文件 |
| 跨进程双写 | 用户开了两个 ada_chat | 两边都以为自己是唯一写者 | 单实例锁 + 工作区锁（§4.7.7） |
| 陈旧租约 | 成员崩溃，租约文件没删 | 后续任务被误挡 | TTL + 任务状态校验 |
| 外部修改 | 用户在 IDE 里改文件 | 任务结果基于旧内容 | 完成时用 git/扫描列出变化，标记 `foreignChanges` |
| shell 绕过 | 成员用 shell 命令写文件 | 绕过 fs 写租约 | 团队默认关闭 shell；开了就只做检测（§4.7.4） |

#### 4.7.2 写集与调度（仅 `shared` 模式）

> `copy` / `worktree` 模式靠隔离，不做写集调度；`writeSet` 仍记录，用于决定“哪些改动允许应用/合并”，以及越界提示。

`TeamTask` 增加：

```go
WriteSet []string `json:"writeSet,omitempty"`
Managed  bool     `json:"managed,omitempty"` // 是否声明了写集
```

`team_assign` 增加可选参数 `writeSet: ["src/login/**", "docs/*.md"]`：

- 路径相对团队工作区，统一 `/`；拒绝绝对路径、`..`、盘符、NUL；
- `**` 跨目录、`*` 单段、`?` 单字符；最多 32 个模式；
- **省略** = 未声明（unmanaged）；
- `readOnly: true` = 只读任务（不写）；
- `writeSet: []` 且 `readOnly: false` = 在 `shared` 里按“未声明”处理；在 `copy` 里应用全部改动。
- 保留路径不可写：`.ada/team/**`、`.ada/mcp.json`、`.ada/plugins/**`（团队记忆、任务产物、MCP、插件由宿主/用户维护）。

重叠判定采用**保守**策略：能证明不相交才并行，否则按冲突处理。

- 精确路径：相等即冲突（Windows 忽略大小写）；
- 通配符：静态前缀有包含关系，或两个模式可能匹配同一路径 → 冲突；
- 无法判定 → 冲突。

例子：

| A 的写集 | B 的写集 | 结果 |
|---|---|---|
| `src/login/**` | `src/api/**` | 不相交，可并行 |
| `src/**` | `src/login.tsx` | 重叠，串行 |
| `docs/*.md` | `docs/readme.md` | 重叠 |
| `src/a.ts` | `src/A.ts` | Windows 下重叠 |

> 写集是“声明”，不是安全边界：成员仍可能写到别处，P0 靠完成校验发现；P1 的租约策略才拦截 fs 工具写入。

团队设置 `concurrency`：

| 模式 | 行为 |
|---|---|
| `strict`（默认） | 只允许写集**互不相交**的任务并行；未声明写集的任务在**没有其他任务运行**时才启动；只读任务可与写任务并行 |
| `loose` | 不检查写集，允许并行；若两个任务写集重叠且时间窗重叠，完成后标 `Conflicts`（事后判定） |

调度顺序：

1. 先看成员队列（同一成员永远串行，§9.4）；
2. `strict` 下再与所有 `running` 任务比较写集；冲突则状态 `queued`，原因 `write-scope-conflict`；
3. 任务完成/失败后，按 FIFO 扫描队列，启动第一个不冲突的任务（不阻塞后面本可并行的任务）；
4. `team_assign(wait:true)` 会一直等到真正完成；等不到就按超时返回 `queued/running`；
5. 工具返回 `queuedReason`，leader 知道“不是没派，是在排队等文件”。

写集在执行前的实际作用：

- 宿主把写集展开成当前存在的文件（最多 200 个），复制到 `.ada/team/tasks/<id>/base/`，并记录 SHA-256；
- 写集同时写进成员的前置说明：“只允许修改这些路径”；P0 是约定，P1 由租约策略强制（§4.7.4）。

#### 4.7.3 基线、变更采集与冲突判定

任务开始时：

1. 解析写集，复制基线文件（单文件 ≤ 2 MiB，整任务 ≤ 20 MiB；超限只存哈希）；
2. 如果是 git 仓库，记录 `git status --porcelain` 与 `HEAD`；
3. 写 `.ada/team/tasks/<id>/meta.json`（写集、基线哈希、开始时间）。

任务结束时：

1. 对写集中的文件重新哈希，记录“任务期间的变化”；
2. git 仓库：再跑一次 `git status --porcelain` + `git diff`，差集写入 `changes.json`、`diff.patch`（≤ 1 MiB）；非 git 仓库：扫描工作区（排除 `.git`、`.ada/team`、`.ada_tmp`、`node_modules`，上限 20k 文件）比较大小/mtime；
3. 判定：

   | 情况 | 字段 |
   |---|---|
   | 变化路径都在写集内 | 正常 |
   | 有变化路径不在写集内 | `OutOfScope []string` |
   | 两个并行任务写集重叠（仅 loose） | `Conflicts []string`（交集） |
   | 变化发生在任务开始前已有、且不是本任务写的 | `ForeignChanges []string`（git 能区分时） |
   | 未声明写集 | 所有变化进 `OutOfScope`，UI 提示“未声明写集” |

4. 结果写 `result.md`，与 `changes.json`、`base/` 一起保留；状态仍是 `done`，但带冲突字段。

> 重哈希、`git status`、目录扫描都是 I/O，不在 UI 线程做：任务完成回调只投递“待校验”，后台协程算完后再回 UI 线程落状态、写 `result.md`、唤醒等待方。`BotTurnDone` 可能重复投递，按任务状态做幂等（`done` 后忽略）。

**不自动合并、不自动回滚**：冲突时保留基线、当前文件、成员结果三份，由 leader 或用户决定。UI 提供“查看差异 / 恢复基线（危险，二次确认）”，不做静默覆盖。

> `ForeignChanges` 只在 git 仓库可靠：非 git 场景只能看到“文件变了”，无法证明是谁改的，因此降级为 `OutOfScope` 并提示“无法归因”。

#### 4.7.4 租约：从“约定”到“强制”

宿主为每个任务写一份租约，按 **RPC 会话 ID** 索引（每个任务一条独立会话，宿主要在 `session/new` 返回后才知道 ID）：

```json
{
  "taskId": 12,
  "teamId": 3,
  "botId": 4,
  "writeSet": ["src/login/**"],
  "readOnly": false,
  "expiresAt": "2026-12-07T15:10:00+08:00"
}
```

- 路径：`.ada/team/leases/<rpcSessionID>.json`；任务结束/失败/取消时删除；
- **`copy` / `worktree` 模式不写租约**：副本/分支隔离已经足够，避免“空写集”把成员的所有写入都拒掉；`policy/write-lease` 只在 `shared` 模式生效；
- 清理：启动时扫描过期租约（`expiresAt` + 任务不在运行）；
- P0：租约是**声明 + 事后检测**，不拦截写；
- P1：新增通用策略 `policy/write-lease`（fs 装饰器）：
  - 通过 `session.FromContext(ctx)` 取当前会话 ID，读租约；
  - 没有租约（非团队）→ 直接放行；
  - 有租约 → 写/编辑/删除路径必须在 `writeSet` 内，否则拒绝并返回“超出任务写集”；
- 允许 `/tmp`（映射到工作区的 `.ada_tmp`）；拒绝写 `.ada/team/**`、`.ada/mcp.json`、`.ada/plugins/**`；
  - 由 preset 启用；`ADA_RPC_LEASE_DIR` 由宿主注入，指向团队租约目录。
- shell 命令绕过 fs 装饰器：团队默认 `shell-guard.allowShell=false`；用户给成员开 shell 时，租约只对 fs 工具生效，shell 写入靠完成校验发现（文档必须写明，不假装拦住）。

> 为什么 P1 的强制仍是 Go：TS 只能调用 `ada:fs` 的读写，没有注册 fs 装饰器的 API；把检查塞进 `text-helper` 只能覆盖一个工具，覆盖不了 `task/skill/plugin` 等写入。`policy/write-lease` 是低层门禁，不是团队业务逻辑，符合“Go 只补底层”的边界。如果完全不想要 Go 策略，就保留 P0 的调度 + 检测，或只对 `text-helper` 做 TS 层检查（覆盖不完整，不推荐冒充强制）。

#### 4.7.5 记忆一致性

团队记忆是**宿主单写者**：

- 所有写（`team_memory_add`、UI 编辑）都在 UI 线程串行执行；不存在“读-改-写”竞争；
- 每次变更递增 `revision`，原子写 `memory.json`（临时文件 + rename），再原子重写 `MEMORY.md`；
- 写失败不更新内存状态（事务语义）；失败原因回给调用者；
- 读取方（agent 前置说明、UI）看到的是某次完整快照，不会读到半个 JSON；
- `team_memory_add` 支持可选 `key`：同 key 重复调用返回已有记录（重试幂等）；
- 加载时校验 JSON/版本；损坏则把原文件改名 `memory.json.corrupt-<timestamp>`，保留 `.bak`，以空库启动并在团队页显示错误，不静默清空；
- 宿主记住自己最后写入的哈希；任务完成或打开团队页时发现 `memory.json`/`MEMORY.md` 被外部改动（agent 绕过工具直接写文件），把外部版本另存为 `.external-<timestamp>`，用内存中的权威版本重写，并在团队页提示“检测到外部修改，已恢复”；
- 500 条上限与淘汰在同一个事务里完成；
- 跨进程：团队工作区锁（§4.7.7）保证只有一个宿主在写；拿不到锁时团队页只读，拒绝所有写操作。

**个人记忆**：

- 每个 bot 一个文件，正常情况下只有一个进程写（`shared` 模式一人一进程；`copy` 任务的副本由任务进程写）；
- `copy`/`worktree` 任务结束时读回副本里的 `.ada/memory.json`，按记录 id/updatedAt **合并**到权威文件，不整文件覆盖；这样用户同时在普通会话里写个人记忆也不会被任务读回覆盖；
- 任务开始物化时只读复制；任务期间普通会话写入的较新记录在合并时胜出；
- `copy` 任务读回后，如果该成员的常驻实例仍在运行，宿主重启它（或 P1 给 `memory-helper` 加“写前 mtime 重读”）以清掉进程内缓存，避免下一次写把刚合并的记录覆盖；
- 读取方看到完整 JSON（原子写）。

**不采用**“让多个 `memory-helper` 直接共写同一个 `.ada/memory.json`”：团队记忆走宿主 `team_memory_*`；个人记忆按 bot 分文件，避免两个进程共写同一 JSON。

#### 4.7.6 其它共享文件

| 文件 | 写者 | P0 处理 |
|---|---|---|
| `.ada/team/memory.json` / `MEMORY.md` | 仅宿主 | 单写者 + 原子写 + 团队锁 |
| `.ada/team/tasks/<id>/*` | 仅宿主 | 每任务独立目录；`result.md` 只写一次，重试写 `result-2.md` |
| `.ada/team/leases/*` | 仅宿主 | TTL + 清理 |
| `.ada/team/memory/<botID>.json` | 该 bot 的 `memory-helper` / 宿主读回 | 每 bot 独立；任务读回按 id/updatedAt 合并 |
| `.ada/tasks.json` | `task-helper` | 团队成员**禁用 `task-helper`**；任务进项目组任务板 |
| `.ada/schedules.json` | `schedule-helper` | 团队成员**禁用 `schedule-helper`**；P1 再做宿主级团队定时任务 |
| `.ada/mcp.json` | `chat-mcp` / 用户 | 仅宿主/UI 写；原子写；成员前置说明禁止直接改；完成校验发现越界 |
| `skills/`、`.ada/skills/` | `skill-helper`（读）/ `skill_scaffold`（写） | 读共享；写按“leader/用户维护”约定；同名目录先检查 |
| `<家目录>/bots/<botID>/skills/` | `skill_scaffold`（`scope=bot`）/ 技能面板 | 机器人私有：同一项目组里别的成员看不到；技能面板可以替他建 |
| `.ada/plugins/` | 用户 / `plugin-helper` | 保留路径，任务不可写；改完重启成员；不做并发装配 |
| `AGENTS.md`、`README.md` | 成员 / 用户 | 普通文件：靠写集与基线 |
| `state.json` | 宿主 | 单实例 + 原子写 + `.bak`（现有逻辑） |

#### 4.7.7 跨进程锁

团队功能假设**一个工作台只有一个宿主**：

1. 应用级单实例锁：Windows 命名互斥量 / Unix 锁文件；第二个实例启动时聚焦已有窗口并退出（这是团队功能的硬前提，产品分析里“单实例锁”也列为缺口）。
2. 团队工作区锁：`.ada/team/owner.lock`，内容 `{pid, host, startedAt, heartbeatAt}`：
   - 打开/创建团队时获取；每 30 秒心跳；
   - 拿不到且锁未过期 → 团队页只读，顶部提示“另一个 ada_chat 正在使用这个项目组”；禁止派单、写记忆、重启成员；
   - 过期判定：心跳超过 2 分钟，或 PID 不存在；接管时用“先写临时锁再 rename”避免两个进程同时拿到；
   - 宿主正常退出时删除；崩溃后等 TTL 自动接管。
3. 锁顺序：团队工作区锁 → App 状态；任务执行期间不持有文件锁，只持有租约文件（不是 OS 锁）。

#### 4.7.8 一致性等级（明确承诺边界）

| 场景 | P0 | P1 | P2 |
|---|---|---|---|
| 项目副本任务（默认） | 每任务一副本 + 文件级应用 + 冲突保留 | 文本三方合并 | 增量/写时复制优化 |
| shared + 已声明写集 | 严格调度不重叠 + 基线 + 完成校验 | fs 租约强制拦截 | 自动建议写集 |
| shared + 未声明写集 | 严格模式下串行；变化全量列出 | 租约强制（默认空写集=只读） | 自动建议写集 |
| git 仓库的大项目 | 项目副本（默认）/ shared | **worktree 隔离**（§4.7.10，尚未实现） | 自动合并 / 冲突 UI |
| 团队记忆 | 宿主单写者 + 原子写 + 团队锁 | revision/CAS 暴露给 UI | 向量检索 |
| 个人记忆 | 每 bot 独立文件 + 任务物化/读回 | 按 bot 的 CAS/合并 | 跨团队迁移 |
| `.ada/tasks.json` / `schedules.json` | 团队成员禁用对应工具 | 宿主级团队任务/定时 | 统一存储 |
| MCP / 插件 / 技能 | 宿主/用户维护 + 越界检测 | 租约拒绝写保留路径 | 变更审批 |
| 跨进程 | 单实例 + 工作区锁 | 锁租约化 | 远程协作（另立项） |

**不承诺**：

- 不对文件内容做线性一致性保证；`shared` 模式下只读任务可能看到另一个任务写到一半的文件（`copy`/`worktree` 是快照，不受影响）；
- 不自动解决语义冲突（同一函数两边各改一半）；只保证不静默丢、可定位、可恢复；
- shell 写入不在 P0 租约范围内（默认关闭 shell）；`copy` 模式里 shell 写入只会改变副本，应用时仍按文件规则处理。

#### 4.7.9 项目副本隔离模式（默认）

**目标**：不要求 git、不要求 leader 预先声明写集，也能让多个任务同时改文件而互不覆盖。做法是**每个任务一份项目副本**，任务结束后按基线把改动应用回团队工作区；冲突显式报出来。

**单位与进程**：

- **每个任务一份副本**，不是每个成员一份：成员副本会随着团队工作区前进而过期，任务开始时还得重置；按任务复制虽然更贵，但基线明确、可并行、可清理。
- 副本 cwd 与任务绑定，所以 `copy` 模式下**任务级进程**：任务开始启动成员进程（cwd=副本），任务结束停止。`InstanceKey` 增加 task 维度。成员自己的普通会话仍可以在团队工作区的常驻实例里跑；同一 bot 可能短暂有两个进程，任务结束只停任务实例。任务实例**不进 keeper**，崩溃不自动重启（任务标 failed）；它的状态只记在任务上，不覆盖机器人行的普通实例状态。
- 代价是每个任务冷启动一次进程 + 复制一次项目；适合中小项目。大仓库优先切 `worktree`（需要 git），或 `shared`（串行/写集）。

**目录与复制规则**：

```text
<teamWorkspace>/.ada/team/copies/task-<id>/   # 任务副本，任务结束清理
```

- 从 `<teamWorkspace>` 复制**当前状态**（包括未提交/未跟踪的用户文件），这样不要求干净树；复制时对源做一次 manifest（路径/大小/mtime/SHA-256）。
- 排除分层（优先级从高到低，创建/shared 基线/应用三处共用同一判定器）：硬排除任意深度的 `.git/`、`node_modules/`、`.venv/`、`__pycache__/`、`.ada_tmp/`（取反救不回）；`Team.CopyExclude` 自定义规则（≤64 条，项目组对话框多行编辑，无斜杠按名匹配、含斜杠锚定根、`**` 跨段、尾随 `/` 仅目录、`!` 取反）；`.gitignore` 层（默认开可关，仅 git 仓库且能用 `git ls-files` 拿到已跟踪集合时生效，已跟踪文件与 `.env`/`.env.*` 永不被这一层排除，git 不可用时整层失效；不读 `.git/info/exclude` 与全局 gitignore）；根层默认仅项目根的 `dist/`、`build/`、`bin/`、`target/`（子目录同名目录是源码，正常进副本）。`.ada/` 整体排除后单独注入 `.ada/skills/`、`.ada/plugins/`，不受任何规则影响；应用阶段永远不写 `.ada/**`。副本里落在排除路径上的变化归「忽略」：不应用、不计越界、不进改动清单、不阻止清理，结果报计数。
- 复制完主目录后，只把源项目自带的 `.ada/plugins/` 复制进副本；技能与记忆都在家目录，任务进程按绝对路径直接读，不进副本。
- 技能由宿主的家目录注入（`ADA_SKILL_BOT` / `ADA_SKILL_TEAM`）直接读到，副本里不需要再放一份；MCP 走 `ADA_RPC_MCP_FILE` 指向组家目录；个人记忆同样直读家目录（§4.3）。
- 上限：单任务复制 ≤ 20000 个文件 / 500 MiB；超过时拒绝并提示在项目组设置里添加副本排除规则或开启按 .gitignore 排除，不静默截断。
- 复制失败的半成品目录直接删除，任务 `failed`。

**执行流程**：

1. 预检：源目录可读、排除规则合法、副本大小在上限内。
2. 复制到 `.ada/team/copies/task-<id>/`；写 `.ada/team/tasks/<id>/meta.json`（源 manifest、复制时间、排除项）。
3. 物化个人记忆；启动任务级成员进程（cwd=副本），`session/new.cwd` 同。
4. 任务结束：
   - 先读回 `<copy>/.ada/memory.json` 到个人记忆权威文件（失败/取消也读回，避免丢失本轮的私人记忆）；
   - 对比副本与源 manifest，得到 `Changes`（新增/修改/删除）；
   - 若任务声明了 `writeSet`，写集外的改动记 `OutOfScope`，**默认不应用**，但副本保留供查看；
   - 保留路径永远不应用：`.ada/**`（其中 `<copy>/.ada/memory.json` 由个人记忆读回单独处理）、`.ada/mcp.json`、`.ada/plugins/**`；只记 `OutOfScope`。
   - 应用规则（逐路径）：
     | 源文件当前状态 | 副本改动 | 动作 |
     |---|---|---|
     | 与基线一致（任务期间没人改） | 改/删/新增 | 直接应用 |
     | 任务期间被改过 | 未改 | 保留源文件 |
     | 任务期间被改过 | 也改了 | **冲突**：不写源，保留副本 + 冲突路径 |
     | 任务期间被删 | 副本里也删了 | 一致，跳过 |
     | 任务期间被删 | 副本里改了 | **冲突**：不替用户决定要不要重建 |
     | 任意 | 副本或源读不出来 / 不是普通文件 | **冲突**：无法判断改动，源文件未动 |

   - 应用是幂等的：源与副本已经一致的文件直接跳过，`team_merge` 重试不会重复写；任务副本目录已经不在了、又没应用过，记冲突并说明原因。
   - 文本文件可选三方合并（`git merge-file` 存在时），否则文件级冲突；不自动写冲突标记到源文件；
   - 成功应用 → `MergeStatus=applied`，清理副本；有冲突 → `MergeStatus=conflict`，保留副本与基线，任务 `done` + `Conflicts`；
   - 失败/取消 → 保存副本与 diff，按设置保留或清理。
5. `team_merge(taskId)` 可重试应用（例如用户先处理了源文件冲突）；`team_apply` 与 worktree 的 merge 共用同一入口，按模式分派。
6. **逐文件裁决**（已实现）：冲突/写集外文件不必整批卡住。任务卡上「待裁决 N 个文件」页面内展开，每文件「取副本 / 取源 / 跳过」；leader 用 `team_resolve(taskId, decisions={路径: copy|source|skip})`（RPC `team.resolve`）。整批先校验（路径必须在当前冲突/写集外清单里、动作合法）再执行，任一不合法整批拒绝；取副本强制写回源（副本已删则删源，绕过写集），但 `.ada/**` 与硬排除路径永不回写，副本读不出时报错且绝不删源。裁决记入 `task.ResolvedFiles` 并追加到 `result.md`；重新应用尊重已裁决（取源不再复报，取副本幂等跳过，源在裁决后又被改则重新冲突待裁）。全部裁决完 → `applied` 并清理副本；仅剩写集外沿用现有语义（`applied` 但保留副本）。与自动应用同一把 `teamApplyMu` 串行。

**leader 的并行/串行**：

- 并行：一次模型步骤里发多个 `team_assign`，每个任务各自副本、各自进程；应用阶段按完成顺序串行（宿主 `applyMu`），后应用的遇到源文件变化就报冲突。
- 串行：leader 拿到一个结果再发下一个；仍是一任务一副本，但不会有应用阶段的交叉。
- leader 不需要预判写集；`writeSet` 只用于“应用范围/越界提示”。默认 `writeSet` 为空表示“允许应用所有改动”，不是只读（与 shared 的语义不同，见 §4.7.2 注）。

**共享资源**：

| 资源 | 位置 | 说明 |
|---|---|---|
| 源码 | 任务副本 | 包括未跟踪文件；任务结束按规则应用 |
| 团队记忆/任务/租约 | 主工作区 `.ada/team/` | 宿主访问，不进副本 |
| 个人记忆 | 家目录 `<botID>/data/memory.json`(任务里直读写) | §4.3 不再物化/读回 |
| 插件 | 主工作区 `.ada/plugins/`（绝对路径） | `ADA_RPC_PLUGIN_DIRS` |
| MCP | 主工作区 `.ada/mcp.json` | `ADA_RPC_MCP_FILE` |
| 技能 | 副本里的 `skills/`、`.ada/skills/` | 复制时带上 |
| 构建产物/依赖 | 排除项 | 副本里要重新安装；重构建任务不适合 copy 模式 |

**代价与限制**：

- 复制成本 ≈ 项目大小 × 任务数；大目录必须排除，否则磁盘/耗时不可接受。
- 文件级应用，不做行级合并（可选 `git merge-file`）；同一函数两边各改一半仍是冲突，交给 leader/用户。
- 任务级进程冷启动；频繁的小任务会变慢。
- `.git` 不复制：需要 git 操作/提交的任务用 `shared` 或 `worktree`。
- 副本包含未跟踪文件，可能把 `.env`/本地配置带进去；排除规则要覆盖敏感目录，且副本不提交到任何仓库。
- 应用阶段仍可能冲突（两个任务改同一文件），所以 leader 对同区域任务应串行；copy 不是“无冲突”，是“冲突不丢、可定位”。

**测试**：

- `TestCopyModeIsolation`：两个任务副本互不影响；应用后源工作区正确；
- `TestCopyApplyConflict`：任务期间源文件被改 → 冲突、源不被覆盖、副本保留；
- `TestCopyWriteSet`：写集外改动进 `OutOfScope` 且不应用；
- `TestCopyMemorySync`：个人记忆物化/读回；团队记忆不受影响；
- `TestCopyLimits`：文件数/字节超限拒绝并清理；
- `TestCopyExcludes`：`.git`/`node_modules` 等不复制，`skills/` 复制。

#### 4.7.10 git worktree 隔离模式（设计稿，尚未实现）

写集是“在同一份文件上排队”，worktree 是“各写各的，最后合并”，项目副本是“各写各的副本，按基线应用”。三者是**互斥的隔离模式**，默认 `copy`。`worktree` 目前只有常量和本节的设计：`team_create` 的枚举里不再提供，`CreateTeam` / `UpdateTeam` 拒绝它；存量数据里的 worktree 组在 `team_assign` 时明确报错，不会悄悄按 `shared` 跑。

**适用条件**：

| 条件 | 要求 |
|---|---|
| 版本控制 | 团队工作区是 git 仓库根（`git rev-parse --show-toplevel` 等于工作区） |
| 工作区状态 | 任务开始与合并时 `git status --porcelain` 为空；有未提交改动时拒绝 worktree 任务，不替用户提交 |
| git 版本 | 支持 `git worktree`（≥ 2.5）；冲突用 `git merge --abort` 收尾，不依赖 `merge-tree` |
| 仓库形态 | 不处理 submodule / LFS 的额外初始化；大仓库/重构建任务先在 UI 提示磁盘与冷缓存成本 |

**目录与分支**：

```text
<teamWorkspace>/.ada/team/worktrees/member-<botID>/   # 每个非 leader 成员一个，cwd 稳定
branch  ada/team/<teamSlug>/task-<id>                  # 每个任务一条
baseRef = git -C <teamWorkspace> rev-parse HEAD        # 任务开始时的 HEAD
baseBranch = git -C <teamWorkspace> branch --show-current
```

- **leader 不进 worktree**：它的 cwd 仍是团队工作区，负责协调、提交自己的改动、合并任务分支。leader 在主工作区的直接编辑必须先提交（团队要求干净树），否则任务分支的 base 不包含这些编辑。
- 成员进入 worktree 模式后，`EffectiveWorkspaceFor(bot, taskSession)` 返回它的 worktree；同一成员的多个任务串行，所以 cwd 不变，不需要每个任务冷启动一个进程。
- worktree 目录写进 `.git/info/exclude`（只影响本机，不改用户的 `.gitignore`）；同时把 `.ada/`、`.ada_tmp/`、`worktrees/` 也加入 exclude，避免宿主元数据/本地配置把“干净树”检查弄脏，也避免 `git add -A` 把 `.ada` 提交进去。
- 任务分支从 `baseRef` 拉出；任务完成后由宿主提交（agent 已自行提交则沿用）。
- `git status` 的干净检查与合并预检都**过滤** `.ada/team`、`.ada_tmp`、`worktrees/`，只看用户代码。

**执行流程**：

```mermaid
sequenceDiagram
  participant L as leader
  participant H as 宿主
  participant W as 成员 worktree
  participant M as 主工作区
  L->>H: team_assign(writeSet)
  H->>H: 预检 + 建/重置 worktree + 分支
  H->>W: 成员在 worktree 里执行
  W-->>H: 这一轮完成
  H->>W: git add -A + commit
  L->>H: team_merge(taskId)
  H->>M: git merge --no-ff
  alt 冲突
    H-->>L: mergeConflicts（已 abort）
  else 成功
    H-->>L: merged
  end
```

1. 预检：仓库根、干净树、git 可用；不满足就把任务退回 `shared` 或报错。
2. 准备成员 worktree：清理上一任务的残留（先保存失败任务的 `git diff` 和脏文件 WIP，再 `git reset --hard` + `git clean -fd`），检出 `baseRef`，切出新分支。
3. 成员进程 cwd = 成员 worktree；`session/new.cwd` 同。
4. 任务结束（先校验 worktree 仍在任务分支；agent 若自行切换/回滚，保存现场并报错，不盲目提交）：
   - 有改动 → 宿主 `git add -A && git commit -m "team(<team>): task #<id> <title>"`（缺 user.name/email 时用 `ada_chat <ada@localhost>` 的 `-c` 参数，不改全局配置）；
   - 记录 `branch`、`baseRef`、`commit`、`git diff --stat base..branch` 到 `changes.json`；
   - 无改动 → `no-changes`，切回 `baseRef` 后删分支；
   - 失败/取消 → 先保存 `git diff base..worktree` 与未提交改动到任务目录，再复位；分支默认保留但不合并，供事后查看。
5. 合并（默认**不自动**，由 leader 或用户触发）：
   - 预检：主工作区干净、当前分支仍是任务记录的 `baseBranch`（用户中途切分支就拒绝合并，避免合错地方）；
   - `git merge --no-ff <branch> -m "team: merge task #<id>"`；
   - 冲突 → `git merge --abort`，记录冲突路径，任务标 `merge-conflict`，不留下半合并状态；
   - 成功 → 任务标 `merged`，主工作区更新；成员 worktree 在下个任务开始时重置到新 HEAD。
6. 清理：合并后的任务分支可保留审计；“清理已合并分支”由 UI/维护动作执行；删除团队时 `git worktree remove --force` + `git worktree prune`。

**git 操作串行**：`worktree add/remove`、`reset`、`commit`、`merge` 都会碰 `.git/index` 与工作树，宿主用**进程级互斥 + `.ada/team/git.lock`** 串行化；多个 `team_merge` 并发时在宿主排队，不让 git 自己撞锁。成员进程里的 `git` 命令不受这个锁约束，因此 worktree 模式下不建议成员自行执行会改写主工作区的 git 命令（合并只由宿主做）。

**worktree 模式下的共享资源**：

| 资源 | 位置 | 说明 |
|---|---|---|
| 源码 | 成员 worktree（分支快照） | 任务期间彼此不可见，合并后进入主工作区 |
| 团队记忆 / 任务 / 租约 | 主工作区 `.ada/team/` | 宿主访问，不进 worktree |
| 个人记忆 | 家目录 `<botID>/data/memory.json`(任务里直读写) | §4.3 不再物化/读回 |
| 插件 | 主工作区 `.ada/plugins/`（绝对路径） | `ADA_RPC_PLUGIN_DIRS` 指主工作区，不受 worktree 影响 |
| MCP | 主工作区 `.ada/mcp.json` | 新增 `ADA_RPC_MCP_FILE` 指向它；worktree 里不复制 token 文件 |
| 技能 / AGENTS.md / README.md | worktree 的 git 快照 | **必须已提交**；未跟踪的团队技能在 worktree 里不可见 |
| 构建产物 / node_modules / `.env` | 不在 worktree | 依赖要重新安装；需要本地未跟踪配置的任务不适合 worktree 模式 |

**代价与限制**：

- 共享从“实时同一份文件”变成“分支 + 合并”；成员看不到别人的改动，leader 必须按顺序合并。
- 合并冲突是**语义冲突**，git 只能标出文本冲突；宿主不自动解决。
- 磁盘占用 ≈ 成员数 × 仓库大小；大仓库/大文件仓库要谨慎。
- 未跟踪文件（`.env`、本地配置、构建缓存）不随 worktree 走，可能需要额外准备。
- Windows 长路径、符号链接、submodule、LFS 都可能出问题；P1 只保证普通仓库。
- 主工作区必须干净；用户/leader 在主工作区直接编辑会造成合并冲突——worktree 模式下应把编辑也变成任务。
- 成员进程仍是一人一进程；切换模式要重启成员。

**交互**：

- 团队设置 `isolation: shared | worktree`，是**团队级**开关（成员进程的 cwd 在启动时确定，不能按任务切换）；切换时**立即创建/移除成员 worktree**，再重启成员——否则用户直接点开成员会因为 cwd 不存在而启动失败。
- 任务开始只做“重置到 baseRef + 切任务分支”；**不静默丢弃 worktree 里的未提交改动**（用户可能直接和成员聊过）：有脏文件时先保存为 `ada/team/<slug>/wip-<bot>-<ts>` 提交或补丁并提示，再继续。
- 任务卡显示分支名、`base..commit`、合并状态（`待合并 / 已合并 / 合并冲突`）；“合并”按钮走 `team/merge`。
- `team_merge` 工具让 leader 主动合并；参数 `taskId`、`deleteBranch`（默认 false）；冲突时返回路径列表，建议“重新指派或让用户手动解决”。
- 任务结果里给出 `git diff --stat` 摘要与分支名；完整 diff 在 `changes.json` / `diff.patch`。

**测试**：

- `TestWorktreePreflight`：非 git、脏树、工作区不是仓库根 → 拒绝并给出原因；
- `TestWorktreeTaskFlow`：建 worktree/分支 → 提交 → diff 记录 → 合并 → 主工作区更新；
- `TestWorktreeMergeConflict`：两个任务改同一行 → 第二个合并冲突 → 主工作区无半合并状态；
- `TestWorktreeCleanup`：任务失败/取消/删除团队后的 worktree 与分支清理；
- `TestWorktreeModeSwitch`：shared ↔ worktree 切换时成员进程重启、cwd 变化；
- Windows 路径长度与空格路径用例。

> 建议：P0 做 **copy（每任务副本 + 应用/冲突）**，shared 作为小项目/串行备选；worktree 作为 P1 可选、默认关闭。不要在 P0 同时开三套隔离的完整实现，否则测试矩阵翻倍；先把 copy 的“复制-应用-冲突”闭环跑通。

---

## 5. 架构与归属

```mermaid
flowchart TB
  subgraph ada_chat
    UI[internal/ui<br/>团队页/任务板/对话框]
    APP[internal/app<br/>Team/Task/Memory/编排]
    SUP[internal/bot<br/>进程/cwd/env/RPC 反向方法]
    RPC[internal/rpc<br/>extension: bot, team]
  end
  subgraph ada_go
    TH[plugins/tool/team-helper<br/>TS 工具 + ada:host.invoke]
    CLI[platform/host/cli<br/>ADA_RPC_PLUGIN_DIRS / DISABLE]
    AG[agent-loop / tools / fs / mcp / skills]
  end
  UI --> APP
  APP --> SUP
  SUP --> RPC
  SUP -->|spawn| CLI
  CLI --> AG
  TH -->|RPC team/*| RPC
  AG --> TH
```

| 层 | 改动 | 说明 |
|---|---|---|
| `ada_chat/internal/app` | `team.go`、`team_task.go`、`team_memory.go`、`team_conflict.go`、`team_copy.go`、`team_worktree.go`（P1）、`team_lock.go`、`team_prompt.go`、测试 | 唯一状态源；UI 线程串行；副本/写集/校验 |
| `ada_chat/internal/bot` | `supervisor_team.go`（宿主方法处理器）、`supervisor.go`（cwd/env/团队维度） | 把 `team.*` 扩展调用映射到 App |
| `ada_chat/internal/ui` | `team.go`、`team_dialog.go`、`team_board.go`；改 `sidebar.go`、`view.go`、`chat.go`、`composer.go` | 原生 Go UI，不进 ada_t 插件 |
| `ada_chat/internal/bot`（RPC 客户端） | `hello` 的 extensions 增加 `"team"` | 客户端声明 |
| `ada_go` | 新插件 `plugins/tool/team-helper`（**TS**）；`platform/bridge` 增加 `ada:host.invoke`；`platform/host/cli` 四个环境变量；catalog/打包清单 | 工具逻辑在 TS；Go 只补宿主反向能力调用与宿主覆盖 |
| `ada_go/platform/bridge` | `ada:host.invoke`（含阻塞期心跳） | 底层能力，不含团队业务 |
| `ada_go/docs` | 新增 `tool-team-helper.md`；`host-cli.md` 补四个变量；`seam-host.md`/`plugin-authoring.md` 补 `ada:host.invoke` | 契约文档 |
| `ada_chat/docs` | 本文；README 增加“项目组”一节（实现后） | |

**为什么编排放在 ada_chat 而不是 ada_go 的 `core/team`：**

- 任务边界是**桌面宿主里的机器人进程与会话**，不是单个 agent 进程内的 subagent；跨进程路由只能由宿主做。
- `ada_go` 已有的 `bot-helper` 就是同一模式（RPC 反向方法 + 薄工具），复用它比引入第二套 agent registry 小得多。
- 如果未来 ada_go 要做进程内 team，可以再抽 `seam/team` + `core/team`；本设计不挡路。

---

## 6. 数据模型

### 6.1 Team / Task

```go
// Team 是一个项目组：共享工作区 + 一个 leader + 若干成员机器人。
// 可以先建空组（LeaderID=0、Members 为空），之后在组里创建组员；
// 第一个加入的成员自动成为 leader，此后 leader 一定是成员。
type Team struct {
	ID          int         `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Workspace   string      `json:"workspace"`
	LeaderID    int         `json:"leaderId"`
	Members     []TeamMember `json:"members,omitempty"`
	// SessionID 是 leader 的主会话；被删后下次打开团队页时重建。
	SessionID int       `json:"sessionId,omitempty"`
	Icon      string    `json:"icon,omitempty"`
	Color     string    `json:"color,omitempty"`
	SharePlugins bool   `json:"sharePlugins,omitempty"` // 创建时默认 true；false 才关闭共享插件
	// Isolation 是隔离模式：copy（默认，项目副本）| shared（任务直接在成员进程里跑）。
	// worktree 尚未实现：建组、改组会被拒绝。
	Isolation string    `json:"isolation,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type TeamMember struct {
	BotID    int       `json:"botId"`
	Role     string    `json:"role"` // leader | member
	JoinedAt time.Time `json:"joinedAt"`
}

// TeamTask 是一次指派。会话与轮次都记下来，方便把完成回调对回任务。
type TeamTask struct {
	ID        int       `json:"id"`
	TeamID    int       `json:"teamId"`
	BotID     int       `json:"botId"`
	SessionID int       `json:"sessionId"`
	Turn      int       `json:"turn,omitempty"`
	Title     string    `json:"title"`
	Brief     string    `json:"brief,omitempty"`
	Key       string    `json:"key,omitempty"` // 幂等键：leader 重试不会重复派单
	Status    string    `json:"status"`        // queued|running|done|failed|canceled|timeout
	Result    string    `json:"result,omitempty"`
	Error     string    `json:"error,omitempty"`
	Late      bool      `json:"late,omitempty"` // 超时后完成
	// 并发控制：WriteSet 为空且 Managed=false 表示“未声明写集”；
	// ReadOnly=true 表示只读任务；copy 模式下未声明写集=应用全部改动。
	WriteSet  []string `json:"writeSet,omitempty"`
	Managed   bool     `json:"managed,omitempty"`
	ReadOnly  bool     `json:"readOnly,omitempty"`
	// worktree 模式：分支、基线、提交与合并状态（shared 模式为空）。
	Isolation  string `json:"isolation,omitempty"`
	Branch     string `json:"branch,omitempty"`
	BaseRef    string `json:"baseRef,omitempty"`
	BaseBranch string `json:"baseBranch,omitempty"`
	Commit     string `json:"commit,omitempty"`
	Worktree   string `json:"worktree,omitempty"`
	CopyPath   string `json:"copyPath,omitempty"` // copy 模式的任务副本
	MergeStatus string `json:"mergeStatus,omitempty"` // none|pending|applied|merged|conflict|no-changes
	MergeConflicts []string `json:"mergeConflicts,omitempty"`
	Conflicts []string `json:"conflicts,omitempty"`  // 并行任务写集交集（loose 模式）
	OutOfScope []string `json:"outOfScope,omitempty"` // 实际改动但不在写集里的路径
	ForeignChanges []string `json:"foreignChanges,omitempty"` // 能归因到任务之外的改动（git）
	CreatedAt time.Time `json:"createdAt"`
	StartedAt time.Time `json:"startedAt,omitempty"`
	EndedAt   time.Time `json:"endedAt,omitempty"`
	Elapsed   time.Duration `json:"elapsed,omitempty"`
}
```

`Session` 增加：

```go
// TeamID 非零时属于某个项目组；TaskID 非零时是托管任务会话。
TeamID int `json:"teamId,omitempty"`
TaskID int `json:"taskId,omitempty"`
```

### 6.2 落盘

`savedState` 增加：

```go
Teams []*Team     `json:"teams,omitempty"`
Tasks []*TeamTask `json:"tasks,omitempty"`
```

- **不升 `stateSchema`**：只加字段，旧 `state.json` 反序列化后 Teams/Tasks 为空，行为不变；升版本会按现有约定把旧状态当“没有状态”，反而丢数据。
- 任务保留：每个团队最多 200 条（按结束时间淘汰最旧）；完整 brief/result 始终在 `.ada/team/tasks/<id>/`，状态里淘汰不影响追溯。
- 删除团队时 Tasks 保留为 `TeamID` 指向已删团队的孤儿记录？**不保留**：删除时一并删掉，避免状态膨胀；需要追溯就读工作区里的文件。

### 6.3 约束常量

| 常量 | 值 | 说明 |
|---|---|---|
| `MaxTeams` | 8 | 本机项目组上限 |
| `MaxTeamMembers` | 8 | 含 leader；空组为 0，创建组员时按这个上限校验 |
| `MaxTaskBrief` | 8000 字符 | 与 `MaxBotMessageRunes` 一致 |
| `MaxTaskTitle` | 80 字符 | |
| `MaxTasksPerTeam` | 200 | 状态里保留的任务数 |
| `MaxQueuedPerBot` | 4 | 单个成员排队任务上限 |
| `MaxConcurrentTasks` | 8 | 全工作台同时运行的任务 |
| `TaskWaitDefault` | 600s | `team_assign` 传 `wait:true` 时的等待上限（默认立即返回，不占用） |
| `TaskWaitMax` | 1500s | 等待上限（25 min），低于一轮的 30 min 上限 |
| `MaxMemoryRecords` | 500 | 每个团队 |
| `MaxMemoryRunes` | 2000 | 每条 |
| `MaxWritePatterns` | 32 | 单个任务的写集模式数 |
| `MaxSnapshotFiles` | 200 | 基线快照文件数 |
| `MaxSnapshotBytes` | 20 MiB | 基线快照总量 |
| `MaxScanFiles` | 20000 | 非 git 工作区变更扫描上限 |
| `MaxCopyFiles` | 20000 | 单任务项目副本文件数上限 |
| `MaxCopyBytes` | 500 MiB | 单任务项目副本总字节上限 |
| `MaxCopyExcludes` | 64 | 自定义排除项上限 |
| `MaxDiffBytes` | 1 MiB | `diff.patch` 上限 |
| `TaskLeaseTTL` | 30 min | 租约过期（与等待上限一致） |
| `TeamLockTTL` | 2 min | 工作区锁心跳过期 |

---

## 7. 宿主扩展协议（自研 RPC）

在 RPC `hello` 的 `extensions` 里声明 `"team"`（RPC 的
`clientCapabilities._meta.ada_chat.extensions` 已随 ADR 0026 删除）：

```json
{ "clientName": "ada_chat", "extensions": ["bot", "team"] }
```

反向方法（agent → host），全部要求 `sessionId`，由会话绑定确定“我是谁”：

> 权限按**机器人**归属判断（`TeamOfBot`），不依赖 `Session.TeamID`；`TeamID`/`TaskID` 只用于 UI 过滤与任务会话的只读保护。leader 的旧会话同样可以调用 `team_assign`。

| 方法 | 允许调用者 | 参数 | 返回 |
|---|---|---|---|
| `team/create` | 任一机器人（不能替别人建组，一个机器人只能在一个组） | `{sessionId,name,workspace?,description?,isolation?,createWorkspace?}` | `{team, self, members, counts}`（与 `team/info` 同形） |
| `team/info` | 任一成员 | `{sessionId}` | `{team, self, members, counts}` |
| `team/assign` | **仅 leader** | `{sessionId,to,title,brief,wait?,timeoutSeconds?,key?,writeSet?,readOnly?,itemId?,reuseSessionId?,branchFromSessionId?}` | `{task, member}`；`task` 带 `status/conflicts/outOfScope/copyPath/mergeStatus` |
| `team/tasks` | 任一成员 | `{sessionId,status?,bot?,limit?}` | `{tasks}` |
| `team/result` | 任一成员（成员只能看自己的） | `{sessionId,taskId,offset?,maxChars?}` | `{taskId,status,text,nextOffset,done}` |
| `team/cancel` | leader 或任务执行者 | `{sessionId,taskId}` | `{task}` |
| `team/merge` | leader | `{sessionId,taskId,deleteBranch?}` | `{task, merged}`；冲突返回 `mergeConflicts` |
| `team/wait` | leader | `{sessionId,taskIds?,timeoutSeconds?}` | `{tasks}` |
| `team/memory/add` | 任一成员 | `{sessionId,text,tags?,pinned?}` | `{record}` |
| `team/memory/search` | 任一成员 | `{sessionId,query,limit?}` | `{records}` |
| `team/memory/list` | 任一成员 | `{sessionId,limit?}` | `{records}` |
| `team/memory/forget` | 作者或 leader | `{sessionId,id}` | `{removed}` |

错误（沿用 `bot/*` 的风格，中文、可直接给模型看）：

- `你不在项目组里` / `你不是这个项目组的 leader`
- `任务不属于你` / `任务不存在` / `任务已完成`
- `共享记忆已满（500 条），请先删除旧记录`
- `等待超时，任务仍在执行；用 team_tasks 查看`

权限矩阵：

| 操作 | leader | 成员 | 用户（UI） |
|---|---|---|---|
| 指派 | ✅ | ❌ | ✅（手动建任务，P1） |
| 查看任务板 | ✅ 全队 | ✅ 仅自己 | ✅ |
| 读结果 | ✅ 全队 | ✅ 仅自己 | ✅ |
| 取消 | ✅ 全队 | ✅ 仅自己 | ✅ |
| 应用/合并任务结果（copy/worktree） | ✅ | ❌ | ✅ |
| 记忆写 | ✅ | ✅ | ✅（团队设置） |
| 记忆删 | ✅ 任意 | ✅ 自己的 | ✅ |
| 改成员/leader | ❌ | ❌ | ✅ |

`team/assign` 的幂等：`key` 在团队内唯一；同 key 的已完成任务直接返回原结果，运行中的返回现有任务，不重复派单。

---

## 8. agent 工具（`team-helper`，TS）

新增 **TS** 工具插件 `ada_go/plugins/tool/team-helper`，与 `ask-helper`/`subagent-helper` 同构：

- `kind: "ts"`，`inject: tools + rpc`，入口 `plugin.ts`；
- 调用链：`plugin.ts` → `ada:host.invoke("team/assign", {...})` → 宿主反向方法；`sessionId` 由桥从当前工具调用自动补，脚本不能伪造归属；
- 只在 client 声明 `team` 扩展时可用；没有连接/没有扩展/不在项目组时**明确拒绝**，不回退到文件旁路；
- 工具名与 RPC 方法一一对应，参数基本透传；结果文案/截断/`details` 都在 TS 里做；
- **Go 只加底层能力**：`platform/bridge` 的 `ada:host.invoke`（通用扩展调用）与 P1 的 `policy/write-lease`（TS 不能注册 fs 装饰器）；工具逻辑不写 Go。

> `bot-helper` 已经迁到 TS，和 `team-helper` 使用同一个 `ada:host.invoke` 桥；工具逻辑不再写 Go。

| 工具 | 用途 | 关键参数 |
|---|---|---|
| `team_create` | 由发起会话的机器人创建项目组并自任 leader | `name`、`workspace`（绝对路径，省略=沿用自己的工作区）、`description`、`isolation`、`createWorkspace`（目录不存在时自动创建） |
| `team_info` | 我是谁、成员有谁、共享工作区、任务统计 | 无 |
| `team_assign` | 指派任务；默认立即返回，完成后结果回到 leader 会话；同一机器人可用不同会话并行多个任务 | `to`（必填，成员**数字 botId**，不接受名字）、`itemId`、`title`、`brief`、`wait`（默认 false）、`timeoutSeconds`、`key`、`writeSet`（可选）、`readOnly`、`reuseSessionId`（可选，接续成员已有会话）、`branchFromSessionId`（可选，从已有会话分支保留上下文，与 reuseSessionId 互斥） |
| `team_merge` | 应用/合并任务结果（copy 应用副本改动；worktree 合并分支） | `taskId`、`deleteBranch`（worktree 用，默认 false） |
| `team_tasks` | 任务列表 | `status`、`bot`、`limit` |
| `team_result` | 读任务结果（可分页） | `taskId`、`offset`、`maxChars` |
| `team_wait` | 等一批任务 | `taskIds`（空=全部进行中）、`timeoutSeconds` |
| `team_cancel` | 取消任务 | `taskId` |
| `team_stop_session` | leader 停止成员正在生成的会话当前回合（关联 running 任务同时 canceled） | `botId`、可选 `targetSessionId`、`reason` |
| `team_memory_add` | 写团队记忆 | `text`、`tags`、`pinned` |
| `team_memory_search` | 搜团队记忆 | `query`、`limit` |
| `team_memory_list` | 列团队记忆 | `limit` |
| `team_memory_forget` | 删团队记忆 | `id` |

`team_assign` / `team_wait` 的工具定义必须显式给 `timeoutMs: 25 * 60 * 1000`（注册表默认只有 30 秒），并在等待期间发进度心跳（§9.3）；其余工具用默认超时。

源码预算：TS 单插件 ≤ 800 行；工具数量偏多，实现时按预算量一次，超过就把 `team_memory_*` 拆成独立的 **TS** `team-memory-helper`（同扩展、同文档），不要靠压缩注释过关。新增 `docs/tool-team-helper.md` 与契约测试。

`team_assign` 返回给模型的正文（同时放进 `details` 供 UI 渲染）：

```text
已指派给 小B（任务 #12）· 完成 · 用时 2 分 36 秒
结果：
<成员最终回答，≤ 6000 字符；超出提示用 team_result 读取>
改动文件：src/login.tsx, src/api/auth.ts（成员自报，宿主原样转交）
冲突：无
越界写入：无
结果文件：.ada/team/tasks/12/result.md
```

有冲突时：

```text
已指派给 小B（任务 #12）· 完成，但发现并发冲突
冲突路径：src/login.tsx（与任务 #9 的写集重叠）
越界路径：README.md（不在写集内）
基线已保存：.ada/team/tasks/12/base/
请决定保留哪一版，或重新指派并缩小写集。
```

工具描述要直接告诉模型“何时用”：

> 把一件可独立完成的工作交给项目组成员。默认 `wait:false`：立即返回任务 id，本轮可以先结束，完成时宿主会把结果送回你的会话。一次步骤里可以同时发多个指派（工具并行执行），拿到一个结果再发下一个就是串行。传 `wait:true` 会等到成员完成再返回。`writeSet` 在 `shared` 模式用于并行调度，在 `copy` 模式只用于限定应用范围；不确定就不传。

在非项目组会话里调用，返回：

> 当前机器人在一个项目组里，需要由用户在侧栏创建项目组并把它加入。

### 8.1 四个宿主环境变量（ada_go `platform/host/cli`）

| 变量 | 作用 |
|---|---|
| `ADA_RPC_PLUGIN_DIRS` | 按平台路径分隔符（Windows `;`、Unix `:`）分隔的额外插件目录，`ada rpc` 在 preset 之后追加装配 |
| `ADA_RPC_DISABLE_PLUGINS` | 逗号分隔的插件 id，装配前标记 disabled |
| `ADA_RPC_MCP_FILE` | 覆盖 `mcp-client` 的配置文件路径；`copy`/`worktree` 指向团队主工作区的 `.ada/mcp.json`，不要把 token 文件复制进每个副本 |
| 记忆 | 宿主统一记忆服务（`host.memory.*`）；不再按进程注入文件路径 |

实现位置：`cmdRPC` 里 `loadTarget` 之后、`permissionOverride` 之前；只影响 RPC 进程，不影响 `ada agent`/CLI。目录缺失忽略；目录里清单非法时报错退出（不能静默半装配）。`ADA_RPC_MCP_FILE` 在 `bindWorkspaceToCwd` 之后覆盖 `mcp-client.file`；记忆不再注入文件路径。

### 8.2 `ada:host.invoke`：TS 调用宿主扩展的底层桥

`bot-helper` 原先之所以是 Go，是因为脚本侧只能调用 `ada:host` 的标准反向能力（read/write），不能调用宿主自定义的 `bot/*`。现在补上 `ada:host.invoke`，`bot-helper` 与 `team-helper` 都留在 TS：

```ts
import { invoke } from "ada:host"

// 自动补 sessionId；返回值是宿主 RPC 结果的 JSON
const task = invoke("team/assign",
  { to: "小B", title: "修复登录页", writeSet: ["src/login/**"] },
  { progress: "等待 小B 完成…" })
```

Go 侧：

- `platform/bridge/rpc_module.go` 增加 `hostRPCInvoke(ctx, reg, toolsReg, call, method, paramsJSON, progressText)`；
- 取 `rpc.Registry` 的 client，类型断言 `rpc.HostInvoker`（没有连接/不支持扩展时返回明确错误）；
- 命名空间必须已由 client 在 `hello` 的 `extensions` 里声明（`HostInvoker.Invoke` 已强制），参数里禁止自带 `sessionId`（由适配器填当前会话）；
- `plugin.go` 编译 `ada:host` 时增加 `invoke` 导出，返回 `JSON.parse(...)`；仅当插件 `inject` 了 `rpc` 才可用；
- 错误映射：未声明扩展 → `denied`，其余 → `error`，TS 工具结果统一格式化。

**心跳为什么在 Go，不在 TS**：`invoke` 和 `ada:fs` 一样是同步宿主调用；它阻塞期间 JS 事件循环不跑，`setInterval` 不会触发。所以桥在等待 `Invoke` 返回期间自己起一个 20 秒 ticker，用当前 `tools.CallInfo` 调 `tools.Registry.ReportProgress`：

- 有自定义 `progress` 文案就用它，否则用 `等待宿主扩展 <method>…`；
- 走 `tools/progress` → `control.UpdateToolProgress` → RPC `tool/progress` 通知；宿主 `rpcNotification` 会 `r.touch()`，重置 2 分钟空闲计时；
- `Invoke` 返回/失败时停止 ticker；不在工具调用里（没有 CallInfo）时跳过心跳；
- 只影响观察层，不能改变工具结果或绕过审批。

**边界**：

- `invoke` 是通用扩展调用；`bot-helper` 已用它迁到 TS。
- 它能调用 `bot/*`、`team/*` 等已声明命名空间的方法，权限仍由宿主按方法校验（发送方由会话绑定确定），脚本不能伪造身份。
- 不暴露标准 RPC 的 `session/*`、`fs/*`（那些有强类型能力位与参数校验）；桥只走 `HostInvoker` 的扩展路径。
- 长任务仍受工具定义 `timeoutMs` 与轮次 30 分钟上限约束；心跳只解决“空闲误杀”，不延长硬上限。

测试：`TestRPCInvoke`（绑定会话、禁止参数带 sessionId、结果 JSON）、`TestRPCInvokeUnknownNamespace`（未声明 → 拒绝）、`TestRPCInvokeNoClient`（无连接 → 明确错误）、`TestRPCInvokeHeartbeat`（阻塞期间发 `tools/progress`，返回后停止）。

---

## 9. 任务生命周期

### 9.1 状态机

```mermaid
stateDiagram-v2
  [*] --> queued: team_assign
  queued --> running: 成员进程就绪，发出任务
  running --> done: 成员这一轮正常结束
  running --> failed: 进程失败/连接中断
  running --> canceled: 用户或 leader 取消
  running --> timeout: 等待超时（成员可能仍在跑）
  timeout --> done: 迟到完成（late=true）
  timeout --> failed: 迟到失败
  done --> [*]
  failed --> [*]
  canceled --> [*]
```

### 9.2 派发

1. `team/assign` 在 supervisor 的 RPC 处理协程里收到（与 `bot/*` 一样并发 dispatch）。
2. 通过 `App.OnUI` 校验：leader 身份、目标成员、标题/正文长度、幂等键、并发数、写集合法性（相对路径/保留路径/模式数）；`copy` 做复制上限/排除项预检。`worktree` 尚未实现：派单直接报错，下面带 worktree 的步骤是设计稿。执行者正等着换进程（项目组刚变更）时任务先排队，换完再派。
3. 创建任务（状态 `queued`，默认 `SessionID=0`，先不建会话，避免排队时出现一堆空会话）；
   若 `reuseSessionId` 选中了目标成员的已有会话，先校验归属/归档/生成中/被任务占用，
   再把 id 记到 `TeamTask.ReuseSessionID` 并预约；若 `branchFromSessionId` 选中了来源会话，
   则校验归属/归档/正在生成之后，深拷贝它的消息到一条新的分支会话（新 id、`BranchFromSessionID`
   记来源、`RPCSessionID` 清空），再把分支 id 记到 `ReuseSessionID`，并保留来源 id 到
   `TeamTask.BranchFromSessionID`。`reuseSessionId` 与 `branchFromSessionId` 两个参数互斥。
   写 `.ada/team/tasks/<id>/brief.md`。
4. 调度：
   - 同一机器人可用不同会话并行多个任务；会话被排队/运行中的任务占用才不能复用同一会话；
   - **shared** 模式按 §4.7.2：`strict` 下与运行中任务写集冲突 → 排队（原因 `write-scope-conflict`）；未声明写集且 strict 且有别的任务在跑 → 排队；
   - **copy / worktree** 模式不比较写集（副本/分支隔离），各任务副本/会话互不阻塞；不再有成员级串行；
   - 拿到槽位后：
     1. 默认建新任务会话；若任务带 `ReuseSessionID`，改用那条已有会话（不再新建）：

        ```go
        s := &Session{
            ID: a.id(), BotID: toID, TeamID: team.ID, TaskID: task.ID,
            Title: "任务 · " + title, Preview: "来自 " + leader.Name,
        }
        ```

     2. 按模式准备任务工作区：
        - **shared**：展开写集、复制基线、记录 git 基线（§4.7.3）；
        - **copy**：从项目源复制任务副本到组家目录、记录源 manifest（§4.7.9），`CopyPath` 写进任务；
        - **worktree**：预检并准备成员 worktree（重置到 `baseRef`、切任务分支），记录 `Branch/BaseRef/Worktree`，不复制基线；
     3. 启动**任务对应的进程实例**（copy 是任务级实例；shared/worktree 是成员实例；失败则 `failed`）；
     4. 用保留标题的发送变体写任务消息（普通 `sendText` 会把空会话标题改成正文）。新会话标题写
        `任务 · <title>`；复用旧会话保留原标题和已有消息。成功发出后把该会话 `Session.TaskID`
        指向新任务，拿到 RPC 会话 ID 后**在 shared 模式**写租约（§4.7.4），`task.Turn = lastTurnID(s)`；状态 `running`。
5. `wait:true` 时在 `task.wait` channel 上等待（带超时）；`wait:false` 时登记一条 `BotWait`（发起会话=leader 会话，目标会话=任务会话），直接返回。
6. 完成回调：`BotTurnDone` / `BotTurnFailed` 里按 `(botID, sessionID, turn)` 找任务：
   - **shared**：跑完成校验（§4.7.3），写 `result.md` / `changes.json`；更新 `Conflicts`/`OutOfScope`；
   - **copy**：读回个人记忆、按基线应用副本改动（§4.7.9），写 `Changes`/`Conflicts`；`MergeStatus=applied|conflict`；
   - **worktree**：有改动则 `git add -A && git commit`，记录 `Commit` 与 `git diff --stat base..branch`，`MergeStatus=pending`；无改动则 `no-changes`；
   - 停止任务级进程（copy）、删除租约、更新状态与耗时、`close(wait)`、触发该成员与全局队列。

### 9.3 等待、心跳与空闲超时

`sendRPC` 有「无进展」看门狗（默认 10 分钟，可在常规设置里改）：leader 阻塞在 `team_assign` 时没有任何 RPC 通知，超时后会被当成“长时间没有新进展”取消。

处理（复用已有的工具进度通知，不改 supervisor 的空闲判定）：

- `team-helper`（TS）给 `team_assign` / `team_wait` 的工具定义设 `timeoutMs: 25 * 60 * 1000`（默认工具超时只有 30 秒，必须放宽）；
- 调用 `ada:host.invoke("team/assign", …, { progress: "等待 小B 完成…" })`；桥在阻塞期间每 20 秒自动发一次 `tools/progress`（§8.2），TS 不需要自己起定时器；
- 它走 `tools/progress` → `control.UpdateToolProgress` → RPC `tool/progress` 通知；宿主的 `rpcNotification` 会 `r.touch()`，2 分钟空闲计时被重置；
- 心跳 goroutine 在 handler 返回或 ctx 结束时退出；进度文本同时让 leader 的工具卡显示“正在等待谁”；
- 等待上限 25 分钟（小于 30 分钟的轮次上限）；超时返回 `running`，成员继续执行，结果用 `team_tasks` / `team_result` 查看；
- 用户停止 leader 这一轮时，handler 额外检查该会话轮次的停止标记并结束等待；成员任务继续跑；任务不会因为 leader 停止而被标成 `canceled`（只有显式取消才改状态）。

> 团队工具只对声明了 `team` 扩展的 ada_chat 开放；心跳被忽略的第三方宿主不在支持范围，不需要额外的兼容分支。

### 9.4 并发与队列

- 同一机器人可以同时跑多个任务，前提是**不同会话**（默认每个任务新开会话，或从已有会话分支新会话）；同一会话仍只有一轮。只有写集冲突或等换进程等原因才 `queued`。`copy` 模式下各任务有任务级进程，不影响成员自己的普通会话。
- 全工作台同时运行任务 ≤ 8；超出时 `team_assign` 直接报“项目组任务已满”。
- 同一成员排队 ≤ 4；超出报错。不同会话的并发任务不占排队名额。
- `shared` 写集策略下，同/跨成员都满足“写集不相交”；冲突任务排队等前一个完成（§4.7.2）。
- **copy 模式**：同/跨成员都可并行，各自任务副本与会话；应用阶段由宿主串行，后应用的任务若碰到源文件变化就报冲突。
- **worktree 模式**：各自分支；合并阶段串行。
- 队列出队不是简单 FIFO：按顺序扫描，启动第一个当前不冲突的任务，避免一个阻塞任务堵住后面本可并行的任务。
- 工具层并发（`agent-loop` 的 `runTools`）让 leader 一次派多个成员时是并行的，不需要额外的 `parallel` 工具；leader 用“一次发几个”决定并行，拿一个再发下一个就是串行。

### 9.5 失败矩阵

| 情况 | 任务状态 | leader 看到 |
|---|---|---|
| 成员进程启动失败 | `failed` | 错误原因 + “可以重试” |
| 成员这一轮失败/连接中断 | `failed` | 失败原因；自动重试已在成员侧发生 |
| 成员这一轮被用户停止 | `canceled` | “成员这一轮被停止” |
| 等待超时 | `timeout` | “仍在执行，用 team_tasks/team_result 查看”；晚到结果标 `late` |
| leader 进程崩溃 | 不变 | 任务继续；leader 重启后 `team_tasks` 能看到 |
| 成员进程崩溃 | `failed` | 保活重启后不会自动重放任务（消息已丢） |
| 成员向用户提问 | `running` | 任务卡“等待回答”；用户回答后继续 |
| 成员需要审批 | `running` | 审批弹窗（原有 `session/request_permission`）。审批和提问都按**请求 id** 路由到发起它的那个进程（常驻实例或任务实例），任务实例发出的请求不会丢 |
| 任务被取消；执行者被移出项目组、被删除；项目组被删除 | `canceled` | 任务进程随之停止；原因写进任务的 `Error`（如“执行者已移出项目组”） |
| 写集调度排队 | `queued` | “在等写集释放（任务 #N）”；`wait:true` 等到真正完成或超时 |
| 完成校验发现冲突/越界 | `done` + `Conflicts`/`OutOfScope` | 列出路径 + 基线位置；不自动合并 |
| copy 应用冲突 | `done` + `MergeStatus=conflict` | 源文件未被覆盖；副本/基线保留；可 `team_merge` 重试 |
| 副本超限/复制失败 | `failed` | 文件数/字节/排除项原因；建议改 shared 或 worktree |
| worktree 合并冲突 | `done` + `mergeStatus=conflict` | 分支保留、冲突路径列出、主工作区无半合并状态；建议重新指派或手动解决 |
| 主工作区不干净（worktree） | 任务拒绝启动/合并 | “先提交或清理工作区”；不替用户提交 |
| 团队工作区锁丢失 | 任务暂停派发 | 顶部错误条“另一个宿主占用工作区”；不启动新任务 |

> 为了区分“正常完成但没有文本”和“被用户停止”，supervisor 在手动停止 / `StopReason=cancelled` 时调用新增的
> `App.BotTurnStopped(botID, turn, reason)`，任务标 `canceled`；正常结束仍走 `BotTurnDone`。停止 leader 只结束等待，不影响成员任务。

`team_assign` 的 `to` 必须是**同组其他成员的数字 botId**（来自 `team_info`）：用名字/数字字符串
或指向自己都会被拒绝；指派给自己会形成“自己等自己”的死锁。

### 9.6 任务会话的保护

- `Session.TaskID != 0` 时，UI 默认只读：隐藏输入框，顶部显示“托管任务会话 · 由项目组创建”，右侧“接管”。
- 点“接管”后恢复输入框，并把任务标记 `detached`（P1；P0 只做只读+打开完整会话）。
- 用户在任务会话里输入会被 `App.Send` 拒绝并提示“请先接管”。
- 机器投递也跳过任务会话：`bot_send`、消息总线收件、`bot_wake` 默认落到该机器人最新的**普通**会话；显式指定任务会话的 `bot_wake` 被拒绝（“只读，不能唤醒”）。`bot_read` 只读，不受影响。

---

## 10. UI 设计

### 10.1 侧栏

```text
┌ 机器人                          ⌕  ⤒  + ┐
│ 项目组                              +    │
│ ▾ 前端重构组                    ●3  3 人 │
│     小A                                  │
│       今天 09:41                         │
│     小B                                  │
│ ▸ 数据管道组                       2 人  │
│                                          │
│ 未分组                                   │
│   小C                                    │
│     今天 11:02                           │
└──────────────────────────────────────────┘
```

- 团队行：图标 + 名字 + 人数；右侧 chevron 收起/展开**组员机器人**（与机器人行收起会话同形，不额外占列）。
  **每次打开时全部收起**——项目组只留组行、组员与机器人会话都先隐藏；页头的「全部收起」
  按钮可一键把它们收回。展开状态只存在本次运行，下次打开仍是全收起。
- 组员机器人缩进 20 显示在组下面，它名下的会话再深一级（组 → 组员 → 会话一条竖线对齐）。
  只列 `Team.Members` 里还在的机器人：删除机器人时**当场**把它从组里摘掉（见 §3.5），
  侧栏的「N 人」与实际组员行因此始终一致；旧状态里残留的脏成员记录在重启归一化时清掉，
  侧栏同时跳过它们，不画点不开的空气。
- 没进项目组的机器人单独一段；**有项目组时**前面加一行「未分组」小标题，避免被误读成上面某个组的组员。
  没有项目组时这一段就是原来的平铺列表，外观不变。
- 任务会话也出现在执行成员下面的会话列表里（不再按 `Session.TaskID != 0` 隐藏），
  默认新开的任务会话标题带「任务 · …」前缀；通过 `reuseSessionId` 复用的原有会话保留
  原标题；通过 `branchFromSessionId` 创建的会话标题为「<原标题>（分支）」，并记
  `BranchFromSessionID`。对话菜单和会话右键的「创建分支」也可以手动分支；点开是只读的
  「托管任务会话」，输入框被只读提示替代。
  这样既能从任务板按任务找会话，也能从成员名下回看指派过程；机器人互发/唤醒仍跳过
  任务会话，不会因为列表可见就把普通对话投递进去。
- **左键点团队行在右侧主区打开团队汇总界面**（不弹窗，与右键「团队概览」同一份：
  概览 / 共享记忆 / 任务 / 需求 / 问题），不再直接切进 leader 会话。主区页面保留侧栏，
  可直接切换会话或用页头「返回对话」返回。页头的「打开 leader 会话」按钮以及右键菜单
  的「打开 leader 会话」仍进入对话；空组也在汇总页里用「创建组员」起步。
- 团队行右键：团队概览、任务板、创建组员、打开 leader 会话、编辑项目组、导出项目组、删除项目组。

> 侧栏只有一棵树：会话永远不会排在与机器人同级的顶层（除非机器人被删了，见「孤儿会话」兜底）。

### 10.2 团队页

```text
┌──────────────────────────────────────────────────────────────────┐
│ 前端重构组   ● 3 人   leader 小A        [共享] [任务板] [设置]   │
│ 基准工作区 E:\proj\web · 记忆 12 条 · 插件 3 个 · 技能 4 个      │
├───────────────────────────────────────────┬──────────────────────┤
│  小A                                      │ 任务                 │
│  我把登录页拆成两个任务并行做。            │ 进行中 2             │
│  ┌─────────────────────────────────────┐  │ ▸ 小B 修复登录页 2m  │
│  │ 指派 → 小B · 修复登录页 · 完成 2m36s │  │ ▸ 小C 补测试     1m  │
│  └─────────────────────────────────────┘  │ 排队 1               │
│  ┌─────────────────────────────────────┐  │ 已完成 5             │
│  │ 指派 → 小C · 补测试 · 进行中 1m12s   │  │ ▸ 小B 接口层 12m     │
│  └─────────────────────────────────────┘  │                      │
│                                           │ [查看全部]           │
│  结论：两处都已修复，测试通过。            │                      │
├───────────────────────────────────────────┴──────────────────────┤
│  对 leader 说…                                             [发送] │
└──────────────────────────────────────────────────────────────────┘
```

- 顶部团队条常驻；成员头像可点，切到该成员最近的任务会话。
- 团队汇总占右侧主区，不是弹窗；页头提供「打开 leader 会话」与「返回对话」，进入
  leader 会话后也可由对话头部的「团队」按钮回到汇总。侧栏的会话/机器人仍可在页面
  打开时直接点击并切回对话。
- 右侧任务板可收起（宽度 280，拖拽记忆由 UI 状态保存）。
- 任务卡状态色：进行中 accent、完成 muted、失败 danger、超时 warning；**有 `Conflicts`/`OutOfScope` 时加橙色“冲突”徽标**，点击进“冲突详情”：基线 / 当前 / 成员结果三栏 + 路径列表，提供“打开差异”“恢复基线（二次确认）”。
- 排队任务显示原因（成员占用 / 写集等待 #N / 并发上限），不显示成“正在运行”。
- copy 任务卡显示“副本”与“已应用/冲突”徽标；worktree 任务卡显示分支名与合并状态（待合并/已合并/合并冲突）；“合并/重新应用”按钮在 leader 详情或任务卡菜单里。
- leader 的最终回答仍在主对话，享受“过程折叠”（已有能力），只展示最终汇报。

### 10.3 对话框

| 对话框 | 要点 |
|---|---|
| 创建项目组 | 名字、描述、工作区（文件夹选择器，默认 leader 工作区）、隔离模式（项目副本 / 共享工作区，见下）、leader（可暂不指定）、成员多选、共享插件开关 + 风险提示；没有机器人时可以直接建空组 |
| 创建组员 | 名字、模型、思考等级、权限、提示词、环境变量、图标；工作目录固定为项目组基准工作区（只显示不可改）。保存时机器人记录、成员身份与进程一次写成；空组的第一个组员成为 leader |
| 编辑项目组 | 同上；工作区/leader 在任务运行中禁用并说明原因。存量数据里的 worktree 组打开时退回项目副本，并提示“尚未实现，选一种模式保存即可恢复” |
| 并发设置（仅 shared） | `严格`（默认，写集不相交才并行）/ `宽松`（允许并行，事后标冲突）；变更检测 git/扫描/关闭 |
| 隔离设置 | `项目副本`（默认）/ `共享工作区`，在创建、编辑对话框里选，旁边一句话说明含义；团队概览显示同样的名字。`git worktree` 尚未实现，不在选项里 |
| 添加成员 | 只列“不在任何项目组”的机器人；选中的机器人显示“将切换工作区” |
| 移出成员 | 要移出的成员有排队/进行中的任务时二次确认，写明是谁；取消则回到编辑对话框，草稿保留 |
| 导出/导入项目组 | `.adateam` 包（资料 + 组技能 + 团队记忆 + 组插件；成员、MCP、任务产物与副本不进包）；导入得到空组 |
| 删除项目组 | 红色确认；列出运行中任务数；勾选“同时删除 .ada/team 元数据” |
| 团队记忆 | 列表（固定优先）、搜索、新增、删除、pin；只改宿主文件，不让 agent 直接写 |
| 个人记忆 | 每个机器人一个文件；成员详情里可查看条数与清理（P1），不暴露给其他成员 |
| 共享资源 | 工作区路径、插件列表（TS 目录 + MCP server）、技能数；[打开文件夹] [重启成员] |

弹窗之间不在同一帧切换：新建项目组 → 团队页、团队页 → 新建组员表单都先等前一个弹窗
播完退场动画（`dialogExitDelay`）再打开下一个，避免新弹窗在看感上「闪」出来。

### 10.4 空态与错误

- 没有项目组：侧栏只有“项目组 +”，不占大块空白。
- 没有成员：团队页显示“还没有组员”，并提供「创建组员」；有了组员才能指派任务。
- leader 进程未运行：顶部黄色条“leader 未运行，发送消息时自动启动”。
- 基准工作区不存在（被删/移走）：错误条 + “重新选择工作区”，任务暂停派发。

---

## 11. 权限与安全

| 面 | 规则 |
|---|---|
| 指派 | 只认 leader 会话；成员调用 `team_assign` 直接拒绝（避免无界扇出）；写集必须是工作区相对路径，保留路径不可写 |
| 工作区 | 团队工作区必须是已存在的目录；不允许嵌套在另一个团队工作区内 |
| 进程 | 成员一人一进程；`copy` 任务级进程（cwd=副本）；权限档位仍按各自 `Permission`，加入团队不提升权限 |
| 记忆 | 团队记忆所有成员可读、宿主单写；个人记忆只属于该 bot；删除限作者/leader；跨进程由团队工作区锁保护 |
| 并发 | 默认项目副本隔离；`shared` 下写集必须是工作区相对路径，`.ada/team/**`、`.ada/mcp.json`、`.ada/plugins/**` 保留；`strict` 下写集不相交才并行 |
| 副本 | 复制前检查文件/字节上限；排除 `.git`/`node_modules` 等；副本不提交、不对外共享；应用时源文件冲突不覆盖 |
| 锁 | 拿不到团队工作区锁时团队只读：禁止派单、写记忆、重启成员，避免双宿主互相覆盖 |
| shell | 团队成员默认关闭 shell；`shared` 下 shell 写入不受 fs 租约约束，只靠完成校验发现；`copy` 下只改副本 |
| worktree | 只在 git 仓库根、干净树上启用；宿主不替用户提交未跟踪改动；合并冲突时 abort，不留下半合并状态 |
| 插件 | 创建团队时“共享插件”默认开启并提示风险；只加载 `<workspace>/.ada/plugins`，改完重启成员 |
| 密钥 | 不共享 `Env`；团队记忆/任务说明会进多个模型上下文，**禁止写密钥**；`copy` 会把未跟踪的 `.env` 带进副本，必须排除；`.ada/mcp.json` 可能含 token |
| 审批 | 成员仍需用户审批；审批弹窗归因到具体成员会话 |
| 审计 | 任务 brief/result 落盘；后续可接 `audit-log`（P2） |

---

## 12. 持久化与迁移

1. `state.json` 增加 `teams`、`tasks`；`Session` 增加 `teamId`、`taskId`。旧文件可直接读，缺字段为零值。
2. **不升 schema 版本**（理由见 §6.2）。
3. 状态保存沿用 `a.persist()`；任务状态变化频繁，只在开始/结束/失败时落盘，流式过程不落。
4. `<家目录>/teams/<teamID>/` 是项目组的私有目录（与项目目录解绑，见 [bot-home.md](bot-home.md)）；`Team.Home` 非空时用它，空则按 id 落在数据目录下：
   - `memory.json` / `MEMORY.md`（团队记忆，宿主单写者，原子写）
   - 个人记忆不在这里：在各自 `<家目录>/bots/<botID>/data/memory.json`
   - `TEAM.md`
   - `tasks/<id>/brief.md` / `result.md` / `changes.json` / `diff.patch` / `meta.json` / `base/**`
   - `copies/task-<id>/`（copy 模式的任务副本，成功应用后可清理；冲突时保留）
   - `leases/<rpcSessionID>.json`（shared 任务租约，TTL）
   - `owner.lock`（宿主工作区锁）
   - worktree 模式：`worktrees/member-<botID>/` 与 `ada/team/<teamSlug>/task-<id>` 分支（git 管理，不写进 state.json）
5. 所有宿主写的 JSON/Markdown 都走“临时文件 + rename”；损坏的 `memory.json` 改名隔离，不静默清空。
6. 删除团队不删工作区文件；只在用户勾选时删 `.ada/team`。
7. 机器人包 `.adabot` **不携带**团队关系：导入的机器人永远不会自动加入项目组；导出团队元数据是 P2 的 `.adateam`。

---

## 13. 测试计划

### 13.1 ada_chat app

| 测试 | 覆盖 |
|---|---|
| `TestTeamCreateConstraints` | 重名、工作区不存在、嵌套工作区、leader 不在成员里、成员已在别的团队、人数上限 |
| `TestEffectiveWorkspace` | 团队/非团队、copy 任务/普通会话、worktree 成员/leader 的 cwd 选择 |
| `TestCopyModeIsolation` | 两个任务副本互不影响；应用后源工作区正确 |
| `TestCopyApplyConflict` | 任务期间源文件被改 → 冲突、源不被覆盖、副本保留 |
| `TestCopyWriteSet` | 写集外改动进 `OutOfScope` 且不应用 |
| `TestCopyLimits` | 文件数/字节超限拒绝并清理 |
| `TestCopyExcludes` | `.git`/`node_modules` 等不复制，`skills/` 复制 |
| `TestPersonalMemory` | 每 bot 独立文件；copy 物化/读回按 id/updatedAt 合并；团队记忆不受影响 |
| `TestTeamTaskDispatch` | 新会话、标题、turn 绑定、queued→running→done、结果落盘 |
| `TestTeamTaskFailure` | 启动失败、轮次失败、停止、超时、迟到完成、幂等键 |
| `TestTeamTaskQueueFailureAndCancel` / `TestTeamTasksSameBotParallelInDifferentSessions` | 同机器人不同会话并行、排队上限、全局限流 |
| `TestWriteSetNormalize` | 绝对路径/`..`/盘符/NUL 拒绝；模式数上限；Windows 大小写 |
| `TestWriteSetOverlap` | 精确/通配/前缀；无法判定按冲突；保留路径 |
| `TestStrictScheduling` | 写集不相交并行；冲突排队；未知写集串行；只读任务可并行 |
| `TestTaskBaseSnapshot` | 基线复制、上限、哈希、非 git 回退 |
| `TestTaskOutOfScope` | 越界路径进 `OutOfScope`；默认写集/空写集语义 |
| `TestTaskConflictLoose` | loose 模式重叠写集标 `Conflicts`；无实际写入也保守标记 |
| `TestTaskLeaseLifecycle` | 会话 ID 租约、结束删除、过期清理、任务状态校验 |
| `TestTeamMemoryAtomicity` | 并发 add 串行、revision、写失败不改内存、坏文件隔离 |
| `TestTeamWorkspaceLock` | 获取/心跳/过期接管/只读模式 |
| `TestWorktreePreflight` | 非 git、脏树、工作区不是仓库根 → 拒绝并给出原因 |
| `TestWorktreeTaskFlow` | 建 worktree/分支 → 提交 → diff 记录 → 合并 → 主工作区更新 |
| `TestWorktreeMergeConflict` | 两个任务改同一行 → 第二个合并冲突 → 主工作区无半合并状态 |
| `TestWorktreeCleanup` | 失败/取消/删除团队后的 worktree 与分支清理 |
| `TestTeamMemory` | 增删查、pin、500 条上限、并发串行（UI 线程）、MEMORY.md 渲染 |
| `TestTeamPreamble` | leader/member 文案、8 KiB 截断、记忆摘要、非团队为空 |
| `TestTeamState` | 保存/恢复、孤儿任务清理、Schema 兼容 |

### 13.2 ada_chat bot / RPC

| 测试 | 覆盖 |
|---|---|
| `TestRPCTeamAssign` | 真实反向请求：leader 指派 → 成员完成 → 结果编码 |
| `TestRPCTeamPermission` | 成员指派被拒、非成员调用被拒、读别人结果被拒 |
| `TestRPCTeamWaitTimeout` | 超时返回 running，迟到结果仍可读 |
| `TestRPCTeamMerge`（P1） | 合并成功、脏树拒绝、分支不符拒绝、冲突 abort |
| `TestTeamAssignHeartbeat` | 等待期间每 20s 发一次 `tool/progress`，不被空闲超时取消 |
| `TestTeamLeasePolicy`（P1） | fs 装饰器按会话租约拒绝越界写；无租约放行；只读任务拒绝所有写 |
| `TestTeamEnvOverride` | `ADA_RPC_PLUGIN_DIRS` / `ADA_RPC_DISABLE_PLUGINS` / cwd |

### 13.3 ada_chat UI（MyGo tester）

| 测试 | 覆盖 |
|---|---|
| `TestTeamSidebar` | 团队行、展开/收起、任务会话不重复出现 |
| `TestBotSidebarShowsTeamTaskSession` | 任务会话挂在执行成员名下、可点开且仍为只读 |
| `TestTeamCreateDialog` | 校验错误、leader/成员选择、工作区默认值 |
| `TestTeamPage` | 团队条、任务板状态、空态 |
| `TestTeamTaskReadOnly` | 任务会话只读、接管提示（P1） |
| `TestTeamIsolationUI` | 切 worktree 的脏树提示、任务分支/合并状态徽标、合并按钮（P1） |
| 截图 | `team-create.png`、`team-page.png`、`team-board.png`、`team-memory.png` |

### 13.4 ada_go

| 测试 | 覆盖 |
|---|---|
| `bridge/team_helper_test.go` | TS `plugin.ts` 装载/编译；扩展缺失/无连接拒绝；参数校验；结果文案；`wait:false`；`writeSet` 透传 |
| `bridge/rpc_invoke_test.go` | `ada:host.invoke` 绑定会话、禁止 sessionId、未知命名空间拒绝、结果 JSON、阻塞期间心跳 |
| `cli` 测试 | 额外插件目录装配、目录缺失忽略、id 冲突报错、disable 生效、`ADA_RPC_MCP_FILE` |
| `policy/write-lease`（P1） | 租约解析、越界拒绝、无租约放行、保留路径、过期租约 |
| catalog/清单 | TS 插件清单与 `plugins/tool/team-helper` 目录一致；打包包含 `plugin.ts`；文档存在 |
| 契约 | `ada check plugins/tool/team-helper`、`ada plan` |

### 13.5 端到端

用 replay preset 起两个真实 `ada rpc` 进程：

1. 创建团队（临时目录），leader=bot1，member=bot2；默认 copy；
2. leader `team_assign` → bot2 在任务副本里读文件、写结果；应用回基准工作区；
3. 断言 bot2 的任务会话、结果文件、团队记忆、个人记忆、leader 拿到的结果；
4. 断言 bot2 的任务 cwd 是任务副本、`plugins/` 被装配、`memory-helper` 指向私有文件；
5. 并发场景：两个写集不相交的任务并行完成；写集重叠的第二个任务应用时标冲突；
6. 并发记忆：leader 与两个成员同时写 `team_memory_add`，最终记录数与内容完整（宿主串行）；个人记忆互不覆盖；
7. （P1）worktree 模式：初始化 git 仓库 → 两个任务各自分支 → 合并成功；再制造冲突验证 `mergeStatus=conflict` 且主工作区干净。

条件：`ADA_RPC_INTEROP_*` 环境变量（与现有互操作测试一致）。

---

## 14. 里程碑

### P0（必须）

1. **ada_go**：TS `team-helper` + `ada:host.invoke` 底层桥 + 四个环境变量 + catalog/打包 + 文档/契约测试；重建发布包。
2. **app**：Team/TeamTask/TeamMemory 数据模型；有效工作区；任务派发/完成/排队/超时/取消；幂等；前置说明；**默认 copy 副本、应用/冲突、个人记忆私有文件、团队记忆原子写、工作区锁**；shared 写入集/基线/检测作为可选模式。
3. **bot**：RPC `team/*` 处理器；cwd/env（copy 任务级进程）；`InstanceKey` 团队/任务维度；等待心跳；shared 租约文件生命周期。
4. **ui**：侧栏项目组、创建/编辑对话框、团队页、任务板、任务只读会话、团队/个人记忆管理、副本/冲突徽标/详情。
5. **前置**：应用单实例锁（团队功能假设一个宿主；没有它，至少要有工作区锁的只读降级）。
6. **验证**：`go test ./...`、`go vet`、tester 截图、手工端到端（含 copy 应用冲突与双记忆）；README/文档更新。

**验收**：

- 用户创建 2 人团队，对 leader 说“把登录页修一下”，leader 能指派并给出成员结果；
- 任务板显示状态变化；成员会话可查看；结果落盘；
- 默认 copy：两个任务并行各自副本，应用后源工作区正确；同一文件两人改时第二个标冲突、不覆盖；
- 团队记忆写入后，另一个成员能在 `team_memory_search` 里搜到；个人记忆互不覆盖；并发写入不丢记录；
- 成员任务 cwd 是任务副本，`plugins/` 里的测试插件出现在工具列表，`memory-helper` 指向私有文件；
- 退出团队后成员恢复自己的原工作区。

### P1

- `wait:false` + 唤醒聚合（按批次只唤醒一次）；
- copy 的文本三方合并 / 增量复制优化；
- `policy/write-lease` fs 租约强制 + `ADA_RPC_LEASE_DIR`（仅 shared）；
- **git worktree 隔离模式**（§4.7.10；尚未实现：建组、改组被拒绝，存量 worktree 组派单报错）：成员 worktree、任务分支、`team_merge`、合并冲突状态；
- 冲突详情/三方差异与“恢复基线”UI；
- 手动指派（用户直接给成员建任务，不经过 leader）；
- 任务会话“接管”与 detached；
- 任务过程抽屉（实时 transcript，复用 subagent drawer）；
- @成员 的定向消息（仍不开放自由群聊）；
- 共享插件变更检测提示（启动时对比摘要，不热加载）；
- 宿主级团队定时任务（替代 `schedule-helper`）；
- 团队模板（前端/数据/写作）。

### P2

- `.adateam` 团队包导出/导入；
- 团队记忆的向量检索/自动摘要（受 `memory-helper` 能力约束）；
- 任务依赖 DAG、批量验收、预算/配额；
- 跨机/多人协作（需要传输与身份，另立设计）。

---

## 15. 风险与待确认

| 风险 | 影响 | 缓解 |
|---|---|---|
| 成员切换工作区后看不到自己的旧文件 | 用户困惑/丢上下文 | 创建时明确提示；退出恢复；默认用 leader 工作区；P1 提供“把原工作区文件复制到团队工作区” |
| 多成员并发改同一文件 | 覆盖/冲突 | 默认项目副本隔离（§4.7.9）；shared 写集调度 + 基线；冲突不自动合并 |
| copy 副本成本 | 大项目复制慢/占磁盘 | 排除 `node_modules`/`dist`/`.git` 等；文件/字节上限；大项目切 shared/worktree |
| copy 应用冲突 | 两任务改同一文件 | 源文件不被覆盖；副本/基线保留；leader 串行或手动处理 |
| 写集声明不准/不填（仅 shared） | 并行度下降或越界写入 | 工具描述与前置说明要求写集；strict 下未声明串行；完成后列出越界路径 |
| shell 写入绕过租约 | 越界不可拦截 | 团队默认关闭 shell；开了只明确“只检测不拦截”（§4.7.4） |
| 基线快照占空间 | 大任务复制多 | 单文件/单任务上限；超限只存哈希；任务结束可清理 |
| 双宿主同时写 | 状态/记忆互相覆盖 | 单实例锁 + `.ada/team/owner.lock`；拿不到锁只读 |
| worktree 只覆盖已跟踪文件 | 未跟踪配置/技能缺失、构建缓存为空 | 文档明确；UI 提示“需先提交”；不适合重构建任务 |
| worktree 合并冲突 | 并行任务改同一段 | 冲突时 abort + 列出路径；leader 重排或用户手动解决；不自动合并 |
| worktree 磁盘/长路径 | 大仓库复制多、Windows 路径超长 | 显示磁盘占用；限制成员数；长路径检测并提示 |
| worktree 自动提交误带敏感文件 | agent 新建 `.env`/密钥被 `git add -A` | 合并前展示 diff；默认不自动合并；团队记忆/说明禁止写密钥；可配置提交前检查 |
| 共享插件目录执行任意代码 | 供应链风险 | 默认开但有醒目提示；可关闭；只加载用户显式选择的工作区 |
| 团队记忆绕过 `memory-helper` | 失去个人自动召回 | 两者并存：团队记忆 `team_memory_*`，个人记忆 `memory-*` 私有文件（§4.3） |
| 个人记忆被任务覆盖 | 任务读回旧文件 | 按记录 id/updatedAt 合并，不整文件覆盖（§4.7.5） |
| leader 模型不遵守协议 | 不指派/乱指派 | 工具描述 + 前置说明；UI 可手动指派（P1）；测试用 replay 固定脚本 |
| 阻塞式指派占用 leader 轮次 | 用户等待、无法插话 | 默认 600s 上限；可停止；`wait:false` 异步模式 |
| 任务过多导致 token 成本上升 | 成本 | 成员数/并发上限；结果截断 6000 字符；任务板按需读取 |
| 空闲超时误杀等待 | 长任务被取消 | 等待期间每 20s 发 `tool/progress` 重置计时；默认阈值 10 分钟可调；等待上限 25 min；仍受 60 min 轮次上限 |

### 已确认的产品决策

1. **工作区**：接受“加入项目组后以团队工作区为基准；任务在副本/分支里执行；退出恢复原工作区”。
2. **记忆**：团队记忆 + 个人记忆并存；团队记忆走 `team_memory_*`，个人记忆继续用 `memory-*`、按 bot 独立文件。
3. **指派模式**：leader 根据情况决定并行或串行（一次发多个就是并行，拿一个再发下一个就是串行）；默认 `wait:true` 拿到结果。
4. **共享插件**：创建团队时默认开启。
5. **并发策略**：通过**项目副本**处理（默认 `copy`，每任务一副本，任务结束应用/冲突）。
6. **文件强制**：接受；`shared` 模式 P0 调度/检测，P1 `policy/write-lease` 强制。
7. **worktree**：作为 P1 可选隔离模式（尚未实现；建组、改组时被拒绝）。

### 实现前仍需确认的技术默认

1. `copy` 默认**每任务一副本 + 任务级进程**（换 cwd 必须换进程）；大项目会慢，是否需要“按成员副本”作为第二种 copy 策略？（建议先只做每任务副本，简单且基线明确）
2. `copy` 应用成功即写回基准工作区（冲突才保留副本）；是否需要在应用前再让 leader 确认一次？（建议：默认自动应用，冲突显式报）
3. 个人记忆在退出团队时是否默认合并回原工作区？（建议：弹窗询问，不自动覆盖）
4. worktree 的 P1 范围是否包含 `team_merge` 工具，还是只做 UI 合并？（建议：工具 + UI 都做）

---

## 16. 附：新增文件清单

```text
ada_chat/internal/app/team.go             Team/成员/有效工作区
ada_chat/internal/app/team_task.go        任务派发/完成/队列
ada_chat/internal/app/team_memory.go      团队记忆与 MEMORY.md
ada_chat/internal/app/team_conflict.go    写集/调度/基线/完成校验（shared）
ada_chat/internal/app/team_copy.go        copy 模式：复制/应用/冲突
ada_chat/internal/app/team_worktree.go    P1：worktree/分支/提交/合并
ada_chat/internal/app/team_lock.go        工作区锁与单实例
ada_chat/internal/app/team_prompt.go      前置说明
ada_chat/internal/app/team_*.go           测试
ada_chat/internal/bot/supervisor_team.go  RPC team/* 处理器
ada_chat/internal/ui/team.go              侧栏与团队页
ada_chat/internal/ui/team_dialog.go       创建/编辑/记忆对话框
ada_chat/internal/ui/team_board.go        任务板与冲突详情
ada_chat/docs/team.md                     本文档
ada_go/plugins/tool/team-helper/          plugin.json + plugin.ts（TS）+ 测试在 bridge
ada_go/platform/bridge/rpc_module.go     ada:host.invoke（含阻塞期心跳）
ada_go/platform/bridge/plugin.go         注入 invoke
ada_go/platform/host/cli/cli.go          四个环境变量覆盖
ada_go/plugins/policy/write-lease/         P1：Go fs 租约策略 + 测试（TS 不能注册 fs 装饰器）
ada_go/docs/tool-team-helper.md           工具契约
ada_go/docs/seam-host.md                  invoke 契约补充
ada_go/docs/plugin-authoring.md           TS 可用模块补充
```

> 归属：**工具逻辑全部在 TS**；Go 只补“脚本够不到”的两层能力（RPC 扩展调用、工具进度）和 P1 的 fs 装饰器（TS 无法注册装饰器）。`team-helper` 不新增 Go 业务代码。
