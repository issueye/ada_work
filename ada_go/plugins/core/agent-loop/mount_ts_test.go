package agentloop_test

// 共享挂载助手:system-prompt 已改为 TS 插件,不再在 Go 内置注册表里,
// 需要按目录从源码装载。

import (
	"context"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// mountSystemPrompt 从 ../system-prompt 目录装载 TS 版 system-prompt。
func mountSystemPrompt(t *testing.T, app *kernel.App, cfg map[string]any) {
	t.Helper()
	manifest, err := plugin.Load("../system-prompt")
	if err != nil {
		t.Fatalf("读取 system-prompt 清单失败: %v", err)
	}
	p, err := loader.Lookup(loader.Options{Go: builtins.Plugins()})(manifest)
	if err != nil {
		t.Fatalf("构造 system-prompt 失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(cfg))
	if err != nil {
		t.Fatalf("挂载 system-prompt 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("等待 system-prompt 就绪失败: %v", err)
	}
}
