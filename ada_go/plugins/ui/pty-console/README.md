# pty-console

「PTY 控制台」是桌面侧的纯 UI 插件，组件画在 `drawer.right`，从左侧「插件」面板的
「PTY 控制台」图标打开。

- 默认在当前会话绑定机器人的有效工作区目录（`EffectiveWorkspace`）启动交互式 PTY；
  在 Windows 使用 ConPTY + PowerShell（`-NoLogo -NoProfile`），其他平台使用系统 `$SHELL`。
- 顶部显示起始目录和运行状态；可「重启」「中断 Ctrl+C」「清空显示」「关闭」。
  底部输入框按 Enter 发送一行，输出是纯文本控制台（去 ANSI 控制序列）。
- 切换会话时自动跟随新的工作区（同目录复用，不同目录重启）；关闭抽屉/停用插件/
  退出宿主会结束 PTY，避免孤儿 shell 进程。
- 宿主服务：`host.terminal.open`（参数由宿主从当前会话取 cwd）、`host.terminal.write`、
  `host.terminal.resize`、`host.terminal.close`。输出/退出通过插件事件 `terminal` 推送。
  终端的 `ui.caps` 只声明 `ui`，不进入 agent preset。

已知边界：这是行输入控制台，不是完整 VT 屏幕模拟器；不支持方向键/多光标等屏幕级交互，
ANSI 光标控制序列会被清理，长输出只保留尾部。需要完整终端可后续加 xterm 类渲染层。
