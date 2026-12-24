# mmnode 设计（mini moe node：只跑 TS 的迷你运行时）

> 状态：**P0 已实现**；**P1 已实现**(`ada_jsrt/ipc` + `mmnode:ipc` + `serve` +
> `Spawn`/`Serve` + 握手/取消/关闭,见 §4.11.1;`Shell.Open` 已随 ADR 0024 落地,见 §4.11.1 末段);
> **P2 已全部实现**:`check` 全量(§4.6.1)、缓存(`--cache`)、`import()`(A3)、
> 网络下沉(`ada_jsrt/nodehost`)、stdin(§4.4)、`--watch`(ADR 0029,§4.3.1);
> **P3 已全部实现**:`--list-tools/--list-services`、示例、CI job、`ada_chat` 进程管理器接 worker。
> **P0–P3 全部完成**;设计里的「仍待定」项见 §9(其中 `--watch` 已由 ADR 0029 关闭)。
> **构建期依赖打包已落地**:`package.json` 的 `dependencies` 声明的纯 JS/TS 第三方
> 依赖在构建期用 esbuild bundle 进 `Artifact` 并锁定版本与内容 digest(§4.6.2);
> 运行时仍无 `node_modules`、无裸导入解析,`.node` 一律拒绝。
> **流式 IPC 已落地**(§4.11.2):`stream/1` 增量块 + 信用窗口背压 +
> `binary/1` 原始字节分帧,能力协商向后兼容旧 handler/旧对端。
> 范围：`ada_jsrt`（`compile` + `jsrt` + 新增 `mmnode`、`ipc`）+ `cmd/mmnode`
> 目标：在不引入 Node、不引入新依赖的前提下，用现有 `moejs + esbuild` 做出一个
> 「只跑 TS 脚本」的迷你运行时，脚本形状与 [TS 插件规范](../../ada_go/docs/plugin-authoring.md) §4 对齐，
> 并提供父子进程 IPC，让 ada 内部把「长跑、重状态、会崩」的 TS 放到独立进程。
> 相关：`node-runtime-design.md`（能力路线）、`node-runtime-compat.md`（模块矩阵）、
> [event-loop.md](../../ada_go/docs/event-loop.md)（调用边界）、[node-compat.md](../../ada_go/docs/node-compat.md)（Node 形状）、
> [rpc-control-layers.md](../../ada_go/docs/rpc-control-layers.md)（JSON-RPC/stdio 分层先例）。

---

## 0. 结论

**P1 已整体落地**：`mmnode serve` 能起、父进程能 `Spawn` 或进程内 `Serve`,握手/派发/取消/关闭/
退出码都通(stdio 与 inproc 跑同一组断言);父侧接入用的 `seam/shell.Open`(ADR 0024)也已完成
(门禁同源 / 空闲上限 / 进程树终止,见 `ada_go/docs/adr/0024` §7)。

**P0 已落地**：`mmnode run/check/build/version` 能跑、能出可当插件 artifact 的产物，
`go test ./...` 与 `-race` 全绿。

**可以构建，且不需要动 `jsrt` 的主路径**（实际动了三处，见 §4.9）。

已拍板（2026-12-08）：

| # | 决策 | 落点 |
|---|---|---|
| 1 | 名字就是 **`mmnode`** | 包 `ada_jsrt/mmnode`、命令 `ada_jsrt/cmd/mmnode` |
| 2 | 根目录语义**像 node**：默认取进程 cwd，脚本路径按命令行给的相对/绝对路径走 | `--root` 默认 `.`；`FS.Root` 与 esbuild `AbsWorkingDir` 同一值 |
| 3 | 文件 API 走 **`node:fs`**，不提供 `ada:fs` | `jsrt` 的 moejs `node:fs` + `Permissions.FS`；`ada:*` 默认一个都不注册；纯机制模块 `env` 可经 `--allow-host env` 显式 opt-in（第四批） |
| 4 | `mmnode build` 产物**能直接当插件 `artifact`**，且**顺带生成 `plugin.json` 草稿** | 产物是 `compile.Artifact` JSON + `plugin.json`（见 §4.12） |
| 5 | 父侧接入走 **`seam/shell` 新增的交互式 stdio**（`Shell.Open` → `Session`），不新增 `seam/worker` | [ADR 0024](../../ada_go/docs/adr/0024-shell-interactive-stdio.md) |
| 6 | **重启/退避/熔断归桌面宿主的进程管理器**（`ada_chat` 的 `Supervisor`/`Keeper`），mmnode 只保证干净退出 | §4.11「谁负责重启」 |
| 7 | `ada_go` 的 **`provider/jsonrpc2` 合并进 `ada_jsrt/ipc`** | [ADR 0025](../../ada_go/docs/adr/0025-ipc-jsonrpc-consolidation.md) |

| 判断 | 依据 |
|---|---|
| 引擎够用 | `moejs v0.1.0-alpha.11` 提供 Runtime / Module / Link / Load / 顶层 await / Interrupt / 内存上限；`eventloop` 提供定时器、`Hold`、`RunOnLoop`、`Start/Stop/Terminate` |
| 编译够用 | `compile.Transform` 已是 esbuild 单文件 TS→ES2022 ESM；`Artifact` 带 `Entry/Files/SourceMap/Digest`，`Verify` 可校验 |
| 模块够用 | `jsrt/nodemods` 27 个 `node:*` 模块 + moejs `node:fs`/`fs/promises`/`buffer`；`Link` 让宿主注入模块优先于内置模块 |
| 宿主够用 | `jsrt.Host` 22 个通用字段覆盖非 agent 宿主的接缝；31 个 Ada 桥接字段留 nil |
| IPC 有先例 | `ada_go/plugins/provider/jsonrpc2` 已是「双向 JSON-RPC 2.0 + 行上限 + id/取消/通知」，按 ADR 0025 整体下沉为 `ada_jsrt/ipc`，mmnode 与 `ada_go` 共用一份 |
| 缺的是壳 | 入口形状、`process.argv/cwd/exitCode`、stdout/stderr、结束条件、依赖图、网络 provider、IPC —— 全在 `mmnode` 这一层，不进内核 |

**代价**（单人，含测试与文档）：

| 阶段 | 内容 | 估算 |
|---|---|---|---|
| P0 | `mmnode` 包 + `cmd/mmnode`（run/check/build）+ `process.js` 一处兼容改动 | 4–5 天 |
| P1 | IPC：`ipc/` 编解码 + `mmnode:ipc` + `serve` + 进程内直连；**同批**完成 ADR 0025 的合并与 ADR 0024 的 `Shell.Open` | 6–8 天（IPC 半程 2026-12-09 已落地；ADR 0025 的合并在 ADR 0026 S4 已随 jsonrpc2 删除而提前完成，见 ADR 0025 §7.2） |
| P2 | 网络 provider 下沉（`node:http`/`dns`/`net`/`tls`/`fetch`）、`check` 全量 ✅、`--watch`、缓存、`import()`、stdin | 5–7 天（`check` 全量 2026-12-09 已落地） |
| P3 | 信号、`--keep-alive`、示例、门禁与文档、`ada_chat` 进程管理器接入 worker | 3–5 天 |

合计 **3–4 周**，不新增第三方依赖。P1 比 v2 多两天：合并 `jsonrpc2` 与改 `Shell` 接口
都是「一处漏改就编译失败」的机械工作，但它们让「协议只有一份、门禁只有一条路径」变成事实。

**三个必须提前说清的取舍**：

1. **mmnode 不是 Node**：ESM only、无 CommonJS、无 `worker_threads`/`vm`/`inspector`；
   相对导入与 `node:*` 之外,第三方依赖只能走构建期打包(§4.6.2)——声明在
   `package.json`、bundle 进产物,运行时没有 `node_modules` 可解析。与 TS 插件规范一致。
2. **默认生命周期与 Node 不同**：v1 用「`main()` 结算即退出」+ `process.exit` + 信号，
   **不做**「事件循环空了自己退出」（`eventloop.Start` 在 idle 时永远等任务，见 §3 G5）。
3. **默认权限按「跑自己的代码」给**（像 `go run`）：FS 可写、网络直连、child 关闭。
   这是 CLI 的默认值，不写进 `jsrt`。

---

## 1. 目标与非目标

### 1.1 一句话定义

`mmnode` 是一个**单二进制、零 Node、只跑 TS** 的迷你运行时：`mmnode run script.ts`
把脚本当程序跑，但脚本读到的 `ctx`、`node:*` 与 agent 里的 TS 插件**是同一套规范**；
`mmnode serve script.ts` 还能把它变成一个可被父进程调用、也可回调父进程的 sidecar。

### 1.2 目标

| # | 目标 | 可检验判据 |
|---|---|---|
| G1 | 同一份 TS 规范两处可跑 | 只依赖 `ctx` 通用面 + `node:*` + `node:fs` 的 `plugin.ts`，`mmnode run` 与 `ada agent` 都能跑通 |
| G2 | 程序语义完整 | `argv`、`cwd`、`env`、`exit code`、stdout/stderr、顶层 await、`process.exit(n)` 都有确定行为 |
| G3 | 无 Node 依赖 | `CGO_ENABLED=0` 单二进制；不装 Node；`node_modules` 只在构建期读(§4.6.2),运行时不读 |
| G4 | 失败可见 | TS 语法错误带 `file:line:col`；运行时异常带**映射回 .ts 源码**的堆栈 |
| G5 | 权限可收紧 | 默认宽松，但 `--read-only` / `--deny-net` / `--allow-run` 能把能力收回来，JS 侧绕不过 |
| G6 | 规范可体检 | `mmnode check` 在跑之前报出未声明依赖、`.node`、`require`、`eval`、`ada:*`（应改 `node:*`） |
| G7 | 可被父进程驱动 | `mmnode serve` 暴露 handler、能回调父侧能力；父侧取消/超时/关闭有确定语义 |
| G8 | 产物可复用 | `mmnode build` 的 JSON 能被 `compile.ParseArtifact` 读入，直接当插件 `artifact` |

### 1.3 非目标（明确不做，不是「以后再说」）

- **不做完整 Node**：CommonJS、`require`(用户源码)、运行时 `node_modules` 解析、原生
  addon(`.node`)、`worker_threads`、`cluster`、`vm`、`inspector`、WASI；
- **不做包管理器**：没有 `npm i`、没有 lockfile 生成;`package.json` 只读 `dependencies`
  声明面(§4.6.2),安装仍由作者自己的包管理器在构建前完成;
- **不做 REPL / 调试器**：没有 `--inspect`，调试靠 `console` + IPC 日志；
- **不做 agent**：没有 kernel/preset/fiber/seam/policy；`ada:*` 默认一律不可用（`check` 给 `node:*` 迁移提示），只有纯机制模块 `env` 可经 `--allow-host env` 显式 opt-in；
- **不做新宿主协议**：对外仍然只有 RPC。mmnode IPC 是**父子进程通道**，不替代 RPC，
  也不把 agent 语义塞进执行层；
- **不做沙箱**：与 `go run` 同级信任；跑不可信代码请用子进程 + OS 隔离。

---

## 2. 现状盘点：哪些直接复用

| 需求 | 现有落点 | 状态 |
|---|---|---|
| TS→JS | `compile.Transform`（esbuild `api.Transform`，ES2022 ESM，无类型检查） | ✅ 直接用 |
| 多文件产物 | `compile.Build`（逐文件、入口校验、sha256 摘要）、`Artifact.Resolve`（相对导入、省略扩展名、`/index`） | ✅ 直接用 |
| 堆栈映射 | `Artifact.SourceMap` + `jsrt.mapStack` | ✅ 打开 `SourceMap` 即可 |
| JS 世界 | `jsrt.New`（一运行时一 goroutine、Link/Load、`Exports`、`Call/CallWithHost`） | ✅ 直接用 |
| 常驻循环 | `Options.Mode = LoopResident`（`Start()` + 永久 hold + `Wait`） | ✅ 直接用 |
| 顶层 await | `Load` 返回 `ErrModulePending` + `__adaReady` 哨兵 | ✅ 已支持 |
| 退出码 | `ExitPolicy=ExitRequest` + Resident → `process.exit(n)` → `Wait` 返回 `*jsrt.ExitError` | ✅ 直接用 |
| 定时器 | `eventloop` 安装 Node 形状定时器；Resident 下跨调用存活 | ✅ 直接用 |
| 文件 | moejs `node:fs` + `fsx.js` 补齐层 + `Permissions.FS`（Root/Mount/Cwd/Allow/Deny/配额） | ✅ 直接用 |
| Node 模块 | `jsrt/nodemods`（27 个）+ moejs `node` | ✅ 直接用 |
| Web API | `webapi.Install`（fetch/URL/Streams/AbortController/performance） | ✅ 直接用（P2 补网络出口） |
| 权限事件 | `Options.OnEvent`（`permission`/`uncaught_exception`/`unhandled_rejection`） | ✅ 直接用 |
| 异步宿主调用 | `nodenet.go`/`nodefsx.go`/`nodecrypto.go` 的 `loop.NewPromise()` + goroutine + settle 范式 | ✅ 可照抄给 stdin |
| IPC 帧/语义 | `ada_go/plugins/provider/jsonrpc2`（双向 JSON-RPC 2.0、行上限、id/取消/通知） | ✅ 同形实现（见 D13） |

**`jsrt.Host` 的通用面**（22 个字段；mmnode 按需实现，Ada 桥接 31 个字段留 nil）：

```go
Provide / Emit / On / OnBackground / Effect / Waterfall / WaterfallPriority
Shell / ShellExec
Tool
FSRead / FSWrite / FSEdit / FSSearch / FSList   // mmnode 不注册 ada:fs，可留 nil
HTTPDo / DNSLookup / NetDial / TLSDial / NetListen / TLSListen
Secrets
```

