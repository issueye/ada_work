# pty-console

「PTY 控制台」是全栈 `kind:"ts"` 插件：`plugin.ts`给模型提供 `pty_*` 工具，
`ui/PtyConsole.tsx` 把同一个控制台画在 `drawer.right`，从左侧「插件」面板的
「PTY 控制台」图标打开。

- 默认在当前会话绑定机器人的有效工作区目录（`EffectiveWorkspace`）启动交互式 PTY；
  Windows 使用 ConPTY + PowerShell（`-NoLogo -NoProfile`），其他平台使用系统 `$SHELL`。
- 顶部显示起始目录和运行状态；可「重启」「中断 Ctrl+C」「清空显示」「关闭」。
  底部输入框按 Enter 发送一行，输出是纯文本控制台（去 ANSI 控制序列）。
- 切换会话时自动跟随新的工作区（同目录复用，不同目录重启）；关闭抽屉/停用插件/
  退出宿主会结束 PTY，避免孤儿 shell 进程。
- 桌面宿主服务：`host.terminal.open`（参数由宿主从当前会话取 cwd）、`host.terminal.write`、
  `host.terminal.resize`、`host.terminal.close`。输出/退出通过插件事件 `terminal` 推送。
- Agent 工具（`plugin.ts` 经 `ada:host.invoke` 的桌面 `terminal` 扩展）：
  - `pty_open`：在当前 RPC 会话绑定的工作区打开/复用右侧同一份 PTY；
  - `pty_write {text, enter?}`：写入文本，默认自动回车；`enter:false` 可发控制字节；
  - `pty_read {waitMs?}`：读取上次之后的新输出、运行状态与退出码；
  - `pty_resize {cols, rows}`：调整列/行；
  - `pty_close`：结束当前 PTY，之后可以再次 `pty_open`。
- 插件技能「PTY 控制台使用说明」说明何时用真实交互终端、发送/等待/中断流程。
  这是桌面全栈插件，不进通用 agent preset（只在 rpc-release 启用）；TS 磁盘插件的
  信任等级是 `third-party`，不能再声明要求 `verified` 的旧 `caps: ["ui"]` 能力位。

已知边界：这是行输入控制台，不是完整 VT 屏幕模拟器；不支持方向键/多光标等屏幕级交互，
ANSI 光标控制序列会被清理，长输出只保留尾部。需要完整终端可后续加 xterm 类渲染层。
