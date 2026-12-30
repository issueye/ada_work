package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// seedUIQueue 给夹具会话种排队用户消息（批 5：Queued
// 信封+气泡投影，旧 Session.Queue 直构整删）。
func seedUIQueue(t *testing.T, a *app.App, texts ...string) {
	t.Helper()
	if len(a.Bots) == 0 {
		a.Bots = []*app.Bot{{ID: 1, Name: "机器人", Workspace: t.TempDir(), State: app.BotRunning}}
	}
	a.Sessions[0].BotID = a.Bots[0].ID
	for _, text := range texts {
		if !a.Enqueue(text) {
			t.Fatalf("种排队消息 %q 失败", text)
		}
	}
}

// queuedUITexts 返回队列条待发送文本投影。
func queuedUITexts(a *app.App) []string {
	var out []string
	for _, e := range a.MailboxQueueViewOf(a.Sessions[0].ID).Entries {
		if e.State == app.MailboxPending {
			out = append(out, e.Text)
		}
	}
	return out
}

// composerInput 取输入框的可见盒子:队列浮层的几何断言拿它当参照。
func composerInput(t *testing.T, tt *hostui.Tester, label string) mygoui.Rect {
	t.Helper()
	area, ok := tt.AccessByRole(mygoui.RoleTextField, label)
	if !ok {
		t.Fatalf("找不到输入框 %q", label)
	}
	return area.Bounds
}