`StoreGet / StoreSet / StoreDelete / StoreList` 在 README 里归 Ada 组，但语义是通用 KV
（`ctx.store`），mmnode 也实现，不算 agent 能力。

---

## 3. 缺口与证据

> 缺口全部在「壳」上；`jsrt` 只需一处向后兼容的小改（G2 的 argv 一族），其余都在 `mmnode` 里做。

| # | 缺口 | 证据 | 影响 |
|---|---|---|---|
| G1 | 没有 `console` | `runtime.go` load 段注释「裸 Runtime 没有 console(C4)」；`prelude.js` 只补 `queueMicrotask` | 脚本没有 stdout |
| G2 | `process` 是硬编码的 | `nodemods/src/process.js`：`argv = []`、`execPath = "/ada"`、`cwd()` 恒 `/workspace`、`pid = 0`、`exitCode` 不可写 | 无法传参、无法真实 cwd、无法设退出码 |
| G3 | 没有 stdin/stdout/stderr | `nodemods/src/tty.js` 注释「不存在可交付给插件的 stdin/stdout 流」；`readline` 需要外部 `input` 流 | 不能读管道、不能流式输出 |
| G4 | `process.exit` 有双前置条件 | `runtime.go` 1267–1272：非 `ExitRequest` 或非 `Resident` 都报错 | mmnode 必须两者都设（设计上正好要） |
| G5 | **常驻循环没有空闲退出** | `runtime.go` 1298–1305 取永久 hold；`Wait` 只在 `Close`/退出请求时返回；`eventloop` 的 `Start` 是 "alive while idle" | 「脚本跑完自动退出」只能靠 `main()` 结算或显式 `exit` |
| G6 | 没有 `Importer` | `load` 建 runtime 只传 `MemoryLimit`/`DisableDynamicCode`；moejs：`Importer == nil` 时 `import()` reject `TypeError` | 动态导入、`import.meta` 不可用 |
| G7 | 只有「导出函数 + Call」模型 | `Call` 需要导出名；`boot.js` 只导出 `__adaInvoke`/`__adaInvokeFn` | 没有「把模块当程序跑」的入口，需要合成入口 |
| G8 | 源码收集在 `ada_go` | `platform/loader/loader.go` 的 `CollectSources`；`ada_jsrt` 只有 `Build(map[string]string)` | mmnode 需要自己的磁盘装载与依赖图 |
| G9 | 网络 provider 在 `ada_go` | `platform/bridge/node_net.go` 实现 `HTTPDo/DNSLookup/NetDial/TLSDial` | 独立 mmnode 要么复制，要么下沉（§4.10） |
| G10 | shell provider 在 `ada_go` | `bridge/plugin.go` 626–735 的 `Shell`/`ShellExec` 走 seam 链 | `node:child_process` 需要一份本地实现（§4.7） |
| G11 | 权限默认全拒绝 | `Permissions` 零值 = 全部拒绝 | 本地跑脚本要另一套默认值（§4.8） |
| G12 | fs 只有虚拟根 | `installNode` 用 `FS.Root + Mount(/workspace) + Cwd` | 脚本看到虚拟路径（设计保留，D4） |
| G13 | 没有信号 | `process.on('SIGINT')` 未接线；`jsrt` 不注册 signal handler | 只能由 mmnode 捕获 → `Close` |
| G14 | 没有 watch/缓存 | —— | 开发体验项，P2 |
| G15 | **没有父子通道** | `shell`/`jobs` 只有整包 stdout/stderr（`bridge` 的 `shellExec` 返回一次性 JSON），无法请求/响应；`jsonrpc2` 住在 `ada_go` 插件里 | 长跑/重状态 TS 只能塞进进程内的同一个 worker（`ts-background.md` §5 已记录排队问题） |

---

## 4. 设计

### 4.1 归属与包结构

按 AGENTS §3 决策树：`mmnode` 是「装载、编译、执行」机制的第二个**宿主**，
不是插件、不是新内核，因此归 L2 基础设施，**放进 `ada_jsrt`**，不新建模块。

| 方案 | 结构 | 评价 |
|---|---|---|
| **A（选）** | `ada_jsrt/mmnode` + `ada_jsrt/ipc` + `ada_jsrt/cmd/mmnode` | 与 `compile`/`jsrt` 同版本演进；`ada_go` 将来可直接 import；不新增 `replace` 链 |
| B | 新模块 `ada_mmnode`（第 6 个 `go.mod`） | 多一层 `replace`、多一条发布/CI；现在没有第二个消费者 |
| C | 放进 `ada_go/cmd` | 把 kernel/装配层拖进「纯脚本运行器」 |

```text
ada_jsrt/
  compile/                 不动
  jsrt/                    不动（除 nodemods/process.js 的兼容改动 + Resident 回调修复 + Host.Print
                           + 两个通用扩展点 ModuleSources / Invoke，见 §4.9 的 A7/A8）
  mmnode/                  ✅ P0：宿主实现
    mmnode.go              Run/BuildArtifact/Options、入口分发、退出码；assemble 与 serve 共用
    loader.go              磁盘入口 → esbuild metafile 依赖图 → 合成入口
    host.go                jsrt.Host 的适配层:机制接 pluginhost 的 Bus/Session/Exec,只留 stdin/print/诊断落点
  pluginhost/              宿主模块反转注册机制:Registry/Session/Dispatch + Bus(总线)+ Exec(子进程出口)+ EnvModule
    defaults.go            默认权限/配额、process 注入、输出落点
    artifact.go            产物落盘 + plugin.json 草稿
    serve.go               ✅ P1：子侧 serve + 父侧 Worker/Spawn/Serve + 握手/取消/关闭
    ipcmodule.go           ✅ P1：mmnode:ipc 的 JS 源码与 handler 服务前缀
  ipc/                     ✅ P1：JSON-RPC 2.0 NDJSON 编解码 + 连接（无业务词汇）
  cmd/mmnode/
    main.go                ✅ P0：run / check / build / version；✅ P1：serve
  docs/mmnode-design.md    本文件
```

尚不存在的文件在设计里出现时都标了 ⬜（`nodehost/`、`Shell.Open` 相关、`--watch`），
以免读者按图去找一个还没写的东西。

预算与实际（P0 落地后回填，**估算偏低，如实记录**）：

| 范围 | 设计估算 | 实际 | 说明 |
|---|---|---|---|
| `mmnode/` | ≤ 900 | **2063** | P0 的 1323 + P1 的 `serve.go` 1001（两侧 + 握手/取消/关闭/限额）、`ipcmodule.go` 133；`mmnode.go`/`host.go` 各增约 20 行（assemble 共用、OnService 接缝） |
| `cmd/mmnode/` | ≤ 250 | **623** | 参数解析（混排重排、单位解析、`--` 切分）+ 五个子命令 + 用法文本 |
| `ipc/` | ≤ 450 | **1162** | P1 的 517（诊断帧与「超限继续读」，见 §4.11.1）+ 流式扩展 `stream.go` 与连接层改造（§4.11.2）；预算重估与 `mmnode/` 同理，待与拆分计划一起处理 |

估算错在哪：我按「一个 main + 一个 Host 结构体」估的，但**程序语义的实际面比插件大** ——
退出码有三条来源（main 返回值 / `process.exit` / 信号）、产物要同时管 Artifact 与清单、
规范提示要能直接照着改。P1 又验证了同一件事：两侧协议 + 取消 + 限额不是「再加一个文件」。

P1 之后的拆分计划（**下一步就要做，不是待办清单**）：`serve.go` 按「子侧（serve.go）/
父侧（worker.go）/ 桥接（bridge.go）」拆成三个文件，总行数不变但职责单一；
`mmnode/` 的预算按 2200 重估（与 `cmd/mmnode/` 同理，本包不受 `ada_go` §5.3 的插件预算约束）。

### 4.2 程序契约（mmnode TS 脚本规范 v1）

**两种运行模式**：

| 模式 | 命令 | 入口 |
|---|---|---|
| 程序 | `mmnode run script.ts [-- args]` | `main(ctx, args)` → `apply(ctx, config)` → 纯顶层，取第一个命中的 |
| 服务 | `mmnode serve script.ts` | 顶层执行 + 可选 `setup(ctx)`；然后等 IPC 帧，**不调用 `main`** |

**入口形状**：

| 优先级 | 形状 | 语义 |
|---|---|---|
| 1 | `export async function main(ctx, argv: string[])` | 程序入口。`ctx` 是第一个参数（与 `apply` 同位置，可忽略）；`argv` = `process.argv.slice(2)`；返回值是数字时即退出码 |
| 2 | `export function apply(ctx, config)` | **插件兼容模式**：`config` 来自 `--config <json|file>`；用本地宿主跑一次 |
| 3 | 无导出 | 纯脚本：模块顶层执行（含顶层 await）就是整个程序；`__adaReady` 之后即结束 |

**退出码的三条来源**（优先级从高到低）：`process.exit(n)` → `main` 的返回值 → `0`。
`process.exit` 走 `ExitPolicy=ExitRequest` 的 `requestExit`，最终由 `Wait` 返回
`*jsrt.ExitError` 读出来；`main` 的数字返回值由宿主直接采用。`--keep-alive` 时
`main` 结算**不**代表结束，转去 `Wait` 直到 `process.exit` 或信号。

`serve` 模式额外认 `export async function setup(ctx)`：在发出 `mmnode/ready` 之前调用一次，
用来注册 handler / 建立资源。`main` 在 serve 模式下不调用（避免一次程序式执行把服务跑完）。

**为什么 main 带 ctx**：`apply(ctx, config)` 的 ctx 永远是第一个参数；`main` 沿用同一位置，
脚本可以只写 `main(_ctx, argv)` 忽略它。参数只走 JSON（`CallWithHost` 的既有语义）。

**程序环境**：

| 项 | 值 | 说明 |
|---|---|---|
| `process.argv` | `["/mmnode", "<script 虚拟路径>", ...args]` | `--` 之后的参数原样传；来自 `Options.Globals` 注入的 `__adaProcess`（§4.5） |
| `process.execPath` | `/mmnode` | 虚拟值，不暴露宿主绝对路径 |
| `process.cwd()` | `--root` 对应的虚拟挂载点（默认 `/workspace`） | 与 `node:fs` 的 `Cwd` 同一来源 |
| `process.env` | 默认全部可读、进程内可写 | `--env NAME,...` 收窄；`Set` 只改 JS 视图 |
| `process.exitCode` | 可写；`process.exit()` 优先 | §4.5 |
| stdout / stderr | `run` 模式：`console.log/info/debug` → stdout，`warn/error` → stderr；`ctx.log` → stderr。`serve` 模式：**全部 → stderr**（stdout 是 IPC 通道） | §4.4 |
| stdin | ✅ P2：`Host.StdinRead`（`serve` 模式下 stdin 是 IPC 通道，不能再当输入） | §4.4 |
| 结束 | `main()` 结算 / `process.exit(n)` / 信号 / `--timeout`；`serve` 模式到 `mmnode/shutdown` 或 stdin EOF | §4.3 |
| 退出码 | `0` 成功；`1` 编译或运行失败；`2` 用法错误；`124` 墙钟超时；`125` CPU 忙碌预算超限；`130` SIGINT；`143` SIGTERM | 与 `ada` CLI（0/1/2）对齐并扩展；124/125 分开是让 shell/CI 区分「等太久」与「烧太多 CPU」（§4.3.2） |

**模块白名单**：

| 类别 | 允许 | 说明 |
|---|---|---|
| 相对导入 | `./x`、`../x`（可省扩展名、`/index`） | 与 `Artifact.Resolve` 完全一致 |
| `node:*` | `fs`、`fs/promises`、`buffer`、`path`、`os`、`events`、`util`、`assert`、`url`、`querystring`、`string_decoder`、`process`、`timers`、`timers/promises`、`stream`、`stream/promises`、`stream/web`、`readline`、`readline/promises`、`perf_hooks`、`crypto`、`zlib`、`child_process`（需 `--allow-run`）、`http`、`https`、`dns`、`dns/promises`、`net`、`tls` | 同一份 `nodemods` |
| mmnode 专有 | `mmnode:ipc`（仅 `serve`/嵌入模式注册） | §4.11 |
| 产物内部 | `__mmnode_globals.ts`（生成文件，不是模块名） | 合成入口 import 它，脚本不该直接引 |
| 第三方依赖 | 裸说明符（`lodash`、`pkg/sub`、`@scope/pkg`） | 仅限 `package.json` 的 `dependencies` 声明过的包,构建期打包(§4.6.2);未声明/版本不符/`.node` 一律拒绝并给出修法 |
| **禁止** | 未显式开放的 `ada:*`（`ada:env` 需 `--allow-host env`）、`node:worker_threads`/`vm`/`inspector`/`cluster`、`file:`/`http:`/`data:` 说明符、相对路径直达 `node_modules` | 报错文案要说明替代写法（「`ada:fs` 请改用 `node:fs`」、依赖按包名 import 并声明） |

**文件 API 的迁移提示**（决策 3：只给 `node:fs`）：`check` 对 `ada:fs` / `ada:shell` /
`ada:store` / `ada:secrets` 给出对照表：

| 规范里的写法 | mmnode 里的写法 |
|---|---|
| `ada:fs.read/write/edit/search/list` | `node:fs` / `node:fs/promises`（同一 `Permissions.FS`） |
| `ada:shell.run/exec` | `node:child_process` 的 `execFile`（需 `--allow-run`） |
| `ada:store.get/set` | `ctx.store`（`apply` 模式）或脚本自己落 `node:fs` |
| `ada:secrets.get` | `process.env`（`--env` 白名单） |

**与 TS 插件规范的对应**：

