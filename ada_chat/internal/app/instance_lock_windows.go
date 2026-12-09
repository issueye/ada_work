//go:build windows

package app

// Windows:用 OpenProcess + GetExitCodeProcess 判断进程是否还活着。
//
// 为什么不直接用 os.FindProcess:它在 Windows 上打开句柄失败就返回 error,
// 但那可能是**权限不足**而不是「进程不存在」。把「无法判断」当成「已死」会误删
// 另一个活实例的锁,于是两个宿主同时写团队记忆——正是单实例锁要防的事。
// 所以这里区分「确定已死」与「无法判断」,后者一律按活着处理。

import (
	"errors"
	"syscall"
)

// processAlive 报告 pid 是否仍是活进程。
//
// 第二个返回值 false 表示**无法判断**(权限不足等);调用方应按「还活着」处理。
func processAlive(pid int) (alive, known bool) {
	if pid <= 0 {
		return false, true
	}
	const (
		// 只查询退出码所需的最小权限;比 PROCESS_QUERY_INFORMATION 更宽松,
		// 受保护进程之外基本都能拿到。
		processQueryLimitedInformation = 0x1000
		stillActive                    = 259 // STILL_ACTIVE
	)
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		// OpenProcess 对「不存在的 PID」返回 ERROR_INVALID_PARAMETER。
		// syscall 包没有导出这个常量,按数值比较,并同时认 ERROR_NOT_FOUND,
		// 免得因为常量名差异把「确定已死」误判成「判不掉」。
		const errInvalidParameter = syscall.Errno(87)
		const errNotFound = syscall.Errno(1168)
		if errors.Is(err, errInvalidParameter) || errors.Is(err, errNotFound) {
			return false, true
		}
		return false, false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false, false
	}
	return code == stillActive, true
}
