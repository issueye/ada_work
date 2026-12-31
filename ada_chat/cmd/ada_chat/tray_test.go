package main

import (
	"bytes"
	"github.com/egoist/mygo/ui"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"
	"github.com/egoist/mygo"

	"ada_chat/internal/app"
)

// trayTestState 造一份隔离状态：一个机器人、两条普通对话。
func trayTestState(t *testing.T) (*app.App, *app.Session, *app.Session) {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(app.SetStatePath(filepath.Join(dir, "state.json")))
	t.Cleanup(app.SetConfigPath(filepath.Join(dir, "config.json")))
	st := app.New()
	bot, err := st.AddBot(app.Bot{Name: "小张", Workspace: t.TempDir()})
	if err != nil {
		t.Fatalf("添加测试机器人失败: %v", err)
	}
	first, err := st.NewBotSession(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	first.Title, first.Updated = "项目规划", time.Now().Add(-time.Hour)
	second, err := st.NewBotSession(bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	second.Title, second.Updated = "登录修复", time.Now()
	st.ActiveID = first.ID
	return st, first, second
}

// TestTrayIconIsSmallPNG 守住嵌入的托盘图标是 64×64 的 PNG。
func TestTrayIconIsSmallPNG(t *testing.T) {
	cfg, err := png.DecodeConfig(bytes.NewReader(trayIconPNG))
	if err != nil {
		t.Fatalf("托盘图标不是 PNG: %v", err)
	}
	if cfg.Width != 64 || cfg.Height != 64 {
		t.Fatalf("托盘图标是 %dx%d，需要 64x64", cfg.Width, cfg.Height)
	}
}

// TestTrayPanelEntries 守住菜单行：窗口命令、最近对话（当前项勾选）、退出。
func TestTrayPanelEntries(t *testing.T) {
	st, first, second := trayTestState(t)
	a := &trayApp{state: st}
	quit := 0
	a.trayQuit = func() { quit++ }
	byID := map[string]trayPanelEntry{}
	var order []string
	for _, e := range a.trayPanelEntries() {
		if e.ID != "" {
			byID[e.ID] = e
			order = append(order, e.ID)
		}
	}
	for _, id := range []string{"show", "tasks", "queue", "new-robot", "new-agent", "all-chats", "settings", "hide", "quit"} {
		if _, ok := byID[id]; !ok {
			t.Fatalf("托盘菜单缺少 %q，现有 %v", id, order)
		}
	}
	if !byID["hide"].Disabled {
		t.Fatal("无窗口时「隐藏」应禁用")
	}
	if byID["show"].Label != "显示主窗口" || byID["show"].Hint != "Enter" ||
		byID["new-robot"].Label != "机器人" || !byID["new-robot"].Primary ||
		byID["new-agent"].Label != "AGENT" || byID["quit"].Label != "退出" {
		t.Fatalf("菜单文案不符合预期: %+v", byID)
	}
	if byID["new-robot"].NativeLabel != "新建机器人对话" || byID["hide"].NativeLabel != "隐藏到托盘" {
		t.Fatalf("Linux 降级文案不符合预期: %+v", byID)
	}
	if byID["show"].Icon == nil || byID["quit"].Icon == nil || byID["tasks"].Icon == nil {
		t.Fatal("可执行行应有图标")
	}
	// 最近对话两行式:元信息区分机器人/模式/主旁聊,原生文案带后缀。
	if firstRow := byID["session:"+itoa(first.ID)]; firstRow.Sub == "" ||
		!strings.Contains(firstRow.NativeLabel, "小张") || !strings.Contains(firstRow.NativeLabel, "✓") {
		t.Fatalf("当前对话元信息/原生文案不符合预期: %+v", firstRow)
	}
	firstRow, ok := byID["session:"+itoa(first.ID)]
	if !ok || !firstRow.Checked || !firstRow.Radio {
		t.Fatalf("当前对话应是已选中的 radio 行: %+v", firstRow)
	}
	secondRow, ok := byID["session:"+itoa(second.ID)]
	if !ok || secondRow.Checked || !secondRow.Radio {
		t.Fatalf("非当前对话应未选中: %+v", secondRow)
	}
	secondRow.Act()
	if st.ActiveID != second.ID {
		t.Fatalf("点对话行应切到第二条对话，ActiveID=%d", st.ActiveID)
	}
	byID["new-agent"].Act()
	if n := len(st.Sessions); n != 3 || st.Current() == nil || st.Current().Title != "旁聊" ||
		st.EffectiveExecMode(st.Current()) != app.ExecModeAgent {
		t.Fatalf("新建 AGENT 应生成 AGENT 旁聊: sessions=%d current=%+v", n, st.Current())
	}
	byID["new-robot"].Act()
	if n := len(st.Sessions); n != 4 || st.Current() == nil ||
		st.EffectiveExecMode(st.Current()) != app.ExecModeRobot {
		t.Fatalf("新建机器人应生成机器人模式会话: sessions=%d current=%+v", n, st.Current())
	}
	byID["quit"].Act()
	if quit != 1 {
		t.Fatalf("退出行调用退出钩子 %d 次，期望 1", quit)
	}
}

// TestTrayPanelHeight 守住 flyout 高度来自实际行，避免面板被裁掉。
func TestTrayPanelHeight(t *testing.T) {
	st, _, _ := trayTestState(t)
	a := &trayApp{state: st}
	want := int(panelPad*2 + panelHeaderH + panelHintH)
	groupSeen := map[string]bool{}
	for _, e := range a.trayPanelEntries() {
		want += int(trayEntryHeight(e, groupSeen))
	}
	if got := a.trayPanelHeight(); got != want {
		t.Fatalf("面板高度=%d，期望 %d", got, want)
	}
	if trayPanelWidth != 320 {
		t.Fatalf("面板宽=%v，期望 320", trayPanelWidth)
	}
	if a.trayPanelHeight() < 200 {
		t.Fatalf("面板只有 %d DIP 高，放不下菜单", a.trayPanelHeight())
	}
}

// TestTrayPanelIsOpaque 守住面板底色：Lobe 的 Surface 是半透明 FillTertiary，
// 不能拿它当整张 flyout 的底，否则后面的窗口/任务栏会透出来。
func TestTrayPanelIsOpaque(t *testing.T) {
	st, _, _ := trayTestState(t)
	a := &trayApp{state: st}
	for _, mode := range []string{"light", "dark"} {
		st.Prefs.Theme = mode
		tt := hostui.NewTesterWith(a.trayRoot(), int(trayPanelWidth), a.trayPanelHeight(), ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		img := tt.Image()
		b := img.Bounds()
		for _, p := range [][2]int{
			{b.Min.X, b.Min.Y}, {b.Max.X - 1, b.Min.Y},
			{b.Min.X, b.Max.Y - 1}, {b.Max.X - 1, b.Max.Y - 1},
			{(b.Min.X + b.Max.X) / 2, (b.Min.Y + b.Max.Y) / 2},
		} {
			if _, _, _, alpha := img.At(p[0], p[1]).RGBA(); alpha != 0xffff {
				t.Fatalf("%s 主题在 (%d,%d) 的 alpha=%#04x，面板必须不透明", mode, p[0], p[1], alpha)
			}
		}
	}
}

// TestTrayPanelClick 用 MyGo 无头 tester 驱动自绘面板：行角色、选中状态、动作与关闭都生效。
func TestTrayPanelClick(t *testing.T) {
	st, _, second := trayTestState(t)
	a := &trayApp{state: st}
	quit := 0
	a.trayQuit = func() { quit++ }
	tt := hostui.NewTesterWith(a.trayRoot(), int(trayPanelWidth), a.trayPanelHeight(), ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	if dir := os.Getenv("ADA_CHAT_SHOT_DIR"); dir != "" {
		if f, err := os.Create(filepath.Join(dir, "tray-panel.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}
	for _, label := range []string{"显示主窗口", "任务", "队列", "机器人", "AGENT", "最近对话", "项目规划", "登录修复", "设置", "隐藏", "退出", "空闲"} {
		if !tt.HasText(label) {
			t.Fatalf("面板未显示 %q: %v", label, tt.Texts())
		}
	}
	for _, name := range []string{"显示主窗口", "AGENT", "退出"} {
		if _, ok := tt.AccessByRole(ui.RoleMenuItem, name); !ok {
			t.Fatalf("%q 不是可访问的菜单项", name)
		}
	}
	if v, ok := tt.AccessByRole(ui.RoleMenuItemRadio, "项目规划"); !ok || !v.Checked {
		t.Fatalf("当前对话应是勾选的 radio: %+v %v", v, ok)
	}
	if v, ok := tt.AccessByRole(ui.RoleMenuItemRadio, "登录修复"); !ok || v.Checked {
		t.Fatalf("非当前对话应是未勾选的 radio: %+v %v", v, ok)
	}
	if v, ok := tt.Access("隐藏"); !ok || !v.Disabled {
		t.Fatalf("无窗口时隐藏行应禁用: %+v %v", v, ok)
	}
	if err := tt.Click("登录修复"); err != nil {
		t.Fatalf("点击对话行失败: %v", err)
	}
	tt.Frame()
	if st.ActiveID != second.ID {
		t.Fatalf("点击对话后 ActiveID=%d，期望 %d", st.ActiveID, second.ID)
	}
	if v, ok := tt.AccessByRole(ui.RoleMenuItemRadio, "登录修复"); !ok || !v.Checked {
		t.Fatalf("勾选应移到登录修复: %+v %v", v, ok)
	}
	if err := tt.Click("AGENT"); err != nil {
		t.Fatalf("点击新建对话失败: %v", err)
	}
	if n := len(st.Sessions); n != 3 || st.Current() == nil || st.Current().Title != "旁聊" {
		t.Fatalf("新建对话没有生效: sessions=%d current=%+v", n, st.Current())
	}
	if err := tt.Click("显示主窗口"); err != nil {
		t.Fatalf("无窗口时显示主窗口不应 panic: %v", err)
	}
	if err := tt.Click("退出"); err != nil {
		t.Fatalf("点击退出失败: %v", err)
	}
	if quit != 1 {
		t.Fatalf("退出调用 %d 次，期望 1", quit)
	}
}

// TestTrayPanelKeyboard 守住 ↑↓ 跳过分隔/禁用项并回绕，Enter 执行当前项。
func TestTrayPanelKeyboard(t *testing.T) {
	st, _, _ := trayTestState(t)
	a := &trayApp{state: st}
	tt := hostui.NewTesterWith(a.trayRoot(), int(trayPanelWidth), a.trayPanelHeight(), ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	if a.panelSel != 0 {
		t.Fatalf("面板应从第一项开始，实际 %d", a.panelSel)
	}
	tt.Key(0, ui.KeyDown)
	if a.panelSel != 1 {
		t.Fatalf("Down 应到第 2 个可用项（任务），实际 %d", a.panelSel)
	}
	// 并排组左右切换:到 AGENT(4)后右键不跨组,左键回机器人(3)。
	for i := 0; i < 3; i++ {
		tt.Key(0, ui.KeyDown)
	}
	if a.panelSel != 4 {
		t.Fatalf("Down×4 应到 AGENT，实际 %d", a.panelSel)
	}
	tt.Key(0, ui.KeyRight)
	if a.panelSel != 4 {
		t.Fatalf("组内最右右键不应跨组，实际 %d", a.panelSel)
	}
	tt.Key(0, ui.KeyLeft)
	if a.panelSel != 3 {
		t.Fatalf("左键应回机器人，实际 %d", a.panelSel)
	}
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnter)
	if n := len(st.Sessions); n != 3 || st.EffectiveExecMode(st.Current()) != app.ExecModeAgent {
		t.Fatalf("Enter 应执行新建 AGENT，sessions=%d", n)
	}
	tt.Key(0, ui.KeyEscape) // 无面板时 Esc 不 panic
	// 回绕：从最后一个可用项向下回到第一项，再向上回到最后。
	entries := a.trayPanelEntries()
	n := trayPanelRowCount(entries)
	a.panelSel = n - 1
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	if a.panelSel != 0 {
		t.Fatalf("最后一项 Down 应回到 0，实际 %d", a.panelSel)
	}
	tt.Key(0, ui.KeyUp)
	if a.panelSel != n-1 {
		t.Fatalf("第一项 Up 应回到 %d，实际 %d", n-1, a.panelSel)
	}
}

// TestTrayPanelSelectHelpers 守住键盘使用的下标换算。
func TestTrayPanelSelectHelpers(t *testing.T) {
	entries := []trayPanelEntry{
		{ID: "a"},
		{Sep: true},
		{Section: true, Label: "s"},
		{ID: "b"},
		{ID: "c", Disabled: true},
		{ID: "d"},
	}
	if n := trayPanelRowCount(entries); n != 3 {
		t.Fatalf("可执行行=%d，期望 3", n)
	}
	for sel, want := range map[int]int{0: 0, 1: 3, 2: 5, 3: -1, -1: -1} {
		if got := trayPanelRowIndex(entries, sel); got != want {
			t.Errorf("trayPanelRowIndex(%d)=%d，期望 %d", sel, got, want)
		}
	}
}

// TestNativeTrayMenuMirrorsEntries 守住 Linux 原生菜单和自绘面板用同一份行数据。
func TestNativeTrayMenuMirrorsEntries(t *testing.T) {
	st, first, second := trayTestState(t)
	a := &trayApp{state: st}
	menu := a.buildTrayMenu()
	if show := menu.ItemByID("show"); show == nil || show.Label != "显示主窗口" {
		t.Fatalf("原生菜单显示主窗口=%+v", show)
	}
	if hide := menu.ItemByID("hide"); hide == nil || !hide.Disabled || hide.Label != "隐藏到托盘" {
		t.Fatalf("原生菜单隐藏到托盘应禁用: %+v", hide)
	}
	if nr := menu.ItemByID("new-robot"); nr == nil || nr.Label != "新建机器人对话" {
		t.Fatalf("原生菜单新建机器人降级文案=%+v", nr)
	}
	if fm := menu.ItemByID("session:" + itoa(first.ID)); fm == nil ||
		!strings.Contains(fm.Label, "小张") || !strings.Contains(fm.Label, "✓") {
		t.Fatalf("原生菜单最近对话应带区分后缀: %+v", fm)
	}
	quit := menu.ItemByID("quit")
	if quit == nil || quit.Label != "退出" || quit.Role != mygo.RoleQuit {
		t.Fatalf("原生菜单退出=%+v，期望 Quit role", quit)
	}
	firstMenu := menu.ItemByID("session:" + itoa(first.ID))
	if firstMenu == nil || firstMenu.Type != mygo.MenuItemRadio || !firstMenu.Checked {
		t.Fatalf("原生菜单当前对话应为已选 radio: %+v", firstMenu)
	}
	if secondMenu := menu.ItemByID("session:" + itoa(second.ID)); secondMenu == nil || secondMenu.Checked {
		t.Fatalf("原生菜单非当前对话应为未选 radio: %+v", secondMenu)
	}
	a.state.SelectSession(second.ID)
	menu = a.buildTrayMenu()
	if menu.ItemByID("session:"+itoa(first.ID)).Checked || !menu.ItemByID("session:"+itoa(second.ID)).Checked {
		t.Fatal("切换对话后原生菜单的勾选应跟着变")
	}
	// 无窗口/托盘/面板时这些生命周期方法也必须安全。
	a.showMainWindow()
	a.hideMainWindowToTray()
	a.refreshTrayMenu()
	a.dismissTrayPanel()
	a.stopTray()
}

// TestTrayCountsSnapshot 守住状态摘要:待拍板/审批计数与
// 剩余秒、1 秒快照缓存不随帧重算、审批行只在有审批时出。
func TestTrayCountsSnapshot(t *testing.T) {
	st, _, _ := trayTestState(t)
	a := &trayApp{state: st}
	if got := trayStatusLine(a.trayCountsNow()); got != "空闲" {
		t.Fatalf("无状态时页头=%q，期望空闲", got)
	}
	st.Inbox = append(st.Inbox, &app.InboxEntry{ID: 1, Kind: app.InboxDecision, Title: "选方案"})
	st.Approvals = append(st.Approvals, app.Approval{
		ID: "ap1", Timeout: 90 * time.Second, ArrivedAt: time.Now().Add(-30 * time.Second)})
	// 快照未过期:不重算(禁止每帧全量收集)。
	if c := a.trayCountsNow(); c.Decision != 0 || c.Approvals != 0 {
		t.Fatalf("1 秒内应走快照，实际 %+v", c)
	}
	a.panelCountsAt = time.Time{}
	c := a.trayCountsNow()
	if c.Decision != 1 || c.Approvals != 1 || c.ApprovalLeft < 55 || c.ApprovalLeft > 60 {
		t.Fatalf("计数/剩余秒不符合预期: %+v", c)
	}
	if got := trayStatusLine(c); !strings.Contains(got, "待拍板 1") || !strings.Contains(got, "审批 1") {
		t.Fatalf("页头状态=%q", got)
	}
	foundApproval, foundWarn := false, false
	for _, e := range a.trayPanelEntries() {
		if e.ID == "approval" && strings.Contains(e.Label, "剩余") {
			foundApproval = true
		}
		if e.ID == "tasks" && e.Warn && strings.Contains(e.Hint, "待拍板 1") {
			foundWarn = true
		}
	}
	if !foundApproval || !foundWarn {
		t.Fatalf("审批行/任务琥珀明示缺失 approval=%v warn=%v", foundApproval, foundWarn)
	}
}

// itoa 是测试里避免一层 strconv 噪声的小助手。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}
