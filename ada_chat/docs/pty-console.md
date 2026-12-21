# PTY 控制台插件

`ada_go/plugins/ui/pty-console/` 是 `kind:"ts"` 的全栈插件：`plugin.ts` 给 agent 注册
`pty_*` 工具，`ui/PtyConsole.tsx` 是桌面界面，槽位 `drawer.right`。
左侧「插件」面板点「PTY 控制台」后，从右侧滑出抽屉；它不铺遮罩，也不抢主对话输入。

## 默认目录

宿主从 `Host.snapshot()` 找当前会话绑定的机器人，取它的有效 cwd
（`BotInfo.Resolved`，即 `App.EffectiveWorkspace`）；因此默认就在当前会话的工作区。
切换会话时，`session` 事件会让界面再次 `host.terminal.open`：同一路径复用已有 PTY，
新路径自动结束旧进程并在新工作区启动。没有活动会话或没有可用目录时，界面显示原因。
agent 工具调 `terminal.open` 时则按调用方 RPC 会话绑定的机器人计算 cwd。

## 桌面宿主服务（`ui.capabilities`）

| 能力 | 参数 → 返回 | 作用 |
|---|---|---|
| `host.terminal.open` | 无 → `TerminalState` | 按当前会话工作区启动/复用 PTY shell（Windows 为 ConPTY + PowerShell `-NoLogo -NoProfile`；其它平台为 `$SHELL`） |
| `host.terminal.write` | `text: string` | 把行输入或控制字节（`\r`、`\u0003`）写入 PTY stdin |
| `host.terminal.resize` | `cols: int, rows: int` | 调整 PTY 尺寸（20–400 × 5–200） |
| `host.terminal.close` | 无 | 结束当前 PTY，幂等 |

`TerminalState` 含 `id/running/pid/cwd/shell/cols/rows/exitCode/error/output`；`output`
只由 `terminal.read` 返回上次读取后的新输出（最多 128 KiB 尾部），并向模型裁剪展示。
界面读事件、工具读增量 buffer，两者互不消费对方的输出。
输出和退出通过宿主 `EmitTo("pty-console", "terminal", …)` 推送：
`{kind:"output",id,text}` 与 `{kind:"exit",id,exitCode,error?}`；ID 不匹配的迟到事件会被丢弃。
宿主在 `CloseDrawer`、`host.terminal.close`、停用/卸载插件和 `Host.Stop` 时回收 PTY。

## Agent 工具（`pty-console/plugin.ts`）

| 工具 | 参数 | 作用 |
|---|---|---|
| `pty_open` | 无 | 在当前 RPC 会话绑定机器人的工作区打开/复用桌面右侧的同一份 PTY |
| `pty_write` | `text`, `enter?`（默认 true） | 写入文本并默认追加 `\r`；`enter:false` 可发 `\u0003` 等原始控制字节 |
| `pty_read` | `waitMs?`（默认 500，最大 20000） | 返回上次读取后的新输出、运行状态与退出码；没有输出时等待信号而非轮询 |
| `pty_resize` | `cols`, `rows` | 调整 PTY 尺寸 |
| `pty_close` | 无 | 关闭当前 PTY；会话保留，可再次 `pty_open` |

这些工具**不会绕过桌面**：它们经 `ada:host.invoke` 的 `terminal` 扩展到
`ada_chat/internal/bot/terminal_host.go`，由 `Supervisor` 用 RPC 会话绑定的机器人
核对工作区，再调 `Host.TerminalOpenAt/Read/Write/Resize/Close`。`rpcclient.Hello`
把 `terminal` 加入 extensions；未声明该扩展或桌面终端未就绪时工具返回 denied/错误。
桌面共享同一份控制台：模型通过工具写入的内容会出现在右侧抽屉，用户也可以继续输入。

插件另带技能「PTY 控制台使用说明」，说明何时使用真实交互终端以及读写/中断流程。

## 界面

- 顶部显示「起始目录」、运行状态、重启/中断 Ctrl+C/清空显示/关闭。
- 输出区只看文本：清理 CSI/OSC 等 ANSI 控制序列，保留尾部 180000 字符；连续回车
  覆盖的光标动画不做完整 VT 重放，方向键屏幕编辑不在第一版范围内。
- 底部单行命令框按 Enter 发送 `文本 + \r`；Ctrl+C 通过「中断 Ctrl+C」发 `\u0003`。
- 重启、切换工作区或退出后重新打开会得到新会话并清空旧输出。

## 验证

- `ada_chat/internal/plugins/terminal_test.go`：真实 PTY 的启动/写入/回显、同目录复用、
  close 后新会话、切换工作区重启、增量读取、`terminalWorkspace` 选择当前会话的 Resolved。
- `ada_chat/internal/ui/pty_console_test.go`：从插件托盘打开右侧抽屉、起始目录、关闭
  抽屉再重开、切换会话后跟随新工作区，以及通过界面输入 `type marker.txt` 读回文件内容。
- `ada_chat/internal/bot/terminal_host_test.go`：真实 Host + Supervisor 的 terminal 扩展
  用 RPC 会话身份选工作区，并读到真实 PTY 输出。
- `ada_go/platform/bridge/pty_console_helper_test.go`：`pty_*` 工具注册、回车/控制键、
  ANSI 清理、resize/close 参数透传和缺少 terminal 扩展时拒绝。
- `go test ./...`、`go vet ./...` 与 `go run ./cmd/adat plugin build ../ada_go/plugins/ui/pty-console -write`
  是本地门禁。PTY 依赖 `github.com/aymanbagabas/go-pty v0.2.3`，原因与替代方案见
  ADR 0033。
