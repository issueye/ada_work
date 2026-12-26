package app

// 五件套版本检测单测:解析新旧三种 --version 形状,分类同批/不一致/
// 缺失/未报告/dev 不判定。旧 ada 不认 --version 时回退 version 子命令。

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestParseVersionLine(t *testing.T) {
	cases := []struct {
		in                    string
		version, commit, time string
		ok                    bool
	}{
		{"ada 0.4.0 abc1234 2026-12-26T00:00:00Z (windows/amd64)\n", "0.4.0", "abc1234", "2026-12-26T00:00:00Z", true},
		{"computer_use 0.3.0 abc1234 2026-12-26T00:00:00Z", "0.3.0", "abc1234", "2026-12-26T00:00:00Z", true},
		{"ada_pty 0.1.0 - -", "0.1.0", "", "", true},
		{"computer_use 0.3.0 abc1234", "0.3.0", "abc1234", "", true}, // 旧 sidecar 无构建时间
		{"ada_pty 0.1.0", "0.1.0", "", "", true},                     // 旧 ada_pty 无提交
		{"ada 0.4.0(提交 abc1234)(windows/amd64)", "0.4.0", "abc1234", "", true},
		{"ada dev(windows/amd64)", "dev", "", "", true},
		{"用法:\n  ada version ...", "", "", "", false},
		{"", "", "", "", false},
	}
	for _, tc := range cases {
		v, c, bt, ok := parseVersionLine(tc.in)
		if v != tc.version || c != tc.commit || bt != tc.time || ok != tc.ok {
			t.Errorf("parseVersionLine(%q)=(%q,%q,%q,%v) 期望 (%q,%q,%q,%v)",
				tc.in, v, c, bt, ok, tc.version, tc.commit, tc.time, tc.ok)
		}
	}
}

// fakeComponents 在临时目录放五件假文件 + plugins/,runner 按文件名回放。
func fakeComponents(t *testing.T, outputs map[string]string) (string, versionRunner) {
	t.Helper()
	dir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	for _, name := range []string{"ada", "ada_pty", "computer_use", "ada_index"} {
		if _, ok := outputs[name]; !ok {
			continue // 不在表里 = 缺失
		}
		if err := os.WriteFile(filepath.Join(dir, name+ext), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"p1", "p2", "p3"} {
		if err := os.MkdirAll(filepath.Join(dir, "plugins", p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(path string, args ...string) (string, error) {
		name := filepath.Base(path)
		if ext != "" {
			name = name[:len(name)-len(ext)]
		}
		out, ok := outputs[name]
		if !ok {
			return "", errors.New("exit status 2")
		}
		return out, nil
	}
	return dir, run
}

func TestProbeComponentsSameBatch(t *testing.T) {
	dir, run := fakeComponents(t, map[string]string{
		"ada":          "ada 0.4.0 abc1234 2026-12-26T00:00:00Z (windows/amd64)",
		"ada_pty":      "ada_pty 0.1.0 abc1234 2026-12-26T00:00:00Z",
		"computer_use": "computer_use 0.3.0 abc1234 2026-12-26T00:00:00Z",
		"ada_index":    "ada_index 0.3.0 abc1234 2026-12-26T00:00:00Z",
	})
	rep := probeComponents(dir, "", "abc1234", run)
	if len(rep.Components) != 5 {
		t.Fatalf("应有五件,得 %d", len(rep.Components))
	}
	if bad := rep.BadComponents(); len(bad) != 0 {
		t.Fatalf("同批不应有警告件: %+v", bad)
	}
	if rt := rep.Runtime(); rt == nil || rt.Version != "0.4.0" || rt.Commit != "abc1234" {
		t.Fatalf("运行时解析不对: %+v", rt)
	}
	if !rep.PluginsFound || rep.Plugins != 3 {
		t.Fatalf("plugins 计数不对: found=%v n=%d", rep.PluginsFound, rep.Plugins)
	}
}

func TestProbeComponentsMismatchMissingUnknown(t *testing.T) {
	dir, run := fakeComponents(t, map[string]string{
		"ada":          "ada 0.4.0 old0000 2026-12-20T00:00:00Z (windows/amd64)", // 混批
		"ada_pty":      "ada_pty 0.1.0",                                          // 旧版未报告
		"computer_use": "computer_use 0.3.0 abc1234 2026-12-26T00:00:00Z",
		// ada_index 缺失
	})
	rep := probeComponents(dir, "", "abc1234", run)
	want := map[string]ComponentStatus{
		"ada": ComponentMismatch, "ada_pty": ComponentUnknown,
		"computer_use": ComponentOK, "ada_index": ComponentMissing,
	}
	for _, c := range rep.Components[1:] {
		if c.Status != want[c.Name] {
			t.Errorf("%s 状态=%v 期望 %v", c.Name, c.Status, want[c.Name])
		}
	}
	if len(rep.BadComponents()) != 3 {
		t.Fatalf("警告件应 3 件: %+v", rep.BadComponents())
	}
}

// 旧 ada: --version 走 usage 失败,回退 version 子命令仍能核对提交。
func TestProbeOldAdaFallsBackToVersionSubcommand(t *testing.T) {
	dir, _ := fakeComponents(t, map[string]string{"ada": "x"})
	run := func(path string, args ...string) (string, error) {
		if len(args) == 1 && args[0] == "--version" {
			return "", errors.New("exit status 2")
		}
		return "ada 0.4.0(提交 abc1234)(windows/amd64)", nil
	}
	rep := probeComponents(dir, "", "abc1234", run)
	if rt := rep.Runtime(); rt.Status != ComponentOK || rt.Commit != "abc1234" {
		t.Fatalf("旧 ada 回退解析失败: %+v", rt)
	}
}

// dev 桌面(无提交戳)不判定:缺失/混批都只展示,不警告。
func TestProbeComponentsDevDesktopNoWarning(t *testing.T) {
	dir, run := fakeComponents(t, map[string]string{
		"ada": "ada 0.4.0 old0000 - (linux/amd64)",
	})
	rep := probeComponents(dir, "", "", run)
	if bad := rep.BadComponents(); len(bad) != 0 {
		t.Fatalf("dev 桌面不应警告: %+v", bad)
	}
	if rep.Components[0].Status != ComponentDev {
		t.Fatalf("桌面自身应 dev: %+v", rep.Components[0])
	}
}

// 配置的 Agent 路径优先于同目录 ada(探针探的须是实际启动的那份)。
func TestProbeComponentsRuntimePathPreferred(t *testing.T) {
	dir, run := fakeComponents(t, map[string]string{
		"ada": "ada 0.4.0 abc1234 - (linux/amd64)",
	})
	custom := filepath.Join(dir, "elsewhere-ada")
	if err := os.WriteFile(custom, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	rep := probeComponents(dir, custom, "abc1234", run)
	if rt := rep.Runtime(); rt.Path != custom {
		t.Fatalf("应探配置路径 %s,得 %s", custom, rt.Path)
	}
}
