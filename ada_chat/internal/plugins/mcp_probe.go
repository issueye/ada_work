package plugins

// MCP 管理页的「测试连接」:host 侧临时连一次 server,完成 initialize 与
// tools/list 后立刻断开,不注册工具、不改配置文件。它只用于桌面诊断;
// agent 侧真正的工具注册仍由 provider/mcp-client 在进程启动时完成。
// 握手契约(协议版本/方法名/能力字段)与 TS 客户端共用单一出处
// ada_go/platform/mcpproto,不要在这里硬编码字面量。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/mcpproto"
)

const mcpProbeTimeout = 10 * time.Second

// MCPProbeResult 是一次连接测试的结果;连接失败也返回结构,由页面展示。
type MCPProbeResult struct {
	OK              bool   `json:"ok"`
	Transport       string `json:"transport,omitempty"`
	ServerName      string `json:"serverName,omitempty"`
	ServerVersion   string `json:"serverVersion,omitempty"`
	ProtocolVersion string `json:"protocolVersion,omitempty"`
	Tools           int    `json:"tools"`
	Milliseconds    int64  `json:"milliseconds"`
	Error           string `json:"error,omitempty"`
}

func (h *Host) testMCP(s MCPServerInfo) MCPProbeResult {
	start := time.Now()
	res := MCPProbeResult{}
	if strings.TrimSpace(s.URL) != "" {
		res.Transport = "http"
	} else {
		res.Transport = "stdio"
	}
	ctx, cancel := context.WithTimeout(context.Background(), mcpProbeTimeout)
	defer cancel()
	out, err := probeMCP(ctx, s)
	out.Transport = res.Transport
	out.Milliseconds = max(time.Since(start).Milliseconds(), 0)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.OK = true
	return out
}

type probeTransport interface {
	call(ctx context.Context, method string, params any, out any) error
	notify(ctx context.Context, method string, params any) error
	setProtocol(string)
	close()
}

func probeMCP(ctx context.Context, s MCPServerInfo) (MCPProbeResult, error) {
	var (
		tr  probeTransport
		err error
	)
	if strings.TrimSpace(s.URL) != "" {
		tr = newProbeHTTP(expandProbe(s.URL), s.Headers)
	} else {
		tr, err = newProbeStdio(ctx, s)
		if err != nil {
			return MCPProbeResult{}, err
		}
	}
	if tr == nil {
		return MCPProbeResult{}, fmt.Errorf("需要 command 或 url")
	}
	defer tr.close()

	var initRes struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := tr.call(ctx, mcpproto.MethodInitialize, mcpproto.InitializeParams("ada-chat-mcp-probe"), &initRes); err != nil {
		return MCPProbeResult{}, err
	}
	if initRes.ProtocolVersion == "" {
		return MCPProbeResult{}, fmt.Errorf("initialize 没有返回 protocolVersion")
	}
	tr.setProtocol(initRes.ProtocolVersion)
	if err := tr.notify(ctx, mcpproto.MethodInitialized, map[string]any{}); err != nil {
		return MCPProbeResult{}, err
	}

	tools := 0
	cursor := ""
	for page := 0; page < mcpproto.MaxToolsListPages; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var listRes struct {
			Tools      []json.RawMessage `json:"tools"`
			NextCursor string            `json:"nextCursor"`
		}
		if err := tr.call(ctx, mcpproto.MethodToolsList, params, &listRes); err != nil {
			return MCPProbeResult{}, err
		}
		tools += len(listRes.Tools)
		if listRes.NextCursor == "" {
			break
		}
		cursor = listRes.NextCursor
	}
	return MCPProbeResult{
		ServerName: initRes.ServerInfo.Name, ServerVersion: initRes.ServerInfo.Version,
		ProtocolVersion: initRes.ProtocolVersion, Tools: tools,
	}, nil
}

// —— Streamable HTTP ——

type probeHTTP struct {
	url     string
	headers map[string]string
	client  *http.Client
	proto   string
	session string
	nextID  int64
}

func newProbeHTTP(url string, headers map[string]string) *probeHTTP {
	h := map[string]string{}
	for k, v := range headers {
		h[k] = expandProbe(v)
	}
	return &probeHTTP{
		url: url, headers: h, proto: mcpproto.ProtocolVersion,
		client: &http.Client{Timeout: mcpProbeTimeout},
	}
}

func (p *probeHTTP) call(ctx context.Context, method string, params any, out any) error {
	p.nextID++
	id := p.nextID
	raw, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	})
	if err != nil {
		return err
	}
	resp, err := p.post(ctx, raw)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get(mcpproto.HeaderSessionID); sid != "" {
		p.session = sid
	}
	if resp.StatusCode == http.StatusAccepted {
		return nil
	}
	ctype := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ctype, "text/event-stream") {
		return readProbeSSE(resp.Body, id, out)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, probeBody(resp.Body))
	}
	var rpc struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
		return fmt.Errorf("响应不是合法 JSON-RPC: %w", err)
	}
	if rpc.Error != nil {
		return fmt.Errorf("MCP %d: %s", rpc.Error.Code, rpc.Error.Message)
	}
	if len(rpc.Result) > 0 && out != nil {
		if err := json.Unmarshal(rpc.Result, out); err != nil {
			return fmt.Errorf("结果解码失败: %w", err)
		}
	}
	return nil
}

