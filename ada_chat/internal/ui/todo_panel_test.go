package ui_test

// 任务面板已从专用位 panel.todo 迁到通用位 panel.right。
//
// 迁移带来的行为变化要守住:宿主不再替它判断「当前会话有没有计划」,
// 而是由 TodoCard 自己按 total > 0 决定渲染 —— 没有计划时必须整卡消失,
// 否则每个没跑过计划的会话右侧栏里都会挂着一个「任务 0/0」的空胶囊。

import (
	"testing"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// todoCardApp 造一个带/不带计划的工作台。
func todoCardApp(t *testing.T, steps []app.TodoStep) *mui.Tester {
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
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	return tt
}

// TestTodoCardHiddenWithoutPlan 守住「没有计划就不画卡」。
//
// 断言用 countText(精确相等)而不是 HasText(子串):侧栏项目组说明里就有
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
	waitText(t, tt, "1/2")
	if n := countText(tt, "任务"); n == 0 {
		t.Fatalf("有计划时应画出任务卡(没找到「任务」): %v", tt.Texts())
	}
	shot(t, tt, "todo-card-in-caps-sidebar.png")
}