| 规范条款 | mmnode 行为 |
|---|---|
| ESM only | 同（`FormatESModule`；`require`/`module.exports` 在 `check` 报错） |
| 第三方依赖构建期打包 / 禁止运行时 `node_modules`、`.node` | 同（§4.6.2）；`check` 编译前先报未声明与 `.node` |
| 禁止 `eval` / `new Function` | `DisableDynamicCode: true`，运行时 `EvalError`；`check` 静态告警 |
| `apply(ctx, config)` 可重入、无模块级状态 | 兼容模式支持；一次性进程里可重入无意义，`check` 只给「模块级可变状态」告警 |
| `ctx.*` 通用面 | 全支持（§4.7） |
| `ctx.tool` 给模型用 | 保留注册（`--list-tools`），v1 没有调用方 |
| 定时器不跨调用（插件语义） | **偏离**：mmnode 是 Resident，定时器是进程级 |
| 周期任务用 `sched` | **偏离**：无 `ada:sched`；脚本用 `setInterval` 或 IPC 由父侧驱动 |
| 没有 `console` | **偏离**：mmnode 提供 `console`（没有它就不叫 mini node） |
| `ada:*` 模块 | **偏离**：默认一个都不给（决策 3 只留 `node:fs`）；纯机制模块 `env` 可 `--allow-host env` 显式 opt-in |
| 注释/文案中文、标识符英文 | 同 |

### 4.3 执行模型

```text
mmnode run script.ts [-- args]
  │
  ├─ loader：入口 + esbuild metafile 依赖图 → compile.Build（SourceMap=true）
  ├─ gen：合成入口 __mmnode_entry.ts（import "./__mmnode_globals.ts"; export * from 用户入口）
  ├─ jsrt.New(Mode=Resident, ExitPolicy=ExitRequest, Artifact, Host=mmnodeHost, Globals=__adaProcess
  │            [serve: Modules["mmnode:ipc"]])
  │     └─ loop.Start() → Load → 用户模块顶层（含顶层 await）→ __adaReady
  ├─ 入口分发：main → CallWithHost(ctx,"main",args)；apply → CallWithHost(ctx,"apply",cfg)；无 → 不调
  ├─ 结束：main 结算 / process.exit / 信号 / 超时 /（serve）shutdown
  └─ Close(ctx) → Wait 拿 *ExitError{Code} → 进程退出码
```

**为什么必须 Resident**：`process.exit` 要它（G4）；定时器、`fs.watch`、`node:net` 服务端
也只在 Resident 下成立。Scoped 的「一次 Call 一次循环」与程序语义冲突。

**启动**：`jsrt.New` 已经把「加载 + 顶层 await」等完（`StartupTimeout` 默认 30s），
所以 mmnode 拿到 Runtime 时用户模块顶层**已经执行过**。入口分发顺序：

1. `rt.Exports()`（已过滤 `__ada*`）里有 `main` → `CallWithHost`；否则有 `apply` → `CallWithHost`；
2. 都没有 → 不调用（顶层已是全部）。

**结束的四条路径**：

| 路径 | 行为 |
|---|---|
| `main()` 结算 | 返回数字 → 退出码；其它 → 0。随后 `Close` |
| `process.exit(n)` | `ExitRequest` → `requestExit` → `Close` → `Wait` 返回 `ExitError{n}` |
| 信号 | 捕获 SIGINT/SIGTERM → 取消调用 ctx（中断 JS）→ `Close` → 130/143 |
| `--timeout` | 同信号路径，退出码 124（墙钟，等待也计入） |
| CPU 超限 | 看门狗中断 JS → 运行时作废 → 退出码 125（忙碌预算，等待不计，§4.3.2） |

**未处理的拒绝/异常**：`OnEvent` 收到 `unhandled_rejection` / `uncaught_exception` 时打印
stderr 并置「失败」标记（默认最终退出码 1，`--no-exit-on-error` 关）。`OnEvent` 可能在循环
goroutine 上被调用，**不能直接 `Close`**（`Terminate` 会等循环，自己等自己）——用 channel
交给 supervisor goroutine。

**取消的代价**：Resident 下取消 `Call` 的 ctx 会 `interrupt` + 2s 宽限，之后运行时被标记
`broken`（`runtime.go` 2901–2914）。对进程退出无所谓；但**同一进程内不能「取消再复用」**，
所以 `--watch` 必须「关旧 Runtime、建新 Runtime」。

**`--keep-alive`**：`main` 结算后不退出，转 `Wait`，直到 `process.exit` 或信号。

#### 4.3.1 `--watch`(ADR 0029,✅ P2 已落地)

`mmnode run --watch script.ts` 跑完不退出:每轮 `Run` 之后用 `WaitForSourceChange`(ticker 采样
(路径, size, mtime),默认 200ms、`--watch-interval` 收进 50ms–5s)等一次变更,再整进程重跑。

| 项 | 行为 |
|---|---|
| 监听范围 | 上一轮产物的**用户源码**文件;生成文件(`__mmnode_*`)不盯 |
| 首轮就编译失败 | 只盯入口文件 —— 改到能编译为止,不退出 |
| 提示 | `OnRerun` → CLI 打印「文件变化,重跑」到 stderr |
| 退出 | `Ctrl-C`/`SIGTERM` → ctx 取消 → 130/143,不打印「重跑」 |
| 已知边界 | 新增一个被 import 的文件时,要先改一次被监听文件才被发现(不监听目录) |
（`serve` 模式天然常驻，不需要它。）

#### 4.3.2 CPU 硬限额（看门狗，✅ 已落地）

四类限额语义不同，不要混用：

| 限额 | 计什么 | 默认 | 超限结局 |
|---|---|---|---|
| `--max-memory`（`Limits.MemoryBytes`） | JS 堆保留+分配 | 256 MiB | 引擎中断，`ErrMemoryLimit` |
| `--startup-timeout`（`Limits.StartupTimeout`） | 启动墙钟（含顶层 await 等待） | 30s | `ErrStartupTimeout` |
| `--timeout` / `--ipc-timeout`（调用 ctx） | 单次调用/请求墙钟（等待也计入） | 不限 / 30s | 取消 ctx，退出码 124 / IPC `-32002` |
| `--cpu-budget`（`Limits.CPUBudget`） | 单次调用（及启动）的**忙碌时间**：同步占用事件循环的时间，等待定时器/IO/宿主异步不计 | 30s（`0` 表示不限） | 看门狗中断，`ErrCPUBudgetExceeded`，退出码 125 / IPC `-32005`，运行时作废须重建 |

机制（`jsrt/cpu.go`）：moejs 没有 fuel/指令计数，JS 又跑在事件循环 goroutine 上
（Resident 下宿主拿不到它的 OS 线程），跨平台读线程 CPU 时间要钉线程 + 三套系统
调用。看门狗改用**探针采样**：每间隔（预算/20，收进 [2ms, 50ms]）向循环投一个
空任务；探针在一个间隔内没被执行，说明循环正被同步 JS（或同步宿主回调）占住，
该间隔计入忙碌。计量是采样近似（误差不超过一个间隔），分片计算按单次调用累计，
让出循环的短片段按采样计入。同一运行时并发在途的调用共享计量（无法归因到具体
哪一个）；无在途调用时 Resident 后台回调（`setInterval` 等）按连续忙碌累计。
超限不是静默的：中断 JS、标记 `broken`、发 `cpu_budget_exceeded` 事件（mmnode
打到 stderr）、唤醒在途调用与 `Wait`，错误可 `errors.Is(ErrCPUBudgetExceeded)`
与墙钟超时区分。插件侧同一套机制：`bridge.Options.CPUBudget`（宿主策略，默认
30s，负值不限；不进插件清单，插件不能自报放宽），超限后经既有 `OnBroken`
自动重载。长计算脚本用 `--cpu-budget` 调大或关掉；等待型长任务不受影响，
这是它与 `--timeout` 的分工。同步宿主回调阻塞期间循环被占，计入忙碌；
宿主 Go 代码自身死循环看门狗停不掉（中断只能停 JS，与取消同级边界）。

### 4.4 console 与 stdio

**为什么不能用 `Globals` 注入函数**：`Options.Globals` 走 `SetGlobal` → `FromGo`，函数值会被
变成空对象（`runtime.go` 680 行附近注释已踩过）。所以 `console` 只能由 **JS 文件**定义。

**做法**：`gen.go` 生成一个普通的 artifact 文件 `__mmnode_globals.ts`，合成入口第一行 import 它：

```ts
// __mmnode_globals.ts（生成，进 Artifact.Files，因此 run/build 两条路都能用）
const sink = (globalThis as any).__adaLog || function () {};
const emit = (stream: string) => (...args: unknown[]) => sink(stream, args);
(globalThis as any).console = {
  log: emit("out"), info: emit("out"), debug: emit("out"),
  warn: emit("err"), error: emit("err"), trace: emit("err"),
};
```

`__adaLog` 是 `jsrt` 本来就注入的全局（`runtime.go` 1136），落到 `nativeLog`。
**P0 已改成走 `jsrt.Host.Print`**：`nativeLog` 识别「首参是 `"out"`/`"err"` 且次参是数组」
这种形状，直接调 `Print(stream, text)`（`text` 已按 `%` 或空格拼接格式化好）；
其余调用（脚本自己的 `ctx.log(...)`）保持历史行为，走 `Logf("%v", parts)`。

为什么不能只靠 `Logf`：它的契约是「一个格式化串 + 参数」，宿主拿不到流，
也拿不到「要按 console 规则逐参数格式化」这件事。P0 的冒烟立刻撞上
（`[out [参数: a,b]]` —— 流标记和参数表被当成两个普通值打进 `%v`）。

**`serve` 模式（P1）**：stdout 是 IPC 通道，`Print` 一律写 stderr（`console.log` 也不例外）；
结构化日志走 `mmnode/log` 通知（§4.11），由父侧落盘。

**stdin（P2，✅ 已实现 2026-12-09）**：`Host.StdinRead(ctx, maxBytes) (string, error)` + 异步 native
`__adaHost.stdinReadAsync(maxBytes) → Promise<string>`：读在 goroutine 里做，完成后 `settle`
（同步读会把 worker 按住，而 stdin 可能永远没有数据）。`process.stdin` 是 `process.js` 里
一个最小的 Readable 形状（`on("data")/on("end")/on("error")` + `pause/resume/read/setEncoding`），
挂上第一个 `data` 监听器就进入 flowing —— `node:readline` 因此在它上面直接可用。
**`serve` 模式不提供 `process.stdin`**（那里 stdin 是 IPC 帧通道）；`Options.Stdin` 为 nil 时
`__adaHost.stdinReadAsync` 根本不存在，脚本看到的是 `undefined` 而不是一个永远读不到东西的流。
已知边界：按 **UTF-8 文本**分块（不做二进制流），分块边界可能切开多字节字符。

### 4.5 `process` 形状

**改之前**：`argv = []`、`execPath = "/ada"`、`cwd()` 恒 `/workspace`、`pid = 0`、
`exitCode` 是不可写的 `let`。插件宿主需要这些常量，程序宿主需要真实值 —— 所以做成
「有注入就用注入值，没注入退回原常量」。

**已实现**（`nodemods/src/process.js`）：读宿主注入的纯数据全局 `__adaProcess`。

```js
const proc = globalThis.__adaProcess || {};
export const argv = Array.isArray(proc.argv) ? proc.argv.slice() : [];
export const execPath = typeof proc.execPath === "string" ? proc.execPath : "/ada";
export const pid = Number(proc.pid) || 0;
export function cwd() { return typeof proc.cwd === "string" ? proc.cwd : "/workspace"; }
```

`exitCode` 的可写性：用一个挂在 `globalThis.__adaExitState` 上的盒子（`{ code: 0 }`）承载，
具名导出 `exitCode` 与默认导出对象的访问器都读写它；`process.exit(code)` 在
`code === undefined` 时读该盒子。

`__adaProcess` 由 mmnode 通过 `Options.Globals` 注入（纯数据，`FromGo` 支持）：

```go
Globals: map[string]any{"__adaProcess": map[string]any{
    "argv": []any{"/mmnode", "/workspace/script.ts", "a", "b"},
    "execPath": "/mmnode",
    "cwd": "/workspace",
}}
```

> 为什么走 `Globals` 而不是 `jsrt.Options` 新字段：mmnode 是唯一需要它的宿主；
> 加字段等于把「程序语义」写进执行层，而 `Globals` 本来就是宿主扩展点。
>
> **`argv[0]` 必须等于 `execPath`**（都是 `/mmnode`）：按 Node 习惯比对这两个值的脚本
> 不该因为宿主不同而静默走错分支（`TestProcessEnvInjected` 守着这一条）。
>
> **没有 `__mmnodeExitCode()` 导出**：退出码由 `main` 的返回值承载，再加一个导出名
> 等于把同一件事表达两遍（见 §4.6）。

### 4.6 模块解析、编译、缓存与产物

**依赖图**：不用正则扫 `import`（注释、模板串、`import(` 都会误判），用 esbuild metafile：

```go
res := api.Build(api.BuildOptions{
    EntryPoints: []string{entryAbs}, AbsWorkingDir: root,
    Bundle: true, Write: false, Metafile: true,
    Format: api.FormatESModule, Target: api.ES2022,
    External: []string{"node:*", "mmnode:*"},   // ada:* 不进表：未开放的直接报错,显式开放的由图期插件逐个 external
})
// res.Metafile.Inputs：每个输入的 imports 就是图的边
```

拿到图之后**仍然逐文件 `compile.Transform`**，保持 `Artifact` 的「一文件一模块」形状
（Link、堆栈映射、digest 都建立在这个形状上）；metafile 只用来解析路径，产物不用它的
bundle 输出。

- 裸说明符（`lodash`）被图期插件捕获并标 external,不在图期解析,交给构建期
  依赖打包(§4.6.2)的声明门控;裸内置名（`path`、`fs/promises` 等）是宿主模块,
  同样 external 但不进清单;`file:`/`http:`/`data:` 说明符直接拒绝;
