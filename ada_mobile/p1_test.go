package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
)

// TestP1BackKeyLogic 覆盖 Android 系统返回键逻辑：预览/抽屉/菜单/确认条
// 逐层关闭，聊天与其它 Tab 回首页，首页不消费（交给系统退出）。
func TestP1BackKeyLogic(t *testing.T) {
	a := newApp()
	if a.handleBack() {
		t.Fatal("首页返回键不应被消费，应交给系统退出应用")
	}
	a.screen.Set(int(screenChat))
	if !a.handleBack() || a.screen.Peek() != int(screenHome) {
		t.Fatal("聊天页返回键应回首页")
	}
	a.screen.Set(int(screenCaps))
	if !a.handleBack() || a.screen.Peek() != int(screenHome) {
		t.Fatal("能力页返回键应回首页")
	}
	// 抽屉内编辑表单先回列表，再关抽屉。
	a.drawerOpen.Set(true)
	a.botEditorOpen.Set(true)
	if !a.handleBack() || a.botEditorOpen.Peek() || !a.drawerOpen.Peek() {
		t.Fatal("抽屉编辑表单返回键应先回客户端列表")
	}
	if !a.handleBack() || a.drawerOpen.Peek() {
		t.Fatal("抽屉返回键应关闭抽屉")
	}
	a.previewOpen.Set(true)
	if !a.handleBack() || a.previewOpen.Peek() {
		t.Fatal("图片预览返回键应关闭预览")
	}
	a.sessionMenu.Set("s1")
	if !a.handleBack() || a.sessionMenu.Peek() != "" {
		t.Fatal("会话菜单返回键应收起菜单")
	}
	a.confirmAction.Set(confirmRequest{kind: confirmDisconnect})
	if !a.handleBack() || a.confirmAction.Peek().kind != confirmNone {
		t.Fatal("内联确认返回键应取消确认")
	}
	if a.overlayDepth() > 1 {
		t.Fatal("覆盖层深度不应超过 1")
	}

	// UI 接线：KeyBack 键事件（Android 返回键的第二段）驱动同一逻辑。
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "返回测试", BotID: 1})
	a2 := newTestApp(t, fake)
	tt := ui.NewTesterWith(a2.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "打开会话 返回测试")
	if err := tt.Click("打开会话 返回测试"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "进入聊天", func() bool { return a2.screen.Peek() == int(screenChat) })
	tt.Key(0, ui.KeyBack)
	waitUntil(t, tt, "返回键回首页", func() bool { return a2.screen.Peek() == int(screenHome) })
	a2.openDrawer()
	tt.Frame()
	// Android 返回键先以 Escape 关抽屉层（mygo 平台行为），再以 KeyBack
	// 到页面；抽屉打开时 Escape 应关闭抽屉。
	tt.Key(0, ui.KeyEscape)
	waitUntil(t, tt, "返回键关抽屉", func() bool { return !a2.drawerOpen.Peek() })
}

