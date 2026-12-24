// Package conformance 是内核契约的一致性套件(接口冻结第四批):
// 只经 contract 接口驱动被测实现,断言 v1 冻结语义——依赖门控、
// 服务单写与可见性、dispose 级联与逆序、失败回滚、事件/waterfall
// 优先级与超时、principal。将来换内核实现或大重构时,跑一遍本套件
// 即知语义有没有漂移;语义变更先改本套件与 docs/kernel-contract.md,
// 再改实现。
//
// experimental 面(闲置回收、诊断计数)单独一组 RunExperimental:
// 形状未冻结,用例随面演进,不构成兼容承诺。
package conformance

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
)

// Harness 是被测实现要提供的最小装配面:挂载插件、根上下文、停机。
// 契约里没有 App 类型(组合根专用),所以装配入口由实现侧适配。
type Harness interface {
	Plugin(p contract.Plugin, cfg contract.Config) (contract.Fiber, error)
	Root() contract.Context
	Stop(ctx context.Context) error
}

// Factory 每个子用例造一个全新实例;回收(Stop)由 factory 用
// t.Cleanup 登记,套件内的 Stop 用例可重复调用 Stop。
type Factory func(t *testing.T) Harness

// ExperimentalHarness 是 experimental 组的额外面:闲置回收与诊断计数。
// Inspect 快照类型不在契约里,不进套件,留在实现侧测试。
type ExperimentalHarness interface {
	Harness
	ReclaimIdle(ctx context.Context, ttl time.Duration, now time.Time) ([]string, error)
	ListenerCount() int
	EffectCount() int
}

// ExperimentalFactory 造带 experimental 面的实例。
type ExperimentalFactory func(t *testing.T) ExperimentalHarness

func noop(contract.Context, contract.Config) (contract.Dispose, error) { return nil, nil }

func mustMount(t *testing.T, h Harness, p contract.Plugin) contract.Fiber {
	t.Helper()
	f, err := h.Plugin(p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
	}
	return f
}

// Run 跑 v1 冻结语义套件。每个子用例一个全新实例。
func Run(t *testing.T, factory Factory) {
	t.Helper()
	cases := []struct {
		name string
		fn   func(t *testing.T, h Harness)
	}{
		{"DependencyGating", caseDependencyGating},
		{"TopologicalActivation", caseTopologicalActivation},
		{"PendingErrorNamesMissingService", casePendingError},
		{"ServiceVersionGating", caseServiceVersionGating},
		{"ServiceVisibility", caseServiceVisibility},
		{"ServiceSingleWriter", caseServiceSingleWriter},
		{"EffectReverseOrder", caseEffectReverseOrder},
		{"DisposeCascade", caseDisposeCascade},
		{"DisposeDoesNotTouchSiblings", caseDisposeSiblings},
		{"ProviderDisposeStopsConsumer", caseProviderDispose},
		{"FailedApplyRollsBack", caseFailedApplyRollsBack},
		{"FailedFiberCanRecover", caseFailedRecover},
		{"DisposeReportsFailure", caseDisposeReportsFailure},
		{"EventsPriority", caseEventsPriority},
		{"WaterfallRewriteAndShortCircuit", caseWaterfall},
		{"WaterfallTimeoutBlocksDownstream", caseWaterfallTimeout},
		{"ListenerSeesCanceledContext", caseListenerCanceled},
		{"Principal", casePrincipal},
		{"ReloadDoesNotDuplicateListeners", caseReloadNoDuplicate},
		{"ConfigDefaultsAndValidation", caseConfig},
		{"StopSealsEvents", caseStopSeals},
	}
	for _, c := range cases {
		t.Run("v1/"+c.name, func(t *testing.T) { c.fn(t, factory(t)) })
	}
}

