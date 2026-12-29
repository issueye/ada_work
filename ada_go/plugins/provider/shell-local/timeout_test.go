package shelllocal_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/provider/shell-local"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

// TestTimeoutStructuredResult 挂死命令在超时内被杀,返回结构化
// 结果:实际超时上限、TimedOut、已运行、输出尾段齐全,错误文案
// 明示换路且不带 context canceled 噪声。
func TestTimeoutStructuredResult(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	var cmd seamshell.Command
	if runtime.GOOS == "windows" {
		cmd = seamshell.Command{Program: "powershell.exe", Args: []string{
			"-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
			"Write-Output hang-marker; Start-Sleep -Seconds 20"}}
	} else {
		cmd = seamshell.Command{Program: "sh", Args: []string{"-c", "echo hang-marker; sleep 20"}}
	}
	cmd.Timeout = 400 * time.Millisecond
	start := time.Now()
	res, err := s.Run(context.Background(), cmd)
	if err == nil || errCode(err) != seamshell.CodeTimeout {
		t.Fatalf("挂死命令应 ETIMEOUT,实际 %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("超时没有及时返回: %s", elapsed)
	}
	if !res.TimedOut || res.Timeout != 400*time.Millisecond {
		t.Fatalf("结果应明示 timedOut 与实际上限 400ms: %+v", res)
	}
	if res.Duration < 300*time.Millisecond {
		t.Fatalf("结果应带已运行时长: %s", res.Duration)
	}
	if !strings.Contains(string(res.Stdout), "hang-marker") {
		t.Fatalf("超时结果应保留输出尾段: %q", res.Stdout)
	}
	msg := err.Error()
	if strings.Contains(msg, "context canceled") {
		t.Fatalf("超时文案不应带 context canceled: %s", msg)
	}
	for _, want := range []string{"超时上限", "已运行", "进程树已杀", "不要原样重试"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("超时文案应含 %q: %s", want, msg)
		}
	}
}

// TestTimeoutDefaultAndClamp 不给超时走宿主默认上限、给过大钳制
// 到上限,实际值都在 Result.Timeout 明示,不无限等待不报错。
func TestTimeoutDefaultAndClamp(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	res, err := s.Run(context.Background(), echoCommand("hi"))
	if err != nil {
		t.Fatalf("默认超时执行失败: %v", err)
	}
	if res.Timeout != seamshell.DefaultTimeout || res.TimedOut {
		t.Fatalf("不给超时应明示默认上限 %s: %+v", seamshell.DefaultTimeout, res)
	}
	cmd := echoCommand("hi")
	cmd.Timeout = seamshell.MaxTimeout + time.Hour
	res, err = s.Run(context.Background(), cmd)
	if err != nil {
		t.Fatalf("过大超时应钳制而不是报错: %v", err)
	}
	if res.Timeout != seamshell.MaxTimeout {
		t.Fatalf("过大超时应钳制为 %s 并明示: %+v", seamshell.MaxTimeout, res)
	}
}

