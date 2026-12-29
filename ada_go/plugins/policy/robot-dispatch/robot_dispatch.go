// Package robotdispatch 是机器人主轮快速派发与转后台软闸 policy 插件：
// 按会话模式投影识别机器人模式主轮（主会话/旁聊，非编排任务会话、非子代理），
// 向模型请求尾部注入快速派发纪律与模型分工提示（env 输入）；主轮自己跑的工具步数/时长超软阈值时，
// 注入「转后台」软提醒并经 control/update（context/injected）上报宿主展示。
// 轮内软注入三件（下沉批A2）同在此落地：异步派发登记释放、派发失败不下场、
// 后台验证启动释放——触发信号是本进程 tools/result，文本随下一次
// llm/request 尾部注入并上报展示，不再经宿主工具回调往返 session/inject。
// 跨轮回送（计划/完成/失败终态 note、后台验证完成收件箱、汇报未回标记）
// 依赖宿主持久化与信箱，仍留宿主兜底。
//
// 定位约束（AGENTS 红线 3 与 policy 软预算口径）：
//   - 只软提醒，不停轮、不拒绝工具、不取消回合；权限与审批边界仍由装饰器/guard 承担；
//   - 不代替引擎迁移前台轮：宿主与 agent 都没有把运行中主轮整体搬到后台的 API，
//     提醒只能要求模型下一步用 subagent async=true 派发后结束本轮；
//   - 只改当次请求消息尾部、不写 session：不污染会话日志与压缩历史，每次请求重算
//     追加，主轮多步循环后续请求仍能读到；快速派发纪律常驻尾部不随步移动进头部，
//     避免破坏 system/tools 前缀缓存；
//   - 不放后台定时器：软闸在下次 llm/request 前评估。模型在长工具执行期间本来也
//     读不到任何注入，等它返回组装下一步请求时再注入既不晚到，也避免在 tool_calls
//     与 tool/result 之间插入 user 消息打乱配对。
package robotdispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/validation"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PolicyName 是插件 id。
const PolicyName = "robot-dispatch"

// llm/request 优先级见 seam/llm 登记表 PriorityRobotDispatch:
// post-next 追加纪律,必须包住 memory-helper,否则召回 query
// 被纪律样板文污染(理由全文在登记表)。

const (
	defaultStepThreshold = 3
	defaultTimeSeconds   = 20
	defaultMaxReminders  = 2
	maxRemindersCap      = 5
	// 提醒上报来源标签固定「转后台」：宿主 NoteAgentContext 按同一轮同一来源合并，
	// 多档提醒只保留一条折叠过程行并更新正文，不刷屏。与旧桌面展示一致。
	reminderSourceLabel = "转后台"
	// 活跃轮状态表兜底容量，防宿主异常未发 agent/turn-end 时内存无限增长。
	maxTrackedTurns = 1024
)

type config struct {
	// StepThreshold 步数软闸基础步数：0 取默认 3，负数关闭步数闸。
	StepThreshold int `json:"stepThreshold,omitempty"`
	// TimeThresholdSeconds 时长软闸基础秒数：0 取默认 20，负数关闭时长闸。
	TimeThresholdSeconds int `json:"timeThresholdSeconds,omitempty"`
	// MaxReminders 每轮最多软提醒档数：0 取默认 2，负数关闭软提醒，硬上限 5。
	MaxReminders int `json:"maxReminders,omitempty"`
	// InjectGuidance 是否注入快速派发纪律文本：nil（未配置）默认开启。
	InjectGuidance *bool `json:"injectGuidance,omitempty"`
}

func (c config) normalize() config {
	if c.StepThreshold == 0 {
		c.StepThreshold = defaultStepThreshold
	}
	if c.StepThreshold < 0 {
		c.StepThreshold = 0
	}
	if c.TimeThresholdSeconds == 0 {
		c.TimeThresholdSeconds = defaultTimeSeconds
	}
	if c.TimeThresholdSeconds < 0 {
		c.TimeThresholdSeconds = 0
	}
	if c.MaxReminders == 0 {
		c.MaxReminders = defaultMaxReminders
	}
	if c.MaxReminders < 0 {
		c.MaxReminders = 0
	}
	if c.MaxReminders > maxRemindersCap {
		c.MaxReminders = maxRemindersCap
	}
	return c
}

func (c config) guidanceEnabled() bool {
	return c.InjectGuidance == nil || *c.InjectGuidance
}

