package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// baseApp 造一份最小状态:一个会话 + 一个用户名,侧栏底部才有可点的用户区。
// isolateState 把状态文件指到临时路径:UI 测试里的归档/删除会 persist,
// 绝不能写到本机真实的 state.json。
func isolateState(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	restore := app.SetStatePath(filepath.Join(dir, "state.json"))
	t.Cleanup(restore)
	restoreCfg := app.SetConfigPath(filepath.Join(dir, "config.json"))
	t.Cleanup(restoreCfg)
}

// baseApp 造最小状态;同时把 state 文件指到临时路径——这里的操作会 persist,
// 不能写到本机真实 state.json(否则会清空用户已有的机器人和会话)。
func baseApp(t *testing.T) *app.App {
	t.Helper()
	isolateState(t)
	a := &app.App{ActiveID: 1}
	a.Prefs.Name = "老王"
	// 常规设置现在含 Agent 页，保存会一并校验 preset。给测试夹具一份真实可读的
	// preset 文件，免得每个与 Agent 无关的保存用例都被「缺少 preset」挡住。
	preset := filepath.Join(t.TempDir(), "rpc.preset.json")
	if err := os.WriteFile(preset, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Prefs.AgentPreset = preset
	a.Sessions = []*app.Session{{ID: 1, Title: "你好", Preview: "开始聊点什么", Updated: time.Now()}}
	return a
}

// TestUserPopoverHasSettingsEntries 守住左下角用户区的 Popover:
// 点开后有供应商 / 常规设置等原生入口；Agent 已并入常规设置，不再单列。
//
// 插件入口(MCP 管理、定时任务、插件列表)不在这里:它们归侧栏底部的
// 「插件」面板,由 plugin_tray_test.go 守。
func TestUserPopoverHasSettingsEntries(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 720)
	tt.Frame()

	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	for _, label := range []string{"供应商", "常规设置", "运行日志", "记忆"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("Popover 里缺少入口 %q", label)
		}
		// 菜单贴侧栏用户区上方:右缘不越侧栏(240),底缘在用户行之上。
		if r.X+r.W > 240 {
			t.Fatalf("菜单项 %q 右缘越出侧栏: %+v", label, r)
		}
	}
	if user, ok := tt.Find("老王"); ok {
		if r, ok := tt.Find("记忆"); ok && r.Y+r.H > user.Y {
			t.Fatalf("菜单底项压住用户行: menu=%+v user=%+v", r, user)
		}
	}
	if _, ok := tt.Find("Agent"); ok {
		t.Fatal("Agent 应并入常规设置，不应继续单列在用户菜单")
	}
	shot(t, tt, "user-popover.png")

	// 常规设置左栏应有 Agent 页；点开后显示路径字段，不再有独立弹窗。
	if err := tt.Click("常规设置"); err != nil {
		t.Fatalf("点常规设置入口失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("Agent"); !ok {
		t.Fatalf("常规设置左栏应包含 Agent 项: %v", tt.Texts())
	}
	if err := tt.Click("Agent"); err != nil {
		t.Fatalf("切到 Agent 设置页失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Agent 路径"); !ok {
		t.Fatalf("Agent 设置页应显示 Agent 路径字段: %v", tt.Texts())
	}
	if _, ok := tt.Find("Agent preset"); !ok {
		t.Fatalf("Agent 设置页应显示 Agent preset 字段: %v", tt.Texts())
	}
	if _, ok := tt.Find("显示名称"); ok {
		t.Fatalf("Agent 页不应混入个人资料字段: %v", tt.Texts())
	}
	shot(t, tt, "settings-agent-tab.png")
}

// TestGeneralSettingsHasBotRoot 守住常规设置里的「机器人根目录」:字段与目录选择器
// 都在常规设置里(不是 Agent 弹窗);选择与保存的路径见内部测试 settings_bot_root_test.go。
func TestGeneralSettingsHasBotRoot(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 780)
	tt.Frame()

	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("常规设置"); err != nil {
		t.Fatalf("点常规设置失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	// 两个目录字段各有一个选择按钮:数据目录(家目录根)与机器人根目录(项目目录)。
	// 左栏大项都在;右栏只渲染当前项(字段级断言在 settings_bot_root_test.go 里)。
	for _, want := range []string{"个人资料", "机器人", "外观与输入", "其他"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("设置左栏缺少 %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("显示名称"); !ok {
		t.Fatalf("默认应显示个人资料明细: %v", tt.Texts())
	}
	if _, ok := tt.Find("选择数据目录"); ok {
		t.Fatalf("未切到机器人页时不该渲染其明细: %v", tt.Texts())
	}
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("点外观与输入失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Enter 发送"); !ok {
		t.Fatalf("切到外观与输入后应显示明细: %v", tt.Texts())
	}
	shot(t, tt, "settings-bot-root.png")
}

// TestGeneralSettingsIsPage 守住常规设置是独占整版的独立页而不是模态弹窗:
// 打开时对话侧栏（新建按钮、搜索框、会话）隐藏，标题栏（header）内只出现
// 「返回对话」，侧栏开关与重复的设置齿轮收起；设置页内不再绘制取消、保存、X。
// 草稿在点击「返回对话」前不生效；点击后所有配置一起校验并应用，返回原会话、
// 恢复对话侧栏与普通标题栏。
func TestGeneralSettingsIsPage(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "dark"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 780)
	tt.Frame()
	openSettingsForTest(t, tt)

	for _, want := range []string{"设置", "搜索设置", "显示名称"} {
		if _, ok := tt.Find(want); !ok && !tt.HasText(want) {
			t.Fatalf("常规设置页缺少 %q: %v", want, tt.Texts())
		}
	}
	// 整页设置不保留对话侧栏：会话、新建按钮、搜索框都不再出现。
	for _, hidden := range []string{"你好", "新建机器人", "搜索对话"} {
		if _, ok := tt.Find(hidden); ok {
			t.Fatalf("设置整页打开时对话侧栏应隐藏，不应找到 %q", hidden)
		}
	}
	back, ok := tt.AccessByRole(mygoui.RoleButton, "返回对话")
	if !ok {
		t.Fatal("设置整页标题栏内应提供「返回对话」")
	}
	if back.Bounds.Y < 0 || back.Bounds.Y+back.Bounds.H > float32(ui.TitleBarHeight) {
		t.Fatalf("「返回对话」应在 header 内，得到 %+v", back.Bounds)
	}
	// 原右栏页头的取消、保存与关闭 X 全部移除；窗口自身的关闭按钮不属于设置页。
	for _, gone := range []string{"取消", "保存", "关闭设置"} {
		if _, ok := tt.AccessByRole(mygoui.RoleButton, gone); ok {
			t.Fatalf("设置页内不应再提供 %q 按钮", gone)
		}
	}
	for _, hidden := range []string{"收起侧栏", "展开侧栏", "设置 (Ctrl+,)"} {
		if _, ok := tt.AccessByRole(mygoui.RoleButton, hidden); ok {
			t.Fatalf("设置整页打开时标题栏不应保留重复/无效入口 %q", hidden)
		}
	}

	// 在「外观与输入」改浅色，再切回「个人资料」后点返回：非当前分类的草稿也要应用。
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("切换外观与输入失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("浅色"); err != nil {
		t.Fatalf("选择浅色失败: %v", err)
	}
	tt.Frame()
	if a.Prefs.Theme != "dark" {
		t.Fatalf("点击返回对话之前不应提前应用主题草稿: %q", a.Prefs.Theme)
	}
	if err := tt.Click("个人资料"); err != nil {
		t.Fatalf("切回个人资料失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if a.Prefs.Theme != "light" {
		t.Fatalf("点返回对话后应生效全部配置（含其它分类的草稿），Prefs.Theme = %q", a.Prefs.Theme)
	}
	if !tt.HasText("设置已保存") {
		t.Fatalf("确有修改并保存成功后应显示「设置已保存」: %v", tt.Texts())
	}
	if _, ok := tt.Find("显示名称"); ok {
		t.Fatal("点返回对话后不应继续显示设置内容")
	}
	if _, ok := tt.Find("你好"); !ok {
		t.Fatal("返回对话后应恢复侧栏与原会话")
	}
	if a.ActiveID != 1 {
		t.Fatalf("返回对话后应保持原活动会话，得到 %d", a.ActiveID)
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "收起侧栏"); !ok {
		t.Fatal("返回对话后标题栏应恢复侧栏开关")
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "返回对话"); ok {
		t.Fatal("返回对话后标题栏不应残留设置页返回按钮")
	}
}

// TestSettingsCleanExitDoesNotPromptSaved 守住「只打开看看再返回」：按钮仍是
// 中性的「返回对话」，不出现放弃/保存动作，也不弹出「设置已保存」的假反馈。
func TestSettingsCleanExitDoesNotPromptSaved(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "light"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 780)
	tt.Frame()
	openSettingsForTest(t, tt)
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "返回对话"); !ok {
		t.Fatal("干净设置页应显示「返回对话」")
	}
	for _, absent := range []string{"保存并返回", "放弃更改"} {
		if _, ok := tt.AccessByRole(mygoui.RoleButton, absent); ok {
			t.Fatalf("干净设置页不应显示 %q", absent)
		}
	}
	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("干净返回失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("你好") {
		t.Fatal("干净返回后应回到原对话")
	}
	if tt.HasText("设置已保存") {
		t.Fatal("没有修改不应弹出「设置已保存」")
	}
	if a.Prefs.Theme != "light" {
		t.Fatalf("干净返回不应改写偏好: %q", a.Prefs.Theme)
	}
}

// TestSettingsDirtyDiscardRestoresSaved 守住「放弃更改」：确认前保留草稿，
// 确认后恢复上次保存值并退出，不把临时的主题/名称改动写进 Prefs。
func TestSettingsDirtyDiscardRestoresSaved(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "light"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 780)
	tt.Frame()
	openSettingsForTest(t, tt)
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("切换外观与输入失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("选择深色失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "保存并返回"); !ok {
		t.Fatal("有修改后主操作应变为「保存并返回」")
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "返回对话"); ok {
		t.Fatal("有修改后不应继续显示会让人误以为只是离开的「返回对话」")
	}
	if err := tt.Click("放弃更改"); err != nil {
		t.Fatalf("点放弃更改失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("放弃未保存的更改？") {
		t.Fatal("点放弃更改应先确认")
	}
	if err := tt.Click("继续编辑"); err != nil {
		t.Fatalf("点继续编辑失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "保存并返回"); !ok {
		t.Fatal("继续编辑应保留草稿与「保存并返回」")
	}
	if a.Prefs.Theme != "light" {
		t.Fatalf("确认放弃之前不应改偏好: %q", a.Prefs.Theme)
	}
	if err := tt.Click("放弃更改"); err != nil {
		t.Fatalf("再次点放弃更改失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("放弃更改"); err != nil {
		t.Fatalf("确认放弃更改失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if a.Prefs.Theme != "light" {
		t.Fatalf("放弃后不应写入草稿: %q", a.Prefs.Theme)
	}
	if tt.HasText("设置已保存") {
		t.Fatal("放弃更改不应提示已保存")
	}
	if !tt.HasText("你好") {
		t.Fatal("放弃后应回到原对话")
	}
}

// TestSettingsEscapeAsksBeforeDiscard 守住有未保存修改时 Esc 不再静默提交：
// 先弹确认；继续编辑保留草稿与设置页，确认放弃则恢复已保存值并退出。
// 搜索框有词时仍先清词（见 TestSettingsSearch）。
func TestSettingsEscapeAsksBeforeDiscard(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "dark"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 780)
	tt.Frame()
	openSettingsForTest(t, tt)
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("切换外观与输入失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("浅色"); err != nil {
		t.Fatalf("选择浅色失败: %v", err)
	}
	tt.Frame()
	if a.Prefs.Theme != "dark" {
		t.Fatalf("按 Esc 前不应提前应用主题草稿: %q", a.Prefs.Theme)
	}
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("放弃未保存的更改？") {
		t.Fatal("有未保存修改时按 Esc 应先询问是否放弃")
	}
	if a.Prefs.Theme != "dark" {
		t.Fatalf("确认之前不能提交或丢弃草稿: Prefs.Theme = %q", a.Prefs.Theme)
	}
	if err := tt.Click("继续编辑"); err != nil {
		t.Fatalf("点继续编辑失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("深浅色") || !tt.HasText("保存并返回") {
		t.Fatal("继续编辑后应保留设置页、草稿与「保存并返回」")
	}
	if a.Prefs.Theme != "dark" {
		t.Fatalf("继续编辑后不应提交草稿: %q", a.Prefs.Theme)
	}
	// 再次按 Esc 并明确放弃：草稿丢弃、不写盘，干净退出到原对话。
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("放弃更改"); err != nil {
		t.Fatalf("点放弃更改失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if a.Prefs.Theme != "dark" {
		t.Fatalf("放弃更改不应写入草稿: Prefs.Theme = %q", a.Prefs.Theme)
	}
	if _, ok := tt.Find("你好"); !ok {
		t.Fatal("放弃更改后应恢复原对话与侧栏")
	}
}

// TestProviderPageIndependent 守住「供应商」是主区独立 page，不再是模态弹窗:
// 它显示供应商字段,且不显示 Agent 的路径字段。
func TestProviderPageIndependent(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Provider = "openai"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 720)
	tt.Frame()

	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("供应商"); err != nil {
		t.Fatalf("点供应商入口失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("Endpoint"); !ok {
		t.Fatalf("供应商弹窗应显示 Endpoint")
	}
	if _, ok := tt.Find("API Key"); !ok {
		t.Fatalf("供应商弹窗应显示 API Key")
	}
	if _, ok := tt.Find("Agent 路径"); ok {
		t.Fatalf("供应商页不应显示 Agent 字段")
	}
	if _, ok := tt.Find("你好"); !ok {
		t.Fatal("供应商是在主区的 page，左侧会话列表仍应可见")
	}
	shot(t, tt, "provider-page.png")
}
