package hostcaps

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamcontrol "github.com/issueye/ada_go_v2/plugins/seam/control"
)

func TestGroupPluginTools(t *testing.T) {
	details := []seamcontrol.CapTool{
		{Name: "read_file", Source: "text-helper"},
		{Name: "write_file", Source: "text-helper"},
		{Name: "bot_task_list", Source: "bot-task-helper"},
		{Name: "internal", Source: ""},
		{Name: "another", Source: "core/agent-loop"},
	}
	got := groupPluginTools(details)
	want := map[string][]string{
		"text-helper":     {"read_file", "write_file"},
		"bot-task-helper": {"bot_task_list"},
		"core/agent-loop": {"another"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("工具归属应按 source 分组: got=%v want=%v", got, want)
	}
	if _, ok := got[""]; ok {
		t.Fatal("没有 source 的工具不应归到任何插件")
	}
}

func TestReadPluginReadme(t *testing.T) {
	dir := t.TempDir()
	if got := readPluginReadme(dir); got != "" {
		t.Fatalf("没有 README.md 时应返回空串,得到 %q", got)
	}
	want := "# 示例插件\n\n说明内容。\n"
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readPluginReadme(dir); got != strings.TrimSpace(want) {
		t.Fatalf("应读出 README.md 正文: got=%q want=%q", got, strings.TrimSpace(want))
	}
}

// 已启用但未挂载的 on-demand 插件要出现在 hello 插件明细里(待激活
// 不是不存在);disabled 的不出现。
func TestCollectIncludesDeferredPlugins(t *testing.T) {
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	if _, err := app.Plugin(contract.Func("core", func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		return nil, nil
	}), contract.NewConfig(nil)); err != nil {
		t.Fatalf("挂载 core 失败: %v", err)
	}
	manifests := []*plugin.Manifest{
		{ID: "core", Version: "0.1.0", Kind: "go"},
		{ID: "lazy-tool", Name: "懒工具", Version: "0.2.0", Kind: "ts", Activation: "on-demand"},
		{ID: "off-tool", Version: "0.1.0", Kind: "ts", Activation: "on-demand", Disabled: true},
	}
	caps := Collect(context.Background(), app, manifests...)
	seen := map[string]bool{}
	for _, id := range caps.Plugins {
		seen[id] = true
	}
	if !seen["core"] || !seen["lazy-tool"] {
		t.Fatalf("hello 应含已挂载与待激活插件: %v", caps.Plugins)
	}
	if seen["off-tool"] {
		t.Fatalf("disabled 插件不应出现在 hello: %v", caps.Plugins)
	}
	for _, d := range caps.PluginDetails {
		if d.ID == "lazy-tool" && (d.Version != "0.2.0" || len(d.Tools) != 0) {
			t.Fatalf("待激活插件明细应带版本且工具为空: %+v", d)
		}
	}
}
