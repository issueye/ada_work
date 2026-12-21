# ADR 0033：PTY 控制台引入 go-pty

- 状态：**已接受**
- 日期：2026-12-21
- 复议日期：2027-06-30
- 相关：AGENTS §5.2/§5.3/§12、`ada_chat/docs/pty-console.md`、`ada_chat/internal/plugins/terminal.go`

## 1. 背景

桌面需要「PTY 控制台」：右侧抽屉里运行一个可交互的 shell，默认在当前会话绑定的
工作区目录启动，能键入命令、看到输出、重启和中断。需求的是**伪终端**而不是把
一次性命令的输出贴到页面上：shell 要感知自己是控制台，才能有连续的提示符、
行编辑、颜色/宽度的控制序列与存活会话。

Go 标准库没有跨平台的伪终端 API；`os/exec` 的 stdin/stdout 管道在 Windows 上无法
等价替代 ConPTY，也不能得到 Unix 的终端属性。现有 `seam/shell.Open` 是给 agent
插件用的受管 stdio，方向是 agent→子进程，不能拿来给桌面 UI 的交互组件接管；
UI 插件自身也不能直接 exec。

## 2. 决策

只在 `ada_chat` 侧引入 `github.com/aymanbagabas/go-pty v0.2.3`。它是纯 Go、跨平台：
Windows 走 `CreatePseudoConsole`/`CreateProcess` 的 ConPTY+PROC_THREAD_ATTRIBUTE，
Unix 复用 `creack/pty` 和 PTY 属性。宿主用它将 shell 进程、PTY 输入输出与退出状态
封装成 `terminalManager`，再通过 `host.terminal.*` 能力暴露给 `pty-console` UI 插件。

- 该依赖只影响桌面二进制；`ada_go` 的 agent/headless 二进制和 preset 不引入它，
  模型也拿不到 `host.terminal.*`。
- PTY 入口由用户从插件托盘显式打开，它是本机用户自己的终端，不是模型工具。
  管道路径没有额外的权限提升；Windows 优先用系统 PowerShell，不带用户 profile。
- `terminalManager` 负责限制输入长度/尺寸、会话复用与关闭回收；ANSI 序列仅在 UI
  展示时清理，不改写 PTY 字节流。

## 3. 替代方案

1. **`os/exec` + stdin/stdout 管道**：不需要依赖，但没有真正 PTY——Windows 上没有
   ConPTY 语义，Unix 拿不到 TTY，提示符/行编辑/终端宽度的输出会断裂。否决。
2. **自写 `golang.org/x/sys/windows` ConPTY + Unix `/dev/ptmx` 代码**：可以少一个
   模块依赖，但需要自己管理伪控制台句柄、属性列表、平台差异和管道生命周期；
   会复制成熟库的实现，维护面更大。否决。
3. **只支持 Windows 的 `UserExistsError/conpty`**：实现更短，但没有 Unix 路径，
   与项目已有的 Windows/macOS/Linux 构建门禁不一致；go-pty 已把两侧接口统一。
4. **继续用 `seam/shell.Open`**：它是 agent 进程内的受管 stdio，不是真的 PTY，
   也不能被桌面 UI 的同步组件直接调用。否决。

## 4. 影响

- `ada_chat/go.mod` 新增直接依赖 `go-pty v0.2.3`，以及它带来的 `creack/pty v1.1.24`、
  `u-root v0.16.0` 和 `golang.org/x/crypto v0.59.0`；`golang.org/x/sys` 已在模块中。
  无 CGO 新要求，Windows 发行二进制体积影响可忽略。
- 新增 `ada_chat/internal/plugins/terminal.go` 宿主服务、`pty-console` 插件与一个真实
  ConPTY 测试。进程只在用户打开控制台时启动；关抽屉、停用插件、宿主退出都会关闭。
- 第一版是行输入控制台，不实现完整 VT 屏幕模拟（方向键编辑/光标重排等），
  README 已注明边界；不影响后续替换渲染层。

## 5. 回滚

删除 `ada_go/plugins/ui/pty-console/`、`ada_chat/internal/plugins/terminal*.go`、宿主
的 `host.terminal.*` 暴露和 `go.mod/go.sum` 中的依赖后 `go mod tidy`；恢复
`builtinIDs`/分类/图标登记即可。无持久化格式与数据库迁移。
