package ui_test

import (
	"testing"

	"ada_chat/internal/app"
)

// TestTodoCardInInspectorColumn 守住任务卡在检查器浮卡内
// 的几何(批2 从消息区右上浮层迁入计划段,浮动弹窗批改
// 承载):
//   - 卡片填满浮卡内容宽(396 卡减页签内边距);
//   - 右缘与浮卡内边距对齐,不贴窗口边裁切。
func TestTodoCardInInspectorColumn(t *testing.T) {
	tt := todoCardApp(t, []app.TodoStep{
		{Content: "读代码", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	})
	openInspectorRunTab(t, tt)
	waitText(t, tt, "任务")
	// 1180 窗:浮卡右上锚定 768..1164,内容内边距 16,
	// 卡片约 784..1148(宽约 364)。
	found := false
	for _, a := range tt.AccessAll() {
		b := a.Bounds
		if b.X >= 768 && b.W > 300 && b.X+b.W <= 1150 && b.Y > 200 {
			found = true
		}
		if b.X >= 768 && b.X+b.W > 1180 {
			t.Fatalf("检查器内容不应溢出窗口右缘: %+v", b)
		}
	}
	if !found {
		t.Fatalf("任务卡应填满检查器浮卡内容宽: %v", tt.AccessAll())
	}
}
