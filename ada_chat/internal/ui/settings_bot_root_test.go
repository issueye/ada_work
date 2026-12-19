package ui

// 常规设置里的「机器人根目录」:目录选择器写回表单,保存进偏好并落盘;
// 选到不存在的目录时拒绝保存,弹窗保持打开。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// settingsApp 造一个只开常规设置页的最小应用,并把状态/偏好文件指到临时目录:
// 保存会写真文件,绝不能落到本机真实的 config.json。
func settingsApp(t *testing.T) (*UI, *app.App, string) {
	t.Helper()
	dir := t.TempDir()
	restoreState := app.SetStatePath(filepath.Join(dir, "state.json"))
	t.Cleanup(restoreState)
	restoreCfg := app.SetConfigPath(filepath.Join(dir, "config.json"))
	t.Cleanup(restoreCfg)
	a := &app.App{}
	a.Prefs.Name = "老王"
	preset := filepath.Join(dir, "rpc.preset.json")
	if err := os.WriteFile(preset, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Prefs.AgentPreset = preset
	u := New(a)
	u.openSettings()
	t.Cleanup(a.StopSkillAuditLoop)
	t.Cleanup(a.StopTeamWatchLoop)
	return u, a, dir
}

// TestSettingsBotRootPickedAndSaved 守住:常规设置里有这一项,选好目录保存后
// 写进偏好并落盘——导入机器人时用它当工作区根(app 侧见 TestBotBundleImportUsesBotRoot)。
func TestSettingsBotRootPickedAndSaved(t *testing.T) {
	u, a, dir := settingsApp(t)
	u.settingsTab = settingsTabRobot
	root := filepath.Join(dir, "bots-root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	u.pickDir = func() (string, error) { return root, nil }
	tt := mui.NewTester(u.Root, 980, 780)
	tt.Frame()
	if _, ok := tt.Find("机器人根目录"); !ok {
		t.Fatalf("常规设置应显示机器人根目录: %v", tt.Texts())
	}
	if err := tt.Click("选择机器人根目录"); err != nil {
		t.Fatalf("点选择目录失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if u.settingsPageOpen {
		t.Fatal("保存成功后设置页应关闭")
	}
	if a.Prefs.BotRoot != root {
		t.Fatalf("机器人根目录应为 %q,得到 %q", root, a.Prefs.BotRoot)
	}
	cfg := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatalf("读取配置文件失败: %v", err)
	}
	// 落盘的是 JSON:反序列化后比较,不然 Windows 路径里的反斜杠会被转义掉。
	var saved app.Prefs
	if err := json.Unmarshal(data, &saved); err != nil || saved.BotRoot != root {
		t.Fatalf("机器人根目录没有落盘(%v): %s", err, data)
	}
}

// TestSettingsBotRootRejectsMissingDir 守住校验:选到不存在的目录不落盘,
// 弹窗保持打开并在字段上报错,免得下一次导入才发现根目录写错。
func TestSettingsBotRootRejectsMissingDir(t *testing.T) {
	u, a, dir := settingsApp(t)
	u.settingsTab = settingsTabRobot
	missing := filepath.Join(dir, "not-created")
	u.pickDir = func() (string, error) { return missing, nil }
	tt := mui.NewTester(u.Root, 980, 780)
	tt.Frame()
	if err := tt.Click("选择机器人根目录"); err != nil {
		t.Fatalf("点选择目录失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if a.Prefs.BotRoot != "" {
		t.Fatalf("不存在的目录不应写进偏好: %q", a.Prefs.BotRoot)
	}
	if !u.settingsPageOpen {
		t.Fatal("校验失败时弹窗应保持打开")
	}
	if !tt.HasText("目录不存在") {
		t.Fatalf("字段上应提示目录不存在: %v", tt.Texts())
	}
}

// TestSettingsHomeRootPickedAndSaved 守住「数据目录」:它是家目录根(技能/记忆/任务),
// 选好目录保存后写进偏好并落盘;留空表示跟随默认(state.json 旁的 home/)。
func TestSettingsHomeRootPickedAndSaved(t *testing.T) {
	u, a, dir := settingsApp(t)
	u.settingsTab = settingsTabRobot
	root := filepath.Join(dir, "home-root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	u.pickDir = func() (string, error) { return root, nil }
	tt := mui.NewTester(u.Root, 980, 780)
	tt.Frame()
	if _, ok := tt.Find("数据目录"); !ok {
		t.Fatalf("常规设置应显示数据目录: %v", tt.Texts())
	}
	if err := tt.Click("选择数据目录"); err != nil {
		t.Fatalf("点选择数据目录失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if a.Prefs.HomeRoot != root {
		t.Fatalf("数据目录应为 %q,得到 %q", root, a.Prefs.HomeRoot)
	}
	if got := a.HomeRoot(); got != root {
		t.Fatalf("家目录根应跟着设置走: %q", got)
	}
}

// TestSettingsHomeRootRejectsMissingDir 守住校验:不存在的目录不落盘,
// 否则技能/记忆会写到一个没人建得出来的路径。
func TestSettingsHomeRootRejectsMissingDir(t *testing.T) {
	u, a, dir := settingsApp(t)
	u.settingsTab = settingsTabRobot
	u.pickDir = func() (string, error) { return filepath.Join(dir, "nope"), nil }
	tt := mui.NewTester(u.Root, 980, 780)
	tt.Frame()
	if err := tt.Click("选择数据目录"); err != nil {
		t.Fatalf("点选择数据目录失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if a.Prefs.HomeRoot != "" {
		t.Fatalf("不存在的目录不应写进偏好: %q", a.Prefs.HomeRoot)
	}
	if !u.settingsPageOpen {
		t.Fatal("校验失败时设置页应保持打开")
	}
}

// TestSettingsIdleTimeoutSaved 守住「无进展中断」:填整数保存进偏好。
func TestSettingsIdleTimeoutSaved(t *testing.T) {
	u, a, _ := settingsApp(t)
	u.settingsTab = settingsTabRobot
	tt := mui.NewTester(u.Root, 980, 940)
	tt.Frame()
	if _, ok := tt.Find("无进展中断"); !ok {
		t.Fatalf("常规设置应显示无进展中断: %v", tt.Texts())
	}
	u.idleDraft = "25"
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if a.Prefs.TurnIdleMinutes != 25 {
		t.Fatalf("无进展中断应为 25 分钟,得到 %d", a.Prefs.TurnIdleMinutes)
	}
}

// TestSettingsIdleTimeoutRejectsOutOfRange 越界值拒绝保存,弹窗保持打开。
func TestSettingsIdleTimeoutRejectsOutOfRange(t *testing.T) {
	u, a, _ := settingsApp(t)
	u.settingsTab = settingsTabRobot
	u.idleDraft = "99"
	tt := mui.NewTester(u.Root, 980, 940)
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if a.Prefs.TurnIdleMinutes != 0 || !u.settingsPageOpen {
		t.Fatalf("越界值应被拒绝: 值=%d 弹窗=%v", a.Prefs.TurnIdleMinutes, u.settingsPageOpen)
	}
}

// TestSettingsIdleTimeoutEmptyUsesDefault 留空写 0(跟随默认 10 分钟)。
func TestSettingsIdleTimeoutEmptyUsesDefault(t *testing.T) {
	u, a, _ := settingsApp(t)
	u.settingsTab = settingsTabRobot
	u.idleDraft = ""
	tt := mui.NewTester(u.Root, 980, 940)
	tt.Frame()
	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("点返回对话失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if a.Prefs.TurnIdleMinutes != 0 {
		t.Fatalf("留空应写 0,得到 %d", a.Prefs.TurnIdleMinutes)
	}
}
