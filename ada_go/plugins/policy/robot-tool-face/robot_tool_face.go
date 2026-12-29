// Package robottoolface 是机器人主轮工具面收窄 policy 插件：把原先焊在
// core/agent-loop 里的模式面逻辑抽成独立策略，由 preset 决定是否启用。
//
// 机制与边界：
//   - 只改 llm/request 的 Tools schema 列表（收窄只发生在 schema 面），不注册
//     Guard、不改 tools.Scope、不拦截执行——模型凭历史猜中面外工具名调用仍照常
//     执行（经 scope/guard/审批/超时/caps），安全边界不靠“模型看不见”。
//   - declare_short_task 注册为真实工具（只读、无 tag），走标准 Registry.Invoke
//     管线产生 tool/call 与 tool/result 事件，宿主工具卡片与展开投影照常工作；
//     展开改的是下一步请求 Tools 列表，状态按 (sessionID, agentTurnID) 记在插件
//     内存里，下一轮自然恢复默认面。
//   - waterfall 用高优先级（200）先于 tool-helper（90）运行：让工具索引看到的是
//     收窄后的工具面，避免索引把 tool_exec 等面外工具重新指引给模型。
package robottoolface

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是插件 id。
const PluginName = "robot-tool-face"

// DeclareToolName 是短任务展开声明工具名：只出现在机器人收窄面 schema（默认与
// 展开后都在）。作为真实工具常驻注册表，非收窄会话的 schema 由本插件过滤掉。
const DeclareToolName = "declare_short_task"

// llmRequestPriority 高于 memory-helper(120)/skill-helper(100)/tool-helper(90)，
// 确保下游插件读到的是已经收窄/展开后的 req.Tools。
const llmRequestPriority = 200

const maxTrackedSessions = 1024

// narrowedMeta 判定会话是否属于收窄对象：机器人模式的主会话与旁聊收窄；AGENT、
// 子代理(档案名/父会话/深度>0)、编排托管任务会话(Kind=task)不收窄。模式未声明
// (直连 agent)不猜、不收窄。口径与抽离前 agent-loop 的 robotFaceFor 逐字一致。
func narrowedMeta(meta session.Meta) bool {
	if meta.Agent != "" || meta.Parent != "" || meta.Depth > 0 {
		return false
	}
	if control.NormalizeExecMode(meta.ExecMode) != control.ExecModeRobot {
		return false
	}
	if meta.Kind == control.SessionKindTask {
		return false
	}
	return true
}

// 工具归类名表：只收宿主已知语义的内置工具。名字在注册表里唯一，第三方工具占了
// 这些名字即自称该语义，与内置同口径对待。
var (
	robotDispatchTools = map[string]bool{
		"subagent":              true,
		"bot_send":              true,
		"bot_wake":              true,
		"bot_task_create":       true,
		"bot_task_assign":       true,
		"bot_task_steer":        true,
		"bot_task_cancel":       true,
		"bot_task_resolve":      true,
		"bot_task_stop_session": true,
		"bus_send":              true,
		"bus_publish":           true,
	}
	robotPlanTools = map[string]bool{
		"plan_set":    true,
		"plan_update": true,
		"plan_show":   true,
		"brief_amend": true,
	}
	robotAskTools = map[string]bool{
		"ask_user":    true,
		"confirm":     true,
		"notify_user": true,
	}
	// tool_exec 是借道执行面外工具的入口；background_wait 虽只读，但等待占着
	// 主轮会话，与主轮快速释放口径冲突，均只进展开面。
	robotExpandOnlyTools = map[string]bool{
		"tool_exec":       true,
		"background_wait": true,
	}
)

// robotToolClass 给一个工具归类并报告它是否进机器人默认面。归类顺序先到先得，
// 矛盾声明取保守（写/validation/confirm/approval 标签优先于 readOnly 与语义 tag）。
func robotToolClass(t tools.ToolInfo) (class string, inDefault bool) {
	if robotExpandOnlyTools[t.Name] {
		return "expand-only", false
	}
	for _, tag := range []string{tools.TagWrite, tools.TagValidation, "confirm", "approval"} {
		if tools.HasTag(t.Tags, tag) {
			return "side-effect:" + tag, false
		}
	}
	switch {
	case robotDispatchTools[t.Name]:
		return "dispatch", true
	case robotPlanTools[t.Name]:
		return "plan", true
	case robotAskTools[t.Name]:
		return "ask", true
	}
	for _, tag := range []string{"dispatch", "plan", "ask", "report"} {
		if tools.HasTag(t.Tags, tag) {
			return tag, true
		}
	}
	if t.ReadOnly {
		return "readonly", true
	}
	return "unknown-side-effect", false
}

