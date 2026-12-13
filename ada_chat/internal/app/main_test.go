package app

import (
	"os"
	"testing"
)

// TestMain 把整个测试进程的状态文件、偏好文件挪到临时目录:夹具里的 &App{} 字面量
// 会 persist(),不挪开就会写进本机真实的 state.json(见 Sandbox)。
func TestMain(m *testing.M) {
	restore := Sandbox()
	code := m.Run()
	restore()
	os.Exit(code)
}
