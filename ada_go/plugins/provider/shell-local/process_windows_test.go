//go:build windows

package shelllocal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

// Job Object 分配成功后,terminate 能终止进程并清理句柄。
func TestJobObjectTerminate(t *testing.T) {
	cmd := exec.Command("powershell", "-NoProfile", "-Command", "Start-Sleep -Seconds 30")
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	if err := afterStart(cmd); err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("Job Object 分配失败: %v", err)
	}
	pid := uint32(cmd.Process.Pid)
	if _, ok := jobs.Load(pid); !ok {
		t.Fatalf("Job 句柄未登记")
	}
	terminate(cmd)
	cleanup(cmd)
	if _, ok := jobs.Load(pid); ok {
		t.Fatalf("Job 句柄未清理")
	}
	_ = cmd.Wait()
}

// TestWindowsSystemShellIgnoresPathShim 守住 #140 的真实环境触发条件:
// 机器 PATH 前面有 nvm 的 bin 目录,里面恰好有同名 cmd.exe 兼容垫片。
// cmd.exe 裸名必须被解析到系统目录,不能被 PATH 上的同名 shim 劫持。
func TestWindowsSystemShellIgnoresPathShim(t *testing.T) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		t.Fatal("Windows 进程缺少 SystemRoot")
	}
	if got := canonicalProgram("CMD.EXE"); !strings.EqualFold(got, filepath.Join(root, "System32", "cmd.exe")) {
		t.Fatalf("cmd.exe 应固定到系统目录,实际 %q", got)
	}
	if got := canonicalProgram("powershell"); !strings.EqualFold(got, filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")) {
		t.Fatalf("powershell 应固定到系统目录,实际 %q", got)
	}
	// 显式给出路径是调用方自己的选择,不改写。
	if got := canonicalProgram(`D:\tools\my-shell.exe`); got != `D:\tools\my-shell.exe` {
		t.Fatalf("显式路径不应被改写: %q", got)
	}

	dir := t.TempDir()
	// 用 where.exe 冒充 cmd.exe:它能被 exec.LookPath 找到,但不理解 /C echo。
	whereBytes, err := os.ReadFile(filepath.Join(root, "System32", "where.exe"))
	if err != nil {
		t.Fatalf("读取 where.exe: %v", err)
	}
	fake := filepath.Join(dir, "cmd.exe")
	if err := os.WriteFile(fake, whereBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if found, err := exec.LookPath("cmd.exe"); err != nil || !strings.EqualFold(filepath.Clean(found), filepath.Clean(fake)) {
		t.Fatalf("夹具应让 PATH 上的 shim 先被找到: found=%q err=%v", found, err)
	}
	s, err := New(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := s.Run(ctx, seamshell.Command{Program: "cmd.exe", Args: []string{"/C", "echo", "canonical-probe"}})
	if err != nil {
		t.Fatalf("真实系统 cmd.exe 应能运行: %v", err)
	}
	if res.ExitCode != 0 || !strings.Contains(string(res.Stdout), "canonical-probe") {
		t.Fatalf("被 PATH shim 劫持或运行失败: exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
}

// 发布 preset 在 Windows 使用 PowerShell;裸程序名被固定到系统路径后,在受管的最小
// 环境与无控制台 CreationFlags 下必须能真实执行命令并返回 stdout/退出码。
func TestWindowsPowerShellManagedEnv(t *testing.T) {
	s, err := New(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := s.Run(ctx, seamshell.Command{
		Program: "powershell.exe",
		Args:    []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "Write-Output managed-ps-probe"},
	})
	if err != nil {
		t.Fatalf("受管环境下 PowerShell 应正常启动: %v", err)
	}
	if res.ExitCode != 0 || !strings.Contains(string(res.Stdout), "managed-ps-probe") {
		t.Fatalf("PowerShell 输出/退出码异常: exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
}
