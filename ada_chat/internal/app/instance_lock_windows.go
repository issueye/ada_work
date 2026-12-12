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
	"unsafe"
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
		// 访问被拒不一定意味着「还活着」:PID 可能已被受保护进程复用,
		// 也可能刚结束的进程对象还没回收。用进程快照做第二判据:
		// 快照里没有这个 PID 就是确定已死,不能拿「判不掉」挡用户 24 小时。
		const errAccessDenied = syscall.Errno(5)
		if errors.Is(err, errAccessDenied) {
			if found, snapOK := pidInSnapshot(pid); snapOK {
				return found, true
			}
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

// pidInSnapshot 用 Toolhelp 进程快照确认 PID 是否存在。
// 第一个返回值是「快照里有这个 PID」;第二个 false 表示快照本身取不到。
func pidInSnapshot(pid int) (found, known bool) {
	h, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, false
	}
	defer syscall.CloseHandle(h)
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err := syscall.Process32First(h, &entry); err == nil; err = syscall.Process32Next(h, &entry) {
		if int(entry.ProcessID) == pid {
			return true, true
		}
	}
	return false, true
}