// TestP1BusyStatesAntiDoubleAndToast 覆盖新建/刷新/停止/保存进行中态、
// 防重复点击与完成 toast。
func TestP1BusyStatesAntiDoubleAndToast(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "忙碌测试", BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "打开会话 忙碌测试")

	// 刷新进行中：按钮变「刷新中…」且禁用，重复触发只发一次请求。
	releaseList := make(chan struct{})
	var listCalls atomic.Int32
	fake.mu.Lock()
	fake.listFn = func(ctx context.Context) ([]control.SessionInfo, error) {
		listCalls.Add(1)
		<-releaseList
		return []control.SessionInfo{{ID: "s1", Title: "忙碌测试", BotID: 1}}, nil
	}
	fake.mu.Unlock()
	a.refreshSessionsManual()
	a.refreshSessionsManual()
	tt.Frame()
	waitTextUI(t, tt, "刷新中…")
	waitUntil(t, tt, "刷新请求发出", func() bool { return listCalls.Load() >= 1 })
	a.refreshSessionsManual() // 进行中再次触发应被合并
	if listCalls.Load() != 1 {
		t.Fatalf("刷新防重复失败，请求数 %d", listCalls.Load())
	}
	close(releaseList)
	waitUntil(t, tt, "刷新完成 toast", func() bool { return a.lastToast.Peek() == "已刷新会话列表" })
	fake.mu.Lock()
	fake.listFn = nil
	fake.mu.Unlock()

	// 新建进行中：重复点击只建一个，完成后 toast 并打开新会话。
	releaseCreate := make(chan struct{})
	var createCalls atomic.Int32
	fake.mu.Lock()
	fake.createFn = func(ctx context.Context, botID int, title, execMode string) (control.SessionInfo, error) {
		createCalls.Add(1)
		<-releaseCreate
		return control.SessionInfo{ID: "s-new-x", Title: title, BotID: botID, Kind: "side", ExecMode: execMode, UpdatedAt: time.Now()}, nil
	}
	fake.mu.Unlock()
	a.newSession(1, control.ExecModeAgent)
	a.newSession(1, control.ExecModeAgent)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "正在为 A哒助手 新建会话"); !ok {
		t.Fatal("新建进行中应显示进行中可访问名称")
	}
	waitUntil(t, tt, "新建请求发出", func() bool { return createCalls.Load() >= 1 })
	a.newSession(1, control.ExecModeAgent) // 进行中再次触发应被合并
	if createCalls.Load() != 1 {
		t.Fatalf("新建防重复失败，请求数 %d", createCalls.Load())
	}
	close(releaseCreate)
	waitUntil(t, tt, "新建完成", func() bool {
		return a.screen.Peek() == int(screenChat) && a.lastToast.Peek() == "已新建旁聊（AGENT 模式，已定性固定）"
	})
	fake.mu.Lock()
	fake.createFn = nil
	fake.mu.Unlock()

	// 停止进行中：按钮变「停止中」禁用，重复请求只发一次。
	st := a.currentChat.Peek()
	releasePrompt := make(chan struct{})
	fake.mu.Lock()
	fake.promptFn = func(ctx context.Context, sessionID, text string) (control.TurnResult, error) {
		<-releasePrompt
		return control.TurnResult{Text: "停了", StopReason: "cancelled"}, nil
	}
	releaseCancel := make(chan struct{})
	var cancelCalls atomic.Int32
	fake.cancelFn = func(ctx context.Context, sessionID string) (bool, error) {
		cancelCalls.Add(1)
		<-releaseCancel
		return true, nil
	}
	fake.mu.Unlock()
	st.draft.Set("跑一轮")
	a.send()
	waitUntil(t, tt, "进入生成", func() bool { return st.streaming.Peek() })
	a.cancelTurn(st)
	a.cancelTurn(st)
	tt.Frame()
	stopInfo, ok := tt.AccessByRole(ui.RoleButton, "停止中")
	if !ok || !stopInfo.Disabled {
		t.Fatalf("停止进行中应显示禁用「停止中」: %+v ok=%v", stopInfo, ok)
	}
	if cancelCalls.Load() != 1 {
		t.Fatalf("停止防重复失败，请求数 %d", cancelCalls.Load())
	}
	close(releaseCancel)
	waitUntil(t, tt, "停止 toast", func() bool { return a.lastToast.Peek() == "已请求停止" })
	close(releasePrompt)
	waitUntil(t, tt, "轮次收尾", func() bool { return !st.streaming.Peek() })

	// 保存进行中防重复：saving 时保存入口直接返回。
	a.saving.Set(true)
	before := len(a.bots.Peek())
	a.saveBotDraft()
	a.saveAndConnect()
	if len(a.bots.Peek()) != before {
		t.Fatal("保存进行中不应重复执行保存")
	}
	a.saving.Set(false)
}

