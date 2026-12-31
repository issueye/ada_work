# 功能清单

> 盘点日期：2026-12-24，基线提交 `33e7f49`，稳定版 `0.3.0`、移动端 `0.4.2`。
> 口径：以代码、契约与根 `CHANGELOG.md` 为证据，不抄愿景。
> **可用**＝代码+测试/文档齐备；**部分**＝能用但有明确边界或依赖宿主；
> **未完成**＝只有骨架/计划；**已放弃**＝已删除或 ADR 明确不做。
> 「可用」不等于本轮真机实测通过；真实窗口/真机路径仍需实测确认。
>
> 共 **107 项**：可用 53、部分 42、未完成 5、已放弃 7。（2026-12-28 前端插件 mygo-tsx 重构批4 同步 §4/§8 行）

## 1. 对话与模型

| 功能 | 模块 | 状态 | 证据 | 说明 |
| --- | --- | --- | --- | --- |
| Agent 主循环 | ada_go | 可用 | `ada_go/plugins/core/agent-loop/` | 多步工具循环、流式事件、无步数上限；同类失败只在错误结果附换策略提示,不熔断/不短路/不停轮；空正文留【未完成】兜底,完成核对小结由插件经 turn-finalize 附加(只明示不打回) |
| 并行工具调用 | ada_go | 可用 | `ada_go/plugins/core/agent-loop/` | 同一步并发（默认上限 4），结果按序写回 |
| 上下文自动压缩 | ada_go | 部分 | `ada_go/plugins/core/compaction-basic/` | 达窗口 80% 自动摘要；摘要质量评估未做 |
| 系统提示组装与工作区注入 | ada_go | 可用 | `ada_go/plugins/core/system-prompt/`、`policy/context-inject/` | 分段预算裁剪（AGENTS.md 优先占预算，截断/未注入/超发现上限点名明示，清单只报实际注入），AGENTS.md 默认只识别根目录、子目录发现显式 `discoverAgents:"nested"` 开启（旧 `true` 视为 nested），优先级明示/注入文件清单上报界面，清单签名缓存避免每轮重扫重读，注入不落会话、头部按会话冻结保缓存 |
| 会话级计划 plan | ada_go | 可用 | `ada_go/plugins/core/plan/`、`seam/plan/` | 模型维护计划，最新计划注入请求尾部 |
| LLM OpenAI 兼容 provider | ada_go | 可用 | `ada_go/plugins/provider/llm-openai/` | 流式、工具、推理、图片、缓存用量；无 Anthropic 原生 |
| 工具参数 JSON 修复 | ada_go | 可用 | `ada_go/plugins/provider/llm-openai/tool_args.go` | 截断参数不中断整轮、不执行残缺写入（未发布段） |
| LLM 回放/重试 | ada_go | 可用 | `provider/llm-replay/`、`policy/llm-retry/` | 脚本模型供 CI；可重试错误退避，已出增量不重试 |
| 供应商切换 | ada_go | 部分 | `ada_go/platform/host/cli/cli.go` | 仅 openai/replay 两档，靠宿主 env 注入 |
| 桌面流式对话渲染 | ada_chat | 可用 | `ada_chat/internal/ui/chat.go` | Markdown/思考/工具按序渲染，过程自动折叠 |
| Mermaid 图表 | ada_chat | 可用 | `ada_chat/internal/ui/mermaid.go` | 原生绘制，失败回退代码块 |
| 图片输入与工具图片 | ada_chat | 可用 | `ada_chat/internal/ui/composer.go`、`images.go` | 粘贴/选图，工具图进对应卡片可预览；位图 LRU(128条/64MB)+负缓存30s+大图异步解码占位(批5) |
| 统一信箱 | ada_chat | 可用 | `ada_chat/internal/app/mailbox.go`、`mailbox_send.go`、`mailbox_consume.go`、`mailbox_child.go`、`mailbox_queue.go` | 五批落地：信封+日志+投影、用户发送入队先行、子代理事件+idle 消费轮、steer/continue/stop per-child 串行消费时寻址、收尾整删旧队列/BotWait 内存登记/bus inbox 直投；崩溃对账 claimed 回收不丢不重报；卡顿修复批 3 pending 索引/增量计数帧零扫描、日志压实（7 天墓碑+.bak）与内存淘汰 |
| 输入队列/插入/停止 | ada_chat | 可用 | `ada_chat/internal/ui/composer.go`、`ada_chat/internal/app/mailbox_queue.go` | 统一信箱 Queued 信封排队（旧 Session.Queue 平行数组批 5 整删）、改道插话 claim 注入、撤回 dead、停止清队列 dead；队列条分类计数/明细 |
| 请求失败自动重试 | ada_chat | 可用 | `ada_chat/docs/auto-retry.md` | 同会话最多 3 次 |
| 移动富消息渲染 | ada_mobile | 可用 | `ada_mobile/chat.go`、`view_chat.go` | 思考/工具/图片/计划/用量分块，过程折叠 |
| 移动文字输入 | ada_mobile | 部分 | `ada_mobile/view_chat.go` | 仅文字；选图/拍照/语音未接入 |

