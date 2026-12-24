package bridge_test

import (
	"context"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// mountTextHelper 挂载 text-helper + fs-local;allowHost 对应权限档位里的
// 「完全权限」开关,决定工作区外的绝对路径能不能读。
func mountTextHelper(t *testing.T, workspace string, allowHost bool) *tools.Registry {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "seam-fs", nil)
	mountBuiltin(t, app, "fs-local", map[string]any{"workspace": workspace, "allowHost": allowHost})

	manifest, err := plugin.Load("../../plugins/tool/text-helper")
	if err != nil {
		t.Fatalf("读取 text-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 text-helper 失败: %v", err)
	}
	mount(t, app, p)

	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	return raw.(*tools.Registry)
}

// TestTextHelperHostAbsolutePath 守住绝对路径的两种结局:
// 工作区外默认明确拒绝(不是底层 CreateFile 报错);完全权限下可读。
func TestTextHelperHostAbsolutePath(t *testing.T) {
	ws := t.TempDir()
	inside := filepath.Join(ws, "inside.txt")
	if err := os.WriteFile(inside, []byte("inside!"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside!"), 0o644); err != nil {
		t.Fatal(err)
	}

	closed := mountTextHelper(t, ws, false)
	res := callTool(t, closed, "read_file", map[string]any{"path": outside})
	if res.Status == tools.StatusOK {
		t.Fatalf("工作区外默认应拒绝: %+v", res)
	}
	if !strings.Contains(res.Content[0].Text, "不在工作区内") {
		t.Fatalf("拒绝原因应说明工作区边界,实际: %s", res.Content[0].Text)
	}

	open := mountTextHelper(t, ws, true)
	res = callTool(t, open, "read_file", map[string]any{"path": outside})
	if res.Status != tools.StatusOK || !strings.Contains(res.Content[0].Text, "outside!") {
		t.Fatalf("完全权限下应读回根外文件: %+v", res)
	}

	// 工作区内的绝对路径两种配置都可读;相对路径仍按工作区解析。
	for _, reg := range []*tools.Registry{closed, open} {
		res = callTool(t, reg, "read_file", map[string]any{"path": inside})
		if res.Status != tools.StatusOK || !strings.Contains(res.Content[0].Text, "inside!") {
			t.Fatalf("工作区内绝对路径应可读: %+v", res)
		}
	}
	res = callTool(t, closed, "read_file", map[string]any{"path": "inside.txt"})
	if res.Status != tools.StatusOK || !strings.Contains(res.Content[0].Text, "inside!") {
		t.Fatalf("相对路径应可读: %+v", res)
	}
}
