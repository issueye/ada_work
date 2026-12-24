package main

import (
	"context"
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// TestRemainingText 覆盖审批/提问卡片倒计时文案。
func TestRemainingText(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cases := []struct {
		left time.Duration
		want string
	}{
		{25 * time.Second, "剩余 25 秒"},
		{0, "剩余 0 秒"},
		{-3 * time.Second, "剩余 0 秒"},
		{125 * time.Second, "剩余 2 分 05 秒"},
		{15 * time.Minute, "剩余 15 分 00 秒"},
	}
	for _, c := range cases {
		if got := remainingText(now.Add(c.left), now.Unix()); got != c.want {
			t.Fatalf("remainingText(%v)=%q want %q", c.left, got, c.want)
		}
	}
}

// TestPermissionTimeoutNoticeAndNotify 覆盖：非当前页到达审批发通知、
// 超时按取消回传且在会话内留注记（不再静默消失）。
func TestPermissionTimeoutNoticeAndNotify(t *testing.T) {
	old := permissionTimeout
	permissionTimeout = 300 * time.Millisecond
	defer func() { permissionTimeout = old }()

	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	notes := newNoteRecorder()
	a.notifier = notes
	a.screen.Set(int(screenCaps)) // 不在对话页，应收到通知

	raw, _ := json.Marshal(control.PermissionRequest{
		SessionID: "s1", Tool: "shell", Title: "运行 rm 命令",
	})
	done := make(chan any, 1)
	go func() {
		dec, err := a.handlePermission(context.Background(), raw)
		if err != nil {
			t.Error(err)
		}
		done <- dec
	}()

	select {
	case msg := <-notes.ch:
		if msg.SessionID != "s1" || !strings.Contains(msg.Title, "需要你处理") || msg.Subtitle != "需要审批" {
			t.Fatalf("审批通知不符: %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("非当前页到达审批应发本地通知")
	}

	select {
	case dec := <-done:
		d, ok := dec.(control.PermissionDecision)
		if !ok || !d.Cancelled {
			t.Fatalf("超时应按取消回传: %+v", dec)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("审批超时未返回")
	}
	if n := len(a.permissions.Peek()); n != 0 {
		t.Fatalf("超时后待审批应清空，实际 %d", n)
	}
	st := a.chats["s1"]
	if st == nil || len(st.notices.Peek()) != 1 ||
		!strings.Contains(st.notices.Peek()[0], "需要审批的操作已超时取消") {
		t.Fatalf("超时应在会话内留注记: %+v", st)
	}
}

// TestAskTimeoutNotice 覆盖提问超时：按取消回传、留注记、发通知。
func TestAskTimeoutNotice(t *testing.T) {
	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	notes := newNoteRecorder()
	a.notifier = notes
	a.appActive.Set(false) // 后台也应通知

	raw := json.RawMessage(`{"sessionId":"s9","timeoutSeconds":1,"questions":[` +
		`{"id":"q1","question":"选哪个方案？","options":[{"id":"a","label":"甲"}]}]}`)
	done := make(chan any, 1)
	go func() {
		resp, err := a.handleAsk(context.Background(), raw)
		if err != nil {
			t.Error(err)
		}
		done <- resp
	}()
	select {
	case msg := <-notes.ch:
		if msg.Subtitle != "提问" || msg.SessionID != "s9" {
			t.Fatalf("提问通知不符: %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("后台到达提问应发本地通知")
	}
	select {
	case resp := <-done:
		m, ok := resp.(map[string]any)
		if !ok || m["outcome"] != "cancelled" {
			t.Fatalf("提问超时应按取消回传: %+v", resp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("提问超时未返回")
	}
	st := a.chats["s9"]
	if st == nil || len(st.notices.Peek()) != 1 ||
		!strings.Contains(st.notices.Peek()[0], "提问已超时取消") {
		t.Fatalf("提问超时应留注记: %+v", st)
	}
}

// TestPendingBadgeAndCountdownUI 覆盖底部 Tab 角标与审批卡倒计时渲染。
func TestPendingBadgeAndCountdownUI(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "长任务", UpdatedAt: time.Now()})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")

	// 在能力页时来一项审批：对话 Tab 应出现角标且无障碍名带待确认数。
	if err := tt.Click("能力"); err != nil {
		t.Fatal(err)
	}
	a.permissions.Set([]*permissionPrompt{{
		req:      control.PermissionRequest{SessionID: "s1", Tool: "shell", Title: "运行命令"},
		reply:    make(chan control.PermissionDecision, 1),
		deadline: time.Now().Add(25 * time.Second),
	}})
	a.clock.Set(time.Now().Unix())
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTab, "对话，1 项待确认"); !ok {
		t.Fatalf("对话 Tab 应带待确认角标: %+v", tt.AccessAll())
	}
	shotUI(t, tt, "mobile-pending-badge.png")

	// 进会话看审批卡倒计时。
	if err := tt.Click("对话，1 项待确认"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("打开会话 长任务"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "审批卡倒计时", func() bool {
		return hasTextContaining(tt, "需要审批") && hasTextContaining(tt, "剩余")
	})
	shotUI(t, tt, "mobile-permission-countdown.png")
}

// TestInlineConfirmGates 覆盖内联确认触发条件：有待审批/草稿时切换、断开、
// 编辑当前客户端保存都先确认；无待处理事项时一键直达。
func TestInlineConfirmGates(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "会话", UpdatedAt: time.Now()})
	a := newTestApp(t, fake)
	a.bots.Set([]botProfile{
		{ID: "default", Name: "办公室电脑", Mode: modeNameLAN, Addr: "192.168.1.10:17890"},
		{ID: "bot-2", Name: "测试机", Mode: modeNameLAN, Addr: "192.168.1.20:17890"},
	})
	a.activeBot.Set("default")
	a.applyProfile(a.bots.Peek()[0])
	a.status.Set(statusConnected)

	st := a.ensureChat("s1", "会话")
	st.draft.Set("还没发完的草稿")

	// 有草稿时切换客户端：先内联确认，当前客户端不变；取消后仍不变。
	a.switchBot("bot-2")
	if req := a.confirmAction.Peek(); req.kind != confirmSwitchBot || req.botID != "bot-2" {
		t.Fatalf("有草稿切换应先内联确认: %+v", req)
	}
	if a.activeBot.Peek() != "default" {
		t.Fatal("确认前不应切换客户端")
	}
	if text := a.confirmText(a.confirmAction.Peek()); !strings.Contains(text, "草稿已保存") {
		t.Fatalf("确认文案应说明草稿已保存: %q", text)
	}
	a.cancelPendingAction()
	if a.activeBot.Peek() != "default" || a.confirmAction.Peek().kind != confirmNone {
		t.Fatal("取消后不应切换且确认条应收起")
	}

	// 有草稿时断开：先确认；确认后真正断开。
	a.requestDisconnect()
	if a.confirmAction.Peek().kind != confirmDisconnect || a.status.Peek() != statusConnected {
		t.Fatal("有草稿断开应先内联确认且保持连接")
	}
	a.confirmPendingAction()
	if a.status.Peek() != statusDisconnected {
		t.Fatal("确认后应断开")
	}

	// 编辑当前客户端保存（已连接 + 有草稿）：先确认，取消后配置不变。
	a.status.Set(statusConnected)
	a.openBotEditor("default", "")
	a.botName.Set("改名后的电脑")
	a.saveBotDraft()
	if a.confirmAction.Peek().kind != confirmSaveActiveBot {
		t.Fatalf("编辑当前客户端保存应先内联确认: %+v", a.confirmAction.Peek())
	}
	a.cancelPendingAction()
	if p, _ := a.findBot("default"); p.Name != "办公室电脑" {
		t.Fatalf("取消后不应保存: %+v", p)
	}
	if !a.botEditorOpen.Peek() {
		t.Fatal("取消确认后表单应保留")
	}
	a.closeBotEditor()

	// 无待处理事项：切换与断开一键直达，不弹确认。
	st.draft.Set("")
	a.switchBot("bot-2")
	if a.confirmAction.Peek().kind != confirmNone {
		t.Fatal("无待处理事项切换不应确认")
	}
	deadline := time.Now().Add(3 * time.Second)
	for a.activeBot.Peek() != "bot-2" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if a.activeBot.Peek() != "bot-2" {
		t.Fatal("无待处理事项应直接切换")
	}
	a.status.Set(statusConnected)
	a.requestDisconnect()
	if a.status.Peek() != statusDisconnected || a.confirmAction.Peek().kind != confirmNone {
		t.Fatal("无待处理事项断开应一键直达")
	}
}

// TestInlineConfirmBarUI 覆盖首页断开内联确认条的渲染与取消/确认。
func TestInlineConfirmBarUI(t *testing.T) {
	fake := newFakeTransport(control.SessionInfo{ID: "s1", Title: "会话", UpdatedAt: time.Now()})
	a := newTestApp(t, fake)
	tt := ui.NewTesterWith(a.view, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "已连接")
	a.ensureChat("s1", "会话").draft.Set("未发送草稿")

	if err := tt.Click("断开"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "断开内联确认条", func() bool {
		return hasTextContaining(tt, "断开当前连接") && tt.HasText("确认断开")
	})
	if a.status.Peek() != statusConnected {
		t.Fatal("确认前应保持连接")
	}
	shotUI(t, tt, "mobile-disconnect-confirm.png")
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "确认条收起", func() bool { return !tt.HasText("确认断开") })
	if a.status.Peek() != statusConnected {
		t.Fatal("取消后应保持连接")
	}
	if err := tt.Click("断开"); err != nil {
		t.Fatal(err)
	}
	waitTextUI(t, tt, "确认断开")
	if err := tt.Click("确认断开"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "确认后断开", func() bool {
		return a.status.Peek() == statusDisconnected && tt.HasText("连接")
	})
}

// TestDraftPersistence 覆盖草稿落盘、重启恢复、按客户端隔离、发送后清除。
func TestDraftPersistence(t *testing.T) {
	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	st := a.ensureChat("s1", "会话")
	st.draft.Set("重启后还要在的草稿")
	a.flushDrafts()

	raw, err := os.ReadFile(a.configFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "重启后还要在的草稿") {
		t.Fatalf("草稿应落盘到 mobile.json: %s", raw)
	}

	// 模拟重启：新 app 读配置后打开同一会话，草稿恢复。
	a2 := newApp()
	a2.configFile = a.configFile
	a2.loadConfig()
	if got := a2.ensureChat("s1", "会话").draft.Peek(); got != "重启后还要在的草稿" {
		t.Fatalf("重启后草稿应恢复: %q", got)
	}
	// 按客户端隔离：切到别的客户端，同名会话不串草稿。
	a2.activeBot.Set("bot-2")
	a2.chats = map[string]*chatState{}
	if got := a2.ensureChat("s1", "会话").draft.Peek(); got != "" {
		t.Fatalf("其他客户端不应看到该草稿: %q", got)
	}

	// 草稿清空后落盘表删除，重启不复活。
	st.draft.Set("")
	a.flushDrafts()
	raw, err = os.ReadFile(a.configFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "重启后还要在的草稿") {
		t.Fatalf("已清空草稿不应残留落盘: %s", raw)
	}
}

// TestOverlayDepthNeverExceedsOne 覆盖弹窗深度 ≤1：抽屉内编辑/删除内联展开、
// 图片预览与抽屉互斥，任意时刻最多一个覆盖层。
func TestOverlayDepthNeverExceedsOne(t *testing.T) {
	a := newApp()
	a.configFile = filepath.Join(t.TempDir(), "mobile.json")
	a.bots.Set([]botProfile{
		{ID: "default", Name: "办公室电脑", Mode: modeNameLAN, Addr: "192.168.1.10:17890"},
		{ID: "bot-2", Name: "测试机", Mode: modeNameLAN, Addr: "192.168.1.20:17890"},
	})
	a.activeBot.Set("default")

	assertDepth := func(step string, want int) {
		t.Helper()
		if got := a.overlayDepth(); got != want {
			t.Fatalf("%s: 覆盖层深度=%d want %d", step, got, want)
		}
	}
	assertDepth("初始", 0)
	a.openDrawer()
	assertDepth("打开抽屉", 1)
	a.openBotEditor("bot-2", "")
	assertDepth("抽屉内编辑表单", 1)
	a.botDeleteArmed.Set(true)
	assertDepth("内联删除危险区展开", 1)
	a.closeBotEditor()
	assertDepth("返回列表", 1)

	// 打开图片预览必须关抽屉；再开抽屉必须关预览。
	a.previewImage(&toolImage{bmp: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 4, 4)))})
	assertDepth("图片预览", 1)
	if a.drawerOpen.Peek() {
		t.Fatal("打开预览后抽屉应关闭")
	}
	a.openDrawer()
	assertDepth("重开抽屉", 1)
	if a.previewOpen.Peek() {
		t.Fatal("打开抽屉后预览应关闭")
	}
}
