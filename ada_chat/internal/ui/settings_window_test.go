package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"ada_chat/internal/design"
)

// TestSettingsWindowIsDedicatedView 守住独立设置窗口的根布局：有自绘标题栏与
// 设置面板，但不包含主窗口的侧栏/对话/输入；窗口参数独立命名并记住自己的
// 位置尺寸，不和主窗口共享 StateKey。
func TestSettingsWindowIsDedicatedView(t *testing.T) {
	_, a, _ := settingsApp(t)
	sv := NewSettingsWindow(a)
	if !sv.standaloneSettings || !sv.settingsPageOpen {
		t.Fatal("NewSettingsWindow 应创建独立且打开的设置视图")
	}
	opt := SettingsWindowOptions(sv)
	if opt.Title != "A哒 · 设置" || opt.Width != 1060 || opt.Height != 860 ||
		opt.MinWidth != 640 || opt.MinHeight != 560 || opt.StateKey != "ada-chat-settings" {
		t.Fatalf("独立设置窗口参数不对: %+v", opt)
	}
	mainOpt := WindowOptions(New(a))
	if opt.StateKey == mainOpt.StateKey {
		t.Fatal("设置窗口应有独立状态键与自己的 Content")
	}
	tt := mui.NewTester(sv.Root, opt.Width, opt.Height)
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"关闭设置", "设置", "搜索设置", "个人资料", "外观与输入"} {
		if !tt.HasText(want) {
			t.Fatalf("独立设置窗口缺少 %q: %v", want, tt.Texts())
		}
	}
	for _, hidden := range []string{"添加机器人", "搜索对话", "给 "} {
		if tt.HasText(hidden) {
			t.Fatalf("独立设置窗口不应出现主工作区内容 %q: %v", hidden, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(mui.RoleButton, "收起侧栏"); ok {
		t.Fatal("独立设置窗口不应有主窗口的侧栏开关")
	}
	// 1060 宽窗口：1000 宽居中面板左右各余约 30px。左缘必须延续原生导航的
	// 暖色叠层，不再露出与导航不同色的空白竖条；右缘与 Surface 同色。
	tk := design.ConfigForSkin("terracotta", "onevra").Tokens(false)
	nav := theme.Mix(tk.BgContainer, tk.Text, 0.035)
	if got := tt.Image().RGBAAt(4, 420); got.R != nav.R || got.G != nav.G || got.B != nav.B {
		t.Fatalf("独立设置窗口最左缘应延续导航叠层 %v, got %v", nav, got)
	}
	if got := tt.Image().RGBAAt(1056, 420); got.R != tk.BgContainer.R || got.G != tk.BgContainer.G || got.B != tk.BgContainer.B {
		t.Fatalf("独立设置窗口右缘应为表面底 %v, got %v", tk.BgContainer, got)
	}
	shotSettings(t, tt, "settings-window-standalone.png")
}

// TestStandaloneSettingsSaveAppliesAndNotifiesMain 守住独立窗口的保存闭环：
// 只修改自己的表单草稿，保存后写回共享 App、调用宿主回调置主窗口保存提示；
// 主窗口下一帧应用新偏好并提示「设置已保存」，设置视图自身关闭。
func TestStandaloneSettingsSaveAppliesAndNotifiesMain(t *testing.T) {
	_, a, dir := settingsApp(t)
	a.Prefs.Theme = "light"
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	notified := 0
	sv.SetSettingsApplied(func() {
		notified++
	})
	tt := mui.NewTester(sv.Root, 1060, 860)
	tt.Frame()
	tt.Frame()
	// 选一个双色浅色皮肤，既验证独立窗口里的皮肤选择也便于确认主窗口刷新。
	if err := tt.Click("樱"); err != nil {
		t.Fatalf("独立窗口选择皮肤失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.Prefs.Skin != "" {
		t.Fatalf("保存前不应修改共享偏好: %q", a.Prefs.Skin)
	}
	if err := tt.Click("保存并关闭"); err != nil {
		t.Fatalf("独立窗口保存失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if a.Prefs.Skin != "sakura" || notified != 1 {
		t.Fatalf("保存后共享偏好/回调不对: skin=%q notified=%d", a.Prefs.Skin, notified)
	}
	if sv.settingsPageOpen {
		t.Fatal("保存成功后独立设置视图应结束")
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "config.json")); err != nil || !strings.Contains(string(raw), `"skin": "sakura"`) {
		t.Fatalf("独立窗口保存应落盘: err=%v raw=%s", err, raw)
	}
	// 主窗口是另一个视图：收到 Notify 后下一帧显示一次保存成功提示并应用皮肤。
	a.Prefs.Onboarded = true
	mv := New(a)
	mv.NotifySettingsSaved()
	mt := mui.NewTester(mv.Root, 1060, 860)
	mt.Frame()
	mt.Frame()
	if !mt.HasText("设置已保存") {
		t.Fatalf("主窗口应显示一次保存成功: %v", mt.Texts())
	}
	tk := design.ConfigForSkin("terracotta", "sakura").Tokens(false)
	if got := mt.Image().RGBAAt(4, 420); got.R != tk.BgLayout.R || got.G != tk.BgLayout.G || got.B != tk.BgLayout.B {
		t.Fatalf("主窗口应已按新皮肤重绘: got=%v want=%v", got, tk.BgLayout)
	}
}

// TestStandaloneSettingsInterceptsDirtyClose 守住原生窗口 X 的未保存确认：
// 干净关闭允许；有改动时宿主 OnClose 被要求拦截，视图弹出确认，继续编辑
// 保留草稿和窗口，确认放弃后恢复上次保存值并结束独立视图。
func TestStandaloneSettingsInterceptsDirtyClose(t *testing.T) {
	_, a, _ := settingsApp(t)
	a.Prefs.Theme = "light"
	sv := NewSettingsWindow(a)
	tt := mui.NewTester(sv.Root, 1060, 860)
	tt.Frame()
	tt.Frame()
	if sv.InterceptSettingsWindowClose() {
		t.Fatal("干净设置窗口应允许正常关闭")
	}
	sv.settingsTab = settingsTabInput
	tt.Frame()
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("修改深浅色失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(mui.RoleButton, "保存并关闭"); !ok {
		t.Fatal("独立设置窗口有改动时主操作应显示「保存并关闭」")
	}
	for _, old := range []string{"返回对话", "保存并返回"} {
		if _, ok := tt.AccessByRole(mui.RoleButton, old); ok {
			t.Fatalf("独立设置窗口不应再显示会让人误以为回到对话内页的 %q", old)
		}
	}
	if !sv.InterceptSettingsWindowClose() {
		t.Fatal("有未保存修改时原生关闭应被拦截")
	}
	if !sv.settingsLeaveConfirm {
		t.Fatal("拦截关闭应打开放弃确认")
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("放弃未保存的更改？") {
		t.Fatalf("应显示放弃确认对话框: %v", tt.Texts())
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	shotSettings(t, tt, "settings-window-close-confirm.png")
	if err := tt.Click("继续编辑"); err != nil {
		t.Fatalf("继续编辑失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !sv.settingsPageOpen || !sv.settingsDirty() || a.Prefs.Theme != "light" {
		t.Fatalf("继续编辑应保留窗口与草稿: open=%v dirty=%v saved=%q", sv.settingsPageOpen, sv.settingsDirty(), a.Prefs.Theme)
	}
	// 再次模拟 X，确认放弃：视图结束，共享偏好仍是上次保存值。
	if !sv.InterceptSettingsWindowClose() {
		t.Fatal("第二次关闭仍应拦截未保存改动")
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("放弃更改"); err != nil {
		t.Fatalf("确认放弃失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if sv.settingsPageOpen || a.Prefs.Theme != "light" {
		t.Fatalf("放弃后独立视图应结束且不写回草稿: open=%v theme=%q", sv.settingsPageOpen, a.Prefs.Theme)
	}
}

// TestStandaloneAppearanceResetRestoresNativeDefaults 守住皮肤页的
// 「恢复默认外观」：只还原 Theme/Accent/Skin 三项外观草稿，不碰 Enter 发送等
// 其它偏好；保存并关闭后写回原生 Onevra 默认值。
func TestStandaloneAppearanceResetRestoresNativeDefaults(t *testing.T) {
	_, a, _ := settingsApp(t)
	a.Prefs.Theme = "dark"
	a.Prefs.Accent = "blue"
	a.Prefs.Skin = "sakura"
	a.Prefs.EnterToSend = true
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	tt := mui.NewTester(sv.Root, 1060, 860)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("恢复默认外观"); err != nil {
		t.Fatalf("点恢复默认外观失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if sv.settings.Values.Theme != "" || sv.settings.Values.Accent != design.DefaultAccent ||
		sv.settings.Values.Skin != "onevra" || !sv.settings.Values.EnterToSend {
		t.Fatalf("恢复默认外观的草稿不对: theme=%q accent=%q skin=%q enter=%v",
			sv.settings.Values.Theme, sv.settings.Values.Accent, sv.settings.Values.Skin, sv.settings.Values.EnterToSend)
	}
	if a.Prefs.Skin != "sakura" {
		t.Fatalf("保存前不应改共享偏好: %q", a.Prefs.Skin)
	}
	if err := tt.Click("保存并关闭"); err != nil {
		t.Fatalf("保存默认外观失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if a.Prefs.Theme != "" || a.Prefs.Accent != design.DefaultAccent || a.Prefs.Skin != "onevra" || !a.Prefs.EnterToSend {
		t.Fatalf("保存后外观未回默认或误改其他偏好: %+v", a.Prefs)
	}
	if sv.settingsPageOpen {
		t.Fatal("保存后独立设置视图应结束")
	}
}

// TestMainWindowRoutesSettingsEntryToDedicatedWindow 守住主窗口入口分流：
// 宿主注入打开回调后，齿轮与快捷键只请求独立窗口，不把主视图切成设置整页。
func TestMainWindowRoutesSettingsEntryToDedicatedWindow(t *testing.T) {
	_, a, _ := settingsApp(t)
	main := New(a)
	main.onboardActive = false
	opened := 0
	main.SetOpenSettingsWindow(func() { opened++ })
	tt := mui.NewTester(main.Root, 1000, 720)
	tt.Frame()
	if err := tt.Click("设置 (Ctrl+,)"); err != nil {
		t.Fatalf("点主窗口设置齿轮失败: %v", err)
	}
	tt.Frame()
	if opened != 1 {
		t.Fatalf("齿轮应请求独立设置窗口一次, got %d", opened)
	}
	if main.settingsPageOpen {
		t.Fatal("独立窗口模式下主视图不应切换成内嵌设置页")
	}
	if !tt.HasText("搜索对话") || !tt.HasText("添加机器人") {
		t.Fatalf("主窗口内容应保持: %v", tt.Texts())
	}
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("打开主窗口用户菜单失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("常规设置"); err != nil {
		t.Fatalf("主窗口用户菜单常规设置失败: %v", err)
	}
	tt.Frame()
	if opened != 2 || main.settingsPageOpen {
		t.Fatalf("用户菜单也应分流到独立窗口: opened=%d embedded=%v", opened, main.settingsPageOpen)
	}
}
