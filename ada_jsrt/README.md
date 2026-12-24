# ada_jsrt

`ada_jsrt` 是一个**不依赖 Node、不依赖 CGO** 的脚本执行层：用 esbuild 把 TypeScript 降级成 ES2022，用 [moejs](https://github.com/MoeForge/moejs) 在 Go 进程内执行，并按 Node 的常用形状补齐内置模块与文件系统能力。

本库从 `ada_go_v2/platform/{compile,jsrt}` 抽出，作为可被多个宿主复用的独立 Go 模块。它只依赖 `moejs`、`esbuild` 与标准库。

运行时核心（编译、事件循环、Node 兼容层、权限）不认识任何 agent/内核概念；但 `jsrt.Host` 里另有一组为 Ada 宿主准备的桥接回调（`plan` / `session` / `llm` / `subagent` / `jobs` / `rpc` 等，见「宿主能力」）。本库只负责把它们挂到 `__adaHost.*` 上并做 JSON 转发，语义与实现都在宿主侧，对应的 `ada:xxx` 模块也由宿主注册。

## 包结构

| 包 | 职责 |
| --- | --- |
| `compile` | 逐文件 TS/TSX → ES2022 ESM；产出可落盘、可摘要校验的 `Artifact` |
| `jsrt` | 运行时：每个实例一个 moejs Runtime、一个专属 goroutine、一个事件循环与宿主能力桥 |
| `jsrt/nodemods` | 自建的 Node 内置模块（`embed` 的 ESM 源码） |
| `mmnode` | **只跑 TS 的迷你运行时**：程序语义（argv/cwd/console/退出码）、从磁盘装载、本地宿主、父子 IPC（`serve`/`Spawn`/`Serve`）。见 [`docs/mmnode-design.md`](docs/mmnode-design.md) |
| `ipc` | 最小的双向 JSON-RPC 2.0 NDJSON 编解码与连接（只服务 `mmnode` 的父子通道；`ada_go` 不引用）；含流式扩展 `stream/1`（增量块+信用背压）与 `binary/1`（原始字节分帧），能力协商兼容旧对端 |
| `nodehost` | Node 网络模块的宿主实现(`node:http`/`https`/`dns`/`net`/`tls` 与 `fetch` 的出口):HTTPDo/DNSLookup/NetDial/TLSDial;`ada_go` 的 bridge 与 mmnode 共用(ADR 0028) |

## 接入

本地开发时在调用方 `go.mod` 里加：

```go
require github.com/issueye/ada_jsrt v0.0.0

replace github.com/issueye/ada_jsrt => ../ada_jsrt
```

发布后改成真实版本号并删除 `replace`。

## 快速开始

```go
package main

import (
	"context"
	"fmt"

	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/jsrt"
)

func main() {
	// 1. 把 TS 源文件逐个降级成 ES2022 模块，产物是纯数据。
	art, err := compile.Build("hello", "plugin.ts", map[string]string{
		"plugin.ts": `export function greet(name: string): string { return "hello, " + name }`,
	}, compile.Options{})
	if err != nil {
		panic(err)
	}

	// 2. 每个 Runtime 是一个独立的 JS 世界（单 goroutine、单模块图）。
	rt, err := jsrt.New(context.Background(), jsrt.Options{Artifact: art})
	if err != nil {
		panic(err)
	}
	defer rt.Close(context.Background())

	// 3. 调用入口模块的导出函数；参数与返回值只走 JSON。
	got, err := rt.Call(context.Background(), "greet", "ada")
	if err != nil {
		panic(err)
	}
	fmt.Println(got) // hello, ada
}
```

需要把宿主 `ctx` 对象传给脚本时，用 `CallWithHost`：它会在参数最前面插入 ctx，约定入口写成 `apply(ctx, config)`。

```go
_, err = rt.CallWithHost(ctx, "apply", map[string]any{"name": "demo"})
```

## 只跑 TS 的迷你运行时（mmnode）

`mmnode` 是第二个宿主：同一份 TS 脚本既能当 agent 插件，也能当独立程序跑。

> 状态：**P0–P3 全部完成**。P0：`run` / `check` / `build` / `version`；P1：IPC
> （`ipc` + `mmnode:ipc` + `serve` + `Spawn`/`Serve` + `Shell.Open`）；P2：`check` 全量/缓存/
> `import()`/网络(`nodehost`)/stdin/`--watch`；P3：`--list-tools/--list-services`、示例、CI、
> `ada_chat` 进程管理器接 worker。信号（SIGINT/SIGTERM）由 CLI 取消上下文处理。

```powershell
go run ./cmd/mmnode run   hello.ts -- a b    # 当作程序执行（console/argv/退出码）
go run ./cmd/mmnode check hello.ts           # 只编译 + 规范体检
go run ./cmd/mmnode build hello.ts -o app.artifact.json --manifest-out plugin.json
go run ./cmd/mmnode run   --watch hello.ts   # 文件变化重跑(ADR 0029:mtime 采样)
go run ./cmd/mmnode serve  worker.ts         # 常驻服务:stdin/stdout 是 IPC 帧
go run ./cmd/mmnode run   hello.ts --list-tools   # 只装配并列出 ctx.tool 注册的工具名
```

```ts
// worker.ts：被父进程按帧调用，也可以回调父侧（白名单在握手里下发）
import { handle, request, ready } from "mmnode:ipc";

export function setup() {
  handle("index/build", async ({ root }) => {
    await request("session/append", { kind: "plugin:index/updated", data: { root } });
    return { files: 3 };
  });
  ready();
}
```

```go
// 父侧（Go）：spawn 子进程 → 握手 → 调 handler；handler 里的 request 会回到 Router。
w, err := mmnode.Spawn(ctx, "worker.ts", mmnode.ServeOptions{
    Router:      router,                           // host/* 的落点
    HostMethods: []string{"session/append"},       // 子能调父的方法白名单
})
var out struct{ Files int `json:"files"` }
err = w.Call(ctx, "index/build", map[string]any{"root": "/workspace"}, &out)
// 流式:handler 里 await ctx.emit(...) 发进度/token 块,父侧按序消费
// (信用窗口背压;旧子侧自动退回 Call)。细节见 docs/mmnode-design.md §4.11.2。
err = w.CallStream(ctx, "index/build", map[string]any{"root": "/workspace"},
    func(c ipc.Chunk) error { /* c.Data 是 JSON 块,c.Binary 是原始字节块 */ return nil }, &out)
_ = w.Close(ctx)
```

```ts
// hello.ts
export async function main(_ctx: unknown, argv: string[]): Promise<number> {
  console.log("参数:", argv.join(","));
  return argv.includes("--fail") ? 3 : 0;
}
```

与插件规范一致的部分：ESM only、相对导入与 `node:*`、第三方依赖构建期打包
（`package.json` 声明 + bundle 进产物，运行时无 `node_modules`，`.node` 拒绝）、
禁止 `eval`、`ctx` 通用面可用。
刻意不同的部分：提供 `console`、没有 `ada:*`（文件走 `node:fs`）、Resident 循环 +
`process.exit` 可用、默认权限按「跑自己的代码」给。全部边界见
[`docs/mmnode-design.md`](docs/mmnode-design.md)。

## 示例

`examples/mmnode/` 下有同一份 TS 规范的形态(`hello.ts` 程序模式、`worker.ts` 服务模式、
`deps/` 构建期依赖打包),直接用 `go run ./cmd/mmnode` 跑,不需要 Node;
CI 用 `mmnode check` 守住它们(见仓库根 `libs.yml`)。

## 线程模型与硬边界

这些是 moejs 的硬约束，本库把它们固化在实现里：

1. **一个 Runtime 一个所有者 goroutine。** Scoped 模式下是 worker；Resident 模式下是常驻 loop goroutine。外部调用都投递到所有者上串行执行。
2. **跨边界只传 JSON。** `Call`、`CallWithHost`、`Service.Call` 都会把参数与返回值做 JSON 编解码，不能传函数、Promise、生成器或循环引用。
3. **两种事件循环模式。** 默认 `LoopScoped`：一次调用跑一次 `loop.Run`，调用结束清理定时器；`Mode: LoopResident`：`loop.Start()` 常驻，定时器、异步 I/O 与后台任务跨调用存活，用 `Wait` / `Close` 管理生命周期。
4. **取消是中断，不是抢占。** 调用 ctx 取消时向 JS 发 `Interrupt`；若 2 秒内仍不收尾，运行时会标记为损坏（`ErrBroken`）。Scoped 下清中断后可继续复用；Resident 下循环已停，只能关闭/重建。注意 `Interrupt` 只能停 JS，停不了宿主正在跑的 Go 代码：宿主能力（遍历、扫描等）必须自己逐段检查 ctx，否则宽限期一过就判损坏。损坏后 `enqueue` 直接返回 `ErrBroken`（不再把任务排到可能还卡着的 worker 后面等超时），进程内不自动重建。
5. **字节码不落盘。** moejs 的字节码不可序列化；需要跨进程缓存时只能缓存 `Artifact`（JS 源码 + 可选 sourcemap）。

## 入口与调用

| 方法 | 用途 |
| --- | --- |
| `jsrt.New(ctx, Options)` | 编译 `Artifact`、`Link` 模块图、`Load` 入口并安装 Node 能力 |
| `(*Runtime).Call(ctx, export, args...)` | 调用入口模块导出的普通函数 |
| `(*Runtime).CallWithHost(ctx, export, args...)` | 调用前插入宿主 `ctx` 对象，约定写成 `apply(ctx, config)` |
| `(*Runtime).Exports()` | 返回入口模块的导出名（排序，去掉引导模块内部名），用于诊断 |
| `(*Runtime).Close(ctx)` | 停止 worker、关闭事件循环与连接；可重复调用 |
| `(*Runtime).Wait(ctx)` | 仅 `LoopResident`：等待 `Close`；当前没有 beforeExit |
| `(*Service).Call(ctx, method, args...)` | 调用 JS 侧 `ctx.provide` 暴露的服务方法 |

## Options

| 字段 | 说明 |
| --- | --- |
| `Artifact` | 必填。`compile.Build` 的产物，装配前会做 `Verify`（入口存在、摘要匹配） |
| `Mode` | `LoopScoped`（默认）或 `LoopResident` |
| `Permissions` | 文件/网络/子进程/env 白名单；四种作用域均已接入执行入口 |
| `Limits` | 资源限额：内存上限、FSWorkers、启动墙钟超时、CPU 忙碌预算（`CPUBudget`，等待不计，超限 `ErrCPUBudgetExceeded` 且运行时作废；零值不限，默认值由宿主给）生效；调用墙钟超时由宿主套 ctx |
| `ExitPolicy` | `ExitDeny`（默认，`process.exit` 抛错）或 `ExitRequest`（请求关闭，`Wait` 返回 `ExitError`） |
| `OnEvent` | 权限拒绝、未处理拒绝等事件回调；可能从请求 goroutine 调用（`fetch` 的权限判定），实现需线程安全 |
| `MemoryLimit` | JS 堆上限（字节），0 表示不限 |
| `DisableDynamicCode` | 关闭 `eval` / `Function` 构造器 |
| `Logf` | 接收 JS 侧 `ctx.log` 与运行时诊断；nil 丢弃 |
| `Host` | 宿主能力实现，见下表；为 nil 的能力在 JS 侧调用即抛错 |
| `Modules` | 宿主注入的 moejs 模块（如 `ada:shell`），`Link` 时优先于相对路径 |
| `Globals` | 加载前注入的全局变量 |
| `Node` | Node 内置模块配置；nil 表示只装默认模块，不提供 `node:fs` 根 |

## 宿主能力（Host）

回调在 JS worker goroutine 上执行，实现方必须自己保证线程安全；回调返回的 error 会变成 JS 异常。

下表列全 `jsrt.Host` 的 53 个字段。前 17 行（22 个字段）是通用能力；最后一组「Ada 桥接」（13 行、31 个字段）是 Ada 宿主专用的：本库只把它们挂到 `__adaHost.<组>.<方法>` 上并做 JSON 转发，语义与实现都在宿主侧，对应的 `ada:xxx` ESM 模块也由宿主（`ada_go` 的 `platform/bridge`）注册。新增字段时同步更新这张表。

| 字段 | JS 侧入口 | 说明 |
| --- | --- | --- |
| `Provide` | `ctx.provide(name, value)` | 对象上的函数成员变成可调用方法，其余成员按 JSON 暴露 |
| `Emit` | `ctx.emit(event, payload)` | 广播事件 |
| `On` | `ctx.on(event, fn)` | 注册「宿主 → JS」回调；`invoke` 可在任意 goroutine 调用 |
| `OnBackground` | `ctx.on(event, fn, { background: true, timeoutMs })` | 后台监听：事件到达时宿主只做一次 JSON 拷贝就返回，处理在独立调用里跑（`timeoutMs` 是该次调用的预算）；宿主没给实现时 `ctx.on` 直接报错，不静默降级 |
| `Effect` | `ctx.effect(label, fn)` | 登记清理函数，由宿主决定何时按逆序执行 |
| `Waterfall` | `ctx.waterfall(event, fn)` | 注册可改写/否决的中间件，JS 侧同步调用 `next` |
| `WaterfallPriority` | `ctx.waterfall(event, fn, priority)` | 旧的可选带优先级入口（越大越先执行）；未设置 `WaterfallWithOptions` 时使用，nil 时第三个参数被忽略 |
| `WaterfallWithOptions` | `ctx.waterfall(event, fn, options)` | 新选项入口 `{ priority, timeoutMs, mode }`；设置后所有写法优先走它，`mode` 为空/`mandatory` 表示 worker 忙时不得跳过（由宿主解释）；未设置时回退到旧的 `Waterfall`/`WaterfallPriority` |
| `Shell` / `ShellExec` | `ctx.shell` / `ada:shell` | 执行外部程序；`Permissions.Child` 生效时先检查程序白名单 |
| `Tool` | `ctx.tool(spec, fn)` | 注册工具 |
| `FSRead` / `FSWrite` / `FSEdit` / `FSSearch` / `FSList` | `ada:fs` | 宿主文件能力（是否沙箱化由宿主决定） |
| `HTTPDo` | `node:http` / `node:https` | 一次 HTTP(S) 请求，入参与返回值都是 JSON |
| `DNSLookup` | `node:dns` / `node:dns/promises` | 域名解析 |
| `NetDial` | `node:net` | 建立 TCP 连接，句柄由运行时登记、`Close` 时统一关闭 |
| `TLSDial` | `node:tls` | 建立 TLS 连接；`ServerName`/`Insecure`/`ALPN` 来自 JS options，`Timeout` 是「连接 + 握手」的合计上限（脚本的 `timeout` 或 `NetPermission.DialTimeout`，零值表示未指定），实现必须尊重它 |
| `NetListen` | `node:net` 的 `createServer().listen()` | 监听一个 TCP 地址；未实现时 `net.createServer` 不可用 |
| `TLSListen` | `node:tls` / `node:https` | TLS 监听与握手；返回 `NetListener`，服务端需 `LoopResident` |
| `Secrets` | `ada:secrets` | 按名读取宿主 secret；没有服务时返回错误而不是空串 |
| **Ada 桥接** | | 以下 13 行（31 个字段）是 Ada 宿主专用；其它宿主全部留空即可，脚本里对应的入口不会出现 |
| `PlanGet` / `PlanSet` / `PlanUpdate` | `__adaHost.plan.get/set/update`（宿主包装成 `ada:plan`） | 会话计划的读取、整体替换与单步状态更新；计划属于会话，没有会话时返回错误 |
| `SessionCurrent` / `SessionAppend` | `__adaHost.session.current/append`（`ada:session`） | 当前会话的 JSON 或 `"null"`；`Append` 只能写插件自有事件（kind 由宿主加前缀） |
| `SessionHistory` / `SessionRecent` | `__adaHost.session.history/recent` | 只读事件接口，返回事件数组 JSON；读取范围与大小上限由宿主决定 |
| `LLMComplete` | `__adaHost.llm.complete`（`ada:llm`） | 一次独立的非流式模型调用：入参是 messages 与 `{model, maxTokens, temperature}` 的 JSON；用哪个 provider、是否受策略约束由宿主决定 |
| `StoreGet` / `StoreSet` / `StoreDelete` / `StoreList` | `ctx.store.*` / `__adaHost.store.*`（`ada:store`） | 插件私有 KV；值是 JSON 字符串，`Get` 在键不存在时返回 `"null"` |
| `WorkspaceInfo` / `WorkspaceList` | `__adaHost.workspace.info/list`（`ada:workspace`） | 只读查询当前工作区、会话绑定与已配置列表；工作区根属于宿主选择，脚本没有切换能力 |
| `ToolsList` / `ToolsInvoke` | `__adaHost.tools.list/invoke`（`ada:tools`） | 只读枚举与按名调用工具；内层工具仍走完整的 guard、审批、超时与作用域链 |
| `SchedNext` | `__adaHost.sched.next`（`ada:sched`） | 计算 5 段 cron 的下一次触发（本地时间）；5 年内无解返回空串 |
| `SubagentRun` | `__adaHost.subagent.run`（`ada:subagent`） | 一次子代理委派，入参是 `{agent, description, prompt, model, promptSuffix, tools, timeoutMs}` 的 JSON，返回 `subagent.Result` 的 JSON |
| `JobsRun` / `JobsGet` / `JobsList` / `JobsWait` / `JobsCancel` / `JobsTakeCompleted` | `__adaHost.jobs.*`（`ada:jobs`） | 后台命令：经 shell seam（与前台同一条策略链）；job 状态只在 agent 进程内存里，重启即丢 |
| `RPCRead` / `RPCWrite` / `RPCRun` / `RPCCaps` | `__adaHost.rpc.*`（`ada:rpc`） | RPC client 的反向能力；会话 id 取自当前工具调用，客户端能力在宿主侧再校验一次 |
| `PromptSection` | `__adaHost.prompt.section`（`ada:prompt`） | 注册一条系统提示 section（Title/Body/Key/Order；key 可空，由宿主生成默认值）；比 `llm/request` waterfall 更适合「稳定说明」，不占 JS 调用 |
| `Ask` / `Notify` | `__adaHost.ask.ask/notify`（`ada:ask`） | 向用户提问 / 发通知，入参是 spec 的 JSON |

## Node 内置模块

- **moejs `node` 包直接提供**：`node:fs`、`node:fs/promises`、`node:buffer`（同时安装全局 `Buffer`）。
- **本库自建**（`jsrt/nodemods`）：`node:path`、`node:os`、`node:events`、`node:util`、`node:assert`、`node:url`、`node:querystring`、`node:string_decoder`、`node:process`、`node:child_process`、`node:http`、`node:https`、`node:dns`、`node:dns/promises`、`node:net`、`node:tls`、`node:crypto`、`node:zlib`、`node:timers`、`node:timers/promises`、`node:stream`、`node:stream/promises`、`node:stream/web`、`node:readline`、`node:readline/promises`、`node:tty`、`node:perf_hooks`。
- **`node:fs` 补齐层**（`fsx.js` + 宿主原生实现）：`mkdtemp`、`symlink`、`link`、`chmod`、`chown`、`truncate`、`utimes`、文件描述符族、`FileHandle`、`opendir`、文件流等。根固定为 `NodeFSOptions.Root`，脚本看到的是 `Mount`（默认 `/workspace`）；`fs.watch/watchFile` 在 `LoopResident` + `FSPermission.Watch` 下提供轮询实现，`unwatchFile` 可停止 `watchFile`。

- **平台标识按 Node 的取值**：`os.platform()` / `process.platform` 在 Windows 上是 `win32`，`os.arch()` 在 x86-64 上是 `x64`，`os.type()` 是 `Windows_NT` / `Linux` / `Darwin`（不是 Go 的 `windows` / `amd64`），脚本可以按 Node 的习惯分支；

进程级能力默认是关闭的：`process.exit` 默认抛错（`ExitRequest` 才请求关闭），`env` 只暴露 `EnvPermission` 白名单，没有 `worker_threads` / `inspector`。

## Web API（fetch / URL / Streams）

`jsrt` 用 moejs 的 `webapi` 安装 Web 全局（见 `jsrt/webapi.go`）。webapi 本身只负责形状，出口、权限与上限由本库决定：

- **有**：`fetch`、`Headers`、`Request`、`Response`、`URL`、`URLSearchParams`、`ReadableStream` / `WritableStream` / `TransformStream`（含 reader/writer、`asyncIterator`）、`DOMException`、`Event` / `EventTarget`、`AbortController` / `AbortSignal`（含 `timeout` / `any`）、`performance`；
- **没有**：`Blob`、`File`、`FormData`、`WebSocket`；`Response` 的 body 方法只有 `text/json/arrayBuffer/bytes`，没有 `blob()/formData()`；
- **出口**：有没有网络能力与 `node:net`/`node:http` 同一判定——宿主装了出站网络（`Host.NetDial`/`HTTPDo`/`TLSDial`）或显式启用 `NetPermission` 才有；两者都没有时 `fetch` 仍然存在，但每次以 `TypeError`（cause 为 `no network`）失败，不会给裸运行时凭空开出口；
- **出口的检查**：`fetch` 走 Go 的 `http.Client`，不经过 `__adaHost`。启用 `NetPermission` 时，每个请求（**含每次重定向**）都过 `checkNetHTTP`：scheme/host/port 规则、`Deny`、`Protocols`、DNS 解析后的私网/CIDR 检查；未配置策略时与 `node:net`/`node:http` 一致直连（约束在宿主网络环境，见 `ada_go` 的 ADR 0011/0012）；
- **上限与超时**：`MaxRequestBytes`（已知长度在发出前拒绝，流式请求体边写边数）、`MaxResponseBytes`（`Content-Length` 超限在响应头就失败，流式超限在读的过程中让 body 报 `TypeError`）、`DialTimeout` / `IdleTimeout` 落到 Transport；`MaxConnections` 不适用于 fetch（连接池由 Transport 管理）；
- **代理**：Transport 从 `http.DefaultTransport` 克隆，`HTTP_PROXY` 等环境变量与 `node:http` 行为一致；一旦走代理，Allow 与 IP 检查看到的是代理地址，目标由代理解析；
- **生命周期**：Scoped 模式下在途请求跟随本次调用的 ctx（调用取消即中止）；Resident 模式下 fetch 属于进程生命周期；`Close` 会中止所有在途请求并收回连接池；
- **AbortController 只有一个来源**：由 webapi 提供，`prelude` 不再手写 polyfill（两套 `AbortSignal` 互不 `instanceof`，fetch 只认自己的实例）。`node:net`/`node:http` 仍把中止归一成 `code=ABORT_ERR` 的 `AbortError`，脚本自定义的 `reason` 原样透出。

## 错误

| 错误 | 含义 |
| --- | --- |
| `ErrClosed` | 运行时已关闭或尚未就绪 |
| `ErrBroken` | 中断后未能收尾，运行时不可复用；后续调用立刻返回它，不排队 |
| `ErrUnsettled` | 入口的 Promise 永远不会结算：循环已无别的事可做 |
| `ErrReentrant` | 同一运行时在自己的回调链里被再次调用，必然死锁 |
| `*moejs.Exception` | JS 异常；`wrap` 会带上堆栈（`Artifact.SourceMap` 存在时映射回源文件） |

## 测试

```sh
go test ./...
```

`compile` 覆盖 TS 降级与装饰器；`jsrt` 覆盖多模块、循环依赖、事件循环、`ctx.*`、服务、Node 内置模块与 fs 补齐。`-race` 也可直接跑。

CI 见仓库根的 [`.github/workflows/libs.yml`](../.github/workflows/libs.yml)（与 `ada_plugin` 共用）：Linux 与 Windows 都跑 gofmt / vet / staticcheck / 测试，Linux 另跑 `-race`。

## 权限（部分实现）

`Options.Permissions` 是静态白名单；零值表示全部拒绝。当前 **FS 与 Net（Host 路径）已强制**：

```go
rt, err := jsrt.New(ctx, jsrt.Options{
    Artifact: art,
    Permissions: jsrt.Permissions{
        FS: jsrt.FSPermission{
            Enabled: true,
            Root:    "/srv/app/workspace",
            Access:  jsrt.FSReadOnly,
            Allow:   []string{"/workspace/**"},
            Deny:    []string{"/workspace/secret/**"},
        },
        Net: jsrt.NetPermission{
            Enabled:         true,
            Outbound:        true,
            DNS:             true,
            AllowPrivateIPs: false,
            Allow:           []string{"https://api.example.com:443", "tcp://10.0.0.0/8:9000"},
            Deny:            []string{"*.internal"},
        },
    },
    OnEvent: func(ev jsrt.Event) { /* 权限拒绝等事件 */ },
})
```

- 默认拒绝、`Deny` 优先；`Access=FSReadWrite` 才允许写，写还可由 `WriteAllow` 收窄；
- 核心 `node:fs` 走 moejs 的 `FSOptions.Allow`，fsx 的每个操作也会检查；fsx 先解析符号链接再判定，避免「允许的链接目录指向被拒绝目录」；
- `fs.watch` / `fs.watchFile` 已提供轮询实现（需 `LoopResident` 与 `FSPermission.Watch`），默认 500ms，可传 `{ interval }`；`fs.unwatchFile` 可停止 `watchFile`；
- `Host.NetDial/HTTPDo/DNSLookup` 前会检查 host/port/scheme、DNS 规则，并解析域名后逐个检查 IP（默认拒绝私网/环回，防 DNS rebinding）；`fetch` 的出站走同一套规则（含重定向）；
- `node:net` 的 `connect` 现在是异步的（成功后 `connect` 事件，数据经 `readAsync` 泵以 `data` 事件到达，连接前写入会排队），支持 `signal` 中止；`read(n)` 保留为同步扩展；
- `net.createServer/listen` 可用（需要 `Mode: LoopResident` 与 `NetPermission.Inbound + Listen`）；`http.createServer` 提供 HTTP/1.1 服务端，支持 keep-alive、chunked 请求/响应、`headersTimeout`/`requestTimeout` 与 `maxBodyBytes`；
- `node:http`/`https` 客户端在 `LoopResident` 下为流式（请求体增量写入、响应 `data` 按到达顺序派发，支持 Content-Length/chunked）；Scoped 下仍是同步整包；`signal` 在请求真正发出前中止，服务端支持 keep-alive/chunked；
- `node:tls` 的 `connect` 复用 `net.Socket`，由宿主 `Host.TLSDial` 完成握手，并补 `secureConnect`；`timeout`（没传时取 `NetPermission.DialTimeout`）覆盖「TCP 连接 + TLS 握手」的合计时长，超时错误码是 `ETIMEDOUT`；`tls.createServer` 通过 `Host.TLSListen` 提供 TLS 服务端（需 `LoopResident`），`https.createServer` 复用同一监听器；
- `NetPermission.MaxConnections` / `MaxRequestBytes` / `MaxResponseBytes` 已接入连接预留与 HTTP 请求/响应体限制；
- `FSPermission.MaxFileBytes` / `MaxOpenFiles` / `MaxDirEntries` 已在 fsx 的读写、fd、opendir/readdir 上强制，核心 `readFile/writeFile/appendFile/readdir` 的 sync/callback/promises 形态也加了配额包装；`MaxOpenFiles` 的核心 fs 瞬态 fd 仍由 Workers 限制；
- `node:dns` 的回调形态与 `node:dns/promises` 已走宿主异步解析（`dnsLookupAsync`）；无回调调用仍保留同步便利返回。
- `node:stream` 支持 `_read/_write/_flush/_destroy`、按字节或对象的高水位、`drain` 背压、`pipe`、`pipeline/finished` 与 `Readable.from` 惰性拉取；`Readable/Writable.toWeb/fromWeb` 提供最小 Web Streams 互操作（`node:stream/web`）；完整 WHATWG 语义仍待补。
- `node:zlib` 新增 `createGzip/createGunzip/createDeflate/createInflate/...`，使用宿主流式句柄：压缩每次 Flush 产生可用字节，解压通过 pipe 增量读取；仍受 `maxOutputLength`/8MiB 输出上限保护。
- `Permissions.Child` 已接到 `child_process.execFile/execFileSync`（按程序名/路径白名单）；
- `Permissions.Env` 已接到 `process.env`（只暴露白名单键；`Set` 控制写入）；
- `process.on("uncaughtException" | "unhandledRejection")` 已接入宿主事件；`ExitPolicy` 已接线；
- `process.hrtime/uptime` 基于 `Date.now`（提供 `hrtime.bigint`），不是严格单调时钟；

## 设计文档

- [Node 风格运行时设计（fs / net / IO / 异步 / 权限）](docs/node-runtime-design.md)：现状差距、双循环模式、文件与网络权限 `Options` 草案、分阶段实施计划。
- [Node 运行时兼容矩阵](docs/node-runtime-compat.md)：按模块记录 C1/C2 状态、权限要求、运行模式与已知差异。**核心阶段已落地，兼容矩阵持续更新。**
- [mmnode 设计（只跑 TS 的迷你运行时 + 父子 IPC）](docs/mmnode-design.md)：以同一份 TS 脚本规范做第二个宿主，复用 `compile`+`jsrt`；`node:fs` 一个文件 API、`mmnode build` 产物可当插件 `artifact`、`mmnode serve` 走 JSON-RPC 2.0 stdio 与父进程互调。**P0 已实现**（`run`/`check`/`build`/`version`）；**P1 已实现**（`ipc` + `mmnode:ipc` + `serve` + `Spawn`/`Serve` + `Shell.Open`，stdio 与 inproc 同一组断言）；**P2 已全部实现**（`check` 全量、缓存、`import()`、网络下沉 `nodehost`、stdin、`--watch`）；**P3 已全部实现**（`--list-tools/--list-services`、示例、CI、`ada_chat` 进程管理器接 worker）。

## 来源

代码迁移自 `ada_go_v2/platform/compile` 与 `ada_go_v2/platform/jsrt`，行为不变，改动只有：

- Go 包路径：`github.com/issueye/ada_go_v2/platform/{compile,jsrt}` → `github.com/issueye/ada_jsrt/{compile,jsrt}`；
- 去掉对 `ada_go` 设计文档的注释引用，边界说明改为本 README 与包注释；
- 新增本 README 与可运行示例。
