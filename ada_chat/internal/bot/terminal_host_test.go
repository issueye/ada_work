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
	openParams, _ := json.Marshal(map[string]any{"sessionId": "sess-1", "cwd": a.EffectiveWorkspace(a.BotByID(1))})
	openRaw, err := s.rpcTerminalOpen(r, openParams)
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
	writeParams, _ := json.Marshal(map[string]any{"sessionId": "sess-1", "id": opened.ID, "text": "echo __BOT_TERMINAL_OK__\r"})
	if _, err := s.rpcTerminalWrite(r, writeParams); err != nil {
		t.Fatalf("terminal.write 失败: %v", err)
	}
	var got strings.Builder
	deadline := time.Now().Add(12 * time.Second)
	for !strings.Contains(got.String(), "__BOT_TERMINAL_OK__") && time.Now().Before(deadline) {
		readParams, _ := json.Marshal(map[string]any{"sessionId": "sess-1", "id": opened.ID, "waitMs": 1000})
		readRaw, err := s.rpcTerminalRead(r, readParams)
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
	// 另一个 RPC 会话可以同时拥有另一个工作区的 PTY，两个会话互不影响。
	secondParams, _ := json.Marshal(map[string]any{"sessionId": "sess-2", "cwd": a.EffectiveWorkspace(a.BotByID(2))})
	secondRaw, err := s.rpcTerminalOpen(r, secondParams)
	if err != nil {
		t.Fatalf("第二个 terminal.open 失败: %v", err)
	}
	second := secondRaw.(plugins.TerminalState)
	if second.ID == opened.ID || !second.Running ||
		strings.ToLower(second.Cwd) != strings.ToLower(a.EffectiveWorkspace(a.BotByID(2))) {
		t.Fatalf("第二个会话应有独立 id 且绑定调用方机器人工作区: %+v", second)
	}
	listRaw, err := s.rpcTerminalList(r, json.RawMessage(`{"sessionId":"sess-2"}`))
	if err != nil {
		t.Fatalf("terminal.list 失败: %v", err)
	}
	sessions := listRaw.(map[string]any)["sessions"].([]plugins.TerminalState)
	if len(sessions) != 2 || sessions[0].ID != opened.ID || sessions[1].ID != second.ID ||
		!sessions[0].Running || !sessions[1].Running {
		t.Fatalf("terminal.list 应同时返回两个运行中的会话: %+v", sessions)
	}
	closeParams, _ := json.Marshal(map[string]any{"sessionId": "sess-1", "id": opened.ID})
	if _, err := s.rpcTerminalClose(r, closeParams); err != nil {
		t.Fatalf("terminal.close 失败: %v", err)
	}
	if got := h.TerminalSessions(); len(got) != 1 || got[0].ID != second.ID || !got[0].Running {
		t.Fatalf("关闭第一个会话不应结束第二个: %+v", got)
	}
}
