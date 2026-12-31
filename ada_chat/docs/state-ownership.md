# 状态所有权定版与崩溃对账（重构 2）

桌面宿主有五类持久状态。重构 2 把「谁是真相、谁可重建」定版，
统一信箱批 1 再补传输真相一类、批 2 用户发送入队先行、批 3 子代理事件入队与 idle 消费轮、
批 4 steer/continue/stop 指令入队与 per-child 串行消费时寻址、
批 5 收尾整删旧队列/等待/直投路径，
并在启动时跨存储对账：崩溃在任一写入点，重启后不静默丢数据、
不复活已删数据、修复明示。实现在 `internal/app/state_reconcile.go`
（对账）、`run_log.go`（控制面日志）、`state.go`（投影）、
`task_workbench.go`（工作台）、`memory_blocks.go`（记忆块）。

## 定版：四类状态的所有权

| 状态 | 位置 | 所有权 | 崩溃后 |
|---|---|---|---|
| **统一信箱** | 家目录 `bots/<id>/mailbox.jsonl` | **传输真相**：一条消息（用户发送/排队/子代理计划·完成·失败/steer/续聊/停止/需拍板与答复/bus inbox/机器人等待/系统通知）受理了没有、送达了没有，以信箱为准；逻辑按去向分主会话/子会话/用户三队列，物理一条 append-only 日志。结论全文不进信封（只留首句+`reportRef` 指回子会话卡片） | 入队 fsync 才受理、状态迁移 append 事件不改写旧行、半行容忍；`InboxEntry`/`UserSent` 是信封投影，主队列信封本身是待消费批（`PendingContext` 投影批 3 整删），崩溃后按信箱重放/回收（见下） |
| **run 日志** | 家目录 `bots/<id>/runs/session-<会话 id>.jsonl` | **控制面真相**：一轮的开始/模式/契约、契约修订（`brief/amended`，批 G）、checkpoint、工具副作用完成（幂等键）、审批/提问决定、产物、汇报快照、结局 | append-only、每组事件一次 fsync（批4 批量化，返回前整组落盘）、半行容忍；对账以它为准修复投影 |
| **state.json** | 配置目录 `ada_chat/state.json`（+`.bak`） | **投影**：机器人/会话/消息/汇报/任务/收件箱的展示快照，整份原子写（tmp+fsync+rename+目录 fsync） | 可按 run 日志修复；主文件损坏回退 `.bak` 再对账补齐备份之后轮次；`nextId` 是 id 高水位永不回退 |
| **workbench** | 家目录 `data/tasks/session-<id>/{plan,notes,errors,deliverable}.md` | **可丢弃重建**的工作记忆：plan 快照与 deliverable 宿主核对段可按契约+plan+汇报重建；notes/errors 是模型过程笔记，真相只在文件本身 | 整目录被删可重建宿主段；notes/errors 只能重建空壳并明示笔记已丢；已有模型内容永不覆盖 |
| **记忆块** | `SOUL.md`（persona）+ `data/memory/{user,project-<哈希>,task}.md` | **常驻真相**：文件本身为准，有界整块注入 | 对账只读核对、永不拿投影覆盖；只修 task 块 `current-task` 指针（指向已删会话时清指针条目并明示，其它条目原样） |

模型可见历史不在此列：机器人进程内 session-jsonl（工作区
`.ada/sessions/`）是它自己的 append-only 日志，宿主不复制。

## 写入顺序即崩溃语义

一轮的写入点顺序（`beginTurn` → `TurnFinalizer`，重构 1 的单点
生命周期）：

1. **投影落盘**：用户消息 + assistant 占位 + 任务契约进 state.json，
   id 高水位随之推进；
2. **preamble 副作用**：workbench 建四文件/plan 快照、task 记忆块
   `current-task` 指针；
3. **run/start**：含模式/是否摘要轮/契约快照/目标/用户原话（限长）；
4. **执行中**：`step/checkpoint`、`tool/start|done`（写入带幂等键）、
   `subagent/*`、`decision`、`brief/amended`（契约 append-only 修订，
   批 G：重放折回契约真相，对账以日志修订为准修复投影），每条
   fsync；plan 更新同步 workbench plan.md 并落投影；
