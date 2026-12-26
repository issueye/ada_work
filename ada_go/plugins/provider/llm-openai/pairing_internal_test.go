package openai

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// TestWirePairingRepair 出站最后一道防线:inject 插队/缺结果/孤儿/空重复 id
// 修复后 wire 满足端点配对规则,不再整请求 400。
func TestWirePairingRepair(t *testing.T) {
	meta := func(id string) map[string]string { return map[string]string{"toolCallId": id} }
	wire := toWireMessages([]llm.Message{
		{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "分析"}}},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
			{ID: "", Name: "search_files"}, {ID: "dup", Name: "read_file"}, {ID: "dup", Name: "run_shell"},
		}},
		{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "【监听·correct】强纠正"}}},
		{Role: llm.RoleTool, Content: []llm.Block{{Kind: llm.BlockText, Text: "r1", Meta: meta("")}}},
		{Role: llm.RoleTool, Content: []llm.Block{{Kind: llm.BlockText, Text: "r2", Meta: meta("dup")}}},
		// 第三个调用结果缺失(中止未落盘)。
	})
	// user, assistant, tool×3(第三条占位), 注入 user。
	if len(wire) != 6 {
		t.Fatalf("条数不对:%+v", wire)
	}
	seen := map[string]bool{}
	for k, tc := range wire[1].ToolCalls {
		if tc.ID == "" || seen[tc.ID] {
			t.Fatalf("wire tool_call id 空或重复:%q", tc.ID)
		}
		seen[tc.ID] = true
		if wire[2+k].Role != "tool" || wire[2+k].ToolCallID != tc.ID {
			t.Fatalf("调用 %s 后未紧跟对应结果:%+v", tc.ID, wire)
		}
	}
	if c, _ := wire[4].Content.(string); !strings.Contains(c, "不要假设") {
		t.Fatalf("缺失结果应补占位:%+v", wire[4])
	}
	if wire[5].Role != "user" {
		t.Fatalf("注入消息应在配对组之后:%+v", wire[5])
	}

	// 孤儿 tool 结果降级为 user,不冒充配对。
	wire = toWireMessages([]llm.Message{
		{Role: llm.RoleTool, Content: []llm.Block{{Kind: llm.BlockText, Text: "孤儿", Meta: meta("x")}}},
	})
	if len(wire) != 1 || wire[0].Role != "user" {
		t.Fatalf("孤儿结果应降级:%+v", wire)
	}
}

// TestFromWireCallsNormalizeIDs 上游空/重复 id 合成、无名丢弃、index 跳号不丢调用。
func TestFromWireCallsNormalizeIDs(t *testing.T) {
	calls := map[int]*wireToolCall{
		0: {ID: "", Function: wireFunction{Name: "read_file", Arguments: "{}"}},
		2: {ID: "dup", Function: wireFunction{Name: "search_files", Arguments: "{}"}},
		5: {ID: "dup", Function: wireFunction{Name: "run_shell", Arguments: "{}"}},
		7: {ID: "noname", Function: wireFunction{Name: "", Arguments: "{}"}},
	}
	out := fromWireCalls(calls, llm.FinishToolCalls)
	if len(out) != 3 {
		t.Fatalf("跳号调用不应丢、无名应丢:%+v", out)
	}
	seen := map[string]bool{}
	for _, tc := range out {
		if tc.ID == "" || seen[tc.ID] {
			t.Fatalf("归一后 id 空或重复:%+v", out)
		}
		seen[tc.ID] = true
	}
}

// TestStatusErrorPairingHumanized 配对 400 文案人话化并给下一步。
func TestStatusErrorPairingHumanized(t *testing.T) {
	err := statusError(400, `{"error":{"message":"An assistant message with 'tool_calls' must be followed by tool messages responding to each 'tool_call_id'. (insufficient tool messages following tool_calls message)","type":"invalid_request_error"}}`)
	if err == nil || !strings.Contains(err.Error(), "配对不一致") || !strings.Contains(err.Error(), "新开会话") {
		t.Fatalf("配对 400 应人话化:%v", err)
	}
}
