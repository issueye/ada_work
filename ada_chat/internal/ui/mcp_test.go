package ui_test

// MCP 管理页由内置 UI 插件(chat-mcp)渲染,数据来自 host.mcp.get,
// 保存走 host.mcp.save;页面挂在设置的 settings.tab 槽位。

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

func TestMCPManagerPage(t *testing.T) {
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

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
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
	for _, want := range []string{"MCP 服务器", "filesystem", "新增服务器", "保存配置",
		"保存后重启机器人进程生效;token 用 ${VAR} 占位,不要写进这里。"} {
		waitText(t, tt, want)
	}
	shot(t, tt, "mcp-manager.png")
}

// TestMCPManagerAddAndSave 走一遍页面操作:填名称/命令/参数 → 添加 → 保存,
// 确认 host.mcp.save 真的把新 server 写进 .ada/mcp.json。
func TestMCPManagerAddAndSave(t *testing.T) {
	a := baseApp(t)
	dir := t.TempDir()
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: dir}}
	a.Sessions[0].BotID = 1
	doc := map[string]any{"servers": map[string]any{
		"filesystem": map[string]any{"command": "npx", "args": []any{"-y", "server-filesystem", "."}},
	}}
	raw, _ := json.Marshal(doc)
	if err := os.MkdirAll(filepath.Join(dir, ".ada"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".ada", "mcp.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 980, 900)
	tt.Frame()
	if err := tt.Click("老王"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("常规设置"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "filesystem")

	// 坐标与 980×900 的设置弹窗一致:名称/命令并排,参数/URL/添加一行。
	tt.ClickAt(300, 736)
	tt.Type("web")
	tt.ClickAt(560, 736)
	tt.Type("npx")
	tt.ClickAt(300, 782)
	tt.Type("-y server-web")
	tt.Frame()
	if err := tt.Click("添加"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitText(t, tt, "web")
	if err := tt.Click("保存配置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitText(t, tt, "已保存;重启机器人进程生效")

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
		t.Fatalf("页面保存的 web server 不正确: %s", raw)
	}
}
