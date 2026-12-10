package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// composerInput 取输入框的可见盒子:队列浮层的几何断言拿它当参照。
func composerInput(t *testing.T, tt *mui.Tester, label string) mui.Rect {
	t.Helper()
	area, ok := tt.AccessByRole(mui.RoleTextField, label)
	if !ok {
		t.Fatalf("找不到输入框 %q", label)
	}
	return area.Bounds
}

// TestComposerShowsQueue 守住输入框上方浮动的「待发送」面板与单条移除。
func TestComposerShowsQueue(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].Messages = []*app.Message{{ID: 1, Role: app.RoleAssistant, Streaming: true}}
	a.Sessions[0].Queue = []string{"下一条消息", "再下一条"}

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1000, 820)
	tt.Frame()
	tt.Frame() // 浮层位置取卡片上一帧高度,第二帧才是稳的

	if _, ok := tt.Find("待发送 2 条"); !ok {
		t.Fatalf("输入框上方应显示待发送数量")
	}
	if _, ok := tt.Find("下一条消息"); !ok {
		t.Fatalf("应显示排队消息内容")
	}
	shot(t, tt, "composer-queue.png")

	// 队列面板整块在输入框上方:它的底边不能压到输入框的上沿。
	queue, _ := tt.Find("待发送 2 条")
	input := composerInput(t, tt, "给 机器人 发消息")
	if queue.Y+queue.H > input.Y {
		t.Fatalf("待发送面板应在输入框上方:面板底 %.1f,输入框顶 %.1f", queue.Y+queue.H, input.Y)
	}

	if err := tt.Click("移除排队消息"); err != nil {
		t.Fatalf("移除排队消息失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if len(a.Sessions[0].Queue) != 1 || a.Sessions[0].Queue[0] != "再下一条" {
		t.Fatalf("移除后队列应只剩一条: %+v", a.Sessions[0].Queue)
	}
	if _, ok := tt.Find("待发送 1 条"); !ok {
		t.Fatalf("移除后数量应更新")
	}
}

// TestQueueDoesNotSqueezeComposer 守住「浮层不进布局」:队列再长也不改变
// 输入框的高度与位置——这正是把队列从卡片里搬出去的目的。
func TestQueueDoesNotSqueezeComposer(t *testing.T) {
	build := func(queue []string) mui.Rect {
		a := baseApp(t)
		a.Sessions[0].Messages = []*app.Message{{ID: 1, Role: app.RoleAssistant, Streaming: true}}
		a.Sessions[0].Queue = queue
		u := ui.New(a)
		tt := mui.NewTester(u.Root, 1000, 820)
		tt.Frame()
		tt.Frame()
		return composerInput(t, tt, "给 机器人 发消息")
	}

	empty := build(nil)
	many := build([]string{"一", "二", "三", "四"})
	if empty != many {
		t.Fatalf("排队消息不应改变输入框:无队列 %+v,四条队列 %+v", empty, many)
	}
}
