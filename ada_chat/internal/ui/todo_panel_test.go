package ui_test

// 任务面板在 chat.overlay.top_right 插件槽(槽常量不变)。
//
// 右侧抽屉批:任务卡移出抽屉进 header「任务」下拉,只画
// todo 卡且步骤只由卡呈现(宿主不重复);下拉关时卡不出现,
// 没有计划时整卡自隐、宿主明示空状态。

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

// openInspectorRunTab 打开检查器(默认运行页签)并等插件
// 槽卡渲染(宠物等状态卡在运行页签;任务/回顾卡在 header
// 下拉,不在此)。
func openInspectorRunTab(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	if err := tt.Click("检查器"); err != nil {
		t.Fatalf("点检查器开关失败: %v", err)
	}
	tt.Frame()
	settleOverlay(tt)
}

// TestTodoCardHiddenWithoutPlan 守住「没有计划就不画卡」。
//
// 断言用 countText(精确相等)而不是 HasText(子串):侧栏说明里就有
// 「…指派任务」,子串匹配会让「任务」永远"存在",断言无论怎么写都会假通过。
func TestTodoCardHiddenWithoutPlan(t *testing.T) {
	tt := todoCardApp(t, nil)
	for i := 0; i < 20; i++ {
		tt.Advance(10e6) // 10ms
		tt.Frame()
	}
	// header 有「任务」下拉入口,但卡内容不在画面。
	if tt.HasText("本会话还没有计划任务") {
		t.Fatalf("下拉关时不应出现任务面板内容: %v", tt.Texts())
	}
	if err := tt.Click("任务下拉"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	// 无计划:卡自隐,宿主明示空状态,不画步骤。
	waitText(t, tt, "任务 · 本轮计划")
	if !tt.HasText("本会话还没有计划任务") {
		t.Fatalf("无计划时下拉应明示空状态: %v", tt.Texts())
	}
}

// TestTodoCardShownWithPlan 守住反向:有计划时仍然要显示,进度也要对。
func TestTodoCardShownWithPlan(t *testing.T) {
	tt := todoCardApp(t, []app.TodoStep{
		{Content: "读代码", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	})
	// 下拉关时任务卡不悬浮消息区,步骤不在画面。
	settleOverlay(tt)
	if tt.HasText("读代码") {
		t.Fatalf("下拉关时任务卡不应出现: %v", tt.Texts())
	}
	if err := tt.Click("任务下拉"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	waitText(t, tt, "任务 · 本轮计划")
	waitText(t, tt, "1/2")
	waitText(t, tt, "任务")
	if n := countText(tt, "读代码"); n != 1 {
		t.Fatalf("计划步骤只应出现一份,实际 %d: %v", n, tt.Texts())
	}
	rect, ok := tt.Find("任务")
	if !ok || rect.X < 600 {
		t.Fatalf("任务卡应在 header 下拉面板内: rect=%+v ok=%v", rect, ok)
	}
	shot(t, tt, "todo-card-header-dropdown.png")
	// 关下拉卡随之消失,不留双路;抽屉运行页签也没有任务卡。
	if err := tt.Click("任务下拉"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("读代码") {
		t.Fatalf("关下拉后任务卡不应残留: %v", tt.Texts())
	}
	openInspectorRunTab(t, tt)
	if tt.HasText("读代码") {
		t.Fatalf("检查器抽屉不应再有任务卡: %v", tt.Texts())
	}
}
