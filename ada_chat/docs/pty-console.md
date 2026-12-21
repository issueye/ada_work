# PTY 控制台插件

`ada_go/plugins/ui/pty-console/` 是 `kind:"ts"` 的全栈插件：`plugin.ts` 给 agent 注册
`pty_*` 工具，`ui/PtyConsole.tsx` 是独立窗口界面。清单在 `ui.slots` 里贡献
**`window.main`** 槽位——宿主为它新建原生窗口，窗口里只画这个插件，不占主窗口对话区；
如果窗口已开，再次从左侧「插件」面板点「PTY 控制台」只聚焦已有窗口。

## 独立窗口槽位 `window.main`

- `ada_t/plugin` 标准常量 `SlotWindowMain = "window.main"`；`ada_chat/internal/plugins`
  注册该槽位并用 `DrawOwned(c, SlotWindowMain, owner)` 只画该插件自己的窗口组件。
- 主窗口 `UI.SetOpenPluginWindow` 注入 `trayApp.openPluginWindow`：按插件 id 记住
  `pluginWins/pluginViews`，原生 `mygo.NewWindow` 用系统标题栏、`StateKey =
  ada-chat-plugin-window-<id>` 记住位置尺寸；窗口 1060×720、最小 720×480。
- `ui.NewPluginWindow(a, owner)` 是独立视图（`standalonePlugin`）；`Root` 只画一个 grow
  容器里的该插件窗口组件，并负责 `Publish` 快照/`SyncTheme`，不走主窗口的侧栏与快捷键。
  开窗或重开时会 `EmitTo(owner, "open")`；组件用 `ctx.on('open', …)` 刷新会话表。
- 主窗口 `dispatch` 额外调用 `invalidatePluginWindows()`，让插件树更新后独立窗口也重绘。
- 关窗只销毁窗口视图，PTY 会话仍由宿主管理器保留；重新打开可以回放原输出。停用插件
  或退出宿主会关闭全部 PTY。窗口里的「关闭终端」才显式结束当前标签。

## 多会话

`terminalManager.sessions` 以自增整数 id 为索引（`TerminalState.ID`），每个会话独立
PTY、shell、cwd、输出缓冲、未读游标与退出状态；`open` 每次新建，不再同目录复用顶替。
`list` 按 id 升序返回摘要；`snapshot(id)` 返回 `transcript` 供切换标签/重开窗口回放；
`read(id, wait)` 返回只属于该会话的未读输出；`close(id)` 只结束该会话并广播 `closed`。
`clearTranscript(id)` 只清界面回放（`host.terminal.clear`），不动 agent 的未读数据。

`TerminalState` 含 `id/running/pid/cwd/shell/cols/rows/exitCode/error/output/transcript`。
广播仍是 `EmitTo("pty-console", "terminal", …)`：`output`（文本）、`exit`（退出码/错误）、
`open`（新建 id）、`closed`（显式关闭 id）；插件按事件 id 路由到对应会话。宿主在
`Host.Stop` 和 `Unload("pty-console")` 时 `closeAll()`。

## 桌面宿主服务（`ui.capabilities`）

| 能力 | 参数 → 返回 | 作用 |
|---|---|---|
| `host.terminal.open` | `{cwd?}` → `TerminalState` | 新建会话；不传 cwd 取当前活动会话绑定机器人的 `EffectiveWorkspace` |
| `host.terminal.list` | 无 → `TerminalState[]` | 所有现存会话摘要 |
| `host.terminal.snapshot` | `{id}` → `TerminalState` | 状态 + `transcript` 最近输出 |
| `host.terminal.read` | `{id, waitMs}` → `TerminalState` | 该会话上次读取后的新输出（最多等 waitMs，20s 内） |
| `host.terminal.write` | `{id, text}` | 写入输入/控制字节 |
| `host.terminal.resize` | `{id, cols, rows}` | 调整 PTY 尺寸（20–400 × 5–200） |
| `host.terminal.close` | `{id}` | 结束该会话 |
| `host.terminal.clear` | `{id}` | 清界面 `transcript`，不动未读输出 |

