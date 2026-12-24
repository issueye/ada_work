package kernaltest

import (
	"context"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
)

// NewApp 创建内核实例并注册 t.Cleanup 回收,替代各测试文件里
// kernaltest.New + t.Cleanup(Stop) 的两行样板。
func NewApp(t testing.TB, opts Options) *App {
	t.Helper()
	app := New(opts)
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	return app
}

// Mount 挂载一个插件(不等待就绪),失败直接 Fatal。
// 需要等依赖满足/进入 active 的场景用 MountReady;bridge 测试
// 需先补挂 host-modules,走该包自己的 mountPlugin 包装。
func Mount(t testing.TB, app *App, p contract.Plugin, cfg map[string]any) contract.Fiber {
	t.Helper()
	return MountConfig(t, app, p, contract.NewConfig(cfg))
}

// MountConfig 同 Mount,配置已是 contract.Config 时用。
func MountConfig(t testing.TB, app *App, p contract.Plugin, cfg contract.Config) contract.Fiber {
	t.Helper()
	f, err := app.Plugin(p, cfg)
	if err != nil {
		t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
	}
	return f
}

// MountReady 挂载并等待就绪,任一阶段失败直接 Fatal。
func MountReady(t testing.TB, ctx context.Context, app *App, p contract.Plugin, cfg map[string]any) contract.Fiber {
	t.Helper()
	f := Mount(t, app, p, cfg)
	if err := f.Ready(ctx); err != nil {
		t.Fatalf("%s 未就绪: %v", p.Name(), err)
	}
	return f
}

// MountAll 以空配置依次挂载多个插件(不等待就绪)。
func MountAll(t testing.TB, app *App, plugins ...contract.Plugin) {
	t.Helper()
	for _, p := range plugins {
		Mount(t, app, p, nil)
	}
}

// MountByID 从注册表(builtins.Plugins() 形态)按 id 构造并挂载。
func MountByID(t testing.TB, app *App, registry map[string]func() contract.Plugin, id string, cfg map[string]any) contract.Fiber {
	t.Helper()
	mk := registry[id]
	if mk == nil {
		t.Fatalf("内置插件缺失: %s", id)
	}
	return Mount(t, app, mk(), cfg)
}

// MountByIDReady 同 MountByID,并等待就绪。
func MountByIDReady(t testing.TB, ctx context.Context, app *App, registry map[string]func() contract.Plugin, id string, cfg map[string]any) contract.Fiber {
	t.Helper()
	mk := registry[id]
	if mk == nil {
		t.Fatalf("内置插件缺失: %s", id)
	}
	return MountReady(t, ctx, app, mk(), cfg)
}

// Service 类型化取服务,失败直接 Fatal,替代
// contract.Service + if err 三行样板。
func Service[T any](t testing.TB, app *App, name string) T {
	t.Helper()
	v, err := contract.Service[T](app.Root(), name)
	if err != nil {
		t.Fatalf("取服务 %s 失败: %v", name, err)
	}
	return v
}

// NoErr 断言 err 为 nil,替代 if err != nil { t.Fatal(err) } 样板。
func NoErr(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
