package kernel_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
)

// 性能基准(AGENTS.md §6.3:单次调用开销 ≤ 20 µs)。
// 基准只提供回归基线,不是绝对指标:数字随机器变化,趋势才是信号。

func BenchmarkEmitSingleListener(b *testing.B) {
	a := kernel.New(kernel.Options{})
	root := a.Root()
	root.On("bench/emit", func(context.Context, contract.Context, []any) (any, error) { return nil, nil })
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		root.Emit("bench/emit")
	}
}

func BenchmarkWaterfallThreeLayers(b *testing.B) {
	a := kernel.New(kernel.Options{})
	root := a.Root()
	for i := 0; i < 3; i++ {
		root.OnWaterfall("bench/flow", func(_ context.Context, _ contract.Context, in any, next contract.Next) (any, error) {
			return next(in)
		})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := root.Waterfall(context.Background(), "bench/flow", i); err != nil {
			b.Fatalf("waterfall 失败: %v", err)
		}
	}
}

func BenchmarkServiceResolve(b *testing.B) {
	a := kernel.New(kernel.Options{})
	prov := contract.Func("bench-provider", func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("bench-svc", 7)
		return nil, err
	}).WithProvide("bench-svc")
	if _, err := a.Plugin(prov, contract.NewConfig(nil)); err != nil {
		b.Fatalf("挂载提供者失败: %v", err)
	}

	// 取服务必须有 inject 声明(可见性门禁),所以基准用一个真实消费者上下文。
	var captured contract.Context
	cons := contract.Func("bench-consumer", func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		captured = ctx
		return nil, nil
	}).WithInject("bench-svc")
	if _, err := a.Plugin(cons, contract.NewConfig(nil)); err != nil {
		b.Fatalf("挂载消费者失败: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v, err := contract.Service[int](captured, "bench-svc")
		if err != nil || v != 7 {
			b.Fatalf("取服务失败: %v %v", v, err)
		}
	}
}

// BenchmarkMountFiftyPlugins 对应 AGENTS §6.3 的「50 插件冷启动 ≤ 150 ms」。
// 每个迭代都重建 App,避免把「同一个 App 里越挂越慢」的复杂度算进冷启动。
func BenchmarkMountFiftyPlugins(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		a := kernel.New(kernel.Options{})
		b.StartTimer()
		for j := 0; j < 50; j++ {
			name := fmt.Sprintf("p%02d", j)
			p := contract.Func(name, func(contract.Context, contract.Config) (contract.Dispose, error) { return nil, nil })
			if _, err := a.Plugin(p, contract.NewConfig(nil)); err != nil {
				b.Fatalf("挂载失败: %v", err)
			}
		}
	}
}
