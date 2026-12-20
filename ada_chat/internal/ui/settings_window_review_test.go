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

// TestStandaloneSettingsMergesConcurrentExternalPrefs 守住双窗共享 App 时的
// 写入边界：主窗把浅色切到深色，插件管理停用插件，其它入口写入模板/引导
// 标记后，设置窗先同步未编辑的主题，再通过「修改显示名称 → 保存」只提交
// 名称；外部修改全部保留，且显式保存才触发一次主窗保存通知。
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
	live, saved := 0, 0
	sv.SetSettingsLiveApplied(func() { live++ })
	sv.SetSettingsApplied(func() { saved++ })
	mt := mui.NewTester(main.Root, 1060, 760)
	mt.Frame()
	mt.Frame()

	// 通过真实主窗口用户菜单切主题（写盘并通知独立设置窗重绘）。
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
	// 显式编辑显示名称：点修改前只读，点保存前共享偏好不变。
	if err := st.Click("修改显示名称"); err != nil {
		t.Fatalf("打开显示名称编辑失败: %v", err)
	}
	st.Frame()
	sv.settings.Values.Name = "新名字"
	st.Frame()
	if a.Prefs.Name != "老王" {
		t.Fatalf("点保存前不应改写共享名称: %q", a.Prefs.Name)
	}
	if err := st.Click("保存"); err != nil {
		t.Fatalf("保存显示名称失败: %v", err)
	}
	st.Advance(250 * time.Millisecond)
	st.Frame()
	if sv.settingsEditing != "" || !sv.settingsPageOpen {
		t.Fatalf("单项保存后应回到只读摘要且设置窗保持打开: editing=%q open=%v", sv.settingsEditing, sv.settingsPageOpen)
	}
	if live != 0 || saved != 1 {
		t.Fatalf("显式保存只应触发一次保存回调，不应走立即生效通知: live=%d saved=%d", live, saved)
	}
	got := a.Prefs
	if got.Name != "新名字" {
		t.Fatalf("单项字段未保存: name=%q", got.Name)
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

// TestStandaloneAppearanceImmediateWinsAfterExternalChange 守住外观冲突：
// 主窗先改明暗后设置窗重绘同步新值；随后在设置窗明确点另一个外观选项，
// 该选择立即写盘并生效，不需要再点全局保存，也没有延迟保存提示。
func TestStandaloneAppearanceImmediateWinsAfterExternalChange(t *testing.T) {
	_, a, _ := settingsApp(t)
	a.Prefs.Theme = "dark"
	a.Prefs.Skin = "onevra"
	a.Prefs.Accent = "terracotta"
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	live, saved := 0, 0
	sv.SetSettingsLiveApplied(func() { live++ })
	sv.SetSettingsApplied(func() { saved++ })
	st := mui.NewTester(sv.Root, 1060, 860)
	st.Frame()
	st.Frame()

	// 主窗外部切到浅色并落盘；设置窗绘制时先同步未编辑的主题。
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
	if a.Prefs.Theme != "dark" || live != 1 || saved != 0 {
		t.Fatalf("显式点选深色应立即生效并只通知重绘: theme=%q live=%d saved=%d", a.Prefs.Theme, live, saved)
	}
	if !sv.settingsPageOpen {
		t.Fatal("立即生效项不应关闭设置窗口")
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

// TestStandaloneImmediateSaveFailureRollsBackAndRetries 守住立即生效项的写盘
// 失败：恢复内存旧偏好与控件显示、不通知主窗，修正后再次点选即可成功。
func TestStandaloneImmediateSaveFailureRollsBackAndRetries(t *testing.T) {
	_, a, dir := settingsApp(t)
	a.Prefs.Theme = "light"
	a.Prefs.Skin = "onevra"
	a.Prefs.Accent = "terracotta"
	sv := NewSettingsWindow(a)
	sv.settingsTab = settingsTabInput
	live, saved := 0, 0
	sv.SetSettingsLiveApplied(func() { live++ })
	sv.SetSettingsApplied(func() { saved++ })
	// 让配置目标位置变成目录，文件重命名必失败。
	blocked := filepath.Join(dir, "config.json")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	st := mui.NewTester(sv.Root, 1060, 1020)
	st.Frame()
	st.Frame()
	if err := st.Click("深色"); err != nil {
		t.Fatalf("选择深色失败: %v", err)
	}
	st.Advance(250 * time.Millisecond)
	st.Frame()
	st.Frame()
	if a.Prefs.Theme != "light" {
		t.Fatalf("写盘失败应恢复内存旧主题: %q", a.Prefs.Theme)
	}
	if sv.settings.Values.Theme != "light" || sv.settingsDirty() {
		t.Fatalf("失败后控件应回滚为已生效的浅色且无待提交草稿: theme=%q dirty=%v", sv.settings.Values.Theme, sv.settingsDirty())
	}
	if live != 0 || saved != 0 {
		t.Fatalf("失败时不得通知主窗: live=%d saved=%d", live, saved)
	}
	if !st.HasText("保存设置失败") {
		t.Fatalf("应提示保存失败: %v", st.Texts())
	}
	if !sv.settingsPageOpen {
		t.Fatal("立即生效失败不应关闭设置窗口")
	}
	// 清除故障后再次点深色：同一控件状态应重新应用成功。
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	st.Frame()
	if err := st.Click("深色"); err != nil {
		t.Fatalf("重试点深色失败: %v", err)
	}
	st.Frame()
	if a.Prefs.Theme != "dark" || sv.settings.Values.Theme != "dark" || live != 1 || saved != 0 {
		t.Fatalf("重试应立即写盘生效并仅通知重绘: app=%q draft=%q live=%d saved=%d", a.Prefs.Theme, sv.settings.Values.Theme, live, saved)
	}
}

// TestStandaloneExplicitSaveFailureKeepsDraftAndRetries 守住显式编辑项的写盘
// 失败：内存旧偏好恢复、编辑器保持打开、用户文本与错误保留、不通知主窗；
// 修正后点击同一「保存」才提交成功，设置窗不因单项保存而关闭。
func TestStandaloneExplicitSaveFailureKeepsDraftAndRetries(t *testing.T) {
	_, a, dir := settingsApp(t)
	a.Prefs.Theme = "light"
	a.Prefs.Skin = "onevra"
	a.Prefs.Accent = "terracotta"
	sv := NewSettingsWindow(a)
	saved := 0
	sv.SetSettingsApplied(func() { saved++ })
	blocked := filepath.Join(dir, "config.json")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	st := mui.NewTester(sv.Root, 1060, 1020)
	st.Frame()
	st.Frame()
	if err := st.Click("修改显示名称"); err != nil {
		t.Fatalf("打开显示名称编辑失败: %v", err)
	}
	st.Frame()
	sv.settings.Values.Name = "失败后仍保留"
	st.Frame()
	if err := st.Click("保存"); err != nil {
		t.Fatalf("点击保存失败: %v", err)
	}
	st.Advance(250 * time.Millisecond)
	st.Frame()
	st.Frame()
	if sv.settingsEditing != editName || !sv.settingsPageOpen {
		t.Fatalf("失败后编辑器应保持打开: editing=%q open=%v", sv.settingsEditing, sv.settingsPageOpen)
	}
	if a.Prefs.Name != "老王" {
		t.Fatalf("失败后内存偏好应恢复旧值: name=%q", a.Prefs.Name)
	}
	if sv.settings.Values.Name != "失败后仍保留" || !strings.Contains(sv.settingsEditErr, "保存失败") {
		t.Fatalf("失败后用户草稿/错误提示不应丢失: name=%q err=%q", sv.settings.Values.Name, sv.settingsEditErr)
	}
	if saved != 0 {
		t.Fatalf("失败时不得通知主窗已保存: saved=%d", saved)
	}
	if !st.HasText("保存设置失败") {
		t.Fatalf("应提示保存失败: %v", st.Texts())
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if err := st.Click("保存"); err != nil {
		t.Fatalf("重试保存点击失败: %v", err)
	}
	st.Advance(250 * time.Millisecond)
	st.Frame()
	if a.Prefs.Name != "失败后仍保留" || saved != 1 || sv.settingsEditing != "" || !sv.settingsPageOpen {
		t.Fatalf("重试应成功写回并退出编辑/通知一次，窗口保持打开: name=%q saved=%d editing=%q open=%v",
			a.Prefs.Name, saved, sv.settingsEditing, sv.settingsPageOpen)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil || !strings.Contains(string(raw), "失败后仍保留") {
		t.Fatalf("重试成功后应落盘: err=%v raw=%s", err, raw)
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
	paper, _, _, accent = skinTilePreview(native, "teal", "light", true)
	if paper != "#fcfbf9" || accent != design.AccentHex("teal", false) {
		t.Fatalf("草稿固定浅色时预览不应被当前暗色皮肤带跑: paper=%q accent=%q", paper, accent)
	}
	if _, _, _, bp := skinTilePreview(blueprint, "blue", "light", false); bp == design.AccentHex("blue", false) {
		t.Fatalf("非默认包预览应使用自带强调色而非用户 Accent: %q", bp)
	}
}
