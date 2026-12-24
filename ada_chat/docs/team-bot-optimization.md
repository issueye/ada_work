# 项目组 / 机器人优化方案

> 状态：**P0（O1–O7 与小项）已实现，2026-12-13**；P1、P2 待定。基线 `dc7b94f`（v0.2.2）。
> 来源：对现行实现的设计走读。标「已复现」的结论，是用临时测试用例在现有夹具上跑出来的
> （P0 各条已转成入库的回归测试，见 §2 的验收和附录 A）；标「走读」的只来自读代码。
> 相关文档：[team.md](team.md)（项目组设计基线）、[bot-home.md](bot-home.md)（家目录）、
> [bot-wake.md](bot-wake.md)（等待唤醒）、[message-bus.md](message-bus.md)（消息总线）、
> [product-analysis.md](product-analysis.md)（产品方向）；agent 侧
> [tool-team-helper.md](../../ada_go/docs/tool-team-helper.md)、
> [context-inject.md](../../ada_go/docs/context-inject.md)。

## 0. 结论摘要

现有的骨架不需要推倒：宿主管进程和会话，agent 管执行，家目录与项目目录分离，项目组用任务板加副本隔离。
问题集中在两处结构性设计，其余多是它们的外围症状：

1. **机器人的身份是进程级的。** 名字、提示词、权限、模型都靠环境变量注入，所以改身份必须重启进程。
2. **任务进程借用了机器人的身份。** copy 任务用「机器人克隆 + 临时 TaskID」起进程，所有按机器人 id
   索引的逻辑都会把两者混在一起。

方案分三个阶段：先修能直接复现的缺陷（P0），再拆这两处结构性问题（P1），最后做上下文与存储的优化（P2）。

| 编号 | 问题 | 方案 | 阶段 | 证据 |
|---|---|---|---|---|
| O1 | 任务里弹出的审批和提问，用户的回答被丢掉 | 审批和提问按请求 id 路由 | P0 | 已复现 |
| O2 | 副本读不出被当成「已删除」，源文件被删还报成功 | 读失败按冲突；补全判定表 | P0 | 已复现 |
| O3 | 取消 copy 任务不停任务进程 | 取消、移出、删机器人时停任务进程 | P0 | 已复现 |
| O4 | 机器人互发落进只读的任务会话 | 隐式选会话时跳过任务会话 | P0 | 已复现 |
| O5 | `team_create` 等操作当场停掉自己的进程 | 改成空闲时重启 | P0 | 已复现 |
| O6 | `worktree` 被接受，实际按 `shared` 跑 | 拒绝；界面可选 copy / shared | P0 | 已复现 |
| O7 | 组外机器人能往项目组加成员 | 仅 leader 可以 | P0 | 已复现 |
| O8 | 提示词不在实例键里，改了也不重启 | 纳入实例键；改动后空闲重启 | P1 | 已复现 |
| O9 | 任务进程与机器人共用身份 | 任务进程独立身份 | P1 | 走读 |
| O10 | 复制、哈希、应用占用 UI 线程；指派有 5 秒假失败 | 后台协程加两个过渡阶段 | P1 | 走读 |
| O11 | 排除目录按名字在任意层级生效；构建产物被记成越界 | 排除分层；新增「忽略」类 | P1 | 走读 |
| O12 | 任务 30 分钟硬上限；副本不能重新应用、不清理 | 时限统一；`team_reapply`；清理入口 | P1 | 走读 |
| O13 | 改数据目录不搬数据 | 迁移家目录并重启 | P1 | 走读 |
| O14 | 项目组说明每轮拼进用户消息 | 改走请求尾部注入 | P2 | 走读 |
| O15 | 任务和任务会话没有上限 | 落实保留上限、裁剪历史 | P2 | 走读 |

O1–O7 和小项已实现（2026-12-13），当时悬而未决、实施时直接采纳的决定是 D1、D2、D3、D7，见 §8。
其余各条未动，文中「现状」仍指基线 `dc7b94f`。

## 1. 现状模型与根因

### 1.1 概念

| 概念 | 是什么 | 定位方式 |
|---|---|---|
| 机器人 Bot | 名字、提示词、权限、模型、环境变量，加自己的项目目录 | 按 id；家目录 `<数据目录>/bots/<id>` |
| 项目组 Team | 基准项目目录、组家目录、成员（1 个 leader，最多 8 人） | 按 id；`Team.Home` 或 `<数据目录>/teams/<id>` |
| 任务 TeamTask | leader 派给成员的一件事，一任务一条只读会话 | 记在 `state.json`，产物在组家目录 `tasks/<id>` |
| 进程实例 | 一个 `ada rpc` 进程，身份在启动时由环境变量注入 | `InstanceKey`：有效目录 + 组/机器人/任务维度 + 模型/思考/权限/环境变量 |
| 会话 Session | 机器人名下的一条对话 | `TeamID`/`TaskID` 非零即任务会话 |

机器人之间有三条通道：`bot_send` 与唤醒（点对点）、消息总线（订阅发布）、`team_assign`（任务板）。
旧文档里提到的 `workflow_run` 已随 `workflow-helper` 一起移除；本方案不改变这三条通道的分工。

### 1.2 四个根因

**根因一：身份是进程级的。** `session.create` 只带 `title` 和 `cwd`（`rpcclient/client.go:138`），名字、提示词、
权限、模型全部经 `baseEnv` 写进环境变量，agent 侧在进程启动时读一次。于是：

- 改身份必须重启进程。`bot_update` 因此禁止机器人改自己的进程级配置（`bot_ops.go:413`），
  `team_create` 没有同样的保护（O5）。
- 提示词不在实例键里（O8）。
- 项目组说明只能每轮拼在用户消息前：加成员时只有新成员的进程会重启，其他成员要靠每轮重算才能看到新名单（O14）。

