package pluginhost_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/pluginhost"
)

// TestBusProvide 守住服务表语义:重复登记报错、nil 报错、
// OnProvide 失败撤销登记、名字排序。
func TestBusProvide(t *testing.T) {
	var hooked []string
	bus := pluginhost.NewBus(pluginhost.BusOptions{
		OnProvide: func(name string, _ any) error {
			hooked = append(hooked, name)
			if name == "bad" {
				return errors.New("钩子拒绝")
			}
			return nil
		},
	})
	if err := bus.Provide("zeta", 1); err != nil {
		t.Fatal(err)
	}
	if err := bus.Provide("alpha", 2); err != nil {
		t.Fatal(err)
	}
	if err := bus.Provide("alpha", 3); err == nil || !strings.Contains(err.Error(), `ctx.provide: 服务 "alpha" 已存在`) {
		t.Fatalf("重复登记应报错: %v", err)
	}
	if err := bus.Provide("nil-svc", nil); err == nil || !strings.Contains(err.Error(), "为 nil") {
		t.Fatalf("nil 服务应报错: %v", err)
	}
	if err := bus.Provide("bad", 4); err == nil || !strings.Contains(err.Error(), "钩子拒绝") {
		t.Fatalf("OnProvide 错误应原样返回: %v", err)
	}
	if _, ok := bus.Service("bad"); ok {
		t.Fatal("OnProvide 失败后登记应被撤销")
	}
	if v, ok := bus.Service("alpha"); !ok || v != 2 {
		t.Fatalf("Service 查不到 alpha: %v %v", v, ok)
	}
	if got := bus.ServiceNames(); fmt.Sprint(got) != "[alpha zeta]" {
		t.Fatalf("ServiceNames 应排序: %v", got)
	}
	if len(hooked) != 3 {
		t.Fatalf("OnProvide 应被调用 3 次(重复/nil 不进钩子): %v", hooked)
	}
}

// TestBusEmitAndListenerErrors 守住:同步监听按注册顺序跑、
// 监听器抛错只经 OnError 上报不影响 Emit、空事件名报错。
func TestBusEmitAndListenerErrors(t *testing.T) {
	var mu sync.Mutex
	var order, reported []string
	bus := pluginhost.NewBus(pluginhost.BusOptions{
		OnError: func(text string) {
			mu.Lock()
			reported = append(reported, text)
			mu.Unlock()
		},
	})
	record := func(tag string, fail bool) pluginhost.ListenerFunc {
		return func(_ context.Context, payload any) (any, error) {
			mu.Lock()
			order = append(order, fmt.Sprintf("%s:%v", tag, payload))
			mu.Unlock()
			if fail {
				return nil, errors.New("boom")
			}
			return nil, nil
		}
	}
	if err := bus.On("tick", record("a", true)); err != nil {
		t.Fatal(err)
	}
	if err := bus.On("tick", record("b", false)); err != nil {
		t.Fatal(err)
	}
	if err := bus.Emit("tick", 7); err != nil {
		t.Fatalf("监听器抛错不应让 Emit 失败: %v", err)
	}
	if fmt.Sprint(order) != "[a:7 b:7]" {
		t.Fatalf("监听顺序不对: %v", order)
	}
	if len(reported) != 1 || !strings.Contains(reported[0], `监听器处理 "tick" 失败: boom`) {
		t.Fatalf("监听器错误应经 OnError 上报: %v", reported)
	}
	if err := bus.Emit("", nil); err == nil || !strings.Contains(err.Error(), "事件名不能为空") {
		t.Fatalf("空事件名应报错: %v", err)
	}
	if err := bus.On("", record("x", false)); err == nil {
		t.Fatal("空事件名注册应报错")
	}
	if err := bus.On("tick", nil); err == nil || !strings.Contains(err.Error(), "handler 不能为空") {
		t.Fatalf("nil handler 应报错: %v", err)
	}
}

// TestBusListenerLimit 守住单事件监听器上限 256。
func TestBusListenerLimit(t *testing.T) {
	bus := pluginhost.NewBus(pluginhost.BusOptions{})
	noop := func(context.Context, any) (any, error) { return nil, nil }
	for i := 0; i < pluginhost.DefaultMaxListeners; i++ {
		if err := bus.On("ev", noop); err != nil {
			t.Fatalf("第 %d 个监听器不应失败: %v", i, err)
		}
	}
	if err := bus.On("ev", noop); err == nil || !strings.Contains(err.Error(), "监听器超过上限 256") {
		t.Fatalf("超过上限应报错: %v", err)
	}
	// 上限按事件计:别的事件不受影响。
	if err := bus.On("other", noop); err != nil {
		t.Fatalf("别的事件不应被限: %v", err)
	}
}

