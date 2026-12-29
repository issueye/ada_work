package ui_test

// 任务面板在 chat.overlay.top_right 插件槽(槽常量不变)。
//
// 抽屉三点批:任务卡移出 header 改对话区右上浮窗可收缩
// 卡片,只画 todo 卡且步骤只由卡呈现(宿主不重复);没有
// 计划时整卡自隐不占浮窗。

import (
	"testing"
	"time"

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

// openTurnDetailPanel 经对话菜单打开轮次详情弹窗并等插件
// 槽卡渲染(宠物等状态卡在轮次详情;任务/回顾卡是对话区
// 浮卡,不在弹窗内重复)。
func openTurnDetailPanel(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	if err := tt.Click("对话操作"); err != nil {
		t.Fatalf("打开对话菜单失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("轮次详情"); err != nil {
		t.Fatalf("点轮次详情失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	settleOverlay(tt)
}

// TestTodoCardHiddenWithoutPlan 守住「没有计划就不画卡」。
//
// 断言用 countText(精确相等)而不是 HasText(子串):侧栏说明里就有
// 「…指派任务」,子串匹配会让「任务」永远"存在",断言无论怎么写都会假通过。
func TestTodoCardHiddenWithoutPlan(t *testing.T) {
	tt := todoCardApp(t, nil)
	settleOverlay(tt)
	// 无计划:任务浮卡整卡自隐,不占浮窗、不明示空状态卡
	// (「任务」只剩侧栏+header 入口两处)。
	if n := countText(tt, "任务"); n != 2 {
		t.Fatalf("无计划时不应出现任务浮卡: %v", tt.Texts())
	}
	if tt.HasText("本会话还没有计划任务") {
		t.Fatalf("无计划时不应出现任务空状态卡: %v", tt.Texts())
	}
}

// TestTodoCardShownWithPlan 守住反向:有计划时浮卡在对话区
// 右上默认收缩条,进度对;展开步骤只一份,收缩回标题+计数
// 条;宽窗打开抽屉步骤仍只浮卡一份不进抽屉重复。
func TestTodoCardShownWithPlan(t *testing.T) {
	tt := todoCardApp(t, []app.TodoStep{
		{Content: "读代码", Status: "completed"},
		{Content: "改实现", Status: "in_progress"},
	})
	settleOverlay(tt)
	waitText(t, tt, "任务")
	waitText(t, tt, "1/2")
	if n := countText(tt, "读代码"); n != 0 {
		t.Fatalf("默认收缩时步骤应隐藏,实际 %d: %v", n, tt.Texts())
	}
	rect, ok := tt.Find("展开任务卡")
	if !ok || rect.X < 600 {
		t.Fatalf("任务浮卡应在对话区右上: rect=%+v ok=%v", rect, ok)
	}
	shot(t, tt, "todo-card-float.png")
	// 展开:步骤只一份;收缩回标题+计数条;再展开恢复。
	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	waitText(t, tt, "读代码")
	if n := countText(tt, "读代码"); n != 1 {
		t.Fatalf("计划步骤只应出现一份,实际 %d: %v", n, tt.Texts())
	}
	if err := tt.Click("收缩任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	if tt.HasText("读代码") || !tt.HasText("1/2") {
		t.Fatalf("任务卡收缩应只剩标题计数: %v", tt.Texts())
	}
	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	settleOverlay(tt)
	waitText(t, tt, "读代码")
	// 宽窗入流抽屉:浮卡仍可见(<1240 覆盖时隐藏另有守卫)。
	tt.Resize(1440, 900)
	tt.Frame()
	settleOverlay(tt)
	// 打开抽屉:步骤仍只浮卡一份,抽屉内不重复。
	openTurnDetailPanel(t, tt)
	if n := countText(tt, "读代码"); n != 1 {
		t.Fatalf("打开抽屉后步骤仍应只一份,实际 %d: %v", n, tt.Texts())
	}
}
