# kernel API(M1 冻结版)

> 配套 [plugin-kernel-design.md](plugin-kernel-design.md) §4–§8。本页是 M1 期间**唯一允许实现**的 API 面:只包含内核机制,不含任何 seam、jsrt、assemble。
> 规则:本页先改,代码后改(AGENTS.md §7)。
> 契约冻结：接口面与版本规则见 [kernel-contract.md](kernel-contract.md)（contract 包，APIVersion=1）。
> 破坏性变更记录:[ADR 0003](adr/0003-handler-context-and-timeout-gate.md)(监听器签名与 waterfall 超时闸门)。

## 0. 已拍板的六个决定

| # | 决定 | 取值 |
|---|---|---|
| D1 | 模块路径 / Go 版本 | `github.com/issueye/ada_go_v2`,`go 1.27` |
| D2 | Schema 子集 | `type`、`properties`、`required`、`default`、`enum`、`const`、`items`、`minimum`、`maximum`、`minLength`、`maxLength`、`pattern`、`additionalProperties`、`oneOf`、`minItems`、`maxItems`、`$defs`/`$ref`(仅文档内) |
| D3 | 服务表 API | 泛型 `Service[T](ctx, name)` + `TryService`;注册用 `Provide(name, any, opts...)`,值类型在解析时校验 |
| D4 | 错误包位置 | `platform/kernel/errors.go`:`Code` 枚举 + `*kernel.Error`;seam 各自定义自己的错误 |
| D5 | 日志 | `log/slog`,`ctx.Log()` 返回带 `plugin` 属性的 logger |
| D6 | 监听器签名 | `Handler(ctx, *Context, args)`、`WaterfallHandler(ctx, *Context, input, Next)`;超时即取消,waterfall 超时后拒绝 `Next`(ADR 0003) |

## 1. M1 的范围(与不做)

M1 为历史阶段；仍有效的并发假设见 §3，现行冻结面见 [kernel-contract.md](kernel-contract.md)。

## 2. 类型与签名

```go
package kernel

// 插件接口:Go 插件与(未来)JS 适配器共用
type Plugin interface {
    Name() string
    Inject() Inject
    Provide() []string
    Config() *schema.Schema
    Apply(ctx *Context, cfg Config) (Dispose, error)
}

type Inject struct {
    Names      []string       // 必需依赖;缺失则 fiber 停在 pending
    Optional   []string       // 可选依赖;缺失也激活
    MinVersion map[string]int // 期望的服务契约主版本
}

type Dispose func(context.Context) error

// 上下文:不可变派生
type Context struct{ /* 私有 */ }

func (c *Context) App() *App
func (c *Context) Fiber() *Fiber
func (c *Context) Entry() EntryMeta
func (c *Context) Extend(EntryMeta) *Context
func (c *Context) Isolate(name, label string) *Context
func (c *Context) Intercept(name string, cfg ServiceConfig) *Context
func (c *Context) ServiceConfig(name string) ServiceConfig

func (c *Context) Service(name string) (any, error)      // 必须已 inject
func (c *Context) TryService(name string) (any, bool)    // 绕过可见性(可选依赖/诊断)
func (c *Context) Provide(name string, v any, opts ...ProvideOption) (Dispose, error)
func (c *Context) Set(name string, v any) error           // 仅提供者可写
func (c *Context) Effect(label string, fn func() (Dispose, error)) (Dispose, error)

func (c *Context) Plugin(p Plugin, cfg Config) (*Fiber, error)
func (c *Context) Dispose(ctx context.Context) error

// 事件:五种分发;监听器拿到本次派发的 ctx
type Handler func(ctx context.Context, c *Context, args []any) (any, error)
type WaterfallHandler func(ctx context.Context, c *Context, input any, next Next) (any, error)
type Next func(any) (any, error)

func (c *Context) On(name string, fn Handler, opts ...OnOption) Dispose
func (c *Context) OnWaterfall(name string, fn WaterfallHandler, opts ...OnOption) Dispose
func (c *Context) Emit(name string, args ...any)                          // 无调用方 ctx
func (c *Context) EmitContext(ctx context.Context, name string, args ...any)
func (c *Context) Parallel(ctx context.Context, name string, args ...any) error
func (c *Context) Serial(ctx context.Context, name string, args ...any) error
func (c *Context) Bail(ctx context.Context, name string, args ...any) (any, error)
func (c *Context) Waterfall(ctx context.Context, name string, input any, args ...any) (any, error)

func (c *Context) Log() *slog.Logger
func (c *Context) Config() Config

// Fiber:六态 + epoch
type State int // pending / loading / active / failed / unloading / disposed

func (f *Fiber) ID() string
func (f *Fiber) Plugin() Plugin
func (f *Fiber) State() State
func (f *Fiber) Epoch() uint64
func (f *Fiber) Ready(ctx context.Context) error   // active→nil;failed→错误;pending→CodePending
func (f *Fiber) Reload(ctx context.Context) error
func (f *Fiber) Update(cfg Config) error
func (f *Fiber) Dispose(ctx context.Context) error  // 返回副作用回收的聚合错误

// App
func New(opts Options) *App
func (a *App) Root() *Context
func (a *App) Plugin(p Plugin, cfg Config) (*Fiber, error) // 挂在根作用域
func (a *App) Fiber(id string) (*Fiber, bool)
func (a *App) Inspect() Snapshot
func (a *App) Stop(ctx context.Context) error

// 诊断快照
type Snapshot struct {
    Fibers   []FiberInfo    // 只含仍在注册表的实例
    Services []ServiceInfo
	Effects  []EffectInfo
    Events   []string
}
type FiberInfo struct{ ID, Plugin, State string; Epoch uint64; Parent string }

// EffectInfo 是诊断快照里的一个副作用登记项(标签与归属,不含 disposer)。
type EffectInfo struct{ Fiber, Plugin, Label string }

// Fiber.Touch()/LastActive() 与 App.ReclaimIdle 见 §3.11。
```

