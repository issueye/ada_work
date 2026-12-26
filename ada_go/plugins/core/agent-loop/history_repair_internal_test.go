package agentloop

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

func textMsg(role llm.Role, text string) llm.Message {
	return llm.Message{Role: role, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}
}

func toolMsg(id, text string) llm.Message {
	return llm.Message{Role: llm.RoleTool, Content: []llm.Block{{
		Kind: llm.BlockText, Text: text, Meta: map[string]string{"toolCallId": id},
	}}}
}

// assertPairing 校验修复后历史满足端点配对规则:每个 assistant tool_call
// 后紧跟同 id 的 tool 消息,无孤儿 tool,无空/重复 id。
func assertPairing(t *testing.T, msgs []llm.Message) {
	t.Helper()
	seen := map[string]bool{}
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		if m.Role == llm.RoleTool {
			t.Fatalf("第 %d 条是未配对的 tool 消息:%+v", i, msgs)
		}
		if m.Role != llm.RoleAssistant || len(m.ToolCalls) == 0 {
			continue
		}
		for k, tc := range m.ToolCalls {
			if tc.ID == "" || seen[tc.ID] {
				t.Fatalf("tool_call id 空或重复:%q", tc.ID)
			}
			seen[tc.ID] = true
			if i+1+k >= len(msgs) || msgs[i+1+k].Role != llm.RoleTool ||
				toolCallIDOf(msgs[i+1+k]) != tc.ID {
				t.Fatalf("调用 %s 后未紧跟对应 tool 结果:%+v", tc.ID, msgs)
			}
		}
		i += len(m.ToolCalls)
	}
}

// TestRepairInjectBetweenCallsAndResults 复现截图根因:监听 correct 经
// session.inject 在工具执行期间落盘 user 消息,插在 tool_calls 与结果之间。
func TestRepairInjectBetweenCallsAndResults(t *testing.T) {
	in := []llm.Message{
		textMsg(llm.RoleUser, "分析 ada_kaki"),
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "search_files"}, {ID: "c2", Name: "read_file"}}},
		textMsg(llm.RoleUser, "【监听·correct】强纠正:停止探索"),
		toolMsg("c1", "结果1"),
		toolMsg("c2", "结果2"),
	}
	out := repairToolPairing(in)
	assertPairing(t, out)
	// 注入消息挪到配对组之后,不丢。
	if len(out) != 5 || !strings.Contains(out[4].Text(), "监听") {
		t.Fatalf("注入消息应保留在配对组之后:%+v", out)
	}
}

// TestRepairMissingAndOrphanResults 中止缺结果补占位,压缩孤儿降级。
func TestRepairMissingAndOrphanResults(t *testing.T) {
	in := []llm.Message{
		toolMsg("orphan", "压缩后剩下的孤儿结果"),
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "run_shell"}, {ID: "c2", Name: "subagent"}}},
		toolMsg("c1", "已完成"),
		textMsg(llm.RoleUser, "继续"),
	}
	out := repairToolPairing(in)
	assertPairing(t, out)
	if out[0].Role != llm.RoleUser || !strings.Contains(out[0].Text(), "孤儿结果") {
		t.Fatalf("孤儿结果应降级为 user 文本:%+v", out[0])
	}
	// c2 缺结果补占位且明示未执行成功。
	found := false
	for _, m := range out {
		if m.Role == llm.RoleTool && strings.Contains(m.Text(), "不要假设") {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺失结果应补占位:%+v", out)
	}
}

// TestRepairEmptyDuplicateAndNamelessCalls 空/重复 id 合成改名并按顺序配结果,无名丢弃。
func TestRepairEmptyDuplicateAndNamelessCalls(t *testing.T) {
	in := []llm.Message{
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
			{ID: "", Name: "read_file"},
			{ID: "dup", Name: "search_files"},
			{ID: "dup", Name: "run_shell"},
			{ID: "noname", Name: ""},
		}},
		toolMsg("", "r1"),
		toolMsg("dup", "r2"),
		toolMsg("dup", "r3"),
	}
	out := repairToolPairing(in)
	assertPairing(t, out)
	if len(out[0].ToolCalls) != 3 {
		t.Fatalf("无名调用应丢弃:%+v", out[0].ToolCalls)
	}
	if out[1].Text() != "r1" || out[2].Text() != "r2" || out[3].Text() != "r3" {
		t.Fatalf("结果应按顺序配对:%+v", out)
	}
}

// TestRepairNormalHistoryUnchanged 正常历史不被改动顺序。
func TestRepairNormalHistoryUnchanged(t *testing.T) {
	in := []llm.Message{
		textMsg(llm.RoleUser, "hi"),
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file"}}},
		toolMsg("c1", "ok"),
		textMsg(llm.RoleAssistant, "done"),
	}
	out := repairToolPairing(in)
	assertPairing(t, out)
	if len(out) != len(in) {
		t.Fatalf("正常历史条数不应变:%+v", out)
	}
	for i := range in {
		if out[i].Role != in[i].Role || out[i].Text() != in[i].Text() {
			t.Fatalf("第 %d 条被改动:%+v vs %+v", i, out[i], in[i])
		}
	}
}