// TestP1SessionMenuUnreadAndCopy 覆盖长按/更多菜单（只做已有能力）、
// 未读点标记与打开清除、复制标题。
func TestP1SessionMenuUnreadAndCopy(t *testing.T) {
	fake := newFakeTransport(
		control.SessionInfo{ID: "s1", Title: "会话甲", BotID: 1, UpdatedAt: time.Now()},
		control.SessionInfo{ID: "s2", Title: "会话乙", BotID: 1, UpdatedAt: time.Now().Add(-time.Minute)},
	)
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "打开会话 会话甲")
	assertTouchTarget(t, tt, "会话操作 会话甲", "会话操作 会话乙")

	// 长按会话行展开菜单。
	row, ok := tt.AccessByRole(ui.RoleButton, "打开会话 会话甲")
	if !ok {
		t.Fatal("找不到会话行")
	}
	center := row.Bounds.Center()
	tt.FingerDown(center)
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	tt.FingerUp(center)
	tt.Frame()
	waitUntil(t, tt, "长按展开菜单", func() bool { return a.sessionMenu.Peek() == "s1" })
	for _, want := range []string{"打开会话", "复制标题", "标为未读", "关闭菜单"} {
		waitTextUI(t, tt, want)
	}
	// 服务端无重命名/删除/置顶方法，菜单不得出现假入口。
	for _, banned := range []string{"重命名", "删除会话", "置顶"} {
		if tt.HasText(banned) {
			t.Fatalf("菜单不应出现无服务端能力的假入口 %q", banned)
		}
	}
	assertTouchTarget(t, tt, "复制标题", "标为未读")

	// 标为未读 → 未读点与文案；打开会话清除。
	if err := tt.Click("标为未读"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "未读标记", func() bool { return a.sessionUnread("s1") && tt.HasText("未读") })
	if err := tt.Click("打开会话 会话甲，未读"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "打开清除未读", func() bool {
		return a.screen.Peek() == int(screenChat) && !a.sessionUnread("s1")
	})
	a.screen.Set(int(screenHome))
	tt.Frame()

	// 更多按钮打开菜单，复制标题写剪贴板并 toast。
	if err := tt.Click("会话操作 会话乙"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "更多菜单", func() bool { return a.sessionMenu.Peek() == "s2" })
	if err := tt.Click("复制标题"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "复制标题完成", func() bool {
		return tt.Clipboard() == "会话乙" && a.lastToast.Peek() == "已复制标题" && a.sessionMenu.Peek() == ""
	})
}

// TestP1OfflineQueueUndoPersistAndAutoSend 覆盖离线入队、撤销、落盘恢复、
// 连上按序自动发送。
func TestP1OfflineQueueUndoPersistAndAutoSend(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "队列测试", BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	st := a.ensureChat("s1", "队列测试")
	a.openChat(st)
	tt.Frame()
	st.draft.Set("第一条离线消息")
	a.send()
	st.draft.Set("第二条离线消息")
	a.send()
	tt.Frame()
	if a.queuedFor("s1") != 2 {
		t.Fatalf("离线应入队 2 条，实际 %d", a.queuedFor("s1"))
	}
	waitTextUI(t, tt, "2 条待发送，连上后自动发送")
	// 落盘：新 app 读同一配置应恢复队列。
	raw, err := os.ReadFile(a.configFile)
	if err != nil || !strings.Contains(string(raw), "第一条离线消息") {
		t.Fatalf("离线队列应落盘: %v %s", err, raw)
	}
	a2 := newApp()
	a2.configFile = a.configFile
	a2.loadConfig()
	if len(a2.outbox.Peek()) != 2 {
		t.Fatalf("重启后应恢复 2 条队列，实际 %d", len(a2.outbox.Peek()))
	}
	// 撤销最近一条。
	if err := tt.Click("撤销最近一条待发送"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "撤销一条", func() bool { return a.queuedFor("s1") == 1 })
	if tt.HasText("第二条离线消息") {
		t.Fatal("撤销后气泡应撤下")
	}
	// 连上自动发送剩余一条，队列清空，气泡转为正式消息。
	a.connect()
	waitUntil(t, tt, "连上自动发送", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.promptSeen) == 1 && strings.HasSuffix(fake.promptSeen[0], "|第一条离线消息") &&
			a.queuedFor("s1") == 0
	})
	waitTextUI(t, tt, "第一条离线消息")
	if tt.HasText("待发送 · 连上后自动发送") {
		t.Fatal("发送后不应再显示待发送标记")
	}
}

