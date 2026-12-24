package computer_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"image"
	"testing"

	seamcomputer "github.com/issueye/ada_go_v2/plugins/seam/computer"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

type fakeScreen struct {
	calls []string
}

func (f *fakeScreen) Monitors(context.Context) ([]seamcomputer.Monitor, error) {
	f.calls = append(f.calls, "monitors")
	return nil, nil
}

func (f *fakeScreen) Capture(context.Context, seamcomputer.Request) (seamcomputer.Capture, error) {
	f.calls = append(f.calls, "capture")
	return seamcomputer.Capture{}, nil
}

// tag 返回一个装饰器:在调用前后各记一笔,用来观察装饰顺序。
func tag(screen seamcomputer.Screen, f *fakeScreen, name string) seamcomputer.Screen {
	return &tagged{Screen: screen, f: f, name: name}
}

type tagged struct {
	seamcomputer.Screen
	f    *fakeScreen
	name string
}

func (t *tagged) Capture(ctx context.Context, req seamcomputer.Request) (seamcomputer.Capture, error) {
	t.f.calls = append(t.f.calls, "before:"+t.name)
	c, err := t.Screen.Capture(ctx, req)
	t.f.calls = append(t.f.calls, "after:"+t.name)
	return c, err
}

// 1. 底座校验:nil 拒绝、重复安装拒绝、未安装时 Get 返回 EUNIMPLEMENTED。
func TestChainInstall(t *testing.T) {
	chain := seamcomputer.NewChain()
	if _, err := chain.Install(nil); err == nil {
		t.Fatalf("nil 底座应被拒绝")
	}
	if _, err := chain.Get(); !seamerr.Is(err, seamerr.ErrUnimplemented) {
		t.Fatalf("未安装底座时应返回 EUNIMPLEMENTED,实际 %v", err)
	}
	dispose, err := chain.Install(&fakeScreen{})
	if err != nil {
		t.Fatalf("安装底座失败: %v", err)
	}
	if _, err := chain.Install(&fakeScreen{}); err == nil {
		t.Fatalf("重复安装应被拒绝")
	}
	if err := dispose(context.Background()); err != nil {
		t.Fatalf("卸载底座失败: %v", err)
	}
	if _, err := chain.Get(); !seamerr.Is(err, seamerr.ErrUnimplemented) {
		t.Fatalf("卸载后 Get 应返回 EUNIMPLEMENTED,实际 %v", err)
	}
}

// 2. 装饰顺序:priority 高者在外层;卸载装饰器后链恢复。
func TestChainDecorateOrder(t *testing.T) {
	fake := &fakeScreen{}
	chain := seamcomputer.NewChain()
	if _, err := chain.Install(fake); err != nil {
		t.Fatalf("安装底座失败: %v", err)
	}
	if _, err := chain.Decorate(nil, 10); err == nil {
		t.Fatalf("nil 装饰器应被拒绝")
	}
	inner, err := chain.Decorate(func(s seamcomputer.Screen) seamcomputer.Screen { return tag(s, fake, "inner") }, 10)
	if err != nil {
		t.Fatalf("注册内层装饰器失败: %v", err)
	}
	if _, err := chain.Decorate(func(s seamcomputer.Screen) seamcomputer.Screen { return tag(s, fake, "outer") }, 100); err != nil {
		t.Fatalf("注册外层装饰器失败: %v", err)
	}
	if got, want := chain.Applied(), []int{100, 10}; got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("Applied = %v,期望 %v", got, want)
	}
	screen, err := chain.Get()
	if err != nil {
		t.Fatalf("取链失败: %v", err)
	}
	if _, err := screen.Capture(context.Background(), seamcomputer.Request{}); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	want := []string{"before:outer", "before:inner", "capture", "after:inner", "after:outer"}
	for i := range want {
		if fake.calls[i] != want[i] {
			t.Fatalf("调用顺序 = %v,期望 %v", fake.calls, want)
		}
	}
	if err := inner(context.Background()); err != nil {
		t.Fatalf("卸载装饰器失败: %v", err)
	}
	if got := chain.Applied(); len(got) != 1 || got[0] != 100 {
		t.Fatalf("卸载后 Applied = %v,期望 [100]", got)
	}
}

// 3. WithCall / CallFrom:带上工具身份;空 id、nil ctx 不写入。
func TestWithCall(t *testing.T) {
	ctx := seamcomputer.WithCall(context.Background(), "call-1", "computer_screenshot")
	id, name, ok := seamcomputer.CallFrom(ctx)
	if !ok || id != "call-1" || name != "computer_screenshot" {
		t.Fatalf("CallFrom = (%q, %q, %v)", id, name, ok)
	}
	if _, _, ok := seamcomputer.CallFrom(seamcomputer.WithCall(context.Background(), "", "x")); ok {
		t.Fatalf("空 callID 不应写入")
	}
	if _, _, ok := seamcomputer.CallFrom(context.Background()); ok {
		t.Fatalf("没有调用身份时应返回 false")
	}
	// 用变量而不是 nil 字面量,避免 staticcheck 的「不要传 nil Context」误报;
	// 这里要验证的正是实现自己的兜底路径。
	var nilCtx context.Context
	if _, _, ok := seamcomputer.CallFrom(nilCtx); ok {
		t.Fatalf("nil ctx 不应 panic")
	}
	if seamcomputer.WithCall(nilCtx, "call-2", "x") != nil {
		t.Fatalf("nil ctx 应原样返回")
	}
}

// 4. 错误码与区域换算。
func TestErrorsAndRegion(t *testing.T) {
	if err := seamcomputer.Denied("approval", "被拒绝"); !seamerr.Is(err, seamerr.ErrDenied) {
		t.Fatalf("Denied 应带 EDENIED,实际 %v", err)
	}
	if err := seamcomputer.Invalid("非法"); !seamerr.Is(err, seamerr.ErrInvalid) {
		t.Fatalf("Invalid 应带 EINVALID,实际 %v", err)
	}
	mon := seamcomputer.Monitor{Index: 1, Bounds: image.Rect(-1920, 0, 0, 1080), Scale: 1}
	got := seamcomputer.Region{X: 10, Y: 20, Width: 300, Height: 400}.Rect(mon)
	if got != image.Rect(-1910, 20, -1610, 420) {
		t.Fatalf("Region.Rect = %v", got)
	}
	if mon.Width() != 1920 || mon.Height() != 1080 {
		t.Fatalf("显示器尺寸 = %d×%d", mon.Width(), mon.Height())
	}
}

// 5. seam 插件在内核里提供 computer 服务。
func TestPluginProvidesService(t *testing.T) {
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if _, err := app.Plugin(seamcomputer.Plugin(), contract.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 seam/computer 失败: %v", err)
	}
	chain, err := contract.Service[*seamcomputer.Chain](app.Root(), "computer")
	if err != nil {
		t.Fatalf("取 computer 服务失败: %v", err)
	}
	if _, err := chain.Get(); !seamerr.Is(err, seamerr.ErrUnimplemented) {
		t.Fatalf("没有 provider 时 Get 应返回 EUNIMPLEMENTED,实际 %v", err)
	}
}
