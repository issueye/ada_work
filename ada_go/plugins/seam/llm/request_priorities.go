package llm

// llm/request 优先级单一登记表(下沉批0)。
//
// 背景:优先级此前散落在各插件的魔法数里(200/200/130/120/
// 100/90/0,另有 bus-helper 260、background-helper 150),相对
// 顺序的理由只写在各自注释里,新插件插队只能靠猜数字、改一
// 处顺序要全仓搜。本表是唯一登记处:数值与相对理由只在这里
// 改,Go 插件引用常量,TS 插件写同名常量
// LLM_REQUEST_PRIORITY(值由 platform/catalog 守卫测试与本表
// 对账,漂移即红),插件代码里不写裸魔法数。
//
// 语义:数值越大越先进入(包住下游),post-next 注入者在
// next 返回后追加,因此优先级越高的 post-next 段在请求里越
// 靠后。数值与下沉批0 之前逐一相等,顺序行为等价;同值
// (200 两件)按注册顺序,两者分别改 Messages 与 Tools 互不
// 依赖,不靠同级顺序。
const (
	// PriorityBusHelper:总线段每轮都可能变,post-next 放请求
	// 最末尾,对前缀缓存最友好。
	PriorityBusHelper = 260
	// PriorityToolDiscipline:工具纪律会话内稳定,pre-next 插
	// system 头部进前缀缓存;高于 context-inject 先剥存量旧
	// 纪律段再注入现行版,头部组装顺序会话内固定。
	PriorityToolDiscipline = 210
	// PriorityToolExposure:工具暴露裁剪(下沉批D,原 agent-loop
	// compactTools)。必须高于 robot-tool-face(200):先裁到
	// 暴露名单+逃生口,机器人面再在其上收窄/展开,与下沉前
	// 「循环先 compact、waterfall 再收窄」等价;低于
	// tool-discipline(210,只改 Messages 不碰工具面)。
	PriorityToolExposure = 205
	// PriorityContextInject:工作区上下文并入 system,稳定段
	// 先于一切尾部注入组装。
	PriorityContextInject = 200
	// PriorityRobotToolFace:机器人主轮工具面收窄,下游注入者
	// 读到的是收窄/展开后的 req.Tools。
	PriorityRobotToolFace = 200
	// PriorityBackgroundHelper:后台完成结果 post-next 追加,
	// 高于 memory 召回以免召回 query 被完成结果污染。
	PriorityBackgroundHelper = 150
	// PriorityTurnBudget:单轮预算口径与分档收敛提示 post-next
	// 追加;高于 memory 召回(120)免召回 query 被预算样板污染,
	// 高于 robot-dispatch(130)让收敛提示更靠请求尾,低于
	// background-helper(150)让后台完成事实仍在最末。
	PriorityTurnBudget = 140
	// PriorityValidationGuide:验证闭环说明 post-next 追加
	// (下沉批C,原宿主 preamble 验证段迁 policy/
	// validation-guide)。高于 robot-dispatch(130)让验证
	// 口径在派发纪律之后、更贴执行步;低于 turn-budget
	// (140)让预算收敛提示仍在更尾;高于 memory(120)免
	// 召回 query 被验证样板污染。
	PriorityValidationGuide = 135
	// PriorityRobotDispatch:派发纪律 post-next 追加;必须高于
	// memory-helper,否则召回 query 变成纪律样板文。
	PriorityRobotDispatch = 130
	// PriorityPlan:当前计划尾注入 post-next 追加(下沉批C,
	// 原 agent-loop render 尾段迁 core/plan)。高于 memory
	// 召回(120):计划段是 user 角色,排在召回内层会被
	// lastUserText 当成召回 query(迁移前 render 段在
	// waterfall 之前确实如此污染);低于 robot-dispatch
	// (130)/turn-budget(140)/background(150)/bus(260):
	// 计划相对稳定,靠前让易变提醒段更贴请求尾,计划变化
	// 只废掉它之后的小段。
	PriorityPlan = 125
	// PriorityMemoryHelper:自动召回 post-next 取 lastUserText
	// 作 query,必须在纪律/后台结果注入的内层。
	PriorityMemoryHelper = 120
	// PrioritySkillHelper:技能清单注入 system 之后。
	PrioritySkillHelper = 100
	// PriorityToolHelper:工具索引注入,读到的工具面已收窄。
	PriorityToolHelper = 90
	// PriorityReasoningBudget:只改 ReasoningEffort 与尾部告警,
	// 不依赖其它注入顺序,保持历史缺省 0 并显式登记。
	PriorityReasoningBudget = 0
)

// RequestPriority 是登记表一条:插件 id、优先级与一句话职责。
type RequestPriority struct {
	Plugin   string
	Priority int
	Role     string
}

// RequestPriorities 是 llm/request 登记表全集,按优先级降序
// (同值并列)。新插件注册 llm/request 前先在此登记并写清
// 相对理由,再在插件里引用常量;未登记的裸数字由守卫测试拦。
var RequestPriorities = []RequestPriority{
	{Plugin: "bus-helper", Priority: PriorityBusHelper, Role: "消息总线段 post-next 追加到请求最末尾"},
	{Plugin: "tool-discipline", Priority: PriorityToolDiscipline, Role: "工具纪律按模式分流注入 system 头部(会话冻结)"},
	{Plugin: "tool-exposure", Priority: PriorityToolExposure, Role: "工具暴露裁剪(暴露名单+tool_find/tool_exec 逃生口补齐)"},
	{Plugin: "context-inject", Priority: PriorityContextInject, Role: "工作区上下文并入 system"},
	{Plugin: "robot-tool-face", Priority: PriorityRobotToolFace, Role: "机器人主轮工具面收窄/展开"},
	{Plugin: "background-helper", Priority: PriorityBackgroundHelper, Role: "后台完成结果 post-next 追加"},
	{Plugin: "turn-budget", Priority: PriorityTurnBudget, Role: "单轮预算口径与 80/100/200% 分档收敛提示 post-next 追加"},
	{Plugin: "validation-guide", Priority: PriorityValidationGuide, Role: "验证闭环说明(发现命令/失败修复/汇报引用)post-next 追加"},
	{Plugin: "robot-dispatch", Priority: PriorityRobotDispatch, Role: "派发纪律与转后台软提醒 post-next 追加"},
	{Plugin: "plan", Priority: PriorityPlan, Role: "当前计划尾注入 post-next 追加(user 角色)"},
	{Plugin: "memory-helper", Priority: PriorityMemoryHelper, Role: "自动召回 post-next 取用户原话作 query"},
	{Plugin: "skill-helper", Priority: PrioritySkillHelper, Role: "技能清单注入"},
	{Plugin: "tool-helper", Priority: PriorityToolHelper, Role: "工具索引注入"},
	{Plugin: "reasoning-budget", Priority: PriorityReasoningBudget, Role: "思考降档与预算告警"},
}

// RequestPriorityOf 按插件 id 查登记优先级;未登记返回 false。
func RequestPriorityOf(plugin string) (int, bool) {
	for _, e := range RequestPriorities {
		if e.Plugin == plugin {
			return e.Priority, true
		}
	}
	return 0, false
}
