//go:build windows

package app

import (
	"os/exec"
	"syscall"
)

// hideWindow 让版本探针的子进程不闪控制台窗口。
func hideWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
