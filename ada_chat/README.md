# A哒

一个原生桌面聊天窗口——没有 webview、没有 HTML、没有 JavaScript。窗口、机器人侧栏和对话区都用纯 Go
配合 [MyGo](https://github.com/egoist/mygo) 绘制，视觉来自
[Lobe MyGo](https://mygo.lobehub.com) 的组件与 token。

ada_chat 是**宿主/桌面壳**：它管理「工作区 → 进程实例」、机器人、对话和进程生命周期；
真正的 agent 运行在外部进程里，通过自研 RPC(ADR 0026)通讯：`{"v":1,"id","m","p"}` 帧、
`seamerr` 字符串错误码、事件直传 `control.Update`。旧协议适配层已删除，协议唯一。

启动时没有预置对话或固定回答，需要配置一个外部 agent(`ada rpc`，唯一入口)。

> 职责边界：ada_chat 管进程/UX/桌面持久化，ada_go 管 agent 执行/工作区策略/安全强制；
> 功能状态以仓库根 `docs/feature-inventory.md` 为准，变更以根 CHANGELOG 为准。

## 运行

```powershell
# 1. 构建 ada_go 的控制入口
Push-Location ..\ada_go
go build -o bin\ada.exe .\cmd\ada
Pop-Location

# 2. 启动 ada_chat，在设置里配置 Agent 与模型供应商
go run ./cmd/ada_chat
```

开发模式（`mygo dev` / `go run`）下 ada_chat 的可执行文件在临时目录，
`computer_use`（计算机操作）与 `ada_pty`（终端）两个独立进程不在同目录，
需先构建到 `ada_chat/bin/`（`build.bat` 会一并构建三者），宿主按
同目录 → `bin/` → 工作目录 → `../plugins/<源码目录>/` 顺序查找：

```powershell
go -C ..\plugins\computer_use build -o ..\..\ada_chat\bin\computer_use.exe .\cmd\computer_use
go -C ..\plugins\ada_kako build -o ..\..\ada_chat\bin\ada_pty.exe .\cmd\ada_pty
mygo dev
```

也可用 `ADA_COMPUTER_USE_EXE` / `ADA_PTY_EXE` 环境变量直接指定路径；
找不到时启动日志会列出已查找路径与上述构建命令。

Agent 设置里填：

- `Agent 路径`：`ada.exe`；
- `Agent preset`：agent 用的 `*.preset.json`（例如 `examples/rpc/rpc.preset.json`）。

发布包自带同版本的 `bin/ada.exe` 与 `presets/rpc-release.preset.json`：如果配置里仍是
旧 `ada-X.Y.Z-*` 发布包的路径且随包版本更新，启动时会把运行时和同包 preset 一起切到
当前包（任意自定义路径、`ADA_BOT_RUNTIME` / `ADA_GO_AGENT_PRESET` 覆盖不动）。

ada_chat 以 `rpc --preset <preset>` 启动它；`ADA_BOT_RUNTIME_ARGS` 可覆盖整组参数（
JSON 字符串数组）。桌面侧的传输层抽象成 `engine` 接口（`internal/bot/engine.go`），
目前只有自研 RPC 一个实现。

机器人的**临时文件**只能放在当前工作区的 `.ada_tmp/`：独立机器人用自己目录里的
`.ada_tmp`，项目组 `copy` 任务用任务副本里的 `.ada_tmp`。文件工具走虚拟路径
`/tmp/...`（映射到该目录）；进程和子命令的 `TEMP`/`TMP`/`TMPDIR` 也被锁到这里，
不能由机器人自己的环境变量或命令级 env 改走。详见 [docs/temp-files.md](docs/temp-files.md)。

左侧栏参考桌面工作区:顶部只保留「机器人」标题与全部收起、搜索、导入、添加图标;机器人行只显示
名称与状态点,工作目录、模型、思考等级与等待/保活信息进 tooltip;会话行只保留标题与
时间/未读/生成状态,预览、完整目录与运行态进 tooltip;新建会话、编辑、启停、归档、
移除等操作都走右键菜单。每次打开左侧栏都保持**全部收起**:项目组只留组行、机器人只留
机器人行;页头的「全部收起」按钮可随时把已展开的组员和会话一并收回。点开项目组的
「展开组员」和机器人行的「展开会话」后,机器人下只露最近 3 条会话,其余折叠为
「展开其余 N 个会话」;箭头或右键「收起会话」可以把整组会话收起,只留机器人行。

## 托盘菜单

`mygo.NewTray` 创建托盘图标；Windows/macOS 上左键、右键都打开 **MyGo 自绘的 Flyout 面板**
（`cmd/ada_chat/tray_panel.go`，用 `mui` 原生 UI 画，不使用系统原生菜单）。面板顶部是
A哒 与版本，下面有「显示主窗口 / 隐藏到托盘 / 新建对话」、最近对话（当前项是已选中的
radio；最多 6 条）和「退出」；支持 ↑/↓ 选行（跳过分隔与禁用项、到头回绕）、Enter 执行、
Esc/点别处/再点托盘图标关闭。Linux 的 AppIndicator 只显示原生菜单，宿主用同一份行数据
构建它，避免两处文案与选中态不一致。

点窗口的关闭按钮或 Alt+F4 会把窗口**隐藏到托盘**，进程、后台回答、定时任务和插件继续运行；
真正退出用面板的「退出」（或 App.Quit）。托盘创建失败时只记日志，关闭窗口仍直接退出。
`ADA_CHAT_TRAY_PANEL=<png>` 可在启动后自动打开面板、截图并退出；设为 `-` 则留下打开的面板
便于手动操作。细节见 [docs/tray.md](docs/tray.md)。

## 项目组

侧栏「项目组」把已有机器人分成一个小队：一个 leader、若干成员，共享同一份基准工作区、
技能、MCP 配置、插件和团队记忆。用户只和 leader 对话：leader 的职责边界只有需求/问题
分析、登记、分配、监控执行、纠偏和验收汇总，**不亲自写代码、代跑测试或替成员完成任务**。
leader 由内置 `leader-responsibilities` 技能明确职责与禁区（任意机器人在成为 leader 时都会装上这份技能）。
leader 分析后用 `team_item_add` 登记需求/问题，再用 `team_assign` 的 `itemId` 关联登记项，
并把 `to` 填成 `team_info` 返回的成员**数字 botId**（不能用名字）派给成员；任务默认在项目副本里执行，
结束按基线应用，冲突显式保留。

- 可以先建空组、再建组员：团队页里「创建组员」直接新建机器人并加入本组，第一个组员
  自动成为 leader；成员的工作目录固定为项目组基准工作区；
- 侧栏里组员的机器人显示在**项目组下面**（组 → 组员 → 会话一棵树），组行右侧的
  chevron 可以收起/展开组员；通过团队指派产生的**任务会话也挂在执行成员名下**，
  点开可回看过程（输入框仍显示「托管任务会话」只读提示）；没进组的机器人在单独
  一段（有项目组时带「未分组」小标题）；
- **点击项目组行在右侧主区打开团队汇总界面**（不弹窗；侧栏仍可切换会话，概览 /
  共享记忆 / 任务 / 需求 / 问题），不再直接切进 leader 会话；页头的「打开 leader
  会话」按钮和「返回对话」仍可进出；
- 右键项目组：团队概览、任务板、创建组员、打开 leader 会话、编辑、**导出项目组**、删除；
  「项目组」标题右侧的 ⤒ 图标导入 `.adateam` 项目组包（资料、组技能、团队记忆、组插件；
  成员与 MCP 不进包，导入后是新空组，成员自己入组）；
- leader 会话头部：团队页与任务板入口；
- **leader 监控与纠偏**：宿主后台监听（[team-leader-watch.md](docs/team-leader-watch.md)）会定期
  扫描运行中任务并推送停滞/纠偏无效提醒；leader 仍用 `team_tasks` / `team_progress(taskId)` 看运行中任务的最新
  正文、最近工具、耗时与空闲时长；发现任务偏离原说明/验收/写集边界，立即用
  `team_steer(taskId, level=hint|warning, message=...)` 向该任务当前回合注入提示或正式
  警告（只有 leader、只能对 running 任务）；提醒后仍不纠正，再次 `warning` 或取消重派并
  登记 issue。注入会在任务会话里显示「上下文注入 · leader 提示/警告」并记入
  `SteerCount`/`LastSteerAt`；当前页右上角的「leader 监听」浮窗显示它是否开启、
  正在监听几个任务；
- **leader 监听设置**：常规设置里有独立的「leader 监听」页，可改启用开关、无活动提醒、
  长任务提醒、同一任务冷却、每任务每小时提醒上限。保存后立即重启监听循环，无需重启应用；
  默认阈值仍是 3 / 20 / 10 分钟、每任务每小时 6 条。**配额按任务独立计算**：多个下属
  各自有一份额度，一个任务用满不会挡掉其它任务的提醒。要近似每 5 分钟提醒一次可设长任务 5、
  冷却 5、每任务每小时上限 12，并把无活动提醒调大。环境变量显式设置的单项仍优先。
- 任务会话默认只读，结果与冲突可在任务板查看；
- **任务可接续原有会话**：`team_assign` 新增可选 `reuseSessionId`，模型从 `team_info` 的
  「可复用会话」里挑选目标成员最近未归档、当前空闲的会话；省略则仍新开托管任务会话。
  有连续上下文的跟进任务可复用，独立任务默认新开；同一会话同时只允许一个未结束任务。
- **回顾与监听状态浮窗**：见 [docs/status-panels.md](docs/status-panels.md)。对话页右上角
  `review-panel` 用运行中机器人的真实能力清单显示「已开启/未启用/等待连接」及最近一次
  回顾结果；`team-watch-panel` 显示「运行中 · 监听 N 个任务/待命/已关闭」及 leader、扫描
  周期、每任务配额与累计提醒次数。两张卡都默认收起，数据分别来自 `host.review.get` / `host.watch.get`；
- **需求/问题登记簿**：项目组概览新增「需求」「问题」两页，列出 leader/成员登记的条目
  （标题、说明、优先级、状态、登记人与关联任务），可在页内开始处理、完成、关闭或重新
  打开；leader 不先登记就不能派单（`team_assign` 的 `itemId` 必填），详见
  [docs/team-items.md](docs/team-items.md)；
- 团队记忆和个人记忆都走宿主统一记忆服务 `memory.Store`：团队是 `team:<id>` 作用域，
  个人是 `bot:<id>` 作用域；团队页 `team_memory_*` 与用户菜单「记忆」页读写同一份快照。
  旧 `<teamHome>/memory.json` / `MEMORY.md` 只在升级时一次性导入，运行期不再读写；
- 隔离模式在项目组对话框里选：默认 `copy`（每任务一副本 + 任务级进程，排除 `.git` /
  `node_modules` / 构建目录，结束后按基线应用回基准目录，冲突不覆盖源文件）或 `shared`
  （任务直接在成员进程里跑）；`worktree` 尚未实现，fs 租约是 P1；
- 任务会话默认只读：`bot_send`、消息总线、`bot_wake` 都不会把消息投进任务会话；唯一的
  例外是 leader 的 `team_steer` 上下文注入。取消任务、移出成员、删除机器人时任务进程随之停止；
- 改项目组（工作区、路径、共享插件开关、成员）时，成员有轮次在跑就等这一轮结束再换进程；
- 项目组的「共享插件」开关决定要不要把组的插件目录交给成员进程，关掉后组的 TS 插件不再在成员
  进程里运行。

团队设计、并发与边界见 [docs/team.md](docs/team.md)。
leader 的职责边界、监控/纠偏工具和使用时机见 [docs/team-leader.md](docs/team-leader.md)。

### 角色机器人与项目组模板

新建机器人、创建组员时可以直接点「项目经理 / 研究员 / 程序员 / 测试 / 产品经理」角色卡：
填入职责提示词与权限，并在创建时把配套技能装进机器人私有技能目录。新建项目组对话框提供
「软件交付组」（五个角色）和「精简研发组」（项目经理 + 程序员 + 测试）两张一键模板：会复用
同角色且未入组的机器人，缺少的自动创建，项目经理为 leader。模型侧 `bot_template_list` /
`bot_add(template=...)` 也会使用这些内置角色。详见
[docs/role-templates.md](docs/role-templates.md)。

新建/编辑机器人和新建/编辑项目组共用同一套 **880px 设置风格弹窗**：标题、关闭与
底部「取消 / 创建（保存）」动作一致；每个字段都是常规设置同款的字段行——左边标题 +
常驻说明，右边控件列，行底 1px 分隔线，不再在标题旁堆问号提示图标。机器人弹窗左栏
用和设置页相同的无灰底 `ui.Sidebar`（基本 / 提示词 / 环境变量），三页固定同一高度；角色模板区、
项目组模板区也共用「标题 + 描述 + 1px 分隔线」的样式。提示词页的「系统提示词」标题与
说明移到整宽文本域上方，不画两栏字段行的底部线。机器人预览下的提示和编辑时的重启说明
直接可见。

生成中的对话可以插入上下文：排队消息右侧的「插入」或输入框上方的「插入上下文」会把内容
通过 RPC `session.inject` 追加到当前回合，agent 在下一步读取，并显示为
「上下文注入 · 来源」过程行（与工具/思考行同样对齐）；点过程行可展开/收起，
注入的正文默认收起、点开即读，不需要等这一轮结束再发。

插入只有一条入口：宿主的 `App.InsertContext(sessionID, text, source)`。对话框、排队消息、
机器人互发都走它，后续新增的入口（UI 插件、自动化）也应走它，聊天里才会统一显示成
「上下文注入 · source」行。UI 插件调用
`ctx.api.callAsync('host', 'context.insert', { sessionId, text, source })`（清单 `capabilities`
里声明 `host.context.insert`），`sessionId` 为 0 表示当前会话；没有生成中的回合时返回错误，
由调用方决定退回排队还是提示用户。

设置是主区里的两页：**常规设置（含 Agent）**与**供应商管理**。入口在**左下角用户区的
Popover**（点用户名弹出），标题栏的齿轮直接打开「设置（常规）」；Agent 不再单列菜单或弹窗。

窗口标题栏：Windows 使用无边框窗口（Frameless）并自绘最小化、最大化/还原、关闭按钮，
按钮颜色跟随明暗主题；这同时避开了 Windows 10 聚焦时那圈系统白色非客户区边框。
macOS/Linux 仍使用隐藏系统标题栏（TitleBarHidden），保留系统自己的窗口按钮。
Windows 的自绘最大化按钮不提供 Windows 11 的 Snap Layouts 悬浮面板；窗口拖动与
双击标题栏最大化/还原仍可用。

- **Agent**（常规设置 → Agent）：`Agent 路径`（`ada`）与
  `Agent preset`（agent preset），路径都可以直接输入或打开文件选择器；
- **记忆**（Popover → 记忆）：统一记忆的查看页——按作用域/关键词筛选、看统计与正文、删除单条；
  数据直接读宿主 `memory.Store`，所有会话共享；选「项目组」作用域可看团队记忆。
- **常规设置**（Popover → 常规设置）：**左栏大项 + 右栏明细**——个人资料 / Agent / 机器人 / 环境 /
  技能自检 / leader 监听 / 外观与输入 / 其他（有插件贡献 settings.tab 时多一项「插件设置」）。
  「机器人」页含数据目录、机器人根目录、无进展中断；「环境」页可检测和手动设置 PowerShell、
  Node、Python 等命令的绝对路径；「个人资料」页含显示名称；「外观与输入」页含明暗主题、主色调（墨黑/靛蓝/紫罗兰/青碧/松绿/琥珀/玫红）与 Enter 发送。
  数据目录（家目录根）默认 `配置目录/ada_chat/home`，可改到别的盘；机器人根目录决定导入机器人时
  新建项目目录的位置；无进展中断默认 10 分钟（1–60）。环境项细节见
  [docs/env-paths.md](docs/env-paths.md)。
- **供应商**（Popover → 供应商）：**主区独立 page**（不是弹窗，侧栏仍可用，页头只有「取消 / 保存」），
  和常规设置一样的**搜索型两栏**：左栏顶部是「搜索供应商」（可按名称、类型、模型 ID 过滤，
  搜索自动切到第一个结果；无结果有空态，Esc 先清词再退出），下面是带图标、无灰底的供应商导航，
  搜索框右侧的 `+` 添加供应商；右栏顶部是当前供应商名称与常驻说明，下面分两页签：
  - **供应商信息**：名称、类型（跟随 preset / OpenAI 兼容 / Replay）、Endpoint、API Key，
    以及「默认供应商」「移除供应商」；每行都是常规设置同款的字段行——标题与说明常驻在左，
    控件在右，行底 1px 细分隔线；
  - **模型列表**：每个供应商维护自己的模型，点星标选当前模型；模型行也沿用同一套字段行，
    显示 **上下文长度、最大输出、摘要阈值（%）、思考级别** 的常驻说明。点「添加模型」/
    「编辑模型」打开 560px 弹窗：同样用两栏字段行，编辑带出已有参数；底部是「取消编辑 /
    保存模型」，校验失败时弹窗不关闭。弹窗内保存只写入当前供应商草稿，点页头「保存」才会
    写入配置；取消、Esc 或点遮罩只关弹窗，不会退出供应商页。思考级别用动态 tag，默认
    `low`/`medium`/`high`，也可以在新标签输入框里写别的标签；
  - 保存时把列表写回 `config.json`，并把当前供应商快照同步回旧的单供应商字段（agent 进程仍只认这套）；
  - 删除供应商/模型都有二次确认弹窗；思考级别标签可点 × 移除，也能在「添加标签」里新增；
  - 模型参数（上下文长度/最大输出/摘要阈值/思考级别）随 config.json 持久化；外层「保存」会先提交正在编辑的模型，不会丢参数；
  - 供应商/模型是进程级配置：保存后新启动的机器人进程才使用，已运行进程不受影响；
- **明暗切换**（Popover → 明暗切换）：在浅色/深色之间切换并写入 config.json（	heme）；
  常规设置里还可以选「跟随系统 / 浅色 / 深色」。
- **插件列表**（侧栏底部「插件」→ 抽屉底部「插件列表」）：整页，分两组列出**桌面端已装载的 UI 插件**
  （ID、版本、槽位、能力白名单）与**当前机器人进程报告的 agent 插件**（工具/策略/执行层，
  来自 RPC `hello`）；数据随插件宿主与机器人能力实时读取，不缓存。
  启停点击会立即把结果写入配置：磁盘 UI 插件在同一帧重新装载或卸载；重载失败则恢复停用状态、
  保留列表行并提示原因。内置插件无法运行期卸载，仍提示需要重启窗口后生效。

**原生与插件分开**：用户菜单里只有应用自带的东西（供应商 / 常规设置 / 运行日志 / 记忆 /
明暗切换）；插件一律在**侧栏底部、用户区上方的「插件」按钮**里。点它从左侧滑出一个抽屉，
每个插件一块图标（颜色由名字决定，同一个插件永远同一块色），名字在图标下方；
底部的「插件列表」进整页管理（槽位、能力、启停、机器人侧插件）。

点图标按插件形态进入：有 `page.main` 的接管主区，有 `window.main` 的打开独立原生窗口，
有 `drawer.right` 的从右侧滑出；
面板自绘在 `dialog.layer` 上的（MCP 管理、定时任务）由宿主发一次 `open` 事件让它自己弹；
随对话出现的（任务面板、用量统计、任务进度…）没有可打开的一页，于是进插件列表并高亮那一行。
`plugin.SlotSidebarItem` 的贡献也收在抽屉里，不再混进机器人 / 会话列表。
常规设置与供应商管理都是主区整页：常规设置的「保存」统一校验并保存所有设置（含 Agent
路径与 preset）；供应商页头的「保存」走自己的整组校验，「取消」丢弃草稿。两个页面互斥，
切会话或其他整页时会关闭当前页。

### 机器人协作

桌面宿主向 agent 声明 `bot` 扩展；启用 `bot-helper` 后，机器人可以用 `bot_list`
查看工作台上的机器人，用 `bot_send` 以**当前机器人**的身份给另一个机器人发消息，
再用 `bot_read` 查看对方最近的回复。发送方由控制连接绑定决定，模型只能选目标；
目标正在生成时消息进入它的待发送队列。`bot_send` 可用 `newSession` 新建一条独立会话。

`bot_add` 让机器人自己新建一个机器人：名字必填，工作目录默认落在发起方的工作目录
（显式传目录时必须是绝对路径，否则拒绝），
权限默认「工作区修改」；新机器人的权限**不能高于发起方**，所以模型不能借新建机器人
绕过自己的沙箱档位。名字不能与已有机器人重名（`bot_send` / `bot_read` 用名字寻址），
工作台里的机器人数量上限 20（只约束 agent 新建，用户手动添加不受限）。新机器人会立刻
启动：同工作目录且同模型、权限、环境时与发起方共享进程，否则另起一个。带 `team`（项目组
名字）时在组里建，工作目录固定为组的基准工作区、不能再指定；**只有该组的 leader 能这样建**
（普通成员和组外机器人会被拒绝，空组的第一名成员由用户在界面里创建）。

`bot_update` 让机器人修改另一个机器人：`to` 是目标 id 或唯一名字，名称、介绍、提示词、
工作目录、权限、模型都是可选项，**只改传了的字段**（空串表示清空介绍/提示词/模型）。
权限同样**不能高于发起方**；不能改自己的进程级配置（工作目录/权限/模型），那会重启承载
当前这一轮回答的进程；名字不能与其它机器人重名。工作目录/权限/模型真的变了才会重启目标
机器人的进程，名称与介绍立即生效、系统提示词等进程级配置在它下次启动时生效。

`bot_send` 的 `await: true` 是**等待唤醒**：A 把任务交给 B 后可以先结束这一轮，
B 完成（或失败、被停止）时宿主把结果摘要送回 A 的会话并开始一轮，A 的侧栏行显示
「等待唤醒 · B」。`bot_wake` 是**主动唤醒**：B 随时把消息送进 A 的会话并开始一轮。
等待最多 30 分钟，超时会唤醒 A 说明超时；同一会话对同一目标只允许一条等待，
不能互相等待。细节见 [docs/bot-wake.md](docs/bot-wake.md)。

启用 `bus-helper` 后，机器人还可以用**消息总线**解耦协作：`bus_send` 给另一个机器人发消息
（复用已总线化的 `bot_send`，保留 `newSession`/`await`），`bus_publish` 把事件发布到主题，
`bus_subscribe` 订阅别人的事件（默认 `pull`，在下一次模型请求末尾以「消息总线」段注入，
不额外开一轮；`digest` 与 `pull` 同队列、宿主 5 秒窗口后合并投递；`auto` 才立刻开轮，
有频率上限），`bus_list` 看订阅与限额。主题、`sys/*` 宿主事件、私有 `inbox` 与 ACL 见
[docs/message-bus.md](docs/message-bus.md)。

保存时会校验运行时/preset 文件、Endpoint 格式，并写入
`os.UserConfigDir()/ada_chat/config.json`（Windows 为 `%AppData%\ada_chat\config.json`），
下次启动自动加载。保存过的设置优先；对应项留空时回落到环境变量：

`ADA_BOT_RUNTIME` / `ADA_GO_AGENT_PRESET` / `ADA_LLM_PROVIDER` / `ADA_LLM_ENDPOINT` / `ADA_LLM_MODEL`。

机器人与对话另行保存在同目录的 `state.json`：添加/编辑机器人、发送消息、一轮结束、
改名/删除对话以及关窗时都会原子写入；下次启动自动恢复侧栏机器人、对话与消息（含工具卡片）。
每次覆盖前会把上一版写成 `state.json.bak`；主文件损坏或缺失时启动会先回退到这份备份，
还会只读探测 `%LOCALAPPDATA%\ada_chat`、可执行文件旁等历史位置，找到旧状态就恢复到内存并在
下一次保存时落到当前路径。不会静默开一个空工作台，也不会把损坏内容再覆盖进备份。启动日志会
打印状态文件路径与恢复出的机器人/会话数量，重新打包后如果数据看起来丢了，先对照日志里的路径。
进程状态不落盘——恢复后的机器人是「未启动」，点机器人或发第一条消息时才起进程；
重启前还在生成的消息会标记为「回答未完成」，跑着的工具记为中断。

API Key 保存在这个本机配置文件中（文件权限 0600）；不想落盘时把它留空，改由
`ADA_LLM_API_KEY` 提供。`ADA_BOT_RUNTIME_ARGS` 仍只从环境读取。

设置影响的是**新启动的工作区进程**；已在运行的机器人不会自动重建。新增或修改的「环境」路径
会在下一次启动机器人进程时注入 PATH；要让当前机器人立即换用新 agent、供应商或环境路径，
重启应用即可（关闭时会回收所有进程）。

没有界面配置时也可以用环境变量启动：

```powershell
$env:ADA_BOT_RUNTIME = "E:\codes\go_projects\ada_work\ada_go\bin\ada.exe"
$env:ADA_GO_AGENT_PRESET = "E:\codes\go_projects\ada_work\ada_go\examples\rpc\rpc.preset.json"
$env:ADA_LLM_PROVIDER = "replay"
go run ./cmd/ada_chat
```

桌面示例 preset 的 replay 路径按机器人工作目录解析：把工作目录选为 `ada_go` 根目录，
或把 preset 里的 `examples/rpc/replay.jsonl` 改成绝对路径。

首次启动会先给一页**四步设置向导**（数据与目录 → Agent → 模型供应商 → 确认），
每步用「下一步 / 上一步」来回修改，缺 Agent preset 时不能往下走（除非用
`ADA_BOT_RUNTIME_ARGS` 起进程）；目录留空即跟随默认，不存在的默认目录会被建出来。
引导卡片宽 720px，步骤标题与说明在顶部，字段沿用常规设置同款字段行（左侧标题 +
常驻说明、右侧控件、行底 1px 分隔线），确认页摘要也使用同一套字段行。
完成只写配置，**不会自动创建测试机器人或项目组**；点「稍后再说」直接进空工作台，
以后可以在设置 → 常规设置里「重新运行设置向导」。

右键侧栏里的机器人可以「新建会话」「编辑信息」「启动/重启进程」或「移除机器人」：新建会话会立刻切过去，
并在 agent 侧拿到独立的 session（新对话不会带上旧对话的模型上下文）；改名与图标立即生效；
工作目录、**模型**或**思考等级**改动会重启该机器人的进程；名称与系统提示词来自 preset，**改了要重启进程**
（preset/供应商同样是进程级）。侧栏里**机器人是一级目录**，它下面的会话按「置顶 / 今天 / 更早 / 归档」
缩进成二级目录；每次打开时项目组/机器人全部收起，点「展开组员」「展开会话」后才列出组员与会话；
机器人行右侧的箭头可以把整组会话收起（右键菜单「收起会话 / 展开会话」同样可用），
只留机器人行；只有搜索时或没有机器人时才平铺全部会话。

「移除机器人」在菜单最后并单独分隔，先弹确认框（显示头像、名称、工作目录和会一并移除的对话数）：
确认后停掉它的进程，把机器人与它名下的对话一起从侧栏移除，当前对话被删掉时自动切到剩下的一条；
如果没有剩下的对话，对话区回到空工作台。提示里带「撤销」，撤销把机器人与对话按原位置放回，
移除前在跑的机器人会重新启动。进程实例是按「工作目录 + 模型 + 思考等级 + 权限 + 环境」共享的，
移除只摘掉这个成员——同实例里的其它机器人继续用那个进程，移除最后一个成员才会结束进程。

右键侧栏里的**会话**有「复制会话 ID」「归档 / 取消归档」「移除」：

- 复制会话 ID 把数字 ID 放进剪贴板，并在提示里显示 `s-<id>`；
- 归档的对话从「今天 / 更早」移到「归档」分组，消息与 ID 都保留；**归档分组默认收缩**，点分组标题展开；
  归档当前对话时自动切到另一条；
- 移除会先弹确认框（与对话头部菜单的「删除对话」同一套），删除后提示里带「撤销」，撤销放回原位置。

机器人对话框的内容按**三个标签页**归类，避免表单越加越长：

- **基本**：名称、工作目录、**权限**、**模型**、**思考等级**、介绍、图标（顶部保留头像/名字/目录的即时预览）；
  权限可选「仅可查看 / 工作区修改（默认）/ 完全权限」三档，**只对这个机器人生效**：
  - **仅可查看**：能读工作区内的文件与搜索（含只读的 git 查看），不能写文件；会执行命令的工具被停用；
    需要写入时弹一次审批，拒绝或超时按 fail-closed；
  - **工作区修改**：文件读写限制在工作目录与 `/tmp`（工具参数里的宿主绝对路径只要落在工作区内也可用）；
    命令只要 preset 允许就执行；
  - **完全权限**：文件、命令与网络全开，文件工具可以直接读写工作区外的宿主绝对路径（如 `E:\codes\x`），
    `git_status` / `git_diff` / `git_log` 的 `dir`（或只给一个绝对 `path`）也能把仓库指到工作区外；
    以当前用户身份运行；插件目录等极危险位置由策略层尽量拦住
    （policy-only 下命令内容不解析，不能承诺绝对拦住）。

  三档落地为 `read-only` / `workspace-write` / `danger-full-access`，随
  `ADA_BOT_PERMISSION` 注入进程；点选后保存会重启该机器人的进程。模型可以选
  「跟随供应商（<默认模型>）」或当前供应商下的某个模型，同样只对这个机器人生效；
  **思考等级**可以选「跟随模型」或某个标签（默认 `low` / `medium` / `high`，标签在「供应商」页维护），
  同样只对这个机器人生效：跟随模型时取该模型在供应商设置里的思考等级，显式选择则覆盖它；
- **提示词**：系统提示词；
- **环境变量**：每个机器人自己的环境变量（每行 变量名 + 值，可增删）。

模型的生效顺序：机器人自己的选择 > 供应商默认（全局设置）> preset 默认。机器人在「环境变量」里
显式写了 `ADA_LLM_MODEL` 时它优先级最高（高级覆盖）。模型以环境变量注入进程，所以**换模型会重启这个
机器人的进程**；同工作区的不同模型会各起一个进程，互不影响。

思考等级的生效顺序同理：机器人自己的选择 > 该模型在供应商设置里的思考等级 > 不设置（不发送）。
它随 `ADA_LLM_THINKING` 注入进程，agent 把标签原样写进模型请求的 `reasoning_effort`
（自定义标签需要端点认这个值；不支持推理参数的端点请保持「跟随模型」且不配思考等级）。
换思考等级同样会重启进程；同工作区的不同思考等级也各起一个进程。

环境变量只注入到**这个机器人**的 agent 进程：同名变量覆盖全局供应商设置，宿主保留的
`ADA_BOT_*` / `ADA_GO_AGENT_PRESET` 不能被覆盖。`App.InstanceKey = 工作目录 + 模型 + 思考等级 + 权限 + 环境指纹`——
同目录且同模型、同思考等级、同权限、同环境的机器人仍共享一个进程，否则各起一个（否则后加入的机器人会用上
前一个的 key/模型/思考等级/权限）。权限为空按「工作区修改」处理，旧状态文件不需要迁移。
值保存在本机 `state.json`（0600）；改环境变量会重启该机器人的进程。

```bat
build.bat        :: 构建 bin\ada_chat.exe；双击时结束后暂停
build.bat -q     :: 构建后直接返回
```

构建使用 MyGo 发布参数（`-trimpath`、`-tags mygo_noinspector`、GUI 子系统），产物在 `bin\ada_chat.exe`。

Windows 资源管理器里的**文件图标**来自 `cmd/ada_chat/rsrc_windows_amd64.syso`：Go 会把同目录下
匹配目标平台的 `.syso` 自动链接进 PE。换 logo 后用
`rsrc -arch amd64 -ico ..\assets\logo\ada.ico -o cmd\ada_chat\rsrc_windows_amd64.syso`
重新生成（`rsrc` 来自 `github.com/akavel/rsrc`）。窗口/任务栏图标另由 `mygo.json` 的
`resources/icon.png` 提供；两者要一起更新。

## 当前结构

```
ada_chat/
├── cmd/ada_chat/main.go        # 装配状态、工作区进程管理器、视图、窗口
├── build.bat
├── docs/bot-keepalive.md       # 机器人保活:自动重启/退避熔断/崩溃收尾(P0 已实现)
├── docs/bot-wake.md            # 等待唤醒与主动唤醒:bot_send await / bot_wake
├── docs/env-paths.md           # 环境项:检测并固定 PowerShell / Node / Python 等绝对路径
├── docs/capabilities.md        # 能力抽屉与工具/技能/插件明细、hello 明细字段
├── docs/message-bus.md         # 消息总线:订阅发布中心(P0/P1/P2 面板、UI 插件订阅、窗口 flush 已实现)
├── docs/logs.md                # 运行日志:宿主与机器人 stderr 落盘、面板查看、滚动与清理
├── docs/single-service.md      # 设计:单一服务与统一记忆(可行性、方案对比、分期与风险)
├── internal/
│   ├── app/                    # 状态与行为（只依赖标准库）
│   │   ├── app.go              # 机器人、会话、消息、偏好、事件回写
│   │   ├── bus.go              # 消息总线宿主集成:ACL、发布/订阅、投递、订阅持久化
│   │   ├── bus_events.go       # 宿主事件主题/正文/attrs 的唯一落点
│   │   ├── bot_remove.go       # 移除/撤销机器人:停进程、摘机器人与会话、保留撤销现场
│   │   ├── wake.go             # 等待唤醒/主动唤醒:登记、完成投递、超时与清理
│   │   ├── bot_ops.go          # 给 agent 的机器人列表/发消息/读取/新建/修改(bot/list、bot/send、bot/read、bot/add、bot/update)
│   │   ├── history.go          # agent 会话重建时的历史 preamble(重用 state.json 对话)
│   │   ├── todo.go             # 会话任务列表(agent 计划)与持久化
│   │   ├── capabilities.go     # agent 报告的工具/插件清单、工作区技能扫描
│   │   ├── cron.go             # 5 段 cron 解析与「下一次触发」
│   │   ├── schedules.go        # 定时任务清单(家目录 data/schedules.json)、CRUD 与调度循环
│   │   ├── tools.go            # 工具调用类型与工具状态
│   │   └── state.go            # 机器人/对话的 state.json 读写与重启后归一化

│   ├── bus/                    # 消息总线:主题匹配、订阅表、队列、限额(纯逻辑,不认会话)
│   ├── bot/                    # 工作区进程管理
│   │   ├── supervisor.go       # 工作目录 → 一个 agent 进程/一条连接
│   │   ├── engine.go           # 传输接口：自研 RPC 实现挂在 supervisor 的方法后面
│   │   ├── update_map.go       # RPC 事件映射:control.Update → 消息/思考/工具/计划/用量
│   │   ├── keeper.go           # 保活:期望运行集合、退避/熔断、崩溃后自动重启
│   │   └── bot.go              # agent 环境契约
│   ├── plugins/                # 插件宿主(ada_t):槽位、能力白名单、信任、发现根
│   │   ├── builtin.go          # 内置 UI 插件从 ada_go/plugins/<分类>/<id>/ 磁盘装载(清单与组件单一副本)
│   │   ├── todo.go             # 任务面板插件的数据侧(host.todo.get、todo 事件)
│   │   ├── review_status.go    # 回顾浮窗数据(host.review.get、review 事件)
│   │   ├── watch_status.go     # leader 监听浮窗数据(host.watch.get、watch 事件)
│   │   ├── usage.go            # 用量插件的数据侧(host.usage.get、usage 事件)
│   │   ├── mcp.go              # MCP 配置读写(家目录 mcp.json)与 host.mcp.get/save/test
│   │   └── ask.go              # 提问桥:host.ask.* 与 app.Questions 往返
│   └── ui/                     # 视图，读 app 并用 MyGo + Lobe 绘制
│       ├── sidebar.go          # 添加机器人、机器人行、对话分组
│       ├── bots.go             # 机器人图标/状态、工作目录选择、添加/编辑/移除弹窗
│       ├── chat.go             # 对话卡片、欢迎页、消息行、工具卡片
│       ├── conversation.go     # 对话标题栏 + 消息署名/只读视图的公共画法(主对话与子代理共用)
│       ├── subagent.go         # 子代理 details 解析、transcript → 消息模型
│       ├── subagent_drawer.go  # 子代理只读抽屉:复用对话标题栏与消息行
│       ├── caps.go             # 右侧能力抽屉 + 工具/技能/插件明细视图
│       ├── schedule.go         # 定时任务管理对话框(列表/新增/启停/删除)
│       ├── composer.go         # 输入框、Enter 处理、发送按钮
│       ├── dialogs.go          # 设置、重命名、删除
│       └── tools.go            # 可折叠的工具调用卡片
├── go.mod
└── README.md
```

分层：`internal/app` 不知道 MyGo 与控制协议；`internal/ui` 只读应用状态；
`internal/bot` 实现 `app.BotEngine` 并把控制事件（`control.Update`）
回写到 App；`internal/plugins` 只做界面扩展（ada_t 槽位），不装配 agent 插件；
`cmd/ada_chat` 把四者装进窗口。

## 进程与工作区模型

1. 进程实例的 key 是**规范化后的工作目录**，不是机器人 ID。
2. 同一个目录下添加第二个机器人时，`Supervisor` 只是把它加进现有实例的成员集，
   **不会启动第二个进程**；所有成员共享同一个 pid、连接和日志。
3. 新成员加入运行中的实例时立即拿到 `Running` 状态；进程失败时所有成员一起变成 `Error`。
   最后一个成员离开（或应用关闭）才关闭连接并杀掉进程。
4. 每轮 prompt 都记录 `sessionId → botID/turn`；共享进程返回的 `control.Update` 事件仍写回发起提问的那个机器人的会话。
5. 一个机器人可以有多条对话：每条对话在 agent 侧对应独立 session，
   所以「新建会话」等于开一个干净的模型上下文；同一个进程、preset、模型仍然共享。
6. 进程状态、pid 与 agent 报告的模型/工作目录会广播给该工作区的全部机器人。
7. `Supervisor.Instances()` 提供只读诊断信息（工作目录、pid、成员数、状态），供未来的进程面板使用。
8. **保活**：进程崩溃/握手失败后按 1s→5s→15s→60s 退避自动重启，单实例 10 分钟内最多 5 次，
   之后熔断等用户手动启动；稳定运行 60 秒才清零预算。崩溃时会立刻收尾在途消息、取消本地等待、
   拒绝挂起的审批，不会留下永远转圈的「生成中」。右键机器人的「停止进程」表示不要再自动拉起。
   空闲挂死探活（P1）尚未实现，细节见 [docs/bot-keepalive.md](docs/bot-keepalive.md)。
9. **等待唤醒**：A 用 `bot_send(await: true)` 把任务交给 B 后可以结束这一轮，B 完成/失败/被停止时
   宿主自动把结果送回 A 的会话并开始一轮；B 也可以随时用 `bot_wake` 主动唤醒 A。等待最多 30 分钟，
   超时会唤醒 A 说明超时。设计见 [docs/bot-wake.md](docs/bot-wake.md)。

Agent 环境契约（ada_chat 启动外部 agent 进程时设置）：

| 变量 | 说明 |
|---|---|
| `ADA_BOT_NAME` / `ADA_BOT_MODEL` / `ADA_BOT_INSTRUCTION` | 首个机器人的配置（共享进程的初始配置） |
| `ADA_BOT_WORKSPACE` | 选中目录；进程的 `cwd` 也是它 |

`ADA_BOT_RUNTIME_ARGS` 只由 ada_chat 读取，不注入子进程。

### 控制协议（自研 RPC）

线格式与端点实现在 ada_go 的 `plugins/provider/control-rpc`（`wire` 子包与桌面共用同一份编解码）。
桌面与移动共用 ada_go 的 `plugins/provider/control-rpc/client`（typed 方法、事件、反向请求、载荷解析），`internal/bot` 通过 `engine` 接口调用；旧协议适配层已按 ADR 0026 删除。

| RPC 方法 | 用途 |
|---|---|
| `hello` | 握手：返回 `{server, version, caps:{tools,plugins,toolDetails,pluginDetails}}`；桌面在请求里声明 `bot`/`team`/`ask`/`terminal` 等扩展 |
| `session.create` | 每个对话懒创建一个 agent session，`cwd` 是机器人工作目录 |
| `session.load`（`history:true`） | 用已保存的 sessionId 恢复会话并一次带回历史；回放不重复写 UI |
| `session.prompt` | 发送一轮输入（text + images） |
| `session.cancel` | 用户点「停止生成」；返回 `{cancelled}`，能区分「真中断」与「本来就空闲」 |
| `session.list` | 列出 agent 已知会话（供恢复/诊断） |
| `ev:"update"` | 流式更新；载荷**直接是** `control.Update`（`assistant/delta`、`tool/call`、`tool/result`、`tool/progress`、`usage`、`context/injected`、`plugin:plan/updated`…） |

反向能力（agent → 桌面）：`session.permission`（审批）、`bot.*`/`team.*`/`bus.*`/`terminal.*`（平台扩展）、
`ask.request`/`notify`（提问/通知）、`fs.read`/`fs.write`（宿主文件视图，桌面当前未声明）。
错误码是 `seamerr` 字符串（例如 `EDENIED`），不再被抹成 JSON-RPC 的 `-32603`。

A哒 把 agent 返回的 sessionId 存在 `Session.rpcSessionId`；机器人进程重启后先尝试
`session.load`（需要 agent 侧 `session-jsonl` 落盘），恢复成功就沿用原 agent 上下文。
如果旧对话没有记录 id、或 agent 侧会话文件缺失，则退回 `session.create`，
并把本机 `state.json` 里「最后一条用户消息之前」的对话压成一段 history preamble（约 12K runes，
工具调用带名字/状态/结果摘要），让模型接上已有讨论；新建会话不带旧上下文。
机器人身份/系统提示来自 preset，不能按机器人逐轮替换。
agent 进程的 `cwd` 是机器人工作目录，preset 里的相对路径（例如 replay 脚本）会按这个 cwd 解析，
建议写绝对路径。

## 流式回答与工具卡片

agent 通过 RPC 事件 `{"v":1,"ev":"update"}` 把增量实时推给 ada_chat（载荷就是 `control.Update`）：

- 文本增量是 `assistant/delta`，`App.BotDelta` 追加到消息，`Animated` Markdown 边到边渲染；
- 模型的思考内容走 `assistant/reasoning`，`App.BotReasoning` 按顺序保留为独立的思考块，
  界面显示成默认展开的「思考过程」卡片，可点标题收起；它和正文、工具按真实先后排列；
- **运行中的会话有 loading 动画**：侧栏里这一行的行尾把相对时间换成 spinner（`Session.Running()`，
  即最后一条回答仍在流式），所以切到别的对话也能看出哪条在跑；对话区在这一轮进行中、且最后一段
  不是思考块时，正文下方显示 spinner + 「生成中」。动画随这一轮结束自动停（不会留常驻帧）；
- 机器人生成期间，输入框的发送按钮变成「停止生成」的方形停止图标；点击会发
  `session.cancel`，模型/工具随之停止，消息保留并标注「已停止生成」，进程本身继续运行，
  可以直接发下一条。对话头部的「…」菜单里也有同一个「停止生成」；
- 本轮结束后输入框恢复成发送箭头，草稿保留；
- **图片**：输入框左侧的图片按钮打开系统选择器（png/jpeg/gif/bmp），选中的图片复制到
  `state.json` 同级的 `images/`，在输入框上方显示缩略图并可单张移除；发送时文字与图片一起
  作为 RPC `session.prompt` 的 text + image 内容块交给 agent，消息气泡里按比例显示图片。
  限制单张 5 MiB、一条消息合计 5 MiB、最多 4 张（base64 后仍落在 8 MiB 单行帧内）。
  图片要走模型的 image 内容块：OpenAI 兼容端点需选用支持视觉的模型；不支持视觉的端点会
  返回 API 错误，界面按普通一轮失败显示。生成本轮期间不能发图片（文字仍可排队）。
  截图可以直接 `Ctrl/Cmd+V` 粘进输入框：剪贴板里没有文字、只有图片时按附件处理，
  把图挂到待发送列表（走的是与「添加图片」同一条落盘路径）；剪贴板同时有文字
  （例如浏览器里「复制图片」带 alt 文本）则仍然按文字粘贴；在资源管理器里复制
  图片文件再粘贴等同于选中那个文件。剪贴板里的图片格式 mygo 解不出来时，输入框
  上方会提示改用「添加图片」。
- **看大图**：点消息气泡里的图片或输入框上方的待发送缩略图，弹出全窗口预览
  （深色遮罩 + 按窗口尺寸缩放的原图 + 文件名与大小）。点任意位置或按 Esc 关闭；
  预览另解一份位图（上限 1600 边），关闭时即释放。
- **Mermaid 图表**：正文或工具结果里的 ` ```mermaid ` 围栏，在本轮收尾后由
  [limu](https://github.com/firede/limu) 排版、`limumygo` 原生绘制；主题跟随明暗切换，
  图按可用宽度自动换行收窄（limu 的 `MaxWidth`），解析失败回退成代码块并在其下给出
  一行错误。流式期间仍按代码块显示，收尾后再换成图。见 [docs/mermaid.md](docs/mermaid.md)。
- **向用户提问/通知**：agent 通过控制端点扩展 `ask.request` / `notify` 与桌面交互；
  提问由内置 ada_t 插件 `chat-ask`（`AskForm.tsx`，`dialog.layer` 槽位）渲染：
  多题是一张分步表单（「上一题 / 下一题 / 提交回答」），提交前逐题校验，
  选项按钮与自由输入并存；题目带 `multiple` 时是勾选项（可点多个、再点取消，
  提交回 `optionIds`），单选仍回 `optionId`。关闭/取消按取消回传；通知用 toast
  展示后立即从队列丢弃。工具侧是 `ask_user` / `confirm` / `notify_user`，见 ada_go 的
  `docs/tool-ask-helper.md`。
- **请求失败自动重试**：一轮控制请求遇到超时/连接中断/内部错误时，先在同一条会话上重试
  （最多 3 次尝试，退避 0.8s / 2s），重发时要求「从中断处继续、不重复已成功的工具调用」；
  界面标题显示「正在重试」、内容末尾显示「连接中断，正在重试（1/3）」，只有最终失败才写
  失败并唤醒等结果的机器人。见 [docs/auto-retry.md](docs/auto-retry.md)。
- **机器人导出/导入**：右键机器人「导出机器人…」把资料与整个**家目录**（技能、长期记忆
  `data/memory.json`、任务清单 `data/tasks.json`、自带插件）打成 `.adabot` 包（MCP 配置含 token，不进包）；
- **项目组导出/导入**：`.adateam` 包只装「组自己」的东西——资料、组技能、团队记忆、组插件；
  成员机器人、MCP、`tasks/` 与 `copies/`（运行时数据）都不进包，导入得到的是一个空组；
  侧栏顶部「导入机器人」图标先选包、**再选目标文件夹**（可直接选项目目录，对话框里能新建），
  选中的文件夹就是机器人的工作区；目标里已有同名记忆/任务/技能文件时先确认覆盖。
  不选文件夹的脚本调用仍在「机器人根目录」（默认用户配置目录的 `bots/`）下按名字新建。
  环境变量与 MCP 配置不进包，解压有路径穿越/大小上限保护。见 [docs/bot-bundle.md](docs/bot-bundle.md)。
- **运行日志**：宿主日志与每个机器人进程的 stderr 落到 `<配置目录>/logs/`
  （`ada_chat.log`、`bot-<id>.log`，超过 8 MiB 滚动保留 3 份）；左下角用户区菜单的
  「运行日志」打开面板，左列选文件、右侧看最近 200 行（2 秒自动刷新），可打开日志目录
  或清空当前文件。agent 的装配日志、插件报错与 JS 异常栈都在这里。见 [docs/logs.md](docs/logs.md)。
- **生成期间可以继续发送**：Enter 不再被挡住，而是把消息排进当前会话的 `Session.Queue`；
  输入框**上方浮起一块「待发送 N 条」面板**（队列不再塞进输入卡片里），逐条列出内容，
  可单条插入上下文或移除；这一轮结束（`BotTurnDone`/`BotTurnFailed`）
  后自动按顺序发出（`App.drainQueue`）；点「停止生成」会同时清空队列，避免停下来又自动发下一条。
  面板整块 absolute 叠在输入框上方（底边取卡片上一帧高度），不进布局——队列多长都不改变
  输入框的大小与位置。队列随会话持久化到 `state.json`，重启后仍能看到未发出的消息；
- **回到底部**：对话被滚离末尾时，消息区底部中央出现一个圆形下箭头（在输入框正上方、水平居中）；
  点击回到末尾并自动隐藏，不占消息布局；
- 思考块是**自动收起**的：思考流式时展开，随后出现正文/工具、或这一轮结束，就折回标题行；
  用户想回看再点标题展开（展开状态保留到下一次同段思考结束）；
- **一轮结束后过程自动折起**：思考、工具卡片与中间文字收成一行
  「✓ 已完成 · 用时 2 分 36 秒 · 3 个工具」，只留最终汇报；**悬停时行首的工具/状态图标
  原地换成展开/收起箭头**，不额外占列、不推挤文字。展开后中间段落缩进到与工具/思考行
  文字同一列，图标列与文字列对齐。失败显示「已中断」、用户停止显示「已停止」，
  耗时来自 `Message.Elapsed`；子代理只读回放不折起，保持可逐条查看。
  实现见 [chat.go](internal/ui/chat.go) 的 `processSummary` / `processBody`；
- 工具卡片的展开内容**限高 320 DIP 并内部滚动**：参数与结果再长也不会把整条对话撑开；
  参数用可折行的代码块（`code.Highlighter` + `Wrap`），长 JSON 不会只显示前半截；
- `subagent` 工具卡片在**运行中**就有「查看运行中的子会话」：从右侧滑出只读抽屉，按任务/子代理发言/
  工具调用与结果实时刷新 `details.transcript`；抽屉复用主对话的标题栏和消息行（任务气泡、助手头像、
  可展开工具卡片），只是不显示复制/重新生成与输入框。主对话保留在左侧可见，抽屉每帧读最新 details，
  不需要关掉重开，并自动跟随末尾。**没有输入框、不能发消息**，也不把子会话放进侧栏聊天列表；
  回放预算 256 条 / 128K 字符（运行中快照 64 条 / 48K），超出时保留最近记录并在开头标注省略；
  子代理超时/失败且没有最终正文时，父卡片仍会拿到「最后的进展」摘要，不会只留一行错误；
  结束后入口改为「查看子会话」；
- **输入框下方居中显示本轮用量**：`缓存命中 60% · 上下文 1% (120/8.2K)`，点这一行会弹出
  上下文/缓存明细的**原生 Popover**（`上下文已用 1%`、进度条、缓存读取、本轮输入/输出、
  剩余上下文、模型）。整行与弹层**由内置 UI 插件 `chat-usage` 渲染**
  （`builtin/chat-usage/UsageCard.tsx` 随二进制嵌入，槽位 `composer.stats`），宿主只通过
  `host.usage.get` 与 `usage` 事件提供数据，不再在 Go 里拼用量文字：
  - 缓存命中率 = `cacheRead / inputTokens`（整轮累加）；始终显示，供应商没报或本轮无命中时为 0%；
  - 上下文占比 = `contextUsed / contextWindow`，`contextUsed` 取最后一次请求的 prompt+completion；
  - **生成过程中实时刷新**：agent 每完成一次模型调用就通过 `control.Update{kind:"usage"}`
    推一次快照（不落盘），用量行跟着涨，不用等整轮结束；最终结果再按 `session.prompt`
    的 `usage` 覆盖并持久化；
    上限**优先用「供应商 → 该模型」设置里的上下文长度**（例如 1,000,000 显示为 `1M`），
    设置里没填时才回落到 agent 上报的值（agent 没拿到模型元数据时会报保守的 8192）；
  - 用量随会话持久化；重启宿主后仍能看到上一轮数值。机器人进程重启时会先尝试
    `session.load`；只有恢复失败、新建 agent 会话时才清空计划/用量，避免展示新会话里不存在的事实；
- **MCP 服务器管理**：侧栏底部「插件」面板里单独一扇「MCP 服务器」门，弹窗本身
  （标题、内容、开合、Esc/遮罩关闭）全部由内置 UI 插件 `chat-mcp` 画在宿主的
  `dialog.layer` 槽位上，不混在常规设置里。弹窗宽高各占窗口 70%，内容超出时内部滚动。
  它列出当前会话所属机器人的家目录 `mcp.json`（团队成员用组共享那份），支持新增/删除、**启用/停用**、
  HTTP 请求头编辑（逐行键值，已有 headers 读回，值支持 `${VAR}`）与逐条
  **测试连接**（连接一次 MCP server，统计 `tools/list` 的工具数并显示耗时/错误）；测试只
  读不写，停用状态保存为 `enabled:false`。agent 侧 `provider/mcp-client` 默认读同一个文件，
  保存后重启机器人进程即可拿到远端工具。弹窗通过 `host.mcp.get` / `host.mcp.save` /
  `host.mcp.test` 读写，不自己注册工具。
- **任务面板**：agent 的计划走 `control.Update` 的 `plugin:plan/updated` 更新，写进会话的 `Todo`（随 `state.json` 持久化；
  `session.load` 恢复成功时保留，新 agent 会话才清空），
  由内置 UI 插件 `todo-panel` 渲染在对话消息区右上角的浮动槽位 `chat.overlay.top_right`
  （`TodoCard.tsx` 在 `ada_go/plugins/ui/todo-panel/`，随包编译并走 ada_t 的槽位/能力白名单）。
卡片不进布局、不占能力抽屉，不能挤动消息与输入框；宿主只通过 `host.todo.get` 与 `todo`
  事件提供数据。没有计划时整卡不渲染，有步骤时默认展开，折叠后只留「任务 1/2」窄条，
  按会话记住折叠状态；
- **能力抽屉**：对话标题栏右上角的开关打开右侧覆盖式抽屉，**默认收起**；它不占消息列宽度，
  不挤动输入框，Esc 或标题栏/抽屉里的关闭按钮可关。工具与插件来自 agent 在 `hello` 结果里的
  `caps`（进程一就绪就能显示；非 ada agent 显示「—」而不是假的 0），并带 `toolDetails` /
  `pluginDetails` 明细。技能由 ada_chat 扫描项目目录 `skills/`、`.ada/skills/`、组与机器人家目录
  （每个含 `SKILL.md` 的目录算一个，与 ada_go 的 skill-helper 同约定；自定义 `roots` 的 preset 暂不统计）。
  三个类目可以展开/收起；每条右箭头可打开明细：工具含说明、只读/超时/来源、参数与必备项，
  技能含版本、作用域、来源、锁定/使用状态与完整正文，插件含版本、说明、类型、能力、依赖、
  它注册的工具、自带技能与 README.md 正文。README.md 与 SKILL.md 默认以 Markdown
  视图显示，可在文档标题右侧切换「视图查看 / 源码查看」。
  刷新按钮重新扫描技能，标题栏仍保留「新建技能」入口；详见 [docs/capabilities.md](docs/capabilities.md)；
- **复制消息**：助手回复仍用消息操作里的「复制回复」；用户发出的文字在气泡下方时间旁提供
  「复制消息」按钮，点击后整段原文进入剪贴板。
- **项目组任务板**：任务按状态分组（进行中 / 排队 / 完成 / 失败 / 超时 / 取消），每条任务
  用卡片显示标题、执行者、只读/副本标记、耗时和结果摘要；「查看 #id」打开任务会话，
  「复制结果」复制完整结果，「取消任务」只出现在排队或进行中的卡片上。
- **定时任务**：侧栏底部「插件」面板 →「定时任务」打开管理面板（列表 / 新增 / 立即运行 / 启停 / 删除）。
  任务写入机器人家目录的 `data/schedules.json`，与 agent 的 `schedule_create` / `schedule_list` /
  `schedule_delete` / `schedule_toggle` **共用同一份清单**（agent 建的任务会出现在面板里）。
  宿主每 20 秒检查一次，到点把任务的 prompt 发进该工作区的「定时·标题」会话跑一轮；
  同一任务复用同一个会话，用户没在读时标未读，错过的触发点只补跑最近一次。
  cron 是 5 段（分 时 日 月 周，按本机时区），表单会先校验；**关掉窗口后不再执行**
  （没有桌面宿主时 agent 只能管理清单，不会自己跑）；
- 工具开始/结束走 `tool/call` / `tool/result`（经 `control.Update`），
  `App.BotTool` 按 `turn + id` 建卡片并更新参数、结果、耗时；卡片**默认折叠**，一行标题里是
  「工具名 + 参数摘要 + 状态 + 耗时」，点标题才展开完整参数和结果。参数摘要只取**主参数**
  （`run_shell` 优先露 `title`、没填时回退命令；读写露路径），插件工具按 `k=v` 平铺——
  新工具不加配置也看得懂；新的 `run_shell` 调用必须传 `title`（旧记录没有时仍兼容显示命令），
  放不下时收成省略号（`Shrink(1)` + `SingleLine`），不会把状态挤出行外；
- 一轮回答按真实顺序保存：`Message.Parts` 记录「文字 → 工具 → 文字」的先后，
  界面按这个顺序渲染，不再固定把工具卡片放在文字上方；工具并行执行时事件可能乱序，
  卡片顺序按首次出现固定，结果回填到对应 id。
- 工具要越权时，agent 发反向 `session.permission`；界面弹出「需要审批」面板，显示机器人、
  发起方、目标与原因，选「允许一次」/「拒绝」后回写。超时未答复按拒绝处理
  （fail-closed），面板会随该轮结束自动关闭。
- 本轮失败时对话直接显示可读原因（`session.prompt` 的错误/取消都走这条路径）；
  只有事件没到（进程断开等）才回落到错误文本与机器人日志末行。

回答里出现 `run_shell` 卡片，说明这次 preset 启用了 ada_go_v2 的 `shell-helper` 插件。命令实际上由
`ada_go_v2` 进程在本机执行：机器人对话框里选的权限档位在装配前写进 `sandbox-none` 的模式
（`read-only` / `workspace-write` / `danger-full-access`），但仍是 **policy-only，不做 OS 级隔离**，
命令以当前用户权限运行。`仅可查看` 档会停用 `run_shell`、后台命令与 `cmd_run`，文件写入由
`fs-sandbox` 拒绝；拒绝会作为反向 `session.permission` 弹到「需要审批」，不答复或拒绝按
fail-closed（想试 CLI 审批可把 preset 换成 `ada_go/examples/agent/approval.preset.json`，
它把 `read_file` 设为需要审批）。
`run_shell` 在 Windows 默认走 `powershell.exe -NoLogo -NoProfile -NonInteractive -Command`，
其他平台默认 `/bin/sh -c`；`title` 参数必填（缺失/空白会在执行前报错），卡片标题行优先显示它；
旧对话记录里没有 title 时仍回退显示 command。
安全说明见 ada_go_v2 的 `docs/tool-shell-helper.md` 与 `docs/seam-sandbox.md`。

截屏走同一条审批链：模型调用 `computer_screenshot` 时，宿主审批链会按机器人权限档位决定是否弹
「需要审批」。「仅可查看」与「工作区修改」档默认**每个会话第一次截屏问一次**，允许后同一会话不再问；
「完全权限」档不弹。没有审批通道或用户拒绝/超时时按 fail-closed 不截屏。截屏结果会以图片进入该轮对话
与后续模型上下文，长会话注意上下文占用；说明见 ada_go_v2 的 `docs/seam-computer.md` 与
`docs/tool-computer-helper.md`（旧 computer-helper 插件已移除，当前使用独立
`plugins/computer_use` 进程和 `computer_*` 工具）。

> 当前 ada_go_v2 宿主在一个进程内为每个 `botId` 建独立 session，并按 session 替换
> system prompt 里的身份段（名称/指令下一轮生效）；但 preset、模型与 LLM provider 仍是进程级共享，
> 这是项目群组方向要补的核心缺口。replay provider 的游标也是进程级，多个机器人共用
> replay preset 时会耗尽脚本；真实 LLM 不受此限。详见分析文档。

## 插件（UI 功能包）

插件给桌面界面加内容：一个目录一份 `plugin.json`（与 `ada_go` 共用形状），`ui` 段声明组件与槽位。
`kind:"ui"` 是纯界面；`kind:"ts"`/`"go"` + `ui` 段是全栈插件（后端给 agent，界面给桌面）。

- **构建**：`go run ../ada_t/cmd/adat plugin build <dir> -write` 生成 `ui/ui.manifest.json` 与 `ui.digest`；
  `go run ../ada_t/cmd/adat plugin verify <dir>/ui` 校验产物。
- **发现根**：`ADA_CHAT_PLUGINS`（多个按系统分隔符）→ `ADA_CHAT_INSTALL_ROOT`（缺省包内 `data/plugins`）
  → 用户配置目录 → cwd/`plugins` → exe 旁 `plugins`。没有 `ui` 段的目录（agent 插件）只记一条“跳过”，不影响启动。
- **信任**：优先读安装根的 `index.json`（`ada install` 写出的 trust/signed/digest），直接采信安装期验签结论；
  没有索引的根退化为开发模式：`ADA_CHAT_PLUGIN_KEYS` 指向 `{ "keyId": {"public": "<base64>"} }` 时才要求预编译产物 +
  `plugin.sig.json` 签名，`ADA_CHAT_REQUIRE_SIGNATURE=0` 可临时关闭签名；两者都没有 = 允许源码，日志会标注。
- **内置任务面板插件**：`todo-panel`（`kind:"ui"`，槽位 `chat.overlay.top_right`，能力 `host.todo.get`；
没有计划时整卡不渲染，默认能力抽屉收起也不影响它）在宿主启动时装载，随二进制发布，不经过签名/安装根；
  清单与组件在 `ada_go/plugins/ui/todo-panel/`。
- **内置状态浮窗插件**：`review-panel`（`host.review.get`）与 `team-watch-panel`
  （`host.watch.get`）同样挂在 `chat.overlay.top_right`，默认收起为一行状态条。
  `review-panel` 只在当前会话绑定机器人时出现，区分「等待连接/未启用/已开启」并展示最近
  一条回顾；`team-watch-panel` 只在有 leader 的项目组会话出现，显示「运行中·监听 N 个
  任务/待命/已关闭」并可展开看 leader、周期、配额和提醒次数。详见
  [docs/status-panels.md](docs/status-panels.md)，清单与组件在
  `ada_go/plugins/ui/review-panel/`、`ada_go/plugins/ui/team-watch-panel/`。
- **内置消息总线面板**：`bus-panel`（`kind:"ui"`，槽位 `dialog.layer`，能力 `host.bus.list` /
  `host.bus.publish` / `host.bus.subscribe` / `host.bus.unsubscribe` / `host.bus.poll`）
  随宿主启动装载；插件抽屉点「消息总线」图标打开（`dialog.layer` 面板在宿主的 `openByEvent`
  入口里登记，否则只能落到插件详情页）；展示所有订阅（owner、主题、模式、队列、丢弃、`where`/`allowSelf`）、最近消息与限额，
  提供 `topic/*` 测试发布框，以及面板自己的订阅/取消与「实时消息」区（收到 `bus.event` 通知后
  `host.bus.poll` 取正文）；清单与组件在 `ada_go/plugins/ui/bus-panel/`。
- **内置 PTY 控制台插件**：`pty-console`（`kind:"ts"` 全栈，`ui` 槽位 **`window.main`**
  独立原生窗口）从插件托盘打开独立窗口；一个窗口可管理多个并行 PTY 标签，各按整数 id
  独立读写/退出，默认新会话 cwd 是当前活动会话绑定机器人的有效工作区。
  实际会话托管在**独立进程 `ada_pty.exe`**（进程 ID `pty`）：stdin/stdout 走项目同一
  `control-rpc/wire` RPC，`ada_chat` 的 `terminalClient` 按需启动并按 `host.pty.*`
  暴露能力（`host.terminal.*` 保留兼容别名）。`plugin.ts` 提供 `pty_open` / `pty_list` /
  `pty_write` / `pty_read` / `pty_resize` / `pty_close` 六个 agent 工具，经桌面
  `host.pty` 扩展按 id 访问同一批会话。窗口关闭不清会话，重新打开可回放；停用插件或
  退出宿主才回收全部。详见 [docs/pty-console.md](docs/pty-console.md)。
- **内置进程管理插件**：`process-manager`（`kind:"ui"`，`page.main`，能力
  `host.processes.list` / `host.processes.stop`）从插件托盘进入「进程管理」整页：列出
  ada_chat 自己管理的宿主、各工作区 Agent 进程、独立 `ada_pty` 服务及各 PTY shell
  的 PID/状态/工作区，可二次确认结束可管理进程；不扫描系统其它进程。
  详见 [docs/pty-console.md](docs/pty-console.md)，清单与组件在
  `ada_go/plugins/ui/pty-console/`。
- **内置 RPC 连接插件**：`rpc-link`（`kind:"ui"`，`page.main`，能力
  `host.rpclink.get` / `host.rpclink.start` / `host.rpclink.stop`）从插件托盘进入
  「RPC 连接」整页：可多选桌面已有的机器人，但把它们**聚合为同一个客户端出口**——只开
  一个局域网监听地址或连一个中继房间，不再按机器人生成端口号；子机器人是网关内的 stdio
  RPC agent。移动端连上客户端后经 `client.bots.list` 查看机器人和各机器人的会话目录。
  详见 [docs/rpc-link.md](docs/rpc-link.md)，清单与组件在 `ada_go/plugins/ui/rpc-link/`。
- **机器人右键菜单点位**：`bot.menu`。插件在 `ui.slots` 里写
  `{ "slot": "bot.menu", "component": "X", "title": "菜单文案" }`，宿主把 `title` 追加到
  机器人右键菜单；选中后发 `ctx.on('bot.menu', ({ bot, component }) => …)`。`component`
  通常只做占位，真正的弹窗仍放 `dialog.layer`。
- **内置用量插件**：`chat-usage`（`kind:"ui"`，槽位 `composer.stats`，能力 `host.usage.get`）
  同样随二进制装载；缓存比、上下文比与点击后的 Popover 都在
  `internal/plugins/builtin/chat-usage/UsageCard.tsx`，宿主的 Go 输入框不再拼用量文字。
- **内置 MCP 管理插件**：`chat-mcp`（`kind:"ui"`，槽位 `dialog.layer`，能力
  `host.mcp.get` / `host.mcp.save`）；弹窗是组件自己的 `<Modal a-model="state.open">`，
  宿主只发一次 `open` 事件并每帧画这个槽位；只读写机器人家目录 `mcp.json`，server
  由 agent 的 `provider/mcp-client` 在进程启动时连接。
- **插件自绘弹窗**：`dialog.layer` 是宿主专为模态弹窗预留的常驻画布；插件在这里用
  `<Modal a-model="state.open">` 包住标题与内容，并用 `padding="0" radius="12"`、
  `background="theme.elevated"` 把面板调成与宿主 `feedback.Modal` 一致的外观
  （标题栏 + 右上角 × + 底部取消/保存）。Esc/点遮罩关闭会经 `change` 写回
  `state.open`。宿主在插件树更新后请求重绘（`embed.Options.OnTree`），不开新窗口。
- **宿主服务**：插件在 `ui.capabilities` 里声明后可用 `host.bots.list`、`host.sessions.list`、
  `host.sessions.current`、`host.chat.append`、`host.settings.get`、`host.todo.get`、
  `host.usage.get`、`host.review.get`、`host.watch.get`、`host.mcp.get`、`host.mcp.save`、
   `host.mcp.test`、`host.bus.list`、`host.bus.publish`、
   `host.bus.subscribe`、`host.bus.unsubscribe`、`host.bus.poll`、`host.pty.open` /
   `.list` / `.snapshot` / `.read` / `.write` / `.resize` / `.close` / `.clear`
   （旧 `host.terminal.*` 为兼容别名）、`host.processes.list` / `.stop`、
   `host.rpclink.get` / `.start` / `.stop`；
  声明了未暴露的服务会拒绝装载。
- **主题**：宿主下发 Lobe token，组件里用 `ctx.theme()` / `theme.fg` 读取。
- **边界**：插件与桌面同进程、完全可信；签名只保证产物没被换，不是能力沙箱（见 `docs/plugins.md`）。

## 验证

自动化测试覆盖 RPC 客户端、状态/审批、进程环境与 UI；互操作测试默认跳过，只有配置了
运行时与 preset 才真正拉起进程：

```bash
go build ./...
go vet ./...
GOOS=linux CGO_ENABLED=0 go build ./...   # 非 Windows 也能构建
go test ./...                              # 单测；互操作用下面的环境变量开启
```

互操作（先构建 `ada_go/bin/ada.exe`；测试名 `TestRPCInterop` 沿用历史命名）：

```powershell
$env:ADA_RPC_INTEROP_AGENT  = "E:\codes\go_projects\ada_work\ada_go\bin\ada.exe"
$env:ADA_RPC_INTEROP_PRESET = "E:\codes\go_projects\ada_work\ada_go\examples\rpc\rpc.preset.json"
go test ./internal/bot -run TestRPCInterop -v -count=1
```

- `TestRPCInterop`：真实 `ada rpc` 进程 → `hello` → `session.create` → `session.prompt` →
  `assistant/delta`/`tool/call` → 最终回答，断言文本与工具卡片都落到会话；
- `TestRPCInteropPermission`：在桌面 preset 上叠加 `approval-gate` 让 `tool_find` 需要审批，
  测试自动允许一次，验证反向 `session.permission` 链路。

手工/临时探针验证过的行为：

- 两个机器人指向同一个临时目录：只启动 1 个 agent 进程；
- 真实 replay agent 读取工作目录里的 `a.txt` 并返回文件内容；
- 移除一个机器人后进程仍在（还有另一个成员），移除最后一个后实例消失
  （`internal/bot/stop_test.go` 覆盖成员摘除与实例回收；真进程的共享仍靠手工探针）；
- 一个机器人「添加 → 发送 → 关闭应用 → 重新打开」后仍在侧栏，对话与工具卡片一起恢复，
  机器人按「未启动」状态显示，发消息时再起进程（`internal/app/state_test.go` 覆盖归一化与 id 回填）；
- 设置页保存的 agent 路径/preset 写入 `config.json`，新进程启动时用这份配置，不依赖环境变量；
- 保存 OpenAI 兼容供应商（Endpoint/模型/API Key）后，agent 装配时会启用 `llm-openai`、禁用 replay，
  经 mock OpenAI SSE 端点验证：请求携带保存的 Bearer key，回复来自该供应商；
- 真实 agent 调用 `run_shell` 执行 `echo probe-ok`：先收到工具卡片，再收到结果；
  首个文本增量早于轮次结束（真流式），卡片在 UI 里显示「已完成 / 84ms / probe-ok」；
- 发布包风格 preset（`data/…` 相对包根 + `.ada-base` 锚点）可以经 `ada rpc` 装配，
  不再要求从包根启动。

仍需补：同工作区单进程的 supervisor 端到端测试（当前靠手工探针）。
