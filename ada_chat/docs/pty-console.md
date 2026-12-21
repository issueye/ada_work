# PTY 控制台插件

`ada_go/plugins/ui/pty-console/` 是桌面侧纯 UI 插件，`kind:"ui"`，槽位 `drawer.right`。
左侧「插件」面板点「PTY 控制台」后，从右侧滑出抽屉；它不铺遮罩，也不抢主对话输入。

## 默认目录

宿主从 `Host.snapshot()` 找当前会话绑定的机器人，取它的有效 cwd
（`BotInfo.Resolved`，即 `App.EffectiveWorkspace`）；因此默认就在当前会话的工作区。
切换会话时，`session` 事件会让插件再次 `host.terminal.open`：同一路径复用已有 PTY，
新路径自动结束旧进程并在新工作区启动。没有活动会话或没有可用目录时，界面显示原因。

## 宿主服务（`ui.capabilities`）

| 能力 | 参数 → 返回 | 作用 |
|---|---|---|
| `host.terminal.open` | 无 → `TerminalState` | 按当前会话工作区启动/复用 PTY shell（Windows 为 ConPTY + PowerShell `-NoLogo -NoProfile`；其它平台为 `$SHELL`） |
| `host.terminal.write` | `text: string` | 把行输入或控制字节（`\r`、`\u0003`）写入 PTY stdin |
| `host.terminal.resize` | `cols: int, rows: int` | 调整 PTY 尺寸（20–400 × 5–200） |
| `host.terminal.close` | 无 | 结束当前 PTY，幂等 |

`TerminalState` 含 `id/running/pid/cwd/shell/cols/rows/exitCode/error`。输出和退出通过
宿主 `EmitTo("pty-console", "terminal", …)` 推送：`{kind:"output",id,text}` 与
`{kind:"exit",id,exitCode,error?}`。ID 不匹配的迟到事件会被插件丢弃。
宿主在 `CloseDrawer`、`host.terminal.close`、停用/卸载插件和 `Host.Stop` 时回收 PTY。

## 界面

- 顶部显示「起始目录」、运行状态、重启/中断 Ctrl+C/清空显示/关闭。
- 输出区只看文本：清理 CSI/OSC 等 ANSI 控制序列，保留尾部 180000 字符；连续回车
  覆盖的光标动画不做完整 VT 重放，方向键屏幕编辑不在第一版范围内。
- 底部单行命令框按 Enter 发送 `文本 + \r`；Ctrl+C 通过「中断 Ctrl+C」发 `\u0003`。
- 重启、切换工作区或退出后重新打开会得到新会话并清空旧输出。

## 验证

- `ada_chat/internal/plugins/terminal_test.go`：真实 PTY 的启动/写入/回显、同目录复用、
  close 后新会话、切换工作区重启、`terminalWorkspace` 选择当前会话的 Resolved。
- `ada_chat/internal/ui/pty_console_test.go`：从插件托盘打开右侧抽屉、起始目录、关闭
  抽屉再重开、切换会话后跟随新工作区，以及通过界面输入 `type marker.txt` 读回文件内容。
- `go test ./...`、`go vet ./...` 与 `go run ./cmd/adat plugin build ../ada_go/plugins/ui/pty-console -write`
  是本地门禁。PTY 依赖 `github.com/aymanbagabas/go-pty v0.2.3`，原因与替代方案见
  ADR 0033。
