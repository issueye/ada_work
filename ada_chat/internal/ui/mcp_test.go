package ui_test

// MCP 管理是 page.main 整页:从左侧插件抽屉点「mcp-client」进入,宿主画页头与
// 返回栏,内容由内置 UI 插件渲染,数据来自 host.mcp.get,保存走 host.mcp.save。

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// mcpApp 造一份「一个机器人 + 一个会话 + 已配置 filesystem」的状态。
func mcpApp(t *testing.T) (*app.App, string) {
	t.Helper()
	a := baseApp(t)
	dir := t.TempDir()
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: dir}}
	a.Sessions[0].BotID = 1
	doc := map[string]any{"servers": map[string]any{
		"filesystem": map[string]any{
			"command": "npx",
			"args":    []any{"-y", "@modelcontextprotocol/server-filesystem", "."},
		},
	}}
	raw, _ := json.Marshal(doc)
	if err := os.MkdirAll(a.BotDataDir(1), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.BotMCPFile(1), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return a, dir
}

// openMCPDialog 从侧栏底部的插件面板打开 MCP 整页(沿用旧 helper 名减少改动),
// 插件页组件挂载后要等首帧把服务器与新增表单渲染出来。
func openMCPDialog(t *testing.T, tt *hostui.Tester) {
	t.Helper()
	openPluginFromTray(t, tt, "MCP 服务器")
	waitText(t, tt, "新增服务器")
}

// TestMCPManagerIndependent 守住「MCP 是独立整页」:
// 常规设置里不再有 MCP 配置;插件抽屉点图标后插件通过 page.main 接管主区,
// 有宿主页头/返回栏,不再画遮罩弹窗,也不再有插件自绘的关闭 ×。
func TestMCPManagerIndependent(t *testing.T) {
	a, _ := mcpApp(t)
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()

	// 常规设置只放偏好:不应再混入 MCP。
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("常规设置"); err != nil {
		t.Fatalf("打开常规设置失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("MCP 服务器"); ok {
		t.Fatal("常规设置不应再包含 MCP 配置")
	}
	if _, ok := tt.Find("保存配置"); ok {
		t.Fatal("常规设置不应再包含 MCP 的保存按钮")
	}
	if _, ok := tt.Find("个人资料"); !ok {
		t.Fatal("常规设置应仍然显示自己的字段")
	}
	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("从常规设置返回对话失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// 独立整页:宿主提供页头「MCP 服务器」与返回入口,插件画路径、列表、新增区。
	openMCPDialog(t, tt)
	for _, want := range []string{"MCP 服务器", "filesystem", "新增服务器", "添加", "刷新", "保存"} {
		waitText(t, tt, want)
	}
	if !tt.HasText("返回对话") {
		t.Fatal("MCP 整页应有宿主提供的返回栏")
	}
	if hasSendButton(tt) {
		t.Fatal("MCP 整页接管主区后不应再画对话输入框")
	}
	if tt.HasText("新建任务") {
		t.Fatal("打开 MCP 整页时不应把同样声明 page.main 的定时任务页也画出来")
	}
	if _, ok := tt.Find("取消"); ok {
		t.Fatal("整页不再有弹窗式的取消按钮")
	}
	shot(t, tt, "mcp-manager.png")

	// 返回对话由宿主的「返回对话」收回整页,插件内容消失、对话输入框回来。
	if err := tt.Click("返回对话"); err != nil {
		t.Fatalf("点返回对话失败: %v", err)
	}
	waitNoText(t, tt, "新增服务器")
	waitText(t, tt, "发送")
	if h.PageOwner() != "" {
		t.Fatalf("返回后 page.main 应空闲,实际 %q", h.PageOwner())
	}
	// 再次进入仍能打开(组件实例复用后靠 open 事件重新读取配置)。
	openMCPDialog(t, tt)
	if h.PageOwner() != "mcp-client" {
		t.Fatalf("再次进入后 page.main 应归 mcp-client,实际 %q", h.PageOwner())
	}
}

// TestMCPManagerAddAndSave 走一遍整页里的操作:填名称/命令/参数 → 添加 → 保存,
// 确认 host.mcp.save 真的把新 server 写进 .ada/mcp.json。
func TestMCPManagerAddAndSave(t *testing.T) {
	a, _ := mcpApp(t)
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 980, 900)
	tt.Frame()
	openMCPDialog(t, tt)
	waitText(t, tt, "filesystem")

	// 按字段无障碍名聚焦填写(UED 批4 输入框补 label 后,
	// 不再靠坐标猜输入框位置,标签增高也不漂)。
	for _, field := range []struct{ label, value string }{
		{"服务器名称", "web"},
		{"stdio 命令", "npx"},
		{"stdio 参数（空格分隔）", "-y server-web"},
	} {
		if err := tt.Focus(field.label); err != nil {
			t.Fatalf("聚焦字段 %q: %v", field.label, err)
		}
		tt.Type(field.value)
	}
	tt.Frame()
	if err := tt.Click("添加"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitText(t, tt, "web")
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitText(t, tt, "MCP 配置已保存,重启机器人进程生效")
	// 保存后留在整页继续编辑,不再像弹窗那样自动关闭。
	if !tt.HasText("新增服务器") || !tt.HasText("返回对话") {
		t.Fatalf("保存后应仍停留在 MCP 整页: %v", tt.Texts())
	}

	raw, err := os.ReadFile(a.BotMCPFile(1))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Servers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Servers["web"].Command != "npx" || len(got.Servers["web"].Args) != 2 {
		t.Fatalf("弹窗保存的 web server 不正确: %s", raw)
	}
}
