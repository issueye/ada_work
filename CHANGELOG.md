# 变更记录

本文件记录每个**发布版本**的变更；版本号来自仓库根的 `VERSION` 文件，
发布包名形如 `ada-<版本>-<goos>-<goarch>`，`ada version` 与桌面「设置」页显示同一个值。

> v0.1.1 是第一次正式标注的版本。更早的开发历史没有打 tag，见 `git log`。

## 未发布

### 单机器人看板整删

- **看板整页全删**：单机器人看板页（`bot_board*`、`app/board.go` 的 `BotBoard` 聚合）、对话头部「对话|看板」分段与窄窗溢出菜单看板入口、整页路由与状态字段全部移除，不留别名。任务列表/任务页/任务弹窗、详情弹窗与子代理展示不受影响；任务图省略提示改指任务页。


### 机器人协作/编排整删

- **协作/编排全删**：leader/成员名单、协作页与任务板编排、`bot_task_*` 指派工具与 `bot-task-helper` 插件、`bot.task.*` 反向方法、编排共享技能/插件/MCP 与 leader 记忆作用域、插件 `shared`（编排）等级（五级→四级：内置/全局/项目/机器人）、`leader-orchestration` 技能与项目经理编排职责（改走 subagent async 派发/steer/验收）、编排任务事件主题 `sys/bot/<id>/task`（订阅一律拒绝、旧持久化订阅启动丢弃）全部移除，不留别名/shim。subagent 派发、任务契约（brief/briefRefs）、任务列表/任务页/任务弹窗、主/旁聊不受影响。
- **旧数据明示丢弃**：启动探测到 state 里旧项目组/编排/协作任务字段或旧任务会话时，先把原 `state.json` 备份为带时间戳的 `state.json.bak-legacy-collab-<时间>`，再日志与界面明示丢弃计数；旧任务会话与指向它的收件箱/信箱条目整条丢弃，旧 `teams/` 与机器人家目录 `orchestration/` 目录不删除、可手动找回或清理；旧 `team:`/`leader:` 记忆作用域首次用记忆时清除并报条数。


### 下沉批D：工具暴露裁剪下沉、prompts Engine 搬家

- **工具暴露裁剪下沉为 `policy/tool-exposure`（D1）**：原 `agent-loop` 的 `toolsCompact`/`toolsExpose` 配置裁剪（`compactTools`）与 `tool_find`/`tool_exec` 逃生口补齐迁新 policy 插件，循环只组全量工具面。`llm/request` 优先级登记 205（高于 `robot-tool-face` 200 先裁剪再收窄/展开、低于 `tool-discipline` 210），与下沉前顺序/面内容逐字等价；逃生口不变量：名单漏写自动补、上游插件删掉也按注册表补回原位，scope 外不补。旧 preset 的 `patch.agent-loop` 两键在 preset 展开时自动迁移到 `patch.tool-exposure`（旧 release preset 不静默全暴露）；插件进 `$agentBase` 全线与示例 agent/rpc（裁剪此前全线生效）。缺失/停用=全暴露降级，降级登记自声明+宿主种子（order 80）preamble/横幅明示；显式 `toolsCompact=false` 全暴露不算降级。插件计数 88→89（Go 51→52）。
- **prompts Engine 搬家 `provider/prompts`（D2）**：裁剪/预算策略误放 seam 契约包，组装引擎（注册/排序/Scope 门控/预算裁剪/waterfall）迁 provider 实现，seam 只留类型/`Prompts` 接口/事件名；插件 id 仍 `seam-prompts`、服务名与 `budget` 配置不变，preset 零改动（搬家不是下沉，行为等价）。agent-loop 与 `ada:prompt` hostmod 改接口注入不认具体引擎。`Scope` 真生效：注册的 `turn`/`step` 段只在带对应坐标的组装出现（生产路径每步带三坐标、既有注册段全 session，等价），`Extra` 显式传入恒参与；catalog 清单查找认搬家后的 provider 目录。

### 下沉批C：plan 尾注入与验证闭环继续下沉 agent 插件

- **plan 尾注入下沉 `core/plan`（C1）**：`agent-loop.render` 不再认 plan 事件、循环去掉 `seam/plan` 依赖；当前计划改由 plan 插件经 `llm/request` waterfall（优先级登记 125）post-next 尾注入，文案/位置/user 角色与原 render 尾段逐字等价，压缩边界不吞计划、前缀字节稳定。`ada:plan.get()` 在 waterfall ctx 可用已实测（会话 ctx 经 bridge 传到 JS handler）；Source 校验不随迁——`seam/plan` 新增共享 helper（`IsEvent`/`DecodeEvent`/`Latest`），`ada:plan` 宿主实现、completion-audit、subagent-local 三处最新计划读取合一走它，伪造来源事件不进注入/核对/检查器。槽位 125 高于 memory 召回（120）：迁移前计划段在 waterfall 之前、会被召回 `lastUserText` 当 query，迁移后召回取用户原话；低于 dispatch/budget/background/bus，易变提醒段仍更贴尾。降级登记自声明+宿主种子（order 60）：plan 缺失时工具与尾注入一并失去，preamble/横幅明示、未知不断言。preset 不变（plan 已在全线）。
- **验证闭环下沉为 `policy/validation-guide`（C2）**：原宿主 `validation_loop.go` 的验证命令发现（工作区根+一层子目录标记文件扫描）与【验证闭环】preamble 段迁新 policy 插件，带契约主轮 `llm/request` 尾注入（优先级登记 135）并上报「验证」过程行，文案逐字不变、按轮缓存一轮只扫一次；宿主 preamble 内置段 9→8。扫描经 seam/fs 虚拟路径走装饰器授权面，不碰宿主路径；模板/目录名净化/说明文案入共享分类库 `platform/validation`，发现模板与 agent 严格分类、宿主判定同源对账（两侧等价测试守漂移）。判定权不下放：verified/契约核对仍宿主严格口径，插件只发现与说明。安全防御等价迁移：固定模板白名单、危险目录名拒绝、外部符号链接不纳入并明示（seam/fs List 新增 `KindSymlink`）、FIFO/目录/超限标记明示且 fs-local 非普通文件不打开不阻塞。preset 只进 rpc 线，降级登记自声明+宿主种子（order 70），UI 名称/分类/说明/图标登记；插件计数 87→88（Go 50→51）。

### 下沉批B：单轮预算与回合记账继续下沉 agent 插件

- **单轮预算下沉为 `policy/turn-budget`（B1）**：原宿主 `cost.go` 的预算口径 preamble 段与 80%/100%/200% 分档注入+退避重试（5s/15s/45s、封顶 4 次）迁新 policy 插件，`agent/usage` 计量、`llm/request` 尾注入（优先级登记 140）并上报「预算」过程行，文案逐字不变；预算配置投影加法字段：会话 Meta/`session.prompt` 的 `turnTokenBudget`（指针区分未声明与显式不限）+ env `ADA_BOT_TURN_TOKEN_BUDGET`（实例键含预算）+ preset 配置兜底，Meta 正数优先。宿主删约 200 行注入逻辑，只留里程碑落盘去重（明示在场将注入/缺失未注入/未知不断言三态）与汇报成本聚合；子代理会话不适用（父轮总量口径），末步跨档不再注入已结束轮、下一轮口径段明示上轮占比。preset 只进 rpc 线，降级登记自声明+宿主种子（order 50）；插件计数 86→87（Go 49→50）。

### 下沉批A：模型分工/轮内软注入/工具纪律继续下沉 agent 插件

- **模型分工提示并入 `policy/robot-dispatch`（A1）**：原宿主 preamble 的【模型分工】段删除，改由插件读既有 env（`ADA_BOT_PLANNER_MODEL`/`ADA_BOT_EXECUTOR_MODEL`，零新契约）在机器人主轮请求尾注入，文案逐字不变；未配置不注入，关 `injectGuidance` 不连带关分工，消费/收尾豁免轮不注入。降级登记 loss 扩为「快速派发纪律注入、转后台软提醒与模型分工提示」（清单自声明与宿主种子同步），插件缺失时明示失去分工提示、role 选模型不受影响。preset 分档不变（`rpc-release`/`examples/rpc` 已启用 robot-dispatch）。
- **轮内软注入三件并入 `policy/robot-dispatch`（A2）**：异步派发释放、派发失败不下场、后台验证释放改由插件按 agent 进程内 `tools/result` 触发、随下一次请求尾注入并上报展示（文案/来源标签/去重口径与原宿主注入一致：释放每轮一次、失败与验证每卡一次）；宿主删三处工具回调 `session/inject` 往返与去重表（`dispatchFailNoted`/`subagentPlanState`）。跨轮回送留宿主兜底并明示：计划/完成/异步终态失败 note（失败附同口径不下场句）、后台验证完成收件箱、汇报「验证未回」标记。后台验证判定用 `platform/validation` 严格口径，掩盖退出码形态漏注时靠宿主兜底不误报。降级 loss 扩为含「轮内软注入」。
- **工具纪律下沉为 `policy/tool-discipline`（A3）**：原角色模板烘焙进 `Instruction` 的纪律段改由新 policy 插件按机器人主轮/AGENT 主轮（含任务会话）/可写执行子代理/只读子代理四变体分流注入，模板不再烘焙、旧机器人手动同步机制整删（编辑页同步行与宿主同步函数）；与 dispatch 纪律去重（原 4.1/4.2 派发口径整删，只在 dispatch 说）。缓存选边 system 头部：纪律会话内稳定，插首条 system 之后进前缀缓存、变体按会话冻结，尾部只留易变段；优先级登记 `tool-discipline 210`。存量旧纪律段注入前剥离、以现行版为准不双份（落盘原文不变，段外自写保留）。preset 只进 rpc 线（headless 不扩大），降级登记自声明+宿主种子（order 40），缺失时 preamble 明示且存量旧段仍以原文生效；插件计数 85→86（Go 48→49）。

- **turnTracker 下沉并入 `policy/completion-audit`（B2）**：`agent-loop/turn_tracker.go` 整删，失败连击换策略提示、写入/验证/plan 记账与续跑快照与完成核对合一（双份记账消除）；提示经 `tools/post-execute`（优先级 300，先截断后附）随结果落盘，文案逐字不变。`tools/post-execute` 载荷补 `Result.Call` 加法字段（仅 waterfall 期间、后清除）；旁路结果（schema/guard/denied 等）也进 post 附提示但 Status/Terminate 不可翻（安全闸不下放）；声明快照以注册表为准防伪造 tag。工具类别改认语义 Tags（新增身份 tag `plan`/`shell`/`subagent`，plan/shell/subagent 工具已声明），硬编码工具名兜底整删，宿主汇报口径不变（shell 身份 tag 仍按命令结构观察验证/写入）。新增 `agent/turn-abort` append-only 小结钩子：到限总是追加续跑快照（位置从 error 移到正文）、普通 abort 只在空正文追加、空正文 finalize 先快照后核对；快照验证改严格覆盖口径。并行计数顺序等价：`CallInfo.Seq/BatchSize` 加法字段 + Registry 顺序门控（post/result 按调用顺序串行、工具本体并行、取消/重复序号不挂死），agent-loop 按序占并行槽防门控与上限互锁。降级 loss 扩为含「同类失败换策略提示与续跑快照」。

### 机器人主轮三插件评审等价收尾（批3）：豁免轮、declare 泄漏与完成核对折算

- **消费轮/收尾轮豁免**：`robot-dispatch` 纪律与转后台软闸此前扩大到信箱消费轮（prompt 明说不要为汇报开新任务）与到限收尾轮（明说不要调 subagent），与宿主 prompt 互相矛盾；现识别两类宿主标记轮豁免纪律注入与步数计。模式判定改 Meta 优先（含子代理/任务会话否决）、control 缺席/失败判未知不缓存并逐轮 warn 重试，不再首次失败整轮静默无纪律；去重键 `callID+stepID`，未知工具猜名调用也广播 `tools/result` 计步；软闸无定时器、只在下次 `llm/request` 组装时评估已明示文档。
- **declare 索引泄漏与状态条假报**：`declare_short_task` 设 `Source=robot-tool-face`；非收窄会话（AGENT/子代理/任务）的工具索引与 `tool_find` 不再列它、`tool_exec` 借道明示直调；执行参数全容错恒展开（`remainingSteps=0`/负数/字符串、非字符串 reason 都展开）；桌面状态条只认 `ToolDone` 的 declare 卡片，失败/运行中不再假报「本轮已展开直做」；face 状态表满 1024 改淘汰最旧保在飞展开轮。
- **完成核对等价收尾**：briefRefs 活动集折入本轮 `brief_amend`（新条目不误报悬空、已取代旧条目不漏报）；只写不动 plan 同样核对 plan 差距，进度与剩余一致；去重键修正第二次 write 不再被吞；验证通过后再失败回滚已覆盖改动；shell 写文件（`sed -i`/重定向/`cp`/`mv`/`rm`/`git checkout` 等）计改动；plan 事件只认 `bridge/plan` 来源；Terminate 收尾空正文加 `【未完成】` 兜底；任一 turn-finalize 监听者失败/超时不连带吞小结（原地纯追加 + 循环 salvage）；`cd 模块 && go test` 覆盖形态回归确认。验证分类器抽到 `platform/validation` 共享包，`completion-audit` 压回 800 行内，ADR 0034 预算例外退役。
- **插件列表与文档**：全局停用的机器人插件停用后重启行来源/等级按已知登记解析（preset 清单 kind/登记表/磁盘目录），不再误标桌面/未知，可单机器人重开；列表行图标接线登记图标；`packaging.md` rpc 清单补三插件、插件计数修正为实际 85（Go 48）。

### 机器人主轮三插件评审修复（批2）：降级明示、完成核对全线恢复、后台注入不污染召回

- **三插件缺失/停用不再静默降级**：旧 preset（enable 白名单没有三者）、旧 presets/plugins 配新二进制、只停用其一时，此前机器人模式静默失去收窄面/派发纪律/完成核对，宿主 preamble、角色模板与派发纪律仍无条件宣称收窄面与 `declare_short_task`，插件列表连行都没有。现宿主核对三插件实际装载（运行中进程以 initialize 报告的装配清单为准，未启动时按 preset 的 enable/disable/插件目录清单与停用意图预测）：插件列表恒补行并逐项点名失去什么、列表横幅与 footer 警告；preamble 工具面段按实际装载投影（未收窄明示没有 `declare_short_task`、未知条件式、全装载逐字不变），角色工具纪律改条件式，`robot-dispatch` 纪律与转后台提醒按请求工具面是否含 `declare_short_task` 投影。缺失行不给设覆盖/全局停用入口，避免把不存在的 id 写进停用集让 agent 拒启。不自动改 preset、不替用户启用、不拒绝发送。
- **`completion-audit` 恢复全线默认启用**：抽离后只进 `rpc-release`，agent/workspace 线整体失去【完成核对】小结，与抽离前内置全 preset 等价原则不符。现进发布 preset `$agentBase`（agent/http/real/workspace/rpc 全线）与 `examples/agent`、`examples/workspace` 示例 preset；无必需服务 inject，agent 线空正文 `【未完成】` 兜底仍在循环内，小结只纯追加不冲突。
- **`background-helper` 完成结果改 post-next 追加**：原 priority 150 在 `next` 前把后台结果追加为最后一条 user 消息，`memory-helper`（120，post-next 取 `lastUserText` 作召回 query）的召回 query 会变成后台结果文本；现与批1 `robot-dispatch` 同口径 post-next 追加，query 仍是用户原话、结果仍是最后一条消息，下游报错时不取任务不丢投递。

### 机器人主轮三插件评审止血（批1）：召回污染、收尾篡改、验证骗过

- **`robot-dispatch` 不再污染记忆召回**：`llm/request` waterfall 改为优先级 `130`（高于 `memory-helper` 的 `120`）+ post-next 追加纪律。原默认优先级 `0` 在 `memory-helper` 内层先把纪律追加为最后一条 user 消息，其 post-next 自动召回取 `lastUserText` 拿到的是纪律样板文而非用户原话；现在召回 query 仍是用户原话，纪律仍是请求最后一条消息。
- **`agent/turn-finalize` 只许纯追加**：`agent-loop` 强制 waterfall 返回的 `Text` 必须以循环原文为前缀，剥 `【未完成】` 前缀、替换/截断/前置改写一律整段回退原文并记 warn。第三方插件可任意优先级注册该 waterfall，此前整段采纳可把失败子代理改报成功或伪造 `【完成核对】剩余:无`（契约见 `seam-api.md` §1.7）。
- **`completion-audit` 验证口径对齐宿主分类器**：拒绝 `&` 后台、换行、重定向、命令替换等退出码掩盖与 `--collect-only`/`-list`/`-run '^$'`/`-exec echo`/`--no-run`/`make -n` 等非执行参数；`verified` 不再是全局布尔，按覆盖范围（shell `dir`/`cd`/`-C`/`--prefix` 逐层叠加、包/路径参数）逐个清待验证文件，写 A 跑 B 不覆盖 A、部分覆盖点名未覆盖改动、路径未记录的写入明示无法确认。插件无工作区锚点，相对/绝对互不覆盖、作用域识别不出的整条不算（漏记方向）。插件生产代码约 1058 行超单插件预算，ADR 0034 临时放宽至 1100（复议 2027-06-30，方向为抽宿主/插件共享分类器）。

### 回合完成核对小结抽离为 `policy/completion-audit` 并收紧验证口径

- **新增收尾扩展点 `agent/turn-finalize`（契约先落 `seam-api.md` §1.7）**：`seam/agent` 新增 `EventTurnFinalize` waterfall，载荷 `*seamagent.Result`；`agent-loop` 在 `finish` 正常完成路径、写 `turn/end` 与广播 `agent/turn-end` 之前调用，只采纳返回值的 `Text` 字段（`Usage/Steps` 等账本字段不可被插件篡改），waterfall 报错/超时只记 warn 并保留原文本，不否决已完成轮次；`abort` 不触发。
- **循环移除内置完成核对文案**：删除 `agent-loop/completion.go`（`completionGaps`/`completionSummary`）及循环内 `turnTracker` 对它的调用，`agent-loop` 不再追加 `【完成核对】` 段。循环仍保留空正文 `【未完成】本轮无正文产出…` 前缀兜底——这是 `subagent-local` 判定「无正文转失败」的跨模块契约信号，不受插件装卸影响。
- **新增 `policy/completion-audit`（契约见 `ada_go/docs/policy-completion-audit.md`）**：经 `agent/turn-finalize` 附加「【完成核对】改动/验证/plan/未完成与不符」小结，只明示不打回。修正旧内置小结三处偏差：①验证判定由「写完跑任意 `run_shell`（如 `ls`）就算已验证」收紧为「写后真实成功跑已知构建/测试白名单命令且不含 `||`/`|`/`;`/`>` 掩盖退出码、不认 `validation` tag 自报、再写即重置」，文案注明宿主仍按模块复核，消除与桌面汇报「有写入但无验证」的互相矛盾；②plan 核对只在本轮成功改过 plan 时进行，不在闲聊轮翻历史未完成步；③写工具识别改为 `write` tag 优先 + 内置写名单（含 `apply_patch` 等），与宿主 `exec_report` 同口径。另新增 `Brief` 非空时的 `plan.briefRefs` 悬空/已取代条目检查。
- **preset 与升级边界**：`rpc-release`（`presets.ps1` 的 `$rpcAllow`）与 `examples/rpc/rpc.preset.json` 默认启用，覆盖主会话、旁聊与子代理正常完成轮次（与旧小结作用域一致）。自定义旧 preset 未启用 `completion-audit` 时不再在 `TurnResult.Text` 追加小结（空正文 `【未完成】` 信号不变）；已安装运行包需重新打包 `ada` 二进制生效。
- **测试**：验证命令白名单/掩盖拒绝/写后重置/自报不认单测、`Brief` 悬空与已取代引用与纯问答豁免单测、真实 `agent-loop` 下「写后只跑 `ls` 不谎称已验证」「`go test` 通过记验证」集成测试、`agent/turn-finalize` 只采纳 `Text` 且报错不否决与空正文前缀守卫均通过 `go test -race`；子代理、`bridge`、真实 `examples/rpc/rpc.preset.json` 的 RPC 启动与测试、Go 清单一致性、`guard`/`loader`/`builtins` 测试全绿（全部显式加 Go `-timeout` 限时执行）。真实窗口实测未做。

### 机器人主轮工具面收窄抽离为独立插件（policy/robot-tool-face）

- **`core/agent-loop` 退回通用循环**：删除循环内置的 `robotFaceFor`/`robotDefaultTools` 与 `declare_short_task` 合成工具特例（净减约 246 行非测试代码），循环只按注册表 `List` + `compactTools` 组 `Tools`，所有工具统一经 `tools.Invoke` 并发执行；模式收窄不再内建于循环。
- **新增 `policy/robot-tool-face`**（契约见 `ada_go/docs/policy-robot-tool-face.md`）：默认面归类口径不变（派发/计划/问答/只读速查，`write`/`validation`/`confirm`/`approval` tag、`tool_exec`、`background_wait` 与未知副作用工具只进展开面）。以 `priority=200` 在 `llm/request` waterfall 组装 `Tools`（先于 `memory-helper` 120、`skill-helper` 100、`tool-helper` 90，保证工具索引读到收窄面而不注入借道索引），默认面/展开面/非收窄面的列表内容与顺序与抽离前逐字一致（含 `declare_short_task` 恒首位、非收窄会话不含该工具），前缀缓存特性不变。
- **`declare_short_task` 改为注册真工具**：只读、无 `write` tag，走标准 `Registry.Invoke` 与 `tool/call`/`tool/result` 事件，桌面 `ExpandedDirectOf` 投影照常。执行 schema 宽松不设 `required`/`minLength`，保持「理由为空也展开不拒绝」与返回文案；非机器人会话猜名直调返回 `StatusError` 明示不展开。展开状态按 `(sessionID, agentTurnID)` 存内存、只活本轮，随 `turn-end` 清理。收窄仍只发生在 schema 面，不拦执行、不是权限边界。
- **preset 与升级边界**：`rpc-release` 发布 preset（`presets.ps1` 的 `$rpcAllow`）与 `examples/rpc/rpc.preset.json` 默认启用；自定义旧 preset 未启用该插件时，升级后 `agent-loop` 不再自动收窄机器人主轮工具面，需在 preset `enable` 中开启 `robot-tool-face`（完整机器人主轮行为建议同时启用 `robot-dispatch`）。已安装运行包需重新打包 `ada` 二进制后生效。
- **测试**：插件归类/模式/声明单测、挂载真实 `agent-loop` 的默认/展开/跨轮恢复/AGENT 不变/优先级顺序/直调拒绝集成测试、`agent-loop` 未挂插件不收窄守卫均通过 `go test -race`；`platform/bridge` 工具索引相关测试、`catalog` Go 清单一致性、`platform/guard`、`loader` 测试与 `go vet` 全绿。真实发布包窗口实测未做。

### 机器人主轮派发纪律与转后台软闸下沉 agent 插件（policy/robot-dispatch）

- **新增 `policy/robot-dispatch`**：Go 软策略插件（契约见 `ada_go/docs/policy-robot-dispatch.md`），按会话模式投影（`session.list` 读 `execMode=robot` 且 `kind!=task`）识别机器人主轮（含 robot 旁聊，排除编排任务、子代理与未声明模式），在 `llm/request` waterfall 请求尾部注入快速派发纪律（不写 session、不动 system 头部与 tools 前缀）；非子代理工具达 3 步或运行超 20 秒（第 2 档 6 步/40 秒，每轮最多 2 档）注入「转后台」软提醒，并经 `control/update`（`context/injected`，来源「转后台」）上报界面折叠行。只软提醒、不停轮、不拒绝工具；`control` 为可选依赖，缺席时不猜模式、不影响轮次。
- **宿主去重与网关对齐**：`ada_chat` 删除发送文本拼尾 `robotDispatchDiscipline`、20 秒转后台定时器与工具完成回调里的步数注入；此前只有桌面 `sendToBot` 才有的纪律与软闸现在对桌面、移动端网关 `session.prompt` 与直连 RPC 轮次同一口径（网关轮次的软提醒经 `applyControlUpdateToApp` 落桌面过程行并转发已鉴权移动端）。契约形态说明 `robotPreamble` 仍随宿主 preamble 发送。
- **配置与 preset**：支持 `stepThreshold`/`timeThresholdSeconds`（`0` 默认、负数关闭对应闸）、`maxReminders`（默认 2、硬上限 5、负数关软提醒）、`injectGuidance`（默认 `true`）。`rpc-release` 发布 preset 与 `examples/rpc/rpc.preset.json` 默认启用；`agent-release` 无 `agent-control` 服务不默认装载。自定义旧 preset 若未启用该插件，升级后宿主不再自带自动转后台与发送拼尾，需在 preset `enable` 显式启用；已安装运行包需重新打包升级 `ada` 二进制后才包含该 Go 插件。
- **测试与边界**：插件单测 + 真实 `agent-control`/`agent-loop` 工具循环集成测试（`go test -race`）全绿，`ada_chat` `go vet ./...` 绿、机器人模式定向测试全绿，全量 `internal/app|bot|ui` 与 HEAD worktree 逐名对比无新增失败。软闸仍是请求级软注入，不迁移前台主轮；不写 session 故历史回放不重建软提醒行（与工具索引/记忆召回 `context/injected` 同口径）。真实窗口/真机手感未验。

### 子代理异步派发 + steer + 路由 chip（批3）

- **异步派发**：`subagent` 工具新增 `async` 参数，机器人模式默认异步（立即返回句柄、后台运行、编排者先回复结束本轮释放会话），AGENT 保守同步，显式 `async=false` 强依赖等待；完成经进度事件回送（父轮已结束也送），桌面落卡片终态 + 收件箱合并汇报 + 结论进父会话下一轮上下文。异步用量归子代理卡片/收件箱，不计派发轮。并行写同一工作区无锁，派发时明示写冲突提醒、写集不重叠才并行。
- **运行注册表 + steer/stop**：同步/异步运行都登记进程内活跃注册表（重启即空、不冒充运行中）；控制层 `subagent.steer/stop/list`。面板行内与抽屉底部可给运行中/排队子代理发消息（已送达下一步读到 / 已排入启动后送达 / 失败明示，不假成功），可单独停止单个子代理。删会话/删机器人逐个停活跃子代理，孤儿完成记收件箱明示。子代理工具审批冒泡到父卡片归属，面板标明子代理可处理。
- **路由 chip**：生成中/后台运行时用户再发，输入区上方明示去向与判定理由（规则优先可解释）：补充纠正 steer 对应子代理、指名已结束续聊、新独立任务新轮派发、简单问答直答、依赖结果排队绑定 taskId 完成触发；不确定保守排队/新轮不误 steer，多活跃未指名不猜目标；点「改道」内联展开全部去向可选。
- **未验证**：真实 Windows 窗口与真实模型下异步派发/steer 送达/路由判定手感、审批冒泡真机弹窗，待五件套同批换新后实测。

### ada_pack 界面优化（去原生 header + 步骤条）

- **自绘顶栏**：Windows Frameless + 自绘最小化/最大化/关闭（关闭悬停红、最大化走原生贴靠入口），非 Windows 隐藏标题栏保留系统键并按读数留位；原生标题栏/页内顶栏/188px 侧栏三层收敛为一条 40px 顶栏（A 标 + Ada Pack + 版本·提交 + 流水线/产物/关于页签 + 状态点文案 + 三键），空白区拖拽、双击最大化，窄窗只留 A 标+页签+状态点+三键。
- **五步步骤条**：五段列表卡改横向步骤条（完成绿勾/运行靛蓝编号+光晕/失败红叉/跳过灰勾/待运行灰圈，连接线按进度填充）+ 总进度条（完成整步、运行半步）+ 一行各步详情（窄窗只留版本与当前步）；选项区仓库根与版本宽窗并排、窄窗堆叠，运行行独立成卡，日志收成一行预览点开展开。引擎/流水线逻辑不动。
- **未验证**：真实 Windows Frameless 拖拽/双击最大化/贴靠与三键手感、macOS/Linux 系统键留位，待真机实测。

### 前端插件 mygo-tsx 重构（批0–4）

- **真 TSX 运行时 ada_tsx**：fork mygo-tsx 为独立模块并加插件安全面（能力按信任裁剪、运行期限额、caller 身份 Go 侧绑定、host 方法级白名单逐调用复核）；插件包方向不变。
- **契约升级**：签名对象 format 3 + `ui.apiVersion` 2 + consent 扩维纳入 UI 运行时标识（同名能力换运行时须重新同意）；`ada pack` CLI 打包 format 3 产物（单 bundle + 摘要绑定签名），旧 format 2 产物与旧签名明示失效。
- **全量迁移**：13 个内置 UI 插件 + hello 示例全迁真 TSX 源码装载，scaffold/技能作者面同步；format 3 产物与真 TSX 源码两形态同安全面。
- **删旧层（批4）**：ada_t 的 RenderPlan 编译、`surface.js` 运行时、四渲染后端（mygoui/lobe/headless/embed 对账）与 `cmd/adat` 整删不留 shim；桌面宿主双路合并为 ada_tsx 单路，旧模板标记源码/旧清单明示拒绝并给重写重签口径。ada_t 只保留包层（清单/槽位/安装索引/信封验签）与 Lobe 主题令牌。command/bot.menu 占位组件借 dialog.layer 挂载注册回调。
- **未验证**：真实 Windows 窗口全量插件实测（窄窗/独立窗/宠物/PTY/computer_use）与真实签名包安装升级，待五件套同批换新后实测。

### mygo 迁移审计批 F 跟版 beta.17

- **全仓 mygo v1.0.0-beta.16 → beta.17**（ada_chat/ada_t/ada_mobile+mygoui fork/ada_kako/ada_pack 五模块）：上游相关包导出 API 零删除（`DragAxis` 变参放宽一处），纯升版零代码改动即全模块编译通过；mygoui 上游最新仍 v0.6.0 锁 beta.14，无适配版，本地裁剪 fork 保留（只升其 go.mod 的 mygo 版本）。
- **菜单高亮中性化**：beta.17 主题新增 `MenuHighlight`/`MenuHighlightText`（留空回退强调色满填）；桌面（ada_t lobe 令牌）与移动端品牌主题设为悬停面+正文色，右键/菜单按钮/下拉高亮与行悬停同口径，不再强调色满填。
- **编辑菜单中文**：文本输入右键菜单此前是英文（Cut/Copy/Paste/Select All）——根因是只 `SetLocale("zh-Hans")` 未导入 mygo 中文目录；桌面/移动端/ada_kako/ada_pack 补 `locales/zh-Hans` 导入（移动端同时补 SetLocale），现为剪切/复制/粘贴/删除/全选，测试断言收紧为必须中文。

### mygo 迁移审计批 C mui 减负

- **长会话帧成本下降**：对账层 props 等值跳过下发（200 行流式帧下发 604→1、帧成本约 4.1ms→0.65ms）、未查询悬停态的节点不再触发全帧重跑、消息列表上限分页（尾部 300 行窗口，「显示更早的消息」逐页展开；1000 行帧成本约 31.8ms→1.2ms，无头基准）。
- **更早消息需展开**：超过 300 条的会话先只渲染尾部 300 条，顶部按钮展开更早消息。

### mygo 迁移审计批 B 浮层收敛官方

- **下拉/用户菜单走原生浮层**：定位、翻转、夹边、跟随锚点、点外/Esc 关闭改由 mygo 原生 `ui.PopoverBase` + `ui.Placement` 负责（下拉 `MatchWidth` 与触发器同宽，用户菜单优先上方展开），手工锚定几何整删不留双实现；面板外观仍按主题自绘。右键/菜单按钮维持 `PopoverMenus` 窗口内自绘。
- **Esc 只关一层**：下拉展开时 Esc 只关下拉，不连带关新建机器人等弹窗。

### mygo 迁移审计批 A 小修

- **移动端信号跟随**：`mygo vet` 6 条清零——分组计数、能力页 Tab 计数与副标题不再冻结在首次渲染；工具结果追加图片补缩略图；最终报告与汇报投影在迟到事件到达时补展示/跟随更新。
- **BMP/WebP 真解码**：桌面/插件内联图/移动端工具图注册 x/image 解码器，白名单里的 bmp/webp 不再解不出成占位；桌面发送与选图补 webp。
- **Toast 过期移除**：桌面提示到期真移除，不再无限堆在窗口上。
- **焦点不被抢**：每帧重调 Focus/AutoFocus 只给一次焦点，用户点走/Tab 走后不被抢回；新的聚焦请求（隔帧再调）照常生效。

### 右键菜单自绘

- **PopoverMenus**：桌面各窗口（主窗/设置/插件/宠物/托盘面板）统一 `SetMenuPresentation(ui.PopoverMenus)`，右键菜单、菜单按钮与文本输入编辑菜单在窗口内按主题自绘，不用操作系统样式；锚点/翻转/键盘导航由 mygo 负责。托盘菜单与菜单栏仍由系统显示（明示保留）。
- **菜单项保真**：图标（SVG 模板图随文字/高亮染色）、Danger 红色、Checked 对勾、Disabled、分隔线与快捷键提示（尾随文本）全透传，此前 kit 层丢弃图标/Danger。beta.16 主题无 `MenuHighlight` 字段，高亮为单一强调色 Accent。

### 下拉面板锚定修复

- **根因**：onevra 与 lobe/field 两处下拉替代件把选项面板写死窗口右上角（`Right(12).Top(48)`），新建机器人思考等级等所有下拉与字段脱离。mui 新增锚定浮层几何（`PlaceAnchored`/`AnchoredOverlay`）：面板同宽左对齐贴触发器下方、空间不足翻上、左右夹进窗口、超高封顶滚动，锚点移动/窗口缩放每帧重算跟随；用户菜单 Popover 同走锚定几何。触发器补 SVG 下拉箭头。

### computer_use 手动接管与全套优化（design-computer-*）

- **手动接管**：接管开关→后端接管锁，期间机器人写操作被拒绝并记入记录、只读观察照常，关窗/卸载自动释放；接管后指针控制垫（坐标定位/点击双击右键/拖拽/滚轮/整段文本/常用键）。框架无指针/逐键事件，预览画面不能直接点按，界面已明示。
- **应用与窗口操作**：窗口切换 chips、切换/关闭窗口、停止应用、启动应用、重置桌面（新后端 `window.focus`/`window.close`/`app.stop`/`mouse.down`/`up`/`takeover.set`/`clipboard.set`，新工具 `computer_window_focus`/`close`、`computer_app_stop`，机器人参数 manual 标记被剥防绕锁）。
- **版面与记录**：页头一行、去卡片化主题令牌、操作记录人话化可展开复制、JSON 脚本收进高级折叠并运行前校验、预览档位（清晰/均衡/流畅）、底部页签布局（窄窗手动切，框架无宽度 API 已明示）。

### PTY 控制台真终端与全套优化（design-pty-*）

- **VT 真终端渲染**：插件内 `ui/vt.ts` 解析 ANSI 颜色（16/256/真彩色）/粗体/下划线、光标定位、清屏/清行、回车原位覆盖、滚动区域、备用屏、DEC 线条字符集与宽字符，等宽字体 + 光标块；不再剥 ANSI 成纯文本。引擎分片不再切断 UTF-8。
- **版面与会话**：页头一行、顶部标签页（状态点/目录名/未读点/× 关闭/改名）、… 菜单收纳次要操作、底部状态行；窗口尺寸经宿主 `window.resize` 事件下发，界面估算列行并调 `pty.resize` 跟随；窄窗 SSH 字段堆叠、芯片不溢出。
- **输入与 SFTP**：Tab 补全/↑↓ 历史/Ctrl 芯片、多行粘贴确认、搜索过滤高亮、复制全部输出（`host.pty.copy`）；SFTP 右侧抽屉（上级目录、行式多行编辑、脏标记、覆盖确认）与上传/下载（`pty.sftp.download`/`upload`，目标已存在先确认）。ada_t Text 新增 `font-family` 与 terminal/file/download/upload/copy/more-horizontal 图标名。

### 深色设计稿落地（design-dark-*）

- **批 1 令牌与代码 chip**：深色背景三档侧栏 `#16171A`/主区 `#111214`/面板 `#202226`，抬升面 `#26282E`；正文近白灰 `#D7D9DE`（标题再亮一档），次要两档 `#A7ABB3`/`#7D828C`，汇报正文走正文色不压次要色。行内代码 chip 改中性抬升底+可读强调字（深色浅靛蓝），不再取 `PrimaryBg` 强调淡底（皮肤/浅色强调下刺眼彩块的根因）；代码块中性面板底+发丝边框+圆角 6。层级：先回复折叠一行明示、摘要条单行 muted（标题与查看原文/撤销同行）、用户气泡抬升一档、改动/产物单行 muted 摘要、汇报去底部双分隔线。
- **批 2 验证行摘要**：验证折叠行改「N 项全部通过 · go test ./... · go vet ./...」式摘要（失败同理报计数+失败命令标签），命令标签剥 `$env:PATH=...`/cd/env 赋值前缀、去重限量，原始完整命令只在展开证据行看，不再截断挤进折叠行；契约核对一行状态点+摘要口径核对无误（未核对琥珀点）。
- **批 3 右侧细轨**：浮层入口（任务浮层 `chat.overlay.top_right` 开关、能力栏）收进对话区右侧 40px 细轨（发丝分隔线+中性面板钮+灰图标，宽窗 ≥1024 显示、窄窗不显示且入口回顶栏），浮层卡展开贴细轨左侧；任务/回顾浮层收起钮改灰图标无阴影，不再彩色方块悬浮。

### 评审修复：映射残余与其余项（赵云低 12+13）

- **契约/plan 映射**：契约核对要求全部关联 plan 步完成+证据佐证，任一步完成不再掩盖未完成步；plan 步 id 序号高水位落盘（`nextStepSeq`，seam/宿主同口径），删步后新步不复用旧 id，同内容多步重排按状态/证据/验收/引用吻合度继承身份不交换；`briefRefs` 三处（seam/plan、宿主、subagent-helper）统一归一（大写、去前导零 `A01→A1`、`A0` 不合法、去重上限 8）。
- **派单校验**：BotTask `briefRefs` 对照 leader 派单会话契约校验，悬空/已取代/无契约明示报错；幂等键命中但新 `briefRefs` 不同明示拒绝不静默丢；subagent 引用已取代条目进汇报风险（与 plan 步同口径）。
- **汇报重建**：收尾冻结本轮 plan 步快照与用量，抽屉续聊后重建不串后续轮 plan/用量；续聊成功同步结构化阶段结论，不停旧阶段；契约折叠摘要同时明示未完成与未核对计数。
- **任务图**：环检测报全部强连通环、传递阻塞沿依赖链进本轮风险；形态不对的 `briefRefs` 原文清洗限长限量进风险不伪造汇报行；未声明 `U<n>` 节点不再建议同 taskId 重派（兜底 id 重派不会合并，明示续派子会话或新声明）。
- **移动/界面/插件**：历史末轮进行中时已完成轮次汇报投影不整批丢失；只读总览拉取世代防迟到回包误清 busy/串面板，重开刷新明示上次总览陈旧；图标轨搜索状态跨宽度清掉不残留弹回；旧插件声明已退役槽位 `composer.stats` 跳过该贡献不整包装载失败；预算去重键带预算值，改预算后同档按新口径提醒；契约修订对账深比较，同数异文也以 run 日志为准恢复。

### 评审修复：统一继续失效/互斥与契约修订权限面（赵云高 6 + 中 7、8）

- **统一继续三件套**：shared 任务运行期间继续入口明示阻塞、不静默排队重复执行；降级继续的不可恢复原因与「先核对现状」同时进发给模型的文本；旧轮次继续入口 consumed/superseded 后失效，不按旧目标与最新契约矛盾重复派发。
- **继续其余面**：文本层直发并核对派发结果（无机器人/任务会话/待发图片明示拒绝，派发失败不报成功、不摘提示、不污染草稿、回滚本次消息可重试）；断点恢复守 shared 互斥且派发成功后才清 checkpoint 入口；抽屉续聊与主轮续派同一子会话互斥；AGENT 轻核对 plan 判定带轮次时间上界，不误报/漏报后续轮次的步。
- **amendBrief 权限与一致性**：契约修订移至独立命名空间 `ada:brief`（清单 host 声明 `brief` 经同意面，只声明 `session` 不再静默获得契约写能力，core/plan 改声明 `brief` 不再声明 `session`）；投影不再丢 `supersededBy`、条目文本限长与修订上限对齐 200，agent 侧校验与宿主等价、串行分配 id，宿主复核 id 不一致拒绝留痕不改号；事件读取失败明示报错；正常路径被拒修订写留痕事件进汇报风险。

### 插件界面统一风格（设计稿 design-plugin-*）

- **批 1 令牌与约定**：扁平令牌补齐 P0 组下发插件——中性实心 `solid/solidHover/solidActive/solidText`、行填充 `fillHover/fillSelected`、`divider` 发丝线、皮肤感知的 `controlBorder/controlBorderHover`、强调色文字档 `accentInk/accentInkHover/accentInkActive`（与 accent 填充上的前景 `accentText` 分开），另加 `fontPageTitle`(15) 与 `radiusDialog`(12,仅弹窗)。`TextInput` 新增 `password` 掩码档(可 `a-bind:password` 动态显示/隐藏)。插件文档修正过期口径(默认靛蓝、圆角上限 6、删回退色写法)并写明共享样式约定:整页宿主画页头不重复标题、去卡片化行式列表、发丝线分层、分段控件、标题 15/600 正文 13、阴影只给浮层。
- **批 2 整页统一骨架**：MCP/定时/索引/进程/RPC 五个 `page.main` 整页按设计稿重排——去掉与宿主页头重复的大标题与三层卡（外框卡→分区卡→行卡），统一为分区标题 13/600 + 发丝线、行式列表（状态点 + 名称 + 次要说明 + 右侧 accentInk 行内动作，带 role/label）、悬停 `fillHover`/选中 `fillSelected`；RPC 连接方式改 `Segmented` 分段控件，中继地址/房间号并排，访问令牌默认掩码 + 显示/隐藏切换，底部状态行 + 刷新状态；索引试搜工作区选中走 `fillSelected` 不再描边染色。
- **批 3 弹窗/浮层对齐**：消息总线与提问弹窗保持圆角 12、标题 15/600，关闭钮圆角 6 + `fillHover` 悬停（修 bus-panel `hover-background="theme.border"` 字面量 bug，该悬停此前从未生效）；任务/回顾浮层与收起图标圆角收至 6、阴影只留浮层、悬停改 `fillHover`、分隔线改 `divider`；提问选项选中改 `fillSelected`；全部插件界面（宠物除外，批 4）硬编码回退色清零，只用下发令牌。
- **批 4 独立窗与宠物**：PTY 与 computer_use 窗头统一（28 图标块圆角 6 + `fillSelected` 底、标题 15/600、副标题 12），卡片圆角收至 6，会话选中改 `fillSelected` 无描边染色、悬停 `fillHover`，成功色走 `successText`，SSH 密码输入改掩码档；computer_use 预览区保留深色底（屏幕语义）圆角收至 6。宠物双文件抽 `pet-shared.ts` 共享核心（状态/形象/机器人/消息/轮询，差异以参数传入），宠物大圆角与阴影保留观感，回退色清零。

### 评审修复：网关鉴权与验证/契约自证收紧（赵云静态评审高 severity 1-5）

- **网关未鉴权通道关闭**：聚合网关连接只在 hello 鉴权通过后发布，出站 update/会话创建/汇报投影与反向权限/提问请求只认已鉴权连接，无已鉴权连接 fail-closed；错误令牌摘掉旧信任，断开即清。无令牌配置也要先 hello。
- **契约修订不继承类别**：`brief_amend` supersede 新条目一律 custom（重放同口径），不继承 disclosure/conclusion/validation/change，任意新文案不能靠汇报段落或无关验证/改动自证完成，只认 plan 证据佐证。
- **验证命令注入与伪造收紧**：子模块验证命令目录名恒双引号引用，含控制字符/换行/展开字符的目录名不发现命令；宿主验证改结构化识别（段首程序+子命令/脚本白名单，`echo "go test"`、`npm run deploy` 不算），`|| true`/`;`/管道掩盖退出码的完成不记通过；结局按模块+类别记录，异类/异模块/写入前通过不清失败、不抑制无验证提醒。
- **折叠去重保事实**：验证折叠摘要以原始验证记录为准，同源去重不把有验证变无验证记录，验证失败行不被去重/风险抑制吞掉。

### 机器人模式优化批 G：契约 append-only 修订（brief_amend）

- **只能新增/supersede，不能删改验收**：新增 `brief_amend` 工具（core/plan，登记工具暴露清单）——执行中调整契约只能新增交付/验收条目、或以新条目 supersede 同段现行条目（必填 reason），防模型降验收门槛自证。新条目 id 按现行契约分配不复用旧 id，supersede 新条目一律 custom 不继承旧类别（见上方评审修复）；旧条目原文保留标 `supersededBy`，汇报核对以新条目为准并明示取代关系与原因（旧条目不计分母/未完成），被拒修订尝试留痕进汇报风险，plan 关联旧条目明示改关联。
- **链路与真相**：`ada:brief.amendBrief` 按契约投影+本轮修订事件校验并写 `plugin:brief/amended` 会话事件，宿主复核后 append-only 落契约并写 run 日志 `brief/amended` 事件；崩溃对账以日志修订为准恢复投影。模式感知投影（带 `amendments` 留痕、条目上限 16）、汇报核对、移动汇报投影三处同口径；继续未完成继承契约改深拷贝，续跑修订不串改上一轮。无契约（AGENT）报错不伪造，不拒绝其它工具、不停轮。

### 机器人模式优化批 F：移动端协议（选模式/汇报投影/只读总览）

- **只读总览（F-3）**：网关新增唯一只读方法 `client.overview`（白名单 9→10 方法），移动端机器人行收件箱图标页内展开面板只读展示任务收件箱（未读/待汇报计数、点条目开来源会话）、断点恢复状态（可恢复/不可恢复、计划与已完成写入计数、未知写入明示）与四块常驻记忆（带来源、不带桌面路径）。严格只读先行：不标记已读、不改记忆、不发起恢复——恢复涉及写入幂等与跨端一致，面板明示桌面一键恢复（已完成写入跳过）防重复续跑，不给假按钮。
- **汇报投影下发（F-2）**：桌面汇报折叠行纯逻辑下沉 `app/report_fold.go` 单源（桌面汇报卡改薄包装，渲染不变），网关以 `control.ReportProjection` 把定性/待办/契约核对/验证折叠行（状态点+摘要，点开证据）/用量一行下发移动端只读渲染：`session.load` 的 `reports[]` 随历史带回按轮次序号对位，移动端发起轮次收尾实时推 `report/projection`，桌面发起轮次重拉历史到达；AGENT 只在轻核对异常时一条核对行、正常静默。移动端不重算判定，旧端忽略未知字段。
- **选模式新建（F-1）**：移动端机器人行「+」改为页内展开选模式面板，创建前明示落成主会话/旁聊与「模式创建时定性、之后固定，换模式需新建会话」，点机器人模式（先回复→后台执行→汇报）/AGENT（全展开）即经网关 `session.create` 新增 `execMode` 字段定性，回包与 toast 明示已定性；非法模式网关明示拒绝不建会话，旧移动端不带字段按机器人默认/类型定性不变。选模式只加字段不加方法（白名单扩到 10 方法在 F-3）。

### 机器人模式优化批 E：会话级任务图与预算软反馈

- **会话级任务图**：`taskId` 改为会话内唯一标识，宿主按 `taskId` 跨轮合并子任务图——跨轮 `dependsOn` 直接引用上轮节点不再报未声明；跨轮重声明是更新/重试同一节点（状态认最新、留空字段保留旧值），同轮重复仍保留进风险、之后单声明合并回一个；未声明子任务给会话唯一 `U<n>` 兜底不合并。状态合并口径明示（已完成保持、下游按最新依赖现算阻塞/等待）。下一轮 preamble 带合并图现状与调度建议（已完成勿重派/失败续派或重试/被阻塞先解依赖/可立即派/等依赖别抢跑，点名有上限明示省略），统一继续与断点恢复的续跑提示带同一份建议；看板与后台弹窗展示会话合并图（弹窗合并到本轮为止），汇报风险只报与本轮有关的问题不重复刷旧账。只建议不硬拦、不停轮。
- **预算软反馈**：单轮 token 预算从「超阈值一条里程碑」升级为 80%/100%/200% 分档（抄思考软预算先例）——80% 提醒规划收尾、100% 注入收敛、200% 强收敛只做收尾，经现有上下文注入通道送进正在生成的本轮（过程留折叠注入行），同时一条「成本」里程碑合并汇报；每档每轮至多一次、一跳跨多档只报最高档不刷屏，注入不可用明示未注入不反复重试。配预算时 preamble 带预算口径与上轮占比，汇报成本行补预算占比/超软预算明示。全程软提示不停轮、不拒绝工具。

### 机器人模式优化批 D：统一继续与 AGENT 轻核对

- **统一继续**：一轮结束只有一个继续入口，app 层 `ContinuePlan` 解析器自动选层——断点恢复 > 继续未完成 > 失败子会话续派 > 不可恢复降级明示；界面一个主按钮 + 副文案明示语义（断点跳过已完成写入/新开一轮带已收集内容/childSessionId 续派/降级不跳过写入先核对现状），汇报卡整删独立继续按钮，后台弹窗同一方案同一按钮。不可恢复不再压住继续入口，无降级内容只明示原因不给假按钮；草稿未清空明示拒绝不覆盖。
- **抽屉续聊重建汇报**：子会话续聊成功后重建父轮次汇报（子任务未完成消失、已收集结论更新、契约核对现算，插件段与成本冻结值保留），汇报收敛后继续入口自动消失。
- **AGENT 轻核对**：AGENT 轮次只在异常时（有写入无验证/验证失败/plan 未完/子任务失败）出一条折叠核对行，正常静默；判定与机器人汇报同源（自报验证不算数、验证结局按模块），不动模式定性、不拒绝工具不停轮。

### 机器人模式优化批 C：映射补齐与验收接入

- **任务图映射**：subagent 任务图解析并渲染 `briefRefs`/`expectedOutput`（图行呈现契约条目/预期产出/汇合条件）；重复 `taskId` 两节点都保留不静默覆盖、依赖认先声明者，重复/自依赖/未知依赖/`briefRefs` 悬空（对照本轮契约）/形态不对/环/阻塞统一进汇报风险，只明示不硬拦不停轮；兜底 id 避开已声明 id 不假报重复。
- **BotTask briefRefs**：`bot_task_assign` 可选带 `briefRefs` 关联 leader 任务契约条目 id，工具 schema→RPC→`BotTask` 落盘→成员 prompt→任务列表全链路透传，验收对照条目核对；形态不对/超上限报错不建任务，旧任务无字段兼容。
- **plan 步稳定 id**：步加可选 `id`（旧事件兼容）：`plan_set` 缺 id 时按内容继承上一版同一步 id、新步发新号不复用已删步 id，重复 id 报错；`plan_update` 可按 id 定位；宿主投影/恢复补号、时间戳与收件箱去重认 id。
- **验收对照与书写减负**：契约核对带验收口径（步级 `acceptance` 或契约条目本身），汇报卡与工作台呈现「验收/证据」对照，plan 步 `briefRefs` 悬空进风险；preamble 与工具说明明示带 `briefRefs` 时 `acceptance` 可省略。

### 侧栏层级、输入区去重与窄窗图标轨（设计稿批 2）

- **侧栏层级**：机器人下主会话/旁聊靠引导线+缩进+字重分层（不用卡片），机器人模式默认不打标、只有 AGENT 会话带行尾小字标，选中会话浅灰底+左侧 2px 靛蓝条，长标题截断给时间留位；任务收件箱未读改靛蓝徽标。
- **输入区去重**：「上下文」只留输入框内右下一处（与 Enter 发送提示同行），整删框下整行用量（session-stats 的 ui 段与 `composer.stats` 槽位）与框上上下文浮标插件 token-weather；缓存命中看汇报用量行，footer 只留版本+五件同批。`host.usage.get` 数据面保留给插件。附件/+ 保持。
- **窄窗图标轨**：窗口窄于 900 时侧栏收成约 56px 图标轨（新建/机器人/搜索/收件箱/插件/用户图标化，选中条与未读徽标保留，搜索走轨侧单层浮层），主区不挤叠；宽窗恢复完整侧栏。主窗口最小宽 920→640。

### context-inject 发现档位、清单一致与 TS 字面量门禁加固（赵云评审 5/10/11）

- **AGENTS.md 默认只识别根目录**：`discoverAgents` 改三档——`"root"`（新默认）/ `"nested"`（根+一层子目录，须显式开启）/ `false`（只读配置 files）；旧配置显式 `true` 视为 `"nested"`，未配置按新默认 `"root"`，`nestedAgents:true` 为别名。发布 preset 显式写 `"root"`；root 档注入段明示子目录 AGENTS.md 未自动注入、进子目录前先读。
- **注入清单与截断一致**：`maxBytes` 按 AGENTS.md > 静态 text > 其余文件逐段分配，截断/未注入/超发现上限（8 份）在注入文本尾部逐个点名，上报界面的清单只含实际进入最终文本的文件并附注；每轮 `llm/request` 按目录清单签名（size+mtime）缓存拼好的文本，签名不变不重扫重读（`DirEntry` 补 `ModTime`）。
- **TS 字面量漂移门禁加固**：扫描面扩到 `examples/`，单引号/模板字面量/字面量拼接/常量引用等写法一并解析核对，无法静态解析的 invoke 首参直接变红，不再能靠换写法绕过词表核对。

### 模式投影与工具声明评审修复（赵云评审 2/6/7/9）

- **validation 自报不作数**：插件声明 `validation` tag 只让汇报标来源（插件 id，未声明明示）列进验证段，不单独判契约验证条目完成、不抑制「有写入无验证」风险、不清先前验证失败；宿主核对只认自己观察到的验证（内置 shell 已知验证命令）。工具 `readOnly`/`source` 声明快照随 tool/call 透传宿主卡片与 run 日志（指针区分声明 false 与旧记录未知）；声明非 write 但 `readOnly:false` 保守按有副作用记，中断未等到结果进 UnknownWrites 先核对现状。
- **总线不广播契约目标**：turn 事件 attrs 去掉 `briefGoal`，只带 `execMode/kind/briefKind` 分类可 where 过滤；契约目标走 `ada:session.current().brief` / `host.sessions.current` 定向投影。
- **agent-control 投影竞态**：prompt 逐轮刷新模式投影改为锁内赋值、本轮用锁内快照，list/load/info/inject/updates 锁内读，并发测试 `-race` 守住。
- **brief 投影不过期不透非法值**：会话投影只认最近一轮契约，无契约轮不展示旧契约、找不到轮次不借旧契约；session 事件变化键含契约分类/条目 Kind/边界/需拍板。agent 侧 create/prompt 对 ExecMode/Kind 枚举外（含超长）明示拒绝、旧值归一，brief 体积超限明示、Kind 非法净化丢弃；`ada:session.current()` 与 SessionInfo 透出前枚举净化限长。

### 工具语义声明与耦合清零（契合改造批 4）

- **工具 tags 声明**：工具注册带 `tags:["write"|"validation"]`（TS `ctx.tool` spec / Go `tools.ToolDef.Tags`，注册期归一校验、写错报错不静默丢），随 tool/call 事件快照透传宿主卡片与 run 日志；机器人汇报改动/验证段、验证闭环、副作用幂等键判定认声明，第三方工具声明后与内置同口径进段。写死名单降级为内置默认 tag 兜底（只对未声明 tag 的调用生效，含 run_shell 命令级验证判定并明示）；未声明的第三方工具不猜，声明了以声明为准。内置 write_file/edit_file/image_edit 已声明 write。
- **共享词表单源**：`ADA_BOT_*` 身份变量、ExecMode 枚举、宿主反向方法名进 `seam/control` 词表（不进 kernel contract v1），桌面常量/supervisor 注入/bridge 白名单/ada_go 装配/移动端/hello 登记表与 handler 注册全部引用常量；TS 侧由 sdkgen 生成 @ada/sdk 联合类型（`BotEnvName`/`ExecMode`/`HostReverseMethod`/`ToolTag`），内置 TS 插件的 invoke/ADA_BOT_* 字面量有扫描门禁核对在词表内，漂移变红。
- **契约条目 Kind**：`BriefItem` 加结构化 `kind`（change/validation/conclusion/disclosure/custom），汇报核对认 Kind 不认中文文案子串，改模板措辞不再静默失效；旧数据无 Kind 按精确模板文案推导，自定义条目只认关联 plan 步证据。投影三处（桌面/control/session）同步带 kind。
- **subagent 结构化阶段结论**：`seam/subagent` Result 加 `stageConclusion`/`limited`，provider 到限时填写，透传进工具 details，宿主汇报优先读结构化字段；`【阶段结论】`/ELIMIT 文本标记清洗只兜底旧记录/旧 agent，明示退役口径，不再新增依赖标记的判定。

### 插件汇报段与 preamble 段贡献（契合改造批 3）

- **汇报 Extra 段**：`ExecReport` 加 `Extra []ReportSection{pluginId,title,lines}`。插件 turn-end 前经 `host.report.section`（UI 插件，核对已装载）/反向方法 `report.section`（agent 侧，桌面 hello 扩展 `report`）提交，宿主按轮归集、限长（每轮≤6 段/每插件≤3 段/标题≤40 字/每段≤8 行/每行≤200 字，超限明示报错）、同标题更新、渲染恒标来源且排在判定段之后（汇报卡与后台弹窗同口径，空段不展示）。判定字段（结论/契约核对/改动/产物/验证/未完成/风险/成本）不开放写入：入参形状无此字段、反向方法严格解码多带报错、标题撞宿主段名拒绝，防自报达成。旧汇报/旧 run 日志无 Extra 照常展示与对账。
- **preamble 段注册**：桌面 preamble 段表开放插件注册（`host.preamble.register/set` + 反向方法 `preamble.register/set`，hello 扩展 `preamble`）：声明段名/顺序带（只许 `context`/`tail`，落在内置 8 段全部之后，插不到契约/判定段之前）/适用模式（robot/agent/both），预提交文本（≤2000 字、每插件≤4 段、空文本撤回；UI 侧可全局或按会话，agent 侧只作用于绑定会话），宿主 beginTurn 以只读 Turn 摘要（批 1 投影）取文本拼入。同步回调插件不可行（UI 线程死锁/反向通道单向），故注册+预提交；取文本失败/超时明示成段内注记，不阻断轮次、不停轮。缓存口径：随用户消息 user 角色进历史尾部、永不进 system 头部，易变用 tail 带；注入确认/回滚与内置段同路径。内置 8 段顺序不变。
- **两层边界**：桌面 turn 层 preamble 段（每轮、user 尾部、模式/契约感知）与 agent 层 `ada:prompt.section`（system 头部、会话冻结、无模式感知）分工写清，`llm/request` waterfall 与 `host.context.insert` 一并对照。口径单源：技能 `ui-plugin.md` §3.3/§3.4、`host-methods.md` §5。
- **consent**：`host.report.section`/`host.preamble.register`/`host.preamble.set` 经 uiCapabilities、`report.section`/`preamble.register`/`preamble.set` 经 hostMethods 扩大——agent 不能自批。

### 插件指令与里程碑贡献（契合改造批 2）

- **输入区指令开放**：`command` 槽位接线（此前只注册不渲染、emit 只落日志的半成品静默无效果整改）：插件在 `ui.slots` 声明 `{slot:"command",component,title,description?,order?}`（`description` 为清单加法字段，title≤60/description≤120 校验期限长），宿主在「+」指令面板与内置摘要统一画菜单（内置在前、说明行标来源插件、键盘上下/回车/Esc 不变），选中回调 `ctx.on('command',{component,session})`（session 带批 1 模式投影），触发失败/成功 toast 明示。`ctx.emitHost('command')` 明示不受支持。
- **里程碑进收件箱**：新增 `host.inbox.record`（UI 插件，`ui.capabilities` 声明）与反向方法 `inbox.record`（agent 侧，`hostMethods` 声明，桌面 hello 扩展 `inbox`）：插件只报本地 kind，宿主命名空间化 `plugin:<id>/<kind>`（报不出宿主种类/别的插件 kind），归属当前机器人（任务会话归 leader），Key 去重、合并汇报、静默时段、通知开关与上限沿用收件箱既有策略；标题≤120/正文≤300 超限明示报错不截断，UI 侧核对 pluginId 已装载。
- **consent**：指令贡献进权限面（assemble Surface/reload gate/install 同意三处同口径，新增/改标题算扩大）；`host.inbox.record`/`inbox.record` 分别经 uiCapabilities/hostMethods 扩大——agent 不能自批。口径单源：技能 `ui-plugin.md` §2.4/§3.2、`host-methods.md` §5。

### 插件模式感知只读面（契合改造批 1）

- **投影面**：`execMode`（robot/agent）/`kind`（main/side/task）/`brief`（任务契约只读投影，限长、无契约缺省不伪造）以纯加法字段透出到 UI 插件快照（`host.sessions.list/current`、`host.bots.list` 的 `defaultExecMode`）、`message.renderer` props、宿主 `session` 事件、总线 turn 事件 attrs（`briefGoal/briefKind` 可 where 过滤）与 agent 侧 `ada:session.current()`（经 control 层 create/prompt 加法字段声明落会话 Meta）。插件按模式分流不再解析 preamble 文案嗅探；不进 kernel contract v1，状态真相与呈现骨架留宿主。口径单源：技能 `ui-plugin.md` §3.1。

### 状态所有权定版与崩溃对账（重构 2）

- **定版**：run 日志=控制面真相（run/start 带模式/契约快照，收尾先落 run/report 汇报快照再落 run/end）、`state.json`=投影（原子写+fsync，`nextId` 高水位永不回退）、workbench=可丢弃重建（plan/deliverable 宿主段可重建，notes/errors 丢了重建空壳并明示）、记忆块=常驻真相（对账不覆盖）。写入顺序定版：投影落盘→preamble 副作用→run/start→checkpoint→汇报拼装→汇报快照→run/end→投影落盘。详见 `ada_chat/docs/state-ownership.md`。
- **启动对账**：孤儿 run（日志有投影没有）物化回会话可见/可恢复，用户已删（墓碑事件/高水位判定）不复活，无主孤儿明示日志位置；成功轮次投影陈旧时正文/汇报按快照恢复不丢汇报，旧日志无快照重建汇报并明示；编排任务状态以 run 结局为准、copy 副本应用不自动重做明示人工核对；workbench 按记忆块指针重建，task 指针失效清条目明示。修复汇总一条启动明示，二次重启幂等，首启静默。
- **验收**：崩溃注入矩阵（各写入点模拟杀进程后重启对账）落 `state_reconcile_test.go`，覆盖孤儿/快照/三结局/主备损坏/tmp 残留/workbench 删除/记忆常驻/墓碑/摘要/任务修复/旧日志退化。

### 缓存命中骤降治本

- **尾部易变段改 user 角色**：计划、记忆召回、后台结果、总线消息、思考预算告警原以 system 角色追加在请求末尾，不少网关会把所有 system 消息合并提到头部，每变一次废掉整段历史前缀缓存（实测 plan 更新后下一步 97% 命中骤降到约 6k token，50 万上下文一次约 40 倍扣费）。现统一 user 角色尾部注入（`appendSystemSection` 与 agent-loop plan 渲染），标记文本不变。
- **头部注入按会话冻结**：工作区上下文、技能清单、工具索引在会话中途变化（改 README/新建技能/动态装配插件）不再改 system 头部，变化只在尾部短提示、模型需要时重读/查找；新会话读最新版。头部注入改 mandatory，不再 best-effort 跳过造成忽有忽无。
- **骤降明示**：用量行在最近一次大上下文调用命中 <50% 时直接标「缓存骤降」，弹层给出最近一次缓存/输入量与可能原因，不被本轮累计摊平藏起来。
- **五件套版本检测与全局 footer**：桌面启动逐件跑 `--version` 核对提交（ada_chat/ada/ada_pty/computer_use/ada_index + plugins/ 计数），全局 footer 常驻窗口底部展示桌面与 ada 运行时版本+提交（替代侧栏版本行，用量/缓存行仍在输入框下方不重复），不一致/缺失/旧版未报告时 footer 警告态、点开单层弹窗看五件明细与换新指引；设置→关于逐件列版本·提交·构建时间（同批绿、不一致红）。已连接机器人再以 hello 报告的运行时版本/提交复核，文件同批但旧进程未重启同样警告。`ada --version` 与各 sidecar 统一一行口径「名称 版本 提交 构建时间」（ada_pty 此前连提交都不报，三条构建路径 ada_pack/package.ps1/build.bat 一并补注入）；旧 ada 不认 `--version` 时探针回退 `ada version` 子命令解析旧格式。
- **运行时同批交付与核对**：尾部段/头部冻结的修复都在 agent 运行时 `ada.exe` 里（agent-loop 与 `ada:prompt` shim 是 Go 内置插件），只换桌面四件套+`plugins/` 时机器人仍跑旧运行时、修复不生效（2026-12-26 晚实测 plan 更新后仍连续骤降）。`ada_pack` 桌面目标现默认带上同提交的 `ada` 运行时；hello 应答新增运行时提交号，能力抽屉核对与桌面提交不一致/旧运行时不报时明示。连续请求前缀逐字节稳定回归用例钉死请求构造层。

### 记忆分层与文件化任务工作台（批 D）

- **四块常驻记忆**：persona（SOUL.md，只许用户写）/ user / project（按工作区分文件）/ task，Markdown 文件一行一条带来源/时间/重要度审计，容量上限（4096/2000/3000/2000 字，单条 ≤300），超限按重要度淘汰并记账明示、不无限膨胀；桌面「记忆」页顶部查看/编辑/删除/添加（页内展开）。`memory_write(block=…)` 与回顾按块落盘，persona 机器人/回顾写一律拒绝。
- **任务工作台**：机器人模式长任务在家目录 `data/tasks/session-<id>/` 建 plan（宿主快照）/notes/errors/deliverable 四文件，不污染用户仓库；轮次结束契约核对追加进 deliverable。临时过程只进任务文件，回顾只沉淀稳定事实与可复用做法。
- **恢复注入**：新会话/宿主重启后首轮注入记忆块+最近任务摘要（目标/已完成证据/未完成步/目录），块变化重注入、未变不重复；压缩后按每轮 preamble 的工作台路径重读四文件。

### 后台任务收件箱与里程碑汇报（批 C）

- **任务收件箱**：侧栏底部入口（未读计数）+ 单层弹窗。子任务（subagent/编排任务）完成、失败、需拍板（提问/审批等待）与里程碑（计划确认、关键产出、阻塞）进入收件箱，普通工具流水不进；条目随 `state.json` 持久化并按 key 去重，同一任务不重复通知。弹窗可定位查看子会话、查看任务、打开来源会话（先关弹窗再跳转，深度 ≤1）。
- **合并汇报**：主会话空闲时自动收敛成一条合并汇报落主会话；忙碌时只攒不弹，空闲后合并成一条，离开回来只看到这一条；无新结果不通知。本轮汇报已覆盖的里程碑不重复通知，需拍板回答后移除不留过期通知。
- **频率/静默限制**：收件箱弹窗内可关闭通知（关闭后仍记录）、设合并窗口（立即/1/5/15 分钟）、设静默时段（22:00–08:00/23:00–07:00，时段内攒着结束后合并）；提问/审批弹窗不受影响。

### Run 事件与断点恢复（批 B）

- **Run 事件日志**：每会话一份 append-only JSONL 落机器人家目录 `runs/session-<id>.jsonl`（seq 单调、半行容忍、每条 fsync，口径与 session-jsonl 对齐），记 run/step checkpoint/tool/subagent/decision/artifact 控制面事件；不记正文增量与工具原始参数，写入只记幂等键哈希+改动文件。日志写失败不阻断任务、不停轮。
- **断点恢复**：开始了没结束的一轮（杀机器人进程/应用重启/连接断）重启后在原消息挂恢复提示（最近 checkpoint/计划进度/已完成写入数），一键带断点上下文续跑并沿用同一任务契约；已完成写入以幂等键清单明示跳过不重复，结果未知的写入先核对现状。后台执行弹窗新增「运行记录」段，与恢复提示同一事件源。
- **不可恢复明示**：工作目录不存在、日志损坏/缺开始事件、托管任务会话时明示原因，会话与记录保留；普通失败与手动停止不冒充断点恢复。幂等是完成标记+核对跳过，非工具层硬拦截。

### 任务契约与产物化汇报（批 A）

- **TaskBrief 契约**：机器人模式接活生成任务契约（目标/交付物/验收/边界/需拍板项，随本轮消息落盘，用户明说验收并入，继续未完成复用同一契约）；先回复按契约确认目标/交付物/验收，宿主兜底同步，不再模板承诺。AGENT 模式不强制契约。
- **贯通 plan/子任务**：plan 步骤新增 `briefRefs` 关联契约条目 id（seam 校验形态、TS 工具、桌面映射与展示全链路，旧事件兼容）；subagent 派单新增 `briefRefs`+`expectedOutput`，prompt 明示契约条目与预期产出，details 留痕。
- **产物化汇报**：结论/契约逐项核对（完成/未完成/未核对，证据只认关联 plan evidence 与真实工具记录）/改动文件+diff stat（按写入工具参数计）/产物路径或链接/验证（真实命令+结果首行）/未完成/风险；无改动不展示改动段不伪造，未核对项进风险不冒充完成。后台执行弹窗执行中展示契约、完成后同口径汇报。旧会话无契约字段照常展示。

### 移除桌面新建技能

- **桌面不再手动新建技能**：能力抽屉右上角「新建技能」按钮与新建技能弹窗整删，能力列表/明细查看、重新扫描与技能自检保留；技能只由机器人/AGENT 经 `skill_scaffold` 等工具创建（回顾落技能的宿主路径不变）。

### 界面去 AI 味（按 design-plain 设计稿）

- **中性灰阶 token**：默认外观整屏暖砂/赤陶退场，改 side/main/border/text/sec/ter 五档灰阶（浅色 `#F5F5F6`/`#FFFFFF`/`#E4E4E7`/`#1B1B1E`/`#62626A`/`#9B9BA2`，深色 `#141517`/`#1A1B1D`/`#28292C`/`#ECECF0`/`#A8A8B0`/`#6E6E76`）；默认强调色靛蓝 `#5E6AD2`（深色 `#828FFF`），只绑模式标识/未读/运行状态与焦点/链接。旧主色预设（含赤陶）保留为个性化选项，已保存偏好不迁移；皮肤包保留作者 palette/accent/圆角，只有默认原生外观走灰阶，皮肤目录默认项改名「A哒 · 原生」（持久 ID 不变）。
- **去卡片化**：主区全幅铺开不再套圆角卡片外框，与侧栏只留发丝线；汇报改上下发丝线纯文本段（段名弱化、条目短横、继续按钮中性实心），状态行只留状态点+灰字，用户气泡一档浅灰无描边；顶栏模式 chip 与任务/技能描边按钮改纯文字；输入区去 pill（上下文纯灰字）、发丝边、零阴影。圆角上限 6px（输入框 8px 例外），阴影令牌透明、宿主显式阴影全删（皮肤同样生效）。
- **左侧密度**：品牌行细线方标+「本地」弱化+分隔线，新建区纯文字行（无白底描边卡，switch 无文字保留），选中行一档灰底（去白底 pill+主色竖条），会话行高 27px，未读加粗+强调点，图标细线无色块底衬（机器人身份色只留字形）。

### 文件工具治本

- **edit_file 自动 CRLF 归一**：文件为 CRLF 时 `old`/`new` 直接用 LF 即可，宿主自动转换匹配并保持文件原换行写回，不再要求模型发 `\r\n`（字面转义 `\r\n`/`\t` 也会被还原后匹配）；混合换行按命中种类转换并在结果里明示。未命中错误附相近行原文片段（行号+原文），可直接照抄重发。`ada:fs` 的 `edit()` 返回改为 `{replacements, note}`。
- **read_file 改行语义**：`startLine`/`endLine`/`limit` 都是行数（旧 `offset` 等同 `startLine`，不再是字节偏移，不兼容旧字节分页）；单次 32 KiB 字节封顶，截断明示总行数与续读 `startLine`，整文件读完原样返回。模型一次读够目标段，不再小步字节分页。
- **纪律/技能文案去监听表述**：工具纪律标题改「工具纪律(行为契约):」（旧标题同步时仍可识别替换），条目去掉监听提醒/correct/熔断/打回说法，补 edit 换行与 read 行语义口径。

### 移除阻断闸

- **探索硬闸/熔断/完成打回整删**：探索预算收窄工具面已随监听移除；agent-loop 同类失败熔断、累计预算、相同失败调用短路、只读推进提醒、完成判定打回（plan 未满足/无正文打回续跑）全部移除，`maxRepeatedFailures` 配置与 `RunOptions.MaxRepeatedFailures` 一并删除。同类失败连续第 2 次起只在错误结果里附换策略提示，模型可继续；完成差距（plan 未完成/缺证据/写后未验证/无正文）只写进回合小结明示未完成。保留：60 分钟收尾保底、思考软预算降档、工具错误可操作化、subagent 防失控限额（120 步/1800 秒）、ask/审批。保留机制不拒绝工具调用、不停轮（用户手动停与收尾保底除外）。

### 移除监听器

- **监听功能整删**：`watch-policy` 插件、宿主慢路单机器人监听（hint/warning/correct 注入、监听事件落盘、每机器人开关）、`watch-panel` 监听面板与 `host.watchPanel.*` 通道、leader 后台任务提醒（扫描循环、编排/全局开关与阈值、`ADA_BOT_TASK_WATCH*`）全部移除，不留别名/shim；旧 `state.json` 里的 `watchOff`/`watchEvents`/`watch`/`watchCount` 等字段直接忽略。看板移除监听事件区，机器人对话框与协作页移除监听开关，内置 UI 插件口径 15→14。leader 仍可用 `bot_task_progress`/`bot_task_steer` 主动监控纠偏。
- **思考软预算保留并迁出**：原 watch-policy 内的思考降档独立为 `reasoning-budget` policy 插件（配置键不变：`reasoningBudgetTokens`/`reasoningEffort`），preset 与发布 preset 同步改名；超预算逐级降档并明示，不停轮、不拒绝工具。

### 机器人模式优化

- **汇报质量**：结论段不再塞中止/错误原文（占位正文识别后用已收集子任务阶段结论组织，机器标记清洗），失败原因人话化，子任务未完成项用描述标签不用原始 JSON；四段空段不展示「无记录」占位（旧汇报占位同样过滤）。
- **先回复质量**：preamble 要求确认理解（不复述原话）+打算+粗略预计；宿主兜底同步不复述问题。
- **后台可见性**：状态行显示正在跑的子任务（并行几个、谁在跑、最久已跑多久），不用展开过程。
- **失败收敛**：汇报有未完成时给「继续未完成」一键入口，带未完成项与失败子任务的 childSessionId 续派同一子会话，不从头重做；输入框有草稿时不覆盖。

### subagent 限额放宽与子会话续聊

- **限额只作防失控兜底**：分析类长任务确实需要较长调研时间，子代理默认步数 16→120、超时 180 秒→1800 秒（发布 preset 三档案同口径，工具面超时 1860 秒；档案 `maxSteps` 负数不限）。步数/超时到限回阶段结论不再计入父轮同类失败熔断，监听注入收敛指令让父会话基于已收集内容汇报；机器人模式汇报保底拼入子任务已收集结论与未完成项，不零回答。
- **子会话可续聊**：父会话续派传 `childSessionId` 复用同一子会话带上下文继续（校验父子关系，范围按档案重施）；桌面子会话抽屉底部可继续发消息给该 subagent，创建/续派时落盘的档案范围记录供控制层按原范围续跑，旧子会话无记录时明示拒绝并指引父会话续派。发送与回复回写工具卡片，状态可见。

### tool_calls 配对修复

- **注入插队不再整轮 400**：监听 correct/wake/用户补充经 session.inject 在工具执行期间落盘 user 消息，插在 assistant tool_calls 与 tool 结果之间，端点以 insufficient tool messages 整请求 400 整轮中断。出站前两层修复（agent-loop render + llm-openai wire）：结果挪回调用之后、缺结果补占位（明示不要假设已执行成功）、孤儿结果降级 user 文本、空/重复 tool_call_id 合成改名、无名调用丢弃；上游返回的空/重复 id 在 provider 归一、流式 index 跳号不丢调用。配对 400 文案人话化并给下一步。

### 主会话/旁聊与机器人/AGENT 对话模式

- **主会话+旁聊**：每机器人一条主会话承载主线/plan/记忆，点机器人与跨机器人投递落主会话；其余普通会话是旁聊支线，不污染主上下文。旁聊结论可带回主会话（生成中注入/空闲待注入）、转正（原主降旁聊）、丢弃。旧数据恢复时最近更新的未归档会话归一为主会话，不丢数据。
- **机器人/AGENT 对话模式**：创建时选定、之后固定（侧栏顶部左边新建机器人/新建 AGENT、右边无文字 switch 关=机器人/开=AGENT，主会话按选定模式定性，标题栏只展示标识；右键只保留一个「新建旁聊」，模式跟随 switch 当前状态）。机器人模式 AI 先简单回复→后台执行→最后汇报（结论/改动/验证/未完成）；AGENT 模式全展开。ask/审批/强纠正冒泡不吞，监听与硬闸照常。
- **移动端**：协议带 kind/execMode，目录主会话优先+徽标，新建即旁聊；模式切换与旁聊处置暂在桌面（协议无对应方法，不做假入口）。

### 思考估算计量（批 X）

- **不报 reasoning_tokens 也降档**：上游不报思考 token 时（deepseek 经网关实测），思考软预算改用本轮 outputTokens 估算触发逐级降档，文案明示「按输出估算」不冒充精确计量；报了真值仍用真值。定位轮思考 max 全程烧数十万 output 无人拦的缺口补上。

### subagent 限额（批 W）

- **explore 改派 investigate**：派单前校验任务是否需查 module cache/依赖源码，explore 无 shell 查不了则自动改 investigate 并明示，无该档案拒绝说明，不再注定超时无结论。
- **默认限额**：子代理默认超时 180 秒（档案显式可调，发布 preset 三档案 180s）、步数硬限默认 16（`seam/agent RunOptions.MaxSteps`+agent-loop 到限 ELIMIT 带阶段小结，档案 `maxSteps` 可配）；超时/步数到限回阶段结论（步数/工具数+最后进展），不只回回放。
- **父预算扣减**：subagent 探索按折扣额计入父探索总量，快慢两路同口径，防派完继续自己考古。

### 硬闸补漏（批 V）

- **只读 shell 永远算探索**：写入后 shell 不再全算验证，只认构建/测试词表；草稿写入不是探索通行证（快慢两路同口径）。
- **探索预算累计制**：plan_update 减半、subagent 折扣不清零、整轮探索总量上限默认 40（preset `exploreTotalCap` 可改/负数关）；分析类任务转向出口含「直接给结论」，写草稿只折扣。
- **correct 去重上限生效**：快慢两路按级别+原因集去重，同因 correct 最多注入 2 次，步数变化文案不绕过；快慢计数口径统一（中性工具不计、累计制一致）。

### 收尾保底（批 U）

- **总时长闸收尾保底**：60 分钟整轮闸不再整轮掐死零回答。剩 10/5 分钟注入收敛（停探索、给阶段结论、plan_update 同步）；到限先强制一轮无工具收尾（只许正文+plan_update，3 分钟）；收尾仍无产出宿主用 plan 证据/工具记录/已写草稿拼阶段小结落界面。ECANCELED 改人话「已达单轮时长上限」。收尾是收敛不是终止，未完成步明示续发继续。

### 插件装载健康与 ada_pack plugins 同步（附带小批）

- **装载健康明示**：设置「关于」页新增「内置插件装载」一行：期望数（builtinIDs 15 口径）/实际装载（运行时现算，运行期启停随之变化）/缺失 id 列表/已停用列表，说明里带插件根路径；启动装载的逐 id 失败原因记进宿主，缺失不再只进日志。已停用是用户选择，不算缺失。
- **平铺布局认 exe 旁 plugins/**：内置插件根解析新增 exe 同目录 `plugins/`（候选须真含内置插件目录，仓库根同名 sidecar 目录不误认），发布包 `../plugins` 与仓库回退不变。
- **ada_pack 桌面目标真拷 plugins/**：构建后把 ada_go/plugins 下 kind=ui 或带 ui 段的插件平铺拷到产物 `plugins/<id>/`（含 watch-panel 等 builtin 15 + 可选 token-weather，共 16），写 `.ada-base` 锚点，manifest 记录 plugins 清单，zip 含 plugins/；旧残留先清理，id 与目录名不一致构建失败明示。CLI 与 GUI 共用引擎口径一致。边界：源码平铺拷贝、桌面端现场编译装载，不做 package.ps1 的预编译剥源码与 presets 组装。

### 定位方法论（批 T）

- **程序员纪律补定位方法论**：工具纪律新增第 8 条（单源 `toolDiscipline`，旧机器人经批 R 同步入口更新）：bug 定位先复现/加日志拿证据、假设清单先行（每条写怎么证伪、逐个排除记 plan）、框架/依赖源码考古限 10 步（超限派 investigate 或 ask_user）、plan_update 及时同步。第 1 条同步补 plan 前置与 correct 联动口径。「调试与根因分析」技能扩写为同口径方法论（复现/取证、假设清单、10 步考古、修复验证）。
- **mygo 托盘/flyout/Quit 已知坑技能**：新增随包技能 `mygo-desktop-pitfalls` 进程序员模板（旧程序员机器人启动补装），基于仓内证据沉淀（`ada_chat/docs/tray.md`、`cmd/ada_chat/tray.go`/`main.go`/`settings_window.go` 及测试）：Linux 原生菜单与 Win/mac 自绘 flyout 分工、flyout 创建/开合/不透明底、关闭到托盘与 Quit 的 quitting 状态机（OnBeforeQuit/OnQuitCanceled、退出中设置窗让行）、主线程回切与窗口带回顺序；未核实 API（失焦时机、图标更新、多屏/DPI、Wayland）明示待验证，不编造。
- **plan 前置提醒**：watch-policy 新增 `planEarlySteps`（默认 3，负数关闭）：任务类回合前 3 个工具步（探索/写入，验证/推进/中性不计数）还没有 plan 就 hint 提醒先 plan_set，每轮一次、不阻断；已有 plan 的会话不重复提醒，续作靠 plan 停滞信号管同步。
- **correct 与 plan_update 联动**：快路强纠正与硬闸拒绝文案、宿主慢路 correct 都要求先 plan_update 同步当前步与证据（无 plan 先 plan_set）再继续转向/指定派单；硬闸放行面本就含 plan，不停轮不变。监听面板阈值/阶梯文案同步。

### 思考与上下文（批 S）

- **思考 token 计量全链路**：此前思考档位是进程级固定值（机器人/模型标签 → `ADA_LLM_THINKING` → 每次请求 `reasoning_effort`），且用量只有输入/输出，思考烧了多少无从知道。现解析上游 `completion_tokens_details.reasoning_tokens`（及顶层平铺写法），经 agent-loop 累计、控制层 `TurnUsage` 到宿主：用量行显示「思考占输出 X%」与明细「本轮思考 ~N(X%)」，看板元信息同口径，过程行显示「思考约 N 分钟(X%)」（思考增量流入时长，下界估计）。供应商不报时不显示占比，不把「没报」显示成 0%。
- **思考软预算逐级降档**：`llm.Request` 新增可选 `ReasoningEffort` 单次覆盖（空 = 配置档位），watch-policy 按本轮累计思考 token 计量，超软预算（默认 6 万，preset `reasoningBudgetTokens` 可改、负数关闭）后后续步逐级降档（max→xhigh→high→medium→low，每多烧一个预算降一档），注入明示并上报监听事件，建议下一轮调低档位/拆任务，全程不停轮。这是软预算不是硬上限：档位标签不是 token 上限参数，单步思考仍可能一次烧穿，降档只作用于后续步；当前档位未知/自定义标签不在已知阶梯时只明示不猜档位；供应商不报思考 token 时不触发、不估算。宿主 cli 把 `ADA_LLM_THINKING` 同步给 watch-policy 作阶梯起点。
- **上下文行内提示**：最近一轮上下文占用达到阈值（默认 150K token，`Prefs.ContextHintTokens` 可配、负数关闭；取绝对值因为 1M 窗口下 193K 只占 19% 但成本已实打实）时，输入框上方行内提示「新任务建议新开会话（旧会话保留）」，一键新开会话或忽略（再涨 5 万重新提示）；不弹窗、不阻断发送、生成中不显示。手动压缩没有现成通道（自动压缩仍按模型摘要阈值在 agent 侧触发），不假装有「立即压缩」按钮。

### subagent 硬机制（批 R）

- **监听指定派 explore**：探索超阈值/硬闸触发且本轮未派过 subagent 时，快路 watch-policy 强纠正与硬闸拒绝文案、宿主慢路 correct 强纠正不再给「或派 subagent」选项，而是指定下一次调用直接用 subagent 派 explore，prompt 按 plan 第一步（或当前任务）拟好可照抄；本轮已派过不重复指定，新一轮重新可指定。subagent 8 轮 0 次的教训：选项式文案会被跳过。
- **宿主自动派单评估不做，降级明示**：自动派 explore 注入摘要不可行——档案配置是 subagent-helper 的 preset 数据（watch-policy 无从得知工具范围）、自动派不进会话工具卡导致看板不可见、摘要注入运行中回合没有现成通道。降级为指定动作 + 硬闸收窄工具面（只剩 subagent/plan/写入/ask 与验证/后台等待），照指定调用即转向恢复，全程不停轮。
- **investigate 档案只读 shell**：发布 preset 新增 investigate 档案（read/search/list + run_shell），专查工作区外依赖源码（module cache/框架源码）；shell-guard 新增 readonlyAgents（默认含 investigate，显式空数组关闭）经 tools Guard 按 origin 约束：只许 ls/cat/grep/rg/find、go env/list/doc、git 只读子命令、PowerShell 只读 cmdlet，重定向/构建/写命令/命令替换拒绝并回只读形态提示。不选「依赖源码纳入 search_code 索引」：module cache 是机器级共享目录，纳入等于把全部依赖塞进每个项目索引。白名单是策略不是沙箱，不冒充 OS 级隔离。
- **旧机器人设定一键同步纪律段**：机器人编辑页提示词页行内确认（不叠弹窗），把当前模板工具纪律段同步进已建机器人 Instruction；差异要点可预览（新增/更新哪几条），只动纪律段不改自写内容，幂等（已是最新明示无需同步、重复同步不叠段），同步改草稿、点保存落盘。纪律第 4 条同步更新（investigate 档案 + 监听指定派单照做）。

### 探索预算硬闸（批 Q）

- **达阈值收窄工具面**：快路 watch-policy 连续探索步数达阈值（默认 12，preset `exploreThreshold` 可改）后经 tools Guard 同步拒绝探索类调用（read/search/list/只读 shell/tool_exec 等），只放行 plan_set/plan_update/plan_show/subagent/edit_file/write_file/ask_user/confirm/notify_user/后台等待与验证型 run_shell；拒绝文案给可操作转向（落盘/委派/标 blocked/明示阻塞）。plan/写入/subagent/验证成功即放行恢复、探索预算重置，新一轮不继承收窄，子代理调研豁免。`disableExploreGate` 可关硬闸只留 hint→warning 软阶梯。程序员机器人 102 工具零写入、53 次 shell 翻 module cache 的教训：软提示被无视时收窄工具面，而不是继续刷文案。
- **correct 去重与升级**：宿主慢路同文最多注入 2 次后变文案（明示次数与硬闸）；快路数请求历史里的 correct 标记，被无视 2 次（仍探索）升级到收窄。快路自身同文注入同样 ≤2 次去重。
- **不停轮不变**：硬闸收窄不是终止，放行面始终含转向出路；agent-loop guard 不再把 policy 拒绝（denied）计入失败连击，连拒不熔断。停轮仍只剩用户手动与同类工具失败熔断。

### 单机器人监听永不停轮（批 P）

- **paused 阶梯整删**：单机器人直聊监听干预改 hint→warning→correct 强纠正，全部注入后继续生成。监听是陪跑纠偏、让机器人回主线持续任务直到完成，不是终止对话（任务 3/4 时被 paused 终止的教训）。相同失败调用重复不再停轮，靠批 I 相同调用短路+强纠正换策略提示。
- **强纠正带具体下一步**：plan 剩余步（进度+下一步）、按原因的换策略动作、真阻塞标 blocked 做能做的部分。
- **停轮只剩两处**：用户手动停止与 agent-loop 熔断（同工具同类失败连击最后防线，附续跑快照）；完成判定打回是续跑不终止。编排 watch 本就从不停轮（提醒 leader/steer 注入），面板明示区别。旧 paused 事件兼容展示，快路上报 paused 归一 correct。

### 监听不再误伤验证阶段（批 O3）

- **验证型 shell 不计探索**：快路 watch-policy 与宿主慢路同口径——构建/测试/检查类命令、写后 run_shell、plan 同步、subagent、后台等待都算推进，连跑 20 步验证不触发探索警告。
- **paused 降级**：探索/plan 停滞/上下文/空闲信号最高 warning 注入、绝不停轮；paused 只保留给工具同类失败连击/相同失败调用重复。监听面板阶梯文案同步。
- **验证分级进工具纪律**：目标包→受影响包→全量后台化、-count=1 慎用、管道掩盖退出码、plan_update 及时。run_shell 的 CPU 超限错误附拆小/后台化提示。

### 长命令不再被 CPU 预算误杀（批 O1）

- **等待型宿主方法改异步**：`ada:shell.run/exec`、`ada:jobs.wait`、`ada:ask.ask`、`ada:llm.complete`、`ada:subagent.run`、`ada:tools.invoke` 改走 dispatchAsync 返回 Promise。此前同步 dispatch 按住事件循环，CPU 预算探针跑不到，等子进程被误计忙碌，超过 30 秒的命令（go test 全量等）必死且运行时作废。仓内消费者（shell/background/git/command/ask/subagent/tool-helper、compaction、retrospect）与 SDK 类型同步改 async/await。`ada:host.invoke` 多为快速 CRUD，本批未改。
- 顺带修 plan 插件一处字面 `\n` 语法错误（批 M 遗留，plan 工具此前编译失败）。

### 完成判定补洞、监听提速与监听面板（批 N+B）

- **批 N 完成判定补洞**：工具调用 ≥8 次零写入零 plan 不再按纯问答豁免，打回先建 plan/落盘/明示阻塞；最终消息无正文（只有 reasoning/流截断）打回重试一次，仍空明示「中断」而非「已完成」；界面过程行对跑了工具却无正文的回合明示「本轮无产出」。
- **批 N 监听提速**：快路 watch-policy explore 阈值 24→12，hint 后再探索 8 步升 warning 强制先 plan_set；慢路 hint 提前到 16 步。阈值仍走 preset 配置。
- **批 B 监听面板**：新内置 UI 插件 `watch-panel`（抽屉「运行与诊断」磁贴「监听」），整页含每机器人开关汇总（可切换）、信号阈值、干预阶梯、跨机器人事件流；快路 `watch/alert` 经 control/update 桥回宿主落盘，与慢路事件合并展示（来源标注、去重）；看板与机器人对话框事件区空态明示「监听开着，暂无干预」；插件列表登记 watch-policy 分类「运行与诊断」、中文名「监听陪跑」与描述（PluginDetails 优先）。

### 移除机器人模板与导出/导入

- **整删用户自存模板与机器人包**：右键菜单「导出机器人…」「存为机器人模板」及背后实现（`.adabot` 导出/导入、`CreateBotTemplateFromBot`、`Prefs.BotTemplates`、新建机器人「从模板创建」下拉）全部移除，不留别名；导入入口此前已移除、后端为孤儿，一并删。内置五角色模板保留，`bot_add(template=role-*)` 与角色卡不变。旧配置里的 `botTemplates` 字段读入时忽略、下次保存丢弃；已有 `.adabot` 包不再可导入。

### 单机器人看板（批 M）

- **看板整页**：机器人右键菜单「看板」打开（与协作页同占主区、弹窗深度 0）：每会话一张卡——plan 四列（待办/进行/阻塞/完成，卡片带 acceptance/evidence；plan 新增 `blocked` 状态全链贯通）、监听事件流、工具健康（总数/失败/连错/最近工具，由工具卡现算）、subagent 卡片、本轮用量与上下文占比。宽窗四列横排、窄窗纵向堆叠（无头截图验证）。
- **行内留言纠偏**：运行中会话可在看板行内留言，经 InsertContext 注入当前回合下一步，不开新轮。

### 设定与 subagent 暴露（批 L）

- **工具纪律进角色模板**：五角色 Instruction 统一拼「工具纪律」行为契约（先 plan 后探索、acceptance/evidence、edit 参数 path/old/new、连错换策略、探索超阈值派 subagent、完成前验证、人格归 SOUL.md 不进 memory），与批 J/K 监听信号对齐；所有内置模板出口单源拼装。
- **subagent 直接暴露**：进 tool-expose 事实源（示例 preset 已重生成），不再藏 tool_find 后；发布 preset 新增只读 `review` 档案（独立审查）与 explore 并列；系统提示计划段补 acceptance/evidence 与 subagent 触发条件；memory_write 摘要明示人格设定归 SOUL.md。

### 工具面止血、单机器人监听与完成判定（批 I+J+K）

- **批 I 工具面**：tools seam 参数别名归一（old_string→old、content→text 等，按本工具 schema、结果附提示）、schema 错误可操作化（未知字段/did-you-mean/参数表/示例）、edit 未命中给 CRLF/相近行提示；熔断按错误类别计数（横跳不清零）、每工具累计错误预算、相同确定性失败调用短路、连击 2 先注入纠正、熔断附续跑快照。
- **批 J 单机器人监听**：新 policy 插件 `watch-policy`（只探索不写入/plan 停滞/写后未验证信号，请求前注入，阈值走 preset，agent/rpc preset 已启用）；宿主慢路扫描单机器人直聊会话，干预阶梯 hint→warning→暂停请用户裁决，事件落盘、机器人页开关与最近事件行内可见；编排 watch 不回归。
- **批 K 完成判定**：plan 步骤加 `acceptance`/`evidence`（seam/工具/宿主 Todo 贯通，plan_update 可带 evidence）；模型宣称完成时核对 plan 全完成、验收步有证据、写后已验证，未满足打回继续（每轮最多 2 次），回合末结构化小结明示改动/验证/剩余。真实窗口与弱模型真会话待复测。

### 插件创作文档审计收尾（批 H）

- **审计与补全（H2–H4）**：以真机创作会话去重计数（394 次工具调用）与对外 API 面盘点为据做缺口审计（A40 会话缺口/B60 API 面）。技能补操作手册：形态决策表、清单全字段、inject 20 服务表、caps 全表、hostMethods 全集（新 `host-methods.md`）、preset schema（新 `preset.md`）、ctx 真签名（删不存在的 `ctx.inject`）、工具 error 语义、TS 多文件/数据文件边界、bus 限额含 UI poll 4000 rune 截断、槽位 19 与 ui.capabilities 全集分级、ada check 判读表、adat 来源口径；docs 新建 `plugin-api-reference.md`（ada 19/adat 10 子命令签名+判读、登记机制原理），`plugin-authoring.md` 补信任/落点/consent/六态状态机/已知限制；技能触发描述与系统提示指向技能（可发现性）。
- **覆盖率门禁（H5）**：新增对外 API 无文档则红——静态抽取 ada:* shim export、manifest/preset 字段、provide 服务、plugin-helper 工具、UI 槽位 19、CLI 子命令、hostMethods 登记表、bus 限额数值，断言出现在对应文档；抽取为空/过少也红。host.* 桌面服务与事件名无中心登记表，未纳入门禁（中期项）。
- **纸面演练修复（H6）**：弱模型只读文档做全栈插件的残留缺口与矛盾逐条修——activate 六态操作表与「全栈首次通常先 pending_consent」预期管理、下一轮 tool_find/tool_exec 验证、面板空状态分工（ambient 整卡不渲染/显式面板常驻空状态）、inject host 选型默认推荐、命名派生与组件改名五处同步、status 词表可自定、4000 rune 逐项裁剪配方、完成定义落点（失败用例 smoke 判读/docs 与 README 分工/adat 条件式）、preset 双基准、800 行口径统一（生产代码计、TS 同样计）、HMR 旧口径删除。审计清单转附录 `ada_go/docs/plugin-docs-audit.md`（A40/B60 覆盖结论+内部不对外判定+门禁覆盖面），临时清单删除。真实窗口与弱模型新会话全流程仍待真机复测。

### 插件创作口径收尾（批 G4）

- **旧口径清理**：技能（plugin-helper 自带 + `ada-plugin-authoring` 薄指针）、`plugin-authoring.md` §5/§5.1、`ui-plugin-integration.md` §9.3/§9.4、`ui-plugin.md`、工具文案（plugin_guide/plugin_show/plugin_preset/scaffold 下一步与生成 README、fullstack-check 示例同步）、系统提示（package.ps1）、`tool-plugin-helper.md` 统一为 scaffold→改→`ada check`→`plugin_activate`→（`pending_consent` 则桌面同意后再次 activate）→下一轮验证工具/面板；删「装配只发生在进程启动/改完以重启为准/装载只在桌面启动或点启用」旧说法，面板改「桌面收到激活通知自动重扫挂载，通知未达手动刷新/重启也可」，重启只保留「目录在扫描层、重启仍可发现」说明。`kernel-contract.md` 中 Reloader 标记按实况改为已生产接线但未进 v1 冻结（不在 contract 快照内、conformance 未迁入前不转正），文件监听未接线边界不变。
- **全链集成验证**：bridge scaffold→activate→工具→bus 与 consent 三路、桌面 consent 记录镜像断言（G2 写/G3 读、G3 写回/G2 续跑口径）、rescan 挂载/挡板/workspace 不挂载复跑确认；相关包全量与 race 定向结果见提交说明。真实 Windows 窗口面板动态出现、弱模型新会话全流程仍待真机复测。

### 桌面动态发现与面板挂载（批 G3）

- **激活通知接线**：桌面宿主在 bus publish 处理里识别 `topic/plugin/activated` 与 `topic/plugin/consent-pending`（不依赖 UI 插件订阅，UI 插件发布同主题不触发）；activated 后异步重扫等级目录挂载 panel.right/page 面板（已装载插件换新版、预编译失败保留旧面板）、重新 hello 刷新工具明细，consent-pending 后重读记录在插件列表对应行内展示。项目层桌面不扫，面板不挂载并明示（agent 侧工具仍可激活）。
- **consent 行内确认**：待同意项读 `BotDataDir/plugin-consent.json` 展示（桌面重启后仍在），行内逐条展示 expansion 明细，同意/拒绝行内二次确认（弹窗深度 0）；同意写 approved+approvedSurface、拒绝写 rejected 并保留被拒绝 surface，原子写回同一文件，文案明示让机器人再次调用 plugin_activate 续跑。supervisor 显式注入 `ADA_RPC_PLUGIN_CONSENT_FILE`。
- **挡板与动态移除**：consent pending/rejected 的外部插件桌面不挂载面板（启动/重扫/手动刷新同口径，伪造激活通知也绕不过记录）；目录删除后重扫动态卸载、停用即时移除槽位与整页/抽屉占用。无事件时插件列表「刷新」走同一条重扫。

### 插件 consent 记录（批 G2）

- **待同意落盘**：新插件/权限面扩大（caps/host/hostMethods/ui.capabilities/assets，与 install consent、Reloader Gate 同口径）未同意时不装配，返回 pending_consent+扩大明细，记录落机器人数据目录 `plugin-consent.json`（推导顺序与 schema 见 plugin-authoring §5.3）；桌面同意后 agent 再次调 plugin_activate 重读记录续跑，不新造传输通道。agent 不能自己批准。
- **拒绝与免问**：拒绝持久化，同一权限面再请求直接 rejected 明示，权限面变化后才可重新请求；权限不变/缩小免重新同意。记录以 pluginId+dir 为键，损坏/版本未知 fail-closed 不静默覆盖。
- **启动 gate**：有记录且权限面未被已同意面覆盖的外部插件启动时禁用，pending/rejected 不能靠重启被扫描层自动装配绕过；无记录存量外部插件保持旧行为。桌面行内确认 UI 与重扫接线批 G3。

### 插件动态装配（批 G1）

- **plugin_activate 工具**：agent 生成/改完插件后在运行中的机器人进程内动态装配——新插件 adopt 挂载、已装配插件热重载（失败回滚旧版）、懒插件换清单激活；工具下一轮对话可见，不用重启。独立工具而非并入 plugin_preset：preset 是数据编辑，activate 是运行时动作。登记 tool-expose 名单。
- **宿主通道**：经 ada:host invoke `plugin.activate`（plugin-helper 补 host/hostMethods 方法级授权声明），rpc 宿主同进程拦截执行不转发桌面；校验落点在五级扫描层、清单/caps/hostMethods 门禁与依赖计划与启动装配同源；依赖缺失返回 pending_dependency 明示，未装配。权限面扩大时先 pending_consent 不装配（consent 记录批 G2）。
- **持久化**：不写 preset（机器人 preset 是共享发布数据）；插件目录留在扫描层内即重启后重新发现，落点等级决定可见范围。激活成功/待同意经 bus 主题 `topic/plugin/activated`、`topic/plugin/consent-pending` 通知桌面（事件只通知，门禁在宿主方法里；桌面重扫接线批 G3）。

### 插件落点与创作引导（批 F）

- **强制 scaffold（F1+F4）**：真机机器人手写插件建到工作区根 `plugins/<id>` 非扫描层、重启看不到。技能/docs/系统提示删「或手写」退路，新建插件第一步必须 `plugin_scaffold`；随包技能 `ada-plugin-authoring` 旧口径（缺省 `plugins/<id>`）整份重写为薄指针单源到 plugin-helper 技能；工具摘要带「插件创作规范 v2」标识，旧会话技能与工具摘要不一致时以工具为准并建议新开会话。
- **落点诊断（F2）**：`plugin_list` 与桌面插件列表页有界扫描常见误放处（工作区根 `plugins/`、`.ada` 非标准位置等），发现不在五级扫描层的插件目录时行内明示路径、为何看不到、应移到的具体目标（如 `.ada/plugins/<id>`）、移动后激活（或重启）生效。
- **preset/check 校验（F3）**：`plugin_preset` 写入已知误放位置的插件时拒绝并给出确切目标路径（不自动迁移：无 rename/delete 且二进制资产文本读写会损坏）；`ada check` 单目录报告明示落点是否会被发现，校验通过≠能被发现。

### 插件创作体验（批 E）

- **脚手架（E1+E4）**：`plugin_scaffold` 四形态 tool/fullstack/ui/assets，level 落点 global/shared/workspace/private（默认机器人家目录，宿主注入路径、已存在不覆盖、生成后体检并明示激活与面板位置）；fullstack bus 通道预接（`topic/<id>/result` 发布、面板订阅渲染，host/hostMethods/ui.capabilities 预填）；桌面插件搜索根补等级三层；`examples/fullstack-check` 最小全栈示例与骨架同源、门禁装配冒烟。
- **技能与文档配方（E2）**：plugin-authoring 技能新增 fullstack 通道配方、五级落点、hostMethods/assets、报错对照，plugin-authoring.md/ui-plugin-integration.md 单源引用防漂移；查文件分工补 search_code。
- **ada check 单目录（E3）**：`ada check <插件目录>` 自动拼最小 preset 校验，`--smoke <工具> --args '<JSON>'` replay 冒烟；报错可操作（合法字段/缺服务提供者/权限补哪段）。`--preset` 保留校验整份组合。
- **search_code 可用性（E5）**：真机未用主因是索引只覆盖会话工作区、宿主源码不在范围内且此前未明示；工具摘要/空结果/系统提示明示边界，hello 能力清单现算含懒激活工具，search_files 摘要去竞合。

### 新增：项目索引面板 index-panel（UI 插件）

- **面板**：新增纯 UI 插件 `index-panel`（`ada_go/plugins/ui/index-panel/`，`page.main` 整页，左侧插件抽屉「运行与诊断」类入口，归全局级、插件列表可见可启停、槽位启停独立）。进程状态（运行/未启动/退避中、PID、协议/sidecar 版本、重启与崩溃计数）、语义模型状态与开关（下载进度/失败重试）、已打开工作区列表（覆盖率、文件/块、generation、待更新、缓存体积、最近更新、构建进度条；空态明示首次 `search_code` 自动打开）、重建索引（清缓存重扫、行内确认）、关闭工作区、打开缓存目录、试搜（hybrid/bm25/vector，结果点击复制绝对路径）。800ms 轮询刷新，弹窗深度 0。
- **宿主通道**：新增 `host.indexPanel.*` 八个服务（get/setModel/retryModel/search/rebuild/closeRoot/openCacheDir/copyPath），capabilities 精确声明；试搜/操作 root 只认当前机器人工作区或已打开列表，任意路径拒绝；`get` 不强行拉起进程。模型开关与原设置项同一事实源（`Prefs.SemanticIndexModel`），**设置页开关与状态行整删**，面板为唯一入口。
- **ada_index 0.3.0**（协议仍 v3）：`index.status` 的 root 条目补 `cacheBytes/cacheDir/updatedAt/building/buildDone/buildTotal`；新增 `index.rebuild`（清缓存重扫、保留引用、generation 只升不降、构建中/未打开明示报错）。宿主最低版本升 0.3.0，旧 sidecar 须同批更新。

### 新增：大文件 assets 机制（批 D）

- **清单声明（D1）**：插件清单 `assets[]` 每项 `{name,url,sha256,size,path}`（https、≤2GiB、≤64 项、落点规范相对路径/保留名拒绝），声明进组合摘要 v2 第四分量受签名绑定，安装 consent 逐项展示名称/大小/来源域名；无 assets 时摘要与旧版逐字一致，旧签名不失效。资产本体不进附加文件摘要，下载前后摘要不变。
- **下载缓存引擎（D2）**：`install.AssetStore` 内容寻址缓存（同哈希跨插件/版本一份）、流式下载 + Range 断点续传、大小/SHA256 校验后原子落缓存、网络错误退避重试、并发单飞、进度节流、配额 LRU 淘汰；`Materialize` 硬链接（跨卷复制）落插件目录不复制大文件。插件 zip 下载共用同一流式引擎。
- **ada_index 模型改用 assets（D3）**：语义索引模型 potion-code-16M-v2 四文件改为宿主内置 assets 声明（`ada_chat/internal/app/index_model.go`，URL/大小/SHA256 沿用锁定值；不进 index-helper 清单——模型开关是桌面设置默认关、显式开启才下，与插件安装同意/启停三态分离），私有下载实现整删。缓存落数据目录 `assets-cache/`（配额 2GiB、命中验哈希），硬链接落 `models/potion-code-16M-v2/` 传 ada_index；中断可断点续传（旧版整文件重下），失败明示可重试、关时纯 BM25 口径不变。旧版已下载文件启动时按哈希认领进缓存免重下，损坏的只重下该文件，旧 `.part` 清理。

### 运行时接线（批 C1/C3/C4，不兼容）

- **工具暴露清单单源化（C1）**：单一事实源 `ada_go/scripts/tool-expose.json`（36 工具）；package.ps1 运行时读取、示例 preset 由 `tool-expose-gen` 生成、tool-helper 的 `expose`/`exposeAll` 配置整删改运行时派生隐藏集；删幽灵名 `task_*` 四个；一致性门禁防漏登记。
- **插件健康面（C3）**：`plugin.health` 经 control-rpc 暴露内核 Inspect 快照（状态/最近错误/重载次数，hello 前拒绝、网关按 botId 路由）；插件列表页行内展开健康区，sidecar 三行同区展示，ada_index 覆盖率复用现有 Detail；行图标改按运行健康上色。
- **procplugin 协议 v3（C4）**：`proc.shutdown` 优雅停机清理钩子（ada_index 停机压实落盘、ada_kako 关 PTY、computer_use 释放桌面）、连续崩溃指数退避+OnExit+结构化 Status、事件有界队列 drop-oldest、`proc.ping` 心跳挂死重启、请求超时进 ProcessOptions；删 `pty.closeAll` 与各 client 写死超时。旧 sidecar 不兼容，须与桌面同批更新。

### 新增：懒激活接线（批 C2）

- **生产宿主只挂 startup**：`ada` cli/server 改走 `assemble.UpLazy`，旧全量挂载路径 `assemble.Up` 整删（「全部挂上」= UpLazy 后立刻 `Deferred.EnsureAll`）。13 个低频工具插件标 `activation:"on-demand"`（git/http/command/plugin/index/mcp/memory/schedule/subagent/bot/bot-task/bus/workspace helper）；核心链路与有启动副作用者（background 的 job 生命周期、skill/ask/text/shell/tool/plan、policy、投影）保持 startup。rpc-release 口径启动挂载 52→41。
- **消费前整批激活**：`ada agent` 跑轮次前、`ada rpc` 首个 `session.prompt`/`session.inject` 前激活（hello 与只读查询不激活，闲置机器人零成本）；清单无工具声明字段，逐工具存根会手抄漂移，故不做。hello 插件明细含待激活插件，工具明细激活后才有。
- **空闲回收**：空闲满 1 小时回收、每 5 分钟检查；控制请求与工具结果刷新活动，长轮次不被误拆；回收后下一次消费自动重新激活（状态重置）。`ada up`/`inspect` 明示未挂载的懒插件。

### 新增：代码索引 ada_index（全局级 sidecar）

- **进程本体** `plugins/ada_index/`：独立 Go 模块走 procplugin 协议 v2，一个进程管多个工作区（引用计数）。BM25 代码分词（拆 camelCase/snake_case、中文二元组）+ Model2Vec potion-code-16M-v2 静态向量 RRF 融合；Go 按声明切块、其他文本行窗口，块身份为路径+符号名+内容 hash。
- **实时增量**：base+delta 双层（墓碑、generation 快照、超 5%/空闲压实），stat 轮询 400ms+150ms 防抖+hash 确认，`index.touch` 同步更新，查询时验鲜，改名 hash 复用；缓存原子写+delta 日志抗 Kill，重启温启动只补差。本仓冒烟：1629 文件/14886 块全量约 5 秒，touch 约 2.4ms 立即可搜，外部改约 765ms 可搜。
- **宿主接入**：sidecar 注册表一行、hello 扩展登记 `index`（桌面+网关，移动端可用），root 只认会话绑定并校验已配置工作区，模型自带路径拒绝；`index-helper` 归全局级、每机器人三态覆盖。语义模型设置项默认关，显式开启才从 HuggingFace 下载并 SHA256 锁定校验，关/未就绪纯 BM25 明示降级。
- **工具面**：`search_code`（readOnly，`hostMethods:["index.*"]`），结果带文件:行号与新鲜度尾行，不可用明示回退 `search_files`；fs 装饰器 `fs-index-touch` 在 Write/Edit 成功后同步通知（200ms 超时、失败不拖垮写），删除/改名靠轮询。

## v0.4.0 — 2026-12-25

### 不兼容：插件安全契约与五级等级（批 A+B）

- **host.invoke 方法级授权**：TS 插件清单新增 `hostMethods` 前缀白名单，未声明即零反向方法（内置不例外，删兼容名单与 caps `rpc.call` 冗余词表）；安装 consent 覆盖该声明。旧第三方插件调反向方法前须补声明并重新安装。
- **附加文件进摘要**：组合摘要统一 v2（后端/UI/附加三分量），插件目录全部文件进 digest、签名随之覆盖；旧签名验签失败明示需重新安装（重新签名发布），无迁移路径。
- **独立进程协议 v2**：wire 新增 cancel 帧（取消传播到 handler）、启动状态机去锁、hello protocol/最低版本硬校验并报期望与实际；旧 sidecar（computer_use/ada_pty）不兼容，须随桌面一并重新构建。
- **插件五级等级**：内置 → 全局（配置目录 `.ada/plugins`，新增）→ 编排共享 → 项目（`.ada/plugins`）→ 机器人（家目录 `plugins/`）。注入格式硬切 `等级=路径`；冲突显式报告，先比信任再比优先级，项目层只能新增不能影子覆盖全局/编排/机器人/内置。启停为全局默认 + 每机器人三态覆盖（跟随/开/关，`.adabot` 随包），插件列表页加等级筛选与行内覆盖；hello 扩展登记与 sidecar 注册表单源化。per-bot plugin config 覆盖未做，留后续。
- **升级须知**：第三方插件补 `hostMethods` 并重新签名安装；sidecar 与桌面同批更新；项目自带插件若与全局/机器人同 id 将被拒并在日志报告，改 id 或移至高等级目录。

### 新增：机器人灵魂 SOUL.md

- **文件**：每机器人家目录根 `SOUL.md`（人格/语气/价值观），与职责提示词 `Instruction` 分开；新建机器人自动生成（显式给的 > 角色模板带的 > 默认模板），五角色模板各带一份灵魂，用户存的模板也带上原机器人灵魂，`bot_add` 新增 `soul` 参数。
- **注入契约**：进程启动拼进系统提示，顺序恒为 SOUL 在前、职责在后（冲突以职责为准），编排前置说明在其后；leader 与成员各读自己的，任务进程不串。缺失不报错（老机器人只注入职责），超 4096 字截断并在注入文本明示，文件原文不改。
- **编辑与随包**：机器人对话框新增「灵魂」页查看/编辑（清空保存删文件，下次启动生效），也可直接改文件；`.adabot` 家目录整棵导出导入，SOUL.md 随包。

### 不兼容：机器人编排替代项目组（批1核心层）

- **模型**：删除项目组实体，编排（成员名单 botId+角色、任务基准工作区、copy/shared 隔离、副本排除、共享插件、leader 监听）挂在 leader 机器人身上；成员常驻进程用自己的工作区，任务取编排基准；同一成员可被多个 leader 引用，copy 任务并行、shared 同成员串行且与成员自身会话互斥。
- **删除**：需求/问题登记簿、建组模板、项目组包（.adateam）、team_memory 包装层；工具 `team_*` 改为 10 个 `bot_task_*`（不留别名，leader 身份由调用方推导），共享记忆改用 memory-helper 的 leader 作用域。
- **升级**：旧项目组数据不迁移——启动时备份 `state.json.bak-legacy-team-<时间>` 并明示丢弃计数，旧 `team:` 记忆作用域清除报条数，旧家目录 `teams/` 不删除、明示路径。
- **未完**：UI/bus 表面层批2再清（见下条），本批只做编译必需的最小调整。

### 不兼容：协作页替代项目组表面层（批2）

- **桌面 UI**：侧栏只平铺机器人（成员多 leader 引用只出现一行），删除组树、建组/编辑弹窗、编排概览与共享记忆页签；机器人右键「协作」与 leader 会话头部打开协作页（名单 / 任务板两页签），开启/编辑编排、创建成员、删除协作都在页内完成，确认框深度 ≤1。
- **leader 监听**：删除设置页「leader 监听」分类与 `leader-watch-panel` 浮窗插件（`host.watch.get` 一并移除）；开关移到协作页名单页即时生效（只改本编排覆盖、保留阈值），全局阈值仍由偏好/环境变量配置。
- **消息总线**：删除组聊天主题与组别名；任务事件改发 `sys/bot/<leaderId>/task`，只有 leader 与名单成员可订阅精确主题，能命中任务事件的通配形态一律拒绝；旧组主题的落盘订阅恢复时直接丢弃。
- **技能/preset**：技能作用域表面统一为 leader（`ADA_SKILL_LEADER` / `${LEADER_PATH}`）；preset/catalog 与打包脚本去掉不存在的旧 helper 引用，统一 `bot-task-helper`。
- **移动端**：连接归类标签「项目组」改名「分组」（与桌面编排无关的本地归类）。
- **文档**：删除 5 份旧项目组设计稿，README/message-bus/status-panels/功能清单同步新表面。

### 文档：编排口径合并为一篇，leader 技能三合一（批3文档层）

- **编排文档**：新增 `ada_chat/docs/orchestration.md`（约 280 行）为现行口径——模型/协作页/三层分工/10 个工具/派单生命周期/copy 与 shared 隔离（含副本排除分层）/watch 纠偏/共享记忆·技能·MCP·插件/总线事件/名单变更/不兼容升级/配置速查与验收清单；`ada_chat/docs/team*.md` 批2 已删净，本批无残留。
- **历史横幅删除**：`bot-home.md`、`single-service.md` 不再是历史设计记录——正文改写为现行版（家目录布局与注入、统一记忆已落地+单进程未做与 spike 判据），横幅随历史正文一并去掉；`role-templates.md` 删除建组模板半篇，只留五角色模板。历史靠 git。
- **旧口径清理**：`seam-host`（删 `team.item.*`/`team.progress` 行，改 `bot.task.*`）、`tool-bot-helper` 与 bot-guide 技能（`team` 参数改 `orchestration`/`role`/`template`）、`tool-skill-helper` 与 plugin-authoring manifest（`team` 作用域/`${TEAM_PATH}`/`ADA_SKILL_TEAM`/`scaffoldTeam` 改 leader 口径）、`tool-memory-helper`、`host-cli`、`rpc-control-layers`、capabilities/message-bus/rpc-link/skill-self-check 与 ada_chat README 的团队/项目组措辞同步现行。ADR、CHANGELOG 历史条目与 ui-onevra 外观基线保留原文。
- **技能三合一**：`leader-responsibilities` + `project-delivery` + `leader-watch` 合并为 `leader-orchestration`（职责边界/拆解派单/监控纠偏/监听提醒处理/验收汇总，顺带删掉已不存在的登记簿 `itemId` 引用）；项目经理模板技能 6→4、角色技能总数 22→20，`ensureLeaderRoleSkill`/编排前置说明/角色提示词与测试引用同步。已有机器人家目录里的旧三份技能不自动删除，新技能补装、旧的留给用户清理。
- **索引同步**：文档地图、根 README、ada_chat README（结构树去已删 `watch_status.go`）、功能清单编排/角色/监听/单服务行同步；全仓相对链接检查通过。
### 改进：移动端消息按钮精简为图标，默认读报告全文（0.5.4）

- 复制与朗读改为 44 圆形纯图标钮（复制成功切对勾，动态 Label 仅供读屏与测试），不再渲染按钮文字；点击朗读后原位只显示停止图标钮，移除暂停/继续、读全文/读摘要切换与语速档等其它朗读控件。
- 朗读默认按报告全文分句推进（1.0 语速），`readout.go` 删除 `speechPaused`、`speechFull`、`speechSpeedIdx` 及对应控制函数；发送新一轮、离开会话、审批/提问到达仍自动停止。
- 验证：`ada_mobile` 全量 `go test ./...` 通过（含默认全文队列推进、停止、按钮可见性与复制反馈）。

### 新增：中继聚合 TTS 服务，移动端只保留聚合引擎（0.5.3）

- **引擎下沉**：`ada_go/platform/tts` 承接多引擎在线 TTS 核心（Edge TTS/WebSocket、DeepSeek、阶跃星辰、腾讯云精品音色、OpenAI 兼容）以及 `Error`/配置/音色目录；`ada_mobile/internal/tts` 收敛为 `Controller` + 类型别名，双端复用同一份实现。
- **中继聚合**：`ada-relay` 新增 `-tts-listen` / `ttsListen` 与 `tts` 配置段，在同一进程内额外提供 HTTP `/v1/audio/speech`（OpenAI 兼容）、`/v1/audio/synthesize`、`/v1/voices`、`/healthz`；复用中继令牌鉴权（Bearer 或 X-API-Key），托管各引擎密钥，提供磁盘缓存（TTL/容量淘汰）、并发限流、请求体/文本长度限制、主引擎失败按 `tts.fallbacks` 降级、单句审核拒绝 422 `ContentRejected` 映射与优雅关停。Edge 上游网络抖动由 3 次重试增强到 4 次并缩短退避间隔。
- **移动端收敛**：`ada_mobile/internal/tts` 只暴露 `ProviderAda`（A哒聚合服务），移除设置页多引擎切换与「用免费 Edge 朗读」引导动作；服务地址默认 `http://43.142.64.87:36100`，令牌留空自动沿用中继令牌，旧配置自动归一并迁移令牌。
- **部署与验证**：服务器 `ada-relay.service` 增量开启 `0.0.0.0:36100` 与 `/var/cache/ada-tts` 缓存目录，Web 控制台与房间快照不受影响；公网实测 Edge 合成返回 23KB MP3、缓存 HIT、无令牌 401，Go 客户端联调 3/3 成功。`ada_go`/`ada_mobile` 全量单测通过。

### 新增：移动端报告语音输出（Kokoro 嵌入式 TTS，Android 运行时已嵌入）

- **原生插件 `ada_tts`**（`ada_mobile/internal/tts`）：Go `tts.Controller` 逐句朗读（`Speak`/`Pause`/`Resume`/`Stop`，事件只订一次按句分发，重复 Speak 回 `Busy`、Stop 作废迟到 done/error，错误带 Code）。Android Kotlin 反射绑定 sherpa-onnx `OfflineTts`（Kokoro 配置：`model.int8.onnx`/`voices.bin`/`tokens.txt`/`espeak-ng-data`/`lexicon-*.txt`/`dict`/`lang="zh"`，`ruleFsts` 为 phone/date/number-zh.fst，实例按 modelDir 缓存），`generate` 后 AudioTrack 流式播放 24kHz PCM 转 16bit，pause/resume/stop 对应 AudioTrack 控制；iOS Swift 只实现接口骨架，speak 回 `RuntimeMissing` 并写明 xcframework 接入步骤。中文音色 sid=3 待真机试听。
- **运行时嵌入**：sherpa-onnx Android 坐标只在 JitPack，mygo Android 模板只有 google()+mavenCentral()、插件 json 无 repositories/本地文件字段，故新增载体 native module `internal/tts/sherpa`，在其自有 `kotlin/build.gradle.kts` 声明本地 AAR 依赖：官方 `sherpa-onnx-1.13.5.aar`（约 49MB，sherpa-onnx Apache-2.0、内含 ONNX Runtime MIT）构建期下载到 `libs/` 不入仓、SHA256 锁定校验，classes 与 jni .so 随包；载体 Kotlin 直引 `OfflineTts` 做编译期链接校验，consumer-rules 保 R8 不裁剪插件的反射目标类。iOS 待 xcframework 经 Swift native module binaryTarget 接入，仍回 `RuntimeMissing` 明示。真机播放未验，不假装已通。
- **模型下载管理**（`internal/tts/model.go`）：Kokoro 包约 140MB（147052523 字节，Apache-2.0）下载到配置目录 `tts/kokoro-int8-multi-lang-v1_1`，状态机未下载/下载中（进度%）/校验解压中/就绪/失败可重试；断点续传（Range + `.part`，服务器不支持 Range 时重下）、SHA256 校验不符删包报错、tar.bz2 解压防路径穿越且只解临时目录后改名、关键文件齐全才就绪、进度回调节流。
- **朗读文本预处理**（`speech.go`）：剥 Markdown（标题/加粗/行内代码保留文字、链接只读文本、图片跳过、引用/列表符号去除），代码块读「代码块，N 行」、表格读「表格，R 行 C 列」+表头跳过数据行，长哈希跳过/短提交号逐字读、路径只读文件名、URL 跳过；摘要取首段结论约 140–200 字截在句界，全文按句切且单句上限约 120 字。
- **App 集成**（`readout.go`）：报告完成且 TTS 可用（移动端）时复制钮旁 44 高「朗读」钮；未下载模型点朗读展开内联引导条（约 140MB/Apache-2.0/Wi-Fi 建议/未嵌入平台明示，下载进度/取消/重试，弹窗深度 0），就绪后默认读摘要，朗读中暂停/继续/停止 + 读全文/读摘要 + 语速 0.8/1.0/1.25 循环；发送新一轮、离开会话、审批/提问到达自动停止。
- **验证**：`internal/tts` Controller 与模型下载（httptest 假服务器续传/Range 不支持重下/哈希不符删包/穿越拒绝/就绪判定）、`speech_test.go` 预处理、`readout_test.go` 假 TTS 队列推进/暂停/打断/自动停止/引导下载/朗读钮界面接线通过，`go vet ./...`、`go test ./...` 全绿。未验证：AAR 构建期下载与打包、反射绑定真机、iOS xcframework、音色 sid、下载真网速。

### 新增：移动端语音输入（原生 STT，只进草稿不自动发送）

- **原生插件 `ada_voice`**（`ada_mobile/internal/voice`）：Android `SpeechRecognizer` 中文听写（partial、停顿约 2.5 秒自动收尾、`RECORD_AUDIO` 运行时权限、无服务回 `NoService`；不强制离线，识别可能由手机厂商服务处理，UI 明示）；iOS `SFSpeechRecognizer` 中文听写（partial、静音约 2.5 秒自动 finish、设备支持时端侧识别、麦克风与语音识别双权限）。Go `voice.Controller` 串行一次听写、事件只订一次按会话分发、重复 start 回 `Busy`、stop 等 final / cancel 丢弃迟到结果，错误带 Code 供 UI 映射。
- **composer 集成**：发送钮左侧 44×44 麦克风钮（听写中危险色底 + MicOff），仅 Android/iOS 原生识别可用时展示、桌面预览隐藏；识别以听写开始时的草稿为基线追加，partial 实时替换、final 落盘，**只进草稿绝不自动发送**；发送/离开会话/退后台先取消听写，迟到 final 不复活草稿。听写中提示行明示不自动发送（Android 追加厂商服务口径）；权限被拒指引去系统设置、无服务明确提示、其它错误 toast 原生说明。
- **验证**：`dictation_test.go`（拼接、假听写 partial/final/error 全流程未发送与状态复位、发送/离开取消、麦克风钮 44 触控与桌面隐藏）与 `internal/voice/voice_test.go`（可用性、事件分发、重复 start、stop/cancel 语义）通过，`go vet ./...`、`go test ./...` 全绿。真机未验：各厂商识别服务可用性与 partial 行为、权限弹窗、iOS 端侧识别覆盖。

### 改进：移动端表格窄屏不截断、回到底部纯图标、报告排版与格式规则

- **表格自渲染**：`ada_mobile` 正文三处入口统一走 `markdownBody`，markdown 表格拦截自渲染——≤4 列按内容比例分配列宽、单元格换行、表头底色加粗、行分隔线；>4 列改卡片堆叠。320 窄屏结果列不再溢出切断；流式中未闭合表格回退普通文本、成形后逐行长出。非表格段仍走 `MarkdownStream`。
- **回到底部**：去掉文字胶囊，只留 SVG 图标的 44×44 圆形钮，无障碍 Label 与触控区保留。
- **报告排版**：正文 markdown 主题换品牌墨/纸色，调正文 14.5/1.6、标题层次、段距、列表缩进与行内代码（工具名/路径/提交号）底色，长代码行换行；复制按钮改报告末尾图标+文字胶囊，不悬浮遮挡。
- **报告格式规则**：发布 preset 系统提示（`ada_go/scripts/package.ps1` 的 agent/workspace 两份）新增报告格式要求——结论先行、`##` 小节分层、表格优先 ≤3 列且单元格短语化、工具名/路径/提交号行内代码、验证写清未验边界。双端共用同一输出，不做分叉；桌面端同样受益。

### 改进：移动端 Agent 提问改一题一屏分页（参照桌面端）

- 多题不再同屏堆叠挤压提交按钮：进度「第 N / M 题」、上一题/下一题分页、最后一题才显示提交；当前题未答点下一题/提交原地提示不前进（与桌面 AskForm 同口径）。
- 已答状态（单选/多选/补充说明）来回翻页保留、可回改；回改造成未答时提交跳回第一道未答题。跳过、倒计时、题型提示不变，仍是聊天页内联卡（弹窗深度 0），按钮触控高 44。

### 修复：mygo dev 运行时找不到 computer_use / ada_pty 独立进程

- **根因**：独立进程只按 ada_chat 可执行文件同目录查找，`mygo dev` / `go run` 时 exe 在临时目录，同目录必然没有产物，computer 与终端工具全不可用。
- **查找顺序**：环境变量（`ADA_COMPUTER_USE_EXE` / `ADA_PTY_EXE`）→ exe 同目录（发布版）→ 工作目录 `bin/` → 工作目录 → 仓库相对 `ada_chat/bin/`、`../plugins/<源码目录>/`。找不到时启动日志列出已查找路径与构建命令。
- **前置步骤**：开发模式先把两进程构建到 `ada_chat/bin/`（`build.bat` 现一并构建三者），见 ada_chat README「运行」。

### 修复：review-row 渲染「窗口未挂载」噪声、网关会话 memory 未接线刷屏

- **窗口未挂载**：`UnmountWindow` 先 dispose JS 侧再删 Go 注册，排队中的渲染 pass 在间隙快照到该窗口（mounted 仍为 true）却在 JS 侧找不到它。现先摘 Go 注册并清 mounted 再 dispose，渲染 pass 撞到未挂载也静默跳过。
- **memory 未接线**：聚合网关子 agent 的 hello 只声明 `host.computer`、没注册 `memory.*` 反向 handler，移动端会话里 auto-recall 每轮报未知反向方法、回顾误判宿主没有统一记忆。现 hello 声明 `memory` 并注册 handler，身份按连接绑定的机器人解析（网关会话不在桌面绑定表里），写入仍只能落自己的 bot 作用域。
- **降噪**：memory-helper auto-recall 失败只提示一次；retrospect 无统一记忆时日志只打首次，界面行照常上报。

### 修复：双端经中继时桌面新会话不自动同步、移动端续聊报「会话不存在」

- **根因一（不自动刷新）**：桌面新建会话没有任何目录变更事件推给移动端，移动端对未知会话的实时更新直接丢弃，只能手动刷新。现桌面新建会话经聚合网关推 `session/created`（`control.UpdateSessionCreated`，载荷 `SessionInfo`），移动端插入目录；错过通知时未知会话更新也会触发目录自动刷新。
- **根因二（会话不存在）**：桌面会话跑在 Supervisor 子进程，移动端 prompt 走聚合网关的另一个子进程，该进程从没加载过这个会话，控制层只认内存表便报 `EINVALID: control: 会话不存在: sess-…`。现 `session.prompt/inject/history` 与 `session.load` 一样先按 id 从落盘恢复；网关发送前关闭并重新 load 取最新落盘状态，发送后失效桌面子进程的同会话快照，桌面下次发送重新恢复，不丢移动端轮次、不双写 seq。注入优先走持有进行中轮次的桌面活进程。

### 重构：插件样板同构合并（泛型装饰器链 / policy 骨架 / hostmod 辅助 / ada:tool）

- **seam Chain 五份合一**：fs/shell/workspace/secrets 的 Chain 与 llm Registry 的装饰器部分抽为 `plugins/seam/chain` 泛型实现，各 seam 以嵌入保留自己的 Chain 类型身份与方法签名，错误文案不变；secrets 的历史语义（`Applied()` 返回装饰器 id、底座 disposer 清空装饰器）经选项保留。
- **policy 骨架**：fs/shell 的 observe/redact 四件共用 `plugins/policy/internal/policykit`（装饰器插件构造、配置解码、观察记录、脱敏编译），各策略只留 Record 形状与改写逻辑。
- **hostmod 注册辅助**：13 个贡献者改用 `platform/hostmod` 的 `Stateless`/`Stateful`/`RequireService`/`Service`，命名空间、shim、可用性与权限语义不变。
- **新增核心模块 `ada:tool`**：TS 工具插件共用的纯函数助手（`errText`/`ok`/`fail`/`denied`/`clip`/`clipRunes`），与 `ada:store` 同类，任何 host 白名单下保留、不进 host/caps 词表；15 个内置 TS 插件已迁移，语义不同的变体（mcp-client 的 errText、http-helper 的 clip、数值 clip/clampInt）留在原插件。SDK 声明（`sdk/ts/modules.d.ts`）与插件作者文档已同步。
### 重构：TS/Go 双实现合并（cron / MCP 握手契约 / esbuild 封装）

- **cron**：ada_go `platform/sched` 与 ada_chat 各一份的 5 段 cron 解析/下一次触发下沉为标准库叶包 `platform/sched/cron`，两处共用；语义本就一致（时区取传入 Location、日/周任一满足、5 年上限），唯一差异是错误包装——sched 侧保留 EINVALID 错误码，宿主侧保留纯文本消息。删除宿主副本及其同源契约测试，向量收敛到叶包一处。
- **MCP 握手**：TS mcp-client 与 Go 桌面探针跨语言无法共享代码，协议版本/方法名/能力字段/分页上限收敛到单一出处 `platform/mcpproto`：Go 探针直接引用常量，TS 字面量由 mcpproto 一致性测试锁定，改契约先改契约包。
- **esbuild 封装**：ada_t 的 `internal/scriptc` 与 `ada_jsrt/compile` 合并，删除 scriptc，ada_t 改依赖 ada_jsrt；差异参数化为 `Options.Format`（HMR 的 CommonJS）与 `Options.PlainWarnings`（ada_t 历史警告格式），零值行为不变。

### 移除：computer 双通道三件套（seam-computer / computer-win32 / computer-guard）

- 三插件自 computer-helper 移除后无工具消费者、不在任何 preset，删除代码、清单与 builtin 注册；屏幕契约与 Win32 GDI 抓屏收进 `plugins/computer_use/internal/screen`，真实通道（独立进程 + `host.computer.*`）不变，截屏授权由宿主审批链承担（判定顺序见 `ada_go/docs/seam-computer.md`）。
- 旧 preset 引用三 id 时展开报错并带迁移提示（改用 `computer-use`、删除 guard 配置）；`scripts/package.ps1` 不再写 computer-guard patch。

### 修复：工具参数 JSON 不合法或被截断不再中断整轮对话

- **根因**：`llm-openai` 在流式与非流式两条路径上遇到 `!json.Valid(args)` 直接返回不可重试的 `ErrSchema`（如 `llm-openai: 工具参数不是合法 JSON: edit_file`），`agent-loop` 因此中止整轮 prompt，桌面与移动端看到 `EUNAVAILABLE ... prompt 失败`。而工具层本身原本就能把参数错误作为普通 `tool/result` 交回模型自我修正。对于被 `max_tokens` 截断（`finish_reason: length`）的参数，简单补全括号还会把半截 `new_string` 写进文件，必须避免。
- **修复**：`seam/llm` 新增 `InvalidToolArgsKey` 安全包装契约（`WrapInvalidToolArgs` / `InvalidToolArgsReason`）；`llm-openai` 新增 `tool_args.go` 做无损修复（剥离代码围栏、转义字符串内裸控制字符、非 length 且字符串全部闭合时补齐缺失括号），无法无损还原的一律包装成合法 JSON 返回；`tools.Invoke` 识别包装参数后**跳过审批守卫与 handler 执行**，直接返回带原因的 `StatusError` 工具结果给模型重发，整轮继续不中断，会话历史与后续模型请求也都是合法 JSON。
- **验证**：`go test -race ./plugins/seam/llm ./plugins/seam/tools ./plugins/provider/llm-openai` 与 `agent-loop` 测试通过；新增 `TestInvalidToolArgsRecoversWithinTurn`（模拟首轮截断参数、次轮正常回答）确认回合完成且不执行残缺写入。

### 新增：A哒移动端 0.4.0——完成消息提示、中继无限重连、Android 后台常驻与 LOGO 品牌主题

- **消息提示**：新增 `ada_mobile/notify.go`，成功轮次完成后用 `mygo.NewNotification` 发本地通知：标题带机器人名与「回复完成」、副标题会话标题、正文最终报告摘要（≤140 字符），按会话 `Group`/`ID` 分组，点击通知经 `postRun` 回到对应会话。手机发起的轮次由 `TurnResult.ID` 与实时 `turn/end` 双重到达时幂等，桌面端继续的已打开会话以 `turn/end {state:"done"}` 触发；`aborted`、失败/取消、历史回放不提示，正文/标题不含令牌或工具原始输出。`main.go` 注入 MyGo 通知实现，测试注入记录器。
- **中继自动重连**：`app.go` 对中继模式取消 3 次上限——首次拨号遇到暂无电脑端/网络失败与连接后掉线均持续重试，约 2/4/8/16 秒指数退避后封顶 30 秒，每次重新向中继注册同一房间；状态条显示「中继自动重连中（第 N 次）…」，成功后清错并刷新机器人/会话。手动断开或切换配置由 `connectSeq`/`manualClosed` 作废旧定时器。局域网保留最多 3 次。
- **后台常驻**：新增 `ada_mobile/internal/resident` 原生插件（`ada_resident`）。Android 侧 `AdaResidentPlugin.kt` 经 `PluginHost.context.startForegroundService` 启动持久前台服务 `dev.mygo.AdaResidentService`，`foregroundServiceType="specialUse"`、权限 `FOREGROUND_SERVICE`/`FOREGROUND_SERVICE_SPECIAL_USE`（随包还含 `POST_NOTIFICATIONS`），低重要性常驻通知显示连接目的、点击回到应用，`START_STICKY` 被系统重建且无 Intent 时调用 `HostImpl.startHeadless` 恢复 Go main/已保存中继配置。Go `resident.Controller` 幂等 Enable/Disable、重置官方 `Power.KeepRunning` 句柄、处理 Android start/stop 竞态；App 在中继策略生效/连接成功时申请、回前台刷新、手动断开或局域网重试耗尽释放；桌面与 iOS 退回官方 KeepRunning。
- **LOGO 品牌主色与头部**：从 `resources/icon.png` 采样取色——图标背景米白 `#F7F2E8`、熊猫墨色 `#1C1816`（按钮 `#2A211B`）。新增 `ada_mobile/brand.go` 自定义响应式主题根 `brandProvider` 与 `brandTokens/brandTheme`，替换 UIArc 默认紫罗兰：浅色米白/暖砂底 + 墨色主操作/选中态，深色暖墨底 + 米白强调与墨色按钮文字；`accentSubtle` 及语义底改为暖砂/暖褐。三个 Tab 页和聊天页顶部统一使用品牌头部色带（浅色 `#EFE4D2`、深色 `#2A211B`），标题/图标/副标题使用 LOGO 墨/米白对比色，返回/菜单/设置按钮采用品牌色悬停/按下反馈；同步 `mygo.SystemBars` 图标明暗。`mygo.json` 的 Android 自适应图标底色/启动画面浅色改为 LOGO 米白 `#F7F2E8`，启动画面深色为暖墨 `#181411`，iOS 启动底色同为米白。
- **抽屉展示**：`view_drawer.go` 将 UIArc 固定 360 DIP 的抽屉改为 `Width(84%) + MaxWidth(328)`，390 DIP 手机留出清晰遮罩；面板按 `Context.SafeArea` 动态加四边 padding，标题/说明/关闭按钮避开状态栏，底部避开手势条。
- **版本与文档**：移动端 `mygo.json` 与 `appVersion` 升至 `0.4.0`，README 增加消息提示、中继重连、后台常驻、品牌主题、抽屉说明及新截图；重新生成 `ada_mobile/docs/mobile-*.png` 共 27 张品牌主题截图并新增 `mobile-brand-home(-dark).png`、`mobile-brand-drawer.png`。
- **验证**：新增 `features_test.go`（完成通知一次且正文/ID 正确、桌面实时完成、重复与 aborted 不提示；中继首次连续 5 次失败后恢复、掉线再重连、手动断开停拨；品牌色、带 top=36/bottom=24 安全区的头部/抽屉位置、宽度≤328 与深色反转像素断言）及 `internal/resident/resident_test.go`（桌面句柄释放、Android 刷新/停止/竞态）。`go test ./...`、`go vet ./...`、`go test -race . ./internal/resident` 通过；`build.bat -q` 真实 Gradle/Kotlin 编译成功，合并后的 AndroidManifest 包含 `AdaResidentService`、`PROPERTY_SPECIAL_USE_FGS_SUBTYPE` 与所需权限，产物为 0.4.0 APK/AAB。

### 修复：PTY 控制台「连接 SSH」报 unknown ada_pty method "pty.ssh.open"

- 根因：`ada_pty` 的 `hello.methods` 与 PTY 控制台 UI 都使用 `pty.ssh.open`、`pty.sftp.list/read/write`，但独立进程的处理函数 switch 只认无前缀的 `ssh.open`、`sftp.*`，动态调用按公布名传入后落入 `unknown ada_pty method`；强类型 `terminalClient` 又反向使用了无前缀名，导致界面 SSH/SFTP 整块不可用且单测未覆盖。
- 修复：`plugins/ada_kako/engine/worker.go` 处理函数改为以公布的 `pty.ssh.open`、`pty.sftp.list/read/write` 为规范名（参数错误也带公布名），同时保留 `ssh.open`、`sftp.*` 旧别名；`ada_chat/internal/plugins/terminal_client.go` 的 `OpenSSH`/SFTP 强类型方法统一改用 `pty.*`，与通用 `Invoke` 和 agent `host.pty.*` 映射同一口径。
- 回归：新增 `plugins/ada_kako/engine/worker_test.go` 遍历全部 `Methods()` 断言都被处理函数识别，并验证 SSH/SFTP 新旧名字进入业务校验；`terminal_client_test.go` 用真实编译的 `ada_pty` 子进程按 UI 动态名调用四个接口，确认不再报 unknown，而是到达 host/user 或「不是 SSH 会话」校验。`go test ./engine`（`ada_kako`）、`ada_chat` 的 `TestTerminalClientRunsStandaloneProcess` 通过。

### 新增：独立中继程序 ada-relay（JSON 配置、TLS、健康检查与优雅退出）

- 新增 `ada_go/cmd/ada-relay`：把已有的房间配对与按行透传引擎做成可单独部署的轻量程序，`ada-relay -listen 0.0.0.0:17900 -token <令牌>` 即可启动；不装配 agent、不解析 RPC。`ada_go/scripts/build.ps1` 的编译清单加入 `ada-relay`，`package.ps1 -IncludeChat` 的发布包 `bin/` 自动多出带同源版本号的 `ada-relay[.exe]`；内嵌 `ada relay` 保持兼容。
- 运维能力：支持 `-config relay.json`、环境变量 `ADA_RELAY_*` 与命令行参数，优先级为参数 > 环境 > 配置 > 默认值；配置拒绝未知字段/多个 JSON 对象，证书相对路径按配置目录解析，令牌建议由 `ADA_RELAY_TOKEN` 注入且不进日志/输出。`-max-rooms` 设置房间上限（默认 256）；`-tls-cert/-tls-key` 启用 TLS 1.2+，证书/私钥必须成对；`-health-listen` 提供 `GET/HEAD /healthz` 与 `/readyz` 的 `200 {"status":"ok"}`，其它方法 405。非回环监听无令牌拒绝启动（退出码 2）；Ctrl+C/SIGTERM 停止监听、关闭在途连接并正常退出 0，`-version`/`-h` 不依赖配置或网络。
- 客户端 TLS 地址：`relay.NormalizeAddr` 保留 `tls://` 前缀并在 `DialAgent`/`DialClient` 对 TCP 连接执行带系统根证书校验的 TLS 握手（`tcp://` 与裸 `host[:port]` 仍为明文）；桌面 `normalizeRPCLinkConfig` 持久化时保留前缀，移动端中继地址原样透传，因此 `ada rpc --relay tls://主机[:端口]`、桌面「RPC 连接」与移动端中继模式可直接连 `ada-relay` 的 TLS 端口。TLS 只保护客户端到中继的链路，中继令牌与 RPC 自身令牌校验都保留。
- 并发修复：`platform/host/relay.Server.closeAll` 原先在锁外读取房间内的连接指针对抗下线注销，`go test -race` 可复现；现在持锁标记 `closed` 并快照连接，关闭后完成的注册直接断开，既消除数据竞争也避免关闭期间出现孤儿连接。
- 验证：新增 `platform/host/relay/tls_test.go` 与 `cmd/ada-relay/main_test.go`，覆盖参数/配置/环境优先级、未知字段拒绝、明文/ TLS 实际握手与双向转发、自签证书拒绝、房间上限 `room_limit`、健康检查、令牌不泄露、优雅退出；`go vet`、`go test -race ./platform/host/relay ./cmd/ada-relay`、桌面 `ada_chat/internal/bot` 的 RPC 连接回归通过。部署说明见 `ada_go/docs/relay-server.md`。

### 构建：移动端新增 Windows 批处理编译脚本

- 新增 `ada_mobile/build.bat`：切到模块目录、检查 Go，调用 `go.mod` 锁定的 `go tool mygo build -platform android/arm64` 生成 `dist/android/*.apk` 与 `*.aab`；`build.bat -q` 适合终端/CI，不使用 `-q` 时按仓库批处理惯例在双击运行结束暂停。缺 Go 返回退出码 1，构建失败提示 `go tool mygo doctor` 排查 SDK/NDK/JDK。说明已补进 `ada_mobile/README.md`，实测生成 0.3.0 APK/AAB（调试签名）。

### 移动端 UI 整体评审与四项展示整改

- 新增移动端整体评审报告（已删除，历史见 git）：逐屏评审 26 张截图（首页各状态、聊天折起/展开/工具/停止/历史、权限、提问、能力、我的、抽屉与设置、深色）、7 维评分与 P1/P2/P3 改进清单。
- **权限按钮权重（安全）**：`view_chat.go` 的 `permButton` 只给「允许一次」主色填色；「拒绝一次」保留描边；「始终允许 / 始终拒绝」统一降为 Ghost 文字按钮，避免持久授权比拒绝更醒目。
- **聊天页显示机器人归属**：`chatState` 新增 `botName` 信号，`App.botTitleFor` 按会话/回包解析机器人名；聊天页头在线/离线前显示「机器人名 · 在线/离线」（无名称时退回原样）。
- **我的页表单顺序**：访问令牌说明移到输入框下方、「保存并连接」移到表单最后；中继模式长说明缩成一行，中继令牌说明同步精简。
- **能力页中文化**：新增 `pluginKindLabel` 把 `tool/ui/core/provider/seam/policy` 等插件类型翻成中文（未知原样显示）。
- 验证：新增 `TestMobileChatHeaderShowsBot`；`ada_mobile` `go test ./...`、`go vet ./...` 通过；26 张截图与 Android 0.3.0 APK/AAB 重新生成。

### 移动端简洁风格再优化与对话结束后过程折叠

- **对话结束收缩过程**：一轮结束（实时 `turn/end`、手机 `session.prompt` 返回、失败/停止、历史回放）后，助手消息把过程（过程注记、思考块、工具调用、任务计划与最终报告之前的中间正文）折叠成一行摘要（如「已完成 · 1 段思考 · 2 个工具 · 计划 1/2」+「展开过程」），主区域只展示最后一段非空正文作为最终报告；点摘要行或「展开过程 / 收起过程」可展开/收回过程，最终报告始终保留，展开后思考卡/工具卡仍各自可点开细节。纯单段正文回复不显示摘要行。新增 `finalTextBlock` / `hasCollapsibleProcess` / `processSummaryText` 辅助与 `processOpen` 信号；`blocksBlock` 支持跳过最终正文块，`finalReport` 单独渲染最后正文。
- **聊天页更简洁**：助手消息去掉紫色「A」头像块与逐张描边卡片；思考过程、工具调用改为无框行（图标 + 名称 + 状态点/文字 + 摘要 + 展开/收起），展开内容用淡底圆角块；摘要行使用状态图标 + 文字；返回键改为 44×44 图标按钮，页头只保留标题、流式副行与右侧在线状态点；保留所有既有可访问名称（返回 / 展开思考过程 / 工具 X / 复制回复 / 预览图片等）。
- **首页与我的页去框化**：首页连接状态从整张描边卡改为「连接状态」小标题 + 状态点 + 端点 + 刷新/断开（或连接）按钮的留白分组；客户端下的「新建对话」改为透明底紫色文字按钮；「我的」页移除四张大圆角卡片，改为标题 + 说明 + 内容 + 细线分隔的分组；能力页的只读/需授权/标签/信任等级从胶囊描边改为彩色或浅灰文字。
- **客户端与项目组抽屉去框化**：去掉顶部大号紫色「添加客户端」主按钮与「当前客户端：…」重复行，改为顶部「N 个客户端」计数 + 透明底紫色文字按钮「＋ 添加客户端」；抽屉标题下说明缩成一行；列表去掉逐行底部分隔线与「当前」胶囊徽标，当前项用淡紫圆角底 + 紫色「当前」文字；底部说明缩为一行「保存在本机 mobile.json」；抽屉关闭按钮改为无边框幽灵样式，保留 44×44 触控区与全部可访问名称。
- **首页机器人会话可收起**：每个机器人头部（图标 / 名称 / 会话计数 / 摘要）改为 44 高 disclosure（`RoleDisclosure` + `Expanded`，可访问名「收起 X 的会话 / 展开 X 的会话」）：点击收起该机器人下的会话列表，摘要追加「· 已收起」并换成向下箭头，其它机器人与计数不受影响，再次点击展开；机器人行末的「＋ 新建对话」文字按钮改为 44×44 透明底紫色「+」图标按钮（仅图标、仍在机器人行内，可访问名保持「和 X 新建对话」）；`app.go` 新增 `collapsedBots` 信号（内存态、不落盘）与 `botCollapsed` / `toggleBotSessions`。搜索关键词非空时强制展开以显示匹配会话，清空搜索后恢复原收起状态。新增 `home_collapse_test.go` 与 `mobile-home-bot-collapsed.png` 截图。
- 测试：`rich_test.go` 改为先断言默认折叠（最终报告与摘要行可见、过程隐藏、`mobile-chat-folded.png`），再展开校验过程与工具/图片/预览/复制并最终收回；`client_hierarchy_test.go` 实时轮次结束断言折叠并可展开看思考；新增 `TestMobileHistoryProcessFoldedByDefault` 校验历史回放同样默认折叠；`ui_review_test.go` 覆盖摘要行/思考头 44 触控区，`blocks_test.go` 保持事件顺序回归；新增 `TestMobileBotSessionsCollapse` 覆盖机器人会话收起/展开/搜索联动；`go test ./...`、`go vet ./...` 通过，截图全部刷新。

### 移动端简洁风格整体优化

- 评审续篇「第二轮」（报告已删除，历史见 git）。思路：主要靠字号、留白与细线分隔，减少卡片嵌套/色块/描边。
- 页头品牌图标与菜单/设置改为裸图标或 44 幽灵按钮；底部导航去掉选中药丸背景，以紫色图标/文字表达选中；能力页复用统一页头。
- 首页状态说明缩为一行；客户端/机器人去掉彩色图标块，会话行改为 56 高细线列表（标题/生成中/正在对话/时间/箭头），活动行只留淡紫底；数量改为浅灰「N 个会话」文字；聊天快捷指令与复制/重试改为透明底文字按钮；计划卡去描边；能力与抽屉项目组/客户端列表去掉逐张描边卡与彩色图标块。抽屉当前客户端用 `AccessSelected`（无绘制），修复 `Selected` 把内层行刷成实心紫的视觉问题。
- 保留第一轮 44×44 触控目标与 RoleTab/AccessSelected 语义回归；`ada_mobile` 全量测试、`go vet` 通过，`docs/*.png` 截图已刷新。

### 移动端 UI 评审：触控目标、Tab 选中语义与按压反馈

- 评审报告（已删除，历史见 git）。用 `tt.AccessAll()` 核对 390×844 下 44×44 最小触控区与 Selected 语义，覆盖首页、富消息、权限/提问、能力、我的、客户端抽屉。
- 自绘按钮/行：`iconButton` 36→44；返回恢复 Medium(44)；新建对话 34→44；复制/重试、快捷指令、思考/计划/工具卡头、输入区、发送/停止、提问选项、抽屉关闭/切换/编辑全部到 ≥44；发送和停止仍为纯图标，停止 44 圆钮旋停。图标写入、复制、会话行、待处理卡、抽屉编辑补 `s.Pressed(SurfacePressed)` 触屏按下反馈。
- 无障碍：底部三个 Tab 用 `RoleTab` + `AccessSelected`，按选中/未选中分支重建（原静态 builder 读 `active()` 会让选中停在首个 Tab）；当前客户端行 `Selected(active())`。机器人 badge 由裸数字改为「N 个会话」；抽屉关闭/编辑扩大到 44。UIArc 自带的 36–42 高紧凑控件属库级密度，保留并在报告列为后续。
- 回归：新增 `ada_mobile/ui_review_test.go`（`TestMobileUIReviewTouchTargetsAndSelection`）覆盖 44 命中区与 Tab Selected 只跟当前页；`layout_test.go` 按 RoleTab 查询；`ada_mobile/docs` 截图已刷新；全量 `go test ./...`、`go vet ./...` 通过。

### 修复：工具图片回到对应卡片；移动端思考过程按步骤分块显示

- 桌面端 `image_read` / `computer_screenshot` 等工具带回的图片此前在整条助手消息末尾用 `toolImageStrip` 汇总展示，和真正读图的工具卡脱节。现在图片放进该工具卡自己的展开面板里（结果滚动区之后，避免被长参数/结果挤出内部滚动视口）；不再从 `App.Message.Tools` 合并到消息末尾。`tool_image_test.go` 改为先展开 `image_read` 卡再检查缩略图/预览，折叠过程时不应再看到外露图片，过程展开后重新点开 `image_read` 图仍在卡内。
- 移动端此前把一轮的所有 `assistant/reasoning` 聚合成一条 `reasoning` 字符串，视图固定先画思考块、再画全部工具：桌面端「思考 → 工具 → 再思考 → …」到手机就成为最上面一大块 2918 字。现在 `chatMessage` 增加按事件顺序的 `blocks`（reasoning / text / tool），reasoning 只续写当前末尾思考块；工具或正文出现时收尾该思考块（独立 `done`，不再用整轮 `m.done` 的 loading 状态），随后再起的思考另起一块，工具/正文也按真实顺序穿插渲染。旧的 `m.reasoning`/`m.tools`/`m.text` 聚合仍更新，兼容复制与既有测试。
- 历史回放补齐：JSONL 的 `assistant/message` 把思考放在 `message.content` 的 `reasoning` 块里而不会保存 reasoning delta，`contentReasoning` 现在把每步 reasoning 还原为思考块；实时已收到同段 delta 时按块文本去重，避免重复。新增 `ada_mobile/blocks_test.go` 覆盖 `reasoning→tool→reasoning→text` 顺序、多块不合并且历史 reasoning 块还原。

### 修复：移动端思考状态停在「思考中」；生成中停止键去掉文字

- 根因：桌面端实时 update 在手机端用 `st.assistant()` 新建的 assistant 消息 `done` 默认是 false，只有手机自己 `session.prompt` 返回后才会在 `runPrompt` 里置 `done=true`；桌面端推来的回答没有这条收尾，所以正文已经结束，`thinkingBlock` 仍按 `m.done` 显示「思考中…」和 loading。同时 `addUser` 没清空 `lastAssistant`，历史多轮时后续助手内容会并到上一轮消息上。
- 修复：`addUser` 重置 `lastAssistant`；`applyHistory` 与实时 `user/message` 在用户消息后补一条本轮 assistant 占位；处理 `session.TypeTurnEnd`，结束当前 `lastAssistant.done=true` 并清 `st.streaming`，桌面的思考/工具/正文在轮次结束后显示完成态（`已思考 · N 字`）。
- 生成中的停止键从「图标 + 停止文字」改为仅 Lucide 方形停止图标、40×40 圆钮；可访问名称仍是「停止」，点击语义不变，发送键同样保持图标-only。
- 回归：`ada_mobile/client_hierarchy_test.go` 的桌面实时用例新增 reasoning 增量、断言之前显示「思考中…」、收到 `turn/end` 后显示「已思考」且不再有「思考中…」/`st.streaming=false`；全部移动端测试及 `go vet` 通过。

### 修复：移动端发起的对话没有同步回桌面端

- 根因：移动端 prompt 走聚合网关的子 agent，子 agent 的流式 update 只发给手机并写入它的 JSONL；桌面 `App.Session.Messages` 是另一份投影，只有桌面自己 Supervisor 的绑定更新才会回填，所以从手机发的新问题/新回复在桌面会话里看不到。
- 新增 `App.BeginGatewayTurn`：手机在网关发 prompt 前先在桌面对应会话里追加 user 消息和流式 assistant 占位（与输入框发送同一 Message 投影，但不调用桌面 Engine）。网关保存子 agent 的 `rpcSessionId → turn id`，每个子 agent `control.Update` 经抽出的 `Supervisor.applyControlUpdateToApp` 回填桌面 `BotDelta/BotReasoning/BotTool/BotUsageLive/NoteAgentContext/NoteReview/BotTodo`，结束时 `BotTurnDone`（失败则 `BotTurnFailed`）。桌面侧本来已有的 `rpcUpdate` 与手机镜像也共用这份映射。
- 同一会话在桌面端生成时拒绝移动端再发 prompt（`这个会话正在桌面端生成…`），但 `session.load` 仍可正常读取历史/查看；`App.NewGatewaySession` 新建的会话也不再只有标题，桌面侧会显示手机输入与实际回复。
- 回归：`ada_chat/internal/bot/rpc_link_test.go` 断言手机 prompt 后桌面 App.Session 出现 user/assistant 两条消息、流式文本写入并结束 Streaming；原有桌面实时 update 镜像和手机端 live update 用例继续通过。`ada_chat`、`ada_mobile` 全量测试及 `go vet` 通过。

### 修复：移动端打开桌面会话后看不到桌面端继续生成的回复

- 根因：`session.load` 只能拿到打开瞬间的历史快照；桌面端自己的 `Supervisor` 后续收到的 token 增量/工具/上下文等 update 事件只进了桌面 `App`，没有进入聚合网关（网关另起的子 agent 也不是桌面正在跑的那个进程），所以手机打开桌面正在生成的会话后停在旧快照。
- `Supervisor.rpcUpdate` 在绑定校验后把同一份 `control.Update` 镜像给 `rpcLink.gateway.forwardGatewayUpdate(bind.BotID,u)`，按已有 `rpcSessionId → botId:App会话id` 映射改写会话键后发给手机。手机发起的子 agent 路径改走 `forwardChildUpdate`（跳过它回显的 user/message），避免自己发的消息出现两个气泡；桌面端新发起的 user/message 由手机 `applyUpdate` 新增处理，`assistant/delta`、工具卡、上下文注入、回顾等沿用原解析器实时落到当前会话。
- 回归：`ada_chat/internal/bot/rpc_link_test.go` 直接构造 `instance{rpcBindings:...}` 调 `Supervisor.rpcUpdate` 断言手机收到 `1:101` 的 `user/message`；`ada_mobile/client_hierarchy_test.go` 的 `TestMobileReceivesDesktopLiveUpdate` 断言桌面新 user 消息 + assistant 增量实时出现且用户气泡只有一个。`ada_chat`、`ada_mobile` 全量测试及 `go vet` 通过。

### 修复：移动端拿不到桌面端已有会话

- 根因：`agent-control` 的 `session.list` 只枚举子进程内存里的会话表；聚合网关为每个机器人新起的 stdio `ada rpc` 还没加载桌面 `App.Sessions` 的持久化目录，所以手机只看到自己新建的一条会话（桌面已有会话全部缺失）。桌面会话真正挂在 `App.Sessions`，其 `RPCSessionID` 才指向 `.ada/sessions` 的 JSONL 历史。
- 聚合网关改为在 `App.OnUI` 内读 `App.Sessions`（`desktopSessions`）：`session.list` 只返回所选机器人的桌面会话，`SessionInfo.ID = botId:App会话数字id`、`SessionInfo.BotID` 标归属，并按更新时间排序。`session.load` 经 `App.SessionByID` 取 `RPCSessionID` 后调子 agent `session.load` 恢复旧 JSONL 历史；无 `RPCSessionID` 的会话返回空历史壳，首次 prompt 时惰性建子会话并 `App.SetSessionRPCID` 写回。
- `session.create` 改为 `App.NewGatewaySession`：把手机新建的会话写入桌面会话目录但不改变桌面 `ActiveID`；prompt 后用 `App.BeginGatewayTurn` + `BotDelta/BotTool` 等投影把标题、预览和消息同步到桌面（详见上方最新修复）。子 agent 原始 `rpcSessionId` 到聚合会话键的映射做了缓存，流式 update 与权限/提问反向请求的 `sessionId` 仍正确改写为聚合键，且不会每个增量都等 UI 线程。
- 回归测试：`ada_chat/internal/bot/rpc_link_test.go` 预置两条 `App.Sessions`（不同机器人与 `RPCSessionID`），断言 `session.list` 返回桌面旧会话、`session.load` 按 `RPCSessionID` 取历史、新建会写进桌面目录且不改 `ActiveID`、首次 prompt 写回 `RPCSessionID` 且 update 的聚合键正确；`ada_chat`、`ada_mobile`、`ada_go` 全量测试及 `go vet` 通过。

### 修复：移动端同轮重复显示「已注入上下文 · 工具索引」

- 根因：`tool-helper` 在每次 `llm/request` 的 waterfall 注入一次工具索引并上报 `context/injected`；一次用户回合里的多步工具循环会发起多次模型请求，所以同一回合会收到多次同来源上报（每次请求本身仍只有一份索引）。桌面端 `App.NoteAgentContext` 本来就按「同一轮同一来源」合并，移动端 `chatState.addNote` 却逐条追加，截图中的 6 条由此产生。
- `ada_mobile/chat.go` 给 `noteView` 增加 `source` 并按助手消息内的来源去重（`addContextNote`），同轮同来源只保留一行、不同来源仍各自展示；`applyHistory` 的历史回放走同一解析器同样受益。`rich_test.go` 增加三次重复上报只出现一行的回归断言。

### 重构：RPC 多选机器人聚合为一个客户端出口，移动端按客户端→机器人→会话展示

- 桌面 `rpc-link` 插件可**多选桌面已有机器人**，但所有机器人**聚合为一个客户端出口**：只使用一个监听地址或一个中继房间，不再按机器人产生端口号或派生房间号。`RPCLinkInfo` 以 `members`（`botId/botName/description/model/workspace`）列出所含机器人，顶层 `address`/`addresses` 或 `relay`/`room` 只描述这一个出口；运行中隐藏勾选和表单，展示出口状态与所含机器人，可「停止客户端连接」。
- `bot.Supervisor` 的聚合网关为每个所选机器人各起一条**stdio** `ada rpc` agent（不监听端口）；全部 hello 成功后才 `net.Listen` 一次或 `hostrelay.RunAgent` 注册一个房间。停止/失败时关闭唯一出口、当前手机连接和全部子进程。新增 `ada_chat/internal/bot/rpc_link_gateway.go`，公共拒绝/错误与状态写回沿用 `rpcLinkState`。
- 控制协议新增 `client.bots.list` → `[]ClientBotInfo`，`SessionInfo.BotID` 标注会话所属机器人。网关用 `control.JoinClientSessionID(botId, sessionId)` 作为唯一会话键，转发 `session.create/load/prompt/inject/cancel/close`；`control.Update.SessionID` 与权限/提问反向请求里的 `sessionId` 同步改写成聚合键，回答在同一请求返回。hello 的 `Caps` 是各机器人工具/插件明细的并集去重，令牌校验沿用 `HelloRequest.Token`。
- 移动端连接对象改为**桌面客户端**（原「机器人连接配置」重命名为「客户端」，抽屉改名「客户端与项目组」，连接指引改为在桌面端「RPC 连接」插件开启聚合出口）。连接后调用 `ListBots` 和 `ListSessions`，首页按 **客户端 → 机器人 → 该机器人的会话目录** 展示；每个机器人带自己的「新建对话」（`session.create` 带 `botId`），会话通过聚合 id 路由，当前会话仍带「正在对话」/「生成中」。旧的 `bot_sessions.go` 临时连接预取与缓存已删除，不再为每个本地配置做二次拨号。
- 移动端发送按钮保持仅纸飞机图标（40×40 圆钮，可访问名称「发送」）。截图已刷新（`mobile-home-connected.png`、`mobile-drawer.png` 等）。
- 测试：`ada_chat/internal/bot/rpc_link_test.go` 用当前测试二进制作为 stdio 假 `ada rpc`，覆盖唯一出口、无第二端口、`client.bots.list`、聚合会话 id 的创建/加载/提示与 update、中继只用一个房间；`ada_chat/internal/ui/rpc_link_test.go` 覆盖聚合出口 UI；`ada_mobile/client_hierarchy_test.go` 覆盖客户端下两个机器人、各自会话与按机器人新建对话。`ada_chat`、`ada_mobile` 全量测试及 `go vet` 通过。

### 优化：移动端输入框内嵌发送按钮，底部三 Tab 固定

- `ada_mobile/view_chat.go`：聊天输入区改为一个圆角外框，`TextArea` 去边框并 `Grow`，发送 / 停止按钮放进外框内右侧（`Align(End)`，多行输入时贴右下角）；令牌/禁用/生成中 `session.cancel` 状态与无障碍名称「发送」「停止」「消息输入」保持。按钮高度调为 40，输入框 1–4 行自适应不变。
- `ada_mobile/view.go`：新增 `screenStyle`（`Grow(1)` + `MinHeight(0)`），三个 Tab 页的根节点从固定 `Height(Fill)` 改为占「头部 / 滚动内容 / 底栏」的中间剩余高度；分隔线与底部 Tab 的 Row 加 `Shrink(0)`，`scrollStyle` 也补 `MinHeight(0)`。长内容（如「我的」页滚到底）不再把底部三个按钮顶出窗口，底栏固定且仍能切页。
- 测试与截图：新增 `ada_mobile/layout_test.go` 验证长页面滚动后「对话 / 能力 / 我的」仍在原底部位置（并断言内容确实滚动）；`app_test.go` 增加 `mobile-chat-typing.png`、`mobile-chat-stop.png` 截图。`ada_mobile` 的 `go test ./...`、`go vet ./...` 通过，`docs/` 界面截图已刷新。

### 新增：桌面端「RPC 连接」插件——局域网监听或连接中继供移动端接入

- 新增内置 UI 插件 `rpc-link`（`ada_go/plugins/ui/rpc-link/`，`page.main`，能力 `host.rpclink.get` / `.start` / `.stop`），从左侧插件面板进入。页面以当前会话所属机器人为目标，默认「局域网直连」（监听地址默认 `0.0.0.0:17890`），也可切「中继连接」填中继地址（省略端口补 17900）、房间号与访问令牌；运行中展示手机要填的地址/房间、PID 与状态，可停止。
- 宿主接入 `bot.Supervisor` 的 `RPCLinkInfo` / `RPCLinkStart` / `RPCLinkStop` / `RPCLinkClose`：用与桌面机器人相同的 `RuntimePath`/preset、`EffectiveWorkspace`、`baseEnv`（含模型/供应商、权限、插件停用与 MCP/技能路径）启动 `ada rpc -listen` 或 `--relay` 子进程；逐行读取输出更新 starting/running/error，停止时 Kill 并等 `Wait` 回收。配置持久化到 `<配置目录>/rpc-link.json`（0600），读写不写日志。LAN 非回环监听强制令牌、中继地址与房间先做归一/校验。
- 安全与边界：子进程为独立 `ada rpc` agent，不把桌面 stdout RPC 连接暴露到网络，也不自动同步桌面窗口会话；关闭/退出桌面时连接结束且不自动重启。中继明文 TCP 的边界在界面与 docs/rpc-link.md 说明。
- 测试：新增 `ada_chat/internal/bot/rpc_link_test.go`（校验规则、LAN/中继生命周期用测试二进制假 `ada rpc` 检查参数/环境变量/工作目录/配置、失败退出）与 `ada_chat/internal/ui/rpc_link_test.go`（插件装载、LAN→停止→中继 完整页面流程）；`ada_chat` 全量测试通过。文档见 `ada_chat/docs/rpc-link.md`。

### 新增：MCP 管理页支持配置 HTTP 请求头

- `ada_go/plugins/tool/mcp-client/ui/McpCard.tsx`：新增 HTTP 服务器表单加入「HTTP 请求头（可选）」逐行键值编辑；已有 HTTP 服务器卡片新增「编辑请求头」，读回原 `headers`，支持增删行、完成应用与取消；顶部「保存」会连同尚未收起的请求头编辑一起落盘。测试连接 `host.mcp.test` 使用编辑后的 headers，可直接验证 `X-API-Key` 等鉴权是否生效。
- 校验：忽略整行空白，允许空值请求头；拒绝空名称、非法 Header 名称、大小写不敏感的重名和含换行的值；新增表单里填了请求头但没有 HTTP URL 时提示先填 URL。值支持 `${VAR}` 引用环境变量（本地探测用宿主环境展开，agent 侧经 `ada:env.expand`）；stdio 的 `env` 仍需编辑同一份 JSON。`mcp-client` 版本升至 0.1.1，UI digest 同步。
- 测试：新增 `ada_chat/internal/ui/mcp_headers_ui_test.go`，用要求 `X-API-Key` 的 httptest MCP server 验证：已有 header 读回并改值 → 「测试」通过鉴权 → 「保存」写回 `.ada/mcp.json`；新增 HTTP 服务器加 header → 「测试」→ 保存。原 MCP 管理页回归用例通过。

### 新增：A哒移动端 0.3.0——机器人与项目组抽屉

- 页头左侧新增抽屉入口（对话 / 能力 / 我的三个 Tab 均可打开），左侧抽屉「机器人与项目组」按项目组展示本机保存的机器人：项目组行（文件夹图标 + 组名 + 成员数）下列出组内机器人，未分组机器人在「机器人」一节；机器人行显示端点、当前标记与编辑按钮。
- 新增机器人目录模型（`ada_mobile/directory.go`）：`botProfile`（id / 名称 / 局域网或中继配置 / 所属项目组）持久化到 `mobile.json` 的 `bots` 与 `activeBot`，旧单连接字段自动迁移为默认机器人「本机 Agent」；项目组仅为本地归类，不改动电脑端配置。
- 交互：点击机器人切换当前连接（同步字段、清会话缓存、作废旧拨号并重新连接）；抽屉内可添加机器人（名称/模式/地址或中继地址+房间号/令牌/所属项目组）、编辑当前机器人（已连接时自动重连）、删除机器人（至少保留一个，删除当前机器人自动切换）；字段校验错误在编辑时自动清除。
- 新增 `view_drawer.go`（抽屉、分组行、机器人行与「机器人设置」对话框）与 `directory_test.go`（分组纯函数、展示顺序、切换、添加、校验、删除、持久化与重载）；版本升至 0.3.0，并更新 README/截图。
- 验证：`ada_mobile` 的 `go test ./...`、`go vet ./...` 通过；新增界面截图 `mobile-drawer.png`、`mobile-drawer-editor.png`、`mobile-drawer-groups.png`。

### 新增：移动端双连接模式（局域网 / 中继）与 `ada relay`

- 新增 `ada_go/platform/host/relay` 包：先以一行 JSON 完成 `agent`/`client` 注册与配对握手（房间号 1–64 字符、令牌常量时间比较、房间数上限），之后按行透传 RPC 帧；同一房间只保留最新电脑端与一个手机端连接，手机断开后电脑端保持在线，手机可重新配对；提供 `DialAgent`/`DialClient`/`Endpoint` 与带 1s→2s→…→15s 退避的 `RunAgent`（令牌错误等明确拒绝不重试）。
- CLI 新增中继入口：`ada relay -listen 地址 [-token 令牌]`（非本机监听无令牌拒绝启动）；`ada rpc` 新增 `-relay 地址 -room 房间`（与 `-listen` 互斥，省略端口补 17900，`-token` 同时用于中继校验与 RPC hello）；用法与提示同步更新。
- 移动端新增「局域网 / 中继」双模式：`internal/ada` 新增 `DialRelay`（经 `relay.DialClient` 配对后复用同一套 wire/control RPC）；`mobile.json` 新增 `mode`/`relayAddr`/`room`；「我的」页用分段控件切换模式并展示对应字段与启动命令，首页状态条显示 `局域网 · 地址` 或 `中继 · 中继地址 · 房间 房间号`，校验缺失字段并支持编辑时清除旧错误；自动重连在两种模式下同样生效。
- 验证：`go test ./platform/host/...`（新增 `relay` 包测试与 `TestRelayModeEndToEnd` 真实中继 + `ada rpc --relay` 端到端：令牌校验、hello、session.create/list、手机重连后电脑端仍在线）；`ada_mobile` 新增 `internal/ada/relay_test.go` 与 `TestMobileRelayModeSettingsAndConnect`；`go test ./...`、`go vet` 通过；截图见 `ada_mobile/docs/mobile-me-relay.png`、`mobile-home-relay.png`。

### 新增：A哒移动端 0.2.0——功能调研、UI 设计稿与富交互实现

- 调研与设计：新增 `ada_mobile/docs/feature-research.md`（现状诊断、Happy/Happier/RikkaHub/Kelivo/商业助手的对标矩阵、场景 S1–S7、FR-01 ~ FR-20 分级需求、协议可行性映射与验收清单）与 `ada_mobile/docs/ui-design.html`（设计 tokens、信息架构、7 个界面高保真稿与组件状态规范）。
- 信息架构：底部三 Tab（对话 / 能力 / 我的）+ 全屏聊天页；对话首页改为状态条（含自动重连状态）+ 待处理提示卡 + 会话搜索 + 新建 + 会话列表（带「生成中」标记）。
- 富助手消息（`ada_mobile/chat.go`、`view_chat.go`）：一条助手消息按序展示过程注记（`context/injected`、`retrospect/result`）、可折叠思考卡（`assistant/reasoning` 流式 + 完成字数 + 展开全文）、任务计划卡（`plugin:plan/updated`，n/m 进度与步骤三态）、工具调用卡（`tool/call` / `tool/progress` / `tool/result`，展开看参数与结果）、正文 `MarkdownStream`、用量行（模型/输入/输出/缓存与上下文占比例进度条）；工具结果中的 `image` 块解码为位图（≤2 张、单张 ≤1.5 MiB），展示缩略图并可点击全屏预览；历史回放复用同一解析器。
- 权限与提问（`ask.go`）：权限卡按 `session.permission.options` 渲染全部选项（允许一次/始终允许/拒绝/始终拒绝，按 kind 排序并兜底默认两项），支持多请求计数；新增 `ask.request` 处理器与表单（单选/多选/补充文本、未答完不可提交、提交回传 `{outcome:"answered",answers:[...]}`、跳回传 `{outcome:"cancelled"}`，超时按服务端值封顶 15 分钟）。
- 能力页与我的页：新增 `caps.go` 解析 `hello.caps.toolDetails/pluginDetails`（旧服务端回退名称列表），「能力」页分工具/插件展示说明、来源、只读标记与信任等级；「我的」页整合连接配置、深色外观、启动命令复制与关于信息。
- 输入与可靠性：多行输入框（1–4 行自适应）、快捷指令 chips、复制回复（1.5s「已复制」）、失败消息「重试」、断线自动重连（2s/4s/8s，最多 3 次）；品牌主按钮统一为紫罗兰色，自定义配色用 `LightDark` 跟随深色主题。
- 验证：`ada_mobile` 单测覆盖连接/搜索/历史回放、富消息（思考/工具/图片预览/计划/用量/注记/复制）、权限四选项、提问提交与跳过、能力/我的页、待处理提示、自动重连、失败重试、深色主题；`go test ./...`、`go vet ./...` 通过；`go tool mygo build -platform android/arm64` 产出 0.2.0 APK/AAB；截图见 `ada_mobile/docs/`。

### 新增：A哒移动端（ada_mobile，MyGo + MyGoui）与 ada RPC 的网络适配

- 新增独立模块 `ada_mobile`（`module ada_mobile`，Go 1.27.3，依赖 `github.com/Cyenoch/mygoui v0.6.0` + `github.com/egoist/mygo v1.0.0-beta.14` + `github.com/Cyenoch/mygoicons v0.5.0`），用 MyGo 原生窗口 + UIArc 组件实现手机端界面（`KitProvider`/`Button`/`Card`/`TextInput`/`PasswordInput`/`Badge`/`Alert`/`EmptyState`/`MarkdownStream`/`Spinner`/`Separator`/`ThemeSwitch`/`Surface`），无 WebView/JS 运行时：
  - 会话列表页：连接状态卡（已连接/连接中/未连接、server 能力摘要、连接/断开/设置/刷新会话）、新建对话、会话列表（按更新时间排序，空态提示）；
  - 聊天页：`session.prompt` 流式增量 + `assistant/message` 兜底，`MarkdownStream` 渲染、工具调用/进度/结果状态胶囊、生成中「停止」（`session.cancel`）、`session.load(history=true)` 回放历史、每会话独立流式状态缓存；
  - 权限确认：agent 反向 `session.permission` 请求在聊天页顶部弹出确认卡，回传 `PermissionDecision`（允许一次/拒绝），断开/超时按取消（fail-closed）；
  - 连接设置页：地址/令牌输入（密码框可显示令牌）、保存并连接、命令示例、深色外观切换；配置落盘到应用目录 `mobile.json`（0600），有保存配置时启动自动连接一次。
- 新增 `ada_mobile/internal/ada` TCP 客户端：复用 `ada_go` 的 `control-rpc/wire` 与 `seam/control` 类型实现 Dial/NormalizeAddr/Hello/ListSessions/CreateSession/LoadSession/Prompt/Cancel/Inject/CloseSession/反向请求分发；连接断开、认证失败、超时映射为可读中文错误。
- `ada_go` 适配网络客户端：
  - `ada rpc` 新增 `-listen 地址` 与 `-token 令牌`（`platform/host/rpc/tcp.go`：`ServeTCP` 单连接模型，失败连接直接关闭）；非回环地址无令牌拒绝启动；启动在 stdout 打印 `RPC 服务: tcp://地址`；
  - `seam/control.HelloRequest` 新增可选 `token` 字段；`hostrpc` 的 hello 入口做令牌校验（`EAUTH`），认证前拒绝其它方法；stdio 模式行为不变；
  - `cmdRPC` 拆出可取消的 `cmdRPCContext` 便于测试。
- 验证：
  - `ada_go`：`TestRPCListenTCPAuthAndSession`（真实 TCP 监听的拒绝无令牌 hello → 带令牌 hello → session.create/list → 取消退出）、`TestRPCListenRemoteRequiresToken`；`go test ./platform/host/... ./plugins/seam/control ./plugins/core/agent-control` 通过；
  - `ada_mobile`：`internal/ada` 假服务端测试（认证、会话方法、增量、权限反向请求）、`TestMobileConnectBrowseAndSend`/`TestMobilePermissionPrompt`/`TestMobileStopGeneration`/`TestMobileHistoryEntries`（390×844 MyGo Tester，截图见 `ada_mobile/docs/`）、`TestLiveAgent`（对真实 `ada rpc -preset examples/rpc/rpc.preset.json -listen 127.0.0.1:17891 -token t0ken` 联调通过，返回 `你好，我是 RPC agent。`）；`go test ./...`、`go vet ./...` 通过；
  - `go tool mygo build -platform android/arm64` 成功产出 `dist/android/a-da-yi-dong-duan-0.1.0.apk`（17.2 MB）与 `.aab`（8.3 MB，调试签名）。文档见 `ada_mobile/README.md`。

### 新增：工具读取的图片在 ada_chat 对话中展示

- 工具结果里的图片块（如 `image_read` 返回的 `llm.BlockImage`）现在会随 `tool/result` 流式更新传到桌面端：`ada_chat/internal/bot/update_map.go` 解析 `result.content` 中的 `kind:"image"` 块（支持裸 base64 与 `data:` URL，坏块/非图片/超限跳过），文件名取调用参数里的 `path`（其次 `out`）；`App.BotTool` 把图片按内容哈希落盘到聊天目录 `images/`，挂到 `ToolCall.Images`（随 `state.json` 持久化，重开聊天仍可见；单次最多 4 张、单张沿用 5 MiB 上限，重复图片复用同一文件）。
- 界面：助手消息里新增「读取的图片」缩略图条（按 300×220 等比缩放，标注文件名与大小），生成中、过程折起、展开过程三种状态都保持可见；点缩略图走现有全窗口预览看原图；`image_read` / `image_info` / `image_edit` 的工具图标改为图片图标。
- 测试：`TestBotToolStoresImages`（落盘/去重/坏图/持久化字段）、`TestRPCUpdateToolImages` / `TestRPCUpdateToolImagesRejectsInvalid`（事件解析）、`TestToolImageShownInChat`（生成中/折起/展开 + 预览，截图 `tool-image-streaming.png`、`tool-image-folded.png`、`tool-image-expanded.png`）。

### 新增：img-helper 图片读取与处理工具插件（Go 内置）

- 新增 `ada_go/plugins/tool/img-helper`（kind=go，`inject: tools + fs`，`caps: fs.read / fs.write`，`trust: builtin`），注册进 `platform/host/builtins`，提供 3 个工具：
  - `image_info`：读取格式、MIME、宽高、是否含透明像素、文件大小；
  - `image_read`：读取图片并以 `llm.BlockImage` 返回模型（`maxEdge` 默认 1280，支持 png/jpeg 与 quality，默认 png）；
  - `image_edit`：按 裁剪→旋转(90/180/270)→翻转→缩放(contain/cover/stretch)→编码 处理并原子写入新文件，支持 png/jpeg 转换与 `out` 扩展名推断。
- 仅通过 `seam/fs` 读写，调用时以 `img-helper` 身份走 caps/sandbox/workspace 策略链；纯 Go 标准库编解码（无新增依赖），上限：输入 ≤32 MiB、像素 ≤40 MP、输出 ≤4 MiB；GIF 只处理首帧、不解析 EXIF、JPEG 透明铺白底。
- `platform/catalog.BuiltinManifestAt` 回读源码清单时新增保留 `trust`（与 `ui`/`caps` 一致），使声明 `fs.write` 的 Go 内置插件可被 `assemble.GrantManifests` 以 builtin 信任授权。插件已接入 `examples/agent/agent.preset.json`（enable + toolsExpose + tool-helper.expose）与 `scripts/package.ps1`（`$agentBase`、`$exposeTools`、系统提示词图片用法）。
- 验证：新增 `img_helper_test.go`（真实 tools+fs+fs-local 链路：info/read/edit、缩放/裁剪/旋转/翻转/cover/JPEG、非法参数不落盘）与 `img_ops_test.go`（路径归一/格式推断）；`go test ./plugins/tool/img-helper -race`、`./platform/...`、`go vet`、`ada plan --preset examples/agent/agent.preset.json` 通过；插件生产代码 795 行，满足单插件 ≤800 行预算。文档见 `ada_go/docs/tool-img-helper.md`。

### 修复：PowerShell run_shell 中文结果乱码（UTF-8 被当 GBK 再编码）

- 现象：`run_shell` 经 Windows PowerShell 5.1（`powershell.exe`）执行 `git branch -vv` 等命令时，git 输出的 UTF-8 中文在无控制台的 GUI 宿主里被 PowerShell 按 ANSI 936 解码，变成另一串**合法 UTF-8** 的 mojibake；`shell-local` 原有的「非法 UTF-8 才按代码页兜底」看不到它已坏，原样送进卡片。
- 修复在 `shell-local` 的 `prepare` 统一注入（`invocation.go` 的 `withPowerShellUTF8`，Windows 下的 `powershell.exe`/`pwsh.exe` + `-Command`/`-c`）：在用户脚本前加 `try { [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false) } catch {}; $OutputEncoding = [System.Text.UTF8Encoding]::new($false);`，把原生输出解码与写管道都固定 UTF-8；不会注入 cmd/sh、`-File` 或已有前缀的命令。`run_shell` 与后台 job 共用 shell seam，一处修复两路生效。
- 测试：`powershell_encoding_windows_test.go` 的 `TestWithPowerShellUTF8Prelude`（注入、幂等、不误伤 cmd/-File）与 `TestPowerShellCommandSeesUTF8OutputEncoding`（真实 PowerShell 返回 `Console.OutputEncoding.CodePage == 65001` 与中文「中文输出」）；原 cmd GBK 兜底与 PowerShell 受管环境测试继续通过。`ada_go` 全量通过。文档 `ada_go/docs/tool-shell-helper.md` 的编码说明已改。

### 优化：工具调用卡片展示（diff / BOM / CRLF / 结果排版）

- **代码改写用 diff 展示**：`write_file` / `edit_file` 展开后不再把整段 `content` 当转义 JSON 铺给用户。`edit_file` 按 `old`/`new` 生成带上下文（前后 2 行）的行级 LCS diff：新增行 `+` 用 `SuccessBg`、删除行 `−` 用 `ErrorBg`，同一处改动先删后加；`write_file` 按新增行展示文件内容；`run_shell` 等工具的统一 diff 结果（`diff --git` / `---` / `+++` / `@@`）也走同一红绿 diff；折叠标题行右侧显示 `+N −M`（写入为 `+N 行`）。大 diff 最多显示 160 行并提示省略数量，避免长文件把卡片顶爆。
- **UTF-8 BOM（EF BB BF）**：展示层 `normalizeToolText` 剥离开头 BOM（并检测提示「含 UTF-8 BOM（EF BB BF）· 仅预览已去除，不改变实际内容。」）；`parseToolArgs` 先剥 BOM 再解析，参数标题/主参数不会因 BOM 丢失；旧 JSON 参数会缩进（`prettyToolArgs`）后再进代码高亮器。
- **CRLF / LF 抹平**：展示层把 `\r\n` 与 `\r` 统一为 `\n` 后再做 diff/代码块排版；`edit_file` 若 `old`→`new` 只差换行符（内容完全相同），显示「仅 CRLF / LF 换行差异」而不是整篇增删；diff 的 LCS 比较、上下文行与每行显示均在归一化文本上进行，不改写原始 Args/Result/会话记录。
- **结果输出排版**：普通多行结果（shell 输出、代码、JSON）改用 `code.Highlighter`（等宽、可折行、保留换行，JSON 自动语言），修复 Markdown 把单换行折成空格导致的一整段文字墙；确认过带 Markdown 结构（标题/≥2 条列表/表格/代码围栏/引用）的报告仍走原 Markdown 渲染。失败结果的文本也先做 BOM/换行归一化。
- 测试：`tool_diff_internal_test.go` 覆盖 BOM 剥离、CRLF 统一、edit 上下文/先删后加、仅换行差异、write_file BOM、超大 diff 截断、diff 识别与 Markdown 启发式；`tool_card_review_test.go` 真实渲染 edit diff / write BOM / 多行代码结果 / 统一 diff 结果四张截图（`tool-card-edit-diff.png`、`tool-card-write-bom.png`、`tool-card-result-code.png`、`tool-card-result-diff.png`）。原有 `TestToolRow*` / `TestToolCardScrollsInternally` / `TestTurnDoneCollapsesDetails` 回归通过；`ada_chat` 全量通过。

### 新增：宠物接收机器人下所有会话的返回结果推送

- 根因：宠物原先用 `host.chat.read` 时把 `sessionId` 固定为第一次读到的会话；`sessionId=0` 也只取「最近更新的一个普通会话」。同一机器人其它会话（含并发/后台、归档、任务会话）的回复进不了宠物。
- 后端：新增 `App.ReadChatAll(botID, limit)`（`ChatReadResult.SessionCount`，`ChatMessageInfo` 补 `SessionID/SessionTitle`），按消息 `At` 合并该机器人**所有会话**的最近消息（同刻按全局 ID，跳过其它机器人）；`host.chat.read` 新增 `allSessions:true` 走它，旧 `ReadChat(sessionID=0)` 的最近普通会话语义与测试保持不变。`publishTurnEnd`（done/failed/stopped 的唯一收尾）调用 `notifyChatResult` → `App.SetChatResultHook` 注册的回调；`plugins.New` 将其以 `chat.result` 事件推给 `pet-buddy`，载荷 `ChatResultInfo{botId,botName,sessionId,sessionTitle,turnId,status,text,elapsedMs}`（正文保留换行，4000 字上限）。同轮重复收尾不重推。
- 宠物：主窗 `PetBuddy` 与桌面窗 `PetDesktop` 的 `refreshChat` 改传 `allSessions:true`（分别取 6/20 条），合并多个会话时每条消息头显示来源会话标题；新增 `ctx.on('chat.result')`，匹配当前选中机器人就立刻换气泡；面板关着/轮询停止时只靠事件也能更新气泡，打开时立即 `refreshChat()`。桌面提示改为「查看该机器人所有会话的最近消息 / 精简对话 · 覆盖该机器人所有会话的最近消息」。pet-buddy 0.3.2（`ui.digest` 重算）。
- 测试：`TestReadChatAllMergesEverySession`、`TestChatResultHookPushesResultsFromAllSessions`（三会话 done+failed+幂等）、`TestHostChatReadAllSessions`；`TestPetBuddyAllSessionsAndPushWhenClosed` 与 `TestDesktopPetAllSessionsAndPushWhenClosed` 在关面板且停止轮询后，模拟另一会话 `BotTurnDone` 仍能用 `chat.result` 更新气泡。`ada_chat` 全量与 `ada_t` 全量通过。

### 优化：computer_use、PTY 控制台与宠物 UI 评审整改

- 新增桌面评审报告（已删除，历史见 git；实机无头截图 + AccessAll 语义/几何 + WCAG 对比度 + 源码走查；优化前 6.2 → 复评 7.6，含 14 张前/后截图）。本期整改三块界面共同的「可点击容器不可聚焦/无角色」「危险动作无确认」「长列表不跟尾」「小字临界」问题。
- `ada_t` TSX 新增容器无障碍属性：`Column`/`Row` 可写 `role`、`label`、`description`、`focusable`、`a-bind:selected`、`a-bind:expanded`（`templatec` 白名单 + `mygoui.applyA11y`/`parseA11yRole`）。`role="button"` + `label` + `focusable` 让读屏看到按钮语义、Tab 可聚焦且 Enter/Space 复用同一个 `a-on:click`；`selected` 走 `AccessSelected` 只暴露状态、不覆盖插件自绘配色。新增 `TestClickableContainerAccessibility`，文档同步 `ada_t/docs/tsx.md` / `cheatsheet.md`。
- 宠物：选中机器人/形象的文字由 `accentText`（白字压 `accentBg` 浅 1.16:1 / 暗 1.56:1）改为 `fg`（10.93:1 / 8.92:1），选中机器人行补 `accent` 边框并把主窗机器人行高补到 32；主窗小宠气泡、6 个形象卡与机器人行、桌面气泡/形象 Popover 锚点与选项全部带 `role=button` + `focusable` + `label`（桌面收起态原先 0 个可聚焦控件；头像仍保留拖动热区不改按钮）；主窗机器人列表 max-height 80→132 不再裁半行，消息区补 `scroll-key + follow-end`，Markdown 12→13px、辅助文字 10→11px，默认问候改为不绑物种的「你好呀 / 我在桌面上陪你呀」。pet-buddy 0.3.1。
- PTY 控制台：修复 `host.pty.open` 动态透传绕开 `terminalOpen` 的根因（`withTerminalDefaultCwd`：空 cwd 回落当前活动会话工作区），`ensureStarted` 在空列表时自动建首会话，本地目录可留空；输出 Scroll 加按会话分键的 `scroll-key + follow-end`；`outputHint()` 区分首次加载/清屏后已就绪/退出，不再永远「正在连接 PTY…」；关闭终端、重启加 `AlertDialog`（取消不动、确认才执行）；会话卡/SFTP 行加 role/focus/selected，SSH 按钮在展开时变「取消 SSH」；会话名 13px、路径 12px。pty-console 0.1.1。新增 `TestPTYConsoleAutoOpensWorkspaceSession` 与确认框取消/确认回归。
- computer_use 操作界面：操作记录上方新增搜索框 + 「仅失败」复选与命中数 / 无命中空态，历史 Scroll 加 `scroll-key + follow-end`；「清空记录」加二次确认（取消不改历史，文案纠正为只清操作记录）；模式徽标 `accent` → `fg` on `accentBg`（4.41→10.93:1）；记录方法 13px、input/错误 12px、时间 11px。computer-use 0.2.1。三个插件 `plugin.json` 用 `adat plugin build -write` 重算 `ui.digest`；`TestComputerUseConsoleWindowLivePreview` 实测 11 帧/2.2s（5.0fps）并覆盖新筛选与确认流。
- 验证：`ada_t` 全量 `go test ./...` 通过；`ada_chat` `go test ./internal/ui -count=1` 通过（含 Windows 真实 computer_use 与真实 PTY 用例）。未做真实 NVDA 读屏、强制暗色与高 DPI 人工走查（报告 §5 列明）。

### 优化：宠物对话自动跟随最新消息并放宽正文长度

- `App.ReadChat` 的单条 Markdown 正文字符上限从 200 提到 `4000`（`chatReadTextLimit`），长回答的标题、列表、表格与代码块不再在半句处截断；仍保留 `…` 省略与换行。
- TSX `Scroll` 新增 `scroll-key` + `follow-end` 属性：按 key 跨帧保存 MyGo `ScrollState`，原来在末尾（或首次）自动滚到最新内容；用户手动上滚后不再拉底，保留阅读位置。桌面宠物消息区使用 `scroll-key="pet-chat-messages" follow-end`。
- `TestReadChatPreservesMarkdownNewlines` 等测试同步更新，覆盖 4000 字符裁剪与 Markdown 多块内容。

### 优化：宠物对话消息按 Markdown 渲染

- 新增通用 TSX 控件 `Markdown`（`ada_t/internal/templatec` 白名单 + `mygoui` 调用 MyGo `markdown.View`），支持标题、列表、引用、表格、链接、行内代码和围栏代码块，颜色随窗口主题。
- `App.ReadChat` 改为 `clipMarkdown`，只按字符数裁剪不再用 `Clip` 折叠换行；否则列表/代码块会被压成单行。`host.chat.read` 的单条上限后来放宽为 4000 字符（见上一条）。
- `PetDesktop` 与 `PetBuddy` 消息正文改用 `<Markdown>`；顶部气泡摘要 `state.speech` 用 `plainSpeech` 去掉 Markdown 原始标记，不再露出反引号/星号。
- 新增 `TestReadChatPreservesMarkdownNewlines`、`TestDesktopPetRendersMarkdown` 覆盖换行保留、列表/粗体/行内代码/代码块渲染与原始标记不直接显示。

### 优化：桌面宠物形象选择改为头部下拉

- `PetDesktop` 顶部「主窗」按钮旁新增 Popover 下拉：锚点显示当前宠物形象、点击展开 6 个形象选项，选择后写回 `host.pet.set` 并收起；左侧栏去掉「选择形象」区域，只保留机器人与对话列表，释放更多垂直空间。

### 优化：桌面宠物启动即显示并支持拖动位置

- 桌面宠物窗口在应用启动后即显示（不再等主窗口最小化）；主窗口还原/托盘显示不再隐藏宠物。`window.pet` 槽位停用或插件停用时通过新 `Host.SyncPetWindow` 钩子立即隐藏，重新启用时恢复。
- 新增 TSX `drag-window` 属性（`ada_t/internal/templatec` 白名单 + `mygoui` 映射 `Element.DragWindow()`）。宠物窗口根节点设为拖动把手：收起态可拖头像区域、气泡仍可点击展开；展开态可拖头部及空白区域。拖动后的左上角坐标写入 `Prefs.PetWindowX/Y/Moved`，下次启动恢复；展开/收起时保留位置并约束在工作区内。
- 收起态新增「可拖动我移动位置」提示。

### 优化：桌面宠物对话窗改成精简版 ada_chat 双栏布局

- 展开窗口由 `372×380` 增为 `660×480`：左侧是宠物形象选择 + 机器人列表（选中行用强调色描边），右侧是主对话区（当前机器人名称与状态、最近 20 条消息、输入框与发送按钮）；保留「主窗」「收起」与原有轮询/发送服务。
- 修正选中项文字对比度（`accentBg` 上使用 `theme.accent`），桌面宠物由 `PetDesktop.tsx` 更新并重新编译插件摘要。

### 新增：插件列表可按槽位停用桌面插件

- `Prefs.DisabledPluginSlots` 持久化 `{pluginId, slot}`；`App.PluginSlotEnabled` / `SetPluginSlotEnabled` 与整个 `DisabledPlugins` 独立：只隐藏某个槽位贡献，不卸载插件，也不影响该插件的其它槽位或机器人侧工具装配。
- 插件列表展开详情后列出该桌面插件的槽位（去重），每个槽位有「停用插槽 / 启用插槽」按钮与「槽位已停用」标记。`Host.slotViews` 在读取层统一过滤，`Draw/DrawOwned/Has/WindowTitle/BotMenuEntries` 及消息级槽位绘制都遵守；插件托盘入口也忽略已停用槽位。
- 新增 `TestPluginSlotTogglePersists` / `TestPluginSlotToggleRollsBackOnSaveFailure`（偏好落盘/回滚）与 `TestHostSlotDisableFiltersOnlyOneSlot`（停用 window.pet 只隐藏该槽位，聊天浮卡仍可用，重新启用恢复）。

### 修复：停用内置桌面插件（如 pet-buddy）后仍装载/悬浮面板仍然存在

- `loadBuiltin` 现在与普通磁盘插件一样检查 `App.PluginEnabled(id)`：启动时跳过停用的内置 UI 插件，并把来源目录记入 `Host.loaded` 以便随后启用。
- 已装载的内置插件现在会登记目录，插件列表点「停用」可立即 `Unload`，点「启用」走 `loadBuiltinDir` 保留 builtin 信任来源并重新装载；不再误走需要签名的 `LoadDir`。
- 新增回归测试 `TestDisabledBuiltinPetBuddySkippedAndReenabled`：停用立即可卸载、重启仍跳过、重新启用立即恢复。

### 变更：宠物形象改用开源 Microsoft Fluent Emoji 3D 素材

- 借鉴桌面宠物开源项目与表情开源库的做法，宠物形象从小尺寸线性 Lucide 图标换成 **Microsoft Fluent Emoji（MIT）** 的 3D 表情素材：小猫（Cat face）、小狗（Dog face）、小兔（Rabbit face）、小鸟（Bird）、小鱼（Fish）、小龟（Turtle）。6 张 256×256 PNG 以 data URL 形式内嵌在 `ada_go/plugins/ui/pet-buddy/ui/pet-art.ts`，由主窗口气泡/面板选择项/头部与桌面宠物大头像/选择项/头部共同使用；`PetBuddy.tsx` 与 `PetDesktop.tsx` 改用 `<Image>` 渲染，交互与 `petStyle` 持久化不变。
- 许可证与出处：新增 `ada_go/plugins/ui/pet-buddy/LICENSES/fluentui-emoji-MIT.txt`（随发布包复制），并在 `ada_go/docs/third-party-licenses.md` 第 2 节登记 6 个上游文件路径、MIT 全文与“修改素材须同步更新文档”的约束；`pet-art.ts` 头部注明来源与许可。
- 验证：`ada_chat/internal/plugins` 内置清单与实际装载测试通过（插件模块 `pet-art.ts` 编译进组件包）；`ada_chat/internal/ui` 的 `TestPetBuddyClickChooseBotAndChat`、`TestDesktopPetWindowView` 通过，新截图确认 3D 猫/狗形象与六选一选择行正常渲染；`ada_chat` 与 `ada_t` 构建通过。

### 新增：宠物形象选择（pet-buddy 0.3.0）

- `pet-buddy` 新增 6 种宠物形象：小猫（默认）、小狗、小兔、小鸟、小鱼、小龟，各自对应 Lucide 图标（`ada_t/backend/mygoui` 图标白名单补充 `dog` / `rabbit` / `bird` / `fish` / `turtle`）。主窗口宠物面板与桌面宠物面板都增加「选择形象」一行（6 个带图标与名称的选择项，当前项高亮），收起态气泡/桌面大头像、面板头部图标与名称随选择立即切换。
- 选择持久化到宿主偏好 `Prefs.PetStyle`（`config.json` 的 `petStyle`）：`ada_chat/internal/app/pet.go` 提供 `ValidPetStyle` / `CurrentPetStyle` / `SetPetStyle`（白名单校验、非法值回落 `cat`、保存失败回滚）；`ada_chat/internal/plugins/pet.go` 暴露 `host.pet.get` / `host.pet.set`，切换后经 `EmitTo("pet-buddy", "pet.style", {style})` 广播，让主窗口宠物与桌面宠物两个组件同步换形象。
- `pet-buddy` 插件升至 `0.3.0`，清单新增 `host.pet.get` / `host.pet.set` 能力；桌面宠物窗口展开态高度调整为 `372×450` 以容纳形象选择行。文档更新 `ada_chat/docs/pet-buddy.md`。
- 验证：新增 `ada_chat/internal/app` 的 `TestPetStyleDefaultsAndPersistence`、`ada_chat/internal/plugins` 的 `TestHostPetServices`，并扩展 `TestPetBuddyClickChooseBotAndChat` / `TestDesktopPetWindowView` 覆盖点击「小狗」切换形象与偏好写入；`ada_t/backend/mygoui` 的 `TestIconByName` 覆盖 6 个宠物图标；相关测试与 `ada_chat`、`ada_t` 构建通过，截图确认选择行与图标渲染正常。

### 新增：主窗口最小化后在桌面显示宠物（pet-buddy 桌面模式）

- 主窗口最小化（标题栏最小化按钮或系统最小化）时，桌面入口创建并显示一个独立透明、无边框、始终置顶、不占任务栏的原生窗口（`Frameless + Transparent + AlwaysOnTop + SkipTaskbar`），放在主显示器工作区右下角（留 24 DIP 边距）；主窗口还原、点宠物面板的「主窗」或从托盘显示时自动隐藏，隐藏后停掉消息轮询。
- 新槽位 `window.pet`（`ada_chat/internal/plugins/window.go`）与宠物组件 `PetDesktop.tsx`：收起态是大猫头像（96px 圆底）+ 对话气泡（显示最近一句助手回复，点击展开）；展开后是大 348px 精简面板（机器人列表、最近 6 条消息、输入框、发送），面板尺寸切换经 `host.window.setPetPanel` 在收起 `352×156` 与展开 `372×380` 间调整并保持底边稳定，点「主窗」经 `host.window.showMain` 还原主窗口。桌面视图由 `ada_chat/internal/ui/pet_window.go` 的 `NewDesktopPetWindow` / `DesktopPetWindowOptions` 提供，宿主 `Root` 对 `standalonePet` 走透明根。
- 宿主新增 `Host.SetMainWindowHooks` 注入还原主窗与切换面板尺寸的回调，并暴露 `host.window.showMain` / `host.window.setPetPanel`；`pet-buddy` 插件升至 `0.2.0`，清单增加 `PetDesktop` 组件、`window.pet` 槽位及两项能力；主入口在 `win.OnMinimize` / `win.OnRestore` 上挂接显隐，`showMainWindow` / `hideMainWindowToTray` 同步收起宠物，独立窗口重绘循环也覆盖宠物窗口。
- 验证：新增 `ada_chat/internal/plugins` 的 `TestHostWindowServices`（能力暴露、回调注入与未注入报错）与 `ada_chat/internal/ui` 的 `TestDesktopPetWindowView`（收起态文案、点击展开触发尺寸回调、选机器人、输入发送、回复展示、主窗/收起按钮回调），并生成收起/展开态截图；`ada_chat` 的 `go build ./...` 与 `go test ./cmd/ada_chat ./internal/plugins ./internal/ui` 相关用例通过。说明见 `ada_chat/docs/pet-buddy.md`。

### 新增：宠物伙伴 UI 插件（pet-buddy）

- 新增内置纯界面插件 `ada_go/plugins/ui/pet-buddy/`（`id: pet-buddy`，槽位 `chat.overlay.top_right`，order 40）：收起态是对话区右上角一枚带猫图标的「小宠」气泡，显示最近一句对话；点击展开面板后可选择机器人（按 `host.bots.list` 列出，当前选中项高亮）、输入文本并发送，面板内展示最近 6 条消息与角色标签，小宠气泡同步显示最新回复。
- 宿主新增两个面向界面的服务 `host.chat.send` / `host.chat.read`（`ada_chat/internal/plugins/chat.go`），底层复用 `App.SendChatMessage` / `App.ReadChat`（`ada_chat/internal/app/chat_external.go`）：`send` 复用机器人最近一条普通会话（没有则新建），生成中自动排队，与输入框发送同一路径；`read` 按 `sessionId` 或最近普通会话返回裁剪后的消息只读快照。面板打开期间约 700ms 轮询一次，关闭或卸载停止定时器。
- `ada_t/backend/mygoui` 图标白名单补充 `cat`（`lucide.Cat()`）；`ada_chat` 插件分类归入「对话与任务」，托盘图标补 `lucide.Cat()`；`builtinIDs` 登记 `pet-buddy`。
- 验证：`ada_chat/internal/app`（`TestSendChatMessage*` / `TestReadChat*`）、`ada_chat/internal/plugins`（`TestHostChatServices`）、`ada_chat/internal/ui`（`TestPetBuddyClickChooseBotAndChat` 覆盖点击展开、选择机器人、输入发送、回复展示、收起）及 `ada_t/backend/mygoui`（`TestIconByName`）全部通过；`ada_chat`、`ada_t` `go build ./...` 通过。说明见 `ada_chat/docs/pet-buddy.md`。

### 变更：操作界面预览提升为 200ms 目标节拍与 2.5K 无损 PNG

- 刷新频率：`ComputerUse.tsx` 的预览周期由 `1200ms` 提到 **`200ms`（5fps 目标）**，按两次抓取开始时间补足剩余间隔（截图/JS 处理耗时计入周期，较慢时完成即下一帧）；历史/脚本列表轮询降到约 1 秒。暂停/继续、关窗 `window.close` 停表与重开恢复保持不变。
- 清晰度：`PREVIEW_EDGE` 由 `720` 提到 **`2560`**，输出格式由有损 JPEG 改为**无损 PNG**；活动窗口聚焦裁剪不变。`computer.preview` 走 `png.BestSpeed` 压缩（只减少压缩耗时、不损失像素，文件比默认压缩略大），普通 `computer.screenshot` 仍用默认压缩级别。成功预览帧数写入 `desktop.status.previewFrames` 供诊断/回归测量；`computer.displays` 也列为只读观察不写历史，避免操作台首次取显示器信息混进真实操作记录。
- 内存预算：`ada_t` Image 解码上限由 1600 提到 **2560** 像素边（2.5K 原始像素不再被二次缩小）；位图缓存由「最多 16 张」升级为同时受 **32MiB 解码位图字节预算**约束，2560×1424 一帧约 14.6MiB、只保留最近约两帧，5Hz 连续换帧按最久未用淘汰并 `ReleasePixels`，避免高清预览累积数百 MB；同节点同 src 仍命中缓存不重复解码。
- 验证：Windows 真机 UI 测试 `TestComputerUseConsoleWindowLivePreview` 以最大化记事本做 2560×1424 整屏高清压测，实际输出 `2560×1424` 无损 PNG（旧上限会压到约 720 长边），在每次新帧都真实解码渲染的情况下 **2.2 秒返回 10–11 帧（约 4.5–5fps，目标 200ms/帧）**；继续验证轮询不污染历史、关窗停止、重开恢复与无「图片无法显示」。`ada_t` 新增 `TestImageBitmapMemoryBudgetEvictsOldFrames`，`plugins/computer_use.TestObservationCallsDoNotPolluteHistory` 覆盖 `displays` 不记账。本条的 200ms/2560 PNG/解码边 2560/32MiB 预算参数取代下方上一条操作界面初版中的 1200ms/720 JPEG/1600/仅按 16 张计数口径。

### 新增：computer_use 独立操作界面（私有桌面实时预览/状态/记录）与 ada_t Image 控件

- `ada_go/plugins/ui/computer-use` 的 `window.main` 组件升级为独立原生「computer_use 操作界面」（插件版本 0.2.0）：插件托盘打开后显示头部模式徽标/桌面名/可见窗口数/实时状态，左侧大画幅预览活动应用，右侧后端状态卡（活动窗口、虚拟指针、应用运行状态、捕获窗口/尺寸）、最近 100 条操作记录与脚本记录；保留脚本 JSON 运行、清空记录、手动刷新，新增「暂停预览/继续预览」。`interactive` 交互桌面模式只显示日志/状态，不自动截取用户真实屏幕。
- 实时预览：组件在 `open` 事件后才启动异步轮询（1200ms，不阻塞 UI/模型），关闭独立窗口收到宿主新增的 `EventWindowClose`（`window.close`）后清定时器、丢弃在途写入并释放最后一帧；`ada_chat/cmd/ada_chat/plugin_window.go` 在 `OnClosed` 调用 `Host.NotifyWindowClosed`，`onUnmount` 兜底。预览按 `desktop.status` 的活动窗口矩形选所在显示器、外扩 24px 裁剪到屏幕内作为 `region`，以 `computer.preview` 返回聚焦活动的合成 JPEG（`maxEdge=720`），小桌面窗口不再缩成整屏里的一个小点。
- `plugins/computer_use` 新增 `computer.preview`（仅 virtual，复用虚拟截图合成但 UI 传 JPEG；interactive 明确拒绝自动截真实屏）。`Engine.Handle` 将 `history.list/script.list/desktop.status/preview` 视为只读观察不写操作历史，避免每秒轮询把真实 `app.launch`/键鼠操作挤出最近 300 条。虚拟截图 PrintWindow 增强：读取 DIB 前先换回旧 GDI 对象保证像素落盘；成功返回但全零缓冲（窗口首绘未就绪）短暂让步重试最多 3 次，仍全零则不计入 `capturedWindows`，不把黑块盖到画布；launch 窗口出现后 settle 150ms。
- `ada_t` 受限 TSX 新增原生 `<Image>` 控件：编译白名单 `src/fit/label/radius/width/height/min-max/grow/basis/padding/opacity/align`；`mygoui` 解码 `data:image/{png,jpeg,gif,webp,bmp};base64,…`，`contain`（缺省）/`cover`/`fill` 按布局尺寸显示，坏图显示占位而非拖垮窗口。只允许白名单 MIME 的内联 data URL（拒绝文件/网络/非图片 MIME/坏 base64，原始字节 ≤8MiB、解码边 ≤1600）；按窗口节点缓存已解码位图（同 src 不重复解码，最多 16 张，换帧淘汰并 `ReleasePixels`）。文档更新 `ada_t/docs/cheatsheet.md`、`tsx.md`、`ada_go/docs/plugin-authoring.md`。
- 验证：`ada_t` 全量 `go test ./...` 通过，新增 `templatec.TestImage`、`mygoui.TestImageWidgetRenders`（实际 RGBA 像素为红色/坏图占位）、`TestImageBitmapCacheAndEviction`、`TestDecodeInlineImageGuards`；`ada_chat/internal/ui.TestComputerUseConsoleWindowLivePreview`（Windows）构建真实 `computer_use.exe`，在独立窗口里从空桌面等待到启动记事本后出现 `实时预览中/私有桌面合成截图/捕获窗口` 且无「图片无法显示」，并验证轮询不写入历史、`NotifyWindowClosed` 后停在「预览已停止」跨周期不恢复、重开恢复；`plugins/computer_use` 新增 `TestObservationCallsDoNotPolluteHistory` 并全量 `go vet/test` 通过。

### 新增：computer_use 私有 Desktop 轻量虚拟桌面后端（默认不抢用户输入）

- `computer_use.exe` 升级到 `0.2.0`，新增桌面后端选择：`--desktop virtual|interactive` > 环境变量 `ADA_COMPUTER_DESKTOP`（`real` 为 `interactive` 别名）> **默认 `virtual`**。`ada_chat` 启动的机器人服务进程不带参数，因此机器人默认在私有虚拟桌面操作；需要旧的真实桌面行为时设置 `ADA_COMPUTER_DESKTOP=interactive` 后重启宿主。
- `plugins/computer_use` 新增 Windows 后端：用 `CreateDesktopW` 在当前 Window Station 创建 `AdaVirtual-<pid>-…` 私有 Desktop 对象，`computer.app.launch` 以 `CREATE_SUSPENDED` + `STARTUPINFO.lpDesktop` 把 GUI 应用启动到该桌面，先加入带 `KILL_ON_JOB_CLOSE` 的 Job Object 再恢复线程，使用 `CREATE_NO_WINDOW` 不弹控制台；支持 `args/cwd/waitMs/maximize` 并等待新应用窗口出现。进程/子进程/窗口只属于私有桌面，不调用 `SwitchDesktop`，用户屏幕不被切换。
- 接口：`hello.methods` 新增 `computer.app.launch`、`computer.desktop.status`、`computer.desktop.reset`；原有 `computer.displays/screenshot/mouse.*/keyboard.*/uia.list/window.*/script.run` 名称不变，由 Engine 按启动模式路由到对应后端。`ada_go/plugins/ui/computer-use` 新增 `computer_app_launch`、`computer_desktop_status`、`computer_desktop_reset` 工具并更新工具摘要；`ada_chat` 动态映射保持原样。
- 虚拟后端输入隔离：`mouse.move` 只更新虚拟指针并投递 `WM_MOUSEMOVE`；`mouse.click/scroll` 在私有桌面应用窗口 Z 序内做子控件命中测试后定向 `PostMessage`（左/右/中键、多击、`WM_MOUSEWHEEL`）；`keyboard.type` 沿活动窗口的输入子控件（RichEdit/Edit 等）发送 `WM_CHAR`，支持中英文与换行；`keyboard.key` 支持 enter/tab/backspace/delete/esc/方向键/home/end/PageUp/PageDown/F1–F12 与单字符，带修饰键组合明确报不支持；`window.click/type` 只接受私有桌面可见应用 HWND，顶层坐标自动换算/路由到子控件，foreign HWND 拒绝。虚拟后端源码不调用 `SendInput`、`SetCursorPos`、`mouse_event`、`keybd_event`、`SwitchDesktop`（新增静态守卫测试）。
- 虚拟截图与 UIA：`screenshot` 用 `PrintWindow(PW_RENDERFULLCONTENT)` 按 Z 序把可见应用窗口合成到物理像素画布，支持显示器/区域/`maxEdge` 盒滤波缩小/PNG/JPEG，返回额外字段 `backend:"virtual"`、`capturedWindows`；不会截取用户真实屏幕。`uia.list` 用 `lpDesktop` 把隐藏的 Windows PowerShell 5.1 STA 助手启动在私有 Desktop 上执行同一份 UIA 遍历脚本（独立 stdout/stderr 管道、25 秒超时、加入同一 Job），因为默认桌面的 `AutomationElement.FromHandle(私有 HWND)` 会 `ElementNotAvailable`。
- 清理：`desktop.reset` 终止并关闭旧 Job、换新 Job，清空 apps/活动窗口/虚拟指针并复用同一个 Desktop 对象（Windows 刚销毁桌面或系统繁忙时立即重建可能短暂返回 `ERROR_REVISION_MISMATCH`/`ERROR_NOACCESS`；首次创建用唯一名称最多重试 140 次、线性退避封顶 200ms，累计约 26 秒）。worker 正常退出关闭 Job 与 Desktop；被强杀时 Job 句柄关闭触发子进程全部终止。
- 边界：私有 Desktop 与用户同登录会话、同 Window Station，是输入/窗口隔离的轻量后端，**不是安全沙箱**（共享用户文件/网络/剪贴板）；普通 Win32/标准 Edit/RichEdit 可用，DirectComposition/部分 GPU/自绘控件可能不响应定向消息或 PrintWindow 空白，组合键、剪贴板 API、跨桌面接管用户已有窗口不在本期，详细说明见 `plugins/computer_use/README.md`。
- 验证：新增 `TestVirtualPrivateDesktopEndToEnd`（真实 Windows 私有 Desktop 上启动独立 Win32 夹具：截图/缩放/UIA/中英文键入/Enter/组合键报错/虚拟鼠标移动点击滚轮/顶层 window.click/type/reset 后复用重启；真实 `GetCursorPos`、`GetForegroundWindow` 仅作诊断采样，外部用户/系统活动与线程 DPI 取整都会影响它，不作为隔离断言）与 `TestVirtualBackendAvoidsRealInputAPIs`（静态禁止虚拟后端生产源码使用真实输入/切桌面 API）、`TestDesktopModeResolution`、`TestResolveDesktopMode`；`ada_chat/internal/plugins.TestComputerUseClientHelloAndDisplays` 断言默认虚拟后端与新增方法。`go vet ./...`、`go test ./...`（`plugins/computer_use`）通过。

### 变更：移除步数与累计 Token 上限；失败熔断仅限当轮；达到模型上下文阈值自动压缩

- `core/agent-loop`：删除 `maxSteps=64` 与 `maxTurnTokens=4,000,000` 的默认值、配置字段、`RunOptions` 字段和检查逻辑；发布 preset 不再写这两项，也不在累计折算 Token 到限时中止。`TurnResult.Usage` 仍完整累计原始输入/缓存/输出供展示。`TestNoModelCallLimitAfter64` 验证连续 70 次工具调用后仍能完成最终答复。
- `maxRepeatedFailures` 保留默认 3：`turnGuard` 每次 `Run` 新建，只记录当前用户消息这一轮同工具连续同类失败；成功清零、本轮结束即丢弃，下一条用户消息重新计数。`RunOptions.MaxRepeatedFailures` 仍只覆盖本次运行。新增 `TestRepeatedFailureResetsOnNextTurn` 验证同一会话第一轮熔断、第二轮正常完成。ELIMIT 的中止展示统一称作「保护机制触发」而不是预算耗尽。
- `session-stats`：原 `tokens` 把每次模型调用的 `inputTokens` 累加并把历史压缩量简单相减，长会话投影会到千万级，不能代表当前上下文。现在每次 `assistant/message` 以该次真实 `inputTokens+outputTokens` **覆盖**当前占用，后续 `tool/result`/`user/message` 追加文本估算；`compact/summary` 将占用重置为摘要估算，下一次真实 usage 再校准。`TokenCount()` 返回实时上下文估算，原始用量仍由回合结果单独统计。投影版本升至 **v2**，旧检查点自动失效重放，不会把历史累计值当成当前占用而触发压缩。
- 自动压缩：`agent-loop` 新增 `compactThreshold`（占模型 `ContextWindow` 的百分比，默认 80）；每次模型调用前若实时估算达到 `窗口×百分比/100`（或显式绝对 `contextBudget`），自动调用 `compaction` 服务写 `compact/summary` 再继续；压缩后仍达到阈值才返回 `ECONTEXT`。`compaction-basic` 默认确定性摘要（`keepRecent=8`、最多 4096 字符）。
- 桌面模型设置接通运行时：`Supervisor.baseEnv` 下发 `ADA_LLM_CONTEXT_WINDOW` 与 `ADA_LLM_SUMMARY_THRESHOLD`；`host/cli.providerOverride` 把窗口写入 `llm-openai.models[].contextWindow`、把百分比写入 `agent-loop.compactThreshold`。当前模型设置 `1000000` / 摘要阈值 `80%` 时，实际约在上下文达到 800,000 Token 时触发压缩，未配置时用窗口默认与 80%。
- 回归：`TestAutoCompactionAtModelWindowThreshold` 覆盖模型窗口 1000、阈值 50%、真实用量 650 自动写入 1 条摘要并完成；`TestCompactionFitsBudget`、`TestContextBudgetReturnsECONTEXT` 继续覆盖绝对阈值与压缩后仍超限；`session_stats_test.go` 验证真实 usage 覆盖不累加、压缩后按摘要重置；`TestProviderOverrideContextWindowAndSummaryThreshold`、`TestBaseEnvInjectsContextSettings` 覆盖桌面到运行时配置链路。此前「未发布」中关于 `maxSteps`/`maxTurnTokens` 的条目是已落盘历史，按本条最新口径为准。

### 修复：长会话中缓存前缀重复计费误熔断，并清理 computer-use 空转与错误文案

- 复盘 12 月 21 日会话 #143 的 `测试 computer_use`（turn-4）：同一会话沿用了前一天约 14.1 万 Token 的历史，本轮 27 次模型调用、29 次工具调用、207.7 秒内原始输入累计 4,147,192（缓存命中 3,668,608，命中率 88.5%；未缓存仅 478,584），输出 6,812。单次请求输入规模只从 141,221 增至 162,602 Token；旧预算把每步重发但已缓存的前缀按全额再次计入，第 28 次调用前以 `ELIMIT` 中止了正常验证。
- `core/agent-loop`：`maxTurnTokens` 改为按**折算 Token** 约束：`未缓存输入 + 缓存命中×0.1 + 输出`，默认额度仍为 4,000,000，`maxSteps=64` 等其它保护不变；原始 `inputTokens/cacheRead/outputTokens` 仍如实累计供界面展示。`ELIMIT` 正文同时给出折算值、未缓存输入、缓存命中及原始输入，新增 `TestMaxTurnTokensWeightsCachedInput` 验证缓存前缀不再误伤、真正未命中大输入仍会中止。
- `ada_chat` 失败展示：`BotTurnFailed` 按原因区分「本轮已中止 / 连接中断 / 执行未完成」；supervisor 从多层 RPC/控制包装中提取确定性 `ELIMIT` 的真实预算说明，不再把外层 `EUNAVAILABLE` 显示成断线。新增 `TestBudgetStopReasonUnwrapsLimit` 与 `TestFailureLabelDistinguishesBudgetFromDisconnect`。
- `computer-use` 工具：`computer_script_run` 的摘要与 `method` schema 明示使用 `displays`、`screenshot`、`mouse.move`、`window.type` 等端点名，不能把 `computer_displays` 这类下划线工具名当步骤；独立进程的未知方法错误补充正确示例。脚本返回 `ok:false` 时映射为工具 `status=error`，让失败指纹与连续失败熔断能识别，不再显示绿勾成功。
- `computer_uia_list`：300 元素响应原先输出 29,730 字符并截成无效 JSON，下一步输入立即增加约 1 万 Token。现在最多约 16K 字符，超出时保留能容纳的元素前缀并返回合法 JSON（`totalElements/truncated/note`），工具说明建议先用较小 `maxElements`、确认窗口优先用局部截图。

### 新增：computer_use 独立进程（截图/鼠标/键盘/UIA/后台窗口/脚本）并移除 computer-helper

- 新增 `plugins/computer_use/` 独立 Go 模块与 `computer_use.exe`；基于公共
  `ada_chat/procplugin` Server，hello 动态公布 `computer.*` 方法。
- 能力：display/screenshot；mouse move/click/scroll；keyboard type/key；Windows UI
  Automation 控件树；顶层窗口枚举 + PostMessage 后台点击/输入（不抢焦点）；
  最多 100 步的脚本执行、操作记录(最近 300 条)和脚本记录。
- 新增 `ada_go/plugins/ui/computer-use` 插件：agent `computer_*` 工具 + window.main
  独立窗口（查看操作历史、脚本记录、可运行单行 JSON 脚本）。
- `ada_chat` 通过 Host.ComputerMethods/ComputerInvoke 动态映射 hello.methods 到
  `host.computer.*`；Supervisor 动态注册 agent 反向 RPC；Hello.extensions 增
  `host.computer`。computer_use.exe 随发布包构建到 bin/。
- 移除 `ada_go/plugins/tool/computer-helper` 及 builtin 注册；rpc-release 的
  computer-helper / seam-computer / computer-win32 / computer-guard 消费者换为
  `computer-use`。旧的 seam/provider 实现文件保留供其他用途/历史参考。

### 变更：抽出通用进程 RPC（procplugin），ada_kako 切换到该方案

- 新增公共包 `ada_chat/procplugin`：`Server` 封装 hello 方法清单公告、按名称
  JSON 参数分发、事件广播；`Process`（RPC client）封装按需启动、管道接线、
  握手、调用、stderr 日志、事件回调与断线后重启。
- `plugins/ada_kako/engine/worker.go` 改用 `procplugin.Server`；`ada_chat` 的
  `terminalClient` 删除手写进程/wire/client 生命周期，改为薄 `terminalBackend`
  适配层并委托 `procplugin.Process`。
- 新增 `ada_chat/procplugin/procplugin_test.go` 验证 hello 动态接口、方法分发、
  hidden 方法、未知方法错误与事件帧。新增 `docs/process-rpc.md` 记录通用方案。

### 变更：ada_kako RPC 接口清单改为动态公布/映射

- worker `hello` 新增 `methods: MethodInfo[]`（`pty.*`、`ssh.open`、`sftp.*` 的名称/
  标题/参数提示）；`engine.Methods()` 是 ada_kako 自己维护的接口目录。
- `ada_chat` 不再逐条写死 `host.pty.*` 的暴露/注册：Host 按清单动态
  `ExposeHost("host", name, rawJSON 转发)`，Supervisor 按清单动态
  `rpc.Handle("host.pty."+suffix)`；统一走 `engine.Backend.Invoke/TerminalInvoke`
  透传原始 JSON 参数。新增 `host.pty.methods` 便于查看当前接口清单。
- pty-console UI 的 `ui.capabilities` 改为通配 `host.pty.*`，`pty.list` 等无参调用
  传 `{}` 以适配通用 RawMessage 转发。`terminal_client_test` 断言 hello.methods 返回
  接口列表。

### 变更：PTY 改为独立 ada_pty 进程，接入 host.pty.* RPC，新增进程管理

- 新增独立程序 `ada_chat/cmd/ada_pty`（随包发布为 `bin/ada_pty.exe`）：stdin/stdout
  走项目现有 `control-rpc/wire` 行式 JSON RPC，`hello` + `pty.open/list/snapshot/
  read/write/resize/close/clear/closeAll` 会话方法及 `terminal` 事件；`RunTerminalWorker`
  复用 multi-session terminalManager，退出时 closeAll。`ada_chat` 的 `terminalClient`
  按需启动/握手、经 wire 请求和事件转发，实现 terminalBackend；`Host.UseTerminalProcess`
  在桌面入口启用（测试/嵌入仍可用进程内 manager），`TerminalProcessStatus` 可读 PID。
- 接口命名统一为 **host.<进程名ID>.***（进程 ID `pty`）：UI capabilities 从
  `host.terminal.*` 迁到 `host.pty.*`（旧名保留兼容别名），TS 工具/插件用
  `invoke("host.pty.*")`；`rpcclient.Hello` 声明 `host.pty`（保留旧 terminal），
  Supervisor 注册 `host.pty.open/list/read/write/resize/close`。
- 新增内置 `process-manager` UI 插件（`page.main`，`host.processes.list/stop`）与
  `Host.SetProcessHooks`/`ProcessInfo`；`cmd/ada_chat/processes.go` 汇总 self、
  `Supervisor.Instances()` 的 agent 工作区进程（新增 InstanceInfo.Key）、`ada_pty`
  worker 和所有 PTY shell。支持 AlertDialog 二次确认「结束此进程」：
  `Supervisor.StopInstance` 或 `Host.StopTerminalProcess/TerminalClose`。只列
  ada_chat 管理的进程，不扫系统进程表。
- PTY 界面设计更新：终端图标+副标题、带 accent 的当前会话卡片/边框、会话栏标题、
  「起始目录/状态/按钮」控制卡片，发送键改 PrimaryButton。
- 测试：`terminal_client_test.go` 用 `go build ./cmd/ada_pty` 后走真实子进程的 wire RPC
  全链路与 Host.UseTerminalProcess；`process_manager_test.go` 覆盖页面列举与结束确认；
  pty UI/bridge 测试更新宿主 `host.pty` 名称。

### 修复：子会话头部精简；PTY 独立窗口首帧不再停在「0 个会话」

- 子代理只读抽屉的头部只保留标题（子会话 · <agent>）、用时与关闭按钮；不再显示
  只读徽标、模型、步数、工具数、子会话 id、状态尾注，避免窄屏头部溢出两块。
  只读属性继续由底部固定提示和没有消息输入框表达。`TestSubagentViewerReadOnly`
  断言头部文本顺序恰为标题→用时→关闭，并更新 `subagent-viewer.png`/`subagent-live.png`。
- `openPluginWindow` 原先在窗口登记入 `pluginWins` 之前就发 `Host.Open(owner)`；事件
  触发的状态更新虽完成，随后 OnTree dispatch 却找不到该窗口可 Invalidate，首帧就停在
  「0 个会话」。现在先建窗/登记/显示，再发 open 并显式 Invalidate，首个 PTY 会话自动
  在当前活动会话绑定的工作区创建；无头测试按同一顺序（先首帧，再 open）回归。

### 变更：PTY 改为多会话并迁到独立窗口槽位 `window.main`

- `terminalManager` 从单一 active 会话改为 `map[id]*terminalSession`：`open` 每次新建，
  每个会话独立 PTY、cwd、未读输出（128 KiB 尾）与界面 transcript（192 KiB 尾），
  `list/snapshot/read/write/resize/close/clear` 全部按整数 id 寻址；`close` 只结束一个，
  `closeAll` 用于停用插件/退出宿主。`TerminalState` 增加 `transcript`，事件增 `open`/`closed`。
- PTY 插件从 `drawer.right` 迁到新标准槽位 **`window.main`**（`ada_t/plugin.SlotWindowMain`）：
  `ada_chat` 注册该槽位、`Host.DrawOwned`、`WindowTitle`，`ui.NewPluginWindow` 创建独立视图，
  `trayApp.openPluginWindow` 管理每插件一个 `mygo.NewWindow`（系统标题栏、位置尺寸记忆、
  `SetOpenPluginWindow` 回调与跨窗口 Invalidate）；窗口里只画该插件的窗口组件；
  关窗保留会话，重开可回放，停用/退出仍回收全部 PTY。
- PTY 窗口变为多标签控制台：左侧会话卡片列表 +「新建会话」、当前标签的起始目录/状态、
  重启/中断/清空显示/关闭终端；新会话默认取当时活动会话绑定机器人的有效工作区；
  切标签用 `terminal.snapshot` 回放，事件按 id 分发，关闭当前标签不影响其它会话。
- `pty-console` agent 工具新增 `pty_list`；所有操作工具（`pty_write`/`pty_read`/
  `pty_resize`/`pty_close`）改用必填 `id`（不能叫 `sessionId`，那是 host.invoke 的会话身份
  保留键）；`pty_open` 每次新建并返回 id；Host 增 `terminal.list`/`snapshot`/`read`/`clear`
  服务，Supervisor 扩展注册 `terminal.list` 并按 id 转发。
- 测试：真实 PTY 多会话隔离/关闭不影响另一个/snapshot 回放；Supervisor 两 RPC 会话
  两个工作区 PTY；window.main 托盘回调、不占 drawer、多标签新建/切换/关闭；
  TS bridge 六工具与 `id` 参数；磁盘 third-party 清单信任回归。

### 新增：PTY 控制台的 agent 工具（pty_open / pty_write / pty_read / pty_resize / pty_close）

- `pty-console` 升级为 `kind:"ts"` 全栈插件：`plugin.ts` 经 `ada:host.invoke` 的
  桌面 `terminal` 扩展提供 5 个工具，读写右侧抽屉里的同一份 PTY；带技能
  「PTY 控制台使用说明」。`rpcclient.Hello` 的 extensions 增加 `terminal`，
  `Supervisor.handleTerminal` 把会话身份映射到绑定机器人的工作区后调用 Host。
- Host `terminal.read` 增加未读输出 buffer（最多 128 KiB 尾）与按需等待通知；
  `host.terminal.write` 默认由工具补 `\r`，`enter:false` 可送 `\u0003` 控制键，返回
  的 `pty_read` 清掉 ANSI 控制序列并把每次读取作为增量，不重复喂给模型。
- `package.ps1` 把 `pty-console` 加入 `rpc-release` allowlist、暴露五个工具并在
  rpc 系统提示里说明何时使用；普通 release preset 不启用。
- 回归：`ada_chat/internal/plugins/terminal_test.go` 补增量读取；新增
  `ada_chat/internal/bot/terminal_host_test.go`（Supervisor→Host 真实 PTY）与
  `ada_go/platform/bridge/pty_console_helper_test.go`（TS 工具注册/回车/控制键/ANSI
  清理/参数透传/缺 terminal 扩展拒绝）。

### 新增：PTY 控制台插件（右侧抽屉，默认进入工作区）

- 新增 `ada_go/plugins/ui/pty-console/` 纯 UI 插件，挂 `drawer.right`，从左侧「插件」面板
  打开右侧抽屉；内置列表/分类/图标同步登记，清单带 README 与 UI 摘要。
- 宿主 `ada_chat/internal/plugins/terminal.go` 用 `github.com/aymanbagabas/go-pty v0.2.3`
  在 Windows 走真实 ConPTY + PowerShell，其它平台走系统 `$SHELL`；默认 cwd 取当前会话
  绑定机器人的有效工作区（`Resolved`），同目录复用；切换会话/重启/关闭抽屉时回收旧进程。
- 新增宿主能力 `host.terminal.open/write/resize/close` 与插件事件 `terminal`；输出清理
  ANSI 控制序列并保留尾部，界面提供命令输入、重启、中断 Ctrl+C、清空显示和关闭。
  `Host.OpenDrawer` 每次从托盘打开会发 `open` 事件，已挂载组件据此重连 PTY；
  `CloseDrawer`/停用/卸载插件/退出宿主都会结束 PTY。
- 测试：真实 PTY `terminal_test.go`（写入回显、同目录复用、不同 cwd 重启、当前会话 Resolved），
  界面端到端 `pty_console_test.go`（右侧抽屉、起始目录、关后重开、切换会话跟随工作区、
  `type marker.txt` 读回）；状态浮窗测试的异步启动等待顺手稳定（`settleOverlay`）。
  依赖引入的理由与替代方案见 ADR 0033。

### 优化：README.md 与 SKILL.md 支持视图查看和源码查看切换

- 能力抽屉的插件 README.md 与技能 SKILL.md 正文默认用本地 Markdown 渲染为视图；
  文档标题右侧新增「视图查看 / 源码查看」分段切换，源码模式原样显示 Markdown 文本。
  切换方式按文档明细 key 记住（`UI.capsDocSource`），回到列表再进入同一篇文档不会丢选择。
- 视图复用聊天的 `markdownView`（含 Mermaid/代码块），正文过长提示与 128 KiB 截断不改；
  没有正文时仍显示「(没有正文)」。
- 回归：`TestCapsDrawerSkillDetail`、`TestCapsDrawerPluginDetailShowsToolsSkillsReadme`
  覆盖默认视图、切源码看 `##`/`#` 原始标记、切回视图以及两种渲染的截图。

### 移除：workflow-helper；插件明细展示工具、技能与 README.md

- 移除 `ada_go/plugins/tool/workflow-helper`（后端工具、画布 `WorkflowCard.tsx`、清单与文档），
  同时删掉 `platform/bridge/workflow_helper_test.go`。发布脚本的 `$exposeTools` 不再强制暴露
  `workflow_list` / `workflow_show` / `workflow_run`，`$rpcAllow` 不再放行该插件。
- 桌面侧删掉 `internal/plugins/workflow.go` 的 `host.workflow.*` 宿主服务与相关测试，以及
  `builtinIDs`、插件分类、图标映射、`openByEvent`/`exposeWorkflow` 引用；`task-helper` 已在此前
  的主线提交中移除，目录与注册项均无残留。
- `seam/control.CapPlugin`（及桌面 `app.CapPlugin`）新增 `tools`、`skills`、`readme`：
  `hostcaps.Collect` 把工具注册表按 `source == 插件 id` 归到插件，读取清单 `skills` 的
  名称/描述，并从插件目录读取可选 `README.md`（上限 128 KiB）；经 `supervisor` 映射进
  机器人能力快照。能力抽屉插件明细现在显示「工具（N）」「技能（N）」（含说明）和
  「README.md」正文，旧 agent 无新字段时仍保持原降级文案。
- 新增 `hostcaps.TestGroupPluginTools`、`TestReadPluginReadme`、`ui.TestCapsDrawerPluginDetailShowsToolsSkillsReadme`、
  `bot.TestAppCapabilitiesKeepsPluginToolsSkillsReadme`，并扩展 `rpcclient.TestHelloAndSessionMethods`
  的工具/技能/README 往返断言；移除两个流程编排专属 UI 测试。

### 优化：插件任务直接交付，预算熔断不再被宿主自动重试

- 复盘会话 #143：一个 UI 插件请求实际跑成 3 轮，118 次模型调用、138 次工具调用（其中 `run_shell` 111 次），累计输入 10,974,911（含缓存命中）、输出 124,317，耗时约 20 分 58 秒。第一轮 62 次调用没有落盘任何插件文件，耗尽 `maxTurnTokens=4,000,000` 后却只以“传输中断”中止；宿主的自动重试给了两轮全新预算，第二轮写完文件后又把时间花在逆查宿主加载/主题/日志实现，第三轮才最终交付。
- `ada_chat/internal/bot`：`retryablePromptError` 将内层 `ELIMIT` 判为确定性终态，不再因外层包着 `EUNAVAILABLE` 而当瞬时传输故障重启整轮。预算到限时直接把真实原因交还界面/用户，不自动重置预算、重复计费；超时、连接中断等真正瞬时错误的重试语义不变。
- 工具说明：`run_shell` 明示只用于执行程序、构建、测试，读文件/列目录/搜文本改用 `read_file`/`list_dir`/`search_files`；三个文件工具的首选摘要同步补齐，减少用 PowerShell 翻整仓、读编译产物和日志的低效探查。
- `core/agent-loop`：新增只读空转软提醒。连续 8 个工具步骤未通过 `write_file`/`edit_file`/`tool_exec` 推进产物时，下一次请求尾部附一条临时 system 提醒，要求立即落盘第一版或直接交付；写入后清零，提醒不写入会话历史，稳定前缀缓存不受影响。新增 `TestProgressReminderBreaksReadOnlyLoops` 验证只读 8 步后第 9 次请求才出现、写入后消失且会话无残留。
- 发布 preset：`package.ps1` 给 agent/RPC 系统提示加入稳定的「执行方式（优先直接交付）」规则：先做最小必要调查后落盘验证；不把扫描整仓/宿主源码/旧会话日志、推导实现或重复确认当进度；常规 UI/TS 插件按技能最小流程直接写并校验；`adat render` 无宿主服务属预期；需要重启时交付说明而不是杀当前宿主或找热重载。
- 插件技能与速览：`plugin-authoring/SKILL.md` 增加「先直接交付」小节并修正 `adat` 命令（`lint` 目标为 UI 目录并带入口，`build -write` 与 `verify` 在 `ada_t` 模块执行）；`references/ui-plugin.md` 明示技能文档即宿主契约；`plugin_guide` 更新为 `ts/go/ui` 三类，补纯 UI 插件与直接流程，不再漏掉已有 `kind:"ui"` 路线。
- 回归：`TestRetryablePromptError` 覆盖嵌套 `EUNAVAILABLE ... ELIMIT` 不重试；相关 bridge/helper 测试与全量测试保护提示、清单及工具行为。

### 修复：插件列表点击「启用」后磁盘插件消失

- 根因：`App.SetPluginEnabled` 先经 `a.apply` 改内存再 `SavePrefs`，但正式窗口的 `dispatch`（`win.Update`）只把闭包排到下一帧。点击启用时磁盘仍写入旧的停用列表，宿主紧接着执行 `SetEnabled → LoadDir` 又读到旧的停用值而跳过装载；下一帧内存才移除停用项，于是插件既没运行也不在停用表，列表整行消失。停用意图的落盘也存在同一时序缺口。
- `internal/app/plugin_toggle.go`：`SetPluginEnabled` 在调用线程同步更新 `DisabledPlugins` 并完成落盘，返回时内存与 `config.json` 已一致，宿主可立即重载；写盘失败回滚内存旧值并返回错误。
- `internal/ui/plugin_list.go`：磁盘插件启用/卸载失败时回滚启停意图并提示具体错误，保留原列表行供排查后重试；内置插件仍如实提示「已保存，但需要重启窗口才生效」。
- `internal/plugins/builtin.go`：`package.ps1` 会把源码中 `kind=ui` 的插件自动复制进包内 `plugins/`，但未列入 `builtinIDs` 的可选界面插件原先不会装载。现在发布包（父目录含 `.ada-base`）启动时同时发现这些目录，按普通磁盘 UI 插件走 `loadManifest`（尊重停用配置、记录来源目录），因此可运行期停用并在点击启用后立即重装；显式登记的内置插件与源码树开发/测试路径不变。
- 回归：新增 `PluginTogglePersistsBeforeQueuedFrame`、`PluginToggleRollsBackWhenSaveFails`、`EnableDisabledPluginWithQueuedDispatch`，以及真实 UI 点击 `PluginListEnableKeepsRowAndLoads` / `PluginListEnableFailureRollsBackAndKeepsRow`，覆盖异步调度、落盘失败、启用成功保留行、重载失败回滚与重启后状态。
- `internal/plugins/builtin_test.go` 新增 `OptionalUIInBuiltinRootRuntimeToggle`：未登记的纯 UI 插件从内置根自动装载、停用卸载、重启按配置跳过并记住目录、启用立即重装。

### 修复：Agent 工具故障空转与 Token 膨胀（会话 #140）

- 根因复盘：#140 一轮 184 次模型调用、285 次工具调用，累计输入 23,344,721（缓存 22,635,392）、输出 263,073，最终 `aborted`。工具只成功写了 2 次文件；`run_shell` 因 release preset 用 `cmd.exe /C` 且机器人 PATH 将含同名 `cmd.exe` 垫片的 nvm bin 前置，命令反复以 `0xC0000142` 退出；`read_file` 在 `limit<512` 时把正文预算扣成 1 字节，模型陷入 `offset=1` 重读与 89 次读文件/90 次搜索的空转，长推理随历史累加被重复发送。
- `text-helper.read_file`：`limit` 低于 4 KiB 时抬到 4 KiB，正文预算 `limit-512` 始终能推进（旧实现返回 1 字节）；schema 明示下限。新增 `TestReadFileSmallLimitDoesNotCollapseToOneByte` 覆盖 1/80/100/140/220/300/400/511/512/1000 与连续第二页，保留原分页/UTF-8/32 KiB 上限。
- `shell-local`（Windows）：`cmd`/`cmd.exe` 与 `powershell`/`powershell.exe` 裸名固定到 `%SystemRoot%` 系统路径，忽略 PATH 前置垫片；子进程用 `CREATE_NO_WINDOW|HideWindow`；受管环境补齐 `SYSTEMROOT/WINDIR/SYSTEMDRIVE/COMSPEC`；新增 PATH 假 `cmd.exe` 劫持回归、受管环境 PowerShell 实跑及无控制台父进程实跑用例。`shell-helper` 非零退出改为 `status=error`（保留 stdout/stderr/exitCode），界面不再把失败 shell 显示成绿勾。
- 默认解释器与打包 preset：Windows release 的 `shell-helper`/`background-helper` 显式使用 PowerShell 参数 `-NoLogo -NoProfile -NonInteractive -Command`；`ada:jobs` 后端的默认解释器也由 `cmd.exe /C` 改为同一组 PowerShell（其它平台仍 `/bin/sh -c`），与工具说明及模型命令语法一致。即使 preset 未写 `program`/`args`，两条 shell 入口在 Windows 也都默认 PowerShell。
- `core/agent-loop` 本轮预算保护（默认值，可在 `agent-loop` 段配置，`RunOptions.MaxSteps/MaxTurnTokens/MaxRepeatedFailures` 单次覆盖；0 用默认、负数关闭）：`maxSteps=64`、`maxTurnTokens=4,000,000`（累计 input+output，含缓存命中与子代理用量）、`maxRepeatedFailures=3`（同一工具连续同类失败熔断，成功清零）。到限在下一次模型调用前/当前步工具结果落盘后以 `ELIMIT` 中止，保留真实已发生步骤与用量；新增 4 个 guard 回归（步数、Token 预算、重复失败熔断、成功清零不误熔断）。
- 文档：更新 `docs/tool-text-helper.md`、`prompt-cache.md`、`tool-shell-helper.md`、`m4.5-agent-core.md`、`seam-api.md`、`subagent.md`；同步工具/桥接/agent-loop 测试与根变更记录。

### 重构：ada_t 组件迁移到受限 TSX（路线 A）并移除 `.aui`

- `ada_t` 新增 `internal/tsxc` 受限 TSX 前端：每个组件是标准 `.tsx`，`export const template = (JSX)` 是静态外观，`export const style`/`export const i18n` 可选，其余 TypeScript（`export default { name, setup, components }` 等）由 esbuild TSX loader 降级为 ESM。JSX 文本/插值/属性/`a-if`/`a-for`/`a-on:*`/`a-model`/`a-bind:*`/`a-class:*`/`a-prop:*` 经自有解析器静态降级为 `templatec.CompileInput` 的模板 token，继续复用同一份 RenderPlan、native 标签/属性白名单、受限表达式/动作 AST、分支循环归一化、稳定节点 id 与样式令牌；不是 React，不引入 npm/Node/虚拟 DOM/hooks。
- 外观声明在进 esbuild 前按等长空白剥离，行列保持源文件坐标且只改 template/style/i18n 时脚本字节不变；HMR 保持「外观 data-only 保留实例状态、脚本变更重跑 setup」。模块名改为 `<File>.tsx.js`，manifest/预编译格式、运行时 surface/后端重放不变。
- 删除 `internal/sfc` 旧切块器、HTML 模板词法器与 `.aui` 编译分支；`CompileFiles` 只接受 `.tsx` 入口，`CompileDir` 只把 `.tsx` 当组件并忽略旧文件，`DirSignature` 不再监听 `.aui`。样式/脚本/表达式诊断保留源文件行列，新增 TSX 结构/JSX/受限表达式/安全/重复声明等诊断测试。
- 全仓 20 个 `.aui` 组件迁移为 `.tsx`：`ada_t` 示例（Counter/Chat/Sidebar/Bubble/Hello/Host）与内嵌 `Inspector`，`ada_chat/plugins/hello`，`ada_go` 的 11 个工具/界面插件 UI 及 `testdata/ui-plugin`。迁移前后 20 个组件的 RenderPlan、样式、i18n 与告警逐字节一致；迁移后的文件同时通过标准 esbuild TSX 语法解析。
- `ada_t` Go 测试夹具改为 TSX（含新增 `internal/rt/tsx_test.go` 端到端/HMR 与 `internal/compile/tsx_test.go`）；`ada_chat`、`ada_go`、`ada_plugin`、`ada_go/testdata` 测试与插件示例同步。`ada_go/scripts/package.ps1` 的 UI 发布剥源码规则改剥离 `*.tsx`。
- 文档：新增 `ada_t/docs/tsx.md`（完整契约、旧格式对应表与边界），重写 `ada_t/README.md`、`docs/cheatsheet.md`、`docs/plugins.md`、插件助手 `plugin-authoring` 的 TSX 参考（`references/aui.md` 更名为 `references/tsx.md`）、插件/打包/桌面 README；`ada_go/docs/ui-framework.md` 为历史 RFC，仅添加已被 native TSX 路线取代的说明。旧 `.aui` 仅保留在历史变更/ADR/审计记录与明确的「已移除」回归断言中。

### 移除：task-helper（agent 工具与桌面任务卡）

- 桌面：从 `plugins.builtinIDs` 移除 `task-helper`，内置托盘/列表不再装载「任务进度」；删除宿主的 `task.go`、`host.task.get` 服务暴露与机器人右键菜单「查看 task 列表」，并清理插件分类/图标映射。内置 UI 插件由 11 个减为 10 个，`TestBuiltinPluginsActuallyLoad` 增加退役断言，不再保留针对该插件的宿主测试。
- 共享运行时与发布：删除 `ada_go/plugins/tool/task-helper/`（`plugin.json`、`plugin.ts`、`ui/TaskCard.aui`）及 `examples/task-ts/` 示例；从 `scripts/package.ps1` 的 agent/workspace 发布 allowlist 移除，TS 自动发现因此不再复制或编译该插件。CLI 的家目录环境覆盖只保留 `schedule-helper`，移除 `HomeTasksEnv`/`ADA_RPC_TASKS_FILE` 覆盖；Ada Chat supervisor 也不再为机器人进程注入 `ADA_RPC_TASKS_FILE`。
- 测试与文档：移除 task-helper 的 Ada Chat 内置插件测试、ada_go CLI 的 task 装配/运行测试（33、34），更新环境覆盖测试与桌面内置数量；删除 `ada_go/docs/tool-task-helper.md`，同步 AGENTS 索引、打包/里程碑/ADR/计划文档与 Ada Chat README、bot-home、team、single-service 说明。历史评审记录已删除，历史见 git。
- 兼容边界：旧机器人数据中的 `data/tasks.json` 仍由 `App.BotTasksFile`、一次性迁移与 `.adabot` 导入导出路径识别，避免升级时丢文件；不再有 task-helper 运行时读取/写入/展示，也不再有内置任务卡。原生会话计划（`plan`/todo）与项目组任务板不受影响。

### 优化：设置窗口贴左导航与「立即生效 / 单项编辑」双模式

- 修复独立设置窗口左侧仍有空栏：根因是居中限宽（最大 1000 DIP）把原生 Onevra Settings 整体推到 1060 窗口的 `x≈30`（1046 实际窗口约 23），此前只是把导航暖色叠层补到面板外留白，颜色连续但该列仍没有导航内容。现在独立窗将有界面板 `AlignSelf(Start)`，原生导航背景从窗口 `x=0` 起铺，标题与搜索框直接用原生内边距（搜索框 X≤24，旧居中约 35），右侧余量保持内容 Surface；1192 宽旧内嵌页仍居中并保留叠层测试。
- 取消独立设置窗的全局「保存并关闭 / 放弃更改」草稿模式，标题栏始终只有「关闭设置」，按控件语义提供两种交互：
  - **修改即立即生效**：深浅色分段、主色调色点、24 张皮肤卡、「恢复默认外观」、Enter 发送，以及定期自检/只报告/合并后润色/启用 leader 监听开关。`flushImmediateSettings` 在帧末把绑定的真实改动写入 `App.Prefs` 并 `SavePrefs`，立即刷新设置窗、主窗与相应后台循环；成功只回调 `SetSettingsLiveApplied` 让主窗重绘，不弹「设置已保存」，失败回滚内存与控件并提示「保存设置失败」。恢复默认外观现在点击即落盘，仍不改 Enter 发送等非外观偏好。
  - **修改 → 保存 / 取消 单项编辑**：显示名称、Agent 路径/preset、数据目录、机器人根目录、无进展中断、环境命令路径列表、技能自检周期、leader 监听四个数值项，平时只读显示已生效摘要与「修改」按钮；点击后在设置项内展开输入/文件选择与主色「保存」、文本「取消」。一次仅一项可编辑，其余修改按钮禁用；保存只校验并补丁当前项，成功显示规范化值且窗口保持打开并通知主窗一次；取消或 Esc 恢复已保存值不写盘；关窗丢弃未点保存的单项输入。校验错误（文件/目录不存在、整数越界、环境路径非法、写盘失败）在项内保留草稿并可重试。显式保存仍基于当前共享偏好三方合并，保留外部插件停用/模板/主题等写入。
- 新增 `settings_standalone.go` 承载单项外壳、11 个显式编辑项校验/摘要、立即生效字段同步与统一提交/回滚；`settings_window.go` 新增 `SetSettingsLiveApplied`、`invalidateOwnWindow`，独立窗关闭不再有全局拦截（`InterceptSettingsWindowClose` 恒放行），旧内嵌整页的草稿保存/放弃兼容路径保持不变。宿主显式保存仍走 `SetSettingsApplied → NotifySettingsSaved`，立即生效只重绘主窗。
- 测试：`TestSettingsWindowIsDedicatedView` 增加搜索框 X≤24 的真实左对齐几何断言；`settings_window_test.go` 改为验证皮肤点选当帧落盘并刷新主窗、显示名称只读/修改/保存/取消/关窗丢弃、恢复默认立即生效；新增 `settings_standalone_test.go` 用真实指针点击全部立即生效开关、逐项提交 11 个显式编辑项并验证编辑期间外部写入不丢、11 组非法输入原位拒绝且不写盘、其它修改按钮禁用；原评审测试更新为立即生效与显式保存各自的写盘失败/回滚/重试。刷新 `docs/ui-settings-window/` 的贴左主界面、只读摘要、单项输入与环境列表编辑截图，移除过时的「未保存关闭确认」图；文档同步新交互与左缘根因。

### 优化：皮肤与独立设置窗口评审整改

- 评审基线为 `f26cdbc`，两名独立评审分别检查皮肤数据/令牌链路与双窗口生命周期；以下均为确认问题后的最小修复，不改产品范围与内嵌兼容路径。
- 皮肤前景闭环：`kit.BackButton` 箭头、`kit.Select` 选中勾、`kit.TextInfo`、侧栏搜索命中文字改用 `PrimaryText*`/`InfoText`，不再把原始亮色 accent 直接当小字。`Info*` 与注释也改用可读强调色；`Volcano/Geekblue/Purple` 从外层 Lobe 默认色改映射到皮肤的 `warn/good/signal`，`TextQuaternary` 作为代码注释提升到 ≥4.5:1；`GoldActive` 使用校准后的 warn。
- 可读表面补齐：`skinReadableSurfaces` 纳入 `PrimaryBgHover`、选中行叠搜索命中/头像淡底等 7.5%/14%/15% accent 透明叠层，并先校准再复校语义色的自身 Bg/Hover tint；`ink2` 真正用于次级文字，`faint` 保留 alpha 合成后用于禁用文字。新增运行时 `auditSkinTokens/auditSkinTheme`：内置包每种模式与外部包注册前均检查全部文字/语法角色、Primary raw/hover/pressed 填充前景、状态 tint、控件静息/悬停边界；静态合法但 card/sheet 与 ink 同色的外部包会被拒绝并返回 finding。
- 皮肤身份与注册安全：主题元数据由四个颜色字段的浅签名改为完整 `Tokens` 值，自定义同色包、单色包双分支与同 ID 重载不再串皮肤/控件边界/插件表；重载原子失效旧主题与旧元数据。`RegisterInstalled` 无条件保留 `onevra` 和内置 ID、拒绝同批重复、对无效/保留/审计失败返回 finding；`Builtins/Lookup/RegisterInstalled` 深拷贝 Names/Notes/Tags/调色板，测试不再污染全局内置包。
- 皮肤文件读取加固：`ParsedColor` 只接受严格十进制 0..1 alpha，拒绝 NaN/Inf/十六进制浮点；文字、表面与语义色必须实色，仅 hair/hair2/hover 可半透明；接受 UTF-8 BOM、拒绝非法 UTF-8。`LoadDir` 先拒绝符号链接/非 regular 文件，再对已打开句柄 Stat 并用 `io.LimitReader` 限制读取上限，消除 `/dev/zero`/FIFO/Stat 后增长的无界读。新增 `internal/skins/skins_test.go` 覆盖这些边界。
- 独立窗口退出与生命周期：`OnBeforeQuit → quitStarted`、`OnQuitCanceled → quitCanceled`，显式退出时 `shouldInterceptSettingsClose` 放行脏设置窗，不会在主窗销毁后又被设置窗否决 Quit 留下孤儿窗，也修复取消后 `quitting` 永不复位。独立窗挂接与主窗相同的插件宿主并 Publish/SyncTheme，恢复 `settings.tab`「插件设置」分类；获得自己的 `sw.Update` 异步调度，文件/目录选择不再阻塞 UI 线程，迟到结果丢弃；「立即自检」完成后主动 Invalidate 设置窗。`重新运行设置向导` 经主窗 `RerunOnboarding` 实际进入引导并清理关闭设置窗，无宿主桥接时不落入空壳。
- 双窗口偏好与外观：新增 `settings_merge.go` 基线深拷贝与 `mergeSettingsPrefs` 三方合并，只把用户真正改过的常规字段补丁到当前共享偏好，保留主窗期间写入的 Theme、Providers、DisabledPlugins、BotTemplates、Onboarded；主窗切主题通知设置窗重绘，未编辑的 Theme 同步新值，显式草稿优先。固定单色皮肤下主窗隐藏「明暗切换」且 `toggleTheme` 拒绝写隐藏值，设置页深浅色改只读说明；Onevra 预览卡用草稿 Accent 与草稿/系统真实明暗取色，单色包同时标「暗/浅」。主窗主题写盘失败也回滚并提示。
- 新回归：`settings_window_review_test.go` 覆盖三方合并/显式冲突、固定皮肤只读与隐藏入口、向导路由/无桥接保护、异步选择不阻塞、自检完成主动重绘、写盘失败回滚与同草稿重试成功、预览取色；`settings_window_plugin_internal_test.go` 真实 `settings.tab` 插件在独立窗渲染；`cmd/ada_chat/settings_window_test.go` 覆盖脏窗普通关闭拦截/退出放行/取消防护；`plugins/host_test.go` 覆盖皮肤切换主题去重键。`docs/ui-skins.md` 与 `docs/ui-settings-window.md` 同步实现边界、验证与截图。

### 变更：常规设置拆分为独立原生窗口

- 主窗口的标题栏齿轮、`Ctrl/⌘+,` 与用户菜单「常规设置」统一经 `UI.requestOpenSettings` 分流：桌面宿主注入 `SetOpenSettingsWindow` 后打开独立 **「A哒 · 设置」** 窗口，主窗口保持原会话/输入/皮肤/能力栏不变；重复请求会恢复、显示并聚焦已有设置窗口。无回调的内嵌整页路径保留兼容。
- 新增 `ui.NewSettingsWindow(a)` / `settingsWindowRoot`：独立视图只画自绘标题栏、居中限宽的 Onevra Settings、放弃确认与 Toasts，不画侧栏、对话、插件，也不响应主窗口全局快捷键。`SettingsWindowOptions` 定义独立标题/1060×860 默认/640×560 最小/自绘标题栏与 Windows 圆角/状态键 `ada-chat-settings`，不覆盖主窗口位置尺寸记忆。
- 宿主 `trayApp` 管理 `settingsWin/settingsView`：`mygo.NewWindow` 创建原生窗口；`OnClose` 调用 `InterceptSettingsWindowClose`，有未保存改动时 `PreventDefault` 并弹「放弃未保存的更改？」（继续编辑保留草稿；放弃恢复旧值并关窗）；干净 X/Esc 直接关闭不写盘；`OnClosed` 清理引用。设置窗口隐藏/最小化后再次打开会 Restore/Show/Focus。
- 共享 App 状态但各自拥有 UI 表单：保存成功才写盘并通知主窗口；写盘失败时恢复内存旧偏好、保持设置窗口打开并显示失败原因，不再提前关闭/假装成功。独立窗口保存成功通过 `SetSettingsApplied → NotifySettingsSaved → main.Invalidate()` 让主窗口下一帧应用新暗色/主色/皮肤并显示一次「设置已保存」；设置窗口自己的 Toasts 仍服务于错误/确认反馈。
- 独立窗口文案与外观收尾：标题栏主操作在专属窗口改为「关闭设置」/有改动时「保存并关闭」，不再使用容易误以为回到内嵌页的「返回对话」；内嵌兼容路径文案不变。外观皮肤网格底部新增「恢复默认外观」，一键把 Theme/Accent/Skin 草稿还原为跟随系统 + 赤陶 + Onevra，不改 Enter 发送等非外观偏好，保存并关闭后才落盘。
- 修复居中限宽后窗口左缘露出空白竖条：在原 1000 DIP 面板左侧留白处延续 Onevra Settings 原生的 3.5% 墨色导航叠层（`Mix(BgContainer, Text, 0.035)`），与面板内导航无缝拼成同一块从窗口左缘开始的暖色侧栏；右侧留白保持与右栏 Surface 同色。1060×860 独立窗口、1192 宽内嵌页的像素测试共同锁定边界色，皮肤/暗色主题下同样用当前 token 计算。
- 新测试 `settings_window_test.go` 覆盖：独立根不含主工作区、窗口参数与状态键独立、独立窗口选择皮肤并写盘/回调/主窗口提示与像素换肤、原生关闭未保存拦截/继续编辑/确认放弃、主窗口齿轮及用户菜单只请求独立窗口。原有设置与全量 UI 回归保持通过；人工核对 1060×860 独立窗口与关闭确认截图，保存在 `docs/ui-settings-window/`。
- 追加 `settings_window_gallery_test.go` 渲染独立窗口全部 8 个分类（个人资料/Agent/机器人/环境/外观与输入/技能自检/leader 监听/其他）并核对关键内容；测试覆盖恢复默认外观只清三项外观且保留 Enter 发送、独立窗口标题栏不再出现旧文案。

### 新增：Bowel 兼容的声明式皮肤包与「界面皮肤」选择器

- 分析并适配 Bowel 的皮肤体系：新增 `ada_chat/internal/skins`，以 `go:embed` 引入其 MIT 许可的 23 个内置 `skin.json`（原许可保存在 `BOWEL-LICENSE.txt`）。解析/校验 A哒采用的纯数据子集（format/id、多语言名、accent、字体预设、圆角倍率、light/dark 完整调色板与 Bowel 对比度门槛）；不执行包内容、不读网络/字体/脚本，未知的 surfaces/adorn/symbols 等装饰字段被安全忽略。支持 `<config>/skins/<id>/skin.json` 用户安装包，损坏/ID 不符只记 finding，不覆盖内置或原生默认。详见 `docs/ui-skins.md`。
- `design` 新增皮肤目录与动态主题：`Prefs.Skin`（默认 `onevra`）持久化；`ThemeForSkin/ConfigForSkin/NormalizeSkin/SkinFixedMode/SkinOf/SkinCatalog/SkinPreviewHex` 等。默认 Onevra 完整保留原有明暗 × 7 主色；其它皮肤使用包自带 palette、accent、字体与圆角，单色包（phosphor/obsidian/neon/machine 等）固定 appearance，双色包跟随 Theme/系统。插件主题缓存键加入皮肤，切换时重新下发令牌。
- 无障碍校准：Bowel palette 映射到 A哒/Onevra 全套结构/文字/边框/语义 token；Bowel `mute` 仅保证 3:1，而 A哒小字维持 ≥4.5:1，因此 secondary/tertiary/placeholder 向墨色按需校准。新增 `PrimaryText/PrimaryTextHover/PrimaryTextActive` 区分原始强调填充与文字/图标用色：亮色皮肤（如蓝图黄）实心填充仍用原 accent，文本、图标、焦点边与原生组件使用校准后的可读 accent；控件边界用该 palette 派生的 ≥3:1 静息/悬停色。主界面头像、选中勾、提示「新」、模板边、Markdown 复选框/提醒等宿主文字图标迁到 `PrimaryText`；默认皮肤下两者相等，旧测试与截图不变。
- 设置 → 外观与输入新增「界面皮肤」：在主题、主色调之后展示 24 张单选预览卡（默认 Onevra + 23 包），每张用真实 paper/card/ink/accent 绘制迷你色纸，单色包标「暗」，RadioBase 暴露可读选中态，Tooltip/下方说明显示中文简介、固定明暗/强调色归属；选择只写 form 草稿，保存并返回后落盘生效，固定暗色包即使 Theme 为浅色也整窗切暗。非默认皮肤时主色调显示归属说明，单色皮肤时深浅色显示不生效提示。桌面入口启动时尝试登记用户 `skins` 目录并记录坏包日志。
- 新增测试：`internal/design/skins_test.go` 对 23 包的可用明暗模式逐一断言 palette/字号圆角/原生主题/插件扁平令牌及全部关键文字与边界对比度，并验证外部合法/损坏包；`settings_skins_test.go` 守目录、单选、草稿、落盘、固定暗色与重新选中；`skins_visual_test.go` 实渲染荧光屏/樱/蓝图/黑曜/纸墨暗色工作区并核对实际像素。人工核对皮肤目录与 5 张工作区截图，保存在 `docs/ui-skins/images/`。

### 优化：第四轮 UI 评审整改（宽屏能力栏真实停靠列、整页自动让位与页头命中区）

- 右侧能力栏改为响应式双形态：窗口宽度 ≥ 1440 DIP 且处于普通对话工作区时，采用 **440 DIP 的真实布局第三列**（停靠 `capsDock`），与 240 侧栏、可伸缩对话卡一起由主 Row 分配宽度；对话卡自动让位，不再有遮罩、悬浮阴影或底层半句正文，左缘仅保留 1px 分隔线，页头高度 54 DIP 与对话标题栏对齐（能力标题、工具/技能/插件页签、搜索、计数与明细全部共用原内容）。窗口 < 1440 DIP 时继续使用现有带暖色遮罩的覆盖侧页；1180 宽的默认窗口保持原样。1440 宽时对话仍余约 760 DIP，1600×900 截图实测停靠列左缘约 x=1160、搜索框约 408px、对话发送区在其左侧且互不重叠。
- 能力栏属于当前对话工作区：当主区被常规设置、供应商、记忆、团队汇总、插件列表或插件 `page.main` 整页接管时，能力栏暂时不绘制（`capsOpen` 状态保留），不再在设置页上突然叠出带遮罩的覆盖侧页；返回普通对话后宽屏自动恢复为停靠列，普通宽度恢复为覆盖侧页，原停靠位置一致。
- 能力栏页头的「重新扫描技能 / 技能自检 / 新建技能」从宿主自绘 24px `sidebarIconButton` 换成 Onevra `kit.ActionIcon` 32×32 透明命中区，与关闭键、搜索框和其它图标动作的桌面命中标准一致；侧栏的「全部收起」与对话区的能力开关维持原布局。
- 测试：`caps_test.go` 抽取 `capsAppAt(t,width,height)` 支持响应式尺寸；新增 `TestCapsDockAlongsideChatOnWideWindow` 验证 1600 宽真实停靠列位置/宽度、发送区不被覆盖、正文与能力清单同时可见、进入设置自动退出能力栏、返回对话后原位恢复、收起后输入仍可用，以及 1180 宽仍为覆盖侧页。生成并人工核对 1600×900 宽屏三栏工作区无头截图。

### 优化：第三轮 UI 评审整改（宽屏设置限宽、清空日志确认与遮罩语义）

- 宽屏常规设置居中限宽：原生 Onevra Settings 面板最大宽度 1000 DIP，窄窗（≤1000，含全部既有 560/980 断点）继续铺满整页；1192 宽窗口下面板水平居中（起于 x≈96），右侧内容列由约 933 收到约 783，暖白容器底仍铺满两侧留白。个人资料「显示名称」用显式 360px 行容器承载，不再被 form 的竖排拉伸成整行输入；已生成 1192 宽截图确认标题、导航、输入的长度与位置更均衡。
- 清空运行日志先确认：点击工具行垃圾桶只打开「清空这个日志？」危险确认（OK 文案「清空」走实心 Error 色，取消/点遮罩不改文件），明确确认后才调用 `ClearLog`，随后重置读取节拍、显示「日志已清空」并清掉旧行；失败保留页面并提示原因。原有红色 hover 预警保留，形成「静息中性 → 悬停危险 → 确认执行」的完整链路。
- 遮罩/弹窗期间全局快捷键不再穿透：`overlayOpen` 纳入能力抽屉、插件托盘、清空日志确认与设置放弃确认。带遮罩的侧页打开时 `Ctrl/⌘+K` 不再把焦点送到被遮住的底层搜索框，关闭遮罩后恢复正常。
- 测试：`internal/ui` 新增 `TestSettingsLargeWindowCentersBoundedPanel`（1192×870 居中位置、360px 输入实际几何）、`TestLogClearRequiresDangerConfirmation`（打开确认不改文件、取消保留、确认后清空且旧行消失）、`TestShortcutsDoNotFireBehindCapsSheet`；`internal/ui/kit` 新增 `TestDestructiveConfirmLabels` 名单守卫。生成并人工核对 1192 宽设置页与日志清空确认无头截图。

### 优化：第二轮 UI 评审整改（日志检索、记忆渐进披露、插件口径与危险确认）

- 运行日志可读了也可查了：在文件列表右侧新增常显「搜索日志」与「全部 / 仅问题」分段筛选，多关键词不区分大小写且全部命中；普通装配行为说明色，错误行暖红淡底红字、警告行暖黄淡底深琥珀字（仍保留原始等宽文本，不改写磁盘日志）；`Error/Fatal/Panic/异常/失败/超时` 等识别为错误，`Warn/警告/重试/降级` 等为警告，错误后的 `at`/缩进堆栈延续行继承级别，切到「仅问题」仍能看到完整调用栈。工具行旁实时显示「当前显示行 / 总行数 · 错误数 · 警告数」；关键词与级别叠加无命中时给出「没有匹配的日志行…」说明而非空白。重新打开日志面板恢复全部，切换文件保留当前筛选。
- 长记忆渐进披露：独立记忆页对超过 180 字或 5 行以上的记录默认只显示四行摘要，并在卡片左下提供「展开全文 / 收起全文」，展开状态按记录 ID 记住、再次收起；团队共享记忆同样对超过 160 字或 4 行的内容折叠四行，状态按 `项目组:记录` 记忆。原文、检索与删除语义完全不变，只是避免少量超长记录把整页变成文字墙。
- 插件显示口径、命名与排序统一：托盘标题改为「桌面插件 · 已装载 N」，只数随窗口装载的桌面入口；完整列表页头改为「共 N 项 · 桌面侧 X · 机器人侧 Y（机器人名）」，把合并并集与两侧计数写明。托盘与列表统一按稳定插件 ID 排序，同一对象在两处顺序一致；`mcp-client` 显示为「MCP 服务」、`session-stats` 显示为「会话用量」，原始 slug 仍作为列表次行 ID、托盘悬停详情与技术详情可核对，第三方插件继续使用自带名称。插件列表名称提升到 14px，槽位/能力等内部契约默认收入逐行「技术详情 / 收起详情」，从托盘定位到的行仍自动展开以方便对照；列表滚动条与卡片密度恢复可扫读。
- 危险确认按钮语义统一：`kit.Modal` 对「删除 / 确认移除 / 移出 / 放弃更改」等确认文案自动使用实心危险色主按钮（浅色白字对比约 5.42:1、暗色深字约 6.89:1，并随 hover/pressed 取 ErrorHover/ErrorActive），普通「保存/创建/重命名」仍保持品牌主色。至此供应商、模型、记忆、会话、项目组等删除确认与入口危险色一致。
- 测试：新增 `TestLogPanelNarrowsByKeywordAndSeverity`、内部 `TestClassifyLogLinesKeepsStackTraceWithIssue`、`TestMemoryPageCollapsesAndExpandsLongRecord`、`TestPluginListShowsFriendlyNamesAndCollapsesTechDetails`，并更新托盘可访问名与能力计数断言（工具/运行插件使用带单位的「1 / 3 个工具」等）。生成并人工核对日志全量/关键词过滤、长记忆折叠/展开、插件托盘、插件列表默认/展开技术详情、供应商危险确认等无头截图。

### 优化：首轮 UI 评审整改（保存语义、可访问性、抽屉与专家页面）

- 常规设置的退出语义改为按实际改动区分：`form.Form.IsDirty()` 加上环境路径、空闲超时、技能自检、leader 监听等独立草稿快照共同判断。干净状态仍是中性「返回对话」，只离开、不写盘、不弹「设置已保存」；有改动时标题栏变为「保存并返回」并出现危险色的「放弃更改」。点放弃或在此状态按 Esc 会先弹「放弃未保存的更改？」确认，可「继续编辑」保留草稿，或明确放弃并恢复上次保存值；保存成功才显示 Toast。Toast 移到窗口顶部居中，避免遮住输入区底部的发送按钮、缓存/上下文状态栏或页签行。
- 可访问性基线与命中区：新增 `design.ControlBorder/ControlBorderHover`，输入框、文本域和描边按钮使用独立的 ≥3:1 交互边界（不加重卡片/分隔线的装饰边）；`kit.Input/TextArea` 使用不透明容器底，让占位符在浅色下达到 4.5:1。压深浅色 `TextDescription/TextTertiary` 并在暗色抬亮，使说明文字落在任意主色淡底选中行上仍 ≥4.5:1。`kit.ActionIcon` 的紧凑形态保留视觉字形、把透明命中区统一扩到 32×32（64px 待发送缩略图上的移除键除外，避免盖住预览主体），并新增 `kit.DangerButton`；危险图标静息中性、悬停/聚焦亮错误色。空输入的禁用发送键改为暖灰轨道 + 可读的深一档箭头；清空日志/删除环境项/删除记忆/删除模型接入危险悬停态，当前模型星标带选中名称、淡底与 `Active` 状态。
- 搜索反馈：侧栏正文命中时显示两行结果（标题 + 关键词周围上下文摘要），用主色/强调色、加粗与淡底标出关键词；零命中显示图标、原因说明和「清除搜索」按钮。能力抽屉新增常显搜索框，按名称、说明、标识符即时过滤当前工具/技能/插件，显示「命中 / 总数」并在无匹配时给出可恢复空态；列表名称/说明提升到 13px 行高更舒适。
- 抽屉层叠：右侧能力栏和左侧插件托盘都增加随开合淡入淡出的暖色遮罩，点击遮罩可收起；插件托盘宽度从 296 收到 260，三列图标仍完整容纳，不再大面积盖住主工作区。托盘首项等较长名称允许两行显示，「leader 监听浮窗」不再截成「leader 监…」。
- 弹窗与页面：添加机器人弹窗按页签内容给高度（基本页 620 DIP 让图标行进入常见 820/870 高窗口首屏；提示词/环境变量收紧为 360/300），并精简模型、思考等级、权限与项目组的说明文案。常规设置个人资料名称输入限宽 360，主色调色板上移到 24×24、间距更清楚，当前十六进制色值紧邻色板显示（不再被推到约 700px 之外）。供应商页头新增「返回对话」主色胶囊，与记忆/团队/插件页面一致；「删除供应商」使用危险描边按钮。用户菜单「常规设置」旁提示由「名称」改为「偏好与外观」。
- 专家页面：团队共享记忆正文从 12px 密排改为 13px/1.6 并加大卡片留白，记忆页正文改为 14px/1.6；任务、需求、问题卡片标题升到 14px、结果/原因/详情摘要升到 13px/更舒适行高。空态与说明文案去掉 `team_item_add`、`team_assign`、`itemId`、`team_memory_add`、`memory_write` 等实现工具名，改成描述项目经理与成员实际协作的人话。插件列表文件行标题/日志等宽正文升到 13px，日志工具命中区 32×32。
- 测试与记录：`internal/design` 新增跨全部主色/明暗的交互边界、淡底说明文字与禁用发送键对比度断言；`internal/ui/kit` 新增紧凑图标 32×32 命中区用例；`internal/ui` 更新保存/放弃相关步骤并新增 `TestSettingsCleanExitDoesNotPromptSaved`、`TestSettingsDirtyDiscardRestoresSaved`、改写 Esc 用例为 `TestSettingsEscapeAsksBeforeDiscard`，新增侧栏搜索片段/空态与能力抽屉过滤的 `ui_review_optimizations_test.go`。生成并人工核对浅/暗工作区、设置外观/环境、供应商信息/模型、添加机器人三个页签、插件托盘、能力过滤、搜索有/无结果、记忆与团队需求页的无头截图。评估基线与后续路线见当期评审报告（已删除，历史见 git）。

### 优化：侧栏品牌头部与下移的「全部收起」

- 移除「机器人」标题：`sidebarHeader` 不再绘制顶部工作行文字，也不再放收起按钮。品牌行改为嵌入 Logo +「A哒」：28×28 DIP 圆角图标复用窗口图标的 256px PNG（`icon.go` 新增 `AppLogo()`，以 `sync.Once` 解码并跨帧复用同一 `Bitmap`，不依赖运行目录的 assets），右侧是 15 DIP / 700 字重的高对比「A哒」项目名。标题栏现有的「A哒 · 本地」保持不变，浅色赤陶、暗色与紫罗兰暗色下均已核对。
- 「全部收起」下移：新增 `hasUngroupedSection()` 判断是否同时存在项目组与组外机器人。只有「项目组」一个分组标题时，24 DIP 的 `ListCollapse` 图标位于「项目组」标题行最右侧；当「未分组」标题出现时，图标移到「未分组」标题行最右侧，保证整个列表区始终只有一个全局入口。`sectionLabel(c, tk, label, collapse)` 统一绘制分组标题、弹性空白与可选图标按钮，保留原 tooltip/无障碍名称「全部收起」、`PrimaryFillQuaternary` hover 和折叠全部项目组、机器人会话与归档分组的行为；搜索时列表是扁平结果、两个分组标题都不绘制，因此也不显示无意义的全局收起。
- 测试与文档：`TestSidebarCreateGroupUsesFloatingToolbar` 新增断言顶部不再有文本「机器人」、存在 28 DIP 的「A哒 Logo」与侧栏品牌名「A哒」、品牌行在工具条上方，并且「全部收起」已位于搜索框下方、与「项目组」标题同一行且在其右侧。`TestSidebarAllCollapsedOnOpenAndButton` 验证同时有项目组与组外机器人时全局收起只有一个、位于「未分组」标题右侧并垂直居中，点击后的折叠行为不变。`TestBotContextMenuRemove` 改为断言撤销后侧栏重新出现机器人按钮行；`TestAppIcon` 同时验证 `AppLogo()` 解码成功、尺寸 256 且跨帧复用。刷新品牌头部、下移收起、输入区与排队对照截图，更新 Onevra UI 文档。

### 重构：侧栏新建工具条采用横向占满的 Onevra `FloatingButtonGroup`

- 方案选定：参考官方 [FloatingButtonGroup](https://oneo-me.github.io/onevra/zh/docs/components/floating-button-group) 的 `Muted + Horizontal` 原生排布，侧栏采用「`+ 添加机器人` 主操作 + 仅图标的 `ArrowLeftRight` 切换项」；三段中的竖向两种排布均不采用。工具条位于标题行下方、搜索框上方，独占一行并横向铺满侧栏内容区（与搜索框同为 220 DIP，不再缩成左侧一小块）；以组件原生 `FillWidth()` + `Justify(SpaceBetween)` 将两个按钮分居托盘两端，保留原生材质、圆角、内边距与动画。
- 组件接入：`sidebarHeader` 仅保留「机器人」标题与「全部收起」；`sidebarCreateGroup` 的容器左右各 10 DIP、底部 8 DIP，直接调用 `components.FloatingButtonGroup(c, "新建操作", components.FloatingButtonGroupMuted, mui.Horizontal, items)`，随后对返回的控件执行 `FillWidth().Justify(mui.SpaceBetween)`。原生主操作按钮带 Lucide `Plus` 图标与可见文字，宽约 112 DIP，贴托盘左端；右侧切换项 `IconOnly: true`，显示原生 Lucide `ArrowLeftRight` 图标，按钮约 32 DIP 见方，与主操作同高同行并贴托盘右端，中间保留弹性空白。`Muted` 托盘的透明文字色叠层、细边、圆角由组件按明暗主题绘制，宿主不覆写颜色。
- 切换与动作语义：重新引入 `createTeamMode`（默认 false）。主操作项 `{ID:"create", Label: label, Icon: lucide.Plus, ReserveLabels: []string{"添加机器人","新建项目组"}}` 的 ID 跨状态稳定，默认 label 为「添加机器人」，点击直接打开机器人表单；图标切换项 `{ID:"switch", Label: switchLabel, Icon: lucide.ArrowLeftRight, IconOnly: true, Toggle: true, On: u.createTeamMode}` 默认提示「切换为新建项目组」，点击只切换目标，不打开弹窗。切换后主操作原地变为带加号的「新建项目组」，`ReserveLabels` 保证位置和宽度不跳动，点击直接打开项目组表单；切换项变成「切换为添加机器人」，并以原生 Toggle 的 `On` 淡底标示项目组目标处于选中状态。两项共享组件原生的弹性高亮、悬停/焦点移动、按压缩小与加深；整个托盘是一个 Tab 停靠点，方向键在两项间循环、Home/End 到两端、Enter/Space 激活；图标项悬停提示由组件原生 Tooltip 给出。
- 测试与文档：重写 `TestSidebarCreateGroupUsesFloatingToolbar`，断言角色 toolbar「新建操作」；主操作为普通按钮「添加机器人」，切换项是角色 toggle button「切换为新建项目组」，旧的「切到…」文案与普通按钮角色均已消失；主操作宽 ≥100 DIP，切换项为不宽于主操作的方形图标按钮，两者同高同行不重叠；工具条与搜索框同 X 同宽（220 DIP），主操作中心在托盘左半、切换项中心在右半，两者之间保留大于 8 DIP 的弹性空白。点切换项后角色 dialog 不出现、主操作变为「新建项目组」且边界与切换前完全相同，切换项更名为「切换为添加机器人」并带 On 状态，随后点击主操作打开项目组表单；`TestSidebarCreateSwitchKeepsBotMode` 验证默认直接点「添加机器人」打开含角色模板的机器人表单。刷新浅色赤陶、暗色、紫罗兰暗色、输入区与排队截图，并更新 Onevra UI 文档记录选定方案。

### 修复：生成中无法把已输入内容发送到排队队列

- 问题：生成中的输入框已经显示草稿，但右下角唯一的紫色按钮仍是「停止生成」；用户点击显然是停止当前回合，而不是把「测试」加入队列。排队按钮实际缺失，只有 `Cmd/Ctrl+Enter`（或开启 Enter 发送时的 Enter）快捷键可用，而且快捷键直接读取 `App.Draft` 绑定值，没有使用 `OnTextKey` 此刻的 `k.Text()`，在绑定值尚未随帧同步时可能提交到旧草稿。
- 按钮：`sendButton` 在生成中且草稿为空时保持原来的主色「停止生成」；一旦输入了文字或图片，改为并排显示两枚 34 DIP 圆钮——左侧是中性描边、悬停着主色的「停止生成」，右侧是主色实心的「加入排队」按钮（Lucide `ListPlus` 图标，无障碍名称「加入排队」）。点击「加入排队」调用统一的 `submitDraft → App.Send → Enqueue`，立即清空输入框与绑定草稿、把消息写入当前会话 `Queue`，输入框上方马上出现「待发送 N 条」面板；入队后面板出现、草稿清空，按钮恢复为单独的停止键。生成中带图片仍不可排队，会保留草稿并提示本轮结束后再发图片。
- 快捷键统一：`OnTextKey` 的 Enter / Cmd/Ctrl+Enter 与按钮共用 `submitDraft`，以编辑器 `k.Text()` 为准写入 `App.Draft` 再 Send；成功后用 `k.SetText("")` 立刻清空编辑器，避免编辑器内容领先于绑定值的帧内竞态。生成中且有草稿时底部提示精简为「Enter 加入排队 · Shift+Enter 换行」或「Cmd/Ctrl+Enter 加入排队 · Enter 换行」，让两枚按钮在窄输入卡内仍能保持间距；无草稿时继续提示「生成中 · … 排队」。
- 测试与文档：新增 `TestComposerQueuesTypedMessageWithShortcut`（真实输入框聚焦→输入「测试」→不插帧立即 Cmd/Ctrl+Enter，断言 Queue、绑定草稿、编辑器文本与「待发送 1 条」面板）；新增 `TestComposerQueuesWithButtonWhileBusy`（输入后同时存在「加入排队」与「停止生成」，点击加入排队立即入队并清空，随后隐藏排队键、保留停止键）；原有 `TestComposerShowsQueue` / `TestQueueDoesNotSqueezeComposer` 与 App 层队列自动发送测试继续通过；补充生成中已输入状态截图与 Onevra UI 文档说明。

### 变更：添加 / 修改供应商改为即时生效弹窗

- 添加入口：供应商页左栏的 `+` 不再立刻往列表塞入一个名为「供应商 N」的占位项，也不再需要页头二次保存，而是打开 600 DIP 宽的 Onevra Dialog「添加供应商」。名称默认为空，类型默认「OpenAI 兼容」，Endpoint 与 API Key 按类型显示；API Key 继续默认掩码并可临时显示。弹窗底部动作改为「取消编辑 / 确认添加」，确认后立即写入配置并生效。
- 修改入口：供应商详情页改为只读配置摘要，不再内嵌名称、类型、Endpoint、API Key 的输入框；页头右侧提供「修改供应商」，点击打开同一弹窗并带出当前名称、类型、Endpoint、API Key（隐藏显示）。弹窗底部动作为「取消编辑 / 确认修改」，确认后立即写入配置并生效。类型为 Replay 时仍隐藏 Endpoint/API Key，OpenAI 兼容及跟随 preset 时显示。
- 即时生效与校验：弹窗编辑期间只改独立的 `providerDraft`，取消编辑、右上角 X 或 Esc 不会改动列表或配置；点击确认时先校验名称必填、类型合法、OpenAI 兼容的非空 Endpoint 为 http(s)，失败保持弹窗打开并显示原因，且不修改 Prefs。校验通过后由 `updateProviders` → `persistProviders` 在同一帧更新候选列表、`App.Prefs.Providers/ActiveProvider/ThinkingTags`、旧的单供应商兼容字段，调用 `SavePrefs` 落盘并显示成功 Toast；新增成功后会选中新供应商、设为当前供应商并清空搜索；修改保留原供应商 ID、模型列表与当前模型选择。任何整份配置校验失败都会完整回滚候选列表、当前供应商、标签和选中位置。
- 移除页头按钮与全量即时化：供应商页头只保留标题，不再绘制「取消 / 保存」；右栏副标题与空态文案改为说明修改/确认后立即写入配置。为保证没有保存按钮时没有悬空改动，页内其它操作也全部即时落盘：切换当前供应商、点击模型行或星标切换当前模型、删除模型、新增/编辑模型（模型弹窗说明改为「保存后立即写入供应商配置」，同时落盘新增或移除的思考级别标签）、删除供应商；删除当前模型且无剩余模型时当前模型清空，有剩余模型时回退到第一项。删除最后一个供应商会被拒绝并提示「至少保留一个供应商」。页内不再保留任何需要手动提交的供应商或模型草稿，弹窗里的「取消编辑」仅表示放弃本次弹窗输入。
- 只读详情：右栏按原有字段行展示名称、类型（带类型图标）、Endpoint（留空显示「使用官方端点」）、API Key 状态（「已设置（隐藏显示）」或「未设置（读取 ADA_LLM_API_KEY）」）、默认供应商与删除入口；长 Endpoint 可换行，不再被输入框截断。默认供应商切换、删除确认与模型列表/模型弹窗仍保留确认交互，但生效与落盘不再等待页头按钮。
- 间距与对齐修正：保留供应商分栏的整高分格线；左栏不再把外层 12 DIP 横向内边距叠在 `components.Sidebar` 内置的 12 DIP 之上，改为外层只负责上下 12 DIP，搜索行与底部计数各自使用 `PaddingX(12)`，列表沿用组件内置 12 DIP。选中项底色因此从原先的一侧缩进 24 DIP、宽 172 DIP 修正为左右各 12 DIP、宽 196 DIP，与搜索框左缘和含 `+` 的搜索行右缘完全对齐。右栏详情的列内边距由 `(上0, 右16, 下12, 左16)` 改为 `(上12, 右16, 下12, 左16)`，标题与「修改供应商」按钮下移 12 DIP，与左栏搜索行同高起始，不再贴着页头分隔线。
- 测试与文档：更新 `TestProviderManagerLayout` 验证页头无取消/保存、点 `+` 只弹窗、空名称报错不落盘、确认合法输入后立即写入两个供应商并切换当前供应商，模型弹窗说明即时生效；`TestProviderEditorModal` 验证详情页只读、修改弹窗带出现有值、Esc 只关弹窗、非法 Endpoint 保持弹窗且 Prefs 未变、确认后立即落盘名称/Endpoint 而 ID/API Key/两个模型与当前模型完整保留；新增 `TestProviderMutationsPersistImmediately` 覆盖切换当前供应商、逐行切换当前模型、删除当前模型并回退、新增模型立即入列表与 Prefs、删除当前供应商回退到剩余项、拒绝删除最后一个供应商；新增 `TestProviderPageSpacing` 断言左栏搜索框与供应商项 `X=253`、添加按钮与供应商项底色右缘同为 `449`，右栏标题与修改按钮的 `Y=104` 和搜索框一致；更新供应商页、模型页与弹窗截图及 Onevra UI 文档。

### 优化：整体 UI 评审与一致性打磨

- 评审结论：Onevra 暖白/暖炭表面、赤陶主色、侧栏选中态与设置页的原生组件已经形成统一基线；主要不一致集中在跨页面导航按钮（风格各异、右栏裸文字/普通描边混用）、无绑定机器人时的灰色线稿占位头像、插件右侧抽屉的字符关闭键，以及常显搜索框与 `Ctrl/⌘+K` 提示脱节。此轮只收敛这些高频可见细节，保留现有信息架构、业务行为与已经统一的主题令牌。
- 统一返回导航：新增共享适配控件 `kit.BackButton`（`ada_chat/internal/ui/kit/nav.go`），以 Onevra 暖色令牌组合主色淡底 `PrimaryBg`、细描边 `PrimaryBorder`、8 DIP 圆角、28 DIP 高胶囊、Lucide `ArrowLeft` 矢量箭头与 600 字重高对比 `tk.Text`；悬停加深底色与描边，按下时箭头转 `PrimaryActive`，并随主色调整体变化。设置标题栏、记忆页、项目组汇总、插件列表、插件占住主区时的整页返回、能力抽屉明细统一使用它；不同主色与暗色主题都自动适配。
- 清除字符图标：宿主所有充当按钮图标的 `←` 与 `×` 已移除。各返回按钮的可访问名称统一为「返回对话」或「返回能力列表」，不再把箭头符号读进名称；插件右侧抽屉关闭键由普通描边的字符 `×` 改为 Onevra `IconButtonCompact` + Lucide `X`，可访问名称与提示为「关闭插件抽屉」。
- 占位头像统一：抽取 `tintedBotAvatar`，真实机器人头像继续使用各自身份色与自选图标；未绑定机器人或只读查看时的 fallback 头像由孤立灰色线稿改为同几何的 30 DIP 主色 14% 淡底圆角图标块，呼应用户消息、侧栏选中态与空态的暖色语言。
- 搜索快捷键落实：侧栏「搜索对话」现在常显，原先只切换已无视觉意义的 `searchOpen`、实际既不展开也不聚焦。现改为一次性的 `focusSearch` 请求：`Ctrl/⌘+K` 在侧栏收起时先展开它，再把键盘焦点交给搜索框，可直接输入；搜索框聚焦时 Esc 清空关键词但保留输入框，不再需要猜测输入框是否处于“展开”状态。更新原先已过时的 `TestShortcutSearchOpensAndEscapeCloses` 为 `TestShortcutSearchFocusesAndEscapeClears` 并恢复完整 UI 测试通过。
- 测试与文档：更新设置、记忆、项目组汇总、插件列表/插件槽位、MCP、定时任务、能力抽屉相关导航用例的按钮名称与抽屉关闭方式；相关设置、页面、快捷键与完整 UI 回归通过；刷新记忆页、项目组汇总、插件列表、能力明细与聊天气泡/设置页对照截图，并在 `docs/ui-onevra/README.md` 记录统一控件与评审结论。

### 变更：常规设置页迁移到 Onevra `components.Settings`

- 参考官方 Settings 组件（分类—分组—条目、可搜索）：常规设置整页不再自行拼装左栏、搜索过滤、页头与字段行，改用 `components.Settings` + `SettingsState / SettingsCategory / SettingsGroup / SettingsItem / SettingsOptions`。左栏由组件绘制「设置」标题、搜索框、常用/高级分组与图标；右栏页头只显示当前分类标题，不传 `HeaderActions` / `Close`，因此没有取消、保存或右栏 X；应用全部配置并返回统一走标题栏的「返回对话」。
- 全部现有设置保留并拆成可搜索条目：个人资料显示名称；Agent 路径与 preset；数据目录、机器人根目录、无进展中断；环境自动检测与命令路径编辑器；外观与输入（深浅色、主色调、Enter 发送）；技能自检开关/周期/立即自检/状态；leader 监听阈值/冷却/配额/当前生效；可选插件设置；重新运行设置向导。名称、路径、主色调色板、环境编辑等宽控件使用 `Stacked`，开关和数值框保持行尾。
- 搜索改为组件原生的逐条目匹配：输入标题/说明/关键词（如「主题色」「超时」）时右栏跨分类显示搜索结果并保留完整左栏导航；无结果使用组件空态；Esc 在有关键词时先清词，无词时与「返回对话」一样应用全部配置并退出。设置页独占整版后，窗口宽度小于 620 DIP 时传 `Narrow: true`，左栏换为「设置分类」选择器并堆叠行。
- 保留宿主数据语义：仍由原 `form.Form` 管理 `Prefs` 草稿与校验，控件通过 `form.Field` 绑定但不重复绘制标题；保存失败会清除搜索并跳到出错字段所在分类，当前帧同步逻辑避免旧 `SettingsState` 覆盖该跳转。移除仅旧自绘设置页使用的 `settingsField` / `settingsActionRow` / 手工侧栏函数。
- 整页、标题栏与返回即应用：常规设置打开时隐藏对话侧栏，不再套 `pageFrame` 卡片，也不再有独立返回条，原生 Onevra Settings 从 36 DIP 标题栏下方直接铺满到窗口四边。设置期间标题栏（header）左侧在品牌前显示「返回对话」，并收起会空切状态的侧栏开关与重复的设置齿轮；窄屏同样保留标题栏返回，`Narrow` 直接按整窗宽度（小于 620 DIP）判断。草稿仍由 `form.Form` 暂存，点「返回对话」时才统一校验并应用全部配置（包括其它分类里改过的草稿），成功后写盘、立即重载相关循环并回到原会话、原侧栏开合状态与普通标题栏；校验失败则留在设置页并切到出错字段所在分类。Esc 在清空搜索后与「返回对话」共用同一应用入口；已不再有会丢弃草稿的取消/关闭按钮。
- 返回按钮优化：`kit.BackButton` 把原先透明的裸文字箭头改为跟随主色调的 28 DIP 圆角胶囊——`PrimaryBg` 淡底、`PrimaryBorder` 细描边、Lucide `ArrowLeft` 矢量图标使用主色、文案使用高对比 `tk.Text` 600 字重；悬停加深为 `PrimaryBgHover` / `PrimaryBorderHover`，按下时箭头转为 `PrimaryActive`。图标与文字以 6 DIP 间距垂直居中，无障碍名称精简为「返回对话」，浅色赤陶与暗色主题下均保持明确按钮感与文字对比度。
- 测试与文档：`TestSettingsSearch` 验证官方逐条目搜索、导航保留与 Esc 清词/应用退出；`TestSettingsLayout` 校验「返回对话」位于标题栏 header 内、「设置」标题上方且页面不再有独立返回条，并以像素断言按钮范围内实际绘制主色淡底按钮面（而非透明裸文字）；新增 `TestSettingsNarrowUsesCategorySelector`（560 宽仍可选分类和返回）；`TestGeneralSettingsIsPage` 校验打开后隐藏侧栏/重复标题栏入口、移除取消/保存/关闭设置按钮、点击返回前不提前应用、点击返回后跨分类草稿全部生效并恢复侧栏、原会话与标题栏开关；新增 `TestSettingsEscapeAppliesAll`。更新各内部设置用例改点标题栏「返回对话」应用；更新 `TestLeftPanesUsePageBackground` 与 `TestOnevraWorkspaceLightAndDark` 校验整页铺满以及 Onevra Settings 原生导航叠层（浅色约 `#f7f7f6`、深色约 `#31302c`）和右侧容器底；全部设置、引导、技能自检、leader 监听、保存/校验用例通过；刷新浅/暗设置、搜索、窄屏、技能自检、环境对照截图。

### 修复：全量宿主背景底色跟随主色调

- 问题：侧栏选中的机器人/团队/会话行、用户消息气泡与 Markdown 行内代码分别使用 `FillSecondary` / `FillTertiary`，在 Onevra 暖白画布上呈现为突兀的中性灰块，也没有随主色调变化；继续全量盘点后发现弹窗/设置/供应商导航、日志选中行、角色/项目组模板、图标选择器、插件入口、团队任务/记忆卡、能力参数卡、技能预览与自检报告、引导步骤条以及多处宿主 hover 也仍在使用同一组中性灰。
- 选中与强调面统一 `PrimaryBg`：主侧栏机器人/会话/团队行、用户气泡、Markdown 行内代码、顶部新建按钮、机器人弹窗/常规设置/供应商导航的选中项、日志选中行、角色与项目组模板选中卡、机器人图标选择器选中态、托管任务只读提示条、展开的插件/用户入口。浅色默认赤陶下为暖淡陶色 `#f7ece6`，深色为暖炭上的棕陶淡底 `#4a3b31`；选中项悬停用 `PrimaryBgHover`，未选项悬停用更轻的 `PrimaryFillQuaternary`，不再反向变灰。
- 轻强调面板与悬停统一 `PrimaryFillQuaternary`：工具/思考/上下文注入展开卡、Markdown 表头、能力参数卡、技能预览与技能自检报告、引导 Stepper 面板、团队任务卡与需求卡、机器人图标未选态，以及侧栏/列表/日志/供应商/插件托盘/标题栏/提示按钮等宿主自绘 hover。机器人图标选择器未选态、未选中模板/技能作用域、折叠箭头和菜单项的悬停都跟随主色调。
- 信息卡回归中性表面：团队共享记忆记录从深灰 `FillSecondary` 改为 `BgContainer` + `BorderSecondary` 描边暖白卡，与记忆页、插件卡一致；项目组图标章改为主色 14% 淡底 + 主色线形图标。
- 边界：Onevra 原生 TextBox、Select、Menu、Segmented 等组件仍由组件自身的暖中性主题绘制输入/弹层材质；宿主仅覆写导航选中态的 `Background`。`ada_chat/internal/ui` 生产代码已无 `FillSecondary` / `FillTertiary` / `FillQuaternary` / `SurfaceHover` / `SurfacePressed` 引用，宿主自绘背景只剩暖白容器、主色淡底、主色薄雾与语义状态色。
- 测试：`TestOnevraWorkspaceLightAndDark` 明/暗像素断言（选中行与主区气泡/行内代码必须命中 `PrimaryBg`）、`TestMarkdownInlineCodeUsesAccentSurface` 行内代码主题断言、新增 `TestHostBackgroundsStayOnAccentAxis` AST 守卫禁止宿主自绘区域回退中性填充；刷新工作区、机器人弹窗、设置、供应商、插件列表、团队汇总、引导等文档截图，日志、技能自检、能力抽屉、模板选择等页面逐页渲染核对。

### 修复：经 tool_exec 运行的 subagent 无法提前查看子会话

- 问题：模型常经 `tool_exec` 按名调用 `subagent`（工具被索引隐藏时的默认路径）。桥接层创建内层调用时没有沿用外层调用 ID，`ReportProgress` 将其视为无主进度丢弃，导致运行中的 `tool_exec subagent` 卡片只有参数和「运行中」，直到整轮结束才有 details 与「查看子会话」。
- 修复：`platform/bridge.hostToolsInvoke` 让内层调用复用外层 `tool_exec` 的调用 ID 以及会话/轮次/步骤坐标，`Origin` 仍为 `tool_exec`；子代理的运行期快照因此持续落回外层卡片，展开即可点「查看运行中的子会话」，抽屉仍按最新 details 自动刷新，最终结果继续透传完整回放。
- 新增桥接层单元用例 `TestHostToolsInvokeKeepsOuterCallID` 与真实 JS `tool_exec → subagent` 回归用例 `TestSubagentProgressThroughToolExec`。
- 同时修复随包运行时的开发快照升级判断：`adaReleasePath` 过去在第一个 `-` 截断版本，把 `0.3.0-dev.5` 与 `0.3.0-dev.6` 都当成 `0.3.0`，导致新包仍读取配置里的旧 dev 运行时。现在保留 `-dev.N` 并按 SemVer 优先级比较（同核心版本的正式版高于快照，快照之间比较 N），新增 `TestUpgradeBundledRuntimePathDevSnapshots`。
- 并发修复：`tool-helper` 与 `subagent-helper` 声明 `stateless: true` 与 `runtime.pool: 8`。此前两个插件各只有一个 JS worker，第一路 `tool_exec → subagent` 阻塞在子代理运行期间，第二路只能排队，既收不到 running 快照（卡片没有「查看运行中的子会话」），又会被外层固定 30s 超时判成工具超时。现在多路委派进入独立槽位并行运行，各自进度按调用归因落回自己的外层卡片；新增 `TestSubagentProgressThroughConcurrentToolExec`。
- 超时修复：`tool_exec` 的外层 `ToolDef.Timeout` 放到 `timeoutMs` 允许的 10 分钟上限；未传 `timeoutMs` 时不再附加短预算，由目标工具自身超时决定（子代理走档案 `timeoutSeconds` 而非被 30s 包装层掐断），显式 `timeoutMs` 才附加内层 context 截止；新增 `TestToolExecTimeoutBudget`。
- 超时错误不再被覆盖：嵌套工具已到截止时间时，内层 `tools.Registry` 仍会进入 `tools/post-execute`，而该上下文已无预算；JS 策略（`tool-result-cap`）立即失败，把真正的超时结果覆盖成 `ETIMEOUT: waterfall 监听器 "tools/post-execute" 超时(10s)`。现在 `ctx.Err()!=nil` 时跳过后置改写，保留真实 timeout/结构化结果；仍存活的外层调用照常截断。新增 `tools.TestTimeoutKeepsResultWhenPostExecuteHasNoBudget` 与真实四路并发 `TestSubagentTimeoutNotMaskedByPostExecute`。
- 工具后置处理超时：`tool-result-cap` 的单 worker 在并发收尾多路大结果时会排队超过默认 2s，导致无关工具（如 `run_shell`）报 `waterfall 监听器 "tools/post-execute" 超时(2s)`。桥接层现在也把池化插件的 waterfall 按轮询分派到各槽位（普通事件与服务方法仍在 slot 0），`tool-result-cap` 声明 `stateless: true`、`runtime.pool = 8` 并给后置监听器配置 `priority: 250, timeoutMs: 10000`；大结果并发截断不再排成一个 worker 的长队，仍在返回前按上限截断。新增 `TestToolResultCapConcurrentLargeResults`、`TestPoolParallelWaterfallCalls`，并同步更新并发作者文档。

### 变更：精简侧栏新建入口并优化输入框

- 输入卡移除 Lobe 时代的负外边距与零内边距：外层统一 12 DIP 内边距，正文 15/1.55，卡片暖灰描边更清晰，聚焦时描边切换赤陶强调色；底部工具行左右对称留白，发送/停止按钮改为 34 DIP 圆角圆形，移除「本机运行」标签。
- 左侧栏移除「导入机器人」「导入项目组」两个入口及其仅服务于 UI 导入的对话框/暂存代码和测试；导出菜单、底层包格式与 App 导入 API 保留。机器人输入框与项目组新建不再各占一个 `+`。
- 添加机器人与新建项目组合并为顶部一个可切换按钮：主段默认「添加机器人」，点击直接打开对应表单；右侧双箭头在「添加机器人 / 新建项目组」间切换，当前目标有明确文字、Tooltip 与独立可访问名称。
- 新增 `sidebar_create_test.go` 与稳定测试标记 `hasSendButton`；原先以「本机运行」为输入框锚点的布局/插件测试改用发送按钮的可访问名称。

### 变更：所有页签统一为 Onevra Tabs

- 桌面宿主新增 `ui.onevraPageTabs`：能力抽屉（工具/技能/插件）、供应商详情（供应商信息/模型列表）、团队汇总（概览/共享记忆/任务/需求/问题）从 Lobe `nav.Tabs` 迁移到 Onevra `components.TabsWithLeading` + `TabsUnderline`，图标经 Leading 插槽渲染；设置页「深浅色」继续使用 `components.Tabs` + `TabsSegmented`。
- `ada_t/backend/mygoui` 的 `.aui` 运行时 `<Tabs>` 改用 Onevra `components.Tabs(..., TabsUnderline)`，`<Segmented>` 改用 `TabsSegmented`；`a-model` 绑定、`fill-x`/布局属性与 `change` 事件保持兼容，并新增 Onevra 依赖。
- 上线前检查：桌面宿主与 `ada_t` 生产代码中已无 `nav.Tabs`、`ui.Tabs`、`ui.Segmented` 的直接调用；`ada_chat` 与 `ada_t` 全量测试通过，刷新供应商/团队页签截图。

### 变更：其余可见控件继续迁移到 Onevra

- 宿主 `internal/ui/kit` 新增 `forms.go` / `feedback.go` / `menus.go` / `text.go` 薄适配：
  - 所有 `field.Input` / `field.TextArea` / 侧栏 `field.SearchBar` → `components.TextBox`（含 Multiline、LeadingIcon、Borderless 覆盖）；
  - 所有 `field.Select` → `components.Select` + `SelectParts.Item/Popup`，保留字符串绑定、图标、占位符与禁用；
  - `overlay.Tooltip` → `components.Tooltip`，`overlay.ContextMenu` / `DropdownMenu` → `components.ContextMenu` / `MenuButton`；对话操作和消息操作（复制回复/重新生成/更多）改用 Onevra IconButton + MenuButton；
  - `feedback.Spin` → `components.Spinner`；`display.Text` → `components.Text`（仅 Shiny 流光沿用旧实现）；工具失败不再用 Lobe Alert，改为 Onevra Text 的暖色危险提示卡。
- `ada_t/backend/mygoui` 的 AUI 运行时继续迁移：Text/Icon、Button/PrimaryButton、TextInput、NumberInput/Stepper、Switch、Checkbox、Progress、Slider、Rating、Tabs/Segmented、Popover、Modal、AlertDialog 均由真实 Onevra 组件绘制；`backend/lobe` 的 Text/Button 映射同步切换。
- 保留项为 Onevra 没有对应视觉组件的表单校验/布局/动画/Markdown/Mermaid/代码高亮辅助；AUI 的 Split/Scroll/Table 暂保留 MyGo 基元（Table 需迁移到 Onevra `TableState + TableRow`）。详细盘点见 `docs/ui-onevra/README.md` §2。
- 适配嵌入场景：AUI Modal 每帧继续把开关交给 Onevra Dialog 以保留入场/退场动画；AUI Popover 在锚点点击时翻转 open，外部点击/Esc 由 Onevra 关闭；百分比 Modal 按窗口换算；相关测试适配 Onevra 入场动画与 1 DIP 描边。

### 修复：会话完成态 Markdown 偶发空指针崩溃

- `finalText` 在「注入上下文 + 回答完成」的真实会话里可能触发
  `lobe-mygo/pkg/markdown.Markdown` 的空指针（`o.Theme.FontSize`）。
- 新增 `ada_chat/internal/ui/markdown_render.go`：改用 MyGo 官方
  `ui/markdown.View` / `Stream`，每帧构造独立的非空主题 Options，保留 Lobe
  的字阶、代码块、流式显现与 Onevra 配色；聊天正文、思考过程、上下文详情和工具结果统一走该入口。
- 新增完成态 Markdown 回归用例（PartContext × 2 → BotDelta → BotTurnDone → 过程折叠/展开）。

### 变更：桌面客户端 UI 切换为 Onevra 设计语言

- 默认主题改为 Onevra 暖白 / 暖炭表面与赤陶强调色，旧 `ink` 偏好自动归一到赤陶；
  其他主色预设保留，success/warning/danger 与文字对比度继续按 AA 校准。
- 引入 `github.com/oneo-me/onevra/source v0.2026.19`，按钮、图标按钮、徽章、模态框、
  Toast、开关、搜索框、分段页签、设置/供应商/机器人弹窗导航与引导 Stepper 改用真实 Onevra 组件。
- 重做窗口标题栏按钮、侧栏选中态、空态、输入卡、提示词引导页、插件列表/抽屉、记忆与团队汇总卡片；
  TodoCard 完成/进行中颜色跟随 Onevra 语义令牌。详见 `docs/ui-onevra/README.md`。

### 修复：leader 监听每小时配额按任务独立计算

- 问题：原来的 `teamWatchSent` 按 leader 记一份共享额度；多个下属各自触发提醒时会很快
  把同一份额度用满，之后其它任务在剩余时间内都收不到提醒。
- 改为 `teamWatchSentByTask`，按 `TaskID` 记录最近一小时的投递；`scanTeamWatch` 只检查
  该任务自己的每小时额度，任务之间互不挤占。同一任务的冷却、滚动一小时窗口与
  `MaxPerHour` 默认值 6 保持不变。
- 设置项改名为「每任务每小时提醒上限(条)」，说明写明各任务独立计算；浮窗同步改为
  「每任务每小时最多 N 次 · 累计已提醒 N 次」，不再把累计 `WatchCount` 误写成小时配额用量。
- 重写 `TestTeamWatchTaskQuota`：第一个任务用完额度后，新加入的第二个停滞任务仍可提醒。
  更新设置/浮窗文案断言与 team-watch-panel 插件文案。

### 变更：引导页对齐常规设置的字段行与留白

- 欢迎卡片最大宽度从 580 调到 720，四周内边距收成统一 32px；四步标题改为 18px/600
  的步骤标题 + 常驻说明。第一步、第二步、第三步和确认页的所有字段都去掉 `botField`
  的问号说明，改用 `settingsFieldRowSized`：标题与说明在左、控件在右，行底 1px
  分隔线；确认页摘要也使用同款字段行（单行截断长路径）。
- 引导页不再画 `onboardLabel` 自建小标题，字段说明直接可见；数据目录、机器人根目录、
  Agent 路径/preset、供应商、Endpoint、模型、API Key 等都有各自说明。
- `TestOnboardingShownOnFirstRun` / `TestOnboardingStepsNavigate` / `TestOnboardingFinishSaves`
  增加常驻说明与「没有查看说明 tooltip」的断言，并同步四步截图。

### 变更：提示词页标题移到输入框上方

- 机器人弹窗「提示词」页的「系统提示词」不再套两栏字段行：标题与常驻说明放到整宽
  文本域正上方，文本域占满右栏；删掉原来的行底分割线，整页只保留文本域自身边框。
- `TestBotDialogTabs` 增加几何断言：标题在文本域上方，文本域宽度大于 500，防止又滑回
  左侧标题/右侧窄列的旧排布。

### 变更：去掉左右布局左栏灰底并统一边距

- 新增 `plainSidebar`：去掉 `ui.Sidebar` 默认的 `Surface` 灰底与 10px 外衬，透出所在
  页面/弹窗底色（设置页、供应商页用 `BgContainer`，机器人弹窗用 `BgElevated`）。
  常规设置、供应商管理、机器人新建/编辑弹窗的所有左栏不再铺灰色背景。
- 同时收紧左栏内衬：导航项外沿与搜索框左对齐（设置页两者同宽），分组标题、空态和底部
  版本/计数行统一 8px 对齐；选中项的高亮条不再被灰盒内缩。左右栏宽度、居中分割线
  与右侧内容留白保持原样。
- 新增 `TestLeftPanesUsePageBackground`：对三处左栏空白处取样，断言与页面/弹窗底色
  一致，避免灰底回归。

### 变更：新建/编辑机器人与项目组的弹窗统一为设置风格

- 四个表单弹窗共用 880px 的 `formDialogWidth` 与同一套 `feedback.Modal` 外壳（标题、
  右上角关闭、底部取消/主按钮）。所有字段行从 `botField` / `settingRow` 的「标题旁
  问号 + tooltip」改成 `settingsFieldRowSized`：左边标题与常驻说明、右边 300px（最宽
  54%）控件列、行底 1px 分隔线，和模型弹窗、常规设置一致。
- 机器人弹窗左栏改用设置页同款 `ui.Sidebar`（176px、图标、方向键选择与相同选中态）；
  基本 / 提示词 / 环境变量三页共用 560px 高度，切页时弹窗高度不跳。环境变量页改成
  标题 + 常驻说明 + 全宽编辑行。顶部预览的缩进说明与角色模板说明也直接可见；角色/
  项目组模板区统一成同样的标题 + 描述 + 1px 底边，并移掉该弹窗内的问号提示图标。
- 项目组弹窗的字段全部换成同一套字段行；leader、成员、项目组路径等原有 tooltip 说明
  常驻显示，删除已无用的 `settingRow` 辅助函数。机器人弹窗的图标选择器缩到 32px，
  8 个图标在新控件列里一行排下。
- 新增 `TestBotDialogsShareFieldRowStyle` / `TestTeamDialogsShareFieldRowStyle`，
  校验新建与编辑时弹窗同宽且常驻说明出现；更新角色模板文案断言。

### 变更：添加或编辑模型改为弹窗

- 添加/编辑模型从模型列表下方的内联卡片改为 560px 的 `feedback.Modal` 弹窗：标题随场景为
  「添加模型」或「编辑模型」，底部动作是「取消编辑 / 保存模型」；编辑会带出已有参数，
  添加为空白表单。
- 弹窗里的字段仍沿用常规设置同款的字段行（标题 + 常驻说明 + 右侧控件 + 1px 分隔线），
  顶部提示保存只写入当前供应商草稿，仍需点页头「保存」才会落盘。校验失败时弹窗不关闭，
  错误显示在字段下方；取消、关闭按钮、Esc、点击遮罩只关弹窗，不会退出供应商页。
- 新增 `TestModelEditorModal` 覆盖编辑带值、添加空白、Esc 只关弹窗；扩展
  `TestProviderManagerLayout` 校验弹窗校验失败时的保持与取消关闭；文档和截图同步。

### 变更：供应商页对齐常规设置的搜索型两栏与字段行

- 供应商页沿用常规设置的 176px 左栏：顶部新增「搜索供应商」`SearchField` 和添加按钮，
  下面改用 `ui.Sidebar` 的分组导航（供应商图标、当前供应商星标、数量页脚）。
  搜索按名称/类型/模型匹配并自动切到第一个结果；搜索无结果和尚未配置供应商都有空态，
  Esc 先清搜索词，词为空时才退出页面。
- 页头改为与设置页一致的纯标题「供应商」；右栏顶部新增 22px 当前供应商名称与常驻说明，
  下面仍是「供应商信息 / 模型列表」两页签。
- 「供应商信息」的字段行换成常规设置同款的两栏：左边标题与常驻说明、右边控件列、
  行底 1px 细分隔线；原来的 tooltip 说明不再折叠。「当前/默认供应商」「移除供应商」
  也收进同款设置行；去掉了页内孤立的提示图标。
- 「模型列表」的模型行与模型编辑器也同步成这套字段行；模型编辑器随后改为弹窗，见上一节。
- 新增 `TestProviderSearch`，扩展 `TestProviderManagerLayout` 的搜索框、常驻说明断言；
  README 与当期评审文档/截图同步（评审文档已删除，历史见 git）。

### 变更：Agent 并入常规设置，供应商管理改主区整页

- 用户菜单少一项「Agent」：`openAgentSettings` / `agentDialog` / `agentUp` 删除。
  常规设置左栏「个人资料」后新增「Agent」页（Agent 路径、Agent preset），
  与其它页共用 `u.settings` 草稿和页头「保存」；保存时 Agent 路径/预设与常规设置
  一起校验，失败会切到对应页并显示字段错误。
- 供应商管理从 880px 模态弹窗改为 `pageFrame` + 固定 `pageHeader` 的主区 page：
  页头有「取消 / 保存」，保留侧栏和其它整页互斥规则；供应商列表、供应商信息/模型列表
  两页签、删除确认和模型编辑器均沿用。模型编辑器内联取消改名为「取消编辑」。
- 供应商 page 左右栏之间补上与常规设置一致的 1px 主边框色分割线，左右各 16px 留白；
  整页高度撑满，右栏明细独立滚动。
- 新增/更新 `TestUserPopoverHasSettingsEntries`、`TestProviderPageIndependent` 等回归；
  README 与当期评审文档/截图同步（评审文档已删除，历史见 git）。

### 变更：缓存命中率改为「本轮累计缓存命中」，明细增加「最近一次调用命中」

- 用量行的文字改为「本轮累计缓存命中」：仍按 `ΣcacheRead / ΣinputTokens` 计算，
  明确这是本轮所有模型调用的加权累计值，不是最近一次调用。
- 用量链路新增 `LastInputTokens` / `LastCacheRead`（seam agent 的 Result/UsageEvent →
  control.TurnUsage → host Usage → session-stats UI），逐次记录最近一次模型调用的
  单次用量；弹层显示「最近一次调用命中」百分比，旧 agent 不给这两个数时隐藏该行。
- 新增 agent-loop 两步用量测试验证累计与末次区分，UI 回归测试覆盖新文案、明细行、
  实时刷新和旧数据兼容；`prompt-cache.md` 同步解释两种口径。

### 变更：左侧栏每次打开默认全部收起，并新增「全部收起」按钮

- `ui.New` 初始化时把当时所有项目组和机器人的折叠状态置为收起：组只留组行（不显示
  组员）、机器人只留机器人行（不显示会话）；`botExpanded` 展开其余会话与归档分组也复位。
  折叠状态只活在当前界面实例里，因此每次重新打开都是全收起。
- 侧栏「机器人」页头新增「全部收起」图标按钮：一键收起所有组员、所有机器人会话、
  「展开其余 N 个会话」和归档分组，顶层项目组/机器人行仍保留。
- 既有「展开组员」「展开会话」「展开其余 N 个会话」的二级展开逻辑保留：展开机器人后
  仍先露最近 3 条会话。README、团队文档及侧栏相关测试同步新的默认态。

### 新增：同一机器人可并行多个任务 + 会话分支

- 任务调度不再按机器人串行：同一条成员的多个任务只要使用**不同会话**就可并行
  （`copy` 各有任务副本/进程；`shared` 继续按写集是否相交决定并行或排队）。
  `dispatchNextTeamTask` / `teamSharedCanStart` 的 bot 级串行门禁移除，改由
  `teamTaskUsingSession` 与写集调度保护；多个任务的完成回调仍按 `(botID, sessionID, turn)`
  各归其任务。
- `team_assign` 新增可选 `branchFromSessionId`：把目标成员的一条已有会话深拷贝为新的
  分支会话（消息 id 重分配、`RPCSessionID` 清空、`BranchFromSessionID` 记来源），
  保留已分析上下文后把任务接到新分支上；来源会话不被修改，可重复分支成多个并行任务。
  `reuseSessionId` 与 `branchFromSessionId` 互斥；来源必须属于目标成员且未归档、不在生成。
  聊天对话菜单和会话右键也新增「创建分支」（`App.BranchSession`），分支标题带「（分支）」。
- 同机器人多会话并发时空闲看门狗改为按 turn 记录进展，A 会话卡住不再被 B 会话的
  `session/update` 续命；权限/提问/更新事件轮流记到各自的 turn。
- `team-helper` 的 TS schema、`team.assign` RPC、app 层和团队提示词/技能文档同步；
  新增并更新 app / RPC / UI / TS bridge 测试。

### 新增：leader 可停止成员机器人的会话

- `team-helper` 新增 `team_stop_session(botId, targetSessionId?, reason?)`：仅本组 leader
  可调用，立即停止成员机器人当前正在生成的会话回合（消息保留并标注「已停止生成」、
  清空排队消息、通知引擎 cancel）；不能停止自己或跨组。`targetSessionId` 省略时选该成员
  最近更新的、正在生成的会话。
- 如果被停的会话正在执行 running 的团队任务，任务同时按 `canceled` 收尾：写入原因、
  停任务进程、回收订阅、通知 leader，并派发该成员的下一个排队任务，不会留下永远 running
  的幽灵任务。宿主 RPC `team.stopSession` 与 `team-helper` 的 TS schema 全链路校验。
- 团队 preamble、`leader-responsibilities` / `project-delivery` 技能与团队文档同步；
  新增 app / RPC / TS bridge 三层测试。

### 新增：Leader 职责与边界技能

- 新增内置技能 `leader-responsibilities`（`ada_chat/internal/app/role_skills/leader-responsibilities/SKILL.md`），
  明确 leader 必须做的分析/登记/派单/监控/纠偏/验收，以及不亲自写代码、改文件、代跑测试、
  绕过任务板、用名字派单、把成员自述当验收等硬边界。
- 项目经理模板默认携带该技能；任意机器人成为 leader（含换 leader、恢复、模板建组）时也会补装，
  且保留用户已经改过的同名技能。团队 preamble、项目经理 instruction 与交付技能同步引用它。

### 变更：`run_shell` 的 `title` 改为必填

- `shell-helper` 的 `run_shell` schema 把 `title` 放进 `required`，处理函数也拒绝缺失/空白的标题；
  `title` 仍只用于工具卡片展示，不参与实际命令。旧对话中已经缺少 title 的工具卡片继续回退显示
  `command`，但新的模型调用必须传标题。回放示例同步补标题。

### 变更：`team_assign` 目标只接受数字 `botId`

- `team_assign` 的 `to` 从“id 或名字”改为必填整数：schema 为 integer，处理函数拒绝名字、数字字符串、
  0 和负数；`team_info` 明确提示成员行首的 botId 才是派单目标。宿主 RPC（`to` 必须为 JSON 数字）
  和 `App.TeamTaskAssign*` 同样改为只按数字 id 查成员，彻底移除 team_assign 的名字解析。
- 团队 preamble、项目经理/交付技能和团队文档同步说明；`workflow-helper` 的旧编排若仍写成员名，
  会先通过 `team.info` 解析成数字 botId 再调用 `team.assign`，重名时要求改用数字 ID。

### 变更：能力栏改为右侧抽屉，支持查看工具、技能、插件明细

- 原来的右侧能力边栏改为覆盖式抽屉：从对话标题栏下方滑出，不占消息列宽度、不挤动输入框，
  默认收起；标题栏开关和抽屉关闭按钮均可关闭，Esc 也可关。类目折叠、刷新、技能自检、新建技能
  与 `panel.right` 插件卡继续保留。
- 每个工具/技能/插件条目都有「查看明细」入口：工具显示说明、只读属性、超时、来源、标签、
  必填参数与参数 schema；技能显示版本、作用域、来源、使用/锁定状态、目录和去 frontmatter 的
  `SKILL.md` 正文；插件显示版本、说明、类型、发布者、能力与依赖。
- RPC `hello` 的 `caps` 新增 `toolDetails` 与 `pluginDetails`（保留原 `tools`/`plugins` 名称列表）；
  hostcaps 从工具注册表和插件清单收集元数据。旧 agent 未提供明细时界面明确说明并按名字兜底。

### 新增：技能元数据 `version`

- `SKILL.md` frontmatter 支持 `version`（如 `version: 1.0.0`）；技能清单/明细携带版本，
  TS `skill_show` 输出「版本」，`skill_scaffold` 与桌面「新建技能」可填写版本，默认 `1.0.0`；
  写盘前校验单行版本格式。存量内置/角色/示例技能都补齐 `version: 1.0.0`。

### 新增：常规设置「环境」页（检测并固定 PowerShell / Node / Python 等路径）

- 常规设置左栏新增「环境」页：`Prefs.EnvPaths` 保存 `命令名 → 绝对路径`。可以一键
  「检测环境」，查找本机 PATH 上的 PowerShell、pwsh、Node、npm、npx、Python、pip、
  Git、Go、uv、bun、deno 等常用命令；也可逐行手动输入或用系统文件选择器选择任意
  可执行文件，支持添加自定义命令和删除。检测只补空白路径、不覆盖已保存/已填写的值。
- 保存前校验空行、绝对路径、文件是否存在/是否为目录、命令名格式与文件名一致性
  （Windows 可省略 `.exe`/`.cmd`/`.bat`/`.com`）以及重名；非法项留在设置弹窗并切到
  「环境」页显示原因。配置写入 `config.json`，取消不改已有配置。
- 机器人进程启动时，`Supervisor.baseEnv` 把这些仍存在的可执行文件所在目录按配置顺序
  前置到 PATH，再接机器人自己的 PATH（Windows 下合并 Path/PATH 为唯一 PATH）。因此
  `run_shell`、后台命令与子进程会优先找到指定版本；保存后对新启动的机器人进程生效，
  已在运行的机器人需重启进程/应用。`EnvPathDirs` 会跳过已失效的旧路径。
- 新增 `ada_chat/docs/env-paths.md`，并补检测/校验/进程级 PATH 注入/设置界面测试。

### 新增：派发团队任务可选择原有会话

- `team_assign` 新增可选 `reuseSessionId`：leader 可选择目标成员的一条已有会话继续执行，
  不再总是新开任务会话；省略仍按默认新开。`team_info` 给其他成员列出最近的可复用会话
  （未归档、不在生成、且未被未结束任务占用），帮助模型判断是否有连续上下文值得接续。
- 复用会保留原会话的消息上下文与标题，新任务挂在同一 `Session` 上；同一会话上的旧任务
  记录不影响新任务完成匹配。若选择的会话属于别人、已归档、正在生成、属于其他项目组、
  已被排队/运行中的任务占用或不存在，会明确拒绝而不会悄悄换成新会话。
- 任务完成后旧会话可继续被后续任务选择；团队 preamble 和项目交付技能补充“有连续上下文
  可复用、独立任务新开”的指引。

### 新增：run_shell 的 title 参数与 Windows PowerShell 默认

- `run_shell` 增加可选 `title` 参数：模型可给每次命令起简短卡片标题，不参与执行；
  桌面工具卡片标题行优先显示 `title`，没填时仍回退显示 `command` 本身，展开参数和结果不变。
- Windows 下 `run_shell` 的默认 shell 从 `cmd.exe /C` 改为系统自带的
  `powershell.exe -NoLogo -NoProfile -NonInteractive -Command`；其他平台仍是 `/bin/sh -c`，
  preset 里的 `program`/`args` 覆盖仍然有效。

### 新增：leader 监听设置页（保存即生效）

- 常规设置新增「leader 监听」页：启用监听、无活动提醒、长任务提醒、同一任务冷却、
  每 leader 每小时提醒上限，全部写入 `Prefs`。保存后调用 `ReloadTeamWatchLoop`
  立即重启后台循环，不要求退出应用；启动时也从偏好读取，不再只认环境变量。
- 设置页显示当前生效阈值，并说明如何近似设置「每 5 分钟提醒一次」；阈值与冷却会
  同步出现在 `team-watch-panel` 浮窗展开区。无活动提醒、长任务提醒、冷却按分钟校验，
  每小时上限按条数校验；非法数字保持弹窗并在对应字段报错。
- `ADA_TEAM_WATCH*` 环境变量仍按单项显式覆盖设置页（与技能自检一致）；扫描间隔仍为
  10 秒。监听仍是条件提醒，并非无条件固定心跳。

### 变更：点击项目组打开团队汇总

- 项目组侧栏行左键在主区右侧打开团队汇总**页面**而不是弹窗（概览 / 共享记忆 / 任务 /
  需求 / 问题），不再直接切进 leader 会话；侧栏保留且可直接切回会话。页头有「打开
  leader 会话」与「返回对话」按钮，右键菜单的同名入口保留。空组在汇总页继续用
  「创建组员」起步。

### 新增：任务会话可见性与回顾 / leader 监听浮窗

- 机器人侧栏不再过滤团队指派的任务会话：任务会话挂在执行成员名下，可点开回看，
  打开后仍显示「托管任务会话」只读提示；机器人互发、唤醒和总线投递仍跳过它。
- 新增内置桌面插件 `review-panel`（`chat.overlay.top_right`，`host.review.get` / `review`）：
  默认收起，显示回顾「已开启/未启用/等待连接」；展开显示最近一次回顾的写入数、技能数、
  类型与理由。用运行中机器人实际报告的能力清单判断，不把还没握手误报成未启用。
- 新增内置桌面插件 `team-watch-panel`（`chat.overlay.top_right`，`host.watch.get` / `watch`）：
  有 leader 的项目组会话显示「运行中 · 监听 N 个任务 / 待命 / 已关闭」，展开看 leader、
  扫描周期、配额、提醒次数与自动纠偏策略；任务状态/提醒变化即时刷新。
- 宿主快照新增 `Review` / `Watch`（含变化键），`Publish` 广播对应事件；右侧浮窗改为
  纵排并以 8 DIP 间隔，和任务卡同时出现时不贴在一起。

### 修复：评审发现的安全边界、自检并发与监听语义

- `ada:env.expand` 不再默认开放:未声明 `host` 的旧插件拿不到 `env`,必须显式列 `"env"`;
  展开 `ADA_LLM_API_KEY`/`ADA_SECRET_*` 等密钥类变量直接报错,不再绕过 secrets 授权。
- `shell-guard` 新增命令级 env 拒绝表:默认拒绝 `LD_PRELOAD`、`NODE_OPTIONS`、`PATH`、
  `GIT_SSH_COMMAND` 等加载器/解释器/启动钩子类变量,可由 `denyEnv` 追加或显式空数组关闭。
- 技能自检:后台循环与手动触发改为互斥串行,供应商配置快照化后不再在后台协程读 `Prefs`;
  `stale` 发现跳过本轮的保留者(不再把刚合并的 keeper 归档);合并行级去重按整行原文比较,
  不再丢掉 `10 秒…`/`20 秒…` 这类不同步骤;代码块原样保留;边车写失败回滚正文。
  「立即自检」改为后台执行并回到 UI 线程显示结果,不再阻塞设置页/会话帧。
- leader 后台监听:每小时配额跨扫描按最近一小时已投递计数;`steer-ignored` 改看任务
  会话的活动(不再误看 leader 会话);origin 会话归档后回退到 leader 最近普通会话。
- MCP TS 重写:同 server 的 stdio 调用串行排队且超时从执行开始计,不再互相丢失响应;
  HTTP 超时覆盖响应体,SSE 行缓冲与 16 MiB 上限;装配期 `tools/list` 用 `startupTimeoutMs`;
  工具注册中途失败不再关掉仍有已注册工具的连接;stdio stderr 尾部并入失败信息。
- `shell.wait(timeoutMs)` 超时只报告超时,不再杀掉进程;`ada:shell.open` 的 env 值统一
  转成字符串;回顾行显示 `skillsWritten`,回顾技能正文默认收紧到 1200 字、描述 80 字。

### 新增：技能自检第五刀（合并后模型润色）

- 近重复技能确定性合并后，可用当前供应商模型润色正文：调整标题、段落顺序与过渡语，
  frontmatter 与步骤行由宿主保留；默认开启，设置页可关，`ADA_SKILL_AUDIT_POLISH=off` 可全局关。
- 安全校验：合并结果里的每条步骤行必须在润色输出里逐字仍在，且长度不能明显缩短；
  缺步骤、带 frontmatter、超时、网络失败或没有可用供应商时，整次润色作废并保留合并原文，
  合并本身照常完成。成功时报告动作标记 `polished`，界面显示「已润色」。
- 润色走当前活跃供应商的 OpenAI 兼容 `/chat/completions`（模型只拿到合并相关正文），
  不复用用户会话、不写聊天消息；输入超过 24 KiB 时跳过，避免一次自检打爆上下文。
- 验证：`app.TestMergeSkillPolishesKeptBody`、`TestMergeSkillPolishFailureFallsBack`、
  `TestMergeSkillPolishDisabled`、`TestSkillPolisherUsesActiveProvider`、
  `TestCleanPolishedBodyRejectsLossyOutput`；`ui.TestSettingsSkillAuditFieldsSave`。

### 新增：技能自检第四刀（界面、设置与归档区）

- 能力栏技能条目显示来源（回顾/角色/用户/导入）与使用次数；带来源边车的技能可一键锁定，
  锁定后自检只报告，不再自动合并/归档。
- 设置页新增「技能自检」：定期自检开关、周期（小时）、「只报告」、立即自检与上次结果。
  保存后宿主动态重启扫描循环；环境变量显式配置仍然优先。
- 能力栏新增「技能自检」对话框：显示最近报告、发现、本次处理、跳过原因与归档区；
  归档可恢复，「彻底删除」采用两段式确认。
- 「立即自检」只盘点当前机器人的技能，避免点了自己的按钮却改动别的机器人；
  后台循环改为等待 UI 线程快照后再扫描，修复窗口运行时可能扫 0 个机器人的问题。
- 验证：`app.TestSkillAuditConfigFromPrefs`、`TestSkillAuditArchivesListsAndDeletes`、
  `TestSkillInfoCarriesMeta`、`TestSetSkillLocked`、`TestRunSkillAuditForBotOnlyTouchesOne`、
  `TestRunSkillAuditWaitsForUISnapshot`；`ui.TestSettingsSkillAudit*`、
  `TestCapsSkillShowsOriginUsageAndLock`、`TestSkillAuditDialog*`。

### 新增：技能自检第三刀（近重复保守合并）

- 近重复（正文 3-rune shingle Jaccard ≥0.80）且双方都是回顾生成、未改、未锁时执行合并：
  保留者按「创建最早/使用最多」选出，源技能的非重复步骤追加到保留者
  「## 自检合并补充」下，源技能归档；不丢任何独有内容。
- 合并前先写保留者、再归档源技能；写失败不归档；合并后重算内容指纹并记录 `mergedFrom`，
  避免下次自检把同一对再合并一次。
- 用户/角色/来源不明/改过的技能仍只报告；合并质量润色留到后续，界面见第四刀。
- 验证：`app.TestSkillAuditMergesNearDuplicate`。

### 新增：技能自检第二刀（确定性执行器 + 归档/恢复）

- 自检默认执行安全动作（`ADA_SKILL_AUDIT_APPLY=off` 可退回 dry-run）：
  - 完全相同技能保留一个（创建最早、使用最多优先），其余移到 `<skills>/.archive/`；
  - 过期的回顾技能（180 天未使用、未锁定、未改过）归档；
  - 用户/角色/来源不明/改过的技能仍只报告，不移动。
- 新增 `App.RestoreSkillArchive` 恢复归档；`.archive` 超过保留期（默认 30 天）自动清理；
  报告新增 `actions`，记录保留者、归档名与理由。
- 近重复/碎片的语义合并仍待模型判定（下一刀），当前不会自动合并它们。
- 验证：`app.TestSkillAuditAppliesExactDuplicate`、`TestSkillAuditAppliesStaleAndPurge`、
  `TestSkillAuditProtectedNotApplied`；dry-run 用例显式 `Apply=false`。

### 新增：机器人技能定期自检（第一刀：来源边车 + dry-run 报告）

- 每个技能新增 `.ada-skill.json` 来源边车：origin（retrospect/role/user/import/unknown）、
  createdAt、内容指纹、locked、usageCount/lastUsedAt、mergedFrom；回顾写入标记 retrospect，
  角色模板标记 role，用户新建标记 user。内容指纹变化视为用户改过，不再自动处理。
- 宿主新增 `SkillAuditLoop`（默认每 7 天，`ADA_SKILL_AUDIT*` 可配）：盘点技能并报告
  完全相同、近重复（3-rune shingle Jaccard ≥0.80）、过期（180 天未使用）与用户改过；
  只写 `<bot home>/data/skill-audit.json` 与 `.jsonl`，**不修改任何技能文件**。
- 只有 origin=retrospect 且未改过/未锁定的发现才标记 `auto`；用户/角色/来源不明一律只报告。
- `skill-helper` 不再把 `.ada-skill.json` 列给模型或允许 `skill_show file=` 读取。
- `skill_show` 成功后经 `skill.touch` 回填 usageCount/lastUsedAt（只更新已有边车，
  不给用户技能凭空造来源），过期判断因此以「真实使用」而不是「存在时长」为准。
- 设计见 [skill-self-check.md](ada_chat/docs/skill-self-check.md)；模型判定/合并归档执行器/界面为下一刀。
- 验证：`app.TestSkillAudit*`、`app.TestCreateSkillWritesOriginMeta`、`app.TestRunSkillAuditWritesReport`；
  `bridge.TestSkillHelper*`。

### 新增：会话回顾可同时生成技能与记忆

- `retrospect` 的判定新增 `skills`：这一轮形成排障步骤/检查清单/固定流程时，生成一个
  机器人私有技能（`host.skill.write`）；一次性操作、只对当前文件有效的改动不生成。
- 宿主新增 `skill.write` 扩展方法（hello 声明 `skill`）：按会话解析机器人，只写自己的
  私有技能目录，同名不覆盖（`existing=1`）；`App.CreateSkill` 支持自定义正文。
- 宿主没有 `skill` 扩展（纯 CLI）时降级为只写记忆；技能写入失败只记日志，不影响回复。
  结果区分 `written`（记忆条数）与 `skillsWritten`（技能个数），上报与日志同步。
- 验证：`bridge.TestJSSessionRetrospectWritesSkill` / `TestJSSessionRetrospectSkipsSkillWithoutHostExtension`；
  `bot.TestSkillHostWriteOwnership` / `TestSkillHostWriteValidation`。

### 界面：标题栏去掉左侧头像与交互优化

- 窗口标题栏移除左侧头像图标，只保留「A哒 + 本地」；减少与窗口图标重复的装饰。
- 新增窗口级快捷键：`Ctrl/⌘+K` 打开搜索框（侧栏收起时也生效）、`Ctrl/⌘+N` 给当前机器人
  新建会话、`Ctrl/⌘+,` 打开设置；`Esc` 收起搜索框。弹窗/菜单打开时不抢输入。
- 侧栏未读会话用强调色「新」+ 标题加粗；搜索与设置入口的 tooltip 标明快捷键。
- 验证：`ui.TestShortcutSearchOpensAndEscapeCloses`、`TestShortcutNewSession`、
  `TestShortcutSettings`。

## v0.3.0 — 2026-12-15

### 新增：项目组 leader 常驻后台监听（team watch）

- `ada_chat` 新增宿主内常驻监听循环（`App.StartTeamWatchLoop`，默认 10s 扫描）：对运行中
  任务识别四类信号——会话长时间无活动、任务运行接近上限、leader 纠偏后仍无进展、
  最近工具连续失败；把一条紧凑提醒推进 leader 会话（来源「leader 监听」），可选用
  `hint`/`warning` 自动注入（默认关、每任务最多 2 次）。
- 节流：同一任务冷却 10 分钟（`LastWatchAt` 落盘，重启不重复轰炸）、同一 leader
  每小时最多 6 条（内存计数）；正文 ≤1200 字，附最新正文、最近工具与建议动作。
- `TeamTask` 新增 `watchCount`/`lastWatchAt`/`lastWatchReason`，`team_progress` 与
  `team-helper` 展示监听次数；阈值可用 `ADA_TEAM_WATCH*` 环境变量覆盖。
- 项目经理角色模板新增内置技能 `leader-watch`（后台监听提醒处理）：先核验再决定
  继续/纠偏/取消，避免因一条 idle 提醒误取消；升级后 `ensureTemplateSkills` 会为
  已有内置角色机器人补装。
- 设计（含为何不做独立进程、替代方案与边界）见
  `ada_chat/docs/team-leader-watch.md`（已删除，历史靠 git；现行口径见 `ada_chat/docs/orchestration.md`）。
- 验证：`go test ./...`（ada_chat 全量）与 `app.TestTeamWatch*` 六个用例。

### 改造：tool/mcp-client 改为 TS 实现（补齐交互式 shell 会话、ada:env 与配置读取）

- `ada_jsrt/jsrt` 新增 `Host.ShellSession`（`__adaHost.shellSession`,Promise 异步）与
  `Host.EnvExpand`（`__adaHost.envExpand`）；bridge 注入 `ada:shell.open(program, args, options)`
  与 `ada:env.expand(text)`，host 白名单新增 `env` 命名空间。
- `shell-local`：`Command.Env` 的宿主快照仍只含受管变量，但允许调用方显式传入本次命令的键值
  （TEMP/TMP/TMPDIR 仍锁定工作区 `.ada_tmp`）；`Open` 支持 `seamshell.NoIdleTimeout` 取消空闲上限；
  Windows 下 `.cmd/.bat` 自动包进 `ComSpec /c`（npx 等可直接作为 stdio server）。
- `platform/host/cli`：只把 mcp.json **文件本身**加入 fs 只读白名单，不放其所在目录。
- `plugins/tool/mcp-client` 由 Go 改为 TS（保留 `ui/McpCard` 段）：保留 HTTP/SSE 传输、stdio 经
  `ada:shell.open`、`${VAR}` 经 `ada:env.expand`、`enabled=false`/坏 server 跳过、工具名与结果映射；
  从 Go 内置注册表移除。对等测试迁到 `bridge.TestMCP*`，并补 `TestMCPHeaderEnvExpand` 与 stdio 转发。
- bridge 装配预算从 10s 提到 60s，覆盖 MCP 在 apply 里默认 20s×多个 server 的启动/握手；
  具体调用仍由插件的 startup/call 超时约束。
- 验证：`go test ./platform/bridge ./plugins/provider/shell-local ./platform/host/cli`；`scripts/guard.ps1` 全绿。

### 修复：会话回顾总是「模型没有给出可解析的判定」

- 原因：回顾调用把 `maxTokens` 设为 320，但兼容推理模型的思考 token 也计入这份预算。
  实际对话的思考经常吃满 320（甚至 1024），`content` 为空或被截断成不完整 JSON，
  `parseDecision` 只能按解析失败处理。已用本地真实失败样本复现，4096 预算下全部返回
  合法 JSON。
- 回顾默认 `maxTokens` 从 320 提到 4096，`ada:llm.complete` 的桥接层上限从 1024
  提到 4096；超过上限的请求仍被拒绝。
- 模型仍达到预算上限时，日志与界面改为明确报「模型输出被截断（达到
  maxTokens=4096）」，并记录 `finish` / `outputTokens` / `maxTokens`，不再把它和
  模型真正没有输出 JSON 混为一谈。补回顾预算与截断归因回归测试。

### 临时文件：只能写工作区的 `.ada_tmp`

- 明确并注入每个机器人的临时文件边界：临时文件、缓存、截图、下载、中间产物只能
  放在当前工作区的 `.ada_tmp/`。独立机器人使用自己的目录，项目组 `copy` 任务使用
  任务副本的 `.ada_tmp`；最终交付物仍按任务目标路径写入。规则由宿主追加到每轮
  `ADA_BOT_INSTRUCTION`，即使原系统提示词为空也会收到。
- 宿主在机器人/任务实例启动前创建 `.ada_tmp`，把进程的 `TEMP`/`TMP`/`TMPDIR` 都
  指到这里，并把这些变量列入保留变量，机器人自己的 env 与 shell 命令级 env 都
  不能改回系统临时目录。`fs-local`、`shell-local` 的 `/tmp` 和 `node:os.tmpdir()`
  默认也改为 `<工作区>/.ada_tmp`。
- 统一目录名 `.ada_tmp`（此前为 `.ada-tmp`）：发布/示例 preset、宿主绑定、workspace
  guard、任务副本排除与忽略规则同步更新；旧 `.ada-tmp` 只保留为升级前残留的排除/
  拒绝项。任务副本不回写 `.ada_tmp`，也不把它报成写集外改动。详见
  [ada_chat/docs/temp-files.md](ada_chat/docs/temp-files.md)。

### 项目组：需求/问题登记簿与先登记后指派

- 新增 `TeamItem` 登记簿（需求 `requirement` / 问题 `issue`，状态、优先级、说明、登记人、
  关联任务）；`team_item_add` / `team_item_list` / `team_item_update` 三个工具与
  `team.item.add/list/update` 宿主方法。
- `team_assign` 增加 `itemId`（team-helper schema 必填）；任务通过 `TeamTask.ItemID`
  回指登记项，待处理项在派单后自动变为处理中。`team_info` 增加需求/问题计数。
- leader 前置说明、项目经理角色 instruction 与 project-planning / project-delivery /
  risk-and-change 技能改为「分析 → 先登记 → 按 itemId 指派 → 验收后更新状态」。
- 团队概览新增「需求」「问题」两页；卡片显示状态/优先级/登记人/关联任务并可在界面推进状态。
- 登记项随 `state.json` 的 `teamItems` 持久化（旧状态零值兼容），删除项目组时清理。

### 界面修复

- 托盘自绘面板改用不透明 `BgContainer` 作底色（原 `c.Theme().Surface` 来自 Lobe 半透明
  `FillTertiary`，会把后面的窗口透出来），新增 light/dark alpha 回归测试。
- 修复任务浮窗外边距不生效：`Attach` 脱离布局的元素要用 `.Top/.Right` 才会离开锚点，
  原来的 `.Margin` 一直不能把面板从贴边处推开。现在上/右各内缩 16 DIP（有布局坐标
  回归测试 `TestTodoOverlayHasEdgeInset`）；TodoCard 内部标题/步骤 padding 同步放宽到 12 DIP。

### 统一记忆：团队共享记忆并入 `memory.Store`

- 删除团队记忆的独立运行期存储：`TeamMemoryAdd/List/Forget/ForgetByUser/Digest` 全部读写
  宿主统一记忆的 `team:<id>` 作用域。团队页「共享记忆」、`team_memory_*` 工具和用户菜单
  「记忆」页现在读同一份 `<HomeRoot>/memory.json` 快照。
- 统一记忆 `Record` 新增可选 `Meta map[string]string`（`Store.Write` 末尾可选 meta）；
  团队记忆的 `key` / 作者 / `taskId` 存 Meta，`pinned` 映射为 `importance=5`，`pinned/key`
  与作者删除权限语义保留。
- 旧的 `<teamHome>/memory.json` / `MEMORY.md` 只在升级时一次性导入统一记忆（新
  `team-memory-import-v1.done` 标记；统一快照已存在也会补导），原文件留作备份；
  `DeleteTeam` 同时清理 `team:<id>` 记忆作用域。
- `.adateam` 导出从统一记忆生成 `files/memory.json` / `MEMORY.md` 快照；导入写回
  `memory.Store` 的 team 作用域而不是旧 team home 文件，旧包仍可导入。

### 修复：升级发布包后仍启动旧 Agent，导致 team_item_* 未知工具

- 旧版会把自动发现的 `Ada` 运行时绝对路径写回偏好；换到新发布包后旧
  `ada-0.2.2-windows-amd64\bin\ada.exe` 仍在磁盘上，于是新 `ada_chat` 继续启动旧
  `ada.exe`/旧 preset，`team_item_add` / `team_item_update` 和 `team_assign` 的
  `itemId` 都不认识。
- `App.New` 现在会识别「配置路径指向旧 `ada-X.Y.Z-*` 发布包、当前 exe 旁有同包
  自带的最新 `ada.exe`」的情况，自动改到随包运行时，并把同一旧包里的 preset
  一起换成当前包 preset；任意自定义路径不覆盖，`ADA_BOT_RUNTIME` /
  `ADA_GO_AGENT_PRESET` 显式覆盖时不自动切换。

### 工程：定义产品版本规则

- 新增根目录 [VERSIONING.md](VERSIONING.md)：正式版 `X.Y.Z`；开发快照
  `X.Y.Z-dev.N`（`N` 从 1 递增，版本号不可复用）；`VERSION` 只保存稳定基线，
  开发快照通过 `-Version` 临时指定，正式版按变更级别升版、改 CHANGELOG 并打 tag。
- `ada_go/scripts/package.ps1` 与 `build.ps1` 校验版本号格式；当时稳定基线为
  `0.2.3`，首个开发快照为 `ada-0.2.3-dev.1-windows-amd64`。

### 项目组：明确 leader 职责并增加任务监控/纠偏

- 团队前置说明、项目经理 instruction、project-delivery 技能明确 leader 只做
  需求/问题分析、登记、分配、监控执行、纠偏和验收汇总；不亲自写代码、改文件、
  代跑测试或替成员完成任务。成员收到 leader 提示/警告后必须立即纠正。
- 新增 `team_progress` / `team.progress`：读取运行中任务的最新助手正文片段、最近 5 个
  工具（running/done/failed + 参数摘要）、耗时、空闲秒数和已纠偏次数；`team_tasks`
  提示对 running 任务使用它。
- 新增 `team_steer` / `team.steer`：只有 leader 能向 running 任务注入 `hint` 或
  `warning`，通过现有 `session/inject`/`InsertContext` 进入任务当前回合（来源标签
  `leader 提示` / `leader 警告`），不新开任务/不改 brief；记录任务 `SteerCount`、
  `LastSteerAt`。
- 任务运行说明追加：收到「leader 提示/警告」必须立即纠正、不要当新任务或扩大范围；
  纠正后仍偏离可再次 warning / `team_cancel` 重派并登记 issue。
- 职责边界、判定与工具用法见 `ada_chat/docs/team-leader.md`。

## v0.2.3 — 2026-12-14

### 移除：当前时间注入（policy/time-inject）

- 删除 `plugins/policy/time-inject`（TS 插件、清单与 README）与 `docs/time-inject.md`，
  并从发布 preset、内置文档、注释与测试里清掉全部引用。
- 移除后请求里不再有每分钟变化的独立时间块；模型的系统提示、工具索引与历史前缀
  保持稳定，尾部只留记忆召回、后台结果与会话回顾这类真正按问题变化的内容。

### 优化：工具结果预算，提升提示词缓存命中率

- 新增 `policy/tool-result-cap`（默认 32 KiB）：工具结果在写进会话**之前**截断，
  保留头 2/3 与尾 1/3，中间是带字节数的省略标记；`Status`/`Details`/`Usage` 不变。
- `read_file` 支持 `offset`/`limit`（字节），默认单次 32 KiB，返回总字节数与下一页
  偏移；`search_files` 每条命中只保留命中位置附近 240 字，整份结果 32 KiB 封顶。
- 原因：工具结果会跟着之后每一轮请求重发。实测一条 200 KB 的文件读取把长会话的
  上下文从 ~30k token 抬到 225k token，回合缓存命中率从 ~97% 掉到 40%。算法、实测数据与
  损失来源见 `ada_go/docs/prompt-cache.md`。

### 改造：policy/tool-timeout 改为 TS 实现

- `plugins/policy/tool-timeout` 由 Go 改为 TS（`plugin.ts`）：`defaultMs` 收紧、
  `tools` 按工具名覆盖（可放宽，<=0 回落到 `defaultMs`）、都未配置时不改原 Timeout；
  从 Go 内置注册表移除，随包以 TS 源码形式发布。
- `tools/execute` waterfall 现在采用返回的 `Execution`（包括只改 `Timeout`/`Call`、
  未置 `Done` 的情况），让跨 JSON 边界的 TS 监听器能真正改写超时；Go 侧原地改写行为不变。
- 验证：`bridge.TestToolTimeout*` 三个对等用例；`scripts/guard.ps1` 全绿。

### 改造：policy/tool-result-cap 改为 TS 实现

- `plugins/policy/tool-result-cap` 由 Go 改为 TS（`plugin.ts`）：默认 32 KiB、
  过小抬到 512、保留头 2/3 + 尾 1/3、UTF-8 边界安全、图片/结构化块不动、
  `Status`/`Details`/`Usage` 原样保留；从 Go 内置注册表移除。
- 验证：`bridge.TestToolResultCap*` 对等用例；`scripts/guard.ps1` 全绿。

### 改造：core/system-prompt 改为 TS 实现（新增 JS 环境变量白名单）

- `plugins/core/system-prompt` 由 Go 改为 TS（`plugin.ts`）：按 Order 0/5/10/20 注册
  Identity / Bot Instruction / Rules / Tools 四段，读 `ADA_BOT_INSTRUCTION` 并 trim，
  空 instruction 不注册空段；从 Go 内置注册表移除。
- `platform/bridge` 为 TS 插件补充只读环境变量白名单：只暴露 `ADA_BOT_NAME` /
  `ADA_BOT_MODEL` / `ADA_BOT_INSTRUCTION` / `ADA_BOT_WORKSPACE` / `ADA_BOT_PERMISSION`；
  `ADA_LLM_API_KEY` 等其它变量不可见、环境变量不可写。
- 验证：`bridge.TestSystemPrompt*` 与 `TestBridgeEnvWhitelist`；`scripts/guard.ps1` 全绿。

### 改造：core/compaction-basic 改为 TS 实现

- `plugins/core/compaction-basic` 由 Go 改为 TS（`plugin.ts`）：保留 keepRecent/maxSummaryRune/
  useModel/model 配置与确定性摘要、token 估算、占位摘要、模型摘要回退；从 Go 内置注册表移除。
- `platform/bridge` 新增 `compaction` 服务适配器：TS 插件提供 `compact(req)`，bridge 负责读事件并
  调用 `session.Compact` 追加 `compact/summary`（session 是 Go 接口，不进 JSON 边界）。
- 验证：`bridge.TestCompactionBasicTS*` 四个对等用例；`scripts/guard.ps1` 全绿。

### 修复：approval-gate 保持 Go 实现（撤回 TS 迁移）

- TS 版在 `tools/pre-execute` 里同步调用审批（`ada:approval.ask`），而 JS 运行时是单 worker：
  审批等待占住 worker，并撞上 kernel waterfall 的 2s 监听上限。审批超过 2s 时,并发的无关工具
  会一起 `ETIMEOUT`；超过 2s 中断宽限期还会把审批插件运行时标成损坏,之后整个进程的工具调用
  都被拒(实测)。
- `plugins/policy/approval-gate` 保持/恢复 Go 实现；**不新增** `ada_jsrt` 的 `Host.ApprovalAsk`
  与 `ada:approval` 宿主 API。审批请求/decided 事件/错误码语义与迁移前一致。
- 回归：`plugins/policy/approval-gate` 的 Go 单测；并行工具不被在途审批阻塞（Go handler 在
  内核独立 goroutine 中执行）。

### 改造：tool/session-stats 改为 TS 实现（新增 session.projection 适配器）

- `platform/bridge` 新增 TS 投影适配器：插件 `ctx.provide("session.projection", { name, version, apply, tokenCount?, compactedToSeq? })`，
  bridge 注册进 `seam/session` 的 `ProjectionRegistry`，并在视图上暴露
  `TokenCount()` / `CompactedToSeq()` 供 agent-loop 的上下文预算与压缩边界使用。
- `plugins/tool/session-stats` 由 Go 改为 TS（保留 `ui/UsageCard` 界面段）：turn/message/tool/compact
  事件折叠、token 估算、已压缩边界与原 Go 版一致；从 Go 内置注册表移除。
- 验证：`bridge.TestSessionStatsTS*` 三个对等用例；`scripts/guard.ps1` 全绿。

### 修复：迁移后的契约与健壮性缺口

- `session.projection`：TS `apply` 失败不再被吞成 `changed=false`。`ProjectionRegistry`
  通过可选的 `ProjectionError()` 检查失败，原样返回错误并保留游标重试该事件；
  `tokenCount`/`compactedToSeq` 在 `View` 阶段取回并缓存，失败会从 `Project` 返回错误,
  不再静默返回 0（否则上下文预算检查会被直接放行）。补 `projection_ts_test.go`。
- `system-prompt`：bridge 的 `ada:prompt.section` 增加可选第 4 个 `key` 参数;
  `system-prompt` 显式沿用 `identity`/`bot-instruction`/`rules`/`tools` 四个 Go 版 key。
- `package.ps1`：显式传 `-UiPlugins` 时也自动纳入仓库内已复制的 `kind=ts` + `ui` 插件;
  迁移后的 `session-stats` UI 不再因显式列表而漏编译。

### 改进：TS waterfall 选项与运行时自恢复

- `ctx.waterfall(event, handler, priorityOrOptions)` 第三参支持
  `{ priority?, timeoutMs?, mode? }`。缺省 `mode=mandatory`：插件 worker 正忙时不再静默
  `next(input)`（策略/门禁被跳过等于 fail-open）；只有显式 `mode="best-effort"` 的提示词
  增强类监听器允许跳过。记忆召回、工具索引、技能索引、消息总线、后台结果注入改为 best-effort；
  tool-result-cap / tool-timeout / context-inject 保持 mandatory。
- `timeoutMs` 覆盖 kernel 默认 2s 监听器上限（最大 10000；导出 `kernel.MaxListenerTimeout`）。
- `ada_jsrt` 新增 `Options.OnBroken` 回调；运行时第一次被标成 `ErrBroken` 时，bridge 异步
  Reload 整个插件（重建 runtime/工具/监听器），200ms 延迟、每分钟最多 3 次防止热循环；
  `background` 任务执行期间也计入 worker busy。
- 验证：`TestWaterfallMandatoryNotSkippedWhileBusy`、`TestWaterfallTimeoutOptionOverridesDefault`、
  `TestBridgeReloadsBrokenRuntime`。

### 改进：@ada/sdk 类型包、类型检查与 config.schema.json

- 新增 `ada_go/sdk/ts`：`index.d.ts`（`PluginContext` / `ToolSpec` / `ToolResult` /
  `WaterfallOptions` 等）、`modules.d.ts`（`ada:*` 注入模块声明）、`shims.d.ts`（最小
  `node:*` 声明）；纯类型、无运行时代码，作者用 tsconfig `paths` 映射 `@ada/sdk` 即可。
- `ada_go/tsconfig.plugins.json` + `scripts/typecheck-ts.ps1`（开发期可选，npx typescript@5.6.3）
  检查 `plugins/**/*.ts` 与 SDK 示例。首次 typecheck 发现 `http-helper` 的 `RequestArgs` 漏了
  `clean?: boolean`，已修；当前 `strict:false`、0 error。
- TS 插件目录可选 `config.schema.json`：loader 读取后交给 `bridge.Plugin.Config()`，kernel 在
  挂载前补默认值并校验，JS `apply` 收到补全后的配置。先为 `tool-timeout`、`tool-result-cap`、
  `compaction-basic`、`system-prompt` 增加 schema。
- `kernel/schema` 现在把 Go 侧 `[]string` 等类型化切片也按 JSON 数组校验/补 items
  （之前会误报 `期望 array,得到 []string`）。验证：`loader.TestTSConfigSchema*`。

### 改进：TS 运行时可观测计数

- `bridge.Plugin.TSStats()` 提供原子快照：`toolCalls`、`waterfallCalls`、`waterfallErrors`、
  `waterfallTimeouts`、`waterfallSkipped`、`runtimeBroken`、`autoReloads`、
  `autoReloadFailures`、`busy`。宿主/测试可按 `interface{ TSStats() bridge.TSStats }` 可选断言读取；
  不增加控制流，热路径仅原子自增。
- 验证：waterfall 与自动重载回归测试同时校验计数。

### 改进：会话级状态与投影批量折叠

- `ctx.sessionStore`（宿主钩子 `SessionStore*`）：与 `ctx.store` 同一套 `get/set/delete/list`
  形状，作用域是当前会话。没有会话上下文时**报错**而不是回落到全局 store；
  最多 64 个会话作用域（LRU 淘汰）、单作用域 256 键、key ≤128 字节、value ≤64 KiB。
  全局 `ctx.store` 仍是跨会话共享（两者不是同一份）。
- `session.projection` 支持可选 `applyMany(state, events)`；`ProjectionRegistry` 对待重放
  事件多于 1 条时走批量路径（`batchApplier`），失败同样不推进游标、下次重试整批。
  `tool/session-stats` 已实现 `applyMany`。
- 验证：`TestSessionStore*`（隔离 / 无会话报错 / LRU 淘汰）、
  `TestProjectionApplyMany*`（成批一次调用、单条回落、失败重试）。

### 改进：TS 插件宿主命名空间白名单（manifest `host`）

- `plugin.json` 新增可选 `host`:TS 插件允许使用的宿主命名空间（`fs/shell/secrets/plan/session/
  llm/prompt/tools/workspace/sched/subagent/jobs/host/ask/net`）。缺省沿用旧行为全部开放；
  显式给出（含 `[]`）只开放列出的；`"*"` 全开。核心机制（ctx.tool / ctx.store /
  ctx.sessionStore / provide / emit / on / effect / waterfall）永远保留。
- `platform/bridge/hostgate.go`:装配时按白名单裁剪 `jsrt.Host` 回调（未授权命名空间置 nil,
  jsrt 不再挂到 `__adaHost`），并删除模块表里未授权的 `ada:*` 模块（静态 import 失败）。
  `bridge.Options.HostAllow` 由 loader 从 manifest 传入。
- 完备性由 `TestHostGateCoversHostFields` 守着:jsrt.Host 新增导出字段必须归类到命名空间
  或 always 表;验证：`TestHostGate*`、`TestValidateHostAllowlist`、`go test ./...`。

### 改进：投影检查点持久化到 JSONL 会话目录

- `seam/session` 新增可选 `ProjectionCheckpointStore` 与 `ProjectionCheckpoint{version,last,state}`；
  jsonl provider 实现:检查点落在 `<dir>/projections/<会话 id>/<投影名>.json`(原子写)。
  投影写检查点须显式声明 `Checkpointable() bool`(TS 投影状态本来就是 JSON,恒为 true)。
- 新进程首次 `Project` 先读检查点(版本一致、`last` 不领先于日志),只重放其后的事件；
  只有游标推进才保存。检查点缺失/损坏/领先日志 → 回退全量重放,不影响 Project 结果。
- 回归：`TestProjectionCheckpoint*`(跨重开恢复、版本变更重放、损坏回退、领先日志丢弃)、
  `TestSessionStatsTSProjectionWritesCheckpoint`(真实 TS session-stats + jsonl)。

### 改进：发布包 TS 插件预编译 Artifact

- 新增 `scripts/tools/ts-artifact`:对一个 kind=ts 插件目录用 loader.CollectSources +
  compile.Build 生成 `artifact.json`,并把 `"artifact": "artifact.json"` 写回 plugin.json
  (entry 保留、幂等;已有合法 artifact 则跳过)。
- `scripts/package.ps1` 在 UI 预编译之后对每个 TS 插件运行它:发布包的 loader 直接
  反序列化 Artifact,启动时不再现场跑 esbuild(开发模式不预编译,行为不变)。
- 验证:`TestPrecompileWritesArtifactAndManifest`(生成→清单→loader 挂载运行→幂等)。

### 改进：TS 插件 worker 槽位（`runtime.pool` + `stateless`）

- 清单新增 `runtime.pool` 与 `stateless`:只有 `stateless:true` 的 TS 插件可以声明
  `pool>1`(上限 8)。每个 slot 是独立 `jsrt.Runtime`、独立跑 `apply`;工具调用按轮询
  分派到各 slot 自己的同名 handler,真正并行。事件/waterfall/服务方法始终走 slot 0。
- bridge:`Apply` 的 runtime 构建改为 `startSlot` 闭包,按 slot 循环;每个 slot 有自己的
  `callStack`(取代插件级 `p.calls`);工具注册用轮询 dispatcher;`p.rts` 保存全部 runtime,
  卸载时逐个关闭并跑各 slot 的 effect;各 slot 工具集不一致时装配失败。
- 验证:`TestPoolParallelToolCalls`(两个 300ms 调用 ~300ms 完成)、
  `TestPoolSlotsHaveSeparateGlobals`、`TestPoolSlotToolSetMismatchFails`、`TestValidateRuntimePool`。

### 统一记忆：记忆从「每机器人一个 JSON」搬到宿主服务

- 新增 `ada_chat/internal/memory`：`memory.Store` 接口 + 内置文件实现（原子快照 +
  倒排索引 + CJK 二元组），作用域 `global` / `bot:<id>` / `team:<id>` / `session:<id>`；
  宿主是唯一写者，启动时一次性导入旧的 `bots/*/data/memory.json` 与 `teams/*/memory.json`
  （原文件保留）。
- `host.memory.*`（search/write/read/update/forget/list/stats）由 `ada_chat` 的
  Supervisor 提供，身份从「agent 会话 → 机器人」绑定解析；agent 只能读可见作用域、
  只能写自己的 `bot:` 作用域。
- `memory-helper` 改为宿主客户端：不再有 `path` 配置与本地缓存；`autoRecall` 仍把
  「【长期记忆】」追加到请求末尾。
- **破坏性**：headless（`ada agent`）不再提供长期记忆——记忆是宿主能力；
  `ADA_RPC_MEMORY_FILE` 与 `memory-helper.path` 移除。

## v0.2.2 — 2026-12-12

### 修复：机器人自定义提示词没有进入系统提示

- `ada_chat` 一直通过 `ADA_BOT_INSTRUCTION` 把机器人的 instruction 传给 agent 进程，
  但 agent 侧没有任何插件读取它，导致重启后系统提示里仍然没有自定义内容。
- `core/system-prompt` 现在读取 `ADA_BOT_INSTRUCTION`，注册为 `bot-instruction`
  段（Order 5），排在 Identity 之后、Rules / Tools 之前；preset 的默认配置不被覆盖。
- 恢复方式：重启机器人进程（或重启桌面），新进程会带着 instruction 装配系统提示。

## v0.2.1 — 2026-12-12

### 界面：消息总线面板改为左右布局

- 顶部保留摘要、限额与发布/订阅工具栏；主体改为可拖拽分栏：
  左栏是订阅列表（含队列/丢弃/取消订阅），右栏是实时消息与全总线最近消息。
- 原先所有内容堆在单列滚动区，右侧留白；现在两栏各自滚动，长列表也能并排查看。
- 无头 UI 回归补一张 `bus-panel.png` 截图（设置 `ADA_CHAT_SHOT_DIR` 时输出）。

## v0.2.0 — 2026-12-12

### ⚠️ 破坏性变更：移除全部旧协议命名与命令

- 旧协议的 CLI 子命令改名为 **`ada rpc`**，不保留旧别名；`ada_chat` 启动参数、
  preset、测试与文档全部切到新名字。
- 旧协议相关的路径/文件名同步重命名：示例目录与发布 preset 改为 `rpc` 命名，
  旧协议的 Go 适配文件改为 `rpc_module.go`，相关环境变量改为 `ADA_RPC_*`。
- 历史 ADR 与已废弃文档清理：删除旧协议预算与能力文档，ADR 0026 改写为
  《自研 RPC 是唯一宿主协议》，旧合并方案文档删除。
- `control-rpc` 预算例外按现行实现重建为 ADR 0017（≤1200 行）。

### 修复：消息总线

- `bus.drain` 补齐 JSON tag：`messages`/`dropped`/`more`。此前线上是
  `Messages`，agent 侧永远读空队列，pull 订阅全部失效。
- 订阅配额改为**按会话**（8 条/会话，宿主合计 64 条）；团队任务结束/取消/超时
  回收任务会话的订阅，修复「列表为空却报 8 条上限」。
- `bus_list` 的「已丢弃」带最近原因；新增 `ADA_CHAT_BUS_TRACE=1` 投递跟踪。
- 只读任务不再审计任务副本（系统缓存目录不再出现在「写集外」）；
  空结果任务标为 `failed` + `empty-result`，不再静默 `done`。

## v0.1.7 — 2026-12-11

### ⚠️ 重构：workflow-helper 改为「机器人任务编排」

v0.1.5/0.1.6 里这个插件编排的是「模型自己按顺序调工具 / 子代理 / 模型」——方向错了:
要的是**机器人与机器人之间的分工**。现在整份定义改成「派给谁 + 派什么活」:

```json
{"workflow":"ship","steps":[
  {"id":"api","bot":"小B","task":"补登录接口"},
  {"id":"ui","bot":"小C","task":"接页面:用 $.api.result","when":"$.api.ok"}
]}
```

- 执行改走宿主的 `team.assign`(成员、任务会话、scope/审批/并发上限全沿用项目组那一套),
  插件只决定「按什么顺序派、派给谁、失败怎么办」;默认**同步等结果**(`wait:true`),
  因为编排的意义就是前一步的结果决定后一步;需要纯派发时写 `"wait": false`。
- 值表 `*.result` 支持整段替换与**嵌在文本里**替换(任务说明是写给人看的一句话)。
- 步骤字段:`id` / `bot` / `task`(必填)、`title` / `wait` / `timeoutSeconds` / `when` /
  `retry` / `allowFailure`;检查点续跑、`when` 受限表达式、重试语义保持不变。
- 面板同步改名「任务编排」:节点画「成员 + 任务说明」,按钮改成「+ 派活步骤」;
  编辑区改成 id / 成员 / 任务说明;宿主保存校验改为 `bot` 与 `task` 必填。
- 旧定义(`tool` / `agent` / `llm` 步骤)**不再兼容**,运行时直接报「缺少 bot」——
  这是有意的不兼容:留着两套词汇会让「编排什么」再次含混。

### 修复

- 面板数据源改用 `BotInfo.Resolved`(= `App.EffectiveWorkspace`):很多机器人的「项目目录」
  是空的,实际 cwd 是家目录,原来会误报「先选择一个会话 / 还没有工作区」。
- 面板排版:左栏靠上撑满、右栏与画布 `grow`,节点左对齐并带状态圆点,
  清单第二行显示说明,标题栏路径只留末尾两段。

### 构建与版本

- `VERSION` → `0.1.7`;发布包名 `ada-0.1.7-<goos>-<goarch>`。
## v0.1.6 — 2026-12-11

### 修复

- **流程面板找不到工作区**：面板读的是用户填的「项目目录」，而大量机器人把项目目录留空
  （数据都在家目录下）。宿主快照新增 `BotInfo.Resolved`（= `App.EffectiveWorkspace`），
  面板与保存/删除都改用进程实际 cwd——`workflows/` 与 `.ada/workflow/runs/` 实际长在那里。
- **面板排版**：左侧清单被 `Row` 的默认居中压到弹窗中部；画布下方留一大片空白。
  左栏改为靠上并撑满高度、右栏 `grow`、画布 `grow fill-y` 占满剩余空间；
  节点左对齐、加状态圆点（完成绿 / 失败红 / 跳过灰），清单第二行显示说明，
  未选中节点时给出操作提示，标题栏路径只留末尾两段。

### 构建与版本

- `VERSION` → `0.1.6`；发布包名 `ada-0.1.6-<goos>-<goarch>`。
## v0.1.5 — 2026-12-11

### 新增

- **流程编排 `workflow-helper`**：多步工作写成 `workflows/*.json`（数据，不是代码），
  一次跑完并按步骤回报。步骤三种动作：`tool`（走同一个 tools 注册表，scope/guard/审批/caps 照常）、
  `agent`（经 `ada:subagent` 委派，父会话由宿主补全）、`llm`（走同一条 `llm/request` 改写链）。
  控制字段：`when`（受限表达式：路径/比较/`&& || !`/括号，无函数调用与 I/O）、`retry`（≤5）、
  `timeoutMs`、`allowFailure`；值表替换支持「整段是 `$.步骤.字段`」的参数。
  每完成一步写检查点（`.ada/workflow/runs/<runId>.json`），失败后 `workflow_run {runId, resume:true}`
  跳过已完成步骤续跑。工具：`workflow_list` / `workflow_show` / `workflow_run`。
  已知边界：没有并行分支（jsrt 单线程、宿主工具调用同步），需要并行用 `subagent` / `background-helper`。
- **流程编排面板**（只读）：`ui/WorkflowCard.aui` 画在 `dialog.layer` 上，从插件抽屉的
  「流程编排」图标进入；数据由桌面宿主 `host.workflow.get` 读当前机器人工作区的
  `workflows/*.json` 与 `.ada/workflow/runs/*.json`，显示每条流程的步骤链与最近一次运行
  停在哪一步。面板不跑流程、不改文件——执行仍归模型的 `workflow_run`。

### 修复

- **面板点图标落进「插件列表」**：`dialog.layer` 型插件靠宿主发 `open` 事件打开，
  而 `openByEvent` 表里只登记了 MCP 与定时任务，点「流程编排」走的是「随对话出现」分支
  （进插件列表并高亮），看起来就是「界面没出现」。已登记并补了回归用例。

### 构建与版本

- `VERSION` → `0.1.5`；发布包名 `ada-0.1.5-<goos>-<goarch>`。
## v0.1.4 — 2026-12-11

### ⚠️ 数据布局变更（会自动迁移）

- **机器人 / 项目组的「家目录」与工作区解绑**。此前 `ADA_WORKSPACE` 既是 agent 的 cwd，
  也是 `ada:fs` 的虚拟根，而技能 / 记忆 / MCP / 任务清单 / 定时任务全按这个根定位：
  换项目就丢家当、同目录的多个机器人共用 memory/tasks/schedules、删项目目录等于删记忆。
  现在分成两个目录——**项目目录**（按路径，归用户，cwd 与 `/workspace`）与
  **家目录**（按 id，归 ada，默认 `<配置目录>/ada_chat/home`，可在常规设置里改）：
  `bots/<id>/{skills,data/{memory,mcp,tasks,schedules}.json,plugins}`、
  `teams/<id>/{skills,memory.json,MEMORY.md,mcp.json,plugins,tasks,copies}`。
  项目目录只保留「项目自带」的 `.ada/skills`、`.ada/plugins`。
  技能作用域变为 `global / bot / team / workspace / plugin`（占位符新增 `${TEAM_PATH}`、
  删除 `${WORKSPACE_BOT_PATH}`）；`.adabot` 包升 v2（= 整棵家目录，v1 包仍可读）。
  启动时一次性把旧 `<项目目录>/.ada` 搬进家目录（只搬不复制、不抢共用目录的共享清单），
  完成后弹一次 toast。**这是静默搬家、不保留副本、无回滚**（见 `ada_chat/docs/bot-home.md` §6）。
  连带删掉了三条历史补丁：团队固定停用 task/schedule、`bot-skills` 的「根 + id」两层推导、
  任务副本里的技能复制与记忆物化（`team_copy` 少 40 行）。

### 新增

- **项目组导出 / 导入**：包格式 `ada-chat-team/v1`、扩展名 `.adateam`，与机器人包共用
  zip + 清单机制。包内只放「组自己」的东西（组技能、`memory.json` / `MEMORY.md` / `mcp.json`、
  组插件）；**不**放成员机器人、MCP token、`tasks/` 与 `copies/`、项目目录路径与组 id。
  导入会在机器人根目录下新建项目目录 + 空组，重名自动加序号，失败回滚。
- **项目组可指定自己的家目录**（`Team.Home`，留空 = `<数据目录>/teams/<id>`）；
  若两个组指向同一目录会拒绝（会互相踩记忆）。团队对话框把「基准工作区」正名为
  「项目目录（基准工作区）」，旁边新增「组家目录」。
- **常规设置里能看见并设置「数据目录」**（`Prefs.HomeRoot`），机器人行 tooltip 显示家目录；
  目录选择按钮文案按字段名生成（「选择数据目录」/「选择机器人根目录」）。
- **侧栏变成一棵树**：项目组 → 组员机器人 → 组员会话，组行可收起/展开；未入组的机器人在
  「未分组」段。顺带修掉「删机器人不从项目组摘成员」的脏记录——删除时摘成员、leader 顺延、
  撤销回到移除前的角色。
- **提问支持多选**：`Question.Multiple` + `ItemAnswer.OptionIDs`（`OptionID` 永远等于第一项，
  只填 `OptionID` 的通道照样合法）；单选题目收到多项明确拒绝，不静默截断。
  `ask_user` 的 `question` / `questions[]` 都接受 `multiple`；回答文案列出全部选中项，
  并带上用户额外写的补充说明。

### 优化

- **计划注入改到请求末尾**（`core/agent-loop` 把最新计划追加到渲染结果末尾），
  `core/retrospect` 的回顾召回从 `insertSystemSection` 换成 `appendSystemSection`。
  加上 v0.1.3 的时间 / 记忆 / 后台结果，现在「每轮都可能变」的内容全部落在请求尾部，
  前缀缓存只废掉自己之后的一小段；新增 `cache_prefix_test` 守住这条前提。
- **内核监听器超时默认 200ms → 2s、上限 2s → 10s**。`llm/request` 的 waterfall 监听器要读盘
  （技能清单重扫、记忆召回、工具索引、上下文注入），200ms 在并发 + 磁盘忙时会被判超时，
  整轮请求失败再被 `llm-retry` 重试两次后放弃。失败仍 fail-closed。
- **「无进展中断」默认 2 分钟 → 10 分钟**，常规设置可调 1–60；单轮总时长上限 30 → 60 分钟。
  长任务（构建、安装、遍历大目录）几分钟没有事件是正常的，不该被杀。
- **随包技能 `skills/ada-context-injection`**：讲清上下文注入的三种落点与缓存影响；
  `shipped_skills_test` 守住「应随包的技能清单、头部字段、正文大小」。

### 修复（解绑带来的迁移问题，评审逐条确认）

- 团队成员的个人记忆升级后消失（旧 `<组项目>/.ada/team/memory/private-<id>.json` 不再被读）
  → 分发到各自家目录，目标已有就按记录 id / `updatedAt` 合并，不覆盖。
- 组共享 MCP 没迁移（旧 `<组项目>/.ada/mcp.json`）→ 搬到 `<teamHome>/mcp.json`。
- copy 任务丢失「项目自带技能」（`.ada/skills` 被整个排除又没显式复制）→ 恢复复制。
- 组家目录曾被当成 fs 可写白名单（等于把 `memory.json`、`tasks/`、`copies/` 全开给模型）
  → 读 / 写白名单拆开，MCP 目录两边都不进。
- `scheduleInfo` 在插件 JS 线程直接读 App（与 UI 线程写 Prefs 竞争）→ 包进 `onUI`，
  界面线程忙时给「宿主界面线程繁忙」而不是误报「还没有家目录」。
- 迁移的「独占目录」判定用字符串相等，Windows 上 `c:\work` 与 `C:\work` 会被当成两个目录
  → 改用 `samePath`（`Clean` + `EqualFold`）。
- CLI（无桌面宿主）的 `${BOT_PATH}` 装载失败 → Bot 作用域兜底回 `<项目>/.ada/bot-skills`；
  Team 没有实体时保持为空并点名报错。

### 构建与版本

- `VERSION` → `0.1.4`；发布包名 `ada-0.1.4-<goos>-<goarch>`。

## v0.1.3 — 2026-12-10

### 新增

- **工具两层暴露**：常用 20 个工具直接给 JSON Schema，其余工具只进一条「【工具索引】」
  （工具名 + 一行说明），模型用 `tool_find(query, verbose)` 看参数、`tool_exec(name, args)`
  按需调用。发布 preset 实测工具 schema 由 13.8 KB 降到 4.6 KB，每次请求省约 6.5–7 KB。
  两层都由 preset 数据决定（`agent-loop.toolsCompact`/`toolsExpose` +
  `tool-helper.autoInject`/`expose`/`exposeAll`），不是代码分支；
  `tool_find`/`tool_exec` 在注册表里存在时自动暴露，漏配不会把工具锁死。
  裁剪只发生在 schema 层，`tool_exec` 内层调用仍走同一注册表（scope / guard / 审批 /
  超时 / caps 照常生效）。
- **`team_create`**：agent 可以自己建项目组，不必回头让用户手动建。`leader` 只能是调用方
  自己（身份取自会话绑定，不接受客户端传入）；一个机器人只能在一个组；工作区必须是绝对
  路径，目录不存在时默认报错、显式 `createWorkspace` 才创建。宿主侧经 `team.create` 落地。
- **技能路径四个占位符**：`${GLOBAL_PATH}` / `${WORKSPACE_PATH}` / `${BOT_PATH}` /
  `${WORKSPACE_BOT_PATH}`，宿主在装配期展开，默认全部落在 `.ada` 下；拼错占位符会点名拒绝；
  旧位置 `<工作区>/skills` 仍作兼容装载。`fs-local` 新增独立的可写白名单 `WriteRoots`
  （ADR 0032），技能写入不再走虚拟根。插件自带技能改为 `references/` 分级加载，
  `plugin-helper` 随包带一份 `plugin-authoring` 技能。
- **插件面板**：用户菜单只留原生功能（Agent / 供应商 / 常规设置 / 运行日志 / 明暗切换），
  插件按图标进左侧抽屉，按形态进入（`page.main` / `drawer.right` / `dialog.layer` / 随对话）。
  新增 `host.EventOpen` 与 `Host.Open(id)`。
- **输入框粘贴图片**：剪贴板只有位图时挂成待发送附件，图片可点开看大图；
  顺带修好「添加图片」按钮（附件只落盘不入列的根因）。
- **待发送队列**改成输入框上方的浮动层，不再撑高输入卡片挤小对话区；
  顺带修好自「槽位改为浮动层」起从未赋值的 `composerCardH`，`composer.above.*`
  槽位终于真的浮在卡片上方。

### 优化（提示词缓存）

- 提示词缓存是**前缀缓存**：命中长度 = 第 0 个 token 到第一个不同 token。此前时间、
  记忆召回、后台结果都在历史对话之前（时间甚至并进第一条 system），任何一处变化都会让
  整段 system、技能清单、工具索引与全部历史对话重算。现在三者一律追加到请求最末尾：
  `time-inject`（优先级 50 → 250、改为后序注入、新增 `position: "tail"|"inline"`）、
  `memory-helper` 记忆召回、`background-helper` 后台结果。`ada:prompt` 新增
  `appendSystemSection`（同名段原位替换、位置不漂移），与 `insertSystemSection` 分工：
  稳定内容靠前、易变内容靠后。`TestVolatileInjectionsSitAtTail` 把缓存前提变成回归测试。
- 实测一轮 36 次模型调用：29 步命中 99%+（额外损耗只有 64-token 块对齐的几十 token），
  整轮命中 71%，上限 93.6%（首调必不命中 + 新增工具结果）。剩余缺口来自模型网关按请求
  换后端（前缀缓存按后端分片），不是注入位置。

### 修复

- **`run_shell` 中文乱码**：Windows 子进程（`cmd.exe` 内建命令）按控制台代码页写管道，
  中文系统上是 GBK，字节过 JSON 边界被替换成 `���`。`shell-local` 在读这一侧归一：
  `utf8.Valid` 直接返回，否则按 ANSI / OEM 两种代码页解码取可疑字符更少的一份
  （`MultiByteToWideChar` 走 syscall，不引入第三方依赖）。`Run` 与 `Stream` 都接上。
- **`plugin_preset`** 三个真 bug：Windows 绝对路径被拼成 `/workspace/C:/…`；
  工作区外 preset 抛 fs 底层错误（现在给「必须在工作区内，复制过来再改」）；
  `enable` / `disable` 只改 `disable` 黑名单，对用 `enable` 白名单的 preset 是空操作
  （现在按 preset 实际用的那张表改，只写回动过的那张）。
- **工具行参数平铺**在工具名后面（`command`/`path`/`pattern` 等主参数优先，其余按字段名
  平铺最多三个，超宽收成省略号）；补上 mygo 缺的 `Shrink(1)`，长参数不再把「已完成」挤出可视区。

### 构建与版本

- `VERSION` → `0.1.3`；发布包名 `ada-0.1.3-<goos>-<goarch>`，`ada version` 与桌面「设置」
  页显示同一个值。

## v0.1.2 — 2026-12-09

### ⚠️ 破坏性变更

- **移除 `host_read_file` / `host_write_file`**（`plugins/tool/host-helper` 整插件退场）：
  这两个工具让宿主替模型读写「宿主视角」的绝对路径，与本机 `text-helper`（`ada:fs` +
  fs 策略）重复，而且在只读工作区与任务副本里语义容易被误解（虚拟根与宿主路径是两套东西）。
  依赖它们的能力改用 `read_file` / `write_file`（走 fs seam，边界与审批照常生效）。
  `seam/host` 契约保留：`bot-helper` / `team-helper` 仍消费 `ada:host.invoke`。

### 其他

- `examples/rpc` 与发布包 `rpc-release` 不再启用 `host-helper`；文档删除
  `tool-host-helper.md`，`AGENTS.md` 索引与 `packaging.md` 同步，
  `rpc-control-layers.md` 的历史行标注为已删除。

## v0.1.1 — 2026-12-09

### 新增

- **技能的四个作用域**：`global` / `bot` / `workspace` / `plugin`，技能 id 一律带作用域前缀
  （`workspace/mcp-tool-dev` 这类），同名技能可以在不同作用域并存。
  `skill_list` / `skill_show` 每次调用都重扫磁盘，新建或删除的技能立刻可见。
- **机器人私有技能**：落点是 `<工作区>/.ada/bot-skills/<机器人 id>/`，只对那个机器人生效；
  项目组成员共享基准工作区时，「给他建技能」不再等于「给项目组建技能」。
  `skill_scaffold` 新增 `scope=workspace|bot` 与 `bot=<目标机器人 id>`，
  leader 可以直接替成员建；桌面技能面板与 agent 工具写同一份目录，
  任务副本与机器人包也会带上这份私有技能。
- **运行日志**：宿主日志与每个机器人进程的 stderr 落到 `<配置目录>/logs/`
  （`ada_chat.log`、`bot-<id>.log`，超 8 MiB 滚动保留 3 份）；左下角用户区菜单的
  「运行日志」面板可以选文件、看最近 200 行（2 秒自动刷新）、打开日志目录或清空。
  宿主的进程生命周期（启动/退出/重启/熔断）也记进宿主日志。
- **`ada version`**：打印版本与提交，例如 `ada 0.1.1(提交 abc1234)(windows/amd64)`；
  桌面「设置」页底部显示 `A哒 0.1.1`。

### 修复

- **`ada:fs` 的 Windows 绝对路径**：桥接层把所有不以 `/` 开头的路径都拼成
  `/workspace/…`，于是 `C:\…` 变成 `/workspace/C:\…` 被 provider 判为非法；
  `fs-local` 的只读白名单（技能作用域目录）在 `list` / `search` 上整条失效。
- **技能清单的装配期快照**：进程启动后新建的技能在重启前看不到；
  `skill_scaffold` 的「立刻能看到」当时是假的。现在按作用域目录实时重扫。
- **`fs-local` 白名单目录不存在时误报 `EDENIED`**：`secureTarget` 把「根不存在」
  当成「父目录指向根外」，空作用域每次扫描都会吐一条吓人的噪音。
- **技能列表不打印读不到的宿主路径**：`global` / `plugin` 作用域只给 id，
  避免模型顺着绝对路径去 `ada:fs` 里撞沙箱。
- **桌面技能面板读到的工作区不一致**：面板按 `bin.Workspace` 扫技能、
  刷新却按 `EffectiveWorkspace` 失效缓存，项目组成员会看到旧清单。

### 构建与版本

- 仓库根新增 `VERSION` 文件（当前 `0.1.1`）；`scripts/build.ps1` 与
  `scripts/package.ps1` 默认读它，经 `-ldflags -X` 注入二进制与桌面程序，
  包名随之变成 `ada-0.1.1-<goos>-<goarch>`。不传版本且没有 `VERSION` 时仍是 `dev-<commit>`。
- 插件版本与产品版本分开：本次只升确实改了行为的 `fs-local`、`skill-helper` 到 `0.1.1`，
  其余插件保持 `0.1.0`（`platform/catalog` 里单列版本，一致性测试仍由它守住）。
