package plugins

import (
	"path/filepath"
	"testing"

	"ada_chat/internal/app"
)

// 进程缺失/hello 失败时 host.computer.* 仍须暴露:操作界面拿到后端
// 不可用的明确错误,而不是 surface「没有异步方法」整页误报。
func TestComputerMethodsExposedWithoutProcess(t *testing.T) {
	h, err := New(app.New(), func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	defer h.Stop()
	h.UseComputerProcess(filepath.Join(t.TempDir(), "computer_use-missing"))
	caps := map[string]bool{}
	for _, c := range h.adat.HostCapabilities() {
		caps[c] = true
	}
	for _, want := range []string{"host.computer.desktop.status", "host.computer.history.list", "host.computer.screenshot"} {
		if !caps[want] {
			t.Fatalf("%s 未暴露: %v", want, h.adat.HostCapabilities())
		}
	}
	// 重复补暴露不报错、不重复注册。
	h.ComputerMethods()
}
