// Package mcpclient 是 MCP(Model Context Protocol)客户端插件:按 preset 连接
// stdio 或 Streamable HTTP 的 MCP server,把 tools/list 的工具注册进 tools seam,
// 调用时转发 tools/call。
//
// 它不做策略:工具调用仍走同一个 tools.Registry 的 guard/approval/超时链;
// server 进程与 URL 是 preset 的显式配置,不是模型能改的运行期状态。
package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
)

// PluginName 是插件 id、工具 Source 与 clientInfo.name。
const PluginName = "mcp-client"

// protocolVersion 是客户端声明支持的 MCP 版本;server 可在 initialize 响应里
// 协商成更旧的版本,客户端按 server 返回的版本继续。
const protocolVersion = "2025-06-18"

// transport 是一次 MCP 连接的 JSON-RPC 传输。
type transport interface {
	// call 发送请求并等待同 id 的响应;out 可为 nil。
	call(ctx context.Context, method string, params any, out any) error
	// notify 发送通知;失败不影响后续请求。
	notify(ctx context.Context, method string, params any) error
	// close 释放连接与子进程。
	close() error
}

// rpcError 是 MCP server 返回的 JSON-RPC 错误。
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("MCP 错误 %d: %s", e.Code, e.Message)
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// pendingTable 让 stdio 传输把响应按 id 交给等待的调用方。
type pendingTable struct {
	mu   sync.Mutex
	next atomic.Int64
	m    map[int64]chan rpcResponse
}

func newPendingTable() *pendingTable {
	return &pendingTable{m: map[int64]chan rpcResponse{}}
}

func (p *pendingTable) newID() int64 { return p.next.Add(1) }

func (p *pendingTable) add(id int64) chan rpcResponse {
	ch := make(chan rpcResponse, 1)
	p.mu.Lock()
	p.m[id] = ch
	p.mu.Unlock()
	return ch
}

func (p *pendingTable) deliver(resp rpcResponse) bool {
	id, ok := decodeID(resp.ID)
	if !ok {
		return false
	}
	p.mu.Lock()
	ch, found := p.m[id]
	if found {
		delete(p.m, id)
	}
	p.mu.Unlock()
	if !found {
		return false
	}
	ch <- resp
	return true
}

func (p *pendingTable) drop(id int64) {
	p.mu.Lock()
	delete(p.m, id)
	p.mu.Unlock()
}

func (p *pendingTable) failAll(err error) {
	p.mu.Lock()
	m := p.m
	p.m = map[int64]chan rpcResponse{}
	p.mu.Unlock()
	for _, ch := range m {
		select {
		case ch <- rpcResponse{Error: &rpcError{Code: -32000, Message: err.Error()}}:
		default:
		}
	}
}

// decodeID 兼容字符串/数字 id;MCP 服务端通常回显客户端 id。
func decodeID(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n, true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		var got int64
		if _, err := fmt.Sscan(s, &got); err == nil {
			return got, true
		}
	}
	return 0, false
}