## 2. 工具与执行

| 功能 | 模块 | 状态 | 证据 | 说明 |
| --- | --- | --- | --- | --- |
| 文件工具 | ada_go | 可用 | `ada_go/plugins/tool/text-helper/`、`provider/fs-local/` | 虚拟路径、原子写、read-before-edit；read_file 按行读、edit_file CRLF/LF 自动归一；search 仅字面量 |
| run_shell | ada_go | 可用 | `ada_go/plugins/tool/shell-helper/`、`provider/shell-local/` | PowerShell/sh、超时杀进程组、输出上限 |
| 交互式 shell 会话 | ada_go | 部分 | `ada_go/plugins/seam/shell/` | seam 双向 stdio，非模型直达工具 |
| 后台任务 | ada_go | 部分 | `ada_go/plugins/tool/background-helper/` | 完成自动注入；状态仅内存，重启即丢 |
| git 只读三件套 | ada_go | 部分 | `ada_go/plugins/tool/git-helper/` | 经 shell 调系统 git；go-git 迁移未落地 |
| HTTP 请求与搜索 | ada_go | 部分 | `ada_go/plugins/tool/http-helper/` | 无浏览器自动化；网络不经 seam/caps/审批（ADR 0011/0012） |
| 图片工具 | ada_go | 可用 | `ada_go/plugins/tool/img-helper/` | 读图送模型、裁剪旋转缩放；仅 PNG/JPEG/GIF |
| MCP 客户端 | ada_go | 部分 | `ada_go/plugins/tool/mcp-client/` | stdio+Streamable HTTP；resources/prompts 未做 |
| 提问/确认/通知工具 | ada_go | 可用 | `ada_go/plugins/tool/ask-helper/` | 多题表单；无通道明确拒绝 |
| A2UI 声明式界面 | ada_go+ada_chat | 部分 | `ada_go/plugins/tool/a2ui-helper/`、`ada_go/docs/a2ui.md` | A2UI v1.0 MVP：Basic catalog 14/18 组件+Chart 扩展(bar/line/pie/donut)、函数白名单 7+@index、主对话内联渲染等 action 回送；增量 patch/函数互调/Video 等 4 组件未覆盖，无桌面宿主明确拒绝，真机未验；批5细粒度绑定(reactive per-key信号+每组件Dynamic段，倒计时/每键只重建相关段，图表不反复重建) |
| 技能列举/脚手架 | ada_go | 可用 | `ada_go/plugins/tool/skill-helper/` | 只读 SKILL.md，不执行技能脚本 |
| 模型自助生成 TS 插件 | ada_go | 部分 | `ada_go/plugins/tool/plugin-helper/`、`ada_go/examples/fullstack-check/`、`ada_go/platform/check/` | plugin_scaffold 四形态(tool/fullstack/ui/assets)+等级落点、ada check 单目录最小 preset+冒烟、全栈示例与技能配方；批 F 强制先 scaffold（删手写退路、规范 v2 标识）、误放目录落点诊断（plugin_list/桌面列表/check 警告）、preset 拒绝误放引用；批 G1 plugin_activate 动态装配（机器人进程内 adopt/热重载回滚、下一轮可见、bus 激活通知、目录在扫描层即重启持久化不写 preset）；批 G2 consent 记录（pending 落盘机器人 data 目录、同意后再次激活续跑、拒绝持久化、启动 gate 防重启绕过）；批 G3 桌面动态发现（宿主识别激活/待同意通知重扫挂载面板+重新 hello 刷新明细、consent 行内确认读文件展示、pending/rejected 面板挡板、目录删除动态移除、手动刷新、supervisor 显式注入 consent 文件）；批 G4 技能/docs/工具文案/系统提示旧口径清理（删「重启生效」必需步、面板改激活通知自动重扫、Reloader 标记改已生产接线未冻结）+全链集成复跑；批 H 创作文档审计收尾（A40/B60 缺口补全：技能操作手册+host-methods/preset 参考、docs 新建 plugin-api-reference、触发描述与系统提示可发现性、对外 API 文档覆盖率门禁、纸面演练残留修复、审计附录 ada_go/docs/plugin-docs-audit.md；host.* 与事件名无登记表未纳入门禁）；Go 插件需重编译；真实 Windows 窗口面板动态出现/窄窗/弱模型新会话复测未验 |
| 定时任务工具 | ada_go | 部分 | `ada_go/plugins/tool/schedule-helper/` | 只维护清单，执行靠桌面宿主轮询 |
| PTY 多会话终端 | plugins/ada_kako | 可用 | `plugins/ada_kako/engine/terminal.go` | 真实 ConPTY/Unix PTY、回放、独立 ada_pty 进程 |
| SSH 终端 | plugins/ada_kako | 部分 | `plugins/ada_kako/engine/ssh.go` | 仅密码认证；主机密钥未校验（无 known_hosts） |
| SFTP 浏览/文本读写 | plugins/ada_kako | 部分 | `plugins/ada_kako/engine/ssh.go` | 1MiB 上限；无二进制传输/删除/重命名 |
| 电脑操作（私有桌面） | plugins/computer_use | 部分 | `plugins/computer_use/virtual_windows.go` | Windows 私有 Desktop 隔离；手动接管锁（机器人写操作拒绝）+指针控制垫、窗口/应用操作；非 Windows 明确报错 |
| 电脑操作（真实桌面） | plugins/computer_use | 部分 | `plugins/computer_use/platform_windows.go` | 需显式开启；组合键不支持；非安全沙箱 |
| 子代理 | ada_go | 部分 | `ada_go/plugins/provider/subagent-local/`、`docs/subagent.md` | P0 同步、默认只读、不可嵌套；批 L 进 tool-expose 直接暴露、发布 preset explore+review 双档案,批 R 加 investigate 档案(查 module cache 等依赖源码,run_shell 受 shell-guard readonlyAgents 只读白名单约束)；批3异步派发(机器人默认async立即返回句柄后台运行/完成回送收件箱+父会话下一轮上下文/用量归卡片不计派发轮/并行写冲突明示无锁)+运行注册表steer/stop/list(排队排入/运行真送达/已结束明示失败,重启不冒充运行中)+审批冒泡父卡片;resume/fork 未完成 |
| 桌面 PTY 控制台与进程管理 | ada_chat | 可用 | `ada_chat/internal/plugins/terminal_client.go` | 多标签 VT 真终端（颜色/光标/备用屏）、窗口尺寸跟随、SSH/SFTP 抽屉，只管自有进程 |

