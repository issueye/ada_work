# 通用进程 RPC（procplugin）

独立进程插件都放在 `ada_work/plugins/<name>/`。`ada_chat/procplugin` 是它们复用的
RPC 传输层，基于项目已有 `ada_go` 的 `control-rpc/wire` 行式 JSON 帧。

## 协议（protocol v2）

1. 子进程只走 stdin/stdout 的 `wire` 帧；stderr 只写日志。帧分四种：
   request / response / event / cancel，一行一条 JSON。
2. 客户端启动进程后发送 `hello`，应答包含：
   - `server` / `version` / `protocol` / `processId` / `extensions`
   - `methods: MethodInfo[]`，其中 `MethodInfo` 为 `{name,title,input}`。
3. **版本协商是硬校验，不做双协议兜底**：`ProcessOptions.ExpectProtocol`
   （0 表示现行 `procplugin.Protocol`，当前为 2）与 hello 的 `protocol`
   精确匹配；`MinVersion` 非空时 hello 的 `version` 不得更低。任一不符
   启动直接失败，错误报清期望与实际并要求重新构建 sidecar——旧 sidecar
   不会静默跑旧协议。protocol 升版即不兼容，宿主与 sidecar 须同批构建。
4. 方法名来自 `hello.methods`，参数/返回值都是原始 JSON。比如 ada_kako 的
   `pty.open` 参数是 `{"cwd":"..."}`。`hello` 本身由 Server 处理，不需要业务方注册。
5. 进程主动推送的事件用 wire event 帧，例如 `terminal`。
6. **取消传播**：客户端 `Invoke` 的 ctx 取消时，wire 发 cancel 帧
   `{"v":1,"x":"<请求 id>"}`，服务端对应 handler 的 ctx 随之取消；
   连接关闭同样取消全部在途 handler。取消是单向尽力而为、无响应：
   handler 不尊重 ctx 时仍会跑完，结果被客户端丢弃。长操作 handler
   必须尊重 ctx，短操作至少在入口检查 `ctx.Err()`，不感知的要在
   代码里标注（现状：computer_use 的截图/显示器枚举/script.run 步骤、
   ada_kako 的 `pty.read` 等待真正尊重；SSH/SFTP、虚拟桌面后端与
   鼠标键盘等短操作暂不感知，SSH 拨号自带超时）。

## Server

`procplugin.NewServer(ServerInfo, in, out)`，随后：

- `HandleMethod(MethodInfo, Handler)`：登记公开方法（进入 `hello.methods`）；
- `HandleHidden(name, Handler)`：只给宿主内部收尾用，不公布；
- `Emit(event, payload)`：发送事件；
- `Serve()`：读请求并分发；返回后由调用方清理会话。

`Handler` 签名是 `func(context.Context, json.RawMessage) (json.RawMessage, error)`，
ctx 为单请求上下文（见上文取消传播）。`ServerInfo.Protocol` 应填
`procplugin.Protocol`，`Version` 是 sidecar 自身版本，`Extensions`
公布宿主登记用的扩展名（如 `host.computer`、`host.pty`）。

## Client

`procplugin.NewProcess(ProcessOptions{Executable, Args, ExpectProtocol,
MinVersion, OnEvent, OnLog})` 返回按需启动的客户端：

- `Ensure(ctx)`：启动子进程并完成 `hello` 握手；
- `Methods()`：读取 `hello.methods`（未 ready 时返回 nil，不阻塞）；
- `Hello()` / `Extensions()`：最近一次成功握手的完整 hello 与扩展名，
  进程退出后保留，供诊断与扩展登记查询；
- `Invoke(ctx, method, params)` / `Call(ctx, method, params, out)`：按方法名调用，
  ctx 取消向 sidecar 发 cancel 帧；
- `PID()` / `Close()`：状态与关闭；进程退出后下一次请求自动重新启动。

启动是状态机而非一把大锁：`idle → starting → ready`，starting 失败回到
idle。并发 Ensure/Invoke 共享同一次启动结果；锁只护状态，spawn/hello
在锁外进行，`Methods`/`PID`/`Close` 不被 hello 阻塞。等待者的 ctx 只
约束本次等待，不拖累其他等待者；hello 本身有 30 秒上限。`Close` 在
starting 期间能杀掉卡在 hello 的进程并让等待者收到错误，之后下一次
请求立即重新启动。启动失败（崩溃、hello 超时、版本不符）不留残状态，
下一次请求重试。

