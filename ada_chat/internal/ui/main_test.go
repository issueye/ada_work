package ui_test

import (
	"os"
	"testing"

	"ada_chat/internal/app"
)

// TestMain 把整个测试进程的状态文件、偏好文件挪到临时目录:界面测试点「创建」
// 就会真的建机器人、建项目组并 persist(),不挪开就写进本机真实的 state.json
// 和设置里的家目录(见 app.Sandbox)。
func TestMain(m *testing.M) {
	restore := app.Sandbox()
	code := m.Run()
	restore()
	os.Exit(code)
}
