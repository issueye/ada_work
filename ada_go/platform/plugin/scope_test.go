package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writePlugin 在 root/<id>/ 写一份最小 ts 插件清单,返回 root。
func writePlugin(t *testing.T, root, id, version string) string {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	man := `{"id":"` + id + `","version":"` + version + `","kind":"ts","entry":"plugin.ts"}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(man), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte("export function apply() {}"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// TestMergeScopedConflictMatrix 守住四层冲突矩阵与影子规则:
// 机器人(private) > 编排(shared) > 全局(global);项目(workspace)
// 只能新增,影子任何高信任层都被拒;内置永不被覆盖。
func TestMergeScopedConflictMatrix(t *testing.T) {
	scopes := []Scope{ScopeGlobal, ScopeShared, ScopeWorkspace, ScopePrivate}
	// want[现任][挑战者] = 挑战者是否胜出。
	want := map[Scope]map[Scope]bool{
		ScopeGlobal:    {ScopeGlobal: false, ScopeShared: true, ScopeWorkspace: false, ScopePrivate: true},
		ScopeShared:    {ScopeGlobal: false, ScopeShared: false, ScopeWorkspace: false, ScopePrivate: true},
		ScopeWorkspace: {ScopeGlobal: true, ScopeShared: true, ScopeWorkspace: false, ScopePrivate: true},
		ScopePrivate:   {ScopeGlobal: false, ScopeShared: false, ScopeWorkspace: false, ScopePrivate: false},
	}
	for _, current := range scopes {
		for _, challenger := range scopes {
			t.Run(string(current)+"-vs-"+string(challenger), func(t *testing.T) {
				base := t.TempDir()
				curDir := writePlugin(t, filepath.Join(base, "cur"), "dup", "1.0.0")
				chDir := writePlugin(t, filepath.Join(base, "ch"), "dup", "2.0.0")
				manifests := []*Manifest{}
				conflicts := MergeScoped(&manifests, []ScopedDir{
					{Scope: current, Dir: curDir},
					{Scope: challenger, Dir: chDir},
				}, nil)
				if len(manifests) != 1 {
					t.Fatalf("同 id 应只保留一份, got %d", len(manifests))
				}
				if len(conflicts) != 1 {
					t.Fatalf("冲突必须显式记录一份, got %+v", conflicts)
				}
				win := manifests[0].Version == "2.0.0"
				if win != want[current][challenger] {
					t.Fatalf("现任 %s 挑战者 %s: 挑战者胜出=%v, 期望 %v(保留版本 %s, 冲突 %+v)",
						current, challenger, win, want[current][challenger], manifests[0].Version, conflicts[0])
				}
				keptScope, ok := SourceScope(manifests[0])
				if !ok {
					t.Fatal("胜出清单应登记来源等级")
				}
				expectScope := current
				if win {
					expectScope = challenger
				}
				if keptScope != expectScope || conflicts[0].KeptScope != expectScope {
					t.Fatalf("来源等级不对: 登记 %s 冲突保留 %s 期望 %s", keptScope, conflicts[0].KeptScope, expectScope)
				}
			})
		}
	}
}

// TestMergeScopedBuiltinNeverShadowed:内置同 id 被任何外部层影子都被拒并报告。
func TestMergeScopedBuiltinNeverShadowed(t *testing.T) {
	for _, scope := range []Scope{ScopeGlobal, ScopeShared, ScopeWorkspace, ScopePrivate} {
		dir := writePlugin(t, t.TempDir(), "core-x", "9.9.9")
		builtin := &Manifest{ID: "core-x", Version: "1.0.0"}
		manifests := []*Manifest{builtin}
		conflicts := MergeScoped(&manifests, []ScopedDir{{Scope: scope, Dir: dir}}, nil)
		if len(manifests) != 1 || manifests[0] != builtin {
			t.Fatalf("%s 影子内置应被拒, got %+v", scope, manifests)
		}
		if len(conflicts) != 1 || conflicts[0].KeptScope != ScopeBuiltin || conflicts[0].DroppedScope != scope {
			t.Fatalf("%s 影子内置应记录冲突, got %+v", scope, conflicts)
		}
		if s, ok := SourceScope(builtin); !ok || s != ScopeBuiltin {
			t.Fatalf("内置清单应登记 builtin 来源, got %q %v", s, ok)
		}
	}
}

// TestMergeScopedAddsNewAndSkipsBadDir:新增插件正常装载并登记来源;
// 不存在的目录静默跳过,坏清单目录经 warn 报告且不拖垮其余目录。
func TestMergeScopedAddsNewAndSkipsBadDir(t *testing.T) {
	good := writePlugin(t, t.TempDir(), "fresh", "0.1.0")
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, "plugin.json"), []byte(`{"id":"bad","version":"0.1.0","kind":"ts","entry":"plugin.ts","caps":["fs.list"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var warns []string
	manifests := []*Manifest{{ID: "builtin-x"}}
	conflicts := MergeScoped(&manifests, []ScopedDir{
		{Scope: ScopeGlobal, Dir: filepath.Join(good, "missing")},
		{Scope: ScopeWorkspace, Dir: bad},
		{Scope: ScopePrivate, Dir: good},
	}, func(format string, args ...any) { warns = append(warns, format) })
	if len(manifests) != 2 || manifests[1].ID != "fresh" {
		t.Fatalf("新增插件没装载: %+v", manifests)
	}
	if s, _ := SourceScope(manifests[1]); s != ScopePrivate {
		t.Fatalf("来源等级应为 private, got %q", s)
	}
	if len(conflicts) != 0 {
		t.Fatalf("无同 id 不该有冲突: %+v", conflicts)
	}
	if len(warns) != 1 {
		t.Fatalf("坏目录应报告一次, got %v", warns)
	}
}

// TestParseScopedDirsStrict:新格式严格解析,无前缀/未知等级/builtin 前缀都报错。
func TestParseScopedDirsStrict(t *testing.T) {
	sep := string(os.PathListSeparator)
	dirs, err := ParseScopedDirs("global=/a" + sep + "private=/b")
	if err != nil || len(dirs) != 2 || dirs[0].Scope != ScopeGlobal || dirs[1].Dir != "/b" {
		t.Fatalf("合法格式解析失败: %+v %v", dirs, err)
	}
	if dirs, err := ParseScopedDirs("  "); err != nil || dirs != nil {
		t.Fatalf("空串应返回 nil: %+v %v", dirs, err)
	}
	for _, raw := range []string{"/plain/path", "bogus=/a", "builtin=/a", "global=", "global"} {
		if _, err := ParseScopedDirs(raw); err == nil {
			t.Fatalf("%q 应报错(不做向后兼容猜测)", raw)
		}
	}
	many := strings.Repeat("global=/a"+sep, MaxScopedDirs) + "global=/a"
	if _, err := ParseScopedDirs(many); err == nil {
		t.Fatal("超过目录上限应报错")
	}
}