// dispatchGuidance 快速派发纪律主体：口径与原桌面 robotDispatchDiscipline 一致，
// 由 agent 层插件统一带给桌面/移动端网关/直连 RPC 的机器人主轮，宿主不再拼进发送文本。
// 工具面尾段按 robot-tool-face 是否在场投影(批2):收窄与 declare_short_task
// 只在该插件装载时存在,只停用 face 时纪律不宣称不存在的收窄面。
const dispatchGuidanceHead = "【主会话快速派发纪律】机器人模式主轮只做任务管理与派发,不自己执行长任务:" +
	"先一两句回复确认;只有简单问答、或一两步能完的短任务才在主轮直接答/做;" +
	"长任务/多步执行一律用 subagent async=true 派发,不要在主轮长跑探索/执行占着会话。" +
	"派发前最多 2 个只读工具摸现状,超过即派发;摸不清就把未知写进派发 prompt 让子代理摸," +
	"探索本身就是子代理的活,不要在主轮把现状摸透了才派发。" +
	"派发 prompt 自带目标、范围、现状与验收,并要求子代理第一步先给出计划和方向" +
	"(目标理解、步骤、方向与风险;多步任务先 plan_set)再执行。" +
	"派发后不要等计划:用一两句向用户说明已派发(任务与预期产出)就结束本轮释放会话," +
	"不编造计划;计划到达后宿主异步回送(收件箱计划更新+下一轮上下文),完成结论经收件箱/下一轮上下文回送。" +
	"派发失败不要自己下场补位执行长任务:修正参数重试派发、换档案重派,或明示派发失败与原因后结束本轮。"

const dispatchGuidanceFacePresent = "主轮默认工具面只有派发/计划/问答汇报/只读速查,写文件/shell/tool_exec 不在默认面;" +
	"确属一两步能完的短任务要直做,先调 declare_short_task 声明展开本轮工具面(reason 写清为什么短、还剩几步)再做," +
	"展开只限本轮、下一轮恢复默认面,界面会明示「本轮已展开直做」与理由;不要借展开在主轮长跑,发现其实是长任务就改派发。"

const dispatchGuidanceFaceMissing = "主轮工具面未收窄(robot-tool-face 未装载/已停用,机器人模式降级,界面已明示):" +
	"写文件/shell/tool_exec 都在默认面、没有 declare_short_task,不要调用不存在的工具;" +
	"确属一两步能完的短任务要直做,先在正文说明为什么短、还剩几步再做;" +
	"不要因为工具面未收窄就在主轮长跑,发现其实是长任务就改派发。"

// dispatchGuidance 是 face 在场形态(与下沉前逐字一致)。
const dispatchGuidance = dispatchGuidanceHead + dispatchGuidanceFacePresent

// modelRolesText 是模型分工提示(下沉批A1):规划/审查与批量执行
// 子任务各带 role 派发,宿主按 role 选模型。输入零新契约——分工
// 模型本就经 ADA_BOT_PLANNER_MODEL/ADA_BOT_EXECUTOR_MODEL 环境
// 变量注入 agent 进程(seam/control 词表,实例键含分工、换分工
// 换进程),插件 apply 时读一次。文案与原宿主 modelRolesPreamble
// 逐字一致(只去掉 preamble 段自带的前导换行);未配置返回空,
// 单模型行为不变。独立于 injectGuidance:关派发纪律不连带关
// 分工提示,分工是配置事实不是纪律。
func modelRolesText(planner, executor string) string {
	planner = strings.TrimSpace(planner)
	executor = strings.TrimSpace(executor)
	if planner == "" && executor == "" {
		return ""
	}
	var parts []string
	if planner != "" {
		parts = append(parts, "规划/审查类子任务用 subagent role=\"planner\"(模型 "+planner+")")
	}
	if executor != "" {
		parts = append(parts, "批量执行类子任务用 subagent agent=\"execute\" role=\"executor\"(模型 "+executor+";executor 是 role 不是档案名)")
	}
	return "【模型分工】" + strings.Join(parts, ";") +
		"。主会话负责理解、规划与收敛汇报,不要把批量执行堆在主上下文;汇报会按模型汇总用量。"
}

// 轮内软注入三件(下沉批A2):文案与原宿主注入逐字一致,来源标签
// 与宿主 NoteAgentContext 合并口径一致(同一轮同一来源一条折叠行)。
const (
	softSourceDispatched     = "已派发"
	softSourceDispatchFailed = "派发失败"
	softSourceBGValidation   = "验证后台"
)

// dispatchFailureGuidance 是派发失败不下场口径:与宿主跨轮完成
// note 的同名文案同源(异步终态失败经信箱回送时宿主仍附此句兜底)。
const dispatchFailureGuidance = "派发失败不要自己下场补位执行长任务:先按失败原因修正参数重试派发,或换档案重派;" +
	"仍派不出去就向用户明示派发失败与原因、结束本轮等用户决定,不要在主轮长跑探索/执行占着会话。"

