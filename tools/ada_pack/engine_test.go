package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range []string{"VERSION", "ada_go/go.mod", "ada_chat/go.mod"} {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		content := "module x\n"
		if p == "VERSION" {
			content = "0.4.0\n"
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestDetectRootAndVersion(t *testing.T) {
	root := fakeRepo(t)
	sub := filepath.Join(root, "ada_go", "cmd")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := DetectRoot(sub)
	if err != nil || got != root {
		t.Fatalf("DetectRoot=%q err=%v want %q", got, err, root)
	}
	v, err := resolveVersion(root, "")
	if err != nil || v != "0.4.0" {
		t.Fatalf("version=%q err=%v", v, err)
	}
	if _, err := resolveVersion(root, "v1"); err == nil {
		t.Fatal("非法版本应报错")
	}
}

func TestPlanDesktopWindows(t *testing.T) {
	cfg := Config{Root: "/repo", Targets: []string{"desktop", "relay"}, GOOS: "windows", GOARCH: "amd64", OutDir: "/out", Strip: true}
	steps := cfg.plan("0.4.0", "abc1234", "2026-12-26T00:00:00Z")
	if len(steps) != 6 {
		t.Fatalf("steps=%d want 6", len(steps))
	}
	// 桌面目标必须带 ada Agent 运行时:Go 内置插件编译在 ada.exe 里,
	// 只交付桌面四件套会让机器人继续跑旧运行时。
	runtime := strings.Join(steps[0].args, " ")
	for _, want := range []string{"ada.exe", "./cmd/ada", "version.Commit=abc1234", "version.BuildTime=2026-12-26T00:00:00Z"} {
		if !strings.Contains(runtime, want) {
			t.Errorf("ada 运行时参数缺 %q: %s", want, runtime)
		}
	}
	chat := strings.Join(steps[1].args, " ")
	for _, want := range []string{"-H=windowsgui", "app.Version=0.4.0", "app.Commit=abc1234", "mygo_noinspector", "ada_chat.exe"} {
		if !strings.Contains(chat, want) {
			t.Errorf("ada_chat 参数缺 %q: %s", want, chat)
		}
	}
	// ada_pty 必须控制台子系统;三件 sidecar 都注入提交+构建时间,
	// 桌面 footer/关于页逐件 --version 核对同批。
	for _, i := range []int{2, 3, 4} {
		sidecar := strings.Join(steps[i].args, " ")
		for _, want := range []string{"main.Commit=abc1234", "main.BuildTime=2026-12-26T00:00:00Z"} {
			if !strings.Contains(sidecar, want) {
				t.Errorf("sidecar 步骤 %d 参数缺 %q: %s", i, want, sidecar)
			}
		}
	}
	pty := strings.Join(steps[2].args, " ")
	if strings.Contains(pty, "windowsgui") {
		t.Errorf("ada_pty 不应 windowsgui: %s", pty)
	}
	relay := strings.Join(steps[5].args, " ")
	if !strings.Contains(relay, "version.Build=0.4.0") {
		t.Errorf("relay 应注入 version.Build: %s", relay)
	}
}

func TestPlanRuntimeExcludesDemo(t *testing.T) {
	cfg := Config{Root: "/repo", Targets: []string{"runtime"}, GOOS: "windows", GOARCH: "amd64", OutDir: "/out"}
	steps := cfg.plan("0.4.0", "abc1234", "2026-12-26T00:00:00Z")
	if len(steps) != 2 {
		t.Fatalf("steps=%d want 2 (ada, ada-relay)", len(steps))
	}
	for _, s := range steps {
		args := strings.Join(s.args, " ")
		if strings.Contains(args, "demo") {
			t.Errorf("runtime 目标不应编译 demo 程序: %s", args)
		}
	}
}

func TestInspectArtifact(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.exe")
	if err := os.WriteFile(p, []byte("bin 0.4.0 abc1234 end"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := inspectArtifact(p, "0.4.0", "abc1234")
	if err != nil {
		t.Fatal(err)
	}
	if a.Version != "0.4.0" || a.Commit != "abc1234" || len(a.SHA256) != 64 {
		t.Fatalf("artifact=%+v", a)
	}
}

// 桌面 plugins 同步拷贝:kind=ui 与带 ui 段的 ts 都拷,无 ui 的不拷;
// 平铺布局、.ada-base、旧残留清理、id 不一致报错。
func TestCopyDesktopPlugins(t *testing.T) {
	root := fakeRepo(t)
	mk := func(rel, manifest string, files map[string]string) {
		dir := filepath.Join(root, "ada_go", "plugins", rel)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	mk("ui/index-panel", `{"id":"index-panel","kind":"ui","ui":{"dir":"."}}`, map[string]string{"IndexPanel.tsx": "x"})
	mk("tool/session-stats", `{"id":"session-stats","kind":"ts","entry":"plugin.ts","ui":{"dir":"ui"}}`, map[string]string{"plugin.ts": "x"})
	mk("tool/text-helper", `{"id":"text-helper","kind":"ts","entry":"plugin.ts"}`, map[string]string{"plugin.ts": "x"})
	out := t.TempDir()
	// 旧残留:源码已删的插件不应留在产物里。
	stale := filepath.Join(out, "plugins", "gone-panel")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	ids, err := copyDesktopPlugins(root, out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids, ",") != "index-panel,session-stats" { // id 排序
		t.Fatalf("ids=%v", ids)
	}
	for _, p := range []string{"plugins/index-panel/plugin.json", "plugins/index-panel/IndexPanel.tsx", "plugins/session-stats/plugin.ts", ".ada-base"} {
		if _, err := os.Stat(filepath.Join(out, p)); err != nil {
			t.Fatalf("缺 %s: %v", p, err)
		}
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("旧残留应被清理: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "plugins", "text-helper")); !os.IsNotExist(err) {
		t.Fatalf("无 ui 段插件不应拷: %v", err)
	}
	// id 与目录名不一致:构建失败明示,不静默漏拷。
	mk("ui/broken-panel", `{"id":"other","kind":"ui","ui":{}}`, nil)
	if _, err := copyDesktopPlugins(root, out, nil); err == nil {
		t.Fatal("id 不一致应报错")
	}
}
