package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// httpTransport 是 MCP Streamable HTTP 传输:POST 一条 JSON-RPC,
// 响应可能是 application/json,也可能是 text/event-stream(SSE)。
// 旧版 HTTP+SSE 的 GET 事件流不在支持范围,避免把两套状态机混在一起。
type httpTransport struct {
	url     string
	headers map[string]string
	client  *http.Client
	proto   string
	next    atomic.Int64

	mu      sync.Mutex
	session string
}

func newHTTPTransport(url string, headers map[string]string, timeout time.Duration) *httpTransport {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &httpTransport{
		url: url, headers: headers,
		client: &http.Client{Timeout: timeout},
		proto:  protocolVersion,
	}
}

func (t *httpTransport) call(ctx context.Context, method string, params any, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := t.next.Add(1)
	raw, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("MCP 请求编码失败: %w", err)
	}
	resp, err := t.do(ctx, raw)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		t.mu.Lock()
		t.session = sid
		t.mu.Unlock()
	}
	if resp.StatusCode == http.StatusAccepted {
		return nil
	}
	ctype := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ctype, "text/event-stream") {
		return readSSEResponse(resp.Body, id, out)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("MCP HTTP %s 返回 %d: %s", method, resp.StatusCode, readBody(resp.Body))
	}
	var rpc rpcResponse
	if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
		return fmt.Errorf("MCP HTTP 响应解码失败(%s): %w", method, err)
	}
	if rpc.Error != nil {
		return rpc.Error
	}
	if got, ok := decodeID(rpc.ID); ok && got != id {
		return fmt.Errorf("MCP HTTP 响应 id 不匹配(期望 %d,得到 %d)", id, got)
	}
	if out != nil && len(rpc.Result) > 0 {
		if err := json.Unmarshal(rpc.Result, out); err != nil {
			return fmt.Errorf("MCP 结果解码失败(%s): %w", method, err)
		}
	}
	return nil
}

func (t *httpTransport) notify(ctx context.Context, method string, params any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := json.Marshal(rpcRequest{JSONRPC: "2.0", Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("MCP 通知编码失败: %w", err)
	}
	resp, err := t.do(ctx, raw)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("MCP HTTP 通知 %s 返回 %d: %s", method, resp.StatusCode, readBody(resp.Body))
	}
	return nil
}

func (t *httpTransport) do(ctx context.Context, raw []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("构造 MCP HTTP 请求: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", t.proto)
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	t.mu.Lock()
	// 打开 SSE 的并发请求应各自带 session;stdout 不需要。
	if t.session != "" {
		req.Header.Set("Mcp-Session-Id", t.session)
	}
	t.mu.Unlock()
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("MCP HTTP 请求失败(%s): %w", t.url, err)
	}
	return resp, nil
}

func (t *httpTransport) close() error { return nil }

func (t *httpTransport) setProtocol(v string) {
	if strings.TrimSpace(v) != "" {
		t.proto = v
	}
}

// readSSEResponse 从 SSE 里等第一条 id 匹配的 JSON-RPC 响应。
// server 的日志/通知可能夹在同一个流里,只能跳过,不能当成响应。
func readSSEResponse(r io.Reader, wantID int64, out any) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	var data []string
	flush := func() (bool, error) {
		if len(data) == 0 {
			return false, nil
		}
		found, err := dispatchSSE(data, wantID, out)
		data = data[:0]
		return found, err
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			found, err := flush()
			if err != nil {
				return err
			}
			if found {
				return nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("读取 MCP SSE: %w", err)
	}
	if found, err := flush(); err != nil {
		return err
	} else if found {
		return nil
	}
	return fmt.Errorf("MCP SSE 未返回 id=%d 的响应", wantID)
}

func dispatchSSE(data []string, wantID int64, out any) (bool, error) {
	if len(data) == 0 {
		return false, nil
	}
	raw := []byte(strings.Join(data, "\n"))
	if bytes.Equal(bytes.TrimSpace(raw), []byte("[DONE]")) {
		return false, nil
	}
	var rpc rpcResponse
	if err := json.Unmarshal(raw, &rpc); err != nil {
		return false, nil // 非 JSON 的 SSE 事件(日志)跳过
	}
	id, ok := decodeID(rpc.ID)
	if !ok || id != wantID {
		return false, nil // 通知/旧请求的响应
	}
	if rpc.Error != nil {
		return false, rpc.Error
	}
	if out != nil && len(rpc.Result) > 0 {
		if err := json.Unmarshal(rpc.Result, out); err != nil {
			return false, fmt.Errorf("MCP 结果解码失败: %w", err)
		}
	}
	return true, nil
}

func readBody(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, 512))
	return strings.TrimSpace(string(b))
}