## 3. 语义要点(实现必须遵守)

1. **依赖门控**:`reconcile` 计算 epoch = 所有必需依赖实现 UID 的哈希;缺失 → `pending`;变化 → 重载(卸载→加载)。
2. **单写者**:`Set` 类 API 只有提供者 fiber 可用;重复 `Provide` 同名同隔离槽 → `CodeServiceRegistered`。
3. **可见性**:`Service` 只允许访问 `Inject` 声明过的名字,否则 `CodeNotInjected`。`TryService` 是**文档化的绕过入口**,只给「可选依赖探测」与诊断用;根上下文(平台上下文)不做 inject 检查。业务代码不应依赖它绕过门禁(P6 依赖永不静默)。
4. **Effect**:后进先出;fiber 卸载时按逆序执行,每个有超时(默认 5s),panic 被捕获为 `CodePanic`;**回收错误聚合返回,并保留各条目的原始错误码**(不会一律改写成 `EINVALID`)。
5. **依赖方先卸载**:提供者的 `teardown` 先遍历**它自己提供的服务**,把这些服务的依赖方置为 `pending`(触发卸载),再解除自身对上游服务的依赖,最后逆序回收。卸载一个消费者**不得**影响共享同一依赖的兄弟插件。
6. **失败可复活**:`Apply` 失败后作用域会被换新,`Reload`/`Update`/依赖变化都能重新装配。同一依赖指纹下不自动重试——否则必然失败的插件会把 `recompute` 拖进死循环。
7. **事件**:默认按 `priority` 降序、同级按注册顺序;`emit` 吞错并记日志;`parallel` 聚合错误;`serial` 遇错即停;`bail` 取首个非 nil 结果;`waterfall` 不调 `Next` 即短路。
   - 监听器收到「父 ctx + 本监听器超时」派生的子上下文,**超时即取消**;
   - 单监听器超时默认 **2s**,`WithTimeout` 可放宽,**上限 10s**(超出被截断);
   - **waterfall 超时闸门**:本次派发超时后,`Next` 一律返回 `CodeTimeout`,下游绝不会被执行——无论监听器是否遵守 ctx。waterfall 是策略/拦截唯一原语,超时后放行下游等于 fail-open(AGENTS P7);
   - `Emit` 不携带调用方上下文;需要取消传导时用 `EmitContext`;
   - `Stop` 之后事件总线封口,不再派发。
8. **Config**:先用 schema 补默认值并校验,再交给 `Apply`;校验失败 → `CodeConfig`,不进入 `Apply`。
9. **停机与注册表**:`Fiber.Dispose` 与 `App.Stop` 都会把实例从注册表移除,`Inspect` 不会列出已卸载的 fiber;`Stop` 之后 `Inspect` 为空。
10. **可观测**:`Inspect` 只返回快照,不返回 disposer;`Effects` 按登记顺序列出每个 fiber 当前登记的副作用标签,卸载后立即消失。
11. **闲置回收**:`Fiber.Touch()` 标记活动(服务解析自动 touch);`App.ReclaimIdle(ctx, ttl, now)` 回收超过 ttl 无活动且没有 dependents 的 fiber,返回被回收的 id。`now` 由调用方传入,便于测试;有依赖者的提供者分轮回收,避免一次调用拆散依赖链。
12. **调用者身份**:`Context.Principal()` 返回插件名,`Context.Context()` 返回携带 principal 的 `context.Context`;`kernel.Principal(ctx)`/`kernel.WithPrincipal(ctx,id)` 读写。安全策略(如 `policy/caps-gate`)据此做能力授权;缺少 principal 必须按拒绝处理。

## 4. 错误码(M1 子集)

`EINVALID` / `ENOTINJECTED` / `ESERVICE` / `ESERVICEINUSE` / `ENOTPROVIDER` / `EEFFECTDISPOSED` / `EFIBERDISPOSED` / `EFIBERFAILED` / `EPENDING` / `ECONFIG` / `ETIMEOUT` / `EPANIC` / `ECYCLE`(预留,环检测在 M3 装配报告)/ `EUNIMPLEMENTED`

## 5. 验收(M1 DoD)

M1 已落地，验收证据在代码与 conformance 套件；冻结面现行口径见 [kernel-contract.md](kernel-contract.md)。

## 6. M1 实现状态

历史状态表已删（数字已过期）；现状见功能清单与 CHANGELOG。仍有效边界：隔离槽不回落、`$ref` 仅文档内，见 §3。
