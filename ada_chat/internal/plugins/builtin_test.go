package plugins

// 内置插件根的定位:源码仓库是「分类/id」两层,发布包是「id」一层平铺。
//
// 这个 bug 曾经漏到发布包里:测试都在源码树上跑,只看两层布局,于是打包后
// 一个内置面板也装不上,界面弹「adat: 插件 mcp-client 未装载」。测试必须两种
// 布局都覆盖,才不会只验证了自己所在的那种。

import (
	"os"
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

// writeFakePlugin 在 dir 下造一个最小可解析的 UI 插件目录。
func writeFakePlugin(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"todo-panel","version":"0.1.0","kind":"ui","ui":{"apiVersion":1,"entry":"TodoCard"}}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "TodoCard.aui"), []byte("<meta>\n{}\n</meta>\n<template><Text>x</Text></template>\n<script lang=\"ts\">\nexport default { setup(){ return {} } }\n</script>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestBuiltinDirFlatLayout 守住发布包的平铺布局(plugins/<id>/)。
func TestBuiltinDirFlatLayout(t *testing.T) {
	root := t.TempDir()
	writeFakePlugin(t, filepath.Join(root, "todo-panel"))

	dir, ok := builtinDir(root, "todo-panel")
	if !ok {
		t.Fatal("平铺布局 plugins/<id>/ 应能找到插件")
	}
	if dir != filepath.Join(root, "todo-panel") {
		t.Fatalf("应定位到 %s,得到 %s", filepath.Join(root, "todo-panel"), dir)
	}
}

// TestBuiltinDirCategorizedLayout 守住源码仓库的分类布局(plugins/<分类>/<id>/)。
func TestBuiltinDirCategorizedLayout(t *testing.T) {
	root := t.TempDir()
	writeFakePlugin(t, filepath.Join(root, "ui", "todo-panel"))

	dir, ok := builtinDir(root, "todo-panel")
	if !ok {
		t.Fatal("分类布局 plugins/<分类>/<id>/ 应能找到插件")
	}
	if dir != filepath.Join(root, "ui", "todo-panel") {
		t.Fatalf("应定位到 %s,得到 %s", filepath.Join(root, "ui", "todo-panel"), dir)
	}
}

// TestBuiltinDirMissing 找不到时返回 false,由调用方告警而不是谎报成功。
func TestBuiltinDirMissing(t *testing.T) {
	if _, ok := builtinDir(t.TempDir(), "nope"); ok {
		t.Fatal("不存在的插件不该被找到")
	}
	if _, ok := builtinDir("", "todo-panel"); ok {
		t.Fatal("空根不该找到任何插件")
	}
}

// TestBuiltinRootFromEnv 守住显式覆盖:发布包与测试都靠它把根指到别处。
func TestBuiltinRootFromEnv(t *testing.T) {
	root := t.TempDir()
	t.Setenv(builtinRootEnv, root)
	if got := builtinRoot(); got != root {
		t.Fatalf("%s 应生效: want %s, got %s", builtinRootEnv, root, got)
	}
	// 指向不存在的目录时不能原样返回,否则后续每次都白找一轮。
	t.Setenv(builtinRootEnv, filepath.Join(root, "nope"))
	if got := builtinRoot(); got == filepath.Join(root, "nope") {
		t.Fatal("不存在的路径不该被当成内置插件根")
	}
}

// TestBuiltinPluginsActuallyLoad 是真装载:不只是找到目录,而是进到运行时里。
//
// 这条守的正是用户看到的故障——目录找到了但装载失败时,界面上点「MCP 服务器」
// 会弹「adat: 插件 mcp-client 未装载」。定位与装载必须一起验。
//
// 它跑在 builtinRoot() 解析出的根上:源码树是 ada_go/plugins,设置了
// ADA_CHAT_BUILTIN_PLUGINS 时就是发布包——两种形态都覆盖。
func TestBuiltinPluginsActuallyLoad(t *testing.T) {
	root := builtinRoot()
	if root == "" {
		t.Skip("找不到内置插件根(单模块检出);内置换载无从验证")
	}
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	a := &app.App{}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)

	loaded := map[string]bool{}
	for _, p := range h.Plugins() {
		loaded[p.ID] = true
	}
	for _, id := range builtinIDs {
		if !loaded[id] {
			t.Fatalf("%s 没有装载(根=%s,已装载=%v)", id, root, loaded)
		}
	}
	if loaded["task-helper"] {
		t.Fatalf("task-helper 已退役，不应再随桌面内置插件装载: %v", loaded)
	}
	// MCP 客户端与定时任务现在是 page.main 整页:逐个占用、校验归属再释放,
	// 能打开才说明插件真的在运行时里、槽位也装配正确。
	for _, id := range []string{mcpPluginID, schedulePluginID} {
		if !h.OpenPage(id) {
			t.Fatalf("%s 无法打开 page.main", id)
		}
		if got := h.PageOwner(); got != id {
			t.Fatalf("page.main 应归 %s,实际 %q", id, got)
		}
		h.ClosePage()
	}
}
