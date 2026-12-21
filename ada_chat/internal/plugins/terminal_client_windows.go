//go:build windows

package plugins

import (
	"os/exec"
	"syscall"
)

// configureTerminalCmd 隐藏 ada_pty 的控制台窗口但保留重定向的 stdin/stdout/
// stderr 管道句柄（不能用 -H=windowsgui 编译，那样 os.Stdout 不可用）。
func configureTerminalCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
