# leader 常驻后台监听（team watch）

> 状态：已实现（2026-12-15）。
> 相关：[team-leader.md](team-leader.md)（leader 职责）、[team.md](team.md)（任务板）、
> [bot-keepalive.md](bot-keepalive.md)（keeper 的常驻循环先例）。

## 1. 它解决什么

leader 的监控原本靠人肉轮询：`team_tasks` 看状态、`team_progress` 看正文，
都要 leader 刚好想起来才发生。任务跑偏、长时间没有新进展、leader 的提示/警告被
无视，往往要等 30 分钟任务超时后才暴露——那时候纠偏已经没有意义。

本功能是宿主进程里的**常驻后台监听循环**：定期扫描运行中的项目组任务，
把一条紧凑的提醒推进 leader 会话（或按配置直接注入 `hint`/`warning`），
由 leader 自己决定继续、纠偏还是取消。

它不替代 `team_progress`/`team_steer`，而是让 leader **不必想起**去用它们。

## 2. 形态选择：为什么不做独立 OS 进程

“常驻后台监听进程”的常见实现有三种。本方案选 A，理由与替代方案如下。

| 方案 | 做法 | 结论 |
|---|---|---|
| **A. 宿主内常驻循环**（采纳） | `ada_chat` 主进程里一条 goroutine，与 `StartScheduleLoop` 同生命周期；到点 `a.apply` 上 UI 线程扫描 | 判定输入（`Teams`/`Tasks`/`Sessions`）本来就由 UI 线程独占；推送到 leader 会话、写任务计数也在同一线程；不需要 IPC、状态副本和第二份部署 |
| B. 独立 watchdog 进程 | 另起一个 exe，轮询 `state.json` 或订阅宿主 IPC | 否决：要复制或通过 IPC 读写 UI 线程独占状态；写会话必须回宿主，等于把逻辑拆成两半；还要为它增加崩溃恢复/升级/端口/权限治理 |
| C. agent 侧插件（TS/Go） | 把监听做成机器人进程里的插件 | 否决：每个机器人一个进程，看不到同组其它任务；也无法把提醒推进 leader 的会话 |
| D. 消息总线订阅 | 订阅 `sys/*`/`team/*` 事件，收到后判定 | 部分可行，但总线是“事件投递”不是“停滞判定”，仍要有一个消费者；需要 leader 常驻订阅并把判断写回会话。可作为后续把提醒广播给 UI 的补充，不替代本循环 |

结论：**常驻的是“循环”，不是第二个进程**。宿主已经是常驻进程（托盘常驻，
关窗只隐藏），监听跟着宿主生命周期走即可。如果将来出现第二个宿主（例如无桌面的
headless 服务），把 `scanTeamWatch` 的判定下沉成独立服务、两边共用同一事件契约即可；
当前阶段单独进程只会多一层故障面。

## 3. 架构

```text
cmd/ada_chat/main.go
  └─ App.StartTeamWatchLoop(App.TeamWatchConfig())   常驻循环（默认 10s）
        └─ tick → a.apply(func(){ App.watchTeamTasks(now) })
              ├─ scanTeamWatch(now, cfg)   只读：选出“值得提醒”的任务
              │     ├─ App.Tasks / Teams / Sessions（UI 线程独占）
              │     └─ TeamTaskProgress（正文、最近工具、空闲、纠偏次数）
              └─ applyTeamWatchAlerts      写：投递提醒 + 记计数
                    ├─ deliverContext(leaderSession, text, "leader 监听")
                    └─ 可选 TeamTaskSteer（自动 hint/warning）
```

关键约束：

- 扫描是**只读**的（`ScanTeamWatch` 可在测试里直接调用），投递与计数才写状态；
  两者分开，测试不需要起定时器。
- 所有写状态都在 `a.apply`（UI 线程）里做，与定时任务、任务派发共用同一套并发约束。
- 关闭与重载：设置保存调用 `App.ReloadTeamWatchLoop`（先停旧循环再起新循环）；
  `main` 退出时调用 `App.StopTeamWatchLoop`；循环不跨进程。

## 4. 判定信号（首个版本）

只认四类信号，全部来自已有数据，不新增埋点：

