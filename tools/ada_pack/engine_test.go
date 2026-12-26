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
	if len(steps) != 5 {
		t.Fatalf("steps=%d want 5", len(steps))
	}
	chat := strings.Join(steps[0].args, " ")
	for _, want := range []string{"-H=windowsgui", "app.Version=0.4.0", "app.Commit=abc1234", "mygo_noinspector", "ada_chat.exe"} {
		if !strings.Contains(chat, want) {
			t.Errorf("ada_chat 参数缺 %q: %s", want, chat)
		}
	}
	// ada_pty 必须控制台子系统。
	pty := strings.Join(steps[1].args, " ")
	if strings.Contains(pty, "windowsgui") {
		t.Errorf("ada_pty 不应 windowsgui: %s", pty)
	}
	relay := strings.Join(steps[4].args, " ")
	if !strings.Contains(relay, "version.Build=0.4.0") {
		t.Errorf("relay 应注入 version.Build: %s", relay)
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