## 3. 会话与记忆

| 功能 | 模块 | 状态 | 证据 | 说明 |
| --- | --- | --- | --- | --- |
| 会话契约与内存/JSONL 存储 | ada_go | 部分 | `ada_go/plugins/seam/session/`、`provider/session-jsonl/` | fsync、半行恢复；无多进程租约 |
| 会话统计投影 | ada_go | 可用 | `ada_go/plugins/tool/session-stats/` | 轮次/工具/上下文估算 |
| 长期记忆 | ada_go+ada_chat | 部分 | `ada_go/plugins/tool/memory-helper/`、`ada_chat/internal/memory/`、`ada_chat/internal/app/memory_blocks.go`、`task_workbench.go`、`ada_chat/docs/memory-blocks.md` | 存储在桌面宿主；headless 不可用。批 D 记忆分层：persona(SOUL.md 只许用户写)/user/project(按工作区)/task 四块 Markdown 常驻块，容量上限+超限淘汰记账+来源/时间审计，记忆页查看/编辑/删除，memory_write(block)/回顾按块落盘；长任务文件化工作台 data/tasks/session-<id>/{plan,notes,errors,deliverable}.md 不进用户仓库，临时过程不进长期记忆；新会话/重启注入记忆块+任务摘要恢复，压缩后（手动摘要/撤销/agent 自动 compaction 上报）清注入哈希下一轮整块重注入三块+preamble 路径重读四文件；生成侧门禁（密钥/PII 与跨块/块↔Store 近重复拒绝、重要度 5 上限降级） |
| 代码索引 ada_index | plugins/ada_index+ada_chat+ada_go | 部分 | `plugins/ada_index/`、`ada_go/plugins/tool/index-helper/`、`ada_go/plugins/policy/fs-index-touch/`、`ada_go/plugins/ui/index-panel/` | 全局级 sidecar，BM25+静态向量 RRF、base+delta 实时增量；语义模型显式开启才经 assets 机制下载（断点续传/内容寻址缓存/硬链接落盘，旧文件认领免重下），关时纯 BM25；桌面「项目索引」面板（index-panel，page.main）看进程/模型/工作区状态、重建/关闭/打开缓存目录/试搜，模型开关唯一入口在面板（设置页重复入口已删）；真实窗口/移动端未验 |
| 会话回顾 retrospect | ada_go | 部分 | `ada_go/plugins/core/retrospect/` | 回合后写记忆；退出丢在途回顾；批 D 起只沉淀稳定事实/可复用做法并归入 user/project/task 记忆块，临时过程进任务文件；判定前经 skill.list 注入已有技能清单防同主题重复生成，超限整条丢弃不截断 |
| 桌面会话管理 | ada_chat | 可用 | `ada_chat/internal/ui/sidebar.go`、`internal/app/state.go` | 搜索/归档/分支/删除撤销/重启恢复 |
| 主会话/旁聊与机器人/AGENT 对话模式 | ada_chat+ada_mobile | 可用 | `ada_chat/internal/app/session_modes.go`、`exec_report.go`、`task_inbox.go`、`ada_go/plugins/policy/robot-dispatch/`、`ada_go/plugins/policy/robot-tool-face/`、`ada_chat/docs/session-modes.md` | 每机器人一条主会话+多旁聊(带回结论/转正/丢弃,旧数据归一不丢);机器人/AGENT 模式创建时选定固定(任务契约 TaskBrief 接活生成/先回复按契约确认/后台执行/产物化汇报逐项核对+diff stat/产物/真实验证/风险,plan briefRefs 与 subagent expectedOutput 贯通,批C映射补齐:任务图解析渲染 briefRefs/expectedOutput 且重复 taskId/悬空引用进风险不静默覆盖、plan 步稳定 id(按内容继承/旧数据补号/plan_update 按 id)、契约核对验收-证据对照、带 briefRefs 时 acceptance 可省略,AGENT 不强制契约/关键事件冒泡);移动端 kind/execMode 徽标与主会话优先,切换与处置仍在桌面;批 B Run 事件日志(机器人家目录 runs/session-<id>.jsonl append-only 控制面事件+每步 checkpoint+写入幂等键)与断点恢复(杀进程/重启挂恢复提示一键续跑、已完成写入跳过、不可恢复明示、弹窗运行记录与恢复提示同一事件源);重构2状态所有权定版(state.json=投影/run日志=控制面真相含契约与汇报快照/workbench可丢弃重建/记忆块常驻)+启动跨存储对账(孤儿物化/成功不丢汇报/不一致以日志为准/墓碑不复活已删/修复明示,崩溃注入矩阵验收,见 ada_chat/docs/state-ownership.md);批 C 后台任务收件箱(侧栏入口+单层弹窗,子任务完成/失败/需拍板与计划确认/关键产出/阻塞里程碑持久化去重、普通工具流水不进,主会话空闲自动收敛一条合并汇报/忙碌攒着合并/无新结果不通知,定位子会话/任务/来源会话,可关闭+合并窗口+静默时段);批D统一继续(app层ContinuePlan选层:断点恢复>继续未完成>失败子会话续派>不可恢复降级明示,UI一个主按钮+副文案,汇报卡/弹窗不另设入口,抽屉续聊成功重建汇报)+AGENT轻核对(异常才一条折叠行:有写入无验证/验证失败/plan未完/子任务失败,正常静默,不动模式定性);批E会话级任务图(taskId会话内唯一跨轮合并:跨轮引用上轮不报未声明/重声明=更新重试留空保留旧值/同轮重复保留进风险后单声明合并/未声明U兜底不合并,状态认最新声明+依赖现算阻塞等待,下一轮preamble现状+调度建议与统一继续/断点恢复续跑提示同口径,任务页/弹窗会话合并图,汇报风险只报本轮相关)+批E预算软反馈(单轮token预算80/100/200%分档:注入模型收敛软提示+成本里程碑,每档每轮一次/跳档只报最高档不刷屏,preamble预算口径+上轮占比,汇报成本行预算占比,不停轮不拒绝工具);批F移动端协议(选模式新建:网关session.create加execMode创建定性固定+创建前面板明示主会话/旁聊与定性固定,非法明示拒绝;汇报投影下发:折叠纯逻辑下沉app单源,load的reports+实时report/projection下发定性/待办/核对/验证/用量折叠行移动只读渲染,AGENT异常才核对行;只读总览:网关新只读方法client.overview白名单9→10,收件箱/恢复状态/四块记忆只读展示,不标记已读不改记忆不发起恢复明示桌面一键恢复防重复续跑)；批G契约append-only修订(brief_amend只能新增/supersede同段现行条目带reason,不能删改已有验收防降门槛自证,新id分配不复用/supersede继承核对类别,旧条目supersededBy留痕汇报明示口径不计分母,被拒留痕进风险;ada:brief.amendBrief(独立命名空间走同意面)校验写plugin:brief/amended事件宿主复核落契约+run日志brief/amended对账恢复,模式感知/汇报核对/移动投影三处同口径,inheritBrief深拷贝)；主轮快速派发纪律与步数/时长转后台软闸下沉agent插件policy/robot-dispatch(桌面/网关同口径,只软提醒不停轮)；主轮工具面收窄与declare_short_task展开下沉独立插件policy/robot-tool-face(agent-loop不再内置模式业务)；三插件任一未装载/停用(旧preset/旧presets/plugins/只停用其一)宿主按实际装载核对并降级明示(插件列表补行逐项点名失去什么+横幅+footer警告,preamble/角色纪律/派发纪律按实际装载投影不宣称不存在的收窄,未知条件式)；批1对话极简化(机器人对话区只用户气泡/先回复/结论+待办+风险/子代理后台状态一行/失败极简一行,契约核对/验证/用量/全量过程含思考/回顾进头部「详情」弹窗可切换轮次且异常徽标不藏警告,头部与右轨入口收敛删右轨任务/能力只留头部窄窗可用,AGENT对话不极简化,review-row机器人轮次不渲染);批2子代理展示收口(统一SubagentView投影:queued排队有身份/running/done/failed/timeout/stopped同口径,状态行/工具卡/详情弹窗子任务段/收件箱/抽屉共用,抽屉头部状态模型指标+结论置顶+过程跟随+运行中明示批3 steer与停止本轮,头部「子代理活跃/总数」入口+宽窗右侧停靠面板/窄窗底部sheet+状态行点击开面板,已结束行内续聊发消息);批3对话不阻塞(主代理默认异步下放子代理先回复释放会话/完成经收件箱与待注入回送汇报/面板抽屉steer发消息+单独停止/输入区路由chip明示去向可改道:补充纠正steer、指名续聊、新任务新轮、简单问答直答、依赖结果绑定taskId排队完成触发,不确定保守不误steer);检查器移除(header「任务」入口替代检查器开关,子代理归任务列表/弹窗,轮次详情/产出/能力归对话菜单单层弹窗与任务弹窗互斥,状态卡/插件动作段进轮次详情,产出清单+工作台进产出弹窗,技能/工具/插件+记忆块+panel.right 进能力弹窗,抽屉/四页签/子代理面板/拖拽宽整删);任务三段式(侧栏「任务」运行中计数+跨机器人任务整页分组筛选、任务弹窗1120×760窄窗全屏左本任务大步骤/子代理步骤（只认所点任务父卡片，同轮其它子代理不串入，大步骤无本任务计划时只取briefRefs关联契约步）点选定位右结论用量全量过程、入口统一浮卡/列表/工具卡/收件箱、子对话抽屉整删steer/续聊/停止迁弹窗底部、里程碑通知控制保留任务页入口) |
| 机器人管理与权限档位 | ada_chat | 部分 | `ada_chat/internal/ui/bots.go` | 三档权限隔离；沙箱 policy-only |
| 角色模板 | ada_chat | 可用 | `ada_chat/internal/app/role_templates.go`、`ada_chat/docs/role-templates.md` | 五角色卡（项目经理 3 技能、其余各 4）共 19 份；项目经理经 subagent 派活/验收；建组模板已删 |
| 机器人灵魂 SOUL.md | ada_chat | 可用 | `ada_chat/internal/app/bot_soul.go`、`ada_chat/docs/bot-home.md` | 家目录根人格文件，新建生成/角色模板带入，注入在职责之前，超长截断明示 |
| 机器人互发/自建/唤醒 | ada_chat | 可用 | `ada_chat/internal/app/bot_ops.go`、`wake.go` | 权限不越级，等待上限 30 分钟 |
| 桌面定时任务 | ada_chat | 部分 | `ada_chat/internal/app/schedules.go` | cron 补跑一次；关窗后不执行 |
| 机器人协作/编排与单机器人看板 | ada_chat | 已移除 | — | leader/名单/协作页/bot_task 指派与单机器人看板整页（对话\|看板分段、header 入口）已整删；旧 state 编排字段启动时备份带时间戳并明示丢弃、旧任务会话整条丢弃；任务列表/任务页/任务弹窗保留 |
| 思考软预算与完成核对 | ada_go | 可用 | `ada_go/plugins/policy/reasoning-budget/`、`ada_go/plugins/policy/completion-audit/`、`ada_go/plugins/seam/agent/`（`EventTurnFinalize`） | 思考 token 超软预算（默认 6 万，preset `reasoningBudgetTokens` 可改、负数关闭）后后续步逐级降档并明示，不停轮、不拒绝工具；上游不报 reasoning_tokens 时用 output 估算并明示；宿主 cli 同步思考档位作降档起点。完成核对小结已抽离为 `policy/completion-audit`（发布 preset `$agentBase` 全线默认启用:agent/workspace/http/real/rpc 与 examples 同口径,恢复抽离前全 preset 等价），经 `agent/turn-finalize` waterfall 附加严格已知验证（拒退出码掩盖与非执行参数、按覆盖范围分模块判定，写 A 跑 B 不算 A 已验证）/plan/契约 briefRefs 核对小结，不打回续跑；turn-finalize 只许纯追加，剥【未完成】前缀/替换原文整段回退，循环保留空正文 `【未完成】` 前缀兜底供子代理判失败。批3等价收尾:briefRefs 折入本轮 brief_amend、只写不动 plan 同样核对差距、验证再失败回滚、shell 写文件计改动、plan 只认 bridge/plan 来源、Terminate 空正文兜底、finalize 监听者失败不吞小结,验证分类器抽 platform/validation 共享包(ADR 0034 例外退役);消费轮/收尾轮豁免派发纪律、declare 索引不泄漏非收窄会话且参数全容错恒展开、状态条只认 ToolDone;停用机器人插件列表行来源/等级按登记解析可单机器人重开。监听功能（watch-policy/watch-panel/宿主慢路/后台提醒）已整删，旧数据字段忽略 |
| worktree/写租约/任务接管 | ada_chat | 未完成 | `ada_chat/internal/app/orchestration.go` | 只有常量，相关入口被拒绝（旧设计稿已删） |
| 消息总线 | ada_chat | 可用 | `ada_chat/internal/bus/broker.go`、`ada_chat/internal/app/bus.go` | 发布订阅三模式、ACL、面板；无组聊天主题，已移除的编排任务事件主题禁订阅、旧订阅启动丢弃；inbox 投递写目标信箱 `bus.inbox` 信封（批 5 直投整删，配额/限流在入队侧） |
| 总线 ack/请求-响应 | ada_chat | 未完成 | `ada_chat/docs/message-bus.md` | replyTo 仅透传，自动 ack 未开始 |
| bot/bus 工具面 | ada_go | 部分 | `ada_go/plugins/tool/bot-helper/`、`bus-helper/` | 本体在桌面宿主，无宿主明确拒绝 |

