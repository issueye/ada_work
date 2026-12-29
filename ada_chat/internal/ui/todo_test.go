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

// TestTodoPanel 守住任务卡:标题、步骤、进度都来自会话的
// Todo,由插件在对话区右上浮卡渲染(抽屉三点批)。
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
	// 放满一屏消息:浮卡在右上,不盖满正文。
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
	settleOverlay(tt)
	// 默认收缩条:只见任务+计数,展开后见标题与步骤。
	for _, want := range []string{"任务", "1/3"} {
		waitText(t, tt, want)
	}
	if tt.HasText("写代码") {
		t.Fatalf("任务卡默认应收缩: %v", tt.Texts())
	}
	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	for _, want := range []string{"发布", "写代码", "跑测试", "上线"} {
		waitText(t, tt, want)
	}
	shot(t, tt, "todo-panel.png")
}

// TestTodoPanelCollapses 守住任务卡的收缩与去重:默认
// 收缩条只剩标题+计数;展开时步骤只由卡呈现一份(宿主
// 不重复);再收缩/展开恢复。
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
	settleOverlay(tt)
	waitText(t, tt, "任务")
	if n := countText(tt, "跑测试"); n != 0 {
		t.Fatalf("默认收缩时步骤应隐藏,实际 %d: %v", n, tt.Texts())
	}
	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	// 去重:步骤只由任务卡呈现一份。
	if n := countText(tt, "跑测试"); n != 1 {
		t.Fatalf("展开时步骤应只一份,实际 %d: %v", n, tt.Texts())
	}

	if err := tt.Click("收缩任务卡"); err != nil {
		t.Fatalf("收缩任务卡失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	// 「任务」三处:侧栏入口+header 任务入口+浮卡收缩标题条。
	if n := countText(tt, "任务"); n != 3 {
		t.Fatalf("收缩后应剩标题条: %v", tt.Texts())
	}
	if n := countText(tt, "跑测试"); n != 0 {
		t.Fatalf("收缩后步骤应隐藏(计数仍在),实际 %d: %v",
			n, tt.Texts())
	}
	if !tt.HasText("1/2") {
		t.Fatalf("收缩条应保留计数: %v", tt.Texts())
	}
	shot(t, tt, "todo-collapsed.png")

	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatalf("展开任务卡失败: %v", err)
	}
	tt.Frame()
	settleOverlay(tt)
	waitText(t, tt, "任务")
	if n := countText(tt, "跑测试"); n != 1 {
		t.Fatalf("再展开应恢复卡内列表一份,实际 %d: %v", n, tt.Texts())
	}
}