// RunExperimental 跑 experimental 组:闲置回收与诊断计数。
// 这组不构成兼容承诺,面转正时用例迁入 Run。
func RunExperimental(t *testing.T, factory ExperimentalFactory) {
	t.Helper()
	t.Run("experimental/ReclaimRejectsBadTTL", func(t *testing.T) {
		h := factory(t)
		if _, err := h.ReclaimIdle(context.Background(), 0, time.Now()); err == nil {
			t.Fatalf("ttl=0 应报错")
		}
	})
	t.Run("experimental/ReclaimSkipsProvidersWithDependents", func(t *testing.T) {
		h := factory(t)
		provider := mustMount(t, h, contract.Func("provider", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
			_, err := ctx.Provide("svc", 1)
			return nil, err
		}).WithProvide("svc"))
		consumer := mustMount(t, h, contract.Func("consumer", noop).WithInject("svc"))
		now := time.Now().Add(time.Hour)
		ids, err := h.ReclaimIdle(context.Background(), 30*time.Minute, now)
		if err != nil {
			t.Fatalf("回收失败: %v", err)
		}
		if !contains(ids, consumer.ID()) || contains(ids, provider.ID()) {
			t.Fatalf("第一轮应只回收依赖者: %v", ids)
		}
		ids, err = h.ReclaimIdle(context.Background(), 30*time.Minute, now)
		if err != nil || !contains(ids, provider.ID()) {
			t.Fatalf("第二轮应回收提供者: ids=%v err=%v", ids, err)
		}
	})
	t.Run("experimental/PendingNotReclaimed", func(t *testing.T) {
		h := factory(t)
		pending := mustMount(t, h, contract.Func("waits", noop).WithInject("svc"))
		if pending.State() != contract.Pending {
			t.Fatalf("应 pending,实际 %s", pending.State())
		}
		ids, err := h.ReclaimIdle(context.Background(), time.Minute, time.Now().Add(24*time.Hour))
		if err != nil || len(ids) != 0 {
			t.Fatalf("pending 不应被回收: ids=%v err=%v", ids, err)
		}
	})
	t.Run("experimental/ReloadListenerEffectCounts", func(t *testing.T) {
		h := factory(t)
		f := mustMount(t, h, contract.Func("reloader", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
			ctx.On("demo/reload", func(context.Context, contract.Context, []any) (any, error) { return nil, nil })
			_, err := ctx.Effect("timer", func() (contract.Dispose, error) {
				return func(context.Context) error { return nil }, nil
			})
			return nil, err
		}))
		for i := 0; i < 20; i++ {
			if err := f.Reload(context.Background()); err != nil {
				t.Fatalf("第 %d 次重载失败: %v", i, err)
			}
		}
		if got := h.ListenerCount(); got != 1 {
			t.Fatalf("重载后监听器应只剩 1 个,实际 %d", got)
		}
		if err := f.Dispose(context.Background()); err != nil {
			t.Fatalf("卸载失败: %v", err)
		}
		if h.ListenerCount() != 0 || h.EffectCount() != 0 {
			t.Fatalf("卸载后应无残留: listeners=%d effects=%d", h.ListenerCount(), h.EffectCount())
		}
	})
}

func contains(ids []string, id string) bool {
	for _, got := range ids {
		if got == id {
			return true
		}
	}
	return false
}

// 依赖门控:先挂消费者停在 pending,提供者上线后自动 active。
func caseDependencyGating(t *testing.T, h Harness) {
	var got string
	consumer := contract.Func("consumer", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		v, err := contract.Service[string](ctx, "greeting")
		if err != nil {
			return nil, err
		}
		got = v
		return nil, nil
	}).WithInject("greeting")
	cf := mustMount(t, h, consumer)
	if cf.State() != contract.Pending {
		t.Fatalf("依赖缺失时应 pending,实际 %s", cf.State())
	}
	mustMount(t, h, contract.Func("provider", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("greeting", "你好")
		return nil, err
	}).WithProvide("greeting"))
	if cf.State() != contract.Active {
		t.Fatalf("提供者上线后应 active,实际 %s", cf.State())
	}
	if got != "你好" {
		t.Fatalf("服务值应为 你好,实际 %q", got)
	}
}

// 拓扑激活:逆序挂载,激活顺序由依赖决定。
func caseTopologicalActivation(t *testing.T, h Harness) {
	const n = 10
	var mu sync.Mutex
	var order []int
	plugins := make([]contract.Plugin, 0, n)
	for i := 0; i < n; i++ {
		i := i
		svc := fmt.Sprintf("svc%02d", i)
		p := contract.Func(fmt.Sprintf("p%02d", i), func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
			mu.Lock()
			order = append(order, i)
			mu.Unlock()
			_, err := ctx.Provide(svc, i)
			return nil, err
		}).WithProvide(svc)
		if i > 0 {
			p = p.WithInject(fmt.Sprintf("svc%02d", i-1))
		}
		plugins = append(plugins, p)
	}
	for i := n - 1; i >= 0; i-- {
		mustMount(t, h, plugins[i])
	}
	if len(order) != n {
		t.Fatalf("应激活 %d 个,实际 %d", n, len(order))
	}
	for i, got := range order {
		if got != i {
			t.Fatalf("第 %d 个激活的应是 p%02d,实际 p%02d", i, i, got)
		}
	}
}

