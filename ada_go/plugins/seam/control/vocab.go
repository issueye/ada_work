package control

// vocab.go 是宿主↔agent 共享词表的单一出处(插件契合改造批 4):
// ADA_BOT_* 身份环境变量、对话模式 ExecMode 枚举、宿主反向方法名。
//
// 以前同一契约在桌面常量、supervisor 注入、bridge 白名单、TS 消费
// 四处各抄一份字面量,改一处漏一处静默失效(白名单漏了插件读不到、
// 方法名拼错每轮报未知反向方法)。现在 Go 两端(ada_chat/ada_go/
// ada_mobile)一律引用本文件常量;TS 侧拿不到 Go 常量,由 sdkgen
// 从这里生成 @ada/sdk 的联合类型(BotEnvName/ExecMode/
// HostReverseMethod),且 sdkgen 门禁测试扫描内置 TS 插件的
// invoke("…")/ADA_BOT_* 字面量逐个核对在本词表内——TS 里写错
// 名字测试变红,不靠运行时发现。
//
// 本文件不进 kernel contract v1 冻结面:它是 seam/control 的加法
// 词表,新增条目是加法,改名/删名是破坏性变更须走版本评审。

// 机器人身份环境变量:宿主(ada_chat supervisor)按机器人注入 agent
// 进程,bridge 白名单只放行这一组给 TS 插件读(密钥/路径不可见),
// ada_go 装配前据 BotEnvPermission 定沙箱模式。顺序即注入/白名单
// 的稳定顺序,BotEnvNames 是全集。
const (
	BotEnvName          = "ADA_BOT_NAME"
	BotEnvModel         = "ADA_BOT_MODEL"
	BotEnvInstruction   = "ADA_BOT_INSTRUCTION"
	BotEnvWorkspace     = "ADA_BOT_WORKSPACE"
	BotEnvPermission    = "ADA_BOT_PERMISSION"
	BotEnvPlannerModel  = "ADA_BOT_PLANNER_MODEL"
	BotEnvExecutorModel = "ADA_BOT_EXECUTOR_MODEL"
	// BotEnvTurnTokenBudget 是单轮 token 预算(下沉批B):宿主按
	// 机器人 TurnTokenBudget 注入十进制整数,0/空=不限。
	// policy/turn-budget apply 时读一次作进程级默认,会话 Meta
	// 投影(TurnTokenBudget)正数时优先于它。
	BotEnvTurnTokenBudget = "ADA_BOT_TURN_TOKEN_BUDGET"
)

// BotEnvNames 返回身份环境变量全集(稳定顺序,副本)。
func BotEnvNames() []string {
	return []string{
		BotEnvName, BotEnvModel, BotEnvInstruction, BotEnvWorkspace,
		BotEnvPermission, BotEnvPlannerModel, BotEnvExecutorModel,
		BotEnvTurnTokenBudget,
	}
}

// 对话模式 ExecMode:robot 机器人(先回复→后台执行→汇报)/agent
// AGENT(延续对话)。创建时定性固定;detail/quiet 是旧值,只在
// NormalizeExecMode 的迁移里出现,新数据不许再写。
const (
	ExecModeRobot = "robot"
	ExecModeAgent = "agent"
	// 旧值(迁移专用):detail→agent、quiet→robot。
	ExecModeLegacyDetail = "detail"
	ExecModeLegacyQuiet  = "quiet"
)

// NormalizeExecMode 把旧值迁移到现行对话模式;未知值返回空(调用方
// 按继承/默认处理,不猜)。
func NormalizeExecMode(m string) string {
	switch m {
	case ExecModeAgent, ExecModeLegacyDetail:
		return ExecModeAgent
	case ExecModeRobot, ExecModeLegacyQuiet:
		return ExecModeRobot
	}
	return ""
}

// 会话类型 Kind:main 主会话/side 旁聊/task 编排托管任务。模式
// 投影的枚举全集,agent 侧校验与透出净化共用,不带任意字符串。
const (
	SessionKindMain = "main"
	SessionKindSide = "side"
	SessionKindTask = "task"
)

// NormalizeKind 净化会话类型:枚举内原样返回,未知/超长返回空
// (调用方丢弃不透出,或对声明方明示非法)。
func NormalizeKind(k string) string {
	switch k {
	case SessionKindMain, SessionKindSide, SessionKindTask:
		return k
	}
	return ""
}

// 契约分类 BriefKind:change 改动/analysis 分析/answer 答复。
const (
	BriefKindChange   = "change"
	BriefKindAnalysis = "analysis"
	BriefKindAnswer   = "answer"
)

// NormalizeBriefKind 净化契约分类:枚举外返回空不透出。
func NormalizeBriefKind(k string) string {
	switch k {
	case BriefKindChange, BriefKindAnalysis, BriefKindAnswer:
		return k
	}
	return ""
}

// 契约条目类别 BriefItemKind 全集(汇报核对口径)。
const (
	BriefItemKindChange     = "change"
	BriefItemKindValidation = "validation"
	BriefItemKindConclusion = "conclusion"
	BriefItemKindDisclosure = "disclosure"
	BriefItemKindCustom     = "custom"
)

// NormalizeBriefItemKind 净化条目类别:枚举外归 custom(只认
// plan 关联,不猜),不原样透出任意字符串。
func NormalizeBriefItemKind(k string) string {
	switch k {
	case BriefItemKindChange, BriefItemKindValidation,
		BriefItemKindConclusion, BriefItemKindDisclosure,
		BriefItemKindCustom:
		return k
	}
	return BriefItemKindCustom
}

