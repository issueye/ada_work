package bot

import "testing"

// 协议表兜底:hello 缺失时 status/history 等方法名仍齐全,agent 与网关
// 注册的 handler 不会整表为空。
func TestComputerMethodNamesFallback(t *testing.T) {
	names := computerMethodNames(nil)
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			t.Fatalf("方法名重复: %s", n)
		}
		seen[n] = true
	}
	for _, want := range []string{"computer.desktop.status", "computer.history.list", "computer.displays", "computer.screenshot", "computer.window.list"} {
		if !seen[want] {
			t.Fatalf("缺方法 %s: %v", want, names)
		}
	}
	found := false
	for _, ext := range helloExtensionNames(sideDesktop) {
		if ext == "host.computer" {
			found = true
		}
	}
	if !found {
		t.Fatalf("桌面 hello 未声明 host.computer: %v", helloExtensionNames(sideDesktop))
	}
}