// pending 错误必须点名缺失服务,码为 EPENDING。
func casePendingError(t *testing.T, h Harness) {
	f := mustMount(t, h, contract.Func("needs-missing", noop).WithInject("missing-svc"))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := f.Ready(ctx)
	if !contract.IsCode(err, contract.CodePending) {
		t.Fatalf("应返回 EPENDING,实际 %v", err)
	}
	if !strings.Contains(err.Error(), "missing-svc") {
		t.Fatalf("pending 错误应点名缺失服务,实际 %v", err)
	}
}

// 服务版本门控:提供者版本落在 [MinVersion, MaxVersion) 之外视为依赖未满足——
// 必需依赖 pending,可选依赖按缺失处理(照常 active,不递不兼容版本)。
func caseServiceVersionGating(t *testing.T, h Harness) {
	mustMount(t, h, contract.Func("provider", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("svc", 1, contract.WithVersion(1))
		return nil, err
	}).WithProvide("svc"))
	p := contract.Func("consumer", noop).WithInject("svc")
	// MinVersion/MaxVersion 经 Inject 声明:Func 构造器不带此项,用包装插件声明。
	wrapped := versionGatePlugin{Plugin: p, svc: "svc", min: 2}
	f := mustMount(t, h, wrapped)
	if f.State() != contract.Pending {
		t.Fatalf("版本不足应 pending,实际 %s", f.State())
	}
	// 上界:要求主版本 <1,实际 1 → 同样未满足。
	p2 := contract.Func("consumer-max", noop).WithInject("svc")
	f2 := mustMount(t, h, versionGatePlugin{Plugin: p2, svc: "svc", max: 1})
	if f2.State() != contract.Pending {
		t.Fatalf("版本达到上界应 pending,实际 %s", f2.State())
	}
	// 可选依赖版本不兼容:按缺失处理,插件照常 active。
	p3 := contract.Func("consumer-optional", noop).WithOptional("svc")
	f3 := mustMount(t, h, versionGatePlugin{Plugin: p3, svc: "svc", min: 2})
	if f3.State() != contract.Active {
		t.Fatalf("可选依赖版本不兼容应按缺失处理并 active,实际 %s", f3.State())
	}
}

type versionGatePlugin struct {
	contract.Plugin
	svc      string
	min, max int
}

func (p versionGatePlugin) Inject() contract.Inject {
	inj := p.Plugin.Inject()
	if p.min > 0 {
		inj.MinVersion = map[string]int{p.svc: p.min}
	}
	if p.max > 0 {
		inj.MaxVersion = map[string]int{p.svc: p.max}
	}
	return inj
}

// 可见性:未在 Inject 声明的服务不可见,码 ENOTINJECTED。
func caseServiceVisibility(t *testing.T, h Harness) {
	mustMount(t, h, contract.Func("provider", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("secret-value", 42)
		return nil, err
	}))
	var applyErr error
	f := mustMount(t, h, contract.Func("nosy", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, applyErr = ctx.Service("secret-value")
		return nil, applyErr
	}))
	if f.State() != contract.Failed {
		t.Fatalf("未 inject 取服务应失败,实际 %s", f.State())
	}
	if !contract.IsCode(applyErr, contract.CodeNotInjected) {
		t.Fatalf("应报 ENOTINJECTED,实际 %v", applyErr)
	}
}

// 单写者:同一服务槽重复注册报错,码 ESERVICEINUSE。
func caseServiceSingleWriter(t *testing.T, h Harness) {
	mustMount(t, h, contract.Func("first", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("svc", 1)
		return nil, err
	}))
	var applyErr error
	f := mustMount(t, h, contract.Func("second", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, applyErr = ctx.Provide("svc", 2)
		return nil, applyErr
	}))
	if f.State() != contract.Failed {
		t.Fatalf("重复注册应失败,实际 %s", f.State())
	}
	if !contract.IsCode(applyErr, contract.CodeServiceRegistered) {
		t.Fatalf("应报 ESERVICEINUSE,实际 %v", applyErr)
	}
	if v, ok := h.Root().TryService("svc"); !ok || v != 1 {
		t.Fatalf("原服务值应保留,实际 %v(%v)", v, ok)
	}
}

