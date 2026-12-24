package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func TestIsConnDropError(t *testing.T) {
	dropCases := []error{
		errors.New("read tcp 10.180.41.82:37042->43.142.64.87:36000: read: software caused connection abort"),
		errors.New("read tcp 10.0.0.2:1234->1.2.3.4:36000: read: connection reset by peer"),
		errors.New("write tcp: broken pipe"),
		seamerr.New(seamerr.ErrCanceled, "control-rpc", "连接已关闭", true),
	}
	for _, err := range dropCases {
		if !isConnDropError(err) {
			t.Errorf("应判定为断线: %v", err)
		}
	}
	bizCases := []error{
		errors.New("agent 繁忙"),
		seamerr.New(seamerr.ErrSchema, "llm-openai", "工具参数不是合法 JSON: edit_file", false),
		seamerr.Wrap(seamerr.ErrUnavailable, "control-rpc", "prompt 失败", errors.New("网关繁忙")),
	}
	for _, err := range bizCases {
		if isConnDropError(err) {
			t.Errorf("业务错误不应误判为断线: %v", err)
		}
	}
}

func uJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

func runningTurnHistory(sid string) []control.Update {
	return []control.Update{
		{SessionID: sid, Kind: session.TypeTurnStart, Data: uJSON(map[string]any{"id": "t1"})},
		{SessionID: sid, Kind: session.TypeUserMessage, Data: uJSON(map[string]any{
			"role": "user", "content": []map[string]any{{"kind": "text", "text": "分析移动端"}},
		})},
		{SessionID: sid, Kind: session.TypeToolCall, Data: uJSON(map[string]any{
			"id": "tool-1", "name": "run_shell", "args": map[string]any{"command": "go test ./..."},
		})},
	}
}

// TestMobilePromptConnDropRecoversRunningTurn 复现用户现场：手机发消息后 5G 切网/运营商 NAT
// 重置了到 36000 的 TCP（Prompt 读到 software caused connection abort），但电脑端仍在正常跑。
// 期望：不显示「发送失败」红条；自动重连并重新加载历史后，恢复仍在运行的轮次与工具，继续收增量。
func TestMobilePromptConnDropRecoversRunningTurn(t *testing.T) {
	oldDelay := reconnectDelay
	reconnectDelay = func(int) time.Duration { return 10 * time.Millisecond }
	defer func() { reconnectDelay = oldDelay }()

	sid := control.JoinClientSessionID(1, "s")
	first := newFakeTransport(control.SessionInfo{ID: sid, Title: "分析移动端", UpdatedAt: time.Now(), BotID: 1})
	second := newFakeTransport(control.SessionInfo{ID: sid, Title: "分析移动端", UpdatedAt: time.Now(), BotID: 1})
	second.loads[sid] = control.LoadReply{
		Session: control.SessionInfo{ID: sid, Title: "分析移动端"},
		Updates: runningTurnHistory(sid),
	}

	promptStarted := make(chan struct{})
	var startOnce sync.Once
	first.promptFn = func(_ context.Context, _, _ string) (control.TurnResult, error) {
		startOnce.Do(func() { close(promptStarted) })
		<-first.Done()
		// 手机端 socket 中止时 wire.Request 从读循环拿到的原始 net 错误。
		return control.TurnResult{}, errors.New("read tcp 10.180.41.82:37042->43.142.64.87:36000: read: software caused connection abort")
	}

	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	var mu sync.Mutex
	dials := 0
	a.factory = func(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error) {
		mu.Lock()
		dials++
		n := dials
		mu.Unlock()
		tr := first
		if n > 1 {
			tr = second
		}
		tr.mu.Lock()
		tr.onUpdate = onUpdate
		tr.mu.Unlock()
		return tr, testHello(), nil
	}

	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	waitTextUI(t, tt, "分析移动端")
	if err := tt.Click("打开会话 分析移动端"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "历史加载完成", func() bool {
		st := a.chats[sid]
		return st != nil && !st.loading.Peek()
	})

	focusField(t, tt, "消息输入")
	tt.Type("分析移动端")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-promptStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("Prompt 未开始")
	}
	// 旧连接断开：手机侧 TCP 中止，中继保持电脑端在线。
	first.drop()
	st := a.chats[sid]
	waitUntil(t, tt, "自动重连并恢复进行中轮次", func() bool {
		st := a.chats[sid]
		if a.status.Peek() != statusConnected || a.currentTransport() != second {
			return false
		}
		m := st.lastAssistant
		return st.streaming.Peek() && m != nil && !m.done.Peek() &&
			len(m.tools.Peek()) == 1 && m.tools.Peek()[0].status.Peek() == "running"
	})
	tt.Frame()

	if tt.HasText("发送失败") || hasTextContaining(tt, "software caused connection abort") {
		t.Fatalf("断线重连后不应再显示发送失败或原始 socket 报错: %v", tt.Texts())
	}
	if got := st.err.Get(); got != "" {
		t.Fatalf("重连恢复后会话错误条应为空，实际 %q", got)
	}
	if _, ok := tt.Find("停止"); !ok {
		t.Fatal("服务端仍在生成时输入区应恢复为「停止」")
	}

	// 重连后的实时工具结果与正文继续写到恢复的助手消息上。
	last := st.lastAssistant
	second.pushUpdate(control.Update{SessionID: sid, Kind: session.TypeToolResult, Data: uJSON(map[string]any{
		"call":   map[string]any{"id": "tool-1", "name": "run_shell"},
		"result": map[string]any{"status": "ok", "content": []map[string]any{{"kind": "text", "text": "ok  ada_mobile"}}},
	})})
	second.deltaOn(sid, "测试已通过，修复完成。")
	waitUntil(t, tt, "实时事件续写到恢复的轮次", func() bool {
		tools := last.tools.Peek()
		return len(tools) == 1 && tools[0].status.Peek() == "ok" && last.text.Peek() == "测试已通过，修复完成。"
	})
	mu.Lock()
	d := dials
	mu.Unlock()
	if d != 2 {
		t.Fatalf("应只重连一次（共拨号 2 次），实际 %d", d)
	}
}

