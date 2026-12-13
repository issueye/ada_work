package plugins

import (
	"os"
	"testing"

	"ada_chat/internal/app"
)

// TestMain 把整个测试进程的状态文件、偏好文件挪到临时目录:没重定向的夹具会
// persist() 到本机真实的 state.json(见 app.Sandbox)。
func TestMain(m *testing.M) {
	restore := app.Sandbox()
	code := m.Run()
	restore()
	os.Exit(code)
}