## Agent 工具（`pty-console/plugin.ts`）

| 工具 | 参数 | 作用 |
|---|---|---|
| `pty_open` | 无 | 按调用方 RPC 会话绑定的机器人工作区**新建** PTY，返回增量 id |
| `pty_list` | 无 | 列出全部会话 id/状态/cwd |
| `pty_write` | `id`, `text`, `enter?`（默认 true） | 写入并默认追加 `\r`；`enter:false` 可发 `\u0003` 等控制字节 |
| `pty_read` | `id`, `waitMs?`（默认 500，最大 20000） | 返回该会话新输出、运行状态与退出码；事件信号等待非轮询 |
| `pty_resize` | `id`, `cols`, `rows` | 调整该会话尺寸 |
| `pty_close` | `id` | 结束该会话，其它会话不受影响 |

这些工具走 `ada:host.invoke` 的 `terminal` 扩展（参数 `sessionId` 由桥自动补；PTY 会话 id
叫 `id`，不能与 `sessionId` 混用）：`rpcclient.Hello` 声明 `terminal`，Supervisor 的
`handleTerminal` 解析调用方 RPC 会话身份后用其绑定机器人的工作区，再调 Host 的
`TerminalOpenAt/TerminalSessions/TerminalRead/TerminalWrite/TerminalResize/TerminalClose`。
`terminal.list` 是 Supervisor 扩展额外注册的方法。未声明 terminal 扩展或桌面终端未就绪
时工具返回 denied/error。插件带技能「PTY 控制台使用说明」。

## 界面

- `PtyConsole.tsx` 用 `window.main` 独立窗口；左侧 `a-for` 渲染全部会话卡片（点击切换），
  顶部「新建会话」，右侧显示当前标签的起始目录/状态/输出和重启、中断、清空、关闭终端按钮。
  底部单行输入按 Enter 发送 `文本 + \r`。
- 切换标签时调用 `terminal.snapshot` 回放该会话 transcript；`terminal` 事件按 id 增量
  追加各个 `state.outputs[id]`；退出状态写入对应会话摘要。清空只清当前标签回放。
- 输出区只看文本：清理 CSI/OSC 等 ANSI 控制序列，保留尾部 180000 字符；行输入控制台，
  不是完整 VT 屏幕模拟器（方向键/光标重排等屏幕级交互不第一版范围内）。
- 窗口关闭/重开不清会话；面板里的「重启」先关当前 id，再以其 cwd 新建同目录会话。

## 验证

- `ada_chat/internal/plugins/terminal_test.go`：真实 PTY 的两会话独立写读、关闭一个不
  影响另一个、snapshot 回放与增量读取/清 transcript。
- `ada_chat/internal/ui/pty_console_test.go`：window.main 托盘回调、不占 drawer、默认工作区、
  新建多会话并用标签切换、关闭当前不结束其它，以及界面命令输入读回。
- `ada_chat/internal/bot/terminal_host_test.go`：真实 Host + Supervisor 的 terminal 扩展
  按两个 RPC 会话身份建两个工作区 PTY、list 返回两个、关一个剩余一个。
- `ada_go/platform/bridge/pty_console_helper_test.go`：6 个 pty 工具注册；`pty_list`；
  各工具按 `id` 传参、默认回车/控制键、ANSI 清理、缺 terminal 扩展拒绝；磁盘 TS 清单
  的 third-party 信任不声明旧 `caps:["ui"]`。
- `go test ./...`、`go vet ./...` 与 `go run ./cmd/adat plugin build ../ada_go/plugins/ui/pty-console -write`
  是本地门禁。PTY 依赖 `github.com/aymanbagabas/go-pty v0.2.3`，见 ADR 0033。
