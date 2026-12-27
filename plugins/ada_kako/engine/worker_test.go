package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

// TestWorkerHandlesEveryAdvertisedMethod 守住 hello.methods 与处理函数同一口径：
// UI/桌面宿主只会按公布的名字调用，任何一个公布名落入 unknown 都会让功能整块不可用。
func TestWorkerHandlesEveryAdvertisedMethod(t *testing.T) {
	m := NewManager(nil)
	defer m.CloseAll()
	for _, info := range Methods() {
		_, err := terminalWorkerHandle(context.Background(), m, info.Name, json.RawMessage(`{}`))
		if err != nil && strings.Contains(err.Error(), "unknown ada_pty method") {
			t.Errorf("hello.methods 公布了 %q，但 ada_pty 处理函数不认识: %v", info.Name, err)
		}
	}
}

// TestWorkerSSHAndSFTPDispatch 验证 UI 动态调用使用的 pty.* 名字确实进入 SSH/SFTP 分支，
// 且旧宿主使用的无前缀别名仍被兼容。
func TestWorkerSSHAndSFTPDispatch(t *testing.T) {
	m := NewManager(nil)
	defer m.CloseAll()
	cases := []struct {
		names []string
		param string
		want  string
	}{
		{[]string{"pty.ssh.open", "ssh.open"}, `{}`, "SSH 连接需要 host 与 user"},
		{[]string{"pty.sftp.list", "sftp.list"}, `{"id":999,"path":"."}`, "不是 SSH 会话"},
		{[]string{"pty.sftp.read", "sftp.read"}, `{"id":999,"path":"a.txt"}`, "不是 SSH 会话"},
		{[]string{"pty.sftp.write", "sftp.write"}, `{"id":999,"path":"a.txt","text":"x"}`, "不是 SSH 会话"},
		{[]string{"pty.sftp.download"}, `{"id":999,"path":"a.txt","localPath":"/tmp/ada-pty-no-such-dir/a.txt"}`, "不是 SSH 会话"},
		{[]string{"pty.sftp.upload"}, `{"id":999,"path":"a.txt","localPath":"/etc/hosts"}`, "不是 SSH 会话"},
		{[]string{"pty.sftp.download"}, `{"id":999}`, "需要远程路径与本机保存路径"},
		{[]string{"pty.sftp.upload"}, `{"id":999}`, "需要本机文件路径与远程保存路径"},
	}
	for _, tc := range cases {
		for _, name := range tc.names {
			_, err := terminalWorkerHandle(context.Background(), m, name, json.RawMessage(tc.param))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s 应进入业务校验并返回 %q，实际 %v", name, tc.want, err)
			}
			if strings.Contains(err.Error(), "unknown ada_pty method") {
				t.Fatalf("%s 被当成未知方法: %v", name, err)
			}
		}
	}
	// 参数格式错误时给出对外公布的名字，方便从界面错误里定位。
	if _, err := terminalWorkerHandle(context.Background(), m, "pty.ssh.open", json.RawMessage(`{`)); err == nil || !strings.Contains(err.Error(), "pty.ssh.open 参数非法") {
		t.Fatalf("pty.ssh.open 非法 JSON 错误应带公布名，实际 %v", err)
	}
}

// TestWorkerShutdownClosesPTY 守住优雅停机：proc.shutdown 钩子关
// 全部 PTY 会话后才 ack，ack 后 pty.list 为空，关 stdin 后
// RunTerminalWorker 返回。
func TestWorkerShutdownClosesPTY(t *testing.T) {
	clientIn, serverOut := io.Pipe()
	serverIn, clientOut := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- RunTerminalWorker(serverIn, serverOut) }()
	reader := bufio.NewReader(clientIn)
	call := func(id, method string, params any) json.RawMessage {
		t.Helper()
		rawParams, _ := json.Marshal(params)
		frame, _ := json.Marshal(map[string]any{
			"v": 1, "id": id, "m": method, "p": json.RawMessage(rawParams),
		})
		if _, err := clientOut.Write(append(frame, '\n')); err != nil {
			t.Fatal(err)
		}
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				t.Fatalf("读帧失败: %v", err)
			}
			var msg struct {
				ID string          `json:"id"`
				EV string          `json:"ev"`
				R  json.RawMessage `json:"r"`
				E  json.RawMessage `json:"e"`
			}
			if err := json.Unmarshal(line, &msg); err != nil {
				t.Fatalf("帧解析失败 %s: %v", line, err)
			}
			if msg.EV != "" || msg.ID != id {
				continue
			}
			if len(msg.E) > 0 {
				t.Fatalf("方法 %s 返回错误 %s", method, msg.E)
			}
			return msg.R
		}
	}

	hello := call("1", "hello", map[string]any{})
	if !strings.Contains(string(hello), `"protocol":3`) {
		t.Fatalf("hello 应报 protocol 3: %s", hello)
	}
	opened := call("2", "pty.open", map[string]any{"cwd": t.TempDir()})
	var st TerminalState
	if err := json.Unmarshal(opened, &st); err != nil || st.ID == 0 {
		t.Skipf("当前环境无法打开 PTY: %s err=%v", opened, err)
	}
	if ack := call("3", "proc.shutdown", map[string]any{}); !strings.Contains(string(ack), `"ok":true`) {
		t.Fatalf("proc.shutdown ack 异常 %s", ack)
	}
	if list := call("4", "pty.list", map[string]any{}); strings.TrimSpace(string(list)) != "[]" {
		t.Fatalf("shutdown 钩子应已关全部 PTY，pty.list=%s", list)
	}
	_ = clientOut.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stdin 关闭后 RunTerminalWorker 未退出")
	}
}
