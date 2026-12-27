# PTY 控制台插件（独立 ada_pty 进程 + 多会话）

## 运行形态

- `plugins/ada_kako/cmd/ada_pty/main.go` 是独立可执行程序 `ada_pty(.exe)`，和 `ada_chat`
  同在 `bin/`；桌面宿主用 `Host.UseTerminalProcess(exe)` 把终端后端换成
  `terminalClient`（`internal/plugins/terminal_client.go`）。它只做 terminalBackend
  适配，启动/握手/调用/事件统一走公共 `ada_chat/procplugin`（`Process` 与 `Server`，
  详见 `docs/process-rpc.md`）。进程内 manager 保留作单元测试/嵌入兼容。
- 进程 ID 是 **`pty`**。接入的是项目现有 `control-rpc/wire` 行式 JSON RPC（与 agent
  同源）：`ada_pty` 读 stdin、写 stdout。`procplugin.Server` 处理 `hello` 并按
  `engine.Methods()` 公布的 `pty.open/list/snapshot/read/write/resize/close/clear、
  pty.ssh.open、pty.sftp.list/read/write/download/upload` 分发；`terminal` 事件（output/exit/open/closed，带会话 id）
  经 wire event 推回。`procplugin.Process` 按需启动进程、校验 hello，出错或进程结束
  后下一请求可重起。
- 对外命名 `host.<进程名ID>.*`：UI 插件调用 `ctx.api.call('host','pty.open',…)`，
  `ui.capabilities` 使用通配 `host.pty.*`。agent 反向扩展的 `rpcclient.Hello.extensions`
  声明 `host.pty`，`plugin.ts` 用 `invoke("host.pty.…")`。
- 接口映射类似 MCP 的 tools/list：ada_kako 的 `hello.methods` 公布 `MethodInfo[]`
  （`name/title/input`），`Host.exposeServices` 按清单逐条把 `host.<name>` 映射到
  `engine.Manager.Invoke(name, rawJSON)`；`Supervisor.handleTerminal` 同样按清单动态
  `rpc.Handle("host.pty."+suffix, …)`，并统一经 `Host.TerminalInvoke` 透传。新增/改名
  engine 方法只需改 worker 的方法表；UI 插件 `ui.capabilities` 用 `host.pty.*` 通配，
  不再在 ada_chat 里维护一组写死的方法名。另有 `host.pty.methods` 暴露当前清单。
- 进程退出、`Host.Stop`、`Unload("pty-console")` 会 `proc.shutdown` 钩子关全部 PTY 并关闭连接/进程；
  所有交互 shell 的最后回收在 `ada_pty` 的 `RunTerminalWorker` 返回前 `m.closeAll()`。

## 独立窗口槽位 `window.main` 与多会话

- `ada_t/plugin.SlotWindowMain = "window.main"`；`ada_chat` 注册该槽位，`ui.NewPluginWindow`
  提供独立视图，`trayApp.openPluginWindow` 管理每插件一个原生窗口（系统标题栏、位置
  尺寸记忆、跨窗口 Invalidate）。PTY 插件从 `drawer.right` 迁到 `window.main`；主窗
  `dispatch` 会 invalidate 已开的窗口。窗口关掉只销毁窗口，会话仍保留；重开可回放。
- `terminalManager.sessions` 按自增整数 id 管理多会话：每次 `open` 新建，list/snapshot/
  read/write/resize/close/clear 都按 id；每会话有独立 PTY、cwd、128 KiB 未读尾部与
  192 KiB transcript 尾部。`close(id)` 只结束一个并广播 `closed`；`closeAll` 用于
  停用插件/退出宿主。事件 `output`/`exit`/`open`/`closed` 都按 id 路由。
- `PtyConsole.tsx`：页头一行（图标 + 标题 + 运行状态/shell/PID/会话数 + 新建会话/
  SSH 连接/… 菜单），顶部标签页多会话（状态点 + 目录名 + 未读圆点 + × 关闭，改名在
  … 菜单），终端区是 `ui/vt.ts` 的 VT 真终端渲染（ANSI 颜色/光标/备用屏/回车覆盖，
  等宽字体 + 光标块），底部输入条（Tab 补全/↑↓ 历史/Ctrl 芯片、多行粘贴确认）与
  状态行（cwd · 列×行 · UTF-8）；搜索输出过滤高亮、复制全部输出、清空/重启/关闭
  收进 … 菜单。SSH 的 SFTP 是右侧抽屉（上级目录、行式多行编辑、脏标记、覆盖确认、
  上传/下载）。新会话默认仍取当前活动会话绑定机器人的 `EffectiveWorkspace`。
  关闭窗口不销毁 adapter 会话状态；停用/退出才全回收。
- 窗口尺寸：插件界面拿不到窗口尺寸，`ui/plugin_window.go` 在内容尺寸变化时经
  `Host.NotifyWindowSize` 发 `window.resize` 事件（{width,height} DIP，只发给窗口
  所属插件）；PTY 控制台按等宽字宽估算列行并调用 `pty.resize` 跟随。
- 打开窗口的发 `open` 时机：先把窗口登记、显示，再 `Host.Open(owner)` 并显式 Invalidate，
  避免之前「0 个会话」的首帧状态不刷新问题。`PtyConsole.tsx` 用 `ctx.on('open', …)`
  重新 list 并在空时按当前工作区创建首会话。

## 桌面宿主服务（`ui.capabilities`）