**根因二：任务进程借用机器人身份。** `StartTask` 用机器人的克隆启动实例，成员集合仍是机器人 id
（`supervisor.go:1763`）。所有按机器人 id 索引的逻辑都会混淆：审批路由（O1）、停止进程、状态广播、
保活（O9）。

**根因三：会话选择不看会话类型。** 用户输入对任务会话是只读的，但机器人互发、总线、唤醒取的是
「第一条未归档会话」（O4）。

**根因四：重 I/O 放在 UI 线程，且等待不可取消。** 复制、哈希、应用都在 UI 线程；`OnUI` 只等 5 秒，
超时后调用方拿到错误，UI 线程却继续把事情做完（O10）。

## 2. 阶段一：止血（P0）

每一项都不动结构，可以独立合并。验收用例名是建议，放在对应的包里。

### O1 审批和提问按请求 id 路由（已复现）

**现象。** `permission()` 把审批通道放在**收到请求的那个实例**里。成员同时有常驻实例和任务实例时
（界面里创建的组员默认就带常驻进程，copy 任务再起一个），`Approve(botID, id)` 先按机器人 id 找到第一个
实例就返回。通道在任务实例、却先命中常驻实例时，用户的决定被丢掉；任务侧等 30 秒超时后按拒绝处理。
`ask_user` 的提问走 `Answer`，是同一段逻辑。

实测 200 次里审批丢 181 次、提问丢 178 次：两个实例落在同一个哈希桶时，先命中任务实例的概率只有 1/8。

**改法。** `Approve` 和 `Answer` 遍历全部实例，哪个实例持有这个请求 id 就投给哪个；找不到才返回。
不再用 `bots` 成员资格做前置过滤。涉及 `internal/bot/supervisor.go` 的这两个函数。

**验收。** `TestApproveRoutesToTaskInstance`、`TestAnswerRoutesToTaskInstance`（常驻和任务两个实例，
通道在任务实例，重复 200 次全部送达）、`TestApproveUnknownIDIsNoop`。

### O2 副本应用：读失败按冲突（已复现）

**现象。** `hashFileIfExists` 对任何错误都返回「不存在」。副本路径存在但读不出时，会走「成员删除了文件」
分支，源目录里没改过的同名文件被删除，任务仍报 `applied`，没有冲突也没有越界。

**改法（最小）。** `hashFileIfExists` 改成三态：存在、不存在、读失败。副本或源任何一侧读失败，或者
文件与目录的类型和基线不一致，都记冲突、不动源。完整判定表见 4.1，其中三行是行为变更：

- 任一侧读失败：由「当成删除或覆盖」改为冲突。
- 源与副本内容相同：由「冲突」改为视为已应用。这是 O12 重新应用的前提。
- 源在任务期间被删、成员又改了它：由「恢复并覆盖」改为冲突（见 D3）。

涉及 `internal/app/team_copy.go` 的 `applyTeamTaskCopy` 和 `hashFileIfExists`。

**验收。** `TestCopyApplyUnreadableCopyIsConflict`、`TestCopyApplyUnreadableSourceIsConflict`、
`TestCopyApplySourceDeletedIsConflict`、`TestCopyApplySkipsAlreadyApplied`、
`TestCopyApplyBothDeletedIsConsistent`、`TestCopyApplyWithoutCopyDirKeepsSource`。

### O3 取消、移出、删机器人时停掉任务进程（已复现）

**现象。** 取消进行中的 copy 任务只取消了当前轮次。轮次收尾时 `finishTeamTask` 见状态已变直接返回，
`StopTask` 不会执行，任务进程和副本目录一直留着。同类缺口（走读）：删除机器人、把成员移出项目组时，
进行中的任务没有人停。

**改法。** `CancelTeamTask` 的 running 分支在取消轮次后立刻 `StopTask`；`DeleteBot` 对该机器人进行中的任务
先取消并停任务进程；`RemoveTeamMember` 对该成员的任务先取消，界面在移出前确认。

批量取消（移出成员、删除机器人）有两处讲究：原因要写进任务的错误栏，随通知一起发给 leader，否则 leader
只看到「已取消」，不知道执行者已经不在组里；中间不派下一个任务，全部收完再派一次，否则这个机器人还没
轮到的排队任务会被先起起来、再被下一轮循环取消——copy 任务起一次就要复制一遍项目。

**验收。** `TestCancelCopyTaskStopsTaskProcess`、`TestDeleteBotStopsItsTaskProcesses`、
`TestRemoveMemberCancelsTheirTasks`、`TestDeleteTeamStopsTaskProcesses`、`TestRemoveMemberDoesNotStartQueuedTasks`；
界面的确认框 `TestTeamEditRemoveBusyMemberAsksFirst`、`TestTeamEditRemoveIdleMemberNoConfirm`。

### O4 机器人互发不落进任务会话（已复现）

**现象。** `SendBotMessage`、总线的 `resolveBusSession`、`WakeBot`、`BotRecentMessages` 都取目标
「第一条未归档会话」，而任务会话是前插的。实测 `bot_send` 排进了运行中的任务会话：运行中被注入任务回合，
结束后在只读会话里开新轮。

**改法。** 隐式选择一律跳过 `TaskID != 0` 的会话。显式指定只有 `bot_wake` 做得到：
`targetSessionId` 指向任务会话时拒绝并说明原因，`bot_read` 允许（只读）。`bot_send` 没有指定目标会话的
参数（只有 `newSession`），不存在「显式指到任务会话」；总线的会话订阅也不该拦——订阅者就是那个会话自己的
进程。规则表见 4.5。