- `ada:*` 默认同样在这一步报错，并给 §4.2 的迁移提示（`ada:env` 的提示给出 `--allow-host env`）；`Options.HostModules` 显式开放的命名空间由图期插件标 external，运行时由 pluginhost 会话注入 shim 并做 dispatch 门禁；
- 图外的文件（`../outside.ts`）默认拒绝，`--allow-outside` 放开；
- `tsconfig.json` 存在时读出透传 `TsconfigRaw`（装饰器、`useDefineForClassFields`）；
- 默认 `SourceMap: true`，堆栈经 `mapStack` 映射回 `.ts`；
- 缓存（P2，✅ 已落地 2026-12-09）：`.mmnode/cache/<sha256(options+sources)>.artifact.json`，
  命中直接 `compile.ParseArtifact`（自带 digest 校验）；不缓存字节码（moejs 硬约束）。
  key = 缓存版本 + entry + SourceMap + TsconfigRaw + ForPlugin + 每个源文件的 (路径, sha256)
  + 依赖锁定清单(§4.6.2;缓存版本已升到 2);有依赖时仍先 bundle 才能算 key,缓存省的是逐文件编译;
  原子写（temp → rename）；损坏/截断只当未命中（缓存不能变成故障源）。默认关闭，`--cache` 显式打开。

**合成入口**（`loader.go` 生成，`run` 与 `build` 共用同一份）：

```ts
// __mmnode_entry.ts（程序模式）
import "./__mmnode_globals.ts";
import * as user from "./<用户入口>";
export * from "./<用户入口>";
void user;

// __mmnode_entry.ts（--for-plugin：只装 globals，导出面与源码一致）
import "./__mmnode_globals.ts";
export * from "./<用户入口>";
```

> **没有 `__mmnodeEntry` 导出**（设计初稿曾打算加，实现时否掉了）：退出码由 `main` 的
> 返回值承载，「Go 调一个 JS 函数拿退出码」等于把同一件事表达两次。`process.exit` 的
> 退出码走 `*jsrt.ExitError` 旁路，也不需要它。
>
> 合成入口不新增任何导出名 —— `__mmnode*` 前缀本来也会被 `Exports()` 过滤掉，
> 用户表面因此与源码声明完全一致（这正是 `--for-plugin` 需要的）。

**`mmnode build`（可当插件 artifact）**：

| 项 | 值 |
|---|---|
| 产物 | `compile.Artifact` JSON（`Entry`/`Files`/`SourceMap?`/`Deps?`/`Digest`），可被 `compile.ParseArtifact` 读入 |
| `Entry` | `__mmnode_entry.ts`（合成入口） |
| `Files` | 用户文件 + `__mmnode_globals.ts` + `__mmnode_entry.ts` + 依赖 bundle（`__mmnode_deps__/<说明符>-<hash>.js`） |
| `--for-plugin` | 合成入口只 `import globals` + `export *`（不 import user 命名空间）；产物放进插件目录，清单写 `"artifact": "app.artifact.json"` |
| 清单草稿 | ✅ 已做（决策 4）：`WriteManifestDraft` 只写 `id/name/version/kind/artifact`；已有清单时只补/更新，不覆盖作者的 `inject`/`caps`/`ui`/`entry` |
| 限制 | 用了 `mmnode:ipc` 或 `ada:*` 的脚本不能走插件产物（编译期就报）；`process.argv` 在插件里为空（宿主没注入 `__adaProcess`），`console` 仍可用（走 `__adaLog` → 插件日志） |

#### 4.6.1 `check` 全量(P2 已落地,2026-12-09)

`mmnode.Check(opts)` 是「只编译 + 规范体检」的完整实现(CLI 的 `mmnode check` 就是它):

| 项 | 行为 |
|---|---|
| 顺序 | 解析依赖图并读源码 → 扫规范规则 → 编译。规范结论**先**产生,编译失败也照常打印(一次看到两类问题) |
| 规则 | `require(` / `module.exports` → `cjs`;`eval(` / `new Function(` → `dynamic`。类别字段稳定,便于脚本化 |
| 行号 | 用户源码的原始行号(`1` 起);只扫依赖图中的文件,无关文件不误报 |
| 注释 | 去掉行内 `//` 后再匹配;多行块注释与字符串里的 `//` 仍可能误判(静态体检接受的精度) |
| 迁移表 | `ada:*` 在依赖图阶段就失败,`specifierHint` 给逐项对照(`ada:fs`→`node:fs`、`ada:shell`→`node:child_process execFile`、`ada:store`→`ctx.store`/`node:fs`、`ada:secrets`→`process.env`、`ada:plan`/`ada:llm`→「属于 agent」;`ada:env`→提示 `--allow-host env` 显式开放) |
| 退出码 | 有任一规范问题 → 1(与编译失败同档);CLI 一次把结论与文件名都打出来 |
| 不查什么 | `node:worker_threads` 等「链接期才暴露」的问题:它们在 Link 阶段已有明确报错,重复报只会更吵。裸说明符由声明门控在打包阶段把关(未声明/版本不符/`.node` 直接让 check 失败) |

#### 4.6.2 构建期依赖打包(已落地)

第三方纯 JS/TS 依赖走「构建期打包、运行时查表」,不打开运行时裸导入:

| 环节 | 约定 |
|---|---|
| 声明 | 说明符所属包必须在 Root 的 `package.json` 的 `dependencies` 里声明;未声明、没 `package.json`、声明未装,一律拒绝并指出修法。相对路径直达 `node_modules` 同样拒绝(绕过门控的后门) |
| 版本 | 读 `node_modules/<pkg>/package.json` 的实际版本,与声明比对(精确/`^`/`~`/`>=` 等复合条件、部分版本与 `x` 区间;`^0.2` 上界是 `<0.3`;判定不了的写法如 `\|\|`、`file:`、`workspace:` 一律不满足,请改精确版本)。不符拒绝,不静默用装错的包 |
| 打包 | 每个裸说明符(含子路径、`@scope/pkg`)用 esbuild 单独 bundle 成 ESM(`__mmnode_deps__/<说明符>-<hash>.js`,hash 防 `a/b` 与 `a_b` 撞名);传递依赖一并打入,不要求单独声明。`node:*` 与裸内置名 external(运行时 linker 解析);`exports` 走 `node` 条件;`process.env.NODE_ENV` 定义为 `"production"` |
| 拒绝 | `.node` 原生模块(直接、传递、相对引用都算)、依赖里引用 `ada:*`/`mmnode:*`(宿主注入面不是库依赖)、URL/`file:`/`data:` 说明符。资产文件(`.wasm`/`.txt` 等非 JS)没有 loader,bundle 阶段报错 |
| 锁定 | `Artifact.Deps` 逐条记录 `{name, version(实际安装), specifier, file, digest(bundle 内容 sha256)}`;产物 `Digest` 覆盖文件与清单,改任一处 `Verify` 都拒绝。清单不进 `plugin.json`——它与 bundle 同属一份产物、被同一 digest 覆盖,`plugin.json` 是跨模块契约,不为执行层细节扩字段 |
| 运行时 | `Artifact.Resolve` 对裸说明符只做清单精确匹配查表(子路径也要单独声明过的说明符才算);动态 `import("pkg")` 同样走这张表。没有清单的旧产物 digest 公式不变、JSON 不出现 `deps` 字段,存量 artifact 不失效 |
| 缓存/watch | 缓存 key 含锁定清单(同版本内容被换掉也会重打);`--watch` 盯 `package.json` 但不盯整棵 `node_modules`(装完依赖改一次源码或 `package.json` 触发重跑) |

示例:`examples/mmnode/deps/`(声明 + vendored 小包 + `apply` 插件形态);
用例:`mmnode.TestDeps*`、`compile.TestArtifactDeps*`/`TestArtifactNoDepsDigestCompat`。

### 4.7 能力矩阵（Host 的本地实现）

第四批起总线机制下沉 `pluginhost.Bus`（服务表/监听含后台队列/waterfall/工具登记/私有 KV/effects 清理栈），`mmnode/host.go` 只剩适配层：把 Bus/Session/Exec 接到 `jsrt.Host` 回调形状，保留 stdin/print/诊断落点。`Dispatch`/`DispatchAsync` 接 pluginhost 会话（注册表只注册纯机制 `EnvModule`，`HostModules` 白名单裁剪 + dispatch 门禁）；`Exec` 只在 `--allow-run` 时接 `pluginhost.Exec`。

| `ctx.*` / 模块 | mmnode v1 | 实现要点 |
|---|---|---|
| `ctx.log` | ✅ | `Logf` → stderr（`Print` 只管 console，两路分开） |
| `ctx.provide` | ✅ | `pluginhost.Bus` 服务表（值是 `any`，`OnService` 钩子在适配层断言 `*jsrt.Service`）；`--list-services` |
| `ctx.emit` / `ctx.on` | ✅ | `pluginhost.Bus` 同步总线；监听器抛错经 `OnError` 回调记诊断，不影响 emit |
| `ctx.on(..., {background:true})` | ✅ | `pluginhost.Bus` 后台队列（上限 16，满了丢弃并记日志）+ 单次超时；处理仍回到同一 worker 串行 |
| `ctx.effect` | ✅ | `pluginhost.Bus` 清理栈，关闭前逆序执行（会话释放最先登记、最后执行） |
| `ctx.waterfall(..., priority)` | ✅ | `pluginhost.Bus` 优先级链（高优先级在外层）；`next` 同步 |
| `ctx.tool` | ✅（注册） | `pluginhost.Bus` 工具登记；`--list-tools`；v1 无调用入口 |
| `ctx.store.*` | ✅ | `pluginhost.Bus` 私有 KV（内存，进程结束即丢；缺键返回 `"null"`） |
| `node:fs` / `node:fs/promises` | ✅ | moejs `node` 包 + `Permissions.FS`（`Allow` 逐路径） |
| `node:child_process` | ✅（`--allow-run`，第四批起真正生效） | `Host.Exec` 接 `pluginhost.Exec`：直接执行（不经 shell）、`ChildPermission` 白名单在 jsrt 调用点先查、结果与 shell 贡献者同形 JSON、输出上限 256KiB（两流各半）、`timeoutMs` 超时终止、非零退出码结构化返回、无沙箱故 `enforced:false`；虚拟 cwd（`/workspace[/sub]`）在适配层翻译到 Root 下真实目录，自定义 Mount 时 `/workspace` 作别名。未 `--allow-run` 时出口不接，`child_process` 按不可用报错 |
| `ada:fs` / `ada:shell` / `ada:store` / `ada:secrets` | ❌ | 决策 3；`check` 给 `node:*` 迁移表 |
| `ada:env` | ✅ 显式 opt-in | `--allow-host env`（`Options.HostModules=["env"]`）才注入 shim 并过 dispatch 门禁；默认 import 失败并提示开关；未知命名空间装配期报错；serve 经 `ServeOptions.HostModules` + Spawn 转发 `--allow-host` |
| `node:http`/`https`/`dns`/`net`/`tls` | ✅ P2(2026-12-09) | `nodehost`(ADR 0028)提供 HTTPDo/DNSLookup/NetDial/TLSDial;`net.createServer`/https 服务端仍不可用 |
| `fetch` | ✅ P2(2026-12-09) | 出口判定是 `Host.HTTPDo`/`NetDial`/`TLSDial`(nodehost)或 `NetPermission` |
| `mmnode:ipc` | ✅（`serve`/嵌入） | §4.11 |
| `ada:plan`/`session`/`llm`/`tools`/`subagent`/`jobs`/`rpc`/`prompt`/`ask` | ❌ | 不注册；`check` 报「这是 agent 能力」 |
| `node:tty` / `worker_threads` / `vm` / `inspector` / `cluster` | ❌ | 与 `nodemods` 一致，不伪造 |

### 4.8 权限与默认值

| 项 | mmnode 默认 | 理由 |
|---|---|---|
| `Permissions.FS` | 启用；`Root=--root`（默认进程 cwd）；`Mount=/workspace`；`Cwd=/workspace`；**可写**；`Allow=[/workspace/**]`；`Watch=false` | 跑自己的代码；虚拟挂载保留，脚本路径与插件一致 |
| `Permissions.Env` | `Allow=["*"]`，`Set=true` | 程序需要 `PATH`/`HOME`；`Set` 只改进程内视图 |
| `Permissions.Net` | 零值（不启用逐主机门禁，直连，ADR 0011/0012） | 网络不是本地文件风险；`--deny-net`/`--allow-net` 收紧 |
| `Permissions.Child` | 关闭 | 执行外部程序是显式能力，`--allow-run git,pwsh` 才开且才接 `pluginhost.Exec` 出口（第四批起真正能跑） |
| `DisableDynamicCode` | `true` | 规范禁止 `eval` |
| `Limits.MemoryBytes` | 256 MiB | 与 `node-runtime-design.md` 示例一致 |
| `Limits.StartupTimeout` | 30s | 顶层 await 墙钟上限 |
| `Limits.CPUBudget` | 30s | 单次调用忙碌预算，`--cpu-budget 0` 不限（§4.3.2） |
| `ExitPolicy` / `Mode` | `ExitRequest` / `LoopResident` | §4.3 |

CLI → Options 映射（只列差异项）：