## 4. 插件与扩展

| 功能 | 模块 | 状态 | 证据 | 说明 |
| --- | --- | --- | --- | --- |
| 插件内核 | ada_go | 可用 | `ada_go/platform/kernel/` | 作用域、依赖门控、effect 回收、事件分发 |
| 装配/编排 | ada_go | 可用 | `ada_go/platform/assemble/`、`sched/`、`preset/`、`host/lazy/` | DAG 装配事务与调度；懒激活已进生产宿主（只挂 startup、首轮前整批激活、空闲 1h 回收）；未接线 flow/bundle/quota/expr 已移除 |
| seam/provider/policy 三段式 | ada_go | 可用 | `ada_go/plugins/seam/` 等 | 14 个 seam 各有 provider 与 policy |
| preset 装配 | ada_go | 可用 | `ada_go/platform/preset/` | 未知字段/id 报错；无继承/条件语法 |
| 第三方插件安装/签名/仓库 | ada_go | 部分 | `ada_go/platform/install/`、`host/registry/` | Ed25519 验签、回滚；仓库只读无上传；组合摘要 v2 覆盖插件目录全部文件（含附加文件），旧签名需重新安装 |
| 插件等级与每机器人覆盖 | ada_go+ada_chat | 可用 | `ada_go/platform/plugin/scope.go`、`ada_chat/docs/plugin-levels.md` | 四级：内置/全局/项目/机器人；先信任后优先级，项目不能影子覆盖；启停全局默认+每机器人三态覆盖，列表页等级筛选 |
| host.invoke 方法级授权 | ada_go | 可用 | `ada_plugin/manifest.go`、`ada_go/docs/seam-host.md` §3.1 | 清单 `hostMethods` 前缀白名单，未声明零反向方法，consent 覆盖 |
| 独立进程插件协议 | ada_chat | 可用 | `ada_chat/procplugin/`、`ada_chat/docs/process-rpc.md` | protocol v3：cancel 帧、启动状态机、hello 硬校验、proc.shutdown 优雅停机、崩溃退避、事件背压、proc.ping 心跳；旧 sidecar 需重新构建 |
| 插件健康面 | ada_go+ada_chat | 可用 | `plugin.health`、`ada_chat/internal/ui/plugin_health.go` | 内核 Inspect 快照经 control-rpc 暴露，列表页行内展开状态/最近错误/重载次数，sidecar 同区展示 |
| 工具暴露清单单源化 | ada_go | 可用 | `ada_go/scripts/tool-expose.json`、`ada_go/docs/tool-exposure.md`、`ada_go/plugins/policy/tool-exposure/` | 单一事实源生成 preset 暴露面，tool-helper 隐藏集运行时派生，一致性门禁防漏登记；下沉批D 裁剪+逃生口补齐迁 policy/tool-exposure(优先级205先于 robot-tool-face 组合等价,旧 preset agent-loop 旧键展开迁移,缺失=全暴露降级明示) |
| TS 插件执行 | ada_jsrt | 可用 | `ada_jsrt/jsrt/runtime.go` | esbuild 降级+moejs 进程内运行，无 Node/CGO；单次调用 CPU 忙碌预算默认 30s（等待不计，超限中断并自动重载） |
| Node 兼容子集 | ada_jsrt | 部分 | `ada_jsrt/docs/node-runtime-compat.md` | fs/net/http 等 C1~C2-；worker/inspector 明确不提供 |
| mmnode 独立 TS 程序 | ada_jsrt | 部分 | `ada_jsrt/cmd/mmnode/` | run/check/build/serve/watch；第三方依赖构建期打包（声明门控+digest 锁定，`.node` 拒绝）；CPU 忙碌预算默认 30s（`--cpu-budget`，超限退出码 125/serve `-32005`）；流式 IPC（`stream/1` 增量块+信用背压、`binary/1` 原始字节分帧，能力协商兼容旧对端，`Worker.CallStream`/`ctx.emit`）；JS 信号监听不提供 |
| 前端插件真 TSX 运行时 | ada_tsx | 可用 | `ada_tsx/`、`ada_tsx/docs/` | fork mygo-tsx 独立模块+插件安全面（能力裁剪/限额/caller 绑定），真 TSX 组件挂 mygo 原生控件；批5:ViewFuncProps多实例共享session(模块级状态共享、timer/effect按实例回收)、reactive per-key细粒度信号、流畅软预算50ms慢轮次明示不打断+硬上限builtin2s/第三方1s(装载5s保底) |
| format 3 产物与 ada pack | ada_plugin+ada_go | 可用 | `ada_plugin/artifact.go`、`ada_go/platform/uipack/` | ui.apiVersion 2、单 bundle 产物+摘要绑定签名、consent 纳入 uiRuntime 扩维；format 2/旧签名明示失效 |
| 桌面插件单路宿主 | ada_chat | 部分 | `ada_chat/internal/plugins/tsx_host.go`、`tsx_source.go` | format 3 产物与真 TSX 源码唯一装载路径，13 内置+hello 全迁；旧标记源码/旧清单明示拒绝需重写重签；真实窗口全量实测待验；批5:message.renderer共享session+空review不挂载、慢插件toast明示(每插件每分钟至多一条)、对话/任务ui.List虚拟化、嵌页长列表分页上限1000明示 |
| ada_t 包层与主题令牌 | ada_t | 可用 | `ada_t/plugin/`、`ada_t/lobe/` | 清单读取/槽位常量/安装索引/信封验签+Lobe 令牌；旧 RenderPlan/surface.js/mygoui 对账渲染层批4 整删不留 shim |
| UI 插件契约与签名信封 | ada_plugin | 可用 | `ada_plugin/spec.go`、`envelope.go` | 三方共用同一定义，ed25519 信封 |
| 桌面 UI 插件宿主 | ada_chat | 部分 | `ada_chat/internal/plugins/host.go` | 13 内置+磁盘插件（ada_tsx 单路）；command/bot.menu 占位组件借 dialog.layer 挂载注册回调 |
| 能力抽屉与技能自检 | ada_chat | 部分 | `ada_chat/internal/ui/caps.go`、`app/skill_audit.go` | 自定义 roots 技能暂不统计 |
| MCP 服务器管理页 | ada_chat | 可用 | `ada_chat/internal/ui/mcp.go` | 增删/启停/请求头/测试连接 |

