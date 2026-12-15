// 本文件守 ADR 0024 的交互式会话契约:Open/Session 的字节流、空闲上限、
// 进程树终止与「与 Run 同一套门禁」。用测试二进制自身当子进程(跨平台,不依赖 sh)。
package shelllocal_test

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	shelllocal "github.com/issueye/ada_go_v2/plugins/provider/shell-local"
	seamshell "github.com/issueye/ada_go_v2/plugins/seam/shell"
)

// TestSessionHelperProcess 是会话测试的子进程:按行回显 stdin,读到 exit 退出码 3。
//
// 只有被 shell-local 以 ADA_SESSION_HELPER=1 启动时才起作用,其它情况下跳过 ——
// 直接跑 `go test` 时它只是一个空测试,不会阻塞。
func TestSessionHelperProcess(t *testing.T) {
	if os.Getenv("ADA_SESSION_HELPER") != "1" {
		t.Skip("helper process only")
	}
	fmt.Fprintln(os.Stderr, "ready")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "exit" {
			os.Exit(3)
		}
		fmt.Fprintf(os.Stdout, "echo:%s\n", line)
	}
	os.Exit(0)
}

// sessionCommand 返回「用测试二进制自身当会话子进程」的命令。
func sessionCommand() seamshell.Command {
	return seamshell.Command{
		Program: os.Args[0],
		Args:    []string{"-test.run=TestSessionHelperProcess"},
		Env:     map[string]string{"ADA_SESSION_HELPER": "1"},
	}
}

// readUntil 反复 Read 直到拿到 want;Read 尊重 ctx,所以用 deadline 而不是 sleep 轮询。
func readUntil(t *testing.T, sess seamshell.Session, want string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got strings.Builder
	buf := make([]byte, 256)
	for !strings.Contains(got.String(), want) {
		n, err := sess.Read(ctx, buf)
		if err != nil {
			t.Fatalf("读会话失败: %v(已读 %q)", err, got.String())
		}
		got.Write(buf[:n])
	}
	return got.String()
}

// 1. 最小闭环:写 stdin、读 stdout、非零退出码进 Result、stderr 尾部可见。
func TestSessionEcho(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	sess, err := s.Open(context.Background(), sessionCommand())
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := sess.Write(ctx, []byte("hello\n")); err != nil {
		t.Fatalf("写 stdin 失败: %v", err)
	}
	if got := readUntil(t, sess, "echo:hello"); !strings.Contains(got, "echo:hello") {
		t.Fatalf("stdout 没有回显: %q", got)
	}
	// stderr 尾部:子进程启动时打印过 ready。
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(string(sess.Stderr()), "ready") {
		if time.Now().After(deadline) {
			t.Fatalf("stderr 尾部没有 ready: %q", sess.Stderr())
		}
		time.Sleep(5 * time.Millisecond)
	}

	// 读 exit 让子进程以 3 退出:非零退出码不是 error。
	if _, err := sess.Write(ctx, []byte("exit\n")); err != nil {
		t.Fatalf("写 exit 失败: %v", err)
	}
	res, err := sess.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait 返回错误: %v", err)
	}
	if res.ExitCode != 3 {
		t.Fatalf("退出码应为 3,实际 %d", res.ExitCode)
	}
}

// TestSessionNoIdleTimeout 守住长期会话的 NoIdleTimeout 哨兵:Open 接受且可读写,
// 一次性 Run 仍按非法超时拒绝。
func TestSessionNoIdleTimeout(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	cmd := sessionCommand()
	cmd.Timeout = seamshell.NoIdleTimeout
	sess, err := s.Open(context.Background(), cmd)
	if err != nil {
		t.Fatalf("NoIdleTimeout Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = sess.Kill(); _ = sess.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := sess.Write(ctx, []byte("hi\n")); err != nil {
		t.Fatalf("写 stdin 失败: %v", err)
	}
	if got := readUntil(t, sess, "echo:hi"); !strings.Contains(got, "echo:hi") {
		t.Fatalf("stdout 没有回显: %q", got)
	}
	bad := sessionCommand()
	bad.Timeout = seamshell.NoIdleTimeout
	if _, err := s.Run(context.Background(), bad); err == nil || errCode(err) != seamshell.CodeInvalid {
		t.Fatalf("Run 应拒绝 NoIdleTimeout,实际 %v", err)
	}
}

// 2. 空闲上限:连续 Timeout 没有读写就终止会话(不是总时长)。
func TestSessionIdleTimeout(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	cmd := sessionCommand()
	cmd.Timeout = 200 * time.Millisecond
	sess, err := s.Open(context.Background(), cmd)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	_, err = sess.Wait(ctx)
	if err == nil {
		t.Fatal("空闲超时应当返回错误")
	}
	if errCode(err) != seamshell.CodeTimeout {
		t.Fatalf("应为 %s,实际 %v", seamshell.CodeTimeout, err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("空闲超时等太久: %s", elapsed)
	}
}

// 3. Open 不接受初始 stdin(交互式会话没有初始输入),与 Run 的语义分开。
func TestSessionRejectsInitialStdin(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	cmd := sessionCommand()
	cmd.Stdin = []byte("piped\n")
	if _, err := s.Open(context.Background(), cmd); err == nil || errCode(err) != seamshell.CodeInvalid {
		t.Fatalf("带初始 stdin 应 EINVALID,实际 %v", err)
	}
}

// 4. Kill 终止进程树;之后 Wait 仍能收尾(退出码非 0,但不报错)。
func TestSessionKill(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	sess, err := s.Open(context.Background(), sessionCommand())
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	if err := sess.Kill(); err != nil {
		t.Fatalf("Kill 失败: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := sess.Wait(ctx)
	if err != nil {
		t.Fatalf("Kill 后 Wait 不该报错: %v", err)
	}
	if res.ExitCode == 0 {
		t.Fatalf("被杀进程的退出码不该是 0: %+v", res)
	}
}

// 5. 会话与 Run 共用同一套准备:shell 模式在未授权时同样拒绝。
func TestSessionShellModeDenied(t *testing.T) {
	s := newShell(t, shelllocal.Options{})
	cmd := sessionCommand()
	cmd.Shell = true
	if _, err := s.Open(context.Background(), cmd); err == nil || errCode(err) != seamshell.CodeDenied {
		t.Fatalf("未授权的 shell 模式应 EDENIED,实际 %v", err)
	}
}
