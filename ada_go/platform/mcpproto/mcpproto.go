// Package mcpproto 是 MCP 客户端握手的协议契约单一出处。
//
// 握手有两份实现、跨语言无法共享代码:TS 的 mcp-client 插件
// (plugins/tool/mcp-client/plugin.ts,agent 侧注册工具)与 Go 的桌面
// 诊断探针(ada_chat/internal/plugins/mcp_probe.go,只测连接)。
// 两边必须对协议版本、方法名、能力字段、分页上限达成一致,否则
// 「探针测通、agent 连不上」这类漂移无从发现。
//
// 回收方式:Go 侧直接引用本包常量(编译期锁定);TS 侧保留字面量,
// 由本包的一致性测试读取 plugin.ts 校验字面量与本包一致。改契约
// 时先改这里,测试会指出 TS 侧未同步的位置。
package mcpproto

// ProtocolVersion 是 initialize 时声明的 MCP 协议版本;server 回的
// protocolVersion 之后作为 HTTP 的 MCP-Protocol-Version 头继续用。
const ProtocolVersion = "2025-06-18"

// ClientVersion 是两边 clientInfo.version 的共同取值;
// clientInfo.name 按实现区分(mcp-client / ada-chat-mcp-probe),不共享。
const ClientVersion = "0.1.0"

// 握手与工具发现的方法名(JSON-RPC method)。
const (
	MethodInitialize  = "initialize"
	MethodInitialized = "notifications/initialized"
	MethodToolsList   = "tools/list"
	MethodToolsCall   = "tools/call"
)

// Streamable HTTP 的协议头名。
const (
	HeaderProtocolVersion = "MCP-Protocol-Version"
	HeaderSessionID       = "Mcp-Session-Id"
)

// MaxToolsListPages 是 tools/list 分页上限,两边一致:超过即报错,
// 防止 server 用无限 nextCursor 把装配/探针拖死。
const MaxToolsListPages = 50

// InitializeParams 构造 initialize 的 params。capabilities 恒为空对象:
// 两边都不声明 roots/sampling 等客户端能力,server 不应反向请求。
func InitializeParams(clientName string) map[string]any {
	return map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": clientName, "version": ClientVersion},
	}
}
