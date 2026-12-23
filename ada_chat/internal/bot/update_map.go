package bot

// 自研 RPC 的更新映射:control.Update 直接落到 app 的状态调用,不经过 RPC 词表。
//
// RPC 路径与 rpcmap 已按 ADR 0026 删除,这里只剩这一份映射。载荷解析仍兼容
// 旧的协议形状(assistant 消息 / tool/call 等),但**不**再翻译成协议形状——
// 宿主直接用 control.Update 的语义更新界面。

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"

	"ada_chat/internal/app"
)

// maxContextReportRunes 是「上下文注入」上报正文的兜底上限。
//
// 它是**防护**,不是产品行为:早先取 8000 并据此截断,结果一条正常的检索
// 结果(截图里那条几千字的资料汇总)在界面上被腰斩成「…(已截断)」,
// 用户看不到自己注入的内容。注入正文本来就该完整可回看——
// 真正需要节制的是默认展示高度,那由 UI 的 Scroll 限高负责,
// 不该靠丢数据实现。
//
// 放到 256 KiB 级:足以容纳长文档,又仍能挡住把整个会话/文件灌进一条 Part
// 的失控情况(AGENTS §5.6 禁止把 > 256 KiB 的对象塞进 JSON 边界)。
const maxContextReportRunes = 128 << 10

// rpcUpdate 处理一条控制层更新。没有会话绑定时丢弃:回放期间没有绑定,
// 与 RPC 路径一致,界面继续用本机消息。
func (s *Supervisor) rpcUpdate(r *instance, u control.Update) {
	if u.Kind == "" || u.SessionID == "" {
		return
	}
	s.mu.Lock()
	bind, ok := r.rpcBindings[u.SessionID]
	s.mu.Unlock()
	if !ok {
		return
	}
	// 回合结束后继续接受「回顾结果」:它在回合收尾之后才回来。
	// 其它更新属于已结束的那一轮,晚到会改写已经收尾的消息,仍然丢弃。
	if bind.Ended != (u.Kind == control.UpdateReview) {
		return
	}
	// 桌面端自己跑的 agent 更新也要镜像给当前手机连接（同一聚合会话键）。
	// 手机端另起的子 agent 事件由 gateway 自己转发，不经这里，不会重复。
	s.rpcLink.forwardGatewayUpdate(bind.BotID, u)
	s.applyControlUpdateToApp(bind.BotID, bind.Turn, u)
}

// applyControlUpdateToApp 把一条 control.Update 落到桌面 App 的消息状态；桌面
// Supervisor 的 rpcUpdate 与聚合网关子 agent 的 prompt 共用这一份映射。
func (s *Supervisor) applyControlUpdateToApp(botID, turn int, u control.Update) {
	switch u.Kind {
	case control.UpdateAssistantDelta:
		if text := deltaText(u.Data); text != "" {
			s.app.BotDelta(botID, turn, text)
		}
	case control.UpdateAssistantReasoning:
		if text := deltaText(u.Data); text != "" {
			s.app.BotReasoning(botID, turn, text)
		}
	case session.TypeAssistantMessage:
		// 流式时 agent 侧已抑制整段消息;这里只处理没流式的完整回复。
		if text := messageText(u.Data); text != "" {
			s.app.BotDelta(botID, turn, text)
		}
	case session.TypeToolCall:
		if ev, ok := toolCallEvent(u.Data); ok {
			s.app.BotTool(botID, turn, ev)
		}
	case session.TypeToolResult:
		if ev, ok := toolResultEvent(u.Data, false); ok {
			s.app.BotTool(botID, turn, ev)
		}
	case control.UpdateToolProgress:
		if ev, ok := toolResultEvent(u.Data, true); ok {
			s.app.BotTool(botID, turn, ev)
		}
	case control.UpdateUsage:
		var usage control.TurnUsage
		if json.Unmarshal(u.Data, &usage) == nil &&
			(usage.InputTokens != 0 || usage.OutputTokens != 0 || usage.CacheRead != 0) {
			s.app.BotUsageLive(botID, turn, app.Usage{
				InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens,
				CacheRead: usage.CacheRead, ContextUsed: usage.ContextUsed,
				LastInputTokens: usage.LastInputTokens, LastCacheRead: usage.LastCacheRead,
				ContextWindow: usage.ContextWindow, Model: usage.Model,
			})
		}
	case control.UpdateContext:
		var in control.ContextInjected
		if json.Unmarshal(u.Data, &in) == nil && strings.TrimSpace(in.Source) != "" {
			s.app.NoteAgentContext(botID, turn, app.InjectedContext{
				Source: in.Source, Text: clipContextText(in.Text),
			})
		}
	case control.UpdateReview:
		// 会话回顾在回合结束后才回来:落成这一轮助手消息下的一行,
		// 「记住几条」与「为什么没记」都要看得见。
		var review app.ReviewInfo
		if json.Unmarshal(u.Data, &review) == nil && strings.TrimSpace(review.Action) != "" {
			s.app.NoteReview(botID, turn, review)
		}
	case planseam.EventUpdated:
		if todo, ok := planTodo(u.Data); ok {
			s.app.BotTodo(botID, turn, todo)
		}
	}
}