**验收。** `TestBotSendSkipsTaskSession`、`TestBusInboxSkipsTaskSession`、`TestWakeSkipsTaskSession`、
`TestWakeToTaskSessionRejected`、`TestBotReadToTaskSessionAllowed`、`TestOpenBotChatSkipsTaskSession`。

### O5 空闲时重启（已复现）

**现象。** `team_create` 建组时对所有成员停进程，发起方正在这一轮里，进程被杀，工具返回的「下一步」
送不到模型。同一个 `stopForTeamWorkspaceChange` 还用在加成员、移出成员、换工作区、删项目组上：
被停掉的机器人要等用户下一次操作才起来。

**改法。** 把「立刻停」换成「空闲时重启」：

- `Bot` 加瞬时字段 `restartPending`。
- `restartWhenIdle(botID)`：没有在途轮次就立刻停再起，有就打标记。
- `BotTurnDone` 和 `BotTurnFailed` 在轮次收尾、`finishTeamTask` 之后、`drainQueue` 之前执行
  `applyPendingRestart`。排在 `drainQueue` 前面，排队消息才会在新进程里发出。
- 只对正在运行或启动中的机器人生效：本来就停着的既不打标记也不启动。copy 任务在自己的任务进程里跑，
  不算常驻进程的在途轮次；shared 任务就在常驻进程里，要算。
- 成员等着换进程时，新派给它的任务先排队，换完由 `dispatchBotTasks` 统一放行。`startTeamTask` 和
  `teamSharedCanStart` 都要拦：只拦前一处，shared 的循环派发会空转；只在换完之后派，又会漏掉换的过程中
  到达的任务。
- 「这一轮结束」有四条路：正常结束、失败、用户点「停止」、那条对话被删掉。后两条不走轮次收尾回调
  （消息当场标成结束，迟到的回调看到已结束就返回），要在 `StopTurn` 和 `DeleteSession` 里接着做；
  漏掉的话推迟的重启一直挂着，派给这个机器人的任务也跟着一直排队。
- 同一个机器人在别的会话上还有一轮没跑完时继续等，不在那时候换进程。
- 触发换进程的不只是成员归属和基准工作区：项目组路径和「共享插件」开关也是进程级输入（技能目录、
  插件目录跟着路径走，开关决定给不给组的插件目录），`UpdateTeam` 改了它们同样走这条路。
- 界面上一次保存会连着改好几样，每一步都登记一次换进程。`BatchRestarts` 把它们压到保存结束之后，
  每个机器人只做一次，不让空闲的进程起了停、停了起。

行为变更：项目组变更后，**原本在运行的**机器人在当前这一轮结束后自动恢复运行，之前停在「已停止」；
本来就停着的仍然停着。范围见 D2。

**验收。** `TestTeamCreateDefersCallerRestart`、`TestRestartWaitsForLiveTurn`、
`TestPendingRestartRunsBeforeQueueDrain`、`TestRemoveMemberRestartsRunningBot`、
`TestRestartSkipsStoppedBot`、`TestSharedTaskWaitsForRestart`、`TestCopyTaskWaitsForRestart`、
`TestStopTurnAppliesPendingRestart`、`TestDeleteSessionAppliesPendingRestart`、
`TestRestoreBotClearsPendingRestart`、`TestUpdateTeamRestartsMembersOnProcessInputs`、
`TestBatchRestartsOncePerBot`、`TestBatchRestartsAlwaysFlushes`；界面 `TestTeamEditRestartsEachMemberOnce`。

### O6 拒绝 worktree，界面可选隔离模式（已复现）

**现象。** `worktree` 被接受并保存，任务按 `shared` 跑，没有任何提示。界面的项目组对话框没有隔离模式选项，
用户只能用默认的 `copy`，`shared` 只有 agent 通过 `team_create` 能选到。

**改法。** `TeamTaskAssign` 对 `worktree` 组直接报错；`team_create` 的 `isolation` 去掉 `worktree`，
宿主的 `CreateTeam` 和 `UpdateTeam` 同步拒绝；`team_info` 与团队页标注「未实现」。项目组对话框增加
「隔离模式」选择（copy / shared）。存量组的处置见 D7。

**验收。** `TestWorktreeTeamRejectsAssign`、`TestCreateTeamRejectsWorktree`、`TestUpdateTeamRejectsWorktree`；
agent 侧 `TestTSTeamHelperCreate` 补拒绝用例、`TestTSTeamHelperIsolationLabels`；界面
`TestTeamDialogIsolationSelect`、`TestTeamEditKeepsSharedIsolation`、`TestTeamEditLegacyWorktreeFallsBackToCopy`。

### O7 `bot_add team=` 仅 leader 可用（已复现）

**现象。** 带 `team` 的 `bot_add` 只按名字找组，组外机器人也能往里加成员。

**改法。** 要求发起方是该组的 leader，与 `team_create` 返回的「新机器人用 bot_add 建好」一致。
空组没有 leader，提示到界面用「创建组员」。工具描述同步。这是产品决策，见 D1。

**验收。** `TestAddBotByOpsTeamRequiresLeader`、`TestAddBotByOpsTeamEmptyRejected`；
RPC 侧 `TestRPCBotAddTeamNotLeaderRejected`。

### 随 P0 一起处理的小项（已实现）

- 实例键含环境变量的截断哈希，进程退出和重启时整串写进宿主日志（`dropped`、`scheduleRestart`）。
  日志里去掉这一段（`redactKey`；`TestRedactKeyHidesEnvFingerprint`）。
- `rpcTeamAssign` 的 `taskSnapshot`、`rpcTeamTasks`、`rpcTeamCancel` 把任务指针或结构体交给 RPC 协程序列化，
  而任务由 UI 线程独占。改成在 `OnUI` 闭包里取深拷贝，切片字段连底层数组一起拷
  （`TestTeamRPCResultsAreSnapshots`；`TestTaskSnapshotCopiesEverySlice` 按反射遍历字段，新增切片漏拷会失败）。
