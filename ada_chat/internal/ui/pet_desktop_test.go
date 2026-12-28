package ui_test

// 桌面宠物独立窗口：应用启动即显示的窗口.pet 槽位组件（透明置顶窗口视图）。
// 收起态是大猫头像 + 气泡；点击展开精简对话面板，可切机器人、发消息、看回复，
// 也能请求还原主窗口与收起面板。

import (
	mygoui "github.com/egoist/mygo/ui"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestDesktopPetRendersMarkdown 守住桌面宠物消息区走 Markdown 渲染：
// 列表、行内代码、围栏代码块和粗体不再以源码标记直接显示，同时保留消息全文。
func TestDesktopPetRendersMarkdown(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小蓝", State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Messages = []*app.Message{
		{ID: 1, Role: app.RoleAssistant, Text: "# 标题\n\n- **列表项**\n- 行内 `code`\n\n```go\nfmt.Println(\"hi\")\n```"},
	}
	h := todoHost(t, a)
	h.Publish(a)
	v := ui.NewDesktopPetWindow(a)
	v.SetPlugins(h)
	tt := hostui.NewTester(v.Root(), ui.PetWindowCollapsedWidth, ui.PetWindowCollapsedHeight)
	tt.Frame()
	if err := h.Open("pet-buddy"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "点我聊天")
	if err := tt.Click("点我聊天"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20 && !tt.HasText("选一个机器人"); i++ {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("选一个机器人") {
		t.Fatalf("点击宠物应展开对话面板: %v", tt.Texts())
	}
	et := hostui.NewTester(v.Root(), ui.PetWindowExpandedWidth, ui.PetWindowExpandedHeight)
	et.Frame()
	waitHasText(t, et, "标题")
	all := strings.Join(et.Texts(), "\n")
	if !strings.Contains(all, "列表项") {
		t.Fatalf("Markdown 列表项未显示: %s", all)
	}
	for _, raw := range []string{"**列表项**", "`code`", "```go"} {
		if strings.Contains(all, raw) {
			t.Fatalf("Markdown 源标记 %q 不应直接显示: %s", raw, all)
		}
	}
	if !strings.Contains(all, "fmt.Println") {
		t.Fatalf("代码块内容缺失: %s", all)
	}
	shot(t, et, "pet-desktop-markdown.png")
}

func TestDesktopPetWindowView(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{
		{ID: 1, Name: "小橘", State: app.BotRunning},
		{ID: 2, Name: "小蓝", State: app.BotRunning},
	}
	a.Sessions[0].BotID = 2
	eng := &petEngine{a: a, botID: 2}
	a.Engine = eng

	h := todoHost(t, a)
	shows := 0
	var panelStates []bool
	h.SetMainWindowHooks(
		func() { shows++ },
		func(open bool) bool { panelStates = append(panelStates, open); return true },
	)
	h.Publish(a)

	v := ui.NewDesktopPetWindow(a)
	v.SetPlugins(h)
	tt := hostui.NewTester(v.Root(), ui.PetWindowCollapsedWidth, ui.PetWindowCollapsedHeight)
	tt.Frame()
	// 宿主显示宠物窗口时发 open 事件，组件才刷新并开始轮询。
	if err := h.Open("pet-buddy"); err != nil {
		t.Fatalf("发送 open 事件失败: %v", err)
	}
	waitText(t, tt, "小宠")
	waitText(t, tt, "桌面上陪你")
	waitText(t, tt, "点我和机器人聊天")
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "点我聊天"); !ok {
		t.Fatalf("收起态宠物应有可聚焦的按钮语义，不能只能点静态文本: %+v", tt.AccessAll())
	}
	shot(t, tt, "pet-desktop-collapsed.png")

	// 点击宠物展开面板：请求宿主把窗口切成展开尺寸。
	if err := tt.Click("点我聊天"); err != nil {
		t.Fatalf("点击宠物失败: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(panelStates) == 0 {
		tt.Advance(30 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if len(panelStates) == 0 || !panelStates[0] {
		t.Fatalf("展开面板应通知宿主 setPetPanel(true): %v", panelStates)
	}

	// 展开态窗口尺寸下绘制同一视图，完成选机器人/输入/查看回复。
	et := hostui.NewTester(v.Root(), ui.PetWindowExpandedWidth, ui.PetWindowExpandedHeight)
	et.Frame()
	for _, want := range []string{"小宠", "选择形象", "选一个机器人", "和小橘聊天", "和小蓝聊天"} {
		waitText(t, et, want)
	}
	if _, ok := et.AccessByRole(mygoui.RoleButton, "和小橘聊天，运行中，已选中"); !ok {
		t.Fatalf("当前机器人应有 button + 已选中语义: %+v", et.AccessAll())
	}
	if err := et.Click("选择形象"); err != nil {
		t.Fatalf("打开形象下拉失败: %v", err)
	}
	waitText(t, et, "小狗")
	// 切换宠物形象：写入偏好并立即换图标/名称。
	if err := et.Click("小狗"); err != nil {
		t.Fatalf("选择宠物形象失败: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && a.Prefs.PetStyle != "dog" {
		et.Advance(30 * time.Millisecond)
		et.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if a.Prefs.PetStyle != "dog" {
		t.Fatalf("选择形象后偏好应为 dog，实际 %q", a.Prefs.PetStyle)
	}
	if err := et.Click("和小蓝聊天"); err != nil {
		t.Fatalf("选择机器人失败: %v", err)
	}
	et.Advance(80 * time.Millisecond)
	et.Frame()
	waitText(t, et, "想和「小蓝」聊点什么？")
	if _, ok := et.AccessByRole(mygoui.RoleButton, "和小蓝聊天，运行中，已选中"); !ok {
		t.Fatalf("切换后新机器人应暴露已选中语义: %+v", et.AccessAll())
	}

	var field mygoui.AccessInfo
	foundField := false
	for _, ai := range et.AccessAll() {
		if ai.Role == mygoui.RoleTextField && ai.Placeholder == "对小宠说点什么…" {
			field, foundField = ai, true
			break
		}
	}
	if !foundField {
		t.Fatalf("找不到桌面宠物输入框: %v", et.Texts())
	}
	et.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
	et.Type("你好小宠")
	et.Frame()
	var sendBtn mygoui.AccessInfo
	foundSend := false
	for _, ai := range et.AccessAll() {
		if ai.Role == mygoui.RoleButton && ai.Name == "发送" &&
			ai.Bounds.Y > field.Bounds.Y-10 && ai.Bounds.Y < field.Bounds.Y+field.Bounds.H {
			sendBtn, foundSend = ai, true
			break
		}
	}
	if !foundSend {
		t.Fatalf("找不到桌面宠物发送按钮: %v", et.Texts())
	}
	et.ClickAt(sendBtn.Bounds.X+sendBtn.Bounds.W/2, sendBtn.Bounds.Y+sendBtn.Bounds.H/2)
	et.Frame()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(eng.send) == 0 {
		et.Advance(30 * time.Millisecond)
		et.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if len(eng.send) != 1 || eng.send[0] != "你好小宠" {
		t.Fatalf("消息没有送到所选机器人: %v", eng.send)
	}
	waitText(t, et, "我")
	waitText(t, et, "喵～我听到啦")
	for i := 0; i < 5; i++ {
		et.Advance(40 * time.Millisecond)
		et.Frame()
	}
	shot(t, et, "pet-desktop-expanded.png")

	// 主窗按钮请求还原主窗口；收起按钮把面板尺寸切回收起态。
	if err := et.Click("主窗"); err != nil {
		t.Fatalf("点主窗按钮失败: %v", err)
	}
	// 插件事件经 JS loop 异步派发,等 showMain 真的被调用再断言次数。
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && shows == 0 {
		et.Advance(30 * time.Millisecond)
		et.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if shows != 1 {
		t.Fatalf("主窗按钮应调用 showMain 一次: %d", shows)
	}
	if err := et.Click("收起"); err != nil {
		t.Fatalf("点收起按钮失败: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(panelStates) < 2 {
		et.Advance(30 * time.Millisecond)
		et.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if len(panelStates) < 2 || panelStates[1] {
		t.Fatalf("收起面板应通知宿主 setPetPanel(false): %v", panelStates)
	}
}

// TestDesktopPetAllSessionsAndPushWhileClosed 守住桌面小宠也看该机器人全部会话：
// 两个会话的答复同时显示并带来源；停止轮询后其它会话结束仍靠 chat.result 推送换气泡。
func TestDesktopPetAllSessionsAndPushWhileClosed(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小橘", State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	a.Sessions[0].Title = "会话一"
	a.Sessions[0].Messages = []*app.Message{
		{ID: 101, Role: app.RoleAssistant, Text: "会话一结果", At: time.Now().Add(-2 * time.Minute)},
	}
	a.Sessions = append(a.Sessions, &app.Session{
		ID: 2, BotID: 1, Title: "会话二", Updated: time.Now().Add(-time.Minute),
		Messages: []*app.Message{{ID: 102, Role: app.RoleAssistant, Text: "会话二结果", At: time.Now().Add(-time.Minute)}},
	})
	h := todoHost(t, a)
	h.SetMainWindowHooks(func() {}, func(open bool) bool { return true })
	h.Publish(a)
	v := ui.NewDesktopPetWindow(a)
	v.SetPlugins(h)
	tt := hostui.NewTester(v.Root(), ui.PetWindowCollapsedWidth, ui.PetWindowCollapsedHeight)
	tt.Frame()
	if err := h.Open("pet-buddy"); err != nil {
		t.Fatal(err)
	}
	waitText(t, tt, "点我聊天")
	if err := tt.Click("点我聊天"); err != nil {
		t.Fatalf("展开桌面宠物失败: %v", err)
	}
	et := hostui.NewTester(v.Root(), ui.PetWindowExpandedWidth, ui.PetWindowExpandedHeight)
	et.Frame()
	waitText(t, et, "选一个机器人")
	for _, want := range []string{"会话一结果", "会话二结果", "会话二"} {
		waitText(t, et, want)
	}
	shot(t, et, "pet-desktop-all-sessions.png")
	if err := et.Click("收起"); err != nil {
		t.Fatalf("收起桌面宠物面板失败: %v", err)
	}
	waitNoText(t, et, "选一个机器人")
	// 模拟窗口隐藏：宿主发 window.close，轮询停止；结果仍应由事件推送换气泡。
	h.NotifyWindowClosed("pet-buddy")
	s2 := a.SessionByID(2)
	turn := 9002
	s2.Messages = append(s2.Messages, &app.Message{
		ID: turn, Role: app.RoleAssistant, Streaming: true, At: time.Now(),
	})
	s2.Updated = time.Now()
	a.BotDelta(1, turn, "桌面收着也收到的新结果")
	a.BotTurnDone(1, turn, "桌面收着也收到的新结果")
	ct := hostui.NewTester(v.Root(), ui.PetWindowCollapsedWidth, ui.PetWindowCollapsedHeight)
	ct.Frame()
	deadline := time.Now().Add(3 * time.Second)
	found := false
	for time.Now().Before(deadline) && !found {
		ct.Advance(20 * time.Millisecond)
		ct.Frame()
		time.Sleep(10 * time.Millisecond)
		for _, ai := range ct.AccessAll() {
			if ai.Role == mygoui.RoleButton && strings.Contains(ai.Name, "桌面收着也收到的新结果") {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatalf("桌面小宠在停止轮询后没有收到其它会话的结果推送: %v", ct.Texts())
	}
}
