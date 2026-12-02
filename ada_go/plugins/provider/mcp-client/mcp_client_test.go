package mcpclient_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel"
	mcpclient "github.com/issueye/ada_go_v2/plugins/provider/mcp-client"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// fakeMCP 是一个最小的 MCP Streamable HTTP server:initialize、tools/list、
// tools/call 三个方法够验证客户端注册与转发。路径以 /sse 结尾时 tools/list
// 用 SSE 返回,覆盖另一种响应形状。
func fakeMCP(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result map[string]any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-06-18",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "fake", "version": "1.0.0"},
			}
		case "tools/list":
			result = map[string]any{"tools": []any{
				map[string]any{
					"name": "echo", "description": "回显文本",
					"inputSchema": map[string]any{
						"type": "object", "required": []any{"text"},
						"properties": map[string]any{"text": map[string]any{"type": "string"}},
					},
					"annotations": map[string]any{"readOnlyHint": true},
				},
				map[string]any{"name": "explode", "description": "总是失败"},
			}}
		case "tools/call":
			var p struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			switch p.Name {
			case "echo":
				result = map[string]any{"content": []any{
					map[string]any{"type": "text", "text": "echo: " + stringArg(p.Arguments, "text")},
				}}
			case "explode":
				result = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": "boom"}},
					"isError": true,
				}
			default:
				writeRPCError(w, req.ID, -32602, "未知工具")
				return
			}
		default:
			writeRPCError(w, req.ID, -32601, "未知方法")
			return
		}
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": json.RawMessage(req.ID), "result": result,
		})
		if strings.HasSuffix(r.URL.Path, "/sse") && req.Method == "tools/list" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: message\ndata: " + string(body) + "\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": json.RawMessage(id),
		"error": map[string]any{"code": code, "message": msg},
	})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func stringArg(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// mountWithConfig 挂载 seam-tools 和 mcp-client,返回注册表。
func mountWithConfig(t *testing.T, conf map[string]any) (*kernel.App, *seamtools.Registry) {
	t.Helper()
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	f, err := app.Plugin(seamtools.Plugin(), kernel.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 seam-tools 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("seam-tools 未就绪: %v", err)
	}
	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	reg := raw.(*seamtools.Registry)

	mf, err := app.Plugin(mcpclient.Plugin(), kernel.NewConfig(conf))
	if err != nil {
		t.Fatalf("挂载 mcp-client 失败: %v", err)
	}
	if err := mf.Ready(context.Background()); err != nil {
		t.Fatalf("mcp-client 未就绪: %v", err)
	}
	return app, reg
}

func TestMCPRegistersAndForwardsTools(t *testing.T) {
	srv := fakeMCP(t)
	defer srv.Close()
	_, reg := mountWithConfig(t, map[string]any{
		"servers": map[string]any{
			"fake": map[string]any{"url": srv.URL, "timeoutMs": 5000},
		},
	})

	list, err := reg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, info := range list {
		names = append(names, info.Name)
	}
	for _, want := range []string{"mcp__fake__echo", "mcp__fake__explode"} {
		found := false
		for _, name := range names {
			if name == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺少 %s: %v", want, names)
		}
	}

	call := seamtools.CallInfo{Name: "mcp__fake__echo", Args: json.RawMessage(`{"text":"hi"}`)}
	res, err := reg.Invoke(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != seamtools.StatusOK || text(res) != "echo: hi" {
		t.Fatalf("echo 结果 = %+v / %q", res, text(res))
	}

	call = seamtools.CallInfo{Name: "mcp__fake__explode", Args: json.RawMessage(`{}`)}
	res, err = reg.Invoke(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != seamtools.StatusError || text(res) != "boom" {
		t.Fatalf("isError 应映射成 error: %+v / %q", res, text(res))
	}
}

func TestMCPMcpServersAliasAndPrefix(t *testing.T) {
	srv := fakeMCP(t)
	defer srv.Close()
	_, reg := mountWithConfig(t, map[string]any{
		"prefix": "x",
		"mcpServers": map[string]any{
			"fake": map[string]any{"url": srv.URL},
		},
	})
	list, err := reg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, info := range list {
		if info.Name == "x__fake__echo" {
			found = true
		}
	}
	if !found {
		t.Fatalf("mcpServers 别名/前缀未生效: %+v", list)
	}
}

func TestMCPLoadsServersFromFile(t *testing.T) {
	srv := fakeMCP(t)
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "mcp.json")
	doc := map[string]any{"servers": map[string]any{
		"fake": map[string]any{"url": srv.URL},
	}}
	raw, _ := json.Marshal(doc)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	_, reg := mountWithConfig(t, map[string]any{"file": path})
	list, err := reg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, info := range list {
		if info.Name == "mcp__fake__echo" {
			found = true
		}
	}
	if !found {
		t.Fatalf("配置文件里的 server 未注册: %+v", list)
	}
}

func TestMCPDefaultFile(t *testing.T) {
	srv := fakeMCP(t)
	defer srv.Close()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".ada"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{"servers": map[string]any{"fake": map[string]any{"url": srv.URL}}}
	raw, _ := json.Marshal(doc)
	if err := os.WriteFile(filepath.Join(dir, ".ada", "mcp.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	_, reg := mountWithConfig(t, map[string]any{})
	list, err := reg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, info := range list {
		if info.Name == "mcp__fake__echo" {
			found = true
		}
	}
	if !found {
		t.Fatalf("默认 .ada/mcp.json 未生效: %+v", list)
	}
}

func TestMCPSSEToolsList(t *testing.T) {
	srv := fakeMCP(t)
	defer srv.Close()
	_, reg := mountWithConfig(t, map[string]any{
		"servers": map[string]any{
			"fake": map[string]any{"url": srv.URL + "/sse"},
		},
	})
	list, err := reg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, info := range list {
		if info.Name == "mcp__fake__echo" {
			found = true
		}
	}
	if !found {
		t.Fatalf("SSE tools/list 未注册: %+v", list)
	}
}

func TestMCPDisabledServerIsSkipped(t *testing.T) {
	srv := fakeMCP(t)
	defer srv.Close()
	_, reg := mountWithConfig(t, map[string]any{
		"servers": map[string]any{
			"off": map[string]any{"url": srv.URL, "enabled": false},
		},
	})
	list, err := reg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range list {
		if strings.HasPrefix(info.Name, "mcp__off__") {
			t.Fatalf("enabled=false 的 server 不应注册工具: %s", info.Name)
		}
	}
}

func TestMCPBadServerIsSkipped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer srv.Close()
	app := kernel.New(kernel.Options{})
	defer func() { _ = app.Stop(context.Background()) }()
	f, err := app.Plugin(seamtools.Plugin(), kernel.NewConfig(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	mf, err := app.Plugin(mcpclient.Plugin(), kernel.NewConfig(map[string]any{
		"servers": map[string]any{"bad": map[string]any{"url": srv.URL}},
	}))
	if err != nil {
		t.Fatalf("坏 server 不应让插件挂载失败: %v", err)
	}
	if err := mf.Ready(context.Background()); err != nil {
		t.Fatalf("坏 server 应被跳过而不是让 agent 起不来: %v", err)
	}
	// 坏 server 被跳过,工具表里不应出现它的工具;内置工具仍然可用。
	reg, _ := kernel.Service[*seamtools.Registry](app.Root(), "tools")
	if reg == nil {
		t.Fatal("tools 服务缺失")
	}
	list, err := reg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range list {
		if strings.HasPrefix(info.Name, "mcp__bad__") {
			t.Fatalf("坏 server 的工具不应注册: %s", info.Name)
		}
	}
}

func text(res seamtools.Result) string {
	var b strings.Builder
	for _, blk := range res.Content {
		b.WriteString(blk.Text)
	}
	return b.String()
}

// 桌面端 .ada/mcp.json 会带 name 与 enabled 字段;agent 侧必须容忍 name,
// 并按 enabled=false 跳过该 server(两边写同一个文件,字段不能各认一半)。
func TestMCPDisabledServerFromFile(t *testing.T) {
	srv := fakeMCP(t)
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "mcp.json")
	doc := map[string]any{"servers": map[string]any{
		"fake": map[string]any{"name": "fake", "url": srv.URL},
		"off":  map[string]any{"name": "off", "command": "no-such-binary", "enabled": false},
	}}
	raw, _ := json.Marshal(doc)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	_, reg := mountWithConfig(t, map[string]any{"file": path})
	list, err := reg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, info := range list {
		names[info.Name] = true
	}
	if !names["mcp__fake__echo"] {
		t.Fatalf("启用的 server 未注册: %+v", list)
	}
	for name := range names {
		if strings.Contains(name, "off") {
			t.Fatalf("enabled=false 的 server 不应注册: %+v", list)
		}
	}
}