## 5. 客户端与同步

| 功能 | 模块 | 状态 | 证据 | 说明 |
| --- | --- | --- | --- | --- |
| 自研 RPC 协议 | ada_go | 可用 | `ada_go/plugins/seam/control/`、`provider/control-rpc/` | 唯一宿主协议，事件零映射 |
| RPC 传输 stdio/TCP/relay | ada_go | 可用 | `ada_go/platform/host/rpc/` | 非本机监听须 token |
| 独立中继 ada-relay | ada_go | 可用 | `ada_go/cmd/ada-relay/`、`docs/relay-server.md` | TLS、健康检查、房间上限、优雅退出 |
| 中继边界 | ada_go | 部分 | `ada_go/docs/relay-server.md` | 无端到端加密、无离线消息、房间纯内存 |
| 桌面 RPC 聚合出口 | ada_chat | 部分 | `ada_chat/internal/bot/rpc_link_gateway.go` | 多机器人一个出口；重启不自动开启 |
| 移动局域网/中继连接 | ada_mobile | 可用 | `ada_mobile/internal/ada/client.go` | tls:// 中继、多手机同房间 |
| 移动首页与抽屉 | ada_mobile | 可用 | `ada_mobile/view_home.go`、`view_drawer.go` | 客户端→机器人→会话、搜索 |
| 移动历史与实时同步 | ada_mobile | 可用 | `ada_mobile/chat.go` | 双向同步桌面会话 |
| 移动权限与提问 | ada_mobile | 可用 | `ada_mobile/ask.go` | 全部选项，持久授权降权展示 |
| 移动能力页 | ada_mobile | 部分 | `ada_mobile/view_caps.go` | 只读，不可启停/切模型 |
| 移动完成通知 | ada_mobile | 部分 | `ada_mobile/notify.go` | 本地通知；无离线推送 |
| 移动自动重连 | ada_mobile | 可用 | `ada_mobile/app.go` | 中继无限退避，局域网最多 3 次 |
| Android 后台常驻 | ada_mobile | 部分 | `ada_mobile/internal/resident/` | 前台服务保活；iOS 不能永久保活 |
| 移动会话管理/端到端加密 | ada_mobile | 未完成 | `ada_mobile/README.md` | 重命名/删除/置顶与 E2E 均未做 |
| 移动选模式/汇报投影/只读总览 | ada_mobile+ada_chat+ada_go | 可用 | `ada_chat/internal/bot/rpc_link_gateway.go`、`ada_chat/internal/app/report_projection.go`、`ada_chat/internal/app/overview_projection.go`、`ada_mobile/view_home.go`、`ada_mobile/view_chat.go` | 批 F：选模式定性固定、汇报折叠行只读渲染、收件箱/恢复/记忆只读总览（恢复桌面做）；真机未验 |
| 宠物伙伴 | ada_chat | 部分 | `ada_chat/internal/app/pet.go`、`docs/pet-buddy.md` | 悬浮窗推送；只发文本不展示工具过程 |
| 托盘/单实例/日志/向导 | ada_chat | 可用 | `ada_chat/cmd/ada_chat/tray.go` | 关窗隐藏继续后台任务 |
| 设置与外观皮肤 | ada_chat | 部分 | `ada_chat/internal/ui/settings_pane.go`、`providers.go` | 23 套皮肤；API Key 明文存 config.json（0600） |

