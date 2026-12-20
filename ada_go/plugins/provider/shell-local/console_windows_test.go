//go:build windows

package shelllocal

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

// TestRunUnderNoConsoleParent 复现桌面机器人进程的真实启动形态：
// ada_chat 用 CREATE_NO_WINDOW 拉起无控制台的 ada.exe rpc，rpc 内的
// shell-local 再启动 Windows shell。父进程有控制台时测试全绿，不能覆盖这种
// 场景；曾出现 cmd.exe 约 15 秒后以 0xC0000142(DLL 初始化失败)退出的空转。
func TestRunUnderNoConsoleParent(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunUnderNoConsoleParentHelper$", "-test.v")
	cmd.Env = append(os.Environ(), "ADA_SHELL_NOCONSOLE_HELPER=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("无控制台父进程中的 shell 探测失败: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "ADA_SHELL_PROBE_OK code=0") {
		t.Fatalf("无控制台父进程未能执行 cmd.exe:\n%s", out)
	}
}

func TestRunUnderNoConsoleParentHelper(t *testing.T) {
	if os.Getenv("ADA_SHELL_NOCONSOLE_HELPER") != "1" {
		return
	}
	s, err := New(Options{Workspace: t.TempDir()})
	if err != nil {
		fmt.Printf("ADA_SHELL_PROBE_ERR new=%v\n", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := s.Run(ctx, seamshell.Command{Program: "cmd.exe", Args: []string{"/C", "echo", "probe-ok"}})
	if err != nil {
		fmt.Printf("ADA_SHELL_PROBE_ERR run=%v\n", err)
		return
	}
	fmt.Printf("ADA_SHELL_PROBE_OUT=%q\n", string(res.Stdout))
	if res.ExitCode == 0 && strings.Contains(string(res.Stdout), "probe-ok") {
		fmt.Println("ADA_SHELL_PROBE_OK code=0")
	} else {
		fmt.Printf("ADA_SHELL_PROBE_BAD code=%d duration=%s\n", res.ExitCode, res.Duration)
	}
}