| flag | 落点 |
|---|---|
| `--root <dir>` | `FS.Root`（默认 `.`），同时是 `AbsWorkingDir` |
| `--mount <path>` / `--cwd <path>` | `FS.Mount`（默认 `/workspace`）/ `FS.Cwd` |
| `--read-only` | `FS.Access = FSReadOnly` |
| `--deny <glob>` / `--allow <glob>` | `FS.Deny` / `FS.Allow` |
| `--allow-watch` | `FS.Watch = true` |
| `--deny-net` / `--allow-net <host[:port],...>` / `--allow-private-ips` | `Net.*` |
| `--allow-run <prog,...>` | `Child.Enabled=true` + `Allow`，并接 `Host.Exec` 出口 |
| `--allow-host <ns,...>` | `Options.HostModules`（显式开放的 `ada:*` 命名空间，当前只有 `env`；默认一个都不给） |
| `--env <NAME,...>` | `Env.Allow`（替换默认 `["*"]`） |
| `--max-memory` / `--startup-timeout` / `--timeout` / `--cpu-budget` | `Limits.*` / 调用 ctx deadline（§4.3.2 的四类限额） |

> 权限判定只在 Go 侧（`fsPolicy`/`netPolicy`/`Child.check`），mmnode 只是执行者；
> `--read-only` 之后 JS 拿到 `EROFS`，不是「看起来只读」。

### 4.9 对 `ada_jsrt` 的改动清单

| # | 改动 | 状态 | 兼容性 | 测试 |
|---|---|---|---|---|
| A1 | `nodemods/src/process.js` 读 `__adaProcess` / `__adaExitState`，缺省保持现有常量 | ✅ 已做 | 向后兼容（默认路径不变） | `TestProcessEnvPermission`/`TestProcessExit*` 原样通过；`TestProcessEnvInjected` 守注入 |
| A2 | `jsrt.Host.Print(stream, text)` + `__adaLog` 的流识别 | ✅ 已做（**P0 就做了**，不是 P2） | 纯追加；nil 时回落 `Logf`，现有宿主行为不变 | `TestRunStreamSplit`、`TestResidentCallbackPaths` |
| A5 | 新增 `ipc/` 包 | ✅ 已做(P1) | 纯新增,ada_go 不引用 | `ipc_test.go` 的 10 条 + mmnode 的 IPC 矩阵 |
| A6 | **修 `jsrt` 缺陷：Resident 下三类 JS 回调走 `loop.Run`** | ✅ 已做（P0 暴露） | 修 bug：新增 `runOnResident`，Scoped 路径不变 | `TestResidentCallbackPaths`（回退修复即红） |
| A3 | `jsrt.Options.Importer` 透传 + `jsrt.NewArtifactImporter(art)`(从产物解析动态导入) | ✅ 已做(P2) | 纯追加；nil 时 `import()` 仍 reject(ada 桥接未接) | `mmnode.TestDynamicImport*` 三条 |
| A7 | `jsrt.Options.ModuleSources`（模块名 → JS 源码，Link 时现场编译） | ✅ 已做(P1) | 纯追加;`Modules` 优先,宿主不必构造 `moejs.Module` | `TestModuleSourcesProvide`、`TestModuleSourceNotLeaking` |
| A8 | `__adaHost` 补 ctx 等价面(provide/emit/on/effect)+ 异步 `__adaHost.invoke`(`jsrt.Options.Invoke`) | ✅ 已做(P1) | 纯追加;未接线时这两组属性不存在 | `TestHostInvokeAsync`、`TestHostInvokeErrorRejects` |
| A4 | （上游）`eventloop.Options.OnIdle` 或 `Loop.Pending()` | ⬜ 上游 | 不在本仓库；不阻塞 | —— |

> A1 与 A6 是唯一碰现有行为的地方：A1 的缺省值不变，A6 只影响 Resident 路径
> （`ada_go` 全量测试零失败，因为它走 Scoped）。A7/A8 是 P1 为 `mmnode:ipc` 加的纯追加扩展点：
> 没有它们，宿主要么直接构造 `moejs.Module`（把引擎类型拖进宿主），要么没法把 JS 回调交回宿主。
>> **A2 为什么提前到 P0**：原生实现是 `Logf("%v", parts)`，宿主只拿到一个切片，
> 既分不了 out/err 也做不了逐参数格式化 —— P0 的冒烟立刻撞上（`[out [参数: a,b]]`）。
> 与其在 mmnode 里猜第一段是流标记，不如在执行层把流信息如实传出来。

### 4.9.1 A6 的细节（为什么它必须修）

`runCall` 的实现是 `loop.Run(...)`。Resident 模式下循环由 `loop.Start()` 启动，
再 `Run` 一次必然返回 `eventloop.ErrRunning`。而这三条路径都走 `runCall`：

| 路径 | 触发者 | 后果 |
|---|---|---|
| `ctx.on` 回调 | 宿主 `emit` | 监听器永远收不到事件，只拿到一个错误 |
| `ctx.effect` 清理 | 宿主关闭前 | 清理永远失败，资源泄漏且错误被当成「关闭失败」 |
| 服务方法 | `Service.Call` | 「Go 调 JS 方法」这类用法在 Resident 下不可用 |

Scoped 的插件从不触发这条路径，所以 `ada_go` 一直没暴露它；mmnode 是第一个 Resident 宿主。
修法是新增 `runOnResident`（投递到已在跑的循环）并在两个 `invoke*` 入口按模式分流，
`runCall` 本身不动（Scoped 语义不变）。注意**不把运行时标成 broken**：
回调是副产物，它卡住不该毁掉整个运行时。

### 4.10 网络 provider 的归属

`node:http`/`dns`/`net`/`tls` 与 `fetch` 都需要 `Host.HTTPDo/DNSLookup/NetDial/TLSDial`，
实现现在在 `ada_go/platform/bridge/node_net.go`（约 450 行，ADR 0011/0012 明确「无策略」）。

| 方案 | 做法 | 评价 |
|---|---|---|
| **B1（选）下沉** ✅ **已落地(2026-12-09)** | 在 `ada_jsrt/nodehost` 实现,`bridge` 改为调用并删掉重复 | 一份实现两处用；符合「机制下沉、产品在上」；ADR 0011 结论不变(ADR 0028) |
| B2 复制 | mmnode 抄一份 | 两套 `node:http` 行为会漂移（超时、4 MiB 上限、TLS 参数） |
| B3 不做 | v1 不支持网络 | 不能 `fetch` 的「mini node」价值折半 |

迁移：① `ada_jsrt/nodehost`(HTTPDo/DNSLookup/NetDial/TLSDial + `Bind`)；② `bridge` 改调用、删实现
(427 行 → 只剩装配)；③ `mmnode` 的 `Host` 用 `nodehost.Bind` 接同一份实现。ADR 0028 记录全过程。
`NetListen`/`TLSListen` 仍留空:服务端监听 v1 从未实现,这次搬代码不扩大能力面。

### 4.11 IPC（父子进程通道）

#### 为什么需要

进程内插件的硬约束（`ts-background.md` §5 已记录）：一个运行时只有一个 worker，
后台任务与工具调用**互相排队**；分钟级工作只能靠 Go 插件或 `sched`。把「长跑、重状态、
会崩」的 TS 放到独立 `mmnode` 进程，用 IPC 通信，能同时解决三件事：

1. **隔离崩溃**：脚本 OOM/死循环/`process.exit` 不带崩 agent；
2. **并行**：不再与工具调用抢同一个 JS worker；
3. **可复用**：同一份 TS 既能 `mmnode run` 本地调试，也能被 ada 起成 sidecar。

#### 拓扑

```text
agent 进程 (ada_go / 宿主)                     mmnode 进程
  ┌──────────────────────┐   stdio(NDJSON)   ┌───────────────────────┐
  │ ipc.Conn（Go）        │◀────────────────▶│ mmnode:ipc（JS）       │
  │  Call / Notify /关闭   │                  │  handle / request      │
  │  Router: 方法 → seam   │                  │  notify / log          │
  └──────────────────────┘                   │  TS 脚本状态           │
        │ 白名单 + 配额                        └───────────────────────┘
        ▼
  fs / llm / tools / session …
```

同一份 JS API，两种传输：

| 传输 | 场景 | 实现 |
|---|---|---|
| **stdio**（默认） | 跨进程 sidecar：父进程 spawn `mmnode serve` | `ipc/conn.go` + mmnode 的读循环 |
| **inproc** | 单二进制嵌入：`ada` 直接 `mmnode.Serve(...)`，不开进程 | 同一 `Transport` 接口的进程内实现 |

#### 线格式（与 `provider/jsonrpc2` 同形）

- JSON-RPC 2.0，**一行一条**（`\n` 结尾，容忍 `\r\n`），UTF-8；
- 单行上限 8 MiB（与 `jsonrpc2.defaultMaxLine` 一致），超限回 `-32006` 并继续读；
- stdio 约定：**stdin/stdout 只走帧，stderr 走日志**（`serve` 模式强制 `console` → stderr）；
- `params` 必须是对象，`result` 必须是对象或 `null`（便于加字段）；
- 大对象（>256 KiB，AGENTS §5.6）不塞进单个 JSON 帧：流式调用走增量块/
  二进制分帧（§4.11.2），或传路径/句柄由父侧再读；`params` 与最终
  `result` 仍受单行 8 MiB 上限。

错误码：JSON-RPC 标准码 + 私有段 `-32000..-32099`：

| 码 | 含义 |
|---|---|
| `-32601` | 未知 handler |
| `-32001` | 未授权方法（不在握手下发的白名单里） |
| `-32002` | 超时（请求方预算耗尽） |
| `-32003` | 已取消（收到 `mmnode/cancel`） |
| `-32004` | 协议版本不匹配 |
| `-32005` | CPU 忙碌预算超限（worker 已作废，父侧应重启；与 `-32002` 墙钟超时区分） |
| `-32006` | 帧/并发超限 |

#### 握手与生命周期

```text
父 → 子  mmnode/initialize {protocol:1, script, hostMethods:[...], capabilities:["stream/1","binary/1"]}
子 → 父  result {protocol:1, version:"...", pid, capabilities:["stream/1","binary/1"]}
子 → 父  mmnode/ready   （notice，setup() 完成后）
父 ⇄ 子  业务方法 / host/* / mmnode/log
父 → 子  mmnode/shutdown → 子 result → 子退出 0
```

- 子进程退出码非 0：父侧 `Close` 返回 `*ExitError{Code}` + stderr 尾部（最近 4 KiB）；
- stdin EOF：子侧视为 shutdown，收尾后退出；
- **不自动重启**：重启策略属于父侧（`ada` 的 provider），mmnode 只保证「干净退出 + 可观测」。

#### 方法命名空间

| 方向 | 方法 | 说明 |
|---|---|---|
| 父→子 | `mmnode/initialize` / `mmnode/shutdown` / `mmnode/cancel` | 协议方法（`mmnode/` 前缀保留） |
| 父→子 | `<handler 名>`（如 `index/build`） | 脚本 `handle()` 注册的名字；名字里不允许 `mmnode/` 前缀 |
| 子→父 | `host/<method>`（如 `host/session/append`） | 父侧 Router 收到去掉 `host/` 的方法名 |
| 子→父 | `mmnode/log` | 结构化日志通知（level/fields/text） |

#### JS 侧 API（`mmnode:ipc`）

```ts
import { handle, request, notify, log, ready } from "mmnode:ipc";

export async function setup() {
  handle("index/build", async (params: { root: string }) => {
    // 可以 await、可以用 node:fs、可以回调父侧
    const files = await scan(params.root);
    await request("session/append", { kind: "plugin:index/updated", data: { files: files.length } });
    log("info", "索引完成", { files: files.length });
    return { files: files.length };
  });
  notify("index/loaded", { handlers: ["index/build"] });
  ready(); // 可选：不调则在 setup 返回后自动发
}

export function dispose() { /* shutdown 前调用，逆序清理 */ }
```

- `handle(name, fn)`：`fn` 可 async，签名收 `(params, { signal, emit, emitBytes })`；返回值 JSON 序列化；
  抛错 → JSON-RPC error（`err.code` 是数字时透传，否则 `-32603`，`err.message` 进 `message`）；
- `await ctx.emit(data)` / `await ctx.emitBytes(uint8array)`：流式增量块（§4.11.2）；
  受信用窗口背压，父侧消费慢时 `await` 停住；旧父侧普通 `Call` 时增量被丢弃、
  `emit` 立刻成功，所以**最终返回值必须自包含完整结论**；
- `request(method, params, {timeoutMs, signal})`：调父侧能力；未在握手声明 → 父侧 `-32001`；
- `notify(method, params)`：单向，不等待；
- `log(level, text, fields)`：等价 `mmnode/log` 通知；
- `ready()`：发 `mmnode/ready`；`serve` 模式下父侧收到才开始调用 handler；
- **取消是协作式的**：父侧 `mmnode/cancel{id}` → abort 该请求的 `AbortSignal`（由 mmnode 的
  ipc 模块用 webapi 的 `AbortController` 创建）→ 在途 `host/request` 立刻以 `-32003` 失败、
  `signal.aborted` 变 true。**不**对 JS 发 `jsrt` 中断：中断是「整运行时」级的，Resident 下
  会把 worker 标成 `broken`（`runtime.go` 2901–2914），等于把 worker 杀掉；那属于
  `mmnode/shutdown{force:true}` 或父侧 kill，不是普通取消。
- 冷边界：取消本身仍是协作式的，但纯 CPU 死循环由子侧 CPU 看门狗截断（§4.3.2）：handler 回 `-32005` 后子侧排空响应并以 125 退出，父侧据此重启，不再需要父侧 kill 才能脱困。

#### Go 侧 API

