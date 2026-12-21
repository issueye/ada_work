# 通用进程 RPC（procplugin）

独立进程插件都放在 `ada_work/plugins/<name>/`。`ada_chat/procplugin` 是它们复用的
RPC 传输层，基于项目已有 `ada_go` 的 `control-rpc/wire` 行式 JSON 帧。

## 协议

1. 子进程只走 stdin/stdout 的 `wire` 帧；stderr 只写日志。
2. 客户端启动进程后发送 `hello`，应答包含：
   - `server` / `version` / `protocol` / `processId` / `extensions`
   - `methods: MethodInfo[]`，其中 `MethodInfo` 为 `{name,title,input}`。
3. 方法名来自 `hello.methods`，参数/返回值都是原始 JSON。比如 ada_kako 的
   `pty.open` 参数是 `{"cwd":"..."}`。`hello` 本身由 Server 处理，不需要业务方注册。
4. 进程主动推送的事件用 wire event 帧，例如 `terminal`。

## Server

`procplugin.NewServer(ServerInfo, in, out)`，随后：

- `HandleMethod(MethodInfo, Handler)`：登记公开方法（进入 `hello.methods`）；
- `HandleHidden(name, Handler)`：只给宿主内部收尾用，不公布；
- `Emit(event, payload)`：发送事件；
- `Serve()`：读请求并分发；返回后由调用方清理会话。

`Handler` 签名是 `func(context.Context, json.RawMessage) (json.RawMessage, error)`。

## Client

`procplugin.NewProcess(ProcessOptions{Executable, Args, OnEvent, OnLog})` 返回按需
启动的客户端：

- `Ensure(ctx)`：启动子进程并完成 `hello` 握手（可重试，失败自动清理）；
- `Methods()`：读取 `hello.methods`；
- `Invoke(ctx, method, params)` / `Call(ctx, method, params, out)`：按方法名调用；
- `PID()` / `Close()`：状态与关闭；进程退出后下一次请求自动重新启动。

进程生命周期不绑定单次调用 ctx（`exec.Command` 启动，ctx 只约束本次 RPC）；
Windows 子进程用 `HideWindow` 隐藏控制台但保留管道句柄。

## 在 ada_kako 中的使用

- `plugins/ada_kako/engine/worker.go` 用 `procplugin.Server` 注册 `engine.Methods()`
  里的方法；`hello` 回应 `server: ada_kako` 与动态接口清单。
- `ada_chat/internal/plugins/terminal_client.go` 只保留 terminalBackend 的字段
  适配；启动、握手、调用、事件和重启全部使用 `procplugin.Process`。
- `ada_chat` 的 `Host.exposeServices` 和 `Supervisor.handleTerminal` 都按
  `hello.methods` 动态建立 `host.pty.*` 映射，不维护写死的方法表。

## 新的独立进程插件

在 `plugins/<name>/` 建独立 Go 模块（沿用 `ada_chat/<name>` 的模块路径可引用
`ada_chat/procplugin`），入口读取 stdin/stdout 建 `Server`；宿主用
`procplugin.Process` 启动它并读 `Methods()`。新增方法只需在 Server 注册并加入
方法清单。
