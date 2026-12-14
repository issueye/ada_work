package ui

// 首次引导页:没有机器人、也没走过引导时占住主区;完成/跳过后不再自动出现,
// 设置页可以重新打开它。

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// onboardApp 造一份「第一次启动」的最小状态:没有机器人、没有偏好、状态与配置都
// 落在临时目录(家目录与机器人根目录的默认值也跟着隔离)。
func onboardApp(t *testing.T) (*UI, *app.App, string) {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(app.SetStatePath(filepath.Join(dir, "state.json")))
	t.Cleanup(app.SetConfigPath(filepath.Join(dir, "config.json")))
	t.Setenv("ADA_BOT_RUNTIME_ARGS", "")
	a := &app.App{}
	return New(a), a, dir
}

// TestOnboardingShownOnFirstRun 守住「第一次启动先看引导」:三块配置都在,
// 两个目录预填的是实际生效的默认路径(直接点完成就等于把默认值落成配置)。
func TestOnboardingShownOnFirstRun(t *testing.T) {
	u, a, _ := onboardApp(t)
	if !u.onboardActive {
		t.Fatal("没有机器人且没走过引导时应显示引导页")
	}
	if u.onboard.BotRoot != a.BotRootDir() || u.onboard.HomeRoot != a.HomeRoot() {
		t.Fatalf("目录应预填默认值: bot=%q home=%q", u.onboard.BotRoot, u.onboard.HomeRoot)
	}
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	for _, want := range []string{"欢迎使用 Ada Chat", "数据目录", "机器人根目录", "Agent preset", "3. 模型供应商"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("引导页缺少 %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("完成，开始使用"); !ok {
		t.Fatalf("引导页缺少完成按钮: %v", tt.Texts())
	}
	shotOnboard(t, tt, "onboarding.png")
}

// TestOnboardingFinishSaves 守住完成:资料/目录/preset/供应商写进偏好并落盘,
// 引导页关闭。默认目录不存在时会替用户建出来。
func TestOnboardingFinishSaves(t *testing.T) {
	u, a, cfgDir := onboardApp(t)
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	preset := filepath.Join(dir, "rpc.preset.json")
	if err := os.WriteFile(preset, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	u.onboard.Name = "老王"
	u.onboard.HomeRoot = home
	u.onboard.BotRoot = filepath.Join(dir, "bots")
	u.onboard.RuntimePath = ""
	u.onboard.AgentPreset = preset
	u.onboard.Provider = "openai"
	u.onboard.Endpoint = "https://api.example.com/v1"
	u.onboard.Model = "demo"
	u.onboard.APIKey = "sk-test"

	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	if err := tt.Click("完成，开始使用"); err != nil {
		t.Fatalf("点完成失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	if u.onboardActive {
		t.Fatalf("完成后引导页应关闭: %q", u.onboardErr)
	}
	if !a.Prefs.Onboarded {
		t.Fatal("完成后应记下已走过引导")
	}
	if a.Prefs.Name != "老王" || a.Prefs.AgentPreset != preset || a.Prefs.HomeRoot != home ||
		a.Prefs.Provider != "openai" || a.Prefs.Endpoint != "https://api.example.com/v1" {
		t.Fatalf("偏好没有写全: %+v", a.Prefs)
	}
	if _, err := os.Stat(home); err != nil {
		t.Fatalf("默认数据目录应被建出来: %v", err)
	}
	cfg, err := os.ReadFile(filepath.Join(cfgDir, "config.json"))
	if err != nil {
		t.Fatalf("读取配置文件失败: %v", err)
	}
	var saved app.Prefs
	if err := json.Unmarshal(cfg, &saved); err != nil || !saved.Onboarded || saved.AgentPreset != preset {
		t.Fatalf("引导结果没有落盘(%v): %s", err, cfg)
	}
}

// TestOnboardingRequiresPreset 守住必填:没有 preset(也没有环境变量)时不能完成,
// 错误留在页面上而不是关掉。
func TestOnboardingRequiresPreset(t *testing.T) {
	u, _, _ := onboardApp(t)
	u.onboard.AgentPreset = ""
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	if err := tt.Click("完成，开始使用"); err != nil {
		t.Fatalf("点完成失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !u.onboardActive {
		t.Fatal("缺 preset 时不应关闭引导")
	}
	if !tt.HasText("Agent preset 必填") {
		t.Fatalf("应提示 preset 必填: %v", tt.Texts())
	}
}

// TestOnboardingSkipMarksOnboarded 守住跳过:记下问过了,不改任何配置。
func TestOnboardingSkipMarksOnboarded(t *testing.T) {
	u, a, _ := onboardApp(t)
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	if err := tt.Click("稍后再说"); err != nil {
		t.Fatalf("点稍后再说失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if u.onboardActive {
		t.Fatal("跳过后引导页应关闭")
	}
	if !a.Prefs.Onboarded || a.Prefs.BotRoot != "" {
		t.Fatalf("跳过只该记标记,不该写配置: %+v", a.Prefs)
	}
}

// TestSettingsReopenOnboarding 守住设置页的「重新运行设置向导」入口。
func TestSettingsReopenOnboarding(t *testing.T) {
	u, a, _ := onboardApp(t)
	a.Prefs.Onboarded = true
	u = New(a)
	if u.onboardActive {
		t.Fatal("走过引导后不应自动显示")
	}
	u.openSettings()
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	if _, ok := tt.Find("重新运行设置向导"); !ok {
		t.Fatalf("常规设置缺少重新运行入口: %v", tt.Texts())
	}
	if err := tt.Click("重新运行设置向导"); err != nil {
		t.Fatalf("点重新运行失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !u.onboardActive {
		t.Fatal("点重新运行应打开引导页")
	}
}

// shotOnboard 把当前帧写成 PNG(只在 ADA_CHAT_SHOT_DIR 设置时落盘)。
// 本文件是 package ui 的内部测试,拿不到 package ui_test 里的 shot。
func shotOnboard(t *testing.T, tt *mui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ADA_CHAT_SHOT_DIR")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}
