# pty-console

「PTY 控制台」是全栈 `kind:"ts"` 插件：`plugin.ts` 给模型提供 `pty_*` 工具，
`ui/PtyConsole.tsx` 通过 **`window.main` 独立窗口槽位**画在原生窗口里，不再占主窗口
的右侧抽屉；从左侧「插件」面板的「PTY 控制台」图标打开会新建或聚焦这个窗口。
会话由**独立进程 `ada_pty.exe`** 托管（进程 ID `pty`）：项目同一 `control-rpc/wire`
经 stdin/stdout RPC 通信，桌面 `terminalClient` 按需启动。

- **真终端渲染**：`ui/vt.ts` 是插件内 VT100/xterm 风格模拟器（纯 TS、无依赖），
  解析 ANSI SGR 颜色（16/256/真彩色）/粗体/斜体/下划线/反显、光标定位、清屏/清行、
  回车原位覆盖（进度条）、滚动区域、插入/删除行列、备用屏（vim/htop 不打散主屏）、
  DEC 线条字符集、宽字符与组合字符；等宽字体 + 光标块显示。解析器有状态，宿主
  4KiB 分片切断转义序列也能跨片续接；引擎侧同时保证 UTF-8 不在分片边界断字。
  单测：`node --test ada_go/plugins/ui/pty-console/vt.test.ts`。
- **多会话标签页**：顶部标签（状态点 + 目录名/shell + 未读圆点 + × 关闭），
  当前标签高亮；改名在页头「…」菜单（仅本窗口保留，留空恢复目录名）。
  页头一行：图标 + 标题 + 运行状态/shell/PID/会话数 + 新建会话/SSH 连接/… 菜单
  （指定目录新建、重命名、搜索输出、复制全部输出、SFTP 文件、清空/重启/关闭）。
- **窗口尺寸跟随**：宿主经 `window.resize` 事件下发独立窗口内容尺寸，界面按
  等宽字宽（13px ≈ 7.8px/列、行高 18px）估算列行并调用 `pty.resize`；
  展开 SSH 表单/搜索/SFTP 抽屉时扣掉占用空间。底部状态行显示 cwd · 列×行 · UTF-8。
- **输入条**：命令输入 + 发送；芯片行提供 Tab 补全（草稿 + Tab 发给 shell，
  续写后发送只补后半段）、↑↓ 本地历史（shell 留半行时方向键发给 shell）、
  Ctrl+C/A/E/U/K/L/D 控制序列。框架没有键盘事件通道，芯片与真实按键发同样的
  字节。多行粘贴发送前弹确认（支持 bracketed paste 时整段包裹）。
- **搜索与复制**：「…」菜单搜索输出只显示命中行并高亮；复制全部输出经宿主
  `host.pty.copy` 写系统剪贴板（插件 UI 无剪贴板通道）。选中复制不支持
  （ada_t Text 无选区），用复制全部输出替代。
- **默认目录**：列表为空时首次开窗自动建一个会话；「…」菜单「在指定目录新建」
  填绝对路径。宿主适配层 `withTerminalDefaultCwd` 用 `host.pty.open` 空 cwd
  回落到当前活动会话绑定机器人的有效工作区（`terminalWorkspace`，显式目录仍优先）；
  新建时取一次，之后切换主窗口会话不会掐掉已开终端。
- Windows 使用 ConPTY + PowerShell（`-NoLogo -NoProfile`），其他平台使用系统 `$SHELL`。
- **SSH/SFTP**：SSH 表单字段堆叠（窄窗不溢出），密码只走内存不保存。
  SFTP 是右侧抽屉：上级目录、文件夹/文件图标 + 大小、行式多行编辑（上限 300 行，
  脏标记、还原、覆盖保存确认、成功提示绿色）、下载选中文件/上传到当前目录
  （`pty.sftp.download`/`pty.sftp.upload`，目标已存在先确认再覆盖）。
  当前 SSH 只支持密码认证，未接入 known_hosts 校验；SFTP 文本读写上限 1 MiB。
- 窗口关闭后宿主保留会话与回放；再次打开窗口能继续看到原会话。停用插件/退出宿主
  会结束全部 PTY，避免孤儿 shell 进程。
- 桌面宿主服务按 `host.<进程ID>.*` 命名：`host.pty.open`（新建并返回会话）、
  `host.pty.list`、`host.pty.snapshot`、`host.pty.read`、`host.pty.write`、
  `host.pty.resize`、`host.pty.close`、`host.pty.clear`、`host.pty.ssh.open`、
  `host.pty.sftp.list/read/write/download/upload`；另有桌面宿主登记的
  `host.pty.copy`（剪贴板）与 `host.pty.methods`（清单）。输出/退出/新建/显式
  关闭通过插件事件 `terminal` 的 `output`/`exit`/`open`/`closed` 广播，
  窗口尺寸走 `window.resize`。会话都按整数 id 寻址。
- Agent 工具（`plugin.ts` 经 `ada:host.invoke` 的桌面 `host.pty` 扩展，会话 id 用参数
  `id`）：`pty_open` 新建并返回 id；`pty_list` 列全部；`pty_write {id,text,enter?}`；
  `pty_read {id,waitMs?}`；`pty_resize {id,cols,rows}`；`pty_close {id}`。每次读是各自
  未读游标后的增量，返回给模型的是去 ANSI 的文本。插件技能「PTY 控制台使用说明」
  给出并发/读写/中断流程。
- 桌面全栈插件，不进通用 agent preset（只在 rpc-release 启用）；TS 磁盘插件的信任等级
  是 `third-party`，不能再声明要求 `verified` 的旧 `caps: ["ui"]` 能力位。

已知边界：回滚保留 3000 行、界面渲染尾部 400 行（搜索覆盖全部回滚）；
resize 不做 reflow（截断/留白）；鼠标上报、OSC 52 剪贴板、图片协议不实现；
SFTP 行式编辑上限 300 行，完整编辑请下载到本机。
