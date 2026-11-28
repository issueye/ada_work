package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestTodoPanel 守住任务面板:标题、步骤、进度都来自会话的 Todo。
func TestTodoPanel(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].Todo = &app.Todo{
		Title: "发布",
		Steps: []app.TodoStep{
			{Content: "写代码", Status: "completed", Priority: "high"},
			{Content: "跑测试", Status: "in_progress"},
			{Content: "上线", Status: "pending"},
		},
	}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	for _, want := range []string{"任务", "发布", "写代码", "跑测试", "上线", "1/3"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("任务面板缺少 %q", want)
		}
	}
	shot(t, tt, "todo-panel.png")
}

// TestTodoPanelCollapses 守住任务面板的折叠:点标题行收起步骤,标题与进度仍在;
// 再点一次展开。交互与右上角「能力」浮窗一致,折叠状态按会话记住。
func TestTodoPanelCollapses(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].Todo = &app.Todo{
		Title: "发布",
		Steps: []app.TodoStep{
			{Content: "写代码", Status: "completed"},
			{Content: "跑测试", Status: "in_progress"},
		},
	}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1000, 760)
	tt.Frame()
	if !tt.HasText("跑测试") {
		t.Fatal("默认应展开步骤")
	}

	if err := tt.Click("任务"); err != nil {
		t.Fatalf("点任务标题失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if tt.HasText("跑测试") {
		t.Fatal("折叠后步骤应隐藏")
	}
	if _, ok := tt.Find("任务"); !ok {
		t.Fatal("折叠后标题行与进度应保留")
	}
	shot(t, tt, "todo-collapsed.png")

	if err := tt.Click("任务"); err != nil {
		t.Fatalf("再点任务标题失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("跑测试") {
		t.Fatal("再点一次应展开")
	}
}
