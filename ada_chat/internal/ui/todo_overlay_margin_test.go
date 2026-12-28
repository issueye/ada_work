package ui_test

import (
	"testing"

	"ada_chat/internal/app"
)

// TestTodoCardInInspectorColumn 守住任务卡在 header 任务
// 下拉面板内的几何(右侧抽屉批移出抽屉):
//   - 卡片填满下拉面板内容宽(340 面板减内边距);
//   - 右缘不溢出窗口右缘。
func TestTodoCardInInspectorColumn(t *testing.T) {
	tt := todoCardApp(t, []app.TodoStep{
		{Content: "读代码", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	})
	if err := tt.Click("任务下拉"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	waitText(t, tt, "任务")
	found := false
	for _, a := range tt.AccessAll() {
		b := a.Bounds
		if b.X >= 700 && b.W > 250 && b.X+b.W <= 1180 && b.Y < 400 {
			found = true
		}
		if b.X >= 700 && b.X+b.W > 1180 {
			t.Fatalf("下拉内容不应溢出窗口右缘: %+v", b)
		}
	}
	if !found {
		t.Fatalf("任务卡应填满下拉面板内容宽: %v", tt.AccessAll())
	}
}
