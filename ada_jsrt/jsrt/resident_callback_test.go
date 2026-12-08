package jsrt_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/jsrt"
)

// newResidentWithHost 装配一个带自定义 Host 的常驻运行时。
func newResidentWithHost(t *testing.T, art *compile.Artifact, host jsrt.Host) *jsrt.Runtime {
	t.Helper()
	rt, err := jsrt.New(context.Background(), jsrt.Options{
		Artifact:           art,
		Mode:               jsrt.LoopResident,
		ExitPolicy:         jsrt.ExitRequest,
		DisableDynamicCode: true,
		Host:               host,
	})
	if err != nil {
		t.Fatalf("装配常驻运行时失败: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rt.Close(ctx)
	})
	return rt
}

// TestResidentCallbackPaths 守住常驻模式下三类 JS 回调的回投路径。
//
// 为什么需要它:ctx.on / ctx.effect / 服务方法的 JS 实现原来都走 runCall,
// 而 runCall 会 loop.Run;Resident 的循环已经在跑(loop.Start),于是必然返回
// "eventloop: loop is already running"。Scoped 的插件从不触发这条路径,
// 所以这个缺陷在 mmnode(第一个 Resident 宿主)之前一直没暴露。
//
// 三条路径都必须在**同一个测试体内同步**触发,否则断言的是时序而不是行为。
func TestResidentCallbackPaths(t *testing.T) {
	ctx := context.Background()
	var (
		onFn     func(ctx context.Context, payload any) (any, error)
		effectFn func(ctx context.Context) error
		services = map[string]*jsrt.Service{}
	)

	art := residentArtifact(t, `
const seen = [];
export function apply(ctx) {
  ctx.effect("probe", () => { seen.push("effect") });
  ctx.on("probe/event", (payload) => { seen.push("on:" + payload.n) });
  ctx.provide("probe.service", {
    echo(n) { seen.push("method:" + n); return "echo" + n },
    dump() { return seen.join("|") },
  });
}
`)
	rt := newResidentWithHost(t, art, jsrt.Host{
		Provide: func(name string, svc *jsrt.Service) error {
			services[name] = svc
			return nil
		},
		On: func(_ string, invoke func(ctx context.Context, payload any) (any, error)) error {
			onFn = invoke
			return nil
		},
		Effect: func(_ string, dispose func(ctx context.Context) error) error {
			effectFn = dispose
			return nil
		},
	})

	if _, err := rt.CallWithHost(ctx, "apply", map[string]any{}); err != nil {
		t.Fatalf("apply 失败: %v", err)
	}
	if onFn == nil {
		t.Fatal("ctx.on 没有把回调交给宿主")
	}
	if effectFn == nil {
		t.Fatal("ctx.effect 没有把清理函数交给宿主")
	}

	// 1. ctx.on:宿主派发事件,JS 回调在常驻循环上执行。
	if _, err := onFn(ctx, map[string]any{"n": 1}); err != nil {
		t.Fatalf("ctx.on 回调失败: %v", err)
	}

	// 2. 服务方法:走 invokeMethod,是最容易被漏掉的一条。
	impl, ok := services["probe.service"]
	if !ok {
		t.Fatal("没有拿到 probe.service")
	}
	got, err := impl.Call(ctx, "echo", 7)
	if err != nil {
		t.Fatalf("服务方法调用失败: %v", err)
	}
	if got != "echo7" {
		t.Fatalf("服务方法返回值不符: %v", got)
	}

	// 3. ctx.effect:由宿主在关闭前调用,这里手动触发以便同步断言。
	if err := effectFn(ctx); err != nil {
		t.Fatalf("effect 回调失败: %v", err)
	}

	logged, err := impl.Call(ctx, "dump")
	if err != nil {
		t.Fatalf("dump 失败: %v", err)
	}
	text, _ := logged.(string)
	for _, want := range []string{"on:1", "method:7", "effect"} {
		if !strings.Contains(text, want) {
			t.Fatalf("回调没有执行(%q 不在 %q 里)", want, text)
		}
	}
}
