//go:build windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// hideWindow 让控制台子进程的窗口隐藏启动。只用 HideWindow
// (STARTF_USESHOWWINDOW+SW_HIDE)不用 CREATE_NO_WINDOW:子进程仍有
// (隐藏的)控制台,go build 再派生的 compile/link 等孙进程共享同一
// 隐藏控制台,不会逐个新建可见黑框。
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procGetStdHandle  = kernel32.NewProc("GetStdHandle")
)

// attachParentConsole 给 CLI 模式接回父进程控制台:ada_pack 是
// windowsgui 子系统,从 cmd/PowerShell 里跑子命令时系统不给控制台,
// fmt 输出会直接丢。AttachConsole(ATTACH_PARENT_PROCESS) 后把无效
// 的标准句柄重开到 CONOUT$/CONIN$;已被重定向到文件/管道的句柄
// 有效,不动。无父控制台(双击带参等)时静默放弃。
func attachParentConsole() {
	const attachParentProcess = ^uintptr(0) // DWORD -1
	if r, _, _ := procAttachConsole.Call(attachParentProcess); r == 0 {
		return
	}
	if !stdHandleValid(-11) || !stdHandleValid(-12) { // STD_OUTPUT_HANDLE / STD_ERROR_HANDLE
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			if !stdHandleValid(-11) {
				os.Stdout = f
			}
			if !stdHandleValid(-12) {
				os.Stderr = f
			}
		}
	}
	if !stdHandleValid(-10) { // STD_INPUT_HANDLE
		if f, err := os.OpenFile("CONIN$", os.O_RDONLY, 0); err == nil {
			os.Stdin = f
		}
	}
}

func stdHandleValid(which int32) bool {
	r, _, _ := procGetStdHandle.Call(uintptr(uint32(which)))
	return r != 0 && r != ^uintptr(0) // NULL / INVALID_HANDLE_VALUE
}
