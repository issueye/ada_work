// Package acpmap 是 control.Update ↔ ACP session/update 的纯映射。
//
// 它没有端点状态、不碰连接、不读时钟：输入一条 control.Update，输出 update 字段；
// 认不出形状就返回 nil（不向客户端发明非法 sessionUpdate，也不透传内部 JSON）。
//
// 独立成包而不是留在 provider/control-acp 里：映射是 ACP 协议的形状知识，
// 会随 ACP 版本与项目扩展（`_ada/usage`、`_ada/context`）单独演进；端点只做
// 「收事件 → 排队 → 写出」。两者混在一个目录，control-acp 会先撞上单插件预算
// （AGENTS §5.3 / ADR 0017），而映射本身并不需要端点。
//
// 与 plugins/provider/jsonrpc2 同类：插件旁的工具包，没有 plugin.json。
package acpmap

import (
	"encoding/json"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
)

// controlPlaneKinds 没有 ACP 等价物;实时转发直接跳过,避免非法 sessionUpdate。
var controlPlaneKinds = map[string]bool{
	"turn/start": true, "turn/end": true,
	"step/start": true, "step/end": true,
	"user/message": true, "user_message": true,
	"compact/summary": true, "error": true,
}

// maxContextReportRunes 是 `_ada/context` 上报正文的上限:
// 注入段可能很长(system prompt 片段),宿主只需要够回看的量。
const maxContextReportRunes = 8000

// clipContextText 截断上报的正文,避免把整段 system prompt 推给宿主。
func ClipContextText(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxContextReportRunes {
		return string(r)
	}
	return string(r[:maxContextReportRunes]) + "\n(已截断)"
}
func SessionUpdate(u control.Update) map[string]any {
	if controlPlaneKinds[u.Kind] {
		return nil
	}
	update := map[string]any{"sessionUpdate": u.Kind}
	switch u.Kind {
	case "assistant/message", "assistant_message", "assistant/delta", "assistant_delta",
		"assistant/reasoning", "assistant_reasoning":
		text, recognized := MessageText(u.Data)
		if !recognized {
			// 形状不认识时不把内部 JSON 当文本透出;严格客户端会把它显示给用户。
			return nil
		}
		if text == "" {
			// 纯工具调用的 assistant 消息没有文本,不产生空 chunk。
			return nil
		}
		update["sessionUpdate"] = "agent_message_chunk"
		if u.Kind == "assistant/reasoning" || u.Kind == "assistant_reasoning" {
			update["sessionUpdate"] = "agent_thought_chunk"
		}
		update["content"] = map[string]any{"type": "text", "text": text}
	case "tool/call", "tool_call":
		mapped := ToolCall(u.Data)
		if mapped == nil {
			return nil
		}
		update = mapped
	case "tool/result", "tool_result":
		update = Tool(u.Data, false)
		if update == nil {
			return nil
		}
	case control.UpdateToolProgress:
		update = Tool(u.Data, true)
		if update == nil {
			return nil
		}
	case control.UpdateUsage:
		var usage control.TurnUsage
		if json.Unmarshal(u.Data, &usage) != nil {
			return nil
		}
		// 项目扩展:`_ada/usage` 在生成过程中刷新宿主的用量行(缓存命中/上下文占比)。
		// 标准客户端会忽略未知 sessionUpdate;ada_chat 按扩展字段解析。
		update = map[string]any{"sessionUpdate": "_ada/usage", "usage": usage}
	case control.UpdateContext:
		var injected control.ContextInjected
		if json.Unmarshal(u.Data, &injected) != nil || strings.TrimSpace(injected.Source) == "" {
			return nil
		}
		// 项目扩展:`_ada/context` 让宿主把 agent 侧已并入请求的上下文显示成
		// 「上下文注入」行。宿主只展示,不再二次 session/inject(正文已在请求里)。
		update = map[string]any{
			"sessionUpdate": "_ada/context",
			"source":        injected.Source,
			"text":          ClipContextText(injected.Text),
		}
	case planseam.EventUpdated:
		p, derr := planseam.Decode(u.Data)
		if derr != nil || len(p.Steps) == 0 {
			return nil
		}
		entries := make([]map[string]any, 0, len(p.Steps))
		for _, s := range p.Steps {
			entries = append(entries, map[string]any{
				"content": s.Content, "status": string(s.Status), "priority": string(s.Priority),
			})
		}
		update = map[string]any{"sessionUpdate": "plan", "entries": entries}
	default:
		// 插件自有事件与未知事件没有 ACP 等价物;不向客户端发明非法
		// sessionUpdate,也不透传原始 JSON。
		return nil
	}
	return map[string]any{"sessionId": u.SessionID, "update": update}
}

