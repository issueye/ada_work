package agentloop_test

// 共享挂载助手:已改为 TS 的插件(system-prompt、compaction-basic)不在 Go
// 内置注册表里,需要按目录从源码装载。

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"sync"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// mountTSDir 从源码目录装载一个 TS 插件并等待就绪。
var hostModulesMounted sync.Map // *kernaltest.App -> bool

// ensureHostModules 补挂 host-modules:第四批起 bridge 不再兜底注册表,
// TS 插件装配要求 host.modules 服务在场(等价 preset enable 清单)。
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

func mountTSDir(t *testing.T, app *kernaltest.App, dir string, cfg map[string]any) {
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
		t.Fatalf("等待 %s 就绪失败: %v", dir, err)
	}
}

// mountSystemPrompt 从 ../system-prompt 目录装载 TS 版 system-prompt。
func mountSystemPrompt(t *testing.T, app *kernaltest.App, cfg map[string]any) {
	t.Helper()
	mountTSDir(t, app, "../system-prompt", cfg)
}

// mountCompactionBasic 从 ../compaction-basic 目录装载 TS 版 compaction-basic。
func mountCompactionBasic(t *testing.T, app *kernaltest.App, cfg map[string]any) {
	t.Helper()
	mountTSDir(t, app, "../compaction-basic", cfg)
}

// mountSessionStats 从 ../../tool/session-stats 目录装载 TS 版 session-stats。
func mountSessionStats(t *testing.T, app *kernaltest.App) {
	t.Helper()
	mountTSDir(t, app, "../../tool/session-stats", nil)
}
