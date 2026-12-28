package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// composerInput 取输入框的可见盒子:队列浮层的几何断言拿它当参照。
func composerInput(t *testing.T, tt *hostui.Tester, label string) mygoui.Rect {
	t.Helper()
	area, ok := tt.AccessByRole(mygoui.RoleTextField, label)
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
	tt := hostui.NewTester(u.Root(), 1000, 820)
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
	build := func(queue []string) mygoui.Rect {
		a := baseApp(t)
		a.Sessions[0].Messages = []*app.Message{{ID: 1, Role: app.RoleAssistant, Streaming: true}}
		a.Sessions[0].Queue = queue
		u := ui.New(a)
		tt := hostui.NewTester(u.Root(), 1000, 820)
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

// busyComposerApp 造一个正在生成、已经绑定机器人的会话，用来走真实的
// 输入框按键与按钮排队路径（App 层 Send 测试直接改 Draft，不经过编辑器）。
func busyComposerApp(t *testing.T) *app.App {
	t.Helper()
	a := baseApp(t)
	a.Prefs.EnterToSend = false
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{{ID: 1, Role: app.RoleAssistant, At: time.Now(), Streaming: true}}
	return a
}

// TestComposerQueuesTypedMessageWithShortcut 守住真实键盘路径：默认
// Cmd/Ctrl+Enter 排队，取的是编辑器里此刻的文本而不是上一帧的旧绑定值；
// 输入后立刻按快捷键（中间不插 Frame）也必须把「测试」完整排进队列并清空输入框。
func TestComposerQueuesTypedMessageWithShortcut(t *testing.T) {
	a := busyComposerApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Cmd/Ctrl+Enter 排队") {
		t.Fatalf("默认发送方式应提示 Ctrl/Cmd+Enter 排队: %v", tt.Texts())
	}
	area, ok := tt.AccessByRole(mygoui.RoleTextField, "给 小A 发消息")
	if !ok {
		t.Fatal("找不到正在生成会话的输入框")
	}
	tt.ClickAt(area.Bounds.X+area.Bounds.W/2, area.Bounds.Y+area.Bounds.H/2)
	tt.Type("测试")
	// 关键：这里刻意不 Frame。编辑器的文本领先于绑定值，提交逻辑必须读 k.Text()。
	tt.Key(mygoui.Cmd, mygoui.KeyEnter)
	tt.Frame()
	tt.Frame()
	queue := a.Sessions[0].Queue
	if len(queue) != 1 || queue[0] != "测试" {
		t.Fatalf("Cmd/Ctrl+Enter 应立即把「测试」排入队列, 实际 %+v（草稿 %q）", queue, a.Draft)
	}
	if a.Draft != "" {
		t.Fatalf("入队后应清空绑定草稿: %q", a.Draft)
	}
	if !tt.HasText("待发送 1 条") || !tt.HasText("测试") {
		t.Fatalf("入队后应在输入框上方显示待发送面板: %v", tt.Texts())
	}
	if area, ok := tt.AccessByRole(mygoui.RoleTextField, "给 小A 发消息"); !ok || area.Value != "" {
		t.Fatalf("入队后编辑器本身也应清空: ok=%v value=%q", ok, area.Value)
	}
}

// TestComposerQueuesWithButtonWhileBusy 守住生成中带草稿时发送按钮变成
// 「加入排队」：点击立即入队，同时仍保留独立的「停止生成」按钮。
func TestComposerQueuesWithButtonWhileBusy(t *testing.T) {
	a := busyComposerApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 820)
	tt.Frame()
	tt.Frame()
	area, ok := tt.AccessByRole(mygoui.RoleTextField, "给 小A 发消息")
	if !ok {
		t.Fatal("找不到正在生成会话的输入框")
	}
	tt.ClickAt(area.Bounds.X+area.Bounds.W/2, area.Bounds.Y+area.Bounds.H/2)
	tt.Type("测试")
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "加入排队"); !ok {
		t.Fatalf("生成中输入文字后应显示可点击的「加入排队」按钮: %v", tt.AccessAll())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "停止生成"); !ok {
		t.Fatal("显示加入排队时仍应保留独立的停止生成按钮")
	}
	shot(t, tt, "composer-busy-typed.png")
	if err := tt.Click("加入排队"); err != nil {
		t.Fatalf("点加入排队失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	queue := a.Sessions[0].Queue
	if len(queue) != 1 || queue[0] != "测试" {
		t.Fatalf("点加入排队应立即入队: %+v（草稿 %q）", queue, a.Draft)
	}
	if a.Draft != "" {
		t.Fatalf("入队后应清空草稿: %q", a.Draft)
	}
	if !tt.HasText("待发送 1 条") {
		t.Fatalf("入队后应显示待发送面板: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "停止生成"); !ok {
		t.Fatal("入队清空输入后仍应保留停止生成按钮")
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "加入排队"); ok {
		t.Fatal("草稿已清空时不应继续显示加入排队按钮")
	}
	shot(t, tt, "composer-queued.png")
}