- 恢复时的工作目录检查用的是机器人自己的目录（`normalizeRestored`），成员应看有效目录。
  先归一化项目组，再按 `EffectiveWorkspace` 检查（`TestRestoreChecksEffectiveWorkspace`）。

## 3. 阶段二：结构修复（P1）

### O8 提示词纳入实例键（已复现）

**现象。** `InstanceKey` 不含 `Instruction`。同目录同配置的两个机器人共享进程时，第二个的提示词不生效；
`UpdateBot` 只在实例键变化时重启，改提示词不会重启，新提示词要等到别的原因重启后才生效。

**改法。** 实例键加入提示词摘要；`UpdateBot` 发现提示词变化时调 `restartWhenIdle`。名称仍不进键。
涉及 `internal/app/app.go` 的 `InstanceKey` 和 `UpdateBot`。

**验收。** `TestInstanceKeyDiffersByInstruction`、`TestUpdateInstructionRestartsWhenIdle`。

### O9 任务进程独立身份（走读）

**现象。** 任务实例的成员集合是机器人 id，带来一组症状：

- 任务进程的状态和 pid 直接写到机器人行。成员本来没有常驻进程时，任务结束后它显示「运行中」，
  点机器人不会重新启动，发消息才会自愈。
- 右键「停止进程」在常驻实例和任务实例之间随机选一个。
- 任务实例进了保活集合。任务进程崩溃后，保活会拿真机器人去重启，起来的是常驻实例。
- 审批和提问被丢（O1）。

**改法。**

- `instance` 增加 `taskID`。任务实例的 `bots` 为空，不进保活，不按机器人广播状态。
- 任务进程的状态经 `SetTeamTaskProcess(taskID, …)` 记到任务上（瞬时字段 `ProcState`、`ProcID`、`ProcErr`），
  任务卡显示它。
- `Stop(id)` 和 `dropMember` 因此碰不到任务实例；`StopTask` 除按实例键查找外，再按 `taskID` 兜底。
- `Instances()` 的诊断信息标出任务实例。任务进程崩溃即任务失败，不重试。
- `BotTaskEngine` 接口和 `botForSend` 的克隆保持不变，它们只负责传 cwd 和实例键。

对比见 4.2。

**验收。** `TestTaskInstanceDoesNotTouchBotState`、`TestStopBotLeavesTaskInstanceAlone`、
`TestTaskInstanceCrashDoesNotRestart`、`TestTaskInstanceNotInKeeper`。

### O10 重 I/O 移出 UI 线程（走读）

**现象。** `rpcTeamAssign` 在 `OnUI` 闭包里同步调用 `TeamTaskAssign`，后者当场复制并哈希整个项目
（上限 20000 个文件 / 500 MiB），然后才派发。`OnUI` 只等 5 秒：复制更久时，RPC 协程返回
「界面线程未响应」，UI 线程却继续把任务创建并派发出去。leader 收到的是假失败，重试还可能造成重复任务。
任务结束时同理：`finishTeamTask` 在 UI 线程上停进程、逐文件比对哈希、应用改动。shared 模式的基线快照
和变化检测也要全量哈希两遍。team.md §4.7.3 明确要求这些不放在 UI 线程。

**改法。**

1. **派发拆成两段。** `TeamTaskAssign` 只做校验和登记，任务以「排队 + 准备中」返回；复制放到后台协程，
   写进 `copies/.tmp-task-<id>/`，完成后 rename 到 `copies/task-<id>/`，再回 UI 线程启动任务进程。
   任务带一个取消信号，`CancelTeamTask` 和 `DeleteTeam` 在准备期间触发时，后台协程在下一个文件前停下
   并清理临时目录。
2. **应用也放后台。** `finishTeamTask` 先停任务进程、把任务标成「应用中」，交给后台协程；全局一把
   `applyMu` 串行，算完回 UI 线程落状态、写 `result.md`、唤醒等待方、通知 leader、派下一个。
3. **成员在准备中和应用中都算忙。** 下一个任务的副本必须等上一个应用完再复制，否则基线会缺上一个任务的
   改动，产生假冲突。

状态与阶段的对应见 4.3。

**验收。** `TestAssignReturnsBeforeCopyFinishes`、`TestCancelDuringPrepareCleansUp`、
`TestApplyRunsOffUIThread`、`TestNextTaskWaitsForApply`、`TestRestartDuringApplyLeavesReapplicableCopy`。

### O11 副本排除规则分层（已实现）

> 已实现（副本排除批）：分层默认、`Team.CopyExclude`（≤64 条、对话框多行编辑）、
> 「忽略」类别与计数均落地；另加 `.gitignore` 层（默认开可关）。与原设计的偏差/补充：
> .gitignore 仅 git 仓库且 `git ls-files` 能取到已跟踪集合时生效（git 不可用整层失效，
> 不裸丢已跟踪文件）；已跟踪文件与 `.env`/`.env.*` 永不被 .gitignore 层排除；
> 不读 `.git/info/exclude` 与全局 gitignore；CopyExclude 支持 `!` 取反覆盖根层默认与
> .gitignore，但覆盖不了硬排除。

**现象。** `teamCopySkipDirs` 按目录名在任意层级排除 `.git`、`node_modules`、`dist`、`build`、`bin`、
`target`、`.venv`、`__pycache__`、`.ada_tmp`（`team_copy.go:19`）。两个后果：

- 子目录里的同名源码不进副本。Go 的 `cmd/*/bin`、Rust 的 `src/build` 这类会被悄悄丢掉，任务里的构建
  和行为与真实项目不一致。
