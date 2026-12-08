package controlrpc

// 线格式与连接在 wire 子包里,与桌面宿主(ada_chat)共用同一份编解码。
//
// 为什么拆子包:两个消费者在不同的 Go module(ada_go 的 agent 端、ada_chat 的
// 宿主端)。放子包可以让桌面**只 import 编解码**,不把 agent 侧的 endpoint/
// approval 依赖带进来;这里保留旧名字的别名,agent 侧代码与测试不用改限定符。

import (
	wire "github.com/issueye/ada_go_v2/plugins/provider/control-rpc/wire"
)

const (
	// Version 是线格式版本(hello 也报这个值)。
	Version = wire.Version
	// MaxLine 是单行上限(含 JSON,不含换行)。
	MaxLine = wire.MaxLine
	// EventUpdate 是控制层更新的线事件名。
	EventUpdate = wire.EventUpdate
)

// 帧、连接与处理函数的别名:wire 是唯一实现,这里不复制定义。
type (
	Message        = wire.Message
	Error          = wire.Error
	Conn           = wire.Conn
	RequestHandler = wire.RequestHandler
	EventHandler   = wire.EventHandler
)

// 构造/编解码函数转发。
var (
	// NewConn 在 r/w 上建立连接。
	NewConn = wire.NewConn
	// Request 构造请求帧(不含换行)。
	Request = wire.Request
	// Response 构造成功响应帧。
	Response = wire.Response
	// Failure 构造错误响应帧。
	Failure = wire.Failure
	// Event 构造事件帧。
	Event = wire.Event
	// Encode 校验并编码一帧。
	Encode = wire.Encode
	// Decode 解析并校验一帧。
	Decode = wire.Decode
)