| 原因码 | 判据 | 默认阈值 |
|---|---|---|
| `idle` | 任务会话距最近活动 ≥ `IdleAlert` | 3 分钟 |
| `long` | 任务运行时长 ≥ `LongAlert`（任务上限是 30 分钟） | 20 分钟 |
| `steer-ignored` | `SteerCount>0`，`now-LastSteerAt ≥ max(Cooldown,2m)`，且任务会话 `Updated` 不晚于 `LastSteerAt` | 10 分钟 |
| `tool-failures` | 最近 5 个工具里失败 ≥ 2 个 | 固定 |

`steer-ignored` 的语义是“leader 已经说过一次，成员既没纠正也没继续动”，
而不是“任务总时长太长”——后者交给 `long` 与 30 分钟超时。

## 5. 阈值与开关

**设置页入口：左下角用户区 → 常规设置 → leader 监听。** 可改「启用监听」、无活动提醒、
长任务提醒、同一任务冷却和每任务每小时提醒上限；点击保存后立即重启监听循环，**不需要重启应用**。
设置写入 `Prefs` 的 `teamWatch*` 字段，下次启动继续沿用。

要近似每 5 分钟提醒一次：长任务提醒设 5、同一任务冷却设 5、每任务每小时提醒上限设 12；
如果不想更早收到空闲提醒，把无活动提醒调大（如 1440）。这仍然是条件提醒，并不是
“每 5 分钟无条件心跳汇报”；`interval` 扫描周期仍是 10 秒，不能拿它当汇报间隔。上限按
**任务**分别计数：多个下属同时运行会各有自己的额度，一个任务达到上限不会把其它任务的
提醒一起挡掉。

宿主进程环境变量（`App.TeamWatchConfigFromPrefs` / `App.TeamWatchConfig`，设置页与
环境变量合并）。**环境变量显式设置的单项优先于设置页对应值**，未设置的项才用设置页偏好：

| 变量 | 默认 | 设置页对应项 | 说明 |
|---|---|---|---|
| `ADA_TEAM_WATCH` | 开 | 启用监听 | `off`/`0`/`false` 关闭监听 |
| `ADA_TEAM_WATCH_INTERVAL` | `10s` | 无（固定） | 扫描周期 |
| `ADA_TEAM_WATCH_IDLE` | `3m` | 无活动提醒(分钟) | 空闲提醒阈值 |
| `ADA_TEAM_WATCH_LONG` | `20m` | 长任务提醒(分钟) | 长任务提醒阈值 |
| `ADA_TEAM_WATCH_COOLDOWN` | `10m` | 同一任务冷却(分钟) | 同一任务冷却 |
| `ADA_TEAM_WATCH_MAX_PER_HOUR` | `6` | 每任务每小时提醒上限(条) | 同一任务每小时配额（每个任务独立计数） |
| `ADA_TEAM_WATCH_STEER` | 空（只提醒） | 无 | `hint`/`warning` 开启自动纠偏 |

自动纠偏每个任务最多 `MaxAutoSteers`（默认 2）次；用尽后同一条提醒退化为普通提醒，
不会无限替 leader 决定。

## 6. 投递与节流

- **投递目标**：任务的 `OriginSessionID`（`team_assign wait:false` 时记录）；缺省回退到
  该 leader 最近一条普通会话。任务会话（`TaskID != 0`）与归档会话不推。
- **投递方式**：复用 `deliverContext`——leader 有在途回合就注入当前回合（来源标签
  「leader 监听」，界面显示为“上下文注入 · leader 监听”）；空闲则作为一条新消息
  启动下一轮，正文自带「【项目组任务 #N 后台监听】」与“宿主后台监听自动推送”标识，
  避免被误认成用户消息。
- **同一任务冷却**：`LastWatchAt` 落盘，冷却内不再推；重启也不会立刻重复轰炸。
- **按任务独立配额**：内存里为每个任务记录最近一小时的投递（重启清零）；同一任务达到上限
  只会暂停该任务的提醒，不会挤掉其它下属的配额，避免一个卡住的任务把会话刷爆。
- **正文**：状态（已运行/空闲/成员/纠偏次数）、原因、最新正文 420 字、
  最近工具、建议动作、以及“宿主自动推送，不是用户消息”的声明；整条 ≤ 1200 字。

## 7. 持久化与可见性

- `TeamTask` 新增 `watchCount` / `lastWatchAt` / `lastWatchReason`，随 `state.json`
  持久化。
