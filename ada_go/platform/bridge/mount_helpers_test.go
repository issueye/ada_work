package bridge_test

// 共享的测试挂载助手:按目录挂 TS 插件,用于组合注入/工具场景。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"sync"
	"testing"

	"github.com/issueye/ada_go_v2/platform/hostmod"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// hostModulesMounted 记录已补挂 host-modules 的 app:第四批起 bridge
// 不再兜底注册表,TS 插件装配要求 host.modules 服务在场;测试助手
// 自动补挂,等价于 preset enable 清单里的 host-modules。
var hostModulesMounted sync.Map // *kernaltest.App -> bool

// ensureHostModules 给 app 补挂一次 host-modules 插件(幂等)。
func ensureHostModules(t *testing.T, app *kernaltest.App) {
	t.Helper()
	if _, done := hostModulesMounted.LoadOrStore(app, true); done {
		return
	}
	f, err := app.Plugin(hostmod.Plugin(), contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 host-modules 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("host-modules 未就绪: %v", err)
	}
}

// mountInto 从源码目录读清单并挂载(Go/TS 都走同一个 loader)。
func mountInto(t *testing.T, app *kernaltest.App, dir string, cfg map[string]any) {
	t.Helper()
	ensureHostModules(t, app)
	manifest, err := plugin.Load(dir)
	if err != nil {
		t.Fatalf("读取 %s 清单失败: %v", dir, err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatalf("构造 %s 失败: %v", dir, err)
	}
	f, err := app.Plugin(p, contract.NewConfig(cfg))
	if err != nil {
		t.Fatalf("挂载 %s 失败: %v", dir, err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("%s 未就绪: %v", dir, err)
	}
}

// mountPlugin 是 app.Plugin 的测试包装:先补挂 host-modules 再挂载,
// 与 preset enable 清单包含 host-modules 的生产装配一致。
func mountPlugin(t *testing.T, app *kernaltest.App, p contract.Plugin, cfg contract.Config) (contract.Fiber, error) {
	t.Helper()
	ensureHostModules(t, app)
	return app.Plugin(p, cfg)
}
