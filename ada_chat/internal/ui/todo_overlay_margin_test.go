package ui_test

import (
	"testing"

	"ada_chat/internal/app"
)

// TestTodoOverlayHasEdgeInset 守住任务浮窗真的离消息区上/右边缘有留白。
//
// 只写 Margin 不够：Attach 出去的元素要靠 Top/Right 才离开锚点，之前面板
// 贴着标题分隔线的根因就在这里。这里同时检查顶部和右侧的实际布局位置，
// 防止以后又改回无效的 Margin。
func TestTodoOverlayHasEdgeInset(t *testing.T) {
	tt := todoCardApp(t, []app.TodoStep{
		{Content: "读代码", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	})
	waitText(t, tt, "1/2")
	head, ok := tt.Find("任务")
	if !ok || head.Y < 115 {
		t.Fatalf("任务浮窗顶部应留出外边距: rect=%+v ok=%v", head, ok)
	}
	line, ok := tt.Find("读代码")
	if !ok {
		t.Fatal("找不到任务步骤")
	}
	if right := line.X + line.W; right > 1150 {
		t.Fatalf("任务浮窗内容右缘 %.1f 太贴边；应使用 Attach.Top/Right 内缩 16 DIP（窗口宽 1180）", right)
	}
}