// TestBusBackgroundQueueFull 守住后台队列:满 16 后丢弃并上报,
// Emit 不阻塞;放行后在途处理能跑完。
func TestBusBackgroundQueueFull(t *testing.T) {
	var mu sync.Mutex
	var reported []string
	bus := pluginhost.NewBus(pluginhost.BusOptions{
		OnError: func(text string) {
			mu.Lock()
			reported = append(reported, text)
			mu.Unlock()
		},
	})
	release := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(pluginhost.DefaultBackgroundQueue)
	if err := bus.OnBackground("job", func(context.Context, any) (any, error) {
		<-release
		wg.Done()
		return nil, nil
	}, 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < pluginhost.DefaultBackgroundQueue; i++ {
		if err := bus.Emit("job", i); err != nil {
			t.Fatal(err)
		}
	}
	// 第 17 次:队列已满,丢弃并上报,Emit 本身不报错也不阻塞。
	if err := bus.Emit("job", 99); err != nil {
		t.Fatalf("队列满不应让 Emit 失败: %v", err)
	}
	mu.Lock()
	if len(reported) != 1 || !strings.Contains(reported[0], `后台监听队列已满,丢弃 "job" 的一次事件`) {
		t.Fatalf("队列满应上报丢弃: %v", reported)
	}
	mu.Unlock()
	close(release)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("后台处理放行后应跑完")
	}
}