// declareToolSchema 是模型可见的声明工具 schema，与抽离前逐字一致。
func declareToolSchema() llm.ToolSchema {
	return llm.ToolSchema{
		Name: DeclareToolName,
		Description: "声明本轮是短任务、要在主轮直接做:调用即展开本轮工具面" +
			"(下一步起写文件/shell/tool_exec 等全部工具可用),展开只限本轮,下一轮恢复默认面。" +
			"机器人主轮默认工具面只有派发(subagent 等)/计划(plan/brief_amend)/问答汇报" +
			"(ask_user/confirm/notify_user)/只读速查(read_file/list_dir/search_files/search_code 等);" +
			"只有一两步能完的短任务才声明展开直做,长任务/多步执行不要展开,派 subagent async=true。" +
			"reason 写清为什么这是短任务、还剩几步,界面会明示「本轮已展开直做」与理由。",
		Input: json.RawMessage(`{"type":"object","required":["reason"],"properties":{` +
			`"reason":{"type":"string","minLength":1,"description":"为什么这是短任务、主轮直做还剩几步"},` +
			`"remainingSteps":{"type":"integer","minimum":1,"description":"可选:预计还剩几步工具调用"}}}`),
	}
}

// permissiveDeclareSchema 是工具注册表的执行校验 schema：故意不设
// required/minLength/minimum、连字段类型都不约束，保持原合成工具的
// 「声明即展开、宿主不拒绝」口径。模型把 remainingSteps 写成 0、
// 负数、字符串或 reason 写成非字符串时,旧 schema 会在 handler 前
// 校验失败、工具面不展开,而宿主状态条还可能假报已展开;参数形状
// 不对只影响理由展示,不该否决展开本身。模型可见 schema
// (declareToolSchema)仍给规范形状引导。
func permissiveDeclareSchema() *schema.Schema {
	s, err := schema.Parse([]byte(`{"type":"object","properties":{` +
		`"reason":{},"remainingSteps":{}}}`))
	if err != nil {
		// 字面量常量，解析失败只可能是代码改坏；schema 非法时回退 nil（跳过参数校验），
		// 不 panic（红线：禁止 panic 跨插件边界）。
		return nil
	}
	return s
}

func declareResult(in []byte) tools.Result {
	// 参数容错:reason 非字符串/参数非对象都不否决展开,理由按未填明示。
	var args map[string]any
	_ = json.Unmarshal(in, &args)
	reason := ""
	if v, ok := args["reason"].(string); ok {
		reason = strings.TrimSpace(v)
	}
	text := "已展开本轮工具面(短任务直做):下一步起写文件/shell/tool_exec 等全部工具可用;" +
		"展开只限本轮,下一轮恢复机器人默认面(派发/计划/问答/只读速查)。"
	if reason != "" {
		text += "声明理由:" + reason + "。"
	} else {
		text += "声明理由未填,界面将明示「本轮已展开直做」但无理由;下次声明请带 reason。"
	}
	text += "按短任务收尾:做完即汇报结束本轮,不要借展开在主轮长跑探索/执行长任务;" +
		"发现其实是长任务就停下改派 subagent async=true。"
	return tools.Result{
		Status:  tools.StatusOK,
		Content: []llm.Block{{Kind: llm.BlockText, Text: text}},
	}
}

type turnFace struct {
	turnID   string
	expanded bool
}

type faceState struct {
	mu       sync.Mutex
	expanded map[string]turnFace
	order    []string
}

// mark 记录展开。容量兜底淘汰最旧登记,不整表清空:整表清空会把
// 其它在飞展开轮一并清掉、下一请求被重新收窄(模型已按展开面
// 规划的工具突然消失)。turn-end 正常清理后表里只剩在飞或漏发
// turn-end 的登记,淘汰最旧对在飞轮影响最小。
func (s *faceState) mark(sessionID, turnID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.expanded[sessionID]; ok {
		for i, id := range s.order {
			if id == sessionID {
				s.order = append(s.order[:i], s.order[i+1:]...)
				break
			}
		}
	}
	s.order = append(s.order, sessionID)
	s.expanded[sessionID] = turnFace{turnID: turnID, expanded: true}
	for len(s.order) > maxTrackedSessions {
		oldest := s.order[0]
		s.order = s.order[1:]
		delete(s.expanded, oldest)
	}
}

