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
  （`Inject.MinVersion` + `WithVersion`），不在本页范围。
- **预算口径**：`kernel/contract` 是接口+值类型、无实现，不计入 kernel 3000 行
  本体预算（guard §7 已排除）；其增长由 API 快照门禁评审（第三批）。

## 2. v1 冻结面（第一批已落地）

| 面 | 内容 |
|---|---|
| `Plugin[C]` | Name/Inject/Provide/Config/Apply |
| `ServiceLookup` | Service/TryService + 包级泛型 `Service[T]`（泛型方法进不了接口，故为包级函数，参数只要 ServiceLookup） |
| `Provider` | Provide（单写者、卸载自动注销） |
| `Events[C]` | On/Emit/EmitContext（广播不做门禁） |
| `Waterfall[C]` | OnWaterfall/Waterfall（超时 fail-closed，ADR 0003） |
| `Effector` | Effect（逆序回收） |
| `Host[C,F]` | Log/Principal/Context/Plugin（子插件挂载，父卸载级联） |
| `Fiber` | ID/State/Epoch（弱语义：不透明）/Ready/Reload/Dispose |
| `Context` | 上述六面的组合（第二批签名切换的目标类型） |
| 值类型 | Inject、ServiceSpec、ProvideOption、OnOption、Config、State、Code/Error/Fail/Wrap/IsCode、Dispose、WithPrincipal/Principal、MaxListenerTimeout |

涉及上下文的接口带类型参数 `C`（挂载返回带 `F`）：第一批内核以具体类型实例化
（`Events[*kernel.Context]`、`Host[*kernel.Context,*kernel.Fiber]`），kernel 包内
保留类型别名，现有调用方零改动；第二批切换为 `contract.Context`/`contract.Fiber`
实例化并迁移插件 import，随后删除别名。编译期断言在
`platform/kernel/contract_assert.go`。

## 3. experimental 清单（不进 v1，可改可删）

| 面 | 理由 |
|---|---|
| 懒激活：`App.ReclaimIdle`、`Fiber.Touch/LastActive`、`assemble.UpLazy` | 未接线（生产宿主全量挂载），形状未验证 |
| `Fiber.Update`、Epoch 强语义 | Update 无调用方；Epoch 只冻结「不透明、变化需重载」 |
| `State.Loading/Unloading` 可观察时机 | 瞬态，保留常量保状态机完整，不承诺可观察性 |
| `ServiceSpec.Kind` 取值集合 | stream/router 未落地，内核不解释 |
| 诊断面：`App.Inspect/Snapshot/FiberInfo/ServiceInfo/EffectInfo/ListenerCount/EffectCount` | 宿主/测试消费，形状随诊断需求演进 |
| Context 派生组：`Extend/Entry/EntryMeta/Isolate/Intercept/ServiceConfig` | 插件零使用；作用域机制保留，接口形状未验证 |
| Context 零使用组：`Parallel/Serial/Bail/Set/App()/Config()/Dispose()` | 零插件使用（Waterfall 派发有真实使用，已进 v1）；逐项裁决见下 |

零使用组裁决（第一批结论，第二批前复核）：Parallel/Serial/Bail 与 Emit 重叠、
无消费者，建议第二批删除或降私有；Set 绕过 Provide 的 effect 登记、与单写者
模型冲突面大，建议删除；Isolate/Intercept/Extend 是作用域机制的预留面，
保留 experimental 待多实例需求出现再定形状；`Context.App()/Fiber()` 是
具体类型泄漏口，第二批切换时 Fiber() 改返回 `contract.Fiber`、App() 不进契约。

## 4. 冻结前瘦身（第一批已执行）

删除：`All`、`CodeUnimplemented`（M1 预留）、`WithOnce`（连同 once 机制）——
全仓零引用。降私有：`Nop` → `nopDispose`。其余 13 个「kernel 外零引用」导出
经逐项核实均有保留理由（活 API 的签名组成部分、诊断面、experimental 面），
见提交说明。

## 5. 分批计划

1. ✅ 瘦身 + contract 骨架 + 别名过渡（本批）
2. 签名切换（Apply/Handler 改 `contract.Context`）+ 插件 import 迁移 + 删别名
3. API 快照门禁（guard golden）+ plugins 禁 import kernel 本体棘轮
4. 一致性测试套件（`contract/conformance`）+ 错误码语义表