- 成员在副本里跑构建，产物落在这些目录里。应用时它们既不被应用，又被记进「写集外」，副本因此一直保留
  （`team_copy.go:245` 只在越界为空时清理）。超限时的错误提示「把大目录加入排除」，但界面上没有这个入口。

**改法。**

| 层级 | 目录 | 理由 |
|---|---|---|
| 任意深度 | `.git`、`node_modules`、`.venv`、`__pycache__`、`.ada_tmp` | 一定是依赖或生成物 |
| 仅项目根 | `dist`、`build`、`bin`、`target` | 常见构建输出，但子目录里的同名目录经常是源码 |
| 项目组自定义 | `Team.CopyExclude`（上限 64 条） | 例如 `.next`、`coverage`、`packages/*/dist` |

排除路径上的变化归入新类别「忽略」：不应用、不计越界、不阻止清理，只在结果里报一句「忽略了 N 个生成文件」。
排除项在项目组对话框的隔离设置里编辑。项目技能的改动是否应用见 D9。

**验收。** `TestCopyExcludesTiered`（根目录 `bin` 不复制、`src/bin` 复制）、`TestApplyIgnoresGeneratedFiles`、
`TestCustomCopyExclude`。

### O12 时限统一、重新应用、副本清理（走读）

> 状态（2026-12-24）：逐文件裁决已实现（任务卡展开行 + leader `team_resolve`/`team.resolve`，见 team.md §4.7.9 第 6 点）——冲突/写集外可逐个取副本/取源/跳过，不必等重新应用入口。时限统一、`team_reapply` 重新应用、副本清理入口仍待做。

**现象。** 任务上限写死 30 分钟（`team_task_ops.go:223`），而单轮上限在 v0.1.4 放宽到了 60 分钟。
超过 30 分钟的任务被扫掉，copy 任务不应用也不清理，也没有任何重新应用的工具或按钮，成果只能手动拷。
冲突、失败、取消、超时留下的副本只有删项目组时才清。

**改法。**

- 任务上限跟随单轮总时长上限，只留一个来源（见 D4）。时限的总体情况见 4.6。
- 新增 `team.reapply`（RPC）和 `team_reapply`（工具）：leader 或用户对留有副本的已结束任务重新应用，
  走 O10 的后台应用。应用是幂等的，已应用的文件会被跳过。
- 任务板上每个留有副本的任务提供「重新应用」和「删除副本」；团队概览显示副本数量和占用，
  提供「清理全部副本」。默认不自动删除（见 D8）。
- 恢复时清理已中断任务的残留副本，前提是任务状态是排队或运行中。

**验收。** `TestReapplyAfterConflict`、`TestReapplyIsIdempotent`、`TestTaskTimeoutFollowsTurnMax`、
`TestRestoreCleansInterruptedCopies`；agent 侧 `TestTSTeamHelperReapply`。

### O13 改数据目录时迁移家目录（走读）

**现象。** 常规设置里改「数据目录」只校验目录存在并保存（`dialogs.go:194`）。家目录路径是从这个设置
实时推导的，改完之后所有机器人指向一个空目录，技能、记忆、清单全部「消失」；运行中的进程还带着旧路径，
界面和进程各看一份。

**改法。** 保存时如果新旧根目录不同，且旧根目录下有数据，弹确认框说明「会搬移家目录并重启所有机器人」。
确认后先停全部机器人，把 `bots/` 和没有自定义路径的 `teams/` 搬过去（rename，跨盘退回复制加删除），
再按原来的运行状态启动。任何一步失败都中止并保留原设置。

**验收。** `TestMoveHomeRoot`、`TestMoveHomeRootKeepsCustomTeamHome`、`TestMoveHomeRootFailureKeepsSetting`。

## 4. 关键设计

### 4.1 副本应用判定表

基线是复制时记下的 manifest，副本是任务副本，源是项目目录。逐路径判定：

| 副本 | 源 | 判定 | 动作 |
|---|---|---|---|
| 读失败，或类型与基线不同 | 任意 | 冲突 | 不动源，记原因 |
| 任意 | 读失败，或类型与基线不同 | 冲突 | 不动源，记原因 |
| 与基线相同 | 任意 | 无改动 | 跳过 |
| 基线里没有，副本里也没有 | — | 无关 | 跳过 |
| 有改动 | 与副本相同 | 已应用 | 跳过 |
| 被删除 | 与基线相同 | 应用删除 | 删除源文件 |
| 被删除 | 已不存在 | 已应用 | 跳过（两边都删了，结果一致） |
| 被删除 | 与基线不同 | 冲突 | 不动源 |
| 新增 | 不存在 | 应用新增 | 复制到源 |
| 新增 | 已存在 | 冲突 | 不动源 |
| 被修改 | 与基线相同 | 应用修改 | 覆盖源 |
| 被修改 | 与基线不同或已不存在 | 冲突 | 不动源 |

每个路径最终归入四类之一：已应用、冲突、越界（声明了写集却在写集外，或落在保留路径）、忽略（排除路径）。
副本只在有冲突或有越界时保留。

### 4.2 任务进程模型

```text
现状                                        目标
常驻实例  bots={小B}   状态写到小B行         常驻实例  bots={小B}        状态写到小B行
任务实例  bots={小B}   状态写到小B行         任务实例  taskID=7 bots={}  状态写到任务 #7
          进保活，成员是小B                            不进保活
Stop(小B) 随机命中其一                        Stop(小B) 只命中常驻；StopTask 按 taskID
```

一个成员仍然可以同时有两个进程：常驻实例跑用户和它的对话，任务实例跑 copy 任务。区别在于两者不再共用身份。

### 4.3 任务生命周期

任务状态取值不变（排队、运行中、完成、失败、取消、超时），总线上已有的消费者不受影响。
两个过渡阶段用附加字段表达：准备中是「排队」加一句说明，应用中是「运行中」加 `MergeStatus = applying`。

