package bridge

import (
	"runtime"
	"slices"
	"testing"
)

// 默认后台解释器必须与 shell-helper 一致:Windows 用 PowerShell,不能回落到 cmd.exe /C。
func TestDefaultBackgroundShell(t *testing.T) {
	program, args := defaultBackgroundShell()
	if runtime.GOOS == "windows" {
		if program != "powershell.exe" || !slices.Equal(args, []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command"}) {
			t.Fatalf("Windows 后台默认应为 PowerShell,实际 %q %v", program, args)
		}
		return
	}
	if program != "/bin/sh" || !slices.Equal(args, []string{"-c"}) {
		t.Fatalf("非 Windows 后台默认应为 /bin/sh -c,实际 %q %v", program, args)
	}
}