## 6. 安全与策略

| 功能 | 模块 | 状态 | 证据 | 说明 |
| --- | --- | --- | --- | --- |
| 沙箱策略判定 | ada_go | 部分 | `ada_go/plugins/seam/sandbox/` | 三档只判定，Enforced=false 如实上报 |
| OS 级沙箱强制 | ada_go | 未完成 | `ada_go/docs/adr/0001-deferred-m5-scope.md` | landlock/seatbelt/Job 未做，复议 2027-01-15 |
| 审批 fail-closed | ada_go | 可用 | `ada_go/plugins/policy/approval-gate/` | 无审批人/超时即拒绝 |
| fs/shell/workspace 策略链 | ada_go | 可用 | `ada_go/plugins/policy/fs-sandbox/` 等 | 可升级拒绝走审批 |
| caps 静态授权 | ada_go | 部分 | `ada_go/platform/caps/` | config/ui 能力无调用点 |
| secrets 白名单 | ada_go | 可用 | `ada_go/plugins/provider/secrets-env/` | 空白名单即拒绝 |
| 脱敏/观察/审计 | ada_go | 部分 | `ada_go/plugins/policy/audit-log/` | 审计无 fsync，分块边界可能漏脱敏 |
| 网络门禁 | ada_go | 已放弃 | `ada_go/docs/adr/0011-node-network-direct.md`、`0012` | 主动放弃，靠 preset 不启用网络工具把关 |
| 工具暴露与结果上限 | ada_go | 可用 | `ada_go/plugins/tool/tool-helper/`、`policy/tool-result-cap/` | 索引+按名调用，结果 32KiB 截断 |

