package main

import "os/exec"

// command 是流水线子进程的统一入口:git/go/powershell 都是控制台
// 程序,ada_pack 本身是 windowsgui 子系统(无控制台),子进程不隐藏
// 就会在 Windows 上逐个闪黑框。所有控制台子进程必须经这里创建,
// 不要直接 exec.Command(explorer/open 这类 GUI 程序除外)。
func command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	hideWindow(cmd)
	return cmd
}