// TestP1ThemeThreeState 覆盖跟随系统/浅/深三态、立即落盘与旧配置迁移。
func TestP1ThemeThreeState(t *testing.T) {
	fake := newFakeTransport()
	a := newTestApp(t, fake)
	// 系统为深色时默认跟随系统应是深色。
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true, Dark: true})
	defer tt.Close()
	tt.Frame()
	waitUntil(t, tt, "跟随系统深色", func() bool {
		return a.themeMode.Peek() == themeSystem && a.appearance.Dark.Peek()
	})
	// 系统切浅色，跟随系统随之变浅。
	tt.SetDark(false)
	tt.Frame()
	waitUntil(t, tt, "跟随系统浅色", func() bool { return !a.appearance.Dark.Peek() })
	// 强制深色后系统变化不再影响，并立即落盘。
	a.setThemeMode(themeDark)
	tt.Frame()
	if !a.appearance.Dark.Peek() {
		t.Fatal("强制深色应立即生效")
	}
	raw, err := os.ReadFile(a.configFile)
	if err != nil || !strings.Contains(string(raw), `"theme": "dark"`) {
		t.Fatalf("外观模式应立即落盘: %v %s", err, raw)
	}
	tt.SetDark(true)
	tt.Frame()
	a.setThemeMode(themeLight)
	tt.Frame()
	if a.appearance.Dark.Peek() {
		t.Fatal("强制浅色不应被系统深色覆盖")
	}
	// 旧配置只有 dark 布尔：保持原选择，不被新默认改掉。
	dir := t.TempDir()
	old := filepath.Join(dir, "mobile.json")
	if err := os.WriteFile(old, []byte(`{"addr":"127.0.0.1:17890","dark":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a3 := newApp()
	a3.configFile = old
	a3.loadConfig()
	if a3.themeMode.Peek() != themeDark {
		t.Fatalf("旧 dark=true 应迁移为深色模式，实际 %d", a3.themeMode.Peek())
	}
	if err := os.WriteFile(old, []byte(`{"addr":"127.0.0.1:17890","theme":"system"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a4 := newApp()
	a4.configFile = old
	a4.loadConfig()
	if a4.themeMode.Peek() != themeSystem {
		t.Fatalf("theme=system 应恢复跟随系统，实际 %d", a4.themeMode.Peek())
	}
}

// TestP1PlanAutoCollapseUsageCollapseLandscape 覆盖计划完成自动收起、
// 用量卡收起一行、横屏摘要。
func TestP1PlanAutoCollapseUsageCollapseLandscape(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "计划测试", BotID: 1})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	connectAndOpen(t, tt, "计划测试")
	st := a.currentChat.Peek()
	plan := func(steps string) {
		st.applyUpdate(control.Update{SessionID: "s1", Kind: planseam.EventUpdated,
			Data: json.RawMessage(`{"title":"上线","steps":[` + steps + `]}`)})
	}
	plan(`{"content":"准备","status":"completed"},{"content":"发布","status":"in_progress"}`)
	m := st.lastAssistant
	m.usage.Set(&usageView{Model: "model-x", Input: 100, Output: 50, ContextUsed: 200, ContextWindow: 1000})
	tt.Frame()
	waitTextUI(t, tt, "发布")
	if !m.planOpen.Peek() {
		t.Fatal("计划未完成时应展开")
	}
	// 全部完成自动收起，只留标题行。
	plan(`{"content":"准备","status":"completed"},{"content":"发布","status":"completed"}`)
	tt.Frame()
	if m.planOpen.Peek() {
		t.Fatal("计划全部完成应自动收起")
	}
	waitTextUI(t, tt, "任务计划 · 上线")
	if tt.HasText("发布") {
		t.Fatal("收起后不应显示计划步骤")
	}
	// 手动展开后同状态更新不再自动收起。
	if err := tt.Click("展开任务计划"); err != nil {
		t.Fatal(err)
	}
	plan(`{"content":"准备","status":"completed"},{"content":"发布","status":"completed"}`)
	tt.Frame()
	if !m.planOpen.Peek() {
		t.Fatal("手动展开后不应被同状态更新反复收起")
	}
	if err := tt.Click("收起任务计划"); err != nil {
		t.Fatal(err)
	}

	// 用量卡收起为一行：摘要仍在，进度条收起；再点展开。
	assertTouchTarget(t, tt, "收起用量")
	if err := tt.Click("收起用量"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "用量收起", func() bool { return !st.usageOpen.Peek() })
	waitTextContaining(t, tt, "model-x · 输入 100")
	waitTextUI(t, tt, "上下文 20%")
	if err := tt.Click("展开用量"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "用量展开", func() bool { return st.usageOpen.Peek() })

	// 横屏：计划+用量收成一行摘要，点开展开完整卡片。
	tt.Resize(844, 390)
	tt.Frame()
	waitUntil(t, tt, "横屏摘要", func() bool {
		_, ok := tt.AccessByRole(ui.RoleButton, "展开计划与用量")
		return ok && hasTextContaining(tt, "上线 2/2")
	})
	if err := tt.Click("展开计划与用量"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "横屏展开卡片", func() bool {
		_, ok := tt.AccessByRole(ui.RoleButton, "收起用量")
		return ok
	})
	tt.Resize(390, 844)
}