// replayUpdateParams 用于 session/load 回放:把 user/message 还原成
// user_message_chunk;实时转发不回显用户消息。
func ReplayUpdate(u control.Update) map[string]any {
	switch u.Kind {
	case "user/message", "user_message":
		text, recognized := MessageText(u.Data)
		if !recognized || text == "" {
			return nil
		}
		return map[string]any{"sessionId": u.SessionID, "update": map[string]any{
			"sessionUpdate": "user_message_chunk",
			"content":       map[string]any{"type": "text", "text": text},
		}}
	}
	return SessionUpdate(u)
}

// toolCallUpdate 把 tool/call 映射成 ACP tool_call;CallInfo 的 id 是关联键,
// 缺失时不做映射(避免产生无法收尾的 UI 条目)。
func ToolCall(raw json.RawMessage) map[string]any {
	var info struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(raw, &info); err != nil || info.ID == "" {
		return nil
	}
	title := info.Name
	if title == "" {
		title = info.ID
	}
	out := map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    info.ID,
		"title":         title,
		"kind":          toolKind(info.Name),
		"status":        "in_progress",
	}
	if len(info.Args) > 0 {
		out["rawInput"] = info.Args
	}
	return out
}

// toolUpdate 把 tool/result 与 tools/progress 映射成 ACP tool_call_update:
// 只把文本交给 ACP,details 放进 rawOutput,避免私有字段混进 content。
// inProgress 为真时状态保持 in_progress,文本取 progress 的摘要。
func Tool(raw json.RawMessage, inProgress bool) map[string]any {
	var p struct {
		Call struct {
			ID string `json:"id"`
		} `json:"call"`
		Text    string          `json:"text"`
		Details json.RawMessage `json:"details"`
		Result  struct {
			Content []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"content"`
			Status  string          `json:"status"`
			Details json.RawMessage `json:"details"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.Call.ID == "" {
		return nil
	}
	status, details := "in_progress", p.Details
	var b strings.Builder
	if inProgress {
		b.WriteString(p.Text)
	} else {
		status, details = toolStatus(p.Result.Status), p.Result.Details
		for _, block := range p.Result.Content {
			if block.Kind == "" || block.Kind == "text" {
				b.WriteString(block.Text)
			}
		}
	}
	out := map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    p.Call.ID,
		"status":        status,
	}
	if b.Len() > 0 {
		out["content"] = []map[string]any{{
			"type":    "content",
			"content": map[string]any{"type": "text", "text": b.String()},
		}}
	}
	if len(details) > 0 {
		out["rawOutput"] = details
	}
	return out
}

// toolKind 把工具名映射成 ACP 的 ToolKind;只做粗分类,未知一律 other。
func toolKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "search"), strings.Contains(n, "grep"), strings.Contains(n, "find"):
		return "search"
	case strings.Contains(n, "read"), strings.Contains(n, "list"), strings.Contains(n, "view"):
		return "read"
	case strings.Contains(n, "delete"), strings.Contains(n, "remove"):
		return "delete"
	case strings.Contains(n, "move"), strings.Contains(n, "rename"):
		return "move"
	case strings.Contains(n, "write"), strings.Contains(n, "edit"),
		strings.Contains(n, "patch"), strings.Contains(n, "replace"):
		return "edit"
	case strings.Contains(n, "shell"), strings.Contains(n, "exec"),
		strings.Contains(n, "command"), strings.Contains(n, "run"):
		return "execute"
	case strings.Contains(n, "http"), strings.Contains(n, "fetch"), strings.Contains(n, "web"):
		return "fetch"
	}
	return "other"
}

// toolStatus 把 tools.Status 映射成 ACP 的 ToolCallStatus。
// 未知状态按失败处理:宁可让 UI 显示失败,也不假装成功。
func toolStatus(s string) string {
	switch s {
	case "ok", "":
		return "completed"
	}
	return "failed"
}

// textBlock 是 assistant/user 消息里的一小块内容。
type textBlock struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// messageText 从 assistant/user 事件里取文本,兼容 {"message":{...}}、
// 直接 llm.Message 与 {"text":...} 三种形状。第二个返回值表示「认得形状」:
// 空消息返回 ("", true),未知 JSON 返回 false(调用方回退原文)。
func MessageText(raw json.RawMessage) (string, bool) {
	var envelope struct {
		Message json.RawMessage `json:"message"`
		Content []textBlock     `json:"content"`
		Text    *string         `json:"text"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return "", false
	}
	blocks := envelope.Content
	recognized := envelope.Message != nil || envelope.Content != nil || envelope.Text != nil
	if envelope.Message != nil {
		var msg struct {
			Content []textBlock `json:"content"`
		}
		if err := json.Unmarshal(envelope.Message, &msg); err == nil {
			blocks = msg.Content
		}
	}
	var b strings.Builder
	for _, c := range blocks {
		if c.Kind == "" || c.Kind == "text" {
			b.WriteString(c.Text)
		}
	}
	if b.Len() > 0 {
		return b.String(), true
	}
	if envelope.Text != nil {
		return *envelope.Text, true
	}
	return "", recognized
}