// 副作用按后进先出回收。
func caseEffectReverseOrder(t *testing.T, h Harness) {
	var order []string
	f := mustMount(t, h, contract.Func("effecter", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		for _, name := range []string{"a", "b", "c"} {
			n := name
			if _, err := ctx.Effect("e-"+n, func() (contract.Dispose, error) {
				return func(context.Context) error { order = append(order, n); return nil }, nil
			}); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}))
	if err := f.Dispose(context.Background()); err != nil {
		t.Fatalf("卸载失败: %v", err)
	}
	if strings.Join(order, ",") != "c,b,a" {
		t.Fatalf("应逆序回收 c,b,a,实际 %v", order)
	}
}

// 父卸载级联回收子插件。
func caseDisposeCascade(t *testing.T, h Harness) {
	child := contract.Func("child", noop)
	var childFiber contract.Fiber
	parent := contract.Func("parent", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		f, err := ctx.Plugin(child, contract.NewConfig(nil))
		childFiber = f
		return nil, err
	})
	pf := mustMount(t, h, parent)
	if childFiber == nil || childFiber.State() != contract.Active {
		t.Fatalf("子插件应已激活")
	}
	if err := pf.Dispose(context.Background()); err != nil {
		t.Fatalf("卸载父插件失败: %v", err)
	}
	if childFiber.State() != contract.Disposed {
		t.Fatalf("父卸载后子插件应 disposed,实际 %s", childFiber.State())
	}
}

// 卸载一个消费者不牵连共享依赖的兄弟。
func caseDisposeSiblings(t *testing.T, h Harness) {
	mustMount(t, h, contract.Func("a", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("a", 1)
		return nil, err
	}).WithProvide("a"))
	var applies int32
	p1 := mustMount(t, h, contract.Func("p1", noop).WithInject("a"))
	p2 := mustMount(t, h, contract.Func("p2", func(contract.Context, contract.Config) (contract.Dispose, error) {
		atomic.AddInt32(&applies, 1)
		return nil, nil
	}).WithInject("a"))
	if err := p1.Dispose(context.Background()); err != nil {
		t.Fatalf("卸载 p1 失败: %v", err)
	}
	if atomic.LoadInt32(&applies) != 1 || p2.State() != contract.Active {
		t.Fatalf("兄弟不应受牵连: applies=%d state=%s", applies, p2.State())
	}
}

// 提供者下线,消费者回到 pending。
func caseProviderDispose(t *testing.T, h Harness) {
	prov := mustMount(t, h, contract.Func("prov", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("s", "v")
		return nil, err
	}).WithProvide("s"))
	cons := mustMount(t, h, contract.Func("cons", noop).WithInject("s"))
	if cons.State() != contract.Active {
		t.Fatalf("消费者应 active,实际 %s", cons.State())
	}
	if err := prov.Dispose(context.Background()); err != nil {
		t.Fatalf("卸载提供者失败: %v", err)
	}
	if cons.State() != contract.Pending {
		t.Fatalf("提供者下线后消费者应 pending,实际 %s", cons.State())
	}
}

// Apply 失败回滚已注册服务,等待者保持 pending。
func caseFailedApplyRollsBack(t *testing.T, h Harness) {
	bad := contract.Func("bad", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		if _, err := ctx.Provide("flaky", "x"); err != nil {
			return nil, err
		}
		return nil, contract.Fail(contract.CodeInvalid, "故意失败")
	}).WithProvide("flaky")
	bf := mustMount(t, h, bad)
	if bf.State() != contract.Failed {
		t.Fatalf("应 failed,实际 %s", bf.State())
	}
	if _, ok := h.Root().TryService("flaky"); ok {
		t.Fatalf("失败插件注册的服务应被回滚")
	}
	cf := mustMount(t, h, contract.Func("needs-flaky", noop).WithInject("flaky"))
	if cf.State() != contract.Pending {
		t.Fatalf("依赖缺失应 pending,实际 %s", cf.State())
	}
}

