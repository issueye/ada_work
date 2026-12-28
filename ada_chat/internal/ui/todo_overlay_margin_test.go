package ui_test

import (
	"testing"

	"ada_chat/internal/app"
)

// TestTodoCardInInspectorColumn 守住任务浮卡几何(抽屉
// 三点批对话区右上浮窗):
//   - 卡片宽约 300 贴右上;
//   - 右缘不溢出窗口右缘。
func TestTodoCardInInspectorColumn(t *testing.T) {
	tt := todoCardApp(t, []app.TodoStep{
		{Content: "读代码", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	})
	settleOverlay(tt)
	waitText(t, tt, "任务")
	found := false
	for _, a := range tt.AccessAll() {
		b := a.Bounds
		if b.X >= 700 && b.W > 250 && b.X+b.W <= 1180 && b.Y < 400 {
			found = true
		}
		if b.X >= 700 && b.X+b.W > 1180 {
			t.Fatalf("浮卡不应溢出窗口右缘: %+v", b)
		}
	}
	if !found {
		t.Fatalf("任务浮卡应约 300 宽贴右上: %v", tt.AccessAll())
	}
}