5. **汇报拼装**：契约核对追加进 deliverable.md、task 块进度刷新；
6. **run/report 快照**：汇报全文 + 最终正文（限长 32K runes，超限
   截断明示）+ 结局（done/failed/stopped/interrupted）；
7. **artifact** 事件逐条；8. **run/end**（或 run/interrupted）；
9. **投影落盘**（收尾版）；10. 任务收尾/收件箱/排队排空。

任一写入点崩溃，重启对账按「已落盘的最靠后事实」修复：

- 崩在 1–3 之间：投影有流式占位、日志缺席 → 合成中断断点
  （补 run/start+interrupted）挂恢复提示；
- 崩在 3–5：中断轮次，挂恢复提示、补汇报、已完成写入幂等跳过；
- 崩在 6–8：汇报快照在而 run/end 缺席 → 结局以快照为准，
  补记 run/end，成功轮次不误判中断；
- 崩在 8–9：run/end 在而投影陈旧 → 正文/汇报按快照恢复，
  **成功轮次重启不丢汇报**；
- 崩在 9–10：投影已是收尾版，无额外修复。

## 启动对账（reconcileState）

输入：投影来源（main/bak/legacy/fresh/none）、投影 id 高水位、
「落盘时还在流式」的消息集。扫描家目录全部 `runs/*.jsonl` 后逐轮：

- **孤儿 run**（日志有、投影没有）：runID 高于投影高水位 =
  投影没来得及落盘的崩溃孤儿，物化回会话（会话也不在就新建，
  无主会话则为主会话否则旁聊；用户原话/契约/模式从 run/start
  快照恢复），中断的可一键恢复、已结束的带汇报可见。
  runID 不高于高水位或有 `run/tombstone` 墓碑 = 用户已删/已
  压缩/已重新生成，**不复活**（只计数留档）。机器人不在投影里
  的孤儿无法物化，明示目标与日志路径，不编造机器人。
  删消息/会话/机器人、重新生成截断旧轮次时落墓碑事件，日志
  本身保留不删。
- **投影修复**：已结束轮次正文/汇报以 run/report 快照为准；
  旧日志无快照时按残存投影+日志产物/已完成写入重建汇报，
  风险段明示可能不完整，正文确实没落盘时明示无法恢复不编造。
  中断轮次补 run/interrupted、挂恢复提示、补汇报。摘要轮
  done 快照补应用压缩（原文可在摘要卡查看），中断落失败卡
  不挂断点恢复。
- **收件箱标记**：本轮收件箱里程碑标记已汇报/过期，不重复通知。
- **workbench 重建**：受对账触及的会话与 task 记忆块指针指向
  的会话，补四文件、重写 plan、回填 deliverable 核对段
  （按消息 id 标记去重）；目录本不存在是新建，目录在而
  notes/errors 缺失（或指针证明曾存在而整目录没了）明示
  笔记已丢。
- **记忆块核对**：只读；块文件读不出明示且文件保留未动；
  task 指针失效清指针条目并明示一次。
- **用户发送入队先行**（批 2，`mailbox_send.go`）：主输入
  `Send`/排队 `Enqueue`/任务弹窗 steer·续聊统一组信封入队
  fsync 受理→投影用户气泡（routeNote 已排入）→同步消费者
  claim 后按消费时状态决定插话注入/steer/续聊/等结果排队/
  直答/新一轮/排队（路由判定移消费者，chip 只预览）；送达
  ack 已送达、锚轮收尾/续聊回复标已读，气泡去向同步；明
  确未送达同一信封同一气泡自动改道，送达不明/显式目标失
  败标 dead 气泡明示，输入框上方队列条分类计数（待消费
  用户/完成/失败/计划/需拍板/通知）点开明细，未消费可撤
  回、dead 可重试（新信封旧 dead retire）/改道主会话。旧
  发送后落记录路径（recordUserSent）与 fallbackRouteSend
  已整删。批 4 指令侧见文末「指令入队与消费时寻址」。
