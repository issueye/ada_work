package ui_test

// 左侧插件面板:侧栏底部、用户区上方的「插件」按钮打开一个抽屉,
// 每个插件一块图标。原生功能(Agent / 供应商 / 常规设置 / 运行日志)留在用户菜单,
// 插件(MCP 管理、定时任务、插件列表)只在这里,两边不混。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// openPluginTray 点侧栏底部的「插件」按钮,等抽屉滑出来。
func openPluginTray(t *testing.T, tt *mui.Tester) {
	t.Helper()
	if err := tt.Click("插件"); err != nil {
		t.Fatalf("点「插件」按钮失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
}

// openPluginFromTray 从插件面板进入一个插件;图标块的可访问名字是「打开插件 <名字>」。
func openPluginFromTray(t *testing.T, tt *mui.Tester, name string) {
	t.Helper()
	openPluginTray(t, tt)
	if err := tt.Click("打开插件 " + name); err != nil {
		t.Fatalf("点插件图标 %q 失败: %v", name, err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
}

// trayApp 造一个接上插件宿主的工作台(内置插件真的装载)。
func trayApp(t *testing.T) (*app.App, *mui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	return a, tt
}

// TestPluginTrayShowsPluginsAsIcons 守住面板本身:一个插件一块图标,点得开也关得上。
func TestPluginTrayShowsPluginsAsIcons(t *testing.T) {
	_, tt := trayApp(t)

	openPluginTray(t, tt)
	// 内置插件按名字出现在栅格里(名字来自 plugin.json 的 name)。
	// 内置技术 slug 在界面显示为可读的中文用途名，原始 ID 保留在列表次行。
	for _, name := range []string{"MCP 服务", "定时任务", "任务面板", "会话用量"} {
		if _, ok := tt.Find("打开插件 " + name); !ok {
			t.Fatalf("插件面板里缺少 %q 的图标\n文本: %v", name, tt.Texts())
		}
	}
	if _, ok := tt.Find("插件列表"); !ok {
		t.Fatal("插件面板底部应有通往完整列表的入口")
	}
	shot(t, tt, "plugin-tray.png")

	// Esc 关掉。
	tt.Key(0, mui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("打开插件 MCP 服务"); ok {
		t.Fatalf("按 Esc 后插件面板应关闭\n文本: %v", tt.Texts())
	}
}

// TestPluginTrayOpensPagePlugin 守住「整页类插件点图标就打开」:
// MCP 客户端声明了 page.main,点图标后由宿主打开整页并收起插件抽屉。
func TestPluginTrayOpensPagePlugin(t *testing.T) {
	_, tt := trayApp(t)

	openPluginFromTray(t, tt, "MCP 服务")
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
	todo, okTodo := tt.Find("打开插件 任务面板")
	mcp, okMCP := tt.Find("打开插件 MCP 服务")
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

	openPluginFromTray(t, tt, "会话用量")
	waitText(t, tt, "#session-stats")
	if _, ok := tt.Find("从插件面板进入"); !ok {
		t.Fatalf("进插件列表后应高亮被点的那一行\n文本: %v", tt.Texts())
	}
	if _, ok := tt.Find("返回对话"); !ok {
		t.Fatal("应该落到插件列表整页")
	}
}

// TestPluginTrayOpensWorkflowPanel 守住流程编排面板的入口:它和 MCP、定时任务一样
// 画在 dialog.layer 上,必须在 openByEvent 表里,否则点图标只会跳到插件列表——
// 用户会以为「界面没做出来」(这条就是 0.1.4 包里发生的事)。
func TestPluginTrayOpensWorkflowPanel(t *testing.T) {
	_, tt := trayApp(t)

	openPluginFromTray(t, tt, "流程编排")
	// 面板文字是整段说明(不是可点击控件),所以按「节点文本包含」判断,
	// 顺带确认它真的被打开成了弹窗,而不是落到插件列表。
	if !containsNodeText(tt, "工作区编排") {
		t.Fatalf("流程编排弹窗没打开\n文本: %v", tt.Texts())
	}
	// 面板是可编辑的画布:有「新建」与三种步骤的入口,不是一张空列表。
	shot(t, tt, "workflow-panel.png")
	for _, want := range []string{"新建", "+ 派活步骤", "保存", "删除"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("弹窗里应有 %q\n文本: %v", want, tt.Texts())
		}
	}
}

// containsNodeText 判断某个节点的文本里包含子串。
func containsNodeText(tt *mui.Tester, want string) bool {
	for _, s := range tt.Texts() {
		if strings.Contains(s, want) {
			return true
		}
	}
	return false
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

// TestWorkflowPanelShowsCanvasNodes 守住画布本身:定义里的步骤要画成节点链,
// 节点带动作类型与「最近一次运行」的状态(完成/失败),顺序与定义一致。
func TestWorkflowPanelShowsCanvasNodes(t *testing.T) {
	a, tt := trayApp(t)
	ws := a.Bots[0].Workspace
	defDir := filepath.Join(ws, "workflows")
	runDir := filepath.Join(ws, ".ada", "workflow", "runs")
	for _, d := range []string{defDir, runDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	def := `{"workflow":"pipe","description":"两步接力","steps":[
	  {"id":"api","bot":"小B","task":"补登录接口"},
	  {"id":"ui","bot":"小C","task":"接 $.api.result 做页面"}]}`
	if err := os.WriteFile(filepath.Join(defDir, "pipe.json"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	run := `{"runId":"wf-1","workflow":"pipe","failed":"ui",
	  "updatedAt":"2026-12-11T21:30:00Z","completed":["api"],"skipped":[]}`
	if err := os.WriteFile(filepath.Join(runDir, "wf-1.json"), []byte(run), 0o644); err != nil {
		t.Fatal(err)
	}

	openPluginFromTray(t, tt, "流程编排")
	if !containsNodeText(tt, "两步接力") {
		t.Fatalf("画布应显示定义里的说明\n文本: %v", tt.Texts())
	}
	// 节点按顺序出现,每格写清「派给谁 + 做什么」,并带上最近一次运行的结论。
	for _, want := range []string{"api", "小B", "补登录接口", "完成", "ui", "小C", "失败"} {
		if !containsNodeText(tt, want) {
			t.Fatalf("画布缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "workflow-canvas.png")
}