- `team_progress` 返回同样字段，`team-helper` 会显示“宿主后台监听已推送 N 次”，
  leader 能看出这条任务此前已被提醒过。
- 提醒本身作为会话消息/上下文行留在 leader 会话里，可回看、可审计。

### 7.1 桌面浮窗

对话页右上角有内置桌面插件 `team-watch-panel`（`chat.overlay.top_right` 槽位，
能力 `host.watch.get`，事件 `watch`）。当前会话属于有 leader 的项目组时显示：

- 已关闭：设置页关掉「启用监听」，或 `ADA_TEAM_WATCH=off` 等导致监听循环关闭；
- 运行中 · 监听 N 个任务：循环开启，且该组有 N 个 running 任务；
- 运行中 · 待命：循环开启，但该组暂无 running 任务。

展开后显示接收提醒的 leader、长任务/无活动阈值、冷却、扫描周期、每任务每小时配额、累计
已投递的提醒次数与自动纠偏策略；设置保存重载配置后，浮窗上的阈值也随 `watch` 事件立即刷新。
它只读，不触发或取消监听；数据来自宿主快照，每条提醒投递或任务状态改变都会广播
`watch` 事件刷新。细节见 [status-panels.md](status-panels.md)。

## 8. 边界与已知限制

1. **不自动取消/重派**：监听只给证据与建议，是否取消、重派、改派仍由 leader 决定。
   自动 `steer` 也必须显式配置（默认关）。
2. **判定是启发式**：空闲≠卡死（长工具执行也可能没有消息）；因此提醒文案写
   “可能仍在生成”，并要求 leader 用 `team_progress` 核对。
3. **每任务配额在内存**：宿主重启后清零；任务级冷却已落盘，所以不会因为重启
   在短时间内重复推送同一个任务。
4. **只在桌面宿主内运行**：headless/CLI 没有这个循环；如果将来需要，按 §2 的方案
   把判定下沉成服务，不要在 agent 进程里复制一份。
5. **不替代消息总线**：监听提醒不进 `sys/*` 主题；需要 UI 侧观察时，后续可增加一条
   只读广播事件，而不是让监听去写总线。

## 9. 测试

| 用例 | 覆盖 |
|---|---|
| `app.TestTeamWatchIdleAlertDelivered` | 空闲提醒 → 推进 leader 会话 → 记计数 → 冷却期不重复 |
| `app.TestTeamWatchSteerIgnored` | 纠偏后仍无新进展的识别 |
| `app.TestTeamWatchTaskQuota` | 每任务每小时配额独立，一个任务用满不挡另一个任务 |
| `app.TestTeamWatchDisabledScan` | `ADA_TEAM_WATCH=off` 语义 |
| `app.TestTeamWatchAutoSteer` | 自动 warning 注入任务会话、次数上限后退化提醒 |
| `app.TestTeamWatchConfigFromEnv` | 环境变量解析 |
| `app.TestTeamWatchConfigFromPrefs` | 设置页偏好与环境变量的合并优先级 |
| `app.TestReloadTeamWatchLoop` | 保存后旧循环停止、新配置即时生效 |
| `ui.TestSettingsTeamWatchFieldsSaveAndReload` | 设置页字段保存并立即重载监听循环 |
| `ui.TestSettingsTeamWatchRejectsOutOfRange` | 非法阈值保持设置弹窗并在字段上报错 |
| `ui.TestSettingsTeamWatchDisableTakesEffect` | 关闭监听保存后立即停用 |

```powershell
go test ./internal/app -run TestTeamWatch -v
```

## 9.1 配套技能

项目经理（项目组 leader）模板内置技能 `leader-watch`（“后台监听提醒处理”），
告诉模型收到提醒后先 `team_progress` 核验、再决定继续/`team_steer`/取消重派，
以及不要因为一条 idle 提醒就直接取消。技能随角色模板装进机器人私有技能目录；
应用升级时 `ensureTemplateSkills` 会给已有的内置角色机器人补装缺失的技能
（不改用户已改过的 SKILL.md）。

## 10. 下一步

1. 按项目组配置安静时段/阈值（现在只有进程级环境变量）。
2. 若出现第二个宿主，把 `scanTeamWatch` 下沉为独立服务，桌面与 headless 共用判定。