- **信箱对账**（批 1，`mailbox_reconcile.go`，随
  reconcileState 在 run 对账后跑）：claimed 未 ack 回收回
  pending 重投（上一 boot 立即回收、同 boot 超时回收，
  dedupeKey 幂等不重报）；信封在而投影缺失逐件重放
  （收件箱条目 acked 重放为已汇报不重复开消费轮、主队列
  待消费 note 本身保留不重放投影、排队用户消息补回队列+
  气泡，已变真气泡的 ack 收尾不重发）；run 日志有
  subagent 终态而信箱无对应消息且卡片不在/仍 running
  （完成回送丢失）合成补发收件箱+主队列 note，卡片已
  终态的历史轮次不补、墓碑不复活；已删
  会话的主/子队列信封标 dead，用户队列孤儿通知保留，
  机器人已删其信箱全部标 dead。消费语义 at-least-once +
  dedupeKey 入队去重；优先级道用户/需拍板 > 完成/失败 >
  计划/进度，道内 FIFO，进度 coalesce 只留最新、超限丢
  最旧计数（`MailboxStats`），用户/完成/需拍板永不丢；
  插件沿用收件箱既有配额。信箱是唯一队列：未恢复的 App
  用内存信箱（同一信封/claim/ack 语义，不落盘不读盘），
  restore 后激活落盘+对账；写失败不阻断（不硬闸不停轮）。
- **信箱压实与索引**（卡顿修复批 3，`mailbox_compact.go`）：
  pending/claimed 增量索引+分类计数随事件单点维护，帧
  wake/侧栏/队列视图判定只认计数与 pending 索引，无
  pending 零成本；延后子会话指令帧 wake 退避、事件 wake
  立即重试。日志启动超阈值（8MB/2 万行）压实：pending/
  claimed 全留、acked/dead 留近 7 天墓碑保 dedupe（窗外
  同键重投按新受理）、dead 可重试用户发送不论年龄留；
  tmp 写满 fsync→旧日志改名 `mailbox.jsonl.bak`（留一
  份）→tmp 改名主日志，崩溃任一点 pending 不丢、dead
  不复活，主日志缺失认 `.bak`/`.tmp` 恢复并重写；新日
  志首行 compact meta 保 seq 高水位 id 不复用。运行期
  内存同谓词淘汰过期终态，压实/淘汰失败只记日志退化。
- **帧节奏与批量落盘**（卡顿修复批 4）：六条 1 秒 tick
  链（状态条/任务页/任务弹窗/轮次详情/会话弹窗/审批）
  合并为一条全局 tick，只推变化桥；流式 delta 75ms
  攒批合并落账（工具/收尾/停止前先 flush，顺序与正文
  完整不变）；state 投影 UI 线程只深拷贝快照、marshal+
  写盘后台化，合并窗口 200ms→1s、`.bak` 备份节流至多
  每分钟一次（SaveState 强制）；run 日志工具 event+
  checkpoint、收尾 report+artifact+end 同批一次 fsync，
  信箱入队+coalesce/背压/ack+retire/queue+release/
  清队列同批一次 fsync——受理/claim/ack 返回前 fsync
  语义不降级；仅 route 去向文案延后 500ms 合并 fsync
  （进程强杀不丢，断电窗口内至多回退上一去向）。
- **id 高水位**：越过全部日志 id（孤儿/已删都算），id 永不
  复用、不与旧轮次撞号。

修复结果汇总成一条启动明示（toast + 日志），修复后的投影立即
落盘，二次重启对账无事可做（幂等）。首次运行（无 state、无
日志）静默，不误报损坏。全程不恢复硬闸、不停轮：对账只修
投影与挂提示，任一步失败记进明示，会话与日志都保留。

## 崩溃注入矩阵（验收）

`internal/app/state_reconcile_test.go` 的 `TestCrashMatrix*`
逐写入点模拟杀进程（丢弃 App、只留落盘文件，必要时把
state.json 回滚到崩溃前版本）后重启断言：