## 7. 运维与发布

| 功能 | 模块 | 状态 | 证据 | 说明 |
| --- | --- | --- | --- | --- |
| CLI 装配/诊断命令 | ada_go | 可用 | `ada_go/platform/host/cli/cli.go` | plan/up/inspect/agent/caps/check；无 REPL |
| 插件 install 命令族 | ada_go | 可用 | `ada_go/platform/install/cli/` | verify/install/upgrade/rollback/repo |
| 只读 HTTP API/仓库服务 | ada_go | 可用 | `ada_go/platform/host/server/`、`registry/` | Token/限流/TLS 可选 |
| 发布打包 package.ps1 | ada_go | 部分 | `ada_go/scripts/package.ps1` | 仅 PowerShell；未签名/无安装器/无 Release |
| 桌面整包 -IncludeChat | ada_go | 部分 | `ada_go/scripts/package.ps1` | 含 ada_chat/ada_pty/computer_use |
| 移动 Android 打包 | ada_mobile | 部分 | `ada_mobile/build.bat` | APK/AAB 调试签名 |
| 机器人保活 | ada_chat | 部分 | `ada_chat/internal/bot/keeper.go` | 崩溃重启 P0；挂死探活未做 |
| 五件套版本检测+全局 footer | ada_chat | 可用 | `ada_chat/internal/app/components.go`、`ada_chat/internal/ui/component_versions.go` | 启动逐件 `--version` 核对提交，footer 常驻桌面/ada 版本，不一致/缺失/旧版未报告警告，关于页逐件列；已连接进程以 hello 复核 |
| 单一服务单进程 | ada_chat | 未完成 | `ada_chat/docs/single-service.md` | 统一记忆已落地（global/bot 作用域），单进程仍是设计、待 spike 判据 |

