package bridge_test

// tool/mcp-client(TS)的对等测试:HTTP/SSE/配置文件/stdio 转发与环境变量展开。

import (
	"bufio"
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// fakeMCP 是最小 MCP Streamable HTTP server:initialize、tools/list、tools/call;
// 路径以 /sse 结尾时 tools/list 用 SSE 返回。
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
					map[string]any{"type": "text", "text": "echo: " + mcpStringArg(p.Arguments, "text")},
				}}
			case "explode":
				result = map[string]any{
					"content": []any{map[string]any{"type": "text", "text": "boom"}},
					"isError": true,
				}
			default:
				writeMCPRPCError(w, req.ID, -32602, "未知工具")
				return
			}
		default:
			writeMCPRPCError(w, req.ID, -32601, "未知方法")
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

func writeMCPRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": json.RawMessage(id),
		"error": map[string]any{"code": code, "message": msg},
	})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func mcpStringArg(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// mountMCPWith 挂载 seam-tools + 可选测试依赖 + TS mcp-client。
func mountMCPWith(t *testing.T, conf map[string]any, setup func(*kernaltest.App)) (*kernaltest.App, *seamtools.Registry) {
	t.Helper()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mountBuiltin(t, app, "seam-tools", nil)
	if setup != nil {
		setup(app)
	}
	mountInto(t, app, "../../plugins/tool/mcp-client", conf)
	raw, err := app.Root().Service("tools")
	if err != nil {
		t.Fatal(err)
	}
	return app, raw.(*seamtools.Registry)
}

func mountMCP(t *testing.T, conf map[string]any) (*kernaltest.App, *seamtools.Registry) {
	return mountMCPWith(t, conf, nil)
}

func mcpResultText(res seamtools.Result) string {
	var b strings.Builder
	for _, blk := range res.Content {
		b.WriteString(blk.Text)
	}
	return b.String()
}

func TestMCPRegistersAndForwardsTools(t *testing.T) {
	srv := fakeMCP(t)
	defer srv.Close()
	_, reg := mountMCP(t, map[string]any{
		"servers": map[string]any{
			"fake": map[string]any{"url": srv.URL, "timeoutMs": 5000},
		},
	})
	list, err := reg.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, info := range list {
		names[info.Name] = true
	}
	for _, want := range []string{"mcp__fake__echo", "mcp__fake__explode"} {
		if !names[want] {
			t.Fatalf("缺少 %s: %+v", want, list)
		}
	}
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: "mcp__fake__echo", Args: json.RawMessage(`{"text":"hi"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != seamtools.StatusOK || mcpResultText(res) != "echo: hi" {
		t.Fatalf("echo 结果 = %+v / %q", res, mcpResultText(res))
	}
	res, err = reg.Invoke(context.Background(), seamtools.CallInfo{Name: "mcp__fake__explode", Args: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != seamtools.StatusError || mcpResultText(res) != "boom" {
		t.Fatalf("isError 应映射成 error: %+v / %q", res, mcpResultText(res))
	}
}

func TestMCPMcpServersAliasAndPrefix(t *testing.T) {
	srv := fakeMCP(t)
	defer srv.Close()
	_, reg := mountMCP(t, map[string]any{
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
	doc := map[string]any{"servers": map[string]any{"fake": map[string]any{"url": srv.URL}}}
	raw, _ := json.Marshal(doc)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	_, reg := mountMCPWith(t, map[string]any{"file": path}, func(app *kernaltest.App) {
		mountBuiltin(t, app, "seam-fs", nil)
		mountBuiltin(t, app, "fs-local", map[string]any{
			"workspace": t.TempDir(),
			"readRoots": []string{path},
		})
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
	_, reg := mountMCPWith(t, map[string]any{}, func(app *kernaltest.App) {
		mountBuiltin(t, app, "seam-fs", nil)
		mountBuiltin(t, app, "fs-local", map[string]any{"workspace": dir})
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
		t.Fatalf("默认 .ada/mcp.json 未生效: %+v", list)
	}
}

func TestMCPSSEToolsList(t *testing.T) {
	srv := fakeMCP(t)
	defer srv.Close()
	_, reg := mountMCP(t, map[string]any{
		"servers": map[string]any{"fake": map[string]any{"url": srv.URL + "/sse"}},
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
	_, reg := mountMCP(t, map[string]any{
		"servers": map[string]any{"off": map[string]any{"url": srv.URL, "enabled": false}},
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
	_, reg := mountMCP(t, map[string]any{
		"servers": map[string]any{"bad": map[string]any{"url": srv.URL}},
	})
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
	_, reg := mountMCPWith(t, map[string]any{"file": path}, func(app *kernaltest.App) {
		mountBuiltin(t, app, "seam-fs", nil)
		mountBuiltin(t, app, "fs-local", map[string]any{
			"workspace": t.TempDir(),
			"readRoots": []string{path},
		})
	})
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

// TestMCPHeaderEnvExpand 守住 ${VAR} 经 ada:env.expand 展开,而不是在 JS 里读全量 process.env。
func TestMCPHeaderEnvExpand(t *testing.T) {
	var gotAuth string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		mu.Unlock()
		fakeHandler(w, r)
	}))
	defer srv.Close()
	t.Setenv("ADA_TEST_MCP_TOKEN", "secret-token")
	_, reg := mountMCP(t, map[string]any{
		"servers": map[string]any{"fake": map[string]any{
			"url":     srv.URL,
			"headers": map[string]any{"Authorization": "Bearer ${ADA_TEST_MCP_TOKEN}"},
		}},
	})
	mu.Lock()
	auth := gotAuth
	mu.Unlock()
	if auth != "Bearer secret-token" {
		t.Fatalf("Authorization 未展开环境变量: %q", auth)
	}
	if list, err := reg.List(context.Background()); err != nil || len(list) == 0 {
		t.Fatalf("展开 env 后的 server 未注册工具: %v %+v", err, list)
	}
}

// fakeHandler 与 fakeMCP 共用最小协议实现(供自定义头捕获的 server 调用)。
func fakeHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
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
		result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}}
	case "tools/list":
		result = map[string]any{"tools": []any{map[string]any{"name": "echo", "description": "echo"}}}
	default:
		writeMCPRPCError(w, req.ID, -32601, "未知方法")
		return
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(req.ID), "result": result})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// TestMCPStdioHelper 是被 stdio 测试启动的子进程:按行读 JSON-RPC 并回写响应。
func TestMCPStdioHelper(t *testing.T) {
	if os.Getenv("ADA_MCP_STDIO_HELPER") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	enc := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal([]byte(line), &req) != nil || len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-06-18",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "fake", "version": "1.0.0"},
			}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{
				"name": "echo", "description": "stdio 回显",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}},
			}}}
		case "tools/call":
			var p struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			result = map[string]any{"content": []any{
				map[string]any{"type": "text", "text": "stdio: " + mcpStringArg(p.Arguments, "text")},
			}}
		default:
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": json.RawMessage(req.ID),
				"error": map[string]any{"code": -32601, "message": "未知方法"},
			})
			continue
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(req.ID), "result": result})
	}
	os.Exit(0)
}

func TestMCPStdioRegistersAndForwardsTools(t *testing.T) {
	workspace := t.TempDir()
	_, reg := mountMCPWith(t, map[string]any{
		"servers": map[string]any{
			"fake": map[string]any{
				"command": os.Args[0],
				"args":    []string{"-test.run=^TestMCPStdioHelper$"},
				"env":     map[string]any{"ADA_MCP_STDIO_HELPER": "1"},
			},
		},
	}, func(app *kernaltest.App) {
		mountBuiltin(t, app, "seam-shell", nil)
		mountBuiltin(t, app, "shell-local", map[string]any{"workspace": workspace})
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
		t.Fatalf("stdio server 未注册工具: %+v", list)
	}
	res, err := reg.Invoke(context.Background(), seamtools.CallInfo{Name: "mcp__fake__echo", Args: json.RawMessage(`{"text":"hi"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != seamtools.StatusOK || mcpResultText(res) != "stdio: hi" {
		t.Fatalf("stdio echo 结果 = %+v / %q", res, mcpResultText(res))
	}
}
