package ui_test

// 任务面板由内置 UI 插件(todo-panel)渲染:数据来自 host.todo.get,
// 计划变化由宿主用 todo 事件推送;折叠状态由组件自己按会话记住。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

func todoHost(t *testing.T, a *app.App) *plugins.Host {
	t.Helper()
	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	t.Cleanup(h.Stop)
	return h
}

// waitText 在插件事件到达并重渲染之前多刷几帧。
func waitText(t *testing.T, tt *hostui.Tester, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := tt.Find(want); ok {
			return
		}
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待文本 %q 超时: %v", want, tt.Texts())
}

func waitNoText(t *testing.T, tt *hostui.Tester, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !tt.HasText(want) {
			return
		}
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("文本 %q 应消失", want)
}

// TestTodoPanel 守住任务面板:标题、步骤、进度都来自会话的 Todo,由插件渲染。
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
	// 面板贴在对话右上角:放满一屏消息垫在下面,截图里才能看出面板是否透字。
	for i := 0; i < 14; i++ {
		a.Sessions[0].Messages = append(a.Sessions[0].Messages, &app.Message{
			ID: i + 1, Role: app.RoleAssistant, Text: strings.Repeat("背景文字用于检查面板不透明度。", 8),
		})
	}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	openTodoOverlayViaInspector(t, tt)
	for _, want := range []string{"任务", "发布", "写代码", "跑测试", "上线", "1/3"} {
		waitText(t, tt, want)
	}
	shot(t, tt, "todo-panel.png")
}

// TestTodoPanelCollapses 守住任务面板的折叠:展开时显示完整列表;点标题行收起后
// 只保留一枚贴近右缘的图标(没有标题/进度文字);再点图标展开。折叠状态按会话记住。
func TestTodoPanelCollapses(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].Todo = &app.Todo{
		Title: "发布",
		Steps: []app.TodoStep{
			{Content: "写代码", Status: "completed"},
			{Content: "跑测试", Status: "in_progress"},
		},
	}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1000, 760)
	tt.Frame()
	openTodoOverlayViaInspector(t, tt)
	waitText(t, tt, "跑测试")

	if err := tt.Click("任务"); err != nil {
		t.Fatalf("点任务标题失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitNoText(t, tt, "跑测试")
	for _, gone := range []string{"任务", "发布", "写代码", "1/2"} {
		if _, ok := tt.Find(gone); ok {
			t.Fatalf("折叠后只应保留靠右图标,不应还显示 %q", gone)
		}
	}
	shot(t, tt, "todo-collapsed.png")

	// 1000 宽窗口、侧栏 276:停靠图标中心 = (1000-30, 125)。
	tt.ClickAt(970, 125)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "跑测试")
}
