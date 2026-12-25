package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeManifest 在 dir 下写一份最小 plugin.json。
func writeManifest(t *testing.T, dir, id string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"id":"` + id + `","name":"` + id + `","version":"0.1.0","kind":"ts","entry":"plugin.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestDiagnoseMisplacedWorkspacePlugins 是真机事故的复刻:插件建到
// 工作区根 plugins/ued-rule-check,项目层 .ada/plugins/ 里没有它,
// 诊断必须点名路径、原因与应搬到的具体目标。
func TestDiagnoseMisplacedWorkspacePlugins(t *testing.T) {
	ws := t.TempDir()
	writeManifest(t, filepath.Join(ws, "plugins", "ued-rule-check"), "ued-rule-check")
	writeManifest(t, filepath.Join(ws, ".ada", "plugins", "good-one"), "good-one")
	dirs := []ScopedDir{
		{Scope: ScopeGlobal, Dir: filepath.Join(t.TempDir(), ".ada", "plugins")},
		{Scope: ScopeWorkspace, Dir: filepath.Join(ws, ".ada", "plugins")},
		{Scope: ScopePrivate, Dir: filepath.Join(t.TempDir(), "plugins")},
	}
	got := DiagnoseMisplaced(ws, dirs)
	if len(got) != 1 {
		t.Fatalf("应只报误放的一个,得到 %+v", got)
	}
	m := got[0]
	if m.ID != "ued-rule-check" {
		t.Fatalf("id 不对: %+v", m)
	}
	wantSuggest := filepath.Join(ws, ".ada", "plugins", "ued-rule-check")
	if m.Suggest != wantSuggest {
		t.Fatalf("建议目标应为 %s,得到 %s", wantSuggest, m.Suggest)
	}
	text := m.Text()
	for _, want := range []string{"ued-rule-check", filepath.Join(ws, "plugins", "ued-rule-check"), wantSuggest, "重启"} {
		if !strings.Contains(text, want) {
			t.Fatalf("诊断文案缺少 %q:\n%s", want, text)
		}
	}
}

// TestDiagnoseMisplacedVariants 覆盖 .ada 非标准位置、工作区根直建、
// 分类孙目录,以及「某层恰好是 <ws>/plugins 时不误报」。
func TestDiagnoseMisplacedVariants(t *testing.T) {
	ws := t.TempDir()
	writeManifest(t, filepath.Join(ws, ".ada", "stray-one"), "stray-one")
	writeManifest(t, filepath.Join(ws, ".ada", "plugin", "stray-two"), "stray-two")
	writeManifest(t, filepath.Join(ws, "root-one"), "root-one")
	writeManifest(t, filepath.Join(ws, "plugins", "tool", "cat-one"), "cat-one")
	// 技能目录里的 plugin.json 不按误放论(标准位置,不是插件层)。
	writeManifest(t, filepath.Join(ws, ".ada", "skills", "some-skill"), "some-skill")
	dirs := []ScopedDir{{Scope: ScopeWorkspace, Dir: filepath.Join(ws, ".ada", "plugins")}}
	got := DiagnoseMisplaced(ws, dirs)
	ids := map[string]bool{}
	for _, m := range got {
		ids[m.ID] = true
	}
	for _, want := range []string{"stray-one", "stray-two", "root-one", "cat-one"} {
		if !ids[want] {
			t.Fatalf("漏报 %s,得到 %+v", want, got)
		}
	}
	if ids["some-skill"] {
		t.Fatalf("技能目录不该被报: %+v", got)
	}

	// private 层恰好落在 <ws>/plugins(测试与个别部署的形态):
	// 那里是合法落点,不许误报。
	ws2 := t.TempDir()
	writeManifest(t, filepath.Join(ws2, "plugins", "fine-one"), "fine-one")
	dirs2 := []ScopedDir{
		{Scope: ScopeWorkspace, Dir: filepath.Join(ws2, ".ada", "plugins")},
		{Scope: ScopePrivate, Dir: filepath.Join(ws2, "plugins")},
	}
	if got := DiagnoseMisplaced(ws2, dirs2); len(got) != 0 {
		t.Fatalf("在扫描层内不该报: %+v", got)
	}
}

// TestPlacementDepthSemantics 守住与 LoadDir 对齐的深度口径:
// 层目录自身/直接子目录必发现;分类孙目录仅当直接子目录都无清单时发现。
func TestPlacementDepthSemantics(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plugins")
	writeManifest(t, filepath.Join(root, "tool", "deep-one"), "deep-one")
	dirs := []ScopedDir{{Scope: ScopePrivate, Dir: root}}
	if scope, ok := Placement(filepath.Join(root, "tool", "deep-one"), dirs); !ok || scope != ScopePrivate {
		t.Fatalf("分类孙目录应被发现: %v %v", scope, ok)
	}
	if _, ok := Placement(root, dirs); !ok {
		t.Fatal("层目录自身应算在层内")
	}
	// 直接子目录出现清单后,LoadDir 不再下探,孙目录不再被发现。
	writeManifest(t, filepath.Join(root, "top-one"), "top-one")
	if _, ok := Placement(filepath.Join(root, "top-one"), dirs); !ok {
		t.Fatal("直接子目录应被发现")
	}
	if _, ok := Placement(filepath.Join(root, "tool", "deep-one"), dirs); ok {
		t.Fatal("直接子目录有清单时孙目录不被 LoadDir 发现,判定必须一致")
	}
	if _, ok := Placement(filepath.Join(root, "tool", "deep-one", "inner"), dirs); ok {
		t.Fatal("三层深不该被发现")
	}
	if _, ok := Placement(filepath.Join(t.TempDir(), "elsewhere"), dirs); ok {
		t.Fatal("层外目录不该被发现")
	}
}

// TestDiagnoseMisplacedFullstackExample 用 examples/fullstack-check
// 模拟误放到临时工作区 plugins/ 根,验证诊断文案(批 F 验收口径)。
func TestDiagnoseMisplacedFullstackExample(t *testing.T) {
	src := filepath.Join("..", "..", "examples", "fullstack-check")
	ws := t.TempDir()
	dst := filepath.Join(ws, "plugins", "fullstack-check")
	if err := os.MkdirAll(filepath.Join(dst, "ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"plugin.json", "plugin.ts", filepath.Join("ui", "FullstackCheckPanel.tsx")} {
		data, err := os.ReadFile(filepath.Join(src, rel))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, rel), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dirs := []ScopedDir{{Scope: ScopeWorkspace, Dir: filepath.Join(ws, ".ada", "plugins")}}
	got := DiagnoseMisplaced(ws, dirs)
	if len(got) != 1 || got[0].ID != "fullstack-check" {
		t.Fatalf("应诊断出 fullstack-check 误放,得到 %+v", got)
	}
	t.Log("诊断文案示例: " + got[0].Text())
}
