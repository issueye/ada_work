package ui

import (
	"strings"
	"testing"

	"ada_chat/internal/app"
)

// TestRuntimeCommitLine 守住运行时提交核对:旧运行时不报、与桌面
// 不一致都必须明示,不能静默跑旧 ada.exe。
func TestRuntimeCommitLine(t *testing.T) {
	if got := runtimeCommitLine(nil, "abc1234"); got != "" {
		t.Fatalf("无 caps 不应显示: %q", got)
	}
	if got := runtimeCommitLine(&app.Capabilities{}, "abc1234"); !strings.Contains(got, "旧版 ada.exe") {
		t.Fatalf("旧运行时应明示: %q", got)
	}
	if got := runtimeCommitLine(&app.Capabilities{RuntimeCommit: "old0000"}, "abc1234"); !strings.Contains(got, "不一致") {
		t.Fatalf("提交不一致应明示: %q", got)
	}
	if got := runtimeCommitLine(&app.Capabilities{RuntimeCommit: "abc1234"}, "abc1234"); got != "Agent 运行时提交 abc1234" {
		t.Fatalf("一致只报提交: %q", got)
	}
	if got := runtimeCommitLine(&app.Capabilities{RuntimeCommit: "abc1234"}, ""); got != "Agent 运行时提交 abc1234" {
		t.Fatalf("桌面无提交戳不误报: %q", got)
	}
}
