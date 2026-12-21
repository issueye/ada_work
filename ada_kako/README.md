# ada_kako

独立桌面终端项目（本地控制台 / SSH / SFTP）。

- 独立入口：`go run .`（仓库内调试时）或构建 `ada_kako`；窗口标题与会话副标题使用 ada_kako。
- 目前 `main.go` 仍是抽离第一阶段：复用 `ada_chat/internal/ui` 的独立插件窗口视图与
  `ada_chat/internal/plugins` 的 PTY/SSH/SFTP 服务，打开 `window.main` 的 `pty-console` UI。
  后续把窗口宿主/UI/后端逐步移入本目录；对外 RPC 仍通过 `host.pty.*`（旧
  `host.terminal.*` 兼容别名）接入 ada_chat，独立 `ada_pty` 进程用于 `ada_chat` 侧远程调用。
- 功能入口：本地终端必须显式输入目录；`SSH 连接` 支持 host/port/user/password；
  SSH 会话的 `SFTP 文件` 面板支持目录列表、文本读取与保存。
- 插件根可用 `ADA_KAKO_PLUGINS` 指定；默认从源码相对路径 `../ada_go/plugins` 加载。
