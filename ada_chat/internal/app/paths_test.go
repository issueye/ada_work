package app

// Agent 路径/preset 自愈的单元测试:发布包同目录、仓库开发布局、已存在路径优先。

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolveRuntimePathPackage(t *testing.T) {
	t.Setenv("ADA_BOT_RUNTIME", "")
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	writeFile(t, filepath.Join(bin, "ada.exe"))
	got := resolveRuntimePath(filepath.Join(root, "old-package", "bin", "ada.exe"), bin)
	if got != filepath.Join(bin, "ada.exe") {
		t.Fatalf("应回退到同目录 ada.exe,得到 %s", got)
	}
}

func TestResolveRuntimePathRepo(t *testing.T) {
	t.Setenv("ADA_BOT_RUNTIME", "")
	root := t.TempDir()
	chatBin := filepath.Join(root, "ada_chat", "bin")
	writeFile(t, filepath.Join(root, "ada_go", "bin", "ada.exe"))
	got := resolveRuntimePath("", chatBin)
	if got != filepath.Join(root, "ada_go", "bin", "ada.exe") {
		t.Fatalf("开发布局应找到 ada_go/bin/ada.exe,得到 %s", got)
	}
}

func TestResolveAgentPreset(t *testing.T) {
	t.Setenv("ADA_GO_AGENT_PRESET", "")
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	preset := filepath.Join(root, "presets", "acp-release.preset.json")
	writeFile(t, preset)
	got := resolveAgentPreset(filepath.Join(root, "old", "presets", "acp-release.preset.json"), bin)
	if got != preset {
		t.Fatalf("应回退到包内 presets,得到 %s", got)
	}
}

func TestResolveKeepsExisting(t *testing.T) {
	t.Setenv("ADA_BOT_RUNTIME", "")
	root := t.TempDir()
	valid := filepath.Join(root, "custom", "ada.exe")
	writeFile(t, valid)
	preset := filepath.Join(root, "custom", "my.preset.json")
	writeFile(t, preset)
	bin := filepath.Join(root, "bin")
	writeFile(t, filepath.Join(bin, "ada.exe"))
	writeFile(t, filepath.Join(root, "presets", "acp-release.preset.json"))
	if got := resolveRuntimePath(valid, bin); got != valid {
		t.Fatalf("已存在路径应保留,得到 %s", got)
	}
	if got := resolveAgentPreset(preset, bin); got != preset {
		t.Fatalf("已存在 preset 应保留,得到 %s", got)
	}
}