// softNote 是一条待注入/已注入的轮内软指令:随本轮后续每次
// llm/request 尾部带上(与转后台提醒同口径,后续步仍读到),
// 首次实际注入时经 context/injected 上报宿主展示一次。
type softNote struct {
	source   string
	text     string
	reported bool
}

func dispatchReleaseText(label string) string {
	return "【已派发·释放主轮】子代理「" + label +
		"」已异步派发后台运行。不要等它的计划和方向:若还要并行派发其它子任务先派完," +
		"然后用一两句向用户说明已派发(任务与预期产出)就结束本轮释放会话,不编造计划;" +
		"计划到达后宿主异步回送(运行中注入下一步/下一轮上下文),完成结论经信箱消费轮/下一轮上下文回送。" +
		"不要自己执行该任务,也不要等它完成。"
}

func dispatchFailureText(label string) string {
	return "【派发失败·不要下场】子代理「" + label + "」派发失败。" + dispatchFailureGuidance
}

func bgValidationReleaseText(jobID string) string {
	return "【验证已后台·释放主轮】后台验证 " + jobID +
		" 已启动。不要用 background_wait 在主轮等它:先汇报结论并明示验证未完成," +
		"结束本轮释放会话;完成结果会自动回送下一轮上下文,届时 plan_update 回写 evidence 并补报。"
}