// 失败插件经 Reload 复活。
func caseFailedRecover(t *testing.T, h Harness) {
	attempt := 0
	f := mustMount(t, h, contract.Func("flaky", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		attempt++
		if attempt == 1 {
			return nil, contract.Fail(contract.CodeInvalid, "第一次故意失败")
		}
		_, err := ctx.Provide("s", "ok")
		return nil, err
	}).WithProvide("s"))
	if f.State() != contract.Failed {
		t.Fatalf("首次应 failed,实际 %s", f.State())
	}
	if err := f.Reload(context.Background()); err != nil {
		t.Fatalf("Reload 应复活,实际 %v", err)
	}
	if f.State() != contract.Active {
		t.Fatalf("重试后应 active,实际 %s", f.State())
	}
	if v, ok := h.Root().TryService("s"); !ok || v != "ok" {
		t.Fatalf("重试后服务应可用,实际 %v(%v)", v, ok)
	}
}

// disposer panic 上报 EPANIC 且不中断其余回收。
func caseDisposeReportsFailure(t *testing.T, h Harness) {
	var order []string
	f := mustMount(t, h, contract.Func("p", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		if _, err := ctx.Effect("好", func() (contract.Dispose, error) {
			return func(context.Context) error { order = append(order, "好"); return nil }, nil
		}); err != nil {
			return nil, err
		}
		_, err := ctx.Effect("坏", func() (contract.Dispose, error) {
			return func(context.Context) error { panic("boom") }, nil
		})
		return nil, err
	}))
	err := f.Dispose(context.Background())
	if !contract.IsCode(err, contract.CodePanic) {
		t.Fatalf("disposer panic 应上报 EPANIC,实际 %v", err)
	}
	if len(order) != 1 || order[0] != "好" {
		t.Fatalf("其余副作用仍应回收,实际 %v", order)
	}
}

// 事件监听器按优先级降序执行。
func caseEventsPriority(t *testing.T, h Harness) {
	root := h.Root()
	var mu sync.Mutex
	var order []string
	record := func(n string) contract.Handler {
		return func(context.Context, contract.Context, []any) (any, error) {
			mu.Lock()
			order = append(order, n)
			mu.Unlock()
			return nil, nil
		}
	}
	low := root.On("demo/order", record("low"), contract.WithPriority(1))
	high := root.On("demo/order", record("high"), contract.WithPriority(10))
	defer func() { _ = low(context.Background()); _ = high(context.Background()) }()
	root.EmitContext(context.Background(), "demo/order")
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || order[0] != "high" || order[1] != "low" {
		t.Fatalf("优先级顺序应 high,low,实际 %v", order)
	}
}

// waterfall 改写与短路(不调 Next 即否决下游)。
func caseWaterfall(t *testing.T, h Harness) {
	root := h.Root()
	d1 := root.OnWaterfall("demo/flow", func(_ context.Context, _ contract.Context, in any, next contract.Next) (any, error) {
		return next(in.(int) + 1)
	})
	defer func() { _ = d1(context.Background()) }()
	d2 := root.OnWaterfall("demo/flow", func(context.Context, contract.Context, any, contract.Next) (any, error) {
		return "短路:ok", nil
	})
	defer func() { _ = d2(context.Background()) }()
	out, err := root.Waterfall(context.Background(), "demo/flow", 1)
	if err != nil {
		t.Fatalf("waterfall 失败: %v", err)
	}
	if out != "短路:ok" {
		t.Fatalf("不调 Next 应短路,实际 %v", out)
	}
}