// deltaText 取流式增量载荷 {"text":...}。
func deltaText(raw json.RawMessage) string {
	var p struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &p)
	return p.Text
}

// messageText 从 assistant/user 事件里取文本,兼容 {"message":{content:[...]}}、
// 直接 llm.Message 与 {"text":...} 三种形状(与 rpcmap 的口径一致)。
func messageText(raw json.RawMessage) string {
	var envelope struct {
		Message json.RawMessage `json:"message"`
		Content []struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		} `json:"content"`
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return ""
	}
	blocks := envelope.Content
	if envelope.Message != nil {
		var msg struct {
			Content []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"content"`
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
		return b.String()
	}
	if envelope.Text != nil {
		return *envelope.Text
	}
	return ""
}

// toolCallEvent 把 tool/call 载荷映射成一条工具卡片(状态 running)。
func toolCallEvent(raw json.RawMessage) (app.ToolEvent, bool) {
	var info struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	}
	if json.Unmarshal(raw, &info) != nil || info.ID == "" {
		return app.ToolEvent{}, false
	}
	name := info.Name
	if name == "" {
		name = info.ID
	}
	return app.ToolEvent{ID: info.ID, Name: name, Args: rawText(info.Args), Status: "running"}, true
}

// toolResultEvent 把 tool/result 与 tool/progress 载荷映射成工具卡片更新。
// inProgress 为真时状态保持 running,文本取进度摘要。
func toolResultEvent(raw json.RawMessage, inProgress bool) (app.ToolEvent, bool) {
	var p struct {
		Call struct {
			ID   string          `json:"id"`
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		} `json:"call"`
		Text    string          `json:"text"`
		Details json.RawMessage `json:"details"`
		Result  struct {
			Content []struct {
				Kind     string `json:"kind"`
				Text     string `json:"text"`
				Resource string `json:"resource"`
			} `json:"content"`
			Status  string          `json:"status"`
			Details json.RawMessage `json:"details"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Call.ID == "" {
		return app.ToolEvent{}, false
	}
	if inProgress {
		return app.ToolEvent{
			ID: p.Call.ID, Status: "running", Text: p.Text, Details: rawText(p.Details),
		}, true
	}
	var b strings.Builder
	var images []app.ToolImage
	// 工具结果里的图片块(如 image_read 的画面):解码后交给宿主落盘展示,
	// 文本块仍按原逻辑拼成工具卡片的结果说明。
	name := toolImageName(p.Call.Args)
	for _, block := range p.Result.Content {
		switch block.Kind {
		case "", "text":
			b.WriteString(block.Text)
		case "image":
			if len(images) >= app.MaxToolImages {
				continue
			}
			if data, ok := decodeToolImage(block.Resource); ok {
				images = append(images, app.ToolImage{Name: name, Data: data})
			}
		}
	}
	status := "error"
	if p.Result.Status == "ok" || p.Result.Status == "" {
		status = "ok"
	}
	return app.ToolEvent{
		ID: p.Call.ID, Status: status, Text: b.String(), Details: rawText(p.Result.Details),
		Images: images,
	}, true
}

// decodeToolImage 解出图片块的原始字节:Resource 可能是裸 base64,也可能是
// data URL(data:image/png;base64,...);非法或超限的块直接跳过,不影响工具卡片。
func decodeToolImage(resource string) ([]byte, bool) {
	resource = strings.TrimSpace(resource)
	if resource == "" {
		return nil, false
	}
	if strings.HasPrefix(resource, "data:") {
		i := strings.Index(resource, ",")
		if i < 0 {
			return nil, false
		}
		resource = resource[i+1:]
	}
	data, err := base64.StdEncoding.DecodeString(resource)
	if err != nil || len(data) == 0 || len(data) > app.MaxImageBytes {
		return nil, false
	}
	return data, true
}

// toolImageName 从工具参数里取图片文件名(path 优先,其次 out),用于缩略图说明。
func toolImageName(args json.RawMessage) string {
	var a struct {
		Path string `json:"path"`
		Out  string `json:"out"`
	}
	if len(args) == 0 || json.Unmarshal(args, &a) != nil {
		return ""
	}
	p := strings.TrimSpace(a.Path)
	if p == "" {
		p = strings.TrimSpace(a.Out)
	}
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		p = p[i+1:]
	}
	return p
}

// planTodo 把 plan/updated 载荷解码成宿主任务列表。
func planTodo(raw json.RawMessage) (app.Todo, bool) {
	p, err := planseam.Decode(raw)
	if err != nil || len(p.Steps) == 0 {
		return app.Todo{}, false
	}
	steps := make([]app.TodoStep, 0, len(p.Steps))
	for _, st := range p.Steps {
		steps = append(steps, app.TodoStep{
			Content: st.Content, Status: string(st.Status), Priority: string(st.Priority),
		})
	}
	return app.Todo{Title: p.Title, Steps: steps}, true
}

// clipContextText 截断上报正文,避免把整段 system prompt 推给界面。
func clipContextText(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxContextReportRunes {
		return string(r)
	}
	return string(r[:maxContextReportRunes]) + "\n(已截断)"
}

// rawText 把任意 JSON 载荷转成界面显示的字符串:字符串原样,对象用 JSON 原文。
func rawText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}
