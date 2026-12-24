package mcpproto_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/mcpproto"
)

// TS 侧 mcp-client 与 Go 侧探针跨语言无法共享代码:本测试把 plugin.ts
// 的协议字面量锁在本包契约上,任一边改版本/方法名/能力字段而另一边
// 未同步,这里先红。
func TestTSClientMatchesContract(t *testing.T) {
	path := filepath.Join("..", "..", "plugins", "tool", "mcp-client", "plugin.ts")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 TS 客户端失败: %v", err)
	}
	src := string(raw)
	want := []string{
		`const PROTOCOL_VERSION = "` + mcpproto.ProtocolVersion + `"`,
		`"` + mcpproto.MethodInitialize + `"`,
		`"` + mcpproto.MethodInitialized + `"`,
		`"` + mcpproto.MethodToolsList + `"`,
		`"` + mcpproto.MethodToolsCall + `"`,
		`"` + mcpproto.HeaderProtocolVersion + `"`,
		`"` + mcpproto.HeaderSessionID + `"`,
		"protocolVersion: PROTOCOL_VERSION",
		"capabilities: {}",
		`clientInfo: { name: PLUGIN_NAME, version: "` + mcpproto.ClientVersion + `" }`,
		"page < " + strconv.Itoa(mcpproto.MaxToolsListPages),
	}
	for _, w := range want {
		if !strings.Contains(src, w) {
			t.Errorf("plugin.ts 缺少契约字面量 %q(改契约先改 mcpproto,再同步 TS)", w)
		}
	}
	// 协议版本只许出现在 PROTOCOL_VERSION 定义处,别处硬编码会绕过锁定。
	if n := strings.Count(src, mcpproto.ProtocolVersion); n != 1 {
		t.Errorf("plugin.ts 中协议版本字面量应只出现 1 次,实际 %d 次", n)
	}
}

func TestInitializeParams(t *testing.T) {
	p := mcpproto.InitializeParams("ada-chat-mcp-probe")
	if p["protocolVersion"] != mcpproto.ProtocolVersion {
		t.Fatalf("protocolVersion 不符: %v", p)
	}
	if caps, ok := p["capabilities"].(map[string]any); !ok || len(caps) != 0 {
		t.Fatalf("capabilities 应为空对象: %v", p["capabilities"])
	}
	info, ok := p["clientInfo"].(map[string]any)
	if !ok || info["name"] != "ada-chat-mcp-probe" || info["version"] != mcpproto.ClientVersion {
		t.Fatalf("clientInfo 不符: %v", p["clientInfo"])
	}
}
