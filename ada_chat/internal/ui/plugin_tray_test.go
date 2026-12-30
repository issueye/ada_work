package ui_test

// 左侧插件面板:侧栏底部、用户区上方的「插件」按钮打开一个抽屉,
// 每个插件一块图标。原生功能(Agent / 供应商 / 常规设置 / 运行日志)留在用户菜单,
// 插件(MCP 管理、定时任务、插件列表)只在这里,两边不混。

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// openPluginTray 点侧栏底部的「插件」按钮,等抽屉滑出来。
func openPluginTray(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	if err := tt.Click("插件"); err != nil {
		t.Fatalf("点「插件」按钮失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
}

// openPluginFromTray 从插件面板进入一个插件;图标块的可访问名字是「打开插件 <名字>」。
func openPluginFromTray(t *testing.T, tt *hostui.Tester, name string) {
	t.Helper()
	openPluginTray(t, tt)
	// 可直达念「打开插件 X」,随对话类念「查看插件 X 详情」。
	if err := tt.Click("打开插件 " + name); err != nil {
		if err := tt.Click("查看插件 " + name + " 详情"); err != nil {
			t.Fatalf("点插件图标 %q 失败: %v", name, err)
		}
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
}

// trayApp 造一个接上插件宿主的工作台(内置插件真的装载)。
func trayApp(t *testing.T) (*app.App, *hostui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()
	return a, tt
}

// TestPluginTrayShowsPluginsAsIcons 守住面板本身:一个插件一块图标,点得开也关得上。
func TestPluginTrayShowsPluginsAsIcons(t *testing.T) {
	_, tt := trayApp(t)

	openPluginTray(t, tt)
	// 内置插件按名字出现在栅格里(名字来自 plugin.json 的 name)。
	// 内置技术 slug 在界面显示为可读的中文用途名，原始 ID 保留在列表次行。
	for _, name := range []string{"打开插件 MCP 服务器", "打开插件 定时任务", "查看插件 任务面板 详情", "打开插件 消息总线"} {
		if _, ok := tt.Find(name); !ok {
			t.Fatalf("插件面板里缺少 %q 的图标\n文本: %v", name, tt.Texts())
		}
	}
	if _, ok := tt.Find("插件列表"); !ok {
		t.Fatal("插件面板底部应有通往完整列表的入口")
	}
	shot(t, tt, "plugin-tray.png")

	// Esc 关掉。
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("打开插件 MCP 服务器"); ok {
		t.Fatalf("按 Esc 后插件面板应关闭\n文本: %v", tt.Texts())
	}
}

// TestPluginTrayOpensPagePlugin 守住「整页类插件点图标就打开」:
// MCP 客户端声明了 page.main,点图标后由宿主打开整页并收起插件抽屉。
func TestPluginTrayOpensPagePlugin(t *testing.T) {
	_, tt := trayApp(t)

	openPluginFromTray(t, tt, "MCP 服务器")
	waitText(t, tt, "新增服务器")
	if !tt.HasText("返回对话") || hasSendButton(tt) {
		t.Fatalf("mcp-client 应打开为主区整页: %v", tt.Texts())
	}
	// 面板自己收起:否则它会盖住刚打开的整页左侧。
	if _, ok := tt.Find("插件列表"); ok {
		t.Fatal("进入插件后插件面板应已收起")
	}
}

// TestPluginTrayGroupsByCategory 守住插件抽屉按分类展示:
// 三个分组标题按固定顺序出现,各组的插件落在对应标题之后。
func TestPluginTrayGroupsByCategory(t *testing.T) {
	_, tt := trayApp(t)
	openPluginTray(t, tt)

	labels := []string{"对话与任务", "集成与自动化", "运行与诊断"}
	prevY := float32(-1)
	for _, label := range labels {
		rect, ok := tt.Find(label)
		if !ok {
			t.Fatalf("插件抽屉缺少分类标题 %q: %v", label, tt.Texts())
		}
		if rect.Y <= prevY {
			t.Fatalf("分类 %q 应排在前一组下方: y=%v prev=%v", label, rect.Y, prevY)
		}
		prevY = rect.Y
	}
	// 每组至少一个插件落在本组标题下方、下一组标题上方。
	assist, _ := tt.Find("对话与任务")
	automation, _ := tt.Find("集成与自动化")
	diagnostics, _ := tt.Find("运行与诊断")
	todo, okTodo := tt.Find("查看插件 任务面板 详情")
	mcp, okMCP := tt.Find("打开插件 MCP 服务器")
	bus, okBus := tt.Find("打开插件 消息总线")
	if !okTodo || !okMCP || !okBus {
		t.Fatalf("分类里的插件入口缺失: todo=%v mcp=%v bus=%v", okTodo, okMCP, okBus)
	}
	if todo.Y < assist.Y || todo.Y >= automation.Y {
		t.Fatalf("任务面板应在「对话与任务」组: todo=%v assist=%v automation=%v", todo, assist, automation)
	}
	if mcp.Y < automation.Y || mcp.Y >= diagnostics.Y {
		t.Fatalf("mcp-client 应在「集成与自动化」组: mcp=%v automation=%v diagnostics=%v", mcp, automation, diagnostics)
	}
	if bus.Y <= diagnostics.Y {
		t.Fatalf("消息总线应在「运行与诊断」组: bus=%v diagnostics=%v", bus, diagnostics)
	}
}

// TestPluginTrayAmbientGoesToDetail 守住「随对话出现」的插件:
// 它没有可打开的一页,点图标进插件列表并高亮那一行。
func TestPluginTrayAmbientGoesToDetail(t *testing.T) {
	_, tt := trayApp(t)

	openPluginFromTray(t, tt, "回顾浮窗")
	waitText(t, tt, "#review-panel")
	if _, ok := tt.Find("从插件面板进入"); !ok {
		t.Fatalf("进插件列表后应高亮被点的那一行\n文本: %v", tt.Texts())
	}
	if _, ok := tt.Find("返回会话"); !ok {
		t.Fatal("应该落到插件列表整页")
	}
}

// TestPopoverKeepsNativeOnly 守住「原生和插件分开」:// 用户菜单里不该再有插件入口(它们都在侧栏底部的插件面板里)。
func TestPopoverKeepsNativeOnly(t *testing.T) {
	_, tt := trayApp(t)

	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	for _, pluginEntry := range []string{"插件列表", "定时任务", "MCP 服务器"} {
		if _, ok := tt.Find(pluginEntry); ok {
			t.Fatalf("用户菜单里不该有插件入口 %q", pluginEntry)
		}
	}
	for _, nativeEntry := range []string{"供应商", "常规设置", "运行日志"} {
		if _, ok := tt.Find(nativeEntry); !ok {
			t.Fatalf("用户菜单里缺少原生入口 %q", nativeEntry)
		}
	}
	if _, ok := tt.Find("Agent"); ok {
		t.Fatal("Agent 已并入常规设置，不应再出现在用户菜单")
	}
}

// TestPluginTrayDialogOnlyAskOpensByEvent 守住 dialog-only 统一入口:
// ask-helper 不是硬编码名单成员,托盘点它也发 open 事件;无待答
// 提问时明示 toast,而不是落到插件详情页或无反应。
func TestPluginTrayDialogOnlyAskOpensByEvent(t *testing.T) {
	_, tt := trayApp(t)
	openPluginFromTray(t, tt, "提问与通知")
	waitText(t, tt, "当前没有待回答的提问;机器人提问时会自动弹出")
	if _, ok := tt.Find("从插件面板进入"); ok {
		t.Fatalf("dialog-only 插件不应落到插件详情页: %v", tt.Texts())
	}
}
