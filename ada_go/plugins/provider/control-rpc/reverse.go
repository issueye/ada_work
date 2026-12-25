package controlrpc

// 反向能力(agent → 宿主):文件读写、扩展方法调用、提问/通知。
//
// 一端是 seam/host 的 Client/HostInvoker 与 seam/ask 的 Asker,另一端是普通
// RPC 请求(`fs.read`/`fs.write`/`ask.request`/`notify` 或扩展命名空间方法)。
// 不再有 RPC 的 `fs/*_text_file` 专名与 terminal/*(terminal 已按 ADR 0026 删除)。

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"sync"

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
	"github.com/issueye/ada_go_v2/plugins/seam/ask"
	seamhost "github.com/issueye/ada_go_v2/plugins/seam/host"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// 反向方法名。它们是普通 RPC 方法,不是 RPC 扩展命名空间。
const (
	// MethodFSRead 读宿主文件;params {sessionId, path, line, limit},结果 {text}。
	MethodFSRead = "fs.read"
	// MethodFSWrite 写宿主文件;params {sessionId, path, content}。
	MethodFSWrite = "fs.write"
	// MethodAsk 向用户提问;params 是 ask.Request,结果是 ask.Answer。
	MethodAsk = client.MethodAsk
	// MethodNotify 单向通知;params 是 ask.Notification。
	MethodNotify = "notify"
)

// HostOptions 是宿主在 hello 里声明的反向能力;与 hello 的 features 对齐。
// 默认 false:没有声明的能力一律 EUNIMPLEMENTED,不静默放行。
type HostOptions struct {
	ReadTextFile  bool
	WriteTextFile bool
	// Extensions 是宿主声明的扩展命名空间(如 bot/bot.task),只作为能力声明。
	Extensions []string
}

// HostAdapter 把 seam/host 的 Client 与 HostInvoker 接到一条 RPC 连接上。
type HostAdapter struct {
	conn *Conn
	opts HostOptions

	mu         sync.Mutex
	extensions []string
}

// NewHostAdapter 构造反向能力适配器。
func NewHostAdapter(conn *Conn, opts HostOptions) *HostAdapter {
	return &HostAdapter{conn: conn, opts: opts, extensions: append([]string(nil), opts.Extensions...)}
}

// SetExtensions 由 hello 更新宿主声明的扩展命名空间(桌面在 hello 里声明 bot/bot.task)。
func (h *HostAdapter) SetExtensions(exts []string) {
	h.mu.Lock()
	h.extensions = append([]string(nil), exts...)
	h.mu.Unlock()
}

// Capabilities 返回宿主声明的能力。
func (h *HostAdapter) Capabilities() seamhost.Capabilities {
	h.mu.Lock()
	exts := append([]string(nil), h.extensions...)
	h.mu.Unlock()
	return seamhost.Capabilities{
		ReadTextFile: h.opts.ReadTextFile, WriteTextFile: h.opts.WriteTextFile, Extensions: exts,
	}
}

// ReadTextFile 走 `fs.read` 请求。
func (h *HostAdapter) ReadTextFile(ctx context.Context, sessionID, path string, line, limit int) (string, error) {
	if !h.opts.ReadTextFile {
		return "", seamhost.Unimplemented("宿主未声明 fs.read")
	}
	params := map[string]any{"sessionId": sessionID, "path": path, "line": line, "limit": limit}
	raw, err := h.conn.Request(ctx, MethodFSRead, params)
	if err != nil {
		return "", err
	}
	var res struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", seamerr.New(seamerr.ErrInvalid, "host", "fs.read 结果非法", false)
	}
	return res.Text, nil
}

// WriteTextFile 走 `fs.write` 请求。
func (h *HostAdapter) WriteTextFile(ctx context.Context, sessionID, path, content string) error {
	if !h.opts.WriteTextFile {
		return seamhost.Unimplemented("宿主未声明 fs.write")
	}
	_, err := h.conn.Request(ctx, MethodFSWrite, map[string]any{
		"sessionId": sessionID, "path": path, "content": content,
	})
	return err
}

// Invoke 调用宿主扩展方法;sessionId 由适配器填入,调用方不能伪造归属。
func (h *HostAdapter) Invoke(ctx context.Context, sessionID, method string, params map[string]any, out any) error {
	if method == "" {
		return seamhost.Invalid("扩展方法名不能为空")
	}
	if params == nil {
		params = map[string]any{}
	}
	params["sessionId"] = sessionID
	raw, err := h.conn.Request(ctx, method, params)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return seamerr.New(seamerr.ErrInvalid, "host", fmt.Sprintf("%s 结果非法: %v", method, err), false)
	}
	return nil
}

// Asker 把 seam/ask 的通道接到 RPC 连接上。
type Asker struct {
	conn *Conn
	name string
}

// AskerName 是控制端点在 ask 注册表里的名字。
const AskerName = "control-rpc"

// NewAsker 构造提问通道。
func NewAsker(conn *Conn) *Asker { return &Asker{conn: conn, name: AskerName} }

// Name 是通道名字;apps 用 control.PermissionRequest.Backend 那样定向时可用。
func (a *Asker) Name() string { return a.name }

// Ask 发 `ask.request` 并等宿主的回答。
func (a *Asker) Ask(ctx context.Context, req ask.Request) (ask.Answer, error) {
	raw, err := a.conn.Request(ctx, MethodAsk, req)
	if err != nil {
		return ask.Answer{}, err
	}
	var out ask.Answer
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Answers) == 0 {
		return ask.Answer{}, seamerr.New(seamerr.ErrInvalid, "ask", "提问响应非法", false)
	}
	return out, nil
}

// Notify 发 `notify`;单向,不等回答。
func (a *Asker) Notify(ctx context.Context, n ask.Notification) error {
	_, err := a.conn.Request(ctx, MethodNotify, n)
	return err
}

// BindAsk 把控制端点注册成 ask 通道;没有 ask 服务时返回错误。
func (s *Server) BindAsk(root contract.Context) (contract.Dispose, error) {
	reg, err := contract.Service[*ask.Registry](root, ask.ServiceName)
	if err != nil {
		return nil, fmt.Errorf("control-rpc: 没有 ask 服务: %w", err)
	}
	return reg.Register(NewAsker(s.conn))
}
