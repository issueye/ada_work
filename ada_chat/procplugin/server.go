// Package procplugin 是独立进程插件共用的 RPC 通讯层：它封装现有
// control-rpc/wire 的行式 JSON RPC，约定 hello 公布方法清单、方法名寻址、
// 原始 JSON 参数与事件广播。ada_kako 的 worker 与 terminalClient 都走这里。
package procplugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	wire "github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
)

// Protocol 是 hello.protocol 的现行版本。升版即不兼容：宿主按期望值精确
// 校验，旧 sidecar 在 hello 阶段就被拒绝并要求重新构建，不做双协议兜底。
// v2 相对 v1 的变化：wire 新增 cancel 帧，handler 的 ctx 可被对端取消。
const Protocol = 2

// MethodInfo 是 hello.methods 中的一项，相当于 MCP 的 tools/list 结果。
type MethodInfo struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	Input string `json:"input,omitempty"`
}

// ServerInfo 是进程 hello 自报的身份与能力。
type ServerInfo struct {
	Server     string   `json:"server"`
	Version    string   `json:"version,omitempty"`
	Protocol   int      `json:"protocol"`
	ProcessID  string   `json:"processId,omitempty"`
	Extensions []string `json:"extensions,omitempty"`
}

// HelloInfo 是 hello 应答的完整形状：身份、版本、协议、扩展与方法清单。
type HelloInfo struct {
	ServerInfo
	Methods []MethodInfo `json:"methods"`
}

// Handler 按方法名执行原始 JSON 参数并返回 JSON。业务实现留在各进程插件。
// ctx 是单请求上下文：宿主取消调用（cancel 帧）或连接关闭时取消，
// 长操作必须尊重它；不尊重的 handler 取消后仍会跑完，结果被宿主丢弃。
type Handler func(context.Context, json.RawMessage) (json.RawMessage, error)

// Server 负责 wire 生命周期、hello 应答与方法分发；不写死具体插件方法。
type Server struct {
	info     ServerInfo
	conn     *wire.Conn
	mu       sync.RWMutex
	methods  []MethodInfo
	handlers map[string]Handler
}

// NewServer 在给定的 stdin/stdout 上创建 RPC 服务端；调用 Serve 才进入读循环。
// 连接根 ctx 用 Background：进程生命周期由 stdin 关闭/宿主杀进程决定，
// 单请求取消走 wire cancel 帧派生的 ctx，不绑在根上。
func NewServer(info ServerInfo, in io.Reader, out io.Writer) *Server {
	return &Server{info: info, conn: wire.NewConn(context.Background(), in, out), handlers: map[string]Handler{}}
}

// Handle 登记一个可调用方法；同名覆盖并保留首次顺序。
func (s *Server) Handle(name string, info MethodInfo, h Handler) error {
	if name == "" || h == nil {
		return fmt.Errorf("procplugin: 方法名与处理函数不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.handlers[name]; !ok {
		info.Name = name
		s.methods = append(s.methods, info)
	}
	s.handlers[name] = h
	return nil
}

// HandleMethod 只登记方法名（hello.methods 会给出 Name）。
func (s *Server) HandleMethod(info MethodInfo, h Handler) error { return s.Handle(info.Name, info, h) }

// HandleHidden 登记仅供宿主内部调用、不在 hello.methods 公布的方法。
func (s *Server) HandleHidden(name string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[name] = h
}

// Emit 向宿主发一条事件帧。
func (s *Server) Emit(event string, payload any) error { return s.conn.Emit(event, payload) }

// Methods 返回已登记的方法清单（不发起 RPC）。
func (s *Server) Methods() []MethodInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]MethodInfo(nil), s.methods...)
}

// Serve 在当前 goroutine 读请求直到对端关闭；退出后返回读循环错误。
func (s *Server) Serve() error {
	s.conn.SetRequestHandler(s.dispatch)
	return s.conn.Serve()
}

// Close 关闭连接（并发安全）。
func (s *Server) Close() error { return s.conn.Close() }

func (s *Server) dispatch(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	if method == "hello" {
		return json.Marshal(HelloInfo{ServerInfo: s.info, Methods: s.Methods()})
	}
	s.mu.RLock()
	h := s.handlers[method]
	s.mu.RUnlock()
	if h == nil {
		return nil, fmt.Errorf("procplugin: 未知方法 %q", method)
	}
	return h(ctx, params)
}