func (s *faceState) isExpanded(sessionID, turnID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.expanded[sessionID]
	return ok && e.expanded && e.turnID == turnID
}

func (s *faceState) forget(sessionID, turnID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.expanded[sessionID]; ok && e.turnID == turnID {
		delete(s.expanded, sessionID)
		for i, id := range s.order {
			if id == sessionID {
				s.order = append(s.order[:i], s.order[i+1:]...)
				break
			}
		}
	}
}

func withoutDeclareTool(list []llm.ToolSchema) []llm.ToolSchema {
	for i, t := range list {
		if t.Name != DeclareToolName {
			continue
		}
		out := make([]llm.ToolSchema, 0, len(list)-1)
		out = append(out, list[:i]...)
		for _, rest := range list[i+1:] {
			if rest.Name != DeclareToolName {
				out = append(out, rest)
			}
		}
		return out
	}
	return list
}

// Plugin 返回 robot-tool-face 策略插件。
func Plugin() contract.Plugin {
	return contract.Func(PluginName, func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		state := &faceState{expanded: map[string]turnFace{}}
		def := tools.ToolDef{
			Name:     DeclareToolName,
			Summary:  declareToolSchema().Description,
			Input:    permissiveDeclareSchema(),
			ReadOnly: true,
			// Source 标所属插件:工具卡片来源不再显示「未声明」。
			Source: PluginName,
			Handler: func(callCtx context.Context, call tools.CallInfo) (tools.Result, error) {
				sess, ok := session.FromContext(callCtx)
				if !ok || sess == nil || !narrowedMeta(sess.Meta()) {
					return tools.Result{
						Status:  tools.StatusError,
						Content: []llm.Block{{Kind: llm.BlockText, Text: "declare_short_task 仅用于机器人模式主轮;AGENT/子代理/任务会话无需声明展开。"}},
					}, nil
				}
				sid := call.SessionID
				if sid == "" {
					sid = sess.ID()
				}
				tid := call.TurnID
				if tid == "" {
					tid = sess.Turn().ID
				}
				state.mark(sid, tid)
				return declareResult(call.Args), nil
			},
		}
		// 工具注册经 ctx.Effect 登记，插件卸载/热重载时自动注销，不留残名。
		if _, err := ctx.Effect("robot-tool-face tool", func() (contract.Dispose, error) {
			return reg.Register(def)
		}); err != nil {
			return nil, err
		}

		ctx.On(seamagent.EventTurnEnd, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) > 0 {
				if ev, ok := args[0].(seamagent.TurnEndEvent); ok {
					state.forget(ev.SessionID, ev.TurnID)
				}
			}
			return nil, nil
		})

		ctx.OnWaterfall(llm.EventRequest, func(reqCtx context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
			req, ok := input.(*llm.Request)
			if !ok || req == nil {
				return next(input)
			}
			sess, ok := session.FromContext(reqCtx)
			if !ok || sess == nil || !narrowedMeta(sess.Meta()) {
				req.Tools = withoutDeclareTool(req.Tools)
				return next(input)
			}
			sid := req.SessionID
			if sid == "" {
				sid = sess.ID()
			}
			tid := req.TurnID
			if tid == "" {
				tid = sess.Turn().ID
			}
			out := make([]llm.ToolSchema, 0, len(req.Tools)+1)
			out = append(out, declareToolSchema())
			if state.isExpanded(sid, tid) {
				out = append(out, withoutDeclareTool(req.Tools)...)
			} else {
				infoList, lerr := reg.List(reqCtx)
				if lerr != nil {
					// 读不到工具元数据时保守只给声明工具本身,不把未核实工具混进默认面。
					infoList = nil
				}
				byName := make(map[string]tools.ToolInfo, len(infoList))
				for _, info := range infoList {
					byName[info.Name] = info
				}
				for _, t := range req.Tools {
					if t.Name == DeclareToolName {
						continue
					}
					info, exists := byName[t.Name]
					if !exists {
						continue
					}
					if _, ok := robotToolClass(info); ok {
						out = append(out, t)
					}
				}
			}
			req.Tools = out
			return next(input)
		}, contract.WithPriority(llmRequestPriority))
		return nil, nil
	}).WithInject("tools")
}
