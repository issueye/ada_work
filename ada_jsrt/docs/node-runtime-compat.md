# Node 运行时兼容矩阵

本文件是 `node-runtime-design.md` 的配套速查，记录当前实际可用的模块、已知偏差与权限要求。  
状态定义：

- **C0**：不提供。
- **C1**：主要形状可用，语义有明确限制。
- **C2**：常用语义基本一致，边界差异已写入文档。
- **C3**：目标完整兼容（当前没有模块宣称 C3）。

## 模块矩阵

| 模块 | 状态 | 已支持 / 说明 |
| --- | --- | --- |
| `fs` | C2- | 核心读写、目录、元数据；`Allow` 权限；`fsx` 补齐 `chmod/chown/link/symlink/truncate/utimes/fd/FileHandle/opendir/文件流`；`watch/watchFile` 轮询；`MaxFileBytes/MaxOpenFiles/MaxDirEntries` |
| `fs/promises` | C2- | 同步模块的 Promise 形态；配额包装一致 |
| `net` | C1+ | 异步 `connect`、`data/end/close`、`createServer/listen`（Resident）；`read(n)` 是同步扩展；无 unix socket |
| `net`/`tls` 连接 | C1+ | `AbortSignal` 可中止连接；`Host.NetDial/TLSDial/TLSListen` 由宿主提供 |
| `tls` | C1 | `connect`、`secureConnect`、`createServer`（宿主握手）；无证书管理/会话复用细节 |
| `http` | C1+ | 客户端：Resident 流式（请求体增量、响应 data 流、CL/chunked），Scoped 整包；服务端 HTTP/1.1，支持 keep-alive、chunked 请求/响应、超时、`maxBodyBytes` |
| `https` | C1+ | 复用 `http` 服务端与 `tls` 监听；客户端仍整包 |
| `dns` | C2 | 回调与 `dns.promises` 走宿主异步解析；无回调调用保留同步便利返回 |
| `stream` | C1+ | `_read/_write/_flush/_destroy`、字节/对象水位、`drain` 背压、`pipe`、`pipeline/finished`、`Readable.from` 惰性、`toWeb/fromWeb` |
| `stream/promises` | C1 | `pipeline/finished` Promise 形态 |
| `stream/web` | C1 | 最小 `ReadableStream`/`WritableStream`；无完整 WHATWG 控制器/BYOB |
| `zlib` | C1+ | `*Sync` + `create*` 逐块流（压缩 Flush 输出，解压 pipe 增量；8MiB 输出上限） |
| `crypto` | C1 | 摘要/HMAC/PBKDF2/随机；无对称/非对称/证书 |
| `process` | C1 | `env` 白名单、`exit` 策略、`uncaughtException/unhandledRejection`、`nextTick/hrtime/uptime` 子集（时间基于 `Date.now`）；`nextTick` 顺序近似 |
| `child_process` | C1 | 仅 `execFile/execFileSync`；`ChildPermission` 白名单；无 spawn/fork/shell |
| `timers` / `timers/promises` | C1+ | 调用边界与 Resident 下均可用；`AbortSignal` 子集 |
| `events` | C1+ | `on/once/off/emit/removeListener` 等常用语义 |
| `buffer` | C2 | 由 moejs 提供；`Buffer` 全局按 `Node.Buffer` 安装 |
| `path` / `os` / `url` / `querystring` / `string_decoder` | C1+ | 常用 API；平台差异随宿主 |
| `util` / `assert` | C1 | 常用函数；`inspect` 为简化实现 |
| `readline` / `readline/promises` | C1 | 基于流；无完整终端能力 |
| `tty` / `perf_hooks` | C1 | 轻量实现 |
| `fetch` 与 Web API | C1 | moejs `webapi`（见下节）；逐请求（含重定向）走 `Net` 规则，受请求/响应字节上限与拨号/空闲超时约束 |
| `worker_threads` / `inspector` / `cluster` | C0 | 不提供 |
| 原生 addon（`.node`） | C0 | 不提供;构建期打包与产物校验都一律拒绝（见「模块解析与第三方依赖」） |

## 模块解析与第三方依赖

运行时**没有** `node_modules` 解析:模块只有相对导入、宿主注入（`ada:*`/`mmnode:*`）、
上表内置模块（`node:*` 与裸名 `path`/`fs/promises` 等别名同等可用），以及构建期
打包进 `Artifact` 的第三方依赖。

- 第三方纯 JS/TS 依赖在构建期打包：包必须在项目 `package.json` 的 `dependencies`
  里声明并已安装到 `node_modules`，`mmnode`（`run`/`check`/`build`）用 esbuild 把每个
  裸说明符（含子路径、`@scope/pkg`）bundle 进产物，`Artifact.Deps` 锁定实际版本与
  bundle 内容 digest；运行时 `Artifact.Resolve` 只按清单精确查表，动态 `import("pkg")`
  同样走这张表。细节见 [mmnode-design.md](mmnode-design.md) §4.6.2。
- 未声明的裸说明符、声明与实际安装版本不符、相对路径直达 `node_modules`、
  URL/`file:`/`data:` 说明符，一律在构建期拒绝。
- `.node` 原生模块（直接或传递引用）一律拒绝；依赖里引用 `ada:*`/`mmnode:*`
  也拒绝（宿主注入面不是库依赖）。