```go
// ada_jsrt/ipc：与 provider/jsonrpc2 同形的最小双向 JSON-RPC 2.0
type Conn struct{ /* ... */ }
func New(ctx context.Context, rw io.ReadWriteCloser, opts ...Option) *Conn
func (c *Conn) Handle(method string, h Handler) (dispose func())
func (c *Conn) HandleStream(method string, h StreamHandler) (dispose func()) // §4.11.2
func (c *Conn) Call(ctx context.Context, method string, params, result any) error
func (c *Conn) CallStream(ctx, method, params, onChunk, result, opts...) error // §4.11.2
func (c *Conn) Notify(ctx context.Context, method string, params any) error
func (c *Conn) Close() error

// ada_jsrt/mmnode：把「起进程 + 握手 + Router」包起来
type ServeOptions struct {
    Root        string          // 与 run 相同的一套权限/限制
    Permissions jsrt.Permissions
    Router      func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error)
    OnLog       func(level, text string, fields map[string]any)
    Stderr      io.Writer
    Timeout     time.Duration   // 单请求默认 30s
    MaxInflight int             // 默认 8
}
type Worker struct{ /* ... */ }
func Spawn(ctx context.Context, script string, opts ServeOptions) (*Worker, error)
func (w *Worker) Call(ctx context.Context, handler string, params, out any) error
func (w *Worker) CallStream(ctx, handler, params, onChunk, out, opts...) error // 旧子侧自动退回 Call
func (w *Worker) SupportsStream() bool // 握手是否协商到 stream/1
func (w *Worker) Notify(handler string, params any) error
func (w *Worker) Close(ctx context.Context) error   // shutdown → 等 CloseTimeout → kill

// 进程内直连：不开子进程，JS 的 ipc 调用直接落到 Router；同一个 Worker 接口，同一组断言。
func Serve(ctx context.Context, script string, opts ServeOptions) (*Worker, error)
```

`ipc.Conn` 的 `Transport` 接口只有四个方法（`Call/Notify/Handle/Close`），stdio 实现与
inproc 实现都满足它；`mmnode:ipc` 的 native 只是把 JS 调用转给当前 Transport。

- 读循环只有一个 goroutine，写由 mutex 保护（沿用原 `provider/jsonrpc2` 的实现，合并后只有这一份）；
- 连接断开 → 所有在途 `Call` 立刻返回错误，server 侧 handler 的 ctx 一并取消；
- 父侧每次 `Call` 都过方法白名单（不信任子侧声明的 `capabilities`）；
- **inproc 的再入**：`Worker.Call` 阻塞在 JS 上时，JS 里的 `host/request` 会回到父侧
  Router；Router 里**不能**再同步 `Worker.Call` 同一个 worker（`jsrt` 会返回 `ErrReentrant`，
  这是防死锁的既有语义）。需要嵌套时用「父侧先返回、结果用 `notify` 回传」或换一个 worker。

#### 取消、背压与限额

| 项 | 约定 |
|---|---|
| 单请求超时 | 默认 30s（`--ipc-timeout` 或 `ServeOptions.Timeout`）；超时先发 `mmnode/cancel`，仍不收尾则回 `-32002` |
| CPU 忙碌预算 | 默认 30s（`--cpu-budget` 或 `ServeOptions.Limits.CPUBudget`，负值/`0` 不限）；超限中断 JS、回 `-32005` 后子侧以 125 退出，父侧据此重启（不自动重启） |
| 并发 | 子侧同时在跑的 handler ≤ 8（可配）；超出的父侧请求排队，队列上限 32，溢出回 `-32006` |
| 帧 | 单行 ≤ 8 MiB；超过 `-32006`，连接继续可用 |
| 流式背压 | 信用窗口默认 16 块（`WithStreamWindow` 可调，上限 1024）；消费完一块才 ack 回一信用，慢消费者不无限缓冲（§4.11.2） |
| 二进制 | 原始字节分帧、单块 ≤ 64 KiB 自动切分，总量不限且不撞单行上限；未协商 `binary/1` 时发送方明示报错、一字节不发 |
| 关闭 | `shutdown` → 停止接收新请求 → 等 in-flight（上限 `CloseTimeout`，默认 5s）→ 退出 0；`shutdown{force:true}` 直接中断 JS；超时由父侧 kill |
| 隔离 | `serve` 默认只走 stdio（**不开 TCP/命名管道**）；文件/网络/child 仍由 mmnode 的 `Permissions` 决定 |
| 信任 | 子默认**不能**调父（白名单空）；父侧每次调用再校验一遍 |

#### 4.11.1 实现记录（P1 的 IPC 半程，2026-12-09）

**已落地**：`ada_jsrt/ipc`（编解码 + 连接）、`mmnode:ipc`（JS 侧 API）、
`mmnode serve`（stdio 与 inproc 同一实现）、`Worker` / `Spawn` / `Serve` / `RunServer`、
`cmd/mmnode serve`（含 `--ipc-timeout` / `--ipc-max-inflight` / `--host-method`）。

实现时和上面草案有出入的地方，逐条写清（都是「不改就做不到」的取舍）：

| # | 草案 | 实际 | 为什么 |
|---|---|---|---|
| 1 | 取消 = abort 该请求的 `AbortSignal` | 取消走**宿主事件** `mmnode:ipc/cancel`，由脚本侧的模块监听后 `abort()` | jsrt 的调用由 `callMu` 串行，在途 handler 正占着那个位；再调一次服务方法会一直等到 handler 结束（等于永远不生效）。事件走 `runOnResident`（为「其它 goroutine 触发 JS」设计的路径），才能在 handler 挂起时送达 |
| 2 | 超时先发 cancel，仍不收尾则回 `-32002` | 超时**不**把请求 ctx 传进 JS：只回 `-32002` 并派发取消事件 | Resident 下取消调用会 `interrupt` 并把 runtime 标 `broken`（`runtime.go` 的既有语义），那等于杀掉 worker。设计 §4.11 明令「不对 JS 发中断」，实际做下来必须贯彻到这一步 |
| 3 | `shutdown → 子 result → 子退出 0` | shutdown 帧只是**尽力而为**的通知；真正的退出信号是父侧关 stdin（EOF） | 响应帧由 ipc 在 handler 返回后写出，子侧无法在「已经收尾」与「响应还在路上」之间确定顺序；而 EOF 是确定事件（设计 §4.11 本就有这一条） |
| 4 | handler 注册名字由命令行/initialize 下发 | 由 `mmnode:ipc.handle(name, fn)` 经 `__adaHost.provide` 注册成服务，宿主按帧调用 | 这样脚本自己声明 handler，握手只要 `ready` 之后回一份名单；父侧再按 `ServeOptions.Handlers` 收紧 |
| 5 | 子侧 `capabilities` 由子声明 | **父侧下发** `hostMethods` 白名单，子侧不信任自己声明 | 与 D14 同思路：能力要父侧授权；父侧 `Router` 只注册这些方法的 handler |
| 6 | 错误码 `err.code` 透传 | 脚本抛出的错误一律收敛成 `-32603`（文本保留、截断 400 rune） | `jsrt.Service.Call` 只回文本，不保留 JS 错误对象上的 `code`；要对齐需要执行层扩展，留给 P2 的 `Importer` 那批一起做 |
| 7 | `ipc` 预算 450 | 实际 517 | 诊断帧（`-32006/-32700/-32004`）与「超限继续读」是原 `jsonrpc2` 没有的语义：它们不能在出错时断连，否则通道一坏就静默 |

**握手顺序**（实际）：父侧 `Spawn` → 子侧先建连接与协议 handler（`initialize`/`cancel`/`shutdown`）
→ 编译装载 → 装配运行时 → 调 `setup()`（若导出）→ 发 `mmnode/ready{handlers}` →
父侧握手返回。所以 `initialize` 的响应可能早于 `ready`，父侧以 `ready` 为「可以调 handler」的信号。

**未做（明确留给 P2/P3）**：`--watch`、缓存、`import()`、stdin、信号监听
（`process.on('SIGINT')` 仍未接线）、`ada_chat` 的进程管理器接入。


#### 4.11.2 流式 IPC（stream/1 + binary/1，已落地）

长任务进度、token 流、大载荷走流式扩展，仍在同一条 JSON-RPC 连接上，
不另起协议。线格式（`$/` 前缀为 `ipc` 包保留，业务 handler 不许用）：

```text
请求      {id, method, params, stream:{window:16, binary:true}}   // 显式 opt-in
JSON 块   {method:"$/stream", params:{id, seq, data:<任意 JSON>}}
二进制块  {method:"$/stream", params:{id, seq, binary:N}}\n<N 字节原始数据>\n
确认      {method:"$/stream/ack", params:{id, seq, credit:1}}
取消      {method:"$/stream/cancel", params:{id}}
最终      {id, result|error}   // 与普通响应同形，排在所有块之后
```

**背压（信用窗口）**：请求带初始窗口（块数，默认 16，上限 1024），发送方
每发一块扣一信用，接收方**消费完**一块才 ack 回一信用。慢消费者不 ack，
发送方就停在窗口处：Go 侧阻塞在 `StreamSender.Send`，脚本侧 `await ctx.emit`
不结算；接收队列容量 = 窗口+1。两端都不无限缓冲，在途字节 ≤ 窗口 × 块上限。
对端无视窗口狂发块（队列溢出）视为协议破坏，断开连接。

**大载荷/二进制**：二进制块是「帧头一行 JSON 声明字节数 + 原始字节 + 换行」，
不走 base64（无 33% 膨胀），单块 ≤ 64 KiB 由 `SendBytes`/`ctx.emitBytes`
自动切分，总量再大也不撞 8 MiB 单行上限（单行上限更小时块随之缩小）。
JSON 块单块同样 ≤ 64 KiB，超限回 `-32006` 明示切分。接收方对二进制声明
设 1 MiB 硬上限，超限断开（无法安全重同步）。`params` 与最终 `result`
仍是单帧、仍受 8 MiB 上限——大载荷放增量块，不要塞参数或返回值。
脚本侧 `emitBytes` 内部切 48 KiB 一块经进程内 invoke（这一跳是 JSON，
只能 base64 且单块 ≤ 256 KiB，AGENTS §5.6）；Go→父侧线格式是原始字节。

**取消传播**：调用方 ctx 取消/超时、或 `onChunk` 返回错误，都会发
`$/stream/cancel`，对端 handler 的 ctx 随之取消、阻塞中的 `Send`/`emit`
立刻以 `-32003` 醒来；mmnode 侧同时发 `mmnode/cancel` abort 脚本
`signal`（顺带修复了 `mmnode/cancel` 以带引号 id 查在途表、永远查不到的
旧 bug，id 坐标已归一）。普通 `Call` 的 ctx 取消同样发这条通知，
旧对端不认识就丢弃。取消是协作式的：handler 应检查 `signal`/`Send` 错误
尽快收尾；纯 CPU 死循环仍靠 CPU 看门狗（`-32005`）。

**向后兼容（能力协商，不升协议版本）**：`protocol` 仍是 1，握手互报
`capabilities:["stream/1","binary/1"]`。兼容矩阵：

| 组合 | 行为 |
|---|---|
| 新父侧 `CallStream` → 旧子侧（握手没报能力） | 父侧根本不发流式帧，自动退回普通 `Call`，只拿最终结果 |
| 新父侧 `CallStream` → 旧 handler（普通 `Handle`） | 请求带 `stream` 字段被忽略，只回最终结果，无块、不报错 |
| 旧父侧普通 `Call` → 新流式 handler | 增量块被丢弃（`sender.Enabled()==false`，`emit` 立刻成功），只回最终结果，线上无 `$/stream` 帧 |
| 未协商 `binary` 时 `SendBytes` | 明示报错（`-32001`）且一字节不发：原始字节发给旧对端会打乱它的行解析 |

由此定下契约：**handler 的最终结果必须自包含完整结论**，增量块是给新对端
的进度/加速，不是唯一数据源。`ServeOptions.Timeout` 是含流式全程的总预算。

**接线示例**：`examples/mmnode/worker.ts` 的 `count` handler
（`await ctx.emit({progress})`）+ 父侧 `Worker.CallStream`；
Go 侧通用形态是 `ipc.Conn.HandleStream`/`CallStream`
（`StreamSender.Send`/`SendBytes`）。进程内 TS 插件的 `ctx` 没有 emit
流式面——流式是 sidecar（mmnode serve）形态的能力，见 plugin-authoring §4.0.6。

**测试**：`ipc/stream_test.go`（顺序/背压上界/取消/消费者报错/9 MiB 二进制
在 128 KiB 单行上限下传完/未协商 binary 拒绝/旧 handler/旧客户端原始帧/
旧服务端手写对端/块超限/中途报错）、`mmnode/serve_stream_test.go`
（脚本 emit 顺序、二进制逐字节、脚本侧背压、取消 abort 且 worker 不作废、
旧父侧原始帧）、`mmnode/stream_internal_test.go`（旧子侧降级不发流式帧、
握手能力解析）。

#### 与 `ada` 的接入（决策 5/6/7）

> 这一节仍然**未开始**：它是 P1 的另一半（`Shell.Open`），归 `ada_go` 的 seam/provider/policy。

**不新增 `seam/worker`**：父侧走的是一条受管的交互式子进程通道，它是 `seam/shell` 的第三个形态
（[ADR 0024](../../ada_go/docs/adr/0024-shell-interactive-stdio.md)）：

```go
// ada_go/plugins/seam/shell:与 Run/Stream 并列
Open(ctx context.Context, cmd Command) (Session, error)
```

| 关注点 | 归属 | 说明 |
|---|---|---|
| spawn / 管道 / 终止进程树 | `provider/shell-local` | `Session` 用 `StdinPipe`/`StdoutPipe`/`StderrPipe`；超时/取消杀整棵树 |
| 门禁（沙箱 / caps / shell 门 / 白名单 / 审批） | `policy/shell-guard` | `Open` **复用同一个 `check`**，不复制判定 |
| 审计与脱敏 | `policy/shell-observe` / `shell-redact` | observe 记录 start/exited；redact **只透传**（字节级正则会改坏分帧，见 ADR 0024 §2） |
| 协议（本设计的 §4.11 线格式） | `mmnode` + `ada_jsrt/ipc` | 帧由 `ipc.Conn` 编解码，`Session` 只保证字节流 |
| **重启 / 退避 / 熔断 / 健康检查** | **`ada_chat` 的进程管理器**（`Supervisor`/`Keeper`） | 决策 6：mmnode 不重启自己，父进程也不在 seam/policy 里重启 |

