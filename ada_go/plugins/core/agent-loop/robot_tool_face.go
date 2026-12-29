package agentloop

// 机器人主轮工具面收窄(C 治本):机器人模式主轮默认只给
// 派发/计划/问答汇报/只读速查工具,写/shell 类不进默认面,
// 模型探索的摩擦从「纪律劝阻」变成「面里没有」。
//
// 展开机制:默认面里多一个合成工具 declare_short_task,模型
// 显式声明「这是短任务、主轮直做」并给出理由,调用即展开
// 本轮工具面(下一步起全集,含 tool_exec)。展开是模型选择:
// 宿主不审批、不拒绝、不停轮,理由为空也展开(只在结果里
// 明示未填);展开状态只活在本轮 run() 的局部状态里,下一
// 轮新建即恢复默认面,不落盘、不串轮。声明调用本身走正常
// tool/call+tool/result 事件,宿主据此在状态条明示「本轮
// 已展开直做」与理由(见 ada_chat app.ExpandedDirectOf)。
//
// 为什么合成在 agent-loop 而不是注册成真工具:展开改的是
// 本轮后续请求的 tools 列表,只有组装请求的循环握有这个
// 状态;注册表里的真工具改不了调用方的下一份 schema。
// AGENT 模式、子代理会话、编排托管任务会话不收窄,面与
// 旧口径逐字一致(也不多 declare_short_task)。
//
// 缓存影响:tools 列表是请求前缀的一部分。默认面在机器人
// 各轮之间保持同一集合与顺序(注册表 List 已按名排序,
// declare_short_task 恒在首位),前缀可复用;展开那一步
// tools 变长,该步起前缀缓存失效一次——这是声明直做的
// 显式代价,换来默认轮次不再带写/shell 的 schema。下一轮
// 恢复默认面,集合与展开前一致。协议面无变化:仍是标准
// tools 数组,只是成员随步变化,各 provider 本就按请求读。
//
// 执行面不另设拒绝:收窄只发生在 schema 面(与 compact
// 裁剪同口径,见 docs/tool-exposure.md「为什么不拦执行」)。
// 模型从历史里猜中面外工具名直接调用,宿主不拒绝——守
// 「不拒绝工具」口径;治本靠面里没有 + 纪律说明 + 声明
// 展开的正道比猜名更短。tool_exec 不进默认面是关键一环:
// 它在,面外工具全可借道,收窄只剩摆设;tool_find 是只读
// 索引查询,留在默认面让模型能查清面外有什么再决定派发
// 还是声明展开。工具索引注入(tool-helper)在 tool_exec
// 缺席时自动不注入,不会指引模型去调不存在的入口。

