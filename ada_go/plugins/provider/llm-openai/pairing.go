package openai

import (
	"fmt"
	"sort"
	"strings"
)

// 出站配对修复(最后一道防线):agent-loop render 已修过一遍历史,
// 但 llm/request waterfall 注入、直调 llm.complete 的调用方、旧会话
// 历史仍可能把坏配对送到这里。端点对配对极严:assistant 的每个
// tool_call 必须紧跟对应 tool 消息,缺/错位/空 id/重复 id 一律
// HTTP 400 整轮中断。与 AdaPrune P28 同口径:空/重复 id 合成改名、
// 无名调用丢弃、缺结果补占位、孤儿结果降级为 user 文本、
// 插队的非 tool 消息挪到配对组之后。
const missingWireResultText = "工具结果缺失(执行被中断或未落盘),宿主已自动补齐占位;不要假设该工具已执行成功,需要时重新调用。"

func repairWirePairing(in []wireMessage) []wireMessage {
	out := make([]wireMessage, 0, len(in))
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
		if m.Role == "tool" {
			out = append(out, degradeWireTool(m))
			i++
			continue
		}
		if m.Role != "assistant" || len(m.ToolCalls) == 0 {
			out = append(out, m)
			i++
			continue
		}
		calls := make([]wireToolCall, 0, len(m.ToolCalls))
		origIDs := make([]string, 0, len(m.ToolCalls))
		for _, tc := range m.ToolCalls {
			if strings.TrimSpace(tc.Function.Name) == "" {
				continue
			}
			orig := tc.ID
			if tc.ID == "" || seen[tc.ID] {
				tc.ID = newID()
			} else {
				seen[tc.ID] = true
			}
			tc.Index = len(calls)
			if tc.Type == "" {
				tc.Type = "function"
			}
			if tc.Function.Arguments == "" {
				tc.Function.Arguments = "{}"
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
		matched := make([]*wireMessage, len(calls))
		var deferred []wireMessage
		remaining := len(calls)
		for i < len(in) && remaining > 0 && in[i].Role != "assistant" {
			if in[i].Role != "tool" {
				deferred = append(deferred, in[i])
				i++
				continue
			}
			idx := -1
			if in[i].ToolCallID != "" {
				for k := range origIDs {
					if matched[k] == nil && origIDs[k] == in[i].ToolCallID {
						idx = k
						break
					}
				}
			}
			if idx < 0 {
				for k := range origIDs {
					if matched[k] == nil {
						idx = k
						break
					}
				}
			}
			if idx < 0 {
				deferred = append(deferred, degradeWireTool(in[i]))
				i++
				continue
			}
			msg := in[i]
			msg.ToolCallID = calls[idx].ID
			if msg.Content == nil || msg.Content == "" {
				msg.Content = missingWireResultText
			}
			matched[idx] = &msg
			remaining--
			i++
		}
		for k := range calls {
			if matched[k] != nil {
				out = append(out, *matched[k])
			} else {
				out = append(out, wireMessage{
					Role: "tool", ToolCallID: calls[k].ID, Content: missingWireResultText,
				})
			}
		}
		out = append(out, deferred...)
	}
	return out
}

func degradeWireTool(m wireMessage) wireMessage {
	text, _ := m.Content.(string)
	if text == "" {
		text = missingWireResultText
	}
	return wireMessage{Role: "user", Content: "[工具结果,对应调用已不在历史中]\n" + text}
}

// normalizeCallIDs 给上游返回的调用归一 id:空/重复合成唯一 id,
// 无名调用丢弃。历史从源头干净,后续轮次不用靠修复兜底。
func normalizeCallIDs(ids []string, names []string) []int {
	// 返回保留的下标;ids 原地改写为归一后的 id。
	keep := make([]int, 0, len(ids))
	seen := map[string]bool{}
	synth := 0
	for i := range ids {
		if strings.TrimSpace(names[i]) == "" {
			continue
		}
		if ids[i] == "" || seen[ids[i]] {
			for {
				synth++
				id := fmt.Sprintf("call_synth_%d", synth)
				if !seen[id] {
					ids[i] = id
					break
				}
			}
		}
		seen[ids[i]] = true
		keep = append(keep, i)
	}
	return keep
}

// sortedCallIndexes 按 index 升序返回流式调用下标:上游 index 可能跳号
// (0,2,…),按 len 遍历会把后面的调用整个丢掉。
func sortedCallIndexes(calls map[int]*wireToolCall) []int {
	idx := make([]int, 0, len(calls))
	for k := range calls {
		idx = append(idx, k)
	}
	sort.Ints(idx)
	return idx
}

// isToolPairingError 识别端点的 tool_calls 配对 400(各兼容端点措辞不一)。
func isToolPairingError(body string) bool {
	lower := strings.ToLower(body)
	return strings.Contains(lower, "tool_calls") &&
		(strings.Contains(lower, "tool_call_id") || strings.Contains(lower, "insufficient tool") ||
			strings.Contains(lower, "must be followed by tool"))
}