为什么重启不放在 provider：`ada_chat/internal/bot/keeper.go` 已经有 `restartBase`/`restartMax`/
`restartLimit`/`restartWindow` 的退避与窗口预算，并且会把失败广播给全体成员。再在 `provider` 里
写第二套重启，就会出现「两个地方抢着拉起同一个进程」。mmnode 只负责：

- 退出码与 stderr 尾部（最近 4 KiB）如实带给父侧；
- `shutdown` 收到后**不再拉起**（这是「主动停止」，与崩溃退出可区分）；
- 崩溃退出时**不自行重启**，让父侧按 `RestartPolicy` 决定。

**协议只有一份**（决策 7）：`ada_go/plugins/provider/jsonrpc2` 按
[ADR 0025](../../ada_go/docs/adr/0025-ipc-jsonrpc-consolidation.md) 删除，改为
`ada_jsrt/ipc`；`host/rpc/serve.go`、`control-rpc` 与它的测试改 import。RPC 的线格式与
mmnode IPC **仍然是两套语义**（RPC 是 agent 会话协议，mmnode IPC 是脚本 RPC），
但**编解码只有一份**，行上限/容错/错误码不会漂移。

对外仍然只有 RPC：如果 worker 暴露的方法列表要给桌面看，走 `control-rpc` 的扩展命名空间，
**不新增第二个宿主协议**。

### 4.12 `mmnode build`（产物当插件 artifact，顺带生成清单）

| 项 | 约定 |
|---|---|
| 命令 | `mmnode build script.ts -o app.artifact.json [--manifest-out plugin.json] [--for-plugin]` |
| 产物 | `compile.Artifact` JSON（同 `Artifact.JSON()`），`ParseArtifact` 可校验 |
| 入口 | `__mmnode_entry.ts`（合成入口）；`--for-plugin` 时只 `import globals` + `export *`，导出面与源码一致 |
| 文件 | 用户文件 + `__mmnode_globals.ts` + 合成入口 + 依赖 bundle 与 `Deps` 锁定清单（§4.6.2） |
| 插件侧可用 | `ctx` 通用面、`console`（→ `__adaLog` → 插件日志）、`node:*`（受插件自身权限） |
| 插件侧不可用 | `mmnode:ipc`（模块不注册）、`ada:*`、`process.argv` 注入（空数组） |
| `plugin.json` | **顺带生成草稿**（决策 4）：`{id, name, version, kind:"ts", artifact:"app.artifact.json"}`；已有清单时只补/更新 `artifact`，不覆盖作者字段 |
| 校验 | `mmnode check`：发现 `mmnode:ipc`/`ada:*`、未声明依赖、`.node` 直接失败（`build` 恒为插件形态，`Options.ForPlugin`） |

**清单草稿的边界**（避免 mmnode 长成第二个 `ada_go`）：

| 字段 | mmnode 是否生成 | 理由 |
|---|---|---|
| `id` | 生成（默认 `artifacts` 目录名，可 `--id`） | 只做 kebab-case 校验，规范在 `platform/plugin` |
| `name` / `version` | 生成占位（`<id>` / `0.0.1`），可 `--version` | semver 校验仍由 `ada` 侧做 |
| `kind` | 固定 `"ts"` | mmnode 只产出 TS 插件后端 |
| `entry` / `artifact` | 写 `artifact`（`--for-plugin` 时） | 二选一；源码入口的清单作者自己写 |
| `inject` / `caps` / `ui` | **不生成** | 依赖与能力声明只能由作者决定；mmnode 猜错会变成 `pending` 或越权 |
| `digest` | **不生成** | 由 `platform/install` 的 `PayloadDigest` 算，签名也要在那边做 |

写盘是**原子替换**（`write temp → rename`），且 `--manifest-out -` 打印到 stdout 便于 `jq` 管道。
`--for-plugin` 与清单生成必须成对出现：只给清单不给 Artifact，`loader` 会在装配期报「artifact 文件不存在」。

---

## 5. 关键决策与被否方案

| # | 决策 | 替代方案 | 为什么否 |
|---|---|---|---|
| D1 | mmnode 放 `ada_jsrt`，作为第二个宿主 | 新模块 / 放 `ada_go` | 多 `replace`、多发布面；或把 kernel 拖进纯脚本运行器 |
| D2 | 默认 Resident + `ExitRequest` | Scoped | `process.exit` 双前置；定时器不跨调用，程序语义不成立 |
| D3 | 依赖图用 esbuild metafile，产物仍逐文件 Transform | ① 正则扫 import ② 整包 bundle ③ 扫描整个目录 | ① 误判；② 丢掉一文件一模块的 Link/堆栈/digest；③ 无关文件的语法错误拖垮脚本 |
| D4 | 保留虚拟挂载 `/workspace`，root 是真实目录 | 直接暴露真实绝对路径 | 与插件脚本习惯一致；`os.Root` 边界不丢；需要真实路径的场景不属于 v1 |
| D5 | `process` 用宿主注入的纯数据全局扩展 | 新增 `jsrt.Options.Argv/Cwd` | 程序语义不该写进执行层；`Globals` 已是扩展点 |
| D6 | `console` 由生成的 JS 文件定义 | `Globals` 注入函数 | `FromGo` 不认函数值，会变空对象 |
| D7 | v1 不做「空闲退出」 | JS 侧计数定时器伪造 | 只覆盖定时器，漏 socket/server/watch/pending promise；误判比不支持更糟 |
| D8 | 默认宽松（FS 可写、网络直连） | 沿用插件默认全拒绝 | 信任模型是 `go run`；默认值进 CLI，不进 `jsrt` |
| D9 | **`ada:*` 默认一个都不给**，文件走 `node:fs`；纯机制模块 `env` 第四批起可 `--allow-host env` 显式 opt-in | 提供 `ada:fs/shell/store/secrets` 子集 | 决策 3；两套路径语义（虚拟 + `os.Root`）会让脚本和审计都难对齐；`check` 给迁移表 |
| D10 | `check` 做静态体检 | 只靠运行时 `EvalError`/链接失败 | 规范条款应在跑之前报 |
| D11 | `build --for-plugin` 产物直接可当插件 artifact | 只支持 run | 决策 4；同一份 TS 能先本地跑、再进插件，闭环才成立 |
| D12 | IPC 用 **JSON-RPC 2.0 NDJSON over stdio** | ① 自定义二进制帧 ② 复用 RPC ③ TCP/命名管道 | ① 跨边界只传 JSON，帧要可读可调试；② RPC 是 agent 会话协议，塞脚本 RPC 会把控制面搞混；③ 跨平台 + 安全面更大，v1 不需要 |
| D13 | 一份 JS API，两种传输（stdio / inproc） | 只做 stdio | 嵌入场景（单二进制、桌面）不该被迫起进程；传输差异藏在 Go 侧 |
| D14 | IPC 默认「子不能调父」 | 默认全开 | 与 `caps` 同思路：能力要声明；白名单在握手里下发、父侧每次复核 |
| D15 | `serve` 模式 `console` → stderr | 让 stdout 同时承载帧和日志 | 会污染协议，解析必然出事故 |
| D16 | 父侧接入走 **`Shell.Open`（交互式 stdio）** | 新 `seam/worker` / `Stream` 反写 / provider 自己 `os/exec` | 决策 5，ADR 0024：`worker` 的本质就是受管子进程 + 双向字节流，与 shell 是同一件事；反写与 `Stream` 的 pull 语义冲突；自己 exec 会绕过门禁（AGENTS §4 #6） |
| D17 | **重启归桌面宿主的进程管理器** | provider 内重启 / mmnode 自我重启 | 决策 6：`ada_chat/internal/bot/keeper.go` 已有退避 + 窗口预算 + 成员广播，第二套重启会抢拉起；mmnode 只区分「崩溃退出」与「主动 shutdown」 |
| D18 | **`jsonrpc2` 合并进 `ada_jsrt/ipc`** | 两份并存 / 别名包 / 新 module | 决策 7，ADR 0025：三套编解码必然漂移，而行上限/容错是安全边界；别名包会让人误以为仍有两份 |
| D19 | `build` **顺带生成清单草稿**，但只写 id/name/version/kind/artifact | 不生成 / 生成完整清单 | 决策 4；`inject`/`caps`/`ui`/`digest` 只能作者或 install 决定，猜错会变成 `pending` 或越权 |
| D20 | 第三方依赖**构建期打包 + 声明门控 + digest 锁定**（§4.6.2） | ① 运行时解析 `node_modules` ② 整包 bundle 用户源码 ③ 不打开 npm 生态 | ① 把文件系统与版本漂移带进执行层,产物不自包含;② 丢掉一文件一模块的 Link/堆栈/digest(D3);③ 插件底座的生态面打不开。构建期打包让产物自包含且可校验,`.node` 仍拒绝(任意原生代码绕过权限与隔离) |

---

## 6. 分阶段实施

| 阶段 | 内容 | 验收 |
|---|---|---|
| **P0 最小闭环** ✅ | `mmnode` 包（New/Run/Options/合成入口/Host 通用面/产物与清单草稿）、`cmd/mmnode run|check|build|version`、`loader.go`、A1（`process.js`）、A2（`Host.Print`）、A6（Resident 回调修复） | ✅ 跑通「console.log + `main(ctx,args)` + `process.exit(3)` + 顶层 await + 相对导入多文件」；`--` 传参；堆栈映射回 `.ts`；`build` 产物 `ParseArtifact` 通过；`go test ./...` 与 `-race` 全绿 |
| **P1 IPC + 契约收口** | ✅ **IPC 半程已落地**(2026-12-09):`ipc/` 包、`mmnode:ipc`、`mmnode serve`(stdio)、inproc 直连、`Worker`/`Spawn`、握手/取消/关闭/限额;  ⬜ **未做**:ADR 0024 `Shell.Open`(seam + `shell-local` + 4 个 policy + 3 处 fake)。ADR 0025 的「删 `provider/jsonrpc2`、改 import」已由 ADR 0026 S4 提前完成(见 ADR 0025 §7.2) | ✅ 父进程 spawn → 握手 → `Call` handler → handler 回调 `host/*` → 超时/cancel/关闭/退出码全通(stdio 与 inproc 同一组断言);stdout 只走帧(console 一律 stderr);`go test ./...` 与 `-race` 全绿。⬜ 待:父侧接入 `seam/shell` 后 `ada rpc` 的端到端用例 + `guard.ps1` |
| **P2 能力面** | ✅ `check` 全量(2026-12-09);✅ 缓存(`--cache`);✅ `import()`(A3);✅ 网络 provider 下沉(`nodehost`,ADR 0028);✅ stdin(异步 `Host.StdinRead` + 最小 Readable,serve 模式不提供);✅ `--watch`(ADR 0029:ticker 采样 + 整进程重跑) —— **P2 完成** | ✅ `mmnode check` 报出 CJS/动态代码问题并带行列,有任一问题按 1 退出(CI 不静默放行);未完成的四项仍按原验收 |
| **P3 收口** | ✅ `--list-tools/--list-services`(2026-12-09);✅ 示例(`examples/mmnode/`);✅ CI job(`.github/workflows/libs.yml` 的三平台 `CGO_ENABLED=0` 交叉编译 + 示例 `check`);✅ **`ada_chat` 进程管理器接 worker**(2026-12-09:`internal/bot/worker.go`) | ✅ 三平台 `CGO_ENABLED=0` 构建(linux/amd64、darwin/arm64、windows/amd64 实测通过);✅ 崩溃退出按退避重启、主动停止不重启、连续失败熔断(`TestWorkerManagerRestartsAfterCrash` / `TestWorkerManagerCallAndStop` / `TestWorkerManagerExhausts`) |

P0 顺手做完的两项（原计划在 P3）：**信号**（`signal.NotifyContext` → ctx 取消 →
`Close`，退出码 130/143）与 **`--keep-alive`**（`main` 结算后转 `Wait`，由
`process.exit` 或信号收尾）。它们与 P0 的退出码模型是同一件事，分开做会留下
「退出码对了但 Ctrl-C 不生效」的中间态。

依赖：P0 → P1 → P2 → P3。P1 原本要求三件事同一个提交（IPC / 合并 / `Shell.Open`），
实际按「IPC 先走」拆成了两个提交：`Shell` 加方法只会让 `ada_go` 的实现编译失败，
`ipc` 只服务 `ada_jsrt`，两者之间没有编译依赖，所以中间态是可编译的（ADR 0026 之后
合并那一半已经不存在）。`Shell.Open` 落地时仍需一次性改完 seam + provider + policy + fake。

P1 的 IPC 不依赖 P2 的网络；P2 的 `nodehost` 下沉可与 `check` 并行。
P3 的桌面管理器接入要有 `ada_chat` 侧用例（现在 `keeper_test.go` 已有退避/停止/窗口用例可扩）。

---

## 7. 测试矩阵