// TestBusBackgroundErrorReported 守住后台监听抛错经 OnError 上报。
func TestBusBackgroundErrorReported(t *testing.T) {
	reported := make(chan string, 1)
	bus := pluginhost.NewBus(pluginhost.BusOptions{
		OnError: func(text string) { reported <- text },
	})
	if err := bus.OnBackground("job", func(context.Context, any) (any, error) {
		return nil, errors.New("bg boom")
	}, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := bus.Emit("job", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case text := <-reported:
		if !strings.Contains(text, `后台监听处理 "job" 失败: bg boom`) {
			t.Fatalf("上报文本不对: %s", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("后台错误应上报")
	}
}

// TestBusWaterfallPriority 守住 waterfall:高优先级在外层,
// 同级按注册顺序,next 链能改写值,不调 next 即否决下游。
func TestBusWaterfallPriority(t *testing.T) {
	bus := pluginhost.NewBus(pluginhost.BusOptions{})
	var order []string
	wrap := func(tag string, priority int) {
		err := bus.WaterfallPriority("pipe", priority, func(_ context.Context, input any, next func(any) (any, error)) (any, error) {
			order = append(order, tag+"-in")
			out, err := next(fmt.Sprintf("%v|%s", input, tag))
			order = append(order, tag+"-out")
			return out, err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// 故意乱序注册:结果只由优先级与同级注册顺序决定。
	wrap("low", -1)
	wrap("high", 10)
	wrap("mid-a", 0)
	wrap("mid-b", 0)
	out, err := bus.RunWaterfall(context.Background(), "pipe", "start")
	if err != nil {
		t.Fatal(err)
	}
	if out != "start|high|mid-a|mid-b|low" {
		t.Fatalf("waterfall 改写顺序不对: %v", out)
	}
	if fmt.Sprint(order) != "[high-in mid-a-in mid-b-in low-in low-out mid-b-out mid-a-out high-out]" {
		t.Fatalf("高优先级应在外层: %v", order)
	}
	// 无中间件时恒等返回。
	out, err = bus.RunWaterfall(context.Background(), "none", 42)
	if err != nil || out != 42 {
		t.Fatalf("空链应恒等: %v %v", out, err)
	}
	if err := bus.Waterfall("", nil); err == nil {
		t.Fatal("空事件名应报错")
	}
	if err := bus.Waterfall("pipe", nil); err == nil || !strings.Contains(err.Error(), "handler 不能为空") {
		t.Fatalf("nil handler 应报错: %v", err)
	}
}

// TestBusToolRegistry 守住工具登记:重复报错、空名报错、
// 上限 256、名字排序。
func TestBusToolRegistry(t *testing.T) {
	bus := pluginhost.NewBus(pluginhost.BusOptions{})
	invoke := func(context.Context, any) (any, error) { return nil, nil }
	if err := bus.Tool("beta", "b", nil, true, 0, nil, invoke); err != nil {
		t.Fatal(err)
	}
	if err := bus.Tool("alpha", "a", nil, false, 0, nil, invoke); err != nil {
		t.Fatal(err)
	}
	if err := bus.Tool("alpha", "dup", nil, false, 0, nil, invoke); err == nil || !strings.Contains(err.Error(), `ctx.tool: 工具 "alpha" 重复注册`) {
		t.Fatalf("重复登记应报错: %v", err)
	}
	if err := bus.Tool("  ", "x", nil, false, 0, nil, invoke); err == nil || !strings.Contains(err.Error(), "name 不能为空") {
		t.Fatalf("空名应报错: %v", err)
	}
	if err := bus.Tool("gamma", "g", nil, false, 0, nil, nil); err == nil || !strings.Contains(err.Error(), "handler 不能为空") {
		t.Fatalf("nil handler 应报错: %v", err)
	}
	if got := bus.ToolNames(); fmt.Sprint(got) != "[alpha beta]" {
		t.Fatalf("ToolNames 应排序: %v", got)
	}
	for i := 2; i < pluginhost.DefaultMaxTools; i++ {
		if err := bus.Tool(fmt.Sprintf("t%d", i), "", nil, false, 0, nil, invoke); err != nil {
			t.Fatalf("第 %d 个工具不应失败: %v", i, err)
		}
	}
	if err := bus.Tool("overflow", "", nil, false, 0, nil, invoke); err == nil || !strings.Contains(err.Error(), "工具数超过上限 256") {
		t.Fatalf("超过上限应报错: %v", err)
	}
}

// TestBusStore 守住私有 KV:缺键返回 "null"、前缀列表排序、
// 删不存在的键不报错、空键写报错。
func TestBusStore(t *testing.T) {
	bus := pluginhost.NewBus(pluginhost.BusOptions{})
	ctx := context.Background()
	if v, err := bus.StoreGet(ctx, "missing"); err != nil || v != "null" {
		t.Fatalf("缺键应返回 null: %q %v", v, err)
	}
	if err := bus.StoreSet(ctx, "", "{}"); err == nil || !strings.Contains(err.Error(), "key 不能为空") {
		t.Fatalf("空键应报错: %v", err)
	}
	for k, v := range map[string]string{"user/b": "2", "user/a": "1", "sys/x": "3"} {
		if err := bus.StoreSet(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	if v, _ := bus.StoreGet(ctx, "user/a"); v != "1" {
		t.Fatalf("StoreGet 不对: %q", v)
	}
	if list, err := bus.StoreList(ctx, "user/"); err != nil || list != `["user/a","user/b"]` {
		t.Fatalf("StoreList 应按前缀排序: %s %v", list, err)
	}
	if err := bus.StoreDelete(ctx, "user/a"); err != nil {
		t.Fatal(err)
	}
	if err := bus.StoreDelete(ctx, "user/a"); err != nil {
		t.Fatalf("删不存在的键不该报错: %v", err)
	}
	if v, _ := bus.StoreGet(ctx, "user/a"); v != "null" {
		t.Fatalf("删后应返回 null: %q", v)
	}
}

// TestBusEffectsClose 守住清理栈:逆序执行、错误带 label、
// Close 幂等、Close 后登记立刻执行。
func TestBusEffectsClose(t *testing.T) {
	bus := pluginhost.NewBus(pluginhost.BusOptions{})
	var order []string
	for _, label := range []string{"first", "second"} {
		label := label
		if err := bus.Effect(label, func(context.Context) error {
			order = append(order, label)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := bus.Effect("bad", func(context.Context) error { return errors.New("清理炸了") }); err != nil {
		t.Fatal(err)
	}
	if err := bus.Effect("nil", nil); err == nil || !strings.Contains(err.Error(), "cleanup 不能为空") {
		t.Fatalf("nil cleanup 应报错: %v", err)
	}
	errs := bus.Close(context.Background())
	if fmt.Sprint(order) != "[second first]" {
		t.Fatalf("清理应逆序: %v", order)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), `effect "bad" 清理失败: 清理炸了`) {
		t.Fatalf("清理错误应带 label: %v", errs)
	}
	if errs := bus.Close(context.Background()); errs != nil {
		t.Fatalf("Close 应幂等: %v", errs)
	}
	ran := false
	bus.AddCleanup(func(context.Context) error { ran = true; return nil })
	if !ran {
		t.Fatal("Close 后登记的清理应立刻执行")
	}
}
