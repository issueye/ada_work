//go:build windows

package shelllocal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// wrapBatch 把 .cmd/.bat 包进 ComSpec /c:Windows CreateProcess 不能直接执行批处理(npx 等)。
func wrapBatch(program string, args []string) (string, []string) {
	path, err := exec.LookPath(program)
	if err != nil {
		return program, args
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat":
		comspec := os.Getenv("ComSpec")
		if comspec == "" {
			comspec = "cmd.exe"
		}
		comspec = canonicalProgram(comspec)
		return comspec, append([]string{"/c", path}, args...)
	}
	return program, args
}

// jobs 记录 pid → Job Object 句柄:用于终止整棵进程树,并在结束时关闭句柄。
var jobs sync.Map

// canonicalProgram 把 Windows 系统 shell 固定到 %SystemRoot% 下的真实可执行文件,
// 不让随 PATH 前置的兼容垫片(例如 nvm 的 bin 目录里同名 cmd.exe)冒充系统 shell。
//
// 只改写裸命令名:调用方显式给出路径时尊重其选择。真实故障复盘见 docs/tool-shell-helper.md。
func canonicalProgram(program string) string {
	root := strings.TrimSpace(os.Getenv("SystemRoot"))
	if root == "" {
		root = strings.TrimSpace(os.Getenv("WINDIR"))
	}
	if root == "" {
		if drive := strings.TrimSpace(os.Getenv("SystemDrive")); drive != "" {
			root = drive + `\Windows`
		} else {
			root = `C:\Windows`
		}
	}
	switch strings.ToLower(strings.TrimSpace(program)) {
	case "cmd", "cmd.exe":
		return filepath.Join(root, "System32", "cmd.exe")
	case "powershell", "powershell.exe":
		return filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	}
	return program
}

// configure 让子进程不分配控制台窗口。
//
// 桌面机器人的 ada.exe rpc 由 GUI 以 CREATE_NO_WINDOW 拉起、没有控制台;它再启动
// Windows shell 时应同样无控制台,避免在受限桌面会话里初始化 conhost/DLL 失败
// (报 0xC0000142 并白等约 15 秒)。Job Object 仍在 Start 之后分配。
func configure(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// afterStart 把子进程放进 Job Object,并设置「句柄关闭即杀死全部进程」。
func afterStart(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return err
	}
	proc, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return err
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return err
	}
	jobs.Store(uint32(cmd.Process.Pid), job)
	return nil
}

// terminate 终止 Job Object 里的整棵进程树;没有句柄时退回杀父进程。
func terminate(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if v, ok := jobs.Load(uint32(cmd.Process.Pid)); ok {
		if h, ok := v.(windows.Handle); ok {
			_ = windows.TerminateJobObject(h, 1)
			_ = windows.CloseHandle(h)
		}
		jobs.Delete(uint32(cmd.Process.Pid))
	}
	_ = cmd.Process.Kill()
}

// cleanup 关闭 Job 句柄(KILL_ON_JOB_CLOSE 保证残留子进程也被终止)。
func cleanup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if v, ok := jobs.Load(uint32(cmd.Process.Pid)); ok {
		if h, ok := v.(windows.Handle); ok {
			_ = windows.CloseHandle(h)
		}
		jobs.Delete(uint32(cmd.Process.Pid))
	}
}
