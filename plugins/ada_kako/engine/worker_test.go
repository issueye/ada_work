package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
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
