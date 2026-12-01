package plugins

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeProbeMCP 是最小的 Streamable HTTP MCP server:initialize、initialized、
// tools/list 三个方法足够验证「测试连接」。
func fakeProbeMCP(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				"serverInfo":      map[string]any{"name": "probe", "version": "0.1.0"},
			}
		case "tools/list":
			result = map[string]any{
				"tools": []any{
					map[string]any{"name": "alpha", "inputSchema": map[string]any{"type": "object"}},
					map[string]any{"name": "beta", "inputSchema": map[string]any{"type": "object"}},
				},
			}
		default:
			http.Error(w, "unknown method", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
}

func TestMCPProbeHTTP(t *testing.T) {
	srv := fakeProbeMCP(t)
	defer srv.Close()
	res := (&Host{}).testMCP(MCPServerInfo{Name: "probe", URL: srv.URL})
	if !res.OK || res.Tools != 2 || res.ServerName != "probe" || res.ServerVersion != "0.1.0" {
		t.Fatalf("probe 结果不符: %+v", res)
	}
	if res.ProtocolVersion != "2025-06-18" || res.Transport != "http" {
		t.Fatalf("probe 协议/传输不符: %+v", res)
	}
}

func TestMCPProbeHTTPFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer srv.Close()
	res := (&Host{}).testMCP(MCPServerInfo{Name: "bad", URL: srv.URL})
	if res.OK {
		t.Fatalf("HTTP 500 不应报告成功: %+v", res)
	}
	if !strings.Contains(res.Error, "500") {
		t.Fatalf("错误应带状态码: %q", res.Error)
	}
}

func TestNormalizeMCPPreservesEnabled(t *testing.T) {
	disabled := false
	got, err := normalizeMCPServer(MCPServerInfo{Name: "x", URL: "http://127.0.0.1/mcp", Enabled: &disabled})
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled == nil || *got.Enabled {
		t.Fatalf("enabled=false 应保留: %+v", got)
	}
	if got, err := normalizeMCPServer(MCPServerInfo{Name: "y", URL: "http://127.0.0.1/mcp"}); err != nil || got.Enabled != nil {
		t.Fatalf("缺省 enabled 不应被写成 true: %+v err=%v", got, err)
	}
}
