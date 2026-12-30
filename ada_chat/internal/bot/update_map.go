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

	"github.com/issueye/ada_go_v2/plugins/provider/control-rpc/client"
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
	if !ok || bind.Child {
		// 子代理身份绑定只供反向方法认机器人;其流式更新走父轮
		// 进度卡片/续聊回调,不在此落界面防重复。
		return
	}
	// 回合结束后继续接受「回顾结果」:它在回合收尾之后才回来。
	// 异步子代理进度/完成回送(批3)也在父轮结束后回来,同样
	// 放行——落卡只认已有 async 卡片,不改写收尾轮次正文。
	// 其它更新属于已结束的那一轮,晚到会改写已经收尾的消息,仍然丢弃。
	if bind.Ended && u.Kind != control.UpdateReview && !isAsyncSubagentUpdate(u) {
		return
	}
	if !bind.Ended && u.Kind == control.UpdateReview {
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
		if text := client.DeltaText(u.Data); text != "" {
			s.app.BotDelta(botID, turn, text)
		}
	case control.UpdateAssistantReasoning:
		if text := client.DeltaText(u.Data); text != "" {
			s.app.BotReasoning(botID, turn, text)
		}
	case session.TypeAssistantMessage:
		// 流式时 agent 侧已抑制整段消息;这里只处理没流式的完整回复。
		if text := client.MessageText(u.Data); text != "" {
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
			if isAsyncSubagentDetails(ev.Details) {
				// 异步子代理进度/完成回送(批3):父轮可能已
				// 收尾,走专用落卡,不被 BotTool 的流式门丢弃。
				s.app.NoteAsyncSubagentProgress(botID, turn, ev)
			} else {
				s.app.BotTool(botID, turn, ev)
			}
		}
	case control.UpdateUsage:
		var usage control.TurnUsage
		if json.Unmarshal(u.Data, &usage) == nil &&
			(usage.InputTokens != 0 || usage.OutputTokens != 0 || usage.CacheRead != 0) {
			s.app.BotUsageLive(botID, turn, app.Usage{
				InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens, ReasoningTokens: usage.ReasoningTokens,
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
	case control.UpdateCompacted:
		// agent 侧自动压缩折叠了早期记忆块:清注入哈希,下一轮
		// preamble 整块重注入 user/project/task 三块。
		s.app.NoteCompaction(botID, turn)
	case planseam.EventUpdated:
		// 只认 ada:plan 宿主实现写的计划事件（Source=
		// bridge/plan）：同名伪造（id=plan 的插件 append 或
		// emit 冒充）不进任务面板。
		if u.Source != planseam.EventSource {
			return
		}
		if todo, ok := planTodo(u.Data); ok {
			s.app.BotTodo(botID, turn, todo)
		}
	case session.EventBriefAmended:
		// 契约修订（批 G）：agent 侧已校验并分配新 id，宿主复核
		// 后 append-only 落契约真相+run 日志，汇报明示修订。
		// 只认 ada:brief 宿主实现写的修订事件（Source=
		// bridge/brief）：只声明 session、id 取 brief 的外部
		// 插件 append("amended") 伪造的同名事件（Source 是
		// 其插件 id）与 emit 冒充（无可信 Source）一律不落
		// 契约，伪造的被拒留痕同样不进汇报风险（赵云复核
		// 残余批 1）。
		if u.Source != session.BriefAmendSource {
			return
		}
		var amend app.BriefAmendment
		if json.Unmarshal(u.Data, &amend) == nil {
			s.app.BotBriefAmend(botID, turn, amend)
		}
	}
}

// isAsyncSubagentUpdate 判定一条控制更新是异步子代理进度
// (tool/progress 且 details.subagent.async=true,批3)。
func isAsyncSubagentUpdate(u control.Update) bool {
	if u.Kind != control.UpdateToolProgress {
		return false
	}
	ev, ok := toolResultEvent(u.Data, true)
	return ok && isAsyncSubagentDetails(ev.Details)
}

// isAsyncSubagentDetails 判定工具 details 是异步子代理快照。
func isAsyncSubagentDetails(details string) bool {
	var d struct {
		Subagent struct {
			Async bool `json:"async"`
		} `json:"subagent"`
	}
	return json.Unmarshal([]byte(details), &d) == nil && d.Subagent.Async
}

// toolCallEvent 把共享解析的 tool/call 载荷映射成工具卡片(状态 running)。
func toolCallEvent(raw json.RawMessage) (app.ToolEvent, bool) {
	ev, ok := client.ParseToolCall(raw)
	if !ok {
		return app.ToolEvent{}, false
	}
	return app.ToolEvent{ID: ev.ID, Name: ev.Name, Args: client.RawText(ev.Args), Tags: ev.Tags,
		ReadOnly: ev.ReadOnly, Source: ev.Source, Status: "running"}, true
}

// toolResultEvent 把 tool/result 与 tool/progress 映射成工具卡片更新;
// 图片块在这里解码并按宿主上限截断(渲染/落盘是桌面自己的事)。
func toolResultEvent(raw json.RawMessage, inProgress bool) (app.ToolEvent, bool) {
	ev, ok := client.ParseToolResult(raw, inProgress)
	if !ok {
		return app.ToolEvent{}, false
	}
	if inProgress {
		return app.ToolEvent{
			ID: ev.ID, Status: "running", Text: ev.Text, Details: client.RawText(ev.Details),
		}, true
	}
	var images []app.ToolImage
	name := toolImageName(ev.Args)
	for _, block := range ev.Images {
		if len(images) >= app.MaxToolImages {
			break
		}
		if data, ok := decodeToolImage(block.Resource); ok {
			images = append(images, app.ToolImage{Name: name, Data: data})
		}
	}
	return app.ToolEvent{
		ID: ev.ID, Status: ev.Status, Text: ev.Text, Details: client.RawText(ev.Details),
		Tags: ev.Tags, ReadOnly: ev.ReadOnly, Source: ev.Source, Images: images,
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
			ID:      st.ID,
			Content: st.Content, Status: string(st.Status), Priority: string(st.Priority),
			Acceptance: st.Acceptance, Evidence: st.Evidence, BriefRefs: st.BriefRefs,
		})
	}
	return app.Todo{Title: p.Title, Steps: steps, NextStepSeq: p.NextStepSeq}, true
}

// clipContextText 截断上报正文,避免把整段 system prompt 推给界面。
func clipContextText(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxContextReportRunes {
		return string(r)
	}
	return string(r[:maxContextReportRunes]) + "\n(已截断)"
}
