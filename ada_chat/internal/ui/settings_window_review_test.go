package ui

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
)

// TestStandaloneSettingsMergesConcurrentExternalPrefs 守住两窗共享 App 时的
// 三方合并：主窗把浅色切到深色，插件管理停用插件，其它入口写入模板/引导
// 标记后，设置窗只改显示名称再保存，所有外部修改都必须保留；设置窗未编辑
// 的主题也会在同帧刷新为已保存的深色，而不是一边深色一边显示旧选项。
func TestStandaloneSettingsMergesConcurrentExternalPrefs(t *testing.T) {
	_, a, _ := settingsApp(t)
	a.Prefs.Theme = "light"
	a.Prefs.Skin = "onevra"
	a.Prefs.Accent = "terracotta"
	a.Prefs.DisabledPlugins = []string{"old-disabled"}
	main := New(a)
	main.onboardActive = false
	main.SetOpenSettingsWindow(func() {})
	changed := 0
	main.SetSharedPrefsChanged(func() { changed++ })
	sv := NewSettingsWindow(a)
	mt := mui.NewTester(main.Root, 1060, 760)
	mt.Frame()
	mt.Frame()

	// 通过真实主窗口用户菜单切主题（会写盘并通知独立设置窗重绘）。
	if err := mt.Click("老王"); err != nil {
		t.Fatalf("打开主窗用户菜单失败: %v", err)
	}
	mt.Advance(200 * time.Millisecond)
	mt.Frame()
	if err := mt.Click("明暗切换"); err != nil {
		t.Fatalf("主窗切换主题失败: %v", err)
	}
	mt.Frame()
	if a.Prefs.Theme != "dark" || changed != 1 {
		t.Fatalf("主窗切换应落盘并通知设置窗: theme=%q notified=%d", a.Prefs.Theme, changed)
	}
	// 设置窗打开期间，外部入口继续改共享偏好并写盘。
	if _, err := a.SetPluginEnabled("external-plugin", false); err != nil {
		t.Fatalf("停用插件写盘失败: %v", err)
	}
	a.Prefs.BotTemplates = append(a.Prefs.BotTemplates, app.BotTemplate{Key: "keep-me", Name: "保留模板"})
	a.Prefs.Onboarded = true
	if err := a.SavePrefs(); err != nil {
		t.Fatalf("写外部模板/标记失败: %v", err)
	}

	st := mui.NewTester(sv.Root, 1060, 860)
	st.Frame()
	st.Frame()
	if sv.settings.Values.Theme != "dark" {
		t.Fatalf("设置窗未编辑的主题应同步为外部新值 dark, got %q", sv.settings.Values.Theme)
	}
	if sv.settingsDirty() {
		t.Fatal("外部更新同步后设置窗应仍为干净状态，不应误报未保存")
	}
	// 只修改设置窗自己的字段，其余全部依赖合并保留。
	sv.settings.Values.Name = "新名字"
	st.Frame()
	if err := st.Click("保存并关闭"); err != nil {
		t.Fatalf("独立窗保存失败: %v", err)
	}
	st.Advance(250 * time.Millisecond)
	st.Frame()
	if sv.settingsPageOpen {
		t.Fatal("保存成功后设置窗应关闭")
	}
	got := a.Prefs
	if got.Name != "新名字" {
		t.Fatalf("草稿字段未保存: name=%q", got.Name)
	}
	if got.Theme != "dark" {
		t.Fatalf("设置窗旧快照覆盖了主窗新主题: theme=%q", got.Theme)
	}
	if !got.Onboarded || len(got.BotTemplates) != 1 || got.BotTemplates[0].Key != "keep-me" {
		t.Fatalf("设置窗覆盖了外部 Onboarded/BotTemplates: onboarded=%v templates=%+v", got.Onboarded, got.BotTemplates)
	}
	if strings.Join(got.DisabledPlugins, ",") != "external-plugin,old-disabled" {
		t.Fatalf("设置窗覆盖了外部 DisabledPlugins: %v", got.DisabledPlugins)
	}
}

