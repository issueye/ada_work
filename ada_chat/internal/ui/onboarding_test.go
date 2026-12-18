package ui

// 首次引导页:没有机器人、也没走过引导时占住主区;分四步、可上一步/下一步;
// 完成只落配置(不建机器人/项目组),跳过后不再自动出现,设置页可以重新打开。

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

// onboardApp 造一份「第一次启动」的最小状态:没有机器人、没有会话、没有偏好,
// 状态与配置都落在临时目录(家目录与机器人根目录的默认值也跟着隔离)。
func onboardApp(t *testing.T) (*UI, *app.App, string) {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(app.SetStatePath(filepath.Join(dir, "state.json")))
	t.Cleanup(app.SetConfigPath(filepath.Join(dir, "config.json")))
	t.Setenv("ADA_BOT_RUNTIME_ARGS", "")
	a := &app.App{}
	return New(a), a, dir
}

// writePreset 写一个能通过校验的 preset 文件。
func writePreset(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "rpc.preset.json")
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// onboardStepThree 连点三次「下一步」到确认页。
func onboardStepThree(t *testing.T, tt *mui.Tester) {
	t.Helper()
	for i := 0; i < 3; i++ {
		if err := tt.Click("下一步"); err != nil {
			t.Fatalf("第 %d 次点下一步失败: %v", i+1, err)
		}
		tt.Advance(120 * time.Millisecond)
		tt.Frame()
	}
}

// TestOnboardingShownOnFirstRun 守住「第一次启动先看引导」:第一步是数据与目录,
// 两个目录预填实际生效的默认路径,底部是下一步而不是完成。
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
	for _, want := range []string{"欢迎使用 Ada Chat", "1. 数据与目录", "数据目录", "机器人根目录", "下一步"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("引导页缺少 %q: %v", want, tt.Texts())
		}
	}
	if !tt.HasText("第 1 步,共 4 步 · 数据与目录") {
		t.Fatalf("引导页缺少进度文案: %v", tt.Texts())
	}
	for _, want := range []string{
		"显示在你发送的消息旁；可留空",
		"技能、长期记忆、MCP 与任务清单的根目录；留空跟随默认。",
		"导入机器人时按名字新建项目目录；留空跟随默认。",
	} {
		if !tt.HasText(want) {
			t.Fatalf("引导页字段说明应直接可见 %q: %v", want, tt.Texts())
		}
	}
	if tt.HasText("查看说明") {
		t.Fatal("引导页字段说明不应再藏在问号 tooltip 里")
	}
	shotOnboard(t, tt, "onboarding-step1.png")
}

// TestOnboardingStepsNavigate 守住上一步/下一步:每一步只显示自己的内容,
// 进度文案跟着走,回到第一步时草稿还在。
func TestOnboardingStepsNavigate(t *testing.T) {
	u, _, _ := onboardApp(t)
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("点下一步失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if u.onboardStep != 1 {
		t.Fatalf("应到第 2 步,实际 %d", u.onboardStep)
	}
	if !tt.HasText("第 2 步,共 4 步") || !tt.HasText("2. Agent") {
		t.Fatalf("第 2 步内容不对: %v", tt.Texts())
	}
	if !tt.HasText("RPC 会话装配用的 preset；传给 ada rpc --preset，留空回落到 ADA_GO_AGENT_PRESET") {
		t.Fatalf("第 2 步的 preset 说明应直接可见: %v", tt.Texts())
	}
	if err := tt.Click("上一步"); err != nil {
		t.Fatalf("点上一步失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if u.onboardStep != 0 {
		t.Fatalf("应回到第 1 步,实际 %d", u.onboardStep)
	}
	if !tt.HasText("1. 数据与目录") {
		t.Fatalf("回到第 1 步应显示数据与目录: %v", tt.Texts())
	}
}

// TestOnboardingRequiresPreset 守住第二步的必填:没有 preset(也没有环境变量)时
// 不能继续,错误留在页面上。
func TestOnboardingRequiresPreset(t *testing.T) {
	u, _, _ := onboardApp(t)
	u.onboard.AgentPreset = ""
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("点下一步失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("下一步"); err != nil {
		t.Fatalf("点下一步失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if u.onboardStep != 1 {
		t.Fatalf("缺 preset 时不该离开第 2 步,实际 %d", u.onboardStep)
	}
	if !tt.HasText("Agent preset 必填") {
		t.Fatalf("应提示 preset 必填: %v", tt.Texts())
	}
}

// TestOnboardingEndpointRequired 守住第三步:选 OpenAI 兼容时 endpoint 不合法不能继续。
func TestOnboardingEndpointRequired(t *testing.T) {
	u, _, _ := onboardApp(t)
	dir := t.TempDir()
	u.onboard.AgentPreset = writePreset(t, dir)
	u.onboard.Provider = "openai"
	u.onboard.Endpoint = "not-a-url"
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	onboardStepThree(t, tt)
	// onboardStepThree 会点三次下一步:前两次成功(0→1→2),第三次应在第 3 步被拦住。
	if u.onboardStep != 2 {
		t.Fatalf("endpoint 非法时不该进入确认页,实际第 %d 步", u.onboardStep+1)
	}
	if !tt.HasText("Endpoint 必须是 http(s) 地址") {
		t.Fatalf("应提示 endpoint 格式: %v", tt.Texts())
	}
}

// TestOnboardingFinishSaves 守住完成:资料/目录/preset/供应商写进偏好并落盘,
// 引导页关闭;默认目录不存在时会替用户建出来。
func TestOnboardingFinishSaves(t *testing.T) {
	u, a, cfgDir := onboardApp(t)
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	preset := writePreset(t, dir)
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
	onboardStepThree(t, tt)
	if _, ok := tt.Find("4. 确认"); !ok {
		t.Fatalf("确认页缺少配置摘要: %v", tt.Texts())
	}
	if !tt.HasText("确认后写入设置并进入工作台；之后都能在设置里改，引导不会创建任何机器人或项目组。") {
		t.Fatalf("确认页说明应直接可见: %v", tt.Texts())
	}
	shotOnboard(t, tt, "onboarding-confirm.png")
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

// TestOnboardingFinishCreatesNothing 守住初始化只落配置:完成引导之后仍是空工作台,
// 不自动建测试机器人或项目组。
func TestOnboardingFinishCreatesNothing(t *testing.T) {
	u, a, _ := onboardApp(t)
	u.onboard.AgentPreset = writePreset(t, t.TempDir())
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	onboardStepThree(t, tt)
	if err := tt.Click("完成，开始使用"); err != nil {
		t.Fatalf("点完成失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if len(a.Bots) != 0 || len(a.Teams) != 0 {
		t.Fatalf("引导不该创建机器人/项目组: bots=%d teams=%d", len(a.Bots), len(a.Teams))
	}
}

// TestOnboardingSkipMarksOnboarded 守住跳过:记下问过了,不改任何配置,
// 也不创建任何东西。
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
	if len(a.Bots) != 0 || len(a.Teams) != 0 {
		t.Fatalf("跳过不该创建机器人/项目组: bots=%d teams=%d", len(a.Bots), len(a.Teams))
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
	u.settingsTab = settingsTabOther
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
