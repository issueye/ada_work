package ui_test

// 任务面板使用对话消息区右上角的浮动槽位 chat.overlay.top_right，不再占能力栏。
//
// 设计稿:浮钮内嵌顶栏「任务 n/m」按钮,浮层默认收起不遮挡消息,
// 点顶栏按钮才展开;没有计划时顶栏不出现任务按钮、整卡消失。

import (
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// todoCardApp 造一个带/不带计划的工作台。
func todoCardApp(t *testing.T, steps []app.TodoStep) *hostui.Tester {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir()}}
	a.Sessions[0].BotID = 1
	if len(steps) > 0 {
		a.Sessions[0].Todo = &app.Todo{Title: "重建登录页", Steps: steps}
	} else {
		a.Sessions[0].Todo = nil
	}

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	return tt
}

// TestTodoCardHiddenWithoutPlan 守住「没有计划就不画卡」。
//
// 断言用 countText(精确相等)而不是 HasText(子串):侧栏说明里就有
// 「…指派任务」,子串匹配会让「任务」永远"存在",断言无论怎么写都会假通过。
func TestTodoCardHiddenWithoutPlan(t *testing.T) {
	tt := todoCardApp(t, nil)
	// 给插件足够帧数渲染,确认它真的不出现(而不是只是还没画出来)。
	for i := 0; i < 20; i++ {
		tt.Advance(10e6) // 10ms
		tt.Frame()
	}
	if n := countText(tt, "任务"); n != 0 {
		t.Fatalf("没有计划时不该出现任务卡(找到 %d 个「任务」): %v", n, tt.Texts())
	}
}

// TestTodoCardShownWithPlan 守住反向:有计划时仍然要显示,进度也要对。
func TestTodoCardShownWithPlan(t *testing.T) {
	tt := todoCardApp(t, []app.TodoStep{
		{Content: "读代码", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	})
	waitText(t, tt, "任务 1/2")
	// 默认浮层收起:只有顶栏按钮,不遮挡消息;点按钮展开任务卡。
	if err := tt.Click("任务 1/2"); err != nil {
		t.Fatalf("点顶栏任务按钮失败: %v", err)
	}
	waitText(t, tt, "任务")
	rect, ok := tt.Find("任务")
	if !ok || rect.X < 700 || rect.Y > 300 {
		t.Fatalf("展开后任务卡应浮在消息区右上角: rect=%+v ok=%v", rect, ok)
	}
	if _, ok := tt.Find("展开能力栏"); !ok {
		t.Fatal("能力栏应保持默认收起，仍留展开开关")
	}
	shot(t, tt, "todo-card-top-right-overlay.png")
}
