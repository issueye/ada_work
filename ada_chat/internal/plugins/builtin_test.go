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
	manifest := `{"id":"todo-panel","version":"0.1.0","kind":"ui","ui":{"apiVersion":2,"entry":"TodoCard"}}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "TodoCard.tsx"), []byte("import { Text } from \"mygo/ui\";\nexport default function TodoCard() { return <Text>x</Text>; }\n"), 0o644); err != nil {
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
	for _, retired := range []string{"task-helper", "workflow-helper"} {
		if loaded[retired] {
			t.Fatalf("%s 已退役，不应再随桌面内置插件装载: %v", retired, loaded)
		}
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

func builtinLoaded(h *Host, id string) bool {
	for _, p := range h.Plugins() {
		if p.ID == id {
			return true
		}
	}
	return false
}

// TestDisabledBuiltinPetBuddySkippedAndReenabled 守住回归：pet-buddy 是内置 UI，
// 不能绕过 DisabledPlugins。停用应立即卸载、重启后不得装载，并且点启用后
// 能以 builtin 信任来源立即重新装载（而不是走需要签名的 LoadDir）。
func TestDisabledBuiltinPetBuddySkippedAndReenabled(t *testing.T) {
	if builtinRoot() == "" {
		t.Skip("找不到内置插件根")
	}
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	a := &app.App{}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	if !builtinLoaded(h, "pet-buddy") {
		t.Fatal("初始应装载 pet-buddy")
	}
	if changed, err := a.SetPluginEnabled("pet-buddy", false); err != nil || !changed {
		t.Fatalf("停用写盘失败: changed=%v err=%v", changed, err)
	}
	if err := h.SetEnabled("pet-buddy", false); err != nil {
		t.Fatalf("内置 pet-buddy 运行期停用失败: %v", err)
	}
	if builtinLoaded(h, "pet-buddy") {
		t.Fatal("停用后 pet-buddy 仍在装载列表")
	}
	h.Stop()

	// 模拟重启：停用意图必须被内置装载路径尊重，且记住目录供启用。
	h2, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("重启插件宿主: %v", err)
	}
	t.Cleanup(h2.Stop)
	if builtinLoaded(h2, "pet-buddy") {
		t.Fatal("停用后重启仍装载了 pet-buddy")
	}
	if _, ok := h2.PluginDir("pet-buddy"); !ok {
		t.Fatal("停用后应记住 pet-buddy 的目录供重新启用")
	}
	if changed, err := a.SetPluginEnabled("pet-buddy", true); err != nil || !changed {
		t.Fatalf("启用写盘失败: changed=%v err=%v", changed, err)
	}
	if err := h2.SetEnabled("pet-buddy", true); err != nil {
		t.Fatalf("重新启用 pet-buddy 失败: %v", err)
	}
	if !builtinLoaded(h2, "pet-buddy") {
		t.Fatal("启用后 pet-buddy 应立即重新装载")
	}
}

// TestOptionalUIInBuiltinRootRuntimeToggle 守住打包自动发现但未列入 builtinIDs 的纯 UI 插件：
// 它应作为普通磁盘插件装载，能停用卸载；重启时尊重停用配置记住来源，点击启用后立即重新装载。
func TestOptionalUIInBuiltinRootRuntimeToggle(t *testing.T) {
	pkgRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(pkgRoot, ".ada-base"), []byte("test package root"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(pkgRoot, "plugins")
	const id = "optional-weather"
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "id": "optional-weather", "name": "可选天气", "version": "0.1.0", "kind": "ui", "caps": ["ui"],
  "ui": {"apiVersion": 2, "dir": ".", "entry": "OptionalWeather", "components": ["OptionalWeather"],
         "slots": [{"slot": "composer.above.right", "component": "OptionalWeather"}], "capabilities": []}
}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "OptionalWeather.tsx"),
		[]byte("import { Text } from \"mygo/ui\";\nexport default function OptionalWeather() { return <Text>晴</Text>; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(builtinRootEnv, root)
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	loaded := func(h *Host) bool {
		for _, p := range h.Plugins() {
			if p.ID == id {
				return true
			}
		}
		return false
	}

	a := &app.App{}
	h, err := New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建宿主: %v", err)
	}
	t.Cleanup(h.Stop)
	if !loaded(h) {
		t.Fatal("打包根下未登记的纯 UI 插件应自动装载")
	}
	if changed, err := a.SetPluginEnabled(id, false); err != nil || !changed {
		t.Fatalf("停用写盘失败: changed=%v err=%v", changed, err)
	}
	if err := h.SetEnabled(id, false); err != nil {
		t.Fatalf("运行期停用失败: %v", err)
	}
	if loaded(h) {
		t.Fatal("停用后插件仍装载")
	}
	h.Stop()

	// 模拟重启：配置里仍停用，启动时应跳过但记住来源目录，随后点击启用立即可用。
	a2 := &app.App{Prefs: app.Prefs{DisabledPlugins: []string{id}}}
	h2, err := New(a2, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("重新创建宿主: %v", err)
	}
	t.Cleanup(h2.Stop)
	if loaded(h2) {
		t.Fatal("重启时不应装载用户已停用的可选 UI 插件")
	}
	if got, ok := h2.PluginDir(id); !ok || got != dir {
		t.Fatalf("停用时应记住来源目录供启用: ok=%v dir=%q", ok, got)
	}
	if changed, err := a2.SetPluginEnabled(id, true); err != nil || !changed {
		t.Fatalf("启用写盘失败: changed=%v err=%v", changed, err)
	}
	if err := h2.SetEnabled(id, true); err != nil {
		t.Fatalf("运行期启用失败: %v", err)
	}
	if !loaded(h2) {
		t.Fatal("点击启用后未装载可选 UI 插件")
	}
}

// 装载健康明示:期望按 builtinIDs(13),根为空时全部缺失且逐 id
// 有失败原因;pickBuiltinRoot 不误认同名空目录。
func TestBuiltinHealthMissingAndPickRoot(t *testing.T) {
	if ExpectedBuiltinCount() != 13 || len(builtinIDs) != 13 {
		t.Fatalf("builtinIDs 口径应为 13,实际 %d", len(builtinIDs))
	}
	empty := t.TempDir()
	if got := pickBuiltinRoot(empty); got != "" {
		t.Fatalf("空目录不应认作内置根: %s", got)
	}
	flat := t.TempDir()
	writeFakePlugin(t, filepath.Join(flat, "todo-panel"))
	if got := pickBuiltinRoot(empty, flat); got != flat {
		t.Fatalf("平铺根应被选中: %q want %q", got, flat)
	}
	t.Setenv(builtinRootEnv, empty)
	app.SetStatePath(filepath.Join(t.TempDir(), "state.json"))
	h, err := New(&app.App{}, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	health := h.BuiltinHealth()
	if health.Expected != 13 || len(health.Loaded) != 0 || len(health.Missing) != 13 {
		t.Fatalf("空根应全部缺失: %+v", health)
	}
	if health.Root != empty || health.Errors["todo-panel"] == "" {
		t.Fatalf("健康应带根与逐 id 原因: %+v", health)
	}
	var nilHost *Host
	if got := nilHost.BuiltinHealth(); got.Expected != 13 || len(got.Missing) != 13 {
		t.Fatalf("宿主未启动也应明示全缺失: %+v", got)
	}
}