// 宿主反向方法名:agent 侧插件经 ada:host.invoke 调宿主(桌面/网关)
// 的方法全集。桌面 hello 登记表(ada_chat/internal/bot)的方法表与
// handler 注册一律引用这些常量;TS helper 里的 invoke 字面量由
// sdkgen 门禁扫描核对。host.pty.*/host.computer.* 是动态方法族
// (sidecar hello.methods 决定),只登记前缀。
const (
	MethodBotList      = "bot.list"
	MethodBotSend      = "bot.send"
	MethodBotRead      = "bot.read"
	MethodBotSearch    = "bot.search"
	MethodBotAdd       = "bot.add"
	MethodBotTemplates = "bot.templates"
	MethodBotUpdate    = "bot.update"
	MethodBotWake      = "bot.wake"

	MethodBotTaskCreate      = "bot.task.create"
	MethodBotTaskInfo        = "bot.task.info"
	MethodBotTaskAssign      = "bot.task.assign"
	MethodBotTaskList        = "bot.task.list"
	MethodBotTaskProgress    = "bot.task.progress"
	MethodBotTaskSteer       = "bot.task.steer"
	MethodBotTaskResult      = "bot.task.result"
	MethodBotTaskCancel      = "bot.task.cancel"
	MethodBotTaskResolve     = "bot.task.resolve"
	MethodBotTaskStopSession = "bot.task.stopSession"

	MethodAsk    = "ask.request"
	MethodNotify = "notify"

	// MethodA2UIRender 是 A2UI v1.0 声明式界面渲染(a2ui-helper 的
	// a2ui_render 工具下层):桌面弹窗呈现 surface 并等待用户动作,
	// 口径见 ada_go/docs/a2ui.md。只在桌面声明,网关不转发。
	MethodA2UIRender = "a2ui.render"

	MethodInboxRecord = "inbox.record"

	MethodReportSection    = "report.section"
	MethodPreambleRegister = "preamble.register"
	MethodPreambleSet      = "preamble.set"

	MethodBusPublish     = "bus.publish"
	MethodBusSubscribe   = "bus.subscribe"
	MethodBusUnsubscribe = "bus.unsubscribe"
	MethodBusList        = "bus.list"
	MethodBusDrain       = "bus.drain"

	MethodMemorySearch = "memory.search"
	MethodMemoryWrite  = "memory.write"
	MethodMemoryRead   = "memory.read"
	MethodMemoryUpdate = "memory.update"
	MethodMemoryForget = "memory.forget"
	MethodMemoryList   = "memory.list"
	MethodMemoryStats  = "memory.stats"

	MethodSkillWrite = "skill.write"
	MethodSkillTouch = "skill.touch"
	// MethodSkillList 列当前机器人可见技能的 id/名称/描述(只读):
	// 回顾判定前注入已有清单,同主题不再换 id 生成第二个(批 C)。
	MethodSkillList = "skill.list"

	MethodIndexSearch = "index.search"
	MethodIndexTouch  = "index.touch"
	MethodIndexStatus = "index.status"

	// 动态方法族前缀(sidecar 决定具体方法,宿主只转发)。
	MethodPrefixHostPTY      = "host.pty."
	MethodPrefixHostComputer = "host.computer."
)

// ReverseMethods 返回静态反向方法全集(登记顺序,副本)。动态前缀族
// 不在内,见 ReverseMethodPrefixes。
func ReverseMethods() []string {
	return []string{
		MethodBotList, MethodBotSend, MethodBotRead, MethodBotSearch,
		MethodBotAdd, MethodBotTemplates, MethodBotUpdate, MethodBotWake,
		MethodBotTaskCreate, MethodBotTaskInfo, MethodBotTaskAssign,
		MethodBotTaskList, MethodBotTaskProgress, MethodBotTaskSteer,
		MethodBotTaskResult, MethodBotTaskCancel, MethodBotTaskResolve,
		MethodBotTaskStopSession,
		MethodAsk, MethodNotify,
		MethodA2UIRender,
		MethodInboxRecord,
		MethodReportSection, MethodPreambleRegister, MethodPreambleSet,
		MethodBusPublish, MethodBusSubscribe, MethodBusUnsubscribe,
		MethodBusList, MethodBusDrain,
		MethodMemorySearch, MethodMemoryWrite, MethodMemoryRead,
		MethodMemoryUpdate, MethodMemoryForget, MethodMemoryList,
		MethodMemoryStats,
		MethodSkillWrite, MethodSkillTouch, MethodSkillList,
		MethodIndexSearch, MethodIndexTouch, MethodIndexStatus,
	}
}

// ReverseMethodPrefixes 返回动态反向方法族前缀全集(副本)。
func ReverseMethodPrefixes() []string {
	return []string{MethodPrefixHostPTY, MethodPrefixHostComputer}
}

// IsReverseMethod 报告方法名是否在反向方法词表内(静态全集或动态
// 前缀族)。TS 字面量门禁与宿主登记核对共用它。
func IsReverseMethod(method string) bool {
	for _, m := range ReverseMethods() {
		if m == method {
			return true
		}
	}
	for _, p := range ReverseMethodPrefixes() {
		if len(method) > len(p) && method[:len(p)] == p {
			return true
		}
	}
	return false
}
