package bot

// desktop terminal 扩展：Supervisor 用 host.invoke 的调用方 sessionId 找到它
// 绑定的机器人工作区，再操作 pty-console 看到的同一份 PTY。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/plugins"
)

func TestTerminalHostUsesCallerWorkspaceAndReadsOutput(t *testing.T) {
	s, a := memoryHostFixture(t)
	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主失败: %v", err)
	}
	t.Cleanup(h.Stop)
	s.SetTerminalHost(h)

	r := &instance{rpcBindings: map[string]rpcBinding{
		"sess-1": {BotID: 1, SessionID: 1},
		"sess-2": {BotID: 2, SessionID: 2},
	}}
	openRaw, err := s.rpcTerminalOpen(r, json.RawMessage(`{"sessionId":"sess-1"}`))
	if err != nil {
		t.Fatalf("terminal.open 失败: %v", err)
	}
	opened, ok := openRaw.(plugins.TerminalState)
	if !ok {
		t.Fatalf("terminal.open 返回类型不符: %T", openRaw)
	}
	if !opened.Running || opened.Cwd == "" {
		t.Fatalf("terminal.open 返回状态不符: %+v", opened)
	}
	// 验证工作区来自调用方会话的机器人，而不是随意目录。
	if got := strings.ToLower(opened.Cwd); got != strings.ToLower(a.EffectiveWorkspace(a.BotByID(1))) {
		t.Fatalf("terminal.open 应使用 session 绑定机器人工作区: got=%q", opened.Cwd)
	}
	writeParams, _ := json.Marshal(map[string]any{"sessionId": "sess-1", "text": "echo __BOT_TERMINAL_OK__\r"})
	if _, err := s.rpcTerminalWrite(r, writeParams); err != nil {
		t.Fatalf("terminal.write 失败: %v", err)
	}
	var got strings.Builder
	deadline := time.Now().Add(12 * time.Second)
	for !strings.Contains(got.String(), "__BOT_TERMINAL_OK__") && time.Now().Before(deadline) {
		readRaw, err := s.rpcTerminalRead(r, json.RawMessage(`{"sessionId":"sess-1","waitMs":1000}`))
		if err != nil {
			t.Fatalf("terminal.read 失败: %v", err)
		}
		st, ok := readRaw.(plugins.TerminalState)
		if !ok {
			t.Fatalf("terminal.read 返回类型不符: %T", readRaw)
		}
		got.WriteString(st.Output)
	}
	if !strings.Contains(got.String(), "__BOT_TERMINAL_OK__") {
		t.Fatalf("terminal.read 没读到命令输出: %q", got.String())
	}
	if _, err := s.rpcTerminalClose(r, json.RawMessage(`{"sessionId":"sess-1"}`)); err != nil {
		t.Fatalf("terminal.close 失败: %v", err)
	}
}