```mermaid
stateDiagram-v2
  [*] --> 排队: team_assign
  排队 --> 准备中: 拿到成员槽位（copy）
  准备中 --> 运行中: 副本就绪，任务进程启动
  排队 --> 运行中: 拿到成员槽位（shared）
  运行中 --> 应用中: 成员这一轮结束（copy）
  运行中 --> 已结束: 成员这一轮结束（shared）
  应用中 --> 已结束: 应用完成
  排队 --> 已取消
  准备中 --> 已取消
  运行中 --> 已取消
```

- `team_assign` 立即返回时带上「正在复制项目副本」，leader 知道任务已经创建。
- `wait: true` 仍然等到任务真正结束（应用完成）才返回。
- 成员在准备中和应用中都算忙，同一成员的任务严格串行。

### 4.4 空闲时重启

```mermaid
sequenceDiagram
  participant L as leader
  participant H as 宿主
  L->>H: team_create
  H->>H: 建组；发起方有在途轮次，只打标记
  H-->>L: 返回项目组快照
  L->>L: 继续本轮（bot_add 建组员、team_assign）
  L->>H: 本轮结束
  H->>H: 停旧进程，按新的实例键启动
```

重启点放在 `finishTeamTask` 之后，是因为取消任务、结束任务时会停任务实例；先把它们停干净，再按机器人 id
停常驻实例。在 O9 落地之前，这个顺序还能避开 `Stop(id)` 的随机命中。

换完进程之后要立刻 `dispatchBotTasks`：等着换进程的成员身上可能已经排了任务，没有人叫它们就会一直排着。

### 4.5 会话选择规则

| 入口 | 隐式选择（不指定会话） | 显式指定任务会话 |
|---|---|---|
| `bot_send` | 跳过任务会话 | 没有指定目标会话的参数，不涉及 |
| `bot_wake` | 跳过任务会话 | 拒绝（`targetSessionId`） |
| 总线投递到收件箱 | 跳过任务会话 | — |
| 总线的会话订阅 | 不变：订阅者就是那个会话自己的进程，任务进程订阅的本来就该投回任务会话 | 不变 |
| `bot_read` | 跳过任务会话 | 允许（只读） |
| 点机器人打开会话 | 跳过任务会话，没有就新建 | — |
| `bot_search` | 不变（本就带 `taskId` 标记） | — |

### 4.6 时限

| 计时 | 现状 | 建议 |
|---|---|---|
| 任务上限 | 固定 30 分钟 | 跟随单轮总时长上限 |
| 单轮总时长 | 固定 60 分钟 | 不变 |
| 无进展中断 | 默认 10 分钟，可设 1–60 | 不变 |
| `team_assign` 等待 | 默认 600 秒，上限 1500 秒 | 不变；超时返回运行中，结果异步送达 |
| 等待唤醒 | 30 分钟 | 不变 |
| 审批等待 | 30 秒 | 见 D6 |
| 提问等待 | 默认 5 分钟，上限 15 分钟 | 不变 |

## 5. 阶段三：优化（P2）

### O14 项目组说明改走请求尾部注入（走读）

**现象。** 项目组说明每轮重算后拼在用户消息前面（`supervisor.go:1367`）。它会留在 agent 的会话历史里，
每一轮重复一份；文案还固定写着「任务默认在副本里执行」，`shared` 模式下是错的。

**改法。** 复用仓库已有的请求尾部注入：`llm/request` 中间件加 `appendSystemSection`（同名段原位替换，
不进会话历史，位置在请求末尾）。

- 宿主：项目组资料或团队记忆变化时，原子写 `<组家目录>/brief/context.md`（角色规则、名单、隔离模式、
  记忆摘要）；`baseEnv` 注入 `ADA_TEAM_CONTEXT_FILE`；不再拼接 `PendingPreamble`。
- agent：`team-helper` 增加一个 `llm/request` 中间件，每次请求读这个文件并追加为「【项目组】」段；
  读不到就跳过。
- CLI：`envOverrides` 把 `brief/` 加入只读白名单。组家目录根不能放开，否则 `memory.json`、`tasks/`、
  `copies/` 都会对模型可读。
- 兼容：旧 agent 不认识这个变量，宿主在 `hello` 里看不到对应能力时，回退到现状的前置拼接，保留一个发布周期。

**验收。** agent 侧 `TestTSTeamHelperContextInjection`；宿主 `TestTeamContextFileRefreshesOnChange`；
`TestVolatileInjectionsSitAtTail` 继续成立。

### O15 任务与历史的体量（走读）

**现象。** team.md 写了每队保留 200 条任务，实现里没有上限。每个任务一条会话，消息和工具卡片都进
`state.json`；`persist()` 每次全量序列化并在 UI 线程写盘。任务越多，每次发送、改名、切换会话都越慢。

**改法。** 先做两步小的：落实每队 200 条上限（按结束时间淘汰，完整的 brief 和 result 本来就在
`tasks/<id>/`）；已结束任务会话的过程行只保留摘要。把消息历史移出 `state.json` 是 bot-home.md 决策 6
的范畴，单独立项。

## 6. 兼容性与行为变更

**契约变化。**

| 面 | 变化 | 性质 |
|---|---|---|
| `team.assign` 响应 | 新增 `note`（准备中说明） | 只增字段 |
| `team.reapply`、`team_reapply` | 新增 | 只增方法 |
| `team.create` 的 `isolation` | 拒绝 `worktree` | 对从未生效的取值变为报错 |
| `bot_add` 的 `team` | 要求发起方是 leader | 行为变更 |
| `Team.CopyExclude` | 新增字段 | 旧 `state.json` 缺字段为零值，不升 schema |
| `ADA_TEAM_CONTEXT_FILE` | 新增环境变量 | 旧 agent 忽略 |

