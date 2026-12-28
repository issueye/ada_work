package plugins

// 停用的插件不该被装载,但目录要记下来(供运行期启用)。

import (
	"os"
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

func TestDisabledPluginSkippedAtLoad(t *testing.T) {
	a := &app.App{}
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	// 停用一个稍后会放进目录的插件。
	if _, err := a.SetPluginEnabled("skipme", false); err != nil {
		t.Fatal(err)
	}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建宿主: %v", err)
	}
	t.Cleanup(h.Stop)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{
  "id": "skipme", "version": "0.1.0", "kind": "ui",
  "ui": {"apiVersion": 2, "dir": ".", "entry": "Skip", "components": ["Skip"],
         "slots": [{"slot": "panel.right", "component": "Skip"}], "capabilities": []}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Skip.tsx"),
		[]byte("import { Text } from \"mygo/ui\";\nexport default function Skip() { return <Text>x</Text>; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	id, err := h.LoadDir(dir)
	if err != nil {
		t.Fatalf("停用不该报错(那是用户选择): %v", err)
	}
	if id != "" {
		t.Fatalf("停用的插件不该装载,得到 %q", id)
	}
	for _, p := range h.Plugins() {
		if p.ID == "skipme" {
			t.Fatal("停用的插件出现在已装载列表里")
		}
	}
	// 目录要记下来,否则「启用」无从重新装载。
	if got, ok := h.PluginDir("skipme"); !ok || got != dir {
		t.Fatalf("应记住来源目录以供启用: ok=%v dir=%q", ok, got)
	}
	// 顺序与界面一致:先写配置(意图),再让宿主重新装载。
	// 只调 SetEnabled 而不改配置会被跳过——装载路径会再查一次。
	if _, err := a.SetPluginEnabled("skipme", true); err != nil {
		t.Fatal(err)
	}
	if err := h.SetEnabled("skipme", true); err != nil {
		t.Fatalf("启用失败: %v", err)
	}
	found := false
	for _, p := range h.Plugins() {
		if p.ID == "skipme" {
			found = true
		}
	}
	if !found {
		t.Fatal("启用后应装载上")
	}
}

// TestEnableDisabledPluginWithQueuedDispatch 复现真实窗口的异步调度：用户点启用时，
// 状态写入与宿主重载在同一帧连续发生，不能等下一帧才更新停用表，否则重载仍按停用跳过，
// 随后状态又变为启用，插件既没运行也不再出现在停用行里。
func TestEnableDisabledPluginWithQueuedDispatch(t *testing.T) {
	a := &app.App{}
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	var queued []func()
	a.SetDispatch(func(fn func()) { queued = append(queued, fn) })
	if _, err := a.SetPluginEnabled("skipme", false); err != nil {
		t.Fatal(err)
	}
	// 被复现的异步竞态只在 App 的启停状态派发上；宿主内部请求保持即时执行。
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建宿主: %v", err)
	}
	t.Cleanup(h.Stop)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{
  "id": "skipme", "name": "跳过测试", "version": "0.1.0", "kind": "ui", "caps": ["ui"],
  "ui": {"apiVersion": 2, "dir": ".", "entry": "Skip", "components": ["Skip"],
         "slots": [{"slot": "panel.right", "component": "Skip"}], "capabilities": []}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Skip.tsx"),
		[]byte("import { Text } from \"mygo/ui\";\nexport default function Skip() { return <Text>x</Text>; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if id, err := h.LoadDir(dir); err != nil || id != "" {
		t.Fatalf("停用插件应被跳过并记住来源: id=%q err=%v", id, err)
	}

	// 与 UI 点击完全相同：先写启用意图，不等队列排空，立刻让宿主重载。
	if changed, err := a.SetPluginEnabled("skipme", true); err != nil || !changed {
		t.Fatalf("写启用意图失败: changed=%v err=%v", changed, err)
	} else if !a.PluginEnabled("skipme") {
		t.Fatal("写入后内存仍为停用，宿主会误跳过重载")
	}
	if err := h.SetEnabled("skipme", true); err != nil {
		t.Fatalf("启用失败: %v", err)
	}
	found := false
	for _, p := range h.Plugins() {
		if p.ID == "skipme" {
			found = true
		}
	}
	if !found {
		t.Fatalf("启用后未装载，且已不在停用表，列表中会消失: plugins=%v pending=%d", h.Plugins(), len(queued))
	}
}
