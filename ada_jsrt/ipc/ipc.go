// Package ipc 实现最小的双向 JSON-RPC 2.0 连接:一行一条消息(NDJSON),任意字节流即可承载。
//
// 它只负责消息、id、错误与行上限,不认识业务方法名;方法名的语义属于调用方
// (mmnode 的父子通道、将来的其它宿主)。为什么是 JSON-RPC 2.0 而不是自定义帧:
// 帧要可读、可调试,且跨边界只传 JSON(AGENTS §5.6 的大对象禁令)。
//
// 这一份是仓库里唯一的 JSON-RPC 2.0 编解码:原 ada_go 的 provider/jsonrpc2 已随
// ADR 0025/0026 删除,ada_go 不再引用本包(它只服务 mmnode 的父子通道)。
package ipc

import (
	"context"
	"encoding/json"
)

// Version 是协议版本。收到别的版本按 CodeVersionMismatch 处理。
const Version = "2.0"

// 标准错误码(JSON-RPC 2.0 §5.1)。
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// 私有错误码:JSON-RPC 保留 -32000..-32099 给实现方(mmnode 设计 §4.11)。
const (
	// CodeUnauthorized 是「方法不在握手下发的白名单里」。
	CodeUnauthorized = -32001
	// CodeTimeout 是请求方预算耗尽。
	CodeTimeout = -32002
	// CodeCanceled 是对端发来取消,在途请求被放弃。
	CodeCanceled = -32003
	// CodeVersionMismatch 是握手协议版本不匹配。
	CodeVersionMismatch = -32004
	// CodeCPUBudget 是子侧 CPU 忙碌预算超限:worker 已作废,父侧应重启。
	// 与 CodeTimeout(墙钟请求预算)区分:等待不计入 CPU 预算。
	CodeCPUBudget = -32005
	// CodeFrameLimit 是单帧超限或并发溢出。超限的帧被丢弃,连接继续可用。
	CodeFrameLimit = -32006
)

// DefaultMaxLine 是单行消息的默认上限(8 MiB,与 MOEJS/stdio 管道的实际承载一致)。
//
// 它是**安全边界**而不是性能参数:没有上限时一个畸形对端可以用一行把内存吃光。
const DefaultMaxLine = 8 << 20

// Error 是 JSON-RPC 错误对象。Data 是可选的结构化细节(调用方自己约定形状)。
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Error 实现 error;文案带包名,宿主日志里能直接分辨来源。
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return "ipc: " + itoa(e.Code) + " " + e.Message
}

// itoa 避免为一条错误文案引入 fmt(本包在热路径上被调用,错误是少数路径)。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var digits [12]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		digits[i] = '-'
	}
	return string(digits[i:])
}

// NewError 构造一个 *Error;它实现 error,可以直接从 Handler 返回。
func NewError(code int, message string) *Error {
	return &Error{Code: code, Message: message}
}

// Message 是请求、响应与通知的统一表示。
//
// id 用 json.RawMessage 而不是 string:JSON-RPC 允许数字或字符串 id,
// 原样回传才不会把 "1"(字符串)和 1(数字)混为一谈。
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
	// Stream 是流式扩展的 opt-in 字段(见 stream.go):只有 CallStream
	// 的请求带它。旧对端忽略未知字段、只回最终结果,不受影响。
	Stream *StreamRequest `json:"stream,omitempty"`
}

// IsRequest 表示带 id 的方法调用,调用方要等响应。
func (m Message) IsRequest() bool {
	return m.Method != "" && len(m.ID) > 0 && string(m.ID) != "null"
}

// IsNotification 表示没有 id 的方法调用,不等响应。
func (m Message) IsNotification() bool {
	return m.Method != "" && (len(m.ID) == 0 || string(m.ID) == "null")
}

// IsResponse 表示结果或错误响应。
func (m Message) IsResponse() bool {
	return m.Method == "" && (m.Result != nil || m.Error != nil)
}

// Marshal 把任意值编码成 RawMessage;nil 返回 nil(表示「没有这个字段」)。
//
// 导出给调用方拼 params/result 用,免得每个宿主各写一遍 json.Marshal + 错误包装。
func Marshal(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}

// Request 是一次入站调用:handler 拿到 id 才能与对端的取消/超时对上号。
//
// 为什么不只给 params:id 是调用方的坐标,取消帧(mmnode/cancel{id})与在途表
// 都依赖它;把它藏起来会逼调用方再建一张 `params → id` 的旁表。
type Request struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
}

// Handler 处理一个入站请求或通知;返回值会被序列化进 result。
//
// 返回 *Error 时错误码原样透传;其它 error 按 CodeInternalError 处理,
// 且只在 Message 里带通用文案 —— 内部错误文本不该越过进程边界。
type Handler func(ctx context.Context, req Request) (any, error)

// 编译期确认两处:Error 能当 error 用,Handler 的参数类型不被隐式改变。
var _ error = (*Error)(nil)