func (p *probeHTTP) notify(ctx context.Context, method string, params any) error {
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	if err != nil {
		return err
	}
	resp, err := p.post(ctx, raw)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP 通知返回 %d", resp.StatusCode)
	}
	return nil
}

func (p *probeHTTP) post(ctx context.Context, raw []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set(mcpproto.HeaderProtocolVersion, p.proto)
	for k, v := range p.headers {
		req.Header.Set(k, v)
	}
	if p.session != "" {
		req.Header.Set(mcpproto.HeaderSessionID, p.session)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 MCP HTTP: %w", err)
	}
	return resp, nil
}

func (p *probeHTTP) close() {}

func (p *probeHTTP) setProtocol(v string) {
	if strings.TrimSpace(v) != "" {
		p.proto = v
	}
}

func readProbeSSE(r io.Reader, wantID int64, out any) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	var data []string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			if len(data) == 0 {
				continue
			}
			raw := strings.Join(data, "\n")
			data = data[:0]
			var rpc struct {
				ID     int64           `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(raw), &rpc) != nil {
				continue
			}
			if rpc.ID != wantID {
				continue
			}
			if rpc.Error != nil {
				return fmt.Errorf("MCP: %s", rpc.Error.Message)
			}
			if out != nil && len(rpc.Result) > 0 {
				if err := json.Unmarshal(rpc.Result, out); err != nil {
					return err
				}
			}
			return nil
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return fmt.Errorf("SSE 中没有等到响应 id=%d", wantID)
}

func probeBody(r io.Reader) string {
	raw, _ := io.ReadAll(io.LimitReader(r, 512))
	return strings.TrimSpace(string(raw))
}

// —— stdio ——

type probeStdio struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	sc     *bufio.Scanner
	nextID int64
}

func newProbeStdio(ctx context.Context, s MCPServerInfo) (*probeStdio, error) {
	command := strings.TrimSpace(s.Command)
	if command == "" {
		return nil, fmt.Errorf("缺少 command")
	}
	args := make([]string, len(s.Args))
	for i, a := range s.Args {
		args[i] = expandProbe(a)
	}
	command, args = probeWindowsBatch(command, args)
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = probeEnv(s.Env)
	cmd.Stderr = io.Discard
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("启动 MCP server: %w", err)
	}
	return &probeStdio{cmd: cmd, in: in, sc: bufio.NewScanner(stdout)}, nil
}

func (p *probeStdio) call(_ context.Context, method string, params any, out any) error {
	p.nextID++
	id := p.nextID
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	if err := p.write(raw); err != nil {
		return err
	}
	for p.sc.Scan() {
		line := bytes.TrimSpace(p.sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var rpc struct {
			ID     json.RawMessage `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &rpc) != nil || len(rpc.ID) == 0 {
			continue
		}
		var got int64
		if json.Unmarshal(rpc.ID, &got) != nil || got != id {
			continue
		}
		if rpc.Error != nil {
			return fmt.Errorf("MCP: %s", rpc.Error.Message)
		}
		if out != nil && len(rpc.Result) > 0 {
			if err := json.Unmarshal(rpc.Result, out); err != nil {
				return err
			}
		}
		return nil
	}
	if err := p.sc.Err(); err != nil {
		return err
	}
	return fmt.Errorf("MCP server 已退出")
}

func (p *probeStdio) notify(_ context.Context, method string, params any) error {
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	if err != nil {
		return err
	}
	return p.write(raw)
}

func (p *probeStdio) write(raw []byte) error {
	if _, err := p.in.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("写入 MCP server: %w", err)
	}
	return nil
}

func (p *probeStdio) close() {
	_ = p.in.Close()
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_, _ = p.cmd.Process.Wait()
	}
}

func (p *probeStdio) setProtocol(string) {}

func probeEnv(overrides map[string]string) []string {
	keep := []string{"PATH", "HOME", "USERPROFILE", "USERNAME", "APPDATA", "LOCALAPPDATA",
		"SYSTEMROOT", "SystemRoot", "SystemDrive", "WINDIR", "COMSPEC", "ComSpec", "PATHEXT", "TEMP", "TMP"}
	vars := map[string]string{}
	for _, k := range keep {
		if v, ok := os.LookupEnv(k); ok {
			vars[k] = v
		}
	}
	for k, v := range overrides {
		vars[k] = expandProbe(v)
	}
	env := make([]string, 0, len(vars))
	for k, v := range vars {
		env = append(env, k+"="+v)
	}
	return env
}

func probeWindowsBatch(command string, args []string) (string, []string) {
	if runtime.GOOS != "windows" {
		return command, args
	}
	path, err := exec.LookPath(command)
	if err != nil {
		return command, args
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cmd", ".bat":
		comspec := os.Getenv("ComSpec")
		if comspec == "" {
			comspec = "cmd.exe"
		}
		return comspec, append([]string{"/c", path}, args...)
	}
	return command, args
}

func expandProbe(s string) string { return os.ExpandEnv(s) }
