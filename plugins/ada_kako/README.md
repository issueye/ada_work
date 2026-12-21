# ada_kako

独立进程插件目录 `ada_work/plugins/ada_kako/`（本地控制台 / SSH / SFTP）。后续独立进程
插件都放 `ada_work/plugins/<name>/`。

- 独立入口：`go run .`（仓库内调试时）或构建 `ada_kako`；窗口标题与会话副标题使用 ada_kako。
- `engine/` 是已从 ada_chat 抽出的公共终端引擎：多会话本地 PTY、SSH PTY、SFTP 浏览/
  文本读写与 wire RPC worker 均由这里实现；`ada_chat/internal/plugins/terminal.go`
  只剩 Host 参数适配与事件转发，`ada_chat/internal/plugins/terminal_client.go`
  实现 `engine.Backend`。`ada_chat` 通过 `host.pty.*`（旧 `host.terminal.*` 兼容别名）
  调用，独立 `ada_pty` 进程入口也已移到 `plugins/ada_kako/cmd/ada_pty`。
- `main.go` 仍复用 `ada_chat/internal/ui` 的独立插件窗口视图与插件宿主来打开
  `window.main` 的 `pty-console` UI；窗口宿主/UI 本身还需后续继续迁入。
- 功能入口：本地终端必须显式输入目录；`SSH 连接` 支持 host/port/user/password；
  SSH 会话的 `SFTP 文件` 面板支持目录列表、文本读取与保存。
- 插件根可用 `ADA_KAKO_PLUGINS` 指定；默认从源码相对路径 `../../ada_go/plugins` 加载。
