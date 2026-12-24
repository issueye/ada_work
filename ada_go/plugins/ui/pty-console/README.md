# pty-console

「PTY 控制台」是全栈 `kind:"ts"` 插件：`plugin.ts` 给模型提供 `pty_*` 工具，
`ui/PtyConsole.tsx` 通过 **`window.main` 独立窗口槽位**画在原生窗口里，不再占主窗口
的右侧抽屉；从左侧「插件」面板的「PTY 控制台」图标打开会新建或聚焦这个窗口。
会话由**独立进程 `ada_pty.exe`** 托管（进程 ID `pty`）：项目同一 `control-rpc/wire`
经 stdin/stdout RPC 通信，桌面 `terminalClient` 按需启动。

- **多会话**：一个独立窗口可同时运行多个 PTY 标签（左侧列表），各自有 id、cwd、
  shell、状态、独立未读输出；`新建会话` 每次新建一个，`关闭终端` 只结束当前标签。
- **默认目录**：列表为空时首次开窗自动建一个会话；「本地目录」留空直接「新建会话」也走同一路径。
  宿主适配层 `withTerminalDefaultCwd` 用 `host.pty.open` 空 cwd 回落到当前活动会话绑定机器人的
  有效工作区（`terminalWorkspace`，显式目录仍优先）；新建时取一次，之后切换主窗口会话不会掐掉已开终端。
  没有可用工作区时才要求填绝对路径并在「本地目录」旁报错。
- Windows 使用 ConPTY + PowerShell（`-NoLogo -NoProfile`），其他平台使用系统 `$SHELL`。
- 顶部显示会话数、起始目录和运行状态；可「新建会话」「重启」「中断 Ctrl+C」「清空显示」
  「关闭终端」。底部输入框按 Enter 发送一行，输出是去 ANSI 的文本控制台，输出 Scroll 用
  `scroll-key + follow-end` 跟到最新；「关闭终端」「重启」先弹二次确认（取消不做任何事），清空后
  空态提示「终端已就绪」而不是一直显示「正在连接 PTY…」。
- **可访问性**：会话卡片和 SFTP 条目是可聚焦 `role="button"`（Tab 可达、Enter/Space 切换，
  `a-bind:selected` 暴露当前会话，读屏名带状态和 cwd）；「SSH」是展开态变化的按钮（「SSH 连接」/
  「取消 SSH」）。字体：会话名 13px、路径 12px。
- 窗口关闭后宿主保留会话与回放；再次打开窗口能继续看到原会话。停用插件/退出宿主
  会结束全部 PTY，避免孤儿 shell 进程。
- 桌面宿主服务按 `host.<进程ID>.*` 命名：`host.pty.open`（新建并返回会话）、
  `host.pty.list`、`host.pty.snapshot`、`host.pty.read`、`host.pty.write`、
  `host.pty.resize`、`host.pty.close`、`host.pty.clear`（旧 `host.terminal.*` 兼容别名）；
  输出/退出/新建/显式关闭通过插件事件 `terminal`
 的 `output`/`exit`/`open`/`closed` 广播。会话都按整数 id 寻址，不再有单一「当前」。
- SSH/SFTP 与本地 PTY 共用 `ada_pty` 动态接口清单：`host.pty.ssh.open`（host/port/user/password，
  密码只走内存）、`host.pty.sftp.list`、`host.pty.sftp.read`、`host.pty.sftp.write`；
  SSH 主机由「SSH 连接」表单显式填写。当前 SSH 只支持密码认证，
  首版未接入 known_hosts 校验；SFTP 文本读写上限 1 MiB。`ada_pty` 同时兼容旧的无前缀
  `ssh.open`/`sftp.*` 调用，避免旧宿主升级不同步时报 unknown method。
- Agent 工具（`plugin.ts` 经 `ada:host.invoke` 的桌面 `host.pty` 扩展，会话 id 用参数
  `id`）：`pty_open` 新建并返回 id；`pty_list` 列全部；`pty_write {id,text,enter?}`；
  `pty_read {id,waitMs?}`；`pty_resize {id,cols,rows}`；`pty_close {id}`。每次读是各自
  未读游标后的增量。插件技能「PTY 控制台使用说明」给出并发/读写/中断流程。
- 桌面全栈插件，不进通用 agent preset（只在 rpc-release 启用）；TS 磁盘插件的信任等级
  是 `third-party`，不能再声明要求 `verified` 的旧 `caps: ["ui"]` 能力位。

已知边界：这是行输入控制台，不是完整 VT 屏幕模拟器；不支持方向键/多光标等屏幕级交互，
ANSI 光标控制序列会被清理，界面回放只保留尾部。需要完整终端可后续加 xterm 类渲染层。