// TestSidebarQueueOpensModal 守住队列入口在左侧栏「任务」
// 上方：对话区输入框上方不再放队列条，点击「队列」弹窗
// 展示明细（状态/改道/撤回）。
func TestSidebarQueueOpensModal(t *testing.T) {
	a := baseApp(t)
	a.Sessions[0].Messages = []*app.Message{{ID: 1, Role: app.RoleAssistant, Streaming: true}}
	seedUIQueue(t, a, "下一条消息", "再下一条")

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 820)
	tt.Frame()
	tt.Frame()
	if tt.HasText("待消费 2 条：用户 2") {
		t.Fatalf("对话区不应再放队列条: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "队列"); !ok {
		t.Fatalf("侧栏应有队列入口: %v", tt.AccessAll())
	}
	if err := tt.Click("队列"); err != nil {
		t.Fatalf("点开队列弹窗失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"待消费 2 条：用户 2 · 待发送 2 条", "下一条消息",
		"排队中 · 本轮结束后发送"} {
		if !tt.HasText(want) {
			t.Fatalf("队列弹窗应显示 %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "改道插话"); !ok {
		t.Fatalf("排队条目应可改道插话: %v", tt.AccessAll())
	}
	shot(t, tt, "sidebar-queue-modal.png")
	// 撤回是不可逆动作:先武装内联确认,点「确认撤回」才执行。
	if err := tt.Click("撤回排队消息（需确认，原文回填输入框）"); err != nil {
		t.Fatalf("武装撤回确认失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := queuedUITexts(a); len(got) != 2 {
		t.Fatalf("武装确认不应撤回: %+v", got)
	}
	if err := tt.Click("确认撤回"); err != nil {
		t.Fatalf("确认撤回失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if got := queuedUITexts(a); len(got) != 1 || got[0] != "再下一条" {
		t.Fatalf("移除后队列应只剩一条: %+v", got)
	}
	if !tt.HasText("待发送 1 条") {
		t.Fatalf("移除后弹窗数量应更新: %v", tt.Texts())
	}
	if a.Draft != "下一条消息" {
		t.Fatalf("撤回原文应回填草稿: %q", a.Draft)
	}
}

// TestQueueDoesNotSqueezeComposer 守住「浮层不进布局」:队列再长也不改变
// 输入框的高度与位置——这正是把队列从卡片里搬出去的目的。
func TestQueueDoesNotSqueezeComposer(t *testing.T) {
	build := func(queue []string) mygoui.Rect {
		a := baseApp(t)
		a.Sessions[0].Messages = []*app.Message{{ID: 1, Role: app.RoleAssistant, Streaming: true}}
		seedUIQueue(t, a, queue...)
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
// 输入框按键与按钮插话路径（App 层 Send 测试直接改 Draft，不经过编辑器）。
// 夹具无引擎:插话注入失败明示后排队兜底,队列断言即兜底落点;
// 注入成功路径由 app 层 TestSendSteerMainInjectsOrQueuesWithNotice 守。
func busyComposerApp(t *testing.T) *app.App {
	t.Helper()
	a := baseApp(t)
	a.Prefs.EnterToSend = false
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{{ID: 1, Role: app.RoleAssistant, At: time.Now(), Streaming: true}}
	return a
}

// TestComposerSteerTypedMessageWithShortcut 守住真实键盘路径：生成中
// 默认 Cmd/Ctrl+Enter 插话(提示明示插话不排队)，取的是编辑器里此刻
// 的文本而不是上一帧的旧绑定值；输入后立刻按快捷键（中间不插 Frame）
// 也必须把「测试」完整送出并清空输入框(无引擎注入失败排队兜底)。
func TestComposerSteerTypedMessageWithShortcut(t *testing.T) {
	a := busyComposerApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 820)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Cmd/Ctrl+Enter 插话") {
		t.Fatalf("生成中默认应提示 Ctrl/Cmd+Enter 插话: %v", tt.Texts())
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
	queue := queuedUITexts(a)
	if len(queue) != 1 || queue[0] != "测试" {
		t.Fatalf("Cmd/Ctrl+Enter 插话注入失败应排队兜底「测试」, 实际 %+v（草稿 %q）", queue, a.Draft)
	}
	if a.Draft != "" {
		t.Fatalf("入队后应清空绑定草稿: %q", a.Draft)
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "队列"); !ok {
		t.Fatalf("入队后侧栏应有队列入口: %v", tt.AccessAll())
	}
	if area, ok := tt.AccessByRole(mygoui.RoleTextField, "给 小A 发消息"); !ok || area.Value != "" {
		t.Fatalf("入队后编辑器本身也应清空: ok=%v value=%q", ok, area.Value)
	}
}

// TestComposerSteerButtonWhileBusy 守住生成中带草稿时发送键作
// 「插话」：点击按 chip 去向 steer(无引擎注入失败排队兜底)，
// 同时仍保留独立的「停止生成」按钮;chip 明示去向可改道。
func TestComposerSteerButtonWhileBusy(t *testing.T) {
	a := busyComposerApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 820)
	tt.Frame()
	tt.Frame()
	// 发送键始终在:生成中无草稿也是「插话」键(禁用),不变
	// 停止/排队键;停止是独立入口。
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "插话"); !ok {
		t.Fatalf("生成中无草稿也应保留插话发送键: %v", tt.AccessAll())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "停止生成"); !ok {
		t.Fatal("生成中应有独立停止入口")
	}
	area, ok := tt.AccessByRole(mygoui.RoleTextField, "给 小A 发消息")
	if !ok {
		t.Fatal("找不到正在生成会话的输入框")
	}
	tt.ClickAt(area.Bounds.X+area.Bounds.W/2, area.Bounds.Y+area.Bounds.H/2)
	tt.Type("测试")
	tt.Frame()
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "插话"); !ok {
		t.Fatalf("生成中输入文字后应显示可点击的「插话」按钮: %v", tt.AccessAll())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "停止生成"); !ok {
		t.Fatal("显示插话时仍应保留独立的停止生成按钮")
	}
	if !tt.HasText("去向:插话注入当前轮 · 下一步读到") {
		t.Fatalf("chip 应明示默认插话去向: %v", tt.Texts())
	}
	shot(t, tt, "composer-busy-typed.png")
	if err := tt.Click("插话"); err != nil {
		t.Fatalf("点插话失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	queue := queuedUITexts(a)
	if len(queue) != 1 || queue[0] != "测试" {
		t.Fatalf("点插话注入失败应排队兜底: %+v（草稿 %q）", queue, a.Draft)
	}
	if a.Draft != "" {
		t.Fatalf("入队后应清空草稿: %q", a.Draft)
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "队列"); !ok {
		t.Fatalf("入队后侧栏应有队列入口: %v", tt.AccessAll())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "停止生成"); !ok {
		t.Fatal("插话清空输入后仍应保留停止生成按钮")
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "插话"); !ok {
		t.Fatal("草稿清空后发送键仍应在(禁用态),不消失不变停止键")
	}
	shot(t, tt, "composer-queued.png")
}

// TestQueueModalShowsSteerLog 守住队列弹窗展示已插话条目:
// 发送后消息进队列条可见状态与去向(已注入当前轮),与排队
// 条目同条,不挂钩发送按钮。
func TestQueueModalShowsSteerLog(t *testing.T) {
	a := busyComposerApp(t)
	a.Sessions[0].Messages[0].Parts = []app.Part{
		{Kind: app.PartContext, Text: "插话", Detail: "【用户插话】重点看移动端\n(用户在生成中插话)"},
	}
	seedUIQueue(t, a, "排队的一条")
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1000, 820)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("队列"); err != nil {
		t.Fatalf("点开队列弹窗失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"待发送 1 条 · 已插话 1 条", "重点看移动端",
		"已注入当前轮 · 下一步读到", "排队的一条", "排队中 · 本轮结束后发送"} {
		if !tt.HasText(want) {
			t.Fatalf("队列弹窗应显示 %q: %v", want, tt.Texts())
		}
	}
}
