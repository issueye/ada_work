package ui_test

import (
	"testing"

	"ada_chat/internal/app"
)

// TestTodoOverlayDocksRightEdge 守住右侧浮动插件的停靠位置:
//   - 顶部仍与标题分隔线留出呼吸(不贴住页头);
//   - 右侧紧贴对话区边缘(仅 4 DIP 停靠留白),不再悬在消息中间。
//
// Attach 出去的元素靠 Top/Right 定位;展开卡内容右缘在 1180 宽窗口约 1154,
// 即距窗口右缘 26 DIP = 页面右外边距 8 + 停靠 4 + 卡片内边距 12 + 边框等。
func TestTodoOverlayHasEdgeInset(t *testing.T) {
	tt := todoCardApp(t, []app.TodoStep{
		{Content: "读代码", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	})
	openTodoOverlayViaInspector(t, tt)
	waitText(t, tt, "1/2")
	head, ok := tt.Find("任务")
	if !ok || head.Y < 115 {
		t.Fatalf("任务浮窗顶部应留出外边距: rect=%+v ok=%v", head, ok)
	}
	line, ok := tt.Find("读代码")
	if !ok {
		t.Fatal("找不到任务步骤")
	}
	if right := line.X + line.W; right < 1145 || right > 1160 {
		t.Fatalf("任务浮窗内容右缘 %.1f 不在右侧停靠位置(期望 1145–1160，窗口宽 1180)", right)
	}
}