// TestTimeoutKillsChildProcess 超时杀整棵进程树:后台子进程
// 不残留(Unix 进程组可测范围;Windows Job Object 由
// process_windows_test 覆盖)。
func TestTimeoutKillsChildProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 进程树由 Job Object 测试覆盖")
	}
	ws := t.TempDir()
	s := newShell(t, shelllocal.Options{Workspace: ws})
	pidFile := filepath.Join(ws, "child.pid")
	cmd := seamshell.Command{Program: "sh", Args: []string{"-c",
		"sleep 20 & echo $! > child.pid; wait"}, Timeout: 500 * time.Millisecond}
	if _, err := s.Run(context.Background(), cmd); errCode(err) != seamshell.CodeTimeout {
		t.Fatalf("应超时终止,实际 %v", err)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("子进程 pid 文件应已写出: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		t.Fatalf("pid 非法: %q %v", raw, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		proc, err := os.FindProcess(pid)
		if err != nil || proc.Signal(syscall.Signal(0)) != nil {
			return // 子进程已不在
		}
		if time.Now().After(deadline) {
			t.Fatalf("超时后子进程 %d 仍残留", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// hangCommand 是跨平台挂死命令(输出标记后睡 20 秒)。
func hangCommand() seamshell.Command {
	if runtime.GOOS == "windows" {
		return seamshell.Command{Program: "powershell.exe", Args: []string{
			"-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
			"Write-Output hang-marker; Start-Sleep -Seconds 20"}}
	}
	return seamshell.Command{Program: "sh", Args: []string{"-c", "echo hang-marker; sleep 20"}}
}

// TestCancelKillsHangingCommand 停止子代理的取消链:挂死
// 工具运行中取消 ctx 必须立即杀进程树返回,不等工具超时;
// 期间并发的注入类活动(会话 append/进度上报同类并发写)
// 不得挡住取消。回归:任务弹窗点停止无效、工具跑满超时。
func TestCancelKillsHangingCommand(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	cmd := hangCommand()
	cmd.Timeout = 30 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	stopNoise := make(chan struct{})
	go func() {
		// 模拟注入/进度并发活动:持续小写,不碰工具 ctx。
		for {
			select {
			case <-stopNoise:
				return
			default:
			}
			time.Sleep(time.Millisecond)
		}
	}()
	defer close(stopNoise)
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := s.Run(ctx, cmd)
		done <- err
	}()
	time.Sleep(300 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("取消挂死命令应返回错误")
		}
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Fatalf("取消后没有立即杀进程树返回: %s", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("取消后挂死命令仍未返回,停止无效")
	}
}

// TestTimeoutNotExtendedByConcurrentActivity 注入不影响
// 超时计时:工具运行期间持续并发活动,超时仍按上限触发,
// 不被刷新/挂起。回归:注入行出现在运行中工具下方时
// 怀疑超时失效——计时独立于注入路径。
func TestTimeoutNotExtendedByConcurrentActivity(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	cmd := hangCommand()
	cmd.Timeout = 600 * time.Millisecond
	stopNoise := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopNoise:
				return
			default:
			}
			time.Sleep(time.Millisecond)
		}
	}()
	defer close(stopNoise)
	start := time.Now()
	res, err := s.Run(context.Background(), cmd)
	elapsed := time.Since(start)
	if err == nil || errCode(err) != seamshell.CodeTimeout || !res.TimedOut {
		t.Fatalf("应按上限超时: err=%v res=%+v", err, res)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("并发活动把超时拖长了: %s", elapsed)
	}
	if res.Duration < 500*time.Millisecond {
		t.Fatalf("超时应跑满上限附近: %s", res.Duration)
	}
}

// 孙进程占管道不阻断后续:父进程正常退出、后台孙进程仍持有
// stdout 时,exec 及时返回已捕获输出,不等孙进程结束、不误报失败;
// 超时杀进程树同理及时返回结构化超时。
func TestGrandchildHoldingPipeDoesNotBlock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix 进程组形态")
	}
	s := newShell(t, shelllocal.Options{})
	start := time.Now()
	res, err := s.Run(context.Background(), seamshell.Command{
		Program: "sh", Args: []string{"-c", "sleep 20 & echo hi; exit 0"},
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("父进程已退出不应误报失败: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("孙进程占管道阻断后续: %s", elapsed)
	}
	if !strings.Contains(string(res.Stdout), "hi") {
		t.Fatalf("应保留已捕获输出: %q", res.Stdout)
	}
	start = time.Now()
	res, err = s.Run(context.Background(), seamshell.Command{
		Program: "sh", Args: []string{"-c", "sleep 20 & echo started; wait"},
		Timeout: 500 * time.Millisecond,
	})
	if err == nil || errCode(err) != seamshell.CodeTimeout || !res.TimedOut {
		t.Fatalf("应结构化超时: res=%+v err=%v", res, err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("超时杀进程树后管道读者阻断后续: %s", elapsed)
	}
}
