//go:build !windows

package app

// 非 Windows:用 kill(pid, 0) 探活。
//
// EPERM 表示进程存在但无权发信号 —— 那是「活着」,不是「不存在」;
// 只有 ESRCH 才是确定已死。其它错误一律按「无法判断」处理。

import (
	"errors"
	"syscall"
)

// processAlive 报告 pid 是否仍是活进程。
//
// 第二个返回值 false 表示无法判断;调用方应按「还活着」处理。
func processAlive(pid int) (alive, known bool) {
	if pid <= 0 {
		return false, true
	}
	err := syscall.Kill(pid, 0)
	switch {
	case err == nil:
		return true, true
	case errors.Is(err, syscall.EPERM):
		// 存在但无权限:活着。
		return true, true
	case errors.Is(err, syscall.ESRCH):
		return false, true
	default:
		return false, false
	}
}
