//go:build windows

package shelllocal

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

// TestWithPowerShellUTF8Prelude：Windows PowerShell 的 -Command 脚本前必须
// 注入 UTF-8 引导；cmd、-File、重复调用都不应被改参数。
func TestWithPowerShellUTF8Prelude(t *testing.T) {
	args := []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "git log --oneline -1"}
	got := withPowerShellUTF8(`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, args)
	if len(got) != len(args) || !strings.HasPrefix(got[len(got)-1], powerShellUTF8Prelude) {
		t.Fatalf("PowerShell -Command 应注入 UTF-8 引导: %q", got)
	}
	if !strings.HasSuffix(got[len(got)-1], "git log --oneline -1") {
		t.Fatalf("原命令应保持原样: %q", got[len(got)-1])
	}
	again := withPowerShellUTF8("powershell.exe", got)
	if again[len(again)-1] != got[len(got)-1] {
		t.Fatalf("已注入的脚本不应重复前缀: %q", again[len(again)-1])
	}
	if same := withPowerShellUTF8("cmd.exe", args); &same[0] != &args[0] || same[len(same)-1] != args[len(args)-1] {
		t.Fatalf("cmd 不应被注入 PowerShell 引导: %q", same)
	}
	fileArgs := []string{"-NoProfile", "-File", "script.ps1"}
	if gotFile := withPowerShellUTF8("powershell.exe", fileArgs); gotFile[len(gotFile)-1] != "script.ps1" {
		t.Fatalf("-File 形态不应改脚本参数: %q", gotFile)
	}
}

// TestPowerShellCommandSeesUTF8OutputEncoding 在真实 PowerShell 里确认：
// shell-local 注入后 Console.OutputEncoding 为 UTF-8，中文原样返回。
func TestPowerShellCommandSeesUTF8OutputEncoding(t *testing.T) {
	s, err := New(Options{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Run(context.Background(), seamshell.Command{
		Program: "powershell.exe",
		Args: []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
			"[Console]::OutputEncoding.CodePage; Write-Output '中文输出'"},
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("PowerShell 执行失败: %v exit=%d stderr=%q", err, res.ExitCode, res.Stderr)
	}
	if !utf8.Valid(res.Stdout) || !strings.Contains(string(res.Stdout), "中文输出") {
		t.Fatalf("PowerShell 输出应为可读中文: %q", res.Stdout)
	}
	if !strings.Contains(string(res.Stdout), "65001") {
		t.Fatalf("PowerShell 的 Console.OutputEncoding 应被设为 UTF-8: %q", res.Stdout)
	}
}