投影在日志缺席合成断点、孤儿物化（已有会话/孤儿会话/无主
孤儿）、checkpoint 中途中断+二次重启幂等、deliverable 已写
未落快照不重复追加、汇报快照无 end 按快照结局、run/end 后
投影陈旧（done/failed/stopped 三结局）、收尾投影已落无修复、
主文件损坏+.bak 旧投影补孤儿、主备双损坏孤儿明示、`.tmp`
半截残留忽略、workbench 整目录删除重建+笔记明示、记忆块
常驻注入且不进 state、删会话/删消息墓碑与旧删除高水位不
复活、id 高水位不回退、摘要 done 补应用/中断失败卡、旧日志无
快照重建汇报、首启
静默、task 指针失效只明示一次。信箱侧在
`internal/app/mailbox_test.go`：入队后/claim 后/ack 前崩溃
重启三投影重放不丢不重报、run 日志终态合成补发只补一次、
已删会话 dead 与孤儿保留、去重/coalesce/优先级/背压。
批 2 发送侧在 `internal/app/mailbox_send_test.go`：入队瞬
间气泡可见、routeNote 已排入→已送达→已读、队列条分类/
撤回/dead 重试改道、入队后投影前/claim 后已投递/排队已
排空 ack 前/ack 后投影前/dead 后投影前崩溃不丢不重报。
批 4 指令侧在 `internal/app/mailbox_child_test.go`：寻址
处置表、per-child 串行/跨 child 并行、并发续聊串行与延
后 wake、stop 优先清队与 stop 后新发、pending/claimed
重启自动投递不丢不重报。批 5 收尾在
`internal/app/mailbox_queue_test.go`：旧队列字段迁移去
重、等待信封重启唤醒不重报、bus inbox 落信封忙排队
drain ack、五批全链（用户排队+系统信封 claim 后崩溃）
对账回收排空不丢不重报；idle 消费轮与 steer 指令链的
崩溃注入由批 3/4 测试覆盖。

## 边界（明示）

- 汇报快照正文限长 32K runes：超长正文崩溃恢复时截断明示，
  完整正文正本仍是没崩溃时的 state 投影。快照含汇报与正文，
  落在家目录 `runs/`（不进模型 fs 白名单，与 state.json 同为
  本机私有数据）；工具原始参数仍不进日志，只记幂等键哈希。
- 旧版本 run 日志没有模式/契约/汇报快照字段：孤儿按目标
  推断模式、无契约明示退化；已结束轮次汇报重建可能不完整，
  风险段明示。
- workbench notes/errors 与记忆块文件本身被删/损坏时内容
  无法从其它真相存储恢复：重建空壳/保留文件并明示，不假装。
- 对账只在启动跑一次；运行中机器人进程被杀走既有
  markRunInterrupted 立即挂恢复，不等重启。
- 真实 Windows 断电/强杀、真实窗口 toast 与恢复横幅手感
  未在本批验证（无头测试模拟的是文件层崩溃点）。

- **子代理事件与三档获取**（批 3，`mailbox_consume.go`）：
  subagent plan/done/failed 写信箱，plan coalesce 只留最新，
  done/failed 永不丢且 dedupeKey 入队去重，载荷带结论首句+
  核对摘要+`reportRef` 指回全文。主代理①轮次边界 claim
  主队列待消费批拼 preamble，preamble 被取走且发送成功收尾
  才 ack，失败/未取走 release；②运行中用户插话与子代理
  计划经 `InsertContext` 步边界注入，注入成功 ack、失败
  release；③主会话 idle 且有完成/失败/需拍板/阻塞类消息时
  宿主开消费轮真读真核对真汇报，取代旧 `FlushInbox` 拼假
  assistant 消息（旧口径「完成不自动开新轮」被 idle 消费轮
  取代，这是批 3 设计意图）。计划/产出/成本/插件里程碑不
  单独唤醒，只搭车消费轮或轮次边界；无新结果不唤醒。合并
  窗口/静默时段/通知关闭沿用收件箱 Prefs，频率上限沿用
  总线 auto 开轮限额（每机器人/宿主每分钟），超限只攒不丢。
  消费轮纪律：核对/汇报/下一步，不重做、不重复派发、需拍板
  不代替用户决定；弱模型靠纪律+合并窗口，不硬闸不停轮。
  `PendingContext`/`PendingContextTaken` 字段与平行逻辑整删，
  存量 state 旧字段兼容读入后迁入信箱（与已有信封按文本
  多重集去重），新 state 不再写旧字段；徽标/已读投影保持
  （已汇报不等于已读）。

