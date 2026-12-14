package bridge_test

// 记忆文件的路径来自宿主注入(家目录里的绝对路径):Windows 上是 E:\...\memory.json。
// memory-helper 不能再给它加 /workspace 前缀,否则会拼出带反斜杠的虚拟路径,
// 被 fs-local 判成非法,记忆工具整组失效(autoRecall 也会一直跳过)。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestMemoryHelperAcceptsHostAbsolutePath(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	memFile := filepath.Join(dataDir, "memory.json")

	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	mountBuiltin(t, app, "seam-fs", nil)
	// 与桌面宿主一致:家目录的 data/ 同时进读、写白名单。
	mountBuiltin(t, app, "fs-local", map[string]any{
		"workspace":  ws,
		"readRoots":  []string{dataDir},
		"writeRoots": []string{dataDir},
	})

	manifest, err := plugin.Load("../../plugins/tool/memory-helper")
	if err != nil {
		t.Fatalf("读取 memory-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 memory-helper 失败: %v", err)
	}
	f, err := app.Plugin(p, kernel.NewConfig(map[string]any{"path": memFile, "autoRecall": true}))
	if err != nil {
		t.Fatalf("挂载 memory-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("memory-helper 未就绪: %v", err)
	}

	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	reg := raw.(*tools.Registry)
	call := func(name string, args map[string]any) tools.Result {
		t.Helper()
		data, _ := json.Marshal(args)
		res, ierr := reg.Invoke(context.Background(), tools.CallInfo{Name: name, Args: data})
		if ierr != nil {
			t.Fatalf("%s 调用失败: %v", name, ierr)
		}
		return res
	}

	if res := call("memory_write", map[string]any{
		"text": "用户偏好中文回答", "scope": "user", "importance": 3,
	}); res.Status != tools.StatusOK {
		t.Fatalf("写入记忆失败(路径应被当成宿主绝对路径): %+v", res)
	}
	if _, err := os.Stat(memFile); err != nil {
		t.Fatalf("记忆文件应写在注入的绝对路径上: %v", err)
	}
	if res := call("memory_list", map[string]any{}); res.Status != tools.StatusOK {
		t.Fatalf("列出记忆失败: %+v", res)
	}
	if res := call("memory_search", map[string]any{"query": "中文"}); res.Status != tools.StatusOK {
		t.Fatalf("搜索记忆失败: %+v", res)
	}
}