**行为变更。**

- 项目组变更后，**原本在运行的**机器人在当前这一轮结束后自动恢复运行，之前停在「已停止」；
  本来就停着的仍然停着。
- 取消任务会立刻停掉任务进程。
- 「共享插件」开关现在真的生效：关掉后组的插件目录不再注入成员进程。以前开关只被存起来、显示出来，
  注入环境变量时不看它，对话框里关掉后组的 TS 插件照样在成员进程里运行。切换开关会让成员换进程。
- 副本排除分层：根目录的 `dist`、`build`、`bin`、`target` 仍排除，子目录里的不再排除。
  需要旧行为的项目组可以用 `CopyExclude` 写 `**/bin` 之类的模式。
- 副本应用按 4.1 的判定表，读失败和「源被删」改为冲突。
- 改提示词会在本轮结束后自动重启。

## 7. 风险

| 风险 | 影响 | 对策 |
|---|---|---|
| 空闲时重启期间，旧配置还在跑完当前这一轮 | 这一轮里的 cwd 和成员身份是旧的 | 团队工具的权限判断按当前归属实时计算，被移出的成员当轮就会收到「不在项目组里」 |
| 后台复制的取消竞态 | 删项目组后残留半成品目录 | 写临时目录、完成后 rename；取消信号逐文件检查 |
| 「应用中」时宿主退出 | 改动只应用了一半 | 应用是幂等的，重启后用 `team_reapply` 重跑 |
| 排除分层后，嵌套的构建输出进了副本 | 复制变慢、变大 | `CopyExclude` 可配；超限会明确拒绝，不会截断 |
| `worktree` 改为拒绝 | 存量 worktree 组派不了任务 | 见 D7；界面提供改模式的入口 |
| 提示词进实例键 | 改提示词会换进程 | 走空闲时重启，不打断当前轮 |

## 8. 待确认的决策

**已采纳（2026-12-13，随 P0 实施）：**

- **D1** 取「仅该组 leader」。理由：成员名单归 leader 管，与 `team_create` 返回的「新机器人用 `bot_add` 建好」
  一致；普通成员和组外机器人扩编会把「谁能进组」变成隐式行为。空组没有 leader，提示到界面用「创建组员」。
- **D2** 取「所有项目组变更」。理由：这些变更都改实例键或环境变量，跑完当前这一轮的进程已经是旧身份；
  只管 agent 自己触发的那一种，会让界面操作继续留下「停在已停止」的机器人。
- **D3** 取「冲突」。源文件在任务期间被人删了，成员又改了它，宿主没法判断该不该重建，不替用户决定。
- **D7** 取「保留取值、禁止派单、界面提示改模式」。编辑对话框退回项目副本并说明原因，保存后恢复；
  概览和 `team_info` 都标「尚未实现」。

D4、D5、D6、D8、D9 仍待确认，对应 P1、P2 的各条。

| # | 决策 | 建议 | 备选 |
|---|---|---|---|
| D1 | `bot_add team=` 谁能用（已采纳） | 仅该组 leader | 成员也可以；或仅用户，同时去掉这个参数 |
| D2 | 空闲时重启的范围（已采纳） | 所有项目组变更：建组、加人、移出、换目录、删组 | 只用于 agent 自己触发的 `team_create` |
| D3 | 源文件在任务期间被删、成员又改了它（已采纳） | 冲突 | 维持现状（恢复并覆盖） |
| D4 | 任务上限 | 跟随单轮总时长 | 单独做成设置项 |
| D5 | agent 能把工作目录指到哪里 | 限定在发起方的有效工作区之内，越界走审批 | 维持现状 |
| D6 | 审批等待 30 秒 | 放宽到 2–5 分钟，或做成设置 | 维持现状 |
| D7 | 存量 `worktree` 组怎么处理（已采纳） | 保留取值、禁止派单、界面提示改模式 | 恢复时自动改成 `copy` |
| D8 | 副本清理 | 默认不自动删，提供入口和占用展示 | 失败、取消、超时的副本 7 天后自动清理 |
| D9 | 副本里对项目技能（`.ada/skills/`）的改动 | 应用。否则 `skill_scaffold` 在 copy 任务里等于失效 | 维持现状（记越界、不应用） |

D5 需要多说一句。现在 `bot_add`、`bot_update`、`team_create` 的 `workspace` 都只要求绝对路径
（`bot_ops.go:255`、`bot_ops.go:383`、`team_ops.go:69`）。权限档位约束的是「能做什么」，不约束
「在哪个目录做」：一个「工作区修改」档位的 agent 可以把自己或别的机器人的可写根目录指到任意已存在的目录，
例如通过 `team_create` 让自己换到别处运行。本机单用户场景下这或许可以接受，但它绕过了 `bot_update` 里
「不能改自己的工作目录」那条限制。

D6 的背景：审批只等 30 秒（`supervisor.go:1076`）。项目组任务里，用户通常在看 leader 的会话，
成员任务里弹出的审批很容易错过，错过即按拒绝处理。

## 9. 实施顺序与验收

| 批次 | 内容 | 依赖 |
|---|---|---|
| 发布 1 | O1–O7 与小项 | 无，每项可独立合并 |
| 发布 2 | O9、O8 | O8 依赖 O5 的空闲时重启 |
| 发布 3 | O11、O12、O10、O13 | O12 依赖 O2 的幂等应用；O10 依赖 O11 的分类 |
| 发布 4 | O14、O15 | O14 需要 agent 侧与宿主同包发布 |

**总验收。**

- 各条的验收用例全部通过；`go test ./...`、`go vet ./...`。
- 端到端沿用 team.md §13.5 的 replay 场景，补四条：
  任务里弹出的审批能被放行；取消 copy 任务后没有残留进程；复制超过 5 秒的大项目派发不报假失败、界面不卡；
  改数据目录后机器人的记忆还在。
