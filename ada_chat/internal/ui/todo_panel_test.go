package ui_test

// 任务面板在 chat.overlay.top_right 插件槽(槽常量不变)。
//
// 检查器批2:槽从消息区右上浮层迁入运行页签;批3 计划段
// 只画 todo 卡且步骤只由卡呈现(宿主不重复),回顾/宠物
// 在状态卡段;检查器关时卡不出现,没有计划时整卡自隐。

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
// 槽卡渲染:overlay 槽任务/回顾/宠物卡在计划段。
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
	// 给插件足够帧数渲染,确认它真的不出现(而不是只是还没画出来)。
	for i := 0; i < 20; i++ {
		tt.Advance(10e6) // 10ms
		tt.Frame()
	}
	if n := countText(tt, "任务"); n != 0 {
		t.Fatalf("检查器关时不该出现任务卡(找到 %d 个「任务」): %v", n, tt.Texts())
	}
	// 打开检查器:无计划时任务卡自隐,计划段明示空状态。
	openInspectorRunTab(t, tt)
	if n := countText(tt, "任务"); n != 0 {
		t.Fatalf("没有计划时不该出现任务卡(找到 %d 个「任务」): %v", n, tt.Texts())
	}
	waitText(t, tt, "计划任务")
}

// TestTodoCardShownWithPlan 守住反向:有计划时仍然要显示,进度也要对。
func TestTodoCardShownWithPlan(t *testing.T) {
	tt := todoCardApp(t, []app.TodoStep{
		{Content: "读代码", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	})
	// 检查器关时任务卡不悬浮消息区(旧右上浮层已整删)。
	settleOverlay(tt)
	if n := countText(tt, "任务"); n != 0 {
		t.Fatalf("检查器关时任务卡不应出现: %v", tt.Texts())
	}
	// 计划进度与任务卡都在检查器运行页签计划段,步骤只
	// 由卡呈现一份(宿主计划段不重复画)。
	openInspectorRunTab(t, tt)
	waitText(t, tt, "计划任务")
	waitText(t, tt, "1/2")
	waitText(t, tt, "任务")
	if n := countText(tt, "读代码"); n != 1 {
		t.Fatalf("计划步骤只应出现一份,实际 %d: %v", n, tt.Texts())
	}
	rect, ok := tt.Find("任务")
	// 1180 窗检查器停靠列左缘 820,卡在列内不盖消息区。
	if !ok || rect.X < 820 {
		t.Fatalf("任务卡应在检查器停靠列内: rect=%+v ok=%v", rect, ok)
	}
	if _, ok := tt.Find("技能"); ok {
		t.Fatal("头部旧技能入口应已移除")
	}
	shot(t, tt, "todo-card-inspector-plan.png")
	// 关检查器卡随之消失,不留双路。
	if err := tt.Click("关闭检查器"); err != nil {
		t.Fatalf("关检查器失败: %v", err)
	}
	tt.Frame()
	if n := countText(tt, "任务"); n != 0 {
		t.Fatalf("关检查器后任务卡不应残留: %v", tt.Texts())
	}
}
