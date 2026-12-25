# 内核契约冻结（contract 包）

> 配套 [kernel-api.md](kernel-api.md)（M1 API 面）与 [plugin-authoring.md](plugin-authoring.md)。
> 目标：插件只对 `platform/kernel/contract` 的接口与值类型编程，内核是它的一个实现；
> 内核内部重构不再波及插件，契约变化必须过审。

## 1. 冻结规则

- **版本**：`contract.APIVersion = 1`（整数大版本，仿 ada_plugin 先例）。破坏性变更
  （删/改签名、改语义、改错误码字符串）必须升版并保留旧版适配。
- **只加不改**：新能力走**可选接口**（调用方类型断言探测），不往已冻结接口加方法；
  错误码只许新增，不许改名或复用。
- **小接口是冻结单位**：插件依赖自己真正需要的那一面（如只要 `ServiceLookup`），
  不依赖整个 `Context` 组合接口。
- **服务名是字符串契约**：接口冻结管不了名字；命名与版本约束走服务版本规范
  （清单 `provideVersions`/`inject.versions` + 内核 `Inject.MinVersion`/`MaxVersion`
  整数主版本门控 + `WithVersion`），见 [version.md](version.md) §7。
  服务版本与 `APIVersion` 独立：前者是单个服务契约的 semver，后者是本契约面大版本。
- **预算口径**：`kernel/contract` 是接口+值类型、无实现，不计入 kernel 3000 行
  本体预算（guard §7 已排除）；其增长由 API 快照门禁评审（第三批）。

## 2. v1 冻结面（第一批已落地）

| 面 | 内容 |
|---|---|
| `Plugin` | Name/Inject/Provide/Config/Apply（+ `Func`/`FuncPlugin` 构造器） |
| `ServiceLookup` | Service/TryService + 包级泛型 `Service[T]`（泛型方法进不了接口，故为包级函数，参数只要 ServiceLookup） |
| `Provider` | Provide（单写者、卸载自动注销） |
| `Events` | On/Emit/EmitContext（广播不做门禁） |
| `Waterfall` | OnWaterfall/Waterfall（超时 fail-closed，ADR 0003） |
| `Effector` | Effect（逆序回收） |
| `Host` | Log/Principal/Context/Fiber/Plugin（子插件挂载，父卸载级联） |
| `Fiber` | ID/State/Epoch（弱语义：不透明）/Ready/Reload/Dispose |
| `Context` | 上述六面的组合 |
| 值类型 | Inject、ServiceSpec、ProvideOption、OnOption、Config、State、Code/Error/Fail/Wrap/IsCode、Dispose、WithPrincipal/Principal、MaxListenerTimeout |

第二批签名切换已完成：`Apply`/监听器参数为 `contract.Context`，
`Plugin()`/`Fiber()` 返回 `contract.Fiber`，第一批的类型参数 `C`/`F` 与
kernel 包内别名已全部删除；`Func`/`FuncPlugin` 构造器迁入 contract。
插件（含测试）禁 import 内核本体（guard §8.4 零容忍），测试装配走
`platform/kernel/kernaltest` harness（只许 `_test.go`）；内核本体 import
只剩组合根（host、assemble 的 `*kernel.App`、cmd 演示、kernel 自身测试）。
`Context.App()` 不进契约（组合根专用，保留在具体类型上）。
编译期断言在 `platform/kernel/contract_assert.go`。

## 3. experimental 清单（不进 v1，可改可删）

| 面 | 理由 |
|---|---|
| 懒激活与热重载：`App.ReclaimIdle`、`Fiber.Touch/LastActive`、`assemble.UpLazy/Deferred.ReclaimIdle/ReplaceManifest`、`assemble.Reloader`（含 `Gate` consent 注入与 `StateExporter/StateImporter` 可选接口） | 两者均已生产接线（懒激活进 cli/server 宿主、热重载经 plugin_activate 进机器人进程，见 plugin-authoring §5.1/§5.2），但**生产接线 ≠ 进 v1 冻结**：`Reloader` 在 assemble 包、不在 contract 快照内，签名仍可演进；conformance 用例未迁入 `Run` 前不转正（§6 四条）。边界：文件监听未接线，保存不自动重载，改完显式 plugin_activate |
| `Fiber.Update`、Epoch 强语义 | Update 无调用方；Epoch 只冻结「不透明、变化需重载」 |
| `State.Loading/Unloading` 可观察时机 | 瞬态，保留常量保状态机完整，不承诺可观察性 |
| `ServiceSpec.Kind` 取值集合 | stream/router 未落地，内核不解释 |
| 诊断面：`App.Inspect/Snapshot/FiberInfo/ServiceInfo/EffectInfo/ListenerCount/EffectCount` | 宿主/测试消费，形状随诊断需求演进 |
| Context 派生组：`Extend/Entry/EntryMeta/Isolate/Intercept/ServiceConfig` | 插件零使用；作用域机制保留，接口形状未验证 |
| `Context.App()/Config()/Dispose()` | 零插件使用，不进契约（Waterfall 派发有真实使用，已进 v1） |

