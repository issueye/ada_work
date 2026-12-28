package ui

import (
	"github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"
	"ada_chat/internal/theme"

	"ada_chat/internal/design"
)

// TestSettingsWindowIsDedicatedView 守住独立设置窗口的根布局：有自绘标题栏与
// 设置面板，但不包含主窗口的侧栏/对话/输入；窗口参数独立命名并记住自己的
// 位置尺寸，不和主窗口共享 StateKey。独立窗把有界设置面板贴左，原生导航
// 从窗口左缘铺底，窗口外留白不再形成第二条空栏。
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
	tt := hostui.NewTester(sv.Root(), opt.Width, opt.Height)
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"关闭设置", "设置", "搜索设置", "个人资料", "外观与输入"} {
		if !tt.HasText(want) {
			t.Fatalf("独立设置窗口缺少 %q: %v", want, tt.Texts())
		}
	}
	for _, hidden := range []string{"新建机器人", "搜索对话", "给 ", "保存并关闭", "放弃更改"} {
		if tt.HasText(hidden) {
			t.Fatalf("独立设置窗口不应出现 %q: %v", hidden, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "收起侧栏"); ok {
		t.Fatal("独立设置窗口不应有主窗口的侧栏开关")
	}
	// 1060 宽的有界设置面板（上限 1000）现在从 x=0 贴左。旧版居中时
	// x=0..22 只是补色的外部空栏，搜索框要到 x≈35 才出现；这里直接守住
	// 导航内容的真实几何位置。
	search, ok := tt.AccessByRole(ui.RoleTextField, "搜索设置")
	if !ok {
		t.Fatalf("独立设置窗口缺少搜索设置输入框: %v", tt.AccessAll())
	}
	if search.Bounds.X > 24 {
		t.Fatalf("导航应从窗口左缘起铺，搜索框 X=%.1f（应 ≤24，旧居中布局约 35）", search.Bounds.X)
	}
	// 原生 Settings 导航从 x=0 起绘制 3.5% 墨色叠层；右侧超过 1000 宽的
	// 留白与内容 Surface 同色。左缘直接是原生导航本身，不再靠额外补色块。
	tk := design.ConfigForSkin("terracotta", "onevra").Tokens(false)
	nav := theme.Mix(tk.BgContainer, tk.Text, 0.035)
	if got := tt.Image().RGBAAt(4, 420); got.R != nav.R || got.G != nav.G || got.B != nav.B {
		t.Fatalf("独立设置窗口最左缘应为原生导航叠层 %v, got %v", nav, got)
	}
	if got := tt.Image().RGBAAt(1056, 420); got.R != tk.BgContainer.R || got.G != tk.BgContainer.G || got.B != tk.BgContainer.B {
		t.Fatalf("独立设置窗口右缘应为表面底 %v, got %v", tk.BgContainer, got)
	}
	shotSettings(t, tt, "settings-window-standalone.png")
}

// TestStandaloneAppearanceAppliesImmediatelyAndRefreshesMain 守住第一类交互：
// 主题/主色/皮肤是立即生效项。点击「樱」的同一帧写盘并应用，设置窗保持
// 打开；只请求主窗重绘，不进入全局「保存并关闭」，也不产生延迟的保存提示。
func TestStandaloneAppearanceAppliesImmediatelyAndRefreshesMain(t *testing.T) {
	_, a, dir := settingsApp(t)
	a.Prefs.Theme = "light"
	a.Prefs.Skin = "onevra"
	a.Prefs.Accent = "terracotta"
	main := New(a)
	main.onboardActive = false
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	live, saved := 0, 0
	sv.SetSettingsLiveApplied(func() { live++ })
	sv.SetSettingsApplied(func() { saved++ })
	tt := hostui.NewTester(sv.Root(), 1060, 980)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("樱"); err != nil {
		t.Fatalf("独立窗口选择樱失败: %v", err)
	}
	tt.Frame()
	if a.Prefs.Skin != "sakura" || live != 1 || saved != 0 {
		t.Fatalf("选皮肤应立即落盘并仅通知主窗重绘: skin=%q live=%d saved=%d", a.Prefs.Skin, live, saved)
	}
	if !sv.settingsPageOpen {
		t.Fatal("立即生效后面板保持打开，不应像旧全局保存那样关闭窗口")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil || !strings.Contains(string(raw), `"skin": "sakura"`) {
		t.Fatalf("立即生效应写入配置: err=%v raw=%s", err, raw)
	}
	if main.settingsSavedPending {
		t.Fatal("立即生效项不应给主窗留下延迟的「设置已保存」提示")
	}
	// 主窗下一帧直接读取共享 App.Prefs，已应用新皮肤（宿主 live 回调负责
	// Invalidate；这里验证重绘后的真实像素）。
	mt := hostui.NewTester(main.Root(), 1060, 860)
	mt.Frame()
	mt.Frame()
	tk := design.ConfigForSkin("terracotta", "sakura").Tokens(false)
	if got := mt.Image().RGBAAt(4, 420); got.R != tk.BgLayout.R || got.G != tk.BgLayout.G || got.B != tk.BgLayout.B {
		t.Fatalf("主窗应按新皮肤重绘: got=%v want=%v", got, tk.BgLayout)
	}
	if mt.HasText("设置已保存") {
		t.Fatalf("立即生效不应触发旧保存成功提示: %v", mt.Texts())
	}
}

// TestStandaloneExplicitEditUsesPerItemSaveCancel 守住第二类交互：文本/路径/
// 数值设置项平时只显示已生效摘要和「修改」按钮；点击后才展开控件及「保存 /
// 取消」。取消恢复已保存值，关闭窗口丢弃未提交文本，均不写盘；点保存才提交
// 当前项并触发主窗保存提示。
func TestStandaloneExplicitEditUsesPerItemSaveCancel(t *testing.T) {
	_, a, dir := settingsApp(t)
	a.Prefs.Theme = "light"
	a.Prefs.Skin = "onevra"
	a.Prefs.Accent = "terracotta"
	sv := NewSettingsWindow(a)
	live, saved := 0, 0
	sv.SetSettingsLiveApplied(func() { live++ })
	sv.SetSettingsApplied(func() { saved++ })
	tt := hostui.NewTester(sv.Root(), 1060, 860)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("老王") || !tt.HasText("修改") {
		t.Fatalf("只读态应显示已生效值和修改按钮: %v", tt.Texts())
	}
	for _, old := range []string{"保存并关闭", "保存并返回", "放弃更改"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, old); ok {
			t.Fatalf("独立窗口不应再有全局 %q", old)
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "保存显示名称"); ok {
		t.Fatal("未点修改前不应出现保存按钮")
	}
	if err := tt.Click("修改显示名称"); err != nil {
		t.Fatalf("点击修改显示名称失败: %v", err)
	}
	tt.Frame()
	if sv.settingsEditing != editName {
		t.Fatalf("应进入显示名称单项编辑: %q", sv.settingsEditing)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "保存"); !ok {
		t.Fatalf("点修改后应出现保存按钮: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "取消"); !ok {
		t.Fatal("点修改后应出现取消按钮")
	}
	sv.settings.Values.Name = "临时草稿"
	tt.Frame()
	shotSettings(t, tt, "settings-window-edit-name.png")
	if a.Prefs.Name != "老王" || saved != 0 {
		t.Fatalf("保存前不应修改共享偏好: name=%q saved=%d", a.Prefs.Name, saved)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("取消单项编辑失败: %v", err)
	}
	tt.Frame()
	if sv.settingsEditing != "" || sv.settings.Values.Name != "老王" || a.Prefs.Name != "老王" {
		t.Fatalf("取消应丢弃草稿并回到只读摘要: editing=%q draft=%q app=%q", sv.settingsEditing, sv.settings.Values.Name, a.Prefs.Name)
	}
	if live != 0 || saved != 0 {
		t.Fatalf("取消不应写盘或通知: live=%d saved=%d", live, saved)
	}

	// 再进入编辑，输入后直接关窗：未保存草稿丢弃，不触发旧的全局确认。
	if err := tt.Click("修改显示名称"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	sv.settings.Values.Name = "关闭时丢弃"
	tt.Frame()
	if sv.InterceptSettingsWindowClose() {
		t.Fatal("新交互没有全局待保存状态，原生关闭应直接放行")
	}
	if err := tt.Click("关闭设置"); err != nil {
		t.Fatalf("关闭设置失败: %v", err)
	}
	tt.Frame()
	if sv.settingsPageOpen || a.Prefs.Name != "老王" || saved != 0 {
		t.Fatalf("关窗应丢弃未提交草稿且不保存: open=%v name=%q saved=%d", sv.settingsPageOpen, a.Prefs.Name, saved)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if strings.Contains(string(raw), "关闭时丢弃") {
		t.Fatalf("未点保存的草稿不得落盘: %s", raw)
	}

	// 最后明确编辑并点「保存」：只提交当前项，面板保持打开，主窗收到一次保存通知。
	sv = NewSettingsWindow(a)
	sv.SetSettingsApplied(func() { saved++ })
	tt = hostui.NewTester(sv.Root(), 1060, 860)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("修改显示名称"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	sv.settings.Values.Name = "  新名字  "
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("保存单项编辑失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if a.Prefs.Name != "新名字" || saved != 1 || !sv.settingsPageOpen || sv.settingsEditing != "" {
		t.Fatalf("保存应提交规范化值并退出单项编辑: name=%q saved=%d open=%v editing=%q", a.Prefs.Name, saved, sv.settingsPageOpen, sv.settingsEditing)
	}
	if sv.settings.Values.Name != "新名字" {
		t.Fatalf("保存后摘要应显示规范化值: %q", sv.settings.Values.Name)
	}
	raw, _ = os.ReadFile(filepath.Join(dir, "config.json"))
	if !strings.Contains(string(raw), `"name": "新名字"`) {
		t.Fatalf("显式保存应落盘: %s", raw)
	}
}

// TestStandaloneAppearanceResetRestoresNativeDefaultsImmediately 守住「恢复
// 默认外观」：点击立即恢复跟随系统 + 赤陶 + Onevra 并写盘，保留 Enter 发送
// 等非外观偏好；不再需要再点一次全局保存。
func TestStandaloneAppearanceResetRestoresNativeDefaultsImmediately(t *testing.T) {
	_, a, dir := settingsApp(t)
	a.Prefs.Theme = "dark"
	a.Prefs.Accent = "blue"
	a.Prefs.Skin = "sakura"
	a.Prefs.EnterToSend = true
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	live, saved := 0, 0
	sv.SetSettingsLiveApplied(func() { live++ })
	sv.SetSettingsApplied(func() { saved++ })
	tt := hostui.NewTester(sv.Root(), 1060, 1020)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("恢复默认外观"); err != nil {
		t.Fatalf("点恢复默认外观失败: %v", err)
	}
	tt.Frame()
	if a.Prefs.Theme != "" || a.Prefs.Accent != design.DefaultAccent || a.Prefs.Skin != "onevra" || !a.Prefs.EnterToSend {
		t.Fatalf("恢复默认外观应立即写回原生默认且保留其它偏好: %+v", a.Prefs)
	}
	if live != 1 || saved != 0 || !sv.settingsPageOpen {
		t.Fatalf("恢复默认是立即生效项，不应关闭窗口或触发全局保存: live=%d saved=%d open=%v", live, saved, sv.settingsPageOpen)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil || !strings.Contains(string(raw), `"skin": "onevra"`) || !strings.Contains(string(raw), `"enterToSend": true`) {
		t.Fatalf("恢复默认应立即落盘并保留 Enter 发送: err=%v raw=%s", err, raw)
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
	tt := hostui.NewTester(main.Root(), 1000, 720)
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
	if !tt.HasText("搜索对话") || !tt.HasText("新建机器人") {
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
