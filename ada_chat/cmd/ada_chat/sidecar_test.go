package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSidecarCandidatesOrder(t *testing.T) {
	exeDir := filepath.Join("rel", "exe")
	cwd := filepath.Join("rel", "ada_chat")
	got := sidecarCandidates("computer_use.exe", "computer_use", exeDir, cwd)
	want := []string{
		filepath.Join(exeDir, "computer_use.exe"),
		filepath.Join(exeDir, "bin", "computer_use.exe"),
		filepath.Join(cwd, "bin", "computer_use.exe"),
		filepath.Join(cwd, "computer_use.exe"),
		filepath.Join(cwd, "ada_chat", "bin", "computer_use.exe"),
		filepath.Join(cwd, "..", "plugins", "computer_use", "computer_use.exe"),
		filepath.Join(cwd, "plugins", "computer_use", "computer_use.exe"),
	}
	if len(got) != len(want) {
		t.Fatalf("candidates = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != filepath.Clean(want[i]) {
			t.Fatalf("candidates[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// mygo dev：exe 在临时目录，产物在 ada_chat/bin，必须能找到。
func TestResolveSidecarDevLayout(t *testing.T) {
	t.Setenv("ADA_COMPUTER_USE_EXE", "")
	cwd, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	// 当前包目录是 ada_chat/cmd/ada_chat，模拟从 ada_chat 启动时
	// cwd/bin 命中：用 exists 只认 bin 候选验证顺序跳过临时 exe 目录。
	exists := func(p string) bool {
		return strings.HasSuffix(p, filepath.Join("bin", "computer_use")) ||
			strings.HasSuffix(p, filepath.Join("bin", "computer_use.exe"))
	}
	got := resolveSidecar("ADA_COMPUTER_USE_EXE", "computer_use", "computer_use", exists)
	if !exists(got) {
		t.Fatalf("resolveSidecar = %q, want a bin/ candidate (cwd=%s)", got, cwd)
	}
}

func TestResolveSidecarEnvOverride(t *testing.T) {
	t.Setenv("ADA_COMPUTER_USE_EXE", `D:\tools\computer_use.exe`)
	got := resolveSidecar("ADA_COMPUTER_USE_EXE", "computer_use", "computer_use", func(string) bool { return false })
	if got != `D:\tools\computer_use.exe` {
		t.Fatalf("env override = %q", got)
	}
}

func TestResolveSidecarMissingFallsBackToExeDir(t *testing.T) {
	t.Setenv("ADA_COMPUTER_USE_EXE", "")
	got := resolveSidecar("ADA_COMPUTER_USE_EXE", "computer_use", "computer_use", func(string) bool { return false })
	if !strings.Contains(filepath.Base(got), "computer_use") {
		t.Fatalf("fallback = %q", got)
	}
}
