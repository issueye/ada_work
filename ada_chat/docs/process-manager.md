# 进程管理

`ada_go/plugins/ui/process-manager/` 是内置纯 UI 插件（`kind:"ui"`，`page.main`），从左侧
插件面板的「进程管理」进入。它只列 **ada_chat 自己启动或管理的进程**，不扫描系统进程表。
页面（`ProcessManager.tsx`）显示每个进程的名字、kind、PID、状态、工作区和说明；可结束
的行提供「结束此进程」，走 `AlertDialog` 二次确认后调 `host.processes.stop`。刷新按钮
重新调用 `host.processes.list`。

## 进程来源

`ada_chat/cmd/ada_chat/processes.go` 汇总并注入 `Host.SetProcessHooks`：

| kind | id | 来源 | 状态/说明 |
|---|---|---|---|
| `self` | `self` | `os.Getpid()` + `app.VersionText()` | 宿主主进程；不可结束 |
| `agent` | `agent:<InstanceInfo.Key>` | `bot.Supervisor.Instances()`（新增 `InstanceInfo.Key`） | PID、Bot 数、工作区、错误；可结束 |
| `pty-worker` | `pty-worker` | `Host.TerminalProcessStatus()`，独立 `ada_pty` 进程 | 未启动/运行中；运行中可结束 |
| `pty-shell` | `pty:<会话 id>` | `Host.TerminalSessions()`（仅 worker 运行时） | 各 PTY shell 的 PID、cwd、shell、运行状态；可结束 |

`ProcessInfo` 的 JSON 字段是 `id/kind/name/pid/state/workspace/detail/stoppable`。状态中文
显示为运行中/启动中/异常/已停止/未启动。`listManagedProcesses` 不会为了列进程主动启动
未运行的 `ada_pty`（仅查看 `TerminalProcessStatus`；只有 worker 已运行才取终端列表）。

## Host 服务

| 能力 | 参数 | 作用 |
|---|---|---|
| `host.processes.list` | 无 → `ProcessInfo[]` | 调注入的 `procList` 汇总 |
| `host.processes.stop` | `{id}` → `{ok,id}` | 调注入的 `procStop`；空 id/未就绪/未知 id 报错 |

`cmd/ada_chat/processes.go` 的 `stopManagedProcess` 按 id 分派：`agent:<key>` 走
`Supervisor.StopInstance(key)`（逐个调用现有 `Stop`，最后一个成员离开时原有清理杀进程并
停止自动重启）；`pty-worker` 走 `Host.StopTerminalProcess()`（`terminalClient.closeAll`
结束全部 shell 并关闭 `ada_pty`）；`pty:<id>` 走 `Host.TerminalClose(id)`；`self` 拒绝。
未知 id 和非法 id 返回错误。

## 测试与边界

- `TestProcessManagerListsManagedProcessesAndStops`：用注入的 hooks 打开 `page.main`，
  断言页面列出四类进程、显示 PID/状态/说明，并走完「结束此进程→确认结束→stop 收到 id」；
  返回对话后 `PageOwner` 清空。
- `Supervisor.Instances()` 原 `Workspace/PID/Bots/State/Err` 不变，加 `Key` 供管理定位；
  `StopInstance` 复用现有逐成员 `Stop`，不新增第二套杀进程路径。
- 此页不展示/结束非 ada_chat 管理的系统进程，也不能结束宿主自身。
- PTY 进程的 RPC 与进程启动边界见 [pty-console.md](pty-console.md)。