// waterfall 超时后下游绝不执行,报 ETIMEOUT(fail-closed)。
func caseWaterfallTimeout(t *testing.T, h Harness) {
	root := h.Root()
	var mu sync.Mutex
	downstream := 0
	root.OnWaterfall("x/flow", func(ctx context.Context, _ contract.Context, in any, next contract.Next) (any, error) {
		<-ctx.Done()
		if _, err := next(in); err == nil {
			t.Errorf("超时后调用 next 应被拒绝")
		}
		return nil, ctx.Err()
	}, contract.WithTimeout(10*time.Millisecond))
	root.OnWaterfall("x/flow", func(_ context.Context, _ contract.Context, in any, next contract.Next) (any, error) {
		mu.Lock()
		downstream++
		mu.Unlock()
		return next(in)
	})
	if _, err := root.Waterfall(context.Background(), "x/flow", 1); !contract.IsCode(err, contract.CodeTimeout) {
		t.Fatalf("应返回 ETIMEOUT,实际 %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if downstream != 0 {
		t.Fatalf("超时后下游不得执行,实际 %d 次", downstream)
	}
}

// 监听器超时时观察到 ctx 取消。
func caseListenerCanceled(t *testing.T, h Harness) {
	seen := make(chan error, 1)
	h.Root().On("x/slow", func(ctx context.Context, _ contract.Context, _ []any) (any, error) {
		<-ctx.Done()
		seen <- ctx.Err()
		return nil, ctx.Err()
	}, contract.WithTimeout(10*time.Millisecond))
	h.Root().EmitContext(context.Background(), "x/slow")
	select {
	case err := <-seen:
		if err == nil {
			t.Fatalf("监听器应观察到 ctx 已取消")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("监听器未收到取消信号")
	}
}

// principal:插件上下文给出身份并携带在 Context() 里;根上下文无身份。
func casePrincipal(t *testing.T, h Harness) {
	var principal string
	var fiberCtx context.Context
	mustMount(t, h, contract.Func("plug", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		principal = ctx.Principal()
		fiberCtx = ctx.Context()
		return nil, nil
	}))
	if principal != "plug" {
		t.Fatalf("Principal 不正确: %q", principal)
	}
	if id, ok := contract.Principal(fiberCtx); !ok || id != "plug" {
		t.Fatalf("Context() 未携带身份: id=%q ok=%v", id, ok)
	}
	if h.Root().Principal() != "" {
		t.Fatalf("根上下文不应有身份")
	}
	// WithPrincipal/Principal 往返与空值语义。
	if _, ok := contract.Principal(context.Background()); ok {
		t.Fatalf("空 context 不应有身份")
	}
	if _, ok := contract.Principal(contract.WithPrincipal(context.Background(), "")); ok {
		t.Fatalf("空 id 不应设置身份")
	}
}

// 重载不重复登记监听器(以派发计数断言,不依赖诊断面)。
func caseReloadNoDuplicate(t *testing.T, h Harness) {
	var hits int32
	f := mustMount(t, h, contract.Func("reloader", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		ctx.On("demo/reload", func(context.Context, contract.Context, []any) (any, error) {
			atomic.AddInt32(&hits, 1)
			return nil, nil
		})
		return nil, nil
	}))
	for i := 0; i < 20; i++ {
		if err := f.Reload(context.Background()); err != nil {
			t.Fatalf("第 %d 次重载失败: %v", i, err)
		}
	}
	h.Root().Emit("demo/reload")
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("重载后监听器应只剩 1 个,派发命中 %d 次", got)
	}
	if err := f.Dispose(context.Background()); err != nil {
		t.Fatalf("卸载失败: %v", err)
	}
	h.Root().Emit("demo/reload")
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("卸载后不应再派发,命中 %d 次", got)
	}
}

// 配置:schema 默认值补齐,非法配置报 ECONFIG。
func caseConfig(t *testing.T, h Harness) {
	sch, err := schema.Parse([]byte(`{
	  "type": "object",
	  "properties": {
	    "n": {"type": "integer", "default": 3, "minimum": 1},
	    "name": {"type": "string", "default": "ada"}
	  },
	  "additionalProperties": false
	}`))
	if err != nil {
		t.Fatalf("解析 schema 失败: %v", err)
	}
	var n int
	var name string
	p := contract.Func("with-config", func(_ contract.Context, cfg contract.Config) (contract.Dispose, error) {
		n = cfg.Int("n")
		name = cfg.String("name")
		return nil, nil
	}).WithSchema(sch)
	mustMount(t, h, p)
	if n != 3 || name != "ada" {
		t.Fatalf("默认值未生效: n=%d name=%q", n, name)
	}
	if _, err := h.Plugin(p, contract.NewConfig(map[string]any{"n": 0})); !contract.IsCode(err, contract.CodeConfig) {
		t.Fatalf("非法配置应报 ECONFIG,实际 %v", err)
	}
}

// Stop 后事件总线封口,不再派发。
func caseStopSeals(t *testing.T, h Harness) {
	hits := 0
	h.Root().On("x/y", func(context.Context, contract.Context, []any) (any, error) {
		hits++
		return nil, nil
	})
	mustMount(t, h, contract.Func("p", noop))
	if err := h.Stop(context.Background()); err != nil {
		t.Fatalf("Stop 失败: %v", err)
	}
	h.Root().Emit("x/y")
	if hits != 0 {
		t.Fatalf("Stop 后不应再派发,实际 %d 次", hits)
	}
}