- 没有依赖清单的旧 `Artifact` 的 digest 公式与 JSON 形状不变，存量产物不失效。

## Web API（`jsrt/webapi.go`）

| 全局 | 状态 | 说明 |
| --- | --- | --- |
| `fetch`、`Headers`、`Request`、`Response` | C1 | 响应体为流式 `ReadableStream`；body 方法只有 `text/json/arrayBuffer/bytes` |
| `URL`、`URLSearchParams` | C1 | WHATWG URL；与 `node:url` 模块的 `URL` 不是同一个类 |
| `ReadableStream` / `WritableStream` / `TransformStream` | C1 | webapi 的 WHATWG 实现；`node:stream/web` 仍是最小互操作层 |
| `AbortController` / `AbortSignal` | C1 | 含 `timeout`/`any`；`reason` 默认是 `DOMException`（见「已知差异」第 8 条） |
| `DOMException`、`Event`、`EventTarget`、`performance` | C1 | 由 webapi 提供 |
| `Blob`、`File`、`FormData`、`WebSocket` | C0 | 不提供；`Response.blob()/formData()` 会失败 |

- 有没有网络能力与 `node:net`/`node:http` 同一判定：宿主装了出站网络（`Host.NetDial`/`HTTPDo`/`TLSDial`）或启用 `NetPermission` 才有；两者都没有时 `fetch` 每次以 `TypeError`（cause `no network`）失败。
- 未配置 `NetPermission` 策略时 fetch 直连（与 `node:net`/`node:http` 一致，守卫无策略时是空操作）；启用后逐请求判定 scheme/host/port、`Deny`、`Protocols` 与解析后的 IP（私网/CIDR），重定向目标同样判定。
- `MaxRequestBytes`：已知长度在发出前拒绝，流式请求体边写边数；`MaxResponseBytes`：`Content-Length` 超限在响应头失败，流式超限读时报 `TypeError`；`DialTimeout`/`IdleTimeout` 落到 Transport；`MaxConnections` 不适用于 fetch。
- Transport 从 `http.DefaultTransport` 克隆，`HTTP_PROXY` 等环境变量与 `node:http` 一致；走代理时 Allow 与 IP 检查看到的是代理地址。
- Scoped 模式下在途请求跟随本次调用 ctx；`Close` 中止在途请求并收回连接池。

## 权限

默认全部拒绝；只有显式启用后对应 Host 入口才会工作：

| 权限 | 控制 |
| --- | --- |
| `FS` | 根 `Root`、`Mount`、`Access`、`Allow/WriteAllow/Deny`、`Watch`、`Max*` |
| `Net` | `Outbound/Inbound`、`Allow/Listen` 规则、`Protocols`、私网 IP 策略、连接/字节配额 |
| `Child` | `execFile` 程序名/路径白名单 |
| `Env` | `process.env` 键白名单与写入开关 |

## 模式

- **LoopScoped**（默认）：一次 `Call` 对应一次事件循环；服务端、`fs.watch/watchFile` 等需要跨调用保活的能力不可用。
- **LoopResident**：`loop.Start` + 永久 hold，支持定时器、服务端、watch、`Wait`；`Call` 串行。
- `ExitPolicy`：`ExitDeny`（默认）或 `ExitRequest`（`Wait` 返回 `ExitError`）。

## 已知差异

1. Scoped 下 HTTP 客户端整包缓冲；Resident 下为流式。
2. zlib 流式实现有 8MiB 输出上限，超过会报错；压缩级别不逐档开放。
3. `node:stream/web` 只覆盖 `toWeb/fromWeb` 所需的 reader/writer；全局 `ReadableStream`/`WritableStream` 由 webapi 提供，是另一套类，两者不保证互相 `instanceof` 成立。
4. 核心 fs 的瞬态 fd 不精确计入 `MaxOpenFiles`（由 `FSWorkers` 限制）。
5. `process.nextTick` 使用微任务近似，不保证与 Promise 队列的 Node 级顺序。
6. 核心 fs 的 `watch` 为轮询，不是 fsnotify；延迟与事件合并不同。
7. HTTP 请求发出后无法 abort（宿主同步调用不可中断）。
8. `AbortSignal.reason` 默认是 `DOMException`（`code` 为数字旧码）；`node:net`/`node:http` 会把它归一成 `code=ABORT_ERR` 的 `AbortError`，`fetch` 则按 Fetch 标准原样给出 reason。
9. fetch 走代理（`HTTP_PROXY` 等）时，IP/私网检查针对的是代理地址，目标主机由代理解析；脚本自己设置的 `Host` 头不参与判定，判定只认 URL。
10. fetch 不参与 `MaxConnections` 计数（连接池由 Transport 管理）。

## 验证

```powershell
cd ada_jsrt
gofmt -l .
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
```

兼容层端到端用例见 `jsrt/compat_e2e_test.go`，Web API / fetch 的用例见 `jsrt/webapi_test.go`（另有 `ada_go` 的 `platform/bridge/webapi_test.go` 覆盖插件侧整链）；基准见 `jsrt/bench_test.go`；fuzz 种子见 `jsrt/fuzz_test.go` 与 `compile/fuzz_test.go`。  
错误堆栈在 `compile.Options{SourceMap: true}` 时会通过 `Artifact.SourceMap` 映射回源文件。