// TestMobileReconnectReloadsTurnFinishedDuringGap 断线间隙里服务端已跑完这一轮：
// 重连拉历史后直接展示最终报告，不再停在运行中，也不残留错误横幅。
func TestMobileReconnectReloadsTurnFinishedDuringGap(t *testing.T) {
	oldDelay := reconnectDelay
	reconnectDelay = func(int) time.Duration { return 10 * time.Millisecond }
	defer func() { reconnectDelay = oldDelay }()

	sid := control.JoinClientSessionID(1, "s")
	first := newFakeTransport(control.SessionInfo{ID: sid, Title: "分析移动端", UpdatedAt: time.Now(), BotID: 1})
	second := newFakeTransport(control.SessionInfo{ID: sid, Title: "分析移动端", UpdatedAt: time.Now(), BotID: 1})
	second.loads[sid] = control.LoadReply{
		Session: control.SessionInfo{ID: sid, Title: "分析移动端"},
		Updates: append(runningTurnHistory(sid),
			control.Update{SessionID: sid, Kind: session.TypeAssistantMessage, Data: uJSON(map[string]any{
				"message": map[string]any{"role": "assistant", "content": []map[string]any{{"kind": "text", "text": "断线期间的最终报告"}}},
			})},
			control.Update{SessionID: sid, Kind: session.TypeTurnEnd, Data: uJSON(map[string]any{"id": "t1"})},
		),
	}
	promptStarted := make(chan struct{})
	first.promptFn = func(_ context.Context, _, _ string) (control.TurnResult, error) {
		close(promptStarted)
		<-first.Done()
		return control.TurnResult{}, errors.New("read tcp 10.180.41.82:37042->43.142.64.87:36000: read: software caused connection abort")
	}

	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	var mu sync.Mutex
	dials := 0
	a.factory = func(cfg connectConfig, onUpdate func(control.Update)) (transport, control.HelloReply, error) {
		mu.Lock()
		dials++
		n := dials
		mu.Unlock()
		tr := first
		if n > 1 {
			tr = second
		}
		tr.mu.Lock()
		tr.onUpdate = onUpdate
		tr.mu.Unlock()
		return tr, testHello(), nil
	}

	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "分析移动端")
	if err := tt.Click("打开会话 分析移动端"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "历史加载完成", func() bool {
		st := a.chats[sid]
		return st != nil && !st.loading.Peek()
	})

	focusField(t, tt, "消息输入")
	tt.Type("分析移动端")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-promptStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("Prompt 未开始")
	}
	first.drop()

	waitTextUI(t, tt, "断线期间的最终报告")
	st := a.chats[sid]
	if st.streaming.Peek() || st.err.Get() != "" {
		t.Fatalf("已完成的轮次重连后应恢复空闲且无错误横幅: streaming=%v err=%q", st.streaming.Peek(), st.err.Get())
	}
	if tt.HasText("发送失败") || hasTextContaining(tt, "software caused connection abort") {
		t.Fatalf("不应残留发送失败报错: %v", tt.Texts())
	}
	if _, ok := tt.Find("停止"); ok {
		t.Fatal("轮次已结束时输入区不应仍显示停止")
	}
}
