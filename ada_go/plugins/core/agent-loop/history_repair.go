package agentloop

import (
	"fmt"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// 历史配对修复:OpenAI 兼容端点要求 assistant 的每个 tool_call 后面
// 紧跟对应的 tool 结果消息,缺一条、错位一条就整请求 400
// (insufficient tool messages following tool_calls),整轮中断。
//
// 配对会在这些路径上坏掉,都不是模型的问题:
//   - session.inject(监听 correct/wake/用户补充)在工具执行期间把
//     user 消息 append 进会话事件,落在 assistant tool_calls 与
//     tool 结果之间;
//   - 中止/进程被杀时 assistant 已落盘、部分 tool 结果没落盘;
//   - 压缩边界切在 tool_calls 与结果之间,结果成孤儿或调用缺结果;
//   - 上游返回空/重复 tool_call_id(与 AdaPrune P28 同类)。
//
// render 组装历史时统一修复:结果挪回调用之后、缺失补占位、
// 孤儿结果降级为 user 文本、空/重复 id 合成改名、无名调用丢弃。
// 只改出站视图,不改会话事件本身(append-only 历史保持原样)。
const missingToolResultText = "工具结果缺失(执行被中断或未落盘),宿主已自动补齐占位;不要假设该工具已执行成功,需要时重新调用。"

func repairToolPairing(in []llm.Message) []llm.Message {
	out := make([]llm.Message, 0, len(in))
	seen := map[string]bool{}
	synth := 0
	newID := func() string {
		for {
			synth++
			id := fmt.Sprintf("call_repair_%d", synth)
			if !seen[id] {
				seen[id] = true
				return id
			}
		}
	}
	for i := 0; i < len(in); {
		m := in[i]
		if m.Role == llm.RoleTool {
			// 孤儿结果:没有对应的 assistant 调用(压缩切走或无名调用被丢)。
			out = append(out, degradeToolMessage(m))
			i++
			continue
		}
		if m.Role != llm.RoleAssistant || len(m.ToolCalls) == 0 {
			out = append(out, m)
			i++
			continue
		}
		// 归一调用:无名丢弃,空/重复 id 合成改名;origIDs 记原 id 供结果匹配。
		calls := make([]llm.ToolCall, 0, len(m.ToolCalls))
		origIDs := make([]string, 0, len(m.ToolCalls))
		for _, tc := range m.ToolCalls {
			if strings.TrimSpace(tc.Name) == "" {
				continue
			}
			orig := tc.ID
			if tc.ID == "" || seen[tc.ID] {
				tc.ID = newID()
			} else {
				seen[tc.ID] = true
			}
			calls = append(calls, tc)
			origIDs = append(origIDs, orig)
		}
		m.ToolCalls = calls
		out = append(out, m)
		i++
		if len(calls) == 0 {
			continue
		}
		// 向后收集属于这组调用的结果:注入的 user/system 先缓冲,
		// 等配对齐了再发;遇到下一条 assistant 就停(结果不会跨轮)。
		matched := make([]*llm.Message, len(calls))
		var deferred []llm.Message
		remaining := len(calls)
		for i < len(in) && remaining > 0 && in[i].Role != llm.RoleAssistant {
			if in[i].Role != llm.RoleTool {
				deferred = append(deferred, in[i])
				i++
				continue
			}
			idx := matchToolResult(in[i], origIDs, matched)
			if idx < 0 {
				// 多出来的结果(重复回放等)降级,不冒充配对。
				deferred = append(deferred, degradeToolMessage(in[i]))
				i++
				continue
			}
			msg := in[i]
			setToolCallID(&msg, calls[idx].ID)
			matched[idx] = &msg
			remaining--
			i++
		}
		for k := range calls {
			if matched[k] != nil {
				out = append(out, *matched[k])
			} else {
				out = append(out, llm.Message{
					Role: llm.RoleTool,
					Content: []llm.Block{{
						Kind: llm.BlockText, Text: missingToolResultText,
						Meta: map[string]string{"toolCallId": calls[k].ID, "toolName": calls[k].Name},
					}},
				})
			}
		}
		out = append(out, deferred...)
	}
	return out
}

// matchToolResult 给一条 tool 结果找它对应的调用下标:先按原 id 精确配,
// 配不上(空 id/上游改名)就按顺序补第一个未配的——结果本就按调用顺序落盘。
func matchToolResult(m llm.Message, origIDs []string, matched []*llm.Message) int {
	id := toolCallIDOf(m)
	if id != "" {
		for k := range origIDs {
			if matched[k] == nil && origIDs[k] == id {
				return k
			}
		}
	}
	for k := range origIDs {
		if matched[k] == nil {
			return k
		}
	}
	return -1
}

func toolCallIDOf(m llm.Message) string {
	for _, b := range m.Content {
		if b.Meta != nil && b.Meta["toolCallId"] != "" {
			return b.Meta["toolCallId"]
		}
	}
	return ""
}

func setToolCallID(m *llm.Message, id string) {
	if len(m.Content) == 0 {
		m.Content = []llm.Block{{Kind: llm.BlockText, Text: missingToolResultText}}
	}
	blocks := make([]llm.Block, len(m.Content))
	copy(blocks, m.Content)
	for k := range blocks {
		meta := map[string]string{}
		for key, v := range blocks[k].Meta {
			meta[key] = v
		}
		meta["toolCallId"] = id
		blocks[k].Meta = meta
	}
	m.Content = blocks
}

// degradeToolMessage 把孤儿 tool 结果降级为 user 文本:内容不丢,
// 但不再冒充 tool 消息去和不存在的调用配对。
func degradeToolMessage(m llm.Message) llm.Message {
	blocks := make([]llm.Block, 0, len(m.Content)+1)
	blocks = append(blocks, llm.Block{Kind: llm.BlockText, Text: "[工具结果,对应调用已不在历史中]"})
	for _, b := range m.Content {
		b.Meta = nil
		blocks = append(blocks, b)
	}
	return llm.Message{Role: llm.RoleUser, Content: blocks}
}