零使用组处置（第二批已执行）：Parallel/Serial/Bail/Set 已删除
（全仓复核无插件使用；kernel 自身测试改用 EmitContext 断言超时语义）；
Isolate/Intercept/Extend/Entry/ServiceConfig 保留 experimental，
只在具体类型 `*kernel.Context` 上、不进契约；`Fiber()` 已改返回
`contract.Fiber`，`App()` 不进契约。

## 4. 冻结前瘦身（第一批已执行）

删除：`All`、`CodeUnimplemented`（M1 预留）、`WithOnce`（连同 once 机制）——
全仓零引用。降私有：`Nop` → `nopDispose`。其余 13 个「kernel 外零引用」导出
经逐项核实均有保留理由（活 API 的签名组成部分、诊断面、experimental 面），
见提交说明。

## 5. 分批计划

1. ✅ 瘦身 + contract 骨架 + 别名过渡（本批）
2. ✅ 签名切换（Apply/Handler 改 `contract.Context`）+ 插件 import 迁移 + 删别名 + guard 棘轮（本批）
3. ✅ API 快照门禁（guard golden）：`platform/guard/api_snapshot_test.go`
   以 ast 遍历 contract 导出面（类型/接口方法与嵌入/结构体导出字段/
   函数与方法签名/常量含值，iota 续行显式化），与
   `platform/guard/testdata/contract_api.txt` 逐行比对；失败信息给出
   增删行 diff 与更新命令。kernel 本体不入快照（experimental 面可演进，
   冻结面只有 contract）。guard.ps1 §8.5 同步跑该测试（无 pwsh 时以
   Go 版为准）。
4. ✅ 一致性测试套件（`contract/conformance`）+ 错误码语义表：
   `Run(t, factory)` 只经 contract 接口断言 v1 冻结语义 21 例
   （依赖门控/拓扑/pending 点名/版本门控/可见性/单写者/effect 逆序/
   级联/兄弟隔离/提供者下线/失败回滚与复活/disposer 失败上报/事件
   优先级/waterfall 改写短路与超时 fail-closed/监听器取消/principal/
   重载不重复/配置/Stop 封口）；`RunExperimental` 4 例（闲置回收/
   诊断计数，不构成兼容承诺）。kernel 侧适配在
   `platform/kernel/conformance_test.go`；原 `kernel_*_test.go` 保留
   回归细节与 Inspect/experimental 形状，冻结语义以套件为准，
   principal 两例已迁入套件去重。错误码语义表在
   `contract/errors_test.go`：13 码逐项钉死码值与 Fail/Wrap/IsCode。

四批到此完成：插件只对 contract 编程，导出面有快照门禁，
语义有一致性套件，内核内部可独立演进。

## 6. 后续演进规则

- **新增能力**：走可选接口（调用方类型断言探测），不往已冻结接口
  加方法；新错误码只许新增。值类型加法字段（零值 = 旧行为，如
  `Inject.MaxVersion`，插件 P1 件二）同属新增，不升 `APIVersion`。
  加完更新 API 快照（diff 进评审）并给 conformance 加用例。
- **破坏性变更**（删/改签名、改语义、改错误码字符串）：升
  `contract.APIVersion` 并保留旧版适配；快照更新命令
  `go test ./platform/guard/ -run TestContractAPISnapshot -update`，
  更新前先确认 diff 里每一行都是有意的。
- **experimental 转正条件**：有真实生产接线（如懒激活进宿主）、
  形状经至少一个真实消费者验证、conformance 用例从
  `RunExperimental` 迁入 `Run`、快照随之更新。四条齐了才进 v1
  （或下一大版本），不提前冻结未验证的形状。
- **语义变更流程**：先改本文与 conformance 用例，再改实现；
  实现与套件不一致时以套件为准（套件即冻结语义的可执行版本）。