import (
	"encoding/json"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// declareShortTaskTool 是展开声明工具名:只出现在机器人
// 收窄面(默认与展开后都在,重复声明幂等更新理由)。
const declareShortTaskTool = "declare_short_task"

// robotToolFace 是一轮的工具面状态:narrowed 表示本轮是
// 机器人主轮收窄面,expanded 表示模型已声明短任务展开。
// 零值 = 不收窄(AGENT/子代理/任务会话)。
type robotToolFace struct {
	narrowed bool
	expanded bool
	reason   string
}

// robotFaceFor 按会话模式投影判定本轮是否收窄:机器人
// 模式的主会话与旁聊收窄(旁聊按其模式口径);AGENT、
// 子代理(有档案名/父会话/深度)、编排托管任务会话
// (Kind=task,是执行会话不是主轮)不收窄。模式未声明
// (直连 agent)不猜,不收窄。
func robotFaceFor(sess session.Session) robotToolFace {
	if sess == nil {
		return robotToolFace{}
	}
	meta := sess.Meta()
	if meta.Agent != "" || meta.Parent != "" || meta.Depth > 0 {
		return robotToolFace{}
	}
	if control.NormalizeExecMode(meta.ExecMode) != control.ExecModeRobot {
		return robotToolFace{}
	}
	if meta.Kind == control.SessionKindTask {
		return robotToolFace{}
	}
	return robotToolFace{narrowed: true}
}

// 工具归类名表:只收宿主已知语义的内置工具。派发/计划/
// 问答类工具本身多半非只读(subagent 派发、plan_set 写
// 计划),靠 readOnly 声明归不进默认面,但它们正是主轮的
// 本职,必须按语义类进面;名字在注册表里唯一,第三方工具
// 占了这些名字即自称该语义,与内置同口径对待。
var (
	// robotDispatchTools 是派发/任务管理类:派子代理、给
	// 其它机器人派活/发消息、管编排任务的生命周期。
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
	// robotPlanTools 是计划/任务契约类。
	robotPlanTools = map[string]bool{
		"plan_set":    true,
		"plan_update": true,
		"plan_show":   true,
		"brief_amend": true,
	}
	// robotAskTools 是问答/汇报类:向用户提问、确认、通知。
	robotAskTools = map[string]bool{
		"ask_user":    true,
		"confirm":     true,
		"notify_user": true,
	}
	// robotExpandOnlyTools 是明示只进展开面的工具,即使它
	// 声明了只读:tool_exec 是借道执行面外工具的入口;
	// background_wait 虽只读,但等待占着主轮会话,与主轮
	// 快速释放的口径冲突(纪律段 4.1/6 同口径)。
	robotExpandOnlyTools = map[string]bool{
		execToolName:      true,
		"background_wait": true,
	}
)

// robotToolClass 给一个工具归类并报告它是否进机器人默认
// 面。归类顺序(先到先得,矛盾声明取保守):
//
//  1. 明示展开面名单(tool_exec/background_wait);
//  2. 副作用语义 tag:write/validation/confirm/approval
//     (需确认)——声明了副作用就不进默认面,即使同时声明
//     只读或派发类 tag,矛盾时保守;
//  3. 内置语义名表:派发/计划/问答;
//  4. 插件语义类 tag:dispatch/plan/ask/report——派发/
//     计划类插件工具进默认面的正道是声明 tag 担责,与
//     readOnly 声明同一口径,宿主按声明归类不按名字猜;
//  5. readOnly 声明:只读速查进默认面;
//  6. 其余(无只读声明的插件工具、写/shell 类):只进
//     展开面。理由:未知副作用——没声明只读的工具可能写
//     文件、发请求、改状态,默认面只收已声明无副作用或
//     本职语义明确的工具;展开后全给,不锁死能力。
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

// robotDefaultTools 把一份工具清单裁成机器人默认面:
// 只留归类进默认面的工具,顺序保持输入序(List 已排序,
// 面集合跨轮稳定利于前缀缓存)。
func robotDefaultTools(list []tools.ToolInfo) []tools.ToolInfo {
	out := make([]tools.ToolInfo, 0, len(list))
	for _, t := range list {
		if _, ok := robotToolClass(t); ok {
			out = append(out, t)
		}
	}
	return out
}

// declareShortTaskSchema 是声明工具的模型可见 schema。
// 文案把口径说全:默认面有什么、展开给什么、只限本轮、
// 长任务不要靠展开在主轮长跑。
func declareShortTaskSchema() llm.ToolSchema {
	return llm.ToolSchema{
		Name: declareShortTaskTool,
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

// declareShortTaskResult 处理一次声明调用:展开本轮面并
// 回结果文本。宿主不拒绝:理由为空/参数形状不对也展开,
// 只在结果里明示理由未填——声明是模型选择,不是审批。
func (f *robotToolFace) declare(args json.RawMessage) tools.Result {
	var in struct {
		Reason         string `json:"reason"`
		RemainingSteps int    `json:"remainingSteps"`
	}
	_ = json.Unmarshal(args, &in)
	f.expanded = true
	f.reason = strings.TrimSpace(in.Reason)
	text := "已展开本轮工具面(短任务直做):下一步起写文件/shell/tool_exec 等全部工具可用;" +
		"展开只限本轮,下一轮恢复机器人默认面(派发/计划/问答/只读速查)。"
	if f.reason != "" {
		text += "声明理由:" + f.reason + "。"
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
