package bridge_test

// 共享的测试挂载助手:按目录挂 TS 插件,用于组合注入/工具场景。

import (
	"context"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// mountInto 从源码目录读清单并挂载(Go/TS 都走同一个 loader)。
func mountInto(t *testing.T, app *kernel.App, dir string, cfg map[string]any) {
	t.Helper()
	manifest, err := plugin.Load(dir)
	if err != nil {
		t.Fatalf("读取 %s 清单失败: %v", dir, err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatalf("构造 %s 失败: %v", dir, err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(cfg))
	if err != nil {
		t.Fatalf("挂载 %s 失败: %v", dir, err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("%s 未就绪: %v", dir, err)
	}
}