- **指令入队与消费时寻址**（批 4，`mailbox_child.go`）：
  steer/continue/stop 指令信封入子会话队列，发送点只入队
  受理+气泡投影（已排入），不再同步 RPC 直连寻址，句柄
  撞号/刚结束/进程重启不再让发送当场失败（EINVAL 从根
  上消除；旧同步 steer/continue 直连路径与入队即 ack 的
  stop 记录整删，注册表投递接口保留为消费者内部实现）。
  per-child 串行消费者按 child 串行 claim（同 child FIFO、
  不同 child 并行），消费时按目标终态解析：运行中 steer
  注入、已结束自动转 continue 续派（气泡明示）、目标不
  存在/无子会话 id dead+气泡队列条明示可重试改道、会话
  已删 dead、stop 已结束 ack 无需停止、送达不明 dead 未
  确认不自动重发；通用路由转入明确未送达自动改道主会话
  排队/新一轮+人话提示。任务弹窗续聊互斥整删（继续入口
  阻塞、弹窗 parent-running、续聊主轮/同 child 拒绝），
  并发续聊靠队列串行+运行中转注入/延后。stop 优先跳队，
  此前排队指令 dead 明示被停止取代，stop 后新发按序消费。
  routeNote 已排入→已送达→已读随消费迁移；pending 指令
  重启对账后消费者自动投递，claimed 未 ack 回收重投、已
  投递标记 ack 幂等。同步 subagent、审批门禁、
  declare_short_task 不变，不硬闸不停轮。

- **收尾整删旧路径**（批 5，`mailbox_queue.go`/`wake.go`/
  `bus.go`）：`Session.Queue/QueueTags/QueueTaskIDs/
  QueueSentIDs` 平行数组整删，待发送队列就是信箱里
  pending+`Payload.Queued` 的信封（依赖绑定 `TaskKey`、
  等待绑定 `WaitEnvID`、气泡按 `MailboxID` 对齐），
  drain/撤回/改道插话/停止清队列全走 claim/ack/dead；
  存量 state 旧队列字段兼容读入迁入信箱（用户条目认气
  泡 `MailboxID` 去重、系统条目认同文多重集去重，新
  state 不写旧字段，与批 3 `PendingContext` 同口径）。
  `BotWait` 内存登记表整删：`bot_send await` 登记为发起
  方信箱 `bot.wait` 订阅信封（目标轮次 bind 事件落信
  封、期限 `ExpiresAt`），目标完成/超时扫描信封 claim+
  ack 后唤醒，重启不失；`BotWait` 类型只剩投影视图。
  bus inbox 直投整删：总线保留 pub/sub topic 匹配与
  pull/digest 队列、配额/限流在入队侧（`AllowAuto` 开
  轮限额、broker 队列配额不变），inbox 投递写目标机器
  人信箱 `kind=bus.inbox`、topic auto/digest 写系统信
  封，消费者 claim 后注入/排队/开新一轮 ack。
  `deliverContext`/系统排队盘点全入信箱：机器人完成/任
  务结果/主动唤醒、`bot_send`、定时、外部入口统一组信
  封消费者投递。不能入信箱的只剩同步语义本身并明示理
  由：`InsertContext` 步边界注入（消费者内部实现，信封
  在外层 claim/ack）、统一继续直发与旁聊结论注入（同步送达
  确认、失败当场返回调用方；
  旁聊结论空闲时本就入主队列 note）、同步 subagent、审
  批门禁、declare_short_task——均非队列路径，口径不变。
