// Package contract 是内核的冻结契约面:插件只对这里的接口与值类型编程,
// 内核(platform/kernel)是它的一个实现。
//
// 为什么单独成包:此前插件直接依赖 *kernel.Context 等具体类型,
// 内核改一个字段签名就波及全仓。契约包把「插件能依赖什么」收成
// 一份可评审、可快照、可版本化的清单(见 docs/kernel-contract.md)。
//
// 过渡形态(第一批):涉及上下文类型的接口带类型参数 C——
// 当前内核以具体类型实例化(Events[*kernel.Context]),
// 第二批签名切换后实例化为本包的 Context 接口
// (Events[contract.Context]),插件侧只换字面量参数类型。
// 这样第一批零签名切换、零插件改动,接口形状先冻结下来评审。
//
// 本包零业务词汇、零第三方依赖;只依赖标准库与同级的 schema 子包。
package contract

import (
	"context"
	"log/slog"

	"github.com/issueye/ada_go_v2/platform/kernel/schema"
)

// APIVersion 是契约大版本。破坏性变更(删/改签名、改语义)必须升版
// 并保留旧版适配;新增能力走可选接口,不往已冻结接口加方法。
const APIVersion = 1

// Plugin 是内核认得的唯一插件形态。C 是装配时拿到的上下文类型:
// 过渡期为 *kernel.Context,冻结后为本包 Context 接口。
type Plugin[C any] interface {
	// Name 是稳定标识,用于诊断与服务归属。
	Name() string
	// Inject 声明依赖。
	Inject() Inject
	// Provide 声明本插件将提供的服务名(用于装配期预检)。
	Provide() []string
	// Config 返回配置 schema;nil 表示不接受配置。
	Config() *schema.Schema
	// Apply 装配插件:注册服务、事件、副作用,返回清理函数(可为 nil)。
	Apply(ctx C, cfg Config) (Dispose, error)
}

// ServiceLookup 是取服务的一面。可见性门禁在 Service 里:
// 未在 Inject 声明的名字即使存在也报错;TryService 绕过门禁,
// 供可选依赖与诊断使用。
type ServiceLookup interface {
	Service(name string) (any, error)
	TryService(name string) (any, bool)
}

// Service 是类型化取服务的辅助函数;类型不符明确报错而不是返回零值。
// 泛型方法进不了接口,所以它以包级函数形态留在契约里,
// 参数只要 ServiceLookup——第二批后插件传 contract.Context 即可。
func Service[T any](c ServiceLookup, name string) (T, error) {
	var zero T
	v, err := c.Service(name)
	if err != nil {
		return zero, err
	}
	t, ok := v.(T)
	if !ok {
		return zero, Fail(CodeInvalid, "服务 %q 的类型是 %T,不是 %T", name, v, zero)
	}
	return t, nil
}

// Provider 是注册服务的一面。同一槽重复注册是错误(单写者);
// 注册本身是副作用,插件卸载时自动注销。
type Provider interface {
	Provide(name string, v any, opts ...ProvideOption) (Dispose, error)
}

// Handler 是普通监听器。ctx 是本次派发的取消上下文:
// 父上下文取消或本监听器超时时被取消,监听器应尽快收尾。
type Handler[C any] func(ctx context.Context, c C, args []any) (any, error)

// Next 是 waterfall 链里的「继续」;不调用即短路(用于否决/改写)。
type Next func(any) (any, error)

// WaterfallHandler 是中间件式监听器:可改写输入,也可不调 Next 直接否决。
type WaterfallHandler[C any] func(ctx context.Context, c C, input any, next Next) (any, error)

// Events 是广播事件的一面。事件只广播、不做门禁(AGENTS 红线 3):
// 单个监听器失败只记录,不影响其余监听器。
type Events[C any] interface {
	On(name string, fn Handler[C], opts ...OnOption) Dispose
	Emit(name string, args ...any)
	EmitContext(ctx context.Context, name string, args ...any)
}

// Waterfall 是中间件链的一面:监听器按优先级改写输入,
// 不调 Next 即短路;超时后 Next 被拒绝(fail-closed,ADR 0003)。
type Waterfall[C any] interface {
	OnWaterfall(name string, fn WaterfallHandler[C], opts ...OnOption) Dispose
	Waterfall(ctx context.Context, name string, input any, args ...any) (any, error)
}

// Effector 是托管副作用的一面:注册逻辑立即执行,撤销函数入栈,
// 插件卸载时按后进先出回收。所有注册 API 都应经它登记。
type Effector interface {
	Effect(label string, fn func() (Dispose, error)) (Dispose, error)
}

// Fiber 是一个插件实例的只读+生命周期面。诊断细节(Inspect 快照)、
// 闲置回收(Touch/LastActive)、配置热更新(Update)不在 v1 冻结面内,
// 见 docs/kernel-contract.md 的 experimental 清单。
type Fiber interface {
	ID() string
	State() State
	// Epoch 是依赖指纹;变化意味着需要重载。只冻结弱语义:
	// 不透明数值,插件不得解析其构成。
	Epoch() uint64
	// Ready 等待进入 active;failed 返回装配错误,
	// 依赖始终未满足时到 ctx 截止返回 CodePending。
	Ready(ctx context.Context) error
	Reload(ctx context.Context) error
	Dispose(ctx context.Context) error
}

// Host 是宿主能力的一面:日志、身份、子插件挂载。
// F 是挂载返回的实例类型:过渡期为 *kernel.Fiber,冻结后为 Fiber 接口。
type Host[C, F any] interface {
	Log() *slog.Logger
	// Principal 返回当前插件名(无插件上下文时为空)。
	Principal() string
	// Context 返回携带调用者身份的 context,供跨插件服务调用使用。
	Context() context.Context
	// Plugin 在当前作用域下挂载一个子插件;父卸载自动级联。
	Plugin(p Plugin[C], cfg Config) (F, error)
}

// Context 是冻结后的插件上下文:六个小接口的组合。
// 插件应依赖自己真正需要的那一面(如只要 ServiceLookup),
// 而不是整个 Context——小接口才是冻结的单位。
type Context interface {
	ServiceLookup
	Provider
	Events[Context]
	Waterfall[Context]
	Effector
	Host[Context, Fiber]
}