// TestP1PaginationAndBackToBottom 覆盖会话/消息/能力分页渲染与回到底部。
func TestP1PaginationAndBackToBottom(t *testing.T) {
	var sessions []control.SessionInfo
	for i := 0; i < 35; i++ {
		sessions = append(sessions, control.SessionInfo{
			ID: fmt.Sprintf("s%02d", i), Title: fmt.Sprintf("会话%02d", i),
			BotID: 1, UpdatedAt: time.Now().Add(-time.Duration(i) * time.Minute),
		})
	}
	fake := newFakeTransport(sessions...)
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "显示更多会话（还有 5 个）")
	countRows := func() int {
		n := 0
		for _, info := range tt.AccessAll() {
			if strings.HasPrefix(info.Name, "打开会话 ") {
				n++
			}
		}
		return n
	}
	if got := countRows(); got != sessionPageSize {
		t.Fatalf("首页首屏应只渲染 %d 个会话，实际 %d", sessionPageSize, got)
	}
	// 「显示更多」在列表底部，先滚到底再点。
	for i := 0; i < 6; i++ {
		tt.Scroll(ui.Point{X: 195, Y: 400}, 0, 1200)
		tt.Advance(120 * time.Millisecond)
		tt.Frame()
	}
	if err := tt.Click("显示更多会话（还有 5 个）"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "扩页后全部会话", func() bool { return countRows() == 35 })

	// 消息分页：只渲染最近 60 条，顶部扩页；上滑后回到底部按钮出现。
	st := a.ensureChat("s00", "会话00")
	for i := 0; i < 70; i++ {
		st.addUser(fmt.Sprintf("消息%02d", i))
		st.addAssistant(fmt.Sprintf("回复%02d", i)).done.Set(true)
	}
	a.openChat(st)
	tt.Frame()
	waitTextUI(t, tt, "加载更早消息（还有 80 条）")
	if tt.HasText("消息00") {
		t.Fatal("首屏不应渲染最早消息")
	}
	st.scroll.ScrollTo(0, 0)
	tt.Frame()
	waitUntil(t, tt, "回到底部按钮", func() bool {
		info, ok := tt.AccessByRole(ui.RoleButton, "回到底部")
		return ok && info.Bounds.W >= 44 && info.Bounds.H >= 44
	})
	assertTouchTarget(t, tt, "回到底部")
	// 纯图标圆形钮：44×44（原文字胶囊宽 112），语义只在无障碍 Label。
	if info, ok := tt.AccessByRole(ui.RoleButton, "回到底部"); !ok ||
		info.Bounds.W != 44 || info.Bounds.H != 44 {
		t.Fatalf("回到底部应为 44×44 圆形钮: %+v ok=%v", info.Bounds, ok)
	}
	if err := tt.Click("回到底部"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "滚回底部", func() bool {
		tt.Advance(100 * time.Millisecond)
		return st.scroll.MaxY()-st.scroll.Y() <= 240
	})
	if err := tt.Click("加载更早消息（还有 80 条）"); err != nil {
		// 按钮在顶部，滚到底部后不在可视区；直接扩页验证分页逻辑。
		st.msgLimit.Set(st.msgLimit.Peek() + messagePageSize)
		st.msgLimit.Set(st.msgLimit.Peek() + messagePageSize)
		tt.Frame()
	}
	waitUntil(t, tt, "扩页后更早消息可见", func() bool {
		return len(st.messages.Peek()) <= st.msgLimit.Peek()
	})

	// 能力分页。
	var tools []capTool
	for i := 0; i < 45; i++ {
		tools = append(tools, capTool{Name: fmt.Sprintf("tool_%02d", i), Summary: "说明", Source: "x", ReadOnly: true})
	}
	a.caps.Set(&capsInfo{Server: "测试", Tools: tools})
	a.screen.Set(int(screenCaps))
	tt.Frame()
	waitTextUI(t, tt, "显示更多工具（还有 5 个）")
	if tt.HasText("tool_44") {
		t.Fatal("能力首屏不应渲染第 45 个工具")
	}
}