| 能力 | 参数 → 返回 | 作用 |
|---|---|---|
| `host.pty.open` | `{cwd?}` → `TerminalState` | 新建会话；不传 cwd 取当前活动会话的 `EffectiveWorkspace` |
| `host.pty.list` | 无 → `TerminalState[]` | 所有现存会话摘要 |
| `host.pty.snapshot` | `{id}` → `TerminalState` | 状态 + `transcript` 最近输出 |
| `host.pty.read` | `{id, waitMs}` → `TerminalState` | 该会话上次读取后的新输出（最多等 waitMs，20s 内） |
| `host.pty.write` | `{id, text}` | 写入输入/控制字节 |
| `host.pty.resize` | `{id, cols, rows}` | 调整 PTY 尺寸（20–400 × 5–200） |
| `host.pty.close` | `{id}` | 结束该会话 |
| `host.pty.clear` | `{id}` | 清界面 `transcript`，不动未读输出 |
| `host.pty.ssh.open` | `{host,port,user,password,cols?,rows?}` → `TerminalState` | 打开 SSH 会话（密码只走内存） |
| `host.pty.sftp.list` | `{id,path}` → `{path,entries}` | 浏览远程目录 |
| `host.pty.sftp.read` / `write` | `{id,path}` / `{id,path,text}` | 读写远程文本文件（上限 1 MiB） |
| `host.pty.sftp.download` / `upload` | `{id,path,localPath,overwrite?}` → `{bytes,path}` | 流式下载/上传；目标已存在且未确认覆盖时报错 |
| `host.pty.copy` | `{text}` → `true` | 桌面宿主登记：写系统剪贴板（ada_pty 进程不碰剪贴板） |

`TerminalState` 含 `id/running/pid/cwd/shell/cols/rows/exitCode/error/output/transcript`；
`host.pty.read` 用 `output`，`host.pty.snapshot` 用 `transcript`。`TerminalEvent` 的捕获
在 `terminalClient` 里解 wire `terminal` 事件再 `EmitTo("pty-console", …)`。

## Agent 工具（`pty-console/plugin.ts`）

| 工具 | 参数 | 作用 |
|---|---|---|
| `pty_open` | 无 | 按调用方 RPC 会话绑定的机器人工作区新建 PTY，返回增量 id |
| `pty_list` | 无 | 列出全部会话 id/状态/cwd |
| `pty_write` | `id`, `text`, `enter?`（默认 true） | 写入并默认追加 `\r`；`enter:false` 可发 `\u0003` 等控制字节 |
| `pty_read` | `id`, `waitMs?`（默认 500，最大 20000） | 返回该会话新输出、运行状态与退出码；事件信号等待非轮询 |
| `pty_resize` | `id`, `cols`, `rows` | 调整该会话尺寸 |
| `pty_close` | `id` | 结束该会话，其它会话不受影响 |

`ada:host.invoke` 会补 `sessionId`（调用身份，保留键），PTY 会话 id 叫 `id`。Supervisor
把调用方 RPC 会话绑定的机器人工作区解析后，经客户端请求 `ada_pty`；`terminal.list`
额外注册为 `host.pty.list`。Hello 声明 `host.pty` 与旧 `terminal` 扩展。
插件带技能「PTY 控制台使用说明」。

## 进程管理集成

`cmd/ada_chat/processes.go` 的 `listManagedProcesses` 汇总：宿主自身（self）、
`Supervisor.Instances()` 的 Agent 工作区进程（agent:<key>）、独立 `ada_pty` 服务
（pty-worker）及其各 PTY shell（pty:<id>）。`SetProcessHooks` 把 list/stop 注入 Host，
UI 插件 `process-manager`（page.main）经 `host.processes.list` / `host.processes.stop`
列出与结束受管进程；`StopInstance` 结束一个工作区的全部成员进程后由现有 supervisor
清理并停止自动重启。进程管理只列 ada_chat 管理的进程，不扫系统进程表。

## 验证

- `ada_chat/internal/plugins/terminal_test.go`：真实 PTY 两会话独立写读、关闭隔离、
  snapshot 回放与增量读取/清 transcript。
- `ada_chat/internal/plugins/terminal_client_test.go`：`go build ./cmd/ada_pty` 后走真实
  子进程 stdin/stdout `control-rpc/wire` 的 hello/open/write/read/snapshot/list/close/
  closeAll；并验证 `Host.UseTerminalProcess` 与 `TerminalProcessStatus`。
- `ada_chat/internal/ui/pty_console_test.go`：window.main 托盘回调、不占 drawer、默认工作区、
  新建多会话并用标签切换、菜单关闭当前不结束其它、界面命令输入读回、ANSI/回车覆盖
  渲染与搜索过滤、720×480 窄窗不挤叠。VT 解析器单测在
  `ada_go/plugins/ui/pty-console/vt.test.ts`（`node --test` 直跑）。
- `ada_chat/internal/bot/terminal_host_test.go`：真实 Host + Supervisor 的 host.pty 扩展
  按两个 RPC 会话身份建两个工作区 PTY、list 返回两个、关一个剩余一个。
- `ada_chat/internal/ui/process_manager_test.go`：page.main 进程页列出受管进程、结束流程
  走确认框与 `host.processes.stop`。
- `ada_go/platform/bridge/pty_console_helper_test.go`：6 个 pty 工具注册；`pty_list`；
  各工具按 `id` 传参、默认回车/控制键、ANSI 清理、缺 `host.pty` 扩展拒绝。
- `go test ./...`、`go vet ./...` 与 `go run ./cmd/adat plugin build ../ada_go/plugins/ui/pty-console -write`
  是本地门禁。PTY 依赖 `github.com/aymanbagabas/go-pty v0.2.3`，见 ADR 0033。