## 8. 已放弃（明确不做/已移除）

| 功能 | 模块 | 状态 | 证据 | 说明 |
| --- | --- | --- | --- | --- |
| task-helper/workflow-helper | ada_go | 已放弃 | `CHANGELOG.md` | 任务改由宿主任务板承担 |
| 旧 JSON-RPC 通讯栈 | ada_go | 已放弃 | `ada_go/docs/adr/0018-remove-rpc-stack.md` | 无协议开关 |
| 桌面宿主骨架 host/desktop | ada_go | 已放弃 | `ada_go/docs/host-desktop.md` | 无真实窗口，桌面方向在 ada_chat；代码已移除，历史靠 git |
| M4 编排层 flow/bundle/quota/expr | ada_go | 已放弃 | `ada_go/docs/m4-flow.md`、`m4-composition.md` | 零调用方未接线，实际组合层为 preset；代码已移除，历史靠 git |
| ada_t 受限模板路线（RenderPlan/surface.js/四后端） | ada_t | 已放弃 | `ada_t/README.md` | 批4 整删，前端插件改 ada_tsx 真 TSX；旧标记源码明示拒绝 |
| 旧 .aui 格式 | ada_t | 已放弃 | `ada_t/README.md` | 编译器已移除 |
| Blob/WebSocket/worker_threads | ada_jsrt | 已放弃 | `ada_jsrt/docs/node-runtime-compat.md` | C0 不提供 |

## 已知边界汇总

1. 沙箱只有策略判定、无 OS 级强制；网络不在门禁内，启用网络工具即允许外连。
2. 长期记忆、机器人、消息总线、定时执行、computer/pty 执行在宿主/独立进程，ada_go 单独部署时明确拒绝或不触发。
3. 子代理不可嵌套、无后台/resume/fork；LLM 只有 OpenAI 兼容与回放。
4. ada_jsrt/ada_plugin 靠本地 replace 未独立发布；mygo 版本 ada_chat 与 ada_mobile 分裂。
5. 无签名/公证/安装器/GitHub Release；部分文档（milestone-status 等）滞后于代码。
