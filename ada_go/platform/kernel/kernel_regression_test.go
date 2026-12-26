package kernel_test

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
)

// 本文件是缺陷回归:每条用例对应一个曾经真实存在、且已经复现过的行为。
// 它们比「功能测试」更重要——功能测试验证新能力,回归测试防止旧伤口重新裂开。

func noopApply(contract.Context, contract.Config) (contract.Dispose, error) { return nil, nil }

func mustPlugin(t *testing.T, a *kernel.App, p contract.Plugin) contract.Fiber {
	t.Helper()
	f, err := a.Plugin(p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
	}
	return f
}

// 1. waterfall 超时后,下游绝不允许执行(曾经的「幽灵执行」)。
func TestWaterfallTimeoutBlocksDownstream(t *testing.T) {
	a := newApp(t)
	root := a.Root()

	var mu sync.Mutex
	var downstream []string
	root.OnWaterfall("x/flow", func(ctx context.Context, c contract.Context, in any, next contract.Next) (any, error) {
		<-ctx.Done() // 超时后监听器被唤醒,此时它已经「迟到」
		if _, err := next(in); err == nil {
			t.Errorf("超时后调用 next 应被拒绝")
		}
		return nil, ctx.Err()
	}, contract.WithTimeout(10*time.Millisecond))
	root.OnWaterfall("x/flow", func(_ context.Context, c contract.Context, in any, next contract.Next) (any, error) {
		mu.Lock()
		downstream = append(downstream, "ran")
		mu.Unlock()
		return next(in)
	})

	if _, err := root.Waterfall(context.Background(), "x/flow", 1); !contract.IsCode(err, contract.CodeTimeout) {
		t.Fatalf("应返回 ETIMEOUT,实际 %v", err)
	}
	// 给被放弃的监听器足够时间尝试进入下游。
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(downstream) != 0 {
		t.Fatalf("超时后下游不得执行,实际执行 %d 次", len(downstream))
	}
}

// 2. 监听器能拿到本次派发的 ctx,并在超时时收到取消信号。
func TestListenerSeesCanceledContext(t *testing.T) {
	a := newApp(t)
	seen := make(chan error, 1)
	a.Root().On("x/slow", func(ctx context.Context, c contract.Context, args []any) (any, error) {
		<-ctx.Done()
		seen <- ctx.Err()
		return nil, ctx.Err()
	}, contract.WithTimeout(10*time.Millisecond))

	// Serial 已随零使用组删除;EmitContext 同样逐个等待监听器(含超时),
	// 超时语义由监听器观察到的 ctx 取消来断言。
	a.Root().EmitContext(context.Background(), "x/slow")
	select {
	case err := <-seen:
		if err == nil {
			t.Fatalf("监听器应观察到 ctx 已取消")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("监听器未收到取消信号")
	}
}

// 3. 卸载一个消费者,不得牵连与它共享依赖的兄弟插件。
func TestDisposeDoesNotTouchSiblings(t *testing.T) {
	a := newApp(t)
	mustPlugin(t, a, contract.Func("a", func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("a", 1)
		return nil, err
	}).WithProvide("a"))

	var applies int32
	p1 := mustPlugin(t, a, contract.Func("p1", noopApply).WithInject("a"))
	p2 := mustPlugin(t, a, contract.Func("p2", func(contract.Context, contract.Config) (contract.Dispose, error) {
		atomic.AddInt32(&applies, 1)
		return nil, nil
	}).WithInject("a"))

	if got := atomic.LoadInt32(&applies); got != 1 {
		t.Fatalf("p2 初始应只 Apply 一次,实际 %d", got)
	}
	if err := p1.Dispose(context.Background()); err != nil {
		t.Fatalf("卸载 p1 失败: %v", err)
	}
	if got := atomic.LoadInt32(&applies); got != 1 {
		t.Fatalf("卸载 p1 不应让兄弟 p2 重跑 Apply,实际 %d 次", got)
	}
	if st := p2.State(); st != contract.Active {
		t.Fatalf("p2 应保持 active,实际 %s", st)
	}
}

// 4. 提供者卸载时,依赖它的消费者必须先停机(方向正确的依赖通知)。
func TestProviderDisposeStopsConsumer(t *testing.T) {
	a := newApp(t)
	prov := mustPlugin(t, a, contract.Func("prov", func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("s", "v")
		return nil, err
	}).WithProvide("s"))
	cons := mustPlugin(t, a, contract.Func("cons", noopApply).WithInject("s"))

	if cons.State() != contract.Active {
		t.Fatalf("消费者应 active,实际 %s", cons.State())
	}
	if err := prov.Dispose(context.Background()); err != nil {
		t.Fatalf("卸载提供者失败: %v", err)
	}
	if st := cons.State(); st != contract.Pending {
		t.Fatalf("提供者下线后消费者应 pending,实际 %s", st)
	}
}