- 文档按附录 B 同步。

**实施记录（发布 1，2026-12-13）。**

- O1–O7 与小项全部落地，验收用例见各条。`internal/app`、`internal/bot`、`internal/ui`、`internal/plugins`
  四个包测试全绿；agent 侧 `platform/bridge` 全绿，两个 TS 插件 `ada check` 编译通过。
  `go test -race` 在本机起不来（ThreadSanitizer 分配内存失败），并发安全目前只有读代码的结论。
- 与方案有出入的地方：
  - O4：`bot_send` 没有指定目标会话的参数，不存在「显式指到任务会话」；总线的会话订阅不该拦。
    4.5 的规则表已按实现更正。
  - O6：`UpdateTeam` 先校验隔离模式再改任何字段，被拒绝时不留改了一半的项目组。
  - O3：界面只在「要移出的成员有排队或进行中的任务」时确认，取消后回到编辑对话框，草稿保留。
- 实现之后做了一轮自评审，修掉的问题（每一条都验证过：把修复撤掉，对应用例就红；
  「排队任务被先起再取消」更是先复现再修的）：
  - 用户点「停止」或删掉正在生成的对话之后，推迟的换进程永远不执行（O5 漏了两条收尾路径）。
  - 撤销移除机器人后，「等着换进程」的标记还挂在它身上，派给它的任务会一直排队。
  - 批量取消任务时边取消边派，排队的任务被先起起来再取消；取消原因也没进发给 leader 的通知。
  - 改项目组路径或切共享插件开关后成员不换进程，设置要等下次重启才生效。
  - 一次界面保存连着触发多次换进程，空闲的成员进程起了停、停了起。
  - 测试沙箱建不出临时目录时会退化成当前目录下的相对路径。
- 评审时顺带发现、方案里没有的一个原有问题：**「共享插件」开关是空操作**（见 §6）。
- 顺带修掉一个更要紧的问题：**跑测试会覆盖本机真实的 `state.json`**。大量用例用 `&App{}` 字面量做夹具，
  没有重定向状态路径，`persist()` 直接写进 `%APPDATA%\ada_chat\state.json`；界面测试还会读到真实的
  `config.json`，往设置里的家目录写东西。这次实施中就因此覆盖过真实状态（已从卷影副本恢复）。
  修法分两层：各包的 `TestMain` 调 `app.Sandbox()`，把状态文件和偏好文件都指到临时目录；
  `defaultStatePath` 和 `defaultConfigPath` 在测试进程里直接报错，漏掉沙箱的新包也写不进真实位置。

## 附录 A：已复现的问题

下面每条断言都按「设计上应当成立」来写，失败即问题被证实。O1–O7 的断言已经转成入库的回归测试
（见 §2 各条的验收），O8 的仍然只是临时用例。

| 断言 | 结果 | 对应 |
|---|---|---|
| 任务会话里的审批，用户点放行后任务侧能收到 | 200 次丢 181 次 | O1 |
| 任务会话里的提问，用户的回答能送达 | 200 次丢 178 次 | O1 |
| 副本文件存在但读不出时，源文件不被删除 | 源文件被删，任务报 `applied` | O2 |
| 取消 copy 任务后任务进程被停掉 | 没有调用 `StopTask` | O3 |
| `bot_send` 不落进任务会话 | 落进任务会话并排队 | O4 |
| `team_create` 后发起方进程仍在运行 | 变为已停止 | O5 |
| `worktree` 组的任务不按 `shared` 跑 | 按 `shared` 跑且无报错 | O6 |
| 组外机器人不能往项目组加成员 | 加成功 | O7 |
| 提示词不同的机器人实例键不同 | 相同 | O8 |
| 单实例下审批正常（对照） | 通过 | — |

O2 的复现用的是「把副本文件换成同名目录」。文件被占用或权限不足的情形在本机没能制造出读失败
（同进程独占句柄、跨进程锁、ACL 拒读都无效），它们走同一分支是读代码的结论。

## 附录 B：文档与实现的偏差

| 文档 | 实际 | 处理 |
|---|---|---|
| team.md：`team_assign` 默认等待结果 | 默认 `false`，完成后异步通知 leader | 2026-12-13 文档已更正 |
| team.md：worktree 是 P1 可选模式 | 没有实现；建组、改组被拒绝（O6） | 2026-12-13 文档已更正 |
| team.md：`team_merge`、`team_wait`、团队工作区锁、写租约 | 都没有实现，只有应用级单实例锁（O12 补重新应用） | 待 P1 |
| team.md §4.7.3：重 I/O 不在 UI 线程 | 全在 UI 线程（O10） | 待 P1 |
| team.md §4.7.9：任务实例不进保活、不覆盖机器人状态 | 进保活，状态写到机器人行（O9） | 待 P1 |
| team.md 权限矩阵：改成员仅限用户 | `bot_add team=` 对所有机器人开放（O7） | O7 已实现，文档已更正 |
| team.md：每队保留 200 条任务 | 没有上限（O15） | 待 P2 |
| README：机器人身份和系统提示来自 preset，不能按机器人替换 | v0.2.2 起提示词经 `ADA_BOT_INSTRUCTION` 生效，但仍是进程级 | 待 P1（O8）时一并更正 |
| CHANGELOG v0.1.6：很多机器人项目目录为空，cwd 是家目录 | 新建和修改都强制要求非空，也没有家目录回退 | 待定 |
| `plugins/host.go:112` 的注释：项目目录为空时按家目录解析 | 同上 | 待定 |
| team.md §10.3：对话框可设隔离模式 | 界面只展示，不能改（O6） | O6 已实现，文档已更正 |
