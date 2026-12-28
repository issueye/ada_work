package shelllocal

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 派发修复批4:虚拟路径翻译成宿主路径;cd 目标不存在整条拒绝。
func TestTranslateVirtualPathsAndCdCheck(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Shell{workspace: ws, tm: filepath.Join(ws, ".ada_tmp")}
	line := s.translateVirtualPaths(context.Background(),
		"cd /workspace/sub; git clone https://example.com/x.git /workspace/sub/x")
	if strings.Contains(line, "/workspace") || !strings.Contains(line, filepath.Join(ws, "sub")) {
		t.Fatalf("虚拟路径应翻译: %s", line)
	}
	if err := checkCdTargets(line, ws); err != nil {
		t.Fatalf("存在的 cd 目标应放行: %v", err)
	}
	bad := s.translateVirtualPaths(context.Background(), "cd /workspace/nope; git clone x")
	if err := checkCdTargets(bad, ws); err == nil ||
		!strings.Contains(err.Error(), "整条命令未执行") {
		t.Fatalf("cd 不存在应整条拒绝: %v", err)
	}
	// URL 里的 /workspace 字样不误翻(前面是 / 不是分隔符)。
	url := s.translateVirtualPaths(context.Background(), "git clone https://example.com/workspace/x.git")
	if !strings.Contains(url, "https://example.com/workspace/x.git") {
		t.Fatalf("URL 不应被翻译: %s", url)
	}
}
