package ui

import (
	"strings"
	"testing"

	"ada_chat/internal/plugins"
)

// 关于页装载健康一行:期望/实际/缺失 id/已停用都明示。
func TestBuiltinHealthText(t *testing.T) {
	got := builtinHealthText(plugins.BuiltinHealth{
		Expected: 15,
		Loaded:   []string{"todo-panel", "watch-panel"},
		Missing:  []string{"rpc-link"},
		Disabled: []string{"pet-buddy"},
	})
	for _, want := range []string{"期望 15", "已装载 2", "缺失: rpc-link", "已停用: pet-buddy"} {
		if !strings.Contains(got, want) {
			t.Fatalf("健康文案缺 %q: %s", want, got)
		}
	}
	got = builtinHealthText(plugins.BuiltinHealth{Expected: 15, Loaded: make([]string, 15)})
	if !strings.Contains(got, "已装载 15") || !strings.Contains(got, "缺失: 无") {
		t.Fatalf("全装载文案不对: %s", got)
	}
}
