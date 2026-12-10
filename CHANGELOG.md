# 变更记录

本文件记录每个**发布版本**的变更；版本号来自仓库根的 `VERSION` 文件，
发布包名形如 `ada-<版本>-<goos>-<goarch>`，`ada version` 与桌面「设置」页显示同一个值。

> v0.1.1 是第一次正式标注的版本。更早的开发历史没有打 tag，见 `git log`。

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
  路径，目录不存在时默认报错、显式 `createWorkspace` 才创建。宿主侧经 ACP `team/create` 落地。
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
  `utf8.Valid` 直接返回，否则按 ACP / OEM 两种代码页解码取可疑字符更少的一份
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

- `examples/acp` 与发布包 `acp-release` 不再启用 `host-helper`；文档删除
  `tool-host-helper.md`，`AGENTS.md` 索引与 `packaging.md` 同步，
  `seam-acp.md` / `rpc-control-layers.md` 的历史行标注为已删除。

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
  桌面「设置」页底部显示 `Ada Chat 0.1.1`。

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
