package plugins

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestComputerUseClientHelloAndDisplays(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("computer_use 仅 Windows")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "computer_use.exe")
	cmd := exec.Command("go", "-C", "../../../plugins/computer_use", "build", "-o", exe, "./cmd/computer_use")
	cmd.Env = os.Environ()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("构建 computer_use 失败: %v\n%s", err, out)
	}
	c := newComputerClient(exe)
	t.Cleanup(c.Close)
	methods := c.Methods()
	found := map[string]bool{}
	for _, m := range methods {
		found[m.Name] = true
	}
	for _, name := range []string{"computer.screenshot", "computer.uia.list", "computer.window.click", "computer.script.run",
		"computer.app.launch", "computer.desktop.status", "computer.desktop.reset"} {
		if !found[name] {
			t.Fatalf("hello.methods 缺少 %s: %+v", name, methods)
		}
	}
	// 桌面宿主启动的 computer_use 默认使用私有虚拟桌面后端，避免抢用户输入。
	statusRaw, err := c.Invoke("computer.desktop.status", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("desktop.status 失败: %v", err)
	}
	var status struct {
		Mode     string `json:"mode"`
		Backend  string `json:"backend"`
		Isolated bool   `json:"isolated"`
	}
	if err := json.Unmarshal(statusRaw, &status); err != nil {
		t.Fatalf("desktop.status 响应非法: %s err=%v", statusRaw, err)
	}
	if status.Mode != "virtual" || status.Backend != "private-desktop" || !status.Isolated {
		t.Fatalf("computer_use 默认应为私有虚拟桌面后端，实际 %+v (%s)", status, statusRaw)
	}
	raw, err := c.Invoke("computer.displays", json.RawMessage(`{}`))
	if err != nil {
		t.Skipf("当前环境没有可枚举的 Windows 显示器: %v", err)
	}
	if !strings.Contains(string(raw), `"width"`) {
		t.Fatalf("displays 返回非法: %s", raw)
	}
	if pid, ok := c.process.PID(); !ok || pid == 0 {
		t.Fatal("已启动的 computer_use 应报告 PID")
	}
}
