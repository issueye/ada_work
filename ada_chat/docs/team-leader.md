# 项目组 leader 职责

> 状态：已实现。提示词、工具与宿主校验共同约束这条边界。
>
> 宿主还会在后台定期扫描运行中任务，把停滞/纠偏无效的提醒直接推进 leader 会话，
> 见 [team-leader-watch.md](team-leader-watch.md)。
> 项目经理模板还内置了 `leader-watch` 技能，写明收到提醒后的核验与处理步骤。
> 所有 leader 都会安装内置的 `leader-responsibilities` 职责技能；它以可读清单写明必须做、
> 可以做什么与绝不能做的边界，本文与 `project-delivery` 是它的展开说明。

## 只做六件事

1. **需求/问题分析**：明确目标、范围、约束、依赖、验收标准与已知问题。
2. **登记**：用 `team_item_add` 把要做的需求（`requirement`）和发现的问题（`issue`）
   逐条登记；写清范围与验收，问题写现象、复现、期望。
3. **分配**：用带 `itemId` 的 `team_assign` 把任务派给合适成员，`to` 必须是 `team_info`
   成员列表里的**数字 botId**（不能填名字）；`brief` 写清目标、范围、
   禁止边界/写集、验收标准和需要的证据。`team_info` 会列出成员可复用的原有会话，有连续
   上下文的跟进任务可传 `reuseSessionId` 继续用旧会话；独立任务省略它，新开任务会话。
   同一机器人可以用**不同会话同时跑多个任务**（写集冲突/等换进程才会排队）；若多个任务
   都要沿用同一条已分析会话，用 `branchFromSessionId` 从它复制独立分支（标题带「分支」），
   原会话保持不动、可重复分支。`reuseSessionId` 与 `branchFromSessionId` 不能同时填。
4. **监控执行**：用 `team_tasks` 看状态与耗时，用 `team_progress(taskId)` 看运行中
   任务的最新正文、最近工具、空闲时长；不要只看“running”，也不要等到结束才看结果。
5. **纠偏**：发现跑偏立即用 `team_steer(taskId, level=hint|warning, message=...)`
   注入提示或正式警告；提醒后仍不改，再次 warning 或 `team_cancel` 后重派并登记 issue。
6. **验收与汇总**：用 `team_result` 对原验收标准核对证据，然后用 `team_item_update`
   更新登记项状态，最后向用户汇报结论、文件、验证、风险。

## 不做什么

- 不亲自写代码、改文件、代跑测试或替成员完成任务。
- 不把 `team_assign` 的目标写成成员名字或猜测 id；数字 `botId` 是唯一可寻址方式。
- 不把成员的工作拿回来自己补；缺角色/缺能力时向用户说明缺口并调整分工。
- 不在发现偏离后只写进最终总结，不要等任务结束后再提。
- 不用 `team_steer` 给成员加新需求、扩大范围或替代原任务说明；新需求先 `team_item_add`，
  要走新的登记与指派。
- 不把 `team_memory_*` 当任务/需求登记簿。

## 监控与纠偏工具

| 工具 | 谁用 | 说明 |
|---|---|---|
| `team_tasks` | 项目组成员 | 状态（queued/running/done/failed/timeout/canceled）、耗时、已纠偏次数 |
| `team_progress(taskId)` | 只读，项目组成员 | 状态、实时耗时、`idleSeconds`、最新助手正文（可能仍在生成）、最近 5 个工具与状态/参数摘要、`steerCount`/`lastSteerAt`；超过 60 秒无活动会提醒“留意是否卡住或跑偏” |
| `team_steer(taskId, level, message)` | **仅 leader** | 注入 `hint`（提示）或 `warning`（正式警告）到 running 任务当前回合；排队或已结束的任务拒绝 |
| `team_stop_session(botId, targetSessionId?, reason?)` | **仅 leader** | 立即停止成员正在生成的会话当前回合；省略 `targetSessionId` 时停该成员最近更新的正在生成会话；关联 running 任务同时按 canceled 收尾。不能停自己 |

同一机器人可以同时有多个 running 任务：默认各自新开会话，或从同一来源会话用
`branchFromSessionId` 建多条独立分支会话。`shared` 模式仍按写集互斥排队，`copy` 模式各任务
副本与进程隔离。用户也可以在对话菜单或会话右键点「创建分支」，复制当前会话上下文到一条新会话。

### 什么时候判为跑偏

- 改错范围、触碰禁止边界/写集，或反复做与任务目标无关的事。
- 漏掉原验收标准、没有证据、把未验证说成完成。
- 长时间无新进展、反复绕圈，或新发现足以改变任务范围（此时先停下并回报，不扩 scope）。

### 怎样注入才有用

`team_steer` 走既有 `session/inject`，只把一条上下文放进任务**当前回合**，不新开任务、
不改任务 brief。`message` 应包含：

1. 偏离的事实（引用具体范围/验收/文件）；
2. 必须恢复的原边界、验收标准；
3. 下一步做什么、什么时候回报；
4. 无法纠正时要求停下并说明阻塞。

`warning` 是正式警告，任务会话会显示「上下文注入 · leader 警告」；`hint` 显示为
「上下文注入 · leader 提示」。成功后 `TeamTask.SteerCount` 与 `LastSteerAt` 更新。
注入失败（刚刚结束/没有运行中的回合/引擎不支持）不计数，leader 用 `team_progress`
确认状态后重试；仍不纠正再 warning 或取消重派，并把问题登记为 `issue`。

## 提示词落点

- `App.teamPreamble`：每轮 leader/成员前置说明。
- 项目经理角色 instruction：`roleProjectManager`。
- `project-delivery` 技能：分派与跟踪章节。
- `leader-responsibilities` 技能：leader 的职责、权限与禁区清单（非项目经理模板的 leader 由
  `ensureLeaderRoleSkill` 在成为 leader/启动恢复时自动补齐）。
- 成员任务说明尾部：收到 leader 提示/警告后立即纠正，不当新任务、不扩范围。

## 测试

- `internal/app/team_steer_test.go`：leader 权限、running 任务警告注入与来源行、
  计数、非运行/非法 level/空消息拒绝、注入失败不计数、进度里的正文/工具/空闲/纠偏计数。
- `internal/bot/team_steer_rpc_test.go`：`team.progress` 与 `team.steer` 的 RPC 链路及
  非 leader 拒绝。
- `internal/app/team_session_stop_test.go` / `internal/bot/team_stop_session_test.go`：
  leader 停止成员会话当前回合、关联任务取消收尾、排队清理、权限与目标校验，以及
  `team.stopSession` RPC；`ada_go/platform/bridge` 的 `TestTSTeamHelperStopSession`
  守住 TS 参数 schema 与透传。
- `ada_go/platform/bridge` 的 `TestTSTeamHelperLeaderSteering`：TS 工具参数透传、缺省 level、
  空消息/非法 level 在插件侧拒绝。
- `internal/app/team_session_branch_test.go` / `internal/bot/team_assign_branch_rpc_test.go`：
  同机器人不同会话并行、同源多次分支、分支上下文深拷贝/校验与 `team.assign` 参数透传；
  `internal/ui/session_branch_ui_test.go` 守住菜单「创建分支」。
