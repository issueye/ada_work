package ui_test

import (
	"testing"

	"ada_chat/internal/app"
)

// TestTodoCardInInspectorColumn 守住任务卡在检查器停靠列内
// 的几何(批2 从消息区右上浮层迁入计划段):
//   - 卡片填满停靠列内容宽(360 列减页签内边距),不悬在
//     消息中间、不盖对话区;
//   - 右缘与停靠列内边距对齐,不贴窗口边裁切。
func TestTodoCardInInspectorColumn(t *testing.T) {
	tt := todoCardApp(t, []app.TodoStep{
		{Content: "读代码", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	})
	openInspectorRunTab(t, tt)
	waitText(t, tt, "任务")
	// 1180 窗:检查器列 820..1180,内容内边距 16,卡片
	// 约 838..1163(宽约 325)。
	found := false
	for _, a := range tt.AccessAll() {
		b := a.Bounds
		if b.X >= 820 && b.W > 300 && b.X+b.W <= 1165 && b.Y > 200 {
			found = true
		}
		if b.X >= 820 && b.X+b.W > 1180 {
			t.Fatalf("检查器内容不应溢出窗口右缘: %+v", b)
		}
	}
	if !found {
		t.Fatalf("任务卡应填满检查器停靠列内容宽: %v", tt.AccessAll())
	}
}