// TestStandaloneSettingsExplicitAppearanceWinsAfterExternalChange 守住冲突
// 规则：进入设置后主窗先改外观，设置窗随后明确选择另一个选项，则显式草稿
// 优先；若只改无关字段，则外部选择保留（上一用例已覆盖）。
func TestStandaloneSettingsExplicitAppearanceWinsAfterExternalChange(t *testing.T) {
	_, a, _ := settingsApp(t)
	a.Prefs.Theme = "dark"
	a.Prefs.Skin = "onevra"
	a.Prefs.Accent = "terracotta"
	main := New(a)
	main.onboardActive = false
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	st := mui.NewTester(sv.Root, 1060, 860)
	st.Frame()
	st.Frame()

	// 主窗外部切到浅色并落盘；在设置窗绘制前共享 App 已是浅色。
	a.Prefs.Theme = "light"
	if err := a.SavePrefs(); err != nil {
		t.Fatal(err)
	}
	st.Frame()
	if sv.settings.Values.Theme != "light" {
		t.Fatalf("设置窗应同步外部 light, got %q", sv.settings.Values.Theme)
	}
	if err := st.Click("深色"); err != nil {
		t.Fatalf("设置窗选择深色失败: %v", err)
	}
	st.Frame()
	if sv.settings.Values.Theme != "dark" || !sv.settingsDirty() {
		t.Fatalf("用户显式选择应成为脏草稿: theme=%q dirty=%v", sv.settings.Values.Theme, sv.settingsDirty())
	}
	if err := st.Click("保存并关闭"); err != nil {
		t.Fatalf("保存冲突草稿失败: %v", err)
	}
	st.Advance(250 * time.Millisecond)
	st.Frame()
	if a.Prefs.Theme != "dark" || sv.settingsPageOpen {
		t.Fatalf("显式草稿应覆盖外部旧选择并关闭: theme=%q open=%v", a.Prefs.Theme, sv.settingsPageOpen)
	}
}

// TestFixedSkinDoesNotOfferHiddenThemeToggle 守住固定单色皮肤：主窗菜单不
// 提供无视觉变化却篡改隐藏 Theme 的「明暗切换」，设置窗的深浅色项也只读。
func TestFixedSkinDoesNotOfferHiddenThemeToggle(t *testing.T) {
	_, a, _ := settingsApp(t)
	a.Prefs.Skin = "phosphor"
	a.Prefs.Theme = "light"
	main := New(a)
	main.onboardActive = false
	mt := mui.NewTester(main.Root, 1060, 760)
	mt.Frame()
	mt.Frame()
	if err := mt.Click("老王"); err != nil {
		t.Fatalf("打开用户菜单失败: %v", err)
	}
	mt.Advance(200 * time.Millisecond)
	mt.Frame()
	if _, ok := mt.Find("明暗切换"); ok || mt.HasText("明暗切换") {
		t.Fatalf("固定暗色皮肤下不应露出明暗切换入口: %v", mt.Texts())
	}
	if a.Prefs.Theme != "light" {
		t.Fatalf("固定皮肤渲染不应改写隐藏 Theme: %q", a.Prefs.Theme)
	}
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	st := mui.NewTester(sv.Root, 1060, 860)
	st.Frame()
	st.Frame()
	if !st.HasText("当前皮肤固定为暗色外观") {
		t.Fatalf("设置窗应明确说明固定外观: %v", st.Texts())
	}
	if err := st.Click("深色"); err == nil {
		t.Fatal("固定皮肤的深浅色项不应仍可点击修改隐藏 Theme")
	}
	if sv.settings.Values.Theme != "light" || sv.settingsDirty() {
		t.Fatalf("只读外观不应污染 Theme 草稿: theme=%q dirty=%v", sv.settings.Values.Theme, sv.settingsDirty())
	}
}

// TestStandaloneRerunOnboardingRoutesToMain 守住独立窗「重新运行设置向导」：
// 主窗切到引导页，独立窗正常关闭；不能只把自己的 settingsPageOpen 置假
// 留下空壳，也不能在无宿主回调时隐藏设置草稿。
func TestStandaloneRerunOnboardingRoutesToMain(t *testing.T) {
	_, a, _ := settingsApp(t)
	a.Prefs.Onboarded = true
	main := New(a)
	main.onboardActive = false
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabOther
	routed := 0
	sv.SetRerunOnboarding(func() {
		routed++
		main.RerunOnboarding()
	})
	st := mui.NewTester(sv.Root, 1060, 860)
	st.Frame()
	st.Frame()
	if err := st.Click("重新运行设置向导"); err != nil {
		t.Fatalf("点击重新运行向导失败: %v", err)
	}
	st.Advance(250 * time.Millisecond)
	st.Frame()
	if routed != 1 || !main.onboardActive {
		t.Fatalf("向导应转交主窗: routed=%d mainOnboard=%v", routed, main.onboardActive)
	}
	if sv.settingsPageOpen {
		t.Fatal("独立设置视图应正常结束")
	}
	mt := mui.NewTester(main.Root, 1060, 860)
	mt.Frame()
	mt.Frame()
	if !mt.HasText("设置向导") && !mt.HasText("数据与目录") {
		t.Fatalf("主窗应实际显示引导页: %v", mt.Texts())
	}

	// 没有宿主桥接的嵌入/无头场景不能进入空壳；保留设置与草稿。
	bare := NewSettingsWindow(a)
	bare.settingsPageOpen = true
	bare.settingsTab = settingsTabOther
	bt := mui.NewTester(bare.Root, 1060, 860)
	bt.Frame()
	bt.Frame()
	if err := bt.Click("重新运行设置向导"); err != nil {
		t.Fatalf("无桥接时点击向导失败: %v", err)
	}
	if !bare.settingsPageOpen || bare.onboardActive {
		t.Fatalf("无宿主桥接时应留在设置页而非空壳: settings=%v onboard=%v", bare.settingsPageOpen, bare.onboardActive)
	}
}

