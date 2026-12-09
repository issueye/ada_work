package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"
)

// TestStdioFraming 用 net.Pipe 代替子进程,守住「一行一个 JSON-RPC」的
// stdio 分帧与按 id 回传;真实进程启动在集成测试里由 HTTP 覆盖,避免测试
// 依赖本机安装的 MCP server。
func TestStdioFraming(t *testing.T) {
	client, server := net.Pipe()
	tr := &stdioTransport{
		name: "test", in: client, out: client,
		pending: newPendingTable(), closed: make(chan struct{}),
	}
	go tr.readLoop()
	go func() {
		sc := bufio.NewScanner(server)
		for sc.Scan() {
			var req rpcRequest
			if json.Unmarshal(sc.Bytes(), &req) != nil || req.ID == 0 {
				continue
			}
			res := map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"protocolVersion": "2025-06-18"},
			}
			raw, _ := json.Marshal(res)
			_, _ = server.Write(append(raw, '\n'))
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var out struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := tr.call(ctx, "initialize", map[string]any{}, &out); err != nil {
		t.Fatalf("stdio call 失败: %v", err)
	}
	if out.ProtocolVersion != "2025-06-18" {
		t.Fatalf("protocolVersion = %q", out.ProtocolVersion)
	}
	if err := tr.notify(ctx, "notifications/initialized", map[string]any{}); err != nil {
		t.Fatalf("stdio notify 失败: %v", err)
	}
	if err := tr.close(); err != nil {
		t.Fatalf("stdio close 失败: %v", err)
	}
	_ = server.Close()
}
