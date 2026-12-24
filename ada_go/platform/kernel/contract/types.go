package contract

import (
	"context"
	"time"
)

// Inject 声明插件的依赖。
//
// 为什么必需与可选要分开:必需依赖缺失时插件必须停在 pending(不能半启动),
// 可选依赖缺失时仍要工作,但提供者上线后要能触发重载(epoch 会变)。
type Inject struct {
	Names    []string
	Optional []string
	// MinVersion 是服务主版本下限(含):提供者版本低于它视为依赖未满足。
	MinVersion map[string]int
	// MaxVersion 是服务主版本上界(不含):提供者版本达到或超过它视为
	// 依赖未满足(必需 → pending,可选 → 按缺失处理)。与 MinVersion 同为
	// 整数主版本的粗粒度门控;清单层 semver 约束的精确判定在装配计划,
	// 见 docs/version.md「服务版本」。零值/缺省 = 无上界,旧行为不变。
	MaxVersion map[string]int
}

// ServiceSpec 描述一个服务的契约:名字、主版本、形态。
// 版本用于依赖门控:消费者声明最低版本,提供者版本不够就视为依赖未满足。
type ServiceSpec struct {
	Name    string
	Version int
	// Kind 目前只有 "value"/"object" 等自由字符串,内核不解释;
	// stream/router 形态未落地前属 experimental,不冻结取值集合。
	Kind string
}

// ProvideOption 调整服务契约。用 WithVersion/WithKind 构造,
// 不要直接写函数字面量——将来选项形态变化时只改构造器。
type ProvideOption func(*ServiceSpec)

// WithVersion 声明服务契约的主版本。
func WithVersion(v int) ProvideOption { return func(s *ServiceSpec) { s.Version = v } }

// WithKind 声明服务形态(见 ServiceSpec.Kind 的 experimental 说明)。
func WithKind(k string) ProvideOption { return func(s *ServiceSpec) { s.Kind = k } }

// State 是插件实例的生命周期状态。
type State int

const (
	Pending   State = iota // 依赖未满足,等待中
	Loading                // 正在 Apply(瞬态,experimental:不得依赖其可观察时机)
	Active                 // 已装配
	Failed                 // Apply 失败
	Unloading              // 正在回收(瞬态,experimental:同 Loading)
	Disposed               // 已终结
)

func (s State) String() string {
	switch s {
	case Pending:
		return "pending"
	case Loading:
		return "loading"
	case Active:
		return "active"
	case Failed:
		return "failed"
	case Unloading:
		return "unloading"
	case Disposed:
		return "disposed"
	}
	return "unknown"
}

// MaxListenerTimeout 是单个监听器的执行上限(design §7.3)。
// 超时只能「停止等待」,不能杀死 goroutine;允许把上限设到几分钟,
// 等于把内核的响应时间交给插件自行决定,所以这里截断。
const MaxListenerTimeout = 10 * time.Second

// OnOption 调整监听器行为。用 WithPriority/WithTimeout 构造;
// 字段只读语义,内核在注册时读取一次。
type OnOption struct {
	Priority    int
	PrioritySet bool
	Timeout     time.Duration
}

// WithPriority 设置优先级:数值越大越先执行;同级按注册顺序。
func WithPriority(p int) OnOption { return OnOption{Priority: p, PrioritySet: true} }

// WithTimeout 设置单个监听器的执行上限(超过 MaxListenerTimeout 被截断)。
func WithTimeout(d time.Duration) OnOption { return OnOption{Timeout: d} }

type principalKey struct{}

// WithPrincipal 返回携带调用者插件身份的 context;空 id 表示「无身份」。
func WithPrincipal(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, principalKey{}, id)
}

// Principal 从 context 读取调用者插件 id。
func Principal(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(principalKey{}).(string)
	return id, ok && id != ""
}