// TestStandaloneSettingsAsyncPickerAndAuditRefresh 守住独立窗的异步回调：
// 文件选择在 dispatch 的 goroutine 中执行，点击立刻返回；回包走本窗调度。
// 「立即自检」在后台完成后主动请求所属设置窗重绘，而不只等主窗刷新。
func TestStandaloneSettingsAsyncPickerAndAuditRefresh(t *testing.T) {
	_, a, dir := settingsApp(t)
	sv := NewSettingsWindow(a)
	picked, release := make(chan struct{}), make(chan struct{})
	posted := make(chan func(), 1)
	sv.SetDispatch(func(fn func()) { posted <- fn })
	sv.pickDir = func() (string, error) {
		close(picked)
		<-release
		return filepath.Join(dir, "chosen-home"), nil
	}
	returned := make(chan struct{})
	go func() {
		sv.pickSettingsDir("homeroot", &sv.settings.Values.HomeRoot)
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("有 dispatch 时选择器应异步启动，不能阻塞调用线程")
	}
	select {
	case <-picked:
	case <-time.After(2 * time.Second):
		t.Fatal("选择器 goroutine 未启动")
	}
	if sv.pathPicking != "homeroot" || sv.settings.Values.HomeRoot != "" {
		t.Fatalf("选择中状态/回包前草稿不对: picking=%q home=%q", sv.pathPicking, sv.settings.Values.HomeRoot)
	}
	close(release)
	var apply func()
	select {
	case apply = <-posted:
	case <-time.After(2 * time.Second):
		t.Fatal("选择器完成后未经本窗 dispatch 回传")
	}
	apply()
	if sv.pathPicking != "" || !strings.HasSuffix(sv.settings.Values.HomeRoot, "chosen-home") {
		t.Fatalf("回包应写回草稿并清除选择中: picking=%q home=%q", sv.pathPicking, sv.settings.Values.HomeRoot)
	}

	// 为后台自检准备一个真实技能目录；redraw 计数代表设置窗收到自发刷新。
	a.Bots = []*app.Bot{{ID: 1, Name: "甲", Workspace: filepath.Join(dir, "ws"), State: app.BotRunning}}
	a.Sessions = []*app.Session{{ID: 1, Title: "会话", BotID: 1}}
	a.ActiveID = 1
	a.Prefs.HomeRoot = filepath.Join(dir, "home")
	body := "## 步骤\n1. 先看日志。\n2. 再看指标。"
	for _, id := range []string{"dup-a", "dup-b"} {
		if _, err := a.CreateSkill(app.SkillCreateInput{
			Name: "登录排查", ID: id, Description: "自检测试", Body: body,
			Origin: app.SkillOriginRetrospect, Scope: app.SkillScopeBot, BotID: 1,
		}); err != nil {
			t.Fatalf("创建技能 %s 失败: %v", id, err)
		}
	}
	sv.settingsTab = settingsTabSkillAudit
	var redraws atomic.Int32
	sv.redraw = func() { redraws.Add(1) }
	st := mui.NewTester(sv.Root, 1060, 860)
	st.Frame()
	st.Frame()
	if err := st.Click("立即自检"); err != nil {
		t.Fatalf("点击立即自检失败: %v", err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for redraws.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if redraws.Load() == 0 {
		t.Fatal("后台自检完成回调应主动请求设置窗重绘")
	}
	if sv.skillAuditBusy || !strings.Contains(sv.skillAuditNotice, "自检完成") {
		t.Fatalf("重绘前结果应已写入设置视图: busy=%v notice=%q", sv.skillAuditBusy, sv.skillAuditNotice)
	}
}

// TestStandaloneSaveFailureKeepsDraftAndRetries 守住写盘失败路径：恢复内存
// 旧偏好、草稿与脏状态保留、设置窗不关闭、提示失败且不通知主窗；修正
// 可写位置后同一草稿重试成功才调用 applied 并退出。
func TestStandaloneSaveFailureKeepsDraftAndRetries(t *testing.T) {
	_, a, dir := settingsApp(t)
	a.Prefs.Theme = "light"
	a.Prefs.Skin = "onevra"
	a.Prefs.Accent = "terracotta"
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	applied := 0
	sv.SetSettingsApplied(func() { applied++ })
	// 让配置目标位置变成目录，文件重命名必失败。
	blocked := filepath.Join(dir, "config.json")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	sv.settings.Values.Name = "失败后仍保留"
	st := mui.NewTester(sv.Root, 1060, 1020)
	st.Frame()
	st.Frame()
	if err := st.Click("深色"); err != nil {
		t.Fatalf("选择深色失败: %v", err)
	}
	st.Frame()
	if err := st.Click("保存并关闭"); err != nil {
		t.Fatalf("点击保存失败: %v", err)
	}
	st.Advance(250 * time.Millisecond)
	st.Frame()
	st.Frame()
	if !sv.settingsPageOpen || !sv.settingsDirty() {
		t.Fatalf("失败后设置窗应保持打开且仍为脏: open=%v dirty=%v", sv.settingsPageOpen, sv.settingsDirty())
	}
	if a.Prefs.Theme != "light" || a.Prefs.Name != "老王" {
		t.Fatalf("失败后内存偏好应恢复旧值: %+v", a.Prefs)
	}
	if sv.settings.Values.Theme != "dark" || sv.settings.Values.Name != "失败后仍保留" {
		t.Fatalf("失败后用户草稿不应丢失: %+v", sv.settings.Values)
	}
	if applied != 0 {
		t.Fatalf("失败时不得通知主窗已应用, applied=%d", applied)
	}
	if !st.HasText("保存设置失败") {
		t.Fatalf("应提示保存失败: %v", st.Texts())
	}
	// 清除故障后重试同一份草稿。
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if err := st.Click("保存并关闭"); err != nil {
		t.Fatalf("重试保存点击失败: %v", err)
	}
	st.Advance(250 * time.Millisecond)
	st.Frame()
	if a.Prefs.Theme != "dark" || a.Prefs.Name != "失败后仍保留" || applied != 1 || sv.settingsPageOpen {
		t.Fatalf("重试应成功写回并关闭/通知: theme=%q name=%q applied=%d open=%v", a.Prefs.Theme, a.Prefs.Name, applied, sv.settingsPageOpen)
	}
}

// TestSkinTilePreviewUsesDraftAccentAndAppearance 守住预览卡取色：在非默认
// 皮肤（尤其固定暗色）界面中，Onevra 卡的强调色仍显示草稿所选的蓝/赤陶，
// 明暗按草稿 Theme/系统而非当前强制暗色，切回原生后才与预览一致。
func TestSkinTilePreviewUsesDraftAccentAndAppearance(t *testing.T) {
	catalog := design.SkinCatalog()
	var native, blueprint design.SkinInfo
	for _, info := range catalog {
		switch info.ID {
		case "onevra":
			native = info
		case "blueprint":
			blueprint = info
		}
	}
	_, _, _, accent := skinTilePreview(native, "blue", "", false)
	if accent != design.AccentHex("blue", false) {
		t.Fatalf("跟随浅色系统时默认卡强调色=%q want=%q", accent, design.AccentHex("blue", false))
	}
	paper, _, _, accent := skinTilePreview(native, "blue", "", true)
	if accent != design.AccentHex("blue", true) || paper != "#171715" {
		t.Fatalf("跟随深色系统时默认卡应按深色原生预览: paper=%q accent=%q", paper, accent)
	}
	// 固定暗色皮肤正在生效也不影响预览：草稿选浅色时默认卡应是浅色+草稿主色。
	paper, _, _, accent = skinTilePreview(native, "teal", "light", true)
	if pairPaper := "#fcfbf9"; paper != pairPaper || accent != design.AccentHex("teal", false) {
		t.Fatalf("草稿固定浅色时预览不应被当前暗色皮肤带跑: paper=%q accent=%q", paper, accent)
	}
	if _, _, _, bp := skinTilePreview(blueprint, "blue", "light", false); bp == design.AccentHex("blue", false) {
		t.Fatalf("非默认包预览应使用自带强调色而非用户 Accent: %q", bp)
	}
}