进程生命周期不绑定单次调用 ctx（`exec.Command` 启动，ctx 只约束本次 RPC）；
Windows 子进程用 `HideWindow` 隐藏控制台但保留管道句柄。

## 在现有 sidecar 中的使用

- `plugins/computer_use/worker.go` 注册引擎方法，hello 回应
  `server: computer_use`、`extensions: ["host.computer"]`；宿主
  `ada_chat/internal/plugins/computer.go` 声明期望 protocol 与最低版本。
- `plugins/ada_kako/engine/worker.go` 注册 `engine.Methods()` 里的方法，
  hello 回应 `server: ada_kako`、`extensions: ["host.pty"]`；宿主
  `ada_chat/internal/plugins/terminal_client.go` 只保留 terminalBackend
  的字段适配并声明期望 protocol 与最低版本，启动、握手、调用、事件和
  重启全部使用 `procplugin.Process`。
- `ada_chat` 的 `Host.exposeServices` 和 `Supervisor.handleTerminal` 都按
  `hello.methods` 动态建立 `host.pty.*` 映射，不维护写死的方法表。

## 宿主侧登记表（ada_chat）

宿主侧有两张登记表，新增 sidecar / 反向扩展只加一条登记，不再逐处
写死：

- **sidecar 注册表** `ada_chat/cmd/ada_chat/sidecar.go` 的
  `sidecarSpecs`：每条登记含进程管理 id/名称/说明、hello 扩展名
  （`host.pty` / `host.computer` / `index`）、exe 定位（env 覆盖键 +
  程序名 + 源码目录，查找顺序见 `resolveSidecar`）、装配（`Use`）、
  状态（`Status`）、停止（`Stop`）、可选子会话行（`Sessions`，PTY
  的交互 shell）与可选动态说明行（`DetailFunc`，ada_index 的覆盖率/
  generation/模型状态）。进程管理列表与停止、桌面入口装配都由表驱动
  （`processes.go` / `main.go` 遍历登记），不再逐插件写分支。
  ada_index（`ADA_INDEX_EXE`，源码 `plugins/ada_index`）启动参数为
  `--data-dir <数据目录/index>`，语义模型开启且就绪时另加
  `--model-dir <数据目录/models/potion-code-16M-v2>`，关时不传
  （纯 BM25）；模型默认关、显式开启才下载并整文件 SHA256 校验
  （`internal/app/index_model.go`）。反向方法 `index.search/touch/
  status` 的 root 只认会话绑定的工作区，模型自带 root 被拒；首次
  search/touch 宿主 open-once 自动 `index.open`，不按会话引用计数，
  进程重启后下一次调用重开。
- **hello 扩展登记表** `ada_chat/internal/bot/hello_registry.go` 的
  `helloExtensions`：反向扩展的声明与 handler 注册单源化（注册即
  声明）。每条登记含声明名、声明侧（桌面直连 / 网关子 agent，两侧
  hello 扩展列表都从登记表生成）、静态方法全集或动态方法前缀
  （`host.pty.*` / `host.computer.*` 来自 sidecar `hello.methods`）、
  两侧注册函数。网关声明 `host.computer`、`memory` 与 `index`；
  `ask.request`
  在网关注册转发给手机但不声明，登记里以 `ForwardNote` 明示理由。
  门禁：声明了必须有同侧 handler、未声明注册必须有理由、实际注册
  方法必须落在登记内且静态方法一个不少（注册期核对打日志，
  `hello_registry_test.go` 守恒）。协议核心方法 `session.permission`
  不是扩展，不进登记表。

## 新的独立进程插件

在 `plugins/<name>/` 建独立 Go 模块（沿用 `ada_chat/<name>` 的模块路径可引用
`ada_chat/procplugin`），入口读取 stdin/stdout 建 `Server`
（`Protocol: procplugin.Protocol`）；宿主用 `procplugin.Process` 启动它、
声明 `ExpectProtocol`/`MinVersion` 并读 `Methods()`。新增方法只需在
Server 注册并加入方法清单；新增 sidecar 还要在宿主侧 `sidecarSpecs`
加一条登记（见上），要向 agent 暴露反向扩展则在 `helloExtensions`
加一条。
