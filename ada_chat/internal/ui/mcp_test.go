package ui_test

// MCP 管理是独立弹窗:入口在左下角用户区,内容由内置 UI 插件(chat-mcp)渲染,
// 数据来自 host.mcp.get,保存走 host.mcp.save;常规设置里不再出现 MCP。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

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
	if err := os.MkdirAll(filepath.Join(dir, ".ada"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".ada", "mcp.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return a, dir
}

// openMCPDialog 从用户区打开 MCP 弹窗。弹窗由插件自己画,宿主只发一次
// open 事件,所以要等插件把第一帧渲染出来。
func openMCPDialog(t *testing.T, tt *mui.Tester) {
	t.Helper()
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("MCP 服务器"); err != nil {
		t.Fatalf("打开 MCP 弹窗失败: %v", err)
	}
	waitText(t, tt, "新增服务器")
}

// TestMCPManagerIndependent 守住「MCP 单独一个管理弹窗」:
// 常规设置里不再有 MCP 配置,入口在用户区,内容由插件渲染。
func TestMCPManagerIndependent(t *testing.T) {
	a, _ := mcpApp(t)
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 980, 900)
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
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("关闭常规设置失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// 独立弹窗:标题、路径、列表、新增区都由 chat-mcp 插件画出来。
	openMCPDialog(t, tt)
	for _, want := range []string{"MCP 服务器", "filesystem", "新增服务器", "保存",
		"保存后重启机器人进程生效;token 用 ${VAR} 占位,不要写进这里。"} {
		waitText(t, tt, want)
	}
	shot(t, tt, "mcp-manager.png")

	// 关闭也归插件:右上角 × 与 Esc 都关掉它自己画的弹窗。
	if err := tt.Click("×"); err != nil {
		t.Fatalf("点关闭 × 失败: %v", err)
	}
	waitNoText(t, tt, "新增服务器")
	openMCPDialog(t, tt)
	tt.Key(0, mui.KeyEscape)
	tt.Frame()
	waitNoText(t, tt, "新增服务器")
}

// TestMCPManagerAddAndSave 走一遍弹窗里的操作:填名称/命令/参数 → 添加 → 保存,
// 确认 host.mcp.save 真的把新 server 写进 .ada/mcp.json。
func TestMCPManagerAddAndSave(t *testing.T) {
	a, dir := mcpApp(t)
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	openMCPDialog(t, tt)
	waitText(t, tt, "filesystem")

	// 位置从控件自身算出来,不写死整窗坐标:弹窗垂直居中,写死会随内容高度漂。
	section, ok := tt.Find("新增服务器")
	if !ok {
		t.Fatal("找不到「新增服务器」")
	}
	add, ok := tt.Find("添加")
	if !ok {
		t.Fatal("找不到「添加」")
	}
	left := section.X
	right := add.X + add.W
	width := right - left
	nameY := section.Y + section.H + 20
	// 第一行:名称 / 命令 两个等宽输入框。
	half := (width - 6) / 2
	tt.ClickAt(left+half/2, nameY)
	tt.Type("web")
	tt.ClickAt(left+half+6+half/2, nameY)
	tt.Type("npx")
	// 第二行:参数 / HTTP URL 两个等宽输入框 + 添加按钮。
	buttonW := add.W
	inputW := (width - 12 - buttonW) / 2
	rowY := add.Y + add.H/2
	tt.ClickAt(left+inputW/2, rowY)
	tt.Type("-y server-web")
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
	waitNoText(t, tt, "新增服务器")

	raw, err := os.ReadFile(filepath.Join(dir, ".ada", "mcp.json"))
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
