# ada_go_v2

**一个以插件为核心的程序基座**：Go 内核 + TypeScript 插件（纯 Go 编译与执行，无需 Node 环境）+ Cordis 式的作用域与编排。

> 阶段与验收矩阵：[docs/milestone-status.md](docs/milestone-status.md)（M1–M4 已落地；M4.5 第一刀已跑通「用户消息 → 模型 → 工具 → 结果」；M5 只剩 OS 级沙箱与真实桌面窗口，见 ADR 0001）。**不做 v1 插件迁移。**
> 工作约定/红线：[AGENTS.md](AGENTS.md)（动代码或改设计前先读）。
> 主设计与契约：[plugin-kernel-design.md](docs/plugin-kernel-design.md)、[seam-api.md](docs/seam-api.md)、[seam-api-security.md](docs/seam-api-security.md)。

## 目录结构

```
platform/              插件编排系统(作为一个整体)
  kernel/              L1 内核(含 schema)
  assemble/ plugin/ loader/ preset/ bundle/   装配与组合
  bridge/                                     执行层桥(compile/jsrt 在独立库 ada_jsrt)
  sched/ quota/ flow/ expr/                   编排层
  caps/ install/ version/ redact/             授权、安装、版本、脱敏
  catalog/                                    内置插件清单导出(与 builtins 注册表同源)
  host/                CLI / server / desktop / registry / builtins
plugins/               系统内置插件(唯一目录)
  seam/ provider/ policy/ core/ tool/
cmd/                   入口(ada / ada-demo / ada-ts-demo)
examples/              preset 与数据(不放插件清单)
docs/ scripts/
```

依赖方向：`platform/kernel` 不 import `plugins/`；`plugins/` 只 import 内核与 seam 契约；
`platform/host/builtins` 是唯一反向依赖（内置插件注册表）；`cmd/` 负责装配入口。
Go 插件清单由 `builtins-dump` 从注册表生成，一致性测试守着；发布包从注册表重新导出，不手抄示例。

执行层的 `compile`（esbuild 降级）与 `jsrt`（moejs 宿主）已独立为 **ada_jsrt**；本仓库用
`replace` 指向 `../ada_jsrt`，发布前换成真实版本号。

## 设计要点

| 抽象 | 解决 |
|---|---|
| Context / Fiber | 作用域隔离、可嵌套派生、可等待的插件句柄 |
| Service | 插件间协作与依赖注入，依赖变化自动重载 |
| Effect | 一切注册可撤销，卸载逆序、依赖方先走、失败回滚 |
| Event | 五种分发；`waterfall` 作为策略拦截的通用形态 |
| Config | JSON Schema 子集 + 分层 patch + 热更新 |
| seam / provider / policy | 平台能力三段式：接口、实现、策略各自可换 |
| Agent Core 即插件 | agent、session、system-prompt、compaction 都由 preset 组合；产品差异不改代码 |
| 编排 | 装配（DAG + 事务）、交互（服务/事件/流水线）、调度（激活/配额/回收） |

核心决策：内核只懂作用域/服务/副作用/事件/配置；平台能力与 agent core 全部是插件；
esbuild 只做 TS→JS 降级，moejs 进程内执行；能力（授权）与服务（协作）分开；
发布物不带 esbuild；产品差异只由 preset 声明；mygo 只是宿主之一；v1 只作参照、不做迁移。

## 文档

- 设计/契约：主设计 [plugin-kernel-design.md](docs/plugin-kernel-design.md)、
  [seam-api.md](docs/seam-api.md)、[seam-api-security.md](docs/seam-api-security.md)、[kernel-api.md](docs/kernel-api.md)
- 里程碑与验收：[milestone-status.md](docs/milestone-status.md)（测试矩阵、预算、已知边界都只在这里维护）
- 宿主：[host-cli.md](docs/host-cli.md)（命令表）、[host-server.md](docs/host-server.md)、[host-registry.md](docs/host-registry.md)
- 安全与安装：[caps.md](docs/caps.md)、[install.md](docs/install.md)、[seam-sandbox.md](docs/seam-sandbox.md)、[seam-approval.md](docs/seam-approval.md)
- 插件与发布：[plugin-authoring.md](docs/plugin-authoring.md)、[packaging.md](docs/packaging.md)、[node-compat.md](docs/node-compat.md)、[event-loop.md](docs/event-loop.md)
- 完整文档索引见 [AGENTS.md](AGENTS.md) 的“当前产物”表；ADR 见 [docs/adr/](docs/adr/)。

## 验证与常用命令

```powershell
go test -race -count=1 -timeout 300s ./...   # 全量 Test + Benchmark(执行层测试在 ../ada_jsrt)
pwsh scripts/guard.ps1                       # 红词汇/依赖/gofmt/build/vet/staticcheck/race/交叉编译/预算
pwsh scripts/package.ps1 -Version 0.1.0      # 打包到 dist/(内置插件清单 + 发布 preset)

go run ./cmd/ada plan --preset examples/agent/agent.preset.json    # 装配计划
go run ./cmd/ada up --preset examples/agent/agent.preset.json      # 一次性挂载
go run ./cmd/ada agent --preset examples/agent/agent.preset.json -message "读取 a.txt 并总结"
go run ./cmd/ada inspect --chain --preset examples/agent/agent.preset.json  # 装饰器链快照
go run ./cmd/ada check plugins                     # 清单/计划/caps/编译一键校验
go run ./cmd/ada acp --preset examples/acp/acp.preset.json  # 控制宿主(stdio 上的自研 RPC)
```

更多子命令（安装/升级/仓库/验证）见 [host-cli.md](docs/host-cli.md)；示例 preset 在 [examples/](examples/)。

## 实测基线（历史：2026-11，Go 1.27.1 / windows/amd64 / CGO=0）

| 二进制 | 未 strip | strip |
|---|---|---|
| hello | 1.85 MB | 1.22 MB |
| + moejs | 12.32 MB | 8.63 MB |
| + esbuild | 11.65 MB | 8.33 MB |
| 两者同进程 | ≈ 22 MB | ≈ 16 MB |

`Transform` 单文件 0.77–0.88 ms；moejs 新建 Runtime 1.39 µs、加载插件 71 µs、单次调用 6.86 µs；
接入事件循环后 `BenchmarkCallSync` 约 4.5 µs/次，仍满足 ≤20 µs 的调用预算。

## 当前状态与下一步

- 阶段与剩余项以 [milestone-status.md](docs/milestone-status.md) 为准；不再在 README 里重复“已完成”清单。
- M4.5 剩余：摘要质量评估、投影检查点持久化、`core/agent` 拆分；M5 剩余 OS 级沙箱与真实桌面窗口（ADR 0001）。
- 原 RPC 通讯栈已按 [ADR 0018](docs/adr/0018-remove-rpc-stack.md) 移除；现行宿主协议是自研 RPC（ACP 已按 [ADR 0026](docs/adr/0026-rpc-replaces-acp.md) 删除）。
- 文档跟随代码：示例必须能在 CI 装配；新增例外走 ADR（§12）。
