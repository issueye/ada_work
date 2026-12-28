package ui_test

// 子代理抽屉:父工具卡片里点「查看子会话」,右侧滑出展示回放;
// 底部输入框可继续发消息给该 subagent,主对话仍留在左侧可见。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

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
		"startedAt":      "2026-11-30T08:00:00Z",
		"endedAt":        "2026-11-30T08:00:05Z",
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
	tt := hostui.NewTester(u.Root(), 1100, 900)
	tt.Frame()
	// 一轮结束后过程默认折起:先展开那一行,才能看到工具卡片里的入口。
	if err := tt.Click("本轮无产出 · 1 个工具"); err != nil {
		t.Fatalf("展开过程失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("查看子会话"); !ok {
		t.Fatal("subagent 工具卡片应有查看子会话入口")
	}
	if err := tt.Click("查看子会话"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"子会话 · explore", "查 foo", "找 foo 的定义", "read_file", "子代理结论:foo 在 a.go。"} {
		waitText(t, tt, want)
	}
	// 批2 头部:状态/模型/指标一行(不再只有用时),结论置顶。
	if !tt.HasText("已完成 · fast · 2 步 · 1 工具 · 用时 5 秒") {
		t.Fatalf("子会话头部应显示状态/模型/指标: %v", tt.Texts())
	}
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Index(texts, "\n结论\n") > strings.Index(texts, "\n过程\n") {
		t.Fatalf("结论应置顶于过程之前: %v", tt.Texts())
	}
	// 工具卡片和主对话一样默认折叠;点开后才能看到参数与结果。
	if err := tt.Click("read_file"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "package main")
	// 续聊:抽屉底部应有继续发消息的输入与发送按钮。
	if _, ok := tt.Find("发送"); !ok {
		t.Fatal("子会话抽屉应有续聊发送按钮")
	}
	shot(t, tt, "subagent-viewer.png")
}

// TestSubagentViewerLive 守住「运行中就能查看,且弹窗自己会刷新」:
// 点开时只有任务和流式发言,后续 tool/assistant 更新到达后无需重开弹窗。
func TestSubagentViewerLive(t *testing.T) {
	a := baseApp(t)
	call := &app.ToolCall{
		ID: "call-sub-live", Name: "subagent", Open: true, State: app.ToolRunning,
		Args: `{"description":"查 bar","prompt":"找 bar"}`,
		Details: liveDetails(t, "running", 1, 0,
			map[string]any{"kind": "user", "text": "找 bar 的定义"},
			map[string]any{"kind": "assistant", "status": "streaming", "text": "我先查一下"},
		),
	}
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, Streaming: true,
		Parts: []app.Part{{Kind: app.PartTool, ToolID: call.ID}},
		Tools: []*app.ToolCall{call},
	}}
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1100, 900)
	tt.Frame()
	if _, ok := tt.Find("查看运行中的子会话"); !ok {
		t.Fatal("运行中的 subagent 卡片应有实时查看入口")
	}
	if err := tt.Click("查看运行中的子会话"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "找 bar 的定义")
	// 批2:运行中发消息是批3 steer,底部明示说明+停止本轮,
	// 不给假的续聊发送按钮(主对话发送键不在此列)。
	waitText(t, tt, "停止本轮")
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "批3") {
		t.Fatalf("运行中抽屉应明示批3 steer: %v", tt.Texts())
	}

	// 子代理继续跑:工具调用完成、正文落地。弹窗仍开在原地,内容应自己更新。
	call.Details = liveDetails(t, "running", 2, 1,
		map[string]any{"kind": "user", "text": "找 bar 的定义"},
		map[string]any{"kind": "assistant", "text": "我先查一下。"},
		map[string]any{"kind": "tool", "name": "read_file", "args": `{"path":"b.go"}`, "status": "ok", "text": "package bar"},
		map[string]any{"kind": "assistant", "status": "streaming", "text": "子代理结论:bar 在 b.go"},
	)
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "read_file")
	waitText(t, tt, "子代理结论:bar 在 b.go")
	shot(t, tt, "subagent-live.png")

	// 关闭按钮只收起抽屉,不应影响父对话与工具卡片。
	if err := tt.Click("关闭子会话抽屉"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	waitNoText(t, tt, "子会话 · explore")
}

func liveDetails(t *testing.T, status string, steps, tools int, entries ...map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"subagent": map[string]any{
		"childSessionId": "sess-child-live",
		"agent":          "explore",
		"description":    "查 bar",
		"model":          "fast",
		"status":         status,
		"steps":          steps,
		"toolCalls":      tools,
		"startedAt":      time.Now().UTC().Format(time.RFC3339),
		"transcript":     entries,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
