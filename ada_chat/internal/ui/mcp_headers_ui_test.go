package ui_test

// MCP 管理页的 HTTP 请求头编辑：服务商要求的 X-API-Key 这类鉴权头
// 必须能在页面里配置并随 host.mcp.save 落盘，而不是只能手改 mcp.json。

import (
	"encoding/json"
	mygoui "github.com/egoist/mygo/ui"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// mcpAuthProbe 是要求请求头的 Streamable HTTP MCP server：缺少指定请求头时
// 像真实服务商一样返回 401，测试连接能借此确认测试时确实带上了页面配置的头。
func mcpAuthProbe(t *testing.T, headerName, headerValue string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(headerName) != headerValue {
			http.Error(w, "missing API key", http.StatusUnauthorized)
			return
		}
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
				"serverInfo":      map[string]any{"name": "keenable", "version": "1.0.0"},
			}
		case "tools/list":
			result = map[string]any{"tools": []any{
				map[string]any{"name": "list_projects", "inputSchema": map[string]any{"type": "object"}},
			}}
		default:
			http.Error(w, "unknown", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
}

func mcpHeaderField(t *testing.T, tt *hostui.Tester, placeholder string) mygoui.AccessInfo {
	t.Helper()
	for _, a := range tt.AccessAll() {
		if a.Role == mygoui.RoleTextField && a.Placeholder == placeholder {
			return a
		}
	}
	t.Fatalf("找不到输入框 %q: %+v", placeholder, tt.AccessAll())
	return mygoui.AccessInfo{}
}

func waitMCPHeaderField(t *testing.T, tt *hostui.Tester, placeholder string) mygoui.AccessInfo {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		for _, a := range tt.AccessAll() {
			if a.Role == mygoui.RoleTextField && a.Placeholder == placeholder {
				return a
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待输入框 %q 超时: %v", placeholder, tt.Texts())
		}
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
}

func fillMCPHeaderField(t *testing.T, tt *hostui.Tester, placeholder, value string) {
	t.Helper()
	field := waitMCPHeaderField(t, tt, placeholder)
	tt.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
	tt.Frame()
	if field.Value != "" {
		tt.Key(mygoui.Cmd, mygoui.KeyA)
	}
	tt.Type(value)
	deadline := time.Now().Add(3 * time.Second)
	for {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		if got := mcpHeaderField(t, tt, placeholder); got.Value == value {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("输入框 %q 的值未更新为 %q", placeholder, value)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestMCPHeaderEditorUsesConfiguredKey 先读回已有 headers，改值后「测试」必须真的
// 带 X-API-Key 去 initialize/tools/list，再保存后确认文件里的 headers 已更新。
func TestMCPHeaderEditorUsesConfiguredKey(t *testing.T) {
	const headerName = "X-API-Key"
	const oldValue = "old-key"
	const newValue = "keen_test_secret"
	srv := mcpAuthProbe(t, headerName, newValue)
	defer srv.Close()

	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir()}}
	a.Sessions[0].BotID = 1
	if err := os.MkdirAll(a.BotDataDir(1), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"servers": map[string]any{
		"keenable": map[string]any{
			"url":     srv.URL,
			"headers": map[string]string{headerName: oldValue},
		},
	}})
	if err := os.WriteFile(a.BotMCPFile(1), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 1000)
	tt.Frame()
	openMCPDialog(t, tt)
	waitText(t, tt, "keenable")
	waitText(t, tt, "请求头 1 项：X-API-Key")

	clickRoleButton(t, tt, "编辑请求头")
	tt.Frame()
	waitText(t, tt, "HTTP 请求头")
	if got := mcpHeaderField(t, tt, "请求头名称，如 X-API-Key").Value; got != headerName {
		t.Fatalf("编辑框没有读回请求头名称: %q", got)
	}
	if got := mcpHeaderField(t, tt, "请求头值，可用 ${VAR}").Value; got != oldValue {
		t.Fatalf("编辑框没有读回请求头值: %q", got)
	}
	fillMCPHeaderField(t, tt, "请求头值，可用 ${VAR}", newValue)
	shot(t, tt, "mcp-headers-editor.png")
	clickRoleButton(t, tt, "完成")
	// 插件事件经 JS loop 异步派发,收起要等新树对账回来,不能只刷一帧断言。
	waitNoText(t, tt, "新增一行")
	shot(t, tt, "mcp-headers-saved.png")

	// 新值必须参与 host.mcp.test 的探测；旧值会被测试 server 的 401 拒绝。
	clickRoleButton(t, tt, "测试")
	waitUntil(t, tt, "连接成功")
	if !tt.HasText("1 个工具") {
		t.Fatalf("带鉴权头的连接测试没有拿到工具数: %v", tt.Texts())
	}
	clickRoleButton(t, tt, "保存")
	waitText(t, tt, "MCP 配置已保存,重启机器人进程生效")

	saved, err := os.ReadFile(a.BotMCPFile(1))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Servers map[string]struct {
			Headers map[string]string `json:"headers"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(saved, &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Servers["keenable"].Headers[headerName]; got != newValue {
		t.Fatalf("保存后的 headers = %q, want %q; file=%s", got, newValue, saved)
	}
}

// TestMCPAddHTTPServerWithHeader 走新增服务器路径：先添加一行请求头，再添加
// keenable 服务器并保存，确认 headers 和 url 写入同一份 mcp.json。
func TestMCPAddHTTPServerWithHeader(t *testing.T) {
	const wantKey = "keen_new_secret"
	srv := mcpAuthProbe(t, "X-API-Key", wantKey)
	defer srv.Close()

	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir()}}
	a.Sessions[0].BotID = 1

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := hostui.NewTester(u.Root(), 1180, 1100)
	tt.Frame()
	openMCPDialog(t, tt)
	waitText(t, tt, "新增服务器")
	fillMCPHeaderField(t, tt, "名称,如 filesystem", "keenable")
	fillMCPHeaderField(t, tt, "HTTP URL", srv.URL)
	if err := tt.Click("添加请求头"); err != nil {
		t.Fatalf("点添加请求头失败: %v", err)
	}
	waitMCPHeaderField(t, tt, "请求头名称，如 X-API-Key")
	fillMCPHeaderField(t, tt, "请求头名称，如 X-API-Key", "X-API-Key")
	fillMCPHeaderField(t, tt, "请求头值，可用 ${VAR}", wantKey)
	clickRoleButton(t, tt, "添加")
	tt.Frame()
	waitText(t, tt, "keenable")
	waitText(t, tt, "请求头 1 项：X-API-Key")
	shot(t, tt, "mcp-headers-new.png")

	clickRoleButton(t, tt, "测试")
	waitUntil(t, tt, "连接成功")
	clickRoleButton(t, tt, "保存")
	waitText(t, tt, "MCP 配置已保存,重启机器人进程生效")
	raw, err := os.ReadFile(a.BotMCPFile(1))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Servers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	got := doc.Servers["keenable"]
	if got.URL != srv.URL || got.Headers["X-API-Key"] != wantKey {
		t.Fatalf("新增 keenable 的 URL/headers 不符: %+v; file=%s", got, raw)
	}
}