| 层 | 用例 |
|---|---|
| 装载 | 单文件 / 多文件 / 省略扩展名 / `/index.ts` / 图外文件拒绝 / 裸说明符与 `ada:*` 的报错文案 |
| 依赖打包 | ✅ ESM/CJS/scoped/子路径依赖构建后脱离 `node_modules` 可运行(`TestDepsBundledPluginArtifactRuns`)/ 未声明·未装·版本不符·相对直达 `node_modules`·URL 拒绝(`TestDepsDeclarationGate`)/ `.node` 直接·传递·相对拒绝(`TestDepsNativeRejected`)/ 裸内置名不要求声明(`TestBareBuiltinStillWorks`)/ 缓存 key 跟随 bundle(`TestDepsCacheKeyFollowsBundle`)/ 清单 digest 与旧产物兼容(`compile.TestArtifactDeps*`、`TestArtifactNoDepsDigestCompat`) |
| 编译 | 枚举与装饰器(`TsconfigRaw`)/ 语法错误带行列 / sourcemap 映射 / ✅ 缓存命中、损坏回退与 key 随源码变化(`mmnode.TestCache*`) |
| 程序语义 | `argv`（含 `--`）/ `cwd` / `env` 读写 / `process.exit(0/3)` / `main` 返回数字 / 无导出 / `apply` 兼容模式 / `--keep-alive` |
| 产物 | `build` 的 Artifact 能被 `ParseArtifact` 读入；`--for-plugin` 的导出面与源码一致（无程序专用名）；顺带生成的 `plugin.json` 不覆盖作者的 `id`/`version`/`inject`，且不含 `inject`/`caps`/`ui`/`digest` |
| 事件循环 | 顶层 await / 定时器 / 未处理拒绝的退出码 / 取消后的 `broken` 不可复用 |
| 动态导入 | ✅ Artifact 内求值(`TestDynamicImportFromArtifact`)/ 产物外 reject 且文案可读(`TestDynamicImportMissingRejects`)/ 同一模块只求值一次(`TestDynamicImportEvaluatesOnce`) |
| stdin | ✅ node:readline 逐行(TestStdinReadline)/ 没有来源时 process.stdin 为 undefined(TestStdinAbsentWithoutReader)/ data+end 直连(TestStdinDataEvent)/ serve 模式没有 stdin(TestServeHasNoStdin) |
| watch | ✅ 采样等到变更(TestWaitForSourceChangeDetectsEdit)/ ctx 结束返回错误(TestWaitForSourceChangeExitsOnCancel)/ 改文件后真重跑(TestWatchRunRerunsOnChange) |
| 清单 | ✅ --list-tools/--list-services 列出 apply 注册的名字且不执行 main(TestListOnlyDoesNotRunMain / CLI TestListToolsAndServices) |
| 插件产物 | ✅ `build` 拒绝 `mmnode:*` 依赖(`TestForPluginRejectsIPCModule`) |
| 进程管理 | ✅ 桌面管理器接管 worker(`ada_chat/internal/bot`):崩溃按退避重启(`TestWorkerManagerRestartsAfterCrash`)、主动停止不重启(`TestWorkerManagerCallAndStop`)、连续失败熔断(`TestWorkerManagerExhausts`) |
| 输出 | `run` 下 out/err 分流；`serve` 下全部进 stderr、stdout 只有帧；管道下不串流 |
| 权限 | `--read-only` → `EROFS`；`--deny` → `EACCES`；`--allow-run` 白名单外拒绝；`--env` 收窄 |
| 模块 | `node:fs/path/os/events/stream/zlib/crypto` 冒烟；`node:worker_threads` 链接失败；✅ `ada:fs` 在 `check` 报迁移;✅ CJS/动态代码体检;✅ `fetch`/`node:http` 经 `nodehost` 打通(`mmnode.TestFetchThroughNodehost`/`TestNodeHTTPThroughNodehost`),`--deny-net` 仍在调用点拒绝(`TestFetchDeniedByPermission`) |
| IPC 协议 | ✅ 握手版本不匹配 → `-32004`；未授权 `host/*` → `-32001`（父侧 Router 未注册该方法的 handler）；超时 → `-32002` 且脚本侧 `signal.aborted`；超长行 → `-32006` 且连接继续可用；⬜ 未知 handler → `-32601`（父侧名单先拦成 `-32001`，子侧未知帧路径未单独测）；⬜ `-32003`（父侧主动 `mmnode/cancel` 无公开 API，只有超时路径） |
| IPC 生命周期 | ✅ stdin EOF / 显式 shutdown 后退出 0（stdio 与 inproc）；✅ ready 之前父侧不派发（`Worker.Call` 过名单）；⬜ 子进程非 0 退出带 stderr 尾部（`ExitError` 已实现但未写用例）；⬜ 父侧 kill 后无僵尸进程 |
| IPC 一致性 | ✅ 同一脚本 `TestServeInprocCall`（inproc）与 `TestServeStdio`（spawn 子进程）跑同一组断言（handler 名单/调用结果/关闭） |
| 进程管理 | 崩溃退出（非 0）→ 桌面管理器按退避重启；`shutdown` 后**不**重启；窗口内连续失败触发熔断（扩 `keeper_test.go`） |
| 模型边界 | `--timeout` 中断死循环 → 124；`--cpu-budget` 截断纯 CPU 死循环 → 125 且长等待不误杀（`jsrt.TestCPUBudget*`/`mmnode.TestCPUBudget*`/`TestServeCPUBudget`/CLI `TestRunCPUBudgetFlag`）；SIGINT → 130；`Close` 后无 goroutine/fd 泄漏（`-race`） |
| 性能 | 冷启动（编译 + Link + Load）≤ 150 ms；`Call` 开销仍 ≤ 20 µs；IPC 往返（本机 echo）≤ 1 ms |

---

## 8. 已知边界（v1 必须写进 README，不是待办）

1. **没有空闲退出**：`main` 结算就退出，未跑完的定时器随 `Close` 丢弃；要等定时器用 `--keep-alive` + `process.exit`。
2. **stdin 是文本流**（P2 已做）：按 UTF-8 文本分块读（`Options.Stdin` 给来源），不做二进制流；
   `serve` 模式下 stdin 归 IPC，永远没有 `process.stdin`。
3. **`import()` 只能取 Artifact 内的模块**(A3 已做):说明符走 `Artifact.Resolve`(相对路径/省略扩展名/`/index`),
   产物之外的一律 reject;`import.meta` 仍是空对象(Meta 未接)。
4. **没有信号监听**：`process.on('SIGINT')` 不触发（宿主捕获信号后直接关）。
5. **默认没有 `ada:*`**：agent 能力不属于 mmnode；`ada:fs` 请用 `node:fs`，`ada:env` 需 `--allow-host env` 显式开放。
6. **虚拟路径**：脚本看到 `/workspace`，看不到宿主真实路径；报错里不泄露宿主根。
7. **IPC 只有 stdio 与 inproc**：没有 TCP/命名管道；没有自动重连/重启（归父侧）。
8. **IPC 只能传 JSON**：>256 KiB 的负载请传路径/句柄；没有共享内存。
9. **IPC 取消是协作式的**：普通取消没有抢占；但纯 CPU 死循环由子侧 CPU 看门狗截断并回 `-32005`（§4.3.2），worker 作废后父侧应重启。`shutdown{force:true}` 也会中断 JS（并让 worker 作废）。
   补充（P1 实测）：取消靠 `AbortSignal`，**不响应 abort 的 handler 会继续占着调用位**——
   jsrt 的 `callMu` 让调用串行，后续 `Call` 会排队而不是并行；父侧超时只回 `-32002`，不杀进程。
10. **不是沙箱**：与 `go run` 同级信任；`--read-only` 是防手滑，不是防恶意。
11. **moejs 是 alpha**：API 可能变；mmnode 的依赖面保持在 `jsrt.Options/Host/Runtime` 与 `compile` 两层，不直接碰 `moejs`。
12. **脚本错误没有 `code`**（P1）：`handle` 抛出的错误一律是 `-32603` + 文本；JS 错误对象上的 `code` 还没跨边界。
13. **`serve` 的 stdout 被独占**：`console.*`、`ctx.log`、运行时诊断全部进 stderr；脚本自己 `process.stdout.write` 会污染帧（v1 不做隔离）。
14. **依赖打包的边界**（§4.6.2）：只打包纯 JS/TS（`.node` 与资产文件拒绝）；版本判定是最小子集
    （`||`/`file:`/`workspace:` 请改精确版本）；`--watch` 不盯 `node_modules` 整棵树；
    依赖 bundle 没有 sourcemap，堆栈停在 bundle 文件行列。

---

## 9. 决策记录

**已拍板（2026-12-08）**：

1. 名字 `mmnode`；二进制 `mmnode`，包 `ada_jsrt/mmnode` + `ada_jsrt/ipc`。
2. 根目录像 node：`--root` 默认进程 cwd。
3. 文件只有 `node:fs`；`ada:*` 不提供，`check` 给迁移表。
4. `mmnode build` 产物可直接当插件 `artifact`，并**顺带生成 `plugin.json` 草稿**。
5. 父侧接入给 **`seam/shell` 加交互式 stdio**（`Shell.Open` → `Session`），不新增 `seam/worker`
   → [ADR 0024](../../ada_go/docs/adr/0024-shell-interactive-stdio.md)。
6. **重启/退避/熔断归桌面宿主的进程管理器**（`ada_chat` 的 `Supervisor`/`Keeper`），
   mmnode 与 provider 都不自行重启。
7. **`provider/jsonrpc2` 合并进 `ada_jsrt/ipc`**
   → [ADR 0025](../../ada_go/docs/adr/0025-ipc-jsonrpc-consolidation.md)。

**仍待定**（都不阻塞 P0）：

1. **`ada_chat` 的 RPC 客户端是否同批换 `ipc`**：ADR 0025 取「本期不动，只改注释指向」——
   它是独立 module、不依赖 `ada_go`，为一行 `maxLine` 改依赖收益为负。等它接 worker 时再统一。
2. **`Session` 的空闲上限与整包上限**：ADR 0024 取「`Timeout` = 空闲上限、不适用 4 MiB 整包上限」，
   总时长交给调用方 ctx；如果实测发现泄漏型会话常见，再补 `MaxSessionBytes`。
3. **`eventloop` 空闲回调**：要不要给上游提 issue/PR？不提，v2 也做不了「自然退出」。
4. **`--watch` 的重跑粒度**：进程级重跑（简单）还是只重建 Runtime（快但状态会串）；
   v2 取进程级，因为它与「取消即损坏」的语义一致。
5. **`--watch` 的变更检测方式** → **[ADR 0029](../../ada_go/docs/adr/0029-mmnode-watch-polling.md)**(✅ 已接受):
   `time.Ticker` 驱动的 mtime 采样(默认 200 ms,`--watch-interval` 收进 50ms–5s),不引入 `fsnotify`、
   不写三套平台 watcher;ADR 里写清了它与 AGENTS §5.6「禁止 sleep 轮询」的关系(等待的是文件系统
   外部事件,没有事件源时定时采样是唯一实现)、已知边界(新增依赖文件需先改一次被监听文件)与换事件源的撤换点。

---

## 10. 附：CLI 草案

```text
mmnode run <script.ts|dir> [options] [-- args...]
  --root <dir>              文件根 = FS.Root（默认 .，像 node）
  --mount <path>            脚本看到的挂载点（默认 /workspace）
  --cwd <path>              相对路径基准（默认挂载点）
  --config <json|file>      apply(ctx, config) 的 config
  --read-only               只读
  --deny <glob>             额外拒绝（可重复）
  --allow-watch             允许 fs.watch/watchFile
  --deny-net | --allow-net <host[:port],...> | --allow-private-ips
  --allow-run <prog,...>    允许 child_process
  --allow-host <ns,...>     显式开放 ada:* 命名空间（当前只有 env；默认一个都不给）
  --env <NAME,...>          收窄 process.env
  --max-memory 256MiB
  --startup-timeout 30s     启动墙钟上限
  --timeout 0               单次调用墙钟上限，0 表示不限
  --cpu-budget 30s          单次调用 CPU 忙碌预算，0 表示不限（等待不计，超限退出码 125）
  --keep-alive              main 结算后继续运行，直到 process.exit/信号
  --watch                   文件变化重跑（P2）
  --sourcemap=on|off        默认 on
  --list-tools              只装配并打印注册的工具名(不执行 main/apply)
  --list-services           只装配并打印注册的服务名(不执行 main/apply)
  -q | -v                   日志级别

mmnode serve <script.ts> [options]           以 IPC 常驻（stdio 帧）
  --ipc-timeout 30s          单请求默认预算
  --ipc-max-inflight 8       子侧并发上限

mmnode check <script.ts|dir>  编译 + 规范体检（未声明依赖/.node/require/eval/ada:*/ipc）
mmnode build <script.ts> -o app.artifact.json [--for-plugin] [--manifest-out plugin.json]
  --id <plugin-id>           清单草稿的 id（默认取产物目录名）
  --version <semver>         清单草稿的 version（默认 0.0.1）
  --sourcemap=off
mmnode version
```

示例（程序模式）：

```ts
// hello.ts
export async function main(_ctx: unknown, argv: string[]): Promise<number> {
  console.log("参数:", argv.join(" "));
  const start = Date.now();
  await new Promise((r) => setTimeout(r, 10));
  console.log("耗时(ms):", Date.now() - start);
  return argv.includes("--fail") ? 2 : 0;
}
```

```powershell
mmnode run hello.ts -- a b        # stdout: 参数: a b；退出码 0
mmnode run hello.ts -- --fail     # 退出码 2
mmnode build hello.ts -o hello.artifact.json --for-plugin
```

示例（IPC 模式）：

```ts
// worker.ts
import { readdir } from "node:fs/promises";
import { handle, request, ready } from "mmnode:ipc";

export async function setup(): Promise<void> {
  handle("index/build", async ({ root }) => {
    const files = await readdir(root, { recursive: true }); // 只给 node:fs
    await request("session/append", {                       // 回调父侧（白名单内）
      kind: "plugin:index/updated",
      data: { files: files.length },
    });
    return { files: files.length };
  });
  ready();
}
```

```powershell
# 父进程（Go）：
#   w, _ := mmnode.Spawn(ctx, "worker.ts", mmnode.ServeOptions{Router: router, ...})
#   var out struct{ Files int `json:"files"` }
#   err := w.Call(ctx, "index/build", map[string]any{"root": "/workspace"}, &out)
```
