package app

import (
	"path/filepath"
	"testing"
)

func TestWorkspaceTempDir(t *testing.T) {
	ws := t.TempDir()
	if got, want := WorkspaceTempDir(ws), filepath.Join(ws, ".ada_tmp"); got != want {
		t.Fatalf("WorkspaceTempDir=%q, want %q", got, want)
	}
	if got := WorkspaceTempDir("  "); got != "" {
		t.Fatalf("空工作区不应得到临时目录: %q", got)
	}
}
