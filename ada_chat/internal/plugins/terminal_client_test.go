package plugins

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func buildPTYProcess(t *testing.T) string {
	t.Helper()
	name := "ada_pty"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-o", exe, "../../../plugins/ada_kako/cmd/ada_pty")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("构建独立 ada_pty 失败: %v\n%s", err, out)
	}
	return exe
}

// TestTerminalClientRunsStandaloneProcess 走真实子进程 + stdin/stdout 的
// control-rpc/wire 协议：hello、open、write、read、snapshot、list、close 全链路。
func TestTerminalClientRunsStandaloneProcess(t *testing.T) {
	exe := buildPTYProcess(t)
	events := make(chan TerminalEvent, 256)
	c := newTerminalClient(exe, func(ev TerminalEvent) { events <- ev })
	t.Cleanup(c.CloseAll)

	dir := t.TempDir()
	st, err := c.Open(dir)
	if err != nil {
		t.Skipf("当前环境无法启动独立 PTY: %v", err)
	}
	if !st.Running || st.ID == 0 || st.Cwd != dir {
		t.Fatalf("独立进程 open 状态不符: %+v", st)
	}
	methods := c.Methods()
	haveMethod := false
	for _, m := range methods {
		if m.Name == "pty.open" {
			haveMethod = true
		}
	}
	if !haveMethod || len(methods) < 10 {
		t.Fatalf("hello.methods 应公布动态接口清单（含 pty.open 等）: %+v", methods)
	}
	advertised := map[string]bool{}
	for _, m := range methods {
		advertised[m.Name] = true
	}
	for _, name := range []string{"pty.ssh.open", "pty.sftp.list", "pty.sftp.read", "pty.sftp.write"} {
		if !advertised[name] {
			t.Fatalf("hello.methods 应公布 SSH/SFTP 接口 %s: %+v", name, methods)
		}
	}
	// 模拟 PTY 控制台 UI 的通用动态调用：公布什么名字就原样传什么名字。
	// 这里不连接真实 SSH，只验证请求到达业务校验而不是 unknown ada_pty method。
	for name, want := range map[string]string{
		"pty.ssh.open":   "SSH 连接需要 host 与 user",
		"pty.sftp.list":  "不是 SSH 会话",
		"pty.sftp.read":  "不是 SSH 会话",
		"pty.sftp.write": "不是 SSH 会话",
	} {
		params := json.RawMessage(`{"id":999,"path":"a.txt","text":"x"}`)
		if name == "pty.ssh.open" {
			params = json.RawMessage(`{}`)
		}
		if _, err := c.Invoke(name, params); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "unknown ada_pty method") {
			t.Fatalf("动态调用 %s 应到达业务校验并返回 %q，实际 %v", name, want, err)
		}
	}
	if _, err := c.OpenSSH(terminalSSHInput{}); err == nil || !strings.Contains(err.Error(), "SSH 连接需要 host 与 user") {
		t.Fatalf("强类型 OpenSSH 应走同一 pty.ssh.open 接口，实际 %v", err)
	}
	if _, err := c.SftpList(st.ID, "."); err == nil || !strings.Contains(err.Error(), "不是 SSH 会话") {
		t.Fatalf("强类型 SftpList 应走 pty.sftp.list 并识别本地会话，实际 %v", err)
	}
	if pid, running := c.status(); !running || pid == 0 || pid == st.PID {
		t.Fatalf("status 应报告 ada_pty 进程自身 pid/running: pid=%d running=%v shellPID=%d", pid, running, st.PID)
	}
	items := c.List()
	if len(items) != 1 || items[0].ID != st.ID || !items[0].Running {
		t.Fatalf("list 应返回独立进程里的会话: %+v", items)
	}
	if err := c.Write(st.ID, "echo __ADA_PTY_PROC_OK__\r"); err != nil {
		t.Fatalf("pty.write 失败: %v", err)
	}
	var out strings.Builder
	deadline := time.Now().Add(12 * time.Second)
	for !strings.Contains(out.String(), "__ADA_PTY_PROC_OK__") && time.Now().Before(deadline) {
		got, err := c.Read(st.ID, time.Second)
		if err != nil {
			t.Fatalf("pty.read 失败: %v", err)
		}
		out.WriteString(got.Output)
	}
	if !strings.Contains(out.String(), "__ADA_PTY_PROC_OK__") {
		t.Fatalf("独立进程没读到命令输出: %q", out.String())
	}
	snap, err := c.Snapshot(st.ID)
	if err != nil || !strings.Contains(snap.Transcript, "__ADA_PTY_PROC_OK__") {
		t.Fatalf("snapshot 应带回放输出: %+v err=%v", snap, err)
	}
	gotEvent := false
	for len(events) > 0 {
		ev := <-events
		if ev.ID == st.ID && ev.Kind == "output" && strings.Contains(ev.Text, "__ADA_PTY_PROC_OK__") {
			gotEvent = true
		}
	}
	if !gotEvent {
		t.Fatal("独立进程应把 terminal output 事件经 RPC 广播回来")
	}
	if err := c.Close(st.ID); err != nil {
		t.Fatalf("pty.close 失败: %v", err)
	}
	if items := c.List(); len(items) != 0 {
		t.Fatalf("关闭后 list 应为空: %+v", items)
	}
	c.CloseAll()
	wait := time.Now().Add(5 * time.Second)
	for time.Now().Before(wait) {
		if _, running := c.status(); !running {
			// Host 的桌面入口也切到同一个独立进程客户端：接口与进程内
			// terminalBackend 相同，下一轮 terminal.open 会按需再启动。
			h := &Host{}
			h.UseTerminalProcess(exe)
			t.Cleanup(h.StopTerminalProcess)
			st2, err := h.TerminalOpenAt(t.TempDir())
			if err != nil || !st2.Running {
				t.Fatalf("Host.UseTerminalProcess 后 terminal.open 失败: %+v err=%v", st2, err)
			}
			if pid, running := h.TerminalProcessStatus(); !running || pid == 0 {
				t.Fatalf("Host 应能看到独立 ada_pty 进程 pid: %d %v", pid, running)
			}
			if err := h.TerminalClose(st2.ID); err != nil {
				t.Fatalf("Host terminal.close 失败: %v", err)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("closeAll 后独立 ada_pty 进程应退出")
}
