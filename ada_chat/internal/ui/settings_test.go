package ui_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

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
	tt := mui.NewTester(u.Root, 980, 720)
	tt.Frame()

	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	for _, label := range []string{"供应商", "常规设置"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("Popover 里缺少入口 %q", label)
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
	tt := mui.NewTester(u.Root, 980, 780)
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

// TestGeneralSettingsIsPage 守住常规设置现在是主区独立页而不是模态弹窗:
// 侧栏仍然可用，点会话即可离开设置页；页头左侧「设置」、右侧「取消 / 保存」；
// 取消不写入草稿改动。
func TestGeneralSettingsIsPage(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 780)
	tt.Frame()
	openSettingsForTest(t, tt)

	for _, want := range []string{"设置", "取消", "保存", "搜索设置", "显示名称"} {
		if _, ok := tt.Find(want); !ok && !tt.HasText(want) {
			t.Fatalf("常规设置页缺少 %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("你好"); !ok {
		t.Fatal("常规设置是主区页，左侧会话列表应保持可见")
	}

	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("切换外观与输入失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("浅色"); err != nil {
		t.Fatalf("选择浅色失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点取消失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("显示名称"); ok {
		t.Fatal("点取消后设置页应关闭")
	}
	if a.Prefs.Theme != "" {
		t.Fatalf("取消不应写入偏好: %q", a.Prefs.Theme)
	}

	// 设置页打开期间，侧栏仍可切会话——页面不是模态遮罩。
	openSettingsForTest(t, tt)
	if err := tt.Click("你好"); err != nil {
		t.Fatalf("点侧栏会话失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("显示名称"); ok {
		t.Fatal("点侧栏会话应退出常规设置页")
	}
}

// TestProviderPageIndependent 守住「供应商」是主区独立 page，不再是模态弹窗:
// 它显示供应商字段,且不显示 Agent 的路径字段。
func TestProviderPageIndependent(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Provider = "openai"
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 720)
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