// subagentLabelOf 从 subagent 工具参数取展示标签(与宿主
// subagentLabel 同口径:description 优先截 80 字,其次档案名)。
func subagentLabelOf(args json.RawMessage) string {
	var a struct {
		Agent       string `json:"agent"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(args, &a)
	if d := strings.TrimSpace(a.Description); d != "" {
		if r := []rune(d); len(r) > 80 {
			return string(r[:80])
		}
		return d
	}
	if ag := strings.TrimSpace(a.Agent); ag != "" {
		return ag + " 子任务"
	}
	return "子任务"
}

var backgroundJobIDRe = regexp.MustCompile(`job-[A-Za-z0-9_-]+`)

// shellCommandOf 取 shell 类工具参数的命令文本(只认
// command/cmd/script 字段,与宿主 shellCommandText 同口径)。
func shellCommandOf(args json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(args, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "cmd", "script"} {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func (c config) gateSummary() string {
	var parts []string
	if c.StepThreshold > 0 {
		parts = append(parts, fmt.Sprintf("步数闸 %d 步", c.StepThreshold))
	}
	if c.TimeThresholdSeconds > 0 {
		parts = append(parts, fmt.Sprintf("时长闸 %d 秒", c.TimeThresholdSeconds))
	}
	return strings.Join(parts, "/")
}

func (c config) guidanceText(facePresent bool) string {
	base := dispatchGuidance
	if !facePresent {
		base = dispatchGuidanceHead + dispatchGuidanceFaceMissing
	}
	if c.gateSummary() == "" || c.MaxReminders <= 0 {
		return base
	}
	var triggers []string
	if c.StepThreshold > 0 {
		triggers = append(triggers, fmt.Sprintf("主轮非子代理工具达 %d 步", c.StepThreshold))
	}
	if c.TimeThresholdSeconds > 0 {
		triggers = append(triggers, fmt.Sprintf("运行时长超 %d 秒", c.TimeThresholdSeconds))
	}
	return base + strings.Join(triggers, "或") + "会收到转后台软提醒(只软提醒不硬停)。"
}

func reminderText(tier, toolsRun, seconds int, conf config, facePresent bool) string {
	gates := conf.gateSummary()
	if tier <= 1 {
		return fmt.Sprintf("【转后台】本轮已跑 %d 个非子代理工具、已用时约 %d 秒,仍未释放会话(%s):主轮只管任务管理与派发、不自己执行长任务,"+
			"下一步立即把剩余工作用 subagent async=true 异步派发(已派发的不要重复派发),"+
			"派发 prompt 须自带目标、范围、现状与验收(子代理看不到本轮未落盘上下文),并要求子代理先给出计划和方向再执行;"+
			"派发后不要等计划,说明已派发就结束本轮释放会话,计划异步回送不编造,不要继续在主轮探索/执行。"+
			"%s"+
			"不得以收尾/验证为由继续在主轮跑工具。完成结论会经收件箱/下一轮上下文回送。", toolsRun, seconds, gates, shortTaskClause(facePresent))
	}
	return fmt.Sprintf("【转后台 · 再次提醒】本轮已跑 %d 个非子代理工具、已用时约 %d 秒,仍未释放会话(%s):不要再调用探索/执行工具,"+
		"立即把剩余工作 subagent async=true 异步派发(已派发勿重复)并结束本轮;"+
		"%s实在无法派发就在正文里明示阻塞原因后结束本轮,"+
		"不要继续占着会话长跑。", toolsRun, seconds, gates, shortTaskClauseTier2(facePresent))
}

// shortTaskClause 是转后台提醒里短任务直做的台阶:face 在场走
// declare_short_task 展开,缺失时明示无此工具、改走正文说明。
func shortTaskClause(facePresent bool) string {
	if facePresent {
		return "只有确属一两步能完的短任务才可不派发,但必须先调 declare_short_task 声明「短任务直做」展开本轮工具面并说清还剩几步,"
	}
	return "只有确属一两步能完的短任务才可不派发,但工具面未收窄、没有 declare_short_task(不要调用不存在的工具),必须先在正文说明为什么短、还剩几步,"
}

func shortTaskClauseTier2(facePresent bool) string {
	if facePresent {
		return "确属短任务直做的先调 declare_short_task 声明展开并说清剩余步数;"
	}
	return "确属短任务直做的先在正文说明为什么短、还剩几步(工具面未收窄、没有 declare_short_task,不要调用不存在的工具);"
}

// facePresentInRequest 按请求工具面判定 robot-tool-face 是否在场:
// face 以登记表更高优先级在本插件外层组装 Tools,机器人主轮
// 默认面/展开面恒含 declare_short_task;未装载时该工具不在注册表,
// 请求里不会出现。只认工具名线形状,不依赖插件间服务。
func facePresentInRequest(req *llm.Request) bool {
	if req == nil {
		return false
	}
	for _, t := range req.Tools {
		if strings.EqualFold(t.Name, "declare_short_task") {
			return true
		}
	}
	return false
}

// exemptTurnPrompt 识别宿主开的豁免轮:信箱消费轮(核对汇报,明说
// 不要为汇报开新任务)与到限收尾轮(明说不要调 subagent)。旧宿主
// 纪律只挂 sendToBot、这两类轮不带派发纪律;下沉后若无差别注入,
// 纪律与转后台提醒会与轮次自身指令正面冲突(催派发 vs 禁派发),
// 弱模型可能为汇报再开任务或在收尾轮调 subagent。识别只认末条
// user 消息里的宿主标记(消费轮 prompt 头/收尾轮 prompt 头,preamble
// 前置时标记仍在同一条消息内);后续步的末条 user 仍是该 prompt。
// 用户在正文里引用标记只会豁免自己这一轮的软纪律,不构成安全面。
func exemptTurnPrompt(req *llm.Request) bool {
	if req == nil {
		return false
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role != llm.RoleUser {
			continue
		}
		text := req.Messages[i].Text()
		return strings.Contains(text, "【信箱消费轮") ||
			strings.Contains(text, "【收尾轮】上一轮已达单轮时长上限")
	}
	return false
}

// modeCache 按 (sessionID, agentTurnID) 缓存本轮机器人模式判定：模式投影在
// session.prompt 开始时刷新，同一 agent 轮内固定，每轮至多查一次 session.list。
// 查不到(控制服务缺席/调用失败/会话不在表内)是「未知」不是「非机器人」:
// 未知不缓存,下一次请求/工具结果重试,并每轮 warn 一次明示——首次查询
// 失败就把整轮判死会让纪律与软闸整轮静默消失且无任何痕迹。
type modeCache struct {
	mu      sync.Mutex
	entries map[string]modeEntry
	order   []string
	warned  map[turnKey]bool
}

type modeEntry struct {
	turnID string
	robot  bool
}

func (m *modeCache) robot(ctx context.Context, c contract.Context, sessionID, turnID string) bool {
	if sessionID == "" {
		return false
	}
	m.mu.Lock()
	if e, ok := m.entries[sessionID]; ok && turnID != "" && e.turnID == turnID {
		m.mu.Unlock()
		return e.robot
	}
	m.mu.Unlock()

	robot, known := lookupRobot(ctx, c, sessionID)
	if !known {
		key := turnKey{sessionID, turnID}
		m.mu.Lock()
		if m.warned == nil {
			m.warned = map[turnKey]bool{}
		}
		first := !m.warned[key]
		m.warned[key] = true
		m.mu.Unlock()
		if first && c != nil {
			c.Log().Warn("robot-dispatch: 模式判定未知(控制服务不可用或会话不在表内),本步不注入派发纪律,下一步重试",
				"sessionId", sessionID, "turnId", turnID)
		}
		return false
	}
	if turnID != "" {
		m.mu.Lock()
		if m.entries == nil {
			m.entries = map[string]modeEntry{}
		}
		if _, ok := m.entries[sessionID]; !ok {
			m.order = append(m.order, sessionID)
		}
		m.entries[sessionID] = modeEntry{turnID: turnID, robot: robot}
		// 容量兜底淘汰最旧会话,不整表清空(在飞轮判定不被连带清掉)。
		for len(m.order) > maxTrackedTurns {
			oldest := m.order[0]
			m.order = m.order[1:]
			delete(m.entries, oldest)
		}
		m.mu.Unlock()
	}
	return robot
}

func (m *modeCache) forget(sessionID string) {
	m.mu.Lock()
	delete(m.entries, sessionID)
	for i, id := range m.order {
		if id == sessionID {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	for key := range m.warned {
		if key.sessionID == sessionID {
			delete(m.warned, key)
		}
	}
	m.mu.Unlock()
}

// lookupRobot 判定机器人主轮,返回 (是否机器人, 是否已知)。
// 先看会话 Meta(与 robot-tool-face narrowedMeta 同口径):子代理
// (档案名/父会话/深度>0)、编排任务会话、显式 AGENT 模式一律否决
// ——SessionInfo 没有子代理字段,只查 session.list 时被宿主列进表
// 且模式继承 robot 的子代理会被误判成主轮注入纪律。Meta 明确
// robot 且非任务会话时直接已知,不必再查表;Meta 未声明(直连/
// 网关投影未到)才查 control session.list,查不到即未知。
func lookupRobot(ctx context.Context, c contract.Context, sessionID string) (bool, bool) {
	if sess, ok := session.FromContext(ctx); ok && sess != nil && sess.ID() == sessionID {
		meta := sess.Meta()
		if meta.Agent != "" || meta.Parent != "" || meta.Depth > 0 ||
			control.NormalizeKind(meta.Kind) == control.SessionKindTask {
			return false, true
		}
		switch control.NormalizeExecMode(meta.ExecMode) {
		case control.ExecModeRobot:
			return true, true
		case control.ExecModeAgent:
			return false, true
		}
	}
	v, ok := c.TryService("control")
	if !ok {
		return false, false
	}
	inv, ok := v.(control.Invoker)
	if !ok || inv == nil {
		return false, false
	}
	raw, err := inv.Invoke(ctx, control.MethodSessionList, nil)
	if err != nil || len(raw) == 0 {
		return false, false
	}
	var list []control.SessionInfo
	if json.Unmarshal(raw, &list) != nil {
		return false, false
	}
	for _, info := range list {
		if info.ID != sessionID {
			continue
		}
		// 子代理不在 agent-control 会话表内；AGENT/未声明模式不猜。
		return control.NormalizeExecMode(info.ExecMode) == control.ExecModeRobot &&
			control.NormalizeKind(info.Kind) != control.SessionKindTask, true
	}
	return false, false
}

type turnKey struct {
	sessionID string
	turnID    string
}

type turnState struct {
	startedAt time.Time
	calls     map[string]bool
	tools     int
	reminders int
	texts     []string
	// soft 是轮内软注入队列(下沉批A2);released 记释放指令已
	// 入队(每轮一次,并行派发不刷屏);softNoted 按 callID+stepID
	// 去重派发失败/后台验证(每卡一次,失败事件重复到达不重复注)。
	soft      []softNote
	released  bool
	softNoted map[string]bool
	// lastSeen 供容量兜底淘汰最旧活跃轮。
	lastSeen time.Time
}

type tracker struct {
	mu   sync.Mutex
	conf config
	// modelRoles 是模型分工提示全文(apply 时按 env 现算,进程内
	// 固定);空表示未配置分工,不注入。
	modelRoles string
	now        func() time.Time
	turns      map[turnKey]*turnState
	order      []turnKey
	// exempt 是信箱消费轮/到限收尾轮的轮次键:不注入纪律、不计步、
	// 不发转后台提醒(见 exemptTurnPrompt)。首步 llm/request 登记,
	// turn-end 清理;容量与 turns 同口径淘汰最旧。
	exempt      map[turnKey]bool
	exemptOrder []turnKey
	onRemind    func(sessionID, turnID, text string)
	// onSoft 在软注入首次实际进请求时上报宿主展示(来源标签+
	// 正文);与 onRemind 同走 context/injected。
	onSoft func(sessionID, turnID, source, text string)
}

func newTracker(conf config, now func() time.Time) *tracker {
	if now == nil {
		now = time.Now
	}
	return &tracker{conf: conf.normalize(), now: now, turns: map[turnKey]*turnState{}}
}

// isCountedTool 派发与声明展开是主轮期望动作，不计入步数闸（与旧宿主同口径）。
func isCountedTool(name string) bool {
	return !strings.EqualFold(name, "subagent") &&
		!strings.EqualFold(name, "declare_short_task")
}

func (t *tracker) stateLocked(key turnKey, now time.Time) *turnState {
	st := t.turns[key]
	if st == nil {
		st = &turnState{startedAt: now, calls: map[string]bool{}, lastSeen: now}
		t.turns[key] = st
		t.order = append(t.order, key)
		if len(t.order) > maxTrackedTurns {
			oldest := t.order[0]
			t.order = t.order[1:]
			delete(t.turns, oldest)
		}
	}
	st.lastSeen = now
	return st
}

func (t *tracker) observeTool(sessionID, turnID, callID, name string) {
	t.observeToolStep(sessionID, turnID, callID, "", name)
}

// observeToolStep 计一步工具。去重键是 callID+stepID:tool_exec 内层
// 调用与外层共用 callID 与 stepID(前端只有外层卡片),同键只计一
// 步;模型在后续步复用同一 callID 是真实新调用,stepID 不同照常计。
func (t *tracker) observeToolStep(sessionID, turnID, callID, stepID, name string) {
	if sessionID == "" || !isCountedTool(name) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exempt[turnKey{sessionID, turnID}] {
		return
	}
	st := t.stateLocked(turnKey{sessionID, turnID}, t.now())
	if callID != "" {
		key := callID + "\x00" + stepID
		if st.calls[key] {
			return
		}
		st.calls[key] = true
	}
	st.tools++
}

// observeSoft 按工具结果触发轮内软注入三件(下沉批A2)。调用方
// 已判定机器人主轮;豁免轮不触发。信号口径与原宿主回调一致:
//   - subagent 成功且 details.async 非终态 running:异步派发登记,
//     释放指令每轮一次;
//   - subagent 结果非 ok(error/denied/timeout):派发失败不下场,
//     每卡一次。同步子任务终态失败也走此路(与原宿主工具卡失败
//     同口径);异步终态失败不经工具结果,跨轮由宿主完成 note 附
//     同文案兜底;
//   - background_run 成功、命令是已知验证命令且结果带 job id:
//     后台验证释放,每卡一次。验证判定用 platform/validation
//     严格口径(退出码掩盖/非执行参数不算),比原宿主分类更严:
//     掩盖形态漏注释放指令时,宿主汇报「验证未回」标记与完成
//     收件箱仍兜底,不误报。
func (t *tracker) observeSoft(sessionID, turnID string, call tools.CallInfo, res tools.Result) {
	if sessionID == "" {
		return
	}
	name := strings.ToLower(call.Name)
	if name != "subagent" && name != "background_run" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exempt[turnKey{sessionID, turnID}] {
		return
	}
	st := t.stateLocked(turnKey{sessionID, turnID}, t.now())
	dedupe := name + "\x00" + call.ID + "\x00" + call.StepID
	noteOnce := func(source, text string) {
		if call.ID != "" {
			if st.softNoted == nil {
				st.softNoted = map[string]bool{}
			}
			if st.softNoted[dedupe] {
				return
			}
			st.softNoted[dedupe] = true
		}
		st.soft = append(st.soft, softNote{source: source, text: text})
	}
	switch name {
	case "subagent":
		if res.Status != tools.StatusOK {
			noteOnce(softSourceDispatchFailed, dispatchFailureText(subagentLabelOf(call.Args)))
			return
		}
		var d struct {
			Subagent struct {
				Async  bool   `json:"async"`
				Final  bool   `json:"final"`
				Status string `json:"status"`
			} `json:"subagent"`
		}
		if json.Unmarshal(res.Details, &d) != nil ||
			!d.Subagent.Async || d.Subagent.Final || d.Subagent.Status != "running" {
			return
		}
		if st.released {
			return
		}
		st.released = true
		st.soft = append(st.soft, softNote{
			source: softSourceDispatched,
			text:   dispatchReleaseText(subagentLabelOf(call.Args)),
		})
	case "background_run":
		if res.Status != tools.StatusOK {
			return
		}
		if !validation.IsStrictCmd(shellCommandOf(call.Args)) {
			return
		}
		jobID := ""
		for _, b := range res.Content {
			if id := backgroundJobIDRe.FindString(b.Text); id != "" {
				jobID = id
				break
			}
		}
		if jobID == "" {
			return
		}
		noteOnce(softSourceBGValidation, bgValidationReleaseText(jobID))
	}
}

// markExempt 登记豁免轮并清掉它已计的步数/提醒(首步请求前工具
// 结果先到等异常顺序下也不残留提醒文本)。
func (t *tracker) markExempt(sessionID, turnID string) {
	key := turnKey{sessionID, turnID}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exempt == nil {
		t.exempt = map[turnKey]bool{}
	}
	if !t.exempt[key] {
		t.exempt[key] = true
		t.exemptOrder = append(t.exemptOrder, key)
		for len(t.exemptOrder) > maxTrackedTurns {
			oldest := t.exemptOrder[0]
			t.exemptOrder = t.exemptOrder[1:]
			delete(t.exempt, oldest)
		}
	}
	delete(t.turns, key)
}

// prepareRequest 返回本次请求尾部应追加的文本（可为空）；本次新触发档位里最新
// 的一档提醒经 onRemind 回调上报宿主展示。
func (t *tracker) prepareRequest(sessionID, turnID string, facePresent bool) string {
	now := t.now()
	t.mu.Lock()
	if t.exempt[turnKey{sessionID, turnID}] {
		t.mu.Unlock()
		return ""
	}
	st := t.stateLocked(turnKey{sessionID, turnID}, now)
	elapsed := now.Sub(st.startedAt)
	if elapsed < 0 {
		elapsed = 0
	}
	seconds := int(elapsed.Round(time.Second) / time.Second)
	var latest string
	for st.reminders < t.conf.MaxReminders {
		tier := st.reminders + 1
		hitStep := t.conf.StepThreshold > 0 && st.tools >= t.conf.StepThreshold*tier
		hitTime := t.conf.TimeThresholdSeconds > 0 && elapsed >= time.Duration(t.conf.TimeThresholdSeconds*tier)*time.Second
		if !hitStep && !hitTime {
			break
		}
		msg := reminderText(tier, st.tools, seconds, t.conf, facePresent)
		st.texts = append(st.texts, msg)
		st.reminders++
		latest = msg
	}
	var parts []string
	if t.conf.guidanceEnabled() {
		parts = append(parts, t.conf.guidanceText(facePresent))
	}
	if t.modelRoles != "" {
		parts = append(parts, t.modelRoles)
	}
	parts = append(parts, st.texts...)
	var freshSoft []softNote
	for i := range st.soft {
		parts = append(parts, st.soft[i].text)
		if !st.soft[i].reported {
			st.soft[i].reported = true
			freshSoft = append(freshSoft, st.soft[i])
		}
	}
	t.mu.Unlock()

	if latest != "" && t.onRemind != nil {
		t.onRemind(sessionID, turnID, latest)
	}
	if t.onSoft != nil {
		for _, n := range freshSoft {
			t.onSoft(sessionID, turnID, n.source, n.text)
		}
	}
	return strings.Join(parts, "\n\n")
}

func (t *tracker) forget(sessionID, turnID string) {
	t.mu.Lock()
	delete(t.turns, turnKey{sessionID, turnID})
	delete(t.exempt, turnKey{sessionID, turnID})
	for i, k := range t.exemptOrder {
		if k.sessionID == sessionID && k.turnID == turnID {
			t.exemptOrder = append(t.exemptOrder[:i], t.exemptOrder[i+1:]...)
			break
		}
	}
	for i, k := range t.order {
		if k.sessionID == sessionID && k.turnID == turnID {
			t.order = append(t.order[:i], t.order[i+1:]...)
			break
		}
	}
	t.mu.Unlock()
}

// callFromResult 解析 tools/result 载荷（进程内为 map[string]any{"call": tools.CallInfo}）。
func callFromResult(arg any) (tools.CallInfo, bool) {
	m, ok := arg.(map[string]any)
	if !ok || m == nil {
		return tools.CallInfo{}, false
	}
	if call, ok := m["call"].(tools.CallInfo); ok {
		return call, true
	}
	if cm, ok := m["call"].(map[string]any); ok {
		var call tools.CallInfo
		call.ID, _ = cm["id"].(string)
		call.Name, _ = cm["name"].(string)
		call.SessionID, _ = cm["sessionId"].(string)
		call.TurnID, _ = cm["turnId"].(string)
		call.StepID, _ = cm["stepId"].(string)
		if args, ok := cm["args"]; ok && args != nil {
			if raw, err := json.Marshal(args); err == nil {
				call.Args = raw
			}
		}
		return call, call.Name != ""
	}
	return tools.CallInfo{}, false
}

// resultFromResult 解析 tools/result 载荷里的结果(进程内为
// tools.Result;跨桥形态为 map,按线形状兜底解析 status/details/
// content 文本)。
func resultFromResult(arg any) (tools.Result, bool) {
	m, ok := arg.(map[string]any)
	if !ok || m == nil {
		return tools.Result{}, false
	}
	if res, ok := m["result"].(tools.Result); ok {
		return res, true
	}
	rm, ok := m["result"].(map[string]any)
	if !ok {
		return tools.Result{}, false
	}
	var res tools.Result
	if s, ok := rm["status"].(string); ok {
		res.Status = tools.Status(s)
	}
	if d, ok := rm["details"]; ok && d != nil {
		if raw, err := json.Marshal(d); err == nil {
			res.Details = raw
		}
	}
	if blocks, ok := rm["content"].([]any); ok {
		for _, b := range blocks {
			if bm, ok := b.(map[string]any); ok {
				if text, ok := bm["text"].(string); ok {
					res.Content = append(res.Content, llm.Block{Kind: llm.BlockText, Text: text})
				}
			}
		}
	}
	return res, res.Status != ""
}

// Plugin 返回 robot-dispatch 插件:只观察工具结果与改写当次模型请求尾部，
// 全程不停轮、不拒绝工具；不依赖必需服务（control 为可选服务，缺席时不注入）。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		var raw config
		if err := cfg.Decode(&raw); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "robot-dispatch: 解析配置失败: %v", err)
		}
		conf := raw.normalize()
		tr := newTracker(conf, nil)
		tr.modelRoles = modelRolesText(
			os.Getenv(control.BotEnvPlannerModel),
			os.Getenv(control.BotEnvExecutorModel))
		modes := &modeCache{entries: map[string]modeEntry{}}
		tr.onRemind = func(sessionID, turnID, text string) {
			data, err := json.Marshal(control.ContextInjected{Source: reminderSourceLabel, Text: text})
			if err != nil {
				return
			}
			// 上报只影响宿主过程行展示，失败不改变注入模型的事实；脱离回合取消上下文，
			// 防止请求组装时的取消标记把展示事件一并丢弃。
			ctx.EmitContext(context.Background(), control.EventUpdate, control.Update{
				SessionID: sessionID, TurnID: turnID, Kind: control.UpdateContext, Data: data,
			})
		}

		tr.onSoft = func(sessionID, turnID, source, text string) {
			data, err := json.Marshal(control.ContextInjected{Source: source, Text: text})
			if err != nil {
				return
			}
			ctx.EmitContext(context.Background(), control.EventUpdate, control.Update{
				SessionID: sessionID, TurnID: turnID, Kind: control.UpdateContext, Data: data,
			})
		}

		ctx.On(tools.EventResult, func(callCtx context.Context, c contract.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			call, ok := callFromResult(args[0])
			if !ok || call.SessionID == "" {
				return nil, nil
			}
			if !modes.robot(callCtx, c, call.SessionID, call.TurnID) {
				return nil, nil
			}
			if isCountedTool(call.Name) {
				tr.observeToolStep(call.SessionID, call.TurnID, call.ID, call.StepID, call.Name)
			}
			if res, ok := resultFromResult(args[0]); ok {
				tr.observeSoft(call.SessionID, call.TurnID, call, res)
			}
			return nil, nil
		})

		ctx.On(seamagent.EventTurnEnd, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) > 0 {
				if ev, ok := args[0].(seamagent.TurnEndEvent); ok {
					tr.forget(ev.SessionID, ev.TurnID)
					modes.forget(ev.SessionID)
				}
			}
			return nil, nil
		})

		ctx.OnWaterfall(llm.EventRequest, func(reqCtx context.Context, c contract.Context, input any, next contract.Next) (any, error) {
			req, ok := input.(*llm.Request)
			if !ok || req == nil || req.SessionID == "" {
				return next(input)
			}
			if exemptTurnPrompt(req) {
				// 消费轮/收尾轮豁免:不注入纪律与转后台提醒,也不计步。
				tr.markExempt(req.SessionID, req.TurnID)
				return next(input)
			}
			if !modes.robot(reqCtx, c, req.SessionID, req.TurnID) {
				return next(input)
			}
			text := tr.prepareRequest(req.SessionID, req.TurnID, facePresentInRequest(req))
			// post-next 追加：先让下游（memory-helper 召回等）按用户原话
			// 处理请求，返回后再把纪律挂到尾部，见 llmRequestPriority。
			// 下游报错时请求本就失败，不再追加。
			out, err := next(input)
			if err != nil || strings.TrimSpace(text) == "" {
				return out, err
			}
			target := req
			if got, ok := out.(*llm.Request); ok && got != nil {
				target = got
			}
			target.Messages = append(target.Messages, llm.Message{
				Role:    llm.RoleUser,
				Content: []llm.Block{{Kind: llm.BlockText, Text: text}},
			})
			return out, nil
		}, contract.WithPriority(llm.PriorityRobotDispatch))
		return nil, nil
	}).WithOptional("control")
}
