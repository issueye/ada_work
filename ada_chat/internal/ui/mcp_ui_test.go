package ui_test

// MCP 管理页由内置 UI 插件画在 page.main 上;这里验证宿主能把整页打开、
// 页头/返回栏就位,并渲染出测试/启停入口,保存后留在整页。

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"net/http"
	"net/http/httptest"

	"ada_chat/internal/app"
	"ada_chat/internal/plugins"
	"ada_chat/internal/ui"
)

func TestMCPPageLayout(t *testing.T) {
	dir := t.TempDir()
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     int64  `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-06-18",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "adago_design", "version": "0.1.0"},
			}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "project_list", "inputSchema": map[string]any{"type": "object"}}}}
		default:
			http.Error(w, "unknown", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer probe.Close()

	a := &app.App{ActiveID: 1}
	a.Bots = []*app.Bot{{ID: 1, Name: "bot", Workspace: dir}}
	a.Sessions = []*app.Session{{ID: 1, BotID: 1}}
	raw, _ := json.Marshal(map[string]any{"servers": map[string]any{
		"adago_design": map[string]any{"url": probe.URL},
		"filesystem":   map[string]any{"command": "npx", "args": []any{"-y", "server"}},
	}})
	if err := os.MkdirAll(a.BotDataDir(1), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.BotMCPFile(1), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := plugins.New(a, func(fn func()) { fn() })
	if err != nil {
		t.Fatalf("创建插件宿主: %v", err)
	}
	h.Start()
	t.Cleanup(h.Stop)

	view := ui.New(a)
	view.SetPlugins(h)
	tt := mui.NewTester(view.Root, 900, 700)
	tt.Frame()
	if err := h.OpenMCP(); err != nil {
		t.Fatalf("打开 MCP 管理页: %v", err)
	}
	waitText(t, tt, "MCP 服务器")
	waitText(t, tt, "adago_design")
	waitText(t, tt, "测试")
	waitText(t, tt, "停用")
	if !tt.HasText("← 返回对话") || tt.HasText("本机运行") {
		t.Fatalf("MCP 应以整页接管主区: %v", tt.Texts())
	}
	// 测试连接走 host.mcp.test 临时探测一次真实 MCP;只读，不写配置。
	if err := tt.Click("测试"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !tt.HasText("连接成功") {
		if time.Now().After(deadline) {
			t.Fatalf("等待连接结果超时: %v", tt.Texts())
		}
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if !tt.HasText("1 个工具") {
		t.Fatalf("连接结果没有工具数: %v", tt.Texts())
	}
	shot(t, tt, "mcp-page.png")

	// 停用第一台 server 后保存:页面出现「已停用」,写回文件 enabled=false。
	if err := tt.Click("停用"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "已停用")
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	var saved struct {
		Servers map[string]struct {
			Enabled *bool `json:"enabled"`
		} `json:"servers"`
	}
	data, err := os.ReadFile(a.BotMCPFile(1))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if e := saved.Servers["adago_design"].Enabled; e == nil || *e {
		t.Fatalf("保存后 adago_design 应为 enabled=false: %s", data)
	}
}