// 5. 失败的插件必须能通过 Reload 复活(曾经被关闭的 scope 永久卡死)。
func TestFailedFiberCanRecover(t *testing.T) {
	a := newApp(t)
	attempt := 0
	f := mustPlugin(t, a, contract.Func("flaky", func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		attempt++
		if attempt == 1 {
			return nil, contract.Fail(contract.CodeInvalid, "第一次故意失败")
		}
		_, err := ctx.Provide("s", "ok")
		return nil, err
	}).WithProvide("s"))

	if f.State() != contract.Failed {
		t.Fatalf("首次装配应 failed,实际 %s", f.State())
	}
	if err := f.Reload(context.Background()); err != nil {
		t.Fatalf("Reload 应能让失败插件复活,实际 %v", err)
	}
	if f.State() != contract.Active {
		t.Fatalf("重试后应 active,实际 %s", f.State())
	}
	if v, ok := a.Root().TryService("s"); !ok || v != "ok" {
		t.Fatalf("重试后服务应可用,实际 %v(%v)", v, ok)
	}
}

// 6. 卸载时副作用回收失败必须上报,且不能中断其余副作用的回收。
func TestDisposeReportsDisposerFailure(t *testing.T) {
	a := newApp(t)
	var order []string
	f := mustPlugin(t, a, contract.Func("p", func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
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

// 7. 卸载后的 fiber 不得残留在注册表里(曾经无限增长)。
func TestDisposedFiberLeavesRegistry(t *testing.T) {
	a := newApp(t)
	p := contract.Func("p", noopApply)
	for i := 0; i < 20; i++ {
		f := mustPlugin(t, a, p)
		if err := f.Dispose(context.Background()); err != nil {
			t.Fatalf("第 %d 次卸载失败: %v", i, err)
		}
	}
	if got := len(a.Inspect().Fibers); got != 0 {
		t.Fatalf("卸载后不应残留 fiber,实际 %d 个", got)
	}
}

// 8. Intercept 合并必须「越近覆盖越远」。
func TestInterceptNearestWins(t *testing.T) {
	a := newApp(t)
	outer := a.Root().Intercept("svc", kernel.ServiceConfig{"k": "外层", "o": 1})
	inner := outer.Intercept("svc", kernel.ServiceConfig{"k": "内层"})

	if got := inner.ServiceConfig("svc"); got["k"] != "内层" {
		t.Fatalf("最近的作用域应覆盖外层,实际 %v", got)
	}
	if got := inner.ServiceConfig("svc"); got["o"] != 1 {
		t.Fatalf("外层独有的键应保留,实际 %v", got)
	}
}

// 9. 20 个插件按依赖拓扑激活:挂载顺序任意,激活顺序由依赖决定(kernel-api §5 DoD)。
func TestTwentyPluginTopology(t *testing.T) {
	a := newApp(t)
	const n = 20
	var order []int
	plugins := make([]contract.Plugin, 0, n)
	for i := 0; i < n; i++ {
		i := i
		svc := fmt.Sprintf("svc%02d", i)
		p := contract.Func(fmt.Sprintf("p%02d", i), func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
			order = append(order, i)
			_, err := ctx.Provide(svc, i)
			return nil, err
		}).WithProvide(svc)
		if i > 0 {
			p = p.WithInject(fmt.Sprintf("svc%02d", i-1))
		}
		plugins = append(plugins, p)
	}
	// 逆序挂载:激活顺序必须由依赖决定,而不是声明顺序。
	for i := n - 1; i >= 0; i-- {
		mustPlugin(t, a, plugins[i])
	}
	if len(order) != n {
		t.Fatalf("应激活 %d 个插件,实际 %d", n, len(order))
	}
	for i, got := range order {
		if got != i {
			t.Fatalf("第 %d 个激活的应是 p%02d,实际 p%02d", i, i, got)
		}
	}
}

// 10. pending 的错误必须点名「在等哪个服务」,否则只能靠猜。
func TestPendingErrorNamesMissingService(t *testing.T) {
	a := newApp(t)
	f := mustPlugin(t, a, contract.Func("needs-missing", noopApply).WithInject("missing-svc"))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := f.Ready(ctx)
	if !contract.IsCode(err, contract.CodePending) {
		t.Fatalf("应返回 EPENDING,实际 %v", err)
	}
	if !strings.Contains(err.Error(), "missing-svc") {
		t.Fatalf("pending 错误应点名缺失的服务,实际 %v", err)
	}
}

// 11. Stop 之后事件总线封口,不再派发;注册表也清空。
func TestStopSealsEventsAndRegistry(t *testing.T) {
	a := newApp(t)
	hits := 0
	a.Root().On("x/y", func(context.Context, contract.Context, []any) (any, error) {
		hits++
		return nil, nil
	})
	mustPlugin(t, a, contract.Func("p", noopApply))

	if err := a.Stop(context.Background()); err != nil {
		t.Fatalf("Stop 失败: %v", err)
	}
	a.Root().Emit("x/y")
	if hits != 0 {
		t.Fatalf("Stop 后不应再派发事件,实际 %d 次", hits)
	}
	if got := len(a.Inspect().Fibers); got != 0 {
		t.Fatalf("Stop 后注册表应清空,实际 %d 个 fiber", got)
	}
}

// 12. Inspect 必须能看到 effect 登记:没有 inspect 的能力等于没有交付(P9)。
func TestInspectShowsEffects(t *testing.T) {
	a := newApp(t)
	f := mustPlugin(t, a, contract.Func("p", func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		ctx.On("x/y", func(context.Context, contract.Context, []any) (any, error) { return nil, nil })
		if _, err := ctx.Effect("res", func() (contract.Dispose, error) {
			return func(context.Context) error { return nil }, nil
		}); err != nil {
			return nil, err
		}
		_, err := ctx.Provide("svc", 1)
		return nil, err
	}))

	labels := map[string]bool{}
	for _, e := range a.Inspect().Effects {
		if e.Fiber != f.ID() {
			t.Fatalf("effect 归属错误: %+v", e)
		}
		labels[e.Label] = true
	}
	for _, want := range []string{"listener", "res", "provide:svc"} {
		if !labels[want] {
			t.Fatalf("快照缺少 effect %q: %v", want, labels)
		}
	}

	if err := f.Dispose(context.Background()); err != nil {
		t.Fatalf("卸载失败: %v", err)
	}
	if got := len(a.Inspect().Effects); got != 0 {
		t.Fatalf("卸载后不应残留 effect 快照,实际 %d", got)
	}
}

// N. 默认监听器上限必须给 llm/request 这类读盘监听器留出余量。
// 曾经是 200ms:负载高时技能清单/记忆召回/工具索引读盘稍慢就被判成超时,
// 整轮模型请求直接失败(用户看到「llm/request waterfall 监听器超时(200ms)」)。
func TestDefaultListenerTimeoutHasHeadroom(t *testing.T) {
	a := newApp(t)
	var ran atomic.Bool
	a.Root().On("x/slowish", func(_ context.Context, _ contract.Context, _ []any) (any, error) {
		time.Sleep(400 * time.Millisecond) // 200ms 时代必超时;2s 下应通过
		ran.Store(true)
		return nil, nil
	})
	a.Root().EmitContext(context.Background(), "x/slowish")
	if !ran.Load() {
		t.Fatal("监听器没跑完")
	}
}

// N+1. 放宽也不能无上限:WithTimeout 超过硬上限时被截断。
func TestListenerTimeoutCapStays(t *testing.T) {
	a := newApp(t)
	seen := make(chan time.Duration, 1)
	a.Root().On("x/capped", func(ctx context.Context, _ contract.Context, _ []any) (any, error) {
		if dl, ok := ctx.Deadline(); ok {
			seen <- time.Until(dl)
		}
		return nil, nil
	}, contract.WithTimeout(30*time.Second))
	a.Root().EmitContext(context.Background(), "x/capped")
	select {
	case d := <-seen:
		if d > 11*time.Second {
			t.Fatalf("超时上限应被截断到 10s,实际 %v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("监听器没拿到 deadline")
	}
}

// 父 ctx 已取消时派发观察事件,不得误报监听器超时刷 WARN:
// 子 ctx 一出生就 Done,select 与监听器 goroutine 竞态,旧实现把取消
// 说成 ETIMEOUT(2s)。监听器本身仍应被调用(它只做入队类轻活)。
func TestEmitWithCanceledParentNoTimeoutWarn(t *testing.T) {
	var buf strings.Builder
	var mu sync.Mutex
	a := kernel.New(kernel.Options{Logger: slog.New(slog.NewTextHandler(&lockedWriter{mu: &mu, b: &buf}, nil))})
	called := make(chan struct{}, 32)
	a.Root().On("x/end", func(ctx context.Context, c contract.Context, args []any) (any, error) {
		called <- struct{}{}
		return nil, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 20; i++ {
		a.Root().EmitContext(ctx, "x/end")
	}
	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatal("监听器应仍被调用")
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Contains(buf.String(), "ETIMEOUT") || strings.Contains(buf.String(), "事件监听失败") {
		t.Fatalf("已取消 ctx 不应刷监听失败日志: %s", buf.String())
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *strings.Builder
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}
