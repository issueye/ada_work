package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestProcessHoverKeepsLayout 守住「悬停只换图标、不挤布局」:箭头替换原来的
// 工具/状态图标,正文与行文字的横向位置都不变。
func TestProcessHoverKeepsLayout(t *testing.T) {
	a := baseApp(t)
	call := &app.ToolCall{ID: "c1", Name: "plugin_guide", State: app.ToolDone, Result: "ok"}
	final := "按插件规范，这里应使用 TS 工具插件。"
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{{
		ID: 1, Role: app.RoleAssistant, At: time.Now().Add(-2 * time.Minute),
		Streaming: false, Elapsed: 2 * time.Minute,
		Parts: []app.Part{
			{Kind: app.PartTool, ToolID: "c1"},
			{Kind: app.PartText, Text: final},
		},
		Tools: []*app.ToolCall{call}, Text: final,
	}}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1100, 900)
	tt.Frame()

	summary := "已完成 · 用时 2 分钟 · 1 个工具"
	bodyBefore, ok := tt.Find(final)
	if !ok {
		t.Fatalf("最终汇报不见了: %v", tt.Texts())
	}
	row, ok := tt.Find(summary)
	if !ok {
		t.Fatalf("汇总行不见了: %v", tt.Texts())
	}
	tt.Move(row.X+row.W/2, row.Y+row.H/2)
	tt.Frame()
	bodyAfter, ok := tt.Find(final)
	if !ok {
		t.Fatalf("悬停后最终汇报不见了: %v", tt.Texts())
	}
	rowAfter, ok := tt.Find(summary)
	if !ok {
		t.Fatalf("悬停后汇总行不见了: %v", tt.Texts())
	}
	if bodyBefore.X != bodyAfter.X {
		t.Fatalf("悬停不应移动正文: %.1f -> %.1f", bodyBefore.X, bodyAfter.X)
	}
	if row.X != rowAfter.X || row.W != rowAfter.W {
		t.Fatalf("悬停不应改变行布局: %.1f/%.1f -> %.1f/%.1f", row.X, row.W, rowAfter.X, rowAfter.W)
	}
}
