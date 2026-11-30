package ui_test

// 子代理只读查看弹窗:父工具卡片里点「查看子会话」,展示回放;
// 弹窗没有输入框,用户不能发消息。

import (
	"encoding/json"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func TestSubagentViewerReadOnly(t *testing.T) {
	a := baseApp(t)
	details, _ := json.Marshal(map[string]any{"subagent": map[string]any{
		"childSessionId": "sess-child-1",
		"agent":          "explore",
		"description":    "查 foo",
		"model":          "fast",
		"steps":          2,
		"toolCalls":      1,
		"status":         "ok",
		"transcript": []any{
			map[string]any{"kind": "user", "text": "找 foo 的定义"},
			map[string]any{"kind": "assistant", "text": "我先查一下。"},
			map[string]any{"kind": "tool", "name": "read_file", "args": `{"path":"a.go"}`, "status": "ok", "text": "package main"},
			map[string]any{"kind": "assistant", "text": "子代理结论:foo 在 a.go。"},
		},
	}})
	call := &app.ToolCall{
		ID: "call-sub-1", Name: "subagent", Open: true, State: app.ToolDone,
		Args:    `{"description":"查 foo","prompt":"找 foo 的定义","agent":"explore"}`,
		Details: string(details), Result: "[ok] explore · 2 步 / 1 次工具\n子代理结论:foo 在 a.go。",
	}
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant,
		Parts: []app.Part{{Kind: app.PartTool, ToolID: call.ID}},
		Tools: []*app.ToolCall{call},
	}}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1100, 900)
	tt.Frame()
	if _, ok := tt.Find("查看子会话"); !ok {
		t.Fatal("subagent 工具卡片应有查看子会话入口")
	}
	if err := tt.Click("查看子会话"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"子会话 · explore", "查 foo", "任务", "找 foo 的定义", "工具 · read_file", "子代理结论:foo 在 a.go。"} {
		waitText(t, tt, want)
	}
	// 只读:弹窗里不应出现输入框占位/发送按钮(窗口底部的 composer 在遮罩下,不算弹窗内容)。
	if _, ok := tt.Find("回复"); ok {
		t.Fatal("只读弹窗不应有回复输入")
	}
	shot(t, tt, "subagent-viewer.png")
}
